package infrastructure

import (
	"fmt"

	"gorm.io/gorm"
)

// 读模型写入约定：
//   - 关系表（video_likes/comments/video_favorites）是正确性来源；
//   - 这里只维护展示用的当前总数；
//   - 关系写入和计数更新放在同一个事务里，避免“关系写入成功但计数没更新”。
//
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
