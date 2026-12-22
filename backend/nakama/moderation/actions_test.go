package moderation

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/heroiclabs/nakama-common/runtime"
)

const testUser = "user-1"

// coreClock fixes now() and returns a pointer so a test can advance the clock.
func coreClock(t *testing.T) *time.Time {
	t.Helper()
	at := time.Unix(1800000000, 123456789)
	previous := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = previous })
	return &at
}

func seedGame(t *testing.T, f *fakeStore, game, user string, record GameRecord) {
	t.Helper()
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	f.Put(Collection(game, RecordCollection), RecordKey, user, string(data))
}

// seedAccount stores an account record and, for a native ban, applies it in the fake.
func seedAccount(t *testing.T, f *fakeStore, user string, record AccountRecord) {
	t.Helper()
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	f.Put(AccountRecordCollection, RecordKey, user, string(data))
	if record.NativeBan {
		f.markNativeBanned(user)
	}
}

// auditView decodes an audit with its snapshots kept raw.
type auditView struct {
	AuditID   string          `json:"audit_id"`
	Action    string          `json:"action"`
	Scope     string          `json:"scope"`
	Actor     string          `json:"actor"`
	Reason    string          `json:"reason"`
	UserID    string          `json:"user_id"`
	Before    json.RawMessage `json:"before"`
	After     json.RawMessage `json:"after"`
	CreatedAt int64           `json:"created_at"`
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestActionAuditAndEvent(t *testing.T) {
	at := coreClock(t)
	ctx := context.Background()
	until := at.Unix() + 60
	const game = "game-a"
	tests := []struct {
		name        string
		gameSeed    *GameRecord
		accountSeed *AccountRecord
		run         func(*fakeStore) error
		scope       string
		actions     []string
		kinds       []string
		whats       []string
		banCalls    int
		unbanCalls  int
		kick        bool
	}{
		{name: "game ban", scope: ScopeGame, actions: []string{ActionBan}, kinds: []string{KindBan}, whats: []string{""},
			run: func(f *fakeStore) error { return Ban(ctx, f, game, testUser, "operator", "abuse", until, ScopeGame) }},
		{name: "default scope is game", scope: ScopeGame, actions: []string{ActionBan}, kinds: []string{KindBan}, whats: []string{""},
			run: func(f *fakeStore) error { return Ban(ctx, f, game, testUser, "operator", "abuse", PermanentUntil, "") }},
		{name: "account ban", scope: ScopeAccount, actions: []string{ActionBan}, kinds: []string{KindBan}, whats: []string{""}, banCalls: 1,
			run: func(f *fakeStore) error {
				return Ban(ctx, f, game, testUser, "operator", "abuse", PermanentUntil, ScopeAccount)
			}},
		{name: "account ban over native ban", scope: ScopeAccount, actions: []string{ActionBan}, kinds: []string{KindBan}, whats: []string{""},
			accountSeed: &AccountRecord{BanUntil: until, NativeBan: true},
			run: func(f *fakeStore) error {
				return Ban(ctx, f, game, testUser, "operator", "abuse", PermanentUntil, ScopeAccount)
			}},
		{name: "mute", scope: ScopeGame, actions: []string{ActionMute}, kinds: []string{KindMute}, whats: []string{""},
			run: func(f *fakeStore) error { return Mute(ctx, f, game, testUser, "operator", "abuse", until) }},
		{name: "lift game ban", scope: ScopeGame, gameSeed: &GameRecord{BanUntil: PermanentUntil},
			actions: []string{ActionLiftBan}, kinds: []string{KindLift}, whats: []string{"ban"},
			run: func(f *fakeStore) error {
				_, err := Lift(ctx, f, game, testUser, "operator", "appeal", ScopeGame, "ban")
				return err
			}},
		{name: "lift game mute", scope: ScopeGame, gameSeed: &GameRecord{MuteUntil: PermanentUntil},
			actions: []string{ActionLiftMute}, kinds: []string{KindLift}, whats: []string{"mute"},
			run: func(f *fakeStore) error {
				_, err := Lift(ctx, f, game, testUser, "operator", "appeal", "", "mute")
				return err
			}},
		{name: "lift game all", scope: ScopeGame, gameSeed: &GameRecord{BanUntil: PermanentUntil, MuteUntil: PermanentUntil},
			actions: []string{ActionLiftBan, ActionLiftMute}, kinds: []string{KindLift, KindLift}, whats: []string{"ban", "mute"},
			run: func(f *fakeStore) error {
				_, err := Lift(ctx, f, game, testUser, "operator", "appeal", ScopeGame, "all")
				return err
			}},
		{name: "lift account ban", scope: ScopeAccount, accountSeed: &AccountRecord{BanUntil: PermanentUntil, NativeBan: true},
			actions: []string{ActionLiftBan}, kinds: []string{KindLift}, whats: []string{"ban"}, unbanCalls: 1,
			run: func(f *fakeStore) error {
				_, err := Lift(ctx, f, game, testUser, "operator", "appeal", ScopeAccount, "ban")
				return err
			}},
		{name: "kick game with record", scope: ScopeGame, gameSeed: &GameRecord{MuteUntil: PermanentUntil}, kick: true,
			actions: []string{ActionKick}, kinds: []string{KindKick}, whats: []string{""},
			run: func(f *fakeStore) error { return Kick(ctx, f, game, testUser, "operator", "abuse", ScopeGame) }},
		{name: "kick game without record", scope: ScopeGame, kick: true,
			actions: []string{ActionKick}, kinds: []string{KindKick}, whats: []string{""},
			run: func(f *fakeStore) error { return Kick(ctx, f, game, testUser, "operator", "abuse", "") }},
		{name: "kick account with record", scope: ScopeAccount, kick: true, accountSeed: &AccountRecord{BanUntil: until, NativeBan: true},
			actions: []string{ActionKick}, kinds: []string{KindKick}, whats: []string{""},
			run: func(f *fakeStore) error { return Kick(ctx, f, game, testUser, "operator", "abuse", ScopeAccount) }},
		{name: "kick account without record", scope: ScopeAccount, kick: true,
			actions: []string{ActionKick}, kinds: []string{KindKick}, whats: []string{""},
			run: func(f *fakeStore) error { return Kick(ctx, f, game, testUser, "operator", "abuse", ScopeAccount) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeStore()
			names, err := namesFor(tt.scope, game)
			if err != nil {
				t.Fatal(err)
			}
			wantBefore := "null"
			if tt.gameSeed != nil {
				seedGame(t, f, game, testUser, *tt.gameSeed)
				wantBefore = mustJSON(t, tt.gameSeed)
			}
			if tt.accountSeed != nil {
				seedAccount(t, f, testUser, *tt.accountSeed)
				wantBefore = mustJSON(t, tt.accountSeed)
			}
			recordBefore, existed := f.Get(names.record, RecordKey, testUser)
			bans, unbans := f.Calls(methodUsersBan), f.Calls(methodUsersUnban)
			if err := tt.run(f); err != nil {
				t.Fatal(err)
			}
			if got := f.Calls(nkfake.MethodMultiUpdate); got != 1 {
				t.Fatalf("MultiUpdate calls = %d, want 1", got)
			}
			if got := f.Calls(nkfake.MethodStorageWrite); got != 0 {
				t.Fatalf("separate StorageWrite calls = %d, want 0", got)
			}
			if got := f.Calls(methodUsersBan) - bans; got != tt.banCalls {
				t.Fatalf("UsersBanId calls = %d, want %d", got, tt.banCalls)
			}
			if got := f.Calls(methodUsersUnban) - unbans; got != tt.unbanCalls {
				t.Fatalf("UsersUnbanId calls = %d, want %d", got, tt.unbanCalls)
			}
			record, exists := f.Get(names.record, RecordKey, testUser)
			if tt.kick {
				if exists != existed || record != recordBefore {
					t.Fatal("kick changed the current record")
				}
			} else if !exists || record.PermissionRead != 1 || record.PermissionWrite != 0 {
				t.Fatalf("wrong current record or permissions: %+v", record)
			}
			wantAfter := record.Value
			if tt.kick {
				wantAfter = wantBefore
			}

			// History lands in this scope's collections and nowhere else.
			otherAudit, otherEvent := Collection(game, AuditCollection), Collection(game, EventCollection)
			if tt.scope == ScopeGame {
				otherAudit, otherEvent = AccountAuditCollection, AccountEventCollection
			}
			if len(f.Objects(otherAudit)) != 0 || len(f.Objects(otherEvent)) != 0 {
				t.Fatal("history leaked into the other scope")
			}
			audits, events := f.Objects(names.audit), f.Objects(names.event)
			if len(audits) != len(tt.actions) || len(events) != len(tt.kinds) {
				t.Fatalf("audit/event counts = %d/%d, want %d", len(audits), len(events), len(tt.actions))
			}
			seenActions, seenKinds := map[string]int{}, map[string]int{}
			for _, object := range audits {
				var audit auditView
				if err := json.Unmarshal([]byte(object.Value), &audit); err != nil {
					t.Fatal(err)
				}
				seenActions[audit.Action]++
				if audit.AuditID != object.Key || audit.Scope != tt.scope || audit.Actor != "operator" ||
					audit.UserID != testUser || audit.CreatedAt != at.Unix() || audit.Reason == "" {
					t.Fatalf("wrong audit: %+v", audit)
				}
				if string(audit.Before) != wantBefore || string(audit.After) != wantAfter {
					t.Fatalf("wrong snapshots: before %s want %s, after %s want %s", audit.Before, wantBefore, audit.After, wantAfter)
				}
				if object.UserID != "" || object.PermissionRead != 0 || object.PermissionWrite != 0 {
					t.Fatal("audit is not system owned 0/0")
				}
			}
			whats := map[string]int{}
			for _, object := range events {
				var event Event
				if err := json.Unmarshal([]byte(object.Value), &event); err != nil {
					t.Fatal(err)
				}
				seenKinds[event.Kind]++
				whats[event.What]++
				if event.EventID != object.Key || event.Seq != at.UnixNano() || event.UserID != testUser ||
					event.Scope != tt.scope || event.CreatedAt != at.Unix() {
					t.Fatalf("wrong event: %+v", event)
				}
				if object.UserID != "" || object.PermissionRead != 0 || object.PermissionWrite != 0 {
					t.Fatal("event is not system owned 0/0")
				}
			}
			for _, a := range tt.actions {
				if seenActions[a] == 0 {
					t.Fatalf("missing audit %q in %v", a, seenActions)
				}
			}
			for _, k := range tt.kinds {
				if seenKinds[k] == 0 {
					t.Fatalf("missing event %q in %v", k, seenKinds)
				}
			}
			for _, w := range tt.whats {
				if whats[w] == 0 {
					t.Fatalf("missing event what %q in %v", w, whats)
				}
			}
		})
	}
}

func TestLiftNoOps(t *testing.T) {
	coreClock(t)
	ctx := context.Background()
	f := newFakeStore()
	for _, scope := range []string{ScopeGame, ScopeAccount} {
		changed, err := Lift(ctx, f, "game-a", testUser, "operator", "appeal", scope, "all")
		if err != nil || changed {
			t.Fatalf("%s lift without record = %v, %v", scope, changed, err)
		}
	}
	seedGame(t, f, "game-a", testUser, GameRecord{MuteUntil: PermanentUntil})
	changed, err := Lift(ctx, f, "game-a", testUser, "operator", "appeal", ScopeGame, "ban")
	if err != nil || changed {
		t.Fatalf("lift of absent ban = %v, %v", changed, err)
	}
	if f.Calls(nkfake.MethodMultiUpdate) != 0 || f.Calls(methodUsersUnban) != 0 {
		t.Fatal("no-op lift wrote")
	}
}

func TestActionValidation(t *testing.T) {
	at := coreClock(t)
	ctx := context.Background()
	long := make([]byte, 300)
	for i := range long {
		long[i] = 'x'
	}
	tests := []struct {
		name string
		run  func(*fakeStore) error
	}{
		{"empty user", func(f *fakeStore) error { return Ban(ctx, f, "g", "", "op", "r", PermanentUntil, ScopeGame) }},
		{"empty actor", func(f *fakeStore) error { return Ban(ctx, f, "g", testUser, " ", "r", PermanentUntil, ScopeGame) }},
		{"long actor", func(f *fakeStore) error { return Mute(ctx, f, "g", testUser, string(long), "r", PermanentUntil) }},
		{"empty reason", func(f *fakeStore) error { return Kick(ctx, f, "g", testUser, "op", "", ScopeGame) }},
		{"long reason", func(f *fakeStore) error {
			return Ban(ctx, f, "g", testUser, "op", string(long), PermanentUntil, ScopeGame)
		}},
		{"bad scope ban", func(f *fakeStore) error { return Ban(ctx, f, "g", testUser, "op", "r", PermanentUntil, "stack") }},
		{"bad scope kick", func(f *fakeStore) error { return Kick(ctx, f, "g", testUser, "op", "r", "stack") }},
		{"past until", func(f *fakeStore) error { return Ban(ctx, f, "g", testUser, "op", "r", at.Unix(), ScopeGame) }},
		{"too long until", func(f *fakeStore) error {
			return Mute(ctx, f, "g", testUser, "op", "r", at.Unix()+MaxDurationSeconds+1)
		}},
		{"bad what", func(f *fakeStore) error {
			_, err := Lift(ctx, f, "g", testUser, "op", "r", ScopeGame, "chat")
			return err
		}},
		{"account lift mute", func(f *fakeStore) error {
			_, err := Lift(ctx, f, "g", testUser, "op", "r", ScopeAccount, "mute")
			return err
		}},
		{"lazy lift empty user", func(f *fakeStore) error { _, err := LiftIfExpired(ctx, f, ""); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeStore()
			err := tt.run(f)
			if !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("error = %v, want ErrInvalidArgument", err)
			}
			if f.Calls(nkfake.MethodMultiUpdate) != 0 || f.Calls(methodUsersBan) != 0 || f.Calls(methodUsersUnban) != 0 {
				t.Fatal("invalid request wrote")
			}
		})
	}
}

