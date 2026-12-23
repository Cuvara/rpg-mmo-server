package moderation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
	"github.com/duycuong/rpg-mmo/shared/ratelimit"
	"github.com/heroiclabs/nakama-common/runtime"
)

// testLogger records messages by level.
type testLogger struct {
	errors, warns *[]string
}

func newTestLogger() testLogger { return testLogger{new([]string), new([]string)} }

func (l testLogger) Debug(string, ...interface{}) {}
func (l testLogger) Info(string, ...interface{})  {}
func (l testLogger) Warn(format string, v ...interface{}) {
	*l.warns = append(*l.warns, fmt.Sprintf(format, v...))
}
func (l testLogger) Error(format string, v ...interface{}) {
	*l.errors = append(*l.errors, fmt.Sprintf(format, v...))
}
func (l testLogger) WithField(string, interface{}) runtime.Logger     { return l }
func (l testLogger) WithFields(map[string]interface{}) runtime.Logger { return l }
func (l testLogger) Fields() map[string]interface{}                   { return nil }

const allowedGames = "cuvara,gamea,gameb"

// serverCtx is a runtime.http_key caller: no session markers.
func serverCtx() context.Context {
	return context.WithValue(context.Background(), runtime.RUNTIME_CTX_ENV, map[string]string{"GAMES": allowedGames})
}

// clientCtx is a client session of one game.
func clientCtx(userID, game string) context.Context {
	ctx := serverCtx()
	ctx = context.WithValue(ctx, runtime.RUNTIME_CTX_USER_ID, userID)
	ctx = context.WithValue(ctx, runtime.RUNTIME_CTX_SESSION_ID, "session-"+userID)
	return context.WithValue(ctx, runtime.RUNTIME_CTX_VARS, map[string]string{"game": game})
}

func call(t *testing.T, h handler, ctx context.Context, f *fakeStore, payload string) (string, error) {
	t.Helper()
	return h(ctx, newTestLogger(), f, payload)
}

func mustCall(t *testing.T, id string, f *fakeStore, payload string) string {
	t.Helper()
	out, err := call(t, serverHandlers()[id], serverCtx(), f, payload)
	if err != nil {
		t.Fatalf("%s(%s) = %v", id, payload, err)
	}
	return out
}

func codeOf(err error) int {
	var coded *runtime.Error
	if errors.As(err, &coded) {
		return coded.Code
	}
	return -1
}

func decodeInto[T any](t *testing.T, out string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	return v
}

