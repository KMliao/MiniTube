package web

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"MiniTube/internal/platform/config"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// slidingWindowScript 在 Redis 中用 ZSET 实现精确滑动窗口限流。
// 每个请求按消耗额度写入若干日志成员，score 为 Redis 服务器时间毫秒戳；
// 先清理窗口外的旧记录，再检查所有额度，任意一个超限都不会给任何桶写入新记录。
const slidingWindowScript = `
local clock = redis.call('TIME')
local now_ms = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)
local request_id = ARGV[1]
local states = {}
local retry_after_ms = 0

for i, key in ipairs(KEYS) do
	local arg = 2 + (i - 1) * 3
	local limit = tonumber(ARGV[arg])
	local window_ms = tonumber(ARGV[arg + 1])
	local cost = tonumber(ARGV[arg + 2])
	local cutoff = now_ms - window_ms
	redis.call('ZREMRANGEBYSCORE', key, '-inf', '(' .. string.format('%d', cutoff))
	local current = redis.call('ZCARD', key)

	if cost > limit then
		if window_ms > retry_after_ms then
			retry_after_ms = window_ms
		end
	elseif current + cost > limit then
		local need = current + cost - limit
		local oldest = redis.call('ZRANGE', key, 0, need - 1, 'WITHSCORES')
		local expire_at = tonumber(oldest[#oldest]) or now_ms
		local wait = expire_at + window_ms - now_ms
		if wait > retry_after_ms then
			retry_after_ms = wait
		end
	end
	table.insert(states, {key, cost, window_ms})
end

if retry_after_ms > 0 then
	local retry_after = math.ceil(retry_after_ms / 1000)
	if retry_after < 1 then
		retry_after = 1
	end
	return {0, retry_after}
end

for i, state in ipairs(states) do
	local key = state[1]
	local cost = state[2]
	local window_ms = state[3]
	for j = 0, cost - 1 do
		redis.call('ZADD', key, now_ms, request_id .. ':' .. i .. ':' .. j)
	end
	redis.call('PEXPIRE', key, window_ms + 1000)
end
return {1, 0}
`

const (
	defaultGlobalIPPerMinute       = 1800
	defaultPublicIPPerMinute       = 180
	defaultPublicRoutePerMinute    = 120
	defaultUserReadPerMinute       = 240
	defaultUserReadRoutePerMinute  = 120
	defaultUserWritePerMinute      = 60
	defaultUserWriteRoutePerMinute = 30
	defaultAuthPerMinute           = 10
	defaultAuthRoutePerMinute      = 6
	defaultUploadPerMinute         = 6
	defaultPartURLPerMinute        = 600
	defaultCompletePerMinute       = 6
	// Feed 滑动会预加载当前项前后内容，播放 URL 额度需要覆盖短时间连续翻页。
	defaultMediaURLPerMinute = 120
	defaultCoverURLPerMinute = 600
	maxWeightedRequestBody   = 8 * 1024
	partURLMinimumLimit      = 100
	rateWindow               = time.Minute
)

type rateRule struct {
	perMinute int
}

type windowBucket struct {
	key  string
	rule rateRule
	cost int
}

// RateLimiter 提供全局 IP 兜底、公开接口 IP 限流和登录用户读写限流。
type RateLimiter struct {
	rdb *redis.Client

	instanceID string
	requestSeq atomic.Uint64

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
	partURLRule := configuredRule(cfg.UploadPartURL, defaultPartURLPerMinute)
	// application 单次最多签发 100 个分片 URL，因此窗口额度至少要覆盖一个合法批次。
	if partURLRule.perMinute < partURLMinimumLimit {
		partURLRule.perMinute = partURLMinimumLimit
	}
	return &RateLimiter{
		rdb:            rdb,
		instanceID:     newRateLimiterInstanceID(),
		globalIP:       configuredRule(cfg.GlobalIP, defaultGlobalIPPerMinute),
		publicIP:       configuredRule(cfg.PublicIP, defaultPublicIPPerMinute),
		publicRoute:    configuredRule(cfg.PublicRoute, defaultPublicRoutePerMinute),
		userRead:       configuredRule(cfg.UserRead, defaultUserReadPerMinute),
		userReadRoute:  configuredRule(cfg.UserReadRoute, defaultUserReadRoutePerMinute),
		userWrite:      configuredRule(cfg.UserWrite, defaultUserWritePerMinute),
		userWriteRoute: configuredRule(cfg.UserWriteRoute, defaultUserWriteRoutePerMinute),
		authAttempt:    configuredRule(cfg.AuthAttempt, defaultAuthPerMinute),
		authRoute:      configuredRule(cfg.AuthRoute, defaultAuthRoutePerMinute),
		uploadCreate:   configuredRule(cfg.UploadCreate, defaultUploadPerMinute),
		partURL:        partURLRule,
		uploadComplete: configuredRule(cfg.UploadComplete, defaultCompletePerMinute),
		mediaURL:       configuredRule(cfg.MediaURL, defaultMediaURLPerMinute),
		coverURL:       configuredRule(cfg.CoverURL, defaultCoverURLPerMinute),
	}
}

func newRateLimiterInstanceID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return hex.EncodeToString(buf[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 36)
}

