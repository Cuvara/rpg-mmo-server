package friends

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
)

// recordingInitializer overrides only the Register methods used by Register and
// records their names in call order. Any other Initializer method would panic on the
// nil embedded interface, which proves Register uses nothing else.
type recordingInitializer struct {
	runtime.Initializer
	calls  []string
	rpcIDs []string
	rtIDs  []string
	failOn string
	err    error
}

func (r *recordingInitializer) record(name string) error {
	r.calls = append(r.calls, name)
	if name == r.failOn {
		return r.err
	}
	return nil
}

func (r *recordingInitializer) RegisterRpc(id string, _ func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, string) (string, error)) error {
	r.rpcIDs = append(r.rpcIDs, id)
	return r.record("RegisterRpc:" + id)
}

func (r *recordingInitializer) RegisterBeforeRt(id string, _ func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *rtapi.Envelope) (*rtapi.Envelope, error)) error {
	r.rtIDs = append(r.rtIDs, id)
	return r.record("RegisterBeforeRt:" + id)
}

func (r *recordingInitializer) RegisterBeforeAddFriends(func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.AddFriendsRequest) (*api.AddFriendsRequest, error)) error {
	return r.record("RegisterBeforeAddFriends")
}

func (r *recordingInitializer) RegisterBeforeDeleteFriends(func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.DeleteFriendsRequest) (*api.DeleteFriendsRequest, error)) error {
	return r.record("RegisterBeforeDeleteFriends")
}

func (r *recordingInitializer) RegisterBeforeBlockFriends(func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.BlockFriendsRequest) (*api.BlockFriendsRequest, error)) error {
	return r.record("RegisterBeforeBlockFriends")
}

func (r *recordingInitializer) RegisterBeforeListFriends(func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.ListFriendsRequest) (*api.ListFriendsRequest, error)) error {
	return r.record("RegisterBeforeListFriends")
}

func (r *recordingInitializer) RegisterBeforeListFriendsOfFriends(func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.ListFriendsOfFriendsRequest) (*api.ListFriendsOfFriendsRequest, error)) error {
	return r.record("RegisterBeforeListFriendsOfFriends")
}

func (r *recordingInitializer) RegisterBeforeImportFacebookFriends(func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.ImportFacebookFriendsRequest) (*api.ImportFacebookFriendsRequest, error)) error {
	return r.record("RegisterBeforeImportFacebookFriends")
}

func (r *recordingInitializer) RegisterBeforeImportSteamFriends(func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.ImportSteamFriendsRequest) (*api.ImportSteamFriendsRequest, error)) error {
	return r.record("RegisterBeforeImportSteamFriends")
}

func TestRegisterRegistersAllRPCsAndHooks(t *testing.T) {
	r := &recordingInitializer{}
	if err := Register(r); err != nil {
		t.Fatal(err)
	}
	wantRPCs := []string{"friend_add", "friend_accept", "friend_remove", "friend_block", "friend_list"}
	if !reflect.DeepEqual(r.rpcIDs, wantRPCs) {
		t.Fatalf("rpcs = %v, want %v", r.rpcIDs, wantRPCs)
	}
	if !reflect.DeepEqual(r.rtIDs, []string{"StatusFollow"}) {
		t.Fatalf("rt hooks = %v, want [StatusFollow]", r.rtIDs)
	}
	wantHooks := []string{
		"RegisterBeforeAddFriends", "RegisterBeforeDeleteFriends", "RegisterBeforeBlockFriends",
		"RegisterBeforeListFriends", "RegisterBeforeListFriendsOfFriends",
		"RegisterBeforeImportFacebookFriends", "RegisterBeforeImportSteamFriends",
	}
	seen := make(map[string]int)
	for _, c := range r.calls {
		seen[c]++
	}
	for _, h := range wantHooks {
		if seen[h] != 1 {
			t.Errorf("%s registered %d times, want 1", h, seen[h])
		}
	}
	if len(r.calls) != 5+len(wantHooks)+1 {
		t.Fatalf("total registrations = %d (%v), want 13", len(r.calls), r.calls)
	}
}

func TestRegisterWrapsFailures(t *testing.T) {
	boom := errors.New("boom")
	for _, failOn := range []string{
		"RegisterRpc:friend_add", "RegisterRpc:friend_list",
		"RegisterBeforeAddFriends", "RegisterBeforeDeleteFriends", "RegisterBeforeBlockFriends",
		"RegisterBeforeListFriends", "RegisterBeforeListFriendsOfFriends",
		"RegisterBeforeImportFacebookFriends", "RegisterBeforeImportSteamFriends",
		"RegisterBeforeRt:StatusFollow",
	} {
		t.Run(failOn, func(t *testing.T) {
			r := &recordingInitializer{failOn: failOn, err: boom}
			err := Register(r)
			if !errors.Is(err, boom) {
				t.Fatalf("err = %v, want wrapped boom", err)
			}
			if err == boom {
				t.Fatal("error not wrapped with context")
			}
			if last := r.calls[len(r.calls)-1]; last != failOn {
				t.Fatalf("registration continued past failure: last call %s", last)
			}
		})
	}
}
