package moderation

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strings"
	"sync"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Striped locks serialize the native side effects for one user inside this
// process without keeping one mutex per user. Storage versions protect the
// records against other Nakama processes; the native API calls are not part of
// MultiUpdate and cannot be protected that way.
var actionLocks [256]sync.Mutex

func lockUser(userID string) func() {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(userID))
	lock := &actionLocks[hash.Sum32()%uint32(len(actionLocks))]
	lock.Lock()
	return lock.Unlock
}

func requireAction(userID, actor, reason string) error {
	if strings.TrimSpace(userID) == "" {
		return invalidArgument("user_id")
	}
	if strings.TrimSpace(actor) == "" || len(actor) > econ.MaxActorLen {
		return invalidArgument("actor")
	}
	if strings.TrimSpace(reason) == "" || len(reason) > econ.MaxReasonLen {
		return invalidArgument("reason")
	}
	return nil
}

// requireUntil accepts the permanent sentinel or a future instant within
// MaxDurationSeconds.
func requireUntil(until int64, at time.Time) error {
	if until != PermanentUntil && (until <= at.Unix() || until-at.Unix() > MaxDurationSeconds) {
		return invalidArgument("until")
	}
	return nil
}

// Ban applies an absolute Unix-seconds expiry (or PermanentUntil). An empty
// scope means game. A game ban writes only the game record, audit and event. An
// account ban writes the stack-level account record, account audit and account
// event in one MultiUpdate and also calls Nakama's UsersBanId first; callers
// must reserve it for the platform operator because it refuses the user in every
// game. Authentication of the operator belongs to the RPC layer.
func Ban(ctx context.Context, store Store, game, userID, actor, reason string, until int64, scope string) error {
	if err := requireAction(userID, actor, reason); err != nil {
		return err
	}
	names, err := namesFor(scope, game)
	if err != nil {
		return err
	}
	unlock := lockUser(userID)
	defer unlock()
	at := now()
	if err := requireUntil(until, at); err != nil {
		return err
	}
	c := change{names: names, userID: userID, actor: actor, reason: reason, at: at, writeRecord: true,
		entries: []entry{{action: ActionBan, kind: KindBan, until: until}}}
	if names.scope == ScopeAccount {
		before, version, err := LoadAccountRecord(ctx, store, userID)
		if err != nil {
			return err
		}
		after := AccountRecord{}
		if before != nil {
			after = *before
		}
		after.BanUntil, after.NativeBan, after.Reason, after.Actor, after.UpdatedAt = until, true, reason, actor, at.Unix()
		c.before, c.after, c.version = before, &after, version
		c.disconnect = true
		if before == nil || !before.NativeBan {
			c.native = nativeBan
		}
		return commit(ctx, store, c)
	}
	before, version, err := LoadGameRecord(ctx, store, game, userID)
	if err != nil {
		return err
	}
	after := GameRecord{}
	if before != nil {
		after = *before
	}
	after.BanUntil, after.Reason, after.Actor, after.UpdatedAt = until, reason, actor, at.Unix()
	c.before, c.after, c.version = before, &after, version
	return commit(ctx, store, c)
}

// Mute sets the game mute timer, keeping any game ban. Mute is game scope only.
func Mute(ctx context.Context, store Store, game, userID, actor, reason string, until int64) error {
	if err := requireAction(userID, actor, reason); err != nil {
		return err
	}
	unlock := lockUser(userID)
	defer unlock()
	at := now()
	if err := requireUntil(until, at); err != nil {
		return err
	}
	before, version, err := LoadGameRecord(ctx, store, game, userID)
	if err != nil {
		return err
	}
	after := GameRecord{}
	if before != nil {
		after = *before
	}
	after.MuteUntil, after.Reason, after.Actor, after.UpdatedAt = until, reason, actor, at.Unix()
	names, _ := namesFor(ScopeGame, game)
	return commit(ctx, store, change{names: names, userID: userID, actor: actor, reason: reason, at: at,
		before: before, after: &after, version: version, writeRecord: true,
		entries: []entry{{action: ActionMute, kind: KindMute, until: until}}})
}

