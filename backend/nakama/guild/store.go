package guild

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Group metadata keys. The game id is written only by the server at
// guild_create (a client cannot set group metadata), and every read of a guild
// checks it.
const (
	// GroupMetaGame is the metadata key holding the game id of the guild.
	GroupMetaGame = "game"
	// GroupMetaDisplayName is the metadata key holding the guild name as the
	// player typed it, without the game prefix of the Nakama group name.
	GroupMetaDisplayName = "display_name"
)

// Storage locations. Every collection is scoped with gamectx.Scoped: the
// default game keeps the bare name, other games use "<game>.<name>".
const (
	// MemberCollection holds one record per game and user that is in a guild,
	// owned by that user. It is the reverse index that makes "one guild per
	// user per game" a create-only write instead of a scan.
	MemberCollection = "guild_member"
	// MemberKey is the single key inside MemberCollection.
	MemberKey = "current"
	// InviteCollection holds pending invites. The key is the guild id and the
	// owner is the invited user, so a user can list their invites by owner.
	InviteCollection = "guild_invite"
)

// NotificationCodeInvite is the Nakama notification code of a guild invite.
// Nakama reserves negative codes for the system; this is a plugin code. The
// notification is non-persistent (ADR-37 Decision 4) and carries
// {game, kind, ids}, never text.
const NotificationCodeInvite = 301

const (
	// DefaultMaxMembers is the member limit passed to GroupCreate. It equals
	// Nakama's own default group max_count. It is a placeholder knob, not a
	// design value: no ADR sets a guild size.
	DefaultMaxMembers = 100

	// MaxNameRunes is the longest guild display name, in runes.
	MaxNameRunes = 64

	// listPageSize is the page size for group user lists (Nakama's maximum).
	listPageSize = 100
	// maxListPages bounds every paging loop, so a corrupt cursor cannot spin.
	maxListPages = 50
)

// groupNK is the narrow slice of runtime.NakamaModule the guild package calls.
// runtime.NakamaModule satisfies it; tests implement it with an in-memory fake.
type groupNK interface {
	GroupCreate(ctx context.Context, userID, name, creatorID, langTag, description, avatarUrl string, open bool, metadata map[string]interface{}, maxCount int) (*api.Group, error)
	GroupDelete(ctx context.Context, id string) error
	GroupsGetId(ctx context.Context, groupIDs []string) ([]*api.Group, error)
	GroupsList(ctx context.Context, name, langTag string, members *int, open *bool, limit int, cursor string) ([]*api.Group, string, error)
	GroupUsersAdd(ctx context.Context, callerID, groupID string, userIDs []string) error
	GroupUserLeave(ctx context.Context, groupID, userID, username string) error
	GroupUsersKick(ctx context.Context, callerID, groupID string, userIDs []string) error
	GroupUsersPromote(ctx context.Context, callerID, groupID string, userIDs []string) error
	GroupUsersDemote(ctx context.Context, callerID, groupID string, userIDs []string) error
	GroupUsersList(ctx context.Context, id string, limit int, state *int, cursor string) ([]*api.GroupUserList_GroupUser, string, error)
	UserGroupsList(ctx context.Context, userID string, limit int, state *int, cursor string) ([]*api.UserGroupList_UserGroup, string, error)
	StorageRead(ctx context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error)
	StorageWrite(ctx context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error)
	StorageDelete(ctx context.Context, deletes []*runtime.StorageDelete) error
	NotificationsSend(ctx context.Context, notifications []*runtime.NotificationSend) error
}

// The real Nakama module must satisfy groupNK.
var _ groupNK = runtime.NakamaModule(nil)

// callerID returns the session user id, or ErrUnauthenticated when the call
// carries none (a runtime.http_key call).
func callerID(ctx context.Context) (string, error) {
	userID, _ := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if userID == "" {
		return "", ErrUnauthenticated
	}
	return userID, nil
}

// ValidateName trims name and checks it as a guild display name: 1 to
// MaxNameRunes runes, valid UTF-8, no control characters and no '.'.
//
// The '.' ban is load-bearing: gamectx.Scoped joins game and name with '.', so
// a default-game guild named "x.y" would get the group name "x.y" and collide
// with guild "y" of game "x".
func ValidateName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > MaxNameRunes {
		return "", ErrInvalidName
	}
	for _, r := range name {
		if r == '.' || unicode.IsControl(r) {
			return "", ErrInvalidName
		}
	}
	return name, nil
}

