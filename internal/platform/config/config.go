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
	Name string `mapstructure:"name"`
	Port string `mapstructure:"port"`
	Env  string `mapstructure:"env"`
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
	Endpoint  string `mapstructure:"endpoint"`
	AccessKey string `mapstructure:"access_key"`
	SecretKey  string        `mapstructure:"secret_key"`
	Bucket     string        `mapstructure:"bucket"`
	Region     string        `mapstructure:"region"`
	UseSSL     bool          `mapstructure:"use_ssl"`
	PresignTTL time.Duration `mapstructure:"presign_ttl"`
}

// 总config结构体定义，汇总上面的全部
type Config struct {
	// 这里也要写注解，别漏了，对应最外层的标签
	App      AppConfig      `mapstructure:"app"`
	Database DatabaseConfig `mapstructure:"database"`
	JWT      JWTConfig      `mapstructure:"jwt"`
	Storage  StorageConfig  `mapstructure:"storage"`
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
	v.SetDefault("ttl", "24h")
	// 添加上对象存储相关注册，密钥同样不提供默认值，没有就炸
	v.SetDefault("storage.endpoint", "http://127.0.0.1:8333")
	v.SetDefault("storage.access_key", "")
	v.SetDefault("storage.secret_key", "")
	v.SetDefault("storage.bucket", "minitube")
	v.SetDefault("storage.region", "us-east-1")
	v.SetDefault("storage.use_ssl", false)
	v.SetDefault("storage.presign_ttl", "15m")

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