// Lift removes restrictions and reports whether anything changed. Game scope
// (the default) takes what = "ban", "mute" or "all"; account scope takes "ban"
// or "all" and calls UsersUnbanId when the record holds the native ban. Lifting
// both game restrictions writes one audit and one event per restriction, with
// the record, in one MultiUpdate. Clear restrictions are a no-op.
func Lift(ctx context.Context, store Store, game, userID, actor, reason, scope, what string) (bool, error) {
	if err := requireAction(userID, actor, reason); err != nil {
		return false, err
	}
	names, err := namesFor(scope, game)
	if err != nil {
		return false, err
	}
	switch {
	case what == "ban" || what == "all":
	case what == "mute" && names.scope == ScopeGame:
	default:
		return false, invalidArgument("what")
	}
	unlock := lockUser(userID)
	defer unlock()
	at := now()
	c := change{names: names, userID: userID, actor: actor, reason: reason, at: at, writeRecord: true}
	if names.scope == ScopeAccount {
		before, version, err := LoadAccountRecord(ctx, store, userID)
		if err != nil {
			return false, err
		}
		if before == nil || (before.BanUntil == 0 && !before.NativeBan) {
			return false, nil
		}
		after := *before
		after.BanUntil, after.NativeBan, after.Reason, after.Actor, after.UpdatedAt = 0, false, reason, actor, at.Unix()
		c.before, c.after, c.version = before, &after, version
		c.entries = []entry{{action: ActionLiftBan, kind: KindLift, what: "ban"}}
		if before.NativeBan {
			c.native = nativeUnban
		}
		return true, commit(ctx, store, c)
	}
	before, version, err := LoadGameRecord(ctx, store, game, userID)
	if err != nil {
		return false, err
	}
	if before == nil {
		return false, nil
	}
	after := *before
	if (what == "ban" || what == "all") && before.BanUntil != 0 {
		after.BanUntil = 0
		c.entries = append(c.entries, entry{action: ActionLiftBan, kind: KindLift, what: "ban"})
	}
	if (what == "mute" || what == "all") && before.MuteUntil != 0 {
		after.MuteUntil = 0
		c.entries = append(c.entries, entry{action: ActionLiftMute, kind: KindLift, what: "mute"})
	}
	if len(c.entries) == 0 {
		return false, nil
	}
	after.Reason, after.Actor, after.UpdatedAt = reason, actor, at.Unix()
	c.before, c.after, c.version = before, &after, version
	return true, commit(ctx, store, c)
}

// Kick writes an audit and a kick event in the given scope (game by default)
// and changes no record. The gateway acts on the event and evicts its own
// sockets and game connections. In account scope Kick also disconnects every
// Nakama realtime session of the user after the commit; in game scope it
// disconnects none, because a runtime.Presence carries no session variables and
// so the sessions of one game cannot be told apart.
func Kick(ctx context.Context, store Store, game, userID, actor, reason, scope string) error {
	if err := requireAction(userID, actor, reason); err != nil {
		return err
	}
	names, err := namesFor(scope, game)
	if err != nil {
		return err
	}
	unlock := lockUser(userID)
	defer unlock()
	c := change{names: names, userID: userID, actor: actor, reason: reason, at: now(),
		entries: []entry{{action: ActionKick, kind: KindKick}}}
	if names.scope == ScopeAccount {
		current, _, err := LoadAccountRecord(ctx, store, userID)
		if err != nil {
			return err
		}
		c.before, c.after = current, current
		c.disconnect = true
	} else {
		current, _, err := LoadGameRecord(ctx, store, game, userID)
		if err != nil {
			return err
		}
		c.before, c.after = current, current
	}
	return commit(ctx, store, c)
}

// LiftIfExpired is the lazy lift. It applies to the account record only: when
// the record holds the native ban and its timer has passed, it calls
// UsersUnbanId, clears the record and writes the account audit (lift_expired)
// and a lift event in one MultiUpdate. The result is true only after both
// succeeded. Calls in this process serialize and re-read, so a lift calls
// UsersUnbanId once. Game bans and mutes expire by comparison alone and need no
// lift.
func LiftIfExpired(ctx context.Context, store Store, userID string) (bool, error) {
	if strings.TrimSpace(userID) == "" {
		return false, invalidArgument("user_id")
	}
	unlock := lockUser(userID)
	defer unlock()
	before, version, err := LoadAccountRecord(ctx, store, userID)
	if err != nil {
		return false, err
	}
	at := now()
	if before == nil || !before.NativeBan || active(before.BanUntil, at) {
		return false, nil
	}
	const actor, reason = "system", "ban expired"
	after := *before
	after.BanUntil, after.NativeBan, after.Reason, after.Actor, after.UpdatedAt = 0, false, reason, actor, at.Unix()
	names, _ := namesFor(ScopeAccount, "")
	err = commit(ctx, store, change{names: names, userID: userID, actor: actor, reason: reason, at: at,
		before: before, after: &after, version: version, writeRecord: true, native: nativeUnban,
		entries: []entry{{action: ActionLiftExpired, kind: KindLift, what: "ban"}}})
	return err == nil, err
}

type nativeOp int

const (
	nativeNone nativeOp = iota
	nativeBan
	nativeUnban
)

type entry struct {
	action, kind, what string
	until              int64
}

