package friends

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

const (
	// FriendCollection is the bare storage collection name. Use gamectx.Scoped(game,
	// FriendCollection) for the per-game collection.
	FriendCollection = "friend"
	// StateInviteSent marks the inviter's edge of a pending invitation.
	StateInviteSent = "invite_sent"
	// StateInviteReceived marks the invitee's edge of a pending invitation.
	StateInviteReceived = "invite_received"
	// StateFriend marks both edges of an accepted friendship.
	StateFriend = "friend"
	// StateBlocked marks the blocker's edge. The blocked user keeps no edge.
	StateBlocked = "blocked"
	// NotificationFriendRequest is the notification code of a new invitation.
	NotificationFriendRequest = 1101
	// NotificationFriendAccepted is the notification code of an accepted invitation.
	NotificationFriendAccepted = 1102

	maxWriteAttempts = 5
)

// BlockReader is sufficient for chat's bidirectional block lookup.
type BlockReader interface {
	StorageRead(context.Context, []*runtime.StorageRead) ([]*api.StorageObject, error)
}

// Store is the narrow Nakama surface used by friendship operations.
type Store interface {
	BlockReader
	StorageList(context.Context, string, string, string, int, string) ([]*api.StorageObject, string, error)
	MultiUpdate(context.Context, []*runtime.AccountUpdate, []*runtime.StorageWrite, []*runtime.StorageDelete, []*runtime.WalletUpdate, bool) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error)
	UsersGetId(context.Context, []string, []string) ([]*api.User, error)
	NotificationsSend(context.Context, []*runtime.NotificationSend) error
}

var _ Store = runtime.NakamaModule(nil)

// edge is one directed friend record. version is the storage version read, not stored.
type edge struct {
	State   string `json:"state"`
	Since   int64  `json:"since"`
	version string
}

// MutationResponse is the result of a friend_* mutation: the target and the caller's
// resulting edge state, empty when the edge no longer exists.
type MutationResponse struct {
	UserID string `json:"user_id"`
	State  string `json:"state"`
}

func validState(s string) bool {
	return s == StateInviteSent || s == StateInviteReceived || s == StateFriend || s == StateBlocked
}

func validID(s string) bool {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return false
	}
	_, err := hex.DecodeString(s[:8] + s[9:13] + s[14:18] + s[19:23] + s[24:])
	return err == nil
}

// readPair reads both directed edges of a and b in one batch. Index 0 is a's edge
// toward b and index 1 is b's edge toward a. A missing edge is the zero edge.
func readPair(ctx context.Context, nk BlockReader, game, a, b string) ([2]edge, error) {
	var pair [2]edge
	collection := gamectx.Scoped(game, FriendCollection)
	objects, err := nk.StorageRead(ctx, []*runtime.StorageRead{
		{Collection: collection, UserID: a, Key: b}, {Collection: collection, UserID: b, Key: a},
	})
	if err != nil {
		return pair, fmt.Errorf("read friends: %w", err)
	}
	for _, o := range objects {
		if o == nil || o.Collection != collection {
			return pair, fmt.Errorf("invalid friend storage object")
		}
		i := -1
		if o.UserId == a && o.Key == b {
			i = 0
		} else if o.UserId == b && o.Key == a {
			i = 1
		}
		if i < 0 || o.Version == "" || pair[i].version != "" {
			return pair, fmt.Errorf("invalid friend storage identity")
		}
		if err := json.Unmarshal([]byte(o.Value), &pair[i]); err != nil {
			return pair, fmt.Errorf("decode friend: %w", err)
		}
		if !validState(pair[i].State) {
			return pair, fmt.Errorf("invalid stored friend state")
		}
		pair[i].version = o.Version
	}
	return pair, nil
}

// Blocked checks both directions within exactly one game.
func Blocked(ctx context.Context, nk BlockReader, game, a, b string) (bool, error) {
	pair, err := readPair(ctx, nk, game, a, b)
	return pair[0].State == StateBlocked || pair[1].State == StateBlocked, err
}

type mutationResult struct {
	MutationResponse
	notification int
}

// Add sends an invitation, or accepts an incoming invitation atomically. A crossed
// pair of invitations becomes a friendship. It returns ErrBlocked when either user
// blocked the other.
func Add(ctx context.Context, nk Store, game, userID, targetID string, now time.Time) (MutationResponse, error) {
	r, err := mutate(ctx, nk, game, userID, targetID, now, "add")
	return r.MutationResponse, err
}

// Accept turns an incoming invitation from targetID into a friendship. It returns
// ErrNoInvite when there is none and ErrBlocked when either user blocked the other.
func Accept(ctx context.Context, nk Store, game, userID, targetID string, now time.Time) (MutationResponse, error) {
	r, err := mutate(ctx, nk, game, userID, targetID, now, "accept")
	return r.MutationResponse, err
}

// Remove cancels, declines, unfriends or unblocks: it deletes the caller's edge toward
// targetID and the target's edge unless the target holds a block.
func Remove(ctx context.Context, nk Store, game, userID, targetID string, now time.Time) (MutationResponse, error) {
	r, err := mutate(ctx, nk, game, userID, targetID, now, "remove")
	return r.MutationResponse, err
}

