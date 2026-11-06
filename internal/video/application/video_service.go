package application

import (
	"MiniTube/internal/video/domain"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"golang.org/x/sync/singleflight"
	"log/slog"
	"sort"
	"strings"
	"time"
)

// VideoService 协调视频资料、对象存储、缓存和播放统计相关操作。
type VideoService struct {
	// repo 提供视频资料和转码 outbox 事件的持久化能力。
	repo domain.VideoRepository
	// storage 提供分片上传、对象查询和临时 URL 签发能力。
	storage domain.ObjectStorage
	// presignTTL 是本服务签发的临时上传、播放和封面 URL 的有效期。
	presignTTL time.Duration
	// sf 合并同一进程内针对同一视频的并发缓存未命中请求。
	sf singleflight.Group
	// cache 缓存视频详情和短期不存在结果，减少重复回源。
	cache domain.VideoDetailCache
	// views 记录成功签发播放 URL 后的视频浏览量，并按播放会话 ID 去重。
	views domain.ViewCounter
}

// NewVideoService 创建视频应用服务，并为无效的临时 URL 有效期设置默认值。
func NewVideoService(repo domain.VideoRepository, storage domain.ObjectStorage, presignTTL time.Duration, cache domain.VideoDetailCache, views domain.ViewCounter) *VideoService {
	// 临时 URL 有效期必须为正数，否则使用默认的 15 分钟。
	if presignTTL <= 0 {
		presignTTL = time.Minute * 15
	}
	return &VideoService{
		repo:       repo,
		storage:    storage,
		presignTTL: presignTTL,
		cache:      cache,
		views:      views,
	}
}

// defaultPageSize 和 maxPageSize 限制视频列表的默认页大小与最大页大小。
var (
	defaultPageSize = 20
	maxPageSize     = 50
	// maxPartNumber 是对象存储允许的最大分片序号。
	maxPartNumber = 10000
	// maxPartURLsPerCall 限制单次签发的上传分片 URL 数量。
	maxPartURLsPerCall = 100
)

// S3 分片约束：普通分片至少 5 MiB（这里按 8 MiB 起步），单对象最多 5 TiB、最多 10,000 个分片。
const (
	minimumUploadPartSize int64 = 8 * 1024 * 1024
	partSizeAlignment     int64 = 1024 * 1024
	maximumUploadPartSize int64 = 5 * 1024 * 1024 * 1024
	maximumUploadFileSize int64 = 5 * 1024 * 1024 * 1024 * 1024
)

// CreateUpload 创建视频记录并初始化对象存储分片上传会话。
// 流程：校验文件元数据 -> 计算并保存分片方案 -> 创建对象存储会话 -> 保存 uploading 视频。
func (s *VideoService) CreateUpload(ctx context.Context, userID int64, title, description string, fileSize int64, fileSHA256 string) (*domain.Video, error) {
	// 1. 新客户端提供文件大小和 SHA-256 以启用断点续传；旧客户端可暂时省略两者继续上传。
	fileSHA256 = strings.ToLower(strings.TrimSpace(fileSHA256))
	partSize := int64(0)
	if fileSize != 0 || fileSHA256 != "" {
		if fileSize <= 0 || fileSize > maximumUploadFileSize || len(fileSHA256) != sha256.Size*2 {
			return nil, domain.ErrInvalidUploadMetadata
		}
		if _, err := hex.DecodeString(fileSHA256); err != nil {
			return nil, domain.ErrInvalidUploadMetadata
		}
		// 指纹用于恢复时确认用户重新选择的是同一个文件；后端不会读取整份文件重新计算哈希。
		// 旧客户端没有这些元数据时保留原上传行为，但任务列表会标记为不可恢复。
		partSize = minimumUploadPartSize
		minimumForPartLimit := (fileSize + int64(maxPartNumber) - 1) / int64(maxPartNumber)
		if minimumForPartLimit > partSize {
			partSize = ((minimumForPartLimit + partSizeAlignment - 1) / partSizeAlignment) * partSizeAlignment
		}
		if partSize > maximumUploadPartSize {
			return nil, domain.ErrInvalidUploadMetadata
		}
	}

	// 2. 生成源视频对象 key，作为本次上传的唯一存储位置。
	objectKey, err := domain.NewSourceObjectKey()
	if err != nil {
		return nil, fmt.Errorf("生成对象存储Key:%w", err)
	}
	// 3. 在对象存储中创建分片上传会话并取得会话 ID。
	uploadID, err := s.storage.CreateMultipartUpload(ctx, objectKey)
	if err != nil {
		return nil, fmt.Errorf("创建上传任务:%w", err)
	}
	// 4. 组装初始状态为 uploading 的视频记录，并持久化恢复所需的元数据。
	video := &domain.Video{
		Title:           title,
		Description:     description,
		UserID:          userID,
		ObjectKey:       objectKey,
		StorageUploadID: uploadID,
		FileSize:        fileSize,
		FileSHA256:      fileSHA256,
		UploadPartSize:  partSize,
		// 新建记录的乐观锁版本从 1 开始。
		Version: 1,
		Status:  domain.StatusUploading,
	}
	if err := s.repo.Create(ctx, video); err != nil {
		return nil, fmt.Errorf("创建视频:%w", err)
	}
	return video, nil
}

