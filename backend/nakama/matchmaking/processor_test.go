package matchmaking

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/social"
	"github.com/heroiclabs/nakama-common/runtime"
)

// procHooks configures two games and three pieces of content in the default
// game: dungeon 2..4, squad 4..4, duo 2..2.
func procHooks() *Hooks {
	return NewHooks(Config{
		Contents: map[string]map[string]Content{
			"cuvara": {
				"dungeon": {MinPlayers: 2, MaxPlayers: 4},
				"squad":   {MinPlayers: 4, MaxPlayers: 4},
				"duo":     {MinPlayers: 2, MaxPlayers: 2},
			},
			"zeta": {
				"dungeon": {MinPlayers: 2, MaxPlayers: 4},
			},
		},
		Now: fixedNow,
	})
}

// procSpec describes one queued ticket. Empty game is "cuvara", empty content
// is "dungeon", empty ticket is "t-<user>".
type procSpec struct {
	user      string
	size      int
	created   int64
	party     bool // the user leads a stored party of size members
	game      string
	content   string
	ticket    string
	recTicket string // ticket id stored in the record, when it differs from the entry's
	expiresAt int64  // 0 means 300 s after fixedNow
}

// procAdd seeds the party (when any) and the ticket record of a spec and
// returns the matchmaker entry that goes with them.
func procAdd(t *testing.T, store *memStore, s procSpec) *fakeEntry {
	t.Helper()
	if s.game == "" {
		s.game = "cuvara"
	}
	if s.content == "" {
		s.content = "dungeon"
	}
	if s.ticket == "" {
		s.ticket = "t-" + s.user
	}
	if s.recTicket == "" {
		s.recTicket = s.ticket
	}
	if s.expiresAt == 0 {
		s.expiresAt = fixedNow().Unix() + 300
	}
	partyID, partyVersion := "", ""
	if s.party {
		partyID = "p-" + s.user
		members := []string{s.user}
		for i := 1; i < s.size; i++ {
			members = append(members, fmt.Sprintf("%s-m%d", s.user, i))
		}
		partyVersion = seedParty(t, store, s.game, &social.Party{ID: partyID, LeaderID: s.user, Members: members})
	}
	rec := TicketRecord{
		Ticket: s.recTicket, UserID: s.user, Content: s.content,
		PartyID: partyID, PartyVersion: partyVersion, PartySize: s.size,
		CreatedAt: s.created, ExpiresAt: s.expiresAt,
	}
	value, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("marshal ticket: %v", err)
	}
	store.put(gamectx.Scoped(s.game, TicketCollection), TicketKey, s.user, string(value))
	return newFakeEntry(s.user, s.ticket, s.created, map[string]interface{}{
		PropGame:         s.game,
		PropContent:      s.content,
		PropPartySize:    float64(s.size),
		PropPartyID:      partyID,
		PropPartyVersion: partyVersion,
	})
}

func procRun(h *Hooks, store *memStore, entries ...*fakeEntry) [][]runtime.MatchmakerEntry {
	in := make([]runtime.MatchmakerEntry, len(entries))
	for i, e := range entries {
		in[i] = e
	}
	return h.Process(context.Background(), noopLogger{}, nil, newFakeNK(store), in)
}

// procOrdered returns the user ids of every match in match order.
func procOrdered(matches [][]runtime.MatchmakerEntry) [][]string {
	var out [][]string
	for _, m := range matches {
		users := make([]string, len(m))
		for i, e := range m {
			users[i] = e.GetPresence().GetUserId()
		}
		out = append(out, users)
	}
	return out
}

// procNormal is procOrdered with every match and the match list sorted.
func procNormal(matches [][]runtime.MatchmakerEntry) [][]string {
	out := procOrdered(matches)
	for _, m := range out {
		sort.Strings(m)
	}
	sort.Slice(out, func(i, j int) bool { return strings.Join(out[i], ",") < strings.Join(out[j], ",") })
	return out
}

