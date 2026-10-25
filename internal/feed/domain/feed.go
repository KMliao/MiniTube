package domain

// 两种Feed流
// 1.关注流，实时查询用户的关注者发布的视频
// 2.Hot流，综合视频发布时间/点赞数/评论数/浏览量得到一个分数，按这个分数排序

import (
	"context"
	"errors"
	"math"
	"time"
)

// 公共部分

// 领域错误
var ErrInvalidCursor = errors.New("invalid feed cursor")

// 哪些状态的视频能进入Feed流 
var PublishedVideoStatuses = []string{"uploaded", "processing", "ready"}

// 每一个Feed流中的视频对外的展示
// 关注流直接就是这个展示，丢给HTTP包装响应
// hot流要再加一个分数，包一个新的形状
type FeedVideo struct {
	ID          int64     `gorm:"column:id"`
	UserID      int64     `gorm:"column:user_id"`
	Title       string    `gorm:"column:title"`
	Description string    `gorm:"column:description"`
	Status      string    `gorm:"column:status"`
	CreatedAt   time.Time `gorm:"column:created_at"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
}


// 下面是按关注流以及Hot流分开的各自的domain内容

//--关注流-- 
// 1.业务形状
// 就一个，上面定义好的FeedVideo

// 2.infra接口，只有一个方法，传入用户id，返回他关注的人的一页视频(FeedVideo形状)，是的这个也有游标分页
type FollowingFeedRepository interface {
	ListFollowing(ctx context.Context, followerID int64, cursor int64, limit int) ([]FeedVideo, error)
}

// --Hot流--
// Hot分两条路径，读热榜和定时刷新热榜
// 这是Hot分数计算方法
// points = 1*浏览 + 2*点赞 + 5*评论
// score  = points / (内容小时龄 + 2)^1.5
// 分子：互动成本越高，权重越大，分母：越旧的内容分数越低
// 分母中的+2的作用是让刚发布的内容不会因为年龄接近0而得到超高分数
func HotScore(views, likes, comments int64, publishedAt, now time.Time) float64 {
	points := float64(views) + 2*float64(likes) + 5*float64(comments)

	ageHours := now.Sub(publishedAt).Hours()
	if ageHours < 0 {
		ageHours = 0
	}

	return points / math.Pow(ageHours+2, 1.5)
}
// 下面的东西是读路径和刷新路径都会用的，准确地说，主要是刷新路径的东西，然后读路径只需要使用一部分刷新路径的能力即可
// 1.业务形状（一层一层往下包装的顺序是HotCandidateStats -> HotRankingEntry -> HotItem）
// 这是从MySQL中按最近的一个时间窗口（比如七天）取出来热榜视频候选形状，包含了视频的id + 点赞数/评论数/发布时间，还没有浏览量
type HotCandidateStats struct {
	VideoID int64
	PublishedAt time.Time
	Likes    int64
	Comments int64
}

// 用HotCandidateStats中的东西+redis读取video层中定义的ZSet里的浏览量，算了分数就变成这个形状
// 注意，读取浏览量这个操作不算外部业务要提供的能力，直接在Feed层中写一个infra来提供
// 它代表Redis中ZSet一个元素的样子，VideoID是member，Score是分数
type HotRankingEntry struct {
	VideoID int64
	Score   float64
}

// HotRankingEntry再进一步，用VideoID从数据库中拿出视频转成FeedVideo形状得到HotItem
// 这个就是最终呈现给HTTP层的东西了，由HTTP再包装成响应
type HotItem struct {
	Video FeedVideo
	Score float64
}


// 2.infra接口, 三个
// (1)提供数据库相关读取服务，内部提供：
// 1.按时间窗口拿限定数量的热榜候选视频
// 2.批量将视频id回源成视频详情.打包成FeedVideo形状返回
type HotFeedStore interface {
	RecentPublished(ctx context.Context, since time.Time, limit int) ([]HotCandidateStats, error)
	VideosByIDs(ctx context.Context, ids []int64) ([]FeedVideo, error)
}

// (2)提供热榜刷新需要的浏览量(用Redis)，以哈希表的形式提供，一个视频id提供一个浏览量，在M06引入Redis中的时候，签发临时视频播放URL方法会实时积累浏览量
// 拿到浏览量后，会结合数据算分数，打包成HotRankingEntry形状，但是这不是这个方法要做的
// 这个方法只负责提供哈希表，application里负责调用算分方法和形状打包
type HotViewCounter interface {
	ViewCounts(ctx context.Context, videoIDs []int64) (map[int64]int64, error)
}

// （3）最终包含Hot流两条路径的接口，提供刷新榜单和拿热榜视频两个方法
type HotFeedRanking interface {
	// 刷新热榜，用一堆HotRankingEntry去替换掉Redis中的数据
	Rebuild(ctx context.Context, entries []HotRankingEntry) error
	// 拿热榜的全部视频，拿到的形状是HotRankingEntry
	Top(ctx context.Context) ([]HotRankingEntry, error)
}