// Get 按视频 ID 查询 ready 视频，优先使用缓存并合并并发回源请求。
// 流程：读 ready 缓存 -> 处理命中或负缓存 -> singleflight 合并回源 -> 二次查缓存 -> 查库并回填 ready 缓存。
func (s *VideoService) Get(ctx context.Context, id int64) (*domain.Video, error) {
	// 1. 先读取缓存；只有 ready 视频可直接返回，负缓存表示视频不存在。
	cached, err := s.cache.Get(ctx, id)
	switch {
	case errors.Is(err, domain.ErrCacheMiss):
	case errors.Is(err, domain.ErrCachedNotFound):
		return nil, domain.ErrVideoNotFound
	case err == nil && cached != nil && cached.Status == domain.StatusReady:
		return cached, nil
	case err == nil:
		// 兼容 Redis 中尚未过期的旧缓存：转码中的状态不能作为详情缓存命中。
	default:
		slog.Warn("视频缓存读取失败", "video_id", id, "error", err)
	}
	// 2. 合并同一视频的并发缓存未命中；浏览量不在此处增加，避免并发请求被合并后少计数。
	v, err, _ := s.sf.Do(fmt.Sprintf("video:%d", id), func() (interface{}, error) {
		// 3. 等待期间可能已有请求回填 ready 视频，因此回源前再次检查缓存。
		cached, err := s.cache.Get(ctx, id)
		if err == nil && cached != nil && cached.Status == domain.StatusReady {
			return cached, nil
		}
		if errors.Is(err, domain.ErrCachedNotFound) {
			return nil, domain.ErrVideoNotFound
		}
		// 4. 缓存未命中或缓存状态尚未 ready 时查询数据库；不存在的视频写入负缓存。
		video, err := s.repo.FindByID(ctx, id)
		if err != nil {
			if errors.Is(err, domain.ErrVideoNotFound) {
				if putErr := s.cache.PutNotFound(ctx, id); putErr != nil {
					return nil, domain.ErrVideoNotFound
				}
			}
			return nil, fmt.Errorf("查找视频 %d: %w", id, err)
		}
		// 5. 公开详情只返回 ready 视频；其他状态由鉴权后的用户任务接口查询。
		if video.Status != domain.StatusReady {
			return nil, domain.ErrVideoNotFound
		}
		// ready 是转码流程的终态，缓存它无需依赖 Worker 额外清理状态缓存。
		if putErr := s.cache.Put(ctx, id, video); putErr != nil {
			slog.Warn("写入视频缓存失败", "video_id", id, "error", putErr)
		}
		return video, nil
	})
	if err != nil {
		return nil, fmt.Errorf("singleflight合并请求失败:%w", err)
	}
	// 6. 校验 singleflight 返回类型并返回视频详情。
	video, ok := v.(*domain.Video)
	if !ok {
		return nil, domain.ErrVideoNotFound
	}
	return video, nil
}

// VideoPage 表示视频游标分页的结果。
type VideoPage struct {
	Items      []domain.Video
	NextCursor int64
	HasMore    bool
}

