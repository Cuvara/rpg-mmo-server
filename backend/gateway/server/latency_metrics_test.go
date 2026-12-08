package server

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/metrics"
	"github.com/duycuong/rpg-mmo/gateway/session"
	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/logger"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/ratelimit"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

type latencyFailSetStore struct{ storage.SessionStore }

func (latencyFailSetStore) Set(context.Context, string, []byte, time.Duration) error {
	return errors.New("session store unavailable")
}

// Direct handler calls keep assertions synchronous with response enqueue and
// the deferred observation. The existing harness supplies the real collaborators.
func latencyClient(t *testing.T) *ClientConn {
	t.Helper()
	server, peer := net.Pipe()
	cc := NewClientConn(server, logger.New("error"), ratelimit.Bucket{})
	t.Cleanup(func() { cc.Close(); peer.Close() })
	return cc
}

func latencyEnvelope(t *testing.T, kind messages.MsgType, payload any) messages.Envelope {
	t.Helper()
	env, err := messages.NewEnvelope(kind, payload)
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func latencyReply(t *testing.T, cc *ClientConn) messages.Envelope {
	t.Helper()
	if len(cc.sendCh) != 1 {
		t.Fatalf("queued replies = %d, want 1", len(cc.sendCh))
	}
	return <-cc.sendCh
}

// Assert both the selected result and the total, so duplicate observations or
// observations under another result cannot accidentally satisfy the test.
func assertLatencyCount(t *testing.T, vec *prometheus.HistogramVec, result string, want uint64) {
	t.Helper()
	ch := make(chan prometheus.Metric, 16)
	vec.Collect(ch)
	close(ch)
	var total, selected uint64
	for metric := range ch {
		var sample dto.Metric
		if err := metric.Write(&sample); err != nil {
			t.Fatal(err)
		}
		count := sample.GetHistogram().GetSampleCount()
		total += count
		for _, label := range sample.Label {
			if label.GetName() == "result" && label.GetValue() == result {
				selected = count
			}
		}
	}
	if selected != want || total != want {
		t.Fatalf("latency result=%q count=%d, total=%d; want both %d", result, selected, total, want)
	}
}

func TestGatewayLatency_AuthResults(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		result                         string
		game                           string
		version                        uint32
		malformed, badToken, failStore bool
	}{
		{name: "success", result: metrics.LatencyOK},
		{name: "malformed", result: metrics.LatencyMalformedRequest, malformed: true},
		{name: "protocol", result: metrics.LatencyProtocolVersionMismatch, version: messages.WireProtocolVersion + 1},
		{name: "invalid token", result: metrics.LatencyInvalidToken, badToken: true},
		{name: "unconfigured game", result: metrics.LatencyGameNotConfigured, game: "unconfigured"},
		{name: "session store", result: metrics.LatencySessionStore, failStore: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gw, m := startInstrumentedGateway(t)
			defer gw.Shutdown()
			if tc.failStore {
				gw.sessions = session.NewSessionManager(latencyFailSetStore{storage.NewMemorySessionStore()})
			}
			cc := latencyClient(t)
			token, err := jwt.SignWithGame("latency-user", "", "", tc.game, testSecret, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			if tc.badToken {
				token = "bad-token"
			}
			env := latencyEnvelope(t, messages.MsgAuth, messages.AuthRequest{Token: token, ProtocolVersion: tc.version})
			if tc.malformed {
				env.Payload = []byte("{")
			}
			gw.handleAuth(cc, env)
			if len(cc.sendCh) != 1 {
				t.Fatalf("auth responses = %d, want 1", len(cc.sendCh))
			}
			resp := latencyReply(t, cc)
			var auth messages.AuthResponse
			if err := resp.UnmarshalPayload(&auth); err != nil {
				t.Fatal(err)
			}
			if resp.Type != messages.MsgAuthResp || auth.OK != (tc.result == metrics.LatencyOK) {
				t.Fatalf("unexpected auth response: type=%v payload=%+v", resp.Type, auth)
			}
			assertLatencyCount(t, m.AuthDurationSeconds, tc.result, 1)
			assertLatencyCount(t, m.SessionSetupDurationSeconds, metrics.LatencyOK, 0)
		})
	}
}

