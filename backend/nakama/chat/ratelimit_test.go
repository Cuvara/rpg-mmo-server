package chat

import (
	"testing"
	"time"
)

func TestSendLimiter(t *testing.T) {
	base := time.Date(2026, time.December, 22, 12, 0, 0, 0, time.UTC)
	type sendStep struct {
		user  string
		after time.Duration
		want  bool
	}
	for _, tt := range []struct {
		name  string
		steps []sendStep
	}{
		{"burst", []sendStep{
			{"alice", 0, true}, {"alice", 0, true}, {"alice", 0, true}, {"alice", 0, true}, {"alice", 0, true}, {"alice", 0, false},
		}},
		{"refill", []sendStep{
			{"alice", 0, true}, {"alice", 0, true}, {"alice", 0, true}, {"alice", 0, true}, {"alice", 0, true},
			{"alice", 500 * time.Millisecond, false}, {"alice", time.Second, true}, {"alice", time.Second, false},
		}},
		{"per user", []sendStep{
			{"alice", 0, true}, {"alice", 0, true}, {"alice", 0, true}, {"alice", 0, true}, {"alice", 0, true}, {"alice", 0, false},
			{"bob", 0, true}, {"bob", 0, true}, {"bob", 0, true}, {"bob", 0, true}, {"bob", 0, true}, {"bob", 0, false},
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var limiter Limiter = NewSendLimiter()
			for i, step := range tt.steps {
				if got := limiter.AllowAt(step.user, base.Add(step.after)); got != step.want {
					t.Fatalf("step %d AllowAt(%q, %v) = %v, want %v", i, step.user, step.after, got, step.want)
				}
			}
		})
	}
}
