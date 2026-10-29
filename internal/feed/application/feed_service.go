package application

import (
	"MiniTube/internal/feed/domain"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// 关注流支持翻页：不传 limit 用默认，传太大就限制到上限
	defaultFollowingPageSize = 20
	maxFollowingPageSize     = 50
	// Hot流的时间周期，目前是7天热榜
	hotWindowDays = 7
	// Hot流候选视频最多拿1000条，给更多视频参与机会，同时明确限制刷新成本
	hotCandidateLimit = 1000
	// 最终的Hot榜坑位有50个
	hotBoardSize = 50

	// 推荐候选的时间窗口，比热榜宽一些，给旧内容一点进个人推荐池的机会
	recommendWindowDays = 30
	// 一次推荐会话最多预计算的候选视频数
	recommendCandidateLimit = 1000
	// 推荐流默认页大小和上限，跟关注流保持一致，减少客户端心智负担
	defaultRecommendPageSize = 20
	maxRecommendPageSize     = 50
)

type FeedService struct {
	// 关注流infra接口，提供关注流的全部能力
	following domain.FollowingFeedRepository
	// Feed统计读取使用批量查询；点赞用户状态不和全局榜单快照混在一起。
	videoStats domain.FeedVideoStatsStore
	// 下面都是Hot流的
	// 1.浏览量读取infra接口
	views domain.HotViewCounter
	// 2.数据库读取接口, 榜刷新取候选，和按ID回填FeedVideo
	hotStore domain.HotFeedStore
	// 3.热榜接口，重建热榜和获取热榜视频
	ranking domain.HotFeedRanking
	// 下面三个是推荐流的：MySQL读取打包成一个Store；Redis浏览量和会话榜仍然分开
	recommendStore  domain.RecommendFeedStore
	recommendViews  domain.RecommendationViewCounter
	recommendations domain.RecommendationSessionRanking
	// 生成一次开屏推荐会话的ID；抽成函数方便测试固定ID
	newSessionID func() (string, error)
	// now 抽成函数是为了测试时固定时间，验证时间衰减。
	now func() time.Time
}

func NewFeedService(
	following domain.FollowingFeedRepository,
	videoStats domain.FeedVideoStatsStore,
	hotStore domain.HotFeedStore,
	ranking domain.HotFeedRanking,
	views domain.HotViewCounter,
	recommendStore domain.RecommendFeedStore,
	recommendViews domain.RecommendationViewCounter,
	recommendations domain.RecommendationSessionRanking,
) *FeedService {
	return &FeedService{
		following:       following,
		videoStats:      videoStats,
		hotStore:        hotStore,
		ranking:         ranking,
		views:           views,
		recommendStore:  recommendStore,
		recommendViews:  recommendViews,
		recommendations: recommendations,
		newSessionID:    newRecommendSessionID,
		now:             time.Now,
	}
}

// applyViewerLikes 批量补上当前用户的点赞状态；匿名请求保留 nil，由 DTO 省略该字段。
func (s *FeedService) applyViewerLikes(ctx context.Context, videos []*domain.FeedVideo, viewerID *int64) error {
	if viewerID == nil {
		for _, video := range videos {
			video.LikedByMe = nil
		}
		return nil
	}
	if len(videos) == 0 {
		return nil
	}

	ids := make([]int64, 0, len(videos))
	for _, video := range videos {
		ids = append(ids, video.ID)
	}
	likedIDs, err := s.videoStats.LikedVideoIDs(ctx, *viewerID, ids)
	if err != nil {
		return fmt.Errorf("读取用户%d对Feed视频的点赞状态: %w", *viewerID, err)
	}
	for _, video := range videos {
		liked := false
		if _, ok := likedIDs[video.ID]; ok {
			liked = true
		}
		video.LikedByMe = &liked
	}
	return nil
}

