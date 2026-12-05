package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// 使用viper读取配置文件 + 环境变量
// 需要给全部都设置上默认值，这样环境变量就可以覆盖配置文件
// 默认值 < 配置 < 环境变量

// 先照着写出yaml的结构体

// 先写子结构体方便看

// 应用相关config结构体定义
type AppConfig struct {
	Name           string   `mapstructure:"name"`
	Port           string   `mapstructure:"port"`
	Env            string   `mapstructure:"env"`
	TrustedProxies []string `mapstructure:"trusted_proxies"`
}

// 数据库相关config结构体定义
type DatabaseConfig struct {
	Host         string `mapstructure:"host"`
	Port         string `mapstructure:"port"`
	User         string `mapstructure:"user"`
	Password     string `mapstructure:"password"`
	Name         string `mapstructure:"name"`
	Charset      string `mapstructure:"charset"`
	MaxIdleConns int    `mapstructure:"max_idle_conns"`
	MaxOpenConns int    `mapstructure:"max_open_conns"`
}

// jwt相关config结构体定义
type JWTConfig struct {
	// 密钥，长度需要大于32字节
	Secret string `mapstructure:"secret"`
	// 有效期，直接使用go的time.Duration类型
	TTL time.Duration `mapstructure:"ttl"`
}

// 对象存储相关config结构体定义
type StorageConfig struct {
	Endpoint string `mapstructure:"endpoint"`
	// PublicEndpoint 用于签发给浏览器的预签名 URL；容器间读写仍使用 Endpoint。
	// 本地 Compose 中通常是 http://localhost:8333，线上应配置为浏览器可访问的 HTTPS 地址。
	PublicEndpoint string        `mapstructure:"public_endpoint"`
	AccessKey      string        `mapstructure:"access_key"`
	SecretKey      string        `mapstructure:"secret_key"`
	Bucket         string        `mapstructure:"bucket"`
	Region         string        `mapstructure:"region"`
	UseSSL         bool          `mapstructure:"use_ssl"`
	PresignTTL     time.Duration `mapstructure:"presign_ttl"`
}

// 消息队列相关config结构体定义
type MQConfig struct {
	Host     string `mapstructure:"host"`
	Port     int    `mapstructure:"port"`
	User     string `mapstructure:"user"`
	Password string `mapstructure:"password"`
}

// 转码worker相关config结构体定义
type WorkerConfig struct {
	// FFmpegPath 是 ffmpeg 可执行文件路径
	FFmpegPath string `mapstructure:"ffmpeg_path"`
	// MaxRetry 是单条任务的最大尝试次数；超过后进 DLQ 并把视频标记 failed
	MaxRetry int `mapstructure:"max_retry"`
	// JobTimeout 是单条任务的处理超时，防止坏输入把 Worker 卡死
	JobTimeout time.Duration `mapstructure:"job_timeout"`
}

// Redis 连接参数
type RedisConfig struct {
	Addr     string `mapstructure:"addr"`
	Password string `mapstructure:"password"`
	DB       int    `mapstructure:"db"`
}

// 视频详情缓存的 TTL 策略
type CacheConfig struct {
	// 正常视频详情的缓存时长，实际使用时再叠加 ±10% 抖动防雪崩
	VideoTTL time.Duration `mapstructure:"video_ttl"`
	// 视频不存在负缓存的时长，故意远短于正常缓存：防穿透，同时让新建视频尽快可见
	NotFoundTTL time.Duration `mapstructure:"not_found_ttl"`
}

// RateLimitRuleConfig 描述令牌桶的补充速度和可突发容量。
type RateLimitRuleConfig struct {
	// PerMinute 是持续补充速度，单位为每分钟令牌数。
	PerMinute int `mapstructure:"per_minute"`
	// Burst 是桶最多可积累的令牌数，决定短时间内允许的突发量。
	Burst int `mapstructure:"burst"`
}

