package application

import (
	"MiniTube/internal/video/domain"
	"context"
	"errors"
	"fmt"
	"golang.org/x/sync/singleflight"
	"log/slog"
	"sort"
	"time"
)

type VideoService struct {
	repo domain.VideoRepository
	// M04新增对象存储和临时URL有效时间
	storage    domain.ObjectStorage
	presignTTL time.Duration
	// M06新增三个成员：singleflight合并api请求/cache视频缓存/视频浏览量统计
	sf    singleflight.Group
	cache domain.VideoDetailCache
	views domain.ViewCounter
}

func NewVideoService(repo domain.VideoRepository, storage domain.ObjectStorage, presignTTL time.Duration, cache domain.VideoDetailCache, views domain.ViewCounter) *VideoService {
	// 做一下临时有效时间的校验
	if presignTTL <= 0 {
		presignTTL = time.Minute * 15
	}
	return &VideoService{
		repo: repo,
		// 注入对象存储和临时有效时间
		storage:    storage,
		presignTTL: presignTTL,
		// 注入视频缓存和视频浏览量
		// singleflight不用注入，零值就可以用了
		cache: cache,
		views: views,
	}
}

// 上面都是User做过的事情了，Video这里多一个业务约束：页大小
// 如果前端要求的页大小超出限制，就返回最大上限
var (
	defaultPageSize = 20
	maxPageSize     = 50
	// M04再多两个业务约束
	// S3支持的最大分片号为1...10000，客户端给的必须在这个范围内
	maxPartNumber = 10000
	// 每次请求签发URL允许的数量限制
	maxPartURLsPerCall = 100
)

// 下面是业务逻辑

// 创建一条视频并新建一个上传任务，客户端后续通过临时URL直连对象存储分片上传视频
// 参数不应该传*model.Video，要创建一个视频，怎么会有*model.Video，应该传入所有需要的信息，然后构造*model.Video入库并返回给上层
func (s *VideoService) CreateUpload(ctx context.Context, userID int64, title, description string) (*domain.Video, error) {
	// 先来一个随机key
	objectKey, err := domain.NewSourceObjectKey()
	if err != nil {
		return nil, fmt.Errorf("生成对象存储Key:%w", err)
	}
	// 再跟对象存储要一个上传会话，拿到上传任务id
	uploadID, err := s.storage.CreateMultipartUpload(ctx, objectKey)
	if err != nil {
		return nil, fmt.Errorf("创建上传任务:%w", err)
	}
	video := &domain.Video{
		Title:           title,
		Description:     description,
		UserID:          userID,
		ObjectKey:       objectKey,
		StorageUploadID: uploadID,
		// 乐观锁计数从1开始
		Version: 1,
		// 初始状态为uploading
		Status: domain.StatusUploading,
	}
	if err := s.repo.Create(ctx, video); err != nil {
		return nil, fmt.Errorf("创建视频:%w", err)
	}
	return video, nil
}

