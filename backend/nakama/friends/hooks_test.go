package friends

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
)

func TestDirectFriendAPIHooksRefuse(t *testing.T) {
	ctx := context.Background()
	var db *sql.DB
	var nk runtime.NakamaModule
	tests := []struct {
		name string
		call func() (interface{}, error)
	}{
		{"AddFriends", func() (interface{}, error) { return BeforeAddFriends(ctx, nil, db, nk, nil) }},
		{"DeleteFriends", func() (interface{}, error) { return BeforeDeleteFriends(ctx, nil, db, nk, nil) }},
		{"BlockFriends", func() (interface{}, error) { return BeforeBlockFriends(ctx, nil, db, nk, nil) }},
		{"ListFriends", func() (interface{}, error) { return BeforeListFriends(ctx, nil, db, nk, nil) }},
		{"ListFriendsOfFriends", func() (interface{}, error) { return BeforeListFriendsOfFriends(ctx, nil, db, nk, nil) }},
		{"ImportFacebookFriends", func() (interface{}, error) { return BeforeImportFacebookFriends(ctx, nil, db, nk, nil) }},
		{"ImportSteamFriends", func() (interface{}, error) { return BeforeImportSteamFriends(ctx, nil, db, nk, nil) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.call()
			if !errors.Is(err, ErrDirectFriendAPI) {
				t.Fatalf("err = %v, want ErrDirectFriendAPI", err)
			}
			if v := reflect.ValueOf(got); !v.IsNil() {
				t.Fatalf("request = %v, want nil", got)
			}
		})
	}
}

func TestDirectFriendAPIHooksRefuseNonNilRequest(t *testing.T) {
	got, err := BeforeAddFriends(context.Background(), nil, nil, nil, &api.AddFriendsRequest{Ids: []string{bob}})
	if !errors.Is(err, ErrDirectFriendAPI) || got != nil {
		t.Fatalf("got (%v, %v), want (nil, ErrDirectFriendAPI)", got, err)
	}
}

func TestErrDirectFriendAPICode(t *testing.T) {
	var re *runtime.Error
	if !errors.As(ErrDirectFriendAPI, &re) || re.Code != 7 || re.Message != "use the friend_* RPCs" {
		t.Fatalf("ErrDirectFriendAPI = %#v", ErrDirectFriendAPI)
	}
}

const dave = "00000000-0000-0000-0000-000000000004"

func seedEdge(f *fakeStore, game, owner, key, state string) {
	collection := gamectx.Scoped(game, FriendCollection)
	f.objects[fakeKey{collection, owner, key}] = &api.StorageObject{
		Collection: collection, UserId: owner, Key: key, Version: "1",
		Value: `{"state":"` + state + `","since":1}`, PermissionRead: 1,
	}
}

func followEnvelope(ids, names []string) *rtapi.Envelope {
	return &rtapi.Envelope{Message: &rtapi.Envelope_StatusFollow{StatusFollow: &rtapi.StatusFollow{UserIds: ids, Usernames: names}}}
}

func TestBeforeStatusFollowKeepsOnlyFriends(t *testing.T) {
	f := newFake()
	seedEdge(f, "cuvara", alice, bob, StateFriend)
	seedEdge(f, "cuvara", alice, carol, StateInviteSent)
	seedEdge(f, "cuvara", alice, dave, StateBlocked)
	seedEdge(f, "foo", alice, "00000000-0000-0000-0000-000000000005", StateFriend)
	other := "00000000-0000-0000-0000-000000000006"
	seedEdge(f, "foo", alice, other, StateFriend)
	stranger := "00000000-0000-0000-0000-000000000007"
	received := "00000000-0000-0000-0000-000000000008"
	seedEdge(f, "cuvara", alice, received, StateInviteReceived)
	// Another user's friend edge must not leak to alice.
	seedEdge(f, "cuvara", bob, stranger, StateFriend)

	in := followEnvelope([]string{bob, carol, dave, received, stranger, other, alice, bob, "not-a-uuid"}, []string{"Bob", "Zed"})
	out, err := BeforeStatusFollow(session(alice, "cuvara"), nil, nil, &fakeModule{fakeStore: f}, in)
	if err != nil {
		t.Fatal(err)
	}
	got := out.GetStatusFollow()
	if !reflect.DeepEqual(got.UserIds, []string{bob}) {
		t.Fatalf("user ids = %v, want [%s]", got.UserIds, bob)
	}
	if len(got.Usernames) != 0 {
		t.Fatalf("usernames = %v, want cleared", got.Usernames)
	}
}

