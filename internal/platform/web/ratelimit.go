// 限流中间件
// 每个客户端每分钟最多请求？次，由配置决定，挂到全部api下
// 每分钟内，在redis内统计api调用次数，调用一次就加一次，如果是第一次调用，就额外设置一个60s的TTL
package web

import (
	"fmt"
	"net/http"
	"strconv"
	"time"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// 用lua脚本把“调用次数+1”与“当第一次调用时设置TTL”打包成原子操作
// 防止TTL还没设置就崩掉或者被抢走进程，计数器永不过期
// 虽然到下一个分钟后Key会变，累积api调用次数会刷新，对应IP依然可以调用服务
// 但是假如又碰到了很多次这样的情况，内存中就会留下很多垃圾，堆满了就redis就会崩掉，所以这个原子操作是为了保证垃圾会被清理
// 而不是为了类似“永生技术器卡住所有人”的情况
// KEYS[1]表示拿第一个传入的Key，注意序号从1开始
// ARGV[1]表示拿第一个传入的普通参数，同样从1开始
const rateLimitScript = `
local v = redis.call('INCR', KEYS[1])
if v == 1 then
	redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return v
`
// 中间件
func RateLimit(rdb *redis.Client, perMinute int) gin.HandlerFunc {
	// 每分钟api限流没写配置的兜底
	if perMinute <= 0 {
		perMinute = 120
	}
	// string转lua脚本
	script := redis.NewScript(rateLimitScript)
	// 中间件部分
	return func(c *gin.Context) {
		// 重点看一下怎么得到每个分钟窗口
		// time.Now().Unix()返回当前时间戳，单位是秒，如1790000000，这个数字的含义是从 1970-01-01 开始过了多少秒
		// 整除60就得到了当前时刻属于第几个分钟，用来拼接key，就得到了按分钟统计调用次数的效果
		// 缺点：理论上两个窗口交界处可能放过接近240次请求

		window := time.Now().Unix() / 60
		// 拼接记录每个IP的api调用次数的key，记录IP + 时间窗口
		key := fmt.Sprintf("ratelimit:ip:%s:%d", c.ClientIP(), window)
		// 执行lua脚本，key用[]string打包传入lua脚本，ttl和value当做普通参数接在key后面依次传入
		count, err := script.Run(c.Request.Context(), rdb, []string{key}, 60000).Int64()
		// 有错就跳过这个中间件
		if err != nil {
			c.Next()
			return
		}
		// 看一下有没有超限流
		if count > int64(perMinute) {
			// 超了告诉客户端几秒后重试
			// 60 - time.Now().Unix()%60 算出来离下一个一分钟还有多少秒
			retryAfter := 60 - time.Now().Unix()%60
			// 放进请求头里
			c.Header("Retry-After", strconv.FormatInt(retryAfter, 10))
			WriteError(c, http.StatusTooManyRequests, "api请求频率超限")
			// 直接结束api请求
			return
		}
		c.Next()
	}
}