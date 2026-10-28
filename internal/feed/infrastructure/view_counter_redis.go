package infrastructure

// 这个文件是Feed模块公用的Redis浏览量infra。
// Hot流和Recommend流都要读同一个videos:views:v1 ZSet，但它们的domain端口已经分开；
// 所以这里分别提供两个infra实现，避免Hot的实现类型被Recommend直接借用。

import (
	"MiniTube/internal/feed/domain"
	"context"
	"fmt"
	"strconv"

	"github.com/redis/go-redis/v9"
)

// viewKey由video域在签发播放URL后写入；Feed域只读，不负责维护业务含义。
const viewKey = "videos:views:v1"

// 1.Hot流浏览量infra，实现domain.HotViewCounter
type RedisHotViewCounter struct {
	rdb *redis.Client
}

func NewRedisHotViewCounter(rdb *redis.Client) *RedisHotViewCounter {
	return &RedisHotViewCounter{rdb: rdb}
}

// ViewCounts批量读取Hot候选视频的浏览量。
func (r *RedisHotViewCounter) ViewCounts(ctx context.Context, videoIDs []int64) (map[int64]int64, error) {
	out := make(map[int64]int64, len(videoIDs))
	if len(videoIDs) == 0 {
		return out, nil
	}

	// pipeline把多条ZSCORE一次发出去，减少网络往返
	pipe := r.rdb.Pipeline()
	cmds := make([]*redis.FloatCmd, len(videoIDs))
	for i, id := range videoIDs {
		cmds[i] = pipe.ZScore(ctx, viewKey, strconv.FormatInt(id, 10))
	}
	if _, err := pipe.Exec(ctx); err != nil && err != redis.Nil {
		return nil, fmt.Errorf("Hot流redis批量读取视频浏览量: %w", err)
	}

	for i, id := range videoIDs {
		score, err := cmds[i].Result()
		if err == redis.Nil {
			// 没有浏览记录的视频按0参与算分
			out[id] = 0
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("Hot流读取视频%d的浏览量: %w", id, err)
		}
		out[id] = int64(score)
	}
	return out, nil
}

// 编译期检查：只满足Hot自己的端口
var _ domain.HotViewCounter = (*RedisHotViewCounter)(nil)

// 2.Recommend流浏览量infra，实现domain.RecommendationViewCounter
// 当前查询逻辑和Hot一样，但类型和端口都独立；以后推荐流可以换成自己的浏览口径
type RedisRecommendViewCounter struct {
	rdb *redis.Client
}

func NewRedisRecommendViewCounter(rdb *redis.Client) *RedisRecommendViewCounter {
	return &RedisRecommendViewCounter{rdb: rdb}
}

// ViewCounts批量读取推荐候选视频的浏览量。
func (r *RedisRecommendViewCounter) ViewCounts(ctx context.Context, videoIDs []int64) (map[int64]int64, error) {
	out := make(map[int64]int64, len(videoIDs))
	if len(videoIDs) == 0 {
		return out, nil
	}

	pipe := r.rdb.Pipeline()
	cmds := make([]*redis.FloatCmd, len(videoIDs))
	for i, id := range videoIDs {
		cmds[i] = pipe.ZScore(ctx, viewKey, strconv.FormatInt(id, 10))
	}
	if _, err := pipe.Exec(ctx); err != nil && err != redis.Nil {
		return nil, fmt.Errorf("推荐流redis批量读取视频浏览量: %w", err)
	}

	for i, id := range videoIDs {
		score, err := cmds[i].Result()
		if err == redis.Nil {
			out[id] = 0
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("推荐流读取视频%d的浏览量: %w", id, err)
		}
		out[id] = int64(score)
	}
	return out, nil
}

// 编译期检查：只满足Recommend自己的端口
var _ domain.RecommendationViewCounter = (*RedisRecommendViewCounter)(nil)
