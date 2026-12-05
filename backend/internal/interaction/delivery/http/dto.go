package http

import (
	"MiniTube/internal/interaction/domain"
	"time"
)

// 社交行为请求/响应体
// 复习一下，统一的错误写出包括中间件停止调用在platform/web的response中
// 从请求体中读取用户id的方法在platform/web的auth中

// 评论需要请求体搭载评论内容
type CommentRequest struct {
	Content string `json:"content" binding:"required,max=200"`
}

// 点赞不需要请求体，直接从路径中解析视频id + 从中间件中拿用户id
type LikeResponse struct {
	Liked     bool  `json:"liked"`
	LikeCount int64 `json:"like_count"`
}

// 收藏与点赞类似，没有请求体。
type FavoriteResponse struct {
	Favorited     bool  `json:"favorited"`
	FavoriteCount int64 `json:"favorite_count"`
}

// 评论的对外视图
type CommentResponse struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

func NewCommentResponse(c *domain.Comment) CommentResponse {
	return CommentResponse{
		ID:        c.ID,
		UserID:    c.UserID,
		Content:   c.Content,
		CreatedAt: c.CreatedAt,
	}
}

// 一页评论的响应体
// 评论分页是不需要请求体的，游标和limit由URL中的查询参数提供，视频id由URL中的路径参数提供
// 只需要响应体即可，内部有评论对外视图切片
type CommentPageResponse struct {
	Comments   []CommentResponse `json:"comments"`
	NextCursor int64             `json:"next_cursor"`
	HasMore    bool              `json:"has_more"`
}