func js(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

func TestServerRPCSetMatchesList(t *testing.T) {
	handlers := serverHandlers()
	if len(handlers) != len(ServerRPCs) {
		t.Fatalf("handlers %d, ServerRPCs %d", len(handlers), len(ServerRPCs))
	}
	for _, id := range ServerRPCs {
		if handlers[id] == nil {
			t.Fatalf("no handler for %s", id)
		}
	}
}

func TestEveryServerRPCRefusesClientSession(t *testing.T) {
	coreClock(t)
	sessions := map[string]context.Context{
		"user id":    context.WithValue(serverCtx(), runtime.RUNTIME_CTX_USER_ID, "player-1"),
		"session id": context.WithValue(serverCtx(), runtime.RUNTIME_CTX_SESSION_ID, "sess-1"),
		"expiry":     context.WithValue(serverCtx(), runtime.RUNTIME_CTX_USER_SESSION_EXP, int64(1900000000)),
		"full":       clientCtx("player-1", "cuvara"),
	}
	payloads := map[string]string{
		"valid":   `{"user_id":"victim","actor":"op","reason":"r","permanent":true,"what":"all","report_id":"x","resolution":"ok"}`,
		"garbage": `not json`,
		"empty":   ``,
	}
	for _, id := range ServerRPCs {
		for sessionName, ctx := range sessions {
			for payloadName, payload := range payloads {
				t.Run(id+"/"+sessionName+"/"+payloadName, func(t *testing.T) {
					f := newFakeStore()
					_, err := call(t, serverHandlers()[id], ctx, f, payload)
					if !errors.Is(err, econ.ErrServerOnly) {
						t.Fatalf("error = %v, want econ.ErrServerOnly", err)
					}
					if codeOf(err) != 7 {
						t.Fatalf("code = %d, want 7", codeOf(err))
					}
					if len(f.Objects(RecordCollection))+len(f.Objects(AuditCollection))+len(f.Objects(AccountRecordCollection)) != 0 ||
						f.Calls(methodUsersBan) != 0 || f.Calls(nkfake.MethodStorageRead) != 0 {
						t.Fatal("a refused client call touched storage or Nakama")
					}
				})
			}
		}
	}
}

func TestRPCPayloadValidation(t *testing.T) {
	coreClock(t)
	ok := map[string]string{"user_id": "u1", "actor": "op", "reason": "spam"}
	with := func(extra map[string]any) string {
		m := map[string]any{}
		for k, v := range ok {
			m[k] = v
		}
		for k, v := range extra {
			if v == nil {
				delete(m, k)
				continue
			}
			m[k] = v
		}
		return js(m)
	}
	tests := []struct {
		name    string
		id      string
		payload string
		code    int
	}{
		{"ban not json", RPCBan, `[1]`, 3},
		{"ban empty body", RPCBan, ``, 3},
		{"ban missing user", RPCBan, with(map[string]any{"user_id": nil, "permanent": true}), 3},
		{"ban missing actor", RPCBan, with(map[string]any{"actor": nil, "permanent": true}), 3},
		{"ban missing reason", RPCBan, with(map[string]any{"reason": nil, "permanent": true}), 3},
		{"ban reason too long", RPCBan, with(map[string]any{"reason": strings.Repeat("r", econ.MaxReasonLen+1), "permanent": true}), 3},
		{"ban no duration", RPCBan, with(nil), 3},
		{"ban negative duration", RPCBan, with(map[string]any{"duration_seconds": -5}), 3},
		{"ban both duration and permanent", RPCBan, with(map[string]any{"duration_seconds": 60, "permanent": true}), 3},
		{"ban duration over 10 years", RPCBan, with(map[string]any{"duration_seconds": MaxDurationSeconds + 1}), 3},
		{"ban bad scope", RPCBan, with(map[string]any{"duration_seconds": 60, "scope": "world"}), 3},
		{"ban unknown game", RPCBan, with(map[string]any{"duration_seconds": 60, "game_id": "gamez"}), 3},
		{"ban malformed game", RPCBan, with(map[string]any{"duration_seconds": 60, "game_id": "A B"}), 3},
		{"mute no duration", RPCMute, with(nil), 3},
		{"mute both", RPCMute, with(map[string]any{"duration_seconds": 5, "permanent": true}), 3},
		{"lift missing what", RPCLift, with(nil), 3},
		{"lift bad what", RPCLift, with(map[string]any{"what": "everything"}), 3},
		{"lift mute at account scope", RPCLift, with(map[string]any{"what": "mute", "scope": "account"}), 3},
		{"kick missing user", RPCKick, with(map[string]any{"user_id": nil}), 3},
		{"kick bad scope", RPCKick, with(map[string]any{"scope": "x"}), 3},
		{"get missing user", RPCGet, `{}`, 3},
		{"check missing user", RPCCheck, `{"game_id":"gamea"}`, 3},
		{"check unknown game", RPCCheck, `{"user_id":"u1","game_id":"gamez"}`, 3},
		{"events bad cursor", RPCEvents, `{"cursor":"nope"}`, 3},
		{"events bad scope", RPCEvents, `{"scope":"x"}`, 3},
		{"events negative limit", RPCEvents, `{"limit":-1}`, 3},
		{"events limit too big", RPCEvents, fmt.Sprintf(`{"limit":%d}`, maxListLimit+1), 3},
		{"audit bad scope", RPCAuditList, `{"scope":"x"}`, 3},
		{"audit limit too big", RPCAuditList, `{"limit":100000}`, 3},
		{"reports bad status", RPCReportsList, `{"status":"pending"}`, 3},
		{"resolve missing report id", RPCReportResolve, `{"actor":"op","resolution":"ok"}`, 3},
		{"resolve missing actor", RPCReportResolve, `{"report_id":"r1","resolution":"ok"}`, 3},
		{"resolve missing resolution", RPCReportResolve, `{"report_id":"r1","actor":"op"}`, 3},
		{"resolve unknown report", RPCReportResolve, `{"report_id":"r1","actor":"op","resolution":"ok"}`, 5},
		{"lift expired bad limit", RPCLiftExpired, `{"limit":-3}`, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeStore()
			_, err := call(t, serverHandlers()[tt.id], serverCtx(), f, tt.payload)
			if err == nil {
				t.Fatal("accepted")
			}
			if codeOf(err) != tt.code {
				t.Fatalf("code = %d (%v), want %d", codeOf(err), err, tt.code)
			}
			if f.Calls(methodUsersBan) != 0 || len(f.Objects(AuditCollection)) != 0 {
				t.Fatal("a refused payload changed state")
			}
		})
	}
}

func TestBanMuteLiftKickRPCs(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()

	banned := decodeInto[struct {
		OK    bool   `json:"ok"`
		Until int64  `json:"until"`
		Scope string `json:"scope"`
	}](t, mustCall(t, RPCBan, f, `{"game_id":"gamea","user_id":"u1","actor":"op","reason":"cheating","duration_seconds":3600}`))
	if !banned.OK || banned.Until != at.Unix()+3600 || banned.Scope != ScopeGame {
		t.Fatalf("ban response = %+v", banned)
	}
	if f.Calls(methodUsersBan) != 0 {
		t.Fatal("a game ban must not call UsersBanId")
	}
	check := decodeInto[Status](t, mustCall(t, RPCCheck, f, `{"game_id":"gamea","user_id":"u1"}`))
	if !check.Banned || !check.GameBanned || check.AccountBanned || check.BanUntil != at.Unix()+3600 {
		t.Fatalf("check = %+v", check)
	}

	mustCall(t, RPCMute, f, `{"game_id":"gamea","user_id":"u1","actor":"op","reason":"toxic","permanent":true}`)
	check = decodeInto[Status](t, mustCall(t, RPCCheck, f, `{"game_id":"gamea","user_id":"u1"}`))
	if !check.Muted || check.MuteUntil != PermanentUntil || !check.GameBanned {
		t.Fatalf("check after mute = %+v", check)
	}

	got := decodeInto[getResponse](t, mustCall(t, RPCGet, f, `{"game_id":"gamea","user_id":"u1"}`))
	if got.GameRecord == nil || got.GameRecord.MuteUntil != PermanentUntil || got.AccountRecord != nil || !got.Muted {
		t.Fatalf("get = %+v", got)
	}

	lifted := decodeInto[struct {
		Lifted bool `json:"lifted"`
	}](t, mustCall(t, RPCLift, f, `{"game_id":"gamea","user_id":"u1","actor":"op","reason":"appeal","what":"all"}`))
	if !lifted.Lifted {
		t.Fatal("lift reported nothing lifted")
	}
	check = decodeInto[Status](t, mustCall(t, RPCCheck, f, `{"game_id":"gamea","user_id":"u1"}`))
	if check.Banned || check.Muted {
		t.Fatalf("check after lift = %+v", check)
	}
	again := decodeInto[struct {
		Lifted bool `json:"lifted"`
	}](t, mustCall(t, RPCLift, f, `{"game_id":"gamea","user_id":"u1","actor":"op","reason":"appeal","what":"all"}`))
	if again.Lifted {
		t.Fatal("second lift must be a no-op")
	}

	mustCall(t, RPCKick, f, `{"game_id":"gamea","user_id":"u1","actor":"op","reason":"afk"}`)

	// ban + mute + lift ban + lift mute + kick = 5 audit entries, one event each.
	if n := len(f.Objects(Collection("gamea", AuditCollection))); n != 5 {
		t.Fatalf("audit entries = %d, want 5", n)
	}
	if n := len(f.Objects(Collection("gamea", EventCollection))); n != 5 {
		t.Fatalf("events = %d, want 5", n)
	}
}

