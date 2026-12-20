//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/redis/go-redis/v9"

	gwmetrics "github.com/duycuong/rpg-mmo/gateway/metrics"
	gwregistry "github.com/duycuong/rpg-mmo/gateway/registry"
	gwserver "github.com/duycuong/rpg-mmo/gateway/server"
	gwsession "github.com/duycuong/rpg-mmo/gateway/session"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/logger"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/duycuong/rpg-mmo/shared/storage/redisstore"
)

func TestAllocScopeConcurrentCrossGateway(t *testing.T) {
	client := singleflightRedis(t, miniredis.RunT(t))
	const players = 16
	info := storage.ServerInfo{
		ServerID: "alloc-scope-server", GameID: "tenanta", MapID: "alloc-scope-cold-map",
		Addr: "127.0.0.1:19201", Transport: "kcp", Capacity: players + 1,
	}
	alloc := &allocScopeAllocator{reg: redisstore.NewServerRegistryWithClient(client, time.Minute), info: info}
	scope, err := gwregistry.NewScope(info.GameID)
	if err != nil {
		t.Fatal(err)
	}
	metrics := gwmetrics.New(prometheus.NewRegistry())
	metrics.SetGames([]string{"tenanta", "tenantb"})
	var addrs [2]string
	for i := range addrs {
		addrs[i] = startAllocScopeGateway(t, client, alloc, scope, metrics, fmt.Sprintf("alloc-scope-gw-%d", i))
	}
	if addrs[0] == addrs[1] {
		t.Fatal("gateways share a listener")
	}
	clients := make([]*MockClient, players)
	for i := range clients {
		c, auth := mgAuth(t, addrs[i%2], mgClientToken(t, fmt.Sprintf("alloc-scope-player-%d", i), info.GameID), messages.EncodingProto)
		t.Cleanup(func() { _ = c.Close() })
		if !auth.OK {
			t.Fatalf("tenant auth refused: %s", auth.Error)
		}
		clients[i] = c
	}
	// No server is registered until this concurrent cold-map burst reaches the
	// shared allocator. Indexed outcomes preserve the player/token association.
	outcomes := concurrentSingleflightEnterOutcomes(t, clients, info.MapID)
	for i, outcome := range outcomes {
		if outcome.err != nil || outcome.kicked {
			t.Fatalf("player %d: enter error=%v, kicked=%t", i, outcome.err, outcome.kicked)
		}
		assertTenantScopeAssignment(t, outcome.response, info, fmt.Sprintf("alloc-scope-player-%d", i))
	}
	if got := alloc.calls.Load(); got != 1 {
		t.Fatalf("allocator calls = %d, want 1 for (%s, %s)", got, info.GameID, info.MapID)
	}
	slotsKey := constants.AllocationKeyPrefix + "slots:" + info.GameID + ":" + info.ServerID
	if got, err := client.ZCard(context.Background(), slotsKey).Result(); err != nil || got != players {
		t.Fatalf("tenant reservations = %d, error=%v; want %d", got, err, players)
	}

	foreign, auth := mgAuth(t, addrs[1], mgClientToken(t, "alloc-scope-foreign", "tenantb"), messages.EncodingProto)
	t.Cleanup(func() { _ = foreign.Close() })
	// Both tenants are configured at auth: this refusal must exercise scope in
	// the allocation path rather than the gateway's configured-games gate.
	if !auth.OK {
		t.Fatalf("foreign auth refused before scope check: %s", auth.Error)
	}
	assertTenantScopeRefused(t, enterSingleflightMap(t, foreign, info.MapID))
	if got := alloc.calls.Load(); got != 1 {
		t.Fatalf("foreign gateway request reached allocator: calls=%d, want 1", got)
	}

	// Exercise the backend-neutral seam on an independent service, retaining
	// the allocator so a missing scope check would provision another server.
	var seam gwregistry.ServerAllocator = gwregistry.NewRegistryServiceWithAllocator(
		redisstore.NewServerRegistryWithClient(client, time.Minute), alloc,
		gwregistry.WithScope(scope), gwregistry.WithMetrics(metrics),
		gwregistry.WithCoordinator(redisstore.NewAllocationCoordinatorWithClient(client)),
		gwregistry.WithAllocationWait(time.Second, 10*time.Millisecond),
	)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	status, err := seam.Allocate(ctx, gwregistry.NewGameServerAllocation(info.GameID, info.MapID))
	if err != nil || status.State != gwregistry.AllocationStateAllocated || status.GameServerName != info.ServerID || status.Server != info || status.Address != "127.0.0.1" || len(status.Ports) != 1 || status.Ports[0].Port != 19201 {
		t.Fatalf("scoped allocation seam: status=%+v, error=%v", status, err)
	}
	foreignStatus, err := seam.Allocate(ctx, gwregistry.NewGameServerAllocation("tenantb", info.MapID))
	if !errors.Is(err, gwregistry.ErrOutOfScope) || foreignStatus.State == gwregistry.AllocationStateAllocated || foreignStatus.Server.Addr != "" {
		t.Fatalf("foreign allocation seam: status=%+v, error=%v", foreignStatus, err)
	}
	if got := alloc.calls.Load(); got != 1 {
		t.Fatalf("allocation seam provisioned again: calls=%d, want 1", got)
	}
	for _, check := range []struct {
		game, result string
		want         float64
	}{
		{"tenanta", gwmetrics.ResultOK, 1},
		{"tenanta", gwmetrics.ResultFail, 0},
		{"tenantb", gwmetrics.ResultOK, 0},
		{"tenantb", gwmetrics.ResultFail, 0},
	} {
		var metric dto.Metric
		if err := metrics.AllocationsTotal.WithLabelValues(check.game, check.result).Write(&metric); err != nil {
			t.Fatal(err)
		}
		if got := metric.GetCounter().GetValue(); got != check.want {
			t.Errorf("gateway_allocations_total{%s,%s} = %v, want %v", check.game, check.result, got, check.want)
		}
	}
}

