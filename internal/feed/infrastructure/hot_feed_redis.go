package infrastructure

import (
	"MiniTube/internal/feed/domain"
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
)

// 服务最终包含两条路径的Hot流
// 1.定时刷新
// 2.读热榜
// 对应domain中的HotFeedRanking接口

type RedisHotFeedRanking struct {
	rdb *redis.Client
}

func NewRedisHotFeedRanking(rdb *redis.Client) *RedisHotFeedRanking {
	return &RedisHotFeedRanking{rdb: rdb}
}

const (
	// hotFeedKey是最终的热榜Key（注意之前redis里面有的那个hot:videos是只存浏览量的！！）
	hotFeedKey = "feed:hot:v1"
	// 重建时的临时榜的Key
	// 先写它，再原子重命名成正式榜偷天换日，可以避免客户端在热榜刷新的过程中看到空磅
	hotBuildingKey = hotFeedKey + ":building"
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

// 把补0后的member转回视频id
func parseHotMember(member string) (int64, error) {
	// 删掉前缀中的0并转10进制的int64
	id, err := strconv.ParseInt(strings.TrimLeft(member, "0"), 10, 64)
	// 如果有错或者id不合法
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("解析热榜member %q: %w", member, domain.ErrInvalidCursor)
	}
	return id, nil
}

// 对Rebuild方法的实现，作用是接收application中处理好的热榜，替换掉redis中的热榜
// 注意传入的热榜视频的格式是HotRankingEntry，如果再进一步把里面的VideoID换成FeedVideo就是HTTP层要的形状了
func (r *RedisHotFeedRanking) Rebuild(ctx context.Context, entries []domain.HotRankingEntry) error {
	// 如果新榜里一个视频都没有，就清空当前热榜
	if len(entries) == 0 {
		if err := r.rdb.Del(ctx, hotFeedKey).Err(); err != nil {
			return fmt.Errorf("清空热榜: %w", err)
		}
		return nil
	}
	// 使用redis的pipeline做一系列的操作，省往返时间
	pipe := r.rdb.Pipeline()
	// 1.附加：先清理之前有可能遗留下的临时热榜
	pipe.Del(ctx, hotBuildingKey)
	// 2.附加：每一个视频附加一条ZADD命令，注意，不需要提前声明临时榜，命令执行的时候会自动建立
	for _, entry := range entries {
		pipe.ZAdd(ctx, hotBuildingKey, redis.Z{
			Score:  entry.Score,
			Member: hotMember(entry.VideoID),
		})
	}
	// 3.执行pipeline
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("维护临时热榜: %w", err)
	}
	// 原子改名，让临时榜变成真的热榜
	// 注意，榜单Key撞车不会报错，只会直接覆盖，刚好这里就是要直接覆盖
	if err := r.rdb.Rename(ctx, hotBuildingKey, hotFeedKey).Err(); err != nil {
		return fmt.Errorf("publish hot feed: %w", err)
	}
	return nil
}

// 对Top方法的实现，作用是从redis中获取所有热榜所包含的视频
// 热榜是固定坑位，最多50个视频，在application中做业务限制
func (r *RedisHotFeedRanking) Top(ctx context.Context) ([]domain.HotRankingEntry, error) {
	// 传入Hot榜单的Key，起始位置0，终止位置-1，直接读取全部
	zs, err := r.rdb.ZRevRangeWithScores(ctx, hotFeedKey, 0, -1).Result()
	if err != nil {
		return nil, fmt.Errorf("读取视频热榜: %w", err)
	}
	// 准备坑位，注意是domain.HotRankingEntry格式，由application进一步包装为domain.HotItem
	entries := make([]domain.HotRankingEntry, 0, len(zs))
	for _, z := range zs {
		// member断言回string，分数直接就是float64不需要断言
		member, ok := z.Member.(string)
		if !ok {
			return nil, fmt.Errorf("热榜member不是string")
		}
		// 解析member回视频id 
		id, err := parseHotMember(member)
		if err != nil {
			return nil, err
		}
		entries = append(entries, domain.HotRankingEntry{
			VideoID: id,
			Score:   z.Score,
		})
	}

	return entries, nil
}

// 编译期检查，必须完整实现domain.HotFeedRanking
var _ domain.HotFeedRanking = (*RedisHotFeedRanking)(nil)