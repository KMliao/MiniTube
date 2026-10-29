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
	engagementCalls int
	likedCalls      int
}

func (f *feedTestStats) Engagement(_ context.Context, ids []int64) (map[int64]domain.FeedVideoEngagement, error) {
	f.engagementCalls++
	result := make(map[int64]domain.FeedVideoEngagement, len(ids))
	for _, id := range ids {
		result[id] = f.engagement[id]
	}
	return result, nil
}

func (f *feedTestStats) LikedVideoIDs(_ context.Context, _ int64, ids []int64) (map[int64]struct{}, error) {
	f.likedCalls++
	result := make(map[int64]struct{})
	for _, id := range ids {
		if _, ok := f.liked[id]; ok {
			result[id] = struct{}{}
		}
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

type feedTestHotStore struct {
	candidates []domain.HotCandidateStats
	videos     []domain.FeedVideo
}

func (f *feedTestHotStore) RecentPublished(_ context.Context, _ time.Time, _ int) ([]domain.HotCandidateStats, error) {
	return append([]domain.HotCandidateStats(nil), f.candidates...), nil
}

func (f *feedTestHotStore) VideosByIDs(_ context.Context, ids []int64) ([]domain.FeedVideo, error) {
	return videosMatchingIDs(f.videos, ids), nil
}

type feedTestRanking struct {
	entries []domain.HotRankingEntry
	rebuilt []domain.HotRankingEntry
}

func (f *feedTestRanking) Top(context.Context) ([]domain.HotRankingEntry, error) {
	return append([]domain.HotRankingEntry(nil), f.entries...), nil
}

func (f *feedTestRanking) Rebuild(_ context.Context, entries []domain.HotRankingEntry) error {
	f.rebuilt = append([]domain.HotRankingEntry(nil), entries...)
	return nil
}

type feedTestViews map[int64]int64

func (f feedTestViews) ViewCounts(_ context.Context, ids []int64) (map[int64]int64, error) {
	result := make(map[int64]int64, len(ids))
	for _, id := range ids {
		result[id] = f[id]
	}
	return result, nil
}

type feedTestRecommendStore struct {
	candidates []domain.RecommendCandidateStats
	interest   domain.ViewerInterest
	videos     []domain.FeedVideo
}

func (f *feedTestRecommendStore) RecentPublished(_ context.Context, _ time.Time, _ int) ([]domain.RecommendCandidateStats, error) {
	return append([]domain.RecommendCandidateStats(nil), f.candidates...), nil
}

func (f *feedTestRecommendStore) ViewerInterest(context.Context, int64) (domain.ViewerInterest, error) {
	return f.interest, nil
}

func (f *feedTestRecommendStore) VideosByIDs(_ context.Context, ids []int64) ([]domain.FeedVideo, error) {
	return videosMatchingIDs(f.videos, ids), nil
}

type feedTestSessions struct {
	saved   []domain.RecommendationEntry
	more    bool
	resetID string
}

func (f *feedTestSessions) Reset(_ context.Context, _ int64, sessionID string, entries []domain.RecommendationEntry) error {
	f.resetID = sessionID
	f.saved = append([]domain.RecommendationEntry(nil), entries...)
	return nil
}

func (f *feedTestSessions) Page(_ context.Context, _ int64, _ string, offset int64, limit int) ([]domain.RecommendationEntry, bool, error) {
	end := offset + int64(limit)
	if end > int64(len(f.saved)) {
		end = int64(len(f.saved))
	}
	if offset > int64(len(f.saved)) {
		offset = int64(len(f.saved))
	}
	return append([]domain.RecommendationEntry(nil), f.saved[offset:end]...), f.more, nil
}

func videosMatchingIDs(videos []domain.FeedVideo, ids []int64) []domain.FeedVideo {
	selected := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		selected[id] = struct{}{}
	}
	result := make([]domain.FeedVideo, 0, len(ids))
	for _, video := range videos {
		if _, ok := selected[video.ID]; ok {
			result = append(result, video)
		}
	}
	return result
}

func TestFollowingPopulatesEngagementViewsAndViewerLike(t *testing.T) {
	rows := []domain.FeedVideo{{ID: 20}, {ID: 19}}
	following := &feedTestFollowing{rows: rows}
	stats := &feedTestStats{
		engagement: map[int64]domain.FeedVideoEngagement{
			20: {LikeCount: 7, CommentCount: 3},
		},
		liked: map[int64]struct{}{20: {}},
	}
	views := feedTestViews{20: 41}
	svc := NewFeedService(following, stats, nil, nil, views, nil, views, nil)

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
	if video.LikedByMe == nil || !*video.LikedByMe {
		t.Fatalf("当前用户点赞状态不正确: %+v", video.LikedByMe)
	}
}

func TestRefreshHotWritesTheScoringStatsSnapshot(t *testing.T) {
	now := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	publishedAt := now.Add(-4 * time.Hour)
	store := &feedTestHotStore{candidates: []domain.HotCandidateStats{{
		VideoID: 31, PublishedAt: publishedAt, Likes: 8, Comments: 2,
	}}}
	ranking := &feedTestRanking{}
	views := feedTestViews{31: 47}
	svc := NewFeedService(nil, &feedTestStats{}, store, ranking, views, nil, views, nil)
	svc.now = func() time.Time { return now }

	if err := svc.RefreshHot(context.Background()); err != nil {
		t.Fatalf("RefreshHot() error = %v", err)
	}
	if len(ranking.rebuilt) != 1 {
		t.Fatalf("Rebuild收到 %d 条热榜数据，期望 1 条", len(ranking.rebuilt))
	}
	entry := ranking.rebuilt[0]
	if entry.VideoID != 31 || entry.LikeCount != 8 || entry.CommentCount != 2 || entry.ViewCount != 47 {
		t.Fatalf("热榜未保存算分时的统计快照: %+v", entry)
	}
	wantScore := domain.HotScore(47, 8, 2, publishedAt, now)
	if entry.Score != wantScore {
		t.Fatalf("热榜分数 = %v, want %v", entry.Score, wantScore)
	}
}

func TestHotUsesStoredSnapshotWithoutLegacyStatsFallback(t *testing.T) {
	stats := &feedTestStats{engagement: map[int64]domain.FeedVideoEngagement{
		42: {LikeCount: 900, CommentCount: 800},
	}}
	ranking := &feedTestRanking{entries: []domain.HotRankingEntry{{
		VideoID: 42, Score: 12.5, LikeCount: 4, CommentCount: 3, ViewCount: 21,
	}}}
	store := &feedTestHotStore{videos: []domain.FeedVideo{{ID: 42, Status: "ready"}}}
	views := feedTestViews{42: 700}
	svc := NewFeedService(nil, stats, store, ranking, views, nil, views, nil)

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
	if video.LikedByMe != nil {
		t.Fatalf("匿名访问的 LikedByMe 应为 nil，实际为 %v", video.LikedByMe)
	}
}

func TestRecommendPersistsAndReturnsTheScoringStatsSnapshot(t *testing.T) {
	now := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	store := &feedTestRecommendStore{
		candidates: []domain.RecommendCandidateStats{
			{VideoID: 51, UserID: 2, PublishedAt: now.Add(-2 * time.Hour), Likes: 6, Comments: 4},
			{VideoID: 52, UserID: 1, PublishedAt: now, Likes: 100, Comments: 100}, // 不推荐当前用户自己的视频
		},
		videos: []domain.FeedVideo{{ID: 51, UserID: 2, Status: "ready"}},
	}
	stats := &feedTestStats{liked: map[int64]struct{}{51: {}}}
	sessions := &feedTestSessions{}
	views := feedTestViews{51: 37, 52: 99}
	svc := NewFeedService(nil, stats, nil, nil, views, store, views, sessions)
	svc.now = func() time.Time { return now }
	svc.newSessionID = func() (string, error) { return "0123456789abcdef0123456789abcdef", nil }

	page, err := svc.Recommend(context.Background(), 1, "", 10)
	if err != nil {
		t.Fatalf("Recommend() error = %v", err)
	}
	if len(sessions.saved) != 1 || sessions.saved[0].VideoID != 51 {
		t.Fatalf("推荐会话快照不正确: %+v", sessions.saved)
	}
	if got := sessions.saved[0]; got.LikeCount != 6 || got.CommentCount != 4 || got.ViewCount != 37 {
		t.Fatalf("推荐会话没有保存算分时的计数: %+v", got)
	}
	if len(page.Items) != 1 {
		t.Fatalf("Recommend() 返回 %d 条视频，期望 1 条", len(page.Items))
	}
	video := page.Items[0].Video
	if video.LikeCount != 6 || video.CommentCount != 4 || video.ViewCount != 37 {
		t.Fatalf("推荐流展示值没有使用会话快照: %+v", video)
	}
	if video.LikedByMe == nil || !*video.LikedByMe {
		t.Fatalf("已登录用户点赞状态不正确: %+v", video.LikedByMe)
	}
	if stats.engagementCalls != 0 {
		t.Fatalf("推荐流不应回查互动数，Engagement 调用次数 = %d", stats.engagementCalls)
	}
}
