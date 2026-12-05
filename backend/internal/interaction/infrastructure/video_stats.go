package infrastructure

import (
	"fmt"
	"time"

	"gorm.io/gorm"
)

// 读模型写入约定：
//   - 关系表（video_likes/comments/video_favorites）是正确性来源；
//   - 这里只维护展示用的当前总数和按天行为增量；
//   - 两者始终放在同一个事务里，避免“关系写入成功但计数没更新”。
const statsDateLayout = "2006-01-02"

// statsDate 统一按服务进程本地日期分桶。当前项目单时区部署，和用户看到的自然日一致。
func statsDate(now time.Time) string {
	return now.Format(statsDateLayout)
}

// bumpVideoStats 原子调整当前总数；负数结果会被夹到 0，防止重复取消导致负计数。
func bumpVideoStats(tx *gorm.DB, videoID, likeDelta, favoriteDelta, commentDelta int64) error {
	if err := tx.Exec(`
		INSERT INTO video_stats (video_id, like_count, favorite_count, comment_count)
		VALUES (?, GREATEST(0, ?), GREATEST(0, ?), GREATEST(0, ?))
		ON DUPLICATE KEY UPDATE
			like_count = GREATEST(0, like_count + ?),
			favorite_count = GREATEST(0, favorite_count + ?),
			comment_count = GREATEST(0, comment_count + ?)`,
		videoID, likeDelta, favoriteDelta, commentDelta,
		likeDelta, favoriteDelta, commentDelta).Error; err != nil {
		return fmt.Errorf("更新视频%d当前统计: %w", videoID, err)
	}
	return nil
}

// bumpDailyStats 记录行为增量。取消点赞/收藏单独累加 remove，不抹掉历史 add。
func bumpDailyStats(tx *gorm.DB, date string, videoID, likeAdd, likeRemove, favoriteAdd, favoriteRemove, commentCount int64) error {
	if err := tx.Exec(`
		INSERT INTO video_daily_stats
			(stat_date, video_id, like_add_count, like_remove_count,
			 favorite_add_count, favorite_remove_count, comment_count)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			like_add_count = like_add_count + VALUES(like_add_count),
			like_remove_count = like_remove_count + VALUES(like_remove_count),
			favorite_add_count = favorite_add_count + VALUES(favorite_add_count),
			favorite_remove_count = favorite_remove_count + VALUES(favorite_remove_count),
			comment_count = comment_count + VALUES(comment_count)`,
		date, videoID, likeAdd, likeRemove, favoriteAdd, favoriteRemove, commentCount).Error; err != nil {
		return fmt.Errorf("更新视频%d日统计: %w", videoID, err)
	}
	return nil
}
