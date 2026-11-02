package infrastructure

import (
	"MiniTube/internal/feed/domain"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

const (
	// 推荐会话使用固定前缀；旧格式 member 会由统计快照版本校验拒绝。
	recommendFeedPrefix = "feed:recommend:"
	// 会话在此时间内没有继续翻页时过期，客户端需要创建新会话。
	recommendFeedTTL = time.Hour
	// member 中的版本号用于拒绝缺少互动统计快照的旧格式数据。
	recommendStatsSnapshotVersion   = 1
	recommendRankingMemberIDPadding = 20
)

// RecommendFeedRepository 在一个实现中组合推荐流所需的 MySQL、Redis 和共享统计能力。
type RecommendFeedRepository struct {
	db  *gorm.DB
	rdb *redis.Client
}

// NewRecommendFeedRepository 创建推荐流仓储。
func NewRecommendFeedRepository(db *gorm.DB, rdb *redis.Client) *RecommendFeedRepository {
	return &RecommendFeedRepository{db: db, rdb: rdb}
}

// recommendRankingOrderID 将视频 ID 补为定长字符串，使同分排序与视频 ID 数值顺序一致。
func recommendRankingOrderID(videoID int64) string {
	return fmt.Sprintf("%0*d", recommendRankingMemberIDPadding, videoID)
}

// RecentPublished 查询推荐时间窗口内候选视频的 ID、作者和发布时间。
func (r *RecommendFeedRepository) RecentPublished(ctx context.Context, since time.Time, limit int) ([]domain.RecommendCandidate, error) {
	var candidates []domain.RecommendCandidate
	err := r.db.WithContext(ctx).
		Table("videos AS v").
		Select("v.id AS video_id, v.user_id AS user_id, v.created_at AS published_at").
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Where("v.created_at >= ?", since).
		Order("v.id DESC").
		Limit(limit).
		Scan(&candidates).Error
	if err != nil {
		return nil, fmt.Errorf("查询推荐候选视频: %w", err)
	}
	return candidates, nil
}

// VideosByIDs 按 ID 批量回填推荐视频资料，并再次确认视频仍处于 ready 状态。
func (r *RecommendFeedRepository) VideosByIDs(ctx context.Context, videoIDs []int64) ([]domain.FeedVideo, error) {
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
		return nil, fmt.Errorf("推荐流按视频 ID 回填 Feed 视频: %w", err)
	}
	return videos, nil
}

// ViewerInterest 将用户的关注、点赞、评论行为转换为作者 ID 集合，供推荐打分匹配。
func (r *RecommendFeedRepository) ViewerInterest(ctx context.Context, viewerID int64) (domain.ViewerInterest, error) {
	interest := domain.ViewerInterest{
		FollowedAuthorIDs:  make(map[int64]struct{}),
		LikedAuthorIDs:     make(map[int64]struct{}),
		CommentedAuthorIDs: make(map[int64]struct{}),
	}

	// 1. 查询当前用户直接关注的作者。
	var followedIDs []int64
	if err := r.db.WithContext(ctx).Raw(
		`SELECT DISTINCT f.followee_id
		 FROM follows AS f
		 WHERE f.follower_id = ?`, viewerID,
	).Scan(&followedIDs).Error; err != nil {
		return interest, fmt.Errorf("读取用户 %d 关注的作者: %w", viewerID, err)
	}
	for _, authorID := range followedIDs {
		interest.FollowedAuthorIDs[authorID] = struct{}{}
	}

	// 2. 查询用户点过赞的视频作者。
	var likedAuthorIDs []int64
	if err := r.db.WithContext(ctx).Raw(
		`SELECT DISTINCT v.user_id
		 FROM video_likes AS l
		 JOIN videos AS v ON v.id = l.video_id
		 WHERE l.user_id = ?`, viewerID,
	).Scan(&likedAuthorIDs).Error; err != nil {
		return interest, fmt.Errorf("读取用户 %d 点赞过的作者: %w", viewerID, err)
	}
	for _, authorID := range likedAuthorIDs {
		interest.LikedAuthorIDs[authorID] = struct{}{}
	}

	// 3. 查询用户评论过的视频作者。
	var commentedAuthorIDs []int64
	if err := r.db.WithContext(ctx).Raw(
		`SELECT DISTINCT v.user_id
		 FROM comments AS c
		 JOIN videos AS v ON v.id = c.video_id
		 WHERE c.user_id = ?`, viewerID,
	).Scan(&commentedAuthorIDs).Error; err != nil {
		return interest, fmt.Errorf("读取用户 %d 评论过的作者: %w", viewerID, err)
	}
	for _, authorID := range commentedAuthorIDs {
		interest.CommentedAuthorIDs[authorID] = struct{}{}
	}

	return interest, nil
}

// recommendMember 将推荐顺序、理由和本次算分的统计快照编码进 Redis ZSet member。
type recommendMember struct {
	SnapshotVersion int      `json:"snapshot_version"`
	OrderID         string   `json:"order_id"`
	VideoID         int64    `json:"video_id"`
	Reasons         []string `json:"reasons"`
	LikeCount       int64    `json:"like_count"`
	CommentCount    int64    `json:"comment_count"`
	ViewCount       int64    `json:"view_count"`
}

