package friends

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/heroiclabs/nakama-common/runtime"
)

// Register wires the package into a Nakama runtime: the five friend_* RPCs, the seven
// before-hooks that refuse Nakama's direct friend APIs, and the StatusFollow
// realtime before-hook. It stops at the first failed registration and wraps its error.
func Register(initializer runtime.Initializer) error {
	rpcs := []struct {
		id string
		fn func(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error)
	}{
		{RPCFriendAdd, FriendAddRPC},
		{RPCFriendAccept, FriendAcceptRPC},
		{RPCFriendRemove, FriendRemoveRPC},
		{RPCFriendBlock, FriendBlockRPC},
		{RPCFriendList, FriendListRPC},
	}
	for _, r := range rpcs {
		if err := initializer.RegisterRpc(r.id, r.fn); err != nil {
			return fmt.Errorf("register rpc %s: %w", r.id, err)
		}
	}
	if err := initializer.RegisterBeforeAddFriends(BeforeAddFriends); err != nil {
		return fmt.Errorf("register before AddFriends: %w", err)
	}
	if err := initializer.RegisterBeforeDeleteFriends(BeforeDeleteFriends); err != nil {
		return fmt.Errorf("register before DeleteFriends: %w", err)
	}
	if err := initializer.RegisterBeforeBlockFriends(BeforeBlockFriends); err != nil {
		return fmt.Errorf("register before BlockFriends: %w", err)
	}
	if err := initializer.RegisterBeforeListFriends(BeforeListFriends); err != nil {
		return fmt.Errorf("register before ListFriends: %w", err)
	}
	if err := initializer.RegisterBeforeListFriendsOfFriends(BeforeListFriendsOfFriends); err != nil {
		return fmt.Errorf("register before ListFriendsOfFriends: %w", err)
	}
	if err := initializer.RegisterBeforeImportFacebookFriends(BeforeImportFacebookFriends); err != nil {
		return fmt.Errorf("register before ImportFacebookFriends: %w", err)
	}
	if err := initializer.RegisterBeforeImportSteamFriends(BeforeImportSteamFriends); err != nil {
		return fmt.Errorf("register before ImportSteamFriends: %w", err)
	}
	if err := initializer.RegisterBeforeRt("StatusFollow", BeforeStatusFollow); err != nil {
		return fmt.Errorf("register before rt StatusFollow: %w", err)
	}
	return nil
}