// 规范关注流的页大小的工具函数
func normalizeFollowingLimit(limit int) int {
	if limit <= 0 {
		return defaultFollowingPageSize
	}
	if limit > maxFollowingPageSize {
		return maxFollowingPageSize
	}
	return limit
}

// 关注流分页业务形状
type FollowingPage struct {
	Items      []domain.FeedVideo
	NextCursor int64
	HasMore    bool
}

// 关注流获取分页数据
func (s *FeedService) Following(ctx context.Context, userID int64, cursor int64, limit int) (*FollowingPage, error) {
	limit = normalizeFollowingLimit(limit)

	// 返回最多 limit+1 条；多出的一条只用来判断 HasMore
	rows, err := s.following.ListFollowing(ctx, userID, cursor, limit)
	if err != nil {
		return nil, fmt.Errorf("获取用户%d的关注流视频分页: %w", userID, err)
	}
	page := &FollowingPage{Items: rows}
	// 若取到了limit+1条，hasmore为true，裁掉最后一条数据
	// 没取到，hasmore为false（刚好是零值），不裁掉最后一个数据
	if len(rows) > limit {
		page.HasMore = true
		page.Items = rows[:limit]
	}
	// 如果不是空的，就取最后一条数据的id作为nextcursor
	// 否则也让nextcursor保持零值, 刚好是0
	if n := len(page.Items); n > 0 {
		page.NextCursor = page.Items[n-1].ID
	}
	// 关注流没有榜单快照，在当前页批量读取点赞/评论总数和 Redis 浏览量。
	ids := make([]int64, 0, len(page.Items))
	for _, video := range page.Items {
		ids = append(ids, video.ID)
	}
	engagement, err := s.videoStats.Engagement(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("读取关注流视频互动总数: %w", err)
	}
	views, err := s.views.ViewCounts(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("读取关注流视频浏览量: %w", err)
	}
	videoRefs := make([]*domain.FeedVideo, 0, len(page.Items))
	for i := range page.Items {
		video := &page.Items[i]
		stats := engagement[video.ID]
		video.LikeCount = stats.LikeCount
		video.CommentCount = stats.CommentCount
		video.ViewCount = views[video.ID]
		videoRefs = append(videoRefs, video)
	}
	if err := s.applyViewerLikes(ctx, videoRefs, &userID); err != nil {
		return nil, err
	}
	return page, nil
}

// Hot流读取当前热榜视频
func (s *FeedService) Hot(ctx context.Context, viewerID *int64) ([]domain.HotItem, error) {
	// 从Redis中读取出完整的热榜（entry是id + 分数的搭配）
	entries, err := s.ranking.Top(ctx)
	if err != nil {
		return nil, fmt.Errorf("获取Redis热榜失败:%w", err)
	}
	// 把id打包一下，批量回源成FeedVideo形状
	// 注意，第二个参数是当前长度，第三个是容量
	// 如果忽略容量, 那么len(entries)会解释为当前长度, 会直接得到一个含有很多0的切片
	// 此时再往里append数据就错了,前面一堆无效数据
	ids := make([]int64, 0, len(entries))
	hotVideos := make([]domain.HotItem, 0, len(entries))
	for _, v := range entries {
		ids = append(ids, v.VideoID)
	}
	// 回源视频
	feedVideos, err := s.hotStore.VideosByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("将视频id回源为feedvideo失败:%w", err)
	}
	// 把每一个FeedVideo整理成一个视频id和FeedVideo的映射表
	byID := make(map[int64]domain.FeedVideo, len(feedVideos))
	for _, v := range feedVideos {
		byID[v.ID] = v
	}
	// 有了映射表之后，就可以按id给最终的domain.HotItem装配了
	// 目的是把热榜视频的形状从domain.HotRankingEntry进一步包装成domain.HotItem
	// 遍历entries，使用映射表去找到对应的feedvideo即可
	for _, entry := range entries {
		feedVideo, ok := byID[entry.VideoID]
		// 这个!ok的意思是，如果回源视频的时候发现视频被删了
		// 那映射表就会少一个，导致热榜最终也会少一个视频
		// 但是这个是可以接受的不一致, 下次榜单刷新就会从Redis中去掉不存在的视频
		if !ok {
			continue
		}
		// 三项统计随榜单分数一起缓存，展示值与本轮热榜分数计算使用的数据一致。
		feedVideo.LikeCount = entry.LikeCount
		feedVideo.CommentCount = entry.CommentCount
		feedVideo.ViewCount = entry.ViewCount
		hotVideos = append(hotVideos, domain.HotItem{
			Video: feedVideo,
			Score: entry.Score,
		})
	}
	videoRefs := make([]*domain.FeedVideo, 0, len(hotVideos))
	for i := range hotVideos {
		videoRefs = append(videoRefs, &hotVideos[i].Video)
	}
	if err := s.applyViewerLikes(ctx, videoRefs, viewerID); err != nil {
		return nil, err
	}
	return hotVideos, nil
}

