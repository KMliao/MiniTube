package infrastructure

import (
	"MiniTube/internal/feed/domain"
	"context"
	"fmt"

	"gorm.io/gorm"
)

// FeedVideoStatsRepository 批量读取 Feed 展示所需的互动统计和当前用户点赞状态。
type FeedVideoStatsRepository struct {
	db *gorm.DB
}

func NewFeedVideoStatsRepository(db *gorm.DB) *FeedVideoStatsRepository {
	return &FeedVideoStatsRepository{db: db}
}

type videoCountRow struct {
	VideoID    int64 `gorm:"column:video_id"`
	TotalCount int64 `gorm:"column:total_count"`
}

// Engagement 用两次分组查询批量统计点赞和评论，避免逐视频查询，也避免直接 JOIN 导致计数相乘。
func (r *FeedVideoStatsRepository) Engagement(ctx context.Context, videoIDs []int64) (map[int64]domain.FeedVideoEngagement, error) {
	stats := make(map[int64]domain.FeedVideoEngagement, len(videoIDs))
	if len(videoIDs) == 0 {
		return stats, nil
	}
	for _, id := range videoIDs {
		stats[id] = domain.FeedVideoEngagement{}
	}

	var likes []videoCountRow
	if err := r.db.WithContext(ctx).
		Table("video_likes").
		Select("video_id, COUNT(*) AS total_count").
		Where("video_id IN ?", videoIDs).
		Group("video_id").
		Scan(&likes).Error; err != nil {
		return nil, fmt.Errorf("批量统计Feed视频点赞数: %w", err)
	}
	for _, row := range likes {
		value := stats[row.VideoID]
		value.LikeCount = row.TotalCount
		stats[row.VideoID] = value
	}

	var comments []videoCountRow
	if err := r.db.WithContext(ctx).
		Table("comments").
		Select("video_id, COUNT(*) AS total_count").
		Where("video_id IN ?", videoIDs).
		Group("video_id").
		Scan(&comments).Error; err != nil {
		return nil, fmt.Errorf("批量统计Feed视频评论数: %w", err)
	}
	for _, row := range comments {
		value := stats[row.VideoID]
		value.CommentCount = row.TotalCount
		stats[row.VideoID] = value
	}
	return stats, nil
}

// LikedVideoIDs 一次查询当前用户在本页视频中点过赞的 ID，未命中的视频会由 application 补为 false。
func (r *FeedVideoStatsRepository) LikedVideoIDs(ctx context.Context, userID int64, videoIDs []int64) (map[int64]struct{}, error) {
	liked := make(map[int64]struct{}, len(videoIDs))
	if len(videoIDs) == 0 {
		return liked, nil
	}

	var ids []int64
	if err := r.db.WithContext(ctx).
		Table("video_likes").
		Select("video_id").
		Where("user_id = ? AND video_id IN ?", userID, videoIDs).
		Scan(&ids).Error; err != nil {
		return nil, fmt.Errorf("批量读取用户%d的Feed点赞状态: %w", userID, err)
	}
	for _, id := range ids {
		liked[id] = struct{}{}
	}
	return liked, nil
}

var _ domain.FeedVideoStatsStore = (*FeedVideoStatsRepository)(nil)
