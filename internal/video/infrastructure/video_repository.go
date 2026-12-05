package infrastructure

import (
	"MiniTube/internal/video/domain"
	"context"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"time"
)

type VideoRepository struct {
	db *gorm.DB
}

func NewVideoRepository(db *gorm.DB) *VideoRepository {
	return &VideoRepository{db: db}
}

// 插入一个视频的方法
func (r *VideoRepository) Create(ctx context.Context, video *domain.Video) error {
	if err := r.db.WithContext(ctx).Create(video).Error; err != nil {
		return fmt.Errorf("插入视频:%w", err)
	}
	return nil
}

// 按id点查视频的方法
func (r *VideoRepository) FindByID(ctx context.Context, id int64) (*domain.Video, error) {
	var video domain.Video
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&video).Error; err != nil {
		// 翻译成领域错误上抛
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrVideoNotFound
		} else {
			return nil, fmt.Errorf("按id查找视频:%w", err)
		}
	}
	return &video, nil
}

// List 按游标读取公开可见的 ready 视频，确保转码中的视频不会进入公开列表。
func (r *VideoRepository) List(ctx context.Context, cursor int64, limit int) ([]domain.Video, error) {
	// 游标分页思路：
	// 依赖两个东西：cursor + limit
	// cusor是某一页数据的最后一条记录的id，若第一页则设置为0（id从1开始，0无是意义的值）
	// limit是一页数据的条数总量
	// 使用 “按id降序排序” + “id < cursor” 两个组合技可以滤掉所有之前被看过的视频，id >= cursor的记录说明被访问过了
	// 而新插入的视频id递增且唯一，所以新插入的记录不会影响到之前插入的记录，从而保证了“稳定性”
	// 使用 Limit(limit + 1) 来多查一条记录，如果能查到多一条，那么就说明这一页后面至少还有一条记录，这就是hasMore的依据
	// 只要不执行真正的查询，gorm.db上附加的各种条件都不会执行，且没有顺序之分
	var videos []domain.Video
	// 先塞上下文和按id降序，以及查询limit+1条记录
	q := r.db.WithContext(ctx).Order("id DESC").Where("status = ?", domain.StatusReady).Limit(limit + 1)
	// 如果不是第一页就筛掉之前看过的记录
	if cursor != 0 {
		q = q.Where("id < ?", cursor)
	}
	// 执行查询
	if err := q.Find(&videos).Error; err != nil {
		return nil, fmt.Errorf("视频分页:%w", err)
	}
	return videos, nil
}

// ListReadyByUser 只查询指定用户已完成转码的视频，并按视频 ID 倒序返回。
func (r *VideoRepository) ListReadyByUser(ctx context.Context, userID int64) ([]domain.Video, error) {
	// user_id 和 status 一起限定结果，避免返回其他用户的视频或尚未完成转码的视频。
	videos := make([]domain.Video, 0)
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND status = ?", userID, domain.StatusReady).
		Order("id DESC").
		Find(&videos).Error; err != nil {
		return nil, fmt.Errorf("查询用户%d的ready视频: %w", userID, err)
	}
	return videos, nil
}

// ListUserTasks 返回当前用户的上传和转码任务，不经过 Redis 详情缓存。
func (r *VideoRepository) ListUserTasks(ctx context.Context, userID int64) ([]domain.Video, error) {
	// 用户任务页需要查看处理中及失败状态；查询条件同时限定 owner，避免暴露他人的任务。
	videos := make([]domain.Video, 0)
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND status IN ?", userID, domain.UserTaskStatuses).
		Order("id DESC").
		Find(&videos).Error; err != nil {
		return nil, fmt.Errorf("查询用户%d的上传与转码任务: %w", userID, err)
	}
	return videos, nil
}

// TryClaimTranscode 用条件更新原子领取转码任务；竞争失败时由 MySQL 计算剩余租约时间，避免应用时区差异。
func (r *VideoRepository) TryClaimTranscode(ctx context.Context, videoID int64, claimToken string, leaseDuration time.Duration) (*domain.TranscodeClaimResult, error) {
	if claimToken == "" || leaseDuration <= 0 {
		return nil, fmt.Errorf("转码领取令牌或租约时长无效")
	}

	var video domain.Video
	claimResult := &domain.TranscodeClaimResult{}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 只有 uploaded 或租约为空/已过期的 processing 记录可被抢占；UPDATE 的条件判断和写入由 MySQL 原子完成。
		result := tx.Model(&domain.Video{}).
			Where("id = ? AND (status = ? OR (status = ? AND (transcode_lease_until IS NULL OR transcode_lease_until <= UTC_TIMESTAMP(3))))",
				videoID, domain.StatusUploaded, domain.StatusProcessing).
			Updates(map[string]any{
				"status":                domain.StatusProcessing,
				"transcode_claim_token": claimToken,
				"transcode_lease_until": gorm.Expr("TIMESTAMPADD(MICROSECOND, ?, UTC_TIMESTAMP(3))", leaseDuration.Microseconds()),
				"version":               gorm.Expr("version + 1"),
			})
		if result.Error != nil {
			return fmt.Errorf("原子领取视频%d的转码任务: %w", videoID, result.Error)
		}

		if result.RowsAffected == 0 {
			// 一并读取状态和数据库时钟算出的剩余租约，避免 DATETIME 被本地时区解析后误算消息延迟。
			var snapshot struct {
				domain.Video
				RetryAfterMicros int64 `gorm:"column:retry_after_micros"`
			}
			if err := tx.Model(&domain.Video{}).
				Select("videos.*, GREATEST(COALESCE(TIMESTAMPDIFF(MICROSECOND, UTC_TIMESTAMP(3), transcode_lease_until), 0), 0) AS retry_after_micros").
				Where("id = ?", videoID).First(&snapshot).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return domain.ErrVideoNotFound
				}
				return fmt.Errorf("读取视频%d的转码领取状态: %w", videoID, err)
			}
			claimResult.Video = &snapshot.Video
			claimResult.RetryAfter = time.Duration(snapshot.RetryAfterMicros) * time.Microsecond
			return nil
		}

		// 在同一事务内读回本次领取的记录和版本，后续完成状态仍走乐观锁保存。
		if err := tx.Where("id = ? AND transcode_claim_token = ?", videoID, claimToken).First(&video).Error; err != nil {
			return fmt.Errorf("读取已领取的视频%d: %w", videoID, err)
		}
		claimResult.Video = &video
		claimResult.Claimed = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimResult, nil
}

