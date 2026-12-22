package matchmaking

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/social"
	"github.com/heroiclabs/nakama-common/runtime"
)

func TestStripMatchPrefix(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		want   string
		wantOK bool
	}{
		{name: "match id", in: "m:0123abcd", want: "0123abcd", wantOK: true},
		{name: "full length id", in: "m:" + strings.Repeat("ab", 16), want: strings.Repeat("ab", 16), wantOK: true},
		{name: "bare prefix", in: "m:"},
		{name: "storage party id", in: "0123456789abcdef0123456789abcdef"},
		{name: "empty", in: ""},
		{name: "upper case prefix", in: "M:abc"},
		{name: "prefix not at start", in: "xm:abc"},
		{name: "no colon", in: "mabc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := StripMatchPrefix(tt.in)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("StripMatchPrefix(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestNewMatchID(t *testing.T) {
	hex32 := regexp.MustCompile(`^[0-9a-f]{32}$`)
	seen := make(map[string]bool)
	for i := 0; i < 64; i++ {
		id, err := newMatchID()
		if err != nil {
			t.Fatalf("newMatchID error = %v", err)
		}
		if !hex32.MatchString(id) {
			t.Fatalf("newMatchID = %q, want 32 lower-case hex characters", id)
		}
		if seen[id] {
			t.Fatalf("newMatchID repeated %q", id)
		}
		seen[id] = true
		if stripped, ok := StripMatchPrefix(MatchPartyPrefix + id); !ok || stripped != id {
			t.Fatalf("StripMatchPrefix does not round-trip %q", id)
		}
	}
}

func TestMemStoreVersionSemantics(t *testing.T) {
	ctx := context.Background()

	write := func(version string) *runtime.StorageWrite {
		return &runtime.StorageWrite{Collection: "c", Key: "k", UserID: "u", Value: `{"n":1}`, Version: version}
	}
	del := func(version string) *runtime.StorageDelete {
		return &runtime.StorageDelete{Collection: "c", Key: "k", UserID: "u", Version: version}
	}

	t.Run("create only", func(t *testing.T) {
		s := newMemStore()
		if _, err := s.StorageWrite(ctx, []*runtime.StorageWrite{write("*")}); err != nil {
			t.Fatalf("first create-only write error = %v", err)
		}
		if _, err := s.StorageWrite(ctx, []*runtime.StorageWrite{write("*")}); !errors.Is(err, errVersionConflict) {
			t.Fatalf("second create-only write error = %v, want version conflict", err)
		}
	})

	t.Run("exact version", func(t *testing.T) {
		s := newMemStore()
		v1 := s.put("c", "k", "u", `{}`)
		if _, err := s.StorageWrite(ctx, []*runtime.StorageWrite{write("stale")}); !errors.Is(err, errVersionConflict) {
			t.Fatalf("stale-version write error = %v, want version conflict", err)
		}
		acks, err := s.StorageWrite(ctx, []*runtime.StorageWrite{write(v1)})
		if err != nil {
			t.Fatalf("exact-version write error = %v", err)
		}
		if len(acks) != 1 || acks[0].GetVersion() == v1 || acks[0].GetVersion() == "" {
			t.Fatalf("write ack version = %v, want a new version", acks)
		}
		if _, err := s.StorageWrite(ctx, []*runtime.StorageWrite{write(v1)}); !errors.Is(err, errVersionConflict) {
			t.Fatalf("re-using the old version error = %v, want version conflict", err)
		}
	})

	t.Run("exact version on a missing object", func(t *testing.T) {
		s := newMemStore()
		if _, err := s.StorageWrite(ctx, []*runtime.StorageWrite{write("v1")}); !errors.Is(err, errVersionConflict) {
			t.Fatalf("write error = %v, want version conflict", err)
		}
	})

	t.Run("upsert", func(t *testing.T) {
		s := newMemStore()
		for i := 0; i < 2; i++ {
			if _, err := s.StorageWrite(ctx, []*runtime.StorageWrite{write("")}); err != nil {
				t.Fatalf("unconditional write %d error = %v", i, err)
			}
		}
		if s.count() != 1 {
			t.Errorf("store holds %d objects, want 1", s.count())
		}
	})

	t.Run("delete versions", func(t *testing.T) {
		s := newMemStore()
		v1 := s.put("c", "k", "u", `{}`)
		if err := s.StorageDelete(ctx, []*runtime.StorageDelete{del("stale")}); !errors.Is(err, errVersionConflict) {
			t.Fatalf("stale-version delete error = %v, want version conflict", err)
		}
		if err := s.StorageDelete(ctx, []*runtime.StorageDelete{del(v1)}); err != nil {
			t.Fatalf("exact-version delete error = %v", err)
		}
		if _, ok := s.get("c", "k", "u"); ok {
			t.Error("object still present after delete")
		}
		if err := s.StorageDelete(ctx, []*runtime.StorageDelete{del("")}); err != nil {
			t.Errorf("unconditional delete of a missing object error = %v, want nil", err)
		}
	})

	t.Run("multi update is all or nothing", func(t *testing.T) {
		s := newMemStore()
		s.put("c", "existing", "u", `{}`)
		writes := []*runtime.StorageWrite{
			{Collection: "c", Key: "new", UserID: "u", Value: `{}`, Version: "*"},
			{Collection: "c", Key: "existing", UserID: "u", Value: `{}`, Version: "*"}, // conflicts
		}
		if _, _, err := s.MultiUpdate(ctx, nil, writes, nil, nil, false); !errors.Is(err, errVersionConflict) {
			t.Fatalf("MultiUpdate error = %v, want version conflict", err)
		}
		if _, ok := s.get("c", "new", "u"); ok {
			t.Error("a write was applied although another check failed")
		}

		// A delete whose check fails also blocks the writes.
		s2 := newMemStore()
		_, _, err := s2.MultiUpdate(ctx, nil,
			[]*runtime.StorageWrite{{Collection: "c", Key: "a", UserID: "u", Value: `{}`}},
			[]*runtime.StorageDelete{{Collection: "c", Key: "gone", UserID: "u", Version: "v9"}},
			nil, false)
		if !errors.Is(err, errVersionConflict) {
			t.Fatalf("MultiUpdate error = %v, want version conflict", err)
		}
		if s2.count() != 0 {
			t.Error("a write was applied although the delete check failed")
		}
	})

	t.Run("key includes collection, key and user", func(t *testing.T) {
		s := newMemStore()
		s.put("c", "k", "u1", `{"who":"u1"}`)
		s.put("c", "k", "u2", `{"who":"u2"}`)
		s.put("c2", "k", "u1", `{"who":"c2"}`)
		s.put("c", "k2", "u1", `{"who":"k2"}`)
		if s.count() != 4 {
			t.Fatalf("store holds %d objects, want 4", s.count())
		}
		if r, _ := s.get("c", "k", "u2"); r == nil || r.value != `{"who":"u2"}` {
			t.Errorf("get(c,k,u2) = %v", r)
		}
	})

	t.Run("failure injection", func(t *testing.T) {
		s := newMemStore()
		s.readErr = errStorage
		if _, err := s.StorageRead(ctx, []*runtime.StorageRead{{Collection: "c", Key: "k"}}); !errors.Is(err, errStorage) {
			t.Errorf("StorageRead error = %v, want errStorage", err)
		}
		s.writeErr = errStorage
		if _, err := s.StorageWrite(ctx, []*runtime.StorageWrite{write("")}); !errors.Is(err, errStorage) {
			t.Errorf("StorageWrite error = %v, want errStorage", err)
		}
		if err := s.StorageDelete(ctx, []*runtime.StorageDelete{del("")}); !errors.Is(err, errStorage) {
			t.Errorf("StorageDelete error = %v, want errStorage", err)
		}
		if _, _, err := s.MultiUpdate(ctx, nil, []*runtime.StorageWrite{write("")}, nil, nil, false); !errors.Is(err, errStorage) {
			t.Errorf("MultiUpdate error = %v, want errStorage", err)
		}
		s.notifyErr = errStorage
		if err := s.NotificationsSend(ctx, []*runtime.NotificationSend{{UserID: "u"}}); !errors.Is(err, errStorage) {
			t.Errorf("NotificationsSend error = %v, want errStorage", err)
		}
		if s.count() != 0 || len(s.notifications()) != 0 {
			t.Error("an injected failure still changed the store")
		}
	})

	t.Run("concurrent create-only has one winner", func(t *testing.T) {
		s := newMemStore()
		const racers = 16
		var wg sync.WaitGroup
		var mu sync.Mutex
		wins := 0
		for i := 0; i < racers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := s.StorageWrite(ctx, []*runtime.StorageWrite{write("*")}); err == nil {
					mu.Lock()
					wins++
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		if wins != 1 {
			t.Errorf("%d create-only writes won, want 1", wins)
		}
	})
}

func TestTicketRecordRoundTrip(t *testing.T) {
	ctx := context.Background()
	rec := &TicketRecord{
		Ticket: "t1", UserID: "u1", Content: "dungeon_01", PartyID: "p1", PartyVersion: "v7",
		PartySize: 3, CreatedAt: 100, ExpiresAt: 400,
	}

	tests := []struct {
		name string
		game string
		coll string
	}{
		{name: "default game keeps the bare collection", game: "cuvara", coll: "mm_ticket"},
		{name: "other game is prefixed", game: "zeta", coll: "zeta.mm_ticket"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newMemStore()

			got, version, err := readTicket(ctx, s, tt.game, "u1")
			if err != nil || got != nil || version != "" {
				t.Fatalf("readTicket on an empty store = %v, %q, %v; want nil, empty, nil", got, version, err)
			}

			w := ticketWrite(tt.game, rec, "*")
			if w.Collection != tt.coll || w.Key != TicketKey || w.UserID != "u1" {
				t.Errorf("ticketWrite location = %s/%s/%s, want %s/%s/u1", w.Collection, w.Key, w.UserID, tt.coll, TicketKey)
			}
			if w.PermissionRead != 0 || w.PermissionWrite != 0 {
				t.Errorf("ticketWrite permissions = %d/%d, want 0/0", w.PermissionRead, w.PermissionWrite)
			}
			if _, err := s.StorageWrite(ctx, []*runtime.StorageWrite{w}); err != nil {
				t.Fatalf("write error = %v", err)
			}
			stored, ok := s.get(tt.coll, TicketKey, "u1")
			if !ok || stored.permissionRead != 0 || stored.permissionWrite != 0 {
				t.Fatalf("stored ticket = %+v, %v; want present with permissions 0/0", stored, ok)
			}

			got, version, err = readTicket(ctx, s, tt.game, "u1")
			if err != nil || version == "" {
				t.Fatalf("readTicket = %v, %q, %v", got, version, err)
			}
			if !reflect.DeepEqual(got, rec) {
				t.Errorf("readTicket = %+v, want %+v", got, rec)
			}

			// A different user and a different game see nothing.
			if other, _, _ := readTicket(ctx, s, tt.game, "u2"); other != nil {
				t.Error("another user read the ticket")
			}
			otherGame := "cuvara"
			if tt.game == "cuvara" {
				otherGame = "zeta"
			}
			if other, _, _ := readTicket(ctx, s, otherGame, "u1"); other != nil {
				t.Error("another game read the ticket")
			}

			// A requeue is an unconditional overwrite and the version moves on.
			requeued := *rec
			requeued.Ticket = "t2"
			if _, err := s.StorageWrite(ctx, []*runtime.StorageWrite{ticketWrite(tt.game, &requeued, "")}); err != nil {
				t.Fatalf("requeue write error = %v", err)
			}
			got, version2, _ := readTicket(ctx, s, tt.game, "u1")
			if got == nil || got.Ticket != "t2" || version2 == version {
				t.Errorf("after requeue ticket=%v version=%q (was %q)", got, version2, version)
			}

			// Delete with the old version conflicts, with the new one succeeds.
			d := ticketDelete(tt.game, "u1", version)
			if d.Collection != tt.coll || d.Key != TicketKey || d.UserID != "u1" || d.Version != version {
				t.Errorf("ticketDelete = %+v", d)
			}
			if err := s.StorageDelete(ctx, []*runtime.StorageDelete{d}); !errors.Is(err, errVersionConflict) {
				t.Errorf("delete at the stale version error = %v, want version conflict", err)
			}
			if err := s.StorageDelete(ctx, []*runtime.StorageDelete{ticketDelete(tt.game, "u1", version2)}); err != nil {
				t.Errorf("delete at the current version error = %v", err)
			}
			if gone, _, _ := readTicket(ctx, s, tt.game, "u1"); gone != nil {
				t.Error("ticket still readable after delete")
			}
		})
	}

	t.Run("json uses snake_case", func(t *testing.T) {
		var m map[string]interface{}
		raw, _ := json.Marshal(rec)
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"ticket", "user_id", "content", "party_id", "party_version", "party_size", "created_at", "expires_at"} {
			if _, ok := m[k]; !ok {
				t.Errorf("ticket JSON has no %q key: %s", k, raw)
			}
		}
	})
}

func TestReadTicketErrors(t *testing.T) {
	ctx := context.Background()

	s := newMemStore()
	s.readErr = errStorage
	if _, _, err := readTicket(ctx, s, "cuvara", "u1"); !errors.Is(err, errStorage) {
		t.Errorf("readTicket error = %v, want errStorage", err)
	}

	s = newMemStore()
	s.put("mm_ticket", TicketKey, "u1", "{not json")
	if _, _, err := readTicket(ctx, s, "cuvara", "u1"); err == nil || !strings.Contains(err.Error(), "corrupt ticket") {
		t.Errorf("readTicket on a corrupt record error = %v, want a corrupt-record error", err)
	}
}

func TestReadPartyVersioned(t *testing.T) {
	ctx := context.Background()
	party := &social.Party{ID: "p1", LeaderID: "u1", Members: []string{"u1", "u2"}, CreatedAt: 1, UpdatedAt: 2}

	s := newMemStore()
	if got, v, err := readPartyVersioned(ctx, s, "cuvara", "p1"); err != nil || got != nil || v != "" {
		t.Fatalf("readPartyVersioned on an empty store = %v, %q, %v; want nil, empty, nil", got, v, err)
	}

	v1 := seedParty(t, s, "cuvara", party)
	got, version, err := readPartyVersioned(ctx, s, "cuvara", "p1")
	if err != nil {
		t.Fatalf("readPartyVersioned error = %v", err)
	}
	if version != v1 || !reflect.DeepEqual(got, party) {
		t.Errorf("readPartyVersioned = %+v, %q; want %+v, %q", got, version, party, v1)
	}

	// The same record that social.GetParty reads.
	viaSocial, err := social.GetParty(ctx, s, "cuvara", "p1")
	if err != nil || !reflect.DeepEqual(viaSocial, party) {
		t.Errorf("social.GetParty = %+v, %v; want %+v", viaSocial, err, party)
	}

	// A new write moves the version.
	updated := *party
	updated.Members = []string{"u1", "u2", "u3"}
	v2 := seedParty(t, s, "cuvara", &updated)
	if _, version, _ = readPartyVersioned(ctx, s, "cuvara", "p1"); version != v2 || v2 == v1 {
		t.Errorf("version after update = %q, want %q (was %q)", version, v2, v1)
	}

	// Scoped by game: the party of the default game is invisible to another game.
	if other, _, _ := readPartyVersioned(ctx, s, "zeta", "p1"); other != nil {
		t.Error("another game read the party")
	}
	seedParty(t, s, "zeta", &social.Party{ID: "p1", LeaderID: "x", Members: []string{"x"}})
	if other, _, _ := readPartyVersioned(ctx, s, "zeta", "p1"); other == nil || other.LeaderID != "x" {
		t.Errorf("other-game party = %+v, want the party seeded for that game", other)
	}
	if _, ok := s.get("zeta."+social.PartyCollection, "p1", ""); !ok {
		t.Error("other-game party is not stored under the prefixed collection")
	}

	s.put("party", "bad", "", "{not json")
	if _, _, err := readPartyVersioned(ctx, s, "cuvara", "bad"); err == nil || !strings.Contains(err.Error(), "corrupt party") {
		t.Errorf("corrupt party error = %v", err)
	}
	s.readErr = errStorage
	if _, _, err := readPartyVersioned(ctx, s, "cuvara", "p1"); !errors.Is(err, errStorage) {
		t.Errorf("read failure error = %v, want errStorage", err)
	}
}

func TestMatchRecord(t *testing.T) {
	ctx := context.Background()
	m := &Match{
		ID: "abc123", GameID: "zeta", Content: "dungeon_01",
		Members: []string{"u1", "u2", "u3"}, Tickets: []string{"t1", "t2"},
		CreatedAt: 100, ExpiresAt: 220,
	}

	s := newMemStore()
	if got, v, err := readMatch(ctx, s, "zeta", "abc123"); err != nil || got != nil || v != "" {
		t.Fatalf("readMatch on an empty store = %v, %q, %v; want nil, empty, nil", got, v, err)
	}

	w := matchWrite("zeta", m)
	if w.Collection != "zeta.match" || w.Key != "abc123" || w.UserID != "" {
		t.Errorf("matchWrite location = %s/%s/%q, want zeta.match/abc123/system", w.Collection, w.Key, w.UserID)
	}
	if w.PermissionRead != 0 || w.PermissionWrite != 0 || w.Version != "*" {
		t.Errorf("matchWrite perms/version = %d/%d/%q, want 0/0/*", w.PermissionRead, w.PermissionWrite, w.Version)
	}
	if _, err := s.StorageWrite(ctx, []*runtime.StorageWrite{w}); err != nil {
		t.Fatalf("write error = %v", err)
	}
	if _, err := s.StorageWrite(ctx, []*runtime.StorageWrite{matchWrite("zeta", m)}); !errors.Is(err, errVersionConflict) {
		t.Errorf("second create-only write error = %v, want version conflict", err)
	}

	got, version, err := readMatch(ctx, s, "zeta", "abc123")
	if err != nil || version == "" || !reflect.DeepEqual(got, m) {
		t.Fatalf("readMatch = %+v, %q, %v; want %+v", got, version, err, m)
	}
	// Scoped by game: the default game does not see it.
	if other, _, _ := readMatch(ctx, s, "cuvara", "abc123"); other != nil {
		t.Error("another game read the match")
	}

	s.put("match", "bad", "", "{not json")
	if _, _, err := readMatch(ctx, s, "cuvara", "bad"); err == nil || !strings.Contains(err.Error(), "corrupt match") {
		t.Errorf("corrupt match error = %v", err)
	}
	s.readErr = errStorage
	if _, _, err := readMatch(ctx, s, "zeta", "abc123"); !errors.Is(err, errStorage) {
		t.Errorf("read failure error = %v, want errStorage", err)
	}

	var keys map[string]interface{}
	raw, _ := json.Marshal(m)
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "game_id", "content", "members", "tickets", "created_at", "expires_at"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("match JSON has no %q key: %s", k, raw)
		}
	}
}

