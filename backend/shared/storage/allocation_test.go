package storage_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/duycuong/rpg-mmo/shared/storage/redisstore"
	"github.com/redis/go-redis/v9"
)

type allocationHarness struct {
	coordinator storage.AllocationCoordinator
	peer        storage.AllocationCoordinator
	advance     func(time.Duration)
	now         func() time.Time
}

func TestAllocationCoordinator(t *testing.T) {
	factories := []struct {
		name string
		new  func(*testing.T) allocationHarness
	}{
		{"memory", func(t *testing.T) allocationHarness {
			var clock atomic.Int64
			clock.Store(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC).UnixMilli())
			now := func() time.Time { return time.UnixMilli(clock.Load()) }
			c := storage.NewMemoryAllocationCoordinator()
			c.SetClock(now)
			return allocationHarness{c, c, func(d time.Duration) { clock.Add(d.Milliseconds()) }, now}
		}},
		{"redis", func(t *testing.T) allocationHarness {
			mr := miniredis.RunT(t)
			var clock atomic.Int64
			clock.Store(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC).UnixMilli())
			now := func() time.Time { return time.UnixMilli(clock.Load()) }
			mr.SetTime(now())
			client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = client.Close() })
			advance := func(d time.Duration) {
				clock.Add(d.Milliseconds())
				// FastForward expires keys; SetTime advances TIME used inside Lua.
				mr.FastForward(d)
				mr.SetTime(now())
			}
			return allocationHarness{redisstore.NewAllocationCoordinatorWithClient(client), redisstore.NewAllocationCoordinatorWithClient(client), advance, now}
		}},
	}
	cases := []struct {
		name string
		run  func(*testing.T, allocationHarness)
	}{
		{"lock_exclusivity_and_global_tokens", testAllocationLocks},
		{"stale_tokens_cannot_extend_or_release", testAllocationStaleToken},
		{"crashed_holder_expires", testAllocationLockExpiry},
		{"extension_renews_expiry", testAllocationLockExtension},
		{"expired_lease_cannot_reserve", func(t *testing.T, h allocationHarness) { testAllocationFencing(t, h, false) }},
		{"replaced_lease_cannot_reserve", func(t *testing.T, h allocationHarness) { testAllocationFencing(t, h, true) }},
		{"retry_keeps_server_and_refreshes_expiry", testAllocationIdempotency},
		{"concurrent_capacity_empty", func(t *testing.T, h allocationHarness) { testAllocationConcurrentCapacity(t, h, 7, 0) }},
		{"concurrent_capacity_near_full", func(t *testing.T, h allocationHarness) { testAllocationConcurrentCapacity(t, h, 10, 3) }},
		{"expiry_frees_capacity_preserves_longer_reservations", testAllocationReservationExpiry},
		{"release_frees_capacity", testAllocationRelease},
		{"old_server_release_preserves_new_allocation", testAllocationReleaseOldServer},
		{"games_are_isolated_default_is_normalized", testAllocationGames},
		{"invalid_ttl_and_player_count", testAllocationInvalidInputs},
	}
	for _, factory := range factories {
		t.Run(factory.name, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) { tc.run(t, factory.new(t)) })
			}
		})
	}
}

func allocationLease(t *testing.T, c storage.AllocationCoordinator, name string, ttl time.Duration) storage.Lease {
	t.Helper()
	lease, ok, err := c.AcquireLock(context.Background(), name, ttl)
	if err != nil || !ok || lease.Name != name || lease.Token <= 0 {
		t.Fatalf("AcquireLock(%q) = %+v, %v, %v; want positive token", name, lease, ok, err)
	}
	return lease
}

func allocationRequest(userID, serverID string, capacity int, ttl time.Duration) storage.SlotRequest {
	return storage.SlotRequest{UserID: userID, ServerID: serverID, Capacity: capacity, TTL: ttl}
}

func reserveAllocation(t *testing.T, c storage.AllocationCoordinator, lease storage.Lease, req storage.SlotRequest) storage.SlotReservation {
	t.Helper()
	got, err := c.ReserveSlot(context.Background(), lease, req)
	if err != nil {
		t.Fatalf("ReserveSlot(%+v): %v", req, err)
	}
	if got.GameID != constants.GameOrDefault(req.GameID) || got.UserID != req.UserID || got.ServerID != req.ServerID || got.Existing {
		t.Fatalf("ReserveSlot(%+v) = %+v, want new reservation on requested server", req, got)
	}
	return got
}

func missingAllocation(t *testing.T, c storage.AllocationCoordinator, gameID, userID string) {
	t.Helper()
	if got, err := c.LookupReservation(context.Background(), gameID, userID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("LookupReservation(%q, %q) = %+v, %v; want ErrNotFound", gameID, userID, got, err)
	}
}

