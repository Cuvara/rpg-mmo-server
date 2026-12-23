package matchmaking

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/social"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

const testContent = "dungeon_1"

// racingNK runs before() just before MultiUpdate, so a test can change storage
// between the hook's reads and its atomic write.
type racingNK struct {
	*fakeNK
	before func()
}

func (r *racingNK) MultiUpdate(ctx context.Context, accountUpdates []*runtime.AccountUpdate, storageWrites []*runtime.StorageWrite,
	storageDeletes []*runtime.StorageDelete, walletUpdates []*runtime.WalletUpdate, updateLedger bool,
) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error) {
	if r.before != nil {
		r.before()
	}
	return r.fakeNK.MultiUpdate(ctx, accountUpdates, storageWrites, storageDeletes, walletUpdates, updateLedger)
}

// scene is one test world: a store, the hooks configured for it and the module
// the hooks run against.
type scene struct {
	t     *testing.T
	store *memStore
	hooks *Hooks
	nk    *racingNK
}

func testConfig() Config {
	bounds := map[string]Content{testContent: {MinPlayers: 2, MaxPlayers: 4}}
	return Config{
		Contents: map[string]map[string]Content{
			"cuvara": bounds,
			"zeta":   bounds,
		},
		Now: fixedNow,
	}
}

func newScene(t *testing.T) *scene {
	t.Helper()
	store := newMemStore()
	return &scene{
		t:     t,
		store: store,
		hooks: NewHooks(testConfig()),
		nk:    &racingNK{fakeNK: newFakeNK(store)},
	}
}

func entryProps(game, content, partyID, partyVersion string, size int) map[string]interface{} {
	return map[string]interface{}{
		PropGame:         game,
		PropContent:      content,
		PropPartyID:      partyID,
		PropPartyVersion: partyVersion,
		PropPartySize:    float64(size), // Nakama delivers numbers as float64
	}
}

func (s *scene) seedTicket(game string, rec *TicketRecord) {
	s.t.Helper()
	value, err := json.Marshal(rec)
	if err != nil {
		s.t.Fatalf("marshal ticket: %v", err)
	}
	s.store.put(gamectx.Scoped(game, TicketCollection), TicketKey, rec.UserID, string(value))
}

// solo seeds a solo ticket record and returns its matchmaker entry.
func (s *scene) solo(game, userID, ticket string) *fakeEntry {
	s.t.Helper()
	s.seedTicket(game, &TicketRecord{
		Ticket: ticket, UserID: userID, Content: testContent, PartySize: 1,
		CreatedAt: fixedNow().Unix(), ExpiresAt: fixedNow().Unix() + 300,
	})
	return newFakeEntry(userID, ticket, fixedNow().Unix(), entryProps(game, testContent, "", "", 1))
}

// party seeds a party record and the leader's ticket record, and returns the
// leader's entry. members lists every member, leader first.
func (s *scene) party(game, partyID, ticket string, members ...string) *fakeEntry {
	s.t.Helper()
	leader := members[0]
	version := seedParty(s.t, s.store, game, &social.Party{ID: partyID, LeaderID: leader, Members: members})
	s.seedTicket(game, &TicketRecord{
		Ticket: ticket, UserID: leader, Content: testContent,
		PartyID: partyID, PartyVersion: version, PartySize: len(members),
		CreatedAt: fixedNow().Unix(), ExpiresAt: fixedNow().Unix() + 300,
	})
	return newFakeEntry(leader, ticket, fixedNow().Unix(), entryProps(game, testContent, partyID, version, len(members)))
}

func toEntries(entries ...*fakeEntry) []runtime.MatchmakerEntry {
	out := make([]runtime.MatchmakerEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, e)
	}
	return out
}

// matches returns every match record stored for game.
func (s *scene) matches(game string) []*Match {
	s.t.Helper()
	prefix := gamectx.Scoped(game, MatchCollection) + "/"
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	var out []*Match
	for k, rec := range s.store.objects {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		var m Match
		if err := json.Unmarshal([]byte(rec.value), &m); err != nil {
			s.t.Fatalf("decode match %s: %v", k, err)
		}
		out = append(out, &m)
	}
	return out
}

