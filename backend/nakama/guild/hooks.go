package guild

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Before-hooks for Nakama's direct client group API (ADR-37 Decision 4,
// "Blocked client APIs").
//
// A guild changes only through the guild RPCs, which call the group functions
// of the server runtime. The server runtime does not pass before-hooks, so the
// RPCs keep working while every direct client call of the same operation is
// refused. Without these hooks a client could create a group without game
// metadata, join or leave a guild around the permission matrix, or list the
// groups of another game.
//
// Every hook returns (nil, ErrDirectGroupAPI) unconditionally. Nakama allows
// one before-hook per API and the group API is not used by any other package,
// so no hook composes with another.

// BeforeCreateGroup refuses the direct client CreateGroup call.
func BeforeCreateGroup(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.CreateGroupRequest) (*api.CreateGroupRequest, error) {
	return nil, ErrDirectGroupAPI
}

// BeforeUpdateGroup refuses the direct client UpdateGroup call.
func BeforeUpdateGroup(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.UpdateGroupRequest) (*api.UpdateGroupRequest, error) {
	return nil, ErrDirectGroupAPI
}

// BeforeDeleteGroup refuses the direct client DeleteGroup call.
func BeforeDeleteGroup(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.DeleteGroupRequest) (*api.DeleteGroupRequest, error) {
	return nil, ErrDirectGroupAPI
}

// BeforeJoinGroup refuses the direct client JoinGroup call.
func BeforeJoinGroup(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.JoinGroupRequest) (*api.JoinGroupRequest, error) {
	return nil, ErrDirectGroupAPI
}

// BeforeLeaveGroup refuses the direct client LeaveGroup call.
func BeforeLeaveGroup(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.LeaveGroupRequest) (*api.LeaveGroupRequest, error) {
	return nil, ErrDirectGroupAPI
}

// BeforeAddGroupUsers refuses the direct client AddGroupUsers call.
func BeforeAddGroupUsers(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.AddGroupUsersRequest) (*api.AddGroupUsersRequest, error) {
	return nil, ErrDirectGroupAPI
}

// BeforeKickGroupUsers refuses the direct client KickGroupUsers call.
func BeforeKickGroupUsers(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.KickGroupUsersRequest) (*api.KickGroupUsersRequest, error) {
	return nil, ErrDirectGroupAPI
}

// BeforeBanGroupUsers refuses the direct client BanGroupUsers call.
func BeforeBanGroupUsers(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.BanGroupUsersRequest) (*api.BanGroupUsersRequest, error) {
	return nil, ErrDirectGroupAPI
}

// BeforePromoteGroupUsers refuses the direct client PromoteGroupUsers call.
func BeforePromoteGroupUsers(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.PromoteGroupUsersRequest) (*api.PromoteGroupUsersRequest, error) {
	return nil, ErrDirectGroupAPI
}

// BeforeDemoteGroupUsers refuses the direct client DemoteGroupUsers call.
func BeforeDemoteGroupUsers(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.DemoteGroupUsersRequest) (*api.DemoteGroupUsersRequest, error) {
	return nil, ErrDirectGroupAPI
}

// BeforeListGroups refuses the direct client ListGroups call. Group names are
// game-scoped by prefix, so an unscoped list would show the guilds of every
// game; guild_list is the game-filtered read.
func BeforeListGroups(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.ListGroupsRequest) (*api.ListGroupsRequest, error) {
	return nil, ErrDirectGroupAPI
}

// BeforeListGroupUsers refuses the direct client ListGroupUsers call.
func BeforeListGroupUsers(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.ListGroupUsersRequest) (*api.ListGroupUsersRequest, error) {
	return nil, ErrDirectGroupAPI
}

// BeforeListUserGroups refuses the direct client ListUserGroups call.
func BeforeListUserGroups(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.ListUserGroupsRequest) (*api.ListUserGroupsRequest, error) {
	return nil, ErrDirectGroupAPI
}

// RegisterHooks registers the 13 group before-hooks on initializer. It stops
// at the first registration error and returns it wrapped.
func RegisterHooks(initializer runtime.Initializer) error {
	regs := []struct {
		name string
		fn   func() error
	}{
		{"CreateGroup", func() error { return initializer.RegisterBeforeCreateGroup(BeforeCreateGroup) }},
		{"UpdateGroup", func() error { return initializer.RegisterBeforeUpdateGroup(BeforeUpdateGroup) }},
		{"DeleteGroup", func() error { return initializer.RegisterBeforeDeleteGroup(BeforeDeleteGroup) }},
		{"JoinGroup", func() error { return initializer.RegisterBeforeJoinGroup(BeforeJoinGroup) }},
		{"LeaveGroup", func() error { return initializer.RegisterBeforeLeaveGroup(BeforeLeaveGroup) }},
		{"AddGroupUsers", func() error { return initializer.RegisterBeforeAddGroupUsers(BeforeAddGroupUsers) }},
		{"KickGroupUsers", func() error { return initializer.RegisterBeforeKickGroupUsers(BeforeKickGroupUsers) }},
		{"BanGroupUsers", func() error { return initializer.RegisterBeforeBanGroupUsers(BeforeBanGroupUsers) }},
		{"PromoteGroupUsers", func() error { return initializer.RegisterBeforePromoteGroupUsers(BeforePromoteGroupUsers) }},
		{"DemoteGroupUsers", func() error { return initializer.RegisterBeforeDemoteGroupUsers(BeforeDemoteGroupUsers) }},
		{"ListGroups", func() error { return initializer.RegisterBeforeListGroups(BeforeListGroups) }},
		{"ListGroupUsers", func() error { return initializer.RegisterBeforeListGroupUsers(BeforeListGroupUsers) }},
		{"ListUserGroups", func() error { return initializer.RegisterBeforeListUserGroups(BeforeListUserGroups) }},
	}
	for _, r := range regs {
		if err := r.fn(); err != nil {
			return fmt.Errorf("guild: register before-hook %s: %w", r.name, err)
		}
	}
	return nil
}
