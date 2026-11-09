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
	// 关注流默认页大小与允许的最大页大小。
	defaultFollowingPageSize = 20
	maxFollowingPageSize     = 50
	// 热榜候选视频的发布时间窗口。
	hotWindowDays = 7
	// 热榜单次刷新最多读取的候选视频数。
	hotCandidateLimit = 1000
	// 热榜最终保留的候选名额。
	hotBoardSize = 50

	// 推荐候选视频的发布时间窗口。
	recommendWindowDays = 30
	// 单次推荐会话最多纳入的候选视频数。
	recommendCandidateLimit = 1000
	// 推荐流默认页大小与允许的最大页大小。
	defaultRecommendPageSize = 20
	maxRecommendPageSize     = 50
)

// FeedService 组合关注流、热榜和个性化推荐所需的数据能力。
type FeedService struct {
	// following 查询当前用户关注对象发布的视频。
	following domain.FollowingFeedRepository
	// hot 提供热榜候选查询、榜单读写和视频回填能力。
	hot domain.HotFeedRepository
	// recommend 提供推荐候选、兴趣信号、会话榜读写和视频回填能力。
	recommend domain.RecommendFeedRepository
	// videoStats 由三条流共同使用，批量读取互动计数、浏览量和当前用户点赞状态。
	videoStats domain.FeedVideoStatsStore
	// newSessionID 生成推荐会话 ID，可在测试中替换为固定值。
	newSessionID func() (string, error)
	// now 提供当前时间，可在测试中固定以验证分数衰减。
	now func() time.Time
}

// NewFeedService 注入三条流各自的仓储，以及业务层统一使用的统计读取器。
func NewFeedService(
	following domain.FollowingFeedRepository,
	hot domain.HotFeedRepository,
	recommend domain.RecommendFeedRepository,
	videoStats domain.FeedVideoStatsStore,
) *FeedService {
	return &FeedService{
		following:    following,
		hot:          hot,
		recommend:    recommend,
		videoStats:   videoStats,
		newSessionID: newRecommendSessionID,
		now:          time.Now,
	}
}

// normalizeFollowingLimit 将关注流页大小限制在默认值与最大值之间。
func normalizeFollowingLimit(limit int) int {
	if limit <= 0 {
		return defaultFollowingPageSize
	}
	if limit > maxFollowingPageSize {
		return maxFollowingPageSize
	}
	return limit
}

// FollowingPage 表示关注流的游标分页结果。
type FollowingPage struct {
	Items      []domain.FeedVideo
	NextCursor int64
	HasMore    bool
}

// Following 查询当前用户关注对象发布的视频，并补齐互动快照。
// 流程：规范页大小 -> 查询 limit+1 条视频 -> 组装游标 -> 补齐计数和点赞状态。
func (s *FeedService) Following(ctx context.Context, userID int64, cursor int64, limit int) (*FollowingPage, error) {
	// 1. 规范页大小并查询一条额外记录，用于判断是否还有下一页。
	limit = normalizeFollowingLimit(limit)

	// 返回最多 limit+1 条；多出的一条只用来判断 HasMore
	rows, err := s.following.ListFollowing(ctx, userID, cursor, limit)
	if err != nil {
		return nil, fmt.Errorf("获取用户%d的关注流视频分页: %w", userID, err)
	}
	// 2. 裁掉仅用于判断 HasMore 的额外记录，并生成下一页游标。
	page := &FollowingPage{Items: rows}
	if len(rows) > limit {
		page.HasMore = true
		page.Items = rows[:limit]
	}
	if n := len(page.Items); n > 0 {
		page.NextCursor = page.Items[n-1].ID
	}
	// 3. 批量读取当前页的互动总数和浏览量，并填入视频对象。
	ids := make([]int64, 0, len(page.Items))
	for _, video := range page.Items {
		ids = append(ids, video.ID)
	}
	engagementByVideoID, err := s.videoStats.EngagementCounts(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("读取关注流视频互动总数: %w", err)
	}
	viewCounts, err := s.videoStats.ViewCounts(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("读取关注流视频浏览量: %w", err)
	}
	for i := range page.Items {
		video := &page.Items[i]
		stats := engagementByVideoID[video.ID]
		video.LikeCount = stats.LikeCount
		video.CommentCount = stats.CommentCount
		video.ViewCount = viewCounts[video.ID]
	}
	// 4. 只对非空当前页读取用户点赞关系，避免空页发起无效查询。
	if len(page.Items) > 0 {
		likedIDs, err := s.videoStats.LikedVideoIDs(ctx, userID, ids)
		if err != nil {
			return nil, fmt.Errorf("读取用户%d对关注流视频的点赞状态: %w", userID, err)
		}
		for i := range page.Items {
			// 命中点赞 ID 集合就设置为 true，否则明确设置为 false。
			_, ok := likedIDs[page.Items[i].ID]
			if ok {
				page.Items[i].LikedByMe = true
			}
			if !ok {
				page.Items[i].LikedByMe = false
			}
		}
	}
	return page, nil
}

