//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/redis/go-redis/v9"

	gwmetrics "github.com/duycuong/rpg-mmo/gateway/metrics"
	gwregistry "github.com/duycuong/rpg-mmo/gateway/registry"
	gwserver "github.com/duycuong/rpg-mmo/gateway/server"
	gwsession "github.com/duycuong/rpg-mmo/gateway/session"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/logger"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage/redisstore"
)

// These tests stop at the gateway's redirect. Both replicas use real TCP,
// atomic Redis ownership, and the production Redis Streams kick consumer;
// no game-server process or external Redis is needed.
func TestCrossGatewayDupLoginKick(t *testing.T) {
	client, replicas := newDupLoginReplicas(t)
	const user = "cross-gateway-player"
	a := dialSingleflight(t, replicas[0].addr, user)
	previous := dupLoginOwner(t, client, user)
	if previous.JoinTokenJTI != "" || previous.ServerID != "" {
		t.Fatal("test must supersede an authenticated session before EnterWorld")
	}
	b := dialSingleflight(t, replicas[1].addr, user)
	assertDupLoginTCPKick(t, a)
	// The callback completes after the eviction metric is recorded; socket EOF
	// alone need not synchronise with that final counter increment.
	select {
	case <-replicas[0].handled:
	case <-time.After(3 * time.Second):
		t.Fatal("A did not handle the Redis kick event")
	}
	assertDupLoginOwner(t, client, user, replicas[1].id, previous.OwnerToken)
	assertDupLoginEnterWorld(t, b, user)
	assertDupLoginOwner(t, client, user, replicas[1].id, previous.OwnerToken)
	assertDupLoginMetric(t, replicas[0], gwmetrics.DuplicateKickRemote, 1)
}

