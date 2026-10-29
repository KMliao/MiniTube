package userhttp

import (
	"MiniTube/internal/user/domain"
	"time"
)

// Package dto（Data Transfer Object）负责定义 HTTP 边界上的请求/响应结构
// 某种类型的请求体和响应体都归这里管，比如User的登录/注册

// 请求体结构定义
type RegisteredRequest struct {
	Username string `json:"username" binding:"required,alphanum,min=3,max=32"`
	Password string `json:"password" binding:"required,min=8,max=72"`
}

type LoginRequest struct {
	Username string `json:"username" binding:"required,max=32"`
	Password string `json:"password" binding:"required,max=72"`
}

// User对外展示的“视图”，不包含任何密码等敏感信息, 在登录响应中会用到
type UserResponse struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	CreatedAt time.Time `json:"created_at"`
}

// 再提供一个函数从model.User中挑字段，显式防止敏感信息泄露
func NewUserResponse(u *domain.User) UserResponse {
	return UserResponse{
		ID:        u.ID,
		Username:  u.Username,
		CreatedAt: u.CreatedAt,
	}
}

// NewUserResponses将领域用户批量转换成公开视图，确保响应中不会带出密码哈希等内部字段。
func NewUserResponses(users []domain.User) []UserResponse {
	responses := make([]UserResponse, 0, len(users))
	for i := range users {
		responses = append(responses, NewUserResponse(&users[i]))
	}
	return responses
}

// 响应体结构定义
type LoginResponse struct {
	Token string       `json:"token"`
	User  UserResponse `json:"user"`
}
