package http

import (
	"MiniTube/internal/feed/application"
	"MiniTube/internal/feed/domain"
	"MiniTube/internal/platform/web"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

// api的响应超时预算
const feedRequestTimeout = 3 * time.Second

type FeedHandler struct {
	svc *application.FeedService
}

func NewFeedHandler(svc *application.FeedService) *FeedHandler {
	return &FeedHandler{svc: svc}
}

// 从URL查询参数中解析分页的limit的工具函数
func parseLimit(c *gin.Context) (int, bool) {
	if raw := c.Query("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			return 0, false
		}
		return limit, true
	}
	return 0, true
}

// 错误 -> HTTP状态码
func (h *FeedHandler) respondError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidCursor):
		// 客户端传了看不懂的 cursor，重试前应该换参数
		web.WriteError(c, http.StatusBadRequest, "分页cursor无效")

	default:
		// Feed 是读路径，内部错误细节只进服务端日志，响应对外统一 500
		slog.Error("feed请求失败", "error", err)
		web.WriteError(c, http.StatusInternalServerError, "服务端内部错误")
	}
}

// 路由路径注册
func RegisterRoutes(rg *gin.RouterGroup, h *FeedHandler, auth, optionalAuth gin.HandlerFunc, ratelimiter *web.RateLimiter) {
	// Hot 流仍允许匿名访问；可选鉴权只用于提供登录用户的点赞状态。
	rg.GET("/hot", ratelimiter.PublicRead("feed:hot"), optionalAuth, h.Hot)
	// 关注流需要登录才能看
	rg.GET("/following", auth, ratelimiter.UserRead("feed:following"), h.Following)
	// 推荐流同样需要登录：兴趣信号依赖当前用户
	rg.GET("/recommend", auth, ratelimiter.UserRead("feed:recommend"), h.Recommend)
}

// api部分
// 1.关注流获取视频
func (h *FeedHandler) Following(c *gin.Context) {
	// 解析当前用户id
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "需要登录后操作")
		return
	}
	// 准备分页参数
	limit, ok := parseLimit(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "分页大小不合法")
		return
	}
	var cursor int64
	if raw := c.Query("cursor"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			web.WriteError(c, http.StatusBadRequest, "分页cursor不合法")
			return
		}
		cursor = v
	}
	// 派生超时上下文
	ctx, cancel := context.WithTimeout(c.Request.Context(), feedRequestTimeout)
	defer cancel()
	// 获取分页数据
	page, err := h.svc.Following(ctx, userID, cursor, limit)
	if err != nil {
		h.respondError(c, err)
		return
	}
	// 批量转FeedVideo视图，构造关注流分页响应返回
	c.JSON(http.StatusOK, FollowingFeedResponse{
		Feed:       NewFeedVideoResponses(page.Items),
		NextCursor: page.NextCursor,
		HasMore:    page.HasMore,
	})
}

// 2.获取Hot视频
func (h *FeedHandler) Hot(c *gin.Context) {
	var viewerID *int64
	if id, ok := web.UserIDFrom(c); ok {
		viewerID = &id
	}
	// 派生超时上下文
	ctx, cancel := context.WithTimeout(c.Request.Context(), feedRequestTimeout)
	defer cancel()
	// 获取热榜全部视频，HotItem形状
	items, err := h.svc.Hot(ctx, viewerID)
	if err != nil {
		h.respondError(c, err)
		return
	}
	responses := make([]HotFeedItemResponse, 0, len(items))
	for _, item := range items {
		responses = append(responses, HotFeedItemResponse{
			// 把HotItem里面的FeedVideo转成对外视图
			Video: NewFeedVideoResponse(item.Video),
			Score: item.Score,
		})
	}
	c.JSON(http.StatusOK, HotFeedResponse{Feed: responses})
}

// 3.获取可解释推荐流
func (h *FeedHandler) Recommend(c *gin.Context) {
	// 推荐信号和会话榜都属于当前登录用户
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "需要登录后操作")
		return
	}

	limit, ok := parseLimit(c)
	if !ok {
		web.WriteError(c, http.StatusBadRequest, "分页大小不合法")
		return
	}

	// 第一次请求不传cursor；后续把上一页返回的next_cursor原样带回来
	cursor := c.Query("cursor")

	ctx, cancel := context.WithTimeout(c.Request.Context(), feedRequestTimeout)
	defer cancel()
	page, err := h.svc.Recommend(ctx, userID, cursor, limit)
	if err != nil {
		h.respondError(c, err)
		return
	}

	responses := make([]RecommendItemResponse, 0, len(page.Items))
	for _, item := range page.Items {
		responses = append(responses, RecommendItemResponse{
			Video:   NewFeedVideoResponse(item.Video),
			Score:   item.Score,
			Reasons: item.Reasons,
		})
	}
	c.JSON(http.StatusOK, RecommendFeedResponse{
		Feed:       responses,
		NextCursor: page.NextCursor,
		HasMore:    page.HasMore,
	})
}
