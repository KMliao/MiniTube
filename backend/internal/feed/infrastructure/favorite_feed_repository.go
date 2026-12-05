package infrastructure

import (
	"MiniTube/internal/feed/domain"
	"context"
	"fmt"

	"gorm.io/gorm"
)

// FavoriteFeedRepository 读取用户收藏的视频。
// 游标使用 video_favorites.id，保证按“收藏时间”稳定翻页。
type FavoriteFeedRepository struct {
	db *gorm.DB
}

func NewFavoriteFeedRepository(db *gorm.DB) *FavoriteFeedRepository {
	return &FavoriteFeedRepository{db: db}
}

// ListFavorites 返回收藏列表的一页，多取一条供 application 判断 HasMore。
func (r *FavoriteFeedRepository) ListFavorites(ctx context.Context, userID int64, cursor int64, limit int) ([]domain.FeedVideo, error) {
	var videos []domain.FeedVideo
	query := r.db.WithContext(ctx).
		Table("video_favorites AS f").
		Select(`f.id AS favorite_id, v.id, v.user_id, v.title, v.description,
			v.status, v.created_at, v.updated_at`).
		Joins("JOIN videos AS v ON v.id = f.video_id").
		Where("f.user_id = ?", userID).
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Order("f.id DESC").
		Limit(limit + 1)
	if cursor > 0 {
		query = query.Where("f.id < ?", cursor)
	}
	if err := query.Scan(&videos).Error; err != nil {
		return nil, fmt.Errorf("获取用户 %d 的收藏视频: %w", userID, err)
	}
	return videos, nil
}

var _ domain.FavoriteFeedRepository = (*FavoriteFeedRepository)(nil)
