package web

import (
	"MiniTube/internal/platform/token"
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// 传入tokenManager的一个实例,返回中间件函数
// 资格校验函数，从请求头中拿出Bearer <token>，通过后把 userID 写进请求上下文，再放行
func Auth(tm *token.Manager) gin.HandlerFunc {
	// gin中间件的写法,返回一个gin.HandlerFunc(一个闭包,中间件函数本身和它依赖的外部变量)
	return func(ctx *gin.Context) {
		uid, message := parseBearerUserID(tm, ctx.GetHeader("Authorization"))
		if message != "" {
			WriteError(ctx, http.StatusUnauthorized, message)
			return
		}
		setUserID(ctx, uid)
	}
}

// OptionalAuth 允许匿名访问；如果请求携带凭证，则必须是有效的 Bearer token。
func OptionalAuth(tm *token.Manager) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		header := ctx.GetHeader("Authorization")
		if header == "" {
			return
		}
		uid, message := parseBearerUserID(tm, header)
		if message != "" {
			WriteError(ctx, http.StatusUnauthorized, message)
			return
		}
		setUserID(ctx, uid)
	}
}

// parseBearerUserID 统一严格解析 Bearer token，让必选鉴权和可选鉴权使用同一规则。
func parseBearerUserID(tm *token.Manager, header string) (int64, string) {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return 0, "请求头缺失Authorization或协议不匹配"
	}
	uid, err := tm.Parse(strings.TrimPrefix(header, prefix))
	if err != nil {
		return 0, "token无效"
	}
	return uid, ""
}

// setUserID 将已校验的用户 ID 放入标准请求上下文，handler 通过 UserIDFrom 读取。
func setUserID(ctx *gin.Context, uid int64) {
	ctx.Request = ctx.Request.WithContext(context.WithValue(ctx.Request.Context(), userIDKey{}, uid))
}

// 载荷中的拿出userID不用字符串类型存入请求上下文中，而是用一个空结构体当类型，再提供一个读取userID的方法
// 小写，不对外暴露
// 这样可以防止防止不同包的 "userID" 互相覆盖，比如另一个包也使用了“userID”作为Key，那这样就会冲突，在需要使用的包里定义一个不导出的类型就可以防止撞车
type userIDKey struct{}

// 从请求上下文中取出userID的方法
func UserIDFrom(ctx *gin.Context) (int64, bool) {
	// 取出来之后做一个断言，返回int64类型的id以及ok
	// 如果ok是false，说明这个请求没有经过Auth这个中间件函数，只有这个中间件函数会写入id
	id, ok := ctx.Request.Context().Value(userIDKey{}).(int64)
	return id, ok
}
