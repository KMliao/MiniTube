package infrastructure

// 这个infra只服务Recommend流中的“个人推荐会话榜”。
// 一次开屏推荐会在Redis里固定成一份排行榜；后续翻页不再重新算分，
// 这样同一会话里的内容顺序稳定，ZSet member天然保证视频不重复。

import (
	"MiniTube/internal/feed/domain"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// 推荐会话使用固定前缀；旧格式member由快照格式号校验拒绝。
	recommendFeedPrefix = "feed:recommend:"
	// 会话超过这段时间没继续翻页就过期，客户端需要重新开一个推荐会话。
	recommendFeedTTL = time.Hour
)

type RedisRecommendationFeed struct {
	rdb *redis.Client
}

func NewRedisRecommendationFeed(rdb *redis.Client) *RedisRecommendationFeed {
	return &RedisRecommendationFeed{rdb: rdb}
}

// recommendMember是ZSet里真正存的member。
// ZSet只能给每个member一个score，放不下推荐理由；
// 因此把视频ID和理由打包成JSON。结构体字段顺序固定，同一视频序列化结果也固定。
type recommendMember struct {
	// 同分数时Redis ZSet按member字典序排序；补零ID让字典序等于数字序。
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
	raw, err := json.Marshal(recommendMember{
		SnapshotVersion: feedStatsSnapshotVersion,
		OrderID:         hotMember(entry.VideoID),
		VideoID:         entry.VideoID,
		Reasons:         entry.Reasons,
		LikeCount:       entry.LikeCount,
		CommentCount:    entry.CommentCount,
		ViewCount:       entry.ViewCount,
	})
	if err != nil {
		return "", fmt.Errorf("序列化推荐member: %w", err)
	}
	return string(raw), nil
}

func decodeRecommendMember(member string) (domain.RecommendationEntry, error) {
	var raw recommendMember
	if err := json.Unmarshal([]byte(member), &raw); err != nil {
		return domain.RecommendationEntry{}, fmt.Errorf("解析推荐member: %w", domain.ErrInvalidCursor)
	}
	if raw.SnapshotVersion != feedStatsSnapshotVersion {
		return domain.RecommendationEntry{}, fmt.Errorf("推荐member统计快照版本不支持: %w", domain.ErrInvalidCursor)
	}
	if raw.VideoID <= 0 || raw.OrderID != hotMember(raw.VideoID) {
		return domain.RecommendationEntry{}, fmt.Errorf("推荐member视频ID不合法: %w", domain.ErrInvalidCursor)
	}
	// Reasons为空是合法的：这条视频可能既没有兴趣信号，也没有互动和新鲜度。
	return domain.RecommendationEntry{
		VideoID:      raw.VideoID,
		Reasons:      raw.Reasons,
		LikeCount:    raw.LikeCount,
		CommentCount: raw.CommentCount,
		ViewCount:    raw.ViewCount,
	}, nil
}

// Reset用新榜单整体替换同一userID+sessionID的会话榜。
// 先写临时Key，再RENAME成正式Key，避免第一次请求过程中出现半成品榜。
func (r *RedisRecommendationFeed) Reset(ctx context.Context, userID int64, sessionID string, entries []domain.RecommendationEntry) error {
	key := recommendKey(userID, sessionID)
	building := key + ":building"

	// 空榜也直接删除：下一次请求会再开新会话重算。
	if len(entries) == 0 {
		if err := r.rdb.Del(ctx, key).Err(); err != nil {
			return fmt.Errorf("清空推荐会话: %w", err)
		}
		return nil
	}

	pipe := r.rdb.Pipeline()
	// 清掉上次失败可能残留的同名临时榜。
	pipe.Del(ctx, building)
	for _, entry := range entries {
		member, err := encodeRecommendMember(entry)
		if err != nil {
			return err
		}
		pipe.ZAdd(ctx, building, redis.Z{
			Score:  entry.Score,
			Member: member,
		})
	}
	// RENAME会保留TTL，所以在临时Key阶段就设置过期时间。
	pipe.Expire(ctx, building, recommendFeedTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("写入推荐会话临时榜: %w", err)
	}
	// RENAME是Redis单命令，天然原子；执行后临时Key消失，正式Key出现。
	if err := r.rdb.Rename(ctx, building, key).Err(); err != nil {
		return fmt.Errorf("发布推荐会话: %w", err)
	}
	return nil
}

// Page读取同一推荐会话的[offset, offset+limit)这一段。
// 返回hasMore表示后面是否还有视频，方便客户端决定是否显示继续加载。
func (r *RedisRecommendationFeed) Page(ctx context.Context, userID int64, sessionID string, offset int64, limit int) ([]domain.RecommendationEntry, bool, error) {
	if offset < 0 || limit <= 0 {
		return nil, false, fmt.Errorf("推荐分页参数不合法: %w", domain.ErrInvalidCursor)
	}
	key := recommendKey(userID, sessionID)
	// EXISTS先判断会话是否存在。不存在和“cursor格式错了”对客户端都是无效cursor。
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
	zs, err := r.rdb.ZRevRangeWithScores(ctx, key, offset, offset+int64(limit)-1).Result()
	if err != nil {
		return nil, false, fmt.Errorf("读取推荐会话分页: %w", err)
	}

	entries := make([]domain.RecommendationEntry, 0, len(zs))
	for _, z := range zs {
		member, ok := z.Member.(string)
		if !ok {
			return nil, false, fmt.Errorf("推荐member不是string")
		}
		entry, err := decodeRecommendMember(member)
		if err != nil {
			return nil, false, err
		}
		entry.Score = z.Score
		entries = append(entries, entry)
	}

	// 持续使用时续期，正在刷的用户不应该中途丢失会话。
	if err := r.rdb.Expire(ctx, key, recommendFeedTTL).Err(); err != nil {
		return nil, false, fmt.Errorf("续期推荐会话: %w", err)
	}
	return entries, total > offset+int64(limit), nil
}

// 编译期检查：漏实现方法时编译失败，而不是运行时才发现。
var _ domain.RecommendationSessionRanking = (*RedisRecommendationFeed)(nil)
