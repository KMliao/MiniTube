package infrastructure

import (
	"MiniTube/internal/feed/domain"
	"context"
	"fmt"

	"gorm.io/gorm"
)

// FollowingFeedRepository 实现关注流查询，并组合 Feed 共用的统计读取能力。
type FollowingFeedRepository struct {
	db *gorm.DB
}

// NewFollowingFeedRepository 创建关注流仓储。
func NewFollowingFeedRepository(db *gorm.DB) *FollowingFeedRepository {
	return &FollowingFeedRepository{db: db}
}

// ListFollowing 按视频 ID 游标读取当前用户关注对象发布的 ready 视频。
// 流程：关联关注关系 -> 筛选用户及视频状态 -> 应用游标并多取一条判断是否还有下一页。
func (r *FollowingFeedRepository) ListFollowing(ctx context.Context, followerID int64, cursor int64, limit int) ([]domain.FeedVideo, error) {
	// 1. 查询关注对象的视频，并只选择 Feed 响应需要的字段。
	var videos []domain.FeedVideo
	query := r.db.WithContext(ctx).
		Table("videos AS v").
		Select("v.id, v.user_id, v.title, v.description, v.status, v.created_at, v.updated_at").
		Joins("JOIN follows AS f ON v.user_id = f.followee_id").
		Where("f.follower_id = ?", followerID).
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Order("v.id DESC").
		Limit(limit + 1)

	// 2. 后续页只取游标之前的视频；首屏不添加 ID 条件。
	if cursor > 0 {
		query = query.Where("v.id < ?", cursor)
	}
	if err := query.Scan(&videos).Error; err != nil {
		return nil, fmt.Errorf("获取用户 %d 的关注流视频: %w", followerID, err)
	}
	return videos, nil
}

var _ domain.FollowingFeedRepository = (*FollowingFeedRepository)(nil)
