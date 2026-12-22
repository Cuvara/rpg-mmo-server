package matchmaking

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/social"
	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// fakeBans is a BanChecker that bans a fixed set of "game/user" pairs.
type fakeBans struct {
	banned map[string]bool
	err    error
}

func (f fakeBans) IsBanned(_ context.Context, game, userID string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	return f.banned[game+"/"+userID], nil
}

func testTicketConfig(bans BanChecker) Config {
	return Config{
		Contents: map[string]map[string]Content{
			"cuvara": {
				"crypt":     {MinPlayers: 2, MaxPlayers: 4},
				"dun-1.a":   {MinPlayers: 2, MaxPlayers: 3},
				"cuvaraonl": {MinPlayers: 2, MaxPlayers: 2},
			},
			"zeta": {
				"vault": {MinPlayers: 2, MaxPlayers: 4},
			},
		},
		TicketTTL: 5 * time.Minute,
		Now:       fixedNow,
		Bans:      bans,
	}
}

// clientAdd builds a MatchmakerAdd envelope as a hostile client would: every
// field the server owns carries a forged value.
func clientAdd(content string) *rtapi.Envelope {
	return &rtapi.Envelope{Message: &rtapi.Envelope_MatchmakerAdd{MatchmakerAdd: &rtapi.MatchmakerAdd{
		MinCount:      1,
		MaxCount:      99,
		Query:         "*",
		CountMultiple: wrapperspb.Int32(3),
		StringProperties: map[string]string{
			PropContent:      content,
			PropGame:         "zeta",
			PropPartyID:      "forged-party",
			PropPartyVersion: "forged-version",
			"region":         "eu",
		},
		NumericProperties: map[string]float64{PropPartySize: 1, "level": 50},
	}}}
}

func removeEnv(ticket string) *rtapi.Envelope {
	return &rtapi.Envelope{Message: &rtapi.Envelope_MatchmakerRemove{MatchmakerRemove: &rtapi.MatchmakerRemove{Ticket: ticket}}}
}

func ticketEnv(ticket string) *rtapi.Envelope {
	return &rtapi.Envelope{Message: &rtapi.Envelope_MatchmakerTicket{MatchmakerTicket: &rtapi.MatchmakerTicket{Ticket: ticket}}}
}

// seedMembership writes the social membership index of user in game.
func seedMembership(t *testing.T, store *memStore, game, userID, partyID string) {
	t.Helper()
	value, err := json.Marshal(map[string]interface{}{"party_id": partyID, "joined_at": 1})
	if err != nil {
		t.Fatalf("marshal membership: %v", err)
	}
	store.put(gamectx.Scoped(game, social.MembershipCollection), social.MembershipKey, userID, string(value))
}

// seedPartyOf seeds a party and the membership index of every member.
func seedPartyOf(t *testing.T, store *memStore, game, partyID, leader string, members ...string) string {
	t.Helper()
	version := seedParty(t, store, game, &social.Party{ID: partyID, LeaderID: leader, Members: members})
	for _, m := range members {
		seedMembership(t, store, game, m, partyID)
	}
	return version
}

func readTicketRecord(t *testing.T, store *memStore, game, userID string) (*TicketRecord, bool) {
	t.Helper()
	r, ok := store.get(gamectx.Scoped(game, TicketCollection), TicketKey, userID)
	if !ok {
		return nil, false
	}
	var rec TicketRecord
	if err := json.Unmarshal([]byte(r.value), &rec); err != nil {
		t.Fatalf("unmarshal ticket record: %v", err)
	}
	return &rec, true
}

