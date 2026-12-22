package server

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/metrics"
	"github.com/duycuong/rpg-mmo/gateway/session"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

// fakeModerationChecker is a scripted ModerationChecker. block makes Banned
// wait for its context, which is how a Nakama timeout looks to the gateway.
type fakeModerationChecker struct {
	mu          sync.Mutex
	banned      map[string]bool // "game/user" -> banned
	err         error
	block       bool
	calls       []string
	hadDeadline bool
}

func (f *fakeModerationChecker) Banned(ctx context.Context, game, userID string) (bool, error) {
	f.mu.Lock()
	f.calls = append(f.calls, game+"/"+userID)
	_, f.hadDeadline = ctx.Deadline()
	banned, err, block := f.banned[game+"/"+userID], f.err, f.block
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		return false, ctx.Err()
	}
	return banned, err
}

func (f *fakeModerationChecker) setBanned(game, userID string, banned bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.banned == nil {
		f.banned = map[string]bool{}
	}
	f.banned[game+"/"+userID] = banned
}

func (f *fakeModerationChecker) callList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// expectConnClosed asserts the gateway closed conn (EOF or reset, not a timeout).
func expectConnClosed(t *testing.T, conn net.Conn) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	env, err := messages.Decode(conn)
	if err == nil {
		t.Fatalf("connection still open: read frame type %v", env.Type)
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		t.Fatal("connection still open: read timed out instead of seeing a close")
	}
}

// expectNoFrame asserts the gateway sent nothing on conn for a short window.
func expectNoFrame(t *testing.T, conn net.Conn) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	env, err := messages.Decode(conn)
	if err == nil {
		t.Fatalf("unexpected frame type %v", env.Type)
	}
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("connection closed unexpectedly: %v", err)
	}
}

// expectModerationKick reads MsgKick then MsgDisconnect with reason, then the close.
func expectModerationKick(t *testing.T, conn net.Conn, reason string) {
	t.Helper()
	kick := readEnvelope(t, conn)
	if kick.Type != messages.MsgKick {
		t.Fatalf("first frame type = %v, want MsgKick", kick.Type)
	}
	var km messages.KickMessage
	if err := kick.UnmarshalPayload(&km); err != nil {
		t.Fatal(err)
	}
	if km.Reason != reason {
		t.Errorf("MsgKick reason = %q, want %q", km.Reason, reason)
	}
	disc := readEnvelope(t, conn)
	if disc.Type != messages.MsgDisconnect {
		t.Fatalf("second frame type = %v, want MsgDisconnect", disc.Type)
	}
	var dm messages.DisconnectMessage
	if err := disc.UnmarshalPayload(&dm); err != nil {
		t.Fatal(err)
	}
	if dm.Reason != reason {
		t.Errorf("MsgDisconnect reason = %q, want %q", dm.Reason, reason)
	}
	expectConnClosed(t, conn)
}

func moderationCheckCount(m *metrics.Metrics, result string) float64 {
	return testutil.ToFloat64(m.ModerationChecksTotal.WithLabelValues(result))
}

func moderationEvictionCount(m *metrics.Metrics, kind, path string) float64 {
	return testutil.ToFloat64(m.ModerationEvictionsTotal.WithLabelValues(kind, path))
}

