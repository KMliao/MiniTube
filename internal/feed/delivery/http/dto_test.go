package http

import (
	"MiniTube/internal/feed/domain"
	"encoding/json"
	"testing"
)

func TestFeedVideoResponseOmitsLikeStateForAnonymousViewer(t *testing.T) {
	response := NewFeedVideoResponse(domain.FeedVideo{
		ID: 7, LikeCount: 12, CommentCount: 4, ViewCount: 90,
	})
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(encoded, &body); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if _, exists := body["liked_by_me"]; exists {
		t.Fatalf("匿名响应不应包含 liked_by_me: %s", encoded)
	}
	if body["like_count"] != float64(12) || body["comment_count"] != float64(4) || body["view_count"] != float64(90) {
		t.Fatalf("响应计数不正确: %s", encoded)
	}
}

func TestFeedVideoResponseIncludesFalseLikeStateForLoggedInViewer(t *testing.T) {
	liked := false
	response := NewFeedVideoResponse(domain.FeedVideo{ID: 8, LikedByMe: &liked})
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(encoded, &body); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	value, exists := body["liked_by_me"]
	if !exists || value != false {
		t.Fatalf("已登录但未点赞时应明确返回 liked_by_me=false: %s", encoded)
	}
}
