package dto

import (
	"github.com/gin-gonic/gin"
)

// 包装一下所有失败响应的形状
type ErrorResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// 输出统一错误体，内部调用gin中的AbortWithStatusJSON，在末尾就是ctx.JSON，在中间就是终止中间件调用
func WriteError(ctx *gin.Context, status int, message string) {
	ctx.AbortWithStatusJSON(status, ErrorResponse{Code: status, Message: message})
}
