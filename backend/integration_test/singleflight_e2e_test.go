//go:build integration

package integration

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	gwregistry "github.com/duycuong/rpg-mmo/gateway/registry"
	gwserver "github.com/duycuong/rpg-mmo/gateway/server"
	gwsession "github.com/duycuong/rpg-mmo/gateway/session"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/logger"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/duycuong/rpg-mmo/shared/storage/redisstore"
)

const singleflightSecret = "singleflight-integration-secret"

// Every request crosses a real TCP listener. The tests stop at the redirect;
// no game server process is required.
func TestSingleflightSamePlayer(t *testing.T) {
	mr := miniredis.RunT(t)
	client := singleflightRedis(t, mr)
	reg := redisstore.NewServerRegistryWithClient(client, time.Minute)
	info := singleflightServer("same-server", "same-map", 10, 0)
	if err := reg.Register(context.Background(), info); err != nil {
		t.Fatal(err)
	}
	addrs := startSingleflightGateways(t, client, nil)
	const rounds = 12
	for round := 0; round < rounds; round++ {
		// Ownership is per login, so each round authenticates fresh sockets before
		// racing the assignment. One loser may receive the duplicate-login kick
		// instead of an EnterWorld response.
		clients := []*MockClient{dialSingleflight(t, addrs[0], "same-player"), dialSingleflight(t, addrs[1], "same-player")}
		outcomes := concurrentSingleflightEnterOutcomes(t, clients, info.MapID)
		succeeded := 0
		for i, outcome := range outcomes {
			if outcome.kicked {
				// B authenticated last and must retain ownership; only A may
				// take the superseded-session outcome in this ordered setup.
				if i != 0 {
					t.Fatalf("round %d: latest login on B was kicked", round)
				}
				continue
			}
			if outcome.err != nil {
				t.Fatalf("round %d: enter world: %v", round, outcome.err)
			}
			assertSingleflightAssignment(t, outcome.response, info, "same-player")
			succeeded++
		}
		if succeeded == 0 {
			t.Fatalf("round %d: both sockets were superseded", round)
		}
		assertSingleflightSlots(t, client, info.ServerID, 1)
		reservation, err := redisstore.NewAllocationCoordinatorWithClient(client).LookupReservation(context.Background(), constants.DefaultGameID, "same-player")
		if err != nil || reservation.ServerID != info.ServerID {
			t.Fatalf("round %d: reservation = %+v, error = %v", round, reservation, err)
		}
		members, err := client.ZRange(context.Background(), singleflightSlotsKey(info.ServerID), 0, -1).Result()
		if err != nil || len(members) != 1 || members[0] != "same-player" {
			t.Fatalf("round %d: slot members = %v, error = %v", round, members, err)
		}
	}
}

func TestSingleflightNearFullMap(t *testing.T) {
	mr := miniredis.RunT(t)
	client := singleflightRedis(t, mr)
	reg := redisstore.NewServerRegistryWithClient(client, time.Minute)
	const capacity, reported, players = 10, 7, 40
	info := singleflightServer("capacity-server", "capacity-map", capacity, reported)
	if err := reg.Register(context.Background(), info); err != nil {
		t.Fatal(err)
	}
	addrs := startSingleflightGateways(t, client, nil)
	clients := make([]*MockClient, players)
	for i := range clients {
		clients[i] = dialSingleflight(t, addrs[i%2], fmt.Sprintf("capacity-player-%d", i))
	}
	// Sample while joins race. No successful reservation is released or
	// expired in this scenario, so the final count also bounds earlier counts.
	stop := make(chan struct{})
	observed := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		var firstErr error
		for {
			count, err := client.ZCard(context.Background(), singleflightSlotsKey(info.ServerID)).Result()
			if firstErr == nil {
				if err != nil {
					firstErr = err
				} else if count > capacity-reported {
					firstErr = fmt.Errorf("observed %d reservations, limit %d", count, capacity-reported)
				}
			}
			select {
			case <-stop:
				observed <- firstErr
				return
			case <-ticker.C:
			}
		}
	}()
	responses := concurrentSingleflightJoins(t, clients, info.MapID)
	close(stop)
	if err := <-observed; err != nil {
		t.Error(err)
	}
	if len(responses) != players {
		t.Fatalf("responses = %d, want %d", len(responses), players)
	}
	succeeded, refused := 0, 0
	for _, response := range responses {
		if response.Error == "" {
			succeeded++
			assertSingleflightAssignment(t, response, info, "")
		} else {
			refused++
			if response.Error != "no server available for map" || response.JoinToken != "" {
				t.Errorf("unexpected refusal: error=%q, has_token=%t", response.Error, response.JoinToken != "")
			}
		}
	}
	if succeeded != capacity-reported || refused != players-(capacity-reported) {
		t.Fatalf("success/refusal counts = %d/%d, want 3/37", succeeded, refused)
	}
	assertSingleflightSlots(t, client, info.ServerID, capacity-reported)
}

