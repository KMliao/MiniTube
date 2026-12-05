package main

// Gate负责实现社交行为domain中的ExternalGate对其他业务层要求的能力，它去其他模块查这些事实，并翻译成社交领域自己的错误
// 这里就需要使用User和Video的infra来实现能力，还可能用到它们各自的领域错误，进一步翻译成社交领域自己的错误
// 因为它要知道其他业务层的东西，所以要跟main放同一个包里
// 在main中初始化社交行为application前先新建一个serviceGate，然后往里插入
import (
	userinfra "MiniTube/internal/user/infrastructure"
	videoinfra "MiniTube/internal/video/infrastructure"
	videodomain "MiniTube/internal/video/domain"
	userdomain "MiniTube/internal/user/domain"
	interactiondomain "MiniTube/internal/interaction/domain"
	"context"
	"errors"
	"fmt"
)


type serviceGate struct {
	// 直接持有infra对象，复用main中初始化的infra对象
	videos *videoinfra.VideoRepository
	users  *userinfra.UserRepository
}

func (g serviceGate) EnsureVideoVisible(ctx context.Context, videoID int64) error {
	// 查视频
	video, err := g.videos.FindByID(ctx, videoID)
	if err != nil {
		return fmt.Errorf("gate查询视频%d: %w", videoID, err)
	}
	// 进一步判断视频是不是发布状态
	if !videodomain.IsPublished(video.Status) {
		// 非发布状态才是返回社交领域里面那个视频未找到的领域错误
		return interactiondomain.ErrVideoNotFound
	}
	return nil
}

// 检查用户是否存在
func (g serviceGate) EnsureUserExists(ctx context.Context, userID int64) error {
	_, err := g.users.FindByID(ctx, userID)
	if err != nil {
		// 判断一下是不是用户不存在的错误，是的话就换成社交领域的用户不存在错误
		if errors.Is(err, userdomain.ErrUserNotFound) {
			return interactiondomain.ErrUserNotFound
		}
		return fmt.Errorf("gate确认用户%d: %w", userID, err)
	}
	return nil
}

// 确认gate已经完整实现社交行为domain中的ExternalGate定义的端口
// 这里就是尝试把一个serviceGate类型的空结构体赋值给domain里的ExternalGate
// 如果方法没实现/实现错了，这行代码就过不了编译
var _ interactiondomain.ExternalGate = serviceGate{}