func TestBeforeMatchmakerAddAccepted(t *testing.T) {
	tests := []struct {
		name      string
		game      string
		user      string
		content   string
		seed      func(t *testing.T, s *memStore) (partyVersion string)
		wantSize  float64
		wantParty string
		wantMax   int32
		wantQuery string
	}{
		{
			name:      "solo player with no party",
			game:      "cuvara",
			user:      "u1",
			content:   "crypt",
			wantSize:  1,
			wantMax:   4,
			wantQuery: `+properties.game:cuvara +properties.content:crypt`,
		},
		{
			name:    "solo player whose membership index points at a gone party",
			game:    "cuvara",
			user:    "u1",
			content: "crypt",
			seed: func(t *testing.T, s *memStore) string {
				seedMembership(t, s, "cuvara", "u1", "ghost")
				return ""
			},
			wantSize:  1,
			wantMax:   4,
			wantQuery: `+properties.game:cuvara +properties.content:crypt`,
		},
		{
			name:    "party leader queues the party as one ticket",
			game:    "cuvara",
			user:    "lead",
			content: "crypt",
			seed: func(t *testing.T, s *memStore) string {
				return seedPartyOf(t, s, "cuvara", "p1", "lead", "lead", "m2")
			},
			wantSize:  2,
			wantParty: "p1",
			wantMax:   4,
			wantQuery: `+properties.game:cuvara +properties.content:crypt`,
		},
		{
			name:      "content id with punctuation is escaped in the query",
			game:      "cuvara",
			user:      "u1",
			content:   "dun-1.a",
			wantSize:  1,
			wantMax:   3,
			wantQuery: `+properties.game:cuvara +properties.content:dun\-1\.a`,
		},
		{
			name:      "non-default game uses its own content",
			game:      "zeta",
			user:      "u1",
			content:   "vault",
			wantSize:  1,
			wantMax:   4,
			wantQuery: `+properties.game:zeta +properties.content:vault`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newMemStore()
			var version string
			if tt.seed != nil {
				version = tt.seed(t, store)
			}
			h := NewHooks(testTicketConfig(nil))

			out, err := h.BeforeMatchmakerAdd(sessionCtx(tt.user, tt.game), noopLogger{}, nil, newFakeNK(store), clientAdd(tt.content))
			if err != nil {
				t.Fatalf("BeforeMatchmakerAdd: %v", err)
			}
			add := out.GetMatchmakerAdd()
			if add == nil {
				t.Fatal("returned envelope has no MatchmakerAdd")
			}

			wantStr := map[string]string{
				PropGame:         tt.game,
				PropContent:      tt.content,
				PropPartyID:      tt.wantParty,
				PropPartyVersion: "",
			}
			if tt.wantParty != "" {
				wantStr[PropPartyVersion] = version
				if version == "" {
					t.Fatal("test bug: party ticket needs a seeded version")
				}
			}
			if !reflect.DeepEqual(add.GetStringProperties(), wantStr) {
				t.Errorf("string properties = %v, want %v (client keys must all be dropped)", add.GetStringProperties(), wantStr)
			}
			wantNum := map[string]float64{PropPartySize: tt.wantSize}
			if !reflect.DeepEqual(add.GetNumericProperties(), wantNum) {
				t.Errorf("numeric properties = %v, want %v", add.GetNumericProperties(), wantNum)
			}
			if add.GetMinCount() != 2 || add.GetMaxCount() != tt.wantMax {
				t.Errorf("counts = %d..%d, want 2..%d", add.GetMinCount(), add.GetMaxCount(), tt.wantMax)
			}
			if add.GetCountMultiple() != nil {
				t.Errorf("count multiple = %v, want nil", add.GetCountMultiple())
			}
			if add.GetQuery() != tt.wantQuery {
				t.Errorf("query = %q, want %q", add.GetQuery(), tt.wantQuery)
			}
		})
	}
}