// RateLimitConfig 按流量来源、身份和操作成本配置多级限流。
type RateLimitConfig struct {
	GlobalIP       RateLimitRuleConfig `mapstructure:"global_ip"`
	PublicIP       RateLimitRuleConfig `mapstructure:"public_ip"`
	PublicRoute    RateLimitRuleConfig `mapstructure:"public_route"`
	UserRead       RateLimitRuleConfig `mapstructure:"user_read"`
	UserReadRoute  RateLimitRuleConfig `mapstructure:"user_read_route"`
	UserWrite      RateLimitRuleConfig `mapstructure:"user_write"`
	UserWriteRoute RateLimitRuleConfig `mapstructure:"user_write_route"`
	AuthAttempt    RateLimitRuleConfig `mapstructure:"auth_attempt"`
	AuthRoute      RateLimitRuleConfig `mapstructure:"auth_route"`
	UploadCreate   RateLimitRuleConfig `mapstructure:"upload_create"`
	UploadPartURL  RateLimitRuleConfig `mapstructure:"upload_part_url"`
	UploadComplete RateLimitRuleConfig `mapstructure:"upload_complete"`
	MediaURL       RateLimitRuleConfig `mapstructure:"media_url"`
	// CoverURL 只限制封面临时 URL 的签发。封面是小图，和视频播放的带宽成本不同，
	// 因此单独使用更宽松的额度，避免收藏页/网格页批量加载封面时被 30/min 卡住。
	CoverURL RateLimitRuleConfig `mapstructure:"cover_url"`
}

// Feed流相关配置，主要是榜单重建时间
type FeedConfig struct {
	// 热榜 ZSet 的定时重建周期
	RefreshInterval time.Duration `mapstructure:"refresh_interval"`
}

// 总config结构体定义，汇总上面的全部
type Config struct {
	// 这里也要写注解，别漏了，对应最外层的标签
	App       AppConfig       `mapstructure:"app"`
	Database  DatabaseConfig  `mapstructure:"database"`
	JWT       JWTConfig       `mapstructure:"jwt"`
	Storage   StorageConfig   `mapstructure:"storage"`
	MQ        MQConfig        `mapstructure:"mq"`
	Worker    WorkerConfig    `mapstructure:"worker"`
	Redis     RedisConfig     `mapstructure:"redis"`
	Cache     CacheConfig     `mapstructure:"cache"`
	RateLimit RateLimitConfig `mapstructure:"ratelimit"`
	Feed      FeedConfig      `mapstructure:"feed"`
}

