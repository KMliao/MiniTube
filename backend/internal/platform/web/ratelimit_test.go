package web

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"MiniTube/internal/platform/config"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func TestConfiguredRuleUsesDefaultsAndExplicitValues(t *testing.T) {
	if got := configuredRule(config.RateLimitRuleConfig{}, 120); got != (rateRule{perMinute: 120}) {
		t.Fatalf("空配置应使用默认值，得到 %+v", got)
	}
	if got := configuredRule(config.RateLimitRuleConfig{PerMinute: 90}, 120); got != (rateRule{perMinute: 90}) {
		t.Fatalf("显式配置应被保留，得到 %+v", got)
	}
}

func TestRateLimiterUsesCompressedDefaults(t *testing.T) {
	limiter := NewRateLimiter(nil, config.RateLimitConfig{})
	if limiter.globalIP.perMinute != 6000 || limiter.publicIP.perMinute != 1200 ||
		limiter.authAttempt.perMinute != 20 || limiter.userRead.perMinute != 600 ||
		limiter.userWrite.perMinute != 300 {
		t.Fatalf("压缩后的默认额度不正确: global=%+v public=%+v auth=%+v read=%+v write=%+v",
			limiter.globalIP, limiter.publicIP, limiter.authAttempt, limiter.userRead, limiter.userWrite)
	}
	low := NewRateLimiter(nil, config.RateLimitConfig{
		UserWrite: config.RateLimitRuleConfig{PerMinute: 20},
	})
	if low.userWrite.perMinute != partURLMinimumLimit {
		t.Fatalf("写窗口应至少覆盖单批 100 个分片 URL: %+v", low.userWrite)
	}
}

func TestRateLimitKeyIsStableAndDoesNotContainPrincipal(t *testing.T) {
	first := rateLimitKey("ip", "203.0.113.7", "public")
	if first != rateLimitKey("ip", "203.0.113.7", "public") {
		t.Fatal("相同来源和规则应生成相同 Redis key")
	}
	if strings.Contains(first, "203.0.113.7") {
		t.Fatalf("Redis key 不应暴露原始 IP：%s", first)
	}
	if first == rateLimitKey("ip", "203.0.113.7", "auth") {
		t.Fatal("不同限流窗口应使用不同 Redis key")
	}
}

func TestJSONArrayCostChargesItemCountAndRestoresRequestBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name string
		body string
		want int
	}{
		{name: "批量分片", body: `{"part_numbers":[1,2,3]}`, want: 3},
		{name: "无效JSON仍计一次", body: `{`, want: 1},
		{name: "空列表仍计一次", body: `{"part_numbers":[]}`, want: 1},
		{name: "超出单次上限时封顶", body: `{"part_numbers":[1,2,3,4]}`, want: 3},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.body))
			got := jsonArrayCost("part_numbers", 3)(ctx)
			if got != tt.want {
				t.Fatalf("计费数量 = %v，期望 %v", got, tt.want)
			}
			restored, err := io.ReadAll(ctx.Request.Body)
			if err != nil {
				t.Fatalf("读取恢复后的请求体: %v", err)
			}
			if string(restored) != tt.body {
				t.Fatalf("限流检查不应消费请求体：得到 %q，期望 %q", restored, tt.body)
			}
		})
	}
}

func TestLimiterFailsOpenWhenRedisClientIsUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(NewRateLimiter(nil, config.RateLimitConfig{}).GlobalIP())
	engine.GET("/resource", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/resource", nil))
	if response.Code != http.StatusNoContent {
		t.Fatalf("Redis 不可用时应 fail-open，状态码 = %d", response.Code)
	}
}

// 该集成测试只使用专用测试 Redis 的 DB 15；未设置地址时默认跳过，避免触碰开发数据。
func TestSlidingWindowScriptRejectsWhenFullAndReturnsRetryAfter(t *testing.T) {
	client := testRateLimitRedis(t)
	ctx := context.Background()
	key := fmt.Sprintf("test:ratelimit:%d:full", time.Now().UnixNano())
	t.Cleanup(func() { _ = client.Del(ctx, key).Err() })

	serverTime, err := client.Time(ctx).Result()
	if err != nil {
		t.Fatalf("读取 Redis 时间: %v", err)
	}
	nowMs := float64(serverTime.UnixMilli())
	if err := client.ZAdd(ctx, key,
		redis.Z{Score: nowMs, Member: "seed-1"},
		redis.Z{Score: nowMs, Member: "seed-2"},
	).Err(); err != nil {
		t.Fatalf("准备滑动窗口: %v", err)
	}

	result, err := client.Eval(ctx, slidingWindowScript, []string{key},
		"test-request-rejected", 2, 60000, 1).Slice()
	if err != nil {
		t.Fatalf("执行滑动窗口检查脚本: %v", err)
	}
	if len(result) != 2 {
		t.Fatalf("脚本返回值长度 = %d，期望 2", len(result))
	}
	allowed, ok := redisInt64(result[0])
	if !ok || allowed != 0 {
		t.Fatalf("窗口已满时应拒绝请求，返回值 = %#v", result)
	}
	if retryAfter, ok := redisInt64(result[1]); !ok || retryAfter <= 0 {
		t.Fatalf("拒绝请求应返回正数重试秒数，返回值 = %#v", result)
	}
	count, err := client.ZCard(ctx, key).Result()
	if err != nil {
		t.Fatalf("读取滑动窗口: %v", err)
	}
	if count != 2 {
		t.Fatalf("拒绝请求时不应写入新记录，当前数量 = %d", count)
	}
}

