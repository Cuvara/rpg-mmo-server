package redisstore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/redis/go-redis/v9"
)

func reserveAdmissionSlot(t *testing.T, c *AllocationCoordinator, gameID, userID string, capacity, players int, ttl time.Duration) (storage.SlotReservation, error) {
	t.Helper()
	ctx := context.Background()
	lease, ok, err := c.AcquireLock(ctx, "player:"+constants.GameOrDefault(gameID)+":"+userID, time.Minute)
	if err != nil || !ok {
		t.Fatalf("AcquireLock(%q) = %+v, %v, %v", userID, lease, ok, err)
	}
	defer func() {
		if ok, err := c.ReleaseLock(ctx, lease); err != nil || !ok {
			t.Errorf("ReleaseLock(%q) = %v, %v", userID, ok, err)
		}
	}()
	return c.ReserveSlot(ctx, lease, storage.SlotRequest{
		GameID: gameID, ServerID: "s", UserID: userID,
		Capacity: capacity, PlayerCount: players, TTL: ttl,
	})
}

func publishTestAdmissions(t *testing.T, r *ServerRegistry, gameID string, users []string) {
	t.Helper()
	if ok, err := r.PublishAdmissions(context.Background(), "s", gameID, users); err != nil || !ok {
		t.Fatalf("PublishAdmissions(%q, %v) = %v, %v", gameID, users, ok, err)
	}
}

func TestAllocationCoordinatorAdmissionCapacity(t *testing.T) {
	cases := []struct {
		name      string
		capacity  int
		players   int
		hashCount string // Empty means the hash has no player_count field.
		admitted  []string
		live      []string
		expired   []string
		wantFull  bool
	}{
		{name: "admitted_reservation_counted_once", capacity: 2, players: 1, hashCount: "1", admitted: []string{"joined"}, live: []string{"joined"}},
		{name: "near_full_pending_blocks", capacity: 10, players: 9, hashCount: "9", live: []string{"pending"}, wantFull: true},
		{name: "near_full_expired_pending_frees_slot", capacity: 10, players: 9, hashCount: "9", expired: []string{"pending"}},
		{name: "all_expired_reservations_are_pruned", capacity: 1, hashCount: "0", expired: []string{"expired-1", "expired-2"}},
		{name: "departed_user_still_pending", capacity: 2, players: 1, hashCount: "1", admitted: []string{"joined"}, live: []string{"departed"}, wantFull: true},
		{name: "hash_count_higher_than_request_wins", capacity: 3, hashCount: "2", live: []string{"pending"}, wantFull: true},
		{name: "request_count_higher_than_hash_wins", capacity: 3, players: 2, hashCount: "0", live: []string{"pending"}, wantFull: true},
		{name: "absent_admitted_set_uses_old_rule", capacity: 2, players: 1, hashCount: "1", live: []string{"joined"}, wantFull: true},
		{name: "absent_hash_uses_request_count", capacity: 1, players: 1, wantFull: true},
		{name: "absent_hash_count_defaults_to_zero", capacity: 1},
		{name: "invalid_hash_count_defaults_to_zero", capacity: 1, hashCount: "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mr, client := newTestRedis(t)
			ctx := context.Background()
			now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
			mr.SetTime(now)
			c := NewAllocationCoordinatorWithClient(client)
			if tc.hashCount != "" {
				if err := client.HSet(ctx, serverKey("s"), fieldPlayerCount, tc.hashCount).Err(); err != nil {
					t.Fatal(err)
				}
			}
			if len(tc.admitted) > 0 {
				if err := client.SAdd(ctx, allocationAdmittedKey("", "s"), toAny(tc.admitted)...).Err(); err != nil {
					t.Fatal(err)
				}
			}
			for _, users := range []struct {
				ids   []string
				score int64
			}{
				{tc.live, now.Add(time.Minute).UnixMilli()},
				{tc.expired, now.UnixMilli()},
			} {
				for _, user := range users.ids {
					if err := client.ZAdd(ctx, allocationSlotsPrefix("")+"s", redis.Z{Member: user, Score: float64(users.score)}).Err(); err != nil {
						t.Fatal(err)
					}
				}
			}
			got, err := reserveAdmissionSlot(t, c, "", "new", tc.capacity, tc.players, time.Minute)
			if tc.wantFull {
				if !errors.Is(err, storage.ErrSlotFull) {
					t.Fatalf("ReserveSlot = %+v, %v; want ErrSlotFull", got, err)
				}
				if _, err := c.LookupReservation(ctx, "", "new"); !errors.Is(err, storage.ErrNotFound) {
					t.Fatalf("rejected user has a reservation: %v", err)
				}
			} else if err != nil || got.Existing || got.UserID != "new" || got.ServerID != "s" {
				t.Fatalf("ReserveSlot = %+v, %v; want a new reservation", got, err)
			}
			for _, user := range tc.expired {
				if _, err := client.ZScore(ctx, allocationSlotsPrefix("")+"s", user).Result(); !errors.Is(err, redis.Nil) {
					t.Errorf("expired user %q was not pruned: %v", user, err)
				}
			}
		})
	}
}

