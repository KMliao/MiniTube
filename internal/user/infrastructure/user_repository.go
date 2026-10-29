package infrastructure

import (
	"MiniTube/internal/user/domain"
	"context"
	"errors"
	"fmt"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// repository是数据交互层，所有的SQL都在这里
// 对上层暴露model中定义过的错误，SQL特有的错误不抛出上层

// 同样以一个结构体 + 附加函数的形式写出repository提供的服务

type UserRepository struct {
	// 这个服务只需要一个gorm包装，共享全局的*gorm.DB，从主函数调用New方法传入
	db *gorm.DB
}

// 对外提供初始化UserRepository的函数
func NewUserRepository(db *gorm.DB) *UserRepository {
	return &UserRepository{db: db}
}

// Create函数，负责增加一个用户
// 两个参数，一个是顶层传进来的上下文（内部定义比如超时什么的），另一个是model中定义好的User结构体实例
func (r *UserRepository) Create(ctx context.Context, user *domain.User) error {
	// gorm在调用Create前先.WithContext可以把上层的上下文塞进去
	err := r.db.WithContext(ctx).Create(user).Error
	// 开始翻译错误, 使用 errors.As 精准捕捉到指定的错误并翻译，因为需要知道错误里面究竟是什么，如果不关心就 errors.Is
	if err != nil {
		// 准备一个目标错误模板
		var mysqlErr *mysql.MySQLError
		// 传入 错误 + 错误模板的指针，若命中了就写入错误模板中
		if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
			return domain.ErrUsernameTaken
		}
		// 其他错误，包一层上下文上抛
		return fmt.Errorf("创建用户失败:%w", err)
	}

	return nil
}

// FindByUsername，按用户名精确查找并返回用户全部信息（区分视图，视图是响应的时候才用的，这里是后端内部使用所以所有字段都有）
func (r *UserRepository) FindByUsername(ctx context.Context, username string) (*domain.User, error) {
	var user domain.User
	err := r.db.WithContext(ctx).Where("username = ?", username).First(&user).Error
	if err != nil {
		// 查无此人是正常的
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrUserNotFound
		} else {
			// 其他错误包一层上下文上抛
			return nil, fmt.Errorf("使用用户名查找用户失败:%w", err)
		}
	}
	return &user, nil
}

// FindByID，按主键查找，返回用户全部信息
func (r *UserRepository) FindByID(ctx context.Context, id int64) (*domain.User, error) {
	var user domain.User
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&user).Error
	if err != nil {
		// 查无此人是正常的
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrUserNotFound
		} else {
			// 其他错误包一层上下文上抛
			return nil, fmt.Errorf("使用id查找用户失败:%w", err)
		}
	}
	return &user, nil
}

// ListFollowing通过关注关系一次查出用户公开资料，避免前端为每个关注对象再请求一次用户详情。
func (r *UserRepository) ListFollowing(ctx context.Context, userID int64) ([]domain.User, error) {
	users := make([]domain.User, 0)
	err := r.db.WithContext(ctx).
		Table("follows AS f").
		Select("u.id, u.username, u.created_at").
		Joins("JOIN users AS u ON u.id = f.followee_id").
		Where("f.follower_id = ?", userID).
		Order("f.id DESC").
		Scan(&users).Error
	if err != nil {
		return nil, fmt.Errorf("查询用户%d关注的人: %w", userID, err)
	}
	return users, nil
}
