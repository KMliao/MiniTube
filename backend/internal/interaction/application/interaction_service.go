package application

import (
	"MiniTube/internal/interaction/domain"
	"context"
	"fmt"
	"log/slog"
)

// InteractionService 协调用户点赞、关注和评论等互动操作。
type InteractionService struct {
	// repo 提供点赞、关注和评论关系的写入、删除与查询能力。
	repo domain.InteractionRepository
	// gates 检查互动操作依赖的视频可见性和用户存在性。
	gates domain.ExternalGate
	// followBackfiller 在新关注时回填对方的推模型视频；为空时只依赖后续新视频推送。
	followBackfiller domain.FollowFeedBackfiller
}

func NewInteractionService(repo domain.InteractionRepository, gates domain.ExternalGate, followBackfiller domain.FollowFeedBackfiller) *InteractionService {
	return &InteractionService{repo: repo, gates: gates, followBackfiller: followBackfiller}
}

const (
	// defaultCommentPageSize 是未指定页大小时使用的评论数量。
	defaultCommentPageSize = 20
	// maxCommentPageSize 限制单次评论查询的最大数量。
	maxCommentPageSize = 50
)

// CommentPage 表示评论游标分页的结果。
type CommentPage struct {
	Items      []domain.Comment
	NextCursor int64
	HasMore    bool
}

// LikeVideo 为视频添加点赞关系，并返回操作后的点赞总数。
// 流程：确认视频可见 -> 幂等写入点赞关系 -> 查询点赞总数。
func (s *InteractionService) LikeVideo(ctx context.Context, userID, videoID int64) (int64, error) {
	// 1. 确认视频当前可见，避免对不可访问的视频建立互动关系。
	if err := s.gates.EnsureVideoVisible(ctx, videoID); err != nil {
		return 0, fmt.Errorf("确认视频%d处于发布状态: %w", videoID, err)
	}

	// 2. 写入点赞关系；仓储负责将重复点赞处理为幂等操作。
	if err := s.repo.InsertLike(ctx, userID, videoID); err != nil {
		return 0, fmt.Errorf("插入用户%d对视频%d的点赞: %w", userID, videoID, err)
	}

	// 3. 查询本次操作后的点赞总数。
	count, err := s.repo.CountLikes(ctx, videoID)
	if err != nil {
		return 0, fmt.Errorf("统计视频%d的点赞总数: %w", videoID, err)
	}
	return count, nil
}

// UnlikeVideo 删除用户对视频的点赞关系，并返回操作后的点赞总数。
// 流程：幂等删除点赞关系 -> 查询点赞总数。
func (s *InteractionService) UnlikeVideo(ctx context.Context, userID, videoID int64) (int64, error) {
	// 1. 删除点赞关系，不检查视频可见性，以便清理已经不可见视频上的旧关系。
	if err := s.repo.DeleteLike(ctx, userID, videoID); err != nil {
		return 0, fmt.Errorf("取消用户%d对视频%d的点赞: %w", userID, videoID, err)
	}

	// 2. 查询删除后的点赞总数。
	count, err := s.repo.CountLikes(ctx, videoID)
	if err != nil {
		return 0, fmt.Errorf("统计视频%d的点赞总数: %w", videoID, err)
	}
	return count, nil
}

// FavoriteVideo 收藏一个当前可见的视频，并返回操作后的收藏总数。
func (s *InteractionService) FavoriteVideo(ctx context.Context, userID, videoID int64) (int64, error) {
	// 1. 收藏和点赞一样，只允许对当前公开的视频建立关系。
	if err := s.gates.EnsureVideoVisible(ctx, videoID); err != nil {
		return 0, fmt.Errorf("确认视频%d处于发布状态: %w", videoID, err)
	}
	// 2. 幂等写入收藏关系。
	if err := s.repo.InsertFavorite(ctx, userID, videoID); err != nil {
		return 0, fmt.Errorf("插入用户%d对视频%d的收藏: %w", userID, videoID, err)
	}
	// 3. 返回关系表中的精确当前收藏数。
	count, err := s.repo.CountFavorites(ctx, videoID)
	if err != nil {
		return 0, fmt.Errorf("统计视频%d的收藏总数: %w", videoID, err)
	}
	return count, nil
}

// UnfavoriteVideo 取消收藏；已经不可见的视频也允许清理旧关系。
func (s *InteractionService) UnfavoriteVideo(ctx context.Context, userID, videoID int64) (int64, error) {
	if err := s.repo.DeleteFavorite(ctx, userID, videoID); err != nil {
		return 0, fmt.Errorf("取消用户%d对视频%d的收藏: %w", userID, videoID, err)
	}
	count, err := s.repo.CountFavorites(ctx, videoID)
	if err != nil {
		return 0, fmt.Errorf("统计视频%d的收藏总数: %w", videoID, err)
	}
	return count, nil
}