func TestBanExpiry(t *testing.T) {
	at := coreClock(t)
	ctx := context.Background()
	tests := []struct {
		name    string
		scope   string
		until   int64
		advance time.Duration
		banned  bool
	}{
		{"game before expiry", ScopeGame, at.Unix() + 60, 59 * time.Second, true},
		{"game at expiry", ScopeGame, at.Unix() + 60, 60 * time.Second, false},
		{"game after expiry", ScopeGame, at.Unix() + 60, 61 * time.Second, false},
		{"game permanent", ScopeGame, PermanentUntil, 100 * 365 * 24 * time.Hour, true},
		{"account before expiry", ScopeAccount, at.Unix() + 60, 59 * time.Second, true},
		{"account at expiry", ScopeAccount, at.Unix() + 60, 60 * time.Second, false},
		{"account permanent", ScopeAccount, PermanentUntil, 100 * 365 * 24 * time.Hour, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start := *at
			defer func() { *at = start }()
			f := newFakeStore()
			if err := Ban(ctx, f, "game-a", testUser, "operator", "abuse", tt.until, tt.scope); err != nil {
				t.Fatal(err)
			}
			*at = at.Add(tt.advance)
			banned, err := IsBanned(ctx, f, "game-a", testUser)
			if err != nil || banned != tt.banned {
				t.Fatalf("banned = %v, err = %v, want %v", banned, err, tt.banned)
			}
			if tt.scope == ScopeGame && (f.Calls(methodUsersBan) != 0 || f.Calls(methodUsersUnban) != 0) {
				t.Fatal("game ban used the native API")
			}
		})
	}
}

