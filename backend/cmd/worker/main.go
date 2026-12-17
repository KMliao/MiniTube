package main

import (
	feedinfra "MiniTube/internal/feed/infrastructure"
	"MiniTube/internal/platform/config"
	"MiniTube/internal/platform/database"
	"MiniTube/internal/platform/logger"
	"MiniTube/internal/platform/mq"
	redisplatform "MiniTube/internal/platform/redis"
	"MiniTube/internal/platform/s3"
	videoapp "MiniTube/internal/video/application"
	videoinfra "MiniTube/internal/video/infrastructure"
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// 转码 worker 是独立进程：scheduler 把 outbox 事件投到 RabbitMQ，worker 消费队列并执行转码。
// 它可以与 API 和 scheduler 分开部署、独立扩容，并在退出时等待正在处理的任务。
func main() {
	// 加载config跟api服务是一样的操作
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := logger.New(cfg.App.Env)
	slog.SetDefault(log)
	// 连接需要的依赖，
	// MySQL是要的因为要修改视频状态
	// 对象存储是要的因为要下载/上传视频
	// rabbitMQ是要的因为视频转码消费者在这里启动
	// MySQL
	db, err := database.NewMySQL(cfg.Database)
	if err != nil {
		log.Error("连接MySQL失败", "error", err)
		os.Exit(1)
	}
	sqlDB, err := db.DB()
	if err != nil {
		log.Error("获取数据库底层DB对象失败", "error", err)
		os.Exit(1)
	}
	defer sqlDB.Close()
	// Redis 用于视频 ready 后写入低粉作者的粉丝收件箱。
	rdb := redisplatform.NewClient(cfg.Redis)
	defer rdb.Close()
	redisCtx, cancelRedis := context.WithTimeout(context.Background(), 5*time.Second)
	if err := redisplatform.Ping(redisCtx, rdb); err != nil {
		cancelRedis()
		log.Error("worker连接redis失败", "error", err)
		os.Exit(1)
	}
	cancelRedis()

	// 对象存储
	s3Client := s3.NewClient(cfg.Storage)
	store := videoinfra.NewS3ObjectStorage(s3Client, s3.NewPresignClient(cfg.Storage), cfg.Storage.Bucket)
	// RabbitMQ
	conn, err := mq.NewRabbitMQ(cfg.MQ)
	if err != nil {
		log.Error("连接rabbitMQ失败", "error", err)
		os.Exit(1)
	}
	defer conn.Close()

	// 初始化FFmpeg服务和封面截取服务
	transcoder := videoinfra.NewFFmpegTranscoder(store, cfg.Worker.FFmpegPath)
	covers := videoinfra.NewFFmpegCoverGenerator(store, cfg.Worker.FFmpegPath)

	// 视频 ready 后按作者粉丝量决定推进粉丝收件箱或保留实时拉取。
	followingFeed := feedinfra.NewFollowingFeedRepository(db, rdb, cfg.Feed.FanoutThreshold)

	// 用FFmpeg服务和封面截取服务初始化Worker业务服务,准备往MQ消费者里插线
	mediaSvc := videoapp.NewMediaService(videoinfra.NewVideoRepository(db), transcoder, covers, cfg.Worker.JobTimeout, followingFeed)

	// 转码任务消费者声明,插入Worker业务服务
	consumer := videoinfra.NewRabbitMQMediaConsumer(conn, mediaSvc, cfg.Worker.MaxRetry, cfg.Worker.JobTimeout)

	// 跟api服务一样的优雅退出：SIGINT/SIGTERM 触发取消，Run 会等在途任务处理完再返回
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	log.Info("媒体worker启动")
	// 调用消费者的Run方法跑起来,传入优雅取消上下文
	if err := consumer.Run(ctx); err != nil {
		log.Error("媒体worker意外退出", "error", err)
		os.Exit(1)
	}
	log.Info("媒体worker停止")
}
