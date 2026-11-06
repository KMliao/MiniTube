package userhttp

import (
	"MiniTube/internal/platform/web"
	"MiniTube/internal/user/application"
	"MiniTube/internal/user/domain"
	"context"
	"errors"
	"github.com/gin-gonic/gin"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

// handler负责调用service提供的业务逻辑以及使用dto中定义的请求/响应体
// handler还负责把经过service包装的错误翻译成http状态码

// 同样是 结构体 + 附加方法 提供服务，handler持有下层的service
// handler的方法和service的方法一样，相当于把其中的业务逻辑解耦到service中

type UserHandler struct {
	svc *application.UserService
}

func NewUserHandler(svc *application.UserService) *UserHandler {
	return &UserHandler{svc: svc}
}

// 定义一个超时时间，在所有方法中派生出一个超时上下文往下传
const userRequestTimeut = time.Second * 3

// respondError 负责领域错误 → HTTP 状态码 的翻译, 内部调用dto中的统一错误响应，所以不需要返回值
// 为了方便也附加到Handler上
func (h *UserHandler) respondError(c *gin.Context, err error) {
	switch {
	//已知错误，依次翻译成状态码
	case errors.Is(err, domain.ErrUsernameTaken):
		web.WriteError(c, http.StatusConflict, "用户名已被占用")
	case errors.Is(err, domain.ErrUserNotFound):
		web.WriteError(c, http.StatusNotFound, "未找到用户")
	case errors.Is(err, domain.ErrInvalidCredentials):
		web.WriteError(c, http.StatusUnauthorized, "用户名/密码错误")
	// 未知错误，对客户端隐藏细节，但是把具体错误写入日志中
	default:
		slog.Error("内部错误", "error", err)
		web.WriteError(c, http.StatusInternalServerError, "内部错误")
	}
}

// 新增RegisteredRoutes，把原来在路由绑定路径/挂载中间件的逻辑都放在handler中完成，路由只需调用函数，起到一个瘦身的作用
// 传入 分组对象 + handler对象 + 还有中间件，就像以前的路由中一样定义路径
func RegisteredRoutes(rg *gin.RouterGroup, h *UserHandler, auth gin.HandlerFunc, ratelimiter *web.RateLimiter) {
	rg.POST("/register", ratelimiter.AuthAttempt("user:register"), h.Register)
	rg.POST("/login", ratelimiter.AuthAttempt("user:login"), h.Login)
	// 下面是需要鉴权中间件的, 路由级中间件手动挂载
	rg.GET("/getme", auth, ratelimiter.UserRead("user:get_me"), h.GetMe)
	// 关注列表属于当前用户的私有关系数据，要求登录，并在静态路由之前注册以避开 /:id。
	rg.GET("/following", auth, ratelimiter.UserRead("user:following"), h.ListFollowing)
	// 视频对象只带作者ID，前端据此查询公开用户资料；该接口不要求登录。
	rg.GET("/:id", ratelimiter.PublicRead("user:profile"), h.GetByID)
}

// 注册，流程是 绑定->调service对应服务->返回响应，内部需要用到dto中的请求/响应体/统一错误响应
func (h *UserHandler) Register(c *gin.Context) {
	// 声明一个dto中的请求体坑位
	var req RegisteredRequest
	// gin调用ShouldBindJSON 一步完成「JSON 反序列化 + binding tag 校验」
	if err := c.ShouldBindBodyWithJSON(&req); err != nil {
		// 校验失败走400，同样调用dto中的统一错误响应，message部分手动调用err.Error()拼上去
		web.WriteError(c, http.StatusBadRequest, "请求无效:"+err.Error())
		return
	}
	// 绑定成功，准备一个model.User的坑位存放用户信息，准备调用service的服务
	var user *domain.User
	// 派生出一个超时上下文往下传
	ctx, cancel := context.WithTimeout(c, userRequestTimeut)
	defer cancel()
	// 调用service中的服务
	user, err := h.svc.Register(ctx, req.Username, req.Password)
	if err != nil {
		// 出错了，尝试翻译错误成状态码
		h.respondError(c, err)
		return
	}
	// 一切正常，返回响应，状态码使用201 Created，这里返回脱敏视图！！！不能返回model.User！
	c.JSON(http.StatusCreated, NewUserResponse(user))
}

// 登录
func (h *UserHandler) Login(c *gin.Context) {
	var req LoginRequest
	if err := c.ShouldBindBodyWithJSON(&req); err != nil {
		web.WriteError(c, http.StatusBadRequest, "请求无效:"+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(c, userRequestTimeut)
	defer cancel()
	tokenString, user, err := h.svc.Login(ctx, req.Username, req.Password)
	if err != nil {
		h.respondError(c, err)
		return
	}
	// 跟注册不同的地方，额外调用dto中定义的LoginResponse，还要返回签发的token
	c.JSON(http.StatusOK, LoginResponse{
		Token: tokenString,
		User:  NewUserResponse(user),
	})
}

// 返回当前登录用户，鉴权中间件中存下来的id派上用场了，但是不是直接取，而是调用中间件中的统一读取方法来取!
func (h *UserHandler) GetMe(c *gin.Context) {
	// 从请求中拿出中间件处理中塞进去的id
	id, ok := web.UserIDFrom(c)
	if !ok {
		// 说明请求没有经过鉴权中间件处理，防止路由里写错了，没有正确挂上鉴权中间件的情况
		web.WriteError(c, http.StatusUnauthorized, "需要鉴权后才可操作")
		return
	}
	ctx, cancel := context.WithTimeout(c, userRequestTimeut)
	defer cancel()
	// 调用service的服务
	user, err := h.svc.GetMe(ctx, id)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewUserResponse(user))
}

// GetByID按路径中的用户ID返回公开资料，复用脱敏响应体，不暴露密码哈希等内部字段。
func (h *UserHandler) GetByID(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		web.WriteError(c, http.StatusBadRequest, "用户ID不合法")
		return
	}

	ctx, cancel := context.WithTimeout(c, userRequestTimeut)
	defer cancel()
	user, err := h.svc.GetByID(ctx, id)
	if err != nil {
		h.respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, NewUserResponse(user))
}

// ListFollowing一次返回当前登录用户关注的所有用户公开资料，前端无需再逐个按 ID 查询。
func (h *UserHandler) ListFollowing(c *gin.Context) {
	userID, ok := web.UserIDFrom(c)
	if !ok {
		web.WriteError(c, http.StatusUnauthorized, "需要登录后操作")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), userRequestTimeut)
	defer cancel()
	users, err := h.svc.ListFollowing(ctx, userID)
	if err != nil {
		h.respondError(c, err)
		return
	}
	// 直接返回公开用户视图数组；空列表也编码为 []，避免前端区分 null 和数组。
	c.JSON(http.StatusOK, NewUserResponses(users))
}
