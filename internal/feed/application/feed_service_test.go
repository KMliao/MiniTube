package application

import (
	"MiniTube/internal/feed/domain"
	"context"
	"testing"
	"time"
)

type feedTestStats struct {
	engagement      map[int64]domain.FeedVideoEngagement
	liked           map[int64]struct{}
	views           map[int64]int64
	engagementCalls int
	likedCalls      int
}

func (f *feedTestStats) EngagementCounts(_ context.Context, videoIDs []int64) (map[int64]domain.FeedVideoEngagement, error) {
	f.engagementCalls++
	result := make(map[int64]domain.FeedVideoEngagement, len(videoIDs))
	for _, videoID := range videoIDs {
		result[videoID] = f.engagement[videoID]
	}
	return result, nil
}

func (f *feedTestStats) LikedVideoIDs(_ context.Context, _ int64, videoIDs []int64) (map[int64]struct{}, error) {
	f.likedCalls++
	result := make(map[int64]struct{})
	for _, videoID := range videoIDs {
		if _, ok := f.liked[videoID]; ok {
			result[videoID] = struct{}{}
		}
	}
	return result, nil
}

func (f *feedTestStats) ViewCounts(_ context.Context, videoIDs []int64) (map[int64]int64, error) {
	result := make(map[int64]int64, len(videoIDs))
	for _, videoID := range videoIDs {
		result[videoID] = f.views[videoID]
	}
	return result, nil
}

type feedTestFollowing struct {
	rows      []domain.FeedVideo
	lastLimit int
}

func (f *feedTestFollowing) ListFollowing(_ context.Context, _, _ int64, limit int) ([]domain.FeedVideo, error) {
	f.lastLimit = limit
	return append([]domain.FeedVideo(nil), f.rows...), nil
}

type feedTestHotRepository struct {
	candidates []domain.HotCandidate
	videos     []domain.FeedVideo
	entries    []domain.HotRankingEntry
	rebuilt    []domain.HotRankingEntry
}

func (f *feedTestHotRepository) RecentPublished(_ context.Context, _ time.Time, _ int) ([]domain.HotCandidate, error) {
	return append([]domain.HotCandidate(nil), f.candidates...), nil
}

func (f *feedTestHotRepository) VideosByIDs(_ context.Context, videoIDs []int64) ([]domain.FeedVideo, error) {
	return videosMatchingIDs(f.videos, videoIDs), nil
}

func (f *feedTestHotRepository) Top(context.Context) ([]domain.HotRankingEntry, error) {
	return append([]domain.HotRankingEntry(nil), f.entries...), nil
}

func (f *feedTestHotRepository) Rebuild(_ context.Context, entries []domain.HotRankingEntry) error {
	f.rebuilt = append([]domain.HotRankingEntry(nil), entries...)
	return nil
}

type feedTestRecommendRepository struct {
	candidates []domain.RecommendCandidate
	interest   domain.ViewerAuthorInterestSets
	videos     []domain.FeedVideo
	saved      []domain.RecommendationEntry
	more       bool
	resetID    string
}

func (f *feedTestRecommendRepository) RecentPublished(_ context.Context, _ time.Time, _ int) ([]domain.RecommendCandidate, error) {
	return append([]domain.RecommendCandidate(nil), f.candidates...), nil
}

func (f *feedTestRecommendRepository) AuthorInterestSets(context.Context, int64) (domain.ViewerAuthorInterestSets, error) {
	return f.interest, nil
}

func (f *feedTestRecommendRepository) VideosByIDs(_ context.Context, videoIDs []int64) ([]domain.FeedVideo, error) {
	return videosMatchingIDs(f.videos, videoIDs), nil
}

func (f *feedTestRecommendRepository) Reset(_ context.Context, _ int64, sessionID string, entries []domain.RecommendationEntry) error {
	f.resetID = sessionID
	f.saved = append([]domain.RecommendationEntry(nil), entries...)
	return nil
}

func (f *feedTestRecommendRepository) Page(_ context.Context, _ int64, _ string, offset int64, limit int) ([]domain.RecommendationEntry, bool, error) {
	end := offset + int64(limit)
	if end > int64(len(f.saved)) {
		end = int64(len(f.saved))
	}
	if offset > int64(len(f.saved)) {
		offset = int64(len(f.saved))
	}
	return append([]domain.RecommendationEntry(nil), f.saved[offset:end]...), f.more, nil
}

func videosMatchingIDs(videos []domain.FeedVideo, videoIDs []int64) []domain.FeedVideo {
	selected := make(map[int64]struct{}, len(videoIDs))
	for _, videoID := range videoIDs {
		selected[videoID] = struct{}{}
	}
	result := make([]domain.FeedVideo, 0, len(videoIDs))
	for _, video := range videos {
		if _, ok := selected[video.ID]; ok {
			result = append(result, video)
		}
	}
	return result
}

func TestFollowingPopulatesEngagementViewsAndViewerLike(t *testing.T) {
	stats := &feedTestStats{
		engagement: map[int64]domain.FeedVideoEngagement{20: {LikeCount: 7, CommentCount: 3}},
		liked:      map[int64]struct{}{20: {}},
		views:      map[int64]int64{20: 41},
	}
	following := &feedTestFollowing{rows: []domain.FeedVideo{{ID: 20}, {ID: 19}}}
	svc := NewFeedService(following, nil, nil, stats)

	page, err := svc.Following(context.Background(), 5, 0, 1)
	if err != nil {
		t.Fatalf("Following() error = %v", err)
	}
	if following.lastLimit != 1 || !page.HasMore || page.NextCursor != 20 || len(page.Items) != 1 {
		t.Fatalf("分页结果不正确: limit=%d page=%+v", following.lastLimit, page)
	}
	video := page.Items[0]
	if video.LikeCount != 7 || video.CommentCount != 3 || video.ViewCount != 41 {
		t.Fatalf("统计快照不正确: %+v", video)
	}
	if !video.LikedByMe {
		t.Fatalf("当前用户点赞状态不正确: %+v", video.LikedByMe)
	}
}