func TestAllocationCoordinatorAdmittedReservationCountedOnce(t *testing.T) {
	mr, client := newTestRedis(t)
	mr.SetTime(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC))
	ctx := context.Background()
	c := NewAllocationCoordinatorWithClient(client)
	r := NewServerRegistryWithClient(client, time.Minute)
	if err := r.Register(ctx, testServer("s", "map")); err != nil {
		t.Fatal(err)
	}
	first, err := reserveAdmissionSlot(t, c, "", "joined", 2, 0, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	publishTestAdmissions(t, r, "", []string{"joined"})
	// Publishing must keep the reservation intact for token retries.
	if got, err := c.LookupReservation(ctx, "", "joined"); err != nil || !got.ExpiresAt.Equal(first.ExpiresAt) || got.ServerID != first.ServerID {
		t.Fatalf("admission changed the reservation: %+v, %v", got, err)
	}
	if _, err := reserveAdmissionSlot(t, c, "", "pending", 2, 1, 30*time.Second); err != nil {
		t.Fatalf("second user should fit beside one admitted user: %v", err)
	}
	if _, err := reserveAdmissionSlot(t, c, "", "overflow", 2, 1, 30*time.Second); !errors.Is(err, storage.ErrSlotFull) {
		t.Fatalf("third user = %v; want ErrSlotFull", err)
	}
	// Once the first user departs, its still-live reservation is pending again.
	publishTestAdmissions(t, r, "", nil)
	if _, err := reserveAdmissionSlot(t, c, "", "overflow", 2, 0, 30*time.Second); !errors.Is(err, storage.ErrSlotFull) {
		t.Fatalf("departed user must remain pending until expiry: %v", err)
	}
}

func TestAllocationCoordinatorAdmissionRampToCapacity(t *testing.T) {
	for _, gameID := range []string{"", "ember"} {
		t.Run(constants.GameOrDefault(gameID), func(t *testing.T) {
			const capacity = 100
			mr, client := newTestRedis(t)
			mr.SetTime(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC))
			ctx := context.Background()
			c := NewAllocationCoordinatorWithClient(client)
			r := NewServerRegistryWithClient(client, time.Minute)
			info := testServer("s", "map")
			info.GameID = gameID
			if err := r.Register(ctx, info); err != nil {
				t.Fatal(err)
			}
			users := make([]string, 0, capacity)
			for i := 0; i < capacity; i++ {
				user := fmt.Sprintf("u-%03d", i)
				if _, err := reserveAdmissionSlot(t, c, gameID, user, capacity, i, 30*time.Second); err != nil {
					t.Fatalf("ramp admitted %d/%d users: %v", len(users), capacity, err)
				}
				users = append(users, user)
				publishTestAdmissions(t, r, gameID, users)
			}
			// A stale caller count must not admit user 101 after player_count reaches 100.
			if _, err := reserveAdmissionSlot(t, c, gameID, "overflow", capacity, 0, 30*time.Second); !errors.Is(err, storage.ErrSlotFull) {
				t.Fatalf("capacity+1 = %v; want ErrSlotFull", err)
			}
			if count, err := client.ZCard(ctx, allocationSlotsPrefix(gameID)+"s").Result(); err != nil || count != capacity {
				t.Fatalf("live reservations = %d, %v; want %d", count, err, capacity)
			}
			if info, err := r.GetServer(ctx, "s"); err != nil || info.PlayerCount != capacity {
				t.Fatalf("committed players = %+v, %v; want %d", info, err, capacity)
			}
			if count, err := client.SCard(ctx, allocationAdmittedKey(gameID, "s")).Result(); err != nil || count != capacity {
				t.Fatalf("admitted users = %d, %v; want %d", count, err, capacity)
			}
		})
	}
}