func TestLazyLiftExpiredAccountBan(t *testing.T) {
	at := coreClock(t)
	ctx := context.Background()
	tests := []struct {
		name   string
		until  int64
		native bool
		lifted bool
	}{
		{"expired", at.Unix() - 1, true, true},
		{"exact expiry", at.Unix(), true, true},
		{"still active", at.Unix() + 1, true, false},
		{"permanent", PermanentUntil, true, false},
		{"cleared record", 0, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeStore()
			seedAccount(t, f, testUser, AccountRecord{BanUntil: tt.until, NativeBan: tt.native})
			// A game record in the same state must stay untouched.
			seedGame(t, f, "game-a", testUser, GameRecord{MuteUntil: PermanentUntil, BanUntil: at.Unix() - 1})
			gameBefore, _ := f.Get(Collection("game-a", RecordCollection), RecordKey, testUser)
			lifted, err := LiftIfExpired(ctx, f, testUser)
			if err != nil || lifted != tt.lifted {
				t.Fatalf("lifted = %v, err = %v", lifted, err)
			}
			again, err := LiftIfExpired(ctx, f, testUser)
			if err != nil || again {
				t.Fatalf("second lift = %v, err = %v", again, err)
			}
			want := 0
			if tt.lifted {
				want = 1
			}
			if f.Calls(methodUsersUnban) != want || f.Calls(nkfake.MethodMultiUpdate) != want {
				t.Fatalf("native/transaction calls = %d/%d, want %d", f.Calls(methodUsersUnban), f.Calls(nkfake.MethodMultiUpdate), want)
			}
			audits, events := f.Objects(AccountAuditCollection), f.Objects(AccountEventCollection)
			if len(audits) != want || len(events) != want {
				t.Fatalf("history = %d/%d, want %d", len(audits), len(events), want)
			}
			if gameAfter, _ := f.Get(Collection("game-a", RecordCollection), RecordKey, testUser); gameAfter != gameBefore {
				t.Fatal("lazy lift touched a game record")
			}
			if len(f.Objects(Collection("game-a", AuditCollection)))+len(f.Objects(Collection("game-a", EventCollection))) != 0 {
				t.Fatal("lazy lift wrote game history")
			}
			if !tt.lifted {
				return
			}
			var audit auditView
			var event Event
			if err := json.Unmarshal([]byte(audits[0].Value), &audit); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(events[0].Value), &event); err != nil {
				t.Fatal(err)
			}
			if audit.Action != ActionLiftExpired || audit.Scope != ScopeAccount || audit.Actor != "system" ||
				event.Kind != KindLift || event.What != "ban" || event.Scope != ScopeAccount || event.UserID != testUser {
				t.Fatalf("wrong expired-lift history: %+v / %+v", audit, event)
			}
			record, _, err := LoadAccountRecord(ctx, f, testUser)
			if err != nil || record.NativeBan || record.BanUntil != 0 || f.isNativeBanned(testUser) {
				t.Fatalf("wrong lifted record: %+v, %v", record, err)
			}
		})
	}
}