func TestModeration_AuthCheck(t *testing.T) {
	const game, user = "foo", "u1"
	tests := []struct {
		name        string
		checker     *fakeModerationChecker
		policy      ModerationPolicy
		wantError   string // "" = admitted
		wantResult  string
		wantLatency string
	}{
		{
			name:        "banned user refused",
			checker:     &fakeModerationChecker{banned: map[string]bool{game + "/" + user: true}},
			wantError:   AuthErrorBanned,
			wantResult:  metrics.ModerationCheckBanned,
			wantLatency: metrics.LatencyBanned,
		},
		{
			name:        "not banned admitted",
			checker:     &fakeModerationChecker{},
			wantResult:  metrics.ModerationCheckOK,
			wantLatency: metrics.LatencyOK,
		},
		{
			name:        "timeout fail open admits",
			checker:     &fakeModerationChecker{block: true},
			policy:      ModerationPolicy{Timeout: 50 * time.Millisecond},
			wantResult:  metrics.ModerationCheckErrorOpen,
			wantLatency: metrics.LatencyOK,
		},
		{
			name:        "timeout fail closed refuses",
			checker:     &fakeModerationChecker{block: true},
			policy:      ModerationPolicy{FailClosed: true, Timeout: 50 * time.Millisecond},
			wantError:   AuthErrorModerationUnavailable,
			wantResult:  metrics.ModerationCheckErrorClosed,
			wantLatency: metrics.LatencyModerationUnavailable,
		},
		{
			name:        "nakama error fail open admits",
			checker:     &fakeModerationChecker{err: errors.New("nakama answered 500")},
			wantResult:  metrics.ModerationCheckErrorOpen,
			wantLatency: metrics.LatencyOK,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gw, m := startGatewayWithOptions(t,
				WithGames(configuredTestGames(t, "cuvara,"+game)),
				WithModeration(tt.checker, tt.policy))
			conn := dialGateway(t, gw)
			defer conn.Close()

			start := time.Now()
			auth := authenticateGame(t, conn, game, user)
			if elapsed := time.Since(start); elapsed > 900*time.Millisecond {
				t.Errorf("auth took %v: the policy timeout was not applied", elapsed)
			}

			if got := tt.checker.callList(); len(got) != 1 || got[0] != game+"/"+user {
				t.Errorf("checker calls = %v, want exactly [%s/%s]", got, game, user)
			}
			if !tt.checker.hadDeadline {
				t.Error("checker context had no deadline")
			}
			if got := moderationCheckCount(m, tt.wantResult); got != 1 {
				t.Errorf("moderation checks{result=%q} = %v, want 1", tt.wantResult, got)
			}
			if got := testutil.CollectAndCount(m.ModerationCheckDurationSeconds); got != 1 {
				t.Errorf("check duration series = %d, want 1", got)
			}
			assertLatencyCount(t, m.AuthDurationSeconds, tt.wantLatency, 1)

			_, sessErr := gw.sessions.GetGameSession(context.Background(), game, user)
			if tt.wantError != "" {
				if auth.OK || auth.Error != tt.wantError {
					t.Fatalf("auth = %+v, want refusal %q", auth, tt.wantError)
				}
				expectConnClosed(t, conn)
				if !errors.Is(sessErr, storage.ErrNotFound) {
					t.Errorf("refused login claimed a session: err = %v", sessErr)
				}
				if got := testutil.ToFloat64(m.AuthTotal.WithLabelValues(m.GameLabel(game), metrics.ResultFail)); got != 1 {
					t.Errorf("auth fail = %v, want 1", got)
				}
				return
			}
			if !auth.OK {
				t.Fatalf("auth refused: %q", auth.Error)
			}
			if sessErr != nil {
				t.Errorf("admitted login has no session: %v", sessErr)
			}
		})
	}
}

func TestModeration_NilCheckerSkipsCheck(t *testing.T) {
	// FailClosed would refuse every login if a nil checker were treated as an
	// unanswered check; it must be no check at all.
	gw, m := startGatewayWithOptions(t, WithModeration(nil, ModerationPolicy{FailClosed: true}))
	if gw.ModerationConfigured() {
		t.Fatal("ModerationConfigured() = true for a nil checker")
	}
	conn := dialGateway(t, gw)
	defer conn.Close()
	if auth := authenticate(t, conn, "u1"); !auth.OK {
		t.Fatalf("auth refused: %q", auth.Error)
	}
	for _, result := range []string{metrics.ModerationCheckOK, metrics.ModerationCheckBanned,
		metrics.ModerationCheckErrorOpen, metrics.ModerationCheckErrorClosed} {
		if got := moderationCheckCount(m, result); got != 0 {
			t.Errorf("moderation checks{result=%q} = %v, want 0", result, got)
		}
	}
}

func TestModeration_BannedLoginDoesNotEvictLiveSession(t *testing.T) {
	checker := &fakeModerationChecker{}
	gw, _ := startGatewayWithOptions(t, WithModeration(checker, ModerationPolicy{}))
	first := dialGateway(t, gw)
	defer first.Close()
	if auth := authenticate(t, first, "u1"); !auth.OK {
		t.Fatalf("first auth refused: %q", auth.Error)
	}
	before, err := gw.sessions.GetGameSession(context.Background(), constants.DefaultGameID, "u1")
	if err != nil {
		t.Fatal(err)
	}

	checker.setBanned(constants.DefaultGameID, "u1", true)
	second := dialGateway(t, gw)
	defer second.Close()
	if auth := authenticate(t, second, "u1"); auth.OK || auth.Error != AuthErrorBanned {
		t.Fatalf("second auth = %+v, want refusal %q", auth, AuthErrorBanned)
	}
	// The refusal happens before ClaimGameSession: no duplicate-login kick.
	expectNoFrame(t, first)
	after, err := gw.sessions.GetGameSession(context.Background(), constants.DefaultGameID, "u1")
	if err != nil || after.OwnerToken != before.OwnerToken {
		t.Fatalf("session changed by a refused login: err=%v owner %q -> %q", err, before.OwnerToken, after.OwnerToken)
	}
}