func testAllocationLocks(t *testing.T, h allocationHarness) {
	ctx := context.Background()
	first := allocationLease(t, h.coordinator, "player:cuvara:u", time.Minute)
	if _, ok, err := h.peer.AcquireLock(ctx, first.Name, time.Minute); err != nil || ok {
		t.Fatalf("contended AcquireLock = %v, %v; want false, nil", ok, err)
	}
	other := allocationLease(t, h.peer, "player:cuvara:v", time.Minute)
	if other.Token <= first.Token {
		t.Fatalf("global tokens did not increase: %d -> %d", first.Token, other.Token)
	}
	if ok, err := h.peer.ReleaseLock(ctx, first); err != nil || !ok {
		t.Fatalf("ReleaseLock = %v, %v", ok, err)
	}
	next := allocationLease(t, h.peer, first.Name, time.Minute)
	if next.Token <= other.Token {
		t.Fatalf("reacquired token %d <= previous global token %d", next.Token, other.Token)
	}
}

func testAllocationStaleToken(t *testing.T, h allocationHarness) {
	ctx := context.Background()
	first := allocationLease(t, h.coordinator, "player:u", time.Minute)
	wrong := first
	wrong.Token++
	for _, lease := range []storage.Lease{wrong, {Name: first.Name}} {
		if ok, err := h.peer.ExtendLock(ctx, lease, time.Hour); err != nil || ok {
			t.Fatalf("ExtendLock(%+v) = %v, %v", lease, ok, err)
		}
		if ok, err := h.peer.ReleaseLock(ctx, lease); err != nil || ok {
			t.Fatalf("ReleaseLock(%+v) = %v, %v", lease, ok, err)
		}
	}
	if ok, err := h.coordinator.ReleaseLock(ctx, first); err != nil || !ok {
		t.Fatalf("release current lease = %v, %v", ok, err)
	}
	next := allocationLease(t, h.peer, first.Name, time.Minute)
	if ok, err := h.coordinator.ExtendLock(ctx, first, time.Hour); err != nil || ok {
		t.Fatalf("extend replaced lease = %v, %v", ok, err)
	}
	if ok, err := h.coordinator.ReleaseLock(ctx, first); err != nil || ok {
		t.Fatalf("release replaced lease = %v, %v", ok, err)
	}
	if ok, err := h.peer.ReleaseLock(ctx, next); err != nil || !ok {
		t.Fatalf("stale token changed current lease: %v, %v", ok, err)
	}
}

func testAllocationLockExpiry(t *testing.T, h allocationHarness) {
	first := allocationLease(t, h.coordinator, "crashed-player", 10*time.Second)
	h.advance(10 * time.Second) // A crashed holder never calls ReleaseLock.
	next := allocationLease(t, h.peer, first.Name, time.Minute)
	if next.Token <= first.Token {
		t.Fatalf("crash recovery did not advance fencing token: %d -> %d", first.Token, next.Token)
	}
	if ok, err := h.coordinator.ReleaseLock(context.Background(), first); err != nil || ok {
		t.Fatalf("crashed holder release = %v, %v", ok, err)
	}
}

func testAllocationLockExtension(t *testing.T, h allocationHarness) {
	ctx := context.Background()
	lease := allocationLease(t, h.coordinator, "renewed-player", 10*time.Second)
	h.advance(9 * time.Second)
	if ok, err := h.peer.ExtendLock(ctx, lease, 10*time.Second); err != nil || !ok {
		t.Fatalf("ExtendLock = %v, %v", ok, err)
	}
	h.advance(2 * time.Second)
	if _, ok, err := h.peer.AcquireLock(ctx, lease.Name, time.Minute); err != nil || ok {
		t.Fatalf("renewed lock was lost at original expiry: %v, %v", ok, err)
	}
	h.advance(8 * time.Second)
	if ok, err := h.peer.ExtendLock(ctx, lease, time.Minute); err != nil || ok {
		t.Fatalf("expired lease extension = %v, %v", ok, err)
	}
	allocationLease(t, h.peer, lease.Name, time.Minute)
}

func testAllocationFencing(t *testing.T, h allocationHarness, replace bool) {
	ctx := context.Background()
	stale := allocationLease(t, h.coordinator, "player:u", time.Second)
	h.advance(time.Second)
	var current storage.Lease
	if replace {
		current = allocationLease(t, h.peer, stale.Name, time.Minute)
	}
	if _, err := h.coordinator.ReserveSlot(ctx, stale, allocationRequest("stale", "server", 1, time.Minute)); !errors.Is(err, storage.ErrLeaseLost) {
		t.Fatalf("ReserveSlot(stale) = %v, want ErrLeaseLost", err)
	}
	missingAllocation(t, h.peer, "", "stale")
	if !replace {
		current = allocationLease(t, h.peer, stale.Name, time.Minute)
	}
	// Capacity one proves the rejected stale write created no slot membership.
	reserveAllocation(t, h.peer, current, allocationRequest("live", "server", 1, time.Minute))
}

