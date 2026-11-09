package application

import (
	"MiniTube/internal/video/domain"
	"context"
	"errors"
	"fmt"
)

// MediaService 执行转码任务并推进视频媒体处理状态。
type MediaService struct {
	// repo 读取并更新转码任务对应的视频记录。
	repo domain.VideoRepository
	// transcoder 将源视频转换为可播放的转码产物。
	transcoder domain.Transcoder
	// covers 从源视频生成封面产物。
	covers domain.CoverGenerator
}

// NewMediaService 创建媒体处理服务并注入视频、转码和封面生成能力。
func NewMediaService(repo domain.VideoRepository, transcoder domain.Transcoder, covers domain.CoverGenerator) *MediaService {
	return &MediaService{repo: repo, transcoder: transcoder, covers: covers}
}

// ProcessJob 处理一条转码任务，并推进视频状态至 ready。
// 流程：查询视频 -> 判断任务是否仍有效 -> 标记 processing -> 转码和生成封面 -> 保存产物并标记 ready。
func (s *MediaService) ProcessJob(ctx context.Context, job domain.TranscodeJob) error {
	// 1. 按任务中的视频 ID 读取记录；记录不存在说明消息已失去处理目标，按过期消息确认。
	video, err := s.repo.FindByID(ctx, job.VideoID)
	if err != nil {
		if errors.Is(err, domain.ErrVideoNotFound) {
			return nil
		}
		return fmt.Errorf("查找视频 %d 以转码: %w", job.VideoID, err)
	}
	// 2. 仅处理 uploaded 或 processing 状态；首次处理先持久化 processing，重试则续跑。
	switch video.Status {
	case domain.StatusProcessing:
	case domain.StatusUploaded:
		video.Status = domain.StatusProcessing
		if err := s.repo.Save(ctx, video); err != nil {
			return fmt.Errorf("修改视频状态为 %d processing: %w", job.VideoID, err)
		}
	default:
		// 已完成或已失效的任务不再执行，返回 nil 让队列确认该消息。
		return nil
	}

	// 3. 根据源视频生成播放转码产物。
	renditionKey, err := s.transcoder.Transcode(ctx, video.ObjectKey)
	if err != nil {
		return fmt.Errorf("转码视频 %d: %w", job.VideoID, err)
	}
	// 4. 从源视频生成封面产物。
	coverKey, err := s.covers.Generate(ctx, video.ObjectKey)
	if err != nil {
		return fmt.Errorf("为视频生成封面 %d: %w", job.VideoID, err)
	}
	// 5. 保存两个产物地址并将视频状态推进为 ready。
	video.RenditionObjectKey = renditionKey
	video.CoverObjectKey = coverKey
	video.Status = domain.StatusReady
	if err := s.repo.Save(ctx, video); err != nil {
		return fmt.Errorf("保存已转码视频 %d: %w", job.VideoID, err)
	}
	return nil
}

// MarkFailed 将仍处于转码流程中的视频标记为 failed。
// 流程：查询视频 -> 仅接受 uploaded 或 processing 状态 -> 保存 failed 状态。
func (s *MediaService) MarkFailed(ctx context.Context, videoID int64) error {
	// 1. 查询视频；记录不存在时没有可更新的转码状态，按过期任务处理。
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		if errors.Is(err, domain.ErrVideoNotFound) {
			return nil
		}
		return fmt.Errorf("查找视频 %d 以修改状态为failed: %w", videoID, err)
	}
	// 2. 仅将转码流程中的状态标记为失败，避免覆盖已经结束的媒体处理状态。
	if video.Status == domain.StatusProcessing || video.Status == domain.StatusUploaded {
		video.Status = domain.StatusFailed
		// 3. 持久化失败状态。
		if err := s.repo.Save(ctx, video); err != nil {
			return fmt.Errorf("标记视频 %d 为failed: %w", videoID, err)
		}
	}
	return nil
}
