package infrastructure

import (
	"MiniTube/internal/video/domain"
	"context"
	"errors"
	"fmt"
	"io"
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
	// 持有三个东西
	// client执行真正的S3调用
	// presign 复用 client 的凭证/region 配置，专门生成限时签名 URL
	// bucket 是当前配置环境使用的对象桶，生产环境通常一个服务/环境一个桶或前缀
	client  *s3.Client
	presign *s3.PresignClient
	bucket  string
}

func NewS3ObjectStorage(client *s3.Client, bucket string) *S3ObjectStorage {
	return &S3ObjectStorage{
		client:  client,
		presign: s3.NewPresignClient(client),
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
			// 完成或终止后 uploadID 会失效；上层可再检查最终对象，判断 Complete/Abort 是否已成功。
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
			// NoSuchUpload 需要转成领域错误，Complete/Abort 重试逻辑依赖它区分远端会话已结束。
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

// 按分片升序组装最终文件对象并完成上传任务
// parts由application保证已经是升序的，这里只管组装
func (s *S3ObjectStorage) CompleteMultipartUpload(ctx context.Context, uploadID, objectKey string, parts []domain.CompletedPart) error {
	// 把parts里的每一个分片做一次显式的类型转换到s3要求的类型上
	completed := make([]s3types.CompletedPart, 0, len(parts))
	for _, part := range parts {
		completed = append(completed, s3types.CompletedPart{
			ETag:       aws.String(part.ETag),
			PartNumber: aws.Int32(int32(part.PartNumber)),
		})
	}
	// 做完类型转换就调用s3api进行组装
	_, err := s.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket:          aws.String(s.bucket),
		Key:             aws.String(objectKey),
		UploadId:        aws.String(uploadID),
		MultipartUpload: &s3types.CompletedMultipartUpload{Parts: completed},
	})
	if err != nil {
		// Complete 可能在远端成功但响应丢失；上层会结合最终对象是否存在判断结果。
		return storageError("分片组装", err)
	}
	return nil
}

// 作废上传会话，并让对象存储清理这个会话下已上传的分片
// S3 返回 NoSuchUpload 时会被 storageError 翻译成 domain.ErrUploadNotFound，service 层按幂等处理。
func (s *S3ObjectStorage) AbortMultipartUpload(ctx context.Context, uploadID, objectKey string) error {
	_, err := s.client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{
		Bucket:   aws.String(s.bucket),
		Key:      aws.String(objectKey),
		UploadId: aws.String(uploadID),
	})
	if err != nil {
		return storageError("终止分片上传任务", err)
	}
	return nil
}

// 上传任务完成后，确认最终文件确实存在的函数，并返回文件的信息
func (s *S3ObjectStorage) Stat(ctx context.Context, objectKey string) (domain.ObjectInfo, error) {
	info, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(objectKey),
	})
	if err != nil {
		return domain.ObjectInfo{}, storageError("确认文件存在", err)
	}
	// M04 只关心对象存在和大小；ContentLength 为空时保守按 0，M05 处理媒体时再扩展元数据。
	size := int64(0)
	if info.ContentLength != nil {
		size = *info.ContentLength
	}
	return domain.ObjectInfo{Size: size}, nil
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