func startModerationKickRig(t *testing.T, opts ...Option) (*kickTestRig, *metrics.Metrics) {
	t.Helper()
	m := metrics.New(prometheus.NewRegistry())
	return startKickTestGateway(t, append([]Option{WithMetrics(m)}, opts...)...), m
}

func TestEvictModerated_LiveSession(t *testing.T) {
	tests := []struct {
		kind, reason string
	}{
		{ModerationKindBan, KickReasonAccountBanned},
		{ModerationKindKick, KickReasonModeratorKick},
	}
	for _, tt := range tests {
		t.Run(tt.kind, func(t *testing.T) {
			r, m := startModerationKickRig(t)
			ctx := context.Background()
			conn := r.login(t, "u1", true)
			sd, err := r.sessions.GetGameSession(ctx, constants.DefaultGameID, "u1")
			if err != nil || sd.JoinTokenJTI == "" || sd.ServerID == "" {
				t.Fatalf("session after enter world = %+v, err %v", sd, err)
			}

			r.gw.EvictModerated(ctx, constants.DefaultGameID, "u1", tt.kind, time.Now())

			expectModerationKick(t, conn, tt.reason)
			ev := r.expectEvent(t)
			want := SessionSupersededEvent{
				GameID: constants.DefaultGameID, UserID: "u1", ServerID: sd.ServerID, JTI: sd.JoinTokenJTI,
				OldGateway: "gw-test", NewGateway: "gw-test",
			}
			if ev != want {
				t.Errorf("events:kick payload = %+v, want %+v", ev, want)
			}
			r.expectNoEvent(t)
			r.expectNoGatewayKickEvent(t)
			if got := moderationEvictionCount(m, tt.kind, metrics.ModerationPathLocal); got != 1 {
				t.Errorf("local evictions = %v, want 1", got)
			}
			if got := moderationEvictionCount(m, tt.kind, metrics.ModerationPathGameServer); got != 1 {
				t.Errorf("game_server evictions = %v, want 1", got)
			}
			if _, err := r.sessions.GetGameSession(ctx, constants.DefaultGameID, "u1"); !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("evicted session still stored: err = %v", err)
			}
		})
	}
}

func TestEvictModerated_RemoteSessionPublishesForTargetGame(t *testing.T) {
	r, m := startModerationKickRig(t)
	ctx := context.Background()
	// A session owned by another gateway in another game: no local socket.
	if _, err := r.sessions.CreateGameSession(ctx, "foo", "u2"); err != nil {
		t.Fatal(err)
	}
	if err := r.sessions.UpdateGameSession(ctx, "foo", "u2", func(sd *session.SessionData) {
		sd.GatewayID, sd.ServerID, sd.JoinTokenJTI = "gw-other", "srv-foo", "jti-foo"
	}); err != nil {
		t.Fatal(err)
	}

	r.gw.EvictModerated(ctx, "foo", "u2", ModerationKindBan, time.Now())

	ev := r.expectEvent(t)
	want := SessionSupersededEvent{
		GameID: "foo", UserID: "u2", ServerID: "srv-foo", JTI: "jti-foo",
		OldGateway: "gw-other", NewGateway: "gw-test",
	}
	if ev != want {
		t.Errorf("events:kick payload = %+v, want %+v", ev, want)
	}
	r.expectNoEvent(t)
	r.expectNoGatewayKickEvent(t)
	if got := moderationEvictionCount(m, ModerationKindBan, metrics.ModerationPathLocal); got != 0 {
		t.Errorf("local evictions = %v, want 0", got)
	}
}

func TestEvictModerated_TargetsOnlyItsGame(t *testing.T) {
	r, _ := startModerationKickRig(t, WithGames(configuredTestGames(t, "cuvara,foo")))
	defaultConn := r.login(t, "u1", false)
	fooConn := loginGame(t, r.gw, "foo", "u1", false)

	r.gw.EvictModerated(context.Background(), "foo", "u1", ModerationKindKick, time.Now())

	expectModerationKick(t, fooConn, KickReasonModeratorKick)
	expectNoFrame(t, defaultConn)
	if r.gw.findUserConn(constants.DefaultGameID, "u1") == nil {
		t.Error("default-game socket untracked by a foo kick")
	}
}

func TestEvictModerated_LoginAfterActionNotEvicted(t *testing.T) {
	r, m := startModerationKickRig(t)
	ctx := context.Background()
	conn := r.login(t, "u1", true)

	// The action happened well before this login, past the grace window: a
	// replayed or late event must not evict it.
	at := time.Now().Add(-ModerationKickGrace - 3*time.Second)
	r.gw.EvictModerated(ctx, constants.DefaultGameID, "u1", ModerationKindKick, at)

	expectNoFrame(t, conn)
	r.expectNoEvent(t)
	if _, err := r.sessions.GetGameSession(ctx, constants.DefaultGameID, "u1"); err != nil {
		t.Errorf("session removed: %v", err)
	}
	for _, path := range []string{metrics.ModerationPathLocal, metrics.ModerationPathGameServer} {
		if got := moderationEvictionCount(m, ModerationKindKick, path); got != 0 {
			t.Errorf("evictions{path=%s} = %v, want 0", path, got)
		}
	}
}