// Follow 为用户建立关注关系。
// 流程：拒绝关注自己 -> 确认被关注用户存在 -> 幂等写入关注关系。
func (s *InteractionService) Follow(ctx context.Context, followerID, followeeID int64) error {
	// 1. 拒绝关注自己，避免产生无意义的自关联。
	if followerID == followeeID {
		return domain.ErrFollowSelf
	}

	// 2. 确认被关注用户存在，再建立关系。
	if err := s.gates.EnsureUserExists(ctx, followeeID); err != nil {
		return fmt.Errorf("确认用户%d存在: %w", followeeID, err)
	}

	// 3. 写入关注关系；仓储负责将重复关注处理为幂等操作。
	if err := s.repo.InsertFollow(ctx, followerID, followeeID); err != nil {
		return fmt.Errorf("插入关注关系 %d -> %d: %w", followerID, followeeID, err)
	}
	// 4. 新关注时回填对方已经发布的推模型视频；失败不影响关注成功，后续新视频仍会正常推送。
	if s.followBackfiller != nil {
		if err := s.followBackfiller.BackfillFollow(ctx, followerID, followeeID); err != nil {
			slog.Warn("关注成功后回填推模型收件箱失败", "follower_id", followerID, "followee_id", followeeID, "error", err)
		}
	}
	return nil
}

// Unfollow 删除用户之间的关注关系。
// 流程：幂等删除关注关系；如果作者因此回落到低粉档，则回填其粉丝收件箱。
func (s *InteractionService) Unfollow(ctx context.Context, followerID, followeeID int64) error {
	// 1. 删除指定方向的关注关系；不存在的关系也按成功处理。
	if err := s.repo.DeleteFollow(ctx, followerID, followeeID); err != nil {
		return fmt.Errorf("删除关注关系 %d -> %d: %w", followerID, followeeID, err)
	}
	// 2. 高粉作者可能因为取关变成低粉档；回填该作者的 ready 视频，避免读路径分类切换后漏视频。
	if s.followBackfiller != nil {
		if err := s.followBackfiller.BackfillAuthorInboxes(ctx, followeeID); err != nil {
			slog.Warn("取关后回填作者收件箱失败", "followee_id", followeeID, "error", err)
		}
	}
	return nil
}

// AddComment 为可见视频创建一条评论。
// 流程：确认视频可见 -> 组装评论 -> 保存评论。
func (s *InteractionService) AddComment(ctx context.Context, userID, videoID int64, content string) (*domain.Comment, error) {
	// 1. 确认评论目标当前可见。
	if err := s.gates.EnsureVideoVisible(ctx, videoID); err != nil {
		return nil, fmt.Errorf("确认视频%d处于发布状态: %w", videoID, err)
	}

	// 2. 组装评论领域对象。
	comment := &domain.Comment{
		VideoID: videoID,
		UserID:  userID,
		Content: content,
	}
	// 3. 将评论写入仓储并返回保存结果。
	if err := s.repo.InsertComment(ctx, comment); err != nil {
		return nil, fmt.Errorf("给视频%d插入评论: %w", videoID, err)
	}
	return comment, nil
}

// ListComments 查询指定视频的一页评论并生成下一页游标。
// 流程：确认视频可见 -> 规范页大小 -> 查询多一条判断是否还有后续 -> 组装分页结果。
func (s *InteractionService) ListComments(ctx context.Context, videoID int64, cursor int64, limit int) (*CommentPage, error) {
	// 1. 只允许为当前可见的视频查询评论。
	if err := s.gates.EnsureVideoVisible(ctx, videoID); err != nil {
		return nil, fmt.Errorf("确认视频%d处于发布状态: %w", videoID, err)
	}

	// 2. 将页大小限制在默认值与最大值之间。
	if limit <= 0 {
		limit = defaultCommentPageSize
	}
	if limit > maxCommentPageSize {
		limit = maxCommentPageSize
	}
	// 3. 查询 limit+1 条评论，多出的一条只用于判断是否还有下一页。
	rows, err := s.repo.ListComments(ctx, videoID, cursor, limit)
	if err != nil {
		return nil, fmt.Errorf("获取视频%d分页评论失败: %w", videoID, err)
	}
	// 4. 裁掉判断用的多余记录，并根据本页最后一条评论生成游标。
	var comments CommentPage
	if len(rows) == limit+1 {
		comments.HasMore = true
		rows = rows[:len(rows)-1]
		comments.NextCursor = rows[len(rows)-1].ID
		comments.Items = rows
	} else {
		comments.Items = rows
		if len(rows) != 0 {
			comments.NextCursor = rows[len(rows)-1].ID
		}
	}
	return &comments, nil
}
