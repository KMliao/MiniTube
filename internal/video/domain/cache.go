package domain

import (
	"context"
	"errors"
)

// 视频缓存的领域错误 + infra接口
var (
	// 缓存未命中
	ErrCacheMiss      = errors.New("video cache miss")
	// 视频不存在，用空值缓存解决
	ErrCachedNotFound = errors.New("video cached as not-found")
)

type VideoDetailCache interface {
	// 从缓存中按id拿一个视频 
	Get(ctx context.Context, id int64) (*Video, error)
	// 往缓存中放一个视频
	Put(ctx context.Context, id int64, video *Video) error
	// 写一个空缓存，防缓存穿透
	PutNotFound(ctx context.Context, id int64) error
	// 删指定视频缓存，更新/删除视频后调用这个方法让缓存失效 
	Invalidate(ctx context.Context, id int64) error
}