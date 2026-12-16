package registry

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/metrics"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

type coordinatedAllocator struct {
	store   storage.ServerRegistry
	calls   atomic.Int32
	started chan struct{}
	proceed chan struct{}
}

func (a *coordinatedAllocator) AllocateServer(ctx context.Context, game, mapID string) (storage.ServerInfo, error) {
	a.calls.Add(1)
	if a.started != nil {
		a.started <- struct{}{}
	}
	if a.proceed != nil {
		select {
		case <-a.proceed:
		case <-ctx.Done():
			return storage.ServerInfo{}, ctx.Err()
		}
	}
	info := storage.ServerInfo{GameID: game, ServerID: "coordinated", MapID: mapID, Transport: "kcp", Addr: "127.0.0.1:9000", Capacity: 100}
	return info, a.store.Register(ctx, info)
}

type observedCoordinator struct {
	storage.AllocationCoordinator
	contended   chan struct{}
	acquireErr  error
	loseRelease bool
}

func (c *observedCoordinator) AcquireLock(ctx context.Context, name string, ttl time.Duration) (storage.Lease, bool, error) {
	if c.acquireErr != nil {
		return storage.Lease{}, false, c.acquireErr
	}
	lease, ok, err := c.AllocationCoordinator.AcquireLock(ctx, name, ttl)
	if !ok && err == nil && c.contended != nil {
		select {
		case c.contended <- struct{}{}:
		default:
		}
	}
	return lease, ok, err
}

func (c *observedCoordinator) ReleaseLock(ctx context.Context, lease storage.Lease) (bool, error) {
	ok, err := c.AllocationCoordinator.ReleaseLock(ctx, lease)
	if c.loseRelease {
		return false, nil
	}
	return ok, err
}

func TestCoordinatedRegistryTwoReplicas(t *testing.T) {
	store := storage.NewMemoryServerRegistry()
	c := &observedCoordinator{AllocationCoordinator: storage.NewMemoryAllocationCoordinator(), contended: make(chan struct{}, 1)}
	a := &coordinatedAllocator{store: store, started: make(chan struct{}, 2), proceed: make(chan struct{})}
	m := metrics.New(prometheus.NewRegistry())
	replicas := []*RegistryService{
		NewRegistryServiceWithAllocator(store, a, WithCoordinator(c), WithMetrics(m), WithAllocationWait(time.Second, time.Millisecond)),
		NewRegistryServiceWithAllocator(store, a, WithCoordinator(c), WithMetrics(m), WithAllocationWait(time.Second, time.Millisecond)),
	}
	type response struct {
		info storage.ServerInfo
		err  error
	}
	results := make(chan response, 2)
	go func() {
		info, err := replicas[0].FindServer(context.Background(), "cold")
		results <- response{info, err}
	}()
	select {
	case <-a.started:
	case <-time.After(2 * time.Second):
		t.Fatal("leader did not allocate")
	}
	go func() {
		info, err := replicas[1].FindServer(context.Background(), "cold")
		results <- response{info, err}
	}()
	select {
	case <-c.contended:
	case <-time.After(2 * time.Second):
		close(a.proceed)
		t.Fatal("second replica did not contend")
	}
	close(a.proceed)
	for range 2 {
		select {
		case got := <-results:
			if got.err != nil || got.info.ServerID != "coordinated" {
				t.Fatalf("FindServer = %+v, %v", got.info, got.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("allocation did not finish")
		}
	}
	if got := a.calls.Load(); got != 1 {
		t.Fatalf("allocations = %d, want 1", got)
	}
	if got := testutil.ToFloat64(m.AllocationLockContentionTotal.WithLabelValues(constants.DefaultGameID, metrics.AllocationKindMap)); got != 1 {
		t.Fatalf("contention = %v, want 1", got)
	}
	// Exercise many subsequent calls on both replicas after the first wait.
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := replicas[i%2].FindServer(context.Background(), "cold"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := a.calls.Load(); got != 1 {
		t.Fatalf("retry allocations = %d, want 1", got)
	}
}

func TestCoordinatedRegistryCrashedLeaderExpires(t *testing.T) {
	ctx := context.Background()
	store := storage.NewMemoryServerRegistry()
	c := storage.NewMemoryAllocationCoordinator()
	now := time.Now()
	var offset atomic.Int64
	c.SetClock(func() time.Time { return now.Add(time.Duration(offset.Load())) })
	if _, ok, err := c.AcquireLock(ctx, "map:cuvara:cold", time.Second); !ok || err != nil {
		t.Fatalf("crashed lease: %v, %v", ok, err)
	}
	a := &coordinatedAllocator{store: store}
	svc := NewRegistryServiceWithAllocator(store, a, WithCoordinator(c), WithAllocationWait(10*time.Millisecond, time.Millisecond))
	if _, err := svc.FindServer(ctx, "cold"); !errors.Is(err, ErrServerStarting) {
		t.Fatalf("held lease error = %v", err)
	}
	if a.calls.Load() != 0 {
		t.Fatal("allocated while crashed lease was live")
	}
	offset.Store(int64(2 * time.Second))
	if got, err := svc.FindServer(ctx, "cold"); err != nil || got.ServerID != "coordinated" {
		t.Fatalf("recovered = %+v, %v", got, err)
	}
	if a.calls.Load() != 1 {
		t.Fatalf("recovery allocations = %d", a.calls.Load())
	}
}

func TestCoordinatedRegistryFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name        string
		acquireErr  error
		loseRelease bool
	}{
		{"acquire error", errors.New("redis unavailable"), false},
		{"lease lost", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := storage.NewMemoryServerRegistry()
			c := &observedCoordinator{AllocationCoordinator: storage.NewMemoryAllocationCoordinator(), acquireErr: tc.acquireErr, loseRelease: tc.loseRelease}
			a := &coordinatedAllocator{store: store}
			m := metrics.New(prometheus.NewRegistry())
			svc := NewRegistryServiceWithAllocator(store, a, WithCoordinator(c), WithMetrics(m))
			if _, err := svc.FindServer(context.Background(), "cold"); !errors.Is(err, ErrServerStarting) {
				t.Fatalf("error = %v", err)
			}
			if tc.acquireErr != nil && a.calls.Load() != 0 {
				t.Fatal("unguarded allocation on coordinator failure")
			}
			if tc.loseRelease && testutil.ToFloat64(m.AllocationLeaseLostTotal.WithLabelValues("cuvara", "map")) != 1 {
				t.Fatal("lost lease was not counted")
			}
		})
	}
}

