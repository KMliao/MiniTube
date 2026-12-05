package application

import (
	"MiniTube/internal/feed/domain"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// 关注流/收藏流默认页大小与最大页大小。
	defaultFollowingPageSize = 20
	maxFollowingPageSize     = 50

	// 实时热榜的候选发布时间窗口。只让最近 24 小时发布的 ready 视频进入实时榜。
	// 注意：互动统计目前按自然日聚合，因此分数统计窗口是近似的；
	// 如果需要严格 24 小时统计，需要再增加小时级统计桶。
	realtimeHotWindow = 24 * time.Hour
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

	chartDateLayout = "2006-01-02"
)

// FeedService 组合关注流、收藏流、热榜和个性化推荐所需的数据能力。
type FeedService struct {
	following  domain.FollowingFeedRepository
	favorites  domain.FavoriteFeedRepository
	hot        domain.HotFeedRepository
	recommend  domain.RecommendFeedRepository
	videoStats domain.FeedVideoStatsStore
	// newSessionID 生成推荐会话 ID，可在测试中替换为固定值。
	newSessionID func() (string, error)
	// now 提供当前时间，可在测试中固定以验证分数衰减和自然周期边界。
	now func() time.Time
}

// NewFeedService 注入各条流所需仓储和共享统计读取器。
func NewFeedService(
	following domain.FollowingFeedRepository,
	favorites domain.FavoriteFeedRepository,
	hot domain.HotFeedRepository,
	recommend domain.RecommendFeedRepository,
	videoStats domain.FeedVideoStatsStore,
) *FeedService {
	return &FeedService{
		following:    following,
		favorites:    favorites,
		hot:          hot,
		recommend:    recommend,
		videoStats:   videoStats,
		newSessionID: newRecommendSessionID,
		now:          time.Now,
	}
}

func normalizeFollowingLimit(limit int) int {
	if limit <= 0 {
		return defaultFollowingPageSize
	}
	if limit > maxFollowingPageSize {
		return maxFollowingPageSize
	}
	return limit
}

// FollowingPage 表示关注流/收藏流的游标分页结果。
type FollowingPage struct {
	Items      []domain.FeedVideo
	NextCursor int64
	HasMore    bool
}

// Following 查询当前用户关注对象发布的视频，并补齐统计和当前用户状态。
func (s *FeedService) Following(ctx context.Context, userID int64, cursor int64, limit int) (*FollowingPage, error) {
	limit = normalizeFollowingLimit(limit)
	rows, err := s.following.ListFollowing(ctx, userID, cursor, limit)
	if err != nil {
		return nil, fmt.Errorf("获取用户%d的关注流视频分页: %w", userID, err)
	}
	page := &FollowingPage{Items: rows}
	if len(rows) > limit {
		page.HasMore = true
		page.Items = rows[:limit]
	}
	if n := len(page.Items); n > 0 {
		page.NextCursor = page.Items[n-1].ID
	}
	if err := s.fillEngagementAndViews(ctx, page.Items); err != nil {
		return nil, err
	}
	if err := s.fillViewerState(ctx, userID, page.Items); err != nil {
		return nil, err
	}
	return page, nil
}

// Favorites 查询当前用户收藏的 ready 视频。
// 游标是 video_favorites.id，因此翻页顺序稳定，不受视频发布时间影响。
func (s *FeedService) Favorites(ctx context.Context, userID int64, cursor int64, limit int) (*FollowingPage, error) {
	limit = normalizeFollowingLimit(limit)
	rows, err := s.favorites.ListFavorites(ctx, userID, cursor, limit)
	if err != nil {
		return nil, fmt.Errorf("获取用户%d的收藏视频分页: %w", userID, err)
	}
	page := &FollowingPage{Items: rows}
	if len(rows) > limit {
		page.HasMore = true
		page.Items = rows[:limit]
	}
	if n := len(page.Items); n > 0 {
		page.NextCursor = page.Items[n-1].FavoriteID
	}
	if err := s.fillEngagementAndViews(ctx, page.Items); err != nil {
		return nil, err
	}
	if err := s.fillViewerState(ctx, userID, page.Items); err != nil {
		return nil, err
	}
	return page, nil
}

