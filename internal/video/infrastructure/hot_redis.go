package infrastructure

import (
	"context"
	"fmt"
	"strconv"
	"github.com/redis/go-redis/v9"
)

// 依托redis中的ZSet数据结构实现，即有序集合
// 是这个样子的：key -> 多个 member，每个 member 都有一个 score
// 只有一个hot榜单，目前暂时不引入时间窗口如日榜/月榜
const hotKey = "hot:videos"

type RedisHotIndex struct {
	rdb *redis.Client
}

func NewRedisHotIndex(rdb *redis.Client) *RedisHotIndex {
	return &RedisHotIndex{rdb: rdb}
}

// 浏览量+1，暂时不设过期时间长期累积
func (h *RedisHotIndex) IncrView(ctx context.Context, videoID int64) error {
	// 注意member要求string,所以把视频id转成string再传
	if err := h.rdb.ZIncrBy(ctx, hotKey, 1, strconv.FormatInt(videoID, 10)).Err(); err != nil {
		return fmt.Errorf("zincrby hot %d: %w", videoID, err)
	}
	return nil
}

//  返回按分数降序的前n个视频ID
func (h *RedisHotIndex) Top(ctx context.Context, n int) ([]int64, error) {
	// 从ZSet中按分数降序取出前N个member，得到一个[]string
	members, err := h.rdb.ZRangeArgs(ctx, redis.ZRangeArgs{
		Key:   hotKey,
		Start: 0,
		Stop:  int64(n - 1),
		Rev:   true,
	}).Result()
	if err != nil {
		return nil, fmt.Errorf("获取hot榜单top%d: %w", n, err)
	}
	// 遍历members，把里面每一个member（也就是视频id）转回int64
	ids := make([]int64, 0, len(members))
	for _, m := range members {
		id, err := strconv.ParseInt(m, 10, 64)
		if err != nil {
			// 榜单里混进了无法解析的member, 跳过而不是让整个榜单500
			continue
		}
		ids = append(ids, id)
	}
	// 返回topN个视频id
	return ids, nil
}