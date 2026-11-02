package infrastructure

import (
	"MiniTube/internal/feed/domain"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

const (
	hotFeedKey                = "feed:hot"
	hotStatsSnapshotVersion   = 1
	hotRankingMemberIDPadding = 20
)

// HotFeedRepository 在一个实现中组合热榜所需的 MySQL、Redis 和共享统计能力。
type HotFeedRepository struct {
	db  *gorm.DB
	rdb *redis.Client
	key string
}

// NewHotFeedRepository 创建热榜仓储。
func NewHotFeedRepository(db *gorm.DB, rdb *redis.Client) *HotFeedRepository {
	return &HotFeedRepository{db: db, rdb: rdb, key: hotFeedKey}
}

// hotRankingOrderID 将视频 ID 补为定长字符串，使同分排序与视频 ID 数值顺序一致。
func hotRankingOrderID(videoID int64) string {
	return fmt.Sprintf("%0*d", hotRankingMemberIDPadding, videoID)
}

// RecentPublished 查询热榜时间窗口内的 ready 候选视频基础信息。
func (r *HotFeedRepository) RecentPublished(ctx context.Context, since time.Time, limit int) ([]domain.HotCandidate, error) {
	var candidates []domain.HotCandidate
	err := r.db.WithContext(ctx).
		Table("videos AS v").
		Select("v.id AS video_id, v.created_at AS published_at").
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Where("v.created_at >= ?", since).
		Order("v.id DESC").
		Limit(limit).
		Scan(&candidates).Error
	if err != nil {
		return nil, fmt.Errorf("查询热榜候选视频: %w", err)
	}
	return candidates, nil
}

// VideosByIDs 按 ID 批量回填热榜视频资料，并再次确认视频仍处于 ready 状态。
func (r *HotFeedRepository) VideosByIDs(ctx context.Context, videoIDs []int64) ([]domain.FeedVideo, error) {
	if len(videoIDs) == 0 {
		return nil, nil
	}

	var videos []domain.FeedVideo
	err := r.db.WithContext(ctx).
		Table("videos AS v").
		Select("v.id, v.user_id, v.title, v.description, v.status, v.created_at, v.updated_at").
		Where("v.id IN ?", videoIDs).
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Scan(&videos).Error
	if err != nil {
		return nil, fmt.Errorf("热榜按视频 ID 回填 Feed 视频: %w", err)
	}
	return videos, nil
}

// hotRankingMember 将榜单排序 ID 与当次算分使用的互动快照一起保存到 ZSet member。
type hotRankingMember struct {
	SnapshotVersion int    `json:"snapshot_version"`
	OrderID         string `json:"order_id"`
	VideoID         int64  `json:"video_id"`
	LikeCount       int64  `json:"like_count"`
	CommentCount    int64  `json:"comment_count"`
	ViewCount       int64  `json:"view_count"`
}

func encodeHotRankingMember(entry domain.HotRankingEntry) (string, error) {
	member, err := json.Marshal(hotRankingMember{
		SnapshotVersion: hotStatsSnapshotVersion,
		OrderID:         hotRankingOrderID(entry.VideoID),
		VideoID:         entry.VideoID,
		LikeCount:       entry.LikeCount,
		CommentCount:    entry.CommentCount,
		ViewCount:       entry.ViewCount,
	})
	if err != nil {
		return "", fmt.Errorf("序列化热榜 member: %w", err)
	}
	return string(member), nil
}

func decodeHotRankingMember(member string) (domain.HotRankingEntry, error) {
	var raw hotRankingMember
	if err := json.Unmarshal([]byte(member), &raw); err != nil {
		return domain.HotRankingEntry{}, fmt.Errorf("解析热榜 member: %w", domain.ErrInvalidCursor)
	}
	if raw.SnapshotVersion != hotStatsSnapshotVersion {
		return domain.HotRankingEntry{}, fmt.Errorf("热榜 member 统计快照版本不支持: %w", domain.ErrInvalidCursor)
	}
	if raw.VideoID <= 0 || raw.OrderID != hotRankingOrderID(raw.VideoID) {
		return domain.HotRankingEntry{}, fmt.Errorf("热榜 member 视频 ID 不合法: %w", domain.ErrInvalidCursor)
	}
	return domain.HotRankingEntry{
		VideoID:      raw.VideoID,
		LikeCount:    raw.LikeCount,
		CommentCount: raw.CommentCount,
		ViewCount:    raw.ViewCount,
	}, nil
}

// Rebuild 用临时 ZSet 完整写入新榜，再通过 Redis RENAME 原子替换当前榜单。
func (r *HotFeedRepository) Rebuild(ctx context.Context, entries []domain.HotRankingEntry) error {
	buildingKey := r.key + ":building"
	if len(entries) == 0 {
		if err := r.rdb.Del(ctx, r.key).Err(); err != nil {
			return fmt.Errorf("清空热榜: %w", err)
		}
		return nil
	}

	// 1. 清理上次失败可能遗留的临时榜，并批量写入本次处理完成的榜单。
	pipe := r.rdb.Pipeline()
	pipe.Del(ctx, buildingKey)
	for _, entry := range entries {
		member, err := encodeHotRankingMember(entry)
		if err != nil {
			return err
		}
		pipe.ZAdd(ctx, buildingKey, redis.Z{Score: entry.Score, Member: member})
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("写入热榜临时数据: %w", err)
	}

	// 2. 单条 RENAME 命令原子替换正式榜，读请求不会看到只写了一部分的新榜。
	if err := r.rdb.Rename(ctx, buildingKey, r.key).Err(); err != nil {
		return fmt.Errorf("发布热榜: %w", err)
	}
	return nil
}

// Top 按热榜排序读取所有排名及其算分时保存的互动快照。
func (r *HotFeedRepository) Top(ctx context.Context) ([]domain.HotRankingEntry, error) {
	zsetEntries, err := r.rdb.ZRevRangeWithScores(ctx, r.key, 0, -1).Result()
	if err != nil {
		return nil, fmt.Errorf("读取热榜: %w", err)
	}

	entries := make([]domain.HotRankingEntry, 0, len(zsetEntries))
	for _, zsetEntry := range zsetEntries {
		member, ok := zsetEntry.Member.(string)
		if !ok {
			return nil, fmt.Errorf("热榜 member 不是字符串")
		}
		entry, err := decodeHotRankingMember(member)
		if err != nil {
			return nil, err
		}
		entry.Score = zsetEntry.Score
		entries = append(entries, entry)
	}
	return entries, nil
}

var _ domain.HotFeedRepository = (*HotFeedRepository)(nil)