func TestBeforeMatchmakerAddRefused(t *testing.T) {
	errBan := errors.New("ban store down")
	tests := []struct {
		name    string
		ctx     context.Context
		content string
		bans    BanChecker
		seed    func(t *testing.T, s *memStore)
		readErr error
		want    error
	}{
		{
			name:    "no session",
			ctx:     serverCtx(nil),
			content: "crypt",
			want:    ErrUnauthenticated,
		},
		{
			name:    "unknown content",
			ctx:     sessionCtx("u1", "cuvara"),
			content: "nope",
			want:    ErrUnknownContent,
		},
		{
			name:    "missing content",
			ctx:     sessionCtx("u1", "cuvara"),
			content: "",
			want:    ErrUnknownContent,
		},
		{
			name:    "non-leader party member",
			ctx:     sessionCtx("m2", "cuvara"),
			content: "crypt",
			seed: func(t *testing.T, s *memStore) {
				seedPartyOf(t, s, "cuvara", "p1", "lead", "lead", "m2")
			},
			want: ErrNotPartyLeader,
		},
		{
			name:    "party already fills the content",
			ctx:     sessionCtx("lead", "cuvara"),
			content: "cuvaraonl", // max 2, party of 2
			seed: func(t *testing.T, s *memStore) {
				seedPartyOf(t, s, "cuvara", "p1", "lead", "lead", "m2")
			},
			want: ErrPartyTooLarge,
		},
		{
			name:    "party larger than the content",
			ctx:     sessionCtx("lead", "cuvara"),
			content: "dun-1.a", // max 3, party of 4
			seed: func(t *testing.T, s *memStore) {
				seedPartyOf(t, s, "cuvara", "p1", "lead", "lead", "m2", "m3", "m4")
			},
			want: ErrPartyTooLarge,
		},
		{
			name:    "banned caller",
			ctx:     sessionCtx("u1", "cuvara"),
			content: "crypt",
			bans:    fakeBans{banned: map[string]bool{"cuvara/u1": true}},
			want:    ErrBanned,
		},
		{
			name:    "ban check error fails closed",
			ctx:     sessionCtx("u1", "cuvara"),
			content: "crypt",
			bans:    fakeBans{err: errBan},
			want:    ErrInternal,
		},
		{
			name:    "storage read error",
			ctx:     sessionCtx("u1", "cuvara"),
			content: "crypt",
			readErr: errStorage,
			want:    ErrInternal,
		},
		{
			name:    "content configured only for cuvara is unknown to another game",
			ctx:     sessionCtx("u1", "zeta"),
			content: "crypt",
			want:    ErrUnknownContent,
		},
		{
			name:    "game not on the allow-list",
			ctx:     sessionCtx("u1", "nope"),
			content: "crypt",
			want:    gamectx.ErrGameNotAllowed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newMemStore()
			if tt.seed != nil {
				tt.seed(t, store)
			}
			store.readErr = tt.readErr
			h := NewHooks(testTicketConfig(tt.bans))

			out, err := h.BeforeMatchmakerAdd(tt.ctx, noopLogger{}, nil, newFakeNK(store), clientAdd(tt.content))
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if out != nil {
				t.Errorf("a refused ticket returned an envelope: %v", out)
			}
		})
	}
}

func TestBeforeMatchmakerAddBadEnvelope(t *testing.T) {
	h := NewHooks(testTicketConfig(nil))
	_, err := h.BeforeMatchmakerAdd(sessionCtx("u1", "cuvara"), noopLogger{}, nil, newFakeNK(newMemStore()), removeEnv("x"))
	if !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("err = %v, want %v", err, ErrInvalidPayload)
	}
}

func TestBeforeMatchmakerAddInvalidGamesConfig(t *testing.T) {
	h := NewHooks(testTicketConfig(nil))
	ctx := sessionCtx("u1", "cuvara")
	ctx = context.WithValue(ctx, runtime.RUNTIME_CTX_ENV, map[string]string{gamectx.EnvGames: "Bad Game"})
	_, err := h.BeforeMatchmakerAdd(ctx, noopLogger{}, nil, newFakeNK(newMemStore()), clientAdd("crypt"))
	if !errors.Is(err, ErrInternal) {
		t.Fatalf("err = %v, want %v", err, ErrInternal)
	}
}

