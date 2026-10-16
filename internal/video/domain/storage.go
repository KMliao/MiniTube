package domain

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"
)

// 对象存储的domain，提供分片结构/文件信息结构体 + 某些常量 + 领域性错误 + infrastructure要实现的接口
// domain还可以放置规则函数，比如这里就会有一个提供唯一存储Key的函数，这是对象存储的要求，不适合放到platform中

// 常量部分
// 一条的视频的三种状态: 正在上传/上传完成/上传终止，修改视频状态的地方需要引用这里的定义
const (
	StatusUploading = "uploading"
	StatusUploaded  = "uploaded"
	StatusAborted   = "aborted"
)

// 结构体部分
// 1.对象存储中确认已经存在的分片结构
type CompletedPart struct {
	// 分片序号
	PartNumber int
	// ETag 全称是 Entity Tag, 是对象存储返回的对一个分片的精准标识
	ETag string
	// 对象存储确认收到的这个分片的字节数
	Size int64
}

// 2.文件信息结构体，暂时只包含Size
type ObjectInfo struct {
	Size int64
}

// 领域性错误
var (
	ErrObjectNotFound      = errors.New("文件不存在")
	ErrUploadNotFound      = errors.New("上传任务未找到")
	ErrInvalidUploadStatus = errors.New("上传状态无效")
	ErrInvalidUploadParts  = errors.New("客户端声明分片与对象存储不匹配")
	ErrVideoNotPlayable    = errors.New("视频不可播放")
	ErrUploadObjectMissing = errors.New("上传对象缺失")
	// 这两个“文件未找到”表达的范围不同，代表的http响应码也不同
	// ErrObjectNotFound 是对象存储层的通用“key 不存在”，代表404 notfound
	// ErrUploadObjectMissing 是 complete 上传流程里的“complete 后本应存在，但实际不存在”，代表409 conflict
)

// infrastructure接口
type ObjectStorage interface {
	// 创建上传任务，传入存储Key，返回一个标识上传任务的ID
	CreateMultipartUpload(ctx context.Context, objectKey string) (string, error)
	// 为一个分片签发限时上传URL，需要上传任务ID/存储key/分片号/限时URL过期时间
	PresignUploadPart(ctx context.Context, uploadID, objectKey string, partNumber int, ttl time.Duration) (string, error)
	// 服务端返回对象存储中确认已经完成的分片，是断点续传的重点
	ListParts(ctx context.Context, uploadID, objectKey string) ([]CompletedPart, error)
	// 按分片升序组装最终文件（升序由application中的业务部分来保证），全部分片上传完成后调用一次
	CompleteMultipartUpload(ctx context.Context, uploadID, objectKey string, parts []CompletedPart) error
	// 终止上传任务，可用于清理未完成的上传分片
	AbortMultipartUpload(ctx context.Context, uploadID, objectKey string) error
	// 返回限时播放URL
	PresignGet(ctx context.Context, objectKey string, ttl time.Duration) (string, error)
	// stat表示上传流程的最后一步，确认一下文件真的存在，返回文件信息
	// 邻域错误中的ErrUploadObjectMissing和结构体中的ObjectInfo就在这里被用到
	Stat(ctx context.Context, objectKey string) (ObjectInfo, error)
	// M05新增两个小文件的上传和下载方法，大文件依然走分片
	// 上传一段字节流（适用于封面 JPEG 等小对象）
	PutObject(ctx context.Context, key, contentType string, r io.Reader) error
	// 打开对象的读取流，调用方负责 Close（ffmpeg adapter 下载源视频用）
	GetObject(ctx context.Context, key string) (io.ReadCloser, error)
}

// 规则函数
// 1.返回一个唯一存储Key，不需要参数，返回 Key + Error
func NewSourceObjectKey() (string, error) {
	// 长128bit的随机字符串以避免撞Key，同时数据库加上unique限制
	buf := make([]byte, 16)
	// rand.Read是一个用随机字符填充的方法
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成对象Key错误:%w", err)
	}
	// 拼上前缀方便区分，注意，这里的“/”并不代表路径，就是一整个Key
	return "videos/" + hex.EncodeToString(buf) + "/source", nil
}
