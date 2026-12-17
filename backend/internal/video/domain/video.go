package domain

import (
	"context"
	"errors"
	"time"
)

// 对应视频表结构的结构体
type Video struct {
	// 但凡涉及到id的都用最大的int64
	ID int64 `gorm:"primaryKey;autoIncrement;index:idx_videos_status_id,priority:2;index:idx_videos_user_status_id,priority:3;index:idx_videos_status_published,priority:3"`
	// user_id 是作者 ID；当前由应用层校验用户存在，复合索引支持作者视频和任务列表查询。
	UserID      int64  `gorm:"not null;index:idx_videos_user_status_id,priority:1"`
	Title       string `gorm:"not null;size:128"`
	Description string `gorm:"not null;size:1024;default:''"`
	// 视频处理状态由服务端维护：新任务从 uploading 开始，对外公开时必须为 ready。
	Status string `gorm:"not null;size:16;index:idx_videos_status_id,priority:1;index:idx_videos_user_status_id,priority:2;index:idx_videos_status_published,priority:1"`
	// FeedDelivery 表示关注流投递方式：pull 为实时拉取（默认，存量视频和高粉作者），push 为已写入粉丝收件箱。
	FeedDelivery string `gorm:"column:feed_delivery;size:16;not null;default:'pull'"`
	// PublishedAt 是视频首次进入 ready 的时间，供热榜和推荐按发布时间筛选；
	// created_at 只是上传任务创建时间，不能代表真正对外可消费的时间。
	PublishedAt *time.Time `gorm:"column:published_at;index:idx_videos_status_published,priority:2"`
	// TranscodeClaimToken 标识当前领取转码任务的 worker；空值表示没有有效领取者。
	TranscodeClaimToken *string `gorm:"column:transcode_claim_token;type:char(32)"`
	// TranscodeLeaseUntil 是领取租约的到期时间；worker 崩溃后可在租约过期时重新领取。
	TranscodeLeaseUntil *time.Time `gorm:"column:transcode_lease_until"`
	// 乐观锁计数器，跟id类似，默认值1，但是不要自动递增！！应该是修改后手动递增
	Version int64 `gorm:"not null;default:1"`
	// 去除M02中定义的PlayURL和CoverURL（不允许用户上传一个外部视频的引用）
	// 改为让每个视频绑定一个对象存储的Key和上传任务的id
	ObjectKey       string `gorm:"column:object_key"`
	StorageUploadID string `gorm:"column:storage_upload_id"`
	// 上传元数据用于登录后恢复分片上传，并在前端重新选择文件时确认文件一致。
	FileSize       int64  `gorm:"column:file_size;not null;default:0"`
	FileSHA256     string `gorm:"column:file_sha256;size:64;not null;default:''"`
	UploadPartSize int64  `gorm:"column:upload_part_size;not null;default:0"`
	// M05新增两个字段：转码后视频的对象存储Key以及封面的对象存储Key
	RenditionObjectKey string    `gorm:"column:rendition_object_key"`
	CoverObjectKey     string    `gorm:"column:cover_object_key"`
	CreatedAt          time.Time `gorm:"index:idx_videos_created_at"`
	UpdatedAt          time.Time
}

// 视频的领域错误
var (
	ErrVideoNotFound      = errors.New("未找到视频")
	ErrNotVideoOwner      = errors.New("不是视频持有者")
	ErrVersionConflict    = errors.New("乐观锁视频版本号冲突")
	ErrVideoCursorInvalid = errors.New("分页游标数值不合法")
)

// ErrInvalidUploadMetadata 表示创建上传任务时传入的文件大小或 SHA-256 不合法。
var ErrInvalidUploadMetadata = errors.New("上传文件元数据无效")

// 显式指定表名的成员函数
// 为什么？因为gorm依赖这个函数来找到你要操作的表
// 如果没有它，那么gorm会默认执行结构体名转 snake_case + 复数化的操作去尝试找表
// 显式指定可以防止表名漂移
func (Video) TableName() string {
	return "videos"
}

type VideoRepository interface {
	Create(ctx context.Context, video *Video) error
	FindByID(ctx context.Context, id int64) (*Video, error)
	List(ctx context.Context, cursor int64, limit int) ([]Video, error)
	// ListReadyByUser 返回指定用户的全部 ready 视频，供个人视频列表使用。
	ListReadyByUser(ctx context.Context, userID int64) ([]Video, error)
	// ListUserTasks 返回指定用户尚未 ready 的上传与转码任务，供用户恢复上传或查看处理进度。
	ListUserTasks(ctx context.Context, userID int64) ([]Video, error)
	Save(ctx context.Context, video *Video) error
	// SaveAndEnqueueTranscode 原子地保存视频状态并写入转码outbox事件。
	SaveAndEnqueueTranscode(ctx context.Context, video *Video, job TranscodeJob) error
	// TryClaimTranscode 原子领取尚未处理或租约已过期的转码任务；未领取时返回状态及数据库计算的剩余租约时长。
	TryClaimTranscode(ctx context.Context, videoID int64, claimToken string, leaseDuration time.Duration) (*TranscodeClaimResult, error)
	// ReleaseTranscodeClaim 仅释放令牌匹配的领取；重复释放或旧 worker 释放新租约都不会影响当前领取者。
	ReleaseTranscodeClaim(ctx context.Context, videoID int64, claimToken string) error
}