// 对外提供调用viper读取配置的方法，返回配置结构体（指针指针！！） + 错误
func Load() (*Config, error) {
	v := viper.New()
	// 文件类型 + 文件名 + 路径
	v.SetConfigType("yaml")
	v.SetConfigName("config")
	// 目录是相对根目录的
	v.AddConfigPath("./configs")

	// 给每一个键都加上默认值，附带告诉viper环境变量中可能有哪些字段的作用
	// 这里要写上完整的字段名，自己处理嵌套
	v.SetDefault("app.name", "minitube")
	v.SetDefault("app.port", "8080")
	v.SetDefault("app.env", "dev")
	// 默认不信任任何代理转发头；部署在反向代理后时必须显式配置代理网段。
	v.SetDefault("app.trusted_proxies", []string{})
	v.SetDefault("database.host", "127.0.0.1")
	v.SetDefault("database.port", "3306")
	v.SetDefault("database.user", "root")
	v.SetDefault("database.password", "123456")
	v.SetDefault("database.name", "minitube")
	v.SetDefault("database.charset", "utf8mb4")
	v.SetDefault("database.max_idle_conns", "10")
	v.SetDefault("database.max_open_conns", "10")
	// 添加上jwt相关注册，注意，jwt密钥不提供默认值了，如果没有就炸
	v.SetDefault("jwt.secret", "")
	v.SetDefault("jwt.ttl", "24h")
	// 添加上对象存储相关注册，密钥同样不提供默认值，没有就炸
	v.SetDefault("storage.endpoint", "http://127.0.0.1:8333")
	v.SetDefault("storage.public_endpoint", "")
	v.SetDefault("storage.access_key", "")
	v.SetDefault("storage.secret_key", "")
	v.SetDefault("storage.bucket", "minitube")
	v.SetDefault("storage.region", "us-east-1")
	v.SetDefault("storage.use_ssl", false)
	v.SetDefault("storage.presign_ttl", "15m")
	// 添加上消息队列相关注册
	v.SetDefault("mq.host", "127.0.0.1")
	v.SetDefault("mq.port", 5672)
	v.SetDefault("mq.user", "minitube")
	v.SetDefault("mq.password", "minitube")
	// 添加上转码worker相关注册
	v.SetDefault("worker.ffmpeg_path", "ffmpeg")
	v.SetDefault("worker.max_retry", 3)
	v.SetDefault("worker.job_timeout", "5m")
	// 添加上redis配置，视频缓存配置，全站限流配置
	v.SetDefault("redis.addr", "127.0.0.1:6379")
	v.SetDefault("redis.password", "")
	v.SetDefault("redis.db", 0)
	v.SetDefault("cache.video_ttl", "10m")
	v.SetDefault("cache.not_found_ttl", "30s")
	v.SetDefault("ratelimit.global_ip.per_minute", 1800)
	v.SetDefault("ratelimit.global_ip.burst", 300)
	v.SetDefault("ratelimit.public_ip.per_minute", 180)
	v.SetDefault("ratelimit.public_ip.burst", 40)
	v.SetDefault("ratelimit.public_route.per_minute", 120)
	v.SetDefault("ratelimit.public_route.burst", 30)
	v.SetDefault("ratelimit.user_read.per_minute", 240)
	v.SetDefault("ratelimit.user_read.burst", 60)
	v.SetDefault("ratelimit.user_read_route.per_minute", 120)
	v.SetDefault("ratelimit.user_read_route.burst", 30)
	v.SetDefault("ratelimit.user_write.per_minute", 60)
	v.SetDefault("ratelimit.user_write.burst", 15)
	v.SetDefault("ratelimit.user_write_route.per_minute", 30)
	v.SetDefault("ratelimit.user_write_route.burst", 10)
	v.SetDefault("ratelimit.auth_attempt.per_minute", 10)
	v.SetDefault("ratelimit.auth_attempt.burst", 3)
	v.SetDefault("ratelimit.auth_route.per_minute", 6)
	v.SetDefault("ratelimit.auth_route.burst", 2)
	v.SetDefault("ratelimit.upload_create.per_minute", 6)
	v.SetDefault("ratelimit.upload_create.burst", 2)
	v.SetDefault("ratelimit.upload_part_url.per_minute", 600)
	v.SetDefault("ratelimit.upload_part_url.burst", 200)
	v.SetDefault("ratelimit.upload_complete.per_minute", 6)
	v.SetDefault("ratelimit.upload_complete.burst", 2)
	// 播放 URL 仍然比封面保守，但 30/min 不足以支撑 Feed 连续滑动和前后预加载。
	v.SetDefault("ratelimit.media_url.per_minute", 120)
	v.SetDefault("ratelimit.media_url.burst", 30)
	v.SetDefault("ratelimit.cover_url.per_minute", 600)
	v.SetDefault("ratelimit.cover_url.burst", 120)
	// 添加上Feed相关配置
	v.SetDefault("feed.refresh_interval", "1m")

	// 加载环境变量（配置和环境变量谁先谁后无所谓，只要注册了就会被环境变量覆盖）
	// 固定操作，把配置键里的 "." 替换成 "_"，然后加载环境变量
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	// 现在加载配置文件
	if err := v.ReadInConfig(); err != nil {
		// 断言一下错误类型，注意断言返回两个值，我们只要后面那个ok用来做判断
		// 如果是配置文件缺失的错误,就可以容忍,否则包装错误抛出
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return nil, fmt.Errorf("读取配置文件错误:%w", err)
		}
	}

	// 配置文件和环境变量都有了，反序列化到结构体中并返回给应用使用
	var cfg Config
	// 注意要传指针哦，因为要修改值
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("配置反序列化失败:%w", err)
	}
	return &cfg, nil
}
