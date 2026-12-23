package guild

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"testing"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

func TestDirectGroupHooksRefuse(t *testing.T) {
	ctx := context.Background()
	var logger runtime.Logger = noopLogger{}
	var db *sql.DB
	var nk runtime.NakamaModule

	// Each case returns the hook's (output is nil, error) pair.
	tests := []struct {
		name string
		call func() (isNil bool, err error)
	}{
		{"CreateGroup", func() (bool, error) {
			out, err := BeforeCreateGroup(ctx, logger, db, nk, &api.CreateGroupRequest{Name: "g"})
			return out == nil, err
		}},
		{"UpdateGroup", func() (bool, error) {
			out, err := BeforeUpdateGroup(ctx, logger, db, nk, &api.UpdateGroupRequest{GroupId: "g"})
			return out == nil, err
		}},
		{"DeleteGroup", func() (bool, error) {
			out, err := BeforeDeleteGroup(ctx, logger, db, nk, &api.DeleteGroupRequest{GroupId: "g"})
			return out == nil, err
		}},
		{"JoinGroup", func() (bool, error) {
			out, err := BeforeJoinGroup(ctx, logger, db, nk, &api.JoinGroupRequest{GroupId: "g"})
			return out == nil, err
		}},
		{"LeaveGroup", func() (bool, error) {
			out, err := BeforeLeaveGroup(ctx, logger, db, nk, &api.LeaveGroupRequest{GroupId: "g"})
			return out == nil, err
		}},
		{"AddGroupUsers", func() (bool, error) {
			out, err := BeforeAddGroupUsers(ctx, logger, db, nk, &api.AddGroupUsersRequest{GroupId: "g"})
			return out == nil, err
		}},
		{"KickGroupUsers", func() (bool, error) {
			out, err := BeforeKickGroupUsers(ctx, logger, db, nk, &api.KickGroupUsersRequest{GroupId: "g"})
			return out == nil, err
		}},
		{"BanGroupUsers", func() (bool, error) {
			out, err := BeforeBanGroupUsers(ctx, logger, db, nk, &api.BanGroupUsersRequest{GroupId: "g"})
			return out == nil, err
		}},
		{"PromoteGroupUsers", func() (bool, error) {
			out, err := BeforePromoteGroupUsers(ctx, logger, db, nk, &api.PromoteGroupUsersRequest{GroupId: "g"})
			return out == nil, err
		}},
		{"DemoteGroupUsers", func() (bool, error) {
			out, err := BeforeDemoteGroupUsers(ctx, logger, db, nk, &api.DemoteGroupUsersRequest{GroupId: "g"})
			return out == nil, err
		}},
		{"ListGroups", func() (bool, error) {
			out, err := BeforeListGroups(ctx, logger, db, nk, &api.ListGroupsRequest{})
			return out == nil, err
		}},
		{"ListGroupUsers", func() (bool, error) {
			out, err := BeforeListGroupUsers(ctx, logger, db, nk, &api.ListGroupUsersRequest{GroupId: "g"})
			return out == nil, err
		}},
		{"ListUserGroups", func() (bool, error) {
			out, err := BeforeListUserGroups(ctx, logger, db, nk, &api.ListUserGroupsRequest{})
			return out == nil, err
		}},
	}
	if len(tests) != 13 {
		t.Fatalf("hook table has %d cases, want 13", len(tests))
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isNil, err := tt.call()
			if !isNil {
				t.Error("output is not nil")
			}
			if !errors.Is(err, ErrDirectGroupAPI) {
				t.Errorf("err = %v, want ErrDirectGroupAPI", err)
			}
		})
	}
}

// recordingInitializer records the group before-hooks registered on it. It
// embeds a nil runtime.Initializer, so any other Register call panics.
type recordingInitializer struct {
	runtime.Initializer
	registered []string
	failOn     string
	err        error
}

