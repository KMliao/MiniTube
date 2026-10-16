package domain

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
)

// 媒体处理的三种状态
// processing状态时依然可以请求对象存储播放，failed状态尝试重新转码
const (
	StatusProcessing = "processing"
	StatusReady      = "ready"
	StatusFailed     = "failed"
)

// 三种状态的集合，在这三种状态都可播/可更新/可Get
var PublishedStatuses = []string{StatusUploaded, StatusProcessing, StatusReady}

// 搭配PublishedStatuses使用，判断是否可播/可更新/可Get
// 涉及到可播/可更新/可Get的方法的状态过滤换成这个函数
func IsPublished(status string) bool {
	for _, s := range PublishedStatuses {
		if s == status {
			return true
		}
	}
	return false
}

// CanDelete 判断 owner 是否可以删除这条视频
// 除了uploading走Abort路线之外，其他都可以删
// 涉及删除的状态过滤换成这个函数
func CanDelete(status string) bool {
	switch status {
	case StatusUploaded, StatusProcessing, StatusReady, StatusFailed:
		return true
	}
	return false
}

// 领域错误
var (
	// 视频还没有 Worker 生成的封面（转码未完成）。
	ErrCoverNotFound = errors.New("video cover not found")
)

// 转码消息队列的消息体的样子
type TranscodeJob struct {
	// 转码任务的ID
	EventID   string
	VideoID   int64
	SourceKey string
}

// 生成唯一转码任务ID的方法，依然是128bit随机字符串
func NewEventID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成EventID错误:%w", err)
	}
	return hex.EncodeToString(buf), nil
}

// 转码任务生产者接口
type TranscodeJobPublisher interface {
	PublishTranscodeJob(ctx context.Context, job TranscodeJob) error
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