func TestProcessPacking(t *testing.T) {
	tests := []struct {
		name  string
		specs []procSpec
		want  [][]string
	}{
		{
			name:  "two solos with min 2",
			specs: []procSpec{{user: "a", size: 1, created: 1, content: "duo"}, {user: "b", size: 1, created: 2, content: "duo"}},
			want:  [][]string{{"a", "b"}},
		},
		{
			name:  "party of 3 plus a solo fills max 4",
			specs: []procSpec{{user: "a", size: 3, created: 1, party: true}, {user: "b", size: 1, created: 2}},
			want:  [][]string{{"a", "b"}},
		},
		{
			name: "min equals max 4 with sizes 1 2 3 picks 1 and 3",
			specs: []procSpec{
				{user: "a", size: 1, created: 1, content: "squad"},
				{user: "b", size: 2, created: 2, content: "squad", party: true},
				{user: "c", size: 3, created: 3, content: "squad", party: true},
			},
			want: [][]string{{"a", "c"}},
		},
		{
			name:  "a lone entry stays unmatched",
			specs: []procSpec{{user: "a", size: 1, created: 1}},
			want:  nil,
		},
		{
			name: "parties are never split",
			specs: []procSpec{
				{user: "a", size: 3, created: 1, party: true},
				{user: "b", size: 2, created: 2, party: true},
			},
			want: nil,
		},
		{
			name: "two parties of 2 fill a squad",
			specs: []procSpec{
				{user: "a", size: 2, created: 1, content: "squad", party: true},
				{user: "b", size: 2, created: 2, content: "squad", party: true},
			},
			want: [][]string{{"a", "b"}},
		},
		{
			name: "an anchor with no fit stays in the pool and the next anchor matches",
			specs: []procSpec{
				{user: "a", size: 2, created: 1, content: "squad", party: true},
				{user: "b", size: 3, created: 2, content: "squad", party: true},
				{user: "c", size: 3, created: 3, content: "squad", party: true},
				{user: "d", size: 1, created: 4, content: "squad"},
			},
			want: [][]string{{"b", "d"}},
		},
		{
			name: "five solos make one match of four and leave the newest",
			specs: []procSpec{
				{user: "a", size: 1, created: 1}, {user: "b", size: 1, created: 2}, {user: "c", size: 1, created: 3},
				{user: "d", size: 1, created: 4}, {user: "e", size: 1, created: 5},
			},
			want: [][]string{{"a", "b", "c", "d"}},
		},
		{
			name: "eight solos make two matches",
			specs: []procSpec{
				{user: "a", size: 1, created: 1}, {user: "b", size: 1, created: 2}, {user: "c", size: 1, created: 3},
				{user: "d", size: 1, created: 4}, {user: "e", size: 1, created: 5}, {user: "f", size: 1, created: 6},
				{user: "g", size: 1, created: 7}, {user: "h", size: 1, created: 8},
			},
			want: [][]string{{"a", "b", "c", "d"}, {"e", "f", "g", "h"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newMemStore()
			var entries []*fakeEntry
			for _, s := range tt.specs {
				entries = append(entries, procAdd(t, store, s))
			}
			got := procNormal(procRun(procHooks(), store, entries...))
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("matches = %v, want %v", got, tt.want)
			}
			if n := len(store.notifications()); n != 0 {
				t.Fatalf("%d notifications sent, want 0", n)
			}
		})
	}
}

func TestProcessOldestFirst(t *testing.T) {
	store := newMemStore()
	// Input order is the reverse of age order, with one tie broken by ticket id.
	entries := []*fakeEntry{
		procAdd(t, store, procSpec{user: "e", size: 1, created: 50}),
		procAdd(t, store, procSpec{user: "d", size: 1, created: 40, ticket: "t-d2"}),
		procAdd(t, store, procSpec{user: "c", size: 1, created: 40, ticket: "t-d1"}),
		procAdd(t, store, procSpec{user: "b", size: 1, created: 20}),
		procAdd(t, store, procSpec{user: "a", size: 1, created: 10}),
	}
	got := procOrdered(procRun(procHooks(), store, entries...))
	want := [][]string{{"a", "b", "c", "d"}} // anchor first, then by age; e is the newest and waits
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("matches = %v, want %v", got, want)
	}
}