func (r *recordingInitializer) record(name string) error {
	if name == r.failOn {
		return r.err
	}
	r.registered = append(r.registered, name)
	return nil
}

func (r *recordingInitializer) RegisterBeforeCreateGroup(fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.CreateGroupRequest) (*api.CreateGroupRequest, error)) error {
	return r.record("CreateGroup")
}
func (r *recordingInitializer) RegisterBeforeUpdateGroup(fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.UpdateGroupRequest) (*api.UpdateGroupRequest, error)) error {
	return r.record("UpdateGroup")
}
func (r *recordingInitializer) RegisterBeforeDeleteGroup(fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.DeleteGroupRequest) (*api.DeleteGroupRequest, error)) error {
	return r.record("DeleteGroup")
}
func (r *recordingInitializer) RegisterBeforeJoinGroup(fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.JoinGroupRequest) (*api.JoinGroupRequest, error)) error {
	return r.record("JoinGroup")
}
func (r *recordingInitializer) RegisterBeforeLeaveGroup(fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.LeaveGroupRequest) (*api.LeaveGroupRequest, error)) error {
	return r.record("LeaveGroup")
}
func (r *recordingInitializer) RegisterBeforeAddGroupUsers(fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.AddGroupUsersRequest) (*api.AddGroupUsersRequest, error)) error {
	return r.record("AddGroupUsers")
}
func (r *recordingInitializer) RegisterBeforeKickGroupUsers(fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.KickGroupUsersRequest) (*api.KickGroupUsersRequest, error)) error {
	return r.record("KickGroupUsers")
}
func (r *recordingInitializer) RegisterBeforeBanGroupUsers(fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.BanGroupUsersRequest) (*api.BanGroupUsersRequest, error)) error {
	return r.record("BanGroupUsers")
}
func (r *recordingInitializer) RegisterBeforePromoteGroupUsers(fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.PromoteGroupUsersRequest) (*api.PromoteGroupUsersRequest, error)) error {
	return r.record("PromoteGroupUsers")
}
func (r *recordingInitializer) RegisterBeforeDemoteGroupUsers(fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.DemoteGroupUsersRequest) (*api.DemoteGroupUsersRequest, error)) error {
	return r.record("DemoteGroupUsers")
}
func (r *recordingInitializer) RegisterBeforeListGroups(fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.ListGroupsRequest) (*api.ListGroupsRequest, error)) error {
	return r.record("ListGroups")
}
func (r *recordingInitializer) RegisterBeforeListGroupUsers(fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.ListGroupUsersRequest) (*api.ListGroupUsersRequest, error)) error {
	return r.record("ListGroupUsers")
}
func (r *recordingInitializer) RegisterBeforeListUserGroups(fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.ListUserGroupsRequest) (*api.ListUserGroupsRequest, error)) error {
	return r.record("ListUserGroups")
}

func TestRegisterHooksRegistersAll13(t *testing.T) {
	init := &recordingInitializer{}
	if err := RegisterHooks(init); err != nil {
		t.Fatalf("RegisterHooks: %v", err)
	}
	want := []string{
		"AddGroupUsers", "BanGroupUsers", "CreateGroup", "DeleteGroup", "DemoteGroupUsers",
		"JoinGroup", "KickGroupUsers", "LeaveGroup", "ListGroupUsers", "ListGroups",
		"ListUserGroups", "PromoteGroupUsers", "UpdateGroup",
	}
	got := append([]string(nil), init.registered...)
	sort.Strings(got)
	if len(got) != len(want) {
		t.Fatalf("registered %d hooks %v, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("registered %v, want %v", got, want)
		}
	}
}

func TestRegisterHooksPropagatesError(t *testing.T) {
	boom := errors.New("register failed")
	init := &recordingInitializer{failOn: "KickGroupUsers", err: boom}
	err := RegisterHooks(init)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to wrap %v", err, boom)
	}
	if len(init.registered) >= 13 {
		t.Errorf("registered %d hooks after a failure", len(init.registered))
	}
}