// ReleaseTranscodeClaim 只清理由当前领取令牌持有的租约，旧 worker 无法清除新 worker 的租约。
func (r *VideoRepository) ReleaseTranscodeClaim(ctx context.Context, videoID int64, claimToken string) error {
	result := r.db.WithContext(ctx).Model(&domain.Video{}).
		Where("id = ? AND transcode_claim_token = ?", videoID, claimToken).
		Updates(map[string]any{
			"transcode_claim_token": nil,
			"transcode_lease_until": nil,
			"version":               gorm.Expr("version + 1"),
		})
	if result.Error != nil {
		return fmt.Errorf("释放视频%d的转码领取租约: %w", videoID, result.Error)
	}
	// 令牌不匹配表示租约已释放、任务已完成或已被新 worker 接管，按幂等释放处理。
	return nil
}

// 补充一些gorm的基础知识
// 增查删都必然递一个 model struct 进去（增递要插入的行，查递接收结果的行/切片，删递一个表明身份的空实例），GORM 从它认表
// 唯独「用 map 更新」例外——map[string]any 里只有列名和值，没有任何 Go 类型信息，GORM 不知道该去哪张表
// 所以必须补 .Model(&model.Video{}) 来告诉gorm你到底要操作哪张表
// 如果只传空结构体，那么还需要用Where指定id来指定你要更新的记录，如果传有值的结构体，那么gorm会自动附加这个条件

// 问题来了,为什么用map更新而不是用结构体更新?
// 因为用结构体更新会默认跳过零值字段，比如一个string你想更新成""是做不到的，但是map就没有这个问题，指定什么更新什么

// 更新视频的方法
func (r *VideoRepository) Save(ctx context.Context, video *domain.Video) error {
	if err := updateVideo(ctx, r.db, video); err != nil {
		return err
	}
	// 下面有个updateVideo方法，是原本的乐观锁更新+内存副本版本号++中拆出去的乐观锁更新
	// 主要是为了outbox投递信息改视频状态时，如果事务回滚，不要影响到内存副本中版本号的正确性
	video.Version++
	return nil
}

// updateVideo执行带乐观锁的视频更新，但不修改内存副本中的版本号。
// 事务写入outbox时也复用它，只有整个事务提交成功后才递增内存版本。
func updateVideo(ctx context.Context, db *gorm.DB, video *domain.Video) error {
	// 乐观锁（读多写少的情况）
	// 乐观锁是一个“流程”，精髓在于检查version和更新数据都在一条sql语句中，数据库引擎确保了它的原子性
	// 我们从RowsAffcted中可以判断更新是否成功
	// 若是0行受到影响，说明version被其他线程改过了，那么就让客户端重新Get最新的version再重试
	// "."后面可以换行的，方便看
	res := db.WithContext(ctx).Model(domain.Video{}).
		Where("id = ? AND version = ?", video.ID, video.Version).
		// 定义一个map[string]any显式更新指定的字段
		Updates(map[string]any{
			"title":        video.Title,
			"description":  video.Description,
			"status":       video.Status,
			"published_at": video.PublishedAt,
			// 领取令牌和租约随状态一起保存；处理完成/失败时置空以允许后续清理。
			"transcode_claim_token": video.TranscodeClaimToken,
			"transcode_lease_until": video.TranscodeLeaseUntil,
			// M04漏的两个字段
			"object_key":        video.ObjectKey,
			"storage_upload_id": video.StorageUploadID,
			// 状态流转和元数据更新时一并保留上传恢复信息。
			"file_size":        video.FileSize,
			"file_sha256":      video.FileSHA256,
			"upload_part_size": video.UploadPartSize,
			// M05多的两个字段，转码产物位置和封面位置
			"rendition_object_key": video.RenditionObjectKey,
			"cover_object_key":     video.CoverObjectKey,
			// ！关键，更新过后之后乐观锁计数+1
			"version": video.Version + 1,
		})
	if res.Error != nil {
		return fmt.Errorf("更新视频:%w", res.Error)
	}
	// 如果没影响到任何一行，说明version不是之前的样子了，翻译成乐观锁冲突上抛
	if res.RowsAffected == 0 {
		return domain.ErrVersionConflict
	}
	return nil
}
