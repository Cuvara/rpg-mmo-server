package admin

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/character"
	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	searchUserA = "11111111-1111-4111-8111-111111111111"
	searchUserB = "22222222-2222-4222-8222-222222222222"
)

// searchFake adds the two user lookups to nkfake.
type searchFake struct {
	*nkfake.Fake
	users       []*api.User
	idErr       error
	usernameErr error
	idCalls     [][]string
	nameCalls   [][]string
}

func newSearchFake(users ...*api.User) *searchFake {
	return &searchFake{Fake: nkfake.New(), users: users}
}

func (f *searchFake) UsersGetId(_ context.Context, ids, _ []string) ([]*api.User, error) {
	f.idCalls = append(f.idCalls, ids)
	if f.idErr != nil {
		return nil, f.idErr
	}
	var out []*api.User
	for _, id := range ids {
		for _, u := range f.users {
			if u.Id == id {
				out = append(out, u)
			}
		}
	}
	return out, nil
}

func (f *searchFake) UsersGetUsername(_ context.Context, names []string) ([]*api.User, error) {
	f.nameCalls = append(f.nameCalls, names)
	if f.usernameErr != nil {
		return nil, f.usernameErr
	}
	var out []*api.User
	for _, name := range names {
		for _, u := range f.users {
			if u.Username == name {
				out = append(out, u)
			}
		}
	}
	return out, nil
}

func searchUser(id, username string) *api.User {
	return &api.User{Id: id, Username: username, DisplayName: username + " display",
		CreateTime: timestamppb.New(fixedNow()), Online: id == searchUserA}
}

func seedSearchRoster(t *testing.T, nk *nkfake.Fake, game, userID string, characters ...character.Character) {
	t.Helper()
	nk.Put(gamectx.Scoped(game, character.Collection), character.RosterKey, userID,
		mustJSON(t, character.Roster{Characters: characters}))
}

func search(t *testing.T, nk *searchFake, req econ.PlayerSearchRequest) (string, error) {
	t.Helper()
	return playerSearchCore(serverContext(), noopLogger{}, nk, mustJSON(t, req))
}

func TestPlayerSearchRejectsSessionsBeforeParsing(t *testing.T) {
	markers := []struct {
		name  string
		key   string
		value interface{}
	}{
		{"user", runtime.RUNTIME_CTX_USER_ID, "player"},
		{"session", runtime.RUNTIME_CTX_SESSION_ID, "session"},
		{"expiry", runtime.RUNTIME_CTX_USER_SESSION_EXP, int64(1)},
	}
	for _, marker := range markers {
		t.Run(marker.name, func(t *testing.T) {
			nk := newSearchFake(searchUser(searchUserA, "alice"))
			ctx := context.WithValue(serverContext(), marker.key, marker.value)
			_, err := playerSearchCore(ctx, noopLogger{}, nk, "malformed")
			if !errors.Is(err, econ.ErrServerOnly) || econ.CodeOf(err) != econ.CodePermissionDenied {
				t.Fatalf("want server-only (7), got %v", err)
			}
			if len(nk.idCalls) != 0 || len(nk.nameCalls) != 0 || nk.Calls(nkfake.MethodStorageRead) != 0 {
				t.Fatal("refused session reached Nakama")
			}
		})
	}
}

func TestPlayerSearchRejectsMalformedPayloads(t *testing.T) {
	for _, payload := range []string{"", "{", "null", "[]", `{"query":5}`} {
		t.Run(payload, func(t *testing.T) {
			_, err := playerSearchCore(serverContext(), noopLogger{}, newSearchFake(), payload)
			assertError(t, err, econ.CodeInvalidArgument, econ.ReasonInvalidPayload)
		})
	}
}

func TestPlayerSearchRejectsBadQuery(t *testing.T) {
	cases := []struct{ name, query string }{
		{"empty", ""},
		{"whitespace", " \t\n "},
		{"oversized", strings.Repeat("a", econ.MaxPlayerSearchQueryLen+1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nk := newSearchFake(searchUser(searchUserA, "alice"))
			_, err := search(t, nk, econ.PlayerSearchRequest{Query: tc.query})
			assertError(t, err, econ.CodeInvalidArgument, econ.ReasonInvalidField)
			if err.Error() != "invalid_field: query" {
				t.Fatalf("want invalid_field: query, got %v", err)
			}
			if len(nk.idCalls) != 0 || len(nk.nameCalls) != 0 {
				t.Fatal("bad query reached Nakama")
			}
		})
	}
}

func TestPlayerSearchMatching(t *testing.T) {
	alice := searchUser(searchUserA, "alice")
	bob := searchUser(searchUserB, "bob")
	// A user whose username is another user's id, to prove ordering and
	// that the same user is not listed twice.
	impostor := searchUser("33333333-3333-4333-8333-333333333333", searchUserA)
	selfNamed := searchUser(searchUserB, searchUserB)

	cases := []struct {
		name      string
		users     []*api.User
		query     string
		want      []string
		wantIDGet bool
	}{
		{"by user id", []*api.User{alice, bob}, searchUserA, []string{searchUserA}, true},
		{"by user id, padded", []*api.User{alice, bob}, "  " + searchUserA + " ", []string{searchUserA}, true},
		{"by username", []*api.User{alice, bob}, "bob", []string{searchUserB}, false},
		{"same user by id and username is deduped", []*api.User{selfNamed}, searchUserB, []string{searchUserB}, true},
		{"id match first, then username match", []*api.User{impostor, alice}, searchUserA,
			[]string{searchUserA, "33333333-3333-4333-8333-333333333333"}, true},
		{"unknown uuid", []*api.User{alice}, "99999999-9999-4999-8999-999999999999", []string{}, true},
		{"no match", []*api.User{alice, bob}, "nobody", []string{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nk := newSearchFake(tc.users...)
			out, err := search(t, nk, econ.PlayerSearchRequest{Query: tc.query})
			got := readResponse[econ.PlayerSearchResponse](t, out, err)
			ids := []string{}
			for _, p := range got.Players {
				ids = append(ids, p.UserID)
			}
			if !reflect.DeepEqual(ids, tc.want) {
				t.Fatalf("players = %v, want %v", ids, tc.want)
			}
			if (len(nk.idCalls) != 0) != tc.wantIDGet {
				t.Fatalf("UsersGetId calls = %v, want called=%v", nk.idCalls, tc.wantIDGet)
			}
			if len(nk.nameCalls) != 1 {
				t.Fatalf("UsersGetUsername calls = %d, want 1", len(nk.nameCalls))
			}
		})
	}
}

