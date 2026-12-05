package http

import (
	"MiniTube/internal/interaction/application"
	"MiniTube/internal/interaction/domain"
	"MiniTube/internal/platform/web"
	"context"
	"errors"
	"github.com/gin-gonic/gin"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

// 社交行为的 HTTP 交付层：绑定api/校验 → 调 application → 状态码翻译
// 还有路由的注册也归handler管
// 复习一下，统一的错误写出包括中间件停止调用在platform/web的response中
// 从请求体中读取用户id的方法在platform/web的auth中

// 单个社交行为的超时时间
const interactionRequestTimeout = 3 * time.Second

type InteractionHandler struct {
	svc *application.InteractionService
}

func NewInteractionHandler(svc *application.InteractionService) *InteractionHandler {
	return &InteractionHandler{svc: svc}
}

// 路径参数解析，用于解析路径参数中id
// 可能是视频id，也可能是用户id，反正占位符都是:id
func parseID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// 路由注册
func RegisteredRoutes(rg *gin.RouterGroup, h *InteractionHandler, auth gin.HandlerFunc, ratelimiter *web.RateLimiter) {
	// 鉴权部分
	// 给视频点赞
	rg.POST("/videos/:id/like", auth, ratelimiter.UserWrite("interaction:like"), h.Like)
	// 给视频取消点赞
	rg.DELETE("/videos/:id/like", auth, ratelimiter.UserWrite("interaction:unlike"), h.Unlike)
	// 收藏/取消收藏
	rg.POST("/videos/:id/favorite", auth, ratelimiter.UserWrite("interaction:favorite"), h.Favorite)
	rg.DELETE("/videos/:id/favorite", auth, ratelimiter.UserWrite("interaction:unfavorite"), h.Unfavorite)
	// 给视频发评论
	rg.POST("/videos/:id/comments", auth, ratelimiter.UserWrite("interaction:add_comment"), h.AddComment)
	// 关注某人
	rg.POST("/users/:id/follow", auth, ratelimiter.UserWrite("interaction:follow"), h.Follow)
	// 取关某人
	rg.DELETE("/users/:id/follow", auth, ratelimiter.UserWrite("interaction:unfollow"), h.Unfollow)
	// 公开部分
	// 获取视频评论分页数据
	rg.GET("/videos/:id/comments", ratelimiter.PublicRead("interaction:video_comments"), h.ListComments)

}

// 点赞
func (h *InteractionHandler) Like(c *gin.Context) {
	// 从请求体中拿出用户id
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "操作需要登录")
		return
	}
	// 解析路径参数中的视频id
	videoID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "视频id无效")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), interactionRequestTimeout)
	defer cancel()
	count, err := h.svc.LikeVideo(ctx, userID, videoID)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, LikeResponse{Liked: true, LikeCount: count})
}

// 取消点赞
func (h *InteractionHandler) Unlike(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "操作需要登录")
		return
	}
	videoID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "视频id无效")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), interactionRequestTimeout)
	defer cancel()
	count, err := h.svc.UnlikeVideo(ctx, userID, videoID)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, LikeResponse{Liked: false, LikeCount: count})
}

// Favorite 收藏视频，返回当前收藏总数。
func (h *InteractionHandler) Favorite(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "操作需要登录")
		return
	}
	videoID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "视频id无效")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), interactionRequestTimeout)
	defer cancel()
	count, err := h.svc.FavoriteVideo(ctx, userID, videoID)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, FavoriteResponse{Favorited: true, FavoriteCount: count})
}

// Unfavorite 取消收藏，返回当前收藏总数。
func (h *InteractionHandler) Unfavorite(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "操作需要登录")
		return
	}
	videoID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "视频id无效")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), interactionRequestTimeout)
	defer cancel()
	count, err := h.svc.UnfavoriteVideo(ctx, userID, videoID)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, FavoriteResponse{Favorited: false, FavoriteCount: count})
}

// 关注
func (h *InteractionHandler) Follow(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "操作需要登录")
		return
	}
	// 解析路径参数中的被关注者id，注意区分上面的点赞哦
	followeeID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "用户id无效")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), interactionRequestTimeout)
	defer cancel()
	if err := h.svc.Follow(ctx, userID, followeeID); err != nil {
		h.respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// 取关
func (h *InteractionHandler) Unfollow(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "操作需要登录")
		return
	}
	followeeID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "用户id无效")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), interactionRequestTimeout)
	defer cancel()
	if err := h.svc.Unfollow(ctx, userID, followeeID); err != nil {
		h.respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// 给指定视频插入一条评论，视频id同样是路径参数提供
func (h *InteractionHandler) AddComment(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "操作需要登录")
		return
	}
	// 解析路径参数中的目标视频id
	videoID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "视频id无效")
		return
	}
	var req CommentRequest
	// 绑定到Comment请求体
	if err := c.ShouldBindJSON(&req); err != nil {
		web.WriteError(c, http.StatusBadRequest, "无效请求: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), interactionRequestTimeout)
	defer cancel()
	comment, err := h.svc.AddComment(ctx, userID, videoID, req.Content)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, NewCommentResponse(comment))
}

// 获取一页评论，公开，不需要鉴权
func (h *InteractionHandler) ListComments(c *gin.Context) {
	// 解析路径参数中的目标视频id
	videoID, ok := parseID(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "invalid video id")
		return
	}
	// 游标和分页由URL中的查询参数提供
	cursor, _ := strconv.ParseInt(c.Query("cursor"), 10, 64)
	limit, _ := strconv.Atoi(c.Query("limit"))
	ctx, cancel := context.WithTimeout(c.Request.Context(), interactionRequestTimeout)
	defer cancel()
	// 拿到一页业务评论分页形状的数据
	page, err := h.svc.ListComments(ctx, videoID, cursor, limit)
	if err != nil {
		h.respondError(c, err)
		return
	}
	// 准备评论对外视图切片
	resp := make([]CommentResponse, 0, len(page.Items))
	// 遍历业务评论分页里的评论，依次转为视图
	for i := range page.Items {
		resp = append(resp, NewCommentResponse(&page.Items[i]))
	}
	// 构造评论分页响应体并返回响应
	c.JSON(http.StatusOK, CommentPageResponse{
		Comments:   resp,
		NextCursor: page.NextCursor,
		HasMore:    page.HasMore,
	})
}

// 社交行为的领域错误 → HTTP 状态翻译
func (h *InteractionHandler) respondError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrVideoNotFound):
		web.WriteError(c, http.StatusNotFound, "视频不处于发布状态")
	case errors.Is(err, domain.ErrUserNotFound):
		web.WriteError(c, http.StatusNotFound, "用户不存在")
	case errors.Is(err, domain.ErrFollowSelf):
		web.WriteError(c, http.StatusBadRequest, "不能关注自己")
	default:
		// 其他错误记日志，响应码统一500
		slog.Error("内部错误", "error", err)
		web.WriteError(c, http.StatusInternalServerError, "内部错误")
	}
}
