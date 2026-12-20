package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/metrics"
	"github.com/duycuong/rpg-mmo/gateway/registry"
	"github.com/duycuong/rpg-mmo/gateway/session"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/logger"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/ratelimit"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func newOwnershipGateway(t *testing.T, store storage.SessionStore, opts ...Option) (*Gateway, *metrics.Metrics) {
	t.Helper()
	reg := storage.NewMemoryServerRegistry()
	if err := reg.Register(context.Background(), storage.ServerInfo{ServerID: "srv", MapID: "map", Addr: "127.0.0.1:9000", Capacity: 10, Transport: "kcp"}); err != nil {
		t.Fatal(err)
	}
	m := metrics.New(prometheus.NewRegistry())
	gw := New(session.NewSessionManager(store, "gw-local"), registry.NewRegistryService(reg), testSecret, logger.New("error"), append([]Option{WithMetrics(m)}, opts...)...)
	return gw, m
}

func newOwnershipConn(t *testing.T) *ClientConn {
	t.Helper()
	conn, peer := net.Pipe()
	cc := NewClientConn(conn, logger.New("error"), ratelimit.Bucket{})
	t.Cleanup(func() { cc.Close(); _ = peer.Close() })
	return cc
}

func claimOwnershipConn(t *testing.T, gw *Gateway, cc *ClientConn) string {
	t.Helper()
	token, _, err := gw.sessions.ClaimGameSession(context.Background(), constants.DefaultGameID, "user")
	if err != nil {
		t.Fatal(err)
	}
	cc.setAuthenticatedGameAt("user", "", constants.DefaultGameID, time.Time{}, token)
	gw.trackUser(constants.DefaultGameID, "user", cc)
	gw.trackConn(cc, true)
	return token
}

func assertQueuedDuplicateKick(t *testing.T, cc *ClientConn) {
	t.Helper()
	for _, kind := range []messages.MsgType{messages.MsgKick, messages.MsgDisconnect} {
		select {
		case env := <-cc.sendCh:
			if env.Type != kind {
				t.Fatalf("frame = %v, want %v", env.Type, kind)
			}
			var payload struct {
				Reason string `json:"reason"`
			}
			if err := env.UnmarshalPayload(&payload); err != nil || payload.Reason != KickReasonDuplicateLogin {
				t.Fatalf("reason = %q, %v", payload.Reason, err)
			}
		default:
			t.Fatalf("missing frame %v", kind)
		}
	}
	if len(cc.sendCh) != 0 {
		t.Fatalf("extra queued frames = %d", len(cc.sendCh))
	}
	if !cc.closeAfterFlush.Load() || cc.UserID() != "" || cc.SessionToken() != "" {
		t.Fatal("eviction did not clear identity and request close")
	}
}