func TestAccountBanRPCAppliesNativeBan(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()
	mustCall(t, RPCBan, f, `{"game_id":"gamea","user_id":"u1","actor":"op","reason":"fraud","permanent":true,"scope":"account"}`)
	if !f.isNativeBanned("u1") {
		t.Fatal("native ban not applied")
	}
	if len(f.Objects(AccountRecordCollection)) != 1 || len(f.Objects(AccountAuditCollection)) != 1 || len(f.Objects(AccountEventCollection)) != 1 {
		t.Fatal("account scope storage not written")
	}
	if len(f.Objects(Collection("gamea", RecordCollection))) != 0 {
		t.Fatal("account ban wrote a game record")
	}
	// Account bans refuse every game.
	for _, game := range []string{"cuvara", "gamea", "gameb"} {
		s := decodeInto[Status](t, mustCall(t, RPCCheck, f, js(map[string]string{"game_id": game, "user_id": "u1"})))
		if !s.Banned || !s.AccountBanned || s.GameBanned {
			t.Fatalf("%s check = %+v", game, s)
		}
	}
	// Account events never show up in a game feed and vice versa.
	*at = at.Add(10 * time.Second)
	game := decodeInto[eventsResponse](t, mustCall(t, RPCEvents, f, `{"game_id":"gamea"}`))
	account := decodeInto[eventsResponse](t, mustCall(t, RPCEvents, f, `{"game_id":"gamea","scope":"account"}`))
	if game.Cursor != "" || account.Cursor == "" {
		t.Fatalf("game cursor %q, account cursor %q", game.Cursor, account.Cursor)
	}

	mustCall(t, RPCLift, f, `{"game_id":"gamea","user_id":"u1","actor":"op","reason":"appeal","scope":"account","what":"ban"}`)
	if f.isNativeBanned("u1") {
		t.Fatal("native ban survived the lift")
	}
}

func TestEventsCursor(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()
	ban := func(user string) {
		mustCall(t, RPCBan, f, js(map[string]any{"game_id": "gamea", "user_id": user, "actor": "op", "reason": "r", "permanent": true}))
	}
	events := func(cursor string, limit int) eventsResponse {
		return decodeInto[eventsResponse](t, mustCall(t, RPCEvents, f, js(map[string]any{"game_id": "gamea", "cursor": cursor, "limit": limit})))
	}
	ids := func(r eventsResponse) []string {
		out := make([]string, 0, len(r.Events))
		for _, e := range r.Events {
			out = append(out, e.UserID+":"+e.Kind)
		}
		return out
	}
	advance := func(d time.Duration) { *at = at.Add(d) }

	// No events yet: empty cursor, no events.
	if r := events("", 0); r.Cursor != "" || len(r.Events) != 0 {
		t.Fatalf("empty feed = %+v", r)
	}

	ban("a")
	advance(time.Second)
	ban("b")
	advance(10 * time.Second)

	// An empty cursor returns the newest event id and no events.
	start := events("", 0)
	if len(start.Events) != 0 || start.Cursor == "" {
		t.Fatalf("start = %+v", start)
	}
	if got := events("", 0); got.Cursor != start.Cursor {
		t.Fatal("empty-cursor answer is not stable")
	}

	ban("c")
	advance(time.Second)
	mustCall(t, RPCKick, f, `{"game_id":"gamea","user_id":"a","actor":"op","reason":"afk"}`)
	advance(time.Second)
	mustCall(t, RPCLift, f, `{"game_id":"gamea","user_id":"b","actor":"op","reason":"appeal","what":"ban"}`)
	advance(30 * time.Second)

	// Only events newer than the cursor, ascending.
	page := events(start.Cursor, 0)
	if want := []string{"c:ban", "a:kick", "b:lift"}; strings.Join(ids(page), ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", ids(page), want)
	}
	if page.Events[2].What != "ban" {
		t.Fatalf("lift event what = %q", page.Events[2].What)
	}
	if !sort.SliceIsSorted(page.Events, func(i, j int) bool { return page.Events[i].EventID < page.Events[j].EventID }) {
		t.Fatal("events not ascending")
	}
	if page.Cursor != page.Events[2].EventID {
		t.Fatalf("cursor = %q", page.Cursor)
	}

	// Paging with limit 1 walks the same events.
	var walked []string
	cursor := start.Cursor
	for i := 0; i < 5; i++ {
		r := events(cursor, 1)
		if len(r.Events) == 0 {
			break
		}
		walked = append(walked, ids(r)...)
		cursor = r.Cursor
	}
	if strings.Join(walked, ",") != "c:ban,a:kick,b:lift" {
		t.Fatalf("limit 1 walk = %v", walked)
	}

	// Nothing newer: same cursor back.
	if r := events(page.Cursor, 0); len(r.Events) != 0 || r.Cursor != page.Cursor {
		t.Fatalf("caught up = %+v", r)
	}

	// An event inside the settle window stays hidden until it settles.
	ban("d")
	if r := events(page.Cursor, 0); len(r.Events) != 0 {
		t.Fatalf("unsettled event visible: %+v", r)
	}
	advance(EventSettleWindow + time.Second)
	if r := events(page.Cursor, 0); strings.Join(ids(r), ",") != "d:ban" {
		t.Fatalf("settled events = %v", ids(r))
	}
}

