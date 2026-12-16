package transfer

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/duycuong/rpg-mmo/gateway/metrics"
	"github.com/duycuong/rpg-mmo/gateway/registry"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/duycuong/rpg-mmo/shared/storage/redisstore"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

type countedReservations struct {
	storage.AllocationCoordinator
	fresh atomic.Int32
}

func (c *countedReservations) ReserveSlot(ctx context.Context, lease storage.Lease, req storage.SlotRequest) (storage.SlotReservation, error) {
	r, err := c.AllocationCoordinator.ReserveSlot(ctx, lease, req)
	if err == nil && !r.Existing {
		c.fresh.Add(1)
	}
	return r, err
}

func assignmentBackend(t *testing.T, backend string) (storage.ServerRegistry, *countedReservations) {
	t.Helper()
	if backend == "memory" {
		return storage.NewMemoryServerRegistry(), &countedReservations{AllocationCoordinator: storage.NewMemoryAllocationCoordinator()}
	}
	mr := miniredis.RunT(t)
	client := redisstore.NewRedisClient(mr.Addr(), "")
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewServerRegistryWithClient(client, 0), &countedReservations{AllocationCoordinator: redisstore.NewAllocationCoordinatorWithClient(client)}
}

func assignmentKeys(t *testing.T) jwt.Keyring {
	t.Helper()
	keys, err := jwt.ParseKeyring("coordinated-join-secret")
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func TestCoordinatedAssignmentSamePlayer(t *testing.T) {
	for _, backend := range []string{"memory", "redis"} {
		t.Run(backend, func(t *testing.T) {
			store, c := assignmentBackend(t, backend)
			info := storage.ServerInfo{ServerID: "s", MapID: "map", Transport: "kcp", Capacity: 1, Addr: "127.0.0.1:9000"}
			if err := store.Register(context.Background(), info); err != nil {
				t.Fatal(err)
			}
			replicas := []*registry.RegistryService{registry.NewRegistryService(store), registry.NewRegistryService(store)}
			keys := assignmentKeys(t)
			m := metrics.New(prometheus.NewRegistry())
			const joins = 24
			start := make(chan struct{})
			type reply struct {
				result AssignResult
				err    error
			}
			results := make(chan reply, joins)
			for i := range joins {
				go func() {
					<-start
					result, err := AssignMapCharacterWithOptions(context.Background(), "same", "character", "cuvara", "map", replicas[i%2], keys, AssignOptions{Coordinator: c, Metrics: m})
					results <- reply{result, err}
				}()
			}
			close(start)
			seenJTI := make(map[string]bool)
			for range joins {
				select {
				case got := <-results:
					if got.err != nil || got.result.ServerID != "s" {
						t.Fatalf("assignment = %+v, %v", got.result, got.err)
					}
					claims, err := keys.Verify(got.result.JoinToken)
					if err != nil || claims.UserID != "same" || claims.ServerID != "s" || claims.CharacterID != "character" || claims.GameID != "" {
						t.Fatalf("claims = %+v, %v", claims, err)
					}
					if seenJTI[got.result.JTI] || got.result.JTI == "" {
						t.Fatal("retry did not mint a fresh jti")
					}
					seenJTI[got.result.JTI] = true
				case <-time.After(10 * time.Second):
					t.Fatal("concurrent joins did not finish")
				}
			}
			if got := c.fresh.Load(); got != 1 {
				t.Fatalf("fresh reservations = %d, want 1", got)
			}
			if r, err := c.LookupReservation(context.Background(), "cuvara", "same"); err != nil || r.ServerID != "s" {
				t.Fatalf("reservation = %+v, %v", r, err)
			}
			if got := testutil.ToFloat64(m.SlotReservationsTotal.WithLabelValues("cuvara", metrics.SlotReservationExisting)); got != joins-1 {
				t.Fatalf("reused count = %v", got)
			}
			// Idempotency bypasses the ordinary capacity refusal after the server
			// observes this player connecting and reports its only slot occupied.
			if err := store.UpdatePlayerCount(context.Background(), "s", 1); err != nil {
				t.Fatal(err)
			}
			if _, err := AssignMapCharacterWithOptions(context.Background(), "same", "character", "cuvara", "map", replicas[1], keys, AssignOptions{Coordinator: c}); err != nil {
				t.Fatalf("retry of full reserved server: %v", err)
			}
		})
	}
}

func TestCoordinatedAssignmentCapacity(t *testing.T) {
	for _, backend := range []string{"memory", "redis"} {
		t.Run(backend, func(t *testing.T) {
			store, c := assignmentBackend(t, backend)
			const capacity, reported, joins = 10, 8, 40
			if err := store.Register(context.Background(), storage.ServerInfo{ServerID: "s", MapID: "map", Transport: "kcp", Capacity: capacity, PlayerCount: reported}); err != nil {
				t.Fatal(err)
			}
			replicas := []*registry.RegistryService{registry.NewRegistryService(store), registry.NewRegistryService(store)}
			keys := assignmentKeys(t)
			var admitted, refused atomic.Int32
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := range joins {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					_, err := AssignMapCharacterWithOptions(context.Background(), fmt.Sprintf("u-%d", i), "", "cuvara", "map", replicas[i%2], keys, AssignOptions{Coordinator: c})
					switch {
					case err == nil:
						admitted.Add(1)
					case errors.Is(err, registry.ErrNoServerAvailable):
						refused.Add(1)
					default:
						t.Errorf("unexpected error: %v", err)
					}
				}()
			}
			close(start)
			wg.Wait()
			if got := admitted.Load(); got != capacity-reported {
				t.Fatalf("admitted = %d, want %d", got, capacity-reported)
			}
			if got := refused.Load(); got != joins-(capacity-reported) {
				t.Fatalf("refused = %d", got)
			}
			if c.fresh.Load() != capacity-reported {
				t.Fatalf("fresh reservations = %d", c.fresh.Load())
			}
		})
	}
}

