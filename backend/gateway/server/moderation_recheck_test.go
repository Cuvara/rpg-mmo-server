package server

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/metrics"
	"github.com/duycuong/rpg-mmo/gateway/registry"
	"github.com/duycuong/rpg-mmo/gateway/session"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/logger"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/prometheus/client_golang/prometheus"
)

// errNakamaDown is how an unreachable Nakama looks to the gateway.
var errNakamaDown = errors.New("nakama unreachable")

// setErr scripts the checker's error for every later call.
func (f *fakeModerationChecker) setErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// recover makes Nakama answer again, reporting (game, userID) as banned or not.
// Both change under one lock, so no call sees "answering" with the old status.
func (f *fakeModerationChecker) recover(game, userID string, banned bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.banned == nil {
		f.banned = map[string]bool{}
	}
	f.banned[game+"/"+userID] = banned
	f.err = nil
}

func (f *fakeModerationChecker) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// fastRecheck makes the fail-open recheck retry in milliseconds.
func fastRecheck() Option {
	return withModerationRecheckBackoff(10*time.Millisecond, 40*time.Millisecond)
}

// waitRechecksDone fails the test unless every running moderation recheck
// goroutine exits within the timeout. No goroutine-leak detector: the
// gateway's own WaitGroup is the done signal.
func waitRechecksDone(t *testing.T, gw *Gateway, timeout time.Duration) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		gw.moderationRechecks.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		t.Fatal("moderation recheck goroutine still running")
	}
}

// waitFor polls cond until it holds or the deadline passes.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// failOpenLogin logs u1 in while Nakama is down, so the MsgAuth check fails
// open, and returns the client socket and the gateway's connection for it.
func failOpenLogin(t *testing.T, r *kickTestRig, checker *fakeModerationChecker, enterWorld bool) (net.Conn, *ClientConn) {
	t.Helper()
	checker.setErr(errNakamaDown)
	conn := r.login(t, "u1", enterWorld)
	cc := r.gw.findUserConn(constants.DefaultGameID, "u1")
	if cc == nil {
		t.Fatal("fail-open login not tracked")
	}
	if !cc.ModerationUnchecked() {
		t.Fatal("fail-open login not marked unchecked")
	}
	return conn, cc
}

func TestModerationRecheck_FailOpenLoginBannedAfterRecovery(t *testing.T) {
	checker := &fakeModerationChecker{}
	r, m := startModerationKickRig(t,
		WithModeration(checker, ModerationPolicy{Timeout: 50 * time.Millisecond}), fastRecheck())
	conn, _ := failOpenLogin(t, r, checker, true)
	sd, err := r.sessions.GetGameSession(context.Background(), constants.DefaultGameID, "u1")
	if err != nil || sd.ServerID == "" || sd.JoinTokenJTI == "" {
		t.Fatalf("session after enter world = %+v, err %v", sd, err)
	}
	// Let a few retries fail, so the eviction comes from a later try.
	waitFor(t, "recheck retries", func() bool { return checker.callCount() >= 3 })

	checker.recover(constants.DefaultGameID, "u1", true)

	expectModerationKick(t, conn, KickReasonAccountBanned)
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
	waitRechecksDone(t, r.gw, 2*time.Second)
	for _, path := range []string{metrics.ModerationPathLocal, metrics.ModerationPathGameServer} {
		if got := moderationEvictionCount(m, ModerationKindBan, path); got != 1 {
			t.Errorf("ban evictions{path=%s} = %v, want 1", path, got)
		}
	}
	// Retries do not inflate the per-login counter.
	if got := moderationCheckCount(m, metrics.ModerationCheckErrorOpen); got != 1 {
		t.Errorf("checks{result=error_open} = %v, want 1 (the login only)", got)
	}
}

