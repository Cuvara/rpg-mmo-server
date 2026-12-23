package guild

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// RPC names registered by RegisterRPCs.
const (
	RPCGuildCreate  = "guild_create"
	RPCGuildInvite  = "guild_invite"
	RPCGuildAccept  = "guild_accept"
	RPCGuildLeave   = "guild_leave"
	RPCGuildKick    = "guild_kick"
	RPCGuildPromote = "guild_promote"
	RPCGuildDemote  = "guild_demote"
	RPCGuildList    = "guild_list"
	RPCGuildGet     = "guild_get"
)

const (
	// MaxDescriptionRunes is the longest guild description, in runes.
	MaxDescriptionRunes = 256

	// DefaultListLimit is the page size of guild_list when the client sends none.
	DefaultListLimit = 20
	// MaxListLimit is the largest page size of guild_list.
	MaxListLimit = 100

	// inviteNotificationKind is the notification content kind and the fixed
	// subject of a guild invite. It is a code, not free text (ADR-37 Decision 4).
	inviteNotificationKind = "guild_invite"

	// maxDropAttempts bounds the re-read loop that removes a membership record
	// when its version check loses a race.
	maxDropAttempts = 3
)

// Request is the payload of the guild RPCs. Every RPC reads only the fields it
// names; unknown fields are ignored.
type Request struct {
	// GameID selects the game without a session; a client session must match it.
	GameID      string `json:"game_id,omitempty"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	UserID      string `json:"user_id,omitempty"`
	GuildID     string `json:"guild_id,omitempty"`
	NamePrefix  string `json:"name_prefix,omitempty"`
	Limit       int    `json:"limit,omitempty"`
	Cursor      string `json:"cursor,omitempty"`
}

// GuildView is the client view of a guild.
type GuildView struct {
	GuildID     string `json:"guild_id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MemberCount int    `json:"member_count"`
	MaxCount    int    `json:"max_count"`
}

// MemberView is the client view of one guild member.
type MemberView struct {
	UserID   string `json:"user_id"`
	Username string `json:"username,omitempty"`
	Role     string `json:"role"`
}

// GuildGetResponse is returned by guild_get.
type GuildGetResponse struct {
	Guild   GuildView    `json:"guild"`
	Members []MemberView `json:"members"`
}

// GuildListResponse is returned by guild_list.
type GuildListResponse struct {
	Guilds []GuildView `json:"guilds"`
	Cursor string      `json:"cursor,omitempty"`
}

// ActionResponse is returned by the RPCs that act on a user or leave a guild.
type ActionResponse struct {
	GuildID string `json:"guild_id,omitempty"`
	UserID  string `json:"user_id,omitempty"`
	// Role is the target's role after the call; empty when the call removed them.
	Role string `json:"role,omitempty"`
}