// Hot流刷新热榜的方法
func (s *FeedService) RefreshHot(ctx context.Context) error {
	// 只统计最近 7 天发布的视频
	since := s.now().Add(-hotWindowDays * 24 * time.Hour)
	// 获取热榜候选视频
	candidates, err := s.hotStore.RecentPublished(ctx, since, hotCandidateLimit)
	if err != nil {
		return fmt.Errorf("获取热榜候选视频: %w", err)
	}
	// 收集所有候选视频 ID，然后批量从 Redis 读浏览量，拿到 map[视频id]浏览量 的映射表
	ids := make([]int64, 0, len(candidates))
	for _, candidate := range candidates {
		ids = append(ids, candidate.VideoID)
	}
	views, err := s.views.ViewCounts(ctx, ids)
	if err != nil {
		return fmt.Errorf("读取候选视频的浏览量: %w", err)
	}
	// 现在手上有了HotCandidateStats（内部有视频id，点赞量和评论量） + 浏览量
	// 结合浏览量/点赞/评论算分，将HotCandidateStats进一步打包为HotRankingEntry形状
	now := s.now()
	entries := make([]domain.HotRankingEntry, 0, len(candidates))
	for _, candidate := range candidates {
		score := domain.HotScore(
			views[candidate.VideoID],
			candidate.Likes,
			candidate.Comments,
			candidate.PublishedAt,
			now,
		)
		entries = append(entries, domain.HotRankingEntry{
			VideoID:      candidate.VideoID,
			Score:        score,
			LikeCount:    candidate.Likes,
			CommentCount: candidate.Comments,
			ViewCount:    views[candidate.VideoID],
		})
	}
	// 对HotRankingEntry排序，score 高在前；同分时 ID 大在前
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Score != entries[j].Score {
			return entries[i].Score > entries[j].Score
		}
		return entries[i].VideoID > entries[j].VideoID
	})
	// 榜单只保留固定 50 个坑位，裁剪一下
	if len(entries) > hotBoardSize {
		entries = entries[:hotBoardSize]
	}
	// 把整理好的entries传给Redis，实现热榜的无缝替换
	if err := s.ranking.Rebuild(ctx, entries); err != nil {
		return fmt.Errorf("更新Hot榜单: %w", err)
	}
	return nil
}

// 推荐流分页的业务形状。
// cursor不是视频ID，而是“一次推荐会话ID + 当前偏移量”打包后的不透明字符串。
type RecommendPage struct {
	Items      []domain.RecommendationItem
	NextCursor string
	HasMore    bool
}

// 规范推荐流页大小，规则和关注流一致。
func normalizeRecommendLimit(limit int) int {
	if limit <= 0 {
		return defaultRecommendPageSize
	}
	if limit > maxRecommendPageSize {
		return maxRecommendPageSize
	}
	return limit
}