// fillEngagementAndViews 批量补齐当前互动总数和浏览量；Feed 页面不再逐条 COUNT。
func (s *FeedService) fillEngagementAndViews(ctx context.Context, items []domain.FeedVideo) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(items))
	for _, video := range items {
		ids = append(ids, video.ID)
	}
	engagementByVideoID, err := s.videoStats.EngagementCounts(ctx, ids)
	if err != nil {
		return fmt.Errorf("读取 Feed 视频互动总数: %w", err)
	}
	viewCounts, err := s.videoStats.ViewCounts(ctx, ids)
	if err != nil {
		return fmt.Errorf("读取 Feed 视频浏览量: %w", err)
	}
	for i := range items {
		video := &items[i]
		stats := engagementByVideoID[video.ID]
		video.LikeCount = stats.LikeCount
		video.FavoriteCount = stats.FavoriteCount
		video.CommentCount = stats.CommentCount
		video.ViewCount = viewCounts[video.ID]
	}
	return nil
}

// fillViewerState 批量补齐当前用户是否点赞/收藏；匿名访问跳过数据库查询。
func (s *FeedService) fillViewerState(ctx context.Context, userID int64, items []domain.FeedVideo) error {
	if userID <= 0 || len(items) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(items))
	for _, video := range items {
		ids = append(ids, video.ID)
	}
	likedIDs, favoritedIDs, err := s.viewerStateMaps(ctx, userID, ids)
	if err != nil {
		return err
	}
	for i := range items {
		_, items[i].LikedByMe = likedIDs[items[i].ID]
		_, items[i].FavoritedByMe = favoritedIDs[items[i].ID]
	}
	return nil
}

// viewerStateMaps 一次查询当前用户对本页视频的点赞/收藏状态。
func (s *FeedService) viewerStateMaps(ctx context.Context, userID int64, videoIDs []int64) (map[int64]struct{}, map[int64]struct{}, error) {
	likedIDs, err := s.videoStats.LikedVideoIDs(ctx, userID, videoIDs)
	if err != nil {
		return nil, nil, fmt.Errorf("读取用户%d的点赞状态: %w", userID, err)
	}
	favoritedIDs, err := s.videoStats.FavoritedVideoIDs(ctx, userID, videoIDs)
	if err != nil {
		return nil, nil, fmt.Errorf("读取用户%d的收藏状态: %w", userID, err)
	}
	return likedIDs, favoritedIDs, nil
}

// HotPage 是一份热榜结果及其时间窗口。
type HotPage struct {
	Board       domain.HotBoard
	WindowStart time.Time
	WindowEnd   time.Time
	Items       []domain.HotItem
}

// Hot 读取指定热榜，并附加榜单算分时的统计快照和当前用户状态。
func (s *FeedService) Hot(ctx context.Context, board domain.HotBoard, viewerID *int64) (*HotPage, error) {
	now := s.now()
	boardKey, windowStart, windowEnd, err := hotBoardWindow(board, now)
	if err != nil {
		return nil, err
	}
	entries, err := s.hot.Top(ctx, boardKey)
	if err != nil {
		return nil, fmt.Errorf("获取%s热榜失败: %w", board, err)
	}
	ids := make([]int64, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.VideoID)
	}
	feedVideos, err := s.hot.VideosByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("将视频id回源为feedvideo失败: %w", err)
	}
	byID := make(map[int64]domain.FeedVideo, len(feedVideos))
	for _, video := range feedVideos {
		byID[video.ID] = video
	}

	items := make([]domain.HotItem, 0, len(entries))
	for _, entry := range entries {
		feedVideo, ok := byID[entry.VideoID]
		if !ok {
			continue
		}
		feedVideo.LikeCount = entry.LikeCount
		feedVideo.FavoriteCount = entry.FavoriteCount
		feedVideo.CommentCount = entry.CommentCount
		feedVideo.ViewCount = entry.ViewCount
		items = append(items, domain.HotItem{Video: feedVideo, Score: entry.Score})
	}

	if viewerID != nil && len(items) > 0 {
		videoIDs := make([]int64, 0, len(items))
		for _, item := range items {
			videoIDs = append(videoIDs, item.Video.ID)
		}
		likedIDs, favoritedIDs, err := s.viewerStateMaps(ctx, *viewerID, videoIDs)
		if err != nil {
			return nil, err
		}
		for i := range items {
			_, items[i].Video.LikedByMe = likedIDs[items[i].Video.ID]
			_, items[i].Video.FavoritedByMe = favoritedIDs[items[i].Video.ID]
		}
	}
	return &HotPage{Board: board, WindowStart: windowStart, WindowEnd: windowEnd, Items: items}, nil
}

