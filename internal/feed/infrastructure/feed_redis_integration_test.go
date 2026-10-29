package infrastructure

import (
	"MiniTube/internal/feed/domain"
	videoinfra "MiniTube/internal/video/infrastructure"
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// 只有显式提供专用测试Redis时才运行，默认测试不会写入开发环境的Redis。
func redisIntegrationClient(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("MINITUBE_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("设置 MINITUBE_TEST_REDIS_ADDR 后运行 Redis 集成测试")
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
		t.Fatalf("连接测试Redis失败: %v", err)
	}
	return client
}

func TestRedisHotRankingSnapshotIntegration(t *testing.T) {
	client := redisIntegrationClient(t)
	ctx := context.Background()
	key := fmt.Sprintf("test:feed:hot:%d", time.Now().UnixNano())
	ranking := &RedisHotFeedRanking{rdb: client, key: key}
	t.Cleanup(func() { _ = client.Del(ctx, key, key+":building").Err() })

	want := domain.HotRankingEntry{
		VideoID: 73, Score: 8.25, LikeCount: 9, CommentCount: 4, ViewCount: 105,
	}
	if err := ranking.Rebuild(ctx, []domain.HotRankingEntry{want}); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	entries, err := ranking.Top(ctx)
	if err != nil {
		t.Fatalf("Top() error = %v", err)
	}
	if len(entries) != 1 || entries[0].VideoID != want.VideoID || entries[0].Score != want.Score ||
		entries[0].LikeCount != want.LikeCount || entries[0].CommentCount != want.CommentCount || entries[0].ViewCount != want.ViewCount {
		t.Fatalf("Redis 热榜往返快照不匹配: got=%+v want=%+v", entries, want)
	}

	// 旧格式 member 即使被误写进新Key，也必须报错，不能把缺失计数当作0继续返回。
	if err := client.Del(ctx, key).Err(); err != nil {
		t.Fatalf("清理测试榜单: %v", err)
	}
	if err := client.ZAdd(ctx, key, redis.Z{Score: 1, Member: fmt.Sprintf("%020d", want.VideoID)}).Err(); err != nil {
		t.Fatalf("写入旧格式 member: %v", err)
	}
	if _, err := ranking.Top(ctx); err == nil {
		t.Fatal("Top() 接受了旧格式热榜 member")
	}
}

func TestRedisRecommendationSnapshotIntegration(t *testing.T) {
	client := redisIntegrationClient(t)
	ctx := context.Background()
	userID := time.Now().UnixNano()
	sessionID := fmt.Sprintf("%032x", uint64(time.Now().UnixNano()))
	key := recommendKey(userID, sessionID)
	repository := NewRedisRecommendationFeed(client)
	t.Cleanup(func() { _ = client.Del(ctx, key, key+":building").Err() })

	want := domain.RecommendationEntry{
		VideoID: 81, Score: 19.5, Reasons: []string{"engagement"},
		LikeCount: 11, CommentCount: 5, ViewCount: 230,
	}
	if err := repository.Reset(ctx, userID, sessionID, []domain.RecommendationEntry{want}); err != nil {
		t.Fatalf("Reset() error = %v", err)
	}
	entries, hasMore, err := repository.Page(ctx, userID, sessionID, 0, 10)
	if err != nil {
		t.Fatalf("Page() error = %v", err)
	}
	if hasMore || len(entries) != 1 || entries[0].VideoID != want.VideoID || entries[0].Score != want.Score ||
		entries[0].LikeCount != want.LikeCount || entries[0].CommentCount != want.CommentCount || entries[0].ViewCount != want.ViewCount {
		t.Fatalf("Redis 推荐会话往返快照不匹配: entries=%+v hasMore=%v", entries, hasMore)
	}

	// 新会话Key内若残留旧格式 member，读取必须失败，避免展示零值快照。
	if err := client.Del(ctx, key).Err(); err != nil {
		t.Fatalf("清理测试会话: %v", err)
	}
	legacy := fmt.Sprintf(`{"order_id":"%020d","video_id":%d,"reasons":[]}`, want.VideoID, want.VideoID)
	if err := client.ZAdd(ctx, key, redis.Z{Score: want.Score, Member: legacy}).Err(); err != nil {
		t.Fatalf("写入旧格式推荐 member: %v", err)
	}
	if _, _, err := repository.Page(ctx, userID, sessionID, 0, 10); err == nil {
		t.Fatal("Page() 接受了缺少统计快照版本的旧推荐 member")
	}
}

func TestRedisViewCounterUsesSameUnversionedKeyForWriteAndRead(t *testing.T) {
	client := redisIntegrationClient(t)
	ctx := context.Background()
	videoID := time.Now().UnixNano()
	member := fmt.Sprintf("%d", videoID)
	t.Cleanup(func() { _ = client.ZRem(ctx, viewKey, member).Err() })

	writer := videoinfra.NewRedisViewCounter(client)
	readers := []domain.HotViewCounter{
		NewRedisHotViewCounter(client),
		NewRedisRecommendViewCounter(client),
	}
	if err := writer.IncrView(ctx, videoID); err != nil {
		t.Fatalf("IncrView() error = %v", err)
	}
	for _, reader := range readers {
		counts, err := reader.ViewCounts(ctx, []int64{videoID})
		if err != nil {
			t.Fatalf("ViewCounts() error = %v", err)
		}
		if counts[videoID] != 1 {
			t.Fatalf("浏览量读写 key 不一致，video %d 的计数 = %d", videoID, counts[videoID])
		}
	}
}