func TestBeforeStatusFollowGameIsolation(t *testing.T) {
	f := newFake()
	seedEdge(f, "foo", alice, bob, StateFriend)
	out, err := BeforeStatusFollow(session(alice, "cuvara"), nil, nil, &fakeModule{fakeStore: f}, followEnvelope([]string{bob}, nil))
	if err != nil || len(out.GetStatusFollow().UserIds) != 0 {
		t.Fatalf("cuvara session got (%v, %v), want empty", out, err)
	}
	out, err = BeforeStatusFollow(session(alice, "foo"), nil, nil, &fakeModule{fakeStore: f}, followEnvelope([]string{bob}, nil))
	if err != nil || !reflect.DeepEqual(out.GetStatusFollow().UserIds, []string{bob}) {
		t.Fatalf("foo session got (%v, %v), want [bob]", out, err)
	}
}

func TestBeforeStatusFollowEmptyAllowed(t *testing.T) {
	f := newFake()
	out, err := BeforeStatusFollow(session(alice, "cuvara"), nil, nil, &fakeModule{fakeStore: f}, followEnvelope(nil, []string{"Bob"}))
	if err != nil {
		t.Fatal(err)
	}
	got := out.GetStatusFollow()
	if len(got.UserIds) != 0 || len(got.Usernames) != 0 {
		t.Fatalf("got %v, want empty", got)
	}
}

func TestBeforeStatusFollowPassesOtherEnvelopes(t *testing.T) {
	in := &rtapi.Envelope{Message: &rtapi.Envelope_StatusUnfollow{StatusUnfollow: &rtapi.StatusUnfollow{UserIds: []string{bob}}}}
	out, err := BeforeStatusFollow(context.Background(), nil, nil, nil, in)
	if err != nil || out != in || len(in.GetStatusUnfollow().UserIds) != 1 {
		t.Fatalf("got (%v, %v), want same envelope", out, err)
	}
	out, err = BeforeStatusFollow(context.Background(), nil, nil, nil, nil)
	if err != nil || out != nil {
		t.Fatalf("nil envelope got (%v, %v)", out, err)
	}
}

func TestBeforeStatusFollowErrors(t *testing.T) {
	f := newFake()
	nk := &fakeModule{fakeStore: f}
	in := func() *rtapi.Envelope { return followEnvelope([]string{bob}, nil) }
	if _, err := BeforeStatusFollow(context.WithValue(session(alice, "cuvara"), runtime.RUNTIME_CTX_USER_ID, ""), nil, nil, nk, in()); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("no user: err = %v", err)
	}
	bad := context.WithValue(session(alice, "cuvara"), runtime.RUNTIME_CTX_ENV, map[string]string{"GAMES": "bad game"})
	if _, err := BeforeStatusFollow(bad, nil, nil, nk, in()); !errors.Is(err, ErrInternal) {
		t.Fatalf("games config: err = %v", err)
	}
	if _, err := BeforeStatusFollow(session(alice, "unknown"), nil, nil, nk, in()); !errors.Is(err, gamectx.ErrGameNotAllowed) {
		t.Fatalf("unknown game: err = %v", err)
	}
	f.readErr = errors.New("db down")
	if _, err := BeforeStatusFollow(session(alice, "cuvara"), nil, nil, nk, in()); !errors.Is(err, ErrInternal) {
		t.Fatalf("read failure: err = %v", err)
	}
}

func TestFilterStatusFollowSkipsBadStorageObjects(t *testing.T) {
	f := newFake()
	collection := gamectx.Scoped("cuvara", FriendCollection)
	f.objects[fakeKey{collection, alice, bob}] = &api.StorageObject{Collection: collection, UserId: alice, Key: bob, Value: "{", Version: "1"}
	seedEdge(f, "cuvara", alice, carol, StateFriend)
	follow := &rtapi.StatusFollow{UserIds: []string{bob, carol}}
	if err := filterStatusFollow(context.Background(), f, "cuvara", alice, follow); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(follow.UserIds, []string{carol}) {
		t.Fatalf("user ids = %v, want [carol]", follow.UserIds)
	}
}