func testAllocationIdempotency(t *testing.T, h allocationHarness) {
	ctx := context.Background()
	lease := allocationLease(t, h.coordinator, "player:u", time.Minute)
	first := reserveAllocation(t, h.coordinator, lease, allocationRequest("u", "first", 1, 10*time.Second))
	h.advance(2 * time.Second)
	if ok, err := h.coordinator.ReleaseLock(ctx, lease); err != nil || !ok {
		t.Fatalf("ReleaseLock = %v, %v", ok, err)
	}
	retry := allocationLease(t, h.peer, lease.Name, time.Minute)
	// A retry must return the first server even if the requested target is full.
	got, err := h.peer.ReserveSlot(ctx, retry, allocationRequest("u", "different", 0, 10*time.Second))
	if err != nil || !got.Existing || got.ServerID != first.ServerID || got.GameID != first.GameID || got.UserID != first.UserID || !got.ExpiresAt.Equal(h.now().Add(10*time.Second)) {
		t.Fatalf("idempotent retry = %+v, %v; first = %+v", got, err, first)
	}
	other := allocationLease(t, h.coordinator, "player:v", time.Minute)
	if _, err := h.coordinator.ReserveSlot(ctx, other, allocationRequest("v", "first", 1, time.Minute)); !errors.Is(err, storage.ErrSlotFull) {
		t.Fatalf("one remaining reservation must fill capacity one: %v", err)
	}
	h.advance(9 * time.Second) // Beyond the original reservation's expiry.
	looked, err := h.coordinator.LookupReservation(ctx, constants.DefaultGameID, "u")
	if err != nil || !looked.Existing || !looked.ExpiresAt.Equal(got.ExpiresAt) || looked.ServerID != first.ServerID {
		t.Fatalf("LookupReservation after refresh = %+v, %v", looked, err)
	}
	h.advance(time.Second) // Lookup must not extend the refreshed reservation.
	missingAllocation(t, h.coordinator, "", "u")
}

func testAllocationConcurrentCapacity(t *testing.T, h allocationHarness, capacity, players int) {
	const contenders = 64
	ctx := context.Background()
	start := make(chan struct{})
	results := make(chan error, contenders)
	var wg, ready sync.WaitGroup
	ready.Add(contenders)
	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c := h.coordinator
			if i%2 != 0 {
				c = h.peer
			}
			user := fmt.Sprintf("u-%02d", i)
			lease, ok, err := c.AcquireLock(ctx, "player:"+user, time.Minute)
			if err != nil || !ok {
				ready.Done()
				results <- fmt.Errorf("acquire own player lease: ok=%v, err=%v", ok, err)
				return
			}
			ready.Done()
			<-start
			req := allocationRequest(user, "near-full", capacity, time.Minute)
			req.PlayerCount = players
			reservation, err := c.ReserveSlot(ctx, lease, req)
			if err == nil && (reservation.Existing || reservation.UserID != user || reservation.ServerID != req.ServerID) {
				err = fmt.Errorf("unexpected reservation %+v", reservation)
			}
			results <- err
		}(i)
	}
	ready.Wait()
	close(start)
	wg.Wait()
	close(results)
	succeeded, full := 0, 0
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, storage.ErrSlotFull):
			full++
		default:
			t.Errorf("concurrent reservation: %v", err)
		}
	}
	if succeeded != capacity-players || full != contenders-(capacity-players) {
		t.Fatalf("successes=%d full=%d; want exactly %d successes and %d full", succeeded, full, capacity-players, contenders-(capacity-players))
	}
	live := 0
	for i := 0; i < contenders; i++ {
		if got, err := h.peer.LookupReservation(ctx, "", fmt.Sprintf("u-%02d", i)); err == nil {
			live++
			if got.ServerID != "near-full" {
				t.Errorf("wrong allocation: %+v", got)
			}
		} else if !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("lookup concurrent reservation: %v", err)
		}
	}
	if live != capacity-players {
		t.Fatalf("live reservations=%d; want %d", live, capacity-players)
	}
}

