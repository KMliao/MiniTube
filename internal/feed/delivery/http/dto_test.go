package http

import (
	"MiniTube/internal/feed/domain"
	"encoding/json"
	"testing"
)

func TestFeedVideoResponseIncludesFalseLikeStateForAnonymousViewer(t *testing.T) {
	response := NewFeedVideoResponse(domain.FeedVideo{
		ID: 7, LikeCount: 12, FavoriteCount: 3, CommentCount: 4, ViewCount: 90,
	})
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(encoded, &body); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if value, exists := body["liked_by_me"]; !exists || value != false {
		t.Fatalf("匿名响应应明确返回 liked_by_me=false: %s", encoded)
	}
	if value, exists := body["favorited_by_me"]; !exists || value != false {
		t.Fatalf("匿名响应应明确返回 favorited_by_me=false: %s", encoded)
	}
	if body["like_count"] != float64(12) || body["favorite_count"] != float64(3) ||
		body["comment_count"] != float64(4) || body["view_count"] != float64(90) {
		t.Fatalf("响应计数不正确: %s", encoded)
	}
}

func TestFeedVideoResponseIncludesFalseLikeStateForLoggedInViewer(t *testing.T) {
	response := NewFeedVideoResponse(domain.FeedVideo{ID: 8, LikedByMe: false})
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