func TestCoordinatedAssignmentCleanupAndLegacy(t *testing.T) {
	for _, tc := range []struct {
		name            string
		coordinated     bool
		brokenKeys      bool
		transport       string
		wantReservation bool
		wantErr         bool
	}{
		{"fresh token failure releases slot", true, true, "kcp", false, true},
		{"unsupported transport never reserves", true, false, "tcp", false, true},
		{"coordinated success reserves", true, false, "kcp", true, false},
		{"nil coordinator preserves legacy", false, false, "kcp", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, c := assignmentBackend(t, "memory")
			if err := store.Register(context.Background(), storage.ServerInfo{ServerID: "s", MapID: "map", Transport: tc.transport, Capacity: 1}); err != nil {
				t.Fatal(err)
			}
			keys := assignmentKeys(t)
			if tc.brokenKeys {
				keys = jwt.Keyring{}
			}
			opts := AssignOptions{}
			if tc.coordinated {
				opts.Coordinator = c
			}
			_, err := AssignMapCharacterWithOptions(context.Background(), "u", "", "cuvara", "map", registry.NewRegistryService(store), keys, opts)
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v", err)
			}
			_, lookupErr := c.LookupReservation(context.Background(), "cuvara", "u")
			if (lookupErr == nil) != tc.wantReservation {
				t.Fatalf("reservation error = %v", lookupErr)
			}
			if !tc.wantReservation && !errors.Is(lookupErr, storage.ErrNotFound) {
				t.Fatalf("lookup = %v", lookupErr)
			}
		})
	}
}