func TestGatewayLatency_FirstEnterWorldReply(t *testing.T) {
	for _, tc := range []struct {
		name, result      string
		request           messages.EnterWorldRequest
		malformed, expire bool
	}{
		{name: "success", result: metrics.LatencyOK, request: messages.EnterWorldRequest{MapID: "map_forest"}},
		{name: "malformed", result: metrics.LatencyMalformedRequest, malformed: true},
		{name: "invalid map", result: metrics.LatencyInvalidMapID, request: messages.EnterWorldRequest{MapID: "../map"}},
		{name: "character mismatch", result: metrics.LatencyCharacterMismatch, request: messages.EnterWorldRequest{MapID: "map_forest", CharacterID: "wrong-character"}},
		{name: "expired session", result: metrics.LatencyNotAuthenticated, expire: true, request: messages.EnterWorldRequest{MapID: "map_forest"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gw, m := startInstrumentedGateway(t)
			defer gw.Shutdown()
			cc := latencyClient(t)
			token, err := jwt.Sign("latency-user", testSecret, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			gw.handleAuth(cc, latencyEnvelope(t, messages.MsgAuth, messages.AuthRequest{Token: token}))
			latencyReply(t, cc)
			if tc.expire {
				if err := gw.sessions.DestroySession(context.Background(), session.GameSessionKey(cc.Game(), cc.UserID())); err != nil {
					t.Fatal(err)
				}
			}
			env := latencyEnvelope(t, messages.MsgEnterWorld, tc.request)
			if tc.malformed {
				env.Payload = []byte("{")
			}
			// Include checkSession so expiry before dispatch is measured too.
			gw.handleMessage(cc, env)
			if len(cc.sendCh) != 1 {
				t.Fatalf("enter-world replies = %d, want 1", len(cc.sendCh))
			}
			resp := latencyReply(t, cc)
			var enter messages.EnterWorldResponse
			if err := resp.UnmarshalPayload(&enter); err != nil {
				t.Fatal(err)
			}
			if resp.Type != messages.MsgEnterWorldResp || (enter.Error == "") != (tc.result == metrics.LatencyOK) {
				t.Fatalf("unexpected enter-world response: type=%v payload=%+v", resp.Type, enter)
			}
			assertLatencyCount(t, m.SessionSetupDurationSeconds, tc.result, 1)
			// The same request (including an assignment retry) cannot observe twice.
			gw.handleMessage(cc, env)
			latencyReply(t, cc)
			assertLatencyCount(t, m.SessionSetupDurationSeconds, tc.result, 1)
			// A new successful auth on the same connection arms a new sample.
			gw.handleAuth(cc, latencyEnvelope(t, messages.MsgAuth, messages.AuthRequest{Token: token}))
			latencyReply(t, cc)
			gw.handleMessage(cc, latencyEnvelope(t, messages.MsgEnterWorld, messages.EnterWorldRequest{MapID: "map_forest"}))
			latencyReply(t, cc)
			var sample dto.Metric
			if err := m.SessionSetupDurationSeconds.WithLabelValues(metrics.LatencyOK).(prometheus.Metric).Write(&sample); err != nil {
				t.Fatal(err)
			}
			want := uint64(1)
			if tc.result == metrics.LatencyOK {
				want = 2
			}
			if got := sample.GetHistogram().GetSampleCount(); got != want {
				t.Errorf("reauth ok samples = %d, want %d", got, want)
			}
		})
	}
}

func TestGatewayLatency_EnterWorldWithoutAuth(t *testing.T) {
	gw, m := startInstrumentedGateway(t)
	defer gw.Shutdown()
	cc := latencyClient(t)
	gw.handleMessage(cc, latencyEnvelope(t, messages.MsgEnterWorld, messages.EnterWorldRequest{MapID: "map_forest"}))
	if len(cc.sendCh) != 1 {
		t.Fatalf("replies = %d, want 1", len(cc.sendCh))
	}
	assertLatencyCount(t, m.SessionSetupDurationSeconds, metrics.LatencyNotAuthenticated, 0)
}