func TestAllocationCoordinatorAdmittedRequesterAtFullCapacity(t *testing.T) {
	for _, expire := range []bool{false, true} {
		t.Run(fmt.Sprintf("reservation_expired_%v", expire), func(t *testing.T) {
			mr, client := newTestRedis(t)
			ctx := context.Background()
			now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
			mr.SetTime(now)
			c := NewAllocationCoordinatorWithClient(client)
			r := NewServerRegistryWithClient(client, time.Minute)
			if err := r.Register(ctx, testServer("s", "map")); err != nil {
				t.Fatal(err)
			}
			if _, err := reserveAdmissionSlot(t, c, "", "joined", 1, 0, time.Second); err != nil {
				t.Fatal(err)
			}
			publishTestAdmissions(t, r, "", []string{"joined"})
			if expire {
				mr.FastForward(2 * time.Second)
				mr.SetTime(now.Add(2 * time.Second))
			}
			got, err := reserveAdmissionSlot(t, c, "", "joined", 1, 1, 30*time.Second)
			if err != nil || got.Existing != !expire || got.ServerID != "s" {
				t.Fatalf("admitted user retry at capacity = %+v, %v", got, err)
			}
			if _, err := reserveAdmissionSlot(t, c, "", "overflow", 1, 0, 30*time.Second); !errors.Is(err, storage.ErrSlotFull) {
				t.Fatalf("new user at capacity = %v; want ErrSlotFull", err)
			}
			// Raising capacity exposes an accidental pending count for the admitted retry.
			if _, err := reserveAdmissionSlot(t, c, "", "next", 2, 1, 30*time.Second); err != nil {
				t.Fatalf("admitted retry consumed a second slot: %v", err)
			}
		})
	}
}

func TestAllocationCoordinatorAdmissionsConcurrentGateways(t *testing.T) {
	for _, committed := range []int{0, 7} {
		t.Run(fmt.Sprintf("committed_%d", committed), func(t *testing.T) {
			const capacity, contenders = 10, 64
			mr, client := newTestRedis(t)
			mr.SetTime(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC))
			peerClient := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = peerClient.Close() })
			coordinators := []*AllocationCoordinator{
				NewAllocationCoordinatorWithClient(client),
				NewAllocationCoordinatorWithClient(peerClient),
			}
			ctx := context.Background()
			r := NewServerRegistryWithClient(client, time.Minute)
			if err := r.Register(ctx, testServer("s", "map")); err != nil {
				t.Fatal(err)
			}
			users := make([]string, committed)
			for i := range users {
				users[i] = fmt.Sprintf("joined-%d", i)
				if _, err := reserveAdmissionSlot(t, coordinators[i%2], "", users[i], capacity, 0, time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			publishTestAdmissions(t, r, "", users)
			start := make(chan struct{})
			results := make(chan error, contenders)
			var ready, done sync.WaitGroup
			ready.Add(contenders)
			done.Add(contenders)
			for i := 0; i < contenders; i++ {
				go func(i int) {
					defer done.Done()
					c := coordinators[i%2]
					user := fmt.Sprintf("pending-%02d", i)
					lease, ok, err := c.AcquireLock(ctx, "player:cuvara:"+user, time.Minute)
					ready.Done()
					if err != nil || !ok {
						results <- fmt.Errorf("acquire own player lease: ok=%v, err=%v", ok, err)
						return
					}
					<-start
					// All gateways deliberately supply a stale zero player count.
					got, err := c.ReserveSlot(ctx, lease, storage.SlotRequest{ServerID: "s", UserID: user, Capacity: capacity, TTL: time.Minute})
					if err == nil && (got.Existing || got.ServerID != "s" || got.UserID != user) {
						err = fmt.Errorf("unexpected reservation: %+v", got)
					}
					if ok, releaseErr := c.ReleaseLock(ctx, lease); releaseErr != nil || !ok {
						err = fmt.Errorf("release own player lease: ok=%v, err=%v", ok, releaseErr)
					}
					results <- err
				}(i)
			}
			ready.Wait()
			close(start)
			done.Wait()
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
			if succeeded != capacity-committed || full != contenders-(capacity-committed) {
				t.Fatalf("successes=%d full=%d; want %d successes and %d full", succeeded, full, capacity-committed, contenders-(capacity-committed))
			}
			if count, err := client.ZCard(ctx, allocationSlotsPrefix("")+"s").Result(); err != nil || count != capacity {
				t.Fatalf("final reservations = %d, %v; want exactly %d", count, err, capacity)
			}
		})
	}
}