func TestCoordinatedAssignmentReplacesStaleReservation(t *testing.T) {
	for _, reason := range []string{"expired server", "different map", "different game"} {
		t.Run(reason, func(t *testing.T) {
			ctx := context.Background()
			store, c := assignmentBackend(t, "memory")
			lease, ok, err := c.AcquireLock(ctx, "player:cuvara:u", time.Second)
			if err != nil || !ok {
				t.Fatalf("lease = %v, %v", ok, err)
			}
			if _, err := c.ReserveSlot(ctx, lease, storage.SlotRequest{GameID: "cuvara", ServerID: "old", UserID: "u", Capacity: 1, TTL: constants.JoinTokenTTL}); err != nil {
				t.Fatal(err)
			}
			if _, err := c.ReleaseLock(ctx, lease); err != nil {
				t.Fatal(err)
			}
			old := storage.ServerInfo{ServerID: "old", MapID: "old-map", Transport: "kcp", Capacity: 1}
			if reason == "different game" {
				old.GameID = "ember"
				old.MapID = "map"
			}
			if reason != "expired server" {
				if err := store.Register(ctx, old); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.Register(ctx, storage.ServerInfo{ServerID: "new", MapID: "map", Transport: "kcp", Capacity: 1}); err != nil {
				t.Fatal(err)
			}
			got, err := AssignMapCharacterWithOptions(ctx, "u", "", "cuvara", "map", registry.NewRegistryService(store), assignmentKeys(t), AssignOptions{Coordinator: c})
			if err != nil || got.ServerID != "new" {
				t.Fatalf("replacement = %+v, %v", got, err)
			}
			r, err := c.LookupReservation(ctx, "cuvara", "u")
			if err != nil || r.ServerID != "new" {
				t.Fatalf("reservation = %+v, %v", r, err)
			}
		})
	}
}

func TestCoordinatedAssignmentBusyPlayer(t *testing.T) {
	ctx := context.Background()
	store, c := assignmentBackend(t, "memory")
	if err := store.Register(ctx, storage.ServerInfo{ServerID: "s", MapID: "map", Transport: "kcp", Capacity: 1}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := c.AcquireLock(ctx, "player:cuvara:u", time.Minute); !ok || err != nil {
		t.Fatalf("lease = %v, %v", ok, err)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	m := metrics.New(prometheus.NewRegistry())
	_, err := AssignMapCharacterWithOptions(ctx, "u", "", "cuvara", "map", registry.NewRegistryService(store), assignmentKeys(t), AssignOptions{Coordinator: c, Metrics: m})
	if !errors.Is(err, registry.ErrServerStarting) {
		t.Fatalf("busy player = %v", err)
	}
	if c.fresh.Load() != 0 {
		t.Fatal("busy player acquired a slot")
	}
	if got := testutil.ToFloat64(m.AllocationLockContentionTotal.WithLabelValues("cuvara", "player")); got != 1 {
		t.Fatalf("contention = %v", got)
	}
}

type failingAssignmentCoordinator struct {
	storage.AllocationCoordinator
	stage string
}

func (c failingAssignmentCoordinator) LookupReservation(ctx context.Context, game, user string) (storage.SlotReservation, error) {
	if c.stage == "lookup" {
		return storage.SlotReservation{}, errors.New("lookup unavailable")
	}
	return c.AllocationCoordinator.LookupReservation(ctx, game, user)
}
func (c failingAssignmentCoordinator) AcquireLock(ctx context.Context, name string, ttl time.Duration) (storage.Lease, bool, error) {
	if c.stage == "acquire" {
		return storage.Lease{}, false, errors.New("lock unavailable")
	}
	return c.AllocationCoordinator.AcquireLock(ctx, name, ttl)
}
func (c failingAssignmentCoordinator) ReserveSlot(ctx context.Context, lease storage.Lease, req storage.SlotRequest) (storage.SlotReservation, error) {
	if c.stage == "reserve" {
		return storage.SlotReservation{}, storage.ErrLeaseLost
	}
	return c.AllocationCoordinator.ReserveSlot(ctx, lease, req)
}
func (c failingAssignmentCoordinator) ReleaseLock(ctx context.Context, lease storage.Lease) (bool, error) {
	ok, err := c.AllocationCoordinator.ReleaseLock(ctx, lease)
	if c.stage == "release" {
		return false, nil
	}
	return ok, err
}

func TestCoordinatedAssignmentFailsClosed(t *testing.T) {
	for _, stage := range []string{"lookup", "acquire", "reserve", "release"} {
		t.Run(stage, func(t *testing.T) {
			store, c := assignmentBackend(t, "memory")
			if err := store.Register(context.Background(), storage.ServerInfo{ServerID: "s", MapID: "map", Transport: "kcp", Capacity: 1}); err != nil {
				t.Fatal(err)
			}
			m := metrics.New(prometheus.NewRegistry())
			result, err := AssignMapCharacterWithOptions(context.Background(), "u", "", "cuvara", "map", registry.NewRegistryService(store), assignmentKeys(t), AssignOptions{Coordinator: failingAssignmentCoordinator{c, stage}, Metrics: m})
			if !errors.Is(err, registry.ErrServerStarting) || result.JoinToken != "" {
				t.Fatalf("failure response = %+v, %v", result, err)
			}
			if stage != "release" && c.fresh.Load() != 0 {
				t.Fatal("storage failure admitted a new player")
			}
			if stage == "release" && testutil.ToFloat64(m.AllocationLeaseLostTotal.WithLabelValues("cuvara", "player")) != 1 {
				t.Fatal("lost player lease was not counted")
			}
		})
	}
}

func TestCoordinatedAssignmentFailedRetryPreservesReservation(t *testing.T) {
	ctx := context.Background()
	store, c := assignmentBackend(t, "memory")
	if err := store.Register(ctx, storage.ServerInfo{ServerID: "s", MapID: "map", Transport: "kcp", Capacity: 1}); err != nil {
		t.Fatal(err)
	}
	reg := registry.NewRegistryService(store)
	if _, err := AssignMapCharacterWithOptions(ctx, "u", "", "cuvara", "map", reg, assignmentKeys(t), AssignOptions{Coordinator: c}); err != nil {
		t.Fatal(err)
	}
	if _, err := AssignMapCharacterWithOptions(ctx, "u", "", "cuvara", "map", reg, jwt.Keyring{}, AssignOptions{Coordinator: c}); err == nil {
		t.Fatal("broken keyring minted a token")
	}
	if r, err := c.LookupReservation(ctx, "cuvara", "u"); err != nil || r.ServerID != "s" {
		t.Fatalf("failed retry dropped prior reservation = %+v, %v", r, err)
	}
}

func TestCoordinatedAssignmentGameIsolation(t *testing.T) {
	ctx := context.Background()
	store, c := assignmentBackend(t, "memory")
	keys := assignmentKeys(t)
	for _, game := range []string{"cuvara", "ember"} {
		serverID := game + "-server"
		if err := store.Register(ctx, storage.ServerInfo{GameID: game, ServerID: serverID, MapID: "map", Transport: "kcp", Capacity: 1}); err != nil {
			t.Fatal(err)
		}
		result, err := AssignMapCharacterWithCoordinator(ctx, "same-account", "", game, "map", registry.NewRegistryService(store), keys, c, constants.JoinTokenTTL)
		if err != nil || result.ServerID != serverID {
			t.Fatalf("game %s = %+v, %v", game, result, err)
		}
		claims, err := keys.Verify(result.JoinToken)
		if err != nil || claims.Game() != game {
			t.Fatalf("game claims = %+v, %v", claims, err)
		}
		if r, err := c.LookupReservation(ctx, game, "same-account"); err != nil || r.ServerID != serverID {
			t.Fatalf("game reservation = %+v, %v", r, err)
		}
	}
	if c.fresh.Load() != 2 {
		t.Fatalf("separate-game reservations = %d, want 2", c.fresh.Load())
	}
}

func TestCoordinatedAssignmentReservationTTL(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ttl   time.Duration
		valid bool
	}{
		{"default", 0, true}, {"negative", -time.Second, false},
		{"short", time.Second, true}, {"too long", constants.JoinTokenTTL + time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store, c := assignmentBackend(t, "memory")
			if err := store.Register(ctx, storage.ServerInfo{ServerID: "s", MapID: "map", Transport: "kcp", Capacity: 1}); err != nil {
				t.Fatal(err)
			}
			before := time.Now()
			_, err := AssignMapCharacterWithCoordinator(ctx, "u", "", "cuvara", "map", registry.NewRegistryService(store), assignmentKeys(t), c, tc.ttl)
			if (err == nil) != tc.valid {
				t.Fatalf("ttl %s: %v", tc.ttl, err)
			}
			if tc.valid {
				r, err := c.LookupReservation(ctx, "cuvara", "u")
				if err != nil {
					t.Fatal(err)
				}
				want := tc.ttl
				if want == 0 {
					want = constants.JoinTokenTTL
				}
				if r.ExpiresAt.Before(before.Add(want-time.Millisecond)) || r.ExpiresAt.After(time.Now().Add(want)) {
					t.Fatalf("reservation expiry = %s, expected TTL %s", r.ExpiresAt, want)
				}
			} else if c.fresh.Load() != 0 {
				t.Fatal("invalid TTL reserved capacity")
			}
		})
	}
}