func TestLazyLiftConcurrent(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()
	seedAccount(t, f, testUser, AccountRecord{BanUntil: at.Unix(), NativeBan: true})
	var group sync.WaitGroup
	results := make(chan bool, 16)
	for i := 0; i < 16; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			lifted, err := LiftIfExpired(context.Background(), f, testUser)
			if err != nil {
				t.Error(err)
			}
			results <- lifted
		}()
	}
	group.Wait()
	close(results)
	count := 0
	for lifted := range results {
		if lifted {
			count++
		}
	}
	if count != 1 || f.Calls(methodUsersUnban) != 1 || f.Calls(nkfake.MethodMultiUpdate) != 1 {
		t.Fatalf("lift count = %d, unban %d, updates %d", count, f.Calls(methodUsersUnban), f.Calls(nkfake.MethodMultiUpdate))
	}
}

func TestCrossGameIsolation(t *testing.T) {
	coreClock(t)
	ctx := context.Background()
	for _, game := range []string{"", constants.DefaultGameID, "game-a"} {
		t.Run("game ban in "+game, func(t *testing.T) {
			f := newFakeStore()
			if err := Ban(ctx, f, game, testUser, "operator", "abuse", PermanentUntil, ScopeGame); err != nil {
				t.Fatal(err)
			}
			if err := Mute(ctx, f, game, testUser, "operator", "abuse", PermanentUntil); err != nil {
				t.Fatal(err)
			}
			status, err := GetStatus(ctx, f, game, testUser, now())
			if err != nil || !status.GameBanned || status.AccountBanned || !status.Muted {
				t.Fatalf("own game status = %+v, %v", status, err)
			}
			for _, other := range []string{"game-b", "game-c", constants.DefaultGameID} {
				if gameOrDefault(other) == gameOrDefault(game) {
					continue
				}
				status, err := GetStatus(ctx, f, other, testUser, now())
				if err != nil || status != (Status{}) {
					t.Fatalf("game %q sees the ban of %q: %+v, %v", other, game, status, err)
				}
			}
			if gameOrDefault(game) == constants.DefaultGameID {
				for _, name := range []string{RecordCollection, AuditCollection, EventCollection} {
					if len(f.Objects(name)) == 0 {
						t.Fatalf("default game did not use bare collection %q", name)
					}
				}
			} else if len(f.Objects(RecordCollection)) != 0 || len(f.Objects(Collection(game, RecordCollection))) == 0 {
				t.Fatal("named game did not use its scoped collection only")
			}
		})
	}
	t.Run("account ban in game x refuses game y", func(t *testing.T) {
		f := newFakeStore()
		if err := Ban(ctx, f, "game-x", testUser, "operator", "abuse", PermanentUntil, ScopeAccount); err != nil {
			t.Fatal(err)
		}
		for _, game := range []string{"game-x", "game-y", "", constants.DefaultGameID} {
			status, err := GetStatus(ctx, f, game, testUser, now())
			if err != nil || !status.Banned || !status.AccountBanned || status.GameBanned || status.Muted {
				t.Fatalf("game %q status = %+v, %v", game, status, err)
			}
			if banned, err := IsBanned(ctx, f, game, testUser); err != nil || !banned {
				t.Fatalf("IsBanned(%q) = %v, %v", game, banned, err)
			}
		}
		if len(f.Objects(Collection("game-x", RecordCollection))) != 0 || len(f.Objects(RecordCollection)) != 0 {
			t.Fatal("account ban wrote a game record")
		}
		other, err := GetStatus(ctx, f, "game-y", "user-2", now())
		if err != nil || other != (Status{}) {
			t.Fatalf("account ban leaked to another user: %+v, %v", other, err)
		}
	})
	t.Run("game ban in x does not refuse y", func(t *testing.T) {
		f := newFakeStore()
		if err := Ban(ctx, f, "game-x", testUser, "operator", "abuse", PermanentUntil, ScopeGame); err != nil {
			t.Fatal(err)
		}
		if banned, err := IsBanned(ctx, f, "game-y", testUser); err != nil || banned {
			t.Fatalf("game ban leaked to game y: %v, %v", banned, err)
		}
	})
}

