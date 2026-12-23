package friends

import (
	"time"

	"github.com/duycuong/rpg-mmo/shared/ratelimit"
)

// Limits are per user and process; all four mutations share a write bucket.
const (
	// FriendWriteRatePerSec is the sustained rate of friend_add, friend_accept,
	// friend_remove and friend_block calls per user.
	FriendWriteRatePerSec = 0.5
	// FriendWriteBurst is the write bucket size.
	FriendWriteBurst = 10
	// FriendListRatePerSec is the sustained rate of friend_list calls per user.
	FriendListRatePerSec = 2
	// FriendListBurst is the list bucket size.
	FriendListBurst = 20
	// FriendIdleTTL is how long an idle user's bucket is kept.
	FriendIdleTTL = 10 * time.Minute
)

var friendWriteLimiter = ratelimit.NewLimiter(FriendWriteRatePerSec, FriendWriteBurst, FriendIdleTTL)

var friendListLimiter = ratelimit.NewLimiter(FriendListRatePerSec, FriendListBurst, FriendIdleTTL)

func init() {
	friendWriteLimiter.StartCleanup(time.Minute)
	friendListLimiter.StartCleanup(time.Minute)
}