// RegisterRPCs registers the nine guild RPCs.
func RegisterRPCs(initializer runtime.Initializer) error {
	rpcs := []struct {
		name    string
		handler func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, string) (string, error)
	}{
		{RPCGuildCreate, GuildCreateRPC},
		{RPCGuildInvite, GuildInviteRPC},
		{RPCGuildAccept, GuildAcceptRPC},
		{RPCGuildLeave, GuildLeaveRPC},
		{RPCGuildKick, GuildKickRPC},
		{RPCGuildPromote, GuildPromoteRPC},
		{RPCGuildDemote, GuildDemoteRPC},
		{RPCGuildList, GuildListRPC},
		{RPCGuildGet, GuildGetRPC},
	}
	for _, r := range rpcs {
		if err := initializer.RegisterRpc(r.name, r.handler); err != nil {
			return fmt.Errorf("guild: register rpc %s: %w", r.name, err)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Shared plumbing
// ---------------------------------------------------------------------------

// decodeRequest parses an optional JSON payload. An empty payload is valid and
// yields a zero request; each RPC checks the fields it needs.
func decodeRequest(payload string) (Request, error) {
	var req Request
	if strings.TrimSpace(payload) == "" {
		return req, nil
	}
	if err := json.Unmarshal([]byte(payload), &req); err != nil {
		return req, ErrInvalidPayload
	}
	return req, nil
}

// respond marshals a response value.
func respond(v any) (string, error) {
	out, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("guild: marshal response: %w", err)
	}
	return string(out), nil
}

// clientError passes the typed runtime errors through untouched and collapses
// everything else to ErrInternal after logging it. Group and storage error text
// names ids and collections; a client gets none of that.
func clientError(logger runtime.Logger, rpc, userID string, err error) error {
	var rerr *runtime.Error
	if errors.As(err, &rerr) {
		if errors.Is(err, ErrBusy) {
			logger.Warn("%s gave up on contention for %s: %v", rpc, userID, err)
		}
		return rerr
	}
	logger.Error("%s failed for %s: %v", rpc, userID, err)
	return ErrInternal
}

// rpcCall is the resolved context of one RPC call.
type rpcCall struct {
	userID string
	game   string
	req    Request
}

// begin runs the checks every RPC starts with, in this order: client session,
// per-user rate limit, payload decode, game resolution. write selects the rate
// bucket. The returned error is already client-safe.
func begin(ctx context.Context, logger runtime.Logger, rpc, payload string, write bool) (rpcCall, error) {
	var c rpcCall
	userID, err := callerID(ctx)
	if err != nil {
		return c, err
	}
	allowed := allowRead
	if write {
		allowed = allowWrite
	}
	if !allowed(userID) {
		return c, ErrRateLimited
	}
	req, err := decodeRequest(payload)
	if err != nil {
		return c, err
	}
	game, err := gamectx.GameFromContext(ctx, req.GameID)
	if err != nil {
		if errors.Is(err, gamectx.ErrGamesConfig) {
			logger.Error("%s: invalid GAMES configuration: %v", rpc, err)
			return c, ErrInternal
		}
		return c, err
	}
	return rpcCall{userID: userID, game: game, req: req}, nil
}

// isNameTaken reports whether err is Nakama's duplicate group name error.
func isNameTaken(err error) bool {
	return errors.Is(err, runtime.ErrGroupNameInUse) ||
		(err != nil && strings.Contains(err.Error(), "name is in use"))
}

// isGroupFull reports whether err is Nakama's full group error.
func isGroupFull(err error) bool {
	return errors.Is(err, runtime.ErrGroupFull) ||
		(err != nil && strings.Contains(err.Error(), "group is full"))
}

// displayName returns the guild name as the player typed it (metadata
// display_name), falling back to the Nakama group name.
func displayName(g *api.Group) string {
	if g.GetMetadata() != "" {
		var meta map[string]any
		if err := json.Unmarshal([]byte(g.GetMetadata()), &meta); err == nil {
			if n, ok := meta[GroupMetaDisplayName].(string); ok && n != "" {
				return n
			}
		}
	}
	return g.GetName()
}

func viewOf(g *api.Group) GuildView {
	return GuildView{
		GuildID:     g.GetId(),
		Name:        displayName(g),
		Description: g.GetDescription(),
		MemberCount: int(g.GetEdgeCount()),
		MaxCount:    int(g.GetMaxCount()),
	}
}

// callerGuild loads the caller's guild from their membership record and the
// caller's role in it. It returns ErrNotGuildMember when the caller is in no
// guild or the group no longer lists them.
func callerGuild(ctx context.Context, nk groupNK, game, userID string) (*api.Group, Role, error) {
	m, err := readMembership(ctx, nk, game, userID)
	if err != nil {
		return nil, 0, err
	}
	if m == nil {
		return nil, 0, ErrNotGuildMember
	}
	g, err := getGuild(ctx, nk, game, m.GuildID)
	if err != nil {
		return nil, 0, err
	}
	role, ok, err := memberRole(ctx, nk, g.GetId(), userID)
	if err != nil {
		return nil, 0, err
	}
	if !ok {
		return nil, 0, ErrNotGuildMember
	}
	return g, role, nil
}

// dropMembership removes the membership record of userID when it names
// guildID. A record that is absent or names another guild is left alone. A lost
// version check re-reads, up to maxDropAttempts times, then returns ErrBusy.
func dropMembership(ctx context.Context, nk groupNK, game, userID, guildID string) error {
	for attempt := 0; attempt < maxDropAttempts; attempt++ {
		m, err := readMembership(ctx, nk, game, userID)
		if err != nil {
			return err
		}
		if m == nil || m.GuildID != guildID {
			return nil
		}
		err = deleteMembership(ctx, nk, game, userID, m.Version)
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrBusy) {
			return err
		}
	}
	return ErrBusy
}