func TestEventsDoNotSkipLateCommit(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()
	start := *at
	// Event B starts later but is committed first; event A starts earlier and
	// commits after the reader polled. The settle window keeps B hidden until
	// A has had time to commit, so the cursor cannot pass A.
	*at = start.Add(time.Second)
	mustCall(t, RPCBan, f, `{"game_id":"gamea","user_id":"b","actor":"op","reason":"r","permanent":true}`)
	first := decodeInto[eventsResponse](t, mustCall(t, RPCEvents, f, `{"game_id":"gamea","cursor":"00000000000000000001-00000000"}`))
	if len(first.Events) != 0 {
		t.Fatalf("unsettled event leaked: %+v", first)
	}
	*at = start // late commit of an older action
	mustCall(t, RPCBan, f, `{"game_id":"gamea","user_id":"a","actor":"op","reason":"r","permanent":true}`)
	*at = start.Add(time.Minute)
	got := decodeInto[eventsResponse](t, mustCall(t, RPCEvents, f, `{"game_id":"gamea","cursor":"00000000000000000001-00000000"}`))
	if len(got.Events) != 2 || got.Events[0].UserID != "a" || got.Events[1].UserID != "b" {
		t.Fatalf("events = %+v", got.Events)
	}
}

func TestCheckLazyLiftsExpiredAccountBan(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()
	mustCall(t, RPCBan, f, `{"user_id":"u1","actor":"op","reason":"fraud","duration_seconds":60,"scope":"account"}`)
	if s := decodeInto[Status](t, mustCall(t, RPCCheck, f, `{"user_id":"u1"}`)); !s.Banned {
		t.Fatalf("active ban not reported: %+v", s)
	}
	*at = at.Add(61 * time.Second)
	s := decodeInto[Status](t, mustCall(t, RPCCheck, f, `{"user_id":"u1"}`))
	if s.Banned || s.AccountBanned {
		t.Fatalf("expired ban reported: %+v", s)
	}
	if f.isNativeBanned("u1") || f.Calls(methodUsersUnban) != 1 {
		t.Fatalf("lazy lift did not unban natively (unban calls %d)", f.Calls(methodUsersUnban))
	}
	var actions []string
	for _, object := range f.Objects(AccountAuditCollection) {
		actions = append(actions, decodeInto[Audit](t, object.Value).Action)
	}
	sort.Strings(actions)
	if strings.Join(actions, ",") != "ban,lift_expired" {
		t.Fatalf("audit actions = %v", actions)
	}
	// A second check lifts nothing more.
	mustCall(t, RPCCheck, f, `{"user_id":"u1"}`)
	if f.Calls(methodUsersUnban) != 1 {
		t.Fatal("second check lifted again")
	}
}

func TestCheckFailsClosedOnReadError(t *testing.T) {
	coreClock(t)
	f := newFakeStore()
	f.FailOn(nkfake.MethodStorageRead, errors.New("db down"), -1)
	_, err := call(t, serverHandlers()[RPCCheck], serverCtx(), f, `{"user_id":"u1"}`)
	if err == nil || codeOf(err) != 13 {
		t.Fatalf("error = %v (code %d), want internal", err, codeOf(err))
	}
	if strings.Contains(err.Error(), "db down") {
		t.Fatalf("internal detail leaked: %v", err)
	}
}

func TestCheckLazyLiftFailureStillAnswers(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()
	seedAccount(t, f, "u1", AccountRecord{BanUntil: at.Unix() - 10, NativeBan: true})
	f.FailOn(methodUsersUnban, errors.New("nakama down"), 1)
	logger := newTestLogger()
	out, err := serverHandlers()[RPCCheck](serverCtx(), logger, f, `{"user_id":"u1"}`)
	if err != nil {
		t.Fatal(err)
	}
	if s := decodeInto[Status](t, out); s.Banned {
		t.Fatalf("expired ban reported: %+v", s)
	}
	if len(*logger.warns) != 1 {
		t.Fatalf("warnings = %v", *logger.warns)
	}
}