// List 按游标查询一页视频，并返回下一页游标和是否还有后续数据。
// 流程：校验游标和页大小 -> 查询 limit+1 条记录 -> 裁剪并组装分页结果。
func (s *VideoService) List(ctx context.Context, cursor int64, limit int) (*VideoPage, error) {
	// 1. 校验客户端游标，并将页大小限制在默认值和最大值之间。
	if cursor < 0 {
		return nil, domain.ErrVideoCursorInvalid
	}
	if limit <= 0 {
		limit = defaultPageSize
	} else if limit > maxPageSize {
		limit = maxPageSize
	}
	// 2. 查询 limit+1 条视频，额外一条用于判断是否还有下一页。
	videos, err := s.repo.List(ctx, cursor, limit)
	if err != nil {
		return nil, fmt.Errorf("查找视频分页数据失败:%w", err)
	}
	// 3. 裁掉判断用的多余记录，并根据本页最后一条视频生成游标。
	var page VideoPage
	if len(videos) > limit {
		videos = videos[:len(videos)-1]
		page.Items = videos
		page.HasMore = true
		page.NextCursor = videos[len(videos)-1].ID
	} else {
		page.Items = videos
		page.HasMore = false
		if len(videos) != 0 {
			page.NextCursor = videos[len(videos)-1].ID
		}
	}
	return &page, nil
}

// ListReadyByUser 查询指定用户发布完成的全部视频。
// 流程：按用户 ID 查询 ready 视频 -> 返回查询结果。
func (s *VideoService) ListReadyByUser(ctx context.Context, userID int64) ([]domain.Video, error) {
	// 1. 由仓储同时限定用户 ID 和 ready 状态。
	videos, err := s.repo.ListReadyByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("获取用户%d的ready视频列表: %w", userID, err)
	}
	return videos, nil
}

// ListUserTasks 查询当前用户尚未 ready 的上传与转码任务，供前端恢复上传和展示处理进度。
// 流程：按当前用户查询未 ready 任务 -> 返回任务状态和已保存的恢复元数据。
func (s *VideoService) ListUserTasks(ctx context.Context, userID int64) ([]domain.Video, error) {
	// 1. 仓储只返回当前用户的非 ready 视频；此查询直接访问数据库，不使用公开详情缓存。
	videos, err := s.repo.ListUserTasks(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("获取用户%d的未完成视频任务: %w", userID, err)
	}
	return videos, nil
}

// Update 更新视频标题或描述，并在保存成功后清除详情缓存。
// 流程：查询视频 -> 校验所有权和状态 -> 应用非 nil 字段 -> 保存 -> 清除缓存。
func (s *VideoService) Update(ctx context.Context, userID, videoID int64, title, description *string) (*domain.Video, error) {
	// 1. 查询视频并确认调用用户拥有该视频。
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("更新前查找视频:%w", err)
	}
	if userID != video.UserID {
		return nil, domain.ErrNotVideoOwner
	}
	// 2. 仅允许 uploaded、processing 或 ready 状态的视频修改元数据。
	if !domain.CanUpdateMetadata(video.Status) {
		return nil, domain.ErrInvalidUploadStatus
	}
	// 3. 只更新调用方实际提供的字段，nil 表示保持原值。
	if title != nil {
		video.Title = *title
	}
	if description != nil {
		video.Description = *description
	}
	// 4. 保存修改并失效缓存；缓存失效失败只记录日志，不回滚已保存的数据。
	if err := s.repo.Save(ctx, video); err != nil {
		return nil, fmt.Errorf("更新视频:%w", err)
	}
	if err := s.cache.Invalidate(ctx, video.ID); err != nil {
		slog.Warn("删除视频缓存失败", "video_id", video.ID, "error", err)
	}
	return video, nil
}