// Block marks targetID as blocked for userID and deletes the target's edge toward
// userID unless the target also blocked userID.
func Block(ctx context.Context, nk Store, game, userID, targetID string, now time.Time) (MutationResponse, error) {
	r, err := mutate(ctx, nk, game, userID, targetID, now, "block")
	return r.MutationResponse, err
}

// mutate applies one friend action ("add", "accept", "remove" or "block") to the pair
// (a, b) with a version-checked MultiUpdate, retrying on a version conflict, and sends
// the matching notification after the commit.
func mutate(ctx context.Context, nk Store, game, a, b string, now time.Time, action string) (mutationResult, error) {
	result := mutationResult{MutationResponse: MutationResponse{UserID: b}}
	if !validID(b) {
		return result, ErrInvalidUserID
	}
	if a == b {
		return result, ErrSelf
	}
	users, err := nk.UsersGetId(ctx, []string{b}, nil)
	if err != nil {
		return result, fmt.Errorf("lookup friend target: %w", err)
	}
	found := false
	for _, u := range users {
		if u != nil && u.Id == b {
			found = true
		}
	}
	if !found {
		return result, ErrUserNotFound
	}
	for attempt := 0; attempt < maxWriteAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		pair, err := readPair(ctx, nk, game, a, b)
		if err != nil {
			return result, err
		}
		next := pair
		result.State = pair[0].State
		result.notification = 0
		switch action {
		case "add", "accept":
			if pair[0].State == StateBlocked || pair[1].State == StateBlocked {
				return result, ErrBlocked
			}
			if pair[0].State == StateFriend {
				return result, nil
			}
			if action == "add" && pair[0].State == StateInviteSent {
				return result, nil
			}
			if pair[0].State == StateInviteReceived && pair[1].State == StateInviteSent {
				next[0] = edge{State: StateFriend, Since: now.Unix()}
				next[1] = next[0]
				result.notification = NotificationFriendAccepted
			} else {
				if action == "accept" {
					return result, ErrNoInvite
				}
				if pair[0].State != "" || pair[1].State != "" {
					return result, fmt.Errorf("inconsistent friendship invitation")
				}
				next[0] = edge{State: StateInviteSent, Since: now.Unix()}
				next[1] = edge{State: StateInviteReceived, Since: now.Unix()}
				result.notification = NotificationFriendRequest
			}
		case "remove":
			next[0] = edge{}
			if pair[1].State != StateBlocked {
				next[1] = edge{}
			}
		case "block":
			if pair[0].State == StateBlocked {
				return result, nil
			}
			next[0] = edge{State: StateBlocked, Since: now.Unix()}
			if pair[1].State != StateBlocked {
				next[1] = edge{}
			}
		default:
			return result, fmt.Errorf("unknown friend action")
		}
		var writes []*runtime.StorageWrite
		var deletes []*runtime.StorageDelete
		owners, keys := [2]string{a, b}, [2]string{b, a}
		for i := range pair {
			if next[i].State == pair[i].State && next[i].Since == pair[i].Since {
				continue
			}
			if next[i].State == "" {
				if pair[i].version != "" {
					deletes = append(deletes, &runtime.StorageDelete{Collection: gamectx.Scoped(game, FriendCollection), UserID: owners[i], Key: keys[i], Version: pair[i].version})
				}
			} else {
				version := pair[i].version
				if version == "" {
					version = "*"
				}
				value, err := json.Marshal(next[i])
				if err != nil {
					return result, err
				}
				writes = append(writes, &runtime.StorageWrite{Collection: gamectx.Scoped(game, FriendCollection), UserID: owners[i], Key: keys[i], Version: version, Value: string(value), PermissionRead: 1, PermissionWrite: 0})
			}
		}
		if len(writes)+len(deletes) == 0 {
			return result, nil
		}
		_, _, err = nk.MultiUpdate(ctx, nil, writes, deletes, nil, false)
		if errors.Is(err, runtime.ErrStorageRejectedVersion) {
			continue
		}
		if err != nil {
			return result, fmt.Errorf("update friends: %w", err)
		}
		result.State = next[0].State
		if result.notification != 0 {
			subject, kind := "Friend request", "friend_request"
			if result.notification == NotificationFriendAccepted {
				subject, kind = "Friend request accepted", "friend_accepted"
			}
			// Notifications carry no game data at rest (ADR-37 decision 4): not persisted.
			err := nk.NotificationsSend(ctx, []*runtime.NotificationSend{{UserID: b, Sender: a, Code: result.notification, Subject: subject, Content: map[string]interface{}{"game": game, "kind": kind, "ids": []string{a}}, Persistent: false}})
			// Notification delivery is best effort after the transaction commits.
			if err != nil {
				if logger, ok := ctx.Value(notificationLoggerKey{}).(runtime.Logger); ok && logger != nil {
					logger.Error("friend notification failed: %v", err)
				} else {
					log.Printf("friend notification failed: %v", err)
				}
			}
		}
		return result, nil
	}
	return result, ErrFriendBusy
}

// notificationLoggerKey carries the runtime logger to mutate for best-effort
// notification failures.
type notificationLoggerKey struct{}
