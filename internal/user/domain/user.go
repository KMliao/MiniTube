package domain

import (
	"context"
	"errors"
	"time"
)

// model中定义与数据库中的一张表一一对应的结构与“领域性错误”，就是这个表相关的错误

//   repository 负责「数据库错误 → 领域错误」的翻译（如 MySQL 1062 → ErrUsernameTaken）；
//   handler    负责「领域错误 → HTTP 状态码」的翻译（如 ErrUsernameTaken → 409）；
//   service    只搬运和组合它们，不出现任何 HTTP/SQL 词汇。

// 对应数据库中users表中的一行
type User struct {
	ID           int64  `gorm:"primaryKey;autoIncrement"`
	Username     string `gorm:"size:32;not null;uniqueIndex:uk_users_username"`
	PasswordHash string `gorm:"size:72;not null"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// User的涉及到的领域错误
var (
	ErrUsernameTaken      = errors.New("用户名已存在")
	ErrUserNotFound       = errors.New("用户不存在")
	ErrInvalidCredentials = errors.New("用户名/密码错误")
)

// 给User结构体附加一个成员函数，显式将结构体名映射为表名（GORM 默认会把 User 加复数变小写映射成 users）
// 不关心实例的话不用写(u User)/(u *User)
func (User) TableName() string {
	return "users"
}

// 要依赖的东西如果「测试时必须换成假的」（数据库、消息队列、外部 API）则在使用方定义接口！！！
// 如果「测试时直接用真的」（纯计算、无 I/O）,则直接用具体类型
// 定义repository接口供application使用，这就彻底和数据库/框架解耦，又可以测试又可以方便地更换底层存储（这就是多态）

type UserRepository interface {
	// service决定有哪些方法需要被使用，如果某个东西具备这些方法，那么它就被视为可以用的repository
	Create(ctx context.Context, user *User) error
	FindByUsername(ctx context.Context, username string) (*User, error)
	FindByID(ctx context.Context, ID int64) (*User, error)
	// ListFollowing返回当前用户关注的全部用户，供关注列表接口一次性构造对外视图。
	ListFollowing(ctx context.Context, userID int64) ([]User, error)
}