func authOwnershipConn(t *testing.T, gw *Gateway, cc *ClientConn) {
	t.Helper()
	token, err := jwt.Sign("user", testSecret, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	env, err := messages.NewEnvelope(messages.MsgAuth, messages.AuthRequest{Token: token})
	if err != nil {
		t.Fatal(err)
	}
	gw.handleAuth(cc, env)
}

type ownershipKickStream struct {
	storage.EventStream
	names  []string
	events []storage.Event
	fail   string
}

func (s *ownershipKickStream) Publish(_ context.Context, name string, ev storage.Event) error {
	s.names = append(s.names, name)
	s.events = append(s.events, ev)
	if name == s.fail {
		return errors.New("stream unavailable")
	}
	return nil
}

func TestAuthPublishesFencedGatewayKick(t *testing.T) {
	for _, inWorld := range []bool{false, true} {
		name := "before world"
		if inWorld {
			name = "in world"
		}
		t.Run(name, func(t *testing.T) {
			store := storage.NewMemorySessionStore()
			stream := &ownershipKickStream{}
			gw, m := newOwnershipGateway(t, store, WithKickStream(stream))
			old := session.NewSessionManager(store, "gw-remote")
			token, _, err := old.ClaimGameSession(context.Background(), constants.DefaultGameID, "user")
			if err != nil {
				t.Fatal(err)
			}
			if inWorld {
				if ok, err := old.UpdateOwnedGameSession(context.Background(), constants.DefaultGameID, "user", token, func(sd *session.SessionData) { sd.ServerID = "srv"; sd.JoinTokenJTI = "old-jti" }); err != nil || !ok {
					t.Fatalf("seed = %v, %v", ok, err)
				}
			}
			cc := newOwnershipConn(t)
			authOwnershipConn(t, gw, cc)
			want := 1
			if inWorld {
				want = 2
			}
			if len(stream.events) != want {
				t.Fatalf("events = %d, want %d", len(stream.events), want)
			}
			for i, ev := range stream.events {
				var fields map[string]any
				if err := json.Unmarshal(ev.Payload, &fields); err != nil {
					t.Fatal(err)
				}
				if stream.names[i] == constants.GatewayKickStream {
					if ev.Type != constants.EventGatewaySuperseded || fields["old_session_token"] != token || fields["old_gateway"] != "gw-remote" {
						t.Fatalf("gateway event = %s", ev.Payload)
					}
					if !inWorld && fields["jti"] != "" {
						t.Fatalf("pre-world jti = %v", fields["jti"])
					}
				} else {
					if _, ok := fields["old_session_token"]; ok {
						t.Fatalf("game-server payload changed: %s", ev.Payload)
					}
					if ev.Type != constants.EventSessionSuperseded || fields["jti"] != "old-jti" {
						t.Fatalf("game-server event = %s", ev.Payload)
					}
				}
			}
			if got := testutil.ToFloat64(m.GatewayKickPublishTotal.WithLabelValues("ok")); got != 1 {
				t.Fatalf("gateway publishes = %v", got)
			}
			if cc.SessionToken() == "" || cc.SessionToken() == token {
				t.Fatal("new login did not claim a fresh token")
			}
		})
	}
}

func TestGatewayKickTokenAndLegacyGuards(t *testing.T) {
	for _, tc := range []struct {
		name, game, token, jti string
		kicks                  bool
	}{
		{"token before world", "cuvara", "current", "", true},
		{"token wins over different jti", "cuvara", "current", "different", true},
		{"stale token cannot fall back", "cuvara", "stale", "joined", false},
		{"other game", "foo", "current", "joined", false},
		{"legacy matching jti", "cuvara", "", "joined", true},
		{"legacy empty jti", "cuvara", "", "", false},
		{"legacy stale jti", "cuvara", "", "stale", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gw, m := newOwnershipGateway(t, storage.NewMemorySessionStore())
			cc := newOwnershipConn(t)
			token := claimOwnershipConn(t, gw, cc)
			if tc.name != "token before world" {
				cc.SetJoinTokenJTI("joined")
			}
			eventToken := tc.token
			if eventToken == "current" {
				eventToken = token
			}
			consumer := NewKickConsumer(nil, "gw-local", gw.FindAndCloseConnection, logger.New("error"))
			ev := makeGatewayKickEvent(t, SessionSupersededEvent{GameID: tc.game, UserID: "user", OldGateway: "gw-local", OldSessionToken: eventToken, JTI: tc.jti})
			consumer.dispatch(ev)
			consumer.dispatch(ev) // At-least-once delivery must count one eviction.
			want := float64(0)
			if tc.kicks {
				want = 1
				assertQueuedDuplicateKick(t, cc)
			} else if cc.SessionToken() != token || len(cc.sendCh) != 0 {
				t.Fatal("stale event disturbed the live socket")
			}
			if got := testutil.ToFloat64(m.DuplicateLoginKicksTotal.WithLabelValues("cuvara", metrics.DuplicateKickRemote)); got != want {
				t.Fatalf("remote kicks = %v, want %v", got, want)
			}
		})
	}
}

type ownershipHookStore struct {
	storage.SessionOwnershipStore
	afterSwap func()
	afterGet  func()
	getErr    error
}

func (s *ownershipHookStore) Swap(ctx context.Context, key string, value []byte, ttl time.Duration) ([]byte, error) {
	prev, err := s.SessionOwnershipStore.Swap(ctx, key, value, ttl)
	if err == nil && s.afterSwap != nil {
		fn := s.afterSwap
		s.afterSwap = nil
		fn()
	}
	return prev, err
}

func (s *ownershipHookStore) Get(ctx context.Context, key string) ([]byte, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	raw, err := s.SessionOwnershipStore.Get(ctx, key)
	if s.afterGet != nil {
		fn := s.afterGet
		s.afterGet = nil
		fn()
	}
	return raw, err
}

func TestAuthPostClaimVerify(t *testing.T) {
	for _, failOpen := range []bool{false, true} {
		name := "newer owner evicts loser"
		if failOpen {
			name = "store failure fails open"
		}
		t.Run(name, func(t *testing.T) {
			base := storage.NewMemorySessionStore()
			store := &ownershipHookStore{SessionOwnershipStore: base}
			gw, m := newOwnershipGateway(t, store)
			var successor string
			store.afterSwap = func() {
				if failOpen {
					store.getErr = errors.New("redis unavailable")
					return
				}
				var err error
				successor, _, err = session.NewSessionManager(base, "gw-winner").ClaimGameSession(context.Background(), "cuvara", "user")
				if err != nil {
					t.Fatal(err)
				}
			}
			cc := newOwnershipConn(t)
			authOwnershipConn(t, gw, cc)
			if failOpen {
				if len(cc.sendCh) != 1 || (<-cc.sendCh).Type != messages.MsgAuthResp || cc.UserID() != "user" {
					t.Fatal("verify error rejected auth")
				}
			} else {
				assertQueuedDuplicateKick(t, cc)
				gw.cleanupSession(cc)
				sd, err := gw.sessions.GetGameSession(context.Background(), "cuvara", "user")
				if err != nil || sd.OwnerToken != successor {
					t.Fatalf("successor = %+v, %v", sd, err)
				}
				if got := testutil.ToFloat64(m.DuplicateLoginKicksTotal.WithLabelValues("cuvara", metrics.DuplicateKickSelfCheck)); got != 1 {
					t.Fatalf("self kicks = %v", got)
				}
			}
		})
	}
}

