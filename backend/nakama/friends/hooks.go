package friends

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
)

// ErrDirectFriendAPI is returned by every before-hook that blocks one of Nakama's
// direct friend APIs. Clients must use the friend_* RPCs instead (ADR-37 decision 4).
var ErrDirectFriendAPI = runtime.NewError("use the friend_* RPCs", 7)

// BeforeAddFriends refuses the direct AddFriends API.
func BeforeAddFriends(_ context.Context, _ runtime.Logger, _ *sql.DB, _ runtime.NakamaModule, _ *api.AddFriendsRequest) (*api.AddFriendsRequest, error) {
	return nil, ErrDirectFriendAPI
}

// BeforeDeleteFriends refuses the direct DeleteFriends API.
func BeforeDeleteFriends(_ context.Context, _ runtime.Logger, _ *sql.DB, _ runtime.NakamaModule, _ *api.DeleteFriendsRequest) (*api.DeleteFriendsRequest, error) {
	return nil, ErrDirectFriendAPI
}

// BeforeBlockFriends refuses the direct BlockFriends API.
func BeforeBlockFriends(_ context.Context, _ runtime.Logger, _ *sql.DB, _ runtime.NakamaModule, _ *api.BlockFriendsRequest) (*api.BlockFriendsRequest, error) {
	return nil, ErrDirectFriendAPI
}

// BeforeListFriends refuses the direct ListFriends API.
func BeforeListFriends(_ context.Context, _ runtime.Logger, _ *sql.DB, _ runtime.NakamaModule, _ *api.ListFriendsRequest) (*api.ListFriendsRequest, error) {
	return nil, ErrDirectFriendAPI
}

// BeforeListFriendsOfFriends refuses the direct ListFriendsOfFriends API.
func BeforeListFriendsOfFriends(_ context.Context, _ runtime.Logger, _ *sql.DB, _ runtime.NakamaModule, _ *api.ListFriendsOfFriendsRequest) (*api.ListFriendsOfFriendsRequest, error) {
	return nil, ErrDirectFriendAPI
}

// BeforeImportFacebookFriends refuses the direct ImportFacebookFriends API.
func BeforeImportFacebookFriends(_ context.Context, _ runtime.Logger, _ *sql.DB, _ runtime.NakamaModule, _ *api.ImportFacebookFriendsRequest) (*api.ImportFacebookFriendsRequest, error) {
	return nil, ErrDirectFriendAPI
}

// BeforeImportSteamFriends refuses the direct ImportSteamFriends API.
func BeforeImportSteamFriends(_ context.Context, _ runtime.Logger, _ *sql.DB, _ runtime.NakamaModule, _ *api.ImportSteamFriendsRequest) (*api.ImportSteamFriendsRequest, error) {
	return nil, ErrDirectFriendAPI
}

// BeforeStatusFollow is the realtime before-hook for the StatusFollow message. It
// keeps only the requested user ids that are friend edges of the caller in the
// session game and clears the usernames, so a client cannot follow a stranger or a
// friend from another game. Envelopes that are not StatusFollow pass unchanged.
func BeforeStatusFollow(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, in *rtapi.Envelope) (*rtapi.Envelope, error) {
	follow := in.GetStatusFollow()
	if follow == nil {
		return in, nil
	}
	game, err := sessionGame(ctx, logger, "")
	if err != nil {
		return nil, err
	}
	userID, _ := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if userID == "" {
		return nil, ErrUnauthenticated
	}
	if err := filterStatusFollow(ctx, nk, game, userID, follow); err != nil {
		return nil, clientError(logger, err)
	}
	return in, nil
}

// filterStatusFollow rewrites follow in place. UserIds keeps the distinct requested
// ids, in request order, that are StateFriend edges of userID in game; every other id
// (duplicates, the caller, malformed ids, strangers, pending invitations, blocked
// users and friends of another game) is dropped. Usernames is cleared. An empty
// result is valid.
func filterStatusFollow(ctx context.Context, nk BlockReader, game, userID string, follow *rtapi.StatusFollow) error {
	follow.Usernames = nil
	seen := make(map[string]struct{}, len(follow.UserIds))
	candidates := make([]string, 0, len(follow.UserIds))
	reads := make([]*runtime.StorageRead, 0, len(follow.UserIds))
	collection := gamectx.Scoped(game, FriendCollection)
	for _, id := range follow.UserIds {
		if id == userID || !validID(id) {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		candidates = append(candidates, id)
		reads = append(reads, &runtime.StorageRead{Collection: collection, UserID: userID, Key: id})
	}
	allowed := make(map[string]struct{}, len(candidates))
	if len(reads) > 0 {
		objects, err := nk.StorageRead(ctx, reads)
		if err != nil {
			return fmt.Errorf("read friends for status follow: %w", err)
		}
		for _, o := range objects {
			if o == nil || o.UserId != userID || o.Collection != collection {
				continue
			}
			if _, requested := seen[o.Key]; !requested {
				continue
			}
			var e edge
			if err := json.Unmarshal([]byte(o.Value), &e); err != nil || e.State != StateFriend {
				continue
			}
			allowed[o.Key] = struct{}{}
		}
	}
	kept := make([]string, 0, len(allowed))
	for _, id := range candidates {
		if _, ok := allowed[id]; ok {
			kept = append(kept, id)
		}
	}
	follow.UserIds = kept
	return nil
}