func TestProcessCrossGameAndContentNeverMix(t *testing.T) {
	store := newMemStore()
	h := procHooks()
	entries := []*fakeEntry{
		procAdd(t, store, procSpec{user: "a", size: 1, created: 1, game: "cuvara"}),
		procAdd(t, store, procSpec{user: "b", size: 1, created: 2, game: "zeta"}),
		procAdd(t, store, procSpec{user: "c", size: 1, created: 3, game: "cuvara", content: "duo"}),
	}
	if got := procNormal(procRun(h, store, entries...)); got != nil {
		t.Fatalf("matches = %v, want none: three entries sit in three different pools", got)
	}

	entries = append(entries, procAdd(t, store, procSpec{user: "d", size: 1, created: 4, game: "zeta"}))
	got := procNormal(procRun(h, store, entries...))
	if want := [][]string{{"b", "d"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("matches = %v, want %v", got, want)
	}
}

func TestProcessExpiredTicketTimesOut(t *testing.T) {
	now := fixedNow().Unix()
	for _, game := range []string{"cuvara", "zeta"} {
		for name, expiresAt := range map[string]int64{"past": now - 1, "exactly now": now} {
			t.Run(game+"/"+name, func(t *testing.T) {
				store := newMemStore()
				expired := procAdd(t, store, procSpec{user: "u1", size: 1, created: 1, game: game, expiresAt: expiresAt})
				live := procAdd(t, store, procSpec{user: "u2", size: 1, created: 2, game: game})

				if got := procNormal(procRun(procHooks(), store, expired, live)); got != nil {
					t.Fatalf("matches = %v, want none: the expired ticket must not match", got)
				}
				ticketColl := gamectx.Scoped(game, TicketCollection)
				if _, ok := store.get(ticketColl, TicketKey, "u1"); ok {
					t.Fatal("expired ticket record still stored")
				}
				if _, ok := store.get(ticketColl, TicketKey, "u2"); !ok {
					t.Fatal("live ticket record was deleted")
				}
				notes := store.notifications()
				if len(notes) != 1 {
					t.Fatalf("%d notifications, want 1", len(notes))
				}
				n := notes[0]
				if n.UserID != "u1" || n.Code != NotificationCodeMatchmakerTimeout || n.Subject != KindMatchmakerTimeout || n.Persistent {
					t.Fatalf("notification = %+v", n)
				}
				wantContent := map[string]interface{}{
					"game": game, "kind": KindMatchmakerTimeout, "ticket": "t-u1", "reason": "expired",
				}
				if !reflect.DeepEqual(n.Content, wantContent) {
					t.Fatalf("content = %v, want %v", n.Content, wantContent)
				}
			})
		}
	}
}

func TestProcessPartyChangedTimesOut(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(t *testing.T, store *memStore, game string)
	}{
		{
			name: "party record rewritten since the ticket",
			mutate: func(t *testing.T, store *memStore, game string) {
				seedParty(t, store, game, &social.Party{ID: "p-u1", LeaderID: "u1", Members: []string{"u1", "u1-m1", "x"}})
			},
		},
		{
			name: "leader changed",
			mutate: func(t *testing.T, store *memStore, game string) {
				// The ticket follows the new storage version, so only the
				// leader check can reject it.
				version := seedParty(t, store, game, &social.Party{ID: "p-u1", LeaderID: "u1-m1", Members: []string{"u1-m1", "u1"}})
				ticketColl := gamectx.Scoped(game, TicketCollection)
				obj, ok := store.get(ticketColl, TicketKey, "u1")
				if !ok {
					t.Fatal("ticket record missing")
				}
				var rec TicketRecord
				if err := json.Unmarshal([]byte(obj.value), &rec); err != nil {
					t.Fatalf("unmarshal ticket: %v", err)
				}
				rec.PartyVersion = version
				value, _ := json.Marshal(rec)
				store.put(ticketColl, TicketKey, "u1", string(value))
			},
		},
		{
			name: "party gone",
			mutate: func(t *testing.T, store *memStore, game string) {
				err := store.StorageDelete(context.Background(), []*runtime.StorageDelete{{
					Collection: gamectx.Scoped(game, social.PartyCollection), Key: "p-u1",
				}})
				if err != nil {
					t.Fatalf("delete party: %v", err)
				}
			},
		},
	}
	for _, game := range []string{"cuvara", "zeta"} {
		for _, tt := range tests {
			t.Run(game+"/"+tt.name, func(t *testing.T) {
				store := newMemStore()
				party := procAdd(t, store, procSpec{user: "u1", size: 2, created: 1, game: game, party: true})
				solo := procAdd(t, store, procSpec{user: "u2", size: 1, created: 2, game: game})
				tt.mutate(t, store, game)

				if got := procNormal(procRun(procHooks(), store, party, solo)); got != nil {
					t.Fatalf("matches = %v, want none", got)
				}
				ticketColl := gamectx.Scoped(game, TicketCollection)
				if _, ok := store.get(ticketColl, TicketKey, "u1"); ok {
					t.Fatal("stale party ticket record still stored")
				}
				if _, ok := store.get(ticketColl, TicketKey, "u2"); !ok {
					t.Fatal("solo ticket record was deleted")
				}
				notes := store.notifications()
				if len(notes) != 1 {
					t.Fatalf("%d notifications, want 1", len(notes))
				}
				n := notes[0]
				if n.UserID != "u1" || n.Code != NotificationCodeMatchmakerTimeout {
					t.Fatalf("notification = %+v", n)
				}
				wantContent := map[string]interface{}{
					"game": game, "kind": KindMatchmakerTimeout, "ticket": "t-u1", "reason": "party_changed",
				}
				if !reflect.DeepEqual(n.Content, wantContent) {
					t.Fatalf("content = %v, want %v", n.Content, wantContent)
				}
			})
		}
	}
}