func TestModerationRecheck_FailOpenLoginNotBannedStays(t *testing.T) {
	checker := &fakeModerationChecker{}
	r, m := startModerationKickRig(t,
		WithModeration(checker, ModerationPolicy{Timeout: 50 * time.Millisecond}), fastRecheck())
	conn, cc := failOpenLogin(t, r, checker, true)
	waitFor(t, "recheck retries", func() bool { return checker.callCount() >= 2 })

	checker.recover(constants.DefaultGameID, "u1", false)

	waitFor(t, "unchecked mark cleared", func() bool { return !cc.ModerationUnchecked() })
	waitRechecksDone(t, r.gw, 2*time.Second)
	calls := checker.callCount()
	expectNoFrame(t, conn)
	r.expectNoEvent(t)
	if got := checker.callCount(); got != calls {
		t.Errorf("checker called %d more times after the recheck passed", got-calls)
	}
	if r.gw.findUserConn(constants.DefaultGameID, "u1") != cc {
		t.Error("connection untracked after a passing recheck")
	}
	if _, err := r.sessions.GetGameSession(context.Background(), constants.DefaultGameID, "u1"); err != nil {
		t.Errorf("session removed: %v", err)
	}
	if got := moderationEvictionCount(m, ModerationKindBan, metrics.ModerationPathLocal); got != 0 {
		t.Errorf("local evictions = %v, want 0", got)
	}
}

func TestModerationRecheck_ExitsWhenConnectionCloses(t *testing.T) {
	checker := &fakeModerationChecker{}
	r, _ := startModerationKickRig(t,
		WithModeration(checker, ModerationPolicy{Timeout: 50 * time.Millisecond}), fastRecheck())
	conn, _ := failOpenLogin(t, r, checker, false)
	waitFor(t, "recheck retries", func() bool { return checker.callCount() >= 2 })

	_ = conn.Close() // the player leaves while Nakama is still down

	waitRechecksDone(t, r.gw, 2*time.Second)
	calls := checker.callCount()
	time.Sleep(100 * time.Millisecond) // several retry intervals
	if got := checker.callCount(); got != calls {
		t.Errorf("checker called %d times after the connection closed", got-calls)
	}
}

func TestModerationRecheck_ExitsOnReauth(t *testing.T) {
	checker := &fakeModerationChecker{}
	// A first try only after a second, so the re-auth below always wins.
	r, _ := startModerationKickRig(t,
		WithModeration(checker, ModerationPolicy{Timeout: 50 * time.Millisecond}),
		withModerationRecheckBackoff(time.Second, time.Second))
	conn, cc := failOpenLogin(t, r, checker, false)

	// Nakama answers again and reports u1 banned, but the socket re-authenticates
	// as u2 first: the recheck of the u1 login must stop without acting on the
	// new identity.
	checker.recover(constants.DefaultGameID, "u1", true)
	if auth := authenticate(t, conn, "u2"); !auth.OK {
		t.Fatalf("re-auth refused: %q", auth.Error)
	}
	waitRechecksDone(t, r.gw, 500*time.Millisecond)
	if cc.ModerationUnchecked() {
		t.Error("re-authenticated connection still marked unchecked")
	}
	if got := checker.callList(); len(got) != 2 || got[1] != constants.DefaultGameID+"/u2" {
		t.Errorf("checker calls = %v, want the two logins only", got)
	}
	expectNoFrame(t, conn)
	if r.gw.findUserConn(constants.DefaultGameID, "u2") != cc {
		t.Error("re-authenticated connection not tracked as u2")
	}
}

func TestModerationRecheck_ExitsOnShutdown(t *testing.T) {
	checker := &fakeModerationChecker{err: errNakamaDown}
	sessions := session.NewSessionManager(storage.NewMemorySessionStore(), "gw-test")
	gw := New(sessions, registry.NewRegistryService(storage.NewMemoryServerRegistry()), testSecret,
		logger.New("error"), WithMetrics(metrics.New(prometheus.NewRegistry())),
		WithModeration(checker, ModerationPolicy{Timeout: 50 * time.Millisecond}), fastRecheck())
	go func() { _ = gw.Run("127.0.0.1:0") }()
	var shutdown sync.Once
	t.Cleanup(func() { shutdown.Do(gw.Shutdown) })
	waitFor(t, "gateway listening", func() bool { return gw.Addr() != "" })

	conn := dialGateway(t, gw)
	defer conn.Close()
	if auth := authenticate(t, conn, "u1"); !auth.OK {
		t.Fatalf("auth refused: %q", auth.Error)
	}
	waitFor(t, "recheck retries", func() bool { return checker.callCount() >= 2 })

	returned := make(chan struct{})
	go func() {
		shutdown.Do(gw.Shutdown)
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("Shutdown blocked on a moderation recheck")
	}
	waitRechecksDone(t, gw, time.Second)
}

