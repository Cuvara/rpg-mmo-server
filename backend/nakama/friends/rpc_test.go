package friends

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/runtime"
)

func session(user, game string) context.Context {
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_ENV, map[string]string{"GAMES": "cuvara,foo"})
	ctx = context.WithValue(ctx, runtime.RUNTIME_CTX_USER_ID, user)
	return context.WithValue(ctx, runtime.RUNTIME_CTX_VARS, map[string]string{gamectx.VarGame: game})
}

type rpcHandler func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, string) (string, error)

func TestRPCValidation(t *testing.T) {
	for _, tc := range []struct {
		name, payload string
		ctx           context.Context
		want          error
	}{
		{"unauthenticated", `{}`, session("", "cuvara"), ErrUnauthenticated},
		{"malformed", `{`, session(alice, "cuvara"), ErrInvalidPayload},
		{"array", `[]`, session(alice, "cuvara"), ErrInvalidPayload},
		{"null", `null`, session(alice, "cuvara"), ErrInvalidPayload},
		{"game mismatch", `{"user_id":"` + bob + `","game_id":"foo"}`, session(alice, "cuvara"), gamectx.ErrGameMismatch},
		{"invalid game", `{"user_id":"` + bob + `"}`, session(alice, "unknown"), gamectx.ErrGameNotAllowed},
		{"missing target", `{}`, session(alice, "cuvara"), ErrInvalidUserID},
		{"self", `{"user_id":"` + alice + `"}`, session(alice, "cuvara"), ErrSelf},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A separate user key per validation subtest avoids sharing limiter usage.
			ctx := tc.ctx
			if tc.want != ErrSelf && tc.want != ErrUnauthenticated {
				ctx = context.WithValue(ctx, runtime.RUNTIME_CTX_USER_ID, "validation-"+tc.name)
			}
			f := newFake()
			_, err := FriendAddRPC(ctx, nil, nil, &fakeModule{fakeStore: f}, tc.payload)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error=%v; want %v", err, tc.want)
			}
			if f.updates != 0 {
				t.Fatal("validation wrote storage")
			}
		})
	}
}

func TestAllRPCsRequireSession(t *testing.T) {
	for _, handler := range []rpcHandler{FriendAddRPC, FriendAcceptRPC, FriendRemoveRPC, FriendBlockRPC, FriendListRPC} {
		_, err := handler(context.Background(), nil, nil, nil, `{}`)
		if !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("error=%v", err)
		}
	}
}

func TestRPCFlow(t *testing.T) {
	f := newFake()
	module := &fakeModule{fakeStore: f}
	for _, tc := range []struct {
		handler     rpcHandler
		a, b, state string
	}{
		{FriendAddRPC, alice, bob, StateInviteSent},
		{FriendAcceptRPC, bob, alice, StateFriend},
		{FriendBlockRPC, alice, bob, StateBlocked},
		{FriendRemoveRPC, alice, bob, ""},
	} {
		raw, err := tc.handler(session(tc.a, "foo"), nil, nil, module, `{"user_id":"`+tc.b+`","game_id":"foo"}`)
		if err != nil {
			t.Fatal(err)
		}
		var result MutationResponse
		if err := json.Unmarshal([]byte(raw), &result); err != nil {
			t.Fatal(err)
		}
		if result.UserID != tc.b || result.State != tc.state {
			t.Fatalf("response=%s", raw)
		}
	}
}