// 按id拿一个视频，先访问redis，命中不了再访问数据库然后回写redis（cache-aside）
// 完整流程：缓存查询 →（miss 时合并回源）→ MySQL（同一进程内并发miss同一个id时singleflight合并，只请求一次数据库） → 回填缓存 → 热门计数
func (s *VideoService) Get(ctx context.Context, id int64) (*domain.Video, error) {
	// 读缓存，根据err的状态决定怎么走
	cached, err := s.cache.Get(ctx, id)
	switch {
	case errors.Is(err, domain.ErrCacheMiss):
		// 未命中缓存，什么都不做，后续的处理会自然访问数据库写入redis
	case errors.Is(err, domain.ErrCachedNotFound):
		// 命中负缓存，即短时间内这个id被确认过不存在，直接返回视频不存在的领域错误
		// 作用是防缓存穿透，恶意扫描不存在的id不会穿透到数据库
		return nil, domain.ErrVideoNotFound
	case err == nil:
		// 正常命中缓存，返回缓存但不增加浏览量，只有签发播放URL时增加浏览量
		return cached, nil
	default:
		slog.Warn("视频缓存读取失败", "video_id", id, "error", err)
	}
	// 能到这里说明缓存没命中（又分视频存在和视频不存在的情况）
	// singleflight请求合并，同一进程内并发miss同一个id时，只有第一个线程真正查DB，其余共享它的结果
	// 同一个进程内，相同key的并发请求会被sf合并成一次函数调用
	// 重点是key和函数调用，都要我们提供
	// key按视频id走，可以自然把同一个视频的请求合并
	// 函数调用负责：再查一次缓存->访问数据库拿视频->写视频缓存/负缓存->返回视频
	// 浏览量+1放在外面，不然相当于同一个视频访问了N次，但是只加了1次浏览量
	v, err, _ := s.sf.Do(fmt.Sprintf("video:%d", id), func() (interface{}, error) {
		// 再查一次缓存，合并等待期间缓存可能已被并发请求回填，如果已经有了就不用查DB了
		cached, err := s.cache.Get(ctx, id)
		if err == nil {
			return cached, nil
		}
		if errors.Is(err, domain.ErrCachedNotFound) {
			return nil, domain.ErrVideoNotFound
		}
		// 未命中就查数据库
		video, err := s.repo.FindByID(ctx, id)
		if err != nil {
			// 进一步判断是不是视频不存在，若视频不存在则写一份负缓存标记它
			if errors.Is(err, domain.ErrVideoNotFound) {
				if putErr := s.cache.PutNotFound(ctx, id); putErr != nil {
					return nil, domain.ErrVideoNotFound
				}
			}
			return nil, fmt.Errorf("查找视频 %d: %w", id, err)
		}
		// 拿到视频后判断一下是不是发布状态，只有发布状态可以被Get到和被写入redis
		if !domain.IsPublished(video.Status) {
			return nil, domain.ErrVideoNotFound
		}
		// 回写redis
		if putErr := s.cache.Put(ctx, id, video); putErr != nil {
			slog.Warn("写入视频缓存失败", "video_id", id, "error", putErr)
		}
		return video, nil
	})
	if err != nil {
		return nil, fmt.Errorf("singleflight合并请求失败:%w", err)
	}
	// singleflight回来的值是any类型，要做一个断言转成视频类型
	video, ok := v.(*domain.Video)
	if !ok {
		// 成功路径一定是视频，不ok不可能出现，按404兜底
		return nil, domain.ErrVideoNotFound
	}
	return video, nil
}

// 浏览量的写入点，每次申请临时播放URL完成就浏览 +1，一个小工具函数，在Get中被使用
func (s *VideoService) countView(ctx context.Context, id int64) {
	if err := s.views.IncrView(ctx, id); err != nil {
		slog.Warn("增加浏览量失败", "video_id", id, "error", err)
	}
}

// 获取一页的视频数据（这里是上面定义的页大小限制发挥作用的地方）
// 但是先定义一个分页的业务形状
// 为什么不在dto里？因为dto只能handler用，service不应该涉及任何跟http相关的东西，所以只能放这里
type VideoPage struct {
	Items      []domain.Video
	NextCursor int64
	HasMore    bool
}

// M04下，查询一页视频时只有状态为uploaded的视频才会被查到，直接由infrastructure实现中加一个where来保证
// 而Get/Update/Delete一个视频时由application判断视频是不是处在domain.StatusUploaded状态
// 为什么？因为Infrastructure中的List只服务于拿一页状态为uploaded的视频的业务操作
// 而Get/Update/Delete所使用的比如FindByID方法必须要能拿到任何状态的视频，它不只是服务于这种只要求视频可用的业务操作
func (s *VideoService) List(ctx context.Context, cursor int64, limit int) (*VideoPage, error) {
	// 额外判断一下游标合不合法, 不合法就翻译上抛
	// 其实翻译错误这个应该放在repo中，但这个是前端传入造成的错误，并非数据库类型的错误，所以还是放在这里吧
	if cursor < 0 {
		return nil, domain.ErrVideoCursorInvalid
	}
	// 如果前端没传limit或者传了一个非法limit，就换成default或者max
	if limit <= 0 {
		limit = defaultPageSize
	} else if limit > maxPageSize {
		limit = maxPageSize
	}
	videos, err := s.repo.List(ctx, cursor, limit)
	if err != nil {
		return nil, fmt.Errorf("查找视频分页数据失败:%w", err)
	}
	var page VideoPage
	if len(videos) > limit {
		// 如果返回的数据长度>limit(其实就是limit+1)，则裁掉最后一个数据，这个也是hasmore赋值的依据
		videos = videos[:len(videos)-1]
		page.Items = videos
		page.HasMore = true
		page.NextCursor = videos[len(videos)-1].ID
	} else {
		// 说明不够一页的数据(或者为空), 那就不裁掉，且游标取最后(或0)，hasmore设置为false
		// 特别要注意空切片的情况，很常见！！
		page.Items = videos
		page.HasMore = false
		if len(videos) != 0 {
			page.NextCursor = videos[len(videos)-1].ID
		}
		// 不用写else分支，因为NextCursor int64的零值就是我们要的“0”
	}
	return &page, nil
}