func (l *RateLimiter) nextRequestID() string {
	return fmt.Sprintf("%s-%d", l.instanceID, l.requestSeq.Add(1))
}

func configuredRule(cfg config.RateLimitRuleConfig, defaultPerMinute int) rateRule {
	perMinute := cfg.PerMinute
	if perMinute <= 0 {
		perMinute = defaultPerMinute
	}
	return rateRule{perMinute: perMinute}
}

// GlobalIP 按客户端 IP 统计所有 API 请求，作为阻挡异常洪峰的最后一道兜底。
func (l *RateLimiter) GlobalIP() gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		l.enforce(c, "ip", "global", []windowBucket{l.bucket("ip", ip, "global", l.globalIP, 1)})
	}
}

// PublicRead 对公开读接口同时设置 IP 总额度和稳定路由额度。
func (l *RateLimiter) PublicRead(route string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		buckets := []windowBucket{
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
		buckets := []windowBucket{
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
		l.enforce(c, "ip", route, []windowBucket{
			l.bucket("ip", ip, "cover:"+route, l.coverURL, 1),
		})
	}
}

// AuthAttempt 按 IP 限制注册和登录尝试；路由分桶避免注册与登录互相消耗专属额度。
func (l *RateLimiter) AuthAttempt(route string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		buckets := []windowBucket{
			l.bucket("ip", ip, "auth:all", l.authAttempt, 1),
			l.bucket("ip", ip, "auth:"+route, l.authRoute, 1),
		}
		l.enforce(c, "ip", route, buckets)
	}
}

// UserRead 在鉴权之后按用户统计读请求，并额外限制每个稳定路由的调用频率。
func (l *RateLimiter) UserRead(route string) gin.HandlerFunc {
	return l.userScoped(route, "read:all", l.userRead, l.userReadRoute, func(*gin.Context) int { return 1 })
}

// UserWrite 同时受用户级写操作总额度和单个操作额度约束，换接口也不能绕过总额度。
func (l *RateLimiter) UserWrite(route string) gin.HandlerFunc {
	return l.userScoped(route, "write:all", l.userWrite, l.userWriteRoute, func(*gin.Context) int { return 1 })
}

// UserUploadCreate 限制创建上传任务，避免大量创建对象和存储会话。
func (l *RateLimiter) UserUploadCreate() gin.HandlerFunc {
	return l.userScoped("video:upload:create", "write:all", l.userWrite, l.uploadCreate, func(*gin.Context) int { return 1 })
}

// UserPartURL 按请求体中的 part_numbers 数量计费，签发 50 个 URL 会消耗 50 个窗口额度。
func (l *RateLimiter) UserPartURL() gin.HandlerFunc {
	return l.userScoped("video:upload:part_urls", "write:all", l.userWrite, l.partURL, jsonArrayCost("part_numbers", 100))
}

// UserUploadComplete 限制完成上传操作，避免高成本对象存储合并请求被重复触发。
func (l *RateLimiter) UserUploadComplete() gin.HandlerFunc {
	return l.userScoped("video:upload:complete", "write:all", l.userWrite, l.uploadComplete, func(*gin.Context) int { return 1 })
}

func (l *RateLimiter) userScoped(route, aggregateName string, aggregateRule, routeRule rateRule, cost func(*gin.Context) int) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := UserIDFrom(c)
		if !ok {
			WriteError(c, http.StatusUnauthorized, "需要登录后操作")
			return
		}
		principal := strconv.FormatInt(userID, 10)
		buckets := []windowBucket{
			l.bucket("user", principal, aggregateName, aggregateRule, 1),
			l.bucket("user", principal, route, routeRule, cost(c)),
		}
		l.enforce(c, "user", route, buckets)
	}
}

func (l *RateLimiter) bucket(scope, principal, name string, rule rateRule, cost int) windowBucket {
	if cost < 1 {
		cost = 1
	}
	return windowBucket{
		key:  rateLimitKey(scope, principal, name),
		rule: rule,
		cost: cost,
	}
}

func (l *RateLimiter) enforce(c *gin.Context, scope, route string, buckets []windowBucket) {
	keys := make([]string, 0, len(buckets))
	args := make([]any, 0, 1+len(buckets)*3)
	args = append(args, l.nextRequestID())
	for _, bucket := range buckets {
		keys = append(keys, bucket.key)
		args = append(args,
			bucket.rule.perMinute,
			rateWindow.Milliseconds(),
			bucket.cost,
		)
	}

	if l.rdb == nil {
		slog.WarnContext(c.Request.Context(), "Redis 客户端未初始化，暂时放行限流请求", "scope", scope, "route", route)
		c.Next()
		return
	}
	result, err := l.rdb.Eval(c.Request.Context(), slidingWindowScript, keys, args...).Slice()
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

func jsonArrayCost(field string, maximum int) func(*gin.Context) int {
	return func(c *gin.Context) int {
		if c.Request.Body == nil {
			return 1
		}
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxWeightedRequestBody+1))
		c.Request.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), c.Request.Body))
		if err != nil || len(body) > maxWeightedRequestBody {
			return maximum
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
			return maximum
		}
		return len(values)
	}
}
