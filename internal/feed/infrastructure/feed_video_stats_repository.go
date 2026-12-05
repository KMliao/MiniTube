package infrastructure

import (
	"MiniTube/internal/feed/domain"
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

// FeedVideoStatsRepository 读取视频互动读模型。
// video_stats 提供当前总数，video_likes/video_favorites 提供当前用户状态；
// 旧的 videos:views ZSet 只在 scheduler 启动时做一次迁移，不再作为线上读源。
type FeedVideoStatsRepository struct {
	db  *gorm.DB
	rdb *redis.Client
}

func NewFeedVideoStatsRepository(db *gorm.DB, rdb *redis.Client) *FeedVideoStatsRepository {
	return &FeedVideoStatsRepository{db: db, rdb: rdb}
}

const viewKey = "videos:views"

type videoCountRow struct {
	VideoID       int64 `gorm:"column:video_id"`
	LikeCount     int64 `gorm:"column:like_count"`
	FavoriteCount int64 `gorm:"column:favorite_count"`
	CommentCount  int64 `gorm:"column:comment_count"`
	ViewCount     int64 `gorm:"column:view_count"`
}

// EngagementCounts 一次读取一页视频的当前互动总数；缺失行按 0 处理。
func (r *FeedVideoStatsRepository) EngagementCounts(ctx context.Context, videoIDs []int64) (map[int64]domain.FeedVideoEngagement, error) {
	stats := make(map[int64]domain.FeedVideoEngagement, len(videoIDs))
	if len(videoIDs) == 0 {
		return stats, nil
	}
	for _, id := range videoIDs {
		stats[id] = domain.FeedVideoEngagement{}
	}

	var rows []videoCountRow
	if err := r.db.WithContext(ctx).
		Table("video_stats").
		Select("video_id, like_count, favorite_count, comment_count").
		Where("video_id IN ?", videoIDs).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("批量读取视频互动统计: %w", err)
	}
	for _, row := range rows {
		stats[row.VideoID] = domain.FeedVideoEngagement{
			LikeCount:     row.LikeCount,
			FavoriteCount: row.FavoriteCount,
			CommentCount:  row.CommentCount,
		}
	}
	return stats, nil
}

// ViewCounts 从当前统计表读取浏览量；旧 Redis 数据由 BackfillViewCounts 迁移。
func (r *FeedVideoStatsRepository) ViewCounts(ctx context.Context, videoIDs []int64) (map[int64]int64, error) {
	counts := make(map[int64]int64, len(videoIDs))
	if len(videoIDs) == 0 {
		return counts, nil
	}
	for _, id := range videoIDs {
		counts[id] = 0
	}

	var rows []videoCountRow
	if err := r.db.WithContext(ctx).
		Table("video_stats").
		Select("video_id, view_count").
		Where("video_id IN ?", videoIDs).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("批量读取视频浏览量: %w", err)
	}
	for _, row := range rows {
		counts[row.VideoID] = row.ViewCount
	}
	return counts, nil
}

// LikedVideoIDs 返回当前用户在本页视频中点过赞的 ID 集合。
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
		return nil, fmt.Errorf("批量读取用户 %d 的点赞状态: %w", userID, err)
	}
	for _, id := range ids {
		liked[id] = struct{}{}
	}
	return liked, nil
}

// FavoritedVideoIDs 返回当前用户在本页视频中收藏过的 ID 集合。
func (r *FeedVideoStatsRepository) FavoritedVideoIDs(ctx context.Context, userID int64, videoIDs []int64) (map[int64]struct{}, error) {
	favorited := make(map[int64]struct{}, len(videoIDs))
	if len(videoIDs) == 0 {
		return favorited, nil
	}
	var ids []int64
	if err := r.db.WithContext(ctx).
		Table("video_favorites").
		Select("video_id").
		Where("user_id = ? AND video_id IN ?", userID, videoIDs).
		Scan(&ids).Error; err != nil {
		return nil, fmt.Errorf("批量读取用户 %d 的收藏状态: %w", userID, err)
	}
	for _, id := range ids {
		favorited[id] = struct{}{}
	}
	return favorited, nil
}

// BackfillViewCounts 将旧 videos:views ZSet 的总量一次性累加到 MySQL。
// 新代码不再写 ZSet，因此“旧总量 + MySQL 新播放量”不会重复。
//
// 迁移标记先作为 10 分钟租约写入；成功后才改成永久 done。
// 如果中途失败会释放租约，下次启动可以重试，避免“标记已写但数据只迁移了一半”。
func (r *FeedVideoStatsRepository) BackfillViewCounts(ctx context.Context) error {
	if r.rdb == nil {
		return nil
	}
	const migrationKey = "videos:views:mysql-backfill-v1"
	ok, err := r.rdb.SetNX(ctx, migrationKey, "running", 10*time.Minute).Result()
	if err != nil {
		return fmt.Errorf("检查浏览量迁移标记: %w", err)
	}
	if !ok {
		return nil
	}

	entries, err := r.rdb.ZRangeWithScores(ctx, viewKey, 0, -1).Result()
	if err != nil {
		_ = r.rdb.Del(ctx, migrationKey).Err()
		return fmt.Errorf("读取旧浏览量 ZSet: %w", err)
	}

	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, entry := range entries {
			member, ok := entry.Member.(string)
			if !ok {
				continue
			}
			videoID, err := strconv.ParseInt(member, 10, 64)
			if err != nil || videoID <= 0 || entry.Score <= 0 {
				continue
			}
			if err := tx.Exec(`
				INSERT INTO video_stats (video_id, view_count)
				VALUES (?, ?)
				ON DUPLICATE KEY UPDATE view_count = view_count + VALUES(view_count)`,
				videoID, int64(entry.Score)).Error; err != nil {
				return fmt.Errorf("迁移视频%d旧浏览量: %w", videoID, err)
			}
		}
		return nil
	})
	if err != nil {
		_ = r.rdb.Del(ctx, migrationKey).Err()
		return err
	}
	if err := r.rdb.Set(ctx, migrationKey, "done", 0).Err(); err != nil {
		return fmt.Errorf("标记浏览量迁移完成: %w", err)
	}
	return nil
}

var _ domain.FeedVideoStatsStore = (*FeedVideoStatsRepository)(nil)
