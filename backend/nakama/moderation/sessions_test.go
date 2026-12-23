package moderation

import (
	"errors"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
)

const (
	banAccountPayload = `{"game_id":"gamea","user_id":"u1","actor":"op","reason":"fraud","permanent":true,"scope":"account"}`
	banGamePayload    = `{"game_id":"gamea","user_id":"u1","actor":"op","reason":"abuse","permanent":true}`
	kickAccount       = `{"game_id":"gamea","user_id":"u1","actor":"op","reason":"afk","scope":"account"}`
	kickGame          = `{"game_id":"gamea","user_id":"u1","actor":"op","reason":"afk"}`
)

func disconnected(f *fakeStore) string { return strings.Join(f.disconnectedSessions(), ",") }

func TestAccountScopeEndsNakamaSessions(t *testing.T) {
	for _, tc := range []struct{ name, rpc, payload string }{
		{"account ban", RPCBan, banAccountPayload},
		{"account kick", RPCKick, kickAccount},
	} {
		t.Run(tc.name, func(t *testing.T) {
			coreClock(t)
			f := newFakeStore()
			f.seedSessions("u1", "s1", "s2", "s2", "s3")
			f.seedSessions("other", "o1")
			mustCall(t, tc.rpc, f, tc.payload)
			if got := disconnected(f); got != "s1,s2,s3" {
				t.Fatalf("disconnected = %q, want s1,s2,s3 once each", got)
			}
			// Notification stream of the user, hidden and visible presences.
			if want := []string{"0|u1|||true|true"}; strings.Join(f.listArgs, ";") != strings.Join(want, ";") {
				t.Fatalf("stream list = %v, want %v", f.listArgs, want)
			}
			if len(f.Objects(AccountEventCollection)) != 1 {
				t.Fatal("action did not write its event")
			}
		})
	}
}

func TestGameScopeEndsNoNakamaSession(t *testing.T) {
	for _, tc := range []struct{ name, rpc, payload string }{
		{"game ban", RPCBan, banGamePayload},
		{"game kick", RPCKick, kickGame},
		{"game mute", RPCMute, `{"game_id":"gamea","user_id":"u1","actor":"op","reason":"r","permanent":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			coreClock(t)
			f := newFakeStore()
			f.seedSessions("u1", "s1")
			mustCall(t, tc.rpc, f, tc.payload)
			if f.Calls(methodStreamUserList) != 0 || len(f.disconnectedSessions()) != 0 {
				t.Fatalf("game scope touched sessions: lists %d, disconnected %q", f.Calls(methodStreamUserList), disconnected(f))
			}
		})
	}
}

func TestAccountLiftEndsNoNakamaSession(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()
	mustCall(t, RPCBan, f, `{"user_id":"u1","actor":"op","reason":"fraud","duration_seconds":60,"scope":"account"}`)
	f.seedSessions("u1", "s1")
	mustCall(t, RPCLift, f, `{"user_id":"u1","actor":"op","reason":"appeal","scope":"account","what":"ban"}`)
	seedAccount(t, f, "u2", AccountRecord{BanUntil: at.Unix() - 10, NativeBan: true})
	f.seedSessions("u2", "s2")
	mustCall(t, RPCLiftExpired, f, `{}`)
	if got := disconnected(f); got != "" {
		t.Fatalf("lift disconnected %q", got)
	}
}

func TestSessionFailuresDoNotFailTheAction(t *testing.T) {
	cases := []struct {
		name string
		arm  func(f *fakeStore)
		want string
	}{
		{"list error", func(f *fakeStore) { f.FailOn(methodStreamUserList, errors.New("stream down"), -1) }, ""},
		{"first disconnect fails", func(f *fakeStore) { f.FailOn(methodSessionDisc, errors.New("socket gone"), 1) }, "s2"},
	}
	for _, rpc := range []struct{ id, payload string }{{RPCBan, banAccountPayload}, {RPCKick, kickAccount}} {
		for _, tc := range cases {
			t.Run(rpc.id+"/"+tc.name, func(t *testing.T) {
				coreClock(t)
				f := newFakeStore()
				f.seedSessions("u1", "s1", "s2")
				tc.arm(f)
				logger := newTestLogger()
				if _, err := serverHandlers()[rpc.id](WithLogger(serverCtx(), logger), logger, f, rpc.payload); err != nil {
					t.Fatalf("RPC failed after the record was written: %v", err)
				}
				if got := disconnected(f); got != tc.want {
					t.Fatalf("disconnected = %q, want %q", got, tc.want)
				}
				if len(*logger.errors) == 0 {
					t.Fatal("failure was not logged")
				}
				if len(f.Objects(AccountEventCollection)) != 1 {
					t.Fatal("event missing: the record write must stand")
				}
			})
		}
	}
}

func TestNoSessionEndedWhenCommitFails(t *testing.T) {
	coreClock(t)
	f := newFakeStore()
	f.seedSessions("u1", "s1")
	f.FailOn(nkfake.MethodMultiUpdate, errors.New("db down"), -1)
	if _, err := call(t, serverHandlers()[RPCKick], serverCtx(), f, kickAccount); err == nil {
		t.Fatal("kick succeeded without a commit")
	}
	if f.Calls(methodStreamUserList) != 0 || len(f.disconnectedSessions()) != 0 {
		t.Fatal("sessions touched although the commit failed")
	}
}

func TestRefusedCallerEndsNoSession(t *testing.T) {
	coreClock(t)
	f := newFakeStore()
	f.seedSessions("u1", "s1")
	for _, payload := range []struct{ id, body string }{{RPCBan, banAccountPayload}, {RPCKick, kickAccount}} {
		if _, err := call(t, serverHandlers()[payload.id], clientCtx("player-1", "gamea"), f, payload.body); codeOf(err) != 7 {
			t.Fatalf("%s as client: error %v, want code 7", payload.id, err)
		}
	}
	if f.Calls(methodStreamUserList) != 0 || len(f.disconnectedSessions()) != 0 || f.isNativeBanned("u1") {
		t.Fatal("refused caller had an effect")
	}
}