func TestLiftExpiredSweep(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()
	seedAccount(t, f, "due-1", AccountRecord{BanUntil: at.Unix() - 100, NativeBan: true})
	seedAccount(t, f, "due-2", AccountRecord{BanUntil: at.Unix() - 1, NativeBan: true})
	seedAccount(t, f, "active", AccountRecord{BanUntil: at.Unix() + 100, NativeBan: true})
	seedAccount(t, f, "forever", AccountRecord{BanUntil: PermanentUntil, NativeBan: true})
	got := decodeInto[struct {
		Lifted int `json:"lifted"`
		Failed int `json:"failed"`
	}](t, mustCall(t, RPCLiftExpired, f, `{}`))
	if got.Lifted != 2 || got.Failed != 0 {
		t.Fatalf("sweep = %+v", got)
	}
	for user, banned := range map[string]bool{"due-1": false, "due-2": false, "active": true, "forever": true} {
		if f.isNativeBanned(user) != banned {
			t.Fatalf("%s native ban = %v, want %v", user, f.isNativeBanned(user), banned)
		}
	}
	// A second sweep finds nothing.
	got = decodeInto[struct {
		Lifted int `json:"lifted"`
		Failed int `json:"failed"`
	}](t, mustCall(t, RPCLiftExpired, f, `{}`))
	if got.Lifted != 0 {
		t.Fatalf("second sweep = %+v", got)
	}
	// A failing native unban is counted, logged and does not abort the sweep.
	seedAccount(t, f, "due-3", AccountRecord{BanUntil: at.Unix() - 5, NativeBan: true})
	f.FailOn(methodUsersUnban, errors.New("nakama down"), 1)
	logger := newTestLogger()
	out, err := serverHandlers()[RPCLiftExpired](serverCtx(), logger, f, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if r := decodeInto[struct {
		Lifted int `json:"lifted"`
		Failed int `json:"failed"`
	}](t, out); r.Failed != 1 || r.Lifted != 0 || len(*logger.warns) != 1 {
		t.Fatalf("failed sweep = %s, warns %v", out, *logger.warns)
	}
}

func TestCrossGameIsolationThroughRPCs(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()
	mustCall(t, RPCBan, f, `{"game_id":"gamea","user_id":"u1","actor":"op","reason":"r","permanent":true}`)
	mustCall(t, RPCMute, f, `{"game_id":"gamea","user_id":"u2","actor":"op","reason":"r","permanent":true}`)

	check := func(game, user string) Status {
		return decodeInto[Status](t, mustCall(t, RPCCheck, f, js(map[string]string{"game_id": game, "user_id": user})))
	}
	if s := check("gamea", "u1"); !s.Banned || s.AccountBanned {
		t.Fatalf("gamea u1 = %+v", s)
	}
	for _, other := range []string{"gameb", "cuvara", ""} {
		if s := check(other, "u1"); s.Banned {
			t.Fatalf("game ban leaked into %q: %+v", other, s)
		}
		if s := check(other, "u2"); s.Muted {
			t.Fatalf("game mute leaked into %q: %+v", other, s)
		}
	}
	*at = at.Add(time.Minute)
	for game, want := range map[string]int{"gamea": 1, "gameb": 0, "cuvara": 0} {
		audit := decodeInto[struct {
			Entries []Audit `json:"entries"`
		}](t, mustCall(t, RPCAuditList, f, js(map[string]string{"game_id": game, "user_id": "u1"})))
		if len(audit.Entries) != want {
			t.Fatalf("%s audit entries = %d, want %d", game, len(audit.Entries), want)
		}
		feed := decodeInto[eventsResponse](t, mustCall(t, RPCEvents, f, js(map[string]string{"game_id": game})))
		if (feed.Cursor != "") != (want != 0 || game == "gamea") {
			t.Fatalf("%s feed cursor %q", game, feed.Cursor)
		}
	}

	// An account ban acts on every game; a game ban in another game does not.
	mustCall(t, RPCBan, f, `{"game_id":"gameb","user_id":"u3","actor":"op","reason":"r","permanent":true,"scope":"account"}`)
	for _, game := range []string{"gamea", "gameb", "cuvara"} {
		if s := check(game, "u3"); !s.Banned || !s.AccountBanned || s.GameBanned {
			t.Fatalf("account ban in %s = %+v", game, s)
		}
	}
}

func TestAuditListFilterAndPaging(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()
	for i, user := range []string{"u1", "u2", "u1", "u3", "u1"} {
		*at = at.Add(time.Second)
		mustCall(t, RPCKick, f, js(map[string]any{"game_id": "gamea", "user_id": user, "actor": "op", "reason": fmt.Sprintf("r%d", i)}))
	}
	type page struct {
		Entries []Audit `json:"entries"`
		Cursor  string  `json:"cursor"`
	}
	all := decodeInto[page](t, mustCall(t, RPCAuditList, f, `{"game_id":"gamea"}`))
	if len(all.Entries) != 5 {
		t.Fatalf("entries = %d", len(all.Entries))
	}
	var seen int
	cursor := ""
	for i := 0; i < 10; i++ {
		p := decodeInto[page](t, mustCall(t, RPCAuditList, f, js(map[string]any{"game_id": "gamea", "user_id": "u1", "limit": 2, "cursor": cursor})))
		for _, e := range p.Entries {
			if e.UserID != "u1" || e.Action != ActionKick || e.Scope != ScopeGame {
				t.Fatalf("entry = %+v", e)
			}
		}
		seen += len(p.Entries)
		if p.Cursor == "" {
			break
		}
		cursor = p.Cursor
	}
	if seen != 3 {
		t.Fatalf("u1 entries over pages = %d, want 3", seen)
	}
}

func seedReport(t *testing.T, f *fakeStore, game, id string, report Report) {
	t.Helper()
	report.ReportID = id
	f.Put(Collection(game, ReportCollection), id, "", mustJSON(t, report))
}

func TestReportsListAndResolve(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()
	seedReport(t, f, "gamea", "r1", Report{ReporterID: "p1", TargetUserID: "u1", Reason: "spam", Status: ReportOpen})
	seedReport(t, f, "gamea", "r2", Report{ReporterID: "p2", TargetUserID: "u2", Reason: "abuse", Status: ReportOpen})
	seedReport(t, f, "gamea", "r3", Report{ReporterID: "p3", TargetUserID: "u3", Reason: "x", Status: ReportResolved})
	seedReport(t, f, "gameb", "r9", Report{ReporterID: "p9", TargetUserID: "u9", Reason: "other game", Status: ReportOpen})

	list := func(game, status string) []Report {
		out := decodeInto[struct {
			Reports []Report `json:"reports"`
		}](t, mustCall(t, RPCReportsList, f, js(map[string]string{"game_id": game, "status": status})))
		return out.Reports
	}
	if n := len(list("gamea", "")); n != 3 {
		t.Fatalf("all = %d", n)
	}
	if n := len(list("gamea", ReportOpen)); n != 2 {
		t.Fatalf("open = %d", n)
	}
	if n := len(list("gamea", ReportResolved)); n != 1 {
		t.Fatalf("resolved = %d", n)
	}
	if reports := list("gameb", ""); len(reports) != 1 || reports[0].ReportID != "r9" {
		t.Fatalf("gameb = %+v", reports)
	}
	if n := len(list("cuvara", "")); n != 0 {
		t.Fatalf("default game sees %d reports", n)
	}

	mustCall(t, RPCReportResolve, f, `{"game_id":"gamea","report_id":"r1","actor":"mod-7","resolution":"actioned","note":"muted 1h"}`)
	resolved := list("gamea", ReportResolved)
	if len(resolved) != 2 {
		t.Fatalf("resolved after = %d", len(resolved))
	}
	var r1 Report
	for _, r := range resolved {
		if r.ReportID == "r1" {
			r1 = r
		}
	}
	if r1.Status != ReportResolved || r1.Actor != "mod-7" || r1.Resolution != "actioned" || r1.ResolutionNote != "muted 1h" ||
		r1.ResolvedAt != at.Unix() || r1.TargetUserID != "u1" || r1.ReporterID != "p1" {
		t.Fatalf("resolved report = %+v", r1)
	}
	audit := f.Objects(Collection("gamea", AuditCollection))
	if len(audit) != 1 {
		t.Fatalf("audit entries = %d", len(audit))
	}
	if entry := decodeInto[Audit](t, audit[0].Value); entry.Action != ActionReportResolve || entry.Actor != "mod-7" || entry.UserID != "u1" {
		t.Fatalf("audit = %+v", entry)
	}

	// Resolving twice, or in the wrong game, is refused.
	if _, err := call(t, serverHandlers()[RPCReportResolve], serverCtx(), f, `{"game_id":"gamea","report_id":"r1","actor":"mod-7","resolution":"again"}`); codeOf(err) != 10 {
		t.Fatalf("second resolve = %v", err)
	}
	if _, err := call(t, serverHandlers()[RPCReportResolve], serverCtx(), f, `{"game_id":"gameb","report_id":"r1","actor":"mod-7","resolution":"x"}`); codeOf(err) != 5 {
		t.Fatalf("cross-game resolve = %v", err)
	}
	// A version conflict between read and write is an Aborted refusal.
	f.FailOn(nkfake.MethodMultiUpdate, runtime.ErrStorageRejectedVersion, 1)
	if _, err := call(t, serverHandlers()[RPCReportResolve], serverCtx(), f, `{"game_id":"gamea","report_id":"r2","actor":"mod-7","resolution":"x"}`); codeOf(err) != 10 {
		t.Fatalf("conflict = %v", err)
	}
	if r2, _ := f.Get(Collection("gamea", ReportCollection), "r2", ""); decodeInto[Report](t, r2.Value).Status != ReportOpen {
		t.Fatal("conflicting resolve changed the report")
	}
}

func useLimiter(t *testing.T, rate float64, burst int) {
	t.Helper()
	previous := reportLimiter
	reportLimiter = ratelimit.NewLimiter(rate, float64(burst), time.Hour)
	t.Cleanup(func() { reportLimiter.Stop(); reportLimiter = previous })
}

func report(t *testing.T, f *fakeStore, ctx context.Context, payload string) (string, error) {
	t.Helper()
	return call(t, reportHandler(), ctx, f, payload)
}

func TestReportPlayerRateLimit(t *testing.T) {
	coreClock(t)
	useLimiter(t, ReportRatePerSec, ReportBurst)
	f := newFakeStore()
	payload := `{"target_user_id":"bad-1","reason":"spam"}`
	for i := 0; i < ReportBurst; i++ {
		if _, err := report(t, f, clientCtx("p1", "gamea"), payload); err != nil {
			t.Fatalf("report %d refused: %v", i, err)
		}
	}
	_, err := report(t, f, clientCtx("p1", "gamea"), payload)
	if !errors.Is(err, ErrRateLimited) || codeOf(err) != 8 {
		t.Fatalf("burst+1 error = %v (code %d)", err, codeOf(err))
	}
	if n := len(f.Objects(Collection("gamea", ReportCollection))); n != ReportBurst {
		t.Fatalf("stored reports = %d, want %d", n, ReportBurst)
	}
	// Another user keeps their own bucket.
	if _, err := report(t, f, clientCtx("p2", "gamea"), payload); err != nil {
		t.Fatalf("other user refused: %v", err)
	}
}

func TestReportPlayerRefusals(t *testing.T) {
	coreClock(t)
	long := func(n int) string { return strings.Repeat("x", n) }
	tests := []struct {
		name    string
		ctx     context.Context
		payload string
		want    error
	}{
		{"no session", serverCtx(), `{"target_user_id":"t","reason":"spam"}`, ErrUnauthenticated},
		{"no session garbage", serverCtx(), `junk`, ErrUnauthenticated},
		{"self report", clientCtx("p1", "gamea"), `{"target_user_id":"p1","reason":"spam"}`, ErrInvalidArgument},
		{"not json", clientCtx("p1", "gamea"), `junk`, ErrInvalidPayload},
		{"missing target", clientCtx("p1", "gamea"), `{"reason":"spam"}`, ErrInvalidArgument},
		{"missing reason", clientCtx("p1", "gamea"), `{"target_user_id":"t"}`, ErrInvalidArgument},
		{"reason too long", clientCtx("p1", "gamea"), `{"target_user_id":"t","reason":"` + long(MaxReportReasonLen+1) + `"}`, ErrInvalidArgument},
		{"note too long", clientCtx("p1", "gamea"), `{"target_user_id":"t","reason":"r","note":"` + long(MaxReportNoteLen+1) + `"}`, ErrInvalidArgument},
		{"channel too long", clientCtx("p1", "gamea"), `{"target_user_id":"t","reason":"r","channel_id":"` + long(MaxReportRefLen+1) + `"}`, ErrInvalidArgument},
		{"session game not allowed", clientCtx("p1", "gamez"), `{"target_user_id":"t","reason":"r"}`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useLimiter(t, 100, 100)
			f := newFakeStore()
			_, err := report(t, f, tt.ctx, tt.payload)
			if err == nil {
				t.Fatal("accepted")
			}
			if tt.want != nil && codeOf(err) != tt.want.(*runtime.Error).Code {
				t.Fatalf("error = %v, want code of %v", err, tt.want)
			}
			if len(f.Objects(Collection("gamea", ReportCollection)))+len(f.Objects(ReportCollection)) != 0 {
				t.Fatal("a refused report was stored")
			}
		})
	}
}