// ListReadyByUser 获取指定用户的全部 ready 视频，状态和用户范围由 repository 查询保证。
func (s *VideoService) ListReadyByUser(ctx context.Context, userID int64) ([]domain.Video, error) {
	videos, err := s.repo.ListReadyByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("获取用户%d的ready视频列表: %w", userID, err)
	}
	return videos, nil
}

// 更新视频
// 流程：查出来 + 验owner权限 + 改 + 落库
// 注意，需要修改的字段以指针类型传入(判断是不是nil来区分是没传还是传了个零值)，额外传入视频id和用户id用来定位视频和验证权限
func (s *VideoService) Update(ctx context.Context, userID, videoID int64, title, description *string) (*domain.Video, error) {
	// 先查出来
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("更新前查找视频:%w", err)
	}
	// 验证是不是视频持有者, 不匹配就翻译上抛
	if userID != video.UserID {
		return nil, domain.ErrNotVideoOwner
	}
	// 不是uploaded状态的视频不能改
	// M05更换为已发布（uploaded/processing/ready）的视频都能改元数据
	if !domain.IsPublished(video.Status) {
		return nil, domain.ErrInvalidUploadStatus
	}
	// 改动所有非nil的字段
	if title != nil {
		video.Title = *title
	}
	if description != nil {
		video.Description = *description
	}
	// 入库，内部有乐观锁保证一致性
	if err := s.repo.Save(ctx, video); err != nil {
		// 错误上抛，handler中负责翻译成409
		return nil, fmt.Errorf("更新视频:%w", err)
	}
	// 更新和删除都要删除redis中视频对应的缓存，下次再访问视频自然更新
	if err := s.cache.Invalidate(ctx, video.ID); err != nil {
		slog.Warn("删除视频缓存失败", "video_id", video.ID, "error", err)
	}
	return video, nil
}

// 删除视频
// 跟更新几乎一样，也要验证权限
func (s *VideoService) Delete(ctx context.Context, userID, videoID int64) error {
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return fmt.Errorf("删除前查找视频:%w", err)
	}
	if userID != video.UserID {
		return domain.ErrNotVideoOwner
	}
	// M05换成专门的函数判断能不能删
	if !domain.CanDelete(video.Status) {
		return domain.ErrInvalidUploadStatus
	}
	if err := s.repo.Delete(ctx, videoID); err != nil {
		return fmt.Errorf("删除视频失败:%w", err)
	}
	// 更新和删除都要删除redis中视频对应的缓存，下次再访问视频自然更新
	if err := s.cache.Invalidate(ctx, video.ID); err != nil {
		slog.Warn("删除视频缓存失败", "video_id", video.ID, "error", err)
	}
	return nil
}

// M04新增部分业务逻辑
// 两个新的业务结构体
// 最小播放协议，包含临时URL + 过期时间
type PlaybackURL struct {
	URL       string
	ExpiresAt time.Time
}

// 一个分片的直传临时协议
type UploadPartURL struct {
	PartNumber int
	URL        string
	ExpiresAt  time.Time
}