// GroupName returns the Nakama group name of a guild: the display name scoped
// to the game.
func GroupName(game, displayName string) string {
	return gamectx.Scoped(game, displayName)
}

// GroupGame returns the game id stored in the group metadata. ok is false when
// the metadata is empty, is not a JSON object, or holds no non-empty string
// "game": callers treat that as "not a guild of any game" and fail closed.
func GroupGame(g *api.Group) (string, bool) {
	if g == nil || g.GetMetadata() == "" {
		return "", false
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(g.GetMetadata()), &meta); err != nil {
		return "", false
	}
	game, ok := meta[GroupMetaGame].(string)
	if !ok || game == "" {
		return "", false
	}
	return game, true
}

// getGuild loads a guild and checks it belongs to game. It returns
// ErrGuildNotFound when the group is absent, when its metadata game differs
// from game, and when its metadata is missing or unparseable. A guild of
// another game is therefore indistinguishable from no guild, and a group with
// no game fails closed.
func getGuild(ctx context.Context, nk groupNK, game, guildID string) (*api.Group, error) {
	if guildID == "" {
		return nil, ErrGuildIDRequired
	}
	groups, err := nk.GroupsGetId(ctx, []string{guildID})
	if err != nil {
		return nil, fmt.Errorf("guild: get group %s: %w", guildID, err)
	}
	for _, g := range groups {
		if g.GetId() != guildID {
			continue
		}
		if gg, ok := GroupGame(g); !ok || gg != game {
			return nil, ErrGuildNotFound
		}
		return g, nil
	}
	return nil, ErrGuildNotFound
}

// GuildMember is one member of a guild with their role.
type GuildMember struct {
	UserID   string
	Username string
	Role     Role
}

// listMembers pages through the group users of a guild, calling visit for
// every user whose state is a role (JOIN_REQUEST and other states are skipped).
// visit returns true to stop. The loop is bounded by maxListPages; running out
// of pages is an error, so a result is never silently truncated.
func listMembers(ctx context.Context, nk groupNK, guildID string, visit func(GuildMember) bool) error {
	cursor := ""
	for page := 0; page < maxListPages; page++ {
		users, next, err := nk.GroupUsersList(ctx, guildID, listPageSize, nil, cursor)
		if err != nil {
			return fmt.Errorf("guild: list users of %s: %w", guildID, err)
		}
		for _, u := range users {
			role, ok := RoleFromState(int(u.GetState().GetValue()))
			if !ok {
				continue
			}
			m := GuildMember{UserID: u.GetUser().GetId(), Username: u.GetUser().GetUsername(), Role: role}
			if m.UserID != "" && visit(m) {
				return nil
			}
		}
		if next == "" {
			return nil
		}
		cursor = next
	}
	return fmt.Errorf("guild: list users of %s: more than %d pages", guildID, maxListPages)
}

// memberRole returns the role of userID in the guild. ok is false when the
// user is not a member (absent, or only a join request).
func memberRole(ctx context.Context, nk groupNK, guildID, userID string) (role Role, ok bool, err error) {
	err = listMembers(ctx, nk, guildID, func(m GuildMember) bool {
		if m.UserID == userID {
			role, ok = m.Role, true
			return true
		}
		return false
	})
	if err != nil {
		return 0, false, err
	}
	return role, ok, nil
}

// members lists every member of the guild with their role.
func members(ctx context.Context, nk groupNK, guildID string) ([]GuildMember, error) {
	var out []GuildMember
	err := listMembers(ctx, nk, guildID, func(m GuildMember) bool {
		out = append(out, m)
		return false
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// isVersionConflict reports whether err is Nakama's storage version rejection.
func isVersionConflict(err error) bool {
	return errors.Is(err, runtime.ErrStorageRejectedVersion) ||
		(err != nil && strings.Contains(err.Error(), "version check failed"))
}

// membership is the per-user reverse index record: which guild the user is in.
type membership struct {
	GuildID string `json:"guild_id"`
}

// Membership is a stored membership with the version it was read at.
type Membership struct {
	GuildID string
	Version string
}

// readMembership returns the guild index record of userID in game, or nil when
// the user is in no guild.
func readMembership(ctx context.Context, nk groupNK, game, userID string) (*Membership, error) {
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: gamectx.Scoped(game, MemberCollection),
		Key:        MemberKey,
		UserID:     userID,
	}})
	if err != nil {
		return nil, fmt.Errorf("guild: read membership of %s: %w", userID, err)
	}
	if len(objs) == 0 {
		return nil, nil
	}
	var m membership
	if err := json.Unmarshal([]byte(objs[0].GetValue()), &m); err != nil {
		return nil, fmt.Errorf("guild: decode membership of %s: %w", userID, err)
	}
	if m.GuildID == "" {
		return nil, fmt.Errorf("guild: membership of %s has no guild_id", userID)
	}
	return &Membership{GuildID: m.GuildID, Version: objs[0].GetVersion()}, nil
}

