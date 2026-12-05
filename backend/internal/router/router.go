package router

import (
	// 格式：别名 + 导入路径（只能是路径！不能把包名也写进来！！如果没写别名，那就是路径中自己声明的包名，这里写出来是为了方便看）
	feedhttp "MiniTube/internal/feed/delivery/http"
	interactionhttp "MiniTube/internal/interaction/delivery/http"
	"MiniTube/internal/platform/web"
	userhttp "MiniTube/internal/user/delivery/http"
	videohttp "MiniTube/internal/video/delivery/http"
	"github.com/gin-gonic/gin"
	"net/http"
)

// 路由初始化部分并返回一个*gin.Engine的路由对象，这里没有什么错误要抛出

// 依赖全部通过参数注入,router 只负责插线，不负责构造任何 handler/中间件
func New(
	userHandler *userhttp.UserHandler,
	videoHandler *videohttp.VideoHandler,
	interactionHandler *interactionhttp.InteractionHandler,
	feedHandler *feedhttp.FeedHandler,
	auth gin.HandlerFunc,
	optionalAuth gin.HandlerFunc,
	ratelimiter *web.RateLimiter) *gin.Engine {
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
	v1 := r.Group("/api/v1")
	// 全站 IP 高阈值只负责拦截异常洪峰；更细的额度在鉴权后按用户或接口类别补充。
	v1.Use(ratelimiter.GlobalIP())
	// 在版本号基础上按功能继续分
	users := v1.Group("/users")
	videos := v1.Group("/videos")
	feed := v1.Group("/feed")
	// 调用业务领域中提供的方法挂载函数
	userhttp.RegisteredRoutes(users, userHandler, auth, ratelimiter)
	videohttp.RegisteredRoutes(videos, videoHandler, auth, ratelimiter)
	// 社交行为路由不用分组，因为前缀涉及视频和用户
	interactionhttp.RegisteredRoutes(v1, interactionHandler, auth, ratelimiter)
	// feed流注册关注流和Hot流的路径
	feedhttp.RegisterRoutes(feed, feedHandler, auth, optionalAuth, ratelimiter)
	return r
}
