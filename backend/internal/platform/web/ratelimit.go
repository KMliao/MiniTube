package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"MiniTube/internal/platform/config"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// tokenBucketScript 在 Redis 中原子检查并扣除本次请求涉及的所有额度桶。
// 任意一个桶不够时都不修改任何桶，避免请求被拒绝后仍消耗其他层级的额度。
// 每个桶用 Hash 保存剩余令牌和最近一次扣额时间；使用 Redis TIME 统一时钟，避免 API 实例时钟偏差。
const tokenBucketScript = `
local clock = redis.call('TIME')
local now = tonumber(clock[1]) + tonumber(clock[2]) / 1000000
local states = {}
local retry_after = 0

for i, key in ipairs(KEYS) do
	local arg = (i - 1) * 4
	local capacity = tonumber(ARGV[arg + 1])
	local refill_rate = tonumber(ARGV[arg + 2])
	local cost = tonumber(ARGV[arg + 3])
	local ttl_ms = tonumber(ARGV[arg + 4])
	local saved = redis.call('HMGET', key, 'tokens', 'updated_at')
	local tokens = tonumber(saved[1]) or capacity
	local updated_at = tonumber(saved[2]) or now
	local elapsed = math.max(0, now - updated_at)
	tokens = math.min(capacity, tokens + elapsed * refill_rate)

	if cost > capacity or refill_rate <= 0 then
		return {0, 2147483647}
	end
	if tokens < cost then
		local wait = math.ceil((cost - tokens) / refill_rate)
		retry_after = math.max(retry_after, wait)
	end
	table.insert(states, {math.max(0, tokens - cost), ttl_ms})
end

if retry_after > 0 then
	return {0, retry_after}
end

for i, key in ipairs(KEYS) do
	local state = states[i]
	redis.call('HSET', key, 'tokens', string.format('%.8f', state[1]), 'updated_at', tostring(now))
	redis.call('PEXPIRE', key, state[2])
end
return {1, 0}
`

const (
	defaultGlobalIPPerMinute       = 1800
	defaultGlobalIPBurst           = 300
	defaultPublicIPPerMinute       = 180
	defaultPublicIPBurst           = 40
	defaultPublicRoutePerMinute    = 120
	defaultPublicRouteBurst        = 30
	defaultUserReadPerMinute       = 240
	defaultUserReadBurst           = 60
	defaultUserReadRoutePerMinute  = 120
	defaultUserReadRouteBurst      = 30
	defaultUserWritePerMinute      = 60
	defaultUserWriteBurst          = 15
	defaultUserWriteRoutePerMinute = 30
	defaultUserWriteRouteBurst     = 10
	defaultAuthPerMinute           = 10
	defaultAuthBurst               = 3
	defaultAuthRoutePerMinute      = 6
	defaultAuthRouteBurst          = 2
	defaultUploadPerMinute         = 6
	defaultUploadBurst             = 2
	defaultPartURLPerMinute        = 600
	defaultPartURLBurst            = 200
	defaultCompletePerMinute       = 6
	defaultCompleteBurst           = 2
	// Feed 滑动会预加载当前项前后内容，播放 URL 额度需要覆盖短时间连续翻页。
	defaultMediaURLPerMinute = 120
	defaultMediaURLBurst     = 30
	defaultCoverURLPerMinute = 600
	defaultCoverURLBurst     = 120
	maxWeightedRequestBody   = 8 * 1024
)

type rateRule struct {
	perMinute int
	burst     int
}

type tokenBucket struct {
	key  string
	rule rateRule
	cost float64
	ttl  time.Duration
}

// RateLimiter 提供全局 IP 兜底、公开接口 IP 限流和登录用户读写限流。
type RateLimiter struct {
	rdb *redis.Client

	globalIP       rateRule
	publicIP       rateRule
	publicRoute    rateRule
	userRead       rateRule
	userReadRoute  rateRule
	userWrite      rateRule
	userWriteRoute rateRule
	authAttempt    rateRule
	authRoute      rateRule
	uploadCreate   rateRule
	partURL        rateRule
	uploadComplete rateRule
	mediaURL       rateRule
	coverURL       rateRule
}