// validateDescription checks a guild description: at most MaxDescriptionRunes
// runes of valid UTF-8 without control characters other than newline.
func validateDescription(desc string) (string, error) {
	desc = strings.TrimSpace(desc)
	if !utf8.ValidString(desc) || utf8.RuneCountInString(desc) > MaxDescriptionRunes {
		return "", ErrInvalidPayload
	}
	for _, r := range desc {
		if unicode.IsControl(r) && r != '\n' {
			return "", ErrInvalidPayload
		}
	}
	return desc, nil
}

// ---------------------------------------------------------------------------
// guild_create
// ---------------------------------------------------------------------------

// GuildCreateRPC handles guild_create {name, description?}. The caller becomes
// the leader of a new guild of the session game.
func GuildCreateRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	c, err := begin(ctx, logger, RPCGuildCreate, payload, true)
	if err != nil {
		return "", err
	}
	g, err := doCreate(ctx, nk, c, logger)
	if err != nil {
		return "", clientError(logger, RPCGuildCreate, c.userID, err)
	}
	return respond(viewOf(g))
}

func doCreate(ctx context.Context, nk groupNK, c rpcCall, logger runtime.Logger) (*api.Group, error) {
	name, err := ValidateName(c.req.Name)
	if err != nil {
		return nil, err
	}
	desc, err := validateDescription(c.req.Description)
	if err != nil {
		return nil, err
	}
	m, err := readMembership(ctx, nk, c.game, c.userID)
	if err != nil {
		return nil, err
	}
	if m != nil {
		return nil, ErrAlreadyInGuild
	}

	g, err := nk.GroupCreate(ctx, c.userID, GroupName(c.game, name), c.userID, "", desc, "", false,
		map[string]interface{}{GroupMetaGame: c.game, GroupMetaDisplayName: name}, DefaultMaxMembers)
	if err != nil {
		if isNameTaken(err) {
			return nil, ErrNameTaken
		}
		return nil, fmt.Errorf("guild: create group: %w", err)
	}

	if err := writeMembership(ctx, nk, c.game, c.userID, g.GetId()); err != nil {
		// Compensate: the group exists without an index record, so delete it.
		// A create-only conflict here means the caller created or joined a
		// guild between the read above and this write.
		if derr := nk.GroupDelete(ctx, g.GetId()); derr != nil {
			logger.Error("guild_create: compensating delete of group %s failed: %v", g.GetId(), derr)
		}
		if errors.Is(err, ErrAlreadyInGuild) {
			return nil, ErrAlreadyInGuild
		}
		return nil, err
	}
	return g, nil
}

// ---------------------------------------------------------------------------
// guild_invite
// ---------------------------------------------------------------------------

// GuildInviteRPC handles guild_invite {user_id}. The caller's role must allow
// invites (leader or officer). The invite is a storage record; the
// notification is a non-persistent nudge that carries ids only.
func GuildInviteRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	c, err := begin(ctx, logger, RPCGuildInvite, payload, true)
	if err != nil {
		return "", err
	}
	resp, err := doInvite(ctx, nk, c, logger)
	if err != nil {
		return "", clientError(logger, RPCGuildInvite, c.userID, err)
	}
	return respond(resp)
}

func doInvite(ctx context.Context, nk groupNK, c rpcCall, logger runtime.Logger) (ActionResponse, error) {
	g, role, err := callerGuild(ctx, nk, c.game, c.userID)
	if err != nil {
		return ActionResponse{}, err
	}
	if c.req.UserID == "" {
		return ActionResponse{}, ErrUserIDRequired
	}
	if c.req.UserID == c.userID {
		return ActionResponse{}, ErrSelfTarget
	}
	if !Permitted(ActionInvite, role, role) {
		return ActionResponse{}, ErrPermissionDenied
	}
	if _, isMember, err := memberRole(ctx, nk, g.GetId(), c.req.UserID); err != nil {
		return ActionResponse{}, err
	} else if isMember {
		return ActionResponse{}, ErrAlreadyInGuild
	}

	inv := Invite{GuildID: g.GetId(), InviterID: c.userID, CreatedAt: time.Now().Unix()}
	if err := writeInvite(ctx, nk, c.game, c.req.UserID, inv); err != nil {
		return ActionResponse{}, err
	}
	// The record is the durable state; a failed nudge is logged, not returned.
	if err := nk.NotificationsSend(ctx, []*runtime.NotificationSend{{
		UserID:  c.req.UserID,
		Subject: inviteNotificationKind,
		Content: map[string]interface{}{
			"game": c.game,
			"kind": inviteNotificationKind,
			"ids": map[string]interface{}{
				"guild_id":   g.GetId(),
				"inviter_id": c.userID,
			},
		},
		Code:       NotificationCodeInvite,
		Sender:     c.userID,
		Persistent: false,
	}}); err != nil {
		logger.Warn("guild_invite: notification to %s failed: %v", c.req.UserID, err)
	}
	return ActionResponse{GuildID: g.GetId(), UserID: c.req.UserID}, nil
}