func TestReportPlayerStoresGameScopedReport(t *testing.T) {
	at := coreClock(t)
	useLimiter(t, 100, 100)
	f := newFakeStore()
	out, err := report(t, f, clientCtx("p1", "gameb"),
		`{"target_user_id":"bad","reason":"spam","note":"link spam","channel_id":"ch1","message_id":"m1"}`)
	if err != nil {
		t.Fatal(err)
	}
	id := decodeInto[struct {
		ReportID string `json:"report_id"`
	}](t, out).ReportID
	if len(id) != 32 {
		t.Fatalf("report id = %q", id)
	}
	if len(f.Objects(ReportCollection)) != 0 || len(f.Objects(Collection("gamea", ReportCollection))) != 0 {
		t.Fatal("report landed in another game")
	}
	object, ok := f.Get(Collection("gameb", ReportCollection), id, "")
	if !ok {
		t.Fatal("report not stored under gameb")
	}
	if object.PermissionRead != 0 || object.PermissionWrite != 0 || object.UserID != "" {
		t.Fatalf("report object = %+v", object)
	}
	got := decodeInto[Report](t, object.Value)
	want := Report{ReportID: id, ReporterID: "p1", TargetUserID: "bad", Reason: "spam", Note: "link spam",
		ChannelID: "ch1", MessageID: "m1", Status: ReportOpen, CreatedAt: at.Unix()}
	if got != want {
		t.Fatalf("report = %+v, want %+v", got, want)
	}
	// Only the report object is written: no record, audit or event.
	for _, name := range []string{RecordCollection, AuditCollection, EventCollection} {
		if len(f.Objects(Collection("gameb", name))) != 0 {
			t.Fatalf("report_player wrote %s", name)
		}
	}
	// Two reports never share an id.
	out2, _ := report(t, f, clientCtx("p1", "gameb"), `{"target_user_id":"bad","reason":"spam"}`)
	if decodeInto[struct {
		ReportID string `json:"report_id"`
	}](t, out2).ReportID == id {
		t.Fatal("duplicate report id")
	}
}

