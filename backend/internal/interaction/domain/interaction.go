package domain

import (
	"context"
	"errors"
	"time"
)

// 将社交行为抽象出一个业务层来
// 包含点赞/收藏/评论/关注
// 只有评论有实体,因为需要被get到以对外展示,点赞/收藏/关注这种表示某种关系的可以不要实体

// 社交领域错误
var (
	// 点赞/评论时
	// 跟Video那边的有点细微差别，这边的主要指不处于发布状态
	ErrVideoNotFound = errors.New("视频不可见")
	// 关注时
	ErrUserNotFound = errors.New("被关注者不存在")
	// 关注时
	ErrFollowSelf = errors.New("不能关注自己")
)

// 评论实体
type Comment struct {
	ID      int64 `gorm:"primaryKey;autoIncrement;index:idx_comments_video_cursor,priority:2"`
	VideoID int64 `gorm:"not null;index:idx_comments_video_cursor,priority:1;index:idx_comments_user_video,priority:2"`
	// user_id 与 video_id 的复合索引支持推荐流查询用户评论过哪些作者的视频。
	UserID    int64  `gorm:"not null;index:idx_comments_user_video,priority:1"`
	Content   string `gorm:"size:255;not null"`
	CreatedAt time.Time
}

// 同 User/Video，gorm显式指定表名
func (Comment) TableName() string { return "comments" }

// infra接口
type InteractionRepository interface {
	// 点赞
	InsertLike(ctx context.Context, userID, videoID int64) error
	// 取消赞
	DeleteLike(ctx context.Context, userID, videoID int64) error
	// 统计一个视频的点赞数
	CountLikes(ctx context.Context, videoID int64) (int64, error)
	// 收藏
	InsertFavorite(ctx context.Context, userID, videoID int64) error
	// 取消收藏
	DeleteFavorite(ctx context.Context, userID, videoID int64) error
	// 统计一个视频的收藏数
	CountFavorites(ctx context.Context, videoID int64) (int64, error)
	// 插入一条评论，用户id和视频id在comment实体内部了，所以不用传
	InsertComment(ctx context.Context, c *Comment) error
	// 返回一页评论，多取一条用于设置hasmore
	ListComments(ctx context.Context, videoID int64, cursor int64, limit int) ([]Comment, error)
	// 关注
	InsertFollow(ctx context.Context, followerID, followeeID int64) error
	// 取关
	DeleteFollow(ctx context.Context, followerID, followeeID int64) error
}

// 多一个ExternalGate接口，用于声明社交行为所需要的其他业务层的最小能力
// 这里是确认视频处在发布状态和确认用户存在，分别由Video和User提供
type ExternalGate interface {
	// 点赞和评论时用
	EnsureVideoVisible(ctx context.Context, videoID int64) error
	// 关注时用
	EnsureUserExists(ctx context.Context, userID int64) error
}

// FollowFeedBackfiller 用于维护关注关系变化后的推模型收件箱。
type FollowFeedBackfiller interface {
	BackfillFollow(ctx context.Context, followerID, followeeID int64) error
	BackfillAuthorInboxes(ctx context.Context, authorID int64) error
}
