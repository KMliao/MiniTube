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
	// 榜单 key 形如 feed:hot:realtime、feed:hot:daily:2026-12-05、
	// feed:hot:weekly:2026-W49。board 由 application 生成，infra 只负责加前缀。
	hotFeedKeyPrefix          = "feed:hot:"
	hotStatsSnapshotVersion   = 2
	hotRankingMemberIDPadding = 20
)

// HotFeedRepository 负责热榜候选查询和 Redis 排名快照。
type HotFeedRepository struct {
	db        *gorm.DB
	rdb       *redis.Client
	keyPrefix string
}

func NewHotFeedRepository(db *gorm.DB, rdb *redis.Client) *HotFeedRepository {
	return &HotFeedRepository{db: db, rdb: rdb, keyPrefix: hotFeedKeyPrefix}
}

// ListPublishedCandidates 用于滚动热榜：视频必须 ready 且在发布时间窗口内。
// 统计只聚合 [statStartDate, statEndDate] 的自然日，避免把生命周期数据混进窗口榜。
func (r *HotFeedRepository) ListPublishedCandidates(ctx context.Context, publishedSince time.Time, statStartDate, statEndDate string, limit int) ([]domain.HotCandidate, error) {
	var candidates []domain.HotCandidate
	err := r.db.WithContext(ctx).
		Table("videos AS v").
		Select(`
			v.id AS video_id,
			COALESCE(v.published_at, v.created_at) AS published_at,
			COALESCE(SUM(d.view_count), 0) AS view_count,
			COALESCE(SUM(d.like_add_count - d.like_remove_count), 0) AS like_count,
			COALESCE(SUM(d.favorite_add_count - d.favorite_remove_count), 0) AS favorite_count,
			COALESCE(SUM(d.comment_count), 0) AS comment_count`).
		Joins("LEFT JOIN video_daily_stats AS d ON d.video_id = v.id AND d.stat_date BETWEEN ? AND ?", statStartDate, statEndDate).
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Where("COALESCE(v.published_at, v.created_at) >= ?", publishedSince).
		Group("v.id, v.published_at, v.created_at").
		Order("v.id DESC").
		Limit(limit).
		Scan(&candidates).Error
	if err != nil {
		return nil, fmt.Errorf("查询滚动热榜候选: %w", err)
	}
	return candidates, nil
}

// ListEngagedCandidates 用于自然日/自然周榜：候选是窗口内产生过互动的 ready 视频。
// 先按一个近似活跃度排序截断候选，再由 application 用精确公式重新算分和排序。
func (r *HotFeedRepository) ListEngagedCandidates(ctx context.Context, statStartDate, statEndDate string, limit int) ([]domain.HotCandidate, error) {
	var candidates []domain.HotCandidate
	err := r.db.WithContext(ctx).
		Table("video_daily_stats AS d").
		Select(`
			v.id AS video_id,
			COALESCE(v.published_at, v.created_at) AS published_at,
			SUM(d.view_count) AS view_count,
			SUM(d.like_add_count - d.like_remove_count) AS like_count,
			SUM(d.favorite_add_count - d.favorite_remove_count) AS favorite_count,
			SUM(d.comment_count) AS comment_count`).
		Joins("JOIN videos AS v ON v.id = d.video_id").
		Where("d.stat_date BETWEEN ? AND ?", statStartDate, statEndDate).
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Group("v.id, v.published_at, v.created_at").
		Order(`
			SUM(d.view_count + 2*d.like_add_count + 5*d.comment_count + 3*d.favorite_add_count) DESC,
			v.id DESC`).
		Limit(limit).
		Scan(&candidates).Error
	if err != nil {
		return nil, fmt.Errorf("查询周期热榜候选: %w", err)
	}
	return candidates, nil
}

// VideosByIDs 按 ID 批量回填热榜视频资料，并再次确认视频仍处 ready。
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

func hotRankingOrderID(videoID int64) string {
	return fmt.Sprintf("%0*d", hotRankingMemberIDPadding, videoID)
}

// hotRankingMember 将排序 ID 与算分时的互动快照一起保存到 ZSet member。
type hotRankingMember struct {
	SnapshotVersion int    `json:"snapshot_version"`
	OrderID         string `json:"order_id"`
	VideoID         int64  `json:"video_id"`
	LikeCount       int64  `json:"like_count"`
	FavoriteCount   int64  `json:"favorite_count"`
	CommentCount    int64  `json:"comment_count"`
	ViewCount       int64  `json:"view_count"`
}

func encodeHotRankingMember(entry domain.HotRankingEntry) (string, error) {
	member, err := json.Marshal(hotRankingMember{
		SnapshotVersion: hotStatsSnapshotVersion,
		OrderID:         hotRankingOrderID(entry.VideoID),
		VideoID:         entry.VideoID,
		LikeCount:       entry.LikeCount,
		FavoriteCount:   entry.FavoriteCount,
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
		VideoID:       raw.VideoID,
		LikeCount:     raw.LikeCount,
		FavoriteCount: raw.FavoriteCount,
		CommentCount:  raw.CommentCount,
		ViewCount:     raw.ViewCount,
	}, nil
}

func (r *HotFeedRepository) key(board string) string {
	return r.keyPrefix + board
}

// Rebuild 用临时 ZSet 完整写入新榜，再通过 Redis RENAME 原子替换当前榜单。
func (r *HotFeedRepository) Rebuild(ctx context.Context, board string, entries []domain.HotRankingEntry) error {
	key := r.key(board)
	buildingKey := key + ":building"
	if len(entries) == 0 {
		if err := r.rdb.Del(ctx, key).Err(); err != nil {
			return fmt.Errorf("清空热榜 %s: %w", board, err)
		}
		return nil
	}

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
		return fmt.Errorf("写入热榜 %s 临时数据: %w", board, err)
	}
	if err := r.rdb.Rename(ctx, buildingKey, key).Err(); err != nil {
		return fmt.Errorf("发布热榜 %s: %w", board, err)
	}
	return nil
}

// Top 按榜单顺序读取全部排名及其算分时的互动快照。
func (r *HotFeedRepository) Top(ctx context.Context, board string) ([]domain.HotRankingEntry, error) {
	zsetEntries, err := r.rdb.ZRevRangeWithScores(ctx, r.key(board), 0, -1).Result()
	if err != nil {
		return nil, fmt.Errorf("读取热榜 %s: %w", board, err)
	}
	entries := make([]domain.HotRankingEntry, 0, len(zsetEntries))
	for _, zsetEntry := range zsetEntries {
		member, ok := zsetEntry.Member.(string)
		if !ok {
			return nil, fmt.Errorf("热榜 %s member 不是字符串", board)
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