// TestEvictModerated_RemoteSessionAfterActionNotPublished covers a session on
// another gateway that started after at+ModerationKickGrace. A kick spares it;
// a ban spares it only when Nakama says the ban is lifted (or no checker is
// wired, the pre-check behaviour), because a fail-open login may have created it.
func TestEvictModerated_RemoteSessionAfterActionNotPublished(t *testing.T) {
	tests := []struct {
		name        string
		kind        string
		checker     *fakeModerationChecker // nil = no checker wired
		wantPublish bool
	}{
		{name: "kick", kind: ModerationKindKick, checker: &fakeModerationChecker{}},
		{name: "ban without checker", kind: ModerationKindBan},
		{name: "ban lifted", kind: ModerationKindBan, checker: &fakeModerationChecker{}},
		{name: "ban still banned", kind: ModerationKindBan, wantPublish: true,
			checker: &fakeModerationChecker{banned: map[string]bool{constants.DefaultGameID + "/u3": true}}},
		{name: "ban recheck error", kind: ModerationKindBan, wantPublish: true,
			checker: &fakeModerationChecker{err: errors.New("nakama unreachable")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var opts []Option
			if tt.checker != nil {
				opts = append(opts, WithModeration(tt.checker, ModerationPolicy{Timeout: 50 * time.Millisecond}))
			}
			r, _ := startModerationKickRig(t, opts...)
			ctx := context.Background()
			at := time.Now()
			if _, err := r.sessions.CreateGameSession(ctx, constants.DefaultGameID, "u3"); err != nil {
				t.Fatal(err)
			}
			if err := r.sessions.UpdateGameSession(ctx, constants.DefaultGameID, "u3", func(sd *session.SessionData) {
				sd.GatewayID, sd.ServerID, sd.JoinTokenJTI = "gw-other", "srv1", "jti-late"
				sd.CreatedAt = at.Add(ModerationKickGrace + 2*time.Second).Unix()
			}); err != nil {
				t.Fatal(err)
			}
			r.gw.EvictModerated(ctx, constants.DefaultGameID, "u3", tt.kind, at)
			if !tt.wantPublish {
				r.expectNoEvent(t)
				return
			}
			if ev := r.expectEvent(t); ev.JTI != "jti-late" || ev.OldGateway != "gw-other" {
				t.Errorf("events:kick payload = %+v, want jti-late from gw-other", ev)
			}
			r.expectNoEvent(t)
		})
	}
}

func TestEvictModerated_NoGameServerJoinPublishesNothing(t *testing.T) {
	r, m := startModerationKickRig(t)
	conn := r.login(t, "u1", false) // authenticated, never entered a world

	r.gw.EvictModerated(context.Background(), constants.DefaultGameID, "u1", ModerationKindBan, time.Now())

	expectModerationKick(t, conn, KickReasonAccountBanned)
	r.expectNoEvent(t)
	r.expectNoGatewayKickEvent(t)
	if got := moderationEvictionCount(m, ModerationKindBan, metrics.ModerationPathGameServer); got != 0 {
		t.Errorf("game_server evictions = %v, want 0", got)
	}
}

func TestEvictModerated_IgnoresOtherKinds(t *testing.T) {
	for _, kind := range []string{"mute", "lift", "", "unknown"} {
		t.Run("kind="+kind, func(t *testing.T) {
			r, _ := startModerationKickRig(t)
			ctx := context.Background()
			conn := r.login(t, "u1", true)

			r.gw.EvictModerated(ctx, constants.DefaultGameID, "u1", kind, time.Now())

			expectNoFrame(t, conn)
			r.expectNoEvent(t)
			if _, err := r.sessions.GetGameSession(ctx, constants.DefaultGameID, "u1"); err != nil {
				t.Errorf("session removed: %v", err)
			}
		})
	}
}

func TestEvictModerated_ConcurrentCallsEvictOnce(t *testing.T) {
	r, m := startModerationKickRig(t)
	conn := r.login(t, "u1", false)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.gw.EvictModerated(context.Background(), constants.DefaultGameID, "u1", ModerationKindBan, time.Now())
		}()
	}
	wg.Wait()

	expectModerationKick(t, conn, KickReasonAccountBanned)
	if got := moderationEvictionCount(m, ModerationKindBan, metrics.ModerationPathLocal); got != 1 {
		t.Errorf("local evictions = %v, want exactly 1", got)
	}
}
