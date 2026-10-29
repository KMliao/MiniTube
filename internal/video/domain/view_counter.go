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
	// 浏览量+1，天然原子，没有并发问题
	IncrView(ctx context.Context, videoID int64) error
}
