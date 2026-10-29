// 整个应用的唯一入口
package main

import (
	"MiniTube/internal/platform/config"
	"MiniTube/internal/platform/database"
	"MiniTube/internal/platform/logger"
	"MiniTube/internal/platform/mq"
	// 改一下名防止撞车redis包
	feedapp "MiniTube/internal/feed/application"
	feedhttp "MiniTube/internal/feed/delivery/http"
	feedinfra "MiniTube/internal/feed/infrastructure"
	interactionapp "MiniTube/internal/interaction/application"
	interactionhttp "MiniTube/internal/interaction/delivery/http"
	interactioninfra "MiniTube/internal/interaction/infrastructure"
	redisplatform "MiniTube/internal/platform/redis"
	"MiniTube/internal/platform/s3"
	"MiniTube/internal/platform/token"
	"MiniTube/internal/platform/web"
	"MiniTube/internal/router"
	userapp "MiniTube/internal/user/application"
	userhttp "MiniTube/internal/user/delivery/http"
	userinfra "MiniTube/internal/user/infrastructure"
	videoapp "MiniTube/internal/video/application"
	videohttp "MiniTube/internal/video/delivery/http"
	videoinfra "MiniTube/internal/video/infrastructure"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const outboxShutdownTimeout = 5 * time.Second

// 主函数部分
// 负责 读取配置 + 建日志器 +  连接数据库 + 启动HTTP服务 + 等待退出信号 + 优雅退出

func main() {

	// 第一步：加载配置，一切的基础
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}

	// 第二步：建日志器，后续的错误输出依赖它
	// slog.SetDefault 把它设为全局默认，之后任何包里 slog.Info/Error 都走同一个输出
	log := logger.New(cfg.App.Env)
	slog.SetDefault(log)

	// 第三步：连接数据库和对象存储和rabbitMQ和redis，db在这里的用处是进一步获取数据库对象
	// 优雅退出时需要关闭连接池，连接池相关的还是跟数据库对象有关
	db, err := database.NewMySQL(cfg.Database)
	if err != nil {
		log.Error("数据库连接失败", "error", err)
		// 0表示运行成功，非0数值都是直接退出进程并释放一切资源
		os.Exit(1)
	}
	sqlDB, err := db.DB()
	if err != nil {
		log.Error("获取数据库对象失败", "error", err)
		os.Exit(1)
	}
	// defer确保退出时关闭连接池，但如果是被 os.Exit(1) 强制关掉则不会执行
	defer sqlDB.Close()
	// 初始化对象存储
	s3Client := s3.NewClient(cfg.Storage)
	// 确认桶的存在性
	// 新建一个超时上下文，如果在这里就失败则直接退出
	storageCtx, cancelStorage := context.WithTimeout(context.Background(), time.Second*5)
	if err := s3.EnsureBucket(storageCtx, s3Client, cfg.Storage.Bucket); err != nil {
		log.Error("确认桶存在失败", "error", err)
		os.Exit(1)
	}
	defer cancelStorage()
	// 连接rabbitMQ
	mqConn, err := mq.NewRabbitMQ(cfg.MQ)
	if err != nil {
		log.Error("连接rabbitMQ失败", "error", err)
		os.Exit(1)
	}
	// 退出时关连接
	defer mqConn.Close()
	// 设置转码任务发布者，启动时幂等声明队列/交换机并开启 confirm 模式
	// 消费者不在这边声明，api服务这边只需要生产者，不管消费
	// 消费者单独一个进程声明，也就是说现在app分成了两个服务，一个api服务，一个转码worker服务，都要go run
	jobPublisher, err := videoinfra.NewRabbitMQMediaPublisher(mqConn)
	if err != nil {
		log.Error("设置转码任务发布者失败", "error", err)
		os.Exit(1)
	}
	// 连接redis
	rdb := redisplatform.NewClient(cfg.Redis)
	defer rdb.Close()
	// 显式Ping一下，有问题就炸掉
	redisCtx, cancelRedis := context.WithTimeout(context.Background(), 5*time.Second)
	if err := redisplatform.Ping(redisCtx, rdb); err != nil {
		cancelRedis()
		log.Error("测试redis失败", "error", err)
		os.Exit(1)
	}
	cancelRedis()
	// 初始化一切需要的服务，自底向上初始化：token -> repository -> service -> handler，别忘了还有中间件也需要初始化
	tokenManager, err := token.NewManager(cfg.JWT.Secret, cfg.JWT.TTL)
	if err != nil {
		// 如果jwt初始失败，让应用直接炸掉
		log.Error("jwt配置无效", "error", err)
		os.Exit(1)
	}
	userRepo := userinfra.NewUserRepository(db)
	videoRepo := videoinfra.NewVideoRepository(db)
	interactionRepo := interactioninfra.NewInteractionRepository(db)
	followingRepo := feedinfra.NewFollowingFeedRepository(db)
	feedVideoStats := feedinfra.NewFeedVideoStatsRepository(db)
	hotStore := feedinfra.NewHotFeedStore(db)
	ranking := feedinfra.NewRedisHotFeedRanking(rdb)
	views := feedinfra.NewRedisHotViewCounter(rdb)
	// 推荐流还需要读取MySQL候选/信号，读取Redis浏览量，并维护个人推荐会话榜。
	// 这些infra换成Recommend自己的类型；当前数据口径一致，但不复用Hot的实例。
	recommendStore := feedinfra.NewRecommendFeedStore(db)
	recommendViews := feedinfra.NewRedisRecommendViewCounter(rdb)
	recommendFeed := feedinfra.NewRedisRecommendationFeed(rdb)
	storageRepo := videoinfra.NewS3ObjectStorage(s3Client, cfg.Storage.Bucket)
	videoCache := videoinfra.NewRedisVideoCache(rdb, cfg.Cache.VideoTTL, cfg.Cache.NotFoundTTL)
	viewCounter := videoinfra.NewRedisViewCounter(rdb)
	userSvc := userapp.NewUserService(userRepo, tokenManager)
	videoSvc := videoapp.NewVideoService(videoRepo, storageRepo, cfg.Storage.PresignTTL, videoCache, viewCounter)
	// 在初始化社交行为application前先新建一个跨业务gate
	gate := serviceGate{videos: videoRepo, users: userRepo}
	interactionSvc := interactionapp.NewInteractionService(interactionRepo, gate)
	feedSvc := feedapp.NewFeedService(followingRepo, feedVideoStats, hotStore, ranking, views, recommendStore, recommendViews, recommendFeed)
	// 启动热榜定时刷新和转码任务outbox
	backgroundCtx, cancelBackground := context.WithCancel(context.Background())
	defer cancelBackground()
	feedapp.StartHotFeedRefresh(backgroundCtx, feedSvc, cfg.Feed.RefreshInterval, log)
	// Outbox是转码任务的可靠投递来源；启动时先补发积压事件，再按周期继续扫描。
	outboxDispatcher := videoapp.NewTranscodeOutboxDispatcher(videoRepo, jobPublisher)
	outboxDone := outboxDispatcher.Run(backgroundCtx)
	userHandler := userhttp.NewUserHandler(userSvc)
	videoHandler := videohttp.NewVideoHandler(videoSvc)
	interactionHandler := interactionhttp.NewInteractionHandler(interactionSvc)
	feedHandler := feedhttp.NewFeedHandler(feedSvc)
	authMW := web.Auth(tokenManager)
	optionalAuthMW := web.OptionalAuth(tokenManager)
	ratelimit := web.RateLimit(rdb, cfg.RateLimit.PerMinute)

	// 第四步：启动HTTP服务, 不直接 r.Run() 启动，而是自己定义httpserver，这样可以设置超时
	// 参数中传入路由需要的Handler和中间件
	r := router.New(userHandler, videoHandler, interactionHandler, feedHandler, authMW, optionalAuthMW, ratelimit)
	server := &http.Server{
		// 注意这里的Addr要传入端口，不是ip(阴不阴啊还要自己补个“:”在前面)
		Addr: ":" + cfg.App.Port,
		// 把gin插上
		Handler: r,
		// 设置超时时间5秒钟
		ReadTimeout: 5 * time.Second,
	}
	// 把启动http服务放在一个子线程中，让主线程空出来等退出信号
	// 语法小细节，go要跟一个函数调用，所以是go func(...){...}()
	go func() {
		log.Info("api服务启动", "addr", server.Addr)
		if err := server.ListenAndServe(); err != nil {
			// 若不是正常退出信号，则抛出错误并强制关闭
			if !errors.Is(err, http.ErrServerClosed) {
				log.Error("api服务遇到未知退出错误", "error", err)
				os.Exit(1)
			}
		}
	}()

	// 第五步：主线程监听退出信号
	// 一个带1缓冲区的信号量通道，接受退出信号并防止丢掉
	quit := make(chan os.Signal, 1)
	// signal.Notify来让系统遇到退出信号时往里投递, Notify 的投递是非阻塞的，通道满了就直接丢弃信号，所以上面设置了个1缓冲区
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	// 主线程等待退出信号，没等到会一直在这里阻塞
	<-quit

	// 第六步：收到退出信号，执行优雅退出
	// 定义一个10s超时的上下文，注意需要自己defer中手动取消它，释放定时器等资源
	ctx, cancel := context.WithTimeout(context.Background(), time.Second*10)
	defer cancel()

	// 调用server.Shutdown()执行关闭流程，把超时上下文传进去表示最多等10s
	if err := server.Shutdown(ctx); err != nil {
		// 说明10s后还有请求没处理完，丢掉它们
		log.Error("优雅退出失败", "error", err)
	}
	// 先取消共享后台上下文，让 outbox 和热榜刷新循环停止；等待 outbox 退出后再关闭它使用的连接。
	cancelBackground()
	// context 取消通常会让数据库和 RabbitMQ 操作及时返回；额外设等待上限，避免底层调用失去响应时卡住关机。
	select {
	case <-outboxDone:
		// dispatcher 已停止，可以安全地执行下面注册的数据库和 RabbitMQ 清理。
	case <-time.After(outboxShutdownTimeout):
		log.Warn("等待转码outbox dispatcher退出超时，继续关闭API", "timeout", outboxShutdownTimeout)
	}

	log.Info("api服务关闭")

	// 执行到这里main函数就返回了，触发所有的defer（关闭上下文，释放连接池等）
}