func TestCoordinatedRegistryRechecksAfterAcquisition(t *testing.T) {
	store := storage.NewMemoryServerRegistry()
	a := &coordinatedAllocator{store: store}
	svc := NewRegistryServiceWithAllocator(store, a, WithCoordinator(storage.NewMemoryAllocationCoordinator()))
	info := storage.ServerInfo{ServerID: "winner", MapID: "cold", Capacity: 10}
	if err := store.Register(context.Background(), info); err != nil {
		t.Fatal(err)
	}
	got, err := svc.allocateCoordinated(context.Background(), "cuvara", "cold")
	if err != nil || got.ServerID != "winner" || a.calls.Load() != 0 {
		t.Fatalf("stale lookup recheck = %+v, %v; allocations=%d", got, err, a.calls.Load())
	}
}

func TestCoordinatedRegistryFollowerValidatesEntry(t *testing.T) {
	for _, tc := range []struct {
		name  string
		entry storage.ServerInfo
		want  error
	}{
		{"wrong map", storage.ServerInfo{ServerID: "s", MapID: "other", Capacity: 10}, ErrFleetMapMismatch},
		{"wrong game", storage.ServerInfo{ServerID: "s", GameID: "ember", MapID: "cold", Capacity: 10}, ErrFleetMapMismatch},
		{"full", storage.ServerInfo{ServerID: "s", MapID: "cold", Capacity: 1, PlayerCount: 1}, ErrNoServerAvailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewRegistryService(&coordinatorIndexRegistry{ServerRegistry: storage.NewMemoryServerRegistry(), entries: []storage.ServerInfo{tc.entry}})
			if _, err := svc.awaitMapRegistration(context.Background(), "cuvara", "cold", time.Second); !errors.Is(err, tc.want) {
				t.Fatalf("follower error = %v, want %v", err, tc.want)
			}
		})
	}
}

type coordinatorIndexRegistry struct {
	storage.ServerRegistry
	entries []storage.ServerInfo
}

func (r *coordinatorIndexRegistry) FindByGameAndMapID(context.Context, string, string) ([]storage.ServerInfo, error) {
	return r.entries, nil
}
