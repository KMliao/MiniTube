package infrastructure

import (
	"MiniTube/internal/feed/domain"
	"context"
	"encoding/json"
	"fmt"

	"github.com/redis/go-redis/v9"
)

// 服务最终包含两条路径的Hot流
// 1.定时刷新
// 2.读热榜
// 对应domain中的HotFeedRanking接口

type RedisHotFeedRanking struct {
	rdb *redis.Client
	// key默认使用正式Hot榜；集成测试可注入独立Key，避免覆盖应用正在使用的榜单。
	key string
}

func NewRedisHotFeedRanking(rdb *redis.Client) *RedisHotFeedRanking {
	return &RedisHotFeedRanking{rdb: rdb, key: hotFeedKey}
}

const (
	// 学习项目直接使用固定Key；member内部仍用快照格式号拒绝缺少统计值的旧数据。
	hotFeedKey = "feed:hot"
	// member中的版本号让解码器拒绝缺少统计快照的旧JSON，避免字段缺失被误当成真实的0。
	feedStatsSnapshotVersion = 1
	// 控制 video ID 的补零长度
	// 有序集合的分数相同时，会按member字典序排序，补零后的定长数字字符串让字典序等于数字序
	// 比如同hot分数时id=9会排在id=10前面，而我们想要同分数时新的视频在更前面
	// 补零后是 '00000000000000000009' < '00000000000000000010'，就可以了
	memberPadding = 20
)

// 给视频id前面补0得到hot榜的member的方法
func hotMember(videoID int64) string {
	return fmt.Sprintf("%0*d", memberPadding, videoID)
}

// hotRankingMember 把用于排序的补零 ID 和本轮分数计算所用统计量一起存进 ZSet member。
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
		SnapshotVersion: feedStatsSnapshotVersion,
		OrderID:         hotMember(entry.VideoID),
		VideoID:         entry.VideoID,
		LikeCount:       entry.LikeCount,
		CommentCount:    entry.CommentCount,
		ViewCount:       entry.ViewCount,
	})
	if err != nil {
		return "", fmt.Errorf("序列化热榜member: %w", err)
	}
	return string(member), nil
}

func decodeHotRankingMember(member string) (domain.HotRankingEntry, error) {
	var raw hotRankingMember
	if err := json.Unmarshal([]byte(member), &raw); err != nil {
		return domain.HotRankingEntry{}, fmt.Errorf("解析热榜member: %w", domain.ErrInvalidCursor)
	}
	if raw.SnapshotVersion != feedStatsSnapshotVersion {
		return domain.HotRankingEntry{}, fmt.Errorf("热榜member统计快照版本不支持: %w", domain.ErrInvalidCursor)
	}
	if raw.VideoID <= 0 || raw.OrderID != hotMember(raw.VideoID) {
		return domain.HotRankingEntry{}, fmt.Errorf("热榜member视频ID不合法: %w", domain.ErrInvalidCursor)
	}
	return domain.HotRankingEntry{
		VideoID:      raw.VideoID,
		LikeCount:    raw.LikeCount,
		CommentCount: raw.CommentCount,
		ViewCount:    raw.ViewCount,
	}, nil
}

// 对Rebuild方法的实现，作用是接收application中处理好的热榜，替换掉redis中的热榜
// 注意传入的热榜视频的格式是HotRankingEntry，如果再进一步把里面的VideoID换成FeedVideo就是HTTP层要的形状了
func (r *RedisHotFeedRanking) Rebuild(ctx context.Context, entries []domain.HotRankingEntry) error {
	buildingKey := r.key + ":building"
	// 如果新榜里一个视频都没有，就清空当前热榜
	if len(entries) == 0 {
		if err := r.rdb.Del(ctx, r.key).Err(); err != nil {
			return fmt.Errorf("清空热榜: %w", err)
		}
		return nil
	}
	// 使用redis的pipeline做一系列的操作，省往返时间
	pipe := r.rdb.Pipeline()
	// 1.附加：先清理之前有可能遗留下的临时热榜
	pipe.Del(ctx, buildingKey)
	// 2.附加：每一个视频附加一条ZADD命令，注意，不需要提前声明临时榜，命令执行的时候会自动建立
	for _, entry := range entries {
		member, err := encodeHotRankingMember(entry)
		if err != nil {
			return err
		}
		pipe.ZAdd(ctx, buildingKey, redis.Z{
			Score:  entry.Score,
			Member: member,
		})
	}
	// 3.执行pipeline
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("维护临时热榜: %w", err)
	}
	// 原子改名，让临时榜变成真的热榜
	// 注意，榜单Key撞车不会报错，只会直接覆盖，刚好这里就是要直接覆盖
	if err := r.rdb.Rename(ctx, buildingKey, r.key).Err(); err != nil {
		return fmt.Errorf("publish hot feed: %w", err)
	}
	return nil
}

// 对Top方法的实现，作用是从redis中获取所有热榜所包含的视频
// 热榜是固定坑位，最多50个视频，在application中做业务限制
func (r *RedisHotFeedRanking) Top(ctx context.Context) ([]domain.HotRankingEntry, error) {
	// 传入Hot榜单的Key，起始位置0，终止位置-1，直接读取全部
	zs, err := r.rdb.ZRevRangeWithScores(ctx, r.key, 0, -1).Result()
	if err != nil {
		return nil, fmt.Errorf("读取视频热榜: %w", err)
	}
	// 准备坑位，注意是domain.HotRankingEntry格式，由application进一步包装为domain.HotItem
	entries := make([]domain.HotRankingEntry, 0, len(zs))
	for _, z := range zs {
		// member断言回string；展示统计随 member 一起保存，排序分数仍从 ZSet 读取。
		member, ok := z.Member.(string)
		if !ok {
			return nil, fmt.Errorf("热榜member不是string")
		}
		// 解析 member 中的视频 ID 和分数计算快照。
		entry, err := decodeHotRankingMember(member)
		if err != nil {
			return nil, err
		}
		entry.Score = z.Score
		entries = append(entries, entry)
	}

	return entries, nil
}

// 编译期检查，必须完整实现domain.HotFeedRanking
var _ domain.HotFeedRanking = (*RedisHotFeedRanking)(nil)
