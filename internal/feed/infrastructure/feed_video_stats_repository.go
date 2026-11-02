package infrastructure

import (
	"MiniTube/internal/feed/domain"
	"context"
	"fmt"
	"strconv"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// FeedVideoStatsRepository 为三条 Feed 流统一读取 MySQL 互动统计和 Redis 浏览量。
type FeedVideoStatsRepository struct {
	db  *gorm.DB
	rdb *redis.Client
}

// NewFeedVideoStatsRepository 创建三种 Feed 流共用的统计仓储。
func NewFeedVideoStatsRepository(db *gorm.DB, rdb *redis.Client) *FeedVideoStatsRepository {
	return &FeedVideoStatsRepository{db: db, rdb: rdb}
}

// viewKey 由视频播放流程维护；Feed 只读取该 ZSet 中的视频浏览量。
const viewKey = "videos:views"

type videoCountRow struct {
	VideoID    int64 `gorm:"column:video_id"`
	TotalCount int64 `gorm:"column:total_count"`
}

// EngagementCounts 用两次分组查询批量统计点赞和评论，避免逐视频查询或 JOIN 后计数相乘。
func (r *FeedVideoStatsRepository) EngagementCounts(ctx context.Context, videoIDs []int64) (map[int64]domain.FeedVideoEngagement, error) {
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
		return nil, fmt.Errorf("批量统计 Feed 视频点赞数: %w", err)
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
		return nil, fmt.Errorf("批量统计 Feed 视频评论数: %w", err)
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
		return nil, fmt.Errorf("批量读取用户 %d 的 Feed 点赞状态: %w", userID, err)
	}
	for _, id := range ids {
		// 给哈希表里被用户喜欢的视频赋个值，这样尝试用视频id去取的时候就能区分出到底命没命中
		liked[id] = struct{}{}
	}
	return liked, nil
}

// ViewCounts 通过 Redis pipeline 批量读取浏览量；没有记录的视频按 0 返回。
func (r *FeedVideoStatsRepository) ViewCounts(ctx context.Context, videoIDs []int64) (map[int64]int64, error) {
	// 1. 空 ID 列表直接返回空结果，避免发送无效 Redis 命令。
	counts := make(map[int64]int64, len(videoIDs))
	if len(videoIDs) == 0 {
		return counts, nil
	}

	// 2. 将多个 ZSCORE 命令放入同一 pipeline，减少 Redis 网络往返。
	pipe := r.rdb.Pipeline()
	commands := make([]*redis.FloatCmd, len(videoIDs))
	for i, videoID := range videoIDs {
		commands[i] = pipe.ZScore(ctx, viewKey, strconv.FormatInt(videoID, 10))
	}
	if _, err := pipe.Exec(ctx); err != nil && err != redis.Nil {
		return nil, fmt.Errorf("批量读取 Feed 视频浏览量: %w", err)
	}

	// 3. 汇总每条命令结果；ZSet 中未出现的视频按零浏览量处理。
	for i, videoID := range videoIDs {
		count, err := commands[i].Result()
		if err == redis.Nil {
			counts[videoID] = 0
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("读取视频 %d 的浏览量: %w", videoID, err)
		}
		counts[videoID] = int64(count)
	}
	return counts, nil
}

var _ domain.FeedVideoStatsStore = (*FeedVideoStatsRepository)(nil)