// notified returns the sorted user ids that got a notification of kind.
func (s *scene) notified(kind string) []string {
	var users []string
	for _, n := range s.store.notifications() {
		if n.Subject == kind {
			users = append(users, n.UserID)
		}
	}
	sort.Strings(users)
	return users
}

func (s *scene) hasTicket(game, userID string) bool {
	_, ok := s.store.get(gamectx.Scoped(game, TicketCollection), TicketKey, userID)
	return ok
}

func sorted(in ...string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func TestMatched(t *testing.T) {
	tests := []struct {
		name  string
		setup func(s *scene) []runtime.MatchmakerEntry
		// wantMembers is the member list of the written match record; nil means
		// no record may exist.
		wantMembers []string
		wantContent string
		// wantCancel is the reason of the match_cancelled notifications, "" for
		// none; wantCancelUsers are the users who must get one.
		wantCancel      string
		wantCancelUsers []string
		// wantKept lists users whose ticket record must still exist.
		wantKept []string
		// wantGone lists users whose ticket record must be deleted.
		wantGone []string
	}{
		{
			name: "two solos",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				return toEntries(s.solo("cuvara", "u1", "t1"), s.solo("cuvara", "u2", "t2"))
			},
			wantMembers: []string{"u1", "u2"},
			wantGone:    []string{"u1", "u2"},
		},
		{
			name: "party of 3 and a solo",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				return toEntries(
					s.party("cuvara", "p1", "t1", "u1", "u2", "u3"),
					s.solo("cuvara", "u4", "t4"),
				)
			},
			wantMembers: []string{"u1", "u2", "u3", "u4"},
			wantGone:    []string{"u1", "u4"},
		},
		{
			name: "two parties of 2",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				return toEntries(
					s.party("cuvara", "p1", "t1", "u1", "u2"),
					s.party("cuvara", "p2", "t3", "u3", "u4"),
				)
			},
			wantMembers: []string{"u1", "u2", "u3", "u4"},
			wantGone:    []string{"u1", "u3"},
		},
		{
			name: "stale party version",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				e := s.party("cuvara", "p1", "t1", "u1", "u2", "u3")
				// The party changed after the ticket: a new storage version.
				seedParty(s.t, s.store, "cuvara", &social.Party{ID: "p1", LeaderID: "u1", Members: []string{"u1", "u2"}})
				return toEntries(e, s.solo("cuvara", "u4", "t4"))
			},
			wantCancel:      cancelReasonPartyChanged,
			wantCancelUsers: sorted("u1", "u2", "u4"),
			wantKept:        []string{"u1", "u4"},
		},
		{
			name: "party leader changed",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				e := s.party("cuvara", "p1", "t1", "u1", "u2")
				// u2 leads now (the version moved on too).
				seedParty(s.t, s.store, "cuvara", &social.Party{ID: "p1", LeaderID: "u2", Members: []string{"u2", "u1"}})
				return toEntries(e, s.solo("cuvara", "u4", "t4"))
			},
			wantCancel:      cancelReasonPartyChanged,
			wantCancelUsers: sorted("u1", "u2", "u4"),
			wantKept:        []string{"u1", "u4"},
		},
		{
			name: "party deleted",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				e := s.party("cuvara", "p1", "t1", "u1", "u2")
				s.store.mu.Lock()
				delete(s.store.objects, objKey(gamectx.Scoped("cuvara", social.PartyCollection), "p1", ""))
				s.store.mu.Unlock()
				return toEntries(e, s.solo("cuvara", "u4", "t4"))
			},
			wantCancel:      cancelReasonPartyChanged,
			wantCancelUsers: sorted("u1", "u4"),
			wantKept:        []string{"u1", "u4"},
		},
		{
			name: "ticket record missing",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				e1 := s.solo("cuvara", "u1", "t1")
				e2 := s.solo("cuvara", "u2", "t2")
				s.store.mu.Lock()
				delete(s.store.objects, objKey(gamectx.Scoped("cuvara", TicketCollection), TicketKey, "u2"))
				s.store.mu.Unlock()
				return toEntries(e1, e2)
			},
			wantCancel:      cancelReasonTicketGone,
			wantCancelUsers: sorted("u1", "u2"),
			wantKept:        []string{"u1"},
		},
		{
			name: "ticket requeued under a new id",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				e1 := s.solo("cuvara", "u1", "t1")
				e2 := s.solo("cuvara", "u2", "t2")
				s.solo("cuvara", "u2", "t2-new") // the requeue overwrites the record
				return toEntries(e1, e2)
			},
			wantCancel:      cancelReasonTicketGone,
			wantCancelUsers: sorted("u1", "u2"),
			wantKept:        []string{"u1", "u2"},
		},
		{
			name: "mixed games",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				return toEntries(s.solo("cuvara", "u1", "t1"), s.solo("zeta", "u2", "t2"))
			},
			wantKept: []string{"u1"},
		},
		{
			name: "mixed content",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				e2 := s.solo("cuvara", "u2", "t2")
				e2.properties[PropContent] = "other_dungeon"
				return toEntries(s.solo("cuvara", "u1", "t1"), e2)
			},
			wantKept: []string{"u1", "u2"},
		},
		{
			name: "content no longer configured",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				s.hooks = NewHooks(Config{Contents: map[string]map[string]Content{}, Now: fixedNow})
				return toEntries(s.solo("cuvara", "u1", "t1"), s.solo("cuvara", "u2", "t2"))
			},
			wantCancel:      cancelReasonTicketGone,
			wantCancelUsers: sorted("u1", "u2"),
			wantKept:        []string{"u1", "u2"},
		},
		{
			name: "members over the max",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				return toEntries(
					s.party("cuvara", "p1", "t1", "u1", "u2", "u3"),
					s.party("cuvara", "p2", "t4", "u4", "u5", "u6"),
				)
			},
			wantCancel:      cancelReasonPartyChanged,
			wantCancelUsers: sorted("u1", "u2", "u3", "u4", "u5", "u6"),
			wantKept:        []string{"u1", "u4"},
		},
		{
			name: "members under the min",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				return toEntries(s.solo("cuvara", "u1", "t1"))
			},
			wantCancel:      cancelReasonPartyChanged,
			wantCancelUsers: sorted("u1"),
			wantKept:        []string{"u1"},
		},
		{
			name: "a user in a solo ticket and a party",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				return toEntries(
					s.party("cuvara", "p1", "t1", "u1", "u2"),
					s.solo("cuvara", "u2", "t2"),
				)
			},
			wantCancel:      cancelReasonPartyChanged,
			wantCancelUsers: sorted("u1", "u2"),
			wantKept:        []string{"u1", "u2"},
		},
		{
			name: "non-default game",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				return toEntries(s.solo("zeta", "u1", "t1"), s.solo("zeta", "u2", "t2"))
			},
			wantMembers: []string{"u1", "u2"},
			wantGone:    []string{"u1", "u2"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newScene(t)
			entries := tc.setup(s)

			game := "cuvara"
			if len(entries) > 0 {
				game, _ = entries[0].GetProperties()[PropGame].(string)
			}
			// "mixed games" has no single game; use the first entry's.
			got, err := s.hooks.Matched(context.Background(), noopLogger{}, nil, s.nk, entries)
			if err != nil || got != "" {
				t.Fatalf("Matched = (%q, %v), want (\"\", nil)", got, err)
			}

			matches := s.matches(game)
			if tc.wantMembers == nil {
				if len(matches) != 0 {
					t.Fatalf("match record written, want none: %+v", matches)
				}
				if found := s.notified(KindMatchFound); len(found) != 0 {
					t.Errorf("match_found sent to %v, want none", found)
				}
			} else {
				if len(matches) != 1 {
					t.Fatalf("%d match records, want 1", len(matches))
				}
				m := matches[0]
				if !reflect.DeepEqual(m.Members, tc.wantMembers) {
					t.Errorf("members = %v, want %v", m.Members, tc.wantMembers)
				}
				if m.GameID != game || m.Content != testContent {
					t.Errorf("record game/content = %s/%s, want %s/%s", m.GameID, m.Content, game, testContent)
				}
				if m.CreatedAt != fixedNow().Unix() || m.ExpiresAt != m.CreatedAt+120 {
					t.Errorf("created/expires = %d/%d, want %d/+120", m.CreatedAt, m.ExpiresAt, fixedNow().Unix())
				}
				if len(m.Tickets) != len(entries) {
					t.Errorf("tickets = %v, want %d ids", m.Tickets, len(entries))
				}
				if len(m.ID) != 32 {
					t.Errorf("match id %q is not 32 hex chars", m.ID)
				}
				if got := s.notified(KindMatchFound); !reflect.DeepEqual(got, sorted(tc.wantMembers...)) {
					t.Errorf("match_found sent to %v, want every member %v", got, sorted(tc.wantMembers...))
				}
				if c := s.notified(KindMatchCancelled); len(c) != 0 {
					t.Errorf("match_cancelled sent to %v on success", c)
				}
				// The record is system-owned and unreadable by a client.
				stored, ok := s.store.get(gamectx.Scoped(game, MatchCollection), m.ID, "")
				if !ok {
					t.Fatalf("match record is not system-owned under %s", gamectx.Scoped(game, MatchCollection))
				}
				if stored.permissionRead != 0 || stored.permissionWrite != 0 {
					t.Errorf("match perms = %d/%d, want 0/0", stored.permissionRead, stored.permissionWrite)
				}
			}

			for _, n := range s.store.notifications() {
				var wantCode int
				switch n.Subject {
				case KindMatchFound:
					wantCode = NotificationCodeMatchFound
				case KindMatchCancelled:
					wantCode = NotificationCodeMatchCancelled
				default:
					t.Fatalf("unexpected notification %q", n.Subject)
				}
				if n.Code != wantCode || n.Persistent {
					t.Errorf("%s notification code/persistent = %d/%v, want %d/false", n.Subject, n.Code, n.Persistent, wantCode)
				}
				if n.Content["kind"] != n.Subject || n.Content["game"] != game {
					t.Errorf("%s content = %v, want kind and game %s", n.Subject, n.Content, game)
				}
				if n.Subject == KindMatchFound {
					m := matches[0]
					if n.Content["match_id"] != m.ID || n.Content["party_id"] != MatchPartyPrefix+m.ID ||
						n.Content["content"] != testContent || n.Content["expires_at"] != m.ExpiresAt {
						t.Errorf("match_found content = %v, want match %s", n.Content, m.ID)
					}
				} else if n.Content["reason"] != tc.wantCancel {
					t.Errorf("cancel reason = %v, want %q", n.Content["reason"], tc.wantCancel)
				}
			}
			if tc.wantCancel != "" {
				if got := s.notified(KindMatchCancelled); !reflect.DeepEqual(got, tc.wantCancelUsers) {
					t.Errorf("match_cancelled sent to %v, want %v", got, tc.wantCancelUsers)
				}
			} else if tc.wantMembers == nil {
				if got := s.notified(KindMatchCancelled); len(got) != 0 {
					t.Errorf("match_cancelled sent to %v, want none", got)
				}
			}

			for _, u := range tc.wantKept {
				if !s.hasTicket(game, u) {
					t.Errorf("ticket record of %s deleted, want kept", u)
				}
			}
			for _, u := range tc.wantGone {
				if s.hasTicket(game, u) {
					t.Errorf("ticket record of %s kept, want deleted", u)
				}
			}
		})
	}
}