func TestRefreshHotWritesTheScoringStatsSnapshot(t *testing.T) {
	now := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	publishedAt := now.Add(-4 * time.Hour)
	stats := &feedTestStats{
		engagement: map[int64]domain.FeedVideoEngagement{31: {LikeCount: 8, CommentCount: 2}},
		views:      map[int64]int64{31: 47},
	}
	hot := &feedTestHotRepository{
		candidates: []domain.HotCandidate{{VideoID: 31, PublishedAt: publishedAt}},
	}
	svc := NewFeedService(nil, hot, nil, stats)
	svc.now = func() time.Time { return now }

	if err := svc.RefreshHot(context.Background()); err != nil {
		t.Fatalf("RefreshHot() error = %v", err)
	}
	if len(hot.rebuilt) != 1 {
		t.Fatalf("Rebuild 收到 %d 条热榜数据，期望 1 条", len(hot.rebuilt))
	}
	entry := hot.rebuilt[0]
	if entry.VideoID != 31 || entry.LikeCount != 8 || entry.CommentCount != 2 || entry.ViewCount != 47 {
		t.Fatalf("热榜未保存算分时的统计快照: %+v", entry)
	}
	wantScore := domain.HotScore(47, 8, 2, publishedAt, now)
	if entry.Score != wantScore {
		t.Fatalf("热榜分数 = %v, want %v", entry.Score, wantScore)
	}
}

func TestHotUsesStoredSnapshotWithoutRealtimeEngagementQuery(t *testing.T) {
	stats := &feedTestStats{engagement: map[int64]domain.FeedVideoEngagement{
		42: {LikeCount: 900, CommentCount: 800},
	}}
	hot := &feedTestHotRepository{
		entries: []domain.HotRankingEntry{{VideoID: 42, Score: 12.5, LikeCount: 4, CommentCount: 3, ViewCount: 21}},
		videos:  []domain.FeedVideo{{ID: 42, Status: "ready"}},
	}
	svc := NewFeedService(nil, hot, nil, stats)

	items, err := svc.Hot(context.Background(), nil)
	if err != nil {
		t.Fatalf("Hot() error = %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("Hot() 返回 %d 条视频，期望 1 条", len(items))
	}
	video := items[0].Video
	if video.LikeCount != 4 || video.CommentCount != 3 || video.ViewCount != 21 {
		t.Fatalf("Hot() 未使用榜单保存的统计快照: %+v", video)
	}
	if stats.engagementCalls != 0 || stats.likedCalls != 0 {
		t.Fatalf("匿名 Hot 不应读取旧统计或点赞状态: engagement=%d liked=%d", stats.engagementCalls, stats.likedCalls)
	}
	if video.LikedByMe {
		t.Fatalf("匿名访问的 LikedByMe 应为 false，实际为 %v", video.LikedByMe)
	}
}

func TestRecommendPersistsAndReturnsTheScoringStatsSnapshot(t *testing.T) {
	now := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	stats := &feedTestStats{
		engagement: map[int64]domain.FeedVideoEngagement{
			51: {LikeCount: 6, CommentCount: 4},
			52: {LikeCount: 100, CommentCount: 100},
		},
		liked: map[int64]struct{}{51: {}},
		views: map[int64]int64{51: 37, 52: 99},
	}
	recommend := &feedTestRecommendRepository{
		candidates: []domain.RecommendCandidate{
			{VideoID: 51, UserID: 2, PublishedAt: now.Add(-2 * time.Hour)},
			{VideoID: 52, UserID: 1, PublishedAt: now}, // 不推荐当前用户自己的视频。
		},
		videos: []domain.FeedVideo{{ID: 51, UserID: 2, Status: "ready"}},
	}
	svc := NewFeedService(nil, nil, recommend, stats)
	svc.now = func() time.Time { return now }
	svc.newSessionID = func() (string, error) { return "0123456789abcdef0123456789abcdef", nil }

	page, err := svc.Recommend(context.Background(), 1, "", 10)
	if err != nil {
		t.Fatalf("Recommend() error = %v", err)
	}
	if len(recommend.saved) != 1 || recommend.saved[0].VideoID != 51 {
		t.Fatalf("推荐会话快照不正确: %+v", recommend.saved)
	}
	if got := recommend.saved[0]; got.LikeCount != 6 || got.CommentCount != 4 || got.ViewCount != 37 {
		t.Fatalf("推荐会话没有保存算分时的计数: %+v", got)
	}
	if len(page.Items) != 1 {
		t.Fatalf("Recommend() 返回 %d 条视频，期望 1 条", len(page.Items))
	}
	video := page.Items[0].Video
	if video.LikeCount != 6 || video.CommentCount != 4 || video.ViewCount != 37 {
		t.Fatalf("推荐流展示值没有使用会话快照: %+v", video)
	}
	if !video.LikedByMe {
		t.Fatalf("已登录用户点赞状态不正确: %+v", video.LikedByMe)
	}
	if stats.engagementCalls != 1 {
		t.Fatalf("推荐流新建会话时应批量查询一次互动数，EngagementCounts 调用次数 = %d", stats.engagementCalls)
	}
}