// Delete 删除允许删除的视频，并清除对应详情缓存。
// 流程：查询视频 -> 校验所有权和可删除状态 -> 删除记录 -> 清除缓存。
func (s *VideoService) Delete(ctx context.Context, userID, videoID int64) error {
	// 1. 查询视频并确认调用用户拥有该视频。
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return fmt.Errorf("删除前查找视频:%w", err)
	}
	if userID != video.UserID {
		return domain.ErrNotVideoOwner
	}
	// 2. 根据领域状态规则拒绝删除不可删除的视频。
	if !domain.CanDelete(video.Status) {
		return domain.ErrInvalidUploadStatus
	}
	// 3. 删除视频记录并清除缓存；缓存清理失败不影响删除结果。
	if err := s.repo.Delete(ctx, videoID); err != nil {
		return fmt.Errorf("删除视频失败:%w", err)
	}
	if err := s.cache.Invalidate(ctx, video.ID); err != nil {
		slog.Warn("删除视频缓存失败", "video_id", video.ID, "error", err)
	}
	return nil
}

// PlaybackURL 表示临时播放或封面地址及其过期时间。
type PlaybackURL struct {
	URL       string
	ExpiresAt time.Time
}

// UploadPartURL 表示单个分片的临时上传地址及其过期时间。
type UploadPartURL struct {
	PartNumber int
	URL        string
	ExpiresAt  time.Time
}

// normalizePartNumbers 校验分片号、去重并按升序返回。
func normalizePartNumbers(partNumbers []int) ([]int, error) {
	// 1. 拒绝空列表和超过对象存储允许范围的分片列表。
	if len(partNumbers) == 0 {
		return nil, fmt.Errorf("必须传入分片号: %w", domain.ErrInvalidUploadParts)
	}
	if len(partNumbers) > maxPartNumber {
		return nil, fmt.Errorf("分片号数量超限: %w", domain.ErrInvalidUploadParts)
	}
	// 2. 校验分片号范围并去除重复值。
	seen := make(map[int]bool)
	out := make([]int, 0, len(partNumbers))
	for _, v := range partNumbers {
		if v < 1 || v > maxPartNumber {
			return nil, fmt.Errorf("分片号 %d 无效:%w", v, domain.ErrInvalidUploadParts)
		}
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	// 3. 排序后返回规范化结果。
	sort.Ints(out)
	return out, nil
}

// uploadTask 确认视频仍处于上传中且绑定了有效的对象存储上传会话。
func uploadTask(video *domain.Video) (string, error) {
	// 上传状态、对象 key 或会话 ID 任一不满足时，都不能继续操作分片会话。
	if video.Status != domain.StatusUploading || video.ObjectKey == "" || video.StorageUploadID == "" {
		return "", domain.ErrInvalidUploadStatus
	}
	return video.StorageUploadID, nil
}

// isUploadCompleted 判断上传对象是否已完成生命周期中的 Complete 阶段。
// failed 表示后续转码失败，但上传本身已经完成，重复 Complete 仍应返回当前视频。
func isUploadCompleted(status string) bool {
	switch status {
	case domain.StatusUploaded, domain.StatusProcessing, domain.StatusReady, domain.StatusFailed:
		return true
	default:
		return false
	}
}

// saveUploadedAndEnqueue 将视频标记为 uploaded，并在同一事务中写入转码 outbox 事件。
// 流程：生成事件 ID -> 组装 uploaded 状态和转码任务 -> 原子保存视频与 outbox -> 冲突时读取最新状态。
func (s *VideoService) saveUploadedAndEnqueue(ctx context.Context, video *domain.Video) (*domain.Video, error) {
	// 1. 为本次转码投递生成唯一事件 ID。
	eventID, err := domain.NewEventID()
	if err != nil {
		return nil, fmt.Errorf("为视频 %d 生成转码事件ID: %w", video.ID, err)
	}
	// 2. 清除已完成的上传会话 ID，并组装对应的转码任务。
	video.Status = domain.StatusUploaded
	video.StorageUploadID = ""
	job := domain.TranscodeJob{
		EventID:   eventID,
		VideoID:   video.ID,
		SourceKey: video.ObjectKey,
	}
	// 3. 在一个事务中保存状态和 outbox；并发请求冲突时读取已提交结果以维持幂等。
	if err := s.repo.SaveAndEnqueueTranscode(ctx, video, job); err != nil {
		if errors.Is(err, domain.ErrVersionConflict) {
			latest, findErr := s.repo.FindByID(ctx, video.ID)
			if findErr == nil && isUploadCompleted(latest.Status) {
				return latest, nil
			}
		}
		return nil, fmt.Errorf("保存已上传视频并写入转码outbox: %w", err)
	}
	return video, nil
}

// CreateUploadPartURLs 为视频所有者批量签发分片上传临时 URL。
// 流程：查询视频 -> 校验所有权和上传状态 -> 规范分片号 -> 逐片签发 URL。
func (s *VideoService) CreateUploadPartURLs(ctx context.Context, userID, videoID int64, partNumbers []int) ([]UploadPartURL, error) {
	// 1. 查询视频并确认调用用户拥有该视频。
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("查找视频:%w", err)
	}
	if video.UserID != userID {
		return nil, domain.ErrNotVideoOwner
	}
	// 2. 确认视频处于上传中且包含有效上传会话。
	uploadID, err := uploadTask(video)
	if uploadID == "" || err != nil {
		return nil, fmt.Errorf("查询上传任务:%w", err)
	}
	// 3. 校验并整理客户端提供的分片号，保证无重复且顺序稳定。
	partNumbers, err = normalizePartNumbers(partNumbers)
	if err != nil {
		return nil, fmt.Errorf("排序分片号:%w", err)
	}
	if len(partNumbers) > maxPartURLsPerCall {
		return nil, fmt.Errorf("单次最多签发%d个分片URL: %w", maxPartURLsPerCall, domain.ErrInvalidUploadParts)
	}
	if video.FileSize > 0 && video.UploadPartSize > 0 {
		expectedParts := int((video.FileSize + video.UploadPartSize - 1) / video.UploadPartSize)
		for _, number := range partNumbers {
			if number > expectedParts {
				return nil, fmt.Errorf("分片序号%d超出文件分片总数%d: %w", number, expectedParts, domain.ErrInvalidUploadParts)
			}
		}
	}
	// 4. 逐片签发 URL；同一批响应使用统一的过期时间点。
	expiresAt := time.Now().UTC().Add(s.presignTTL)
	out := make([]UploadPartURL, 0, len(partNumbers))
	for _, v := range partNumbers {
		url, err := s.storage.PresignUploadPart(ctx, uploadID, video.ObjectKey, v, s.presignTTL)
		if err != nil {
			return nil, fmt.Errorf("签发临时上传URL分片序号 %d: %w", v, err)
		}
		out = append(out, UploadPartURL{
			PartNumber: v,
			URL:        url,
			ExpiresAt:  expiresAt,
		})
	}
	return out, nil
}

