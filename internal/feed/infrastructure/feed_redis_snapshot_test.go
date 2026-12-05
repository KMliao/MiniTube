package infrastructure

import (
	"MiniTube/internal/feed/domain"
	"fmt"
	"strings"
	"testing"
)

func TestHotRankingMemberRoundTripKeepsStatsSnapshot(t *testing.T) {
	want := domain.HotRankingEntry{
		VideoID: 17, Score: 9.5, LikeCount: 12, FavoriteCount: 6, CommentCount: 3, ViewCount: 80,
	}
	encoded, err := encodeHotRankingMember(want)
	if err != nil {
		t.Fatalf("encodeHotRankingMember() error = %v", err)
	}
	got, err := decodeHotRankingMember(encoded)
	if err != nil {
		t.Fatalf("decodeHotRankingMember() error = %v", err)
	}
	if got.VideoID != want.VideoID || got.LikeCount != want.LikeCount || got.FavoriteCount != want.FavoriteCount ||
		got.CommentCount != want.CommentCount || got.ViewCount != want.ViewCount {
		t.Fatalf("Redis member 统计快照不匹配: got=%+v want=%+v", got, want)
	}
}

func TestHotRankingMemberRejectsLegacyFormats(t *testing.T) {
	legacyMembers := []string{
		fmt.Sprintf("%020d", 23),
		`{"order_id":"00000000000000000023","video_id":23,"like_count":5,"comment_count":2,"view_count":8}`,
		`{"snapshot_version":1,"order_id":"00000000000000000023","video_id":23,"like_count":5,"comment_count":2,"view_count":8}`,
	}
	for _, member := range legacyMembers {
		t.Run(member, func(t *testing.T) {
			if _, err := decodeHotRankingMember(member); err == nil {
				t.Fatalf("旧热榜 member 被接受: %s", member)
			}
		})
	}
}

func TestRecommendMemberRoundTripKeepsStatsSnapshot(t *testing.T) {
	want := domain.RecommendationEntry{
		VideoID: 29, Score: 17.25, Reasons: []string{"engagement", "fresh_content"},
		LikeCount: 6, FavoriteCount: 3, CommentCount: 4, ViewCount: 111,
	}
	encoded, err := encodeRecommendMember(want)
	if err != nil {
		t.Fatalf("encodeRecommendMember() error = %v", err)
	}
	got, err := decodeRecommendMember(encoded)
	if err != nil {
		t.Fatalf("decodeRecommendMember() error = %v", err)
	}
	if got.VideoID != want.VideoID || got.LikeCount != want.LikeCount || got.FavoriteCount != want.FavoriteCount ||
		got.CommentCount != want.CommentCount || got.ViewCount != want.ViewCount {
		t.Fatalf("Redis member 统计快照不匹配: got=%+v want=%+v", got, want)
	}
	if strings.Join(got.Reasons, ",") != strings.Join(want.Reasons, ",") {
		t.Fatalf("推荐理由不匹配: got=%v want=%v", got.Reasons, want.Reasons)
	}
}

func TestRecommendMemberRejectsLegacySnapshot(t *testing.T) {
	legacy := fmt.Sprintf(`{"order_id":"%020d","video_id":%d,"reasons":["engagement"]}`, 31, 31)
	if _, err := decodeRecommendMember(legacy); err == nil {
		t.Fatalf("缺少统计快照版本的旧推荐 member 被接受: %s", legacy)
	}
}

func TestFeedRedisKeysHaveNoVersionSuffix(t *testing.T) {
	if hotFeedKeyPrefix != "feed:hot:" {
		t.Fatalf("热榜 key 前缀 = %q, want feed:hot:", hotFeedKeyPrefix)
	}
	if got := recommendKey(7, "session"); got != "feed:recommend:7:session" {
		t.Fatalf("推荐会话 key = %q", got)
	}
	if viewKey != "videos:views" {
		t.Fatalf("旧浏览量 key = %q, want videos:views", viewKey)
	}
}
