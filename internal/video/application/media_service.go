package application

import (
	"MiniTube/internal/video/domain"
	"context"
	"errors"
	"fmt"
)

// 转码任务业务逻辑

// 目前只需要实现这两个函数，转码和标记视频失败
// ProcessJob(ctx context.Context, job domain.TranscodeJob) error
// MarkFailed(ctx context.Context, videoID int64) error

// 消费 transcode job，推进视频状态机 uploaded -> processing -> ready
type MediaService struct {
	// 视频存储服务
	repo domain.VideoRepository
	// FFmpeg服务
	transcoder domain.Transcoder
	// 封面生成服务
	covers domain.CoverGenerator
}

func NewMediaService(repo domain.VideoRepository, transcoder domain.Transcoder, covers domain.CoverGenerator) *MediaService {
	return &MediaService{repo: repo, transcoder: transcoder, covers: covers}
}

// 处理一条转码任务
// 状态机与幂等语义：
// ready：任务已完成的重复投递，直接成功返回
// uploaded：合法入口，先推进 processing 再干活
// processing：上次处理中途崩溃的重投，跳过状态迁移直接续跑
// 其他状态（aborted/failed 等）：消息过期，丢弃（返回 nil = Ack）
// 视频已删除：消息过期，丢弃
func (s *MediaService) ProcessJob(ctx context.Context, job domain.TranscodeJob) error {
	// 先拿出视频
	video, err := s.repo.FindByID(ctx, job.VideoID)
	if err != nil {
		// 进一步判断错误类型
		if errors.Is(err, domain.ErrVideoNotFound) {
			// 消息在队列里排队时视频被删了，任务过期，按成功丢弃
			return nil
		}
		return fmt.Errorf("查找视频 %d 以转码: %w", job.VideoID, err)
	}
	// switch根据视频状态决定怎么处理
	switch video.Status {
	case domain.StatusProcessing:
		// Processing，啥都不做，往后继续处理流程
	case domain.StatusUploaded:
		// Uploaded，合法状态，推进状态到Processing并立刻刷新视频状态
		video.Status = domain.StatusProcessing
		if err := s.repo.Save(ctx, video); err != nil {
			return fmt.Errorf("修改视频状态为 %d processing: %w", job.VideoID, err)
		}
	default:
		// 这里包含了其他状态以及Ready状态的处理，都当成功处理就行
		return nil
	}
	// 能出Switch的说明需要继续处理视频
	// 先转码视频
	renditionKey, err := s.transcoder.Transcode(ctx, video.ObjectKey)
	if err != nil {
		return fmt.Errorf("转码视频 %d: %w", job.VideoID, err)
	}
	// 再视频中截取一帧封面
	coverKey, err := s.covers.Generate(ctx, video.ObjectKey)
	if err != nil {
		return fmt.Errorf("为视频生成封面 %d: %w", job.VideoID, err)
	}
	// 更新视频的RenditionObjectKey，CoverObjectKey，Status字段并入库
	video.RenditionObjectKey = renditionKey
	video.CoverObjectKey = coverKey
	video.Status = domain.StatusReady
	if err := s.repo.Save(ctx, video); err != nil {
		return fmt.Errorf("保存已转码视频 %d: %w", job.VideoID, err)
	}
	return nil
}

// 将视频状态推进到failed
// 只有曾经有机会被处理的视频重试次数超了才用这个函数推进到failed，一开始就是毒信的那种不调用这个函数
// 所以有两种情况可以调用这个函数，processing或者uploaded
// processing就是正常的处理重试次数超了
// uploaded是出现在上面那个Switch里的情况，就是视频连推进到processing都失败，所以最后会停留在uploaded状态
func (s *MediaService) MarkFailed(ctx context.Context, videoID int64) error {
	// 拿出视频
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		if errors.Is(err, domain.ErrVideoNotFound) {
			return nil
		}
		return fmt.Errorf("查找视频 %d 以修改状态为failed: %w", videoID, err)
	}
	// 只有曾经进入过处理流程的状态允许标记失败
	// 还有ready/aborted也不会被标记failed，保证视频状态不回退或者越界
	if video.Status == domain.StatusProcessing || video.Status == domain.StatusUploaded {
		video.Status = domain.StatusFailed
		if err := s.repo.Save(ctx, video); err != nil {
			return fmt.Errorf("标记视频 %d 为failed: %w", videoID, err)
		}
	}
	return nil
}
