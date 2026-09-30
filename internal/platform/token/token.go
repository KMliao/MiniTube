package token

import (
	"errors"
	"fmt"
	"time"
	"github.com/golang-jwt/jwt/v5"
)

// token服务以一个结构体实例的形式对外提供
type Manager struct {
	// jwt库期待密钥是[]byte类型
	secret []byte
	ttl    time.Duration
}

// 自定义jwt中的载荷结构
type Claims struct {
	// 只存一个用户id
	UserID int64 `json:"uid"`
	// 写上jwt.RegisteredClaims白拿 exp（过期）/iat（签发时间）等标准字段和日期校验逻辑
	jwt.RegisteredClaims
}

// 用于下面New方法的密钥长度校验
const minSecretLen = 32

// 对外提供实例化一个token服务的方法
func NewManager(secret string, ttl time.Duration) (*Manager, error) {
	// 如果密钥长度小于32字节，直接返回错误
	if len(secret) < minSecretLen {
		return nil, fmt.Errorf("jwt密钥长度至少需要%d字节, 传入了%d字节", minSecretLen, len(secret))
	}
	// 如果ttl不是个正数，也错误
	if ttl <= 0 {
		return nil, errors.New("jwt过期时间无效")
	}
	return &Manager{ secret: []byte(secret), ttl: ttl, }, nil
}

// 传入用户id生成一个jwt的方法，附加到Manager结构体上
func (m *Manager) Genarate(userID int64) (string, error) {
	now := time.Now()
	claims := Claims{
		// 自定义字段部分
		UserID: userID,
		// jwt白嫖部分
		RegisteredClaims: jwt.RegisteredClaims{
			// 签发时间
			IssuedAt: jwt.NewNumericDate(now),
			// 过期时间
			ExpiresAt: jwt.NewNumericDate(now.Add(m.ttl)),
		},
	}
	// NewWithClaims后链式SignedString用密钥签名直接返回，里面已经包含error了
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(m.secret)

}

// 验证jwt的方法，附加到Manager结构体上
// 传入token字符串，返回载荷中的用户id + 错误
func (m *Manager) Parse(tokenString string) (int64, error) {
	// WithValidMethods上白名单，只有签名方法对才接受
	parser := jwt.NewParser(jwt.WithValidMethods([]string{jwt.SigningMethodES256.Alg()}))
	// 用来存放解析出来的载荷
	var claims Claims
	// 第三个参数回调函数是让你自己提供读取密钥的方法，它是一个闭包，在这里就是从Manager结构体中读取密钥即可
	// 第一个返回值是*jwt.Token，不需要直接丢掉，只要保留是不是出错
	_, err := parser.ParseWithClaims(tokenString, &claims, func(t *jwt.Token) (any, error) {
		return m.secret, nil
	})
	if err != nil {
		// 不区分为什么出错(过期/签名不对等)，包装错误上抛
		// int64不能返回nil，所以返回一个无效的uid0
		return 0, fmt.Errorf("解析jwt出错:%w", err)
	}
	if claims.UserID <= 0 {
		return 0, errors.New("jwt中缺少用户id")
	}
	return claims.UserID, nil
}