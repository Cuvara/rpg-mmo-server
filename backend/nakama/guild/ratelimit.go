package guild

import (
	"time"

	"github.com/duycuong/rpg-mmo/shared/ratelimit"
)

// Rate limits for the guild RPCs, per authenticated user.
//
// Two buckets, because the cost differs:
//
//   - Writes (guild_create, guild_invite, guild_accept, guild_leave, guild_kick,
//     guild_promote, guild_demote) share one bucket. Each is a read plus one or
//     more group and storage writes against the meta Postgres, and the abuse
//     shape is a create/leave or invite/kick loop: per-RPC buckets would let a
//     loop run at the sum of the limits. A legitimate player changes guild
//     state a handful of times a session; an officer may invite or kick a
//     burst of people while recruiting, hence a burst of 20 and a sustained
//     one write every 2 seconds.
//   - Reads (guild_list, guild_get) page through group tables and member
//     lists, so they are limited too, but a UI that opens a guild screen and
//     scrolls a list needs a looser bucket: burst 30, sustained 2 per second.
//
// The limiters live in the Nakama process memory, so N Nakama instances behind
// a load balancer give one user N times the rate. Accepted for the MVP (single
// Nakama instance), the same caveat as the party limiter.
//
// Package-level singletons: Nakama constructs RPC handlers as plain functions
// with nowhere to hang per-plugin state, and InitModule runs once per process.
const (
	// WriteRatePerSec is the sustained guild write rate per user.
	WriteRatePerSec = 0.5
	// WriteBurst is the guild write burst per user.
	WriteBurst = 20
	// ReadRatePerSec is the sustained guild read rate per user.
	ReadRatePerSec = 2.0
	// ReadBurst is the guild read burst per user.
	ReadBurst = 30
	// LimiterIdleTTL is how long an idle user's bucket is kept. Longer than the
	// time a bucket needs to refill completely (WriteBurst/WriteRatePerSec =
	// 40s), so eviction never hands anyone a free reset.
	LimiterIdleTTL = 10 * time.Minute
)

var (
	writeLimiter = ratelimit.NewLimiter(WriteRatePerSec, WriteBurst, LimiterIdleTTL)
	readLimiter  = ratelimit.NewLimiter(ReadRatePerSec, ReadBurst, LimiterIdleTTL)
)

func init() {
	writeLimiter.StartCleanup(time.Minute)
	readLimiter.StartCleanup(time.Minute)
}

// allowWrite reports whether userID may change guild state right now.
func allowWrite(userID string) bool { return writeLimiter.Allow(userID) }

// allowRead reports whether userID may read guild state right now.
func allowRead(userID string) bool { return readLimiter.Allow(userID) }
