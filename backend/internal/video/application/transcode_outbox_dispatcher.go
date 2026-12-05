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

// TranscodeOutboxDispatcher 将数据库中的转码 outbox 事件发布到消息队列。
type TranscodeOutboxDispatcher struct {
	// repository 查询待投递事件并保存投递结果或重试信息。
	repository domain.TranscodeOutboxRepository
	// publisher 将转码任务发布到消息队列。
	publisher domain.TranscodeJobPublisher
}

// NewTranscodeOutboxDispatcher 创建转码 outbox 投递器。
func NewTranscodeOutboxDispatcher(repository domain.TranscodeOutboxRepository, publisher domain.TranscodeJobPublisher) *TranscodeOutboxDispatcher {
	return &TranscodeOutboxDispatcher{repository: repository, publisher: publisher}
}

// Run 在后台启动 outbox 投递循环，并返回表示循环退出的完成信号。
// 流程：启动 goroutine -> 立即扫描待投递事件 -> 发布并更新事件状态 -> 等待下一轮或上下文取消 -> 关闭完成信号。
func (d *TranscodeOutboxDispatcher) Run(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		// 1. 定时扫描与应用共用生命周期上下文，停止时保留未完成事件供下次启动处理。
		ticker := time.NewTicker(outboxPollInterval)
		defer ticker.Stop()

		for {
			if ctx.Err() != nil {
				return
			}

			// 2. 读取一批待投递事件；读取失败时记录日志并等待下一轮重试。
			events, err := d.repository.ListPending(ctx, outboxBatchSize)
			if err != nil {
				if ctx.Err() == nil {
					slog.Warn("读取转码outbox失败", "error", err)
				}
			} else {
				for _, event := range events {
					// 3. 处理每条事件前检查退出信号，确保尚未处理的事件留在 outbox 中。
					if ctx.Err() != nil {
						return
					}

					// 4. 为单次消息发布设置超时，并等待发布器返回结果。
					publishCtx, cancel := context.WithTimeout(ctx, outboxPublishTimeout)
					err := d.publisher.PublishTranscodeJob(publishCtx, domain.TranscodeJob{
						EventID:   event.EventID,
						VideoID:   event.VideoID,
						SourceKey: event.SourceKey,
					})
					cancel()

					if err != nil {
						// 5. 发布失败时记录固定间隔的重试时间；若应用正在关闭则保留事件原状态。
						if ctx.Err() != nil {
							return
						}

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

					// 6. 发布成功后标记已投递；两步之间崩溃可能重发，因此采用至少一次投递。
					updateErr := d.repository.MarkPublished(ctx, event.EventID)
					if updateErr != nil {
						// 标记失败时事件仍可被再次读取，避免消息丢失。
						slog.Error("RabbitMQ已确认但标记outbox失败，事件之后可能重发", "event_id", event.EventID, "video_id", event.VideoID, "error", updateErr)
					}
				}
			}
			// 7. 等待下一次轮询或应用取消信号。
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return done
}
