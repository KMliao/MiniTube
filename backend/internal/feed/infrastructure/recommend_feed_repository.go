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
	// member 中的版本号用于拒绝缺少收藏/互动统计快照的旧格式数据。
	recommendStatsSnapshotVersion   = 2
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
		Select("v.id AS video_id, v.user_id AS user_id, COALESCE(v.published_at, v.created_at) AS published_at").
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Where("COALESCE(v.published_at, v.created_at) >= ?", since).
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

// AuthorInterestSets 查询当前用户关注、点赞或评论过其内容的作者 ID 集合，供推荐打分匹配。
func (r *RecommendFeedRepository) AuthorInterestSets(ctx context.Context, viewerID int64) (domain.ViewerAuthorInterestSets, error) {
	authorInterestSets := domain.ViewerAuthorInterestSets{
		FollowedAuthorIDs:  make(map[int64]struct{}),
		LikedAuthorIDs:     make(map[int64]struct{}),
		FavoritedAuthorIDs: make(map[int64]struct{}),
		CommentedAuthorIDs: make(map[int64]struct{}),
	}

	// 1. 查询当前用户直接关注的作者。
	var followedIDs []int64
	if err := r.db.WithContext(ctx).Raw(
		`SELECT DISTINCT f.followee_id
		 FROM follows AS f
		 WHERE f.follower_id = ?`, viewerID,
	).Scan(&followedIDs).Error; err != nil {
		return authorInterestSets, fmt.Errorf("读取用户 %d 关注的作者: %w", viewerID, err)
	}
	for _, authorID := range followedIDs {
		authorInterestSets.FollowedAuthorIDs[authorID] = struct{}{}
	}

	// 2. 查询用户点过赞的视频作者。
	var likedAuthorIDs []int64
	if err := r.db.WithContext(ctx).Raw(
		`SELECT DISTINCT v.user_id
		 FROM video_likes AS l
		 JOIN videos AS v ON v.id = l.video_id
		 WHERE l.user_id = ?`, viewerID,
	).Scan(&likedAuthorIDs).Error; err != nil {
		return authorInterestSets, fmt.Errorf("读取用户 %d 点赞过的作者: %w", viewerID, err)
	}
	for _, authorID := range likedAuthorIDs {
		authorInterestSets.LikedAuthorIDs[authorID] = struct{}{}
	}

	// 3. 查询用户收藏过的视频作者。收藏是较强的主动兴趣信号。
	var favoritedAuthorIDs []int64
	if err := r.db.WithContext(ctx).Raw(
		`SELECT DISTINCT v.user_id
		 FROM video_favorites AS f
		 JOIN videos AS v ON v.id = f.video_id
		 WHERE f.user_id = ?`, viewerID,
	).Scan(&favoritedAuthorIDs).Error; err != nil {
		return authorInterestSets, fmt.Errorf("读取用户 %d 收藏过的作者: %w", viewerID, err)
	}
	for _, authorID := range favoritedAuthorIDs {
		authorInterestSets.FavoritedAuthorIDs[authorID] = struct{}{}
	}

	// 4. 查询用户评论过的视频作者。
	var commentedAuthorIDs []int64
	if err := r.db.WithContext(ctx).Raw(
		`SELECT DISTINCT v.user_id
		 FROM comments AS c
		 JOIN videos AS v ON v.id = c.video_id
		 WHERE c.user_id = ?`, viewerID,
	).Scan(&commentedAuthorIDs).Error; err != nil {
		return authorInterestSets, fmt.Errorf("读取用户 %d 评论过的作者: %w", viewerID, err)
	}
	for _, authorID := range commentedAuthorIDs {
		authorInterestSets.CommentedAuthorIDs[authorID] = struct{}{}
	}

	return authorInterestSets, nil
}