func testAllocationReservationExpiry(t *testing.T, h allocationHarness) {
	lease := allocationLease(t, h.coordinator, "player:long", time.Hour)
	long := reserveAllocation(t, h.coordinator, lease, allocationRequest("long", "s", 2, 20*time.Second))
	short := allocationLease(t, h.peer, "player:short", time.Hour)
	reserveAllocation(t, h.peer, short, allocationRequest("short", "s", 2, 5*time.Second))
	h.advance(6 * time.Second)
	missingAllocation(t, h.coordinator, "", "short")
	got, err := h.peer.LookupReservation(context.Background(), "", "long")
	if err != nil || got.ServerID != long.ServerID || !got.ExpiresAt.Equal(long.ExpiresAt) {
		t.Fatalf("shorter reservation expired longer reservation: %+v, %v", got, err)
	}
	next := allocationLease(t, h.peer, "player:next", time.Hour)
	reserveAllocation(t, h.peer, next, allocationRequest("next", "s", 2, time.Minute))
	blocked := allocationLease(t, h.coordinator, "player:blocked", time.Hour)
	if _, err := h.coordinator.ReserveSlot(context.Background(), blocked, allocationRequest("blocked", "s", 2, time.Minute)); !errors.Is(err, storage.ErrSlotFull) {
		t.Fatalf("expired capacity was reused more than once: %v", err)
	}
	h.advance(14 * time.Second)
	reserveAllocation(t, h.coordinator, blocked, allocationRequest("blocked", "s", 2, time.Minute))
	missingAllocation(t, h.peer, "", "long")
}

func testAllocationRelease(t *testing.T, h allocationHarness) {
	ctx := context.Background()
	lease := allocationLease(t, h.coordinator, "player:u", time.Minute)
	reserveAllocation(t, h.coordinator, lease, allocationRequest("u", "s", 1, time.Minute))
	for i := 0; i < 2; i++ {
		if err := h.peer.ReleaseSlot(ctx, "", "s", "u"); err != nil {
			t.Fatalf("ReleaseSlot: %v", err)
		}
	}
	missingAllocation(t, h.coordinator, "", "u")
	next := allocationLease(t, h.peer, "player:v", time.Minute)
	reserveAllocation(t, h.peer, next, allocationRequest("v", "s", 1, time.Minute))
}

func testAllocationReleaseOldServer(t *testing.T, h allocationHarness) {
	ctx := context.Background()
	lease := allocationLease(t, h.coordinator, "player:u", time.Minute)
	reserveAllocation(t, h.coordinator, lease, allocationRequest("u", "old", 1, time.Minute))
	if err := h.coordinator.ReleaseSlot(ctx, "", "old", "u"); err != nil {
		t.Fatal(err)
	}
	reserveAllocation(t, h.peer, lease, allocationRequest("u", "new", 1, time.Minute))
	if err := h.coordinator.ReleaseSlot(ctx, "", "old", "u"); err != nil {
		t.Fatal(err)
	}
	got, err := h.peer.LookupReservation(ctx, "", "u")
	if err != nil || got.ServerID != "new" {
		t.Fatalf("old-server release erased new allocation: %+v, %v", got, err)
	}
}

func testAllocationGames(t *testing.T, h allocationHarness) {
	ctx := context.Background()
	for _, game := range []string{"", "ember"} {
		lease := allocationLease(t, h.coordinator, "player:"+constants.GameOrDefault(game)+":u", time.Minute)
		req := allocationRequest("u", "s", 1, time.Minute)
		req.GameID = game
		reserveAllocation(t, h.coordinator, lease, req)
	}
	if err := h.peer.ReleaseSlot(ctx, constants.DefaultGameID, "s", "u"); err != nil {
		t.Fatal(err)
	}
	missingAllocation(t, h.coordinator, "", "u")
	if got, err := h.peer.LookupReservation(ctx, "ember", "u"); err != nil || got.GameID != "ember" {
		t.Fatalf("default release affected another game: %+v, %v", got, err)
	}
}

func testAllocationInvalidInputs(t *testing.T, h allocationHarness) {
	ctx := context.Background()
	lease := allocationLease(t, h.coordinator, "player:u", time.Minute)
	for _, ttl := range []time.Duration{0, -time.Second} {
		if _, _, err := h.peer.AcquireLock(ctx, "invalid", ttl); err == nil {
			t.Errorf("AcquireLock accepted ttl=%v", ttl)
		}
		if _, err := h.peer.ExtendLock(ctx, lease, ttl); err == nil {
			t.Errorf("ExtendLock accepted ttl=%v", ttl)
		}
		if _, err := h.peer.ReserveSlot(ctx, lease, allocationRequest("u", "s", 1, ttl)); err == nil {
			t.Errorf("ReserveSlot accepted ttl=%v", ttl)
		}
	}
	req := allocationRequest("u", "s", 1, time.Minute)
	req.PlayerCount = -1
	if _, err := h.peer.ReserveSlot(ctx, lease, req); err == nil {
		t.Error("ReserveSlot accepted negative player count")
	}
	missingAllocation(t, h.coordinator, "", "u")
}
