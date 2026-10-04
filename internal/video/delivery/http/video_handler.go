package videohttp

import (
	"MiniTube/internal/platform/web"
	"MiniTube/internal/video/application"
	"MiniTube/internal/video/domain"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

type VideoHandler struct {
	svc *application.VideoService
}

func NewVideoHandler(svc *application.VideoService) *VideoHandler {
	return &VideoHandler{svc: svc}
}

func (h *VideoHandler) respondError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrVideoNotFound):
		web.WriteError(c, http.StatusNotFound, "视频未找到")
	case errors.Is(err, domain.ErrNotVideoOwner):
		// 403：身份没问题（认证通过），但这个资源不归你 —— 与 401 的区分见 M01 第 5 题。
		web.WriteError(c, http.StatusForbidden, "不是视频持有者")
	case errors.Is(err, domain.ErrVersionConflict):
		// 409 Conflict：乐观锁冲突 —— 客户端该重新 GET 最新版，再决定怎么改。
		web.WriteError(c, http.StatusConflict, "视频被其他人修改，请重试")
	default:
		slog.Error("服务器内部错误", "error", err)
		web.WriteError(c, http.StatusInternalServerError, "internal error")
	}
}

// 超时时间常量
const videoRequestTimeout = time.Second * 3

// 新知识点
// 从URL中解析路径参数中的id的方法(比如/user/:id)，不是有效值就在handler直接拒绝
func parseID(c *gin.Context) (int64, bool) {
	// 两个知识点
	// 1.c.Param("路径参数的键")拿到路径参数，此时它是一个字符串
	// 2.使用strcov库中的ParseInt来将字符串转成指定进制和长度的Int值
	// 在这里是10进制和64bit，因为id是int64类型
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	return id, err == nil
}

// 新增RegisteredRoutes，把原来在路由绑定路径/挂载中间件的逻辑都放在handler中完成，路由只需调用函数，起到一个瘦身的作用
// 传入 分组对象 + handler对象 + 还有中间件，就像以前的路由中一样定义路径
func RegisteredRoutes(rg *gin.RouterGroup, h *VideoHandler, auth gin.HandlerFunc) {
	// 视频分为公开读 + 鉴权写
	// 公开什么都不要
	// 写中，创建不需要owner权限，改和删需要owner权限，全部的写都要鉴权
	{
		// 再分一组owned出来，但是不匹配任何前缀，只挂上鉴权中间件，owner验证由service完成
		owned := rg.Group("", auth)
		{
			// 动作由请求表示，而不是写在URL中
			// 插入一个视频
			owned.POST("/", h.Create)
			// 更新一个视频，注意，用:id匹配一个路径参数
			owned.PATCH("/:id", h.Update)
			// 删除一个视频
			owned.DELETE("/:id", h.Delete)
		}
		// 这里就是公开部分，直接挂方法
		// 单个视频用路径参数，没有路径参数说明请求一页视频
		rg.GET("/:id", h.Get)
		rg.GET("/", h.List)
	}
}

// 创建一个视频（需要鉴权）
func (h *VideoHandler) Create(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "需要登录后操作")
		return
	}
	var req CreateVideoRequest
	if err := c.ShouldBindBodyWithJSON(&req); err != nil {
		web.WriteError(c, http.StatusBadRequest, "请求无效:"+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(c, videoRequestTimeout)
	defer cancel()
	video, err := h.svc.Create(ctx, userID, req.Title, req.Description, req.CoverURL, req.PlayURL)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, NewVideoResponse(video))
}

// 用id查找一个视频，id以路径参数提供，调用这个定义好的解析方法从URL中拿出来
// 拿一个视频不需要登录，拿一页视频也同理
func (h *VideoHandler) Get(c *gin.Context) {
	videoID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "视频id无效")
		return
	}
	ctx, cancel := context.WithTimeout(c, videoRequestTimeout)
	defer cancel()
	video, err := h.svc.Get(ctx, videoID)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewVideoResponse(video))
}

// 新知识点
// 获取视频分页数据，此时需要的两个参数是以URL中的查询参数提供的，区分上面Get方法里用到的路径参数！
// 写的时候注意，需要先判断前端到底传没传这两个查询
// 传了就strconv, 没传就给默认值
// 这里面有一个特别的地方是一页数据在service中包了一层业务结构体再返回给handler
func (h *VideoHandler) List(c *gin.Context) {
	var cursor int64
	// 不写也行，零值好像就是“0”
	cursor = 0
	if raw := c.Query("cursor"); raw != "" {
		// 不要直接赋值给cursor，两个返回值一个被定义了一个没被定义，很麻烦
		// 临时写个v接受解析结果
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			web.WriteError(c, http.StatusBadRequest, "分页游标无效")
			return
		}
		cursor = v
	}
	var limit int
	// 把初始值设置为0，如果前端没传就交给service处理
	limit = 0
	if raw := c.Query("limit"); raw != "" {
		// 新的api，Atoi可快速将ASCII转为十进制int，不需要指定进制和长度
		// ParseInt属于更细致的操作
		v, err := strconv.Atoi(raw)
		if err != nil {
			web.WriteError(c, http.StatusBadRequest, "页大小无效")
			return
		}
		limit = v
	}
	ctx, cancel := context.WithTimeout(c, videoRequestTimeout)
	defer cancel()
	// 注意返回值是service中定义的分页业务结构体，里面包含了视频URL集合 + cursor + hasmore
	page, err := h.svc.List(ctx, cursor, limit)
	if err != nil {
		h.respondError(c, err)
		return
	}
	// 调用dto.NewVideoListResponse，把分页业务结构体中的值传入进去，得到真正的一页数据（视频集合 + cursor + hasmore）
	c.JSON(http.StatusOK, NewVideoListResponse(page.Items, page.NextCursor, page.HasMore))
}

// 更新指定视频（需要鉴权 + 验owner）
// 视频id以路径参数提供，用户id以中间件中的统一读取函数提供
// service内部负责校验owner
func (h *VideoHandler) Update(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "需要登录后操作")
		return
	}
	videoID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "视频id无效")
		return
	}
	var req UpdateVideoRequest
	if err := c.ShouldBindBodyWithJSON(&req); err != nil {
		web.WriteError(c, http.StatusBadRequest, "请求无效:"+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(c, videoRequestTimeout)
	defer cancel()
	video, err := h.svc.Update(ctx, userID, videoID, req.Title, req.Description, req.CoverURL)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewVideoResponse(video))
}

// 删除跟更新很像（需要鉴权 + 验owner）
// 但是响应不需要响应体，只要一个code
func (h *VideoHandler) Delete(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "需要登录后操作")
		return
	}
	videoID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "视频id无效")
		return
	}
	ctx, cancel := context.WithTimeout(c, videoRequestTimeout)
	defer cancel()
	if err := h.svc.Delete(ctx, videoID, userID); err != nil {
		h.respondError(c, err)
		return
	}
	// 新知识点c.Status
	// 删除没有body需要返回，204就是成功
	c.Status(http.StatusNoContent)
}