// recommendMember 将推荐顺序、理由和本次算分的统计快照编码进 Redis ZSet member。
type recommendMember struct {
	SnapshotVersion int      `json:"snapshot_version"`
	OrderID         string   `json:"order_id"`
	VideoID         int64    `json:"video_id"`
	Reasons         []string `json:"reasons"`
	LikeCount       int64    `json:"like_count"`
	FavoriteCount   int64    `json:"favorite_count"`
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
		FavoriteCount:   entry.FavoriteCount,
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
		VideoID:       raw.VideoID,
		Reasons:       raw.Reasons,
		LikeCount:     raw.LikeCount,
		FavoriteCount: raw.FavoriteCount,
		CommentCount:  raw.CommentCount,
		ViewCount:     raw.ViewCount,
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

// Page 从指定用户的推荐会话榜单中按排名偏移量读取一页。
//
// 推荐流游标不是视频 ID。sessionID 指向首次请求时保存到 Redis 的固定榜单，
// offset 是榜单中的零起始排名位置；翻页时 application 将 offset 增加 limit。
// 因为后续请求读取同一份会话榜单，所以榜单分数或新候选变化不会挪动本会话中的位置。
//
// Redis 的 ZREVRANGE 起止排名都包含在结果中，因此本方法读取
// [offset, offset+limit-1]。例如 offset=20、limit=20 时读取第 20 至第 39 位。
// hasMore 根据 ZCARD 得到的总条数计算：total > offset+limit。
// 例如榜单有 53 条时，offset=20、limit=20 会读取第 20 至第 39 位，
// 并因 53 > 40 返回 hasMore=true；offset=40 时最多读到第 52 位，hasMore=false。
//
// 返回的 hasMore 表示 Redis 会话榜单中还有后续条目；application 回源视频资料时，
// 如果视频记录缺失或不再是 ready 状态，application 可能跳过该条，因此不保证响应视频数达到 limit。
// 成功读取后会刷新会话过期时间；长时间未翻页的会话过期后，继续使用游标会得到无效游标错误。
func (r *RecommendFeedRepository) Page(ctx context.Context, userID int64, sessionID string, offset int64, limit int) ([]domain.RecommendationEntry, bool, error) {
	if offset < 0 || limit <= 0 {
		return nil, false, fmt.Errorf("推荐分页参数不合法: %w", domain.ErrInvalidCursor)
	}
	key := recommendKey(userID, sessionID)

	// 1. 确认用户的推荐会话仍存在；过期或其他用户的会话都视为无效游标。
	exists, err := r.rdb.Exists(ctx, key).Result()
	if err != nil {
		return nil, false, fmt.Errorf("检查推荐会话: %w", err)
	}
	if exists == 0 {
		return nil, false, fmt.Errorf("推荐会话不存在或已过期: %w", domain.ErrInvalidCursor)
	}

	// 2. 读取整个固定榜单的条数，再按零起始排名范围只取当前页。
	total, err := r.rdb.ZCard(ctx, key).Result()
	if err != nil {
		return nil, false, fmt.Errorf("读取推荐会话长度: %w", err)
	}
	zsetEntries, err := r.rdb.ZRevRangeWithScores(ctx, key, offset, offset+int64(limit)-1).Result()
	if err != nil {
		return nil, false, fmt.Errorf("读取推荐会话分页: %w", err)
	}

	// 3. 解码每条 Redis member 中保存的视频 ID、推荐理由和算分时的计数快照；
	// 分数单独保存在 ZSet 中，因此从 ZSet 返回值补回 entry.Score。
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

	// 4. 成功读取后续期会话，并根据榜单总数判断当前排名范围之后是否还有条目。
	if err := r.rdb.Expire(ctx, key, recommendFeedTTL).Err(); err != nil {
		return nil, false, fmt.Errorf("续期推荐会话: %w", err)
	}
	return entries, total > offset+int64(limit), nil
}

var _ domain.RecommendFeedRepository = (*RecommendFeedRepository)(nil)