func TestModerationRecheck_NotStartedWhenCheckAnswered(t *testing.T) {
	checker := &fakeModerationChecker{}
	r, _ := startModerationKickRig(t,
		WithModeration(checker, ModerationPolicy{Timeout: 50 * time.Millisecond}), fastRecheck())
	r.login(t, "u1", false)
	cc := r.gw.findUserConn(constants.DefaultGameID, "u1")
	if cc == nil || cc.ModerationUnchecked() {
		t.Fatal("answered login marked unchecked")
	}
	time.Sleep(60 * time.Millisecond) // several retry intervals
	if got := checker.callCount(); got != 1 {
		t.Errorf("checker calls = %d, want 1 (the login only)", got)
	}
}

// TestEvictModerated_GraceRuleOnBanRechecks covers a login made after
// at+ModerationKickGrace, which only a fail-open MsgAuth check can admit for a
// banned user. A ban spares it only when Nakama says the ban is lifted.
func TestEvictModerated_GraceRuleOnBanRechecks(t *testing.T) {
	tests := []struct {
		name      string
		kind      string
		banned    bool  // status Nakama reports at eviction time
		err       error // Nakama error at eviction time
		wantEvict bool
		wantCalls int // checker calls by EvictModerated
	}{
		{name: "ban still banned evicts", kind: ModerationKindBan, banned: true, wantEvict: true, wantCalls: 1},
		{name: "ban lifted spares", kind: ModerationKindBan, banned: false, wantEvict: false, wantCalls: 1},
		{name: "ban recheck error evicts", kind: ModerationKindBan, err: errNakamaDown, wantEvict: true, wantCalls: 1},
		{name: "kick spares without recheck", kind: ModerationKindKick, banned: true, wantEvict: false, wantCalls: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checker := &fakeModerationChecker{}
			r, m := startModerationKickRig(t,
				WithModeration(checker, ModerationPolicy{Timeout: 50 * time.Millisecond}), fastRecheck())
			ctx := context.Background()
			conn := r.login(t, "u1", true) // the MsgAuth check answered: not banned
			sd, err := r.sessions.GetGameSession(ctx, constants.DefaultGameID, "u1")
			if err != nil || sd.ServerID == "" {
				t.Fatalf("session after enter world = %+v, err %v", sd, err)
			}
			checker.setBanned(constants.DefaultGameID, "u1", tt.banned)
			checker.setErr(tt.err)
			loginCalls := checker.callCount()

			at := time.Now().Add(-ModerationKickGrace - 3*time.Second)
			r.gw.EvictModerated(ctx, constants.DefaultGameID, "u1", tt.kind, at)

			if got := checker.callCount() - loginCalls; got != tt.wantCalls {
				t.Errorf("checker calls by EvictModerated = %d, want %d", got, tt.wantCalls)
			}
			if !tt.wantEvict {
				expectNoFrame(t, conn)
				r.expectNoEvent(t)
				if _, err := r.sessions.GetGameSession(ctx, constants.DefaultGameID, "u1"); err != nil {
					t.Errorf("session removed: %v", err)
				}
				return
			}
			expectModerationKick(t, conn, moderationKickReason(tt.kind))
			if ev := r.expectEvent(t); ev.JTI != sd.JoinTokenJTI || ev.ServerID != sd.ServerID {
				t.Errorf("events:kick payload = %+v, want jti %q server %q", ev, sd.JoinTokenJTI, sd.ServerID)
			}
			r.expectNoEvent(t)
			for _, path := range []string{metrics.ModerationPathLocal, metrics.ModerationPathGameServer} {
				if got := moderationEvictionCount(m, tt.kind, path); got != 1 {
					t.Errorf("evictions{path=%s} = %v, want 1", path, got)
				}
			}
		})
	}
}

// TestEvictModerated_BanBeforeLoginSkipsRecheck: a login before the action is
// evicted by the plain rule, with no extra call to Nakama.
func TestEvictModerated_BanBeforeLoginSkipsRecheck(t *testing.T) {
	checker := &fakeModerationChecker{}
	r, _ := startModerationKickRig(t, WithModeration(checker, ModerationPolicy{}))
	conn := r.login(t, "u1", false)
	loginCalls := checker.callCount()

	r.gw.EvictModerated(context.Background(), constants.DefaultGameID, "u1", ModerationKindBan, time.Now())

	expectModerationKick(t, conn, KickReasonAccountBanned)
	if got := checker.callCount() - loginCalls; got != 0 {
		t.Errorf("checker calls by EvictModerated = %d, want 0", got)
	}
}
