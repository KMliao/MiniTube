package infrastructure

import (
	"MiniTube/internal/feed/domain"
	"testing"
)

func TestMergeFollowingVideosDeduplicatesAndKeepsIDDescOrder(t *testing.T) {
	inbox := []domain.FeedVideo{{ID: 50}, {ID: 40}, {ID: 30}, {ID: 10}}
	pull := []domain.FeedVideo{{ID: 45}, {ID: 40}, {ID: 20}}

	merged := mergeFollowingVideos(inbox, pull, 5)
	want := []int64{50, 45, 40, 30, 20}
	if len(merged) != len(want) {
		t.Fatalf("合并结果数量 = %d, want %d: %+v", len(merged), len(want), merged)
	}
	for i, id := range want {
		if merged[i].ID != id {
			t.Fatalf("合并结果[%d] = %d, want %d: %+v", i, merged[i].ID, id, merged)
		}
	}
}

func TestMergeFollowingVideosTruncatesAtLimit(t *testing.T) {
	inbox := []domain.FeedVideo{{ID: 30}, {ID: 10}}
	pull := []domain.FeedVideo{{ID: 25}, {ID: 20}}

	merged := mergeFollowingVideos(inbox, pull, 3)
	want := []int64{30, 25, 20}
	if len(merged) != len(want) {
		t.Fatalf("合并结果数量 = %d, want %d: %+v", len(merged), len(want), merged)
	}
	for i, id := range want {
		if merged[i].ID != id {
			t.Fatalf("合并结果[%d] = %d, want %d", i, merged[i].ID, id)
		}
	}
}
