package logger

import (
	"log/slog"
	"os"
)

// 提供一个函数，谁调用谁就可以获得一个独立的logger对象(要返回指针哦)
// 可以传入参数决定新建的logger是人看的logger对象还是机器看的logger对象
// 可防止日志相互污染

func New(env string) *slog.Logger {
	// 日志级别 Info：Debug 级别的详细日志只在排查问题时才需要，默认不输出。
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if env == "dev" {
		// 人看的, 选TextHandler,输出键值对方便看
		// Handler(格式 + 输出目标 + 选项)→ 包成一个 Logger
		return slog.New(slog.NewTextHandler(os.Stdout, opts))
	} else {
		// 机器看的, 选NewJSONHandler,输出JSON方便机器解析
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
}