// hotBoardWindow 返回榜单 key 和展示窗口。
// 日榜/周榜使用固定自然周期；滚动热榜使用最近 N 天。
func hotBoardWindow(board domain.HotBoard, now time.Time) (string, time.Time, time.Time, error) {
	switch board {
	case domain.HotBoardRealtime:
		return string(domain.HotBoardRealtime), now.Add(-realtimeHotWindow), now, nil
	case domain.HotBoardDaily:
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		return "daily:" + day.Format(chartDateLayout), day, day.AddDate(0, 0, 1), nil
	case domain.HotBoardWeekly:
		weekStart := startOfWeek(now)
		return "weekly:" + isoWeekKey(weekStart), weekStart, weekStart.AddDate(0, 0, 7), nil
	default:
		return "", time.Time{}, time.Time{}, fmt.Errorf("未知热榜类型: %s", board)
	}
}

func startOfWeek(t time.Time) time.Time {
	weekday := int(t.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	return day.AddDate(0, 0, -(weekday - 1))
}

func isoWeekKey(t time.Time) string {
	year, week := t.ISOWeek()
	return fmt.Sprintf("%d-W%02d", year, week)
}

// RefreshHot 同时刷新滚动热榜、今日日榜和本周周榜。
func (s *FeedService) RefreshHot(ctx context.Context) error {
	now := s.now()
	var errs []error
	if err := s.refreshRealtimeHot(ctx, now); err != nil {
		errs = append(errs, err)
	}
	if err := s.refreshDailyHot(ctx, now); err != nil {
		errs = append(errs, err)
	}
	if err := s.refreshWeeklyHot(ctx, now); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// refreshRealtimeHot 用最近 24 小时发布且 ready 的视频计算滚动热榜。
// 候选发布时间窗口是精确的 24 小时；互动统计受日桶精度限制，会读到
// start/now 所在自然日的数据，因此分数是“24 小时候选 + 自然日近似统计”。
func (s *FeedService) refreshRealtimeHot(ctx context.Context, now time.Time) error {
	start := now.Add(-realtimeHotWindow)
	candidates, err := s.hot.ListPublishedCandidates(
		ctx,
		start,
		start.Format(chartDateLayout),
		now.Format(chartDateLayout),
		hotCandidateLimit,
	)
	if err != nil {
		return fmt.Errorf("获取滚动热榜候选: %w", err)
	}
	entries := s.buildHotEntries(candidates, now, true)
	if err := s.hot.Rebuild(ctx, string(domain.HotBoardRealtime), entries); err != nil {
		return fmt.Errorf("更新滚动热榜: %w", err)
	}
	return nil
}

// refreshDailyHot 用自然日内的互动增量计算日榜。
func (s *FeedService) refreshDailyHot(ctx context.Context, now time.Time) error {
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	candidates, err := s.hot.ListEngagedCandidates(
		ctx,
		day.Format(chartDateLayout),
		day.Format(chartDateLayout),
		hotCandidateLimit,
	)
	if err != nil {
		return fmt.Errorf("获取日榜候选: %w", err)
	}
	entries := s.buildHotEntries(candidates, now, false)
	if err := s.hot.Rebuild(ctx, "daily:"+day.Format(chartDateLayout), entries); err != nil {
		return fmt.Errorf("更新日榜: %w", err)
	}
	return nil
}

// refreshWeeklyHot 用周一到周日内的互动增量计算周榜。
func (s *FeedService) refreshWeeklyHot(ctx context.Context, now time.Time) error {
	weekStart := startOfWeek(now)
	weekEnd := weekStart.AddDate(0, 0, 6)
	candidates, err := s.hot.ListEngagedCandidates(
		ctx,
		weekStart.Format(chartDateLayout),
		weekEnd.Format(chartDateLayout),
		hotCandidateLimit,
	)
	if err != nil {
		return fmt.Errorf("获取周榜候选: %w", err)
	}
	entries := s.buildHotEntries(candidates, now, false)
	if err := s.hot.Rebuild(ctx, "weekly:"+isoWeekKey(weekStart), entries); err != nil {
		return fmt.Errorf("更新周榜: %w", err)
	}
	return nil
}

// buildHotEntries 将候选转成带统计快照的排名项。
func (s *FeedService) buildHotEntries(candidates []domain.HotCandidate, now time.Time, realtime bool) []domain.HotRankingEntry {
	entries := make([]domain.HotRankingEntry, 0, len(candidates))
	for _, candidate := range candidates {
		views := nonNegative(candidate.ViewCount)
		likes := nonNegative(candidate.LikeCount)
		favorites := nonNegative(candidate.FavoriteCount)
		comments := nonNegative(candidate.CommentCount)
		score := domain.HotPeriodScore(views, likes, favorites, comments)
		if realtime {
			score = domain.HotScore(views, likes, favorites, comments, candidate.PublishedAt, now)
		}
		entries = append(entries, domain.HotRankingEntry{
			VideoID:       candidate.VideoID,
			Score:         score,
			LikeCount:     likes,
			FavoriteCount: favorites,
			CommentCount:  comments,
			ViewCount:     views,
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
	return entries
}

func nonNegative(value int64) int64 {
	if value < 0 {
		return 0
	}
	return value
}

// RecommendPage 表示推荐会话中的一页结果。
type RecommendPage struct {
	Items      []domain.RecommendationItem
	NextCursor string
	HasMore    bool
}

func normalizeRecommendLimit(limit int) int {
	if limit <= 0 {
		return defaultRecommendPageSize
	}
	if limit > maxRecommendPageSize {
		return maxRecommendPageSize
	}
	return limit
}

func newRecommendSessionID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成推荐会话随机数: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func encodeRecommendCursor(sessionID string, offset int64) (string, error) {
	raw := sessionID + ":" + strconv.FormatInt(offset, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw)), nil
}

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
func (s *FeedService) Recommend(ctx context.Context, userID int64, cursor string, limit int) (*RecommendPage, error) {
	limit = normalizeRecommendLimit(limit)

	var sessionID string
	var offset int64
	if cursor == "" {
		id, err := s.newSessionID()
		if err != nil {
			return nil, fmt.Errorf("生成推荐会话ID: %w", err)
		}
		sessionID = id

		since := s.now().AddDate(0, 0, -recommendWindowDays)
		candidates, err := s.recommend.RecentPublished(ctx, since, recommendCandidateLimit)
		if err != nil {
			return nil, fmt.Errorf("获取推荐候选视频: %w", err)
		}
		ids := make([]int64, 0, len(candidates))
		for _, candidate := range candidates {
			ids = append(ids, candidate.VideoID)
		}

		engagementByVideoID, err := s.videoStats.EngagementCounts(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("读取推荐候选视频的互动计数: %w", err)
		}
		viewCounts, err := s.videoStats.ViewCounts(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("读取推荐候选视频浏览量: %w", err)
		}
		authorInterestSets, err := s.recommend.AuthorInterestSets(ctx, userID)
		if err != nil {
			return nil, fmt.Errorf("读取用户%d的兴趣信号: %w", userID, err)
		}

		entries := make([]domain.RecommendationEntry, 0, len(candidates))
		for _, candidate := range candidates {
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
				engagement.FavoriteCount,
				engagement.CommentCount,
				authorInterestSets,
				candidate.PublishedAt,
				now,
			)

			reasons := make([]string, 0, 6)
			if _, ok := authorInterestSets.FollowedAuthorIDs[candidate.UserID]; ok {
				reasons = append(reasons, "followed_author")
			}
			if _, ok := authorInterestSets.LikedAuthorIDs[candidate.UserID]; ok {
				reasons = append(reasons, "liked_author")
			}
			if _, ok := authorInterestSets.FavoritedAuthorIDs[candidate.UserID]; ok {
				reasons = append(reasons, "favorited_author")
			}
			if _, ok := authorInterestSets.CommentedAuthorIDs[candidate.UserID]; ok {
				reasons = append(reasons, "commented_author")
			}
			if engagement.LikeCount > 100 || engagement.CommentCount > 10 || engagement.FavoriteCount > 50 {
				reasons = append(reasons, "engagement")
			}
			ageHours := now.Sub(candidate.PublishedAt).Hours()
			if ageHours < 0 {
				ageHours = 0
			}
			if ageHours < 24 {
				reasons = append(reasons, "fresh_content")
			}

			entries = append(entries, domain.RecommendationEntry{
				VideoID:       candidate.VideoID,
				Score:         score,
				Reasons:       reasons,
				LikeCount:     engagement.LikeCount,
				FavoriteCount: engagement.FavoriteCount,
				CommentCount:  engagement.CommentCount,
				ViewCount:     views,
			})
		}
		sort.SliceStable(entries, func(i, j int) bool {
			if entries[i].Score != entries[j].Score {
				return entries[i].Score > entries[j].Score
			}
			return entries[i].VideoID > entries[j].VideoID
		})
		if len(entries) == 0 {
			return &RecommendPage{}, nil
		}
		if err := s.recommend.Reset(ctx, userID, sessionID, entries); err != nil {
			return nil, fmt.Errorf("保存推荐会话: %w", err)
		}
	} else {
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

	entries, hasMore, err := s.recommend.Page(ctx, userID, sessionID, offset, limit)
	if err != nil {
		return nil, fmt.Errorf("读取推荐会话分页: %w", err)
	}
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
			continue
		}
		video.LikeCount = entry.LikeCount
		video.FavoriteCount = entry.FavoriteCount
		video.CommentCount = entry.CommentCount
		video.ViewCount = entry.ViewCount
		items = append(items, domain.RecommendationItem{
			Video:   video,
			Score:   entry.Score,
			Reasons: entry.Reasons,
		})
	}
	if len(items) > 0 {
		videoIDs := make([]int64, 0, len(items))
		for _, item := range items {
			videoIDs = append(videoIDs, item.Video.ID)
		}
		likedIDs, favoritedIDs, err := s.viewerStateMaps(ctx, userID, videoIDs)
		if err != nil {
			return nil, err
		}
		for i := range items {
			_, items[i].Video.LikedByMe = likedIDs[items[i].Video.ID]
			_, items[i].Video.FavoritedByMe = favoritedIDs[items[i].Video.ID]
		}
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

// StartHotFeedRefresh 启动热榜后台刷新循环，并返回可等待的退出信号。
func StartHotFeedRefresh(ctx context.Context, svc *FeedService, interval time.Duration, log *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := svc.RefreshHot(ctx); err != nil {
			log.Warn("热榜启动时刷新", "error", err)
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := svc.RefreshHot(ctx); err != nil {
					log.Warn("热榜刷新失败", "error", err)
				}
			}
		}
	}()
	return done
}