type allocScopeAllocator struct {
	calls atomic.Int32
	reg   *redisstore.ServerRegistry
	info  storage.ServerInfo
}

func (a *allocScopeAllocator) AllocateServer(ctx context.Context, gameID, mapID string) (storage.ServerInfo, error) {
	a.calls.Add(1)
	// Keep the cold-map window open for the other replica, as in the existing
	// singleflight harness. Carry the request's tenant and map into registration.
	select {
	case <-ctx.Done():
		return storage.ServerInfo{}, ctx.Err()
	case <-time.After(75 * time.Millisecond):
	}
	info := a.info
	info.GameID, info.MapID = gameID, mapID
	if err := a.reg.Register(ctx, info); err != nil {
		return storage.ServerInfo{}, err
	}
	return info, nil
}

func startAllocScopeGateway(t *testing.T, client *redis.Client, alloc gwregistry.Allocator, scope gwregistry.Scope, metrics *gwmetrics.Metrics, id string) string {
	t.Helper()
	games, err := gwsession.ParseGames("tenanta,tenantb")
	if err != nil {
		t.Fatal(err)
	}
	coord := redisstore.NewAllocationCoordinatorWithClient(client)
	rs := gwregistry.NewRegistryServiceWithAllocator(redisstore.NewServerRegistryWithClient(client, time.Minute), alloc,
		gwregistry.WithScope(scope), gwregistry.WithCoordinator(coord), gwregistry.WithMetrics(metrics),
		gwregistry.WithAllocationWait(time.Second, 10*time.Millisecond))
	gw := gwserver.New(gwsession.NewSessionManager(redisstore.NewSessionStoreWithClient(client), id), rs, dotnetJWTSecret, logger.New("error"),
		gwserver.WithGames(games), gwserver.WithMetrics(metrics), gwserver.WithAllocationCoordinator(coord),
		gwserver.WithGameJoinTokenSecret("tenanta", tenantScopeJoinSecret("tenanta")),
		gwserver.WithGameJoinTokenSecret("tenantb", tenantScopeJoinSecret("tenantb")),
		gwserver.WithConnRateLimit(0, 0), gwserver.WithMsgRateLimit(0, 0))
	runDone := make(chan error, 1)
	go func() { runDone <- gw.Run("127.0.0.1:0") }()
	t.Cleanup(func() {
		gw.Shutdown()
		select {
		case err := <-runDone:
			if err != nil {
				t.Errorf("gateway Run: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("gateway Run did not stop")
		}
	})
	deadline := time.Now().Add(time.Second)
	for gw.Addr() == "" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if gw.Addr() == "" {
		t.Fatal("gateway did not start")
	}
	return gw.Addr()
}
