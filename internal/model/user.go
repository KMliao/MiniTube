package model

import (
	"errors"
	"time"
)

// model中定义与数据库中的一张表一一对应的结构与“领域性错误”，就是这个表相关的错误

//   repository 负责「数据库错误 → 领域错误」的翻译（如 MySQL 1062 → ErrUsernameTaken）；
//   handler    负责「领域错误 → HTTP 状态码」的翻译（如 ErrUsernameTaken → 409）；
//   service    只搬运和组合它们，不出现任何 HTTP/SQL 词汇。

// 对应数据库中users表中的一行
type User struct {
	ID           int64     `gorm:"primaryKey;autoIncrement" json:"id"`
	Username     string    `gorm:"size:32;not null;uniqueIndex:uk_users_username" json:"username"`
	PasswordHash string    `gorm:"size:72;not null" json:"-"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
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