func TestMatchedWritesInOneMultiUpdate(t *testing.T) {
	s := newScene(t)
	entries := toEntries(s.solo("cuvara", "u1", "t1"), s.solo("cuvara", "u2", "t2"))
	if _, err := s.hooks.Matched(context.Background(), noopLogger{}, nil, s.nk, entries); err != nil {
		t.Fatalf("Matched: %v", err)
	}
	if s.store.multiCalls != 1 {
		t.Errorf("MultiUpdate calls = %d, want 1 (match record and ticket deletes together)", s.store.multiCalls)
	}
	if s.store.readCalls != 1 {
		t.Errorf("StorageRead calls = %d, want 1 (tickets; a solo-only match has no party to read)", s.store.readCalls)
	}
}

func TestMatchedCancelsOnStorageFailure(t *testing.T) {
	tests := []struct {
		name  string
		setup func(s *scene) []runtime.MatchmakerEntry
	}{
		{
			name: "ticket requeued between read and write",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				entries := toEntries(s.solo("cuvara", "u1", "t1"), s.solo("cuvara", "u2", "t2"))
				// A requeue overwrites u2's ticket record after the hook read it.
				s.nk.before = func() {
					s.store.put(gamectx.Scoped("cuvara", TicketCollection), TicketKey, "u2", `{"ticket":"t2-new"}`)
				}
				return entries
			},
		},
		{
			name: "storage outage on write",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				entries := toEntries(s.solo("cuvara", "u1", "t1"), s.solo("cuvara", "u2", "t2"))
				s.nk.before = func() { s.store.writeErr = errStorage }
				return entries
			},
		},
		{
			name: "storage outage on read",
			setup: func(s *scene) []runtime.MatchmakerEntry {
				entries := toEntries(s.solo("cuvara", "u1", "t1"), s.solo("cuvara", "u2", "t2"))
				s.store.readErr = errStorage
				return entries
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newScene(t)
			entries := tc.setup(s)
			got, err := s.hooks.Matched(context.Background(), noopLogger{}, nil, s.nk, entries)
			if err != nil || got != "" {
				t.Fatalf("Matched = (%q, %v), want (\"\", nil)", got, err)
			}
			if m := s.matches("cuvara"); len(m) != 0 {
				t.Fatalf("match record written despite failure: %+v", m)
			}
			if got := s.notified(KindMatchCancelled); !reflect.DeepEqual(got, []string{"u1", "u2"}) {
				t.Errorf("match_cancelled sent to %v, want u1 and u2", got)
			}
			for _, n := range s.store.notifications() {
				if n.Content["reason"] != cancelReasonConflict {
					t.Errorf("cancel reason = %v, want %q", n.Content["reason"], cancelReasonConflict)
				}
			}
			if !s.hasTicket("cuvara", "u1") {
				t.Error("ticket record of u1 deleted by a failed update, want kept")
			}
		})
	}
}

