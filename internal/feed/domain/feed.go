package domain

// 两种Feed流
// 1.关注流，实时查询用户的关注者发布的视频
// 2.Hot流，综合视频发布时间/点赞数/评论数/浏览量得到一个分数，按这个分数排序
// 3.Recommend流，基于用户已有行为做可解释推荐，一次会话内不重复

import (
	"context"
	"errors"
	"math"
	"time"
)

// 公共部分

// 领域错误
var ErrInvalidCursor = errors.New("invalid feed cursor")

// 只有转码和封面都完成的 ready 视频才能进入 Feed 流，避免前端拿到尚不可播放的视频。
var PublishedVideoStatuses = []string{"ready"}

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
	// 下面的字段由 application 在组装 Feed 响应时补齐，不直接映射数据库列。
	LikedByMe    *bool `gorm:"-"`
	LikeCount    int64 `gorm:"-"`
	CommentCount int64 `gorm:"-"`
	ViewCount    int64 `gorm:"-"`
}

// 下面是按关注流以及Hot流分开的各自的domain内容

//--关注流--
// 1.业务形状
// 就一个，上面定义好的FeedVideo

// 2.infra接口，只有一个方法，传入用户id，返回他关注的人的一页视频(FeedVideo形状)，是的这个也有游标分页
type FollowingFeedRepository interface {
	ListFollowing(ctx context.Context, followerID int64, cursor int64, limit int) ([]FeedVideo, error)
}

// FeedVideoEngagement 保存点赞和评论总数；关注流在取页时批量读取这两个值。
type FeedVideoEngagement struct {
	LikeCount    int64
	CommentCount int64
}