func TestProcessExpiredBeatsPartyChanged(t *testing.T) {
	store := newMemStore()
	party := procAdd(t, store, procSpec{user: "u1", size: 2, created: 1, party: true, expiresAt: fixedNow().Unix() - 5})
	seedParty(t, store, "cuvara", &social.Party{ID: "p-u1", LeaderID: "other", Members: []string{"other", "u1"}})

	procRun(procHooks(), store, party)
	notes := store.notifications()
	if len(notes) != 1 || notes[0].Content["reason"] != "expired" {
		t.Fatalf("notifications = %+v, want one with reason expired", notes)
	}
}

func TestProcessRequeuedTicketIsSkippedSilently(t *testing.T) {
	store := newMemStore()
	// The record holds the newer ticket; the old ticket is still in the pool.
	stale := procAdd(t, store, procSpec{user: "u1", size: 1, created: 1, ticket: "old", recTicket: "new"})
	other := procAdd(t, store, procSpec{user: "u2", size: 1, created: 2})

	if got := procNormal(procRun(procHooks(), store, stale, other)); got != nil {
		t.Fatalf("matches = %v, want none", got)
	}
	if _, ok := store.get(TicketCollection, TicketKey, "u1"); !ok {
		t.Fatal("the newer ticket record was deleted")
	}
	if n := len(store.notifications()); n != 0 {
		t.Fatalf("%d notifications, want 0", n)
	}
}

func TestProcessMissingRecordIsSkippedSilently(t *testing.T) {
	store := newMemStore()
	orphan := procAdd(t, store, procSpec{user: "u1", size: 1, created: 1})
	other := procAdd(t, store, procSpec{user: "u2", size: 1, created: 2})
	if err := store.StorageDelete(context.Background(), []*runtime.StorageDelete{{
		Collection: TicketCollection, Key: TicketKey, UserID: "u1",
	}}); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if got := procNormal(procRun(procHooks(), store, orphan, other)); got != nil {
		t.Fatalf("matches = %v, want none: a cancelled ticket must not match", got)
	}
	if n := len(store.notifications()); n != 0 {
		t.Fatalf("%d notifications, want 0", n)
	}
}

