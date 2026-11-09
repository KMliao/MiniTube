package infrastructure

import (
	"MiniTube/internal/video/domain"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

// 使用AWS SDK v2实现infrastructure要求的接口
// 注意这里面的string全是指针或者要求指针，使用aws.String()转换一下再用
// 本地使用SeaweedFS实现，它暴露标准的s3 API, AWS SDK v2使用它提供的标准api
// 换成什么本地存储都可以，只要支持s3

type S3ObjectStorage struct {
	// client 使用容器内部地址执行对象读写与分片合并。
	// presign 使用浏览器可访问的公开地址生成预签名 URL；签名主机名必须与浏览器请求一致。
	// bucket 是当前部署环境使用的对象桶。
	client  *s3.Client
	presign *s3.PresignClient
	bucket  string
}

// NewS3ObjectStorage 将内部 S3 客户端和公开端点预签名器组合成视频存储能力。
func NewS3ObjectStorage(client *s3.Client, presignClient *s3.PresignClient, bucket string) *S3ObjectStorage {
	return &S3ObjectStorage{
		client:  client,
		presign: presignClient,
		bucket:  bucket,
	}
}

// 一个工具函数，不以结构体成员的形式写入，不暴露给外层
// 把S3API错误翻译成domain中的领域错误，翻译不了就原样上抛
// 传入 描述API操作的字符串 + 错误
func storageError(operation string, err error) error {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NoSuchKey", "NotFound":
			// 最终对象缺失与 multipart 上传会话缺失是两种不同事实，服务层据此决定如何恢复。
			return fmt.Errorf("%s:%w", operation, domain.ErrObjectNotFound)
		case "NoSuchUpload":
			// Complete 成功后 uploadID 会失效；Complete 重试会再检查最终对象以判断能否恢复。
			return fmt.Errorf("%s:%w", operation, domain.ErrUploadNotFound)
		}
	}
	// 翻译不了，原样上抛
	return fmt.Errorf("%s:%w", operation, err)
}

// 创建分片上传任务并返回上传任务对应的ID
func (s *S3ObjectStorage) CreateMultipartUpload(ctx context.Context, objectKey string) (string, error) {
	// ID要进一步从返回值中拿，还要解引用成string，因为全是指针
	out, err := s.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket:      aws.String(s.bucket),
		Key:         aws.String(objectKey),
		ContentType: aws.String("video/mp4"),
	})
	if err != nil {
		return "", storageError("创建分片上传任务", err)
	}
	// 从out中拿出上传任务的id
	if out.UploadId == nil {
		return "", fmt.Errorf("创建分片上传任务: 对象存储返回空上传任务ID")
	}
	return *out.UploadId, nil
}

// 签发单个临时上传URL
func (s *S3ObjectStorage) PresignUploadPart(ctx context.Context, uploadID, objectKey string, partNumber int, ttl time.Duration) (string, error) {
	// 返回一个PresignedHTTPRequest对象，最终URL要从里面取
	// 并且ttl的提供方式是回调函数
	// 后面签发临时播放URL也是一模一样的做法
	req, err := s.presign.PresignUploadPart(ctx, &s3.UploadPartInput{
		Bucket:     aws.String(s.bucket),
		UploadId:   aws.String(uploadID),
		Key:        aws.String(objectKey),
		PartNumber: aws.Int32(int32(partNumber)),
	}, func(po *s3.PresignOptions) {
		po.Expires = ttl
	})
	if err != nil {
		return "", fmt.Errorf("签发临时上传URL:%w", err)
	}
	return req.URL, nil
}

// 返回对象存储确认的所有已上传分片，分片很多时会被截断，但AWS SDK自带分页逻辑，直接用
func (s *S3ObjectStorage) ListParts(ctx context.Context, uploadID, objectKey string) ([]domain.CompletedPart, error) {
	// 创建一个s3分页器
	paginator := s3.NewListPartsPaginator(s.client, &s3.ListPartsInput{
		Bucket:   aws.String(s.bucket),
		Key:      aws.String(objectKey),
		UploadId: aws.String(uploadID),
	})
	// 准备一个domain.CompletedPart的切片放已完成上传的分片
	out := make([]domain.CompletedPart, 0)
	for paginator.HasMorePages() {
		// 还有下一页就取一页，注意要传入ctx
		page, err := paginator.NextPage(ctx)
		if err != nil {
			// NoSuchUpload 需要转成领域错误，Complete 重试会据此检查最终对象并恢复本地状态。
			return nil, storageError("获取已上传分片", err)
		}
		// 遍历这页数据放入out中，注意是page内部的Parts才可以遍历
		for _, v := range page.Parts {
			// 三个字段都是 complete/断点恢复需要的事实, SDK 允许指针为空，缺一就不放进领域结果
			if v.PartNumber == nil || v.ETag == nil || v.Size == nil {
				continue
			}
			out = append(out, domain.CompletedPart{
				PartNumber: int(*v.PartNumber),
				ETag:       *v.ETag,
				Size:       *v.Size,
			})
		}
	}
	return out, nil
}