func gameOrDefault(game string) string { return constants.GameOrDefault(game) }

func TestScopeNamesAreDistinct(t *testing.T) {
	if AccountRecordCollection != "account_moderation" || AccountAuditCollection != "account_moderation_audit" ||
		AccountEventCollection != "account_moderation_event" {
		t.Fatal("account collection names changed")
	}
	if RecordCollection != "moderation" || AuditCollection != "moderation_audit" || EventCollection != "moderation_event" {
		t.Fatal("game collection names changed")
	}
	accountNames := map[string]bool{AccountRecordCollection: true, AccountAuditCollection: true, AccountEventCollection: true}
	for _, game := range []string{"", constants.DefaultGameID, "game-a", "g2", "my-game"} {
		for _, name := range []string{RecordCollection, AuditCollection, EventCollection, ReportCollection} {
			if scoped := Collection(game, name); accountNames[scoped] {
				t.Fatalf("Scoped(%q, %q) = %q collides with an account name", game, name, scoped)
			}
		}
		for _, scope := range []string{ScopeGame, ScopeAccount} {
			names, err := namesFor(scope, game)
			if err != nil {
				t.Fatal(err)
			}
			if scope == ScopeAccount && (names.record != AccountRecordCollection || names.audit != AccountAuditCollection || names.event != AccountEventCollection) {
				t.Fatalf("account names for game %q went through scoping: %+v", game, names)
			}
			if scope == ScopeGame && accountNames[names.record] {
				t.Fatalf("game record name for %q collides: %q", game, names.record)
			}
		}
	}
}