func TestProcessMalformedEntriesAreSkipped(t *testing.T) {
	mutations := map[string]func(p map[string]interface{}){
		"missing game":         func(p map[string]interface{}) { delete(p, PropGame) },
		"unknown game":         func(p map[string]interface{}) { p[PropGame] = "nope" },
		"missing content":      func(p map[string]interface{}) { delete(p, PropContent) },
		"unknown content":      func(p map[string]interface{}) { p[PropContent] = "nope" },
		"game without content": func(p map[string]interface{}) { p[PropGame] = "zeta"; p[PropContent] = "duo" },
		"size as string":       func(p map[string]interface{}) { p[PropPartySize] = "1" },
		"missing size":         func(p map[string]interface{}) { delete(p, PropPartySize) },
		"size zero":            func(p map[string]interface{}) { p[PropPartySize] = float64(0) },
		"size negative":        func(p map[string]interface{}) { p[PropPartySize] = float64(-1) },
		"size fractional":      func(p map[string]interface{}) { p[PropPartySize] = 1.5 },
		"solo with size 2":     func(p map[string]interface{}) { p[PropPartySize] = float64(2) },
		"party fills content": func(p map[string]interface{}) {
			p[PropPartyID] = "p-x"
			p[PropPartySize] = float64(4)
		},
	}
	store := newMemStore()
	var entries []*fakeEntry
	i := 0
	for _, mutate := range mutations {
		i++
		e := procAdd(t, store, procSpec{user: fmt.Sprintf("m%d", i), size: 1, created: int64(i)})
		mutate(e.properties)
		entries = append(entries, e)
	}
	entries = append(entries,
		procAdd(t, store, procSpec{user: "v1", size: 1, created: 100}),
		procAdd(t, store, procSpec{user: "v2", size: 1, created: 101}),
	)

	got := procNormal(procRun(procHooks(), store, entries...))
	if want := [][]string{{"v1", "v2"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("matches = %v, want %v", got, want)
	}
	if n := len(store.notifications()); n != 0 {
		t.Fatalf("%d notifications, want 0", n)
	}
}

func TestProcessStorageReadErrorFailsClosed(t *testing.T) {
	store := newMemStore()
	a := procAdd(t, store, procSpec{user: "a", size: 1, created: 1})
	b := procAdd(t, store, procSpec{user: "b", size: 1, created: 2})
	store.readErr = errStorage

	if got := procRun(procHooks(), store, a, b); len(got) != 0 {
		t.Fatalf("matches = %v, want none on a storage read error", procOrdered(got))
	}
	if n := len(store.notifications()); n != 0 {
		t.Fatalf("%d notifications, want 0", n)
	}
}

func TestProcessTimeoutDeleteFailureSendsNothing(t *testing.T) {
	store := newMemStore()
	expired := procAdd(t, store, procSpec{user: "u1", size: 1, created: 1, expiresAt: fixedNow().Unix() - 1})
	store.writeErr = errVersionConflict

	if got := procRun(procHooks(), store, expired); len(got) != 0 {
		t.Fatalf("matches = %v, want none", procOrdered(got))
	}
	if n := len(store.notifications()); n != 0 {
		t.Fatalf("%d notifications after a failed delete, want 0", n)
	}
}

func TestProcessDuplicateUserEntriesAreDeduped(t *testing.T) {
	store := newMemStore()
	first := procAdd(t, store, procSpec{user: "a", size: 1, created: 1})
	// The same user and ticket again, as a second pool entry.
	dup := newFakeEntry("a", "t-a", 2, first.properties)
	b := procAdd(t, store, procSpec{user: "b", size: 1, created: 3})

	got := procOrdered(procRun(procHooks(), store, dup, first, b))
	if want := [][]string{{"a", "b"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("matches = %v, want %v: one entry per user", got, want)
	}

	// Alone, the duplicated user must not match themselves.
	if got := procRun(procHooks(), store, first, dup); len(got) != 0 {
		t.Fatalf("matches = %v, want none: a user never matches themselves", procOrdered(got))
	}
}

func TestProcessEmptyAndNilPools(t *testing.T) {
	h := procHooks()
	store := newMemStore()
	if got := h.Process(context.Background(), noopLogger{}, nil, newFakeNK(store), nil); len(got) != 0 {
		t.Fatalf("matches = %d, want 0", len(got))
	}
	if store.readCalls != 0 {
		t.Fatalf("%d storage reads for an empty pool, want 0", store.readCalls)
	}
}

func TestProcessReadsStorageInBatches(t *testing.T) {
	store := newMemStore()
	var entries []*fakeEntry
	for i := 0; i < 6; i++ {
		entries = append(entries, procAdd(t, store, procSpec{user: fmt.Sprintf("u%d", i), size: 1, created: int64(i)}))
	}
	for i := 0; i < 2; i++ {
		entries = append(entries, procAdd(t, store, procSpec{
			user: fmt.Sprintf("l%d", i), size: 2, created: int64(10 + i), party: true,
		}))
	}
	procRun(procHooks(), store, entries...)
	// One read for every ticket record and one for every party, not one per entry.
	if store.readCalls != 2 {
		t.Fatalf("%d storage reads, want 2", store.readCalls)
	}
}