// 两个工具函数，只需要在application内部被使用
// 把客户端传来的分片号列表整理成升序列表
func normalizePartNumbers(partNumbers []int) ([]int, error) {
	// 需要拒绝不合理的分片号
	// 1.分片号数值超限
	// 2.空的列表
	// 3.单次请求分片号超限（业务设置为100，在最顶上）
	if len(partNumbers) == 0 {
		return nil, fmt.Errorf("必须传入分片号: %w", domain.ErrInvalidUploadParts)
	}
	if len(partNumbers) > 100 {
		return nil, fmt.Errorf("分片号数量超限: %w", domain.ErrInvalidUploadParts)
	}
	// 允许客户端传来重复的分片号，这里负责用map去重
	// 对于分片号数值的过滤放在这里，一边遍历一边看是不是不合法的数值
	// 如果合法就标记出现过，并且塞进out中
	seen := make(map[int]bool)
	out := make([]int, 0, len(partNumbers))
	for _, v := range partNumbers {
		if v < 1 || v > 10000 {
			return nil, fmt.Errorf("分片号 %d 无效:%w", v, domain.ErrInvalidUploadParts)
		}
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	// 升序排序out并返回
	sort.Ints(out)
	return out, nil
}

// 检查视频是否存在一个上传任务，若存在则返回上传任务id
// 签分片 URL、查断点、complete、abort 都必须先经过这里，避免每个方法重复写状态检查
func uploadTask(video *domain.Video) (string, error) {
	// uploaded和aborted两种状态代表不能再操作上传任务
	// 缺失object key和upload id说明DB服务异常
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

// sourceObjectExists 用对象存储中的最终对象判断 Complete 是否已在远端成功。
// 只有明确的对象不存在才返回 false；网络、权限等错误必须上抛，不能误判成未完成。
func (s *VideoService) sourceObjectExists(ctx context.Context, objectKey string) (bool, error) {
	_, err := s.storage.Stat(ctx, objectKey)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, domain.ErrObjectNotFound) {
		return false, nil
	}
	return false, err
}

// saveUploadedAndEnqueue 把视频改为 uploaded，并与转码事件放进同一个数据库事务。
// Complete 成功后若这里失败，最终对象仍在；客户端再次请求时会重新走到这个方法补记状态。
func (s *VideoService) saveUploadedAndEnqueue(ctx context.Context, video *domain.Video) (*domain.Video, error) {
	eventID, err := domain.NewEventID()
	if err != nil {
		return nil, fmt.Errorf("为视频 %d 生成转码事件ID: %w", video.ID, err)
	}
	video.Status = domain.StatusUploaded
	// 上传会话在 Complete 后已失效，不再把旧 uploadID 留作活动任务标识。
	video.StorageUploadID = ""
	job := domain.TranscodeJob{
		EventID:   eventID,
		VideoID:   video.ID,
		SourceKey: video.ObjectKey,
	}
	if err := s.repo.SaveAndEnqueueTranscode(ctx, video, job); err != nil {
		// 并发 Complete 可能已有另一个请求先提交；读回终态后按幂等成功返回。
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

// 为客户端批量签发临时上传URL
func (s *VideoService) CreateUploadPartURLs(ctx context.Context, userID, videoID int64, partNumbers []int) ([]UploadPartURL, error) {
	// 验证owner权限
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("查找视频:%w", err)
	}
	if video.UserID != userID {
		return nil, domain.ErrNotVideoOwner
	}
	// 验证视频绑定了一个上传任务
	uploadID, err := uploadTask(video)
	if uploadID == "" || err != nil {
		return nil, fmt.Errorf("查询上传任务:%w", err)
	}
	// 将客户端传来的分片号排序
	partNumbers, err = normalizePartNumbers(partNumbers)
	if err != nil {
		return nil, fmt.Errorf("排序分片号:%w", err)
	}
	// 准备缓冲区，依次调用签发方法往里append
	// 同一批URL共享过期时间，注意这个是过期的时间点，所以有一套固定的方法从当前时间往后推到过期时间点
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

// 返回对象存储已确认的分片，断点续传的核心所在
func (s *VideoService) ListUploadedParts(ctx context.Context, userID, videoID int64) ([]domain.CompletedPart, error) {
	// 验证owner权限
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("查找视频:%w", err)
	}
	if video.UserID != userID {
		return nil, domain.ErrNotVideoOwner
	}
	// 验证视频绑定了一个上传任务
	uploadID, err := uploadTask(video)
	if uploadID == "" || err != nil {
		return nil, fmt.Errorf("查询上传任务:%w", err)
	}
	// 查询已确认分片
	uploadedParts, err := s.storage.ListParts(ctx, uploadID, video.ObjectKey)
	if err != nil {
		return nil, fmt.Errorf("查询已上传分片: %w", err)
	}
	return uploadedParts, nil
}

// 组装最终文件
// 由于涉及到video对象中状态的修改，所以返回值多一个*domain.Video
// M05新增，组装文件后发布一个转码任务
func (s *VideoService) CompleteUpload(ctx context.Context, userID, videoID int64, partNumbers []int) (*domain.Video, error) {
	// 验证owner权限
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("查找视频:%w", err)
	}
	if video.UserID != userID {
		return nil, domain.ErrNotVideoOwner
	}
	// 客户端可能没收到上次成功响应；视频已进入上传完成后的任一状态时直接返回当前结果。
	if isUploadCompleted(video.Status) {
		return video, nil
	}
	// 验证视频绑定了一个上传任务
	uploadID, err := uploadTask(video)
	if uploadID == "" || err != nil {
		return nil, fmt.Errorf("查询上传任务:%w", err)
	}
	// Complete 的远端结果可能成功但本地没收到响应，或随后数据库提交失败；对象已存在就跳过失效的 uploadID，补记状态和 outbox。
	objectExists, err := s.sourceObjectExists(ctx, video.ObjectKey)
	if err != nil {
		return nil, fmt.Errorf("检查视频对象是否已完成: %w", err)
	}
	if objectExists {
		return s.saveUploadedAndEnqueue(ctx, video)
	}
	// 将客户端传来的分片号排序
	partNumbers, err = normalizePartNumbers(partNumbers)
	if err != nil {
		return nil, fmt.Errorf("排序分片号:%w", err)
	}
	// 接下来先把对象储存确认存在的分片拿出来，并且组装成一个map，key是分片号，value是分片
	// 方便O(1)判断客户端传来的确认分片号是不是真的完成了
	// 先查询已确认分片
	uploadedParts, err := s.storage.ListParts(ctx, uploadID, video.ObjectKey)
	if err != nil {
		return nil, fmt.Errorf("查询已上传分片: %w", err)
	}
	// 遍历并组装map
	byNumber := make(map[int]domain.CompletedPart, 0)
	for _, part := range uploadedParts {
		byNumber[part.PartNumber] = part
	}
	// 遍历整理过后客户端传来的确认分片号，只要有一个没在map中出现就错
	// 同时准备一个缓冲区放已确认的分片，这是最终交给对象存储组装成一个完整文件的列表
	// 由于已经用normalizePartNumbers处理过，遍历的过程中自然满足升序
	completed := make([]domain.CompletedPart, 0, len(partNumbers))
	for _, number := range partNumbers {
		part, ok := byNumber[number]
		if !ok {
			return nil, fmt.Errorf("分片 %d 缺失: %w", number, domain.ErrInvalidUploadParts)
		}
		completed = append(completed, part)
	}
	// Complete 请求可能在对象存储成功后因网络中断而返回错误；之后用 Stat 判断远端的最终事实。
	completeErr := s.storage.CompleteMultipartUpload(ctx, uploadID, video.ObjectKey, completed)
	_, statErr := s.storage.Stat(ctx, video.ObjectKey)
	if statErr != nil {
		if completeErr != nil {
			// 最终对象不存在时保留 Complete 的原始错误，例如分片校验失败或上传会话已失效。
			if errors.Is(statErr, domain.ErrObjectNotFound) {
				return nil, fmt.Errorf("组装最终文件失败: %w", completeErr)
			}
			return nil, fmt.Errorf("组装最终文件失败且无法确认对象状态: %w", errors.Join(completeErr, statErr))
		}
		if errors.Is(statErr, domain.ErrObjectNotFound) {
			return nil, domain.ErrUploadObjectMissing
		}
		return nil, fmt.Errorf("确认最终文件: %w", statErr)
	}
	if completeErr != nil {
		// 即使 Complete 返回错误，只要对象已存在，就按远端已成功处理并修复数据库状态。
		slog.Warn("Complete 返回错误但最终对象已存在，按已完成处理", "video_id", video.ID, "error", completeErr)
	}
	return s.saveUploadedAndEnqueue(ctx, video)
}

// 终止上传任务并清理分片
// 同样要修改状态，所以返回值多一个*domain.Video
func (s *VideoService) AbortUpload(ctx context.Context, userID, videoID int64) (*domain.Video, error) {
	// 验证owner权限
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return nil, fmt.Errorf("查找视频:%w", err)
	}
	if video.UserID != userID {
		return nil, domain.ErrNotVideoOwner
	}
	// 重复 Abort 时上传会话已经不存在；数据库已是 aborted 就直接返回相同结果。
	if video.Status == domain.StatusAborted {
		return video, nil
	}
	if video.Status != domain.StatusUploading {
		return nil, domain.ErrInvalidUploadStatus
	}
	// 验证视频绑定了一个上传任务
	uploadID, err := uploadTask(video)
	if uploadID == "" || err != nil {
		return nil, fmt.Errorf("查询上传任务:%w", err)
	}
	// 如果对象已存在，说明 Complete 先在对象存储成功；此时不能把视频错误地标记为 aborted。
	objectExists, err := s.sourceObjectExists(ctx, video.ObjectKey)
	if err != nil {
		return nil, fmt.Errorf("检查视频对象是否已完成: %w", err)
	}
	if objectExists {
		return s.saveUploadedAndEnqueue(ctx, video)
	}
	if err := s.storage.AbortMultipartUpload(ctx, uploadID, video.ObjectKey); err != nil {
		if !errors.Is(err, domain.ErrUploadNotFound) {
			return nil, fmt.Errorf("终止上传任务: %w", err)
		}
		// NoSuchUpload 既可能是上次 Abort 已成功，也可能是 Complete 已成功；再看最终对象区分两种结果。
		objectExists, checkErr := s.sourceObjectExists(ctx, video.ObjectKey)
		if checkErr != nil {
			return nil, fmt.Errorf("上传会话已不存在，确认最终对象状态失败: %w", checkErr)
		}
		if objectExists {
			return s.saveUploadedAndEnqueue(ctx, video)
		}
		// uploadID 已不存在且最终对象也不存在，按上一次 Abort 已成功处理，继续补写 aborted 状态。
	}
	video.Status = domain.StatusAborted
	// Abort 成功后对象存储已清理该会话，清空失效 ID 后再持久化状态。
	video.StorageUploadID = ""
	if err := s.repo.Save(ctx, video); err != nil {
		// 并发 Abort 可能已先写入 aborted；读回终态后按幂等成功返回。
		if errors.Is(err, domain.ErrVersionConflict) {
			latest, findErr := s.repo.FindByID(ctx, video.ID)
			if findErr == nil && latest.Status == domain.StatusAborted {
				return latest, nil
			}
		}
		return nil, fmt.Errorf("终止上传任务后入库: %w", err)
	}
	return video, nil
}