func recommendKey(userID int64, sessionID string) string {
	return recommendFeedPrefix + strconv.FormatInt(userID, 10) + ":" + sessionID
}

func encodeRecommendMember(entry domain.RecommendationEntry) (string, error) {
	member, err := json.Marshal(recommendMember{
		SnapshotVersion: recommendStatsSnapshotVersion,
		OrderID:         recommendRankingOrderID(entry.VideoID),
		VideoID:         entry.VideoID,
		Reasons:         entry.Reasons,
		LikeCount:       entry.LikeCount,
		CommentCount:    entry.CommentCount,
		ViewCount:       entry.ViewCount,
	})
	if err != nil {
		return "", fmt.Errorf("序列化推荐 member: %w", err)
	}
	return string(member), nil
}

func decodeRecommendMember(member string) (domain.RecommendationEntry, error) {
	var raw recommendMember
	if err := json.Unmarshal([]byte(member), &raw); err != nil {
		return domain.RecommendationEntry{}, fmt.Errorf("解析推荐 member: %w", domain.ErrInvalidCursor)
	}
	if raw.SnapshotVersion != recommendStatsSnapshotVersion {
		return domain.RecommendationEntry{}, fmt.Errorf("推荐 member 统计快照版本不支持: %w", domain.ErrInvalidCursor)
	}
	if raw.VideoID <= 0 || raw.OrderID != recommendRankingOrderID(raw.VideoID) {
		return domain.RecommendationEntry{}, fmt.Errorf("推荐 member 视频 ID 不合法: %w", domain.ErrInvalidCursor)
	}
	return domain.RecommendationEntry{
		VideoID:      raw.VideoID,
		Reasons:      raw.Reasons,
		LikeCount:    raw.LikeCount,
		CommentCount: raw.CommentCount,
		ViewCount:    raw.ViewCount,
	}, nil
}

// Reset 用临时 ZSet 写完完整榜单，再原子替换指定用户的推荐会话榜。
func (r *RecommendFeedRepository) Reset(ctx context.Context, userID int64, sessionID string, entries []domain.RecommendationEntry) error {
	key := recommendKey(userID, sessionID)
	buildingKey := key + ":building"
	if len(entries) == 0 {
		if err := r.rdb.Del(ctx, key).Err(); err != nil {
			return fmt.Errorf("清空推荐会话: %w", err)
		}
		return nil
	}

	// 1. 重建临时榜，并在临时 Key 上设置会话过期时间。
	pipe := r.rdb.Pipeline()
	pipe.Del(ctx, buildingKey)
	for _, entry := range entries {
		member, err := encodeRecommendMember(entry)
		if err != nil {
			return err
		}
		pipe.ZAdd(ctx, buildingKey, redis.Z{Score: entry.Score, Member: member})
	}
	pipe.Expire(ctx, buildingKey, recommendFeedTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("写入推荐会话临时榜: %w", err)
	}

	// 2. RENAME 原子发布新榜，避免首次请求读到未写完的会话数据。
	if err := r.rdb.Rename(ctx, buildingKey, key).Err(); err != nil {
		return fmt.Errorf("发布推荐会话: %w", err)
	}
	return nil
}

// Page 按偏移量读取推荐会话的一页，并在成功读取后续期会话。
func (r *RecommendFeedRepository) Page(ctx context.Context, userID int64, sessionID string, offset int64, limit int) ([]domain.RecommendationEntry, bool, error) {
	if offset < 0 || limit <= 0 {
		return nil, false, fmt.Errorf("推荐分页参数不合法: %w", domain.ErrInvalidCursor)
	}
	key := recommendKey(userID, sessionID)

	// 1. 确认会话仍存在，并读取榜单长度和当前页内容。
	exists, err := r.rdb.Exists(ctx, key).Result()
	if err != nil {
		return nil, false, fmt.Errorf("检查推荐会话: %w", err)
	}
	if exists == 0 {
		return nil, false, fmt.Errorf("推荐会话不存在或已过期: %w", domain.ErrInvalidCursor)
	}
	total, err := r.rdb.ZCard(ctx, key).Result()
	if err != nil {
		return nil, false, fmt.Errorf("读取推荐会话长度: %w", err)
	}
	zsetEntries, err := r.rdb.ZRevRangeWithScores(ctx, key, offset, offset+int64(limit)-1).Result()
	if err != nil {
		return nil, false, fmt.Errorf("读取推荐会话分页: %w", err)
	}

	entries := make([]domain.RecommendationEntry, 0, len(zsetEntries))
	for _, zsetEntry := range zsetEntries {
		member, ok := zsetEntry.Member.(string)
		if !ok {
			return nil, false, fmt.Errorf("推荐 member 不是字符串")
		}
		entry, err := decodeRecommendMember(member)
		if err != nil {
			return nil, false, err
		}
		entry.Score = zsetEntry.Score
		entries = append(entries, entry)
	}

	// 2. 成功翻页后续期，让持续使用的推荐会话保持有效。
	if err := r.rdb.Expire(ctx, key, recommendFeedTTL).Err(); err != nil {
		return nil, false, fmt.Errorf("续期推荐会话: %w", err)
	}
	return entries, total > offset+int64(limit), nil
}

var _ domain.RecommendFeedRepository = (*RecommendFeedRepository)(nil)