// CompleteMultipartUpload 将指定分片组装为最终对象，并统一处理远端状态不确定的情况。
// 流程：检查最终对象 -> 查询并匹配分片 -> 调用 S3 Complete -> 检查最终对象确认结果。
func (s *S3ObjectStorage) CompleteMultipartUpload(ctx context.Context, uploadID, objectKey string, partNumbers []int) error {
	// 1. 最终对象已存在时说明上次 Complete 已成功，只是本地状态可能还没提交；直接按成功返回。
	exists, err := s.objectExists(ctx, objectKey)
	if err != nil {
		return fmt.Errorf("检查视频对象是否已完成: %w", err)
	}
	if exists {
		return nil
	}

	// 2. 读取 S3 已确认的分片，用分片号找到真实 ETag；会话消失时再次检查最终对象以识别 Complete 已成功的情况。
	uploadedParts, err := s.ListParts(ctx, uploadID, objectKey)
	if err != nil {
		if !errors.Is(err, domain.ErrUploadNotFound) {
			return fmt.Errorf("查询已上传分片: %w", err)
		}
		exists, checkErr := s.objectExists(ctx, objectKey)
		if checkErr != nil {
			// 只把状态核实错误作为可分类错误；保留 NoSuchUpload 文本用于排查，
			// 但不能让 HTTP 层把“无法确认最终对象”误映射成“上传任务不存在”。
			return fmt.Errorf("上传会话已不存在（%v），确认最终对象状态失败: %w", err, checkErr)
		}
		if exists {
			return nil
		}
		return fmt.Errorf("查询已上传分片: %w", err)
	}
	byNumber := make(map[int]domain.CompletedPart, len(uploadedParts))
	for _, part := range uploadedParts {
		byNumber[part.PartNumber] = part
	}
	completedParts := make([]domain.CompletedPart, 0, len(partNumbers))
	for _, number := range partNumbers {
		part, ok := byNumber[number]
		if !ok {
			return fmt.Errorf("分片 %d 缺失: %w", number, domain.ErrInvalidUploadParts)
		}
		completedParts = append(completedParts, part)
	}

	// 3. 用对象存储返回的 ETag 按 application 整理好的分片号顺序组装最终对象。
	completed := make([]s3types.CompletedPart, 0, len(completedParts))
	for _, part := range completedParts {
		completed = append(completed, s3types.CompletedPart{
			ETag:       aws.String(part.ETag),
			PartNumber: aws.Int32(int32(part.PartNumber)),
		})
	}
	_, completeErr := s.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket:          aws.String(s.bucket),
		Key:             aws.String(objectKey),
		UploadId:        aws.String(uploadID),
		MultipartUpload: &s3types.CompletedMultipartUpload{Parts: completed},
	})
	if completeErr != nil {
		completeErr = storageError("分片组装", completeErr)
	}

	// 4. Complete 响应可能丢失；以最终对象是否存在为准决定能否继续提交本地状态。
	exists, statErr := s.objectExists(ctx, objectKey)
	if statErr != nil {
		if completeErr != nil {
			// Complete 的远端错误只作为上下文记录；真正决定错误分类的是对象状态核实失败。
			return fmt.Errorf("组装最终文件失败（%v）且无法确认对象状态: %w", completeErr, statErr)
		}
		return fmt.Errorf("确认最终文件: %w", statErr)
	}
	if exists {
		if completeErr != nil {
			slog.Warn("S3 Complete 返回错误但最终对象已存在，按完成处理", "object_key", objectKey, "error", completeErr)
		}
		return nil
	}
	if completeErr != nil {
		return fmt.Errorf("组装最终文件失败: %w", completeErr)
	}
	return domain.ErrUploadObjectMissing
}

// objectExists 检查最终对象是否存在；对象不存在时返回 false，其他错误继续返回。
func (s *S3ObjectStorage) objectExists(ctx context.Context, objectKey string) (bool, error) {
	_, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(objectKey),
	})
	if err == nil {
		return true, nil
	}
	err = storageError("确认文件存在", err)
	if errors.Is(err, domain.ErrObjectNotFound) {
		return false, nil
	}
	return false, err
}

// 签发临时播放URL
func (s *S3ObjectStorage) PresignGet(ctx context.Context, objectKey string, ttl time.Duration) (string, error) {
	req, err := s.presign.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(objectKey),
	}, func(o *s3.PresignOptions) {
		// 回调函数提供ttl
		// 播放 URL 也要短期有效，过期后浏览器必须重新请求 /play 换新链接
		o.Expires = ttl
	})
	if err != nil {
		return "", storageError("签发临时播放URL", err)
	}
	return req.URL, nil
}

// 上传小文件, 以流数据的形式上传
func (s *S3ObjectStorage) PutObject(ctx context.Context, key, contentType string, r io.Reader) error {
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(s.bucket),
		Key:         aws.String(key),
		ContentType: aws.String(contentType),
		Body:        r,
	})
	if err != nil {
		return storageError("存储文件", err)
	}
	return nil
}

// 打开目标文件的读取流，调用方读完必须记得 Close，否则HTTP连接不会回到连接池中
// 用于从对象存储中获取一个文件
func (s *S3ObjectStorage) GetObject(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, storageError("获取文件", err)
	}
	return out.Body, nil
}
