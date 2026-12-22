package friends

import (
	"github.com/duycuong/rpg-mmo/shared/ratelimit"
	"time"
)

// Limits are per user and process; all four mutations share a write bucket.
const (
	FriendWriteRatePerSec = 0.5
	FriendWriteBurst      = 10
	FriendListRatePerSec  = 2
	FriendListBurst       = 20
	FriendIdleTTL         = 10 * time.Minute
)

var friendWriteLimiter = ratelimit.NewLimiter(FriendWriteRatePerSec, FriendWriteBurst, FriendIdleTTL)
var friendListLimiter = ratelimit.NewLimiter(FriendListRatePerSec, FriendListBurst, FriendIdleTTL)

func init() {
	friendWriteLimiter.StartCleanup(time.Minute)
	friendListLimiter.StartCleanup(time.Minute)
}