func TestSupersededSessionLifecycle(t *testing.T) {
	for _, operation := range []string{"cleanup", "check", "pong", "enter world"} {
		t.Run(operation, func(t *testing.T) {
			base := storage.NewMemorySessionStore()
			store := &ownershipHookStore{SessionOwnershipStore: base}
			gw, m := newOwnershipGateway(t, store)
			cc := newOwnershipConn(t)
			claimOwnershipConn(t, gw, cc)
			var successor string
			replace := func() {
				var err error
				successor, _, err = session.NewSessionManager(base, "gw-successor").ClaimGameSession(context.Background(), "cuvara", "user")
				if err != nil {
					t.Fatal(err)
				}
			}
			if operation == "enter world" {
				store.afterGet = replace
			} else {
				replace()
			}
			switch operation {
			case "cleanup":
				gw.cleanupSession(cc)
			case "check":
				if gw.checkSession(cc, messages.MsgEnterWorld) {
					t.Fatal("superseded socket passed check")
				}
			case "pong":
				gw.refreshSessionOnPong(cc)
			case "enter world":
				env, err := messages.NewEnvelope(messages.MsgEnterWorld, messages.EnterWorldRequest{MapID: "map"})
				if err != nil {
					t.Fatal(err)
				}
				gw.handleEnterWorld(cc, env)
			}
			sd, err := gw.sessions.GetGameSession(context.Background(), "cuvara", "user")
			if err != nil || sd.OwnerToken != successor || sd.GatewayID != "gw-successor" || sd.ServerID != "" || sd.JoinTokenJTI != "" {
				t.Fatalf("successor was clobbered: %+v, %v", sd, err)
			}
			if operation != "cleanup" {
				assertQueuedDuplicateKick(t, cc)
				if got := testutil.ToFloat64(m.DuplicateLoginKicksTotal.WithLabelValues("cuvara", metrics.DuplicateKickOwnershipCheck)); got != 1 {
					t.Fatalf("ownership kicks = %v", got)
				}
			}
		})
	}
}

func TestSameInstanceKickKeepsSuccessor(t *testing.T) {
	gw, m := newOwnershipGateway(t, storage.NewMemorySessionStore())
	old := newOwnershipConn(t)
	oldToken := claimOwnershipConn(t, gw, old)
	newConn := newOwnershipConn(t)
	authOwnershipConn(t, gw, newConn)
	assertQueuedDuplicateKick(t, old)
	gw.cleanupSession(old)
	sd, err := gw.sessions.GetGameSession(context.Background(), "cuvara", "user")
	if err != nil || sd.OwnerToken == oldToken || sd.OwnerToken != newConn.SessionToken() {
		t.Fatalf("successor = %+v, %v", sd, err)
	}
	if got := testutil.ToFloat64(m.DuplicateLoginKicksTotal.WithLabelValues("cuvara", metrics.DuplicateKickLocal)); got != 1 {
		t.Fatalf("local kicks = %v", got)
	}
}

func TestGatewayAndGameServerKickPublishesAreIndependent(t *testing.T) {
	for _, failure := range []string{constants.KickEventStream, constants.GatewayKickStream, "unconfigured"} {
		t.Run(failure, func(t *testing.T) {
			stream := &ownershipKickStream{fail: failure}
			var selected storage.EventStream = stream
			if failure == "unconfigured" {
				selected = nil
			}
			gw, m := newOwnershipGateway(t, storage.NewMemorySessionStore(), WithKickStream(selected))
			gw.publishSupersede("cuvara", "user", session.SessionData{GatewayID: "gw-remote", OwnerToken: "old", ServerID: "srv", JoinTokenJTI: "jti"})
			if failure != "unconfigured" && (len(stream.events) != 2 || stream.names[0] != constants.GatewayKickStream || stream.names[1] != constants.KickEventStream) {
				t.Fatalf("published streams = %v", stream.names)
			}
			label := "ok"
			if failure != constants.KickEventStream {
				label = "error"
			}
			if got := testutil.ToFloat64(m.GatewayKickPublishTotal.WithLabelValues(label)); got != 1 {
				t.Fatalf("gateway publish %s = %v", label, got)
			}
		})
	}
}
