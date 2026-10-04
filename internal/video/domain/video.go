package domain

import (
	"context"
	"errors"
	"time"
)

// 对应视频表结构的结构体
type Video struct {
	// 但凡涉及到id的都用最大的int64
	ID int64 `gorm:"primaryKey;autoIncrement" json:"id"`
	// 外键，owner校验依赖它，gorm显式定义行级索引
	UserID      int64  `gorm:"not null;index:idx_videos_user_id" json:"user_id"`
	Title       string `gorm:"not null;size:128" json:"title"`
	Description string `gorm:"not null;size:1024;default:''" json:"description"`
	// 视频的处理状态，默认ready，只有服务端有权修改，后续再细化
	Status string `gorm:"not null;size:16;default:'ready'" json:"status"`
	// 乐观锁计数器，跟id类似，默认值1，但是不要自动递增！！应该是修改后手动递增
	Version   int64     `gorm:"not null;default:1" json:"version"`
	PlayURL   string    `gorm:"size:512;not null;default:''" json:"play_url"`
	CoverURL  string    `gorm:"size:512;not null;default:''" json:"cover_url"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// 视频的领域错误
var (
	ErrVideoNotFound      = errors.New("未找到视频")
	ErrNotVideoOwner      = errors.New("不是视频持有者")
	ErrVersionConflict    = errors.New("乐观锁视频版本号冲突")
	ErrVideoCursorInvalid = errors.New("分页游标数值不合法")
)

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
	Save(ctx context.Context, video *Video) error
	Delete(ctx context.Context, id int64) error
}