// writeMembership records that userID is in guildID, create-only: Nakama
// rejects the write when the user already has a record in this game, which is
// answered ErrAlreadyInGuild. A record in another game is a different
// collection and does not conflict.
func writeMembership(ctx context.Context, nk groupNK, game, userID, guildID string) error {
	value, err := json.Marshal(membership{GuildID: guildID})
	if err != nil {
		return fmt.Errorf("guild: encode membership: %w", err)
	}
	_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{{
		Collection:      gamectx.Scoped(game, MemberCollection),
		Key:             MemberKey,
		UserID:          userID,
		Value:           string(value),
		Version:         "*",
		PermissionRead:  1,
		PermissionWrite: 0,
	}})
	if err != nil {
		if isVersionConflict(err) {
			return ErrAlreadyInGuild
		}
		return fmt.Errorf("guild: write membership of %s: %w", userID, err)
	}
	return nil
}

// deleteMembership removes the guild index record of userID, version-checked
// against the version readMembership returned. A lost check is ErrBusy: the
// caller re-reads and retries.
func deleteMembership(ctx context.Context, nk groupNK, game, userID, version string) error {
	err := nk.StorageDelete(ctx, []*runtime.StorageDelete{{
		Collection: gamectx.Scoped(game, MemberCollection),
		Key:        MemberKey,
		UserID:     userID,
		Version:    version,
	}})
	if err != nil {
		if isVersionConflict(err) {
			return ErrBusy
		}
		return fmt.Errorf("guild: delete membership of %s: %w", userID, err)
	}
	return nil
}

// Invite is a pending guild invite, stored in InviteCollection under the guild
// id and owned by the invited user.
type Invite struct {
	GuildID   string `json:"guild_id"`
	InviterID string `json:"inviter_id"`
	CreatedAt int64  `json:"created_at"`
}

// readInvite returns the invite of userID for guildID, or nil when there is
// none.
func readInvite(ctx context.Context, nk groupNK, game, guildID, userID string) (*Invite, error) {
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: gamectx.Scoped(game, InviteCollection),
		Key:        guildID,
		UserID:     userID,
	}})
	if err != nil {
		return nil, fmt.Errorf("guild: read invite of %s: %w", userID, err)
	}
	if len(objs) == 0 {
		return nil, nil
	}
	var inv Invite
	if err := json.Unmarshal([]byte(objs[0].GetValue()), &inv); err != nil {
		return nil, fmt.Errorf("guild: decode invite of %s: %w", userID, err)
	}
	return &inv, nil
}

// writeInvite stores an invite for userID. It overwrites an earlier invite of
// the same guild, so inviting twice refreshes the record.
func writeInvite(ctx context.Context, nk groupNK, game, userID string, inv Invite) error {
	value, err := json.Marshal(inv)
	if err != nil {
		return fmt.Errorf("guild: encode invite: %w", err)
	}
	_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{{
		Collection:      gamectx.Scoped(game, InviteCollection),
		Key:             inv.GuildID,
		UserID:          userID,
		Value:           string(value),
		PermissionRead:  1,
		PermissionWrite: 0,
	}})
	if err != nil {
		return fmt.Errorf("guild: write invite of %s: %w", userID, err)
	}
	return nil
}

// deleteInvite removes the invite of userID for guildID. Deleting an absent
// invite is not an error.
func deleteInvite(ctx context.Context, nk groupNK, game, guildID, userID string) error {
	err := nk.StorageDelete(ctx, []*runtime.StorageDelete{{
		Collection: gamectx.Scoped(game, InviteCollection),
		Key:        guildID,
		UserID:     userID,
	}})
	if err != nil {
		return fmt.Errorf("guild: delete invite of %s: %w", userID, err)
	}
	return nil
}
