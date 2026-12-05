package infrastructure

import (
	"MiniTube/internal/video/domain"
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// ViewStatsRepository 将播放量同步写入读模型。
// 选择同步写 MySQL 是为了保证 Feed/榜单看到的数据有明确来源；
// 如果后续播放 QPS 成为瓶颈，再替换为 Redis 日计数器 + 批量落库。
type ViewStatsRepository struct {
	db *gorm.DB
}

func NewViewStatsRepository(db *gorm.DB) *ViewStatsRepository {
	return &ViewStatsRepository{db: db}
}

// IncrView 同时增加当前总浏览量和当天浏览量。
func (r *ViewStatsRepository) IncrView(ctx context.Context, videoID int64) error {
	date := time.Now().Format("2006-01-02")
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`
			INSERT INTO video_stats (video_id, view_count)
			VALUES (?, 1)
			ON DUPLICATE KEY UPDATE view_count = view_count + 1`, videoID).Error; err != nil {
			return fmt.Errorf("增加视频%d当前浏览量: %w", videoID, err)
		}
		if err := tx.Exec(`
			INSERT INTO video_daily_stats (stat_date, video_id, view_count)
			VALUES (?, ?, 1)
			ON DUPLICATE KEY UPDATE view_count = view_count + 1`, date, videoID).Error; err != nil {
			return fmt.Errorf("增加视频%d当天浏览量: %w", videoID, err)
		}
		return nil
	})
	return err
}

var _ domain.ViewCounter = (*ViewStatsRepository)(nil)