// Hot 读取当前热榜视频，并附加榜单计数快照和当前用户点赞状态。
// 流程：读取榜单 -> 批量回填视频 -> 附加计数快照 -> 查询或默认设置点赞状态。
func (s *FeedService) Hot(ctx context.Context, viewerID *int64) ([]domain.HotItem, error) {
	// 1. 从排名存储读取热榜视频 ID、分数和对应的计数快照。
	entries, err := s.hot.Top(ctx)
	if err != nil {
		return nil, fmt.Errorf("获取Redis热榜失败:%w", err)
	}
	// 2. 批量查询视频资料，并建立 ID 到 FeedVideo 的映射。
	ids := make([]int64, 0, len(entries))
	hotVideos := make([]domain.HotItem, 0, len(entries))
	for _, v := range entries {
		ids = append(ids, v.VideoID)
	}
	feedVideos, err := s.hot.VideosByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("将视频id回源为feedvideo失败:%w", err)
	}
	byID := make(map[int64]domain.FeedVideo, len(feedVideos))
	for _, v := range feedVideos {
		byID[v.ID] = v
	}
	// 3. 按排名顺序组装热榜结果，并沿用生成该分数时的计数快照。
	for _, entry := range entries {
		feedVideo, ok := byID[entry.VideoID]
		if !ok {
			continue
		}
		feedVideo.LikeCount = entry.LikeCount
		feedVideo.CommentCount = entry.CommentCount
		feedVideo.ViewCount = entry.ViewCount
		hotVideos = append(hotVideos, domain.HotItem{
			Video: feedVideo,
			Score: entry.Score,
		})
	}
	// 4. 登录用户批量查询点赞关系；匿名用户跳过数据库查询，默认保留 false。
	// 声明一个空的视频id哈希表，如果用户登录了，那么会去查数据库，这个表会被替换掉，内部会有用户喜欢的视频id键值对（也有可能还是空的假如这一批视频都没被用户点过赞）
	// 如果没登录，那就不查数据库，让它保持为空的状态
	// 然后再拿每个视频id去访问这个哈希表，如果能访问到，LikedByMe设置为true，否则false
	var likedIDs map[int64]struct{}
	if viewerID != nil && len(hotVideos) > 0 {
		// 打包视频id集合
		videoIDs := make([]int64, 0, len(hotVideos))
		for _, item := range hotVideos {
			videoIDs = append(videoIDs, item.Video.ID)
		}
		// 批量查询是否被用户点过赞
		likedIDs, err = s.videoStats.LikedVideoIDs(ctx, *viewerID, videoIDs)
		if err != nil {
			return nil, fmt.Errorf("读取用户%d对热榜视频的点赞状态: %w", *viewerID, err)
		}
	}
	for i := range hotVideos {
		// 命中点赞id集合就设置为true，否则false
		_, ok := likedIDs[hotVideos[i].Video.ID]
		if ok {
			hotVideos[i].Video.LikedByMe = true
		}
		if !ok {
			hotVideos[i].Video.LikedByMe = false
		}
	}
	return hotVideos, nil
}

