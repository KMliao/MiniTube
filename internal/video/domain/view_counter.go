// 视频浏览量的领域接口。
// 浏览量最终写入 MySQL 的 video_stats / video_daily_stats 读模型，
// 这样榜单可以按自然日聚合，Redis 只作为缓存和旧数据迁移来源。
package domain

import "context"

// ViewCounter 记录一次成功签发的播放请求。
type ViewCounter interface {
	IncrView(ctx context.Context, videoID int64) error
}
