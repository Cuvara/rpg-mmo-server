package matchmaking

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/runtime"
)

const (
	testMatchID  = "0123456789abcdef0123456789abcdef"
	otherMatchID = "fedcba9876543210fedcba9876543210"
)

// seedMatch stores a match record under game's match collection, system-owned.
func seedMatch(t *testing.T, store *memStore, game string, m *Match) {
	t.Helper()
	value, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal match: %v", err)
	}
	store.put(gamectx.Scoped(game, MatchCollection), m.ID, "", string(value))
}

func testMatch(game string) *Match {
	now := fixedNow().Unix()
	return &Match{
		ID: testMatchID, GameID: game, Content: testContent,
		Members: []string{"u1", "u2", "u3"}, Tickets: []string{"t1", "t2"},
		CreatedAt: now - 10, ExpiresAt: now + 110,
	}
}

func rpcPayload(t *testing.T, gameID, matchID string) string {
	t.Helper()
	b, err := json.Marshal(MatchGetRequest{GameID: gameID, MatchID: matchID})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return string(b)
}

func TestMatchGetRPC(t *testing.T) {
	expiredAt := func(delta int64) *Match {
		m := testMatch("cuvara")
		m.ExpiresAt = fixedNow().Unix() + delta
		return m
	}
	tests := []struct {
		name    string
		seed    map[string]*Match // game -> record
		ctx     context.Context
		payload func(t *testing.T) string
		want    *MatchGetResponse
		wantErr *runtime.Error
	}{
		{
			name:    "found in the default game",
			seed:    map[string]*Match{"cuvara": testMatch("cuvara")},
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "", testMatchID) },
			want: &MatchGetResponse{
				MatchID: testMatchID, GameID: "cuvara", Content: testContent,
				Members:   []string{"u1", "u2", "u3"},
				CreatedAt: fixedNow().Unix() - 10, ExpiresAt: fixedNow().Unix() + 110,
			},
		},
		{
			name:    "m: prefix accepted",
			seed:    map[string]*Match{"cuvara": testMatch("cuvara")},
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "cuvara", MatchPartyPrefix+testMatchID) },
			want: &MatchGetResponse{
				MatchID: testMatchID, GameID: "cuvara", Content: testContent,
				Members:   []string{"u1", "u2", "u3"},
				CreatedAt: fixedNow().Unix() - 10, ExpiresAt: fixedNow().Unix() + 110,
			},
		},
		{
			name:    "found in another game by payload game_id",
			seed:    map[string]*Match{"zeta": testMatch("zeta")},
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "zeta", testMatchID) },
			want: &MatchGetResponse{
				MatchID: testMatchID, GameID: "zeta", Content: testContent,
				Members:   []string{"u1", "u2", "u3"},
				CreatedAt: fixedNow().Unix() - 10, ExpiresAt: fixedNow().Unix() + 110,
			},
		},
		{
			name:    "last second before expiry still answers",
			seed:    map[string]*Match{"cuvara": expiredAt(1)},
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "cuvara", testMatchID) },
			want: &MatchGetResponse{
				MatchID: testMatchID, GameID: "cuvara", Content: testContent,
				Members:   []string{"u1", "u2", "u3"},
				CreatedAt: fixedNow().Unix() - 10, ExpiresAt: fixedNow().Unix() + 1,
			},
		},
		{
			name:    "expired exactly at expires_at",
			seed:    map[string]*Match{"cuvara": expiredAt(0)},
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "cuvara", testMatchID) },
			wantErr: ErrMatchExpired,
		},
		{
			name:    "expired long ago",
			seed:    map[string]*Match{"cuvara": expiredAt(-3600)},
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "cuvara", MatchPartyPrefix+testMatchID) },
			wantErr: ErrMatchExpired,
		},
		{
			name:    "unknown match",
			seed:    map[string]*Match{"cuvara": testMatch("cuvara")},
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "cuvara", otherMatchID) },
			wantErr: ErrMatchNotFound,
		},
		{
			name:    "record under cuvara, request names zeta",
			seed:    map[string]*Match{"cuvara": testMatch("cuvara")},
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "zeta", testMatchID) },
			wantErr: ErrMatchNotFound,
		},
		{
			name:    "record under zeta, request names the default game",
			seed:    map[string]*Match{"zeta": testMatch("zeta")},
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "", testMatchID) },
			wantErr: ErrMatchNotFound,
		},
		{
			name: "record stored in a game collection with another game_id inside",
			seed: map[string]*Match{"zeta": func() *Match {
				m := testMatch("cuvara")
				return m
			}()},
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "zeta", testMatchID) },
			wantErr: ErrMatchNotFound,
		},
		{
			name:    "game not in GAMES",
			seed:    map[string]*Match{"cuvara": testMatch("cuvara")},
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "ghost", testMatchID) },
			wantErr: ErrMatchNotFound,
		},
		{
			name:    "invalid GAMES configuration",
			seed:    map[string]*Match{"cuvara": testMatch("cuvara")},
			ctx:     serverCtx(map[string]string{gamectx.EnvGames: "bad game!"}),
			payload: func(t *testing.T) string { return rpcPayload(t, "", testMatchID) },
			wantErr: ErrInternal,
		},
		{
			name:    "client session refused",
			seed:    map[string]*Match{"cuvara": testMatch("cuvara")},
			ctx:     sessionCtx("u1", "cuvara"),
			payload: func(t *testing.T) string { return rpcPayload(t, "", testMatchID) },
			wantErr: ErrServerOnly,
		},
		{
			name: "client session refused before the payload is read",
			ctx:  sessionCtx("u1", "cuvara"),
			payload: func(*testing.T) string {
				return "not json"
			},
			wantErr: ErrServerOnly,
		},
		{
			name:    "empty payload",
			ctx:     serverCtx(nil),
			payload: func(*testing.T) string { return "" },
			wantErr: ErrInvalidPayload,
		},
		{
			name:    "malformed JSON",
			ctx:     serverCtx(nil),
			payload: func(*testing.T) string { return "{" },
			wantErr: ErrInvalidPayload,
		},
		{
			name:    "wrong JSON shape",
			ctx:     serverCtx(nil),
			payload: func(*testing.T) string { return `[1,2]` },
			wantErr: ErrInvalidPayload,
		},
		{
			name:    "match_id missing",
			ctx:     serverCtx(nil),
			payload: func(*testing.T) string { return `{"game_id":"cuvara"}` },
			wantErr: ErrMatchIDRequired,
		},
		{
			name:    "bare m: prefix",
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "", MatchPartyPrefix) },
			wantErr: ErrMatchNotFound,
		},
		{
			name:    "match id too short",
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "", "abc123") },
			wantErr: ErrMatchNotFound,
		},
		{
			name:    "match id with upper case",
			seed:    map[string]*Match{"cuvara": testMatch("cuvara")},
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "", "0123456789ABCDEF0123456789ABCDEF") },
			wantErr: ErrMatchNotFound,
		},
		{
			name:    "match id with a storage party id shape",
			ctx:     serverCtx(nil),
			payload: func(t *testing.T) string { return rpcPayload(t, "", "../match") },
			wantErr: ErrMatchNotFound,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newScene(t)
			for game, m := range tc.seed {
				seedMatch(t, s.store, game, m)
			}
			out, err := s.hooks.MatchGetRPC(tc.ctx, noopLogger{}, nil, s.nk, tc.payload(t))
			if tc.wantErr != nil {
				if err != tc.wantErr { //nolint:errorlint // runtime errors are compared by identity
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if out != "" {
					t.Errorf("body = %q on error, want empty", out)
				}
				return
			}
			if err != nil {
				t.Fatalf("MatchGetRPC: %v", err)
			}
			var got MatchGetResponse
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("decode %q: %v", out, err)
			}
			if !reflect.DeepEqual(&got, tc.want) {
				t.Errorf("response = %+v, want %+v", got, *tc.want)
			}
		})
	}
}

