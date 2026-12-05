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
	if got := configuredRule(config.RateLimitRuleConfig{}, 120, 30); got != (rateRule{perMinute: 120, burst: 30}) {
		t.Fatalf("空配置应使用默认值，得到 %+v", got)
	}
	if got := configuredRule(config.RateLimitRuleConfig{PerMinute: 90, Burst: 12}, 120, 30); got != (rateRule{perMinute: 90, burst: 12}) {
		t.Fatalf("显式配置应被保留，得到 %+v", got)
	}
}

func TestRateLimiterSplitsPlayAndCoverDefaults(t *testing.T) {
	limiter := NewRateLimiter(nil, config.RateLimitConfig{})
	if limiter.mediaURL != (rateRule{perMinute: defaultMediaURLPerMinute, burst: defaultMediaURLBurst}) {
		t.Fatalf("播放额度应覆盖 Feed 连续滑动: %+v", limiter.mediaURL)
	}
	if limiter.mediaURL.perMinute != 120 || limiter.mediaURL.burst != 30 {
		t.Fatalf("播放默认额度 = %+v, want 120/min burst 30", limiter.mediaURL)
	}
	if limiter.coverURL != (rateRule{perMinute: defaultCoverURLPerMinute, burst: defaultCoverURLBurst}) {
		t.Fatalf("封面默认额度不正确: %+v", limiter.coverURL)
	}
}

func TestRateLimitKeyIsStableAndDoesNotContainPrincipal(t *testing.T) {
	first := rateLimitKey("ip", "203.0.113.7", "public:feed")
	if first != rateLimitKey("ip", "203.0.113.7", "public:feed") {
		t.Fatal("相同来源和规则应生成相同 Redis key")
	}
	if strings.Contains(first, "203.0.113.7") {
		t.Fatalf("Redis key 不应暴露原始 IP：%s", first)
	}
	if first == rateLimitKey("ip", "203.0.113.7", "public:video") {
		t.Fatal("不同稳定路由应使用不同 Redis key")
	}
}

func TestJSONArrayCostChargesItemCountAndRestoresRequestBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name string
		body string
		want float64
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
func TestTokenBucketScriptChecksAllBucketsAtomically(t *testing.T) {
	client := testRateLimitRedis(t)
	ctx := context.Background()
	prefix := fmt.Sprintf("test:ratelimit:%d", time.Now().UnixNano())
	firstKey, secondKey := prefix+":first", prefix+":second"
	t.Cleanup(func() { _ = client.Del(ctx, firstKey, secondKey).Err() })

	serverTime, err := client.Time(ctx).Result()
	if err != nil {
		t.Fatalf("读取 Redis 时间: %v", err)
	}
	now := float64(serverTime.UnixNano()) / float64(time.Second)
	if err := client.HSet(ctx, firstKey, "tokens", "1", "updated_at", fmt.Sprintf("%.8f", now)).Err(); err != nil {
		t.Fatalf("准备第一个令牌桶: %v", err)
	}
	if err := client.HSet(ctx, secondKey, "tokens", "0", "updated_at", fmt.Sprintf("%.8f", now)).Err(); err != nil {
		t.Fatalf("准备第二个令牌桶: %v", err)
	}

	result, err := client.Eval(ctx, tokenBucketScript, []string{firstKey, secondKey},
		1, 1, 1, 60000,
		1, 1, 1, 60000,
	).Slice()
	if err != nil {
		t.Fatalf("执行多桶扣额脚本: %v", err)
	}
	if len(result) != 2 {
		t.Fatalf("脚本返回值长度 = %d，期望 2", len(result))
	}
	allowed, ok := redisInt64(result[0])
	if !ok || allowed != 0 {
		t.Fatalf("第二个桶不足时应拒绝请求，返回值 = %#v", result)
	}
	firstTokens, err := client.HGet(ctx, firstKey, "tokens").Float64()
	if err != nil {
		t.Fatalf("读取第一个令牌桶: %v", err)
	}
	if firstTokens != 1 {
		t.Fatalf("拒绝请求时第一个桶不应被扣除，剩余令牌 = %v", firstTokens)
	}
}

func TestTokenBucketMiddlewareReturns429AndRetryAfter(t *testing.T) {
	client := testRateLimitRedis(t)
	gin.SetMode(gin.TestMode)
	limiter := NewRateLimiter(client, config.RateLimitConfig{
		GlobalIP: config.RateLimitRuleConfig{PerMinute: 1, Burst: 1},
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
