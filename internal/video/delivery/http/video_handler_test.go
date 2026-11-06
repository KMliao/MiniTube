package videohttp

import "testing"

func TestValidPlaybackSessionID(t *testing.T) {
	tests := []struct {
		name string
		id   string
		want bool
	}{
		{name: "uuid", id: "550e8400-e29b-41d4-a716-446655440000", want: true},
		{name: "safe custom id", id: "play_session_123456", want: true},
		{name: "too short", id: "short", want: false},
		{name: "contains separator", id: "play:session:123456", want: false},
		{name: "contains whitespace", id: "play session 123456", want: false},
		{name: "too long", id: "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZxyz", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := validPlaybackSessionID(tt.id); got != tt.want {
				t.Fatalf("validPlaybackSessionID(%q) = %v, want %v", tt.id, got, tt.want)
			}
		})
	}
}