func TestMatchedNotificationFailureKeepsRecord(t *testing.T) {
	s := newScene(t)
	entries := toEntries(s.solo("cuvara", "u1", "t1"), s.solo("cuvara", "u2", "t2"))
	s.store.notifyErr = errStorage
	got, err := s.hooks.Matched(context.Background(), noopLogger{}, nil, s.nk, entries)
	if err != nil || got != "" {
		t.Fatalf("Matched = (%q, %v), want (\"\", nil)", got, err)
	}
	if m := s.matches("cuvara"); len(m) != 1 {
		t.Fatalf("%d match records, want 1: the record exists even when the send fails", len(m))
	}
}

func TestMatchedNoEntries(t *testing.T) {
	s := newScene(t)
	got, err := s.hooks.Matched(context.Background(), noopLogger{}, nil, s.nk, nil)
	if err != nil || got != "" {
		t.Fatalf("Matched = (%q, %v), want (\"\", nil)", got, err)
	}
	if s.store.count() != 0 {
		t.Errorf("store holds %d objects, want 0", s.store.count())
	}
}

func TestMatchedIDsAreUnique(t *testing.T) {
	s := newScene(t)
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		u1, u2 := "a"+string(rune('a'+i)), "b"+string(rune('a'+i))
		entries := toEntries(s.solo("cuvara", u1, "t"+u1), s.solo("cuvara", u2, "t"+u2))
		if _, err := s.hooks.Matched(context.Background(), noopLogger{}, nil, s.nk, entries); err != nil {
			t.Fatalf("Matched: %v", err)
		}
	}
	for _, m := range s.matches("cuvara") {
		if seen[m.ID] {
			t.Fatalf("duplicate match id %s", m.ID)
		}
		seen[m.ID] = true
	}
	if len(seen) != 20 {
		t.Errorf("%d distinct match ids, want 20", len(seen))
	}
}
