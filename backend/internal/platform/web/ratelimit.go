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

// slidingWindowScript 在 Redis 中用单个 ZSET 实现精确滑动窗口限流。
// 每次请求先清理窗口外的旧成员并统计当前数量；满足额度才按成本写入新成员并刷新 TTL。
// 因为每个窗口只做一次检查和一次写入，脚本比多桶原子检查更短，也更容易排查。
const slidingWindowScript = `
local clock = redis.call('TIME')
local now_ms = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)
local key = KEYS[1]
local request_id = ARGV[1]
local limit = tonumber(ARGV[2])
local window_ms = tonumber(ARGV[3])
local cost = tonumber(ARGV[4])

redis.call('ZREMRANGEBYSCORE', key, '-inf', '(' .. string.format('%d', now_ms - window_ms))
local current = redis.call('ZCARD', key)

local retry_after_ms = 0
if cost > limit then
	retry_after_ms = window_ms
elseif current + cost > limit then
	local need = current + cost - limit
	local oldest = redis.call('ZRANGE', key, 0, need - 1, 'WITHSCORES')
	local expire_at = tonumber(oldest[#oldest]) or now_ms
	retry_after_ms = expire_at + window_ms - now_ms
end

if retry_after_ms > 0 then
	local retry_after = math.ceil(retry_after_ms / 1000)
	if retry_after < 1 then
		retry_after = 1
	end
	return {0, retry_after}
end

for j = 0, cost - 1 do
	redis.call('ZADD', key, now_ms, request_id .. ':' .. j)
end
redis.call('PEXPIRE', key, window_ms + 1000)
return {1, 0}
`

const (
	// 压缩为五类窗口：全局 IP、公开 IP、认证 IP、登录用户读、登录用户写。
	defaultGlobalIPPerMinute  = 6000
	defaultPublicIPPerMinute  = 1200
	defaultAuthPerMinute      = 20
	defaultUserReadPerMinute  = 600
	defaultUserWritePerMinute = 300
	maxWeightedRequestBody    = 8 * 1024
	partURLMinimumLimit       = 100
	rateWindow                = time.Minute
)

type rateRule struct {
	perMinute int
}

type windowBucket struct {
	key  string
	rule rateRule
	cost int
}

// RateLimiter 提供全局 IP 兜底、公开接口 IP、认证 IP 和登录用户读写限流。
type RateLimiter struct {
	rdb *redis.Client

	instanceID string
	requestSeq atomic.Uint64

	globalIP    rateRule
	publicIP    rateRule
	authAttempt rateRule
	userRead    rateRule
	userWrite   rateRule
}

// NewRateLimiter 根据配置创建限流器；缺失或非正数配置会使用代码中的安全默认值。
func NewRateLimiter(rdb *redis.Client, cfg config.RateLimitConfig) *RateLimiter {
	userWriteRule := configuredRule(cfg.UserWrite, defaultUserWritePerMinute)
	// 一次分片 URL 批量最多 100 个分片，写窗口至少要覆盖一个合法批次。
	if userWriteRule.perMinute < partURLMinimumLimit {
		userWriteRule.perMinute = partURLMinimumLimit
	}
	return &RateLimiter{
		rdb:         rdb,
		instanceID:  newRateLimiterInstanceID(),
		globalIP:    configuredRule(cfg.GlobalIP, defaultGlobalIPPerMinute),
		publicIP:    configuredRule(cfg.PublicIP, defaultPublicIPPerMinute),
		authAttempt: configuredRule(cfg.AuthAttempt, defaultAuthPerMinute),
		userRead:    configuredRule(cfg.UserRead, defaultUserReadPerMinute),
		userWrite:   userWriteRule,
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

// GlobalIP 按客户端 IP 统计所有 API 请求，作为阻挡异常洪峰的高阈值兜底。
func (l *RateLimiter) GlobalIP() gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		l.enforce(c, "ip", "global", l.bucket("ip", ip, "global", l.globalIP, 1))
	}
}

// PublicRead 对公开接口按 IP 使用同一个窗口，包含热榜、详情、评论、播放和封面临时 URL。
// 这些请求共同消耗公开额度，数值已覆盖 Feed 预加载和封面网格的正常峰值。
func (l *RateLimiter) PublicRead() gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		l.enforce(c, "ip", "public", l.bucket("ip", ip, "public", l.publicIP, 1))
	}
}

// AuthAttempt 按 IP 限制注册和登录尝试，两个入口共用同一个认证窗口。
func (l *RateLimiter) AuthAttempt() gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		l.enforce(c, "ip", "auth", l.bucket("ip", ip, "auth", l.authAttempt, 1))
	}
}

// UserRead 在鉴权之后按用户统计读请求；同一账号换 IP 仍共享额度。
func (l *RateLimiter) UserRead() gin.HandlerFunc {
	return l.userScoped("read", l.userRead, func(*gin.Context) int { return 1 })
}

// UserWrite 在鉴权之后按用户统计写请求，点赞、评论、关注和上传共用同一个写窗口。
func (l *RateLimiter) UserWrite() gin.HandlerFunc {
	return l.userScoped("write", l.userWrite, func(*gin.Context) int { return 1 })
}

// UserPartURL 按请求体中的 part_numbers 数量计费，签发 50 个 URL 消耗 50 个写窗口额度。
func (l *RateLimiter) UserPartURL() gin.HandlerFunc {
	return l.userScoped("write", l.userWrite, jsonArrayCost("part_numbers", 100))
}

func (l *RateLimiter) userScoped(name string, rule rateRule, cost func(*gin.Context) int) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := UserIDFrom(c)
		if !ok {
			WriteError(c, http.StatusUnauthorized, "需要登录后操作")
			return
		}
		principal := strconv.FormatInt(userID, 10)
		bucket := l.bucket("user", principal, name, rule, cost(c))
		l.enforce(c, "user", name, bucket)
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

func (l *RateLimiter) enforce(c *gin.Context, scope, route string, bucket windowBucket) {
	if l.rdb == nil {
		slog.WarnContext(c.Request.Context(), "Redis 客户端未初始化，暂时放行限流请求", "scope", scope, "route", route)
		c.Next()
		return
	}
	result, err := l.rdb.Eval(
		c.Request.Context(),
		slidingWindowScript,
		[]string{bucket.key},
		l.nextRequestID(),
		bucket.rule.perMinute,
		rateWindow.Milliseconds(),
		bucket.cost,
	).Slice()
	if err != nil {
		// Redis 不可用时沿用 fail-open 策略，避免限流依赖故障导致全站不可用。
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
