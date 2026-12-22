package chat

import (
	"time"

	"github.com/duycuong/rpg-mmo/shared/ratelimit"
)

// ADR-37 allows one chat message per second with a burst of five, per user.
const (
	ChatSendRatePerSec = 1.0
	ChatSendBurst      = 5
	// ChatSendIdleTTL exceeds the five-second refill time, so eviction cannot
	// reset a depleted bucket before it would have refilled naturally.
	ChatSendIdleTTL = 10 * time.Minute
)

// Limiter is injected into hooks, allowing deterministic clocks in tests.
type Limiter interface {
	AllowAt(userID string, now time.Time) bool
}

// NewSendLimiter constructs a per-process, per-user limiter. With N Nakama
// instances, a user can send at N times the configured rate; a shared Redis
// counter is the production upgrade when a cluster-wide quota is required.
// The owner controls cleanup via StartCleanup/Stop or periodic Cleanup calls.
func NewSendLimiter() *ratelimit.Limiter {
	return ratelimit.NewLimiter(ChatSendRatePerSec, ChatSendBurst, ChatSendIdleTTL)
}
