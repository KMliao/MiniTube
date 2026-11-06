package videohttp

import (
	"MiniTube/internal/platform/web"
	"MiniTube/internal/video/application"
	"MiniTube/internal/video/domain"
	"context"
	"errors"
	"github.com/gin-gonic/gin"
	"log/slog"
	"net/http"
	"strconv"
	"time"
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
	case errors.Is(err, domain.ErrInvalidUploadStatus):
		web.WriteError(c, http.StatusConflict, "上传任务状态无效")
	case errors.Is(err, domain.ErrInvalidUploadMetadata):
		web.WriteError(c, http.StatusBadRequest, "上传文件大小或 SHA-256 无效")
	case errors.Is(err, domain.ErrUploadNotFound):
		web.WriteError(c, http.StatusConflict, "上传任务不存在")
	case errors.Is(err, domain.ErrInvalidUploadParts):
		web.WriteError(c, http.StatusConflict, "分片号无效或缺失")
	case errors.Is(err, domain.ErrUploadObjectMissing):
		web.WriteError(c, http.StatusConflict, "未找到最终视频对象")
	case errors.Is(err, domain.ErrVideoNotPlayable):
		// 409 表达“存在但当前生命周期不可播放”，与 404 的资源不存在区分开。
		web.WriteError(c, http.StatusConflict, "视频不可播放")
	case errors.Is(err, domain.ErrCoverNotFound):
		// 视频存在但还没有 Worker 生成的封面：404 而不是 500，客户端可稍后重试
		web.WriteError(c, http.StatusNotFound, "封面不存在")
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

// validPlaybackSessionID 限制播放会话 ID 的字符集和长度，避免外部输入形成异常 Redis key。
func validPlaybackSessionID(id string) bool {
	if len(id) < 16 || len(id) > 64 {
		return false
	}
	for _, char := range id {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '-' || char == '_' {
			continue
		}
		return false
	}
	return true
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
			// 个人视频列表只暴露登录用户自己的 ready 视频。
			owned.GET("/mine/ready", h.ListMyReadyVideos)
			// 上传和转码进度只对任务所有者开放，并携带恢复上传所需的文件元数据。
			owned.GET("/mine/tasks", h.ListMyTasks)
			// 动作由请求表示，而不是写在URL中
			// 插入一个视频并创建上传任务
			owned.POST("/upload", h.CreateUpload)
			// 批量申请视频分片直传URL
			owned.POST("/:id/parts/urls", h.CreateUploadPartURLs)
			// 查看已完成的上传分片
			owned.GET("/:id/parts", h.ListUploadedParts)
			// 申请完成上传任务
			owned.POST("/:id/complete", h.CompleteUpload)
			// 更新一个视频，注意，用:id匹配一个路径参数
			owned.PATCH("/:id", h.Update)
			// 删除一个视频
			owned.DELETE("/:id", h.Delete)
		}
		// 这里就是公开部分，直接挂方法
		// 单个视频用路径参数，没有路径参数说明请求一页视频
		rg.GET("/:id", h.Get)
		rg.GET("/", h.List)
		rg.GET("/:id/play", h.Play)
		// M05新增获取封面临时URL
		rg.GET("/:id/cover", h.Cover)
	}
}

// 创建一个视频，并申请一个上传任务（需要鉴权）
func (h *VideoHandler) CreateUpload(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "需要登录后操作")
		return
	}
	var req CreateUploadRequest
	if err := c.ShouldBindBodyWithJSON(&req); err != nil {
		web.WriteError(c, http.StatusBadRequest, "请求无效:"+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(c, videoRequestTimeout)
	defer cancel()
	video, err := h.svc.CreateUpload(ctx, userID, req.Title, req.Description, req.FileSize, req.FileSHA256)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, NewUploadTaskResponse(video))
}

// 按路径参数查询一个 ready 视频；公开视频详情和 ready 列表均不需要登录。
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

// ListMyReadyVideos 返回当前登录用户所有已完成转码的视频。
func (h *VideoHandler) ListMyReadyVideos(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		// 路由已挂鉴权；这里再校验一次，避免路由配置遗漏时把用户范围变成空值。
		web.WriteError(c, http.StatusUnauthorized, "需要登录后操作")
		return
	}
	ctx, cancel := context.WithTimeout(c, videoRequestTimeout)
	defer cancel()
	videos, err := h.svc.ListReadyByUser(ctx, userID)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewReadyVideosResponse(videos))
}

