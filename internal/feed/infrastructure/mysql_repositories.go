package infrastructure

import (
	"MiniTube/internal/feed/domain"
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// 涉及访问“关系数据库”的domain接口全部放在这个infra里面实现
// 具体来说包含：
// 1.关注流的读路径(对应FollowingFeedRepository接口)
// 2.Hot流的读路径(HotFeedStore)，读取候选视频 + 按视频id回源FeedVideo
// 3.Recommend流的数据库读取(RecommendFeedStore)，包含候选、回源和兴趣信号

// 1.关注流读路径，实现FollowingFeedRepository接口
type FollowingFeedRepository struct {
	db *gorm.DB
}

func NewFollowingFeedRepository(db *gorm.DB) *FollowingFeedRepository {
	return &FollowingFeedRepository{db: db}
}

// 接口方法实现，传入用户id，返回他关注的人最近发的一页视频，且包装成FeedVideo形状
// 相当于游标分页又拼了几个查询条件
func (r *FollowingFeedRepository) ListFollowing(ctx context.Context, followerID int64, cursor int64, limit int) ([]domain.FeedVideo, error) {
	// 知识补充，SQL查询语句的顺序是这样的，拼gorm查询时最好也按照这个顺序：
	// Table(...).
	// Select(...).
	// Joins(...).
	// Where(...).
	// Group(...).
	// Having(...).
	// Order(...).
	// Limit(...)
	// 思路：用到两个表，关注表(follows, SQL中取别名叫f)和视频表(videos，SQL中取别名叫v)
	// 1.把两个表做一个JOIN，条件是v.user_id = f.followee_id，得到一个中间结果（注意，对另一个表的改名只能在这个JOIN里做）
	// 它里面有所有被关注者发的视频，只要有一个粉丝就算被关注者，并且每一行中包含了两个表中的所有字段，此时后续Where条件变成对这个中间结果进行进一步的过滤
	// 2.根据用户id（follower_id）去过滤这个中间结果，只保留了被用户关注的人的视频，其他都丢掉
	// 3.再过滤一下视频状态，发布状态才能拿
	// 4.最后进入游标分页逻辑，按视频id降序排序，根据cursor判断是不是第一页来决定要不要拼id过滤，取limit+1条视频
	// 先准备好需要的形状，一口气直接从数据库中查出需要的字段塞进去
	var videos []domain.FeedVideo
	q := r.db.WithContext(ctx).
		Table("videos AS v").
		Select("v.id, v.user_id, v.title, v.description, v.status, v.created_at, v.updated_at").
		Joins("JOIN follows AS f ON v.user_id = f.followee_id").
		Where("f.follower_id = ?", followerID).
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Order("v.id DESC").
		Limit(limit + 1)
	if cursor > 0 {
		q = q.Where("v.id < ?", cursor)
	}
	if err := q.Scan(&videos).Error; err != nil {
		return nil, fmt.Errorf("获取用户%d的关注流视频: %w", followerID, err)
	}
	return videos, nil
}

// 2.Hot流，实现HotFeedStore接口
type HotFeedStore struct {
	db *gorm.DB
}

func NewHotFeedStore(db *gorm.DB) *HotFeedStore {
	return &HotFeedStore{db: db}
}

// 接口方法实现
// 提供热榜候选视频，它读取数据库，按发布时间筛选最近的视频(比如七天内),并且查询点赞数/评论数,打包成HotCandidateStats形状
func (r *HotFeedStore) RecentPublished(ctx context.Context, since time.Time, limit int) ([]domain.HotCandidateStats, error) {
	// 准备坑位
	var stats []domain.HotCandidateStats
	// 读取数据库拿视频，并用子查询统计每个视频的点赞总数和评论总数
	// 关键点：
	// 1.SELECT里面涉及子查询时通常会换行，让它美观点，此时需要用``包住整个字符串，不要用""
	// 注意给子查询的结果改名需要写在子查询那个大括号的外面，比如(SELECT COUNT(*) FROM video_likes AS l WHERE l.video_id = v.id) AS likes
	// 2.Select中选中的字段要根据目标结构体的字段名改名，比如直接v.id就不行，因为结构体里是VideoID，所以要v.id AS video_id
	// 3.Scan和Find都可以扫描多行数据
	err := r.db.WithContext(ctx).
		Table("videos AS v").
		Select(`v.id AS video_id,
				v.created_at AS published_at,
			   (SELECT COUNT(*) FROM video_likes AS l WHERE l.video_id = v.id) AS likes,
			   (SELECT COUNT(*) FROM comments AS c WHERE c.video_id = v.id) AS comments`).
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Where("v.created_at >= ?", since).
		Order("v.id DESC").
		Limit(limit).
		Scan(&stats).Error
	if err != nil {
		return nil, fmt.Errorf("Hot流列出最近发布的视频: %w", err)
	}
	return stats, nil
}

// 接口方法实现
// 按id从数据库中拿出视频转成FeedVideo形状
// 用于实现从包含id和分数的HotRankingEntry到最终的包含FeedVideo和分数的HotItem形状包装的过程，不是直接就包装成HotItem了
func (r *HotFeedStore) VideosByIDs(ctx context.Context, ids []int64) ([]domain.FeedVideo, error) {
	// 对视频id切片做个校验
	if len(ids) == 0 {
		return nil, nil
	}
	// 准备坑位
	var videos []domain.FeedVideo
	// 不用遍历ids，可以直接 id IN ids 一次性拿多行结果
	err := r.db.WithContext(ctx).
		Table("videos AS v").
		Select("v.id, v.user_id, v.title, v.description, v.status, v.created_at, v.updated_at").
		Where("v.id IN ?", ids).
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Scan(&videos).Error
	if err != nil {
		return nil, fmt.Errorf("Hot流将视频id映射为FeedVideo: %w", err)
	}
	return videos, nil
}

// 3.Recommend流数据库读取，实现RecommendFeedStore接口
// 当前SQL和HotFeedStore很像，但类型、返回形状和domain端口都独立
// 这样以后推荐流可以换候选窗口、打标逻辑或回源规则，而不会顺手改坏Hot流。
type RecommendFeedStore struct {
	db *gorm.DB
}

func NewRecommendFeedStore(db *gorm.DB) *RecommendFeedStore {
	return &RecommendFeedStore{db: db}
}

// RecentPublished读取推荐候选池。
// Recommend比Hot更依赖作者ID，所以SELECT中多一个v.user_id AS user_id
// 因为推荐流需要知道候选视频是谁发的，这样才能候选视频是否命中了用户的三种兴趣行为，从而计算分数
func (r *RecommendFeedStore) RecentPublished(ctx context.Context, since time.Time, limit int) ([]domain.RecommendCandidateStats, error) {
	// 准备推荐候选的坑位
	var stats []domain.RecommendCandidateStats

	// 和Hot流一样，用子查询统计点赞数/评论数；区别是这里明确扫描作者ID。
	err := r.db.WithContext(ctx).
		Table("videos AS v").
		Select(`v.id AS video_id,
				v.user_id AS user_id,
				v.created_at AS published_at,
			   (SELECT COUNT(*) FROM video_likes AS l WHERE l.video_id = v.id) AS likes,
			   (SELECT COUNT(*) FROM comments AS c WHERE c.video_id = v.id) AS comments`).
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Where("v.created_at >= ?", since).
		Order("v.id DESC").
		Limit(limit).
		Scan(&stats).Error
	if err != nil {
		return nil, fmt.Errorf("推荐流列出最近发布的视频: %w", err)
	}
	return stats, nil
}

// VideosByIDs把推荐会话ZSet里的视频ID批量回源成FeedVideo
func (r *RecommendFeedStore) VideosByIDs(ctx context.Context, ids []int64) ([]domain.FeedVideo, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	var videos []domain.FeedVideo
	err := r.db.WithContext(ctx).
		Table("videos AS v").
		Select("v.id, v.user_id, v.title, v.description, v.status, v.created_at, v.updated_at").
		Where("v.id IN ?", ids).
		Where("v.status IN ?", domain.PublishedVideoStatuses).
		Scan(&videos).Error
	if err != nil {
		return nil, fmt.Errorf("推荐流将视频id映射为FeedVideo: %w", err)
	}
	return videos, nil
}

// ViewerInterest把三种原始行为都压缩成“作者ID集合”。
// 之所以存作者而不是视频ID，是为了让推荐公式只解释“你对谁感兴趣”，
// 也能让一个作者的多条视频共享同一类兴趣信号。
func (r *RecommendFeedStore) ViewerInterest(ctx context.Context, viewerID int64) (domain.ViewerInterest, error) {
	interest := domain.ViewerInterest{
		FollowedAuthorIDs:  make(map[int64]struct{}),
		LikedAuthorIDs:     make(map[int64]struct{}),
		CommentedAuthorIDs: make(map[int64]struct{}),
	}

	// 用户直接关注了哪些作者
	var followedIDs []int64
	err := r.db.WithContext(ctx).Raw(
		`SELECT DISTINCT f.followee_id
		FROM follows AS f
		WHERE f.follower_id = ?`, viewerID,
	).Scan(&followedIDs).Error
	if err != nil {
		return interest, fmt.Errorf("读取用户%d关注的作者: %w", viewerID, err)
	}
	for _, id := range followedIDs {
		interest.FollowedAuthorIDs[id] = struct{}{}
	}

	// 用户点赞过的视频的作者
	var likedIDs []int64
	err = r.db.WithContext(ctx).Raw(
		`SELECT DISTINCT v.user_id
		 FROM video_likes AS l
		 JOIN videos AS v ON v.id = l.video_id
		 WHERE l.user_id = ?`, viewerID,
	).Scan(&likedIDs).Error
	if err != nil {
		return interest, fmt.Errorf("读取用户%d点赞过的作者: %w", viewerID, err)
	}
	for _, id := range likedIDs {
		interest.LikedAuthorIDs[id] = struct{}{}
	}

	// 用户评论过的视频的作者
	var commentedIDs []int64
	err = r.db.WithContext(ctx).Raw(
		`SELECT DISTINCT v.user_id
		 FROM comments AS c
		 JOIN videos AS v ON v.id = c.video_id
		 WHERE c.user_id = ?`, viewerID,
	).Scan(&commentedIDs).Error
	if err != nil {
		return interest, fmt.Errorf("读取用户%d评论过的作者: %w", viewerID, err)
	}
	for _, id := range commentedIDs {
		interest.CommentedAuthorIDs[id] = struct{}{}
	}

	return interest, nil
}

var (
	_ domain.FollowingFeedRepository = (*FollowingFeedRepository)(nil)
	_ domain.HotFeedStore            = (*HotFeedStore)(nil)
	_ domain.RecommendFeedStore      = (*RecommendFeedStore)(nil)
)
