package application

import (
	"MiniTube/internal/video/domain"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

const (
	defaultTranscodeJobTimeout = 5 * time.Minute
	transcodeLeaseGracePeriod  = 30 * time.Second
	claimReleaseTimeout        = 5 * time.Second
	fanoutTimeout              = 5 * time.Second
)

// MediaService 执行转码任务并推进视频媒体处理状态。
type MediaService struct {
	// repo 读取并更新转码任务对应的视频记录。
	repo domain.VideoRepository
	// transcoder 将源视频转换为可播放的转码产物。
	transcoder domain.Transcoder
	// covers 从源视频生成封面产物。
	covers domain.CoverGenerator
	// fanout 在视频进入 ready 后执行关注流推模型投递；为空时只保留拉模型路径。
	fanout domain.ReadyVideoFanout
	// claimLeaseDuration 比单任务超时稍长，避免正常转码尚未结束时租约提前过期。
	claimLeaseDuration time.Duration
}

// NewMediaService 创建媒体处理服务并注入视频、转码、封面生成和关注流投递能力。
func NewMediaService(repo domain.VideoRepository, transcoder domain.Transcoder, covers domain.CoverGenerator, jobTimeout time.Duration, fanout domain.ReadyVideoFanout) *MediaService {
	if jobTimeout <= 0 {
		jobTimeout = defaultTranscodeJobTimeout
	}
	return &MediaService{
		repo:               repo,
		transcoder:         transcoder,
		covers:             covers,
		fanout:             fanout,
		claimLeaseDuration: jobTimeout + transcodeLeaseGracePeriod,
	}
}

// ProcessJob 处理一条转码任务，并推进视频状态至 ready。
// 流程：原子领取任务 -> 转码和生成封面 -> 保存产物并标记 ready -> 失败时释放领取租约。
func (s *MediaService) ProcessJob(ctx context.Context, job domain.TranscodeJob) error {
	// 1. 为本次处理生成独立令牌，并通过数据库条件更新抢占任务。
	claimToken, err := domain.NewTranscodeClaimToken()
	if err != nil {
		return err
	}
	claim, err := s.repo.TryClaimTranscode(ctx, job.VideoID, claimToken, s.claimLeaseDuration)
	if err != nil {
		if errors.Is(err, domain.ErrVideoNotFound) {
			// 记录不存在说明消息已失去处理目标，按过期消息确认。
			return nil
		}
		return fmt.Errorf("领取视频 %d 的转码任务: %w", job.VideoID, err)
	}
	if claim == nil {
		return fmt.Errorf("领取视频%d的转码任务未返回结果", job.VideoID)
	}
	if !claim.Claimed {
		// processing 表示其他 worker 正在处理或租约刚到期，消息应延迟后重试；ready、failed 等状态直接确认。
		if claim.Video != nil && claim.Video.Status == domain.StatusProcessing {
			retryAfter := claim.RetryAfter
			if retryAfter <= 0 {
				// 租约可能刚好在 UPDATE 和状态回读之间到期，留一个短延迟重新竞争，不能直接确认消息。
				retryAfter = time.Second
			}
			return &domain.TranscodeClaimBusyError{RetryAfter: retryAfter}
		}
		return nil
	}
	video := claim.Video
	if video == nil {
		return fmt.Errorf("视频%d领取成功但未返回视频记录", job.VideoID)
	}

	// 2. 任何转码错误或数据库保存失败都会释放本次令牌；若进程崩溃，租约到期后也可重新领取。
	completed := false
	defer func() {
		if completed {
			return
		}
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), claimReleaseTimeout)
		defer cancel()
		if err := s.repo.ReleaseTranscodeClaim(releaseCtx, video.ID, claimToken); err != nil {
			slog.Warn("释放转码任务领取租约失败，等待租约到期回收", "video_id", video.ID, "error", err)
		}
	}()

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
	// published_at 只在首次进入 ready 时写入；后续重试不会把发布时间往后推。
	video.RenditionObjectKey = renditionKey
	video.CoverObjectKey = coverKey
	video.Status = domain.StatusReady
	if video.PublishedAt == nil {
		publishedAt := time.Now()
		video.PublishedAt = &publishedAt
	}
	video.TranscodeClaimToken = nil
	video.TranscodeLeaseUntil = nil
	if err := s.repo.Save(ctx, video); err != nil {
		return fmt.Errorf("保存已转码视频 %d: %w", job.VideoID, err)
	}
	completed = true

	// 6. 视频已经 ready，异步语义的关注流投递在此同步执行；失败只告警，视频默认仍是 pull 模式，不会丢。
	if s.fanout != nil {
		fanoutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fanoutTimeout)
		defer cancel()
		if err := s.fanout.PublishReadyVideo(fanoutCtx, video.ID, video.UserID); err != nil {
			slog.Warn("视频 ready 后执行关注流投递失败，保留拉模型路径", "video_id", video.ID, "error", err)
		}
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
		video.TranscodeClaimToken = nil
		video.TranscodeLeaseUntil = nil
		// 3. 持久化失败状态。
		if err := s.repo.Save(ctx, video); err != nil {
			return fmt.Errorf("标记视频 %d 为failed: %w", videoID, err)
		}
	}
	return nil
}