func TestPublicErrorsKeepCodesAndHideInternals(t *testing.T) {
	logger := newTestLogger()
	tests := []struct {
		name     string
		err      error
		wantCode int
		hidden   string
	}{
		{"wrapped invalid argument", invalidArgument("user_id"), 3, ""},
		{"direct", ErrNotFound, 5, ""},
		{"wrapped aborted", fmt.Errorf("%w: x", ErrAborted), 10, ""},
		{"internal with detail", fmt.Errorf("%w: connect to db: secret-dsn", ErrInternal), 13, "secret-dsn"},
		{"plain error", errors.New("secret-dsn"), 13, "secret-dsn"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := publicErrors(func(context.Context, runtime.Logger, Store, string) (string, error) { return "", tt.err })
			_, err := h(context.Background(), logger, nil, "")
			if codeOf(err) != tt.wantCode {
				t.Fatalf("code = %d (%v), want %d", codeOf(err), err, tt.wantCode)
			}
			var coded *runtime.Error
			if !errors.As(err, &coded) || err != error(coded) {
				t.Fatalf("error is not a plain *runtime.Error: %T", err)
			}
			if tt.hidden != "" && strings.Contains(err.Error(), tt.hidden) {
				t.Fatalf("detail leaked: %v", err)
			}
		})
	}
}

