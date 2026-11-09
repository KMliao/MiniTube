package infrastructure

import (
	"MiniTube/internal/video/domain"
	"context"
	mrand "math/rand/v2"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// 用redis实现视频缓存domain要求的接口（存，取，删，负缓存）

type RedisVideoCache struct {
	// 持有redis对象
	rdb         *redis.Client
	// 视频缓存TTL
	videoTTL    time.Duration
	// 负缓存TTL
	notFoundTTL time.Duration
}

func NewRedisVideoCache(rdb *redis.Client, videoTTL, notFoundTTL time.Duration) *RedisVideoCache {
	// TTL忘记设置的兜底
	if videoTTL <= 0 {
		videoTTL = 10 * time.Minute
	}
	if notFoundTTL <= 0 {
		notFoundTTL = 30 * time.Second
	}
	return &RedisVideoCache{rdb: rdb, videoTTL: videoTTL, notFoundTTL: notFoundTTL}
}

// 常量
const (
	// 视频缓存Key的前缀，用的时候拼上视频id
	videoCacheKeyPrefix = "video:detail:"
	// 负缓存的固定Value，如果value是这个值就表示视频不存在，以\x00开头防止撞车正常value
	videoNotFoundValue = "\x00not-found"
)

// 两个工具函数
// 扰动TTL，防止雪崩，幅度±10%
func withJitter(base time.Duration) time.Duration {
	if base <= 0 {
		return base
	}
	permille := int64(mrand.IntN(2000)) - 1000
	return base + base*time.Duration(permille)/10000
}

// 生成视频缓存Key
func videoCacheKey(id int64) string {
	// 拼接视频缓存Key前缀和视频id
	return fmt.Sprintf("%s%d", videoCacheKeyPrefix, id)
}

// 成员函数部分
// 按视频id尝试拿一个视频缓存
func (c *RedisVideoCache) Get(ctx context.Context, id int64) (*domain.Video, error) {
	val, err := c.rdb.Get(ctx, videoCacheKey(id)).Result()
	if err != nil {
		// 进一步判断一下错误类型，翻译成领域错误
		if errors.Is(err, redis.Nil) {
			return nil, domain.ErrCacheMiss
		}
		return nil, fmt.Errorf("从redis获取视频 %d: %w", id, err)
	}
	// 看一下值是不是负缓存
	if val == videoNotFoundValue {
		return nil, domain.ErrCachedNotFound
	}
	// 准备一个视频对象，将取出的视频反序列化到上面（是的redis里面只能存string，所以要序列化之后塞进去）
	var video domain.Video
	if err := json.Unmarshal([]byte(val), &video); err != nil {
		return nil, domain.ErrCacheMiss
	}
	return &video, nil
}

// 往redis里放一个视频
func (c *RedisVideoCache) Put(ctx context.Context, id int64, video *domain.Video) error {
	// 序列化视频对象作为value
	data, err := json.Marshal(video)
	if err != nil {
		return fmt.Errorf("序列化video %d: %w", id, err)
	}
	// 调用工具函数得到视频Key和扰动后的TTL, 存入redis
	if err := c.rdb.Set(ctx, videoCacheKey(id), data, withJitter(c.videoTTL)).Err(); err != nil {
		return fmt.Errorf("在redis中存入视频 %d: %w", id, err)
	}
	return nil
}

// 从redis中删掉指定视频缓存
func (c *RedisVideoCache) Invalidate(ctx context.Context, id int64) error {
	if err := c.rdb.Del(ctx, videoCacheKey(id)).Err(); err != nil {
		return fmt.Errorf("失效视频%d的详情缓存: %w", id, err)
	}
	return nil
}

// 给不存在的视频写入负缓存
func (c *RedisVideoCache) PutNotFound(ctx context.Context, id int64) error {
	// 同样视频Key + 扰动TTL，但是此时Value是固定表示“空”的值
	if err := c.rdb.Set(ctx, videoCacheKey(id), videoNotFoundValue, withJitter(c.notFoundTTL)).Err(); err != nil {
		return fmt.Errorf("为视频%d设置空缓存: %w", id, err)
	}
	return nil
}
