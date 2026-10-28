package application

import (
	"MiniTube/internal/video/domain"
	"context"
	"log/slog"
	"time"
)

const (
	outboxPollInterval   = time.Second
	outboxBatchSize      = 20
	outboxPublishTimeout = 10 * time.Second
	// 发布失败后固定等待五秒，不根据失败次数继续拉长间隔。
	outboxRetryInterval = 5 * time.Second
)

// TranscodeOutboxDispatcher 负责把数据库中已提交的转码事件发布到 RabbitMQ。
// 当前项目按单 API 实例运行，只启动一个投递器，因此事件按顺序读取和处理。
type TranscodeOutboxDispatcher struct {
	repository domain.TranscodeOutboxRepository
	publisher  domain.TranscodeJobPublisher
}

// NewTranscodeOutboxDispatcher 装配事件读取仓储和 RabbitMQ 发布器。
// 当前应用只在 API 启动时创建一个实例，避免同一事件被多个投递循环同时读取。
func NewTranscodeOutboxDispatcher(repository domain.TranscodeOutboxRepository, publisher domain.TranscodeJobPublisher) *TranscodeOutboxDispatcher {
	return &TranscodeOutboxDispatcher{repository: repository, publisher: publisher}
}

// Run 在后台启动投递循环：启动时立即补发积压事件，之后每隔一秒扫描一次。
// 返回的 channel 会在循环退出时关闭，供 main 在关闭数据库和 RabbitMQ 连接前等待。
func (d *TranscodeOutboxDispatcher) Run(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.run(ctx)
	}()
	return done
}

// run 执行投递循环；生命周期由 Run 收到的上下文控制。
func (d *TranscodeOutboxDispatcher) run(ctx context.Context) {
	ticker := time.NewTicker(outboxPollInterval)
	defer ticker.Stop()

	for {
		if ctx.Err() != nil {
			return
		}
		if err := d.dispatchBatch(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("读取转码outbox失败", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (d *TranscodeOutboxDispatcher) dispatchBatch(ctx context.Context) error {
	// 获取一批outbox中的待投递信息
	events, err := d.repository.ListPending(ctx, outboxBatchSize)
	if err != nil {
		return err
	}

	for _, event := range events {
		// 未处理的事件仍保持待发送状态；关闭后重启仍会从数据库读到它们。
		if ctx.Err() != nil {
			return nil
		}

		publishCtx, cancel := context.WithTimeout(ctx, outboxPublishTimeout)
		err := d.publisher.PublishTranscodeJob(publishCtx, domain.TranscodeJob{
			EventID:   event.EventID,
			VideoID:   event.VideoID,
			SourceKey: event.SourceKey,
		})
		cancel()
		// RabbitMQ 单次发布需要超时保护；数据库更新直接复用 dispatcher 的生命周期 ctx，
		// 应用关闭时可以统一取消，不需要额外包装一个数据库更新上下文。

		if err != nil {
			// 停机取消了上下文时保留待发送状态，重启后即可重新读取这条事件。
			if ctx.Err() != nil {
				return nil
			}

			// 发布失败后固定等待五秒再试，并把重试时间保存在数据库中。
			attempt := event.Attempts + 1
			retryAt := time.Now().UTC().Add(outboxRetryInterval)
			updateErr := d.repository.ScheduleRetry(ctx, event.EventID, retryAt, err.Error())
			if updateErr != nil {
				slog.Error("记录转码outbox重试失败", "event_id", event.EventID, "publish_error", err, "update_error", updateErr)
			} else {
				slog.Warn("转码任务投递失败，已安排重试", "event_id", event.EventID, "video_id", event.VideoID, "attempt", attempt, "error", err, "retry_after", outboxRetryInterval)
			}
			continue
		}

		// 先等 RabbitMQ 确认，再标记已投递。两步之间崩溃可能导致重发，
		// 这是至少一次投递语义；Worker 需要能安全处理重复事件。
		updateErr := d.repository.MarkPublished(ctx, event.EventID)
		if updateErr != nil {
			// 数据库标记失败时保留待投递状态，后续会重发而不是丢失任务。
			slog.Error("RabbitMQ已确认但标记outbox失败，事件之后可能重发", "event_id", event.EventID, "video_id", event.VideoID, "error", updateErr)
		}
	}
	return nil
}