// ---------------------------------------------------------------------------
// guild_accept
// ---------------------------------------------------------------------------

// GuildAcceptRPC handles guild_accept {guild_id}. The caller must hold an invite
// for that guild.
func GuildAcceptRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	c, err := begin(ctx, logger, RPCGuildAccept, payload, true)
	if err != nil {
		return "", err
	}
	g, err := doAccept(ctx, nk, c, logger)
	if err != nil {
		return "", clientError(logger, RPCGuildAccept, c.userID, err)
	}
	return respond(viewOf(g))
}

func doAccept(ctx context.Context, nk groupNK, c rpcCall, logger runtime.Logger) (*api.Group, error) {
	guildID := c.req.GuildID
	if guildID == "" {
		return nil, ErrGuildIDRequired
	}
	inv, err := readInvite(ctx, nk, c.game, guildID, c.userID)
	if err != nil {
		return nil, err
	}
	if inv == nil {
		return nil, ErrNoInvite
	}
	if _, err := getGuild(ctx, nk, c.game, guildID); err != nil {
		return nil, err
	}

	// Index first, create-only: it enforces one guild per user per game.
	if err := writeMembership(ctx, nk, c.game, c.userID, guildID); err != nil {
		return nil, err
	}
	if err := nk.GroupUsersAdd(ctx, "", guildID, []string{c.userID}); err != nil {
		// Compensate: the user is not in the group, so the index must not say so.
		if derr := dropMembership(ctx, nk, c.game, c.userID, guildID); derr != nil {
			logger.Error("guild_accept: compensating delete of membership of %s failed: %v", c.userID, derr)
		}
		if isGroupFull(err) {
			return nil, ErrGuildFull
		}
		return nil, fmt.Errorf("guild: add %s to group %s: %w", c.userID, guildID, err)
	}
	if err := deleteInvite(ctx, nk, c.game, guildID, c.userID); err != nil {
		// The user is in; a stale invite is harmless (accept is refused for a
		// member by the create-only index).
		logger.Warn("guild_accept: delete invite of %s failed: %v", c.userID, err)
	}

	g, err := getGuild(ctx, nk, c.game, guildID)
	if err != nil {
		return nil, err
	}
	return g, nil
}

// ---------------------------------------------------------------------------
// guild_leave
// ---------------------------------------------------------------------------

// GuildLeaveRPC handles guild_leave {}. The only leader cannot leave while other
// members remain: they must promote an officer to leader first. The sole member
// leaving deletes the guild.
func GuildLeaveRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	c, err := begin(ctx, logger, RPCGuildLeave, payload, true)
	if err != nil {
		return "", err
	}
	resp, err := doLeave(ctx, nk, c, logger)
	if err != nil {
		return "", clientError(logger, RPCGuildLeave, c.userID, err)
	}
	return respond(resp)
}