func TestSlidingWindowScriptChargesWeightedCost(t *testing.T) {
	client := testRateLimitRedis(t)
	ctx := context.Background()
	key := fmt.Sprintf("test:ratelimit:%d:weighted", time.Now().UnixNano())
	t.Cleanup(func() { _ = client.Del(ctx, key).Err() })

	first, err := client.Eval(ctx, slidingWindowScript, []string{key},
		"request-1", 100, 60000, 60).Slice()
	if err != nil {
		t.Fatalf("执行第一次加权检查: %v", err)
	}
	if allowed, ok := redisInt64(first[0]); !ok || allowed != 1 {
		t.Fatalf("空窗口写入 60 应通过，返回值 = %#v", first)
	}
	if count, err := client.ZCard(ctx, key).Result(); err != nil || count != 60 {
		t.Fatalf("加权请求应写入 60 个成员，count=%d err=%v", count, err)
	}
	second, err := client.Eval(ctx, slidingWindowScript, []string{key},
		"request-2", 100, 60000, 50).Slice()
	if err != nil {
		t.Fatalf("执行第二次加权检查: %v", err)
	}
	if allowed, ok := redisInt64(second[0]); !ok || allowed != 0 {
		t.Fatalf("60 + 50 超过额度 100 应拒绝，返回值 = %#v", second)
	}
	if count, err := client.ZCard(ctx, key).Result(); err != nil || count != 60 {
		t.Fatalf("拒绝后窗口仍应只有 60 个成员，count=%d err=%v", count, err)
	}
}

func TestSlidingWindowScriptDropsExpiredEntries(t *testing.T) {
	client := testRateLimitRedis(t)
	ctx := context.Background()
	key := fmt.Sprintf("test:ratelimit:%d:expired", time.Now().UnixNano())
	t.Cleanup(func() { _ = client.Del(ctx, key).Err() })

	serverTime, err := client.Time(ctx).Result()
	if err != nil {
		t.Fatalf("读取 Redis 时间: %v", err)
	}
	nowMs := serverTime.UnixMilli()
	if err := client.ZAdd(ctx, key,
		redis.Z{Score: float64(nowMs - 61000), Member: "expired"},
		redis.Z{Score: float64(nowMs), Member: "recent"},
	).Err(); err != nil {
		t.Fatalf("准备滑动窗口记录: %v", err)
	}

	result, err := client.Eval(ctx, slidingWindowScript, []string{key},
		"test-request-allowed", 2, 60000, 1).Slice()
	if err != nil {
		t.Fatalf("执行滑动窗口检查脚本: %v", err)
	}
	allowed, ok := redisInt64(result[0])
	if !ok || allowed != 1 {
		t.Fatalf("窗口外的旧记录应被清理后放行，返回值 = %#v", result)
	}
	if count, err := client.ZCard(ctx, key).Result(); err != nil || count != 2 {
		t.Fatalf("窗口内应保留 recent 和新请求两条记录，count=%d err=%v", count, err)
	}
}

func TestSlidingWindowMiddlewareReturns429AndRetryAfter(t *testing.T) {
	client := testRateLimitRedis(t)
	gin.SetMode(gin.TestMode)
	limiter := NewRateLimiter(client, config.RateLimitConfig{
		GlobalIP: config.RateLimitRuleConfig{PerMinute: 1},
	})
	engine := gin.New()
	engine.Use(limiter.GlobalIP())
	engine.GET("/limited", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	remoteIP := fmt.Sprintf("198.51.100.%d", time.Now().UnixNano()%250+1)
	request := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/limited", nil)
		req.RemoteAddr = net.JoinHostPort(remoteIP, "1234")
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, req)
		return response
	}
	if response := request(); response.Code != http.StatusNoContent {
		t.Fatalf("第一条请求应通过，状态码 = %d", response.Code)
	}
	response := request()
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("第二条请求应被限流，状态码 = %d", response.Code)
	}
	if retryAfter := response.Header().Get("Retry-After"); retryAfter == "" || retryAfter == "0" {
		t.Fatalf("429 响应应给出正数 Retry-After，得到 %q", retryAfter)
	}
}

func testRateLimitRedis(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("MINITUBE_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("设置 MINITUBE_TEST_REDIS_ADDR 后运行限流 Redis 集成测试")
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