// TestBeforeMatchmakerAddGameScoping proves a session of one game reads only its
// own game's party collections: the same user ids in two games never mix.
func TestBeforeMatchmakerAddGameScoping(t *testing.T) {
	store := newMemStore()
	// u1 leads a party of 3 in cuvara and is a plain (non-leader) member in zeta.
	seedPartyOf(t, store, "cuvara", "pc", "u1", "u1", "a", "b")
	seedPartyOf(t, store, "zeta", "pz", "z-lead", "z-lead", "u1")
	h := NewHooks(testTicketConfig(nil))
	nk := newFakeNK(store)

	// In zeta u1 is a member, not the leader: refused, although u1 leads in cuvara.
	if _, err := h.BeforeMatchmakerAdd(sessionCtx("u1", "zeta"), noopLogger{}, nil, nk, clientAdd("vault")); !errors.Is(err, ErrNotPartyLeader) {
		t.Fatalf("zeta err = %v, want %v", err, ErrNotPartyLeader)
	}

	// In cuvara u1 leads a party of 3: accepted with the cuvara party only.
	out, err := h.BeforeMatchmakerAdd(sessionCtx("u1", "cuvara"), noopLogger{}, nil, nk, clientAdd("crypt"))
	if err != nil {
		t.Fatalf("cuvara err = %v", err)
	}
	props := out.GetMatchmakerAdd().GetStringProperties()
	if props[PropPartyID] != "pc" || out.GetMatchmakerAdd().GetNumericProperties()[PropPartySize] != 3 {
		t.Errorf("cuvara ticket = %v %v, want party pc of 3", props, out.GetMatchmakerAdd().GetNumericProperties())
	}

	// A solo player of zeta with no zeta party is solo even if cuvara has a party
	// under the same user id.
	solo := newMemStore()
	seedPartyOf(t, solo, "cuvara", "pc", "u1", "u1", "a")
	out, err = h.BeforeMatchmakerAdd(sessionCtx("u1", "zeta"), noopLogger{}, nil, newFakeNK(solo), clientAdd("vault"))
	if err != nil {
		t.Fatalf("zeta solo err = %v", err)
	}
	if got := out.GetMatchmakerAdd().GetStringProperties()[PropPartyID]; got != "" {
		t.Errorf("zeta solo ticket carries party %q, want none", got)
	}
}