func doLeave(ctx context.Context, nk groupNK, c rpcCall, logger runtime.Logger) (ActionResponse, error) {
	m, err := readMembership(ctx, nk, c.game, c.userID)
	if err != nil {
		return ActionResponse{}, err
	}
	if m == nil {
		return ActionResponse{}, ErrNotGuildMember
	}
	guildID := m.GuildID

	g, err := getGuild(ctx, nk, c.game, guildID)
	if errors.Is(err, ErrGuildNotFound) {
		// The guild is gone (deleted, or never was this game's): the index
		// record is stale. Removing it is what the caller asked for.
		if derr := dropMembership(ctx, nk, c.game, c.userID, guildID); derr != nil {
			return ActionResponse{}, derr
		}
		return ActionResponse{UserID: c.userID}, nil
	}
	if err != nil {
		return ActionResponse{}, err
	}

	all, err := members(ctx, nk, g.GetId())
	if err != nil {
		return ActionResponse{}, err
	}
	var (
		callerRole Role
		inGroup    bool
		username   string
		leaders    int
	)
	for _, mem := range all {
		if mem.Role == Leader {
			leaders++
		}
		if mem.UserID == c.userID {
			callerRole, inGroup, username = mem.Role, true, mem.Username
		}
	}

	switch {
	case !inGroup:
		// The group no longer lists the caller (removed outside these RPCs):
		// only the stale index record is left to clean up.
	case callerRole == Leader && leaders == 1 && len(all) > 1:
		return ActionResponse{}, ErrLastLeader
	case len(all) == 1:
		if err := nk.GroupDelete(ctx, g.GetId()); err != nil {
			return ActionResponse{}, fmt.Errorf("guild: delete group %s: %w", g.GetId(), err)
		}
	default:
		if err := nk.GroupUserLeave(ctx, g.GetId(), c.userID, username); err != nil {
			return ActionResponse{}, fmt.Errorf("guild: leave group %s: %w", g.GetId(), err)
		}
	}
	if err := dropMembership(ctx, nk, c.game, c.userID, guildID); err != nil {
		return ActionResponse{}, err
	}
	return ActionResponse{GuildID: guildID, UserID: c.userID}, nil
}

// ---------------------------------------------------------------------------
// guild_kick, guild_promote, guild_demote
// ---------------------------------------------------------------------------

// GuildKickRPC handles guild_kick {user_id}.
func GuildKickRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return targetRPC(ctx, logger, nk, RPCGuildKick, ActionKick, payload)
}

// GuildPromoteRPC handles guild_promote {user_id}. Promoting an officer to
// leader is the leadership transfer.
func GuildPromoteRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return targetRPC(ctx, logger, nk, RPCGuildPromote, ActionPromote, payload)
}

// GuildDemoteRPC handles guild_demote {user_id}.
func GuildDemoteRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return targetRPC(ctx, logger, nk, RPCGuildDemote, ActionDemote, payload)
}

func targetRPC(ctx context.Context, logger runtime.Logger, nk groupNK, rpc string, action Action, payload string) (string, error) {
	c, err := begin(ctx, logger, rpc, payload, true)
	if err != nil {
		return "", err
	}
	resp, err := actOnTarget(ctx, nk, c, action)
	if err != nil {
		return "", clientError(logger, rpc, c.userID, err)
	}
	return respond(resp)
}

// actOnTarget runs a kick, promote or demote. The target must be a member of
// the caller's own guild; a user of another guild is ErrNotGuildMember, the
// cross-guild refusal. The role matrix (Permitted) is the authority, so the
// Nakama calls pass the system caller id "".
func actOnTarget(ctx context.Context, nk groupNK, c rpcCall, action Action) (ActionResponse, error) {
	g, callerRole, err := callerGuild(ctx, nk, c.game, c.userID)
	if err != nil {
		return ActionResponse{}, err
	}
	targetID := c.req.UserID
	if targetID == "" {
		return ActionResponse{}, ErrUserIDRequired
	}
	if targetID == c.userID {
		return ActionResponse{}, ErrSelfTarget
	}
	targetRole, ok, err := memberRole(ctx, nk, g.GetId(), targetID)
	if err != nil {
		return ActionResponse{}, err
	}
	if !ok {
		return ActionResponse{}, ErrNotGuildMember
	}
	if !Permitted(action, callerRole, targetRole) {
		return ActionResponse{}, ErrPermissionDenied
	}

	guildID := g.GetId()
	users := []string{targetID}
	resp := ActionResponse{GuildID: guildID, UserID: targetID}
	switch action {
	case ActionKick:
		if err := nk.GroupUsersKick(ctx, "", guildID, users); err != nil {
			return ActionResponse{}, fmt.Errorf("guild: kick %s from %s: %w", targetID, guildID, err)
		}
		if err := dropMembership(ctx, nk, c.game, targetID, guildID); err != nil {
			return ActionResponse{}, err
		}
	case ActionPromote:
		if err := nk.GroupUsersPromote(ctx, "", guildID, users); err != nil {
			return ActionResponse{}, fmt.Errorf("guild: promote %s in %s: %w", targetID, guildID, err)
		}
		resp.Role = Promoted(targetRole).String()
	case ActionDemote:
		if err := nk.GroupUsersDemote(ctx, "", guildID, users); err != nil {
			return ActionResponse{}, fmt.Errorf("guild: demote %s in %s: %w", targetID, guildID, err)
		}
		resp.Role = Demoted(targetRole).String()
	default:
		return ActionResponse{}, ErrPermissionDenied
	}
	return resp, nil
}