func TestMatchGetResponseWireNames(t *testing.T) {
	s := newScene(t)
	seedMatch(t, s.store, "cuvara", testMatch("cuvara"))
	out, err := s.hooks.MatchGetRPC(serverCtx(nil), noopLogger{}, nil, s.nk, rpcPayload(t, "", testMatchID))
	if err != nil {
		t.Fatalf("MatchGetRPC: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for _, key := range []string{"match_id", "game_id", "content", "members", "created_at", "expires_at"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("response has no %q field: %s", key, out)
		}
	}
	if len(raw) != 6 {
		t.Errorf("response has %d fields, want 6: %s", len(raw), out)
	}
}

func TestMatchGetEmptyMembersIsAnArray(t *testing.T) {
	s := newScene(t)
	m := testMatch("cuvara")
	m.Members = nil
	seedMatch(t, s.store, "cuvara", m)
	out, err := s.hooks.MatchGetRPC(serverCtx(nil), noopLogger{}, nil, s.nk, rpcPayload(t, "", testMatchID))
	if err != nil {
		t.Fatalf("MatchGetRPC: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if string(raw["members"]) != "[]" {
		t.Errorf("members = %s, want []", raw["members"])
	}
}

func TestMatchGetStorageErrorIsInternal(t *testing.T) {
	s := newScene(t)
	seedMatch(t, s.store, "cuvara", testMatch("cuvara"))
	s.store.readErr = errStorage
	out, err := s.hooks.MatchGetRPC(serverCtx(nil), noopLogger{}, nil, s.nk, rpcPayload(t, "", testMatchID))
	if err != ErrInternal { //nolint:errorlint // runtime errors are compared by identity
		t.Fatalf("err = %v, want ErrInternal", err)
	}
	if out != "" {
		t.Errorf("body = %q, want empty", out)
	}
}

// TestMatchedThenMatchGet runs the two halves together: the record the hook
// writes is the record match_get answers, with the same match id, members and
// 120 s window, and it stops answering once the window has passed.
func TestMatchedThenMatchGet(t *testing.T) {
	s := newScene(t)
	entries := toEntries(
		s.party("cuvara", "p1", "t1", "u1", "u2", "u3"),
		s.solo("cuvara", "u4", "t4"),
	)
	if _, err := s.hooks.Matched(context.Background(), noopLogger{}, nil, s.nk, entries); err != nil {
		t.Fatalf("Matched: %v", err)
	}
	matches := s.matches("cuvara")
	if len(matches) != 1 {
		t.Fatalf("%d match records, want 1", len(matches))
	}
	id := matches[0].ID

	out, err := s.hooks.MatchGetRPC(serverCtx(nil), noopLogger{}, nil, s.nk, rpcPayload(t, "", MatchPartyPrefix+id))
	if err != nil {
		t.Fatalf("MatchGetRPC: %v", err)
	}
	var got MatchGetResponse
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.MatchID != id || !reflect.DeepEqual(got.Members, []string{"u1", "u2", "u3", "u4"}) ||
		got.ExpiresAt != got.CreatedAt+120 {
		t.Errorf("response = %+v, want match %s with 4 members and a 120 s window", got, id)
	}

	// The window closes: the same hooks with a clock 120 s later refuse.
	cfg := testConfig()
	cfg.Now = func() time.Time { return fixedNow().Add(MatchWindow) }
	late := NewHooks(cfg)
	if _, err := late.MatchGetRPC(serverCtx(nil), noopLogger{}, nil, s.nk, rpcPayload(t, "", id)); err != ErrMatchExpired { //nolint:errorlint // identity
		t.Errorf("err after the window = %v, want ErrMatchExpired", err)
	}
}
