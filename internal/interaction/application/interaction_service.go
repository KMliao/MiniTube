package application

import (
	"MiniTube/internal/interaction/domain"
	"context"
	"fmt"
)

type InteractionService struct {
	// 持有社交行为的repo和对其他业务的能力要求的接口
	// 由主函数插线
	repo  domain.InteractionRepository
	gates domain.ExternalGate
}

func NewInteractionService(repo domain.InteractionRepository, gates domain.ExternalGate) *InteractionService {
	return &InteractionService{repo: repo, gates: gates}
}

// 评论分页业务常数
const (
	// 默认一页的大小
	defaultCommentPageSize = 20
	// 一页的最大值
	maxCommentPageSize     = 50
)

// 评论分页一页的形状，跟视频一样采用游标分页
type CommentPage struct {
	Items      []domain.Comment
	NextCursor int64
	HasMore    bool
}

// 点赞业务
// 1.幂等点赞，并返回点赞后的点赞总数
func (s *InteractionService) LikeVideo(ctx context.Context, userID, videoID int64) (int64, error) {
	// 调用gate确认视频是发布状态
	if err := s.gates.EnsureVideoVisible(ctx, videoID); err != nil {
		// 包一层上下文即可，领域错误会在EnsureVideoVisible内部被抛出
		return 0, fmt.Errorf("确认视频%d处于发布状态: %w", videoID, err)
	}
	// 点赞
	if err := s.repo.InsertLike(ctx, userID, videoID); err != nil {
		return 0, fmt.Errorf("插入用户%d对视频%d的点赞: %w", userID, videoID, err)
	}
	// 统计点赞数
	count, err := s.repo.CountLikes(ctx, videoID)
	if err != nil {
		return 0, fmt.Errorf("统计视频%d的点赞总数: %w", videoID, err)
	}
	return count, nil
}

// 2.幂等取消点赞，并返回取消点赞后的点赞总数
func (s *InteractionService) UnlikeVideo(ctx context.Context, userID, videoID int64) (int64, error) {
	// 不做视频发布状态检查，为了视频被删了也可以取消点赞（但是这个似乎根本不会发生？）
	if err := s.repo.DeleteLike(ctx, userID, videoID); err != nil {
		return 0, fmt.Errorf("取消用户%d对视频%d的点赞: %w", userID, videoID, err)
	}
	count, err := s.repo.CountLikes(ctx, videoID)
	if err != nil {
		return 0, fmt.Errorf("统计视频%d的点赞总数: %w", videoID, err)
	}
	return count, nil
}

// 关注业务
// 1.幂等关注
// follower是发起关注的人，followee是被关注的人
func (s *InteractionService) Follow(ctx context.Context, followerID, followeeID int64) error {
	// 先校验一下是不是自己关注自己，然后再做别的校验和业务操作
	if followerID == followeeID {
		return domain.ErrFollowSelf
	}
	// 确认被关注的人是存在
	if err := s.gates.EnsureUserExists(ctx, followeeID); err != nil {
		return fmt.Errorf("确认用户%d存在: %w", followeeID, err)
	}
	// 插入关注关系
	if err := s.repo.InsertFollow(ctx, followerID, followeeID); err != nil {
		return fmt.Errorf("插入关注关系 %d -> %d: %w", followerID, followeeID, err)
	}
	return nil
}

// 2.幂等取关
func (s *InteractionService) Unfollow(ctx context.Context, followerID, followeeID int64) error {
	if err := s.repo.DeleteFollow(ctx, followerID, followeeID); err != nil {
		return fmt.Errorf("删除关注关系 %d -> %d: %w", followerID, followeeID, err)
	}
	return nil
}

// 评论业务
// 1.非幂等插入一条评论
func (s *InteractionService) AddComment(ctx context.Context, userID, videoID int64, content string) (*domain.Comment, error) {
	// 确认视频存在
	if err := s.gates.EnsureVideoVisible(ctx, videoID); err != nil {
		return nil, fmt.Errorf("确认视频%d处于发布状态: %w", videoID, err)
	}
	// 构造一条评论
	comment := &domain.Comment{
		VideoID: videoID,
		UserID:  userID,
		Content: content,
	}
	// 评论入库
	if err := s.repo.InsertComment(ctx, comment); err != nil {
		return nil, fmt.Errorf("给视频%d插入评论: %w", videoID, err)
	}
	return comment, nil
}

// 2.拿某个视频的一页评论，跟视频同样的游标分页逻辑
func (s *InteractionService) ListComments(ctx context.Context, videoID int64, cursor int64, limit int) (*CommentPage, error) {
	// 确认视频存在
	if err := s.gates.EnsureVideoVisible(ctx, videoID); err != nil {
		return nil, fmt.Errorf("确认视频%d处于发布状态: %w", videoID, err)
	}
	// 页大小过滤
	if limit <= 0 {
		limit = defaultCommentPageSize
	}
	if limit > maxCommentPageSize {
		limit = maxCommentPageSize
	}
	// 取出一页评论，返回是[]domain.Comment，要进一步包上NextCursor和HasMore变成业务分页形状
	rows, err := s.repo.ListComments(ctx, videoID, cursor, limit)
	if err != nil {
		return nil, fmt.Errorf("获取视频%d分页评论失败: %w", videoID, err)
	}
	// 声明业务分页数据形状
	var comments CommentPage
	// 根据这页数据的长度来设置HasMore和NextCursor，infra内部是取了limit+1条
	// 如果取到limit+1条，就说明这页之后还有数据，设置HasMore=true，并且裁掉最后一条数据后取最后一条数据的id作为NextCursor因为取了limit+1条
	// 反之HasMore=false，不用裁数据，但是设置NextCursor时注意是不是空切片，非空切片就取最后一条数据的ID，否则保留默认值“0”
	if len(rows) == limit+1 {
		comments.HasMore = true
		// 裁掉最后一条数据
		rows = rows[:len(rows)-1]
		// 拿出最后一条的id设置为NextCursor
		comments.NextCursor = rows[len(rows)-1].ID
		// 塞入这一页评论
		comments.Items = rows
	} else {
		// 不裁数据直接塞
		comments.Items = rows
		comments.HasMore = false
		// 不是空切片就拿最后一条数据的ID设置为NextCursor
		if len(rows) != 0 {
			comments.NextCursor = rows[len(rows)-1].ID
		}
		// 没进入上面的if，NextCursor会自然保持0
 	}
	return &comments, nil	
}