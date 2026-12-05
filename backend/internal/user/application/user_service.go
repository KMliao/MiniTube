package application

import (
	"MiniTube/internal/platform/token"
	"MiniTube/internal/user/domain"
	"context"
	"fmt"
	"golang.org/x/crypto/bcrypt"
)

// UserService 处理用户注册、登录和用户资料查询。
type UserService struct {
	// repo 提供用户数据的创建和查询能力。
	repo domain.UserRepository
	// tm 根据用户 ID 签发登录令牌。
	tm *token.Manager
}

func NewUserService(repo domain.UserRepository, tm *token.Manager) *UserService {
	return &UserService{repo: repo, tm: tm}
}

// dummyHash 用于用户名不存在时执行一次密码比较，减少不同登录失败路径的耗时差异。
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("minitube-timing-equalizer"), bcrypt.DefaultCost)

// Register 注册用户并保存密码哈希。
// 流程：哈希密码 -> 组装用户 -> 创建用户记录。
func (s *UserService) Register(ctx context.Context, username string, password string) (*domain.User, error) {
	// 1. 使用 bcrypt 哈希明文密码，用户记录中不保存明文密码。
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("Bcrypt加密失败:%w", err)
	}

	// 2. 组装用户资料。
	var user domain.User
	user.Username = username
	user.PasswordHash = string(hash)
	// 3. 创建用户记录并返回持久化后的用户资料。
	if err := s.repo.Create(ctx, &user); err != nil {
		return nil, err
	}
	return &user, nil
}

// Login 校验用户凭据，并在成功后签发登录令牌。
// 流程：按用户名查询 -> 比较密码（用户不存在时也执行比较）-> 签发令牌 -> 返回令牌和用户。
func (s *UserService) Login(ctx context.Context, username string, password string) (string, *domain.User, error) {
	// 1. 按用户名查找用户；查询失败时仍执行一次 bcrypt 比较，减少时序差异。
	user, err := s.repo.FindByUsername(ctx, username)
	if err != nil {
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return "", nil, domain.ErrInvalidCredentials
	}

	// 2. 使用用户保存的哈希验证密码；用户名不存在和密码错误统一返回凭据错误。
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return "", nil, domain.ErrInvalidCredentials
	}

	// 3. 凭据正确后签发令牌，并返回用户资料。
	tokenString, err := s.tm.Genarate(user.ID)
	if err != nil {
		return "", nil, fmt.Errorf("签发token失败:%w", err)
	}
	return tokenString, user, nil
}

// GetMe 根据登录用户 ID 返回当前用户资料。
// 流程：复用按 ID 查询 -> 返回用户资料。
func (s *UserService) GetMe(ctx context.Context, id int64) (*domain.User, error) {
	// 1. 当前用户和公开用户资料共用同一套按 ID 查询能力。
	return s.GetByID(ctx, id)
}

// GetByID 按用户 ID 查询用户资料。
// 流程：读取用户记录 -> 返回查询结果。
func (s *UserService) GetByID(ctx context.Context, id int64) (*domain.User, error) {
	// 1. 从用户仓储读取指定用户，并为错误补充查询上下文。
	user, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("根据用户ID获取用户失败:%w", err)
	}
	return user, nil
}

// ListFollowing 查询当前用户关注的用户资料列表。
// 流程：按关注者 ID 查询关注列表 -> 返回用户资料列表。
func (s *UserService) ListFollowing(ctx context.Context, userID int64) ([]domain.User, error) {
	// 1. 批量读取关注对象资料；HTTP 层负责将领域用户转换为公开响应形状。
	users, err := s.repo.ListFollowing(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("获取用户%d的关注列表失败: %w", userID, err)
	}
	return users, nil
}