// ListMyTasks 返回当前登录用户的未 ready 上传与转码任务。
func (h *VideoHandler) ListMyTasks(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "需要登录后操作")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), videoRequestTimeout)
	defer cancel()
	tasks, err := h.svc.ListUserTasks(ctx, userID)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewUploadTasksResponse(tasks))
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
	video, err := h.svc.Update(ctx, userID, videoID, req.Title, req.Description)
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
	if err := h.svc.Delete(ctx, userID, videoID); err != nil {
		h.respondError(c, err)
		return
	}
	// 新知识点c.Status
	// 删除没有body需要返回，204就是成功
	c.Status(http.StatusNoContent)
}

// 申请一堆视频分片直传URL
func (h *VideoHandler) CreateUploadPartURLs(c *gin.Context) {
	// 取id确保经过了中间件
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "需要登录后操作")
		return
	}
	// 从路径参数中解析出目标视频ID
	videoID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "视频ID无效")
		return
	}
	// 每次签发请求最多包含 100 个分片号，较大的文件由前端分批申请。
	var req UploadPartsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		// 把err.Error()附上去有详细信息
		web.WriteError(c, http.StatusBadRequest, "无效请求："+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second*3)
	defer cancel()
	parts, err := h.svc.CreateUploadPartURLs(ctx, userID, videoID, req.PartNumbers)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewUploadPartsResponse(parts))
}

// 查看所有已经完成的分片，断点续传的入口
func (h *VideoHandler) ListUploadedParts(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "需要登录后操作")
		return
	}
	videoID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "视频ID无效")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second*3)
	defer cancel()
	completedParts, err := h.svc.ListUploadedParts(ctx, userID, videoID)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewUploadedPartsResponse(completedParts))
}

// 客户端申请完成一个上传任务
func (h *VideoHandler) CompleteUpload(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "需要登录后操作")
		return
	}
	videoID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "视频ID无效")
		return
	}
	// Complete 必须一次提交整个分片清单；与每次最多签发 100 个 URL 的请求分开限制。
	var req CompleteUploadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		web.WriteError(c, http.StatusBadRequest, "无效请求："+err.Error())
		return
	}
	// Complete 可能需要对象存储合并大文件，使用独立的较长超时；客户端断开时仍随请求上下文取消。
	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
	defer cancel()
	// 涉及视频状态的修改，返回最新状态的视频
	video, err := h.svc.CompleteUpload(ctx, userID, videoID, req.PartNumbers)
	if err != nil {
		h.respondError(c, err)
		return
	}
	// 返回最新的video视图
	c.JSON(http.StatusOK, NewVideoResponse(video))
}

// 申请一个临时视频播放 URL；同一轮播放的重试和续签应复用 play_session_id。
func (h *VideoHandler) Play(c *gin.Context) {
	videoID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "视频ID无效")
		return
	}
	// 会话 ID 由前端在视频进入当前播放状态时生成，并在本轮重试或续签时保持不变。
	playbackSessionID := c.Query("play_session_id")
	if playbackSessionID != "" && !validPlaybackSessionID(playbackSessionID) {
		web.WriteError(c, http.StatusBadRequest, "播放会话ID无效")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Second*3)
	defer cancel()
	playback, err := h.svc.GetPlayURL(ctx, videoID, playbackSessionID)
	if err != nil {
		h.respondError(c, err)
		return
	}
	// 这样设置可以让临时URL不会被浏览器缓存，因为它是临时的
	c.Header("Cache-Control", "no-store")
	// 重定位到临时URL上，前端直接自动跳转
	http.Redirect(c.Writer, c.Request, playback.URL, http.StatusFound)
}

// 申请一个封面临时URL，也不需要登录
func (h *VideoHandler) Cover(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "invalid video id")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), videoRequestTimeout)
	defer cancel()
	cover, err := h.svc.GetCoverURL(ctx, id)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.Redirect(http.StatusFound, cover.URL)
}
