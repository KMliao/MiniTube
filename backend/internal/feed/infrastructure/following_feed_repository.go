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
// 低粉作者（粉丝数 ≤ fanoutThreshold）的视频写入粉丝 Redis 收件箱（ZSET score=video_id）；
// 高粉作者不写收件箱，读取时实时 JOIN follows + videos 拉取。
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

// PublishReadyVideo 在视频 ready 后按作者当前粉丝量决定推入收件箱还是留给读路径实时拉取。
func (r *FollowingFeedRepository) PublishReadyVideo(ctx context.Context, videoID, authorID int64) error {
	followerCount, err := r.countFollowers(ctx, authorID)
	if err != nil {
		return err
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
		return fmt.Errorf("Redis 客户端未初始化，无法推送视频 %d", videoID)
	}
	followerIDs, err := r.listFollowerIDs(ctx, authorID)
	if err != nil {
		return err
	}
	if err := r.pushVideosToInboxes(ctx, followerIDs, []int64{videoID}); err != nil {
		return fmt.Errorf("写入视频 %d 的粉丝收件箱: %w", videoID, err)
	}
	slog.Info("关注流推模型投递完成",
		"video_id", videoID,
		"author_id", authorID,
		"followers", len(followerIDs),
		"fanout_threshold", r.fanoutThreshold,
	)
	return nil
}

// BackfillFollow 在新关注低粉作者时，把该作者已有的 ready 视频补进当前用户收件箱。
func (r *FollowingFeedRepository) BackfillFollow(ctx context.Context, followerID, followeeID int64) error {
	followerCount, err := r.countFollowers(ctx, followeeID)
	if err != nil {
		return err
	}
	if followerCount > int64(r.fanoutThreshold) {
		return nil
	}
	if r.rdb == nil {
		return fmt.Errorf("Redis 客户端未初始化，无法回填关注收件箱")
	}
	videoIDs, err := r.listReadyVideoIDsByAuthor(ctx, followeeID)
	if err != nil {
		return err
	}
	if err := r.pushVideosToInboxes(ctx, []int64{followerID}, videoIDs); err != nil {
		return fmt.Errorf("回填用户 %d 的关注收件箱: %w", followerID, err)
	}
	return nil
}

// BackfillAuthorInboxes 在粉丝数回落到阈值以内时，把作者已有的 ready 视频补进所有粉丝收件箱。
// 取关可能让高粉作者变成低粉作者；补一次收件箱后，读路径按当前粉丝数分类就不会漏掉旧视频。
func (r *FollowingFeedRepository) BackfillAuthorInboxes(ctx context.Context, authorID int64) error {
	followerCount, err := r.countFollowers(ctx, authorID)
	if err != nil {
		return err
	}
	if followerCount > int64(r.fanoutThreshold) {
		return nil
	}
	if r.rdb == nil {
		return fmt.Errorf("Redis 客户端未初始化，无法回填作者收件箱")
	}
	followerIDs, err := r.listFollowerIDs(ctx, authorID)
	if err != nil {
		return err
	}
	videoIDs, err := r.listReadyVideoIDsByAuthor(ctx, authorID)
	if err != nil {
		return err
	}
	if err := r.pushVideosToInboxes(ctx, followerIDs, videoIDs); err != nil {
		return fmt.Errorf("回填作者 %d 的粉丝收件箱: %w", authorID, err)
	}
	return nil
}

// BackfillLowFanoutInboxes 在 scheduler 启动时把所有低粉作者的存量视频补齐到粉丝收件箱。
// 该操作是幂等的，用于让 mock/已有数据符合当前推拉分类，不依赖逐条视频的额外标记。
func (r *FollowingFeedRepository) BackfillLowFanoutInboxes(ctx context.Context) error {
	if r.rdb == nil {
		return fmt.Errorf("Redis 客户端未初始化，跳过关注收件箱回填")
	}
	var authorIDs []int64
	if err := r.db.WithContext(ctx).
		Table("follows").
		Select("followee_id").
		Group("followee_id").
		Having("COUNT(*) <= ?", r.fanoutThreshold).
		Pluck("followee_id", &authorIDs).Error; err != nil {
		return fmt.Errorf("查询低粉作者列表: %w", err)
	}
	for _, authorID := range authorIDs {
		if err := r.BackfillAuthorInboxes(ctx, authorID); err != nil {
			return err
		}
	}
	slog.Info("关注流存量收件箱回填完成", "authors", len(authorIDs), "fanout_threshold", r.fanoutThreshold)
	return nil
}

func (r *FollowingFeedRepository) countFollowers(ctx context.Context, authorID int64) (int64, error) {
	var count int64
	if err := r.db.WithContext(ctx).
		Table("follows").
		Where("followee_id = ?", authorID).
		Count(&count).Error; err != nil {
		return 0, fmt.Errorf("统计作者 %d 的粉丝数: %w", authorID, err)
	}
	return count, nil
}