// RefreshHot 重新计算热榜并替换当前排名结果。
// 流程：查询近七天候选 -> 批量读取互动数和浏览量 -> 计算并排序分数 -> 截取榜单并写入排名存储。
func (s *FeedService) RefreshHot(ctx context.Context) error {
	// 1. 查询最近七天内发布的候选视频及数据库中的互动计数。
	since := s.now().Add(-hotWindowDays * 24 * time.Hour)
	candidates, err := s.hot.RecentPublished(ctx, since, hotCandidateLimit)
	if err != nil {
		return fmt.Errorf("获取热榜候选视频: %w", err)
	}
	// 2. 通过共享统计仓储批量读取候选视频的点赞数和评论数。
	ids := make([]int64, 0, len(candidates))
	for _, candidate := range candidates {
		ids = append(ids, candidate.VideoID)
	}
	engagementByVideoID, err := s.videoStats.EngagementCounts(ctx, ids)
	if err != nil {
		return fmt.Errorf("读取热榜候选视频的互动计数: %w", err)
	}

	// 3. 通过共享 Redis 计数器批量读取候选视频的浏览量。
	viewCounts, err := s.videoStats.ViewCounts(ctx, ids)
	if err != nil {
		return fmt.Errorf("读取候选视频的浏览量: %w", err)
	}
	// 4. 根据互动计数、浏览量和发布时间计算分数，确定排序并截取榜单容量。
	now := s.now()
	entries := make([]domain.HotRankingEntry, 0, len(candidates))
	for _, candidate := range candidates {
		counts := engagementByVideoID[candidate.VideoID]
		score := domain.HotScore(
			viewCounts[candidate.VideoID],
			counts.LikeCount,
			counts.CommentCount,
			candidate.PublishedAt,
			now,
		)
		entries = append(entries, domain.HotRankingEntry{
			VideoID:      candidate.VideoID,
			Score:        score,
			LikeCount:    counts.LikeCount,
			CommentCount: counts.CommentCount,
			ViewCount:    viewCounts[candidate.VideoID],
		})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Score != entries[j].Score {
			return entries[i].Score > entries[j].Score
		}
		return entries[i].VideoID > entries[j].VideoID
	})
	if len(entries) > hotBoardSize {
		entries = entries[:hotBoardSize]
	}
	// 5. 将新榜单交给排名存储原子替换当前结果。
	if err := s.hot.Rebuild(ctx, entries); err != nil {
		return fmt.Errorf("更新Hot榜单: %w", err)
	}
	return nil
}

// RecommendPage 表示推荐会话中的一页结果。
type RecommendPage struct {
	Items      []domain.RecommendationItem
	NextCursor string
	HasMore    bool
}

// normalizeRecommendLimit 将推荐流页大小限制在默认值与最大值之间。
func normalizeRecommendLimit(limit int) int {
	if limit <= 0 {
		return defaultRecommendPageSize
	}
	if limit > maxRecommendPageSize {
		return maxRecommendPageSize
	}
	return limit
}

// newRecommendSessionID 使用密码学随机数生成推荐会话 ID。
func newRecommendSessionID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成推荐会话随机数: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// encodeRecommendCursor 将会话 ID 和偏移量编码为不透明游标。
func encodeRecommendCursor(sessionID string, offset int64) (string, error) {
	raw := sessionID + ":" + strconv.FormatInt(offset, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw)), nil
}

// decodeRecommendCursor 解码游标并校验会话 ID 与偏移量格式。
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