// 用密码学随机数生成会话ID。
// 它只用作Redis Key的一部分，不承载权限信息，但不可预测可以避免用户互相翻别人的会话。
func newRecommendSessionID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成推荐会话随机数: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// 把推荐游标编码成base64字符串，客户端不需要理解里面的sessionID和offset。
func encodeRecommendCursor(sessionID string, offset int64) (string, error) {
	raw := sessionID + ":" + strconv.FormatInt(offset, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw)), nil
}

// 解码并校验推荐游标。
// sessionID固定为32位十六进制字符，避免奇怪的字符串进入Redis Key。
func decodeRecommendCursor(cursor string) (string, int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", 0, fmt.Errorf("解码推荐cursor: %w", domain.ErrInvalidCursor)
	}
	parts := strings.SplitN(string(raw), ":", 2)
	if len(parts) != 2 || len(parts[0]) != 32 {
		return "", 0, fmt.Errorf("推荐cursor格式不合法: %w", domain.ErrInvalidCursor)
	}
	if _, err := hex.DecodeString(parts[0]); err != nil {
		return "", 0, fmt.Errorf("推荐会话ID不合法: %w", domain.ErrInvalidCursor)
	}
	offset, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || offset < 0 {
		return "", 0, fmt.Errorf("推荐cursor偏移量不合法: %w", domain.ErrInvalidCursor)
	}
	return parts[0], offset, nil
}

// buildRecommendations构建一次完整的个人推荐候选榜。
// 打分只发生在第一次请求；结果交给Redis保存，保证翻页时顺序和推荐理由都稳定。
func (s *FeedService) buildRecommendations(ctx context.Context, viewerID int64) ([]domain.RecommendationEntry, error) {
	since := s.now().Add(-recommendWindowDays * 24 * time.Hour)
	candidates, err := s.recommendStore.RecentPublished(ctx, since, recommendCandidateLimit)
	if err != nil {
		return nil, fmt.Errorf("获取推荐候选视频: %w", err)
	}

	ids := make([]int64, 0, len(candidates))
	for _, candidate := range candidates {
		ids = append(ids, candidate.VideoID)
	}
	views, err := s.recommendViews.ViewCounts(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("读取推荐候选视频浏览量: %w", err)
	}
	interest, err := s.recommendStore.ViewerInterest(ctx, viewerID)
	if err != nil {
		return nil, fmt.Errorf("读取用户%d的兴趣信号: %w", viewerID, err)
	}

	entries := make([]domain.RecommendationEntry, 0, len(candidates))
	for _, candidate := range candidates {
		// 推荐流不给用户推自己的作品，避免开屏看到自己刚上传的内容。
		if candidate.UserID == viewerID {
			continue
		}
		entries = append(entries, domain.RecommendScore(
			candidate,
			views[candidate.VideoID],
			interest,
			s.now(),
		))
	}

	// 分数高的在前；同分时新视频（ID更大）在前，保证排序完全确定。
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Score != entries[j].Score {
			return entries[i].Score > entries[j].Score
		}
		return entries[i].VideoID > entries[j].VideoID
	})
	return entries, nil
}