func TestBanCompensation(t *testing.T) {
	coreClock(t)
	ctx := context.Background()
	storageFailure := errors.New("storage offline")
	tests := []struct {
		name          string
		nativeFails   bool
		rollbackFails bool
		existing      bool
	}{
		{"storage failure rolls back", false, false, false},
		{"rollback failure surfaced", false, true, false},
		{"native failure avoids storage", true, false, false},
		{"existing native ban retained", false, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeStore()
			if tt.existing {
				seedAccount(t, f, testUser, AccountRecord{BanUntil: PermanentUntil, NativeBan: true})
			}
			f.FailOn(nkfake.MethodMultiUpdate, storageFailure, 1)
			if tt.nativeFails {
				f.FailOn(methodUsersBan, errors.New("native unavailable"), 1)
			}
			rollbackFailure := errors.New("rollback unavailable")
			if tt.rollbackFails {
				f.FailOn(methodUsersUnban, rollbackFailure, 1)
			}
			err := Ban(ctx, f, "game-a", testUser, "operator", "abuse", PermanentUntil, ScopeAccount)
			if !errors.Is(err, ErrInternal) {
				t.Fatalf("error = %v", err)
			}
			if tt.rollbackFails && !errors.Is(err, rollbackFailure) {
				t.Fatal("rollback failure lost")
			}
			if !tt.nativeFails && !errors.Is(err, storageFailure) {
				t.Fatal("storage failure lost")
			}
			wantUnban := 1
			if tt.nativeFails || tt.existing {
				wantUnban = 0
			}
			if f.Calls(methodUsersUnban) != wantUnban {
				t.Fatalf("rollback calls = %d, want %d", f.Calls(methodUsersUnban), wantUnban)
			}
			if f.isNativeBanned(testUser) != (tt.rollbackFails || tt.existing) {
				t.Fatalf("native ban state = %v", f.isNativeBanned(testUser))
			}
			wantRecord := 0
			if tt.existing {
				wantRecord = 1
			}
			if len(f.Objects(AccountRecordCollection)) != wantRecord || len(f.Objects(AccountAuditCollection)) != 0 || len(f.Objects(AccountEventCollection)) != 0 {
				t.Fatal("failed transaction left partial storage")
			}
			if tt.nativeFails && f.Calls(nkfake.MethodMultiUpdate) != 0 {
				t.Fatal("storage attempted after native failure")
			}
		})
	}
}

