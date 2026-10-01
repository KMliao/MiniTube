package service

import (
	"MiniTube/internal/model"
	"MiniTube/internal/platform/token"
	"context"
	"fmt"
	"golang.org/x/crypto/bcrypt"
)

// service承载具体的业务逻辑，向下调用repository提供的数据库交互，还有token管理器（有些业务操作需要鉴权）

// 要依赖的东西如果「测试时必须换成假的」（数据库、消息队列、外部 API）则在使用方定义接口！！！
// 如果「测试时直接用真的」（纯计算、无 I/O）,则直接用具体类型
// 这里就是把repository换成接口了，这就彻底和数据库/框架解耦，又可以测试又可以方便地更换底层存储（这就是多态）


type UserRepository interface {
	// service决定有哪些方法需要被使用，如果某个东西具备这些方法，那么它就被视为可以用的repository
	Create(ctx context.Context, user *model.User) error
	FindByUsername(ctx context.Context, username string) (*model.User, error)
	FindByID(ctx context.Context, ID int64) (*model.User, error)
}

// 依旧 结构体 + 附加函数 的方式对外提供服务
type UserService struct {
	// 持有service定义的接口，此时不需要定义为指针了
	repo UserRepository
	// 持有下层的TokenManager
	tm *token.Manager
}

func NewUserService(repo UserRepository, tm *token.Manager) *UserService {
	return &UserService{ repo: repo, tm: tm }
}

// 下面是业务逻辑部分，但是先准备一个假的哈希密码，防时序对比的时候用
// 注意全局变量需要用var，不能:=，然后这里忽略了error返回值因为不会失败 
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("minitube-timing-equalizer"), bcrypt.DefaultCost)


// Register注册用户，哈希密码 → 落库, 冲突时返回 model.ErrUsernameTaken
// 参数传入用户密码，而不是*model.User，因为此时用户都不存在
// 返回注册成功之后用户表的这一行信息 + 错误
func (s *UserService) Register(ctx context.Context, username string, password string) (*model.User, error) {
	var user model.User
	// 使用Bcrypt加密密码，注意加密密码是[]byte类型的，要转成string用
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("Bcrypt加密失败:%w", err)
	}
	user.Username = username
	user.PasswordHash = string(hash)
	// 调用repository提供的方法插入用户
	if err := s.repo.Create(ctx, &user); err != nil {
		return nil, err
	}
	return &user, nil
}

// Login登录，校验用户名和密码，若成功则签发token
// 不区分“用户不存在”和“密码错误”等错误，对外统一model.ErrInvalidCredentials
// 流程：查人 -> bcrypt比较密码（没查到也要比较，抹平时间差距）-> 签发token -> 返回 token + 全部用户信息(脱敏在Handler中做)
func (s *UserService) Login(ctx context.Context, username string, password string) (string, *model.User, error) {
	// 准备一个装信息的坑
	var user *model.User
	// 进行一个查入  
	user, err := s.repo.FindByUsername(ctx, username)
	if err != nil {
		// 没找到，做一个假装的bcrypt比较，之前声明的假哈希就在这里用
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		// 返回 空token + 空用户信息 + model.ErrInvalidCredentials
		return "", nil, model.ErrInvalidCredentials
	}
	// 找到了，比一下密码对不对
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		// 说明密码错了
		return "", nil, model.ErrInvalidCredentials
	}
	// 密码也对了，签发token
	tokenString, err := s.tm.Genarate(user.ID)
	if err != nil {
		// 签发token失败就包一层上下文返回
		return "", nil, fmt.Errorf("签发token失败:%w", err)
	}
	return tokenString, user, nil
}

// GetMe返回登录用户, 用ID查找返回用户信息
func (s *UserService) GetMe(ctx context.Context, id int64) (*model.User, error) {
	user, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("返回当前用户失败:%w", err)
	}
	return user, nil
}
