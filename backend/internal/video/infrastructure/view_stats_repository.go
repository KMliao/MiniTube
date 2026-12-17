package infrastructure

import (
	"MiniTube/internal/video/domain"
	"context"
	"fmt"

	"gorm.io/gorm"
)

// ViewStatsRepository 将播放量同步写入当前统计读模型。
// 选择同步写 MySQL 是为了保证 Feed/榜单看到的数据有明确来源；
// 如果后续播放 QPS 成为瓶颈，再替换为 Redis 缓冲 + 批量落库。
type ViewStatsRepository struct {
	db *gorm.DB
}

func NewViewStatsRepository(db *gorm.DB) *ViewStatsRepository {
	return &ViewStatsRepository{db: db}
}

// IncrView 增加当前总浏览量。
func (r *ViewStatsRepository) IncrView(ctx context.Context, videoID int64) error {
	if err := r.db.WithContext(ctx).Exec(`
		INSERT INTO video_stats (video_id, view_count)
		VALUES (?, 1)
		ON DUPLICATE KEY UPDATE view_count = view_count + 1`, videoID).Error; err != nil {
		return fmt.Errorf("增加视频%d当前浏览量: %w", videoID, err)
	}
	return nil
}

var _ domain.ViewCounter = (*ViewStatsRepository)(nil)