func TestAfterMatchmakerAdd(t *testing.T) {
	now := fixedNow()
	t.Run("writes the record from the rewritten properties", func(t *testing.T) {
		store := newMemStore()
		version := seedPartyOf(t, store, "cuvara", "p1", "lead", "lead", "m2")
		h := NewHooks(testTicketConfig(nil))
		nk := newFakeNK(store)
		ctx := sessionCtx("lead", "cuvara")

		in, err := h.BeforeMatchmakerAdd(ctx, noopLogger{}, nil, nk, clientAdd("crypt"))
		if err != nil {
			t.Fatalf("before: %v", err)
		}
		if err := h.AfterMatchmakerAdd(ctx, noopLogger{}, nil, nk, ticketEnv("t-1"), in); err != nil {
			t.Fatalf("after: %v", err)
		}
		rec, ok := readTicketRecord(t, store, "cuvara", "lead")
		if !ok {
			t.Fatal("ticket record not written")
		}
		want := &TicketRecord{
			Ticket: "t-1", UserID: "lead", Content: "crypt",
			PartyID: "p1", PartyVersion: version, PartySize: 2,
			CreatedAt: now.Unix(), ExpiresAt: now.Add(5 * time.Minute).Unix(),
		}
		if !reflect.DeepEqual(rec, want) {
			t.Errorf("record = %+v, want %+v", rec, want)
		}
		stored, _ := store.get(gamectx.Scoped("cuvara", TicketCollection), TicketKey, "lead")
		if stored.permissionRead != 0 || stored.permissionWrite != 0 {
			t.Errorf("record permissions = %d/%d, want 0/0", stored.permissionRead, stored.permissionWrite)
		}
	})

	t.Run("recomputes when the envelope lacks the rewritten properties", func(t *testing.T) {
		store := newMemStore()
		version := seedPartyOf(t, store, "cuvara", "p1", "lead", "lead", "m2", "m3")
		h := NewHooks(testTicketConfig(nil))
		ctx := sessionCtx("lead", "cuvara")

		// The original client envelope: its game property names another game.
		if err := h.AfterMatchmakerAdd(ctx, noopLogger{}, nil, newFakeNK(store), ticketEnv("t-2"), clientAdd("crypt")); err != nil {
			t.Fatalf("after: %v", err)
		}
		rec, ok := readTicketRecord(t, store, "cuvara", "lead")
		if !ok {
			t.Fatal("ticket record not written")
		}
		if rec.PartyID != "p1" || rec.PartyVersion != version || rec.PartySize != 3 || rec.Content != "crypt" {
			t.Errorf("record = %+v, want party p1 v%s of 3 for crypt (server values, not client values)", rec, version)
		}
	})

	t.Run("recompute refuses what the before hook would refuse", func(t *testing.T) {
		store := newMemStore()
		seedPartyOf(t, store, "cuvara", "p1", "lead", "lead", "m2")
		h := NewHooks(testTicketConfig(nil))
		err := h.AfterMatchmakerAdd(sessionCtx("m2", "cuvara"), noopLogger{}, nil, newFakeNK(store), ticketEnv("t-3"), clientAdd("crypt"))
		if !errors.Is(err, ErrNotPartyLeader) {
			t.Fatalf("err = %v, want %v", err, ErrNotPartyLeader)
		}
		if _, ok := readTicketRecord(t, store, "cuvara", "m2"); ok {
			t.Error("a record was written for a refused ticket")
		}
	})

	t.Run("a requeue overwrites the record", func(t *testing.T) {
		store := newMemStore()
		h := NewHooks(testTicketConfig(nil))
		nk := newFakeNK(store)
		ctx := sessionCtx("u1", "cuvara")
		for _, ticket := range []string{"old", "new"} {
			in, err := h.BeforeMatchmakerAdd(ctx, noopLogger{}, nil, nk, clientAdd("crypt"))
			if err != nil {
				t.Fatalf("before: %v", err)
			}
			if err := h.AfterMatchmakerAdd(ctx, noopLogger{}, nil, nk, ticketEnv(ticket), in); err != nil {
				t.Fatalf("after %s: %v", ticket, err)
			}
		}
		rec, _ := readTicketRecord(t, store, "cuvara", "u1")
		if rec == nil || rec.Ticket != "new" {
			t.Fatalf("record = %+v, want ticket new", rec)
		}
		if store.count() != 1 {
			t.Errorf("store holds %d objects, want 1 record", store.count())
		}
	})

	t.Run("a non-default game writes into its own collection", func(t *testing.T) {
		store := newMemStore()
		h := NewHooks(testTicketConfig(nil))
		nk := newFakeNK(store)
		ctx := sessionCtx("u1", "zeta")
		in, err := h.BeforeMatchmakerAdd(ctx, noopLogger{}, nil, nk, clientAdd("vault"))
		if err != nil {
			t.Fatalf("before: %v", err)
		}
		if err := h.AfterMatchmakerAdd(ctx, noopLogger{}, nil, nk, ticketEnv("t-z"), in); err != nil {
			t.Fatalf("after: %v", err)
		}
		if _, ok := readTicketRecord(t, store, "zeta", "u1"); !ok {
			t.Error("zeta record missing")
		}
		if _, ok := readTicketRecord(t, store, "cuvara", "u1"); ok {
			t.Error("a cuvara record was written for a zeta ticket")
		}
	})

	t.Run("errors", func(t *testing.T) {
		h := NewHooks(testTicketConfig(nil))
		store := newMemStore()
		ctx := sessionCtx("u1", "cuvara")
		in, err := h.BeforeMatchmakerAdd(ctx, noopLogger{}, nil, newFakeNK(store), clientAdd("crypt"))
		if err != nil {
			t.Fatalf("before: %v", err)
		}
		if err := h.AfterMatchmakerAdd(serverCtx(nil), noopLogger{}, nil, newFakeNK(store), ticketEnv("t"), in); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("no session err = %v, want %v", err, ErrUnauthenticated)
		}
		if err := h.AfterMatchmakerAdd(ctx, noopLogger{}, nil, newFakeNK(store), ticketEnv(""), in); !errors.Is(err, ErrInternal) {
			t.Errorf("empty ticket err = %v, want %v", err, ErrInternal)
		}
		store.writeErr = errStorage
		if err := h.AfterMatchmakerAdd(ctx, noopLogger{}, nil, newFakeNK(store), ticketEnv("t"), in); !errors.Is(err, ErrInternal) {
			t.Errorf("write failure err = %v, want %v", err, ErrInternal)
		}
	})
}

