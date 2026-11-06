package infrastructure

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// 只有显式提供专用测试 Redis 时才运行，避免误写开发环境的浏览量数据。
func viewCounterRedisTestClient(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("MINITUBE_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("设置 MINITUBE_TEST_REDIS_ADDR 后运行 Redis 播放会话集成测试")
	}

	db := 15
	if raw := os.Getenv("MINITUBE_TEST_REDIS_DB"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			t.Fatalf("MINITUBE_TEST_REDIS_DB 不合法: %q", raw)
		}
		db = parsed
	}
	client := redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: os.Getenv("MINITUBE_TEST_REDIS_PASSWORD"),
		DB:       db,
	})
	t.Cleanup(func() { _ = client.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatalf("连接测试 Redis 失败: %v", err)
	}
	return client
}

func TestRedisViewCounterCountsPlaybackSessionOnceIntegration(t *testing.T) {
	client := viewCounterRedisTestClient(t)
	ctx := context.Background()
	videoID := time.Now().UnixNano()
	firstSessionID := fmt.Sprintf("%032x", uint64(videoID))
	secondSessionID := fmt.Sprintf("%032x", uint64(videoID)+1)
	firstSessionKey := fmt.Sprintf("%s:%d:%s", viewSessionKeyPrefix, videoID, firstSessionID)
	secondSessionKey := fmt.Sprintf("%s:%d:%s", viewSessionKeyPrefix, videoID, secondSessionID)
	videoMember := strconv.FormatInt(videoID, 10)
	t.Cleanup(func() {
		_ = client.Del(ctx, firstSessionKey, secondSessionKey).Err()
		_ = client.ZRem(ctx, viewCounterKey, videoMember).Err()
	})

	counter := NewRedisViewCounter(client)
	// 并发重试同一轮播放，只允许一个请求真正增加浏览量。
	const retryCount = 20
	var wait sync.WaitGroup
	errs := make(chan error, retryCount)
	for i := 0; i < retryCount; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			errs <- counter.IncrViewOnce(ctx, videoID, firstSessionID)
		}()
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("IncrViewOnce() 重试时失败: %v", err)
		}
	}

	// 用户重新进入同一视频时会使用新的播放会话，应当再计一次。
	if err := counter.IncrViewOnce(ctx, videoID, secondSessionID); err != nil {
		t.Fatalf("IncrViewOnce() 新播放会话失败: %v", err)
	}
	count, err := client.ZScore(ctx, viewCounterKey, videoMember).Result()
	if err != nil {
		t.Fatalf("读取测试浏览量失败: %v", err)
	}
	if count != 2 {
		t.Fatalf("浏览量 = %v，期望同一会话并发重试只计一次、不同会话再计一次后为 2", count)
	}
}
