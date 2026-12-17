// 视频浏览量的领域接口。
// 浏览量最终写入 MySQL 的 video_stats 当前统计读模型，供 Feed 和实时热榜批量读取。
package domain

import "context"

// ViewCounter 记录一次成功签发的播放请求。
type ViewCounter interface {
	IncrView(ctx context.Context, videoID int64) error
}