func TestBeforeMatchmakerRemove(t *testing.T) {
	tests := []struct {
		name       string
		ctx        context.Context
		recordUser string // owner of the seeded record
		recordGame string
		remove     string
		wantErr    error
		wantKept   bool // the seeded record must still exist afterwards
	}{
		{
			name: "deletes the caller's matching record",
			ctx:  sessionCtx("u1", "cuvara"), recordUser: "u1", recordGame: "cuvara",
			remove: "t-1", wantKept: false,
		},
		{
			name: "leaves the record when the ticket differs",
			ctx:  sessionCtx("u1", "cuvara"), recordUser: "u1", recordGame: "cuvara",
			remove: "other-ticket", wantKept: true,
		},
		{
			name: "never touches another user's record",
			ctx:  sessionCtx("u2", "cuvara"), recordUser: "u1", recordGame: "cuvara",
			remove: "t-1", wantKept: true,
		},
		{
			name: "never touches another game's record",
			ctx:  sessionCtx("u1", "zeta"), recordUser: "u1", recordGame: "cuvara",
			remove: "t-1", wantKept: true,
		},
		{
			name: "no record is not an error",
			ctx:  sessionCtx("u9", "cuvara"), recordUser: "u1", recordGame: "cuvara",
			remove: "t-1", wantKept: true,
		},
		{
			name: "no session refused",
			ctx:  serverCtx(nil), recordUser: "u1", recordGame: "cuvara",
			remove: "t-1", wantErr: ErrUnauthenticated, wantKept: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newMemStore()
			rec := &TicketRecord{Ticket: "t-1", UserID: tt.recordUser, Content: "crypt", PartySize: 1, ExpiresAt: fixedNow().Add(time.Hour).Unix()}
			value, _ := json.Marshal(rec)
			store.put(gamectx.Scoped(tt.recordGame, TicketCollection), TicketKey, tt.recordUser, string(value))
			h := NewHooks(testTicketConfig(nil))

			in := removeEnv(tt.remove)
			out, err := h.BeforeMatchmakerRemove(tt.ctx, noopLogger{}, nil, newFakeNK(store), in)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && out != in {
				t.Error("the envelope must be returned unchanged")
			}
			_, kept := store.get(gamectx.Scoped(tt.recordGame, TicketCollection), TicketKey, tt.recordUser)
			if kept != tt.wantKept {
				t.Errorf("record kept = %v, want %v", kept, tt.wantKept)
			}
		})
	}
}

func TestBeforeMatchmakerRemoveStorageFailuresDoNotBlockCancel(t *testing.T) {
	store := newMemStore()
	rec := &TicketRecord{Ticket: "t-1", UserID: "u1", Content: "crypt", PartySize: 1}
	value, _ := json.Marshal(rec)
	store.put(gamectx.Scoped("cuvara", TicketCollection), TicketKey, "u1", string(value))
	h := NewHooks(testTicketConfig(nil))
	in := removeEnv("t-1")

	store.readErr = errStorage
	if out, err := h.BeforeMatchmakerRemove(sessionCtx("u1", "cuvara"), noopLogger{}, nil, newFakeNK(store), in); err != nil || out != in {
		t.Fatalf("read failure: out=%v err=%v, want the envelope and no error", out, err)
	}
	store.readErr = nil
	store.writeErr = errStorage
	if out, err := h.BeforeMatchmakerRemove(sessionCtx("u1", "cuvara"), noopLogger{}, nil, newFakeNK(store), in); err != nil || out != in {
		t.Fatalf("delete failure: out=%v err=%v, want the envelope and no error", out, err)
	}
}

func TestBeforeMatchmakerRemoveBadEnvelope(t *testing.T) {
	h := NewHooks(testTicketConfig(nil))
	_, err := h.BeforeMatchmakerRemove(sessionCtx("u1", "cuvara"), noopLogger{}, nil, newFakeNK(newMemStore()), clientAdd("crypt"))
	if !errors.Is(err, ErrInvalidPayload) {
		t.Fatalf("err = %v, want %v", err, ErrInvalidPayload)
	}
}

func TestEscapeQueryValue(t *testing.T) {
	tests := []struct{ in, want string }{
		{"crypt", "crypt"},
		{"dun-1.a", `dun\-1\.a`},
		{"a_b", "a_b"},
		{`x" +properties.game:evil`, `x\"\ \+properties\.game\:evil`},
	}
	for _, tt := range tests {
		if got := escapeQueryValue(tt.in); got != tt.want {
			t.Errorf("escapeQueryValue(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