func TestListGameIsolationAndPagination(t *testing.T) {
	f := newFake()
	module := &fakeModule{fakeStore: f}
	mustMutate(t, f, Add, "cuvara", alice, bob, StateInviteSent)
	mustMutate(t, f, Add, "cuvara", alice, carol, StateInviteSent)
	mustMutate(t, f, Block, "foo", alice, bob, StateBlocked)
	for _, tc := range []struct {
		game, state string
		count       int
	}{
		{"cuvara", StateInviteSent, 2}, {"foo", StateBlocked, 1},
	} {
		before := f.lookups
		raw, err := FriendListRPC(session(alice, tc.game), nil, nil, module, `{}`)
		if err != nil {
			t.Fatal(err)
		}
		var result ListResponse
		if err := json.Unmarshal([]byte(raw), &result); err != nil {
			t.Fatal(err)
		}
		if len(result.Friends) != tc.count || result.Cursor != "" || f.lookups != before+1 {
			t.Fatalf("list=%s lookups=%d", raw, f.lookups-before)
		}
		for _, friend := range result.Friends {
			if friend.State != tc.state || friend.Username == "" || friend.Since != testNow.Unix() {
				t.Fatalf("friend=%+v", friend)
			}
		}
	}
	first, err := List(context.Background(), f, "cuvara", alice, ListRequest{Limit: 1})
	if err != nil || len(first.Friends) != 1 || first.Cursor == "" {
		t.Fatalf("first=%+v, %v", first, err)
	}
	second, err := List(context.Background(), f, "cuvara", alice, ListRequest{Limit: 1, Cursor: first.Cursor})
	if err != nil || len(second.Friends) != 1 || second.Cursor != "" || second.Friends[0].UserID == first.Friends[0].UserID {
		t.Fatalf("second=%+v, %v", second, err)
	}
	filtered, err := List(context.Background(), f, "cuvara", alice, ListRequest{Limit: 1, State: StateFriend})
	if err != nil || len(filtered.Friends) != 0 || filtered.Cursor == "" {
		t.Fatalf("filtered=%+v, %v", filtered, err)
	}
	own, err := List(context.Background(), f, "cuvara", bob, ListRequest{})
	if err != nil || len(own.Friends) != 1 || own.Friends[0].UserID != alice || own.Friends[0].State != StateInviteReceived {
		t.Fatalf("own=%+v, %v", own, err)
	}
	if _, err := List(context.Background(), f, "foo", alice, ListRequest{Cursor: first.Cursor}); err == nil {
		t.Fatal("cross-game cursor accepted")
	}
}

func TestListValidationAndFailures(t *testing.T) {
	for _, payload := range []string{`{"state":"other"}`, `{"limit":101}`, `{"limit":-1}`, `{"limit":"1"}`} {
		_, err := FriendListRPC(session("list-validation-"+payload, "cuvara"), nil, nil, &fakeModule{fakeStore: newFake()}, payload)
		if !errors.Is(err, ErrInvalidPayload) {
			t.Fatalf("%s: %v", payload, err)
		}
	}
	f := newFake()
	f.listErr = errors.New("storage detail")
	if _, err := FriendListRPC(session("list-failure", "cuvara"), nil, nil, &fakeModule{fakeStore: f}, `{}`); !errors.Is(err, ErrInternal) {
		t.Fatalf("error=%v", err)
	}
	ctx := context.WithValue(session("config-failure", "cuvara"), runtime.RUNTIME_CTX_ENV, map[string]string{"GAMES": "bad game"})
	if _, err := FriendListRPC(ctx, nil, nil, &fakeModule{fakeStore: newFake()}, `{}`); !errors.Is(err, ErrInternal) {
		t.Fatalf("config error=%v", err)
	}
	if _, err := FriendListRPC(session("list-mismatch", "cuvara"), nil, nil, &fakeModule{fakeStore: newFake()}, `{"game_id":"foo"}`); !errors.Is(err, gamectx.ErrGameMismatch) {
		t.Fatalf("mismatch=%v", err)
	}
	raw, err := FriendListRPC(session("empty-list", "foo"), nil, nil, &fakeModule{fakeStore: newFake()}, `{}`)
	if err != nil || raw != `{"friends":[],"cursor":""}` {
		t.Fatalf("empty=%s, %v", raw, err)
	}
}

func TestSharedWriteAndSeparateListLimit(t *testing.T) {
	f := newFake()
	module := &fakeModule{fakeStore: f}
	ctx := session("rate-limit-user", "cuvara")
	handlers := []rpcHandler{FriendAddRPC, FriendAcceptRPC, FriendRemoveRPC, FriendBlockRPC}
	for i := 0; i < FriendWriteBurst; i++ {
		// Invalid target avoids storage writes while still spending a request token.
		if _, err := handlers[i%len(handlers)](ctx, nil, nil, module, `{}`); !errors.Is(err, ErrInvalidUserID) {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	if _, err := FriendBlockRPC(ctx, nil, nil, module, `{}`); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("write limit=%v", err)
	}
	for i := 0; i < FriendListBurst; i++ {
		if _, err := FriendListRPC(ctx, nil, nil, module, `{}`); err != nil {
			t.Fatalf("list %d: %v", i, err)
		}
	}
	if _, err := FriendListRPC(ctx, nil, nil, module, `{}`); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("list limit=%v", err)
	}
}
