package redisstore

import (
	"context"
	"errors"
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/redis/go-redis/v9"
)

func TestAllocationCoordinatorKeyTTLs(t *testing.T) {
	mr, client := newTestRedis(t)
	mr.SetTime(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC))
	c := NewAllocationCoordinatorWithClient(client)
	ctx := context.Background()
	lease, ok, err := c.AcquireLock(ctx, "player:cuvara:u", time.Minute)
	if err != nil || !ok {
		t.Fatalf("AcquireLock = %+v, %v, %v", lease, ok, err)
	}
	if _, err := c.ReserveSlot(ctx, lease, storage.SlotRequest{ServerID: "s", UserID: "u", Capacity: 1, TTL: 10 * time.Second}); err != nil {
		t.Fatal(err)
	}
	for key, ttl := range map[string]time.Duration{
		"alloc:lock:player:cuvara:u": time.Minute,
		"alloc:slots:cuvara:s":       10 * time.Second,
		"alloc:player:cuvara:u":      10 * time.Second,
		"alloc:fence":                0, // One bounded permanent integer, never a per-user key.
	} {
		if !mr.Exists(key) || mr.TTL(key) != ttl {
			t.Errorf("key %q: exists=%v TTL=%v; want TTL=%v", key, mr.Exists(key), mr.TTL(key), ttl)
		}
	}
	if keys := mr.Keys(); len(keys) != 4 {
		t.Errorf("keys = %v; want exactly four", keys)
	}
	if got := allocationSlotsPrefix(""); got != allocationSlotsPrefix(constants.DefaultGameID) {
		t.Errorf("default game keys differ: %q", got)
	}
}

func TestAllocationCoordinatorLargeFencingTokens(t *testing.T) {
	for _, start := range []int64{1 << 53, math.MaxInt64 - 2} {
		t.Run(strconv.FormatInt(start, 10), func(t *testing.T) {
			_, client := newTestRedis(t)
			ctx := context.Background()
			if err := client.Set(ctx, allocationFenceKey, start, 0).Err(); err != nil {
				t.Fatal(err)
			}
			c := NewAllocationCoordinatorWithClient(client)
			for i := int64(1); i <= 2; i++ {
				lease, ok, err := c.AcquireLock(ctx, "player", time.Minute)
				if err != nil || !ok || lease.Token != start+i {
					t.Fatalf("AcquireLock = %+v, %v, %v; want token %d", lease, ok, err, start+i)
				}
				if _, err := c.ReserveSlot(ctx, lease, storage.SlotRequest{ServerID: "s", UserID: "u", Capacity: 1, TTL: time.Minute}); err != nil {
					t.Fatalf("full-precision token could not reserve: %v", err)
				}
				if ok, err := c.ReleaseLock(ctx, lease); err != nil || !ok {
					t.Fatalf("ReleaseLock = %v, %v", ok, err)
				}
			}
			if start == math.MaxInt64-2 {
				if _, ok, err := c.AcquireLock(ctx, "player", time.Minute); err == nil || ok {
					t.Fatalf("counter exhaustion = ok %v, err %v; must fail without wrapping", ok, err)
				}
				if n, err := client.Exists(ctx, allocationLockKey("player")).Result(); err != nil || n != 0 {
					t.Fatalf("exhausted counter wrote a lock: exists=%d err=%v", n, err)
				}
			}
		})
	}
}

func TestAllocationCoordinatorLookupPrunesStaleMembership(t *testing.T) {
	mr, client := newTestRedis(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	mr.SetTime(now)
	c := NewAllocationCoordinatorWithClient(client)
	// A longer server key can survive a member's score expiry. A stale player
	// index must never turn that expired score into an idempotent allocation.
	if err := client.ZAdd(ctx, allocationSlotsPrefix("")+"s", redis.Z{Member: "u", Score: float64(now.UnixMilli())}).Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.PExpire(ctx, allocationSlotsPrefix("")+"s", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.Set(ctx, allocationPlayerKey("", "u"), "s", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.LookupReservation(ctx, "", "u"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("LookupReservation = %v, want ErrNotFound", err)
	}
	if mr.Exists(allocationPlayerKey("", "u")) || mr.Exists(allocationSlotsPrefix("")+"s") {
		t.Error("lookup left stale membership or player index")
	}
}

func TestAllocationCoordinatorLostLeaseWritesNothing(t *testing.T) {
	mr, client := newTestRedis(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	mr.SetTime(now)
	c := NewAllocationCoordinatorWithClient(client)
	lease, ok, err := c.AcquireLock(ctx, "player:u", time.Minute)
	if err != nil || !ok {
		t.Fatalf("AcquireLock = %+v, %v, %v", lease, ok, err)
	}
	lease.Token++ // A different fencing token cannot even prune expired scores.
	if err := client.ZAdd(ctx, allocationSlotsPrefix("")+"s", redis.Z{Member: "u", Score: float64(now.UnixMilli())}).Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.PExpire(ctx, allocationSlotsPrefix("")+"s", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if err := client.Set(ctx, allocationPlayerKey("", "u"), "s", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	before := mr.Dump()
	if _, err := c.ReserveSlot(ctx, lease, storage.SlotRequest{ServerID: "s", UserID: "u", Capacity: 1, TTL: time.Minute}); !errors.Is(err, storage.ErrLeaseLost) {
		t.Fatalf("ReserveSlot = %v, want ErrLeaseLost", err)
	}
	if after := mr.Dump(); after != before {
		t.Fatalf("lost lease changed Redis state:\nbefore: %s\nafter: %s", before, after)
	}
}