func TestNotify(t *testing.T) {
	ctx := context.Background()

	t.Run("one notification per user", func(t *testing.T) {
		s := newMemStore()
		err := notify(ctx, s, "zeta", KindMatchFound, NotificationCodeMatchFound,
			[]string{"u1", "", "u2"}, map[string]interface{}{"match_id": "abc", "game": "forged", "kind": "forged"})
		if err != nil {
			t.Fatalf("notify error = %v", err)
		}
		sent := s.notifications()
		if len(sent) != 2 {
			t.Fatalf("sent %d notifications, want 2 (empty user id skipped)", len(sent))
		}
		for i, wantUser := range []string{"u1", "u2"} {
			n := sent[i]
			if n.UserID != wantUser || n.Code != 3701 || n.Subject != KindMatchFound || n.Persistent {
				t.Errorf("notification %d = %+v", i, n)
			}
			want := map[string]interface{}{"game": "zeta", "kind": KindMatchFound, "match_id": "abc"}
			if !reflect.DeepEqual(n.Content, want) {
				t.Errorf("notification %d content = %v, want %v", i, n.Content, want)
			}
		}
	})

	t.Run("content maps are not shared", func(t *testing.T) {
		s := newMemStore()
		extra := map[string]interface{}{"x": 1}
		if err := notify(ctx, s, "cuvara", KindMatchCancelled, NotificationCodeMatchCancelled, []string{"u1", "u2"}, extra); err != nil {
			t.Fatalf("notify error = %v", err)
		}
		if len(extra) != 1 {
			t.Errorf("notify changed the caller's extra map: %v", extra)
		}
		sent := s.notifications()
		sent[0].Content["x"] = 2
		if sent[1].Content["x"] != 1 {
			t.Error("two notifications share one content map")
		}
	})

	t.Run("nil extra and no users", func(t *testing.T) {
		s := newMemStore()
		if err := notify(ctx, s, "cuvara", KindMatchmakerTimeout, NotificationCodeMatchmakerTimeout, nil, nil); err != nil {
			t.Fatalf("notify error = %v", err)
		}
		if err := notify(ctx, s, "cuvara", KindMatchmakerTimeout, NotificationCodeMatchmakerTimeout, []string{""}, nil); err != nil {
			t.Fatalf("notify error = %v", err)
		}
		if len(s.notifications()) != 0 {
			t.Error("notify sent a notification to nobody")
		}
		if err := notify(ctx, s, "cuvara", KindMatchmakerTimeout, NotificationCodeMatchmakerTimeout, []string{"u1"}, nil); err != nil {
			t.Fatalf("notify error = %v", err)
		}
		want := map[string]interface{}{"game": "cuvara", "kind": KindMatchmakerTimeout}
		if got := s.notifications(); len(got) != 1 || !reflect.DeepEqual(got[0].Content, want) || got[0].Code != 3702 {
			t.Errorf("notifications = %+v, want one with content %v and code 3702", got, want)
		}
	})

	t.Run("send failure is wrapped", func(t *testing.T) {
		s := newMemStore()
		s.notifyErr = errStorage
		err := notify(ctx, s, "cuvara", KindMatchFound, NotificationCodeMatchFound, []string{"u1"}, nil)
		if !errors.Is(err, errStorage) {
			t.Errorf("notify error = %v, want it to wrap errStorage", err)
		}
	})
}

