package infrastructure

import (
	"MiniTube/internal/video/domain"
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// SaveAndEnqueueTranscode 把视频状态更新和 outbox 事件插入放在同一事务中。
// 任一操作失败时事务回滚，避免出现 uploaded 视频却没有待投递事件的状态。
func (r *VideoRepository) SaveAndEnqueueTranscode(ctx context.Context, video *domain.Video, job domain.TranscodeJob) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := updateVideo(ctx, tx, video); err != nil {
			return err
		}

		event := domain.TranscodeOutboxEvent{
			EventID:     job.EventID,
			VideoID:     job.VideoID,
			SourceKey:   job.SourceKey,
			AvailableAt: time.Now().UTC(),
			LastError:   "",
		}
		if err := tx.Create(&event).Error; err != nil {
			return fmt.Errorf("插入转码outbox事件: %w", err)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("保存视频与转码outbox事务: %w", err)
	}

	// 只有提交成功后才更新调用方持有的视频版本。
	video.Version++
	return nil
}

// ListPending 按顺序读取当前可以投递的事件。
// 当前项目只有一个 API 实例和一个投递器，因此不需要租约或行锁。
// 投递器崩溃时事件仍未标记为已发送，进程重启后会再次读到它。
func (r *VideoRepository) ListPending(ctx context.Context, limit int) ([]domain.TranscodeOutboxEvent, error) {
	if limit <= 0 {
		limit = 20
	}
	now := time.Now().UTC()
	events := make([]domain.TranscodeOutboxEvent, 0, limit)
	// 内部的available_at <= ?实现了重试间隔，没有到达重试时间的记录不会被选中
	err := r.db.WithContext(ctx).
		Where("published_at IS NULL AND available_at <= ?", now).
		Order("id ASC").
		Limit(limit).
		Find(&events).Error
	if err != nil {
		return nil, fmt.Errorf("查找待投递转码outbox事件: %w", err)
	}

	return events, nil
}

// MarkPublished 在 RabbitMQ 确认收件后记录成功，避免正常情况下重复发送。
func (r *VideoRepository) MarkPublished(ctx context.Context, eventID string) error {
	result := r.db.WithContext(ctx).Model(&domain.TranscodeOutboxEvent{}).
		Where("event_id = ? AND published_at IS NULL", eventID).
		Updates(map[string]any{
			"published_at": time.Now().UTC(),
			"last_error":   "",
		})
	if result.Error != nil {
		return fmt.Errorf("标记转码outbox事件%s已投递: %w", eventID, result.Error)
	}
	return nil
}

// ScheduleRetry 记录失败次数、下一次尝试时间和最近一次错误。
func (r *VideoRepository) ScheduleRetry(ctx context.Context, eventID string, retryAt time.Time, lastError string) error {
	result := r.db.WithContext(ctx).Model(&domain.TranscodeOutboxEvent{}).
		Where("event_id = ? AND published_at IS NULL", eventID).
		Updates(map[string]any{
			"attempts":     gorm.Expr("attempts + 1"),
			"available_at": retryAt.UTC(),
			"last_error":   truncateOutboxError(lastError),
		})
	if result.Error != nil {
		return fmt.Errorf("安排转码outbox事件%s重试: %w", eventID, result.Error)
	}
	return nil
}

func truncateOutboxError(message string) string {
	runes := []rune(message)
	if len(runes) > 1024 {
		return string(runes[:1024])
	}
	return message
}
