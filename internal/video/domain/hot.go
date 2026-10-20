// 定义hot视频的domain
// 依托redis中的ZSet数据结构实现，即有序集合
// 是这个样子的：key -> 多个 member，每个 member 都有一个 score
// 像一个小榜单，Key索引榜单，member对应视频，每个member一个分数
// key: hot:videos
// member    score
// --------  -----
// "3"       12
// "7"       5
// "9"       1
// ZSet 会自动按 score 排序
// 你可以按分数从高到低取前 N 个
package domain

import "context"

// 热门榜单的读写接口
type HotVideoIndex interface {
	// 浏览量+1，天然原子，没有并发问题
	IncrView(ctx context.Context, videoID int64) error
	// 按分数降序返回浏览量最高的前n个视频ID。
	Top(ctx context.Context, n int) ([]int64, error)
}