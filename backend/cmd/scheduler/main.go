// scheduler 统一运行必须单实例执行的后台循环，避免 API 横向扩容时重复调度。
package main

import (
	"MiniTube/internal/feed/application"
	feedinfra "MiniTube/internal/feed/infrastructure"
	"MiniTube/internal/platform/config"
	"MiniTube/internal/platform/database"
	"MiniTube/internal/platform/logger"
	"MiniTube/internal/platform/mq"
	redisplatform "MiniTube/internal/platform/redis"
	videoapp "MiniTube/internal/video/application"
	videoinfra "MiniTube/internal/video/infrastructure"
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const shutdownTimeout = 10 * time.Second

func main() {
	// 1. 读取统一配置，并让 outbox 等包级日志使用同一个结构化日志器。
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := logger.New(cfg.App.Env)
	slog.SetDefault(log)

	// 2. 后台任务依赖 MySQL、Redis 和 RabbitMQ；连接失败时由容器重启策略拉起重试。
	db, err := database.NewMySQL(cfg.Database)
	if err != nil {
		log.Error("scheduler连接MySQL失败", "error", err)
		os.Exit(1)
	}
	sqlDB, err := db.DB()
	if err != nil {
		log.Error("scheduler获取MySQL连接池失败", "error", err)
		os.Exit(1)
	}
	defer sqlDB.Close()

	rdb := redisplatform.NewClient(cfg.Redis)
	defer rdb.Close()
	redisCtx, cancelRedis := context.WithTimeout(context.Background(), 5*time.Second)
	if err := redisplatform.Ping(redisCtx, rdb); err != nil {
		cancelRedis()
		log.Error("scheduler连接Redis失败", "error", err)
		os.Exit(1)
	}
	cancelRedis()

	mqConn, err := mq.NewRabbitMQ(cfg.MQ)
	if err != nil {
		log.Error("scheduler连接RabbitMQ失败", "error", err)
		os.Exit(1)
	}
	defer mqConn.Close()
	jobPublisher, err := videoinfra.NewRabbitMQMediaPublisher(mqConn)
	if err != nil {
		log.Error("scheduler初始化转码任务发布器失败", "error", err)
		os.Exit(1)
	}

	// 3. 注入热榜刷新和 outbox 投递所需的仓储；这两个循环只由 scheduler 单实例运行。
	videoRepo := videoinfra.NewVideoRepository(db)
	feedStats := feedinfra.NewFeedVideoStatsRepository(db, rdb)
	followingRepo := feedinfra.NewFollowingFeedRepository(db, rdb, cfg.Feed.FanoutThreshold)
	favoriteRepo := feedinfra.NewFavoriteFeedRepository(db)
	hotRepo := feedinfra.NewHotFeedRepository(db, rdb)
	recommendRepo := feedinfra.NewRecommendFeedRepository(db, rdb)
	feedSvc := application.NewFeedService(followingRepo, favoriteRepo, hotRepo, recommendRepo, feedStats)
	dispatcher := videoapp.NewTranscodeOutboxDispatcher(videoRepo, jobPublisher)

	// 4. 热榜按配置周期刷新；outbox 持续扫描数据库，补发尚未投递的转码事件。
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// 旧版本的浏览量只存在 Redis ZSet 中；启动时做一次幂等迁移，之后 MySQL 是唯一读源。
	if err := feedStats.BackfillViewCounts(ctx); err != nil {
		log.Warn("迁移旧浏览量到MySQL失败，稍后可通过重启重试", "error", err)
	}
	// 让存量 mock/已有视频符合当前按作者粉丝数划分的推拉模型：低粉作者的 ready 视频补齐到粉丝收件箱。
	backfillCtx, cancelBackfill := context.WithTimeout(ctx, 30*time.Second)
	if err := followingRepo.BackfillLowFanoutInboxes(backfillCtx); err != nil {
		log.Warn("回填关注流收件箱失败，读路径仍可通过实时拉取兜底", "error", err)
	}
	cancelBackfill()
	hotDone := application.StartHotFeedRefresh(ctx, feedSvc, cfg.Feed.RefreshInterval, log)
	outboxDone := dispatcher.Run(ctx)
	log.Info("后台调度服务启动", "hot_refresh_interval", cfg.Feed.RefreshInterval)
	<-ctx.Done()
	log.Info("后台调度服务收到停止信号")

	// 5. 等待两个循环结束后再释放数据库和 RabbitMQ 连接，避免关机时留下后台访问。
	shutdownTimer := time.NewTimer(shutdownTimeout)
	defer shutdownTimer.Stop()
	for hotDone != nil || outboxDone != nil {
		select {
		case <-hotDone:
			hotDone = nil
		case <-outboxDone:
			outboxDone = nil
		case <-shutdownTimer.C:
			log.Warn("等待后台任务退出超时", "timeout", shutdownTimeout)
			return
		}
	}
	log.Info("后台调度服务停止")
}
