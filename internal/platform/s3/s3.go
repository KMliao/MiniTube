package s3

import (
	"MiniTube/internal/platform/config"
	"context"
	"errors"
	"fmt"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// NewClient 按配置组装一个可用的 S3 客户端。
// 只做配置、不发起网络请求；真正的连通性检查交给 EnsureBucket（main 启动时 fail-fast）。
func NewClient(cfg config.StorageConfig) *s3.Client {
	return newClient(cfg, cfg.Endpoint)
}

// NewPresignClient 使用浏览器可访问的公开端点生成预签名 URL。
// 当 PublicEndpoint 为空时回退到 Endpoint，兼容本机 API 直连对象存储的运行方式。
func NewPresignClient(cfg config.StorageConfig) *s3.PresignClient {
	endpoint := cfg.PublicEndpoint
	if endpoint == "" {
		endpoint = cfg.Endpoint
	}
	return s3.NewPresignClient(newClient(cfg, endpoint))
}

func newClient(cfg config.StorageConfig, endpoint string) *s3.Client {
	region := cfg.Region
	if region == "" {
		// S3 SigV4 需要 region；本地兼容端点实际不路由 region，但这仍是 SDK 必填语义。
		region = "us-east-1"
	}
	// 学习项目用静态凭证；真实环境应交给 SDK 默认凭证链/IAM/Secret 管理，而不是长期写配置文件。
	return s3.New(s3.Options{
		Region: region,
		Credentials: credentials.NewStaticCredentialsProvider(
			cfg.AccessKey,
			cfg.SecretKey,
			"",
		),
		BaseEndpoint: aws.String(endpoint),
		// SeaweedFS 等 S3 兼容端点通常是 bucket.endpoint 路径：
		// http://127.0.0.1:8333/minitube/videos/...，必须显式打开 path-style。
		UsePathStyle: true,
		// 本地兼容端点不必启用 SDK 的主动 checksum 扩展；需要时再显式使用 checksum 功能。
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
}

// EnsureBucket 是本地启动引导：先探测桶，不存在就创建
// client/bucket 由调用方传入：不同业务可以各自建桶，这个函数保持通用
// 它只服务本地开发；生产环境的 bucket 通常由 IaC 创建，API 不一定有建桶权限
func EnsureBucket(ctx context.Context, client *s3.Client, bucket string) error {
	// 桶已经存在时直接返回，保证 API 重启是幂等的
	if _, err := client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)}); err == nil {
		return nil
	}
	// 桶不存在时就建一个
	_, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)})
	// 没问题直接返回
	if err == nil {
		return nil
	}
	// 有问题的时候细细判断一下
	// 并发启动或上一次请求延迟可见时，S3 可能返回「已存在」。这不是失败，按幂等成功处理
	var owned *s3types.BucketAlreadyOwnedByYou
	var exists *s3types.BucketAlreadyExists
	if errors.As(err, &owned) || errors.As(err, &exists) {
		return nil
	}
	return fmt.Errorf("create storage bucket: %w", err)
}
