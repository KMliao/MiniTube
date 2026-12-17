package domain

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// 媒体处理状态：processing 表示 Worker 正在转码，ready 表示转码产物已就绪。
// failed 表示任务超过有限重试次数并已进入死信队列等待人工排查；Worker 会跳过 failed 视频，不会自动重新转码。
const (
	StatusProcessing = "processing"
	StatusReady      = "ready"
	StatusFailed     = "failed"
)

// EditableStatuses 列出允许用户修改标题和描述的视频状态。
var EditableStatuses = []string{StatusUploaded, StatusProcessing, StatusReady}

// CanUpdateMetadata 判断视频当前是否允许修改标题和描述。
func CanUpdateMetadata(status string) bool {
	for _, s := range EditableStatuses {
		if s == status {
			return true
		}
	}
	return false
}

// IsPublished 判断视频是否已完成转码并可对外公开；上传和处理中状态不算已发布。
func IsPublished(status string) bool {
	return status == StatusReady
}

// UserTaskStatuses 列出用户任务页展示的未 ready 状态，包含上传、转码中和失败任务。
var UserTaskStatuses = []string{StatusUploading, StatusUploaded, StatusProcessing, StatusFailed}

// 领域错误
var (
	// 视频还没有 Worker 生成的封面（转码未完成）。
	ErrCoverNotFound = errors.New("video cover not found")
)

// TranscodeClaimResult 描述一次原子领取尝试，以及发生竞争时的数据库计算等待时长。
type TranscodeClaimResult struct {
	Video      *Video
	Claimed    bool
	RetryAfter time.Duration
}

// TranscodeClaimBusyError 表示任务仍由其他 worker 处理，或领取租约刚到期需要短暂等待后重试。
// 消费者会把消息延迟到租约到期后重试，不计入转码失败次数。
type TranscodeClaimBusyError struct {
	RetryAfter time.Duration
}

func (e *TranscodeClaimBusyError) Error() string {
	return fmt.Sprintf("转码任务已被其他worker领取，约 %s 后可重新领取", e.RetryAfter)
}

// ReadyVideoFanout 在视频进入 ready 后执行关注流投递决策。
// 实现方在成功写入粉丝收件箱后会把视频标记为 push；失败时视频保持 pull，由关注流实时拉取兜底。
type ReadyVideoFanout interface {
	PublishReadyVideo(ctx context.Context, videoID, authorID int64) error
}

// 转码消息队列的消息体的样子
type TranscodeJob struct {
	// 转码任务的ID
	EventID   string
	VideoID   int64
	SourceKey string
}

// TranscodeOutboxEvent 表示 transcode_outbox 表中的一行，对应一条需要投递的转码事件。
// 状态由 PublishedAt、Attempts、AvailableAt 和 LastError 共同表达：
//   - 尚未投递：PublishedAt 为空且 Attempts 为 0；AvailableAt 是首次允许投递的时间。
//   - 已投递：PublishedAt 非空，表示 RabbitMQ 已确认接收，字段记录确认后的时间。
//   - 失败等待重试：PublishedAt 为空且 Attempts 大于 0；LastError 保存最近一次错误，
//     AvailableAt 是下次允许投递的时间。在该时间到达前，dispatcher 不会选中这条记录。
type TranscodeOutboxEvent struct {
	// ID 是数据库自增主键，用于稳定排序；业务侧应使用 EventID 标识事件。
	ID int64 `gorm:"column:id;primaryKey;autoIncrement;index:idx_transcode_outbox_pending,priority:3"`
	// EventID 是 outbox 事件的唯一标识，也会随转码任务发送给 Worker。
	EventID string `gorm:"column:event_id;type:char(32);not null;uniqueIndex:uk_transcode_outbox_event_id"`
	// VideoID 和 SourceKey 指明本事件要处理的视频及其源对象。
	VideoID   int64  `gorm:"column:video_id;not null"`
	SourceKey string `gorm:"column:source_key;size:255;not null"`
	// Attempts 记录已记入数据库的发布失败次数；新建事件时为 0。
	Attempts int `gorm:"column:attempts;type:int unsigned;not null;default:0"`
	// AvailableAt 是首次投递时间或失败后安排的下一次重试时间。
	AvailableAt time.Time `gorm:"column:available_at;not null;index:idx_transcode_outbox_pending,priority:2"`
	// PublishedAt 为空代表尚未成功投递；非空代表 RabbitMQ 已确认接收。
	PublishedAt *time.Time `gorm:"column:published_at;index:idx_transcode_outbox_pending,priority:1"`
	// LastError 保存最近一次发布失败原因；发布成功后清空。
	LastError string `gorm:"column:last_error;size:1024;not null"`
	// CreatedAt 记录这条 outbox 事件首次写入数据库的时间。
	CreatedAt time.Time `gorm:"column:created_at;not null"`
}

func (TranscodeOutboxEvent) TableName() string { return "transcode_outbox" }

// 生成供事件 ID 和 worker 领取令牌复用的 128 位随机标识。
func newRandomID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// NewEventID 生成唯一转码事件 ID。
func NewEventID() (string, error) {
	id, err := newRandomID()
	if err != nil {
		return "", fmt.Errorf("生成EventID错误:%w", err)
	}
	return id, nil
}

// NewTranscodeClaimToken 为每次领取生成独立令牌，避免旧 worker 误释放后续租约。
func NewTranscodeClaimToken() (string, error) {
	token, err := newRandomID()
	if err != nil {
		return "", fmt.Errorf("生成转码领取令牌错误:%w", err)
	}
	return token, nil
}

// 转码任务生产者接口
type TranscodeJobPublisher interface {
	PublishTranscodeJob(ctx context.Context, job TranscodeJob) error
}

// TranscodeOutboxRepository 定义后台投递器读写 outbox 所需的仓储能力。
// 实现方负责持久化事件及状态；视频状态与事件的原子创建由同一数据库事务保证。
// 当前按单 API 实例设计，由唯一的后台投递器顺序读取和更新事件。
type TranscodeOutboxRepository interface {
	// ListPending 返回尚未成功投递且 AvailableAt 已到期的事件，最多返回 limit 条并按写入顺序排列。
	// limit 是返回条数上限；实现方可为非正数提供默认值。若当前没有到期事件，返回空切片。
	ListPending(ctx context.Context, limit int) ([]TranscodeOutboxEvent, error)
	// MarkPublished 将 eventID 对应的事件标记为已投递，并清除最近一次错误。
	// 调用方只能在 RabbitMQ 确认成功后调用；重复处理已标记事件不应将其恢复为待投递状态。
	MarkPublished(ctx context.Context, eventID string) error
	// ScheduleRetry 记录一次发布失败：增加失败次数、保存 lastError，并将 AvailableAt 设为 retryAt。
	// 事件仍保持未投递状态，到达 retryAt 后可再次由 ListPending 取出。
	ScheduleRetry(ctx context.Context, eventID string, retryAt time.Time, lastError string) error
}

// 转码任务承担者接口
// 注意它不是转码任务者消费者的接口，这个接口实际上用FFmpeg来实现的，不是rabbitMQ
// 转码任务者消费者的接口比较特别，在infra里原地定义原地实现
type Transcoder interface {
	Transcode(ctx context.Context, sourceKey string) (renditionKey string, err error)
}

// 封面提供者接口（采用从源视频中截取一帧的方式去做）
type CoverGenerator interface {
	Generate(ctx context.Context, sourceKey string) (coverKey string, err error)
}