func TestCrossGatewayDupLoginRace(t *testing.T) {
	client, replicas := newDupLoginReplicas(t)
	const rounds = 20
	for round := 0; round < rounds; round++ {
		t.Run(fmt.Sprintf("round_%02d", round), func(t *testing.T) {
			user := fmt.Sprintf("racing-player-%02d", round)
			var sockets [2]*MockClient
			for i := range sockets {
				c, err := NewGatewayClient(replicas[i].addr)
				if err != nil {
					t.Fatal(err)
				}
				sockets[i] = c
				t.Cleanup(func() { _ = c.Close() })
			}
			token, err := jwt.Sign(user, singleflightSecret, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			auth, err := messages.NewEnvelopeAs(messages.EncodingProto, messages.MsgAuth, messages.AuthRequest{Token: token})
			if err != nil {
				t.Fatal(err)
			}
			start := make(chan struct{})
			type result struct {
				index int
				live  bool
				err   error
			}
			results := make(chan result, 2)
			for i, socket := range sockets {
				go func() {
					<-start
					if err := socket.conn.SetWriteDeadline(time.Now().Add(3 * time.Second)); err != nil {
						results <- result{index: i, err: err}
						return
					}
					if err := socket.Send(auth); err != nil {
						results <- result{index: i, err: err}
						return
					}
					live, err := observeDupLoginSocket(socket)
					results <- result{index: i, live: live, err: err}
				}()
			}
			close(start)
			live, winner := 0, -1
			for range sockets {
				got := <-results
				if got.err != nil {
					t.Errorf("gateway %s: %v", replicas[got.index].id, got.err)
				}
				if got.live {
					live++
					winner = got.index
				}
			}
			if t.Failed() {
				t.FailNow()
			}
			if live != 1 {
				t.Fatalf("live sockets = %d, want exactly 1", live)
			}
			assertDupLoginOwner(t, client, user, replicas[winner].id, "")
			// A real request proves the surviving socket is still authenticated.
			assertDupLoginEnterWorld(t, sockets[winner], user)
			assertDupLoginOwner(t, client, user, replicas[winner].id, "")
		})
	}
}

func TestCrossGatewayDupLoginOwnerCrash(t *testing.T) {
	t.Run("seeded_dead_owner", func(t *testing.T) {
		client, replicas := newDupLoginReplicas(t)
		const user = "dead-owner-player"
		dead := gwsession.NewSessionManager(redisstore.NewSessionStoreWithClient(client), "dead-gateway")
		oldToken, _, err := dead.ClaimGameSession(context.Background(), constants.DefaultGameID, user)
		if err != nil {
			t.Fatal(err)
		}
		b := dupLoginBoundedAuth(t, replicas[1].addr, user)
		assertDupLoginOwner(t, client, user, replicas[1].id, oldToken)
		assertDupLoginEnterWorld(t, b, user)
	})
	t.Run("stopped_owner_without_session_release", func(t *testing.T) {
		client, replicas := newDupLoginReplicas(t)
		const user = "crashed-owner-player"
		a := dialSingleflight(t, replicas[0].addr, user)
		previous := dupLoginOwner(t, client, user)
		// In-process crash simulation: stop A's network and consumer while
		// disabling its per-socket Redis release, preserving the crash residue.
		// This avoids adding a production crash hook or spawning a process.
		replicas[0].store.crashed.Store(true)
		replicas[0].stop()
		select {
		case <-replicas[0].store.unreleased:
		case <-time.After(3 * time.Second):
			t.Fatal("A's disconnected socket did not reach the suppressed release")
		}
		assertDupLoginEOF(t, a)
		residue := dupLoginOwner(t, client, user)
		if residue.GatewayID != replicas[0].id || residue.OwnerToken != previous.OwnerToken {
			t.Fatalf("crash residue changed: %+v", residue)
		}
		b := dupLoginBoundedAuth(t, replicas[1].addr, user)
		assertDupLoginOwner(t, client, user, replicas[1].id, previous.OwnerToken)
		assertDupLoginEnterWorld(t, b, user)
	})
}

func TestDupLoginSameGatewayStillKicks(t *testing.T) {
	client, replicas := newDupLoginReplicas(t)
	const user = "same-gateway-player"
	a := dialSingleflight(t, replicas[0].addr, user)
	previous := dupLoginOwner(t, client, user)
	b := dialSingleflight(t, replicas[0].addr, user)
	assertDupLoginTCPKick(t, a)
	assertDupLoginOwner(t, client, user, replicas[0].id, previous.OwnerToken)
	assertDupLoginEnterWorld(t, b, user)
	assertDupLoginOwner(t, client, user, replicas[0].id, previous.OwnerToken)
	assertDupLoginMetric(t, replicas[0], gwmetrics.DuplicateKickLocal, 1)
}

type dupLoginReplica struct {
	id      string
	addr    string
	store   *dupLoginCrashStore
	metrics *prometheus.Registry
	handled chan struct{}
	stop    func()
}

// Embedding keeps every real ownership primitive except the crash-only release
// suppression. Only A's store is disabled; B shares the healthy Redis client.
type dupLoginCrashStore struct {
	*redisstore.SessionStore
	crashed    atomic.Bool
	unreleased chan struct{}
}

func (s *dupLoginCrashStore) DeleteIfOwner(ctx context.Context, key, token string) (bool, error) {
	if s.crashed.Load() {
		select {
		case s.unreleased <- struct{}{}:
		default:
		}
		return false, nil
	}
	return s.SessionStore.DeleteIfOwner(ctx, key, token)
}

func newDupLoginReplicas(t *testing.T) (*redis.Client, [2]*dupLoginReplica) {
	t.Helper()
	client := singleflightRedis(t, miniredis.RunT(t))
	reg := redisstore.NewServerRegistryWithClient(client, time.Minute)
	if err := reg.Register(context.Background(), singleflightServer("dup-server", "dup-map", 100, 0)); err != nil {
		t.Fatal(err)
	}
	var replicas [2]*dupLoginReplica
	for i := range replicas {
		r := &dupLoginReplica{id: fmt.Sprintf("dup-gw-%d", i), metrics: prometheus.NewRegistry(), handled: make(chan struct{}, 128)}
		r.store = &dupLoginCrashStore{SessionStore: redisstore.NewSessionStoreWithClient(client), unreleased: make(chan struct{}, 1)}
		stream := redisstore.NewEventStreamWithClient(client, "gw:"+r.id, r.id)
		stream.SetBlockTimeout(25 * time.Millisecond)
		var gw *gwserver.Gateway
		consumer := gwserver.NewKickConsumer(stream, r.id, func(game, user, jti, token string) {
			gw.FindAndCloseConnection(game, user, jti, token)
			select {
			case r.handled <- struct{}{}:
			default:
			}
		}, logger.New("error"))
		coord := redisstore.NewAllocationCoordinatorWithClient(client)
		rs := gwregistry.NewRegistryService(reg, gwregistry.WithCoordinator(coord))
		gw = gwserver.New(gwsession.NewSessionManager(r.store, r.id), rs, singleflightSecret, logger.New("error"),
			gwserver.WithAllocationCoordinator(coord), gwserver.WithMetrics(gwmetrics.New(r.metrics)),
			gwserver.WithKickStream(stream), gwserver.WithKickConsumer(consumer),
			gwserver.WithConnRateLimit(0, 0), gwserver.WithMsgRateLimit(0, 0))
		runDone := make(chan error, 1)
		go func() { runDone <- gw.Run("127.0.0.1:0") }()
		var stopOnce sync.Once
		r.stop = func() {
			stopOnce.Do(func() {
				gw.Shutdown()
				select {
				case err := <-runDone:
					if err != nil {
						t.Errorf("gateway %s Run: %v", r.id, err)
					}
				case <-time.After(3 * time.Second):
					t.Errorf("gateway %s did not stop", r.id)
				}
				if err := stream.Close(); err != nil {
					t.Errorf("close %s stream: %v", r.id, err)
				}
			})
		}
		t.Cleanup(r.stop)
		// Addr has no readiness notification. Poll only listener startup;
		// protocol synchronisation below always uses bounded socket reads.
		ticker := time.NewTicker(time.Millisecond)
		deadline := time.NewTimer(3 * time.Second)
		for gw.Addr() == "" {
			select {
			case <-ticker.C:
			case <-deadline.C:
				ticker.Stop()
				t.Fatal("gateway listener did not start")
			}
		}
		ticker.Stop()
		deadline.Stop()
		r.addr = gw.Addr()
		replicas[i] = r
	}
	if replicas[0].addr == replicas[1].addr {
		t.Fatal("replicas share a listener")
	}
	return client, replicas
}

func dupLoginOwner(t *testing.T, client *redis.Client, user string) gwsession.SessionData {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	owner, err := gwsession.NewSessionManager(redisstore.NewSessionStoreWithClient(client)).GetSession(ctx, user)
	if err != nil {
		t.Fatalf("read session owner: %v", err)
	}
	return owner
}

func assertDupLoginOwner(t *testing.T, client *redis.Client, user, gateway, oldToken string) {
	t.Helper()
	owner := dupLoginOwner(t, client, user)
	if owner.GatewayID != gateway || owner.OwnerToken == "" || owner.OwnerToken == oldToken {
		t.Fatalf("session owner = %+v; want gateway %s with a fresh nonempty token", owner, gateway)
	}
}

func assertDupLoginEnterWorld(t *testing.T, c *MockClient, user string) {
	t.Helper()
	assertSingleflightAssignment(t, enterSingleflightMap(t, c, "dup-map"), singleflightServer("dup-server", "dup-map", 100, 0), user)
}

func dupLoginBoundedAuth(t *testing.T, addr, user string) *MockClient {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	c, err := NewGatewayClient(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.conn.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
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
	response, err := messages.Decode(c.conn)
	if err != nil || response.Type != messages.MsgAuthResp {
		t.Fatalf("replacement login did not authenticate within 3s: type=%v error=%v", response.Type, err)
	}
	var auth messages.AuthResponse
	if err := response.UnmarshalPayload(&auth); err != nil || !auth.OK {
		t.Fatalf("replacement login rejected: %+v, error=%v", auth, err)
	}
	if err := c.conn.SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	return c
}

func assertDupLoginTCPKick(t *testing.T, c *MockClient) {
	t.Helper()
	for _, want := range []messages.MsgType{messages.MsgKick, messages.MsgDisconnect} {
		env, err := c.Receive()
		if err != nil || env.Type != want {
			t.Fatalf("eviction frame = %v, error = %v; want %v", env.Type, err, want)
		}
		if err := dupLoginKickReason(env); err != nil {
			t.Fatal(err)
		}
	}
	assertDupLoginEOF(t, c)
}

func assertDupLoginEOF(t *testing.T, c *MockClient) {
	t.Helper()
	if err := c.conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if env, err := messages.Decode(c.conn); !errors.Is(err, io.EOF) {
		t.Fatalf("TCP socket did not close with EOF: frame=%v error=%v", env.Type, err)
	}
}

// Observe without sending activity: a broken remote kick must not be hidden by
// an ownership check triggered by the test itself. A winner must authenticate
// and remain silent until the deadline; a loser must get both kick frames and
// EOF, even when it loses before its successful AuthResp can be sent.
func observeDupLoginSocket(c *MockClient) (bool, error) {
	if err := c.conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return false, err
	}
	authed, kicked, disconnected := false, false, false
	for {
		env, err := messages.Decode(c.conn)
		if err != nil {
			var timeout net.Error
			if errors.As(err, &timeout) && timeout.Timeout() && authed && !kicked && !disconnected {
				return true, nil
			}
			if errors.Is(err, io.EOF) && kicked && disconnected {
				return false, nil
			}
			return false, fmt.Errorf("auth=%t kick=%t disconnect=%t: %w", authed, kicked, disconnected, err)
		}
		switch env.Type {
		case messages.MsgAuthResp:
			var response messages.AuthResponse
			if err := env.UnmarshalPayload(&response); err != nil || !response.OK || kicked || authed {
				return false, fmt.Errorf("unexpected auth response %+v: %v", response, err)
			}
			authed = true
		case messages.MsgKick, messages.MsgDisconnect:
			if err := dupLoginKickReason(env); err != nil {
				return false, err
			}
			if env.Type == messages.MsgKick && !kicked && !disconnected {
				kicked = true
			} else if env.Type == messages.MsgDisconnect && kicked && !disconnected {
				disconnected = true
			} else {
				return false, fmt.Errorf("out-of-order eviction frame %v", env.Type)
			}
		default:
			return false, fmt.Errorf("unexpected frame %v", env.Type)
		}
	}
}

func dupLoginKickReason(env messages.Envelope) error {
	var reason string
	if env.Type == messages.MsgKick {
		var payload messages.KickMessage
		if err := env.UnmarshalPayload(&payload); err != nil {
			return err
		}
		reason = payload.Reason
	} else {
		var payload messages.DisconnectMessage
		if err := env.UnmarshalPayload(&payload); err != nil {
			return err
		}
		reason = payload.Reason
	}
	if reason != gwserver.KickReasonDuplicateLogin {
		return fmt.Errorf("eviction frame %v reason=%q, want duplicate_login", env.Type, reason)
	}
	return nil
}

func assertDupLoginMetric(t *testing.T, r *dupLoginReplica, path string, want float64) {
	t.Helper()
	families, err := r.metrics.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() != "gateway_duplicate_login_kicks_total" {
			continue
		}
		for _, metric := range family.Metric {
			labels := make(map[string]string)
			for _, label := range metric.Label {
				labels[label.GetName()] = label.GetValue()
			}
			if labels["game"] == constants.DefaultGameID && labels["path"] == path {
				if got := metric.GetCounter().GetValue(); got != want {
					t.Fatalf("%s kick counter path=%s: got %v, want %v", r.id, path, got, want)
				}
				return
			}
		}
	}
	t.Fatalf("missing duplicate-login kick metric game=%s path=%s", constants.DefaultGameID, path)
}