func TestVersionConflict(t *testing.T) {
	coreClock(t)
	f := newFakeStore()
	seedGame(t, f, "game-a", testUser, GameRecord{})
	var once sync.Once
	f.OnCall = func(method string) {
		if method == nkfake.MethodMultiUpdate {
			once.Do(func() { seedGame(t, f, "game-a", testUser, GameRecord{Reason: "concurrent update"}) })
		}
	}
	err := Mute(context.Background(), f, "game-a", testUser, "operator", "abuse", PermanentUntil)
	if !errors.Is(err, ErrAborted) || !errors.Is(err, runtime.ErrStorageRejectedVersion) {
		t.Fatalf("error = %v", err)
	}
	if f.Calls(nkfake.MethodMultiUpdate) != 1 || f.Calls(nkfake.MethodStorageRead) != 1 {
		t.Fatal("conflict retried unexpectedly")
	}
	if len(f.Objects(Collection("game-a", AuditCollection))) != 0 || len(f.Objects(Collection("game-a", EventCollection))) != 0 {
		t.Fatal("conflict left partial history")
	}
}

func TestNativeLiftFailure(t *testing.T) {
	at := coreClock(t)
	tests := []struct {
		name             string
		lazy             bool
		transactionFails bool
	}{
		{"explicit native refusal", false, false},
		{"lazy native refusal", true, false},
		{"explicit storage failure restores native ban", false, true},
		{"lazy storage failure restores native ban", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			f := newFakeStore()
			initial := AccountRecord{BanUntil: at.Unix() - 1, NativeBan: true}
			seedAccount(t, f, testUser, initial)
			failure := errors.New("unavailable")
			if tt.transactionFails {
				f.FailOn(nkfake.MethodMultiUpdate, failure, 1)
			} else {
				f.FailOn(methodUsersUnban, failure, 1)
			}
			var err error
			if tt.lazy {
				_, err = LiftIfExpired(ctx, f, testUser)
			} else {
				_, err = Lift(ctx, f, "game-a", testUser, "operator", "appeal", ScopeAccount, "ban")
			}
			if !errors.Is(err, failure) || !f.isNativeBanned(testUser) {
				t.Fatalf("error = %v, native = %v", err, f.isNativeBanned(testUser))
			}
			record, _, readErr := LoadAccountRecord(ctx, f, testUser)
			if readErr != nil || *record != initial {
				t.Fatalf("record changed: %+v, %v", record, readErr)
			}
			if len(f.Objects(AccountAuditCollection)) != 0 || len(f.Objects(AccountEventCollection)) != 0 {
				t.Fatal("failed lift left history")
			}
		})
	}
}
