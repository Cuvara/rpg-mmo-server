package friends

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/runtime"
)

// RPC ids registered by Register.
const (
	// RPCFriendAdd is the friend_add RPC id.
	RPCFriendAdd = "friend_add"
	// RPCFriendAccept is the friend_accept RPC id.
	RPCFriendAccept = "friend_accept"
	// RPCFriendRemove is the friend_remove RPC id.
	RPCFriendRemove = "friend_remove"
	// RPCFriendBlock is the friend_block RPC id.
	RPCFriendBlock = "friend_block"
	// RPCFriendList is the friend_list RPC id.
	RPCFriendList = "friend_list"
)

// mutationRequest is the payload of the four mutation RPCs.
type mutationRequest struct {
	UserID string `json:"user_id"`
	GameID string `json:"game_id,omitempty"`
}

// ListRequest is the friend_list payload. State filters one storage page, Limit
// defaults to 100 and is capped at 100, and Cursor continues a previous page.
type ListRequest struct {
	State  string `json:"state,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	GameID string `json:"game_id,omitempty"`
}

// Friend is one edge of the caller as friend_list returns it.
type Friend struct {
	UserID   string `json:"user_id"`
	Username string `json:"username"`
	State    string `json:"state"`
	Since    int64  `json:"since"`
}

// ListResponse is one page of friend_list. Cursor is empty on the last page.
type ListResponse struct {
	Friends []Friend `json:"friends"`
	Cursor  string   `json:"cursor"`
}

// List returns one storage page, optionally filtering its edges by state. Cursor
// advancement follows the unfiltered storage page, including empty result pages.
func List(ctx context.Context, nk Store, game, userID string, req ListRequest) (ListResponse, error) {
	result := ListResponse{Friends: make([]Friend, 0)}
	if req.State != "" && !validState(req.State) {
		return result, ErrInvalidPayload
	}
	if req.Limit == 0 {
		req.Limit = 100
	}
	if req.Limit < 1 || req.Limit > 100 {
		return result, ErrInvalidPayload
	}
	collection := gamectx.Scoped(game, FriendCollection)
	objects, cursor, err := nk.StorageList(ctx, "", userID, collection, req.Limit, req.Cursor)
	if err != nil {
		return result, fmt.Errorf("list friends: %w", err)
	}
	result.Cursor = cursor
	ids := make([]string, 0, len(objects))
	for _, o := range objects {
		if o == nil || o.UserId != userID || o.Collection != collection || !validID(o.Key) {
			return result, fmt.Errorf("invalid listed friend identity")
		}
		var e edge
		if err := json.Unmarshal([]byte(o.Value), &e); err != nil {
			return result, fmt.Errorf("decode listed friend: %w", err)
		}
		if !validState(e.State) {
			return result, fmt.Errorf("invalid listed friend state")
		}
		if req.State != "" && e.State != req.State {
			continue
		}
		ids = append(ids, o.Key)
		result.Friends = append(result.Friends, Friend{UserID: o.Key, State: e.State, Since: e.Since})
	}
	if len(ids) == 0 {
		return result, nil
	}
	users, err := nk.UsersGetId(ctx, ids, nil)
	if err != nil {
		return result, fmt.Errorf("lookup friend usernames: %w", err)
	}
	names := make(map[string]string, len(users))
	for _, u := range users {
		if u != nil {
			names[u.Id] = u.Username
		}
	}
	for i := range result.Friends {
		result.Friends[i].Username = names[result.Friends[i].UserID]
	}
	return result, nil
}

// sessionGame resolves the game of the session, hiding configuration failures behind
// ErrInternal.
func sessionGame(ctx context.Context, logger runtime.Logger, payloadGame string) (string, error) {
	game, err := gamectx.GameFromContext(ctx, payloadGame)
	if errors.Is(err, gamectx.ErrGamesConfig) {
		if logger != nil {
			logger.Error("friends game configuration failed: %v", err)
		}
		return "", ErrInternal
	}
	return game, err
}

// decodePayload decodes a JSON object payload, treating an empty payload as {}.
func decodePayload(payload string, into interface{}) error {
	payload = strings.TrimSpace(payload)
	if payload == "" {
		payload = "{}"
	}
	if !strings.HasPrefix(payload, "{") {
		return ErrInvalidPayload
	}
	if err := json.Unmarshal([]byte(payload), into); err != nil {
		return ErrInvalidPayload
	}
	return nil
}

// mutationRPC is the shared body of the four mutation RPCs.
func mutationRPC(ctx context.Context, logger runtime.Logger, nk Store, payload, action string) (string, error) {
	userID, _ := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if userID == "" {
		return "", ErrUnauthenticated
	}
	if !friendWriteLimiter.Allow(userID) {
		return "", ErrRateLimited
	}
	var req mutationRequest
	if err := decodePayload(payload, &req); err != nil {
		return "", err
	}
	game, err := sessionGame(ctx, logger, req.GameID)
	if err != nil {
		return "", err
	}
	if logger != nil {
		ctx = context.WithValue(ctx, notificationLoggerKey{}, logger)
	}
	result, err := mutate(ctx, nk, game, userID, req.UserID, time.Now(), action)
	if err != nil {
		return "", clientError(logger, err)
	}
	value, err := json.Marshal(result.MutationResponse)
	if err != nil {
		return "", clientError(logger, err)
	}
	return string(value), nil
}

// FriendAddRPC is the friend_add RPC: invite a user, or accept their invitation.
func FriendAddRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return mutationRPC(ctx, logger, nk, payload, "add")
}

// FriendAcceptRPC is the friend_accept RPC: accept an incoming invitation.
func FriendAcceptRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return mutationRPC(ctx, logger, nk, payload, "accept")
}

// FriendRemoveRPC is the friend_remove RPC: cancel, decline, unfriend or unblock.
func FriendRemoveRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return mutationRPC(ctx, logger, nk, payload, "remove")
}

// FriendBlockRPC is the friend_block RPC: block a user.
func FriendBlockRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return mutationRPC(ctx, logger, nk, payload, "block")
}

// listRPC is the body of friend_list.
func listRPC(ctx context.Context, logger runtime.Logger, nk Store, payload string) (string, error) {
	userID, _ := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if userID == "" {
		return "", ErrUnauthenticated
	}
	if !friendListLimiter.Allow(userID) {
		return "", ErrRateLimited
	}
	var req ListRequest
	if err := decodePayload(payload, &req); err != nil {
		return "", err
	}
	game, err := sessionGame(ctx, logger, req.GameID)
	if err != nil {
		return "", err
	}
	result, err := List(ctx, nk, game, userID, req)
	if err != nil {
		return "", clientError(logger, err)
	}
	value, err := json.Marshal(result)
	if err != nil {
		return "", clientError(logger, err)
	}
	return string(value), nil
}

// FriendListRPC is the friend_list RPC: list the caller's edges in the session game.
func FriendListRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return listRPC(ctx, logger, nk, payload)
}