// ListUploadedParts 查询视频上传会话中已确认的分片。
// 流程：查询视频 -> 校验所有权和上传状态 -> 查询对象存储分片。
func (s *VideoService) ListUploadedParts(ctx context.Context, userID, videoID int64) ([]domain.CompletedPart, error) {
	// 1. 查询视频并确认调用用户拥有该视频。
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("查找视频:%w", err)
	}
	if video.UserID != userID {
		return nil, domain.ErrNotVideoOwner
	}
	// 2. 确认视频仍绑定有效的上传会话。
	uploadID, err := uploadTask(video)
	if uploadID == "" || err != nil {
		return nil, fmt.Errorf("查询上传任务:%w", err)
	}
	// 3. 从对象存储读取当前会话已确认的分片。
	uploadedParts, err := s.storage.ListParts(ctx, uploadID, video.ObjectKey)
	if err != nil {
		return nil, fmt.Errorf("查询已上传分片: %w", err)
	}
	return uploadedParts, nil
}

// CompleteUpload 完成分片上传，并把视频状态与转码事件一并提交。
// 流程：查询并校验视频 -> 对象存储确保最终对象存在 -> 原子保存 uploaded 状态和 outbox。
func (s *VideoService) CompleteUpload(ctx context.Context, userID, videoID int64, partNumbers []int) (*domain.Video, error) {
	// 1. 查询视频并确认调用用户拥有该视频。
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("查找视频:%w", err)
	}
	if video.UserID != userID {
		return nil, domain.ErrNotVideoOwner
	}
	// 2. 已完成过上传阶段的重试直接返回当前状态，不重复组装对象或创建 outbox 事件。
	if isUploadCompleted(video.Status) {
		return video, nil
	}
	// 3. 确认视频仍绑定上传会话，并规范客户端声明的分片号。
	uploadID, err := uploadTask(video)
	if uploadID == "" || err != nil {
		return nil, fmt.Errorf("查询上传任务:%w", err)
	}
	partNumbers, err = normalizePartNumbers(partNumbers)
	if err != nil {
		return nil, fmt.Errorf("排序分片号:%w", err)
	}
	// 新建任务保存了文件大小和分片方案时，完成请求必须覆盖全部分片且不能有缺号。
	// 旧任务的元数据为零，保留原有完成行为，避免迁移后已在途的上传无法收尾。
	if video.FileSize > 0 && video.UploadPartSize > 0 {
		expectedParts := int((video.FileSize + video.UploadPartSize - 1) / video.UploadPartSize)
		if len(partNumbers) != expectedParts {
			return nil, fmt.Errorf("需要%d个分片，实际收到%d个: %w", expectedParts, len(partNumbers), domain.ErrInvalidUploadParts)
		}
		for i, number := range partNumbers {
			if number != i+1 {
				return nil, fmt.Errorf("分片序号缺失: %w", domain.ErrInvalidUploadParts)
			}
		}
	}
	// 4. 对象存储负责处理分片 ETag、Complete 响应不确定和最终对象核实；成功返回即代表最终对象存在。
	if err := s.storage.CompleteMultipartUpload(ctx, uploadID, video.ObjectKey, partNumbers); err != nil {
		return nil, fmt.Errorf("完成对象存储分片上传: %w", err)
	}
	// 5. 远端对象已确认后，在同一数据库事务中保存 uploaded 状态和待投递的转码事件。
	return s.saveUploadedAndEnqueue(ctx, video)
}

