package infrastructure

import (
	"MiniTube/internal/feed/domain"
	"context"
	"fmt"
	"log/slog"
	"strconv"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

const (
	followingInboxKeyPrefix       = "feed:following:inbox:"
	defaultFollowingFanoutLimit   = 50
	followingInboxMaxSize         = 2000
	followingInboxFetchMultiplier = 4
)

// FollowingFeedRepository 实现关注流简单推拉结合。
// 低粉作者的新视频在 ready 时推进粉丝 Redis 收件箱（ZSET score=video_id）；
// 高粉作者和默认 pull 的存量视频在读取时实时 JOIN follows + videos 拉取。
type FollowingFeedRepository struct {
	db              *gorm.DB
	rdb             *redis.Client
	fanoutThreshold int
}

// NewFollowingFeedRepository 创建关注流仓储；fanoutThreshold 是作者粉丝数阈值（包含等于）。
func NewFollowingFeedRepository(db *gorm.DB, rdb *redis.Client, fanoutThreshold int) *FollowingFeedRepository {
	if fanoutThreshold <= 0 {
		fanoutThreshold = defaultFollowingFanoutLimit
	}
	return &FollowingFeedRepository{
		db:              db,
		rdb:             rdb,
		fanoutThreshold: fanoutThreshold,
	}
}

func followingInboxKey(userID int64) string {
	return fmt.Sprintf("%s%d", followingInboxKeyPrefix, userID)
}

// PublishReadyVideo 在视频 ready 后决定投递模式。
// 粉丝数不超过阈值时写入每个粉丝的收件箱，成功后再把视频标记为 push；
// 写入失败时保持默认 pull，关注流仍可通过实时拉取兜底。
func (r *FollowingFeedRepository) PublishReadyVideo(ctx context.Context, videoID, authorID int64) error {
	var followerCount int64
	if err := r.db.WithContext(ctx).
		Table("follows").
		Where("followee_id = ?", authorID).
		Count(&followerCount).Error; err != nil {
		return fmt.Errorf("统计作者 %d 的粉丝数: %w", authorID, err)
	}

	if followerCount > int64(r.fanoutThreshold) {
		slog.Info("关注流走拉模型",
			"video_id", videoID,
			"author_id", authorID,
			"followers", followerCount,
			"fanout_threshold", r.fanoutThreshold,
		)
		return nil
	}
	if r.rdb == nil {
		return fmt.Errorf("Redis 客户端未初始化，视频 %d 保留拉模型路径", videoID)
	}

	var followerIDs []int64
	if err := r.db.WithContext(ctx).
		Table("follows").
		Where("followee_id = ?", authorID).
		Pluck("follower_id", &followerIDs).Error; err != nil {
		return fmt.Errorf("获取作者 %d 的粉丝列表: %w", authorID, err)
	}

	if len(followerIDs) > 0 {
		member := strconv.FormatInt(videoID, 10)
		pipe := r.rdb.Pipeline()
		for _, followerID := range followerIDs {
			key := followingInboxKey(followerID)
			pipe.ZAdd(ctx, key, redis.Z{Score: float64(videoID), Member: member})
			// 每个收件箱只保留最新的 followingInboxMaxSize 条，避免长期运行无限增长。
			pipe.ZRemRangeByRank(ctx, key, 0, -int64(followingInboxMaxSize+1))
		}
		if _, err := pipe.Exec(ctx); err != nil {
			return fmt.Errorf("写入视频 %d 的粉丝收件箱: %w", videoID, err)
		}
	}

	// 收件箱全部写入成功后再切换模式；如果这里失败，视频仍在 pull 路径，不会丢，收件箱里的记录也会被读取条件过滤。
	if err := r.db.WithContext(ctx).
		Table("videos").
		Where("id = ?", videoID).
		Update("feed_delivery", domain.FeedDeliveryPush).Error; err != nil {
		return fmt.Errorf("标记视频 %d 为推模型: %w", videoID, err)
	}
	slog.Info("关注流推模型投递完成",
		"video_id", videoID,
		"author_id", authorID,
		"followers", len(followerIDs),
		"fanout_threshold", r.fanoutThreshold,
	)
	return nil
}

// BackfillFollow 在新关注作者时，把该作者已经进入 push 模式的 ready 视频补进当前用户收件箱。
// 高粉作者和存量 pull 视频不需要回填，它们会由拉模型查询直接返回。
func (r *FollowingFeedRepository) BackfillFollow(ctx context.Context, followerID, followeeID int64) error {
	if r.rdb == nil {
		return nil
	}
	var videoIDs []int64
	if err := r.db.WithContext(ctx).
		Table("videos").
		Where("user_id = ? AND status IN ? AND feed_delivery = ?",
			followeeID, domain.PublishedVideoStatuses, domain.FeedDeliveryPush).
		Order("id DESC").
		Limit(followingInboxMaxSize).
		Pluck("id", &videoIDs).Error; err != nil {
		return fmt.Errorf("查询作者 %d 的推模型视频: %w", followeeID, err)
	}
	if len(videoIDs) == 0 {
		return nil
	}

	key := followingInboxKey(followerID)
	pipe := r.rdb.Pipeline()
	for _, videoID := range videoIDs {
		pipe.ZAdd(ctx, key, redis.Z{
			Score:  float64(videoID),
			Member: strconv.FormatInt(videoID, 10),
		})
	}
	pipe.ZRemRangeByRank(ctx, key, 0, -int64(followingInboxMaxSize+1))
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("回填用户 %d 的关注收件箱: %w", followerID, err)
	}
	return nil
}