// change is one atomic state change: the optional record write plus one audit
// and one event per entry, and the optional native ban call that precedes it.
// before and after are *GameRecord or *AccountRecord (a nil pointer encodes null).
type change struct {
	names                 scopeNames
	userID, actor, reason string
	before, after         any
	version               string
	writeRecord           bool
	entries               []entry
	at                    time.Time
	native                nativeOp
	// disconnect ends every Nakama realtime session of the user after the commit
	// (account-scope ban and kick only).
	disconnect bool
}

func commit(ctx context.Context, store Store, c change) error {
	writes := make([]*runtime.StorageWrite, 0, 1+2*len(c.entries))
	if c.writeRecord {
		data, err := json.Marshal(c.after)
		if err != nil {
			return storageError("encode moderation record", err)
		}
		writes = append(writes, &runtime.StorageWrite{
			Collection: c.names.record, Key: RecordKey, UserID: c.userID,
			Value: string(data), Version: c.version, PermissionRead: 1, PermissionWrite: 0,
		})
	}
	for _, e := range c.entries {
		id, seq, err := newEventID(c.at)
		if err != nil {
			return err
		}
		audit, err := json.Marshal(Audit{
			AuditID: id, Action: e.action, Scope: c.names.scope, Actor: c.actor, Reason: c.reason,
			UserID: c.userID, Before: c.before, After: c.after, CreatedAt: c.at.Unix(),
		})
		if err != nil {
			return storageError("encode moderation audit", err)
		}
		event, err := json.Marshal(Event{
			Seq: seq, EventID: id, Kind: e.kind, UserID: c.userID, Scope: c.names.scope,
			Until: e.until, What: e.what, CreatedAt: c.at.Unix(),
		})
		if err != nil {
			return storageError("encode moderation event", err)
		}
		writes = append(writes,
			&runtime.StorageWrite{Collection: c.names.audit, Key: id, Value: string(audit), Version: "*"},
			&runtime.StorageWrite{Collection: c.names.event, Key: id, Value: string(event), Version: "*"},
		)
	}
	switch c.native {
	case nativeBan:
		if err := store.UsersBanId(ctx, []string{c.userID}); err != nil {
			return storageError("apply native account ban", err)
		}
	case nativeUnban:
		if err := store.UsersUnbanId(ctx, []string{c.userID}); err != nil {
			return storageError("lift native account ban", err)
		}
	}
	if _, _, err := store.MultiUpdate(ctx, nil, writes, nil, nil, false); err != nil {
		result := storageError("commit moderation action", err)
		if c.native != nativeNone {
			return compensateNative(ctx, store, c.userID, c.native, result)
		}
		return result
	}
	if c.disconnect {
		disconnectSessions(ctx, store, c.userID)
	}
	return nil
}

// disconnectSessions ends every Nakama realtime session of a user: it lists the
// presences on the user's notification stream (hidden ones too) and calls
// SessionDisconnect for each session id. It runs after the MultiUpdate
// committed, so a failure is logged and never fails the action: the record, the
// audit and the event are already written, and the gateway acts on the event.
// Kicking an account or banning it at account scope is the only caller; game
// scope disconnects none, because runtime.Presence carries no session variables
// and the sessions of one game cannot be told apart.
func disconnectSessions(ctx context.Context, store Store, userID string) {
	presences, err := store.StreamUserList(StreamModeNotifications, userID, "", "", true, true)
	if err != nil {
		logf(ctx, "moderation: list sessions of user %s failed: %v", userID, err)
		return
	}
	seen := make(map[string]bool, len(presences))
	for _, presence := range presences {
		if presence == nil {
			continue
		}
		sessionID := presence.GetSessionId()
		if sessionID == "" || seen[sessionID] {
			continue
		}
		seen[sessionID] = true
		if err := store.SessionDisconnect(ctx, sessionID, runtime.PresenceReasonDisconnect); err != nil {
			logf(ctx, "moderation: disconnect session %s of user %s failed: %v", sessionID, userID, err)
		}
	}
}

// compensateNative undoes the native call after a failed MultiUpdate, so Nakama
// and the record do not disagree. It is best effort: a failure is logged and
// joined to the returned error and needs operator reconciliation.
func compensateNative(ctx context.Context, store Store, userID string, applied nativeOp, cause error) error {
	// A cancelled request must not suppress the compensation.
	rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var err error
	if applied == nativeBan {
		err = store.UsersUnbanId(rollbackCtx, []string{userID})
	} else {
		err = store.UsersBanId(rollbackCtx, []string{userID})
	}
	if err != nil {
		logf(ctx, "moderation: native ban compensation failed for user %s: %v (storage: %v)", userID, err, cause)
		return fmt.Errorf("%w; native ban compensation failed: %w", cause, err)
	}
	logf(ctx, "moderation: native ban compensated for user %s after failed storage update: %v", userID, cause)
	return cause
}
