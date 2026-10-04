package database

import (
	"MiniTube/internal/platform/config"
	"fmt"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// 目前就一个函数，连接mysql并返回gorm对象 + 错误
// gorm对象是增删改查的交互对象，所以返回这个
// 设置连接池等需要进一步从gorm对象中拿出来数据库对象

// 传入config，用来拼接DSN
// 形参是包名.结构体的形式
func NewMySQL(cfg config.DatabaseConfig) (*gorm.DB, error) {
	// 拼接DSN
	DSN := fmt.Sprintf(
		"%s:%s@tcp(%s:%s)/%s?charset=%s&parseTime=True&loc=Local",
		cfg.User,
		cfg.Password,
		cfg.Host,
		cfg.Port,
		cfg.Name,
		cfg.Charset,
	)

	// 双重open连接数据库
	db, err := gorm.Open(mysql.Open(DSN))
	if err != nil {
		return nil, fmt.Errorf("连接数据库失败:%w", err)
	}

	// 拿出底层的数据库对象来设置连接池参数
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("取出数据库对象失败:%w", err)
	}
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)

	// 重点来了，显式Ping一下验证数据库是不是没问题，用底层数据库对象Ping
	// 如果有问题在连接阶段就暴露出来
	if err := sqlDB.Ping(); err != nil {
		return nil, fmt.Errorf("Ping数据库失败:%w", err)
	}

	// 返回gorm对象（它已经是指针了）与nil
	return db, nil
}
