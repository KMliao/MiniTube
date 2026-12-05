package http

import (
	"MiniTube/internal/feed/domain"
	"time"
)

// feed流只有响应体，不需要请求体

// feedvideo视频载体的对外视图，关注流、收藏流、热榜和推荐流共用。
type FeedVideoResponse struct {
	ID          int64     `json:"id"`
	UserID      int64     `json:"user_id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	// 无论是否登录都返回点赞/收藏状态；匿名请求固定为 false。
	LikedByMe     bool  `json:"liked_by_me"`
	FavoritedByMe bool  `json:"favorited_by_me"`
	LikeCount     int64 `json:"like_count"`
	FavoriteCount int64 `json:"favorite_count"`
	CommentCount  int64 `json:"comment_count"`
	ViewCount     int64 `json:"view_count"`
}

// FeedVideo转对外视图
func NewFeedVideoResponse(v domain.FeedVideo) FeedVideoResponse {
	return FeedVideoResponse{
		ID:            v.ID,
		UserID:        v.UserID,
		Title:         v.Title,
		Description:   v.Description,
		Status:        v.Status,
		CreatedAt:     v.CreatedAt,
		UpdatedAt:     v.UpdatedAt,
		LikedByMe:     v.LikedByMe,
		FavoritedByMe: v.FavoritedByMe,
		LikeCount:     v.LikeCount,
		FavoriteCount: v.FavoriteCount,
		CommentCount:  v.CommentCount,
		ViewCount:     v.ViewCount,
	}
}

// 批量FeedVideo转对外视图
func NewFeedVideoResponses(items []domain.FeedVideo) []FeedVideoResponse {
	out := make([]FeedVideoResponse, 0, len(items))
	for i := range items {
		out = append(out, NewFeedVideoResponse(items[i]))
	}
	return out
}

// 关注流响应
// 支持分页
type FollowingFeedResponse struct {
	// 视频以FeedVideoResponse形式提供
	Feed       []FeedVideoResponse `json:"feed"`
	NextCursor int64               `json:"next_cursor"`
	HasMore    bool                `json:"has_more"`
}

// Hot流热榜中单个视频的响应
type HotFeedItemResponse struct {
	Video FeedVideoResponse `json:"video"`
	// 分数返回给前端，便于展示/排序
	Score float64 `json:"score"`
}

// Hot流整个榜单所有视频的响应。
// Board 区分实时/日榜/周榜，WindowStart/WindowEnd 让前端能展示榜单口径。
type HotFeedResponse struct {
	Feed        []HotFeedItemResponse `json:"feed"`
	Board       string                `json:"board"`
	WindowStart time.Time             `json:"window_start"`
	WindowEnd   time.Time             `json:"window_end"`
}

// 推荐流单条响应。
// Reasons返回这条视频命中的推荐信号，比如关注作者、点赞过作者、内容较新。
type RecommendItemResponse struct {
	Video   FeedVideoResponse `json:"video"`
	Score   float64           `json:"score"`
	Reasons []string          `json:"reasons"`
}

// 推荐流整页响应。
// NextCursor承载推荐会话ID和偏移量；只要客户端持续传回它，就翻同一份不重复榜单。
type RecommendFeedResponse struct {
	Feed       []RecommendItemResponse `json:"feed"`
	NextCursor string                  `json:"next_cursor"`
	HasMore    bool                    `json:"has_more"`
}