func TestNotificationCodesAndKinds(t *testing.T) {
	if NotificationCodeMatchFound != 3701 || NotificationCodeMatchmakerTimeout != 3702 || NotificationCodeMatchCancelled != 3703 {
		t.Error("notification codes changed from 3701/3702/3703")
	}
	if KindMatchFound != "match_found" || KindMatchmakerTimeout != "matchmaker_timeout" || KindMatchCancelled != "match_cancelled" {
		t.Error("notification kinds changed")
	}
}

func TestContextHelpers(t *testing.T) {
	ctx := sessionCtx("u1", "zeta")
	if got, _ := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string); got != "u1" {
		t.Errorf("session user id = %q", got)
	}
	if got, _ := ctx.Value(runtime.RUNTIME_CTX_SESSION_ID).(string); got == "" {
		t.Error("session id is empty")
	}
	if vars, _ := ctx.Value(runtime.RUNTIME_CTX_VARS).(map[string]string); vars["game"] != "zeta" {
		t.Errorf("session vars = %v", vars)
	}

	srv := serverCtx(nil)
	if got, _ := srv.Value(runtime.RUNTIME_CTX_USER_ID).(string); got != "" {
		t.Errorf("server context carries user id %q", got)
	}
	if env, _ := srv.Value(runtime.RUNTIME_CTX_ENV).(map[string]string); env["GAMES"] != "cuvara,zeta" {
		t.Errorf("server env = %v", env)
	}
	custom := map[string]string{"GAMES": "cuvara"}
	if env, _ := serverCtx(custom).Value(runtime.RUNTIME_CTX_ENV).(map[string]string); env["GAMES"] != "cuvara" {
		t.Errorf("custom server env = %v", env)
	}
}

func TestFakeEntry(t *testing.T) {
	e := newFakeEntry("u1", "t1", 42, map[string]interface{}{PropGame: "cuvara", PropPartySize: float64(3)})
	if e.GetPresence().GetUserId() != "u1" || e.GetTicket() != "t1" || e.GetCreateTime() != 42 || e.GetPartyId() != "" {
		t.Errorf("entry = %+v", e)
	}
	if e.GetProperties()[PropPartySize] != float64(3) || e.GetProperties()[PropGame] != "cuvara" {
		t.Errorf("properties = %v", e.GetProperties())
	}
}
