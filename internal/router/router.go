package router

import (
	// 格式：别名 + 导入路径（只能是路径！不能把包名也写进来！！如果没写别名，那就是路径中自己声明的包名，这里写出来是为了方便看）
	userhttp "MiniTube/internal/user/delivery/http"
	videohttp "MiniTube/internal/video/delivery/http"
	"net/http"

	"github.com/gin-gonic/gin"
)

// 路由初始化部分并返回一个*gin.Engine的路由对象，这里没有什么错误要抛出

// 依赖全部通过参数注入,router 只负责插线，不负责构造任何 handler/中间件
func New(userHandler *userhttp.UserHandler, videoHandler *videohttp.VideoHandler, auth gin.HandlerFunc) *gin.Engine {
	// 使用New()得到一个完全干净的路由对象，自己配置中间件
	// Default()是 New + Logger + Recovery的组合
	r := gin.New()
	// Logger：每个请求打一行访问日志（方法/路径/状态码/耗时）
	// Recovery：捕获 handler 里的 panic，返回 500，防止单个请求的bug直接杀死整个进程
	r.Use(gin.Logger(), gin.Recovery())

	// 直接绑定一个/health，负责回答进程是否活着，不检查服务是否正常
	r.GET("/health", func(ctx *gin.Context) {
		ctx.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	// 路由分组，先分版本号
	v1 := r.Group("/v1")
	// 在版本号基础上按功能继续分
	users := v1.Group("/users")
	// 挂载函数，手动一个一个挂需要的中间件
	// 加一个{}表示一个代码块，起到一个视觉上的分界作用
	{
		users.POST("/register", userHandler.Register)
		users.POST("/login", userHandler.Login)
		// 下面是需要鉴权中间件的
		users.GET("getme", auth, userHandler.GetMe)
	}
	videos := v1.Group("/videos")
	// 视频分为公开读 + 鉴权写
	// 公开什么都不要
	// 写中，创建不需要owner权限，改和删需要owner权限，全部的写都要鉴权
	{
		// 再分一组owned出来，但是不匹配任何前缀，只挂上鉴权中间件，owner验证由service完成
		owned := videos.Group("", auth)
		{
			// 动作由请求表示，而不是写在URL中
			// 插入一个视频
			owned.POST("/", videoHandler.Create)
			// 更新一个视频，注意，用:id匹配一个路径参数
			owned.PATCH("/:id", videoHandler.Update)
			// 删除一个视频
			owned.DELETE("/:id", videoHandler.Delete)
		}
		// 这里就是公开部分，直接挂方法
		// 单个视频用路径参数，没有路径参数说明请求一页视频
		videos.GET("/:id", videoHandler.Get)
		videos.GET("/", videoHandler.List)
	}
	return r
}