// 签发一个临时播放URL，注意返回值是指针
func (s *VideoService) GetPlayURL(ctx context.Context, videoID int64) (*PlaybackURL, error) {
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return nil, domain.ErrVideoNotFound
	}
	// 只有视频处于 ready 且存在转码产物 key 时，才签发播放地址。
	if video.Status != domain.StatusReady || video.RenditionObjectKey == "" {
		return nil, domain.ErrVideoNotPlayable
	}
	url, err := s.storage.PresignGet(ctx, video.RenditionObjectKey, s.presignTTL)
	if err != nil {
		return nil, fmt.Errorf("签发临时播放URL: %w", err)
	}
	// 浏览量+1
	s.countView(ctx, video.ID)
	return &PlaybackURL{
		URL:       url,
		ExpiresAt: time.Now().UTC().Add(s.presignTTL),
	}, nil
}

// 获取封面限时跳转URL
// 借用一下PlaybackURL，既表示视频也表示封面限时URL
func (s *VideoService) GetCoverURL(ctx context.Context, videoID int64) (*PlaybackURL, error) {
	video, err := s.repo.FindByID(ctx, videoID)
	if err != nil {
		return nil, domain.ErrVideoNotFound
	}
	// 只有 ready 视频且已记录封面产物 key 时，才签发临时封面地址。
	if video.Status != domain.StatusReady || video.CoverObjectKey == "" {
		return nil, domain.ErrCoverNotFound
	}
	// 用封面Key签发临时URL
	url, err := s.storage.PresignGet(ctx, video.CoverObjectKey, s.presignTTL)
	if err != nil {
		return nil, fmt.Errorf("presign video cover: %w", err)
	}
	return &PlaybackURL{
		URL:       url,
		ExpiresAt: time.Now().UTC().Add(s.presignTTL),
	}, nil
}