// Recommend返回一页可解释推荐流。
// 第一次不传cursor：先算分并固定一份个人榜单，再返回第一页；
// 后续传cursor：不再重算分，直接在同一份榜单上按偏移量往后翻。
func (s *FeedService) Recommend(ctx context.Context, userID int64, cursor string, limit int) (*RecommendPage, error) {
	limit = normalizeRecommendLimit(limit)

	var sessionID string
	var offset int64
	if cursor == "" {
		// 新会话：先用当前时间窗口做候选池，再按用户行为打分。
		id, err := s.newSessionID()
		if err != nil {
			return nil, fmt.Errorf("生成推荐会话ID: %w", err)
		}
		sessionID = id
		entries, err := s.buildRecommendations(ctx, userID)
		if err != nil {
			return nil, err
		}
		// 没有候选时直接返回空页；不要调用Page，否则空会话会被误判成无效cursor。
		if len(entries) == 0 {
			return &RecommendPage{}, nil
		}
		// Reset后榜单内容固定；后续翻页只读这份结果，顺序不会变化。
		if err := s.recommendations.Reset(ctx, userID, sessionID, entries); err != nil {
			return nil, fmt.Errorf("保存推荐会话: %w", err)
		}
	} else {
		// 旧会话：从cursor中拆出会话和位置，继续读同一份ZSet。
		id, parsedOffset, err := decodeRecommendCursor(cursor)
		if err != nil {
			return nil, err
		}
		sessionID = id
		offset = parsedOffset
		// offset和limit相加前先挡掉溢出值，避免后面变成负数。
		if offset > math.MaxInt64-int64(limit) {
			return nil, fmt.Errorf("推荐cursor偏移量过大: %w", domain.ErrInvalidCursor)
		}
	}

	entries, hasMore, err := s.recommendations.Page(ctx, userID, sessionID, offset, limit)
	if err != nil {
		return nil, fmt.Errorf("读取推荐会话分页: %w", err)
	}
	// 榜单里只有视频ID，批量回源一次，避免每条视频都查数据库。
	ids := make([]int64, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.VideoID)
	}
	videos, err := s.recommendStore.VideosByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("推荐流按视频ID回源: %w", err)
	}
	byID := make(map[int64]domain.FeedVideo, len(videos))
	for _, video := range videos {
		byID[video.ID] = video
	}

	items := make([]domain.RecommendationItem, 0, len(entries))
	for _, entry := range entries {
		video, ok := byID[entry.VideoID]
		if !ok {
			// 视频可能刚好被删除；这一页少一条即可，会话内其他视频仍然保持稳定。
			continue
		}
		// 推荐会话固定了计算分数时的互动快照，翻页时沿用同一组统计值。
		video.LikeCount = entry.LikeCount
		video.CommentCount = entry.CommentCount
		video.ViewCount = entry.ViewCount
		items = append(items, domain.RecommendationItem{
			Video:   video,
			Score:   entry.Score,
			Reasons: entry.Reasons,
		})
	}
	videoRefs := make([]*domain.FeedVideo, 0, len(items))
	for i := range items {
		videoRefs = append(videoRefs, &items[i].Video)
	}
	if err := s.applyViewerLikes(ctx, videoRefs, &userID); err != nil {
		return nil, err
	}

	page := &RecommendPage{Items: items, HasMore: hasMore}
	if len(items) > 0 {
		next, err := encodeRecommendCursor(sessionID, offset+int64(limit))
		if err != nil {
			return nil, fmt.Errorf("生成推荐cursor: %w", err)
		}
		page.NextCursor = next
	}
	return page, nil
}

// 启动一个线程去做热榜定时刷新，由main函数在启动时调用，
func StartHotFeedRefresh(ctx context.Context, svc *FeedService, interval time.Duration, log *slog.Logger) {
	go func() {
		// 启动时先刷一次，否则 API 刚起来时热榜可能是空的。
		if err := svc.RefreshHot(ctx); err != nil {
			log.Warn("hot榜单启动时刷新", "error", err)
		}
		// 定时器，效果是每隔 interval，往一个 channel 发一个信号
		ticker := time.NewTicker(interval)
		// 线程退出时关闭定时器
		defer ticker.Stop()
		// 无限循环监听两种情况
		for {
			select {
			// 1.主函数退出了，由主函数传入的上下文取消了，跟着主函数一起退出
			case <-ctx.Done():
				return
			// 2.监听定时器那个定时chan，能拿到值就说明刷新间隔到了，于是尝试刷新
			case <-ticker.C:
				// 刷榜失败不影响用户读旧榜，记录日志，等下个周期再试
				if err := svc.RefreshHot(ctx); err != nil {
					log.Warn("热榜刷新失败", "error", err)
				}
			}
		}
	}()
}
