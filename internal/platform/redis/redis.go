package redis

import (
	"context"
	"fmt"
	goredis "github.com/redis/go-redis/v9"
	"MiniTube/internal/platform/config"
)

// 传入配置连接redis，返回client对象
func NewClient(cfg config.RedisConfig) *goredis.Client {
	return goredis.NewClient(&goredis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})
}

// 显式Ping方法，连接后Ping一下，有问题尽快暴露
func Ping(ctx context.Context, c *goredis.Client) error {
	if err := c.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("Ping redis: %w", err)
	}
	return nil
}