// NewRateLimiter 根据配置创建分层限流器；缺失或非正数配置会使用代码中的安全默认值。
func NewRateLimiter(rdb *redis.Client, cfg config.RateLimitConfig) *RateLimiter {
	partURLRule := configuredRule(cfg.UploadPartURL, defaultPartURLPerMinute, defaultPartURLBurst)
	// application 单次最多签发 100 个分片 URL，因此桶容量至少覆盖一个合法批次。
	if partURLRule.burst < 100 {
		partURLRule.burst = 100
	}
	return &RateLimiter{
		rdb:            rdb,
		globalIP:       configuredRule(cfg.GlobalIP, defaultGlobalIPPerMinute, defaultGlobalIPBurst),
		publicIP:       configuredRule(cfg.PublicIP, defaultPublicIPPerMinute, defaultPublicIPBurst),
		publicRoute:    configuredRule(cfg.PublicRoute, defaultPublicRoutePerMinute, defaultPublicRouteBurst),
		userRead:       configuredRule(cfg.UserRead, defaultUserReadPerMinute, defaultUserReadBurst),
		userReadRoute:  configuredRule(cfg.UserReadRoute, defaultUserReadRoutePerMinute, defaultUserReadRouteBurst),
		userWrite:      configuredRule(cfg.UserWrite, defaultUserWritePerMinute, defaultUserWriteBurst),
		userWriteRoute: configuredRule(cfg.UserWriteRoute, defaultUserWriteRoutePerMinute, defaultUserWriteRouteBurst),
		authAttempt:    configuredRule(cfg.AuthAttempt, defaultAuthPerMinute, defaultAuthBurst),
		authRoute:      configuredRule(cfg.AuthRoute, defaultAuthRoutePerMinute, defaultAuthRouteBurst),
		uploadCreate:   configuredRule(cfg.UploadCreate, defaultUploadPerMinute, defaultUploadBurst),
		partURL:        partURLRule,
		uploadComplete: configuredRule(cfg.UploadComplete, defaultCompletePerMinute, defaultCompleteBurst),
		mediaURL:       configuredRule(cfg.MediaURL, defaultMediaURLPerMinute, defaultMediaURLBurst),
		coverURL:       configuredRule(cfg.CoverURL, defaultCoverURLPerMinute, defaultCoverURLBurst),
	}
}

func configuredRule(cfg config.RateLimitRuleConfig, defaultPerMinute, defaultBurst int) rateRule {
	perMinute := cfg.PerMinute
	if perMinute <= 0 {
		perMinute = defaultPerMinute
	}
	burst := cfg.Burst
	if burst <= 0 {
		burst = defaultBurst
	}
	return rateRule{perMinute: perMinute, burst: burst}
}

// GlobalIP 按客户端 IP 统计所有 API 请求，作为阻挡异常洪峰的最后一道兜底。
func (l *RateLimiter) GlobalIP() gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		l.enforce(c, "ip", "global", []tokenBucket{l.bucket("ip", ip, "global", l.globalIP, 1)})
	}
}

// PublicRead 对公开读接口同时设置 IP 总额度和稳定路由额度。
func (l *RateLimiter) PublicRead(route string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		buckets := []tokenBucket{
			l.bucket("ip", ip, "public:all", l.publicIP, 1),
			l.bucket("ip", ip, "public:"+route, l.publicRoute, 1),
		}
		l.enforce(c, "ip", route, buckets)
	}
}

// PublicMedia 对播放 URL 设置较低的独立额度，并继续受公开 IP 总额度约束。
// 播放会消耗对象存储带宽，和封面签发 URL 的成本不同，所以不共用额度。
func (l *RateLimiter) PublicMedia(route string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		buckets := []tokenBucket{
			l.bucket("ip", ip, "public:all", l.publicIP, 1),
			l.bucket("ip", ip, "media:"+route, l.mediaURL, 1),
		}
		l.enforce(c, "ip", route, buckets)
	}
}

// PublicCover 单独限制封面临时 URL 的签发。
// 封面是小图，签发 URL 本身只做本地 HMAC；不需要和视频播放共享 30/min 的低额度。
// 全站 IP 兜底仍由 GlobalIP 中间件负责，因此这里只保留封面专属桶。
func (l *RateLimiter) PublicCover(route string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		l.enforce(c, "ip", route, []tokenBucket{
			l.bucket("ip", ip, "cover:"+route, l.coverURL, 1),
		})
	}
}

// AuthAttempt 按 IP 限制注册和登录尝试；路由分桶避免注册与登录互相消耗专属额度。
func (l *RateLimiter) AuthAttempt(route string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		buckets := []tokenBucket{
			l.bucket("ip", ip, "auth:all", l.authAttempt, 1),
			l.bucket("ip", ip, "auth:"+route, l.authRoute, 1),
		}
		l.enforce(c, "ip", route, buckets)
	}
}

// UserRead 在鉴权之后按用户统计读请求，并额外限制每个稳定路由的调用频率。
func (l *RateLimiter) UserRead(route string) gin.HandlerFunc {
	return l.userScoped(route, "read:all", l.userRead, l.userReadRoute, func(*gin.Context) float64 { return 1 })
}

// UserWrite 同时受用户级写操作总额度和单个操作额度约束，换接口也不能绕过总额度。
func (l *RateLimiter) UserWrite(route string) gin.HandlerFunc {
	return l.userScoped(route, "write:all", l.userWrite, l.userWriteRoute, func(*gin.Context) float64 { return 1 })
}

// UserUploadCreate 限制创建上传任务，避免大量创建对象和存储会话。
func (l *RateLimiter) UserUploadCreate() gin.HandlerFunc {
	return l.userScoped("video:upload:create", "write:all", l.userWrite, l.uploadCreate, func(*gin.Context) float64 { return 1 })
}

