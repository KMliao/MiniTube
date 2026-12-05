package infrastructure

import (
	"MiniTube/internal/interaction/domain"
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// InteractionRepository 负责社交关系写模型，并在同一事务里维护 video_stats/video_daily_stats。
// 读 Feed 时只读统计表；关系表仍用于 liked_by_me、关注列表和统计对账。
type InteractionRepository struct {
	db *gorm.DB
}

func NewInteractionRepository(db *gorm.DB) *InteractionRepository {
	return &InteractionRepository{db: db}
}

// InsertLike 幂等点赞。只有真正插入了新关系才增加计数，重复点赞不会重复计数。
func (r *InteractionRepository) InsertLike(ctx context.Context, userID, videoID int64) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Exec(
			"INSERT INTO video_likes (user_id, video_id) VALUES (?, ?) ON DUPLICATE KEY UPDATE id = id",
			userID, videoID)
		if result.Error != nil {
			return fmt.Errorf("插入用户%d对视频%d点赞: %w", userID, videoID, result.Error)
		}
		if result.RowsAffected == 0 {
			return nil
		}
		date := statsDate(time.Now())
		if err := bumpVideoStats(tx, videoID, 1, 0, 0); err != nil {
			return err
		}
		return bumpDailyStats(tx, date, videoID, 1, 0, 0, 0, 0)
	})
	return err
}

// DeleteLike 幂等取消点赞。只有真正删除了关系才减少当前计数，并记录一次 remove 行为。
func (r *InteractionRepository) DeleteLike(ctx context.Context, userID, videoID int64) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Exec(
			"DELETE FROM video_likes WHERE user_id = ? AND video_id = ?",
			userID, videoID)
		if result.Error != nil {
			return fmt.Errorf("取消用户%d对视频%d的点赞: %w", userID, videoID, result.Error)
		}
		if result.RowsAffected == 0 {
			return nil
		}
		date := statsDate(time.Now())
		if err := bumpVideoStats(tx, videoID, -1, 0, 0); err != nil {
			return err
		}
		return bumpDailyStats(tx, date, videoID, 0, 1, 0, 0, 0)
	})
	return err
}

// CountLikes 返回关系表中的精确当前点赞数，用于点赞/取消点赞接口的即时响应。
func (r *InteractionRepository) CountLikes(ctx context.Context, videoID int64) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Raw("SELECT COUNT(*) FROM video_likes WHERE video_id = ?", videoID).
		Scan(&count).Error
	if err != nil {
		return 0, fmt.Errorf("统计视频%d的点赞数: %w", videoID, err)
	}
	return count, nil
}

// InsertFavorite 幂等收藏，计数更新规则与点赞一致。
func (r *InteractionRepository) InsertFavorite(ctx context.Context, userID, videoID int64) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Exec(
			"INSERT INTO video_favorites (user_id, video_id) VALUES (?, ?) ON DUPLICATE KEY UPDATE id = id",
			userID, videoID)
		if result.Error != nil {
			return fmt.Errorf("插入用户%d对视频%d的收藏: %w", userID, videoID, result.Error)
		}
		if result.RowsAffected == 0 {
			return nil
		}
		date := statsDate(time.Now())
		if err := bumpVideoStats(tx, videoID, 0, 1, 0); err != nil {
			return err
		}
		return bumpDailyStats(tx, date, videoID, 0, 0, 1, 0, 0)
	})
	return err
}

// DeleteFavorite 幂等取消收藏。
func (r *InteractionRepository) DeleteFavorite(ctx context.Context, userID, videoID int64) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Exec(
			"DELETE FROM video_favorites WHERE user_id = ? AND video_id = ?",
			userID, videoID)
		if result.Error != nil {
			return fmt.Errorf("取消用户%d对视频%d的收藏: %w", userID, videoID, result.Error)
		}
		if result.RowsAffected == 0 {
			return nil
		}
		date := statsDate(time.Now())
		if err := bumpVideoStats(tx, videoID, 0, -1, 0); err != nil {
			return err
		}
		return bumpDailyStats(tx, date, videoID, 0, 0, 0, 1, 0)
	})
	return err
}

// CountFavorites 返回关系表中的精确当前收藏数。
func (r *InteractionRepository) CountFavorites(ctx context.Context, videoID int64) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Raw("SELECT COUNT(*) FROM video_favorites WHERE video_id = ?", videoID).
		Scan(&count).Error
	if err != nil {
		return 0, fmt.Errorf("统计视频%d的收藏数: %w", videoID, err)
	}
	return count, nil
}

// InsertFollow 幂等关注。关注不参与视频热度分数，因此不写 video_stats。
func (r *InteractionRepository) InsertFollow(ctx context.Context, followerID, followeeID int64) error {
	err := r.db.WithContext(ctx).Exec(
		"INSERT INTO follows (follower_id, followee_id) VALUES (?, ?) ON DUPLICATE KEY UPDATE id = id",
		followerID, followeeID).Error
	if err != nil {
		return fmt.Errorf("插入关注关系 %d -> %d: %w", followerID, followeeID, err)
	}
	return nil
}

// DeleteFollow 幂等取关。
func (r *InteractionRepository) DeleteFollow(ctx context.Context, followerID, followeeID int64) error {
	if err := r.db.WithContext(ctx).Exec(
		"DELETE FROM follows WHERE follower_id = ? AND followee_id = ?",
		followerID, followeeID).Error; err != nil {
		return fmt.Errorf("删除关注关系 %d -> %d: %w", followerID, followeeID, err)
	}
	return nil
}

// InsertComment 插入评论，并在同一事务中增加当前评论数和当天评论行为数。
func (r *InteractionRepository) InsertComment(ctx context.Context, c *domain.Comment) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(c).Error; err != nil {
			return fmt.Errorf("给视频%d插入用户%d的评论: %w", c.VideoID, c.UserID, err)
		}
		date := statsDate(time.Now())
		if err := bumpVideoStats(tx, c.VideoID, 0, 0, 1); err != nil {
			return err
		}
		return bumpDailyStats(tx, date, c.VideoID, 0, 0, 0, 0, 1)
	})
	return err
}

// ListComments 按评论 ID 倒序返回一页；多取一条由 application 判断 HasMore。
func (r *InteractionRepository) ListComments(ctx context.Context, videoID, cursor int64, limit int) ([]domain.Comment, error) {
	q := r.db.WithContext(ctx).
		Where("video_id = ?", videoID).
		Order("id DESC").
		Limit(limit + 1)
	if cursor > 0 {
		q = q.Where("id < ?", cursor)
	}
	var comments []domain.Comment
	if err := q.Find(&comments).Error; err != nil {
		return nil, fmt.Errorf("获取视频%d的一页评论: %w", videoID, err)
	}
	return comments, nil
}
