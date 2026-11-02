package domain

// Feed 包含关注流、热榜和个性化推荐三种视频流。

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

// FeedVideo 是三种 Feed 流共用的视频展示信息。
type FeedVideo struct {
	ID          int64     `gorm:"column:id"`
	UserID      int64     `gorm:"column:user_id"`
	Title       string    `gorm:"column:title"`
	Description string    `gorm:"column:description"`
	Status      string    `gorm:"column:status"`
	CreatedAt   time.Time `gorm:"column:created_at"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
	// 以下字段由 application 根据共享统计能力或榜单快照补齐，不映射数据库列。
	LikedByMe    bool  `gorm:"-"`
	LikeCount    int64 `gorm:"-"`
	CommentCount int64 `gorm:"-"`
	ViewCount    int64 `gorm:"-"`
}

// FeedVideoEngagement 保存单个视频的点赞数和评论数，供三种 Feed 流共用。
type FeedVideoEngagement struct {
	LikeCount    int64
	CommentCount int64
}

// FeedVideoStatsStore 为三种 Feed 流统一批量读取 MySQL 互动统计、点赞关系和 Redis 浏览量。
type FeedVideoStatsStore interface {
	EngagementCounts(ctx context.Context, videoIDs []int64) (map[int64]FeedVideoEngagement, error)
	LikedVideoIDs(ctx context.Context, userID int64, videoIDs []int64) (map[int64]struct{}, error)
	ViewCounts(ctx context.Context, videoIDs []int64) (map[int64]int64, error)
}

// FollowingFeedRepository 按游标分页读取当前用户关注对象发布的视频。
type FollowingFeedRepository interface {
	ListFollowing(ctx context.Context, followerID int64, cursor int64, limit int) ([]FeedVideo, error)
}

// HotScore 根据浏览、点赞、评论和内容年龄计算热榜分数。
// points = 1*浏览 + 2*点赞 + 5*评论；score = points / (内容小时龄 + 2)^1.5。
func HotScore(views, likes, comments int64, publishedAt, now time.Time) float64 {
	points := float64(views) + 2*float64(likes) + 5*float64(comments)

	ageHours := now.Sub(publishedAt).Hours()
	if ageHours < 0 {
		ageHours = 0
	}

	return points / math.Pow(ageHours+2, 1.5)
}

// HotCandidate 是热榜按时间窗口筛选出的基础候选信息；互动计数由共享统计仓储批量补齐。
type HotCandidate struct {
	VideoID     int64
	PublishedAt time.Time
}

// HotRankingEntry 保存热榜分数及算分时读取的互动快照，供热榜展示保持计数口径一致。
type HotRankingEntry struct {
	VideoID      int64
	Score        float64
	LikeCount    int64
	CommentCount int64
	ViewCount    int64
}

// HotItem 是回填视频资料后的热榜展示项。
type HotItem struct {
	Video FeedVideo
	Score float64
}

// HotFeedRepository 聚合热榜候选查询、排名快照读写和视频回填能力。
type HotFeedRepository interface {
	RecentPublished(ctx context.Context, since time.Time, limit int) ([]HotCandidate, error)
	Rebuild(ctx context.Context, entries []HotRankingEntry) error
	Top(ctx context.Context) ([]HotRankingEntry, error)
	VideosByIDs(ctx context.Context, ids []int64) ([]FeedVideo, error)
}

// 推荐流按用户行为和候选视频快照生成个人榜单，并在同一会话内保持排序不变。

// RecommendScore 根据作者兴趣、视频互动快照和发布时间计算推荐分数及可解释理由。
// 关注作者加 30 分、点赞过作者加 12 分、评论过作者加 8 分；互动分最高 30 分，新内容加分在 24 小时内由 10 分线性衰减至 0。
func RecommendScore(candidate RecommendCandidate, views int64, engagement FeedVideoEngagement, interest ViewerInterest, now time.Time) RecommendationEntry {
	score := 0.0
	reasons := make([]string, 0, 5)

	// 1. 根据用户与候选作者的关系累加兴趣分，并记录命中的推荐理由。
	if _, ok := interest.FollowedAuthorIDs[candidate.UserID]; ok {
		score += 30
		reasons = append(reasons, "followed_author")
	}
	if _, ok := interest.LikedAuthorIDs[candidate.UserID]; ok {
		score += 12
		reasons = append(reasons, "liked_author")
	}
	if _, ok := interest.CommentedAuthorIDs[candidate.UserID]; ok {
		score += 8
		reasons = append(reasons, "commented_author")
	}

	// 2. 对浏览、点赞和评论计数做 log2 压缩，限制互动热度最高 30 分。
	engagementScore := log2(1+float64(views)) +
		2*log2(1+float64(engagement.LikeCount)) +
		3*log2(1+float64(engagement.CommentCount))
	if engagementScore > 30 {
		engagementScore = 30
	}
	score += engagementScore
	if engagementScore > 0 {
		reasons = append(reasons, "engagement")
	}

	// 3. 内容在发布后 24 小时内获得新鲜度加分，之后不再加分。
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
		LikeCount:    engagement.LikeCount,
		CommentCount: engagement.CommentCount,
		ViewCount:    views,
	}
}

// log2 让推荐公式直接使用业务中常见的对数写法。
func log2(value float64) float64 {
	return math.Log2(value)
}

// RecommendCandidate 保存推荐候选的基础信息；互动计数由共享统计仓储批量补齐。
type RecommendCandidate struct {
	VideoID int64
	// UserID 用于匹配当前用户关注、点赞或评论过的作者。
	UserID      int64
	PublishedAt time.Time
}

// ViewerInterest 将当前用户的关注、点赞和评论行为汇总为作者 ID 集合。
type ViewerInterest struct {
	// FollowedAuthorIDs 是用户关注的作者 ID 集合。
	FollowedAuthorIDs map[int64]struct{}
	// LikedAuthorIDs 是用户点赞过其视频的作者 ID 集合。
	LikedAuthorIDs map[int64]struct{}
	// CommentedAuthorIDs 是用户评论过其视频的作者 ID 集合。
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

// RecommendationItem 是推荐流最终展示的视频、分数和推荐理由。
type RecommendationItem struct {
	Video   FeedVideo
	Score   float64
	Reasons []string
}

// RecommendFeedRepository 聚合推荐候选、用户兴趣、会话榜读写和视频回填能力。
type RecommendFeedRepository interface {
	RecentPublished(ctx context.Context, since time.Time, limit int) ([]RecommendCandidate, error)
	ViewerInterest(ctx context.Context, viewerID int64) (ViewerInterest, error)
	VideosByIDs(ctx context.Context, ids []int64) ([]FeedVideo, error)
	// Reset 用本次计算结果替换指定会话榜单。
	Reset(ctx context.Context, userID int64, sessionID string, entries []RecommendationEntry) error
	// Page 按偏移量读取一页，并返回后面是否还有榜单条目。
	Page(ctx context.Context, userID int64, sessionID string, offset int64, limit int) ([]RecommendationEntry, bool, error)
}
