//go:build integration

package integration

import (
	"context"
	"fmt"
	"net"
	"strconv"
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
	"github.com/duycuong/rpg-mmo/shared/storage/redisstore"
)

// The C# process is the only writer of the registry and admitted set. In
// particular, do not pre-register it or synthesize player_count in this test:
// doing so would hide the admission/reservation overlap that caused #612.
func TestAllocationAdmissions_RealGameServer(t *testing.T) {
	for _, replicas := range []int{1, 2} {
		t.Run(fmt.Sprintf("gateways_%d", replicas), func(t *testing.T) {
			const capacity = 8
			mr := miniredis.RunT(t)
			client := singleflightRedis(t, mr)
			listen := net.JoinHostPort("127.0.0.1", strconv.Itoa(reserveUDPPort(t)))
			gsAddr, stop := startDotnetGameServerWith(t,
				[]string{"--addr", listen, "--capacity", strconv.Itoa(capacity)},
				[]string{"REDIS_ADDR=" + mr.Addr(), "REDIS_PASSWORD=", "GAMESERVER_PUBLIC_ADDR=" + listen})
			t.Cleanup(stop)
			if gsAddr != listen {
				t.Fatalf("game server address = %q, want %q", gsAddr, listen)
			}
			reg := redisstore.NewServerRegistryWithClient(client, 0)
			deadline := time.Now().Add(10 * time.Second)
			for {
				servers, err := reg.FindByMapID(context.Background(), dotnetMapID)
				if err != nil {
					t.Fatal(err)
				}
				if len(servers) == 1 {
					s := servers[0]
					if s.ServerID != dotnetServerID || s.Addr != listen || s.Capacity != capacity || s.PlayerCount != 0 {
						t.Fatalf("unexpected self-registration: %+v", s)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("C# game server did not self-register")
				}
				time.Sleep(10 * time.Millisecond)
			}

			addrs := make([]string, replicas)
			for i := range addrs {
				addrs[i] = startAdmissionGateway(t, client, fmt.Sprintf("admissions-gw-%d", i))
			}
			if replicas == 2 && addrs[0] == addrs[1] {
				t.Fatal("gateways share a listener")
			}
			// Authenticate before starting the ramp so all reservations must still
			// be live at its end; no TTL expiry may paper over double-counting.
			clients := make([]*MockClient, capacity+3)
			users := make([]string, len(clients))
			for i := range clients {
				users[i] = fmt.Sprintf("admissions-player-%d", i)
				token, err := jwt.Sign(users[i], dotnetJWTSecret, time.Minute)
				if err != nil {
					t.Fatal(err)
				}
				c, auth := mgAuth(t, addrs[i%replicas], token, messages.EncodingProto)
				t.Cleanup(func() { _ = c.Close() })
				if !auth.OK || auth.UserID != users[i] {
					t.Fatalf("auth %s: %+v", users[i], auth)
				}
				clients[i] = c
			}
			watchAdmissionCapacity(t, client, capacity)
			var admitted []string
			// One gateway ramps one by one; two gateways ramp in concurrent pairs.
			for next := 0; next < capacity; {
				width := replicas
				want := width
				if replicas == 2 && next == capacity-2 {
					// Both replicas race for the last two slots, including two
					// excess users, while six real admissions remain published.
					width = 4
				}
				outcomes := concurrentSingleflightEnterOutcomes(t, clients[next:next+width], dotnetMapID)
				joined := 0
				for i, outcome := range outcomes {
					if outcome.err != nil || outcome.kicked {
						t.Fatalf("enter %s: error=%v kicked=%t", users[next+i], outcome.err, outcome.kicked)
					}
					resp := outcome.response
					if resp.Error != "" {
						assertAdmissionFull(t, resp)
						continue
					}
					if resp.ServerAddr != listen || resp.Transport != "kcp" || resp.JoinToken == "" {
						t.Fatalf("invalid assignment: %+v", resp)
					}
					joinAdmissionClient(t, resp, users[next+i])
					admitted = append(admitted, users[next+i])
					joined++
				}
				if joined != want {
					t.Fatalf("wave at %d admitted %d/%d, want %d", next, joined, width, want)
				}
				waitAdmissionPublication(t, client, admitted, capacity)
				if len(admitted) == capacity/2 {
					// The assertions above require four committed players AND four
					// live reservations. The old rule computes 4+4 >= 8 and
					// rejects the next wave, so this is a regression witness.
					t.Logf("old rule would now reject: player_count=%d + live reservations=%d >= capacity=%d", len(admitted), len(admitted), capacity)
				}
				next += width
			}
			if len(admitted) != capacity {
				t.Fatalf("admitted %d users, want %d", len(admitted), capacity)
			}
			// A further user must receive neither an address nor a join token.
			assertAdmissionFull(t, enterSingleflightMap(t, clients[len(clients)-1], dotnetMapID))
			waitAdmissionPublication(t, client, admitted, capacity)
			t.Logf("admitted %d/%d through %d gateway(s); overflow refused with all reservations still live", len(admitted), capacity, replicas)
		})
	}
}

func startAdmissionGateway(t *testing.T, client *redis.Client, id string) string {
	t.Helper()
	coord := redisstore.NewAllocationCoordinatorWithClient(client)
	rs := gwregistry.NewRegistryService(redisstore.NewServerRegistryWithClient(client, 0), gwregistry.WithCoordinator(coord))
	gw := gwserver.New(gwsession.NewSessionManager(redisstore.NewSessionStoreWithClient(client), id), rs, dotnetJWTSecret, logger.New("error"),
		gwserver.WithJoinTokenSecret(dotnetJoinTokenSecret), gwserver.WithAllocationCoordinator(coord),
		gwserver.WithConnRateLimit(0, 0), gwserver.WithMsgRateLimit(0, 0))
	done := make(chan error, 1)
	go func() { done <- gw.Run("127.0.0.1:0") }()
	t.Cleanup(func() {
		gw.Shutdown()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("gateway Run: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("gateway did not stop")
		}
	})
	deadline := time.Now().Add(3 * time.Second)
	for gw.Addr() == "" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if gw.Addr() == "" {
		t.Fatal("gateway did not bind")
	}
	return gw.Addr()
}

func joinAdmissionClient(t *testing.T, resp messages.EnterWorldResponse, user string) {
	t.Helper()
	c, err := NewGameClientFor(resp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	env, err := messages.NewEnvelopeAs(messages.EncodingProto, messages.MsgJoinToken, messages.JoinTokenRequest{Token: resp.JoinToken})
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
	var join messages.JoinTokenResponse
	if got.Type != messages.MsgJoinTokenResp {
		t.Fatalf("join response type = %v", got.Type)
	}
	if err := got.UnmarshalPayload(&join); err != nil {
		t.Fatal(err)
	}
	if !join.OK || join.UserID != user {
		t.Fatalf("game server admission for %s: %+v", user, join)
	}
	// Keep draining snapshots so earlier players remain healthy while later
	// players join. Closing the socket stops this reader before test cleanup.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, err := c.Receive(); err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { _ = c.Close(); <-done })
}

func assertAdmissionFull(t *testing.T, resp messages.EnterWorldResponse) {
	t.Helper()
	if resp.Error != "no server available for map" || resp.JoinToken != "" || resp.ServerAddr != "" {
		t.Fatalf("expected capacity refusal without assignment, got %+v", resp)
	}
}

func waitAdmissionPublication(t *testing.T, client *redis.Client, users []string, capacity int) {
	t.Helper()
	ctx := context.Background()
	key := "servers:id:" + dotnetServerID
	admittedKey := constants.AllocationKeyPrefix + "admitted:" + constants.DefaultGameID + ":" + dotnetServerID
	deadline := time.Now().Add(5 * time.Second)
	for {
		count, err := client.HGet(ctx, key, "player_count").Int()
		if err != nil {
			t.Fatal(err)
		}
		if count > capacity {
			t.Fatalf("registry player_count=%d exceeds capacity=%d", count, capacity)
		}
		members, err := client.SMembers(ctx, admittedKey).Result()
		if err != nil {
			t.Fatal(err)
		}
		if count == len(users) && len(members) == len(users) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("C# publication: player_count=%d admitted=%v, want %v", count, members, users)
		}
		time.Sleep(5 * time.Millisecond)
	}
	for _, user := range users {
		if ok, err := client.SIsMember(ctx, admittedKey, user).Result(); err != nil || !ok {
			t.Fatalf("admitted set missing %s: member=%t error=%v", user, ok, err)
		}
	}
	// TIME and ZCOUNT run together, using Redis's clock just like the reserve
	// script. This proves the overlap is real, rather than expired reservations.
	live, err := client.Eval(ctx, `local now = redis.call('TIME'); return redis.call('ZCOUNT', KEYS[1], '(' .. (tonumber(now[1])*1000 + math.floor(tonumber(now[2])/1000)), '+inf')`,
		[]string{singleflightSlotsKey(dotnetServerID)}).Int()
	if err != nil || live != len(users) {
		t.Fatalf("live reservations=%d error=%v, want %d overlapping committed players", live, err, len(users))
	}
}

func watchAdmissionCapacity(t *testing.T, client *redis.Client, capacity int) {
	t.Helper()
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			count, err := client.HGet(context.Background(), "servers:id:"+dotnetServerID, "player_count").Int()
			if err == nil && count > capacity {
				err = fmt.Errorf("observed registry player_count=%d above capacity=%d", count, capacity)
			}
			if err != nil {
				done <- err
				return
			}
			select {
			case <-stop:
				done <- nil
				return
			case <-ticker.C:
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}