func TestPlayerSearchSummaryFields(t *testing.T) {
	nk := newSearchFake(searchUser(searchUserA, "alice"))
	out, err := search(t, nk, econ.PlayerSearchRequest{Query: "alice"})
	got := readResponse[econ.PlayerSearchResponse](t, out, err)
	want := econ.PlayerSummary{UserID: searchUserA, Username: "alice", DisplayName: "alice display",
		CreateTime: fixedNow().Unix(), Online: true, Characters: []econ.PlayerCharacter{}}
	if len(got.Players) != 1 || !reflect.DeepEqual(got.Players[0], want) {
		t.Fatalf("summary = %+v, want %+v", got.Players, want)
	}
}

func TestPlayerSearchNoMatchIsEmptyArray(t *testing.T) {
	nk := newSearchFake(searchUser(searchUserA, "alice"))
	out, err := search(t, nk, econ.PlayerSearchRequest{Query: "nobody"})
	if err != nil || out != `{"players":[]}` {
		t.Fatalf("got %q, %v; want {\"players\":[]}", out, err)
	}
}

func TestPlayerSearchEmptyRosterIsEmptyArray(t *testing.T) {
	nk := newSearchFake(searchUser(searchUserA, "alice"))
	out, err := search(t, nk, econ.PlayerSearchRequest{Query: "alice"})
	if err != nil || !strings.Contains(out, `"characters":[]`) {
		t.Fatalf("got %q, %v; want empty characters array", out, err)
	}
}

func TestPlayerSearchListsRosterOfResolvedGameOnly(t *testing.T) {
	nk := newSearchFake(searchUser(searchUserA, "alice"))
	// Stored out of slot order to prove slot ordering.
	seedSearchRoster(t, nk.Fake, "cuvara", searchUserA,
		character.Character{ID: "c-2", Name: "Second", Slot: 2},
		character.Character{ID: "c-0", Name: "First", Slot: 0})
	seedSearchRoster(t, nk.Fake, "beta", searchUserA,
		character.Character{ID: "b-1", Name: "BetaOne", Slot: 1})

	cases := []struct {
		name   string
		gameID string
		want   []econ.PlayerCharacter
	}{
		{"default game", "", []econ.PlayerCharacter{{CharacterID: "c-0", Name: "First", Slot: 0},
			{CharacterID: "c-2", Name: "Second", Slot: 2}}},
		{"explicit default game", "cuvara", []econ.PlayerCharacter{{CharacterID: "c-0", Name: "First", Slot: 0},
			{CharacterID: "c-2", Name: "Second", Slot: 2}}},
		{"other game", "beta", []econ.PlayerCharacter{{CharacterID: "b-1", Name: "BetaOne", Slot: 1}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := search(t, nk, econ.PlayerSearchRequest{GameID: tc.gameID, Query: "alice"})
			got := readResponse[econ.PlayerSearchResponse](t, out, err)
			if len(got.Players) != 1 || !reflect.DeepEqual(got.Players[0].Characters, tc.want) {
				t.Fatalf("characters = %+v, want %+v", got.Players, tc.want)
			}
		})
	}
}

func TestPlayerSearchRefusesGameOutsideAllowList(t *testing.T) {
	nk := newSearchFake(searchUser(searchUserA, "alice"))
	_, err := search(t, nk, econ.PlayerSearchRequest{GameID: "gamma", Query: "alice"})
	if !errors.Is(err, gamectx.ErrGameNotAllowed) {
		t.Fatalf("want game not allowed, got %v", err)
	}
	if len(nk.idCalls) != 0 || len(nk.nameCalls) != 0 {
		t.Fatal("refused game reached Nakama")
	}
}

func TestPlayerSearchNakamaErrorsAreInternal(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name  string
		query string
		setup func(nk *searchFake)
	}{
		{"UsersGetId", searchUserA, func(nk *searchFake) { nk.idErr = boom }},
		{"UsersGetUsername", "alice", func(nk *searchFake) { nk.usernameErr = boom }},
		{"roster read", "alice", func(nk *searchFake) { nk.FailOn(nkfake.MethodStorageRead, boom, -1) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nk := newSearchFake(searchUser(searchUserA, "alice"))
			tc.setup(nk)
			out, err := search(t, nk, econ.PlayerSearchRequest{Query: tc.query})
			if !errors.Is(err, econ.ErrInternal) || econ.CodeOf(err) != econ.CodeInternal || out != "" {
				t.Fatalf("want internal (13), got %q, %v", out, err)
			}
		})
	}
}