func (r *FollowingFeedRepository) listFollowerIDs(ctx context.Context, authorID int64) ([]int64, error) {
	var followerIDs []int64
	if err := r.db.WithContext(ctx).
		Table("follows").
		Where("followee_id = ?", authorID).
		Order("follower_id").
		Pluck("follower_id", &followerIDs).Error; err != nil {
		return nil, fmt.Errorf("获取作者 %d 的粉丝列表: %w", authorID, err)
	}
	return followerIDs, nil
}

func (r *FollowingFeedRepository) listReadyVideoIDsByAuthor(ctx context.Context, authorID int64) ([]int64, error) {
	var videoIDs []int64
	if err := r.db.WithContext(ctx).
		Table("videos").
		Where("user_id = ? AND status IN ?", authorID, domain.PublishedVideoStatuses).
		Order("id DESC").
		Limit(followingInboxMaxSize).
		Pluck("id", &videoIDs).Error; err != nil {
		return nil, fmt.Errorf("查询作者 %d 的 ready 视频: %w", authorID, err)
	}
	return videoIDs, nil
}

func (r *FollowingFeedRepository) pushVideosToInboxes(ctx context.Context, followerIDs, videoIDs []int64) error {
	if len(followerIDs) == 0 || len(videoIDs) == 0 {
		return nil
	}
	pipe := r.rdb.Pipeline()
	for _, followerID := range followerIDs {
		key := followingInboxKey(followerID)
		for _, videoID := range videoIDs {
			pipe.ZAdd(ctx, key, redis.Z{
				Score:  float64(videoID),
				Member: strconv.FormatInt(videoID, 10),
			})
		}
		// 每个收件箱只保留最新的 followingInboxMaxSize 条，避免长期运行无限增长。
		pipe.ZRemRangeByRank(ctx, key, 0, -int64(followingInboxMaxSize+1))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return err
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
		return r.listAllFollowing(ctx, followerID, cursor, need)
	}

	inboxIDs, err := r.listInboxIDs(ctx, followerID, cursor, need*followingInboxFetchMultiplier)
	if err != nil {
		// Redis 故障时退化为纯拉模型：不再区分高低粉，直接实时查询全部关注作者视频。
		slog.WarnContext(ctx, "读取关注流收件箱失败，回退到全量拉模型", "user_id", followerID, "error", err)
		return r.listAllFollowing(ctx, followerID, cursor, need)
	}
	inboxVideos, err := r.videosFromInbox(ctx, followerID, inboxIDs)
	if err != nil {
		return nil, err
	}
	pullVideos, err := r.listPullCandidates(ctx, followerID, cursor, need)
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

// videosFromInbox 回源收件箱中的视频，并校验 ready、当前仍关注、当前作者仍属低粉档。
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
		Where("(SELECT COUNT(*) FROM follows AS fc WHERE fc.followee_id = v.user_id) <= ?", r.fanoutThreshold).
		Order("v.id DESC").
		Scan(&videos).Error; err != nil {
		return nil, fmt.Errorf("回源用户 %d 的关注流收件箱视频: %w", followerID, err)
	}
	return videos, nil
}

// listPullCandidates 实时查询关注作者中当前粉丝数超过阈值的高粉作者视频。
func (r *FollowingFeedRepository) listPullCandidates(ctx context.Context, followerID, cursor int64, limit int) ([]domain.FeedVideo, error) {
	var videos []domain.FeedVideo
	query := r.db.WithContext(ctx).
		Table("videos AS v").
		Select("v.id, v.user_id, v.title, v.description, v.status, v.created_at, v.updated_at").
		Joins("JOIN follows AS f ON f.followee_id = v.user_id").
		Where("f.follower_id = ?", followerID).
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Where("(SELECT COUNT(*) FROM follows AS fc WHERE fc.followee_id = v.user_id) > ?", r.fanoutThreshold).
		Order("v.id DESC").
		Limit(limit)
	if cursor > 0 {
		query = query.Where("v.id < ?", cursor)
	}
	if err := query.Scan(&videos).Error; err != nil {
		return nil, fmt.Errorf("获取用户 %d 的关注流拉模型候选: %w", followerID, err)
	}
	return videos, nil
}

// listAllFollowing 是 Redis 故障时的纯拉取兜底，查询关注作者的全部 ready 视频。
func (r *FollowingFeedRepository) listAllFollowing(ctx context.Context, followerID, cursor int64, limit int) ([]domain.FeedVideo, error) {
	var videos []domain.FeedVideo
	query := r.db.WithContext(ctx).
		Table("videos AS v").
		Select("v.id, v.user_id, v.title, v.description, v.status, v.created_at, v.updated_at").
		Joins("JOIN follows AS f ON f.followee_id = v.user_id").
		Where("f.follower_id = ?", followerID).
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Order("v.id DESC").
		Limit(limit)
	if cursor > 0 {
		query = query.Where("v.id < ?", cursor)
	}
	if err := query.Scan(&videos).Error; err != nil {
		return nil, fmt.Errorf("获取用户 %d 的关注流全量候选: %w", followerID, err)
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