// FeedVideoStatsStore 提供批量统计和当前用户点赞状态查询，避免按视频逐条访问数据库。
type FeedVideoStatsStore interface {
	Engagement(ctx context.Context, videoIDs []int64) (map[int64]FeedVideoEngagement, error)
	LikedVideoIDs(ctx context.Context, userID int64, videoIDs []int64) (map[int64]struct{}, error)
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
// HotCandidateStats是热榜自己的候选视频形状，是刚从sql按时间窗口选出来的样子
type HotCandidateStats struct {
	VideoID     int64
	PublishedAt time.Time
	Likes       int64
	Comments    int64
}

// 用 HotCandidateStats 和 Redis 浏览量算分后形成此结构，并保留算分时的统计快照供 Feed 展示。
type HotRankingEntry struct {
	VideoID      int64
	Score        float64
	LikeCount    int64
	CommentCount int64
	ViewCount    int64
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

// （3）最终包含Hot流两种能力的接口，提供刷新榜单和拿热榜视频两个方法
type HotFeedRanking interface {
	// 刷新热榜，用一堆HotRankingEntry去替换掉Redis中的数据
	Rebuild(ctx context.Context, entries []HotRankingEntry) error
	// 拿热榜的全部视频，拿到的形状是HotRankingEntry
	Top(ctx context.Context) ([]HotRankingEntry, error)
}

// --Recommend流--
// 每个用户每次开屏生成一份个人榜单，以模拟抖音开屏推荐视频，可以一直往下刷
// 推荐信号来自MySQL，榜单本身放在Redis里，这样翻页时不需要重算分
// MySQL里的候选和信号读取合并成一个RecommendFeedStore；浏览量来自Redis，仍然单独一个端口。

// 推荐分计算方法，根据视频所属发布者跟当前用户的联系得到一个分数
// 关注作者加30，点赞过作者加12，评论过作者加8，互动热度用log2压缩且封顶30，24小时内的新内容从10分线性衰减到0
func RecommendScore(candidate RecommendCandidateStats, views int64, interest ViewerInterest, now time.Time) RecommendationEntry {
	score := 0.0
	reasons := make([]string, 0, 5)

	// 尝试从ViewerInterest的三个集合中，根据候选视频中的发布者id去取
	// 如果命中了，说明这个视频的发布者跟当前用户的兴趣行为有交叉，给总分加上对应的分数
	// 1.用户关注了这个视频的发布者
	if _, ok := interest.FollowedAuthorIDs[candidate.UserID]; ok {
		score += 30
		reasons = append(reasons, "followed_author")
	}
	// 2.用户曾经点赞过这个视频的发布者的视频
	if _, ok := interest.LikedAuthorIDs[candidate.UserID]; ok {
		score += 12
		reasons = append(reasons, "liked_author")
	}
	// 3.用户曾经在这个视频发布者的视频下发表过评论
	if _, ok := interest.CommentedAuthorIDs[candidate.UserID]; ok {
		score += 8
		reasons = append(reasons, "commented_author")
	}

	// log2压缩互动量，互动越多分数越高，但爆款不能无限霸榜
	// 互动指浏览量 + 总的点赞数 + 总的评论数，把它们打包计算一个分数
	engagement := log2(1+float64(views)) +
		2*log2(1+float64(candidate.Likes)) +
		3*log2(1+float64(candidate.Comments))
	if engagement > 30 {
		engagement = 30
	}
	score += engagement
	if engagement > 0 {
		reasons = append(reasons, "engagement")
	}

	// 24小时内从10分线性降到0；超过一天后新鲜度不再参与加分。
	ageHours := now.Sub(candidate.PublishedAt).Hours()
	if ageHours < 0 {
		ageHours = 0
	}
	if ageHours < 24 {
		fresh := 10 * (1 - ageHours/24)
		score += fresh
		reasons = append(reasons, "fresh_content")
	}

	return RecommendationEntry{
		VideoID:      candidate.VideoID,
		Score:        score,
		Reasons:      reasons,
		LikeCount:    candidate.Likes,
		CommentCount: candidate.Comments,
		ViewCount:    views,
	}
}

// log2是math.Log2的小包装，让公式读起来更像业务规则
func log2(value float64) float64 {
	return math.Log2(value)
}

// 1.业务形状，跟Hot流其实一模一样，MySQL候选 -> 算分+打包推荐理由得到Redis入口 -> 回源视频得到最终Item
// 比Hot流多一个ViewerInterest，用在从候选视频到Redis入口之间，从数据库读取用户感兴趣的作者id集合
type RecommendCandidateStats struct {
	VideoID int64
	// 作者ID，推荐流需要用它匹配“我关注/点赞过/评论过哪个作者”
	UserID      int64
	PublishedAt time.Time
	Likes       int64
	Comments    int64
}

// ViewerInterest把当前用户的行为信号压缩成作者ID集合
type ViewerInterest struct {
	// 用户关注的作者id集合
	FollowedAuthorIDs map[int64]struct{}
	// 用户点赞过的视频的作者id集合
	LikedAuthorIDs map[int64]struct{}
	// 用户评论过的视频的作者id集合
	CommentedAuthorIDs map[int64]struct{}
}

// RecommendationEntry 保存推荐排名、可读理由和计算该排名时的互动统计快照。
// Reasons 会透给前端，用来演示“这条视频为什么被推荐”，不做黑盒推荐。
type RecommendationEntry struct {
	VideoID      int64
	Score        float64
	Reasons      []string
	LikeCount    int64
	CommentCount int64
	ViewCount    int64
}

// RecommendationItem是推荐流最终的一条展示事实。
type RecommendationItem struct {
	Video   FeedVideo
	Score   float64
	Reasons []string
}

// 2.接口（跟Hot流一样，也是三个）
// RecommendationViewCounter是推荐流自己的从Redis中读取浏览量的接口
type RecommendationViewCounter interface {
	ViewCounts(ctx context.Context, videoIDs []int64) (map[int64]int64, error)
}

// RecommendFeedStore打包推荐流涉及数据库的全部读取能力：
// 1.RecentPublished读取候选池
// 2.ViewerInterest读取关注/点赞/评论兴趣信号
// 3.VideosByIDs把会话榜里的视频ID回源成展示视频
type RecommendFeedStore interface {
	RecentPublished(ctx context.Context, since time.Time, limit int) ([]RecommendCandidateStats, error)
	ViewerInterest(ctx context.Context, viewerID int64) (ViewerInterest, error)
	VideosByIDs(ctx context.Context, ids []int64) ([]FeedVideo, error)
}

// RecommendationSessionRanking维护一次推荐会话的个人榜单
// Reset负责第一次写入，Page负责后续翻页，ZSet的member不重复，正好保证会话内不重复。
type RecommendationSessionRanking interface {
	Reset(ctx context.Context, userID int64, sessionID string, entries []RecommendationEntry) error
	Page(ctx context.Context, userID int64, sessionID string, offset int64, limit int) ([]RecommendationEntry, bool, error)
}
