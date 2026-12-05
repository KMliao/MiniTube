package domain

// Feed 包含关注流、收藏流、热榜和个性化推荐四种视频流。

import (
	"context"
	"errors"
	"math"
	"time"
)

// ErrInvalidCursor 表示 Feed 分页游标格式或内容不合法。
var ErrInvalidCursor = errors.New("invalid feed cursor")

// PublishedVideoStatuses 限定可进入 Feed 的视频状态；ready 表示转码和封面产物均可用。
var PublishedVideoStatuses = []string{"ready"}

// FeedVideo 是 Feed 流共用的视频展示信息。
type FeedVideo struct {
	ID          int64     `gorm:"column:id"`
	UserID      int64     `gorm:"column:user_id"`
	Title       string    `gorm:"column:title"`
	Description string    `gorm:"column:description"`
	Status      string    `gorm:"column:status"`
	CreatedAt   time.Time `gorm:"column:created_at"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
	// FavoriteID 只用于收藏列表的游标，不是对外字段。
	FavoriteID int64 `gorm:"column:favorite_id"`
	// 以下字段由 application 根据共享统计能力或榜单快照补齐，不映射数据库列。
	LikedByMe     bool  `gorm:"-"`
	FavoritedByMe bool  `gorm:"-"`
	LikeCount     int64 `gorm:"-"`
	FavoriteCount int64 `gorm:"-"`
	CommentCount  int64 `gorm:"-"`
	ViewCount     int64 `gorm:"-"`
}

// FeedVideoEngagement 保存单个视频的当前互动总数，供 Feed 展示共用。
type FeedVideoEngagement struct {
	LikeCount     int64
	FavoriteCount int64
	CommentCount  int64
}

// FeedVideoStatsStore 统一批量读取当前统计、浏览量和当前用户的点赞/收藏状态。
// 实现方只读读模型表；关系表仍用于用户维度状态和统计对账。
type FeedVideoStatsStore interface {
	EngagementCounts(ctx context.Context, videoIDs []int64) (map[int64]FeedVideoEngagement, error)
	ViewCounts(ctx context.Context, videoIDs []int64) (map[int64]int64, error)
	LikedVideoIDs(ctx context.Context, userID int64, videoIDs []int64) (map[int64]struct{}, error)
	FavoritedVideoIDs(ctx context.Context, userID int64, videoIDs []int64) (map[int64]struct{}, error)
}

// FollowingFeedRepository 按视频 ID 游标读取当前用户关注对象发布的视频。
type FollowingFeedRepository interface {
	ListFollowing(ctx context.Context, followerID int64, cursor int64, limit int) ([]FeedVideo, error)
}

// FavoriteFeedRepository 按收藏关系 ID 游标读取当前用户收藏的 ready 视频。
// 游标使用 video_favorites.id，而不是 video.id，因为收藏时间与视频发布时间无关。
type FavoriteFeedRepository interface {
	ListFavorites(ctx context.Context, userID int64, cursor int64, limit int) ([]FeedVideo, error)
}

// HotBoard 是热榜的三种产品形态。
// realtime 是滚动窗口；daily/weekly 是固定自然周期。
type HotBoard string

const (
	HotBoardRealtime HotBoard = "realtime"
	HotBoardDaily    HotBoard = "daily"
	HotBoardWeekly   HotBoard = "weekly"
)

// HotCandidate 是按时间窗口选出的候选视频及窗口内互动总量。
type HotCandidate struct {
	VideoID       int64
	PublishedAt   time.Time
	LikeCount     int64
	FavoriteCount int64
	CommentCount  int64
	ViewCount     int64
}

// HotRankingEntry 保存热榜分数及算分时读取的互动快照，供展示保持计数口径一致。
type HotRankingEntry struct {
	VideoID       int64
	Score         float64
	LikeCount     int64
	FavoriteCount int64
	CommentCount  int64
	ViewCount     int64
}

// HotItem 是回填视频资料后的热榜展示项。
type HotItem struct {
	Video FeedVideo
	Score float64
}

// HotFeedRepository 聚合热榜候选查询、排名快照读写和视频回填能力。
type HotFeedRepository interface {
	// ListPublishedCandidates 用于滚动热榜：按发布时间筛选候选，同时读取统计窗口内的互动。
	ListPublishedCandidates(ctx context.Context, publishedSince time.Time, statStartDate, statEndDate string, limit int) ([]HotCandidate, error)
	// ListEngagedCandidates 用于自然日/自然周榜：候选是周期内产生过互动的 ready 视频。
	ListEngagedCandidates(ctx context.Context, statStartDate, statEndDate string, limit int) ([]HotCandidate, error)
	// Rebuild 用本次计算结果替换指定榜单。
	Rebuild(ctx context.Context, board string, entries []HotRankingEntry) error
	// Top 读取指定榜单。
	Top(ctx context.Context, board string) ([]HotRankingEntry, error)
	VideosByIDs(ctx context.Context, ids []int64) ([]FeedVideo, error)
}

// HotPoints 是热榜的基础权重：浏览 1、点赞 2、收藏 3、评论 5。
// 收藏比点赞更重，因为它代表用户希望之后再次消费。
func HotPoints(views, likes, favorites, comments int64) float64 {
	return float64(views) + 2*float64(likes) + 3*float64(favorites) + 5*float64(comments)
}

// HotScore 用于滚动热榜：浏览、点赞、收藏、评论的加权总量除以内容年龄的 1.5 次方，
// 让新内容有追赶机会。
func HotScore(views, likes, favorites, comments int64, publishedAt, now time.Time) float64 {
	ageHours := now.Sub(publishedAt).Hours()
	if ageHours < 0 {
		ageHours = 0
	}
	return HotPoints(views, likes, favorites, comments) / math.Pow(ageHours+2, 1.5)
}

// HotPeriodScore 用于日榜/周榜：周期本身就是公平窗口，不再叠加年龄衰减。
func HotPeriodScore(views, likes, favorites, comments int64) float64 {
	return HotPoints(views, likes, favorites, comments)
}

// RecommendScore 根据候选作者、互动数据、用户作者兴趣集合和发布时间计算推荐分数。
// 关注作者加 30 分、点赞过作者加 12 分、收藏过作者加 10 分、评论过作者加 8 分；
// 互动分最高 30 分，新内容加分在 24 小时内由 10 分线性衰减至 0。
func RecommendScore(authorID int64, views, likes, favorites, comments int64, interest ViewerAuthorInterestSets, publishedAt, now time.Time) float64 {
	score := 0.0

	if _, ok := interest.FollowedAuthorIDs[authorID]; ok {
		score += 30
	}
	if _, ok := interest.LikedAuthorIDs[authorID]; ok {
		score += 12
	}
	if _, ok := interest.FavoritedAuthorIDs[authorID]; ok {
		score += 10
	}
	if _, ok := interest.CommentedAuthorIDs[authorID]; ok {
		score += 8
	}

	// 收藏是更强的主动信号，因此比对点赞多一档权重。
	engagementScore := log2(1+float64(views)) +
		2*log2(1+float64(likes)) +
		3*log2(1+float64(comments)) +
		3*log2(1+float64(favorites))
	if engagementScore > 30 {
		engagementScore = 30
	}
	score += engagementScore

	ageHours := now.Sub(publishedAt).Hours()
	if ageHours < 0 {
		ageHours = 0
	}
	if ageHours < 24 {
		score += 10 * (1 - ageHours/24)
	}

	return score
}

func log2(value float64) float64 {
	return math.Log2(value)
}

// RecommendCandidate 保存推荐候选的基础信息；互动计数由统计读模型批量补齐。
type RecommendCandidate struct {
	VideoID int64
	UserID  int64
	// PublishedAt 使用 videos.published_at，缺失时回退 created_at。
	PublishedAt time.Time
}

// ViewerAuthorInterestSets 按关注、点赞、收藏和评论行为保存当前用户感兴趣的作者 ID 集合。
type ViewerAuthorInterestSets struct {
	FollowedAuthorIDs  map[int64]struct{}
	LikedAuthorIDs     map[int64]struct{}
	FavoritedAuthorIDs map[int64]struct{}
	CommentedAuthorIDs map[int64]struct{}
}

// RecommendationEntry 保存推荐排名、可读理由和计算该排名时的互动统计快照。
type RecommendationEntry struct {
	VideoID       int64
	Score         float64
	Reasons       []string
	LikeCount     int64
	FavoriteCount int64
	CommentCount  int64
	ViewCount     int64
}

// RecommendationItem 是推荐流最终展示的视频、分数和推荐理由。
type RecommendationItem struct {
	Video   FeedVideo
	Score   float64
	Reasons []string
}

// RecommendFeedRepository 聚合推荐候选、用户兴趣、会话榜读写和视频回填能力。
type RecommendFeedRepository interface {
	RecentPublished(ctx context.Context, since time.Time, limit int) ([]RecommendCandidate, error)
	AuthorInterestSets(ctx context.Context, viewerID int64) (ViewerAuthorInterestSets, error)
	VideosByIDs(ctx context.Context, ids []int64) ([]FeedVideo, error)
	// Reset 用本次计算结果替换指定会话榜单。
	Reset(ctx context.Context, userID int64, sessionID string, entries []RecommendationEntry) error
	// Page 按偏移量读取一页，并返回后面是否还有榜单条目。
	Page(ctx context.Context, userID int64, sessionID string, offset int64, limit int) ([]RecommendationEntry, bool, error)
}