// Recommend 返回一页带推荐理由和互动快照的个性化推荐视频。
// 流程：创建或解析推荐会话 -> 首次请求时计算并保存榜单 -> 读取一页 -> 回填视频及点赞状态 -> 生成下一页游标。
func (s *FeedService) Recommend(ctx context.Context, userID int64, cursor string, limit int) (*RecommendPage, error) {
	// 1. 规范页大小，并创建新会话或解析已有游标中的会话位置。
	limit = normalizeRecommendLimit(limit)

	var sessionID string
	var offset int64
	if cursor == "" {
		// 1.1 生成本次推荐会话使用的随机 ID。
		id, err := s.newSessionID()
		if err != nil {
			return nil, fmt.Errorf("生成推荐会话ID: %w", err)
		}
		sessionID = id

		// 1.2 读取时间窗口内的候选视频基础信息。
		since := s.now().Add(-recommendWindowDays * 24 * time.Hour)
		candidates, err := s.recommend.RecentPublished(ctx, since, recommendCandidateLimit)
		if err != nil {
			return nil, fmt.Errorf("获取推荐候选视频: %w", err)
		}
		ids := make([]int64, 0, len(candidates))
		for _, candidate := range candidates {
			ids = append(ids, candidate.VideoID)
		}

		// 1.3 通过共享统计仓储和 Redis 计数器批量读取互动数与浏览量。
		engagementByVideoID, err := s.videoStats.EngagementCounts(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("读取推荐候选视频的互动计数: %w", err)
		}
		viewCounts, err := s.videoStats.ViewCounts(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("读取推荐候选视频浏览量: %w", err)
		}

		// 1.4 查询当前用户关注、点赞或评论过其内容的作者 ID 集合。
		authorInterestSets, err := s.recommend.AuthorInterestSets(ctx, userID)
		if err != nil {
			return nil, fmt.Errorf("读取用户%d的兴趣信号: %w", userID, err)
		}

		// 1.5 排除用户自己的作品，为其余候选计算分数、组装榜单项和推荐理由。
		entries := make([]domain.RecommendationEntry, 0, len(candidates))
		for _, candidate := range candidates {
			// 过滤当前用户自己的作品，避免推荐给作者本人。
			if candidate.UserID == userID {
				continue
			}

			engagement := engagementByVideoID[candidate.VideoID]
			views := viewCounts[candidate.VideoID]
			now := s.now()
			score := domain.RecommendScore(
				candidate.UserID,
				views,
				engagement.LikeCount,
				engagement.CommentCount,
				authorInterestSets,
				candidate.PublishedAt,
				now,
			)

			// 根据命中的作者关系和内容信号组装可读理由。
			reasons := make([]string, 0, 5)
			if _, ok := authorInterestSets.FollowedAuthorIDs[candidate.UserID]; ok {
				reasons = append(reasons, "followed_author")
			}
			if _, ok := authorInterestSets.LikedAuthorIDs[candidate.UserID]; ok {
				reasons = append(reasons, "liked_author")
			}
			if _, ok := authorInterestSets.CommentedAuthorIDs[candidate.UserID]; ok {
				reasons = append(reasons, "commented_author")
			}
			// 只有点赞或评论达到一定数量才显示“互动较多”；浏览量是曝光，不单独触发此理由。
			if engagement.LikeCount > 100 || engagement.CommentCount > 10 {
				reasons = append(reasons, "engagement")
			}
			ageHours := now.Sub(candidate.PublishedAt).Hours()
			if ageHours < 0 {
				ageHours = 0
			}
			if ageHours < 24 {
				reasons = append(reasons, "fresh_content")
			}

			// 在 application 组装推荐榜单对象及算分时的互动计数快照。
			entries = append(entries, domain.RecommendationEntry{
				VideoID:      candidate.VideoID,
				Score:        score,
				Reasons:      reasons,
				LikeCount:    engagement.LikeCount,
				CommentCount: engagement.CommentCount,
				ViewCount:    views,
			})
		}
		sort.SliceStable(entries, func(i, j int) bool {
			if entries[i].Score != entries[j].Score {
				return entries[i].Score > entries[j].Score
			}
			return entries[i].VideoID > entries[j].VideoID
		})

		// 没有候选时直接返回空页，不创建空会话或读取不存在的榜单。
		if len(entries) == 0 {
			return &RecommendPage{}, nil
		}
		// 1.6 固定本次计算结果，使后续翻页复用相同顺序和推荐理由。
		if err := s.recommend.Reset(ctx, userID, sessionID, entries); err != nil {
			return nil, fmt.Errorf("保存推荐会话: %w", err)
		}
	} else {
		// 1.1 续页从游标恢复会话 ID 和偏移量，并检查偏移量加页大小是否溢出。
		id, parsedOffset, err := decodeRecommendCursor(cursor)
		if err != nil {
			return nil, err
		}
		sessionID = id
		offset = parsedOffset
		if offset > math.MaxInt64-int64(limit) {
			return nil, fmt.Errorf("推荐cursor偏移量过大: %w", domain.ErrInvalidCursor)
		}
	}

	// 2. 从固定的推荐会话榜单中读取当前页。
	entries, hasMore, err := s.recommend.Page(ctx, userID, sessionID, offset, limit)
	if err != nil {
		return nil, fmt.Errorf("读取推荐会话分页: %w", err)
	}
	// 3. 批量回填视频资料，并恢复榜单计算时保存的互动计数快照和推荐理由。
	ids := make([]int64, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.VideoID)
	}
	videos, err := s.recommend.VideosByIDs(ctx, ids)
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
			// 视频资料可能在会话创建后变得不可用；跳过该条并保留其他条目的顺序。
			continue
		}
		video.LikeCount = entry.LikeCount
		video.CommentCount = entry.CommentCount
		video.ViewCount = entry.ViewCount
		items = append(items, domain.RecommendationItem{
			Video:   video,
			Score:   entry.Score,
			Reasons: entry.Reasons,
		})
	}
	// 4. 批量查询当前页视频对当前用户的点赞状态，不改写会话中的计数快照。
	if len(items) > 0 {
		likedVideoIDs := make([]int64, 0, len(items))
		for _, item := range items {
			likedVideoIDs = append(likedVideoIDs, item.Video.ID)
		}
		likedIDs, err := s.videoStats.LikedVideoIDs(ctx, userID, likedVideoIDs)
		if err != nil {
			return nil, fmt.Errorf("读取用户%d对推荐视频的点赞状态: %w", userID, err)
		}
		for i := range items {
			// 命中点赞 ID 集合就设置为 true，否则明确设置为 false。
			_, ok := likedIDs[items[i].Video.ID]
			if ok {
				items[i].Video.LikedByMe = true
			}
			if !ok {
				items[i].Video.LikedByMe = false
			}
		}
	}

	// 5. 组装响应并在有结果时生成下一页游标。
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

// StartHotFeedRefresh 启动热榜后台刷新循环，并返回可等待的退出信号。
// 流程：立即刷新一次 -> 按间隔刷新 -> 上下文取消时停止并关闭完成信号。
func StartHotFeedRefresh(ctx context.Context, svc *FeedService, interval time.Duration, log *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		// 1. 启动时立即刷新，避免服务启动后热榜暂时为空。
		if err := svc.RefreshHot(ctx); err != nil {
			log.Warn("hot榜单启动时刷新", "error", err)
		}
		// 2. 按配置间隔执行刷新，并在 goroutine 退出时释放定时器。
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// 刷新失败时保留旧榜并记录日志，等待下一周期再试。
				if err := svc.RefreshHot(ctx); err != nil {
					log.Warn("热榜刷新失败", "error", err)
				}
			}
		}
	}()
	return done
}