// UserPartURL 按请求体中的 part_numbers 数量计费，签发 50 个 URL 会消耗 50 个令牌。
func (l *RateLimiter) UserPartURL() gin.HandlerFunc {
	return l.userScoped("video:upload:part_urls", "write:all", l.userWrite, l.partURL, jsonArrayCost("part_numbers", 100))
}

// UserUploadComplete 限制完成上传操作，避免高成本对象存储合并请求被重复触发。
func (l *RateLimiter) UserUploadComplete() gin.HandlerFunc {
	return l.userScoped("video:upload:complete", "write:all", l.userWrite, l.uploadComplete, func(*gin.Context) float64 { return 1 })
}

func (l *RateLimiter) userScoped(route, aggregateName string, aggregateRule, routeRule rateRule, cost func(*gin.Context) float64) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := UserIDFrom(c)
		if !ok {
			WriteError(c, http.StatusUnauthorized, "需要登录后操作")
			return
		}
		principal := strconv.FormatInt(userID, 10)
		buckets := []tokenBucket{
			l.bucket("user", principal, aggregateName, aggregateRule, 1),
			l.bucket("user", principal, route, routeRule, cost(c)),
		}
		l.enforce(c, "user", route, buckets)
	}
}

func (l *RateLimiter) bucket(scope, principal, name string, rule rateRule, cost float64) tokenBucket {
	refillPerSecond := float64(rule.perMinute) / 60
	// 令牌桶至少要存活到空桶完全补满的时间，否则过早过期会意外恢复整桶额度。
	ttl := time.Duration(math.Ceil(float64(rule.burst)/refillPerSecond*2*1000)) * time.Millisecond
	if ttl < time.Minute {
		ttl = time.Minute
	}
	return tokenBucket{
		key:  rateLimitKey(scope, principal, name),
		rule: rule,
		cost: cost,
		ttl:  ttl,
	}
}

func (l *RateLimiter) enforce(c *gin.Context, scope, route string, buckets []tokenBucket) {
	keys := make([]string, 0, len(buckets))
	args := make([]any, 0, len(buckets)*4)
	for _, bucket := range buckets {
		keys = append(keys, bucket.key)
		args = append(args,
			bucket.rule.burst,
			float64(bucket.rule.perMinute)/60,
			bucket.cost,
			bucket.ttl.Milliseconds(),
		)
	}

	if l.rdb == nil {
		slog.WarnContext(c.Request.Context(), "Redis 客户端未初始化，暂时放行限流请求", "scope", scope, "route", route)
		c.Next()
		return
	}
	result, err := l.rdb.Eval(c.Request.Context(), tokenBucketScript, keys, args...).Slice()
	if err != nil {
		// Redis 不可用时沿用项目当前的 fail-open 策略，避免限流依赖故障导致全站不可用。
		slog.WarnContext(c.Request.Context(), "执行限流检查失败，暂时放行请求", "scope", scope, "route", route, "error", err)
		c.Next()
		return
	}
	if len(result) != 2 {
		slog.WarnContext(c.Request.Context(), "限流脚本返回格式无效，暂时放行请求", "scope", scope, "route", route)
		c.Next()
		return
	}
	allowed, allowedOK := redisInt64(result[0])
	retryAfter, retryOK := redisInt64(result[1])
	if !allowedOK || !retryOK {
		slog.WarnContext(c.Request.Context(), "限流脚本结果类型无效，暂时放行请求", "scope", scope, "route", route)
		c.Next()
		return
	}
	if allowed == 1 {
		c.Next()
		return
	}
	if retryAfter < 1 {
		retryAfter = 1
	}
	c.Header("Retry-After", strconv.FormatInt(retryAfter, 10))
	WriteError(c, http.StatusTooManyRequests, "请求过于频繁，请稍后重试")
}

func redisInt64(value any) (int64, bool) {
	switch v := value.(type) {
	case int64:
		return v, true
	case string:
		parsed, err := strconv.ParseInt(v, 10, 64)
		return parsed, err == nil
	default:
		return 0, false
	}
}

func rateLimitKey(scope, principal, rule string) string {
	// 对 IP 和用户 ID 做摘要，令 Redis key 长度稳定，也不把真实 IP 原文暴露在 key 中。
	principalHash := sha256.Sum256([]byte(principal))
	return fmt.Sprintf("ratelimit:%s:%x:%s", scope, principalHash[:12], rule)
}

func jsonArrayCost(field string, maximum int) func(*gin.Context) float64 {
	return func(c *gin.Context) float64 {
		if c.Request.Body == nil {
			return 1
		}
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxWeightedRequestBody+1))
		c.Request.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), c.Request.Body))
		if err != nil || len(body) > maxWeightedRequestBody {
			return float64(maximum)
		}
		var payload map[string]json.RawMessage
		if err := json.Unmarshal(body, &payload); err != nil {
			return 1
		}
		var values []json.RawMessage
		if err := json.Unmarshal(payload[field], &values); err != nil || len(values) == 0 {
			return 1
		}
		if len(values) > maximum {
			return float64(maximum)
		}
		return float64(len(values))
	}
}