func TestSingleflightColdMap(t *testing.T) {
	mr := miniredis.RunT(t)
	client := singleflightRedis(t, mr)
	const players = 20
	alloc := &delayedSingleflightAllocator{reg: redisstore.NewServerRegistryWithClient(client, time.Minute), info: singleflightServer("cold-server", "cold-map", players, 0)}
	addrs := startSingleflightGateways(t, client, alloc)
	clients := make([]*MockClient, players)
	for i := range clients {
		clients[i] = dialSingleflight(t, addrs[i%2], fmt.Sprintf("cold-player-%d", i))
	}
	responses := concurrentSingleflightJoins(t, clients, alloc.info.MapID)
	if calls := alloc.calls.Load(); calls != 1 {
		t.Errorf("allocator calls = %d, want 1", calls)
	}
	if len(responses) != players {
		t.Fatalf("responses = %d, want %d", len(responses), players)
	}
	for _, response := range responses {
		assertSingleflightAssignment(t, response, alloc.info, "")
	}
	assertSingleflightSlots(t, client, alloc.info.ServerID, players)
}

func TestSingleflightCrashRecovery(t *testing.T) {
	mr := miniredis.RunT(t)
	client := singleflightRedis(t, mr)
	reg := redisstore.NewServerRegistryWithClient(client, time.Minute)
	info := singleflightServer("recovery-server", "recovery-map", 1, 0)
	if err := reg.Register(context.Background(), info); err != nil {
		t.Fatal(err)
	}
	addrs := startSingleflightGateways(t, client, nil)
	const user = "recovery-player"
	key := constants.AllocationKeyPrefix + "lock:player:" + constants.DefaultGameID + ":" + user
	if err := client.Set(context.Background(), key, "999", time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	c := dialSingleflight(t, addrs[0], user)
	// miniredis keeps TTL fixed until FastForward. The first request waits out
	// the gateway's bounded lock wait while the dead owner's lease remains.
	response := enterSingleflightMap(t, c, info.MapID)
	if response.Error != "server is starting, retry shortly" || response.JoinToken != "" {
		t.Fatalf("live dead-owner lock: error=%q, has_token=%t", response.Error, response.JoinToken != "")
	}
	assertSingleflightSlots(t, client, info.ServerID, 0)
	if !mr.Exists(key) {
		t.Fatal("dead owner's lease disappeared before TTL elapsed")
	}
	mr.FastForward(1100 * time.Millisecond)
	if mr.Exists(key) {
		t.Fatal("dead owner's lease survived TTL")
	}
	// Retry on the other replica to prove recovery is shared across gateways.
	retry := dialSingleflight(t, addrs[1], user)
	assertSingleflightAssignment(t, enterSingleflightMap(t, retry, info.MapID), info, user)
	assertSingleflightSlots(t, client, info.ServerID, 1)
}

func singleflightRedis(t *testing.T, mr *miniredis.Miniredis) *redis.Client {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func singleflightServer(id, mapID string, capacity, players int) storage.ServerInfo {
	return storage.ServerInfo{ServerID: id, GameID: constants.DefaultGameID, MapID: mapID, Transport: "kcp", Addr: "127.0.0.1:19001", Capacity: capacity, PlayerCount: players}
}

func startSingleflightGateways(t *testing.T, client *redis.Client, alloc gwregistry.Allocator) [2]string {
	t.Helper()
	var addrs [2]string
	for i := range addrs {
		coord := redisstore.NewAllocationCoordinatorWithClient(client)
		reg := redisstore.NewServerRegistryWithClient(client, time.Minute)
		opts := []gwregistry.Option{gwregistry.WithCoordinator(coord), gwregistry.WithAllocationWait(2*time.Second, 10*time.Millisecond)}
		var rs *gwregistry.RegistryService
		if alloc == nil {
			rs = gwregistry.NewRegistryService(reg, opts...)
		} else {
			rs = gwregistry.NewRegistryServiceWithAllocator(reg, alloc, opts...)
		}
		gw := gwserver.New(gwsession.NewSessionManager(redisstore.NewSessionStoreWithClient(client), fmt.Sprintf("singleflight-gw-%d", i)), rs, singleflightSecret, logger.New("error"), gwserver.WithAllocationCoordinator(coord), gwserver.WithConnRateLimit(0, 0), gwserver.WithMsgRateLimit(0, 0))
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
		deadline := time.Now().Add(3 * time.Second)
		for gw.Addr() == "" && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if gw.Addr() == "" {
			t.Fatal("gateway did not start")
		}
		addrs[i] = gw.Addr()
	}
	if addrs[0] == addrs[1] {
		t.Fatal("gateways share a listener")
	}
	return addrs
}

func dialSingleflight(t *testing.T, addr, user string) *MockClient {
	t.Helper()
	c, err := NewGatewayClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	token, err := jwt.Sign(user, singleflightSecret, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	env, err := messages.NewEnvelopeAs(messages.EncodingProto, messages.MsgAuth, messages.AuthRequest{Token: token})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Send(env); err != nil {
		t.Fatal(err)
	}
	resp, err := c.Receive()
	if err != nil {
		t.Fatal(err)
	}
	if resp.Type != messages.MsgAuthResp {
		t.Fatalf("auth response type = %v", resp.Type)
	}
	var auth messages.AuthResponse
	if err := resp.UnmarshalPayload(&auth); err != nil {
		t.Fatal(err)
	}
	if !auth.OK {
		t.Fatalf("auth rejected: %s", auth.Error)
	}
	return c
}

func concurrentSingleflightJoins(t *testing.T, clients []*MockClient, mapID string) []messages.EnterWorldResponse {
	t.Helper()
	start := make(chan struct{})
	results := make(chan messages.EnterWorldResponse, len(clients))
	var wg sync.WaitGroup
	for _, client := range clients {
		wg.Add(1)
		go func(c *MockClient) { defer wg.Done(); <-start; results <- enterSingleflightMap(t, c, mapID) }(client)
	}
	close(start)
	wg.Wait()
	close(results)
	var responses []messages.EnterWorldResponse
	for response := range results {
		responses = append(responses, response)
	}
	return responses
}

type singleflightEnterOutcome struct {
	response messages.EnterWorldResponse
	kicked   bool
	err      error
}

func concurrentSingleflightEnterOutcomes(t *testing.T, clients []*MockClient, mapID string) []singleflightEnterOutcome {
	t.Helper()
	start := make(chan struct{})
	outcomes := make([]singleflightEnterOutcome, len(clients))
	var wg sync.WaitGroup
	for i, client := range clients {
		wg.Add(1)
		go func(index int, c *MockClient) {
			defer wg.Done()
			<-start
			outcomes[index] = enterSingleflightOutcome(c, mapID)
		}(i, client)
	}
	close(start)
	wg.Wait()
	return outcomes
}

func enterSingleflightOutcome(c *MockClient, mapID string) singleflightEnterOutcome {
	env, err := messages.NewEnvelopeAs(messages.EncodingProto, messages.MsgEnterWorld, messages.EnterWorldRequest{MapID: mapID})
	if err != nil {
		return singleflightEnterOutcome{err: err}
	}
	if err := c.Send(env); err != nil {
		return singleflightEnterOutcome{err: err}
	}
	got, err := c.Receive()
	if err != nil {
		return singleflightEnterOutcome{err: err}
	}
	if got.Type == messages.MsgKick {
		var kick messages.KickMessage
		if err := got.UnmarshalPayload(&kick); err != nil {
			return singleflightEnterOutcome{err: err}
		}
		if kick.Reason != gwserver.KickReasonDuplicateLogin {
			return singleflightEnterOutcome{err: fmt.Errorf("unexpected kick reason %q", kick.Reason)}
		}
		return singleflightEnterOutcome{kicked: true}
	}
	if got.Type != messages.MsgEnterWorldResp {
		return singleflightEnterOutcome{err: fmt.Errorf("enter world response type = %v", got.Type)}
	}
	var response messages.EnterWorldResponse
	if err := got.UnmarshalPayload(&response); err != nil {
		return singleflightEnterOutcome{err: err}
	}
	return singleflightEnterOutcome{response: response}
}

func enterSingleflightMap(t *testing.T, c *MockClient, mapID string) messages.EnterWorldResponse {
	t.Helper()
	env, err := messages.NewEnvelopeAs(messages.EncodingProto, messages.MsgEnterWorld, messages.EnterWorldRequest{MapID: mapID})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Send(env); err != nil {
		t.Fatal(err)
	}
	got, err := c.Receive()
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != messages.MsgEnterWorldResp {
		t.Fatalf("enter world response type = %v", got.Type)
	}
	var response messages.EnterWorldResponse
	if err := got.UnmarshalPayload(&response); err != nil {
		t.Fatal(err)
	}
	return response
}

func assertSingleflightAssignment(t *testing.T, response messages.EnterWorldResponse, info storage.ServerInfo, user string) {
	t.Helper()
	if response.Error != "" {
		t.Fatalf("enter world rejected: %s", response.Error)
	}
	if response.ServerAddr != info.Addr || response.Transport != "kcp" {
		t.Fatalf("redirect = %s/%s, want %s/kcp", response.ServerAddr, response.Transport, info.Addr)
	}
	claims, err := jwt.Verify(response.JoinToken, singleflightSecret)
	if err != nil {
		t.Fatalf("invalid join token: %v", err)
	}
	if claims.ServerID != info.ServerID || (user != "" && claims.UserID != user) {
		t.Fatalf("join claims server/user = %q/%q", claims.ServerID, claims.UserID)
	}
}

func singleflightSlotsKey(serverID string) string {
	return constants.AllocationKeyPrefix + "slots:" + constants.DefaultGameID + ":" + serverID
}

func assertSingleflightSlots(t *testing.T, client *redis.Client, serverID string, want int64) {
	t.Helper()
	count, err := client.ZCard(context.Background(), singleflightSlotsKey(serverID)).Result()
	if err != nil {
		t.Fatal(err)
	}
	if count != want {
		t.Fatalf("reservations = %d, want %d", count, want)
	}
}

type delayedSingleflightAllocator struct {
	calls atomic.Int32
	reg   *redisstore.ServerRegistry
	info  storage.ServerInfo
}

func (a *delayedSingleflightAllocator) AllocateServer(ctx context.Context, _, _ string) (storage.ServerInfo, error) {
	a.calls.Add(1)
	// Give the other replica time to observe the cold map before registration.
	// Registration errors propagate through the allocator call.
	select {
	case <-ctx.Done():
		return storage.ServerInfo{}, ctx.Err()
	case <-time.After(75 * time.Millisecond):
	}
	if err := a.reg.Register(ctx, a.info); err != nil {
		return storage.ServerInfo{}, err
	}
	return a.info, nil
}