// GetPlayURL 为 ready 视频签发转码产物的临时播放 URL，并按播放会话记录浏览量。
// 流程：查询视频 -> 校验 ready 状态和转码产物 -> 签发 URL -> 按会话幂等计数。
func (s *VideoService) GetPlayURL(ctx context.Context, videoID int64, playbackSessionID string) (*PlaybackURL, error) {
	// 1. 查询视频；只有 ready 且存在转码产物时才允许签发播放地址。
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return nil, domain.ErrVideoNotFound
	}
	if video.Status != domain.StatusReady || video.RenditionObjectKey == "" {
		return nil, domain.ErrVideoNotPlayable
	}
	// 2. 为转码产物签发临时 URL。
	url, err := s.storage.PresignGet(ctx, video.RenditionObjectKey, s.presignTTL)
	if err != nil {
		return nil, fmt.Errorf("签发临时播放URL: %w", err)
	}
	// 3. 仅在 URL 签发成功后增加浏览量；同一播放会话重试或续签时只计一次。
	// 未携带会话 ID 的旧客户端沿用原计数方式，避免升级后播放接口中断。
	var countErr error
	if playbackSessionID == "" {
		countErr = s.views.IncrView(ctx, video.ID)
	} else {
		countErr = s.views.IncrViewOnce(ctx, video.ID, playbackSessionID)
	}
	if countErr != nil {
		slog.Warn("增加浏览量失败", "video_id", video.ID, "error", countErr)
	}
	return &PlaybackURL{
		URL:       url,
		ExpiresAt: time.Now().UTC().Add(s.presignTTL),
	}, nil
}

// GetCoverURL 为 ready 视频签发转码封面的临时 URL。
// 流程：查询视频 -> 校验 ready 状态和封面产物 -> 签发 URL。
func (s *VideoService) GetCoverURL(ctx context.Context, videoID int64) (*PlaybackURL, error) {
	// 1. 查询视频；只有 ready 且存在封面产物时才允许签发封面地址。
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return nil, domain.ErrVideoNotFound
	}
	if video.Status != domain.StatusReady || video.CoverObjectKey == "" {
		return nil, domain.ErrCoverNotFound
	}
	// 2. 为转码封面产物签发临时 URL。
	url, err := s.storage.PresignGet(ctx, video.CoverObjectKey, s.presignTTL)
	if err != nil {
		return nil, fmt.Errorf("presign video cover: %w", err)
	}
	return &PlaybackURL{
		URL:       url,
		ExpiresAt: time.Now().UTC().Add(s.presignTTL),
	}, nil
}
