// 视频浏览量的domain，用redis持久存储实现，而点赞和评论用sql实现
// 依托redis中的ZSet数据结构实现，即有序集合
// 是这个样子的：key -> 多个 member，每个 member 都有一个 score
// 像一个小榜单，Key索引榜单，member对应视频，每个member一个分数
// key: videos:views
// member    score
// --------  -----
// "3"       12
// "7"       5
// "9"       1
// ZSet 会自动按 score 排序
// 你可以按分数从高到低取前 N 个
package domain

import "context"

// 视频浏览量的读写接口
type ViewCounter interface {
	// IncrView 按调用增加一次浏览量，供未携带播放会话 ID 的旧客户端兼容使用。
	IncrView(ctx context.Context, videoID int64) error
	// IncrViewOnce 按视频和播放会话 ID 幂等增加浏览量；同一会话重试时不重复计数。
	IncrViewOnce(ctx context.Context, videoID int64, playbackSessionID string) error
}
