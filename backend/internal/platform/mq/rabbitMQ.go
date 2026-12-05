package mq

import (
	"MiniTube/internal/platform/config"
	"fmt"
	amqp "github.com/rabbitmq/amqp091-go"
)

// NewRabbitMQ 建立 AMQP 连接并当场验活
// amqp.Dial 在建连阶段就完成认证：MQ 不可达时进程直接退出，避免 API 启动成功但每次发布都失败、Worker 空转
func NewRabbitMQ(cfg config.MQConfig) (*amqp.Connection, error) {
	// 学习项目拼最简 URL：省略 path 等于默认 vhost "/"
	url := fmt.Sprintf("amqp://%s:%s@%s:%d/", cfg.User, cfg.Password, cfg.Host, cfg.Port)
	conn, err := amqp.Dial(url)
	if err != nil {
		return nil, fmt.Errorf("连接rabbitMQ: %w", err)
	}
	return conn, nil
}