// ListFollowing 按视频 ID 游标合并推模型收件箱与拉模型实时查询结果。
func (r *FollowingFeedRepository) ListFollowing(ctx context.Context, followerID int64, cursor int64, limit int) ([]domain.FeedVideo, error) {
	if limit <= 0 {
		return nil, nil
	}
	need := limit + 1
	if r.rdb == nil {
		return r.listVideosByDelivery(ctx, followerID, cursor, need, "")
	}

	inboxIDs, err := r.listInboxIDs(ctx, followerID, cursor, need*followingInboxFetchMultiplier)
	if err != nil {
		// Redis 故障时退化为纯拉模型：不再区分 push/pull，直接实时查询全部关注作者视频。
		slog.WarnContext(ctx, "读取关注流收件箱失败，回退到全量拉模型", "user_id", followerID, "error", err)
		return r.listVideosByDelivery(ctx, followerID, cursor, need, "")
	}
	inboxVideos, err := r.videosFromInbox(ctx, followerID, inboxIDs)
	if err != nil {
		return nil, err
	}
	pullVideos, err := r.listVideosByDelivery(ctx, followerID, cursor, need, domain.FeedDeliveryPull)
	if err != nil {
		return nil, err
	}
	return mergeFollowingVideos(inboxVideos, pullVideos, need), nil
}

func (r *FollowingFeedRepository) listInboxIDs(ctx context.Context, followerID, cursor int64, count int) ([]int64, error) {
	if r.rdb == nil || count <= 0 {
		return nil, nil
	}
	max := "+inf"
	if cursor > 0 {
		// ZREVRANGEBYSCORE 的 ( 表示开区间，保证和拉模型一样严格取 id < cursor。
		max = "(" + strconv.FormatInt(cursor, 10)
	}
	members, err := r.rdb.ZRevRangeByScore(ctx, followingInboxKey(followerID), &redis.ZRangeBy{
		Min:    "-inf",
		Max:    max,
		Offset: 0,
		Count:  int64(count),
	}).Result()
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(members))
	for _, member := range members {
		id, err := strconv.ParseInt(member, 10, 64)
		if err != nil || id <= 0 {
			continue
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// videosFromInbox 回源收件箱中的视频，并重新校验 ready、当前仍关注、仍为 push 模式。
func (r *FollowingFeedRepository) videosFromInbox(ctx context.Context, followerID int64, ids []int64) ([]domain.FeedVideo, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var videos []domain.FeedVideo
	if err := r.db.WithContext(ctx).
		Table("videos AS v").
		Select("v.id, v.user_id, v.title, v.description, v.status, v.created_at, v.updated_at").
		Joins("JOIN follows AS f ON f.followee_id = v.user_id").
		Where("f.follower_id = ?", followerID).
		Where("v.id IN ?", ids).
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Where("v.feed_delivery = ?", domain.FeedDeliveryPush).
		Order("v.id DESC").
		Scan(&videos).Error; err != nil {
		return nil, fmt.Errorf("回源用户 %d 的关注流收件箱视频: %w", followerID, err)
	}
	return videos, nil
}

// listVideosByDelivery 查询关注作者发布的 ready 视频；delivery 为空时不过滤投递方式，用于 Redis 故障兜底。
func (r *FollowingFeedRepository) listVideosByDelivery(ctx context.Context, followerID, cursor int64, limit int, delivery string) ([]domain.FeedVideo, error) {
	var videos []domain.FeedVideo
	query := r.db.WithContext(ctx).
		Table("videos AS v").
		Select("v.id, v.user_id, v.title, v.description, v.status, v.created_at, v.updated_at").
		Joins("JOIN follows AS f ON f.followee_id = v.user_id").
		Where("f.follower_id = ?", followerID).
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Order("v.id DESC").
		Limit(limit)
	if delivery != "" {
		query = query.Where("v.feed_delivery = ?", delivery)
	}
	if cursor > 0 {
		query = query.Where("v.id < ?", cursor)
	}
	if err := query.Scan(&videos).Error; err != nil {
		return nil, fmt.Errorf("获取用户 %d 的关注流视频候选: %w", followerID, err)
	}
	return videos, nil
}

// mergeFollowingVideos 合并两个按 ID 倒序排列的候选切片，按视频 ID 去重并截断到 limit。
func mergeFollowingVideos(inboxVideos, pullVideos []domain.FeedVideo, limit int) []domain.FeedVideo {
	if limit <= 0 {
		return nil
	}
	result := make([]domain.FeedVideo, 0, limit)
	seen := make(map[int64]struct{}, limit)
	i, j := 0, 0
	for len(result) < limit && (i < len(inboxVideos) || j < len(pullVideos)) {
		var next domain.FeedVideo
		switch {
		case j >= len(pullVideos):
			next = inboxVideos[i]
			i++
		case i >= len(inboxVideos):
			next = pullVideos[j]
			j++
		case inboxVideos[i].ID > pullVideos[j].ID:
			next = inboxVideos[i]
			i++
		case inboxVideos[i].ID < pullVideos[j].ID:
			next = pullVideos[j]
			j++
		default:
			next = inboxVideos[i]
			i++
			j++
		}
		if _, ok := seen[next.ID]; ok {
			continue
		}
		seen[next.ID] = struct{}{}
		result = append(result, next)
	}
	return result
}

var (
	_ domain.FollowingFeedRepository  = (*FollowingFeedRepository)(nil)
	_ domain.FollowingFanoutPublisher = (*FollowingFeedRepository)(nil)
)