// ---------------------------------------------------------------------------
// guild_list, guild_get
// ---------------------------------------------------------------------------

// GuildListRPC handles guild_list {name_prefix?, limit?, cursor?}. Nakama's
// group list has no metadata filter, so groups of other games are dropped here.
// A page can therefore hold fewer guilds than limit while a cursor is still
// returned.
func GuildListRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	c, err := begin(ctx, logger, RPCGuildList, payload, false)
	if err != nil {
		return "", err
	}
	resp, err := doList(ctx, nk, c)
	if err != nil {
		return "", clientError(logger, RPCGuildList, c.userID, err)
	}
	return respond(resp)
}

func doList(ctx context.Context, nk groupNK, c rpcCall) (GuildListResponse, error) {
	prefix := strings.TrimSpace(c.req.NamePrefix)
	if prefix != "" {
		if !utf8.ValidString(prefix) || utf8.RuneCountInString(prefix) > MaxNameRunes {
			return GuildListResponse{}, ErrInvalidName
		}
		for _, r := range prefix {
			// '%' and '_' are SQL LIKE wildcards in Nakama's name filter.
			if r == '%' || r == '_' || unicode.IsControl(r) {
				return GuildListResponse{}, ErrInvalidName
			}
		}
	}
	limit := c.req.Limit
	switch {
	case limit <= 0:
		limit = DefaultListLimit
	case limit > MaxListLimit:
		limit = MaxListLimit
	}

	// Scope the filter to the game: the default game keeps bare names, so with
	// no prefix it lists everything and relies on the metadata filter below.
	name := gamectx.Scoped(c.game, prefix)
	if name != "" {
		name += "%"
	}
	groups, next, err := nk.GroupsList(ctx, name, "", nil, nil, limit, c.req.Cursor)
	if err != nil {
		return GuildListResponse{}, fmt.Errorf("guild: list groups: %w", err)
	}
	resp := GuildListResponse{Guilds: make([]GuildView, 0, len(groups)), Cursor: next}
	for _, g := range groups {
		if gg, ok := GroupGame(g); !ok || gg != c.game {
			continue
		}
		resp.Guilds = append(resp.Guilds, viewOf(g))
	}
	return resp, nil
}

// GuildGetRPC handles guild_get {guild_id?}: the named guild or, with no id,
// the caller's own. The guild must belong to the session game.
func GuildGetRPC(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	c, err := begin(ctx, logger, RPCGuildGet, payload, false)
	if err != nil {
		return "", err
	}
	resp, err := doGet(ctx, nk, c)
	if err != nil {
		return "", clientError(logger, RPCGuildGet, c.userID, err)
	}
	return respond(resp)
}

func doGet(ctx context.Context, nk groupNK, c rpcCall) (GuildGetResponse, error) {
	guildID := c.req.GuildID
	if guildID == "" {
		m, err := readMembership(ctx, nk, c.game, c.userID)
		if err != nil {
			return GuildGetResponse{}, err
		}
		if m == nil {
			return GuildGetResponse{}, ErrGuildNotFound
		}
		guildID = m.GuildID
	}
	g, err := getGuild(ctx, nk, c.game, guildID)
	if err != nil {
		return GuildGetResponse{}, err
	}
	all, err := members(ctx, nk, g.GetId())
	if err != nil {
		return GuildGetResponse{}, err
	}
	resp := GuildGetResponse{Guild: viewOf(g), Members: make([]MemberView, 0, len(all))}
	for _, m := range all {
		resp.Members = append(resp.Members, MemberView{UserID: m.UserID, Username: m.Username, Role: m.Role.String()})
	}
	return resp, nil
}
