package infrastructure

import (
	"MiniTube/internal/video/domain"
	"context"
	"fmt"
	"strconv"

	"github.com/redis/go-redis/v9"
)

// 依托redis中的ZSet数据结构实现浏览表，即有序集合
// 是这个样子的：key -> 多个 member，每个 member 都有一个 score
const viewCounterKey = "videos:views:v1"

type RedisViewCounter struct {
	rdb *redis.Client
}

func NewRedisViewCounter(rdb *redis.Client) *RedisViewCounter {
	return &RedisViewCounter{rdb: rdb}
}

// 浏览量+1，不设过期时间长期累积
func (h *RedisViewCounter) IncrView(ctx context.Context, videoID int64) error {
	// 注意member要求string,所以把视频id转成string再传
	if err := h.rdb.ZIncrBy(ctx, viewCounterKey, 1, strconv.FormatInt(videoID, 10)).Err(); err != nil {
		return fmt.Errorf("给视频%d浏览量+1: %w", videoID, err)
	}
	return nil
}

// 编译期检查，必须完整实现 domain.ViewCounter。
var _ domain.ViewCounter = (*RedisViewCounter)(nil)