func TestCompensationFailureReachesRuntimeLogger(t *testing.T) {
	coreClock(t)
	f := newFakeStore()
	f.FailOn(nkfake.MethodMultiUpdate, errors.New("storage offline"), 1)
	f.FailOn(methodUsersUnban, errors.New("rollback unavailable"), 1)
	logger := newTestLogger()
	_, err := serverHandlers()[RPCBan](serverCtx(), logger, f,
		`{"user_id":"u1","actor":"op","reason":"r","permanent":true,"scope":"account"}`)
	if codeOf(err) != 13 {
		t.Fatalf("error = %v", err)
	}
	joined := strings.Join(*logger.errors, "\n")
	if !strings.Contains(joined, "compensation failed for user u1") || !strings.Contains(joined, "rollback unavailable") {
		t.Fatalf("runtime logger errors = %q", joined)
	}
}

// fakeInitializer embeds runtime.Initializer: only the two registration calls
// Register makes are implemented, any other call panics on the nil embed.
type fakeInitializer struct {
	runtime.Initializer
	rpcs    map[string]int
	indexes map[string]indexDef
	fail    string
}

type indexDef struct {
	collection, key  string
	fields, sortable []string
	maxEntries       int
	indexOnly        bool
}

func newFakeInitializer() *fakeInitializer {
	return &fakeInitializer{rpcs: map[string]int{}, indexes: map[string]indexDef{}}
}

func (i *fakeInitializer) RegisterRpc(id string, fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, string) (string, error)) error {
	if fn == nil {
		return errors.New("nil rpc")
	}
	if id == i.fail {
		return errors.New("register refused")
	}
	i.rpcs[id]++
	return nil
}

func (i *fakeInitializer) RegisterStorageIndex(name, collection, key string, fields, sortable []string, maxEntries int, indexOnly bool) error {
	if name == i.fail {
		return errors.New("index refused")
	}
	if _, dup := i.indexes[name]; dup {
		return fmt.Errorf("duplicate index %s", name)
	}
	i.indexes[name] = indexDef{collection, key, fields, sortable, maxEntries, indexOnly}
	return nil
}

func TestRegister(t *testing.T) {
	init := newFakeInitializer()
	if err := Register(serverCtx(), newTestLogger(), init); err != nil {
		t.Fatal(err)
	}
	wantRPCs := append(append([]string{}, ServerRPCs...), RPCReportPlayer)
	if len(init.rpcs) != len(wantRPCs) {
		t.Fatalf("registered %d rpcs, want %d: %v", len(init.rpcs), len(wantRPCs), init.rpcs)
	}
	for _, id := range wantRPCs {
		if init.rpcs[id] != 1 {
			t.Fatalf("rpc %s registered %d times", id, init.rpcs[id])
		}
	}
	// Three allowed games: three event indexes, plus the two account indexes.
	if len(init.indexes) != 5 {
		t.Fatalf("indexes = %v", init.indexes)
	}
	for _, game := range []string{"cuvara", "gamea", "gameb"} {
		def, ok := init.indexes[EventIndex(game)]
		if !ok || def.collection != Collection(game, EventCollection) || def.key != "" || def.maxEntries != maxIndexEntries ||
			strings.Join(def.sortable, ",") != "seq" || def.indexOnly {
			t.Fatalf("event index of %s = %+v", game, def)
		}
	}
	account := init.indexes[AccountEventIndex]
	if account.collection != AccountEventCollection || strings.Join(account.sortable, ",") != "seq" {
		t.Fatalf("account event index = %+v", account)
	}
	due := init.indexes[AccountBanUntilIndex]
	if due.collection != AccountRecordCollection || due.key != RecordKey ||
		strings.Join(due.fields, ",") != "ban_until,native_ban" || strings.Join(due.sortable, ",") != "ban_until" {
		t.Fatalf("ban_until index = %+v", due)
	}
}

func TestRegisterDefaultGameOnly(t *testing.T) {
	init := newFakeInitializer()
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_ENV, map[string]string{})
	t.Setenv("GAMES", "")
	if err := Register(ctx, newTestLogger(), init); err != nil {
		t.Fatal(err)
	}
	if len(init.indexes) != 3 {
		t.Fatalf("indexes = %v", init.indexes)
	}
}

func TestRegisterErrors(t *testing.T) {
	tests := []struct {
		name string
		ctx  context.Context
		fail string
	}{
		{"bad allow-list", context.WithValue(context.Background(), runtime.RUNTIME_CTX_ENV, map[string]string{"GAMES": "A B"}), ""},
		{"rpc refused", serverCtx(), RPCBan},
		{"report rpc refused", serverCtx(), RPCReportPlayer},
		{"event index refused", serverCtx(), EventIndex("gamea")},
		{"account event index refused", serverCtx(), AccountEventIndex},
		{"ban index refused", serverCtx(), AccountBanUntilIndex},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			init := newFakeInitializer()
			init.fail = tt.fail
			if err := Register(tt.ctx, newTestLogger(), init); err == nil {
				t.Fatal("Register succeeded")
			}
		})
	}
}
