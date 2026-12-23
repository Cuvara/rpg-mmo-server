package chat

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
)

// gRPC status codes used for the runtime errors below. Nakama returns the code to
// the client, so the choice is part of the contract: PermissionDenied is "never
// retry", ResourceExhausted is "retry later", Internal is "retry, not your fault".
const (
	codeInvalidArgument   = 3
	codePermissionDenied  = 7
	codeResourceExhausted = 8
	codeInternal          = 13
)

// Client-facing errors of the chat hooks. None of them carries internal detail.
var (
	// ErrChatDenied refuses a join, a send or a history read the caller may not
	// make. One message for every cause (not a member, other game, unknown group)
	// so a client cannot probe which rooms or groups exist.
	ErrChatDenied = runtime.NewError("chat: not permitted", codePermissionDenied)
	// ErrChatMuted refuses a muted caller.
	ErrChatMuted = runtime.NewError("chat: you are muted", codePermissionDenied)
	// ErrChatBanned refuses a banned caller.
	ErrChatBanned = runtime.NewError("chat: you are banned", codePermissionDenied)
	// ErrChatRateLimited refuses a send over the per-user rate.
	ErrChatRateLimited = runtime.NewError("chat: sending too fast", codeResourceExhausted)
	// ErrChatBadContent refuses a message whose content is not {"text": "<string>"}.
	ErrChatBadContent = runtime.NewError(`chat: content must be {"text": "<string>"}`, codeInvalidArgument)
	// ErrChatBadChannel refuses a join or history request that names no usable channel.
	ErrChatBadChannel = runtime.NewError("chat: invalid channel", codeInvalidArgument)
	// ErrChatInternal is the only error a reader or storage failure turns into.
	ErrChatInternal = runtime.NewError("internal error", codeInternal)
)

// Hooks holds the injected dependencies of the chat before- and after-hooks. It
// is safe for concurrent use as long as the injected dependencies are.
type Hooks struct {
	deps Deps
	// warnNoModeration makes the "no moderation reader" warning fire once.
	warnNoModeration sync.Once
}

// New validates deps and returns the hooks. Filter and Limiter are required.
// Now defaults to time.Now. See Deps for how the other nils behave.
func New(d Deps) (*Hooks, error) {
	if d.Filter == nil {
		return nil, errors.New("chat: Deps.Filter is required")
	}
	if d.Limiter == nil {
		return nil, errors.New("chat: Deps.Limiter is required")
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Hooks{deps: d}, nil
}

// session is the authenticated caller of a realtime message.
type session struct {
	userID string
	game   string
}

// caller reads the user id and the game of the session. The game comes from the
// "game" session variable (ADR-33), never from the message. A message with no
// user id is refused: only server-side sends carry none (see the package doc),
// and a join or history read has no business without a session.
func (h *Hooks) caller(ctx context.Context) (session, error) {
	userID, _ := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if userID == "" {
		return session{}, ErrChatDenied
	}
	game, err := gamectx.GameFromContext(ctx, "")
	if err != nil {
		return session{}, err
	}
	return session{userID: userID, game: game}, nil
}

// internal logs the cause of a reader failure and returns the generic error.
func internal(logger runtime.Logger, what string, err error) error {
	if logger != nil {
		logger.Error("chat: %s: %v", what, err)
	}
	return ErrChatInternal
}

// checkModeration refuses a muted or banned caller. Ban wins over mute. A nil
// ModerationReader skips the check (see Deps).
func (h *Hooks) checkModeration(ctx context.Context, logger runtime.Logger, nk runtime.NakamaModule, s session) error {
	if h.deps.Moderation == nil {
		h.warnNoModeration.Do(func() {
			if logger != nil {
				logger.Warn("chat: no ModerationReader injected; mute and ban are not enforced")
			}
		})
		return nil
	}
	muted, banned, err := h.deps.Moderation.Status(ctx, nk, s.game, s.userID)
	if err != nil {
		return internal(logger, "moderation status", err)
	}
	if banned {
		return ErrChatBanned
	}
	if muted {
		return ErrChatMuted
	}
	return nil
}

// authorizeRoom is the join check of a zone or party room for the session user.
func (h *Hooks) authorizeRoom(ctx context.Context, logger runtime.Logger, nk runtime.NakamaModule, s session, room Room) error {
	if room.Game != s.game {
		return ErrChatDenied // a room of another game
	}
	switch room.Kind {
	case KindZone:
		if h.deps.Maps != nil && !h.deps.Maps.HasMap(ctx, s.game, room.ID) {
			return ErrChatDenied
		}
		return nil
	case KindParty:
		if h.deps.Parties == nil {
			return ErrChatDenied // fail closed
		}
		member, err := h.deps.Parties.IsPartyMember(ctx, nk, s.game, room.ID, s.userID)
		if err != nil {
			return internal(logger, "party membership", err)
		}
		if !member {
			return ErrChatDenied
		}
		return nil
	default:
		return ErrChatDenied
	}
}

// authorizeGuild is the join check of a guild (group) channel for the session user.
func (h *Hooks) authorizeGuild(ctx context.Context, logger runtime.Logger, nk runtime.NakamaModule, s session, groupID string) error {
	if h.deps.Guilds == nil {
		return ErrChatDenied // fail closed
	}
	if !validUserID(groupID) { // a Nakama group id has the same UUID shape
		return ErrChatBadChannel
	}
	game, err := h.deps.Guilds.GuildGame(ctx, nk, groupID)
	if err != nil {
		return internal(logger, "guild game", err)
	}
	if game == "" || game != s.game {
		return ErrChatDenied
	}
	member, err := h.deps.Guilds.IsGuildMember(ctx, nk, groupID, s.userID)
	if err != nil {
		return internal(logger, "guild membership", err)
	}
	if !member {
		return ErrChatDenied
	}
	return nil
}

// BeforeChannelJoin is the RegisterBeforeRt hook of "ChannelJoin" (ADR-37
// decision 2). It refuses a muted or banned caller, a DIRECT_MESSAGE join, a raw
// "w." room and any room whose join check fails. A whisper join is rewritten to
// the game-scoped room "w.<h>" (see joinWhisper); every other accepted join is
// returned unchanged.
func (h *Hooks) BeforeChannelJoin(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, in *rtapi.Envelope) (*rtapi.Envelope, error) {
	join := in.GetChannelJoin()
	if join == nil {
		return nil, ErrChatBadChannel
	}
	s, err := h.caller(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.checkModeration(ctx, logger, nk, s); err != nil {
		return nil, err
	}
	switch rtapi.ChannelJoin_Type(join.GetType()) {
	case rtapi.ChannelJoin_ROOM:
		name := join.GetTarget()
		if target, ok := ParseWhisperTarget(name); ok {
			return h.joinWhisper(ctx, logger, nk, s, target, in)
		}
		if strings.HasPrefix(name, WhisperPrefix+".") || strings.HasPrefix(name, WhisperRoomPrefix+".") {
			return nil, ErrChatBadChannel // malformed whisper target, or a raw w. room
		}
		room, err := ParseRoom(name)
		if err != nil {
			return nil, ErrChatBadChannel
		}
		if err := h.authorizeRoom(ctx, logger, nk, s, room); err != nil {
			return nil, err
		}
		return in, nil
	case rtapi.ChannelJoin_GROUP:
		if err := h.authorizeGuild(ctx, logger, nk, s, join.GetTarget()); err != nil {
			return nil, err
		}
		return in, nil
	case rtapi.ChannelJoin_DIRECT_MESSAGE:
		// Nakama direct messages are never used (ADR-37 revision): their history
		// is shared by every game on the stack.
		return nil, ErrChatDenied
	default:
		return nil, ErrChatBadChannel
	}
}

// sendContent is the only accepted shape of a client message.
type sendContent struct {
	Text *string `json:"text"`
}

// parseSendContent accepts exactly one JSON object with exactly one member,
// "text", a string. Any other shape (extra member, null, array, trailing data)
// is refused, because the hook rewrites the content and must not pass client
// fields through.
func parseSendContent(raw string) (string, error) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	var c sendContent
	if err := dec.Decode(&c); err != nil || c.Text == nil {
		return "", ErrChatBadContent
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return "", ErrChatBadContent // trailing data
	}
	return *c.Text, nil
}

// rateKey is the limiter key: "<game>/<user id>". The game is part of the key
// so a user's bucket is per game, matching every other per-game record.
func rateKey(s session) string { return s.game + "/" + s.userID }

// BeforeChannelMessageSend is the RegisterBeforeRt hook of "ChannelMessageSend".
// The order is mute and ban check (ADR-37 decision 2), channel authorization,
// rate limit, content shape, length, word filter, rewrite. The returned envelope
// carries {"text": <masked>, "game": <session game>} and nothing else from the
// client.
//
// Channel authorization runs on every send, not only at join: presence in a
// Nakama channel outlives the right to be there. A user who left the party or the
// guild, or who is now blocked by the whisper partner, still holds the channel
// presence and could keep sending. The check is the one BeforeListChannelMessages
// makes (authorizeChannel); a channel the caller may not use, a direct-message id
// and an id that does not decode are all refused with ErrChatDenied.
//
// The channel check sits after the moderation check and before the rate limit on
// purpose: a refused send never spent a token, like a muted one, so an
// unauthorized sender cannot drain the bucket it needs for its real channels. The
// price is that refused sends are not rate limited; each costs at most one cheap
// read, and Nakama's own socket limits bound the flood.
//
// A send with no user id in ctx is let through unchanged: that is a server-side
// send (nk.ChannelMessageSend), if Nakama routes one through this hook at all.
func (h *Hooks) BeforeChannelMessageSend(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, in *rtapi.Envelope) (*rtapi.Envelope, error) {
	send := in.GetChannelMessageSend()
	if send == nil {
		return nil, ErrChatBadContent
	}
	if userID, _ := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string); userID == "" {
		return in, nil
	}
	s, err := h.caller(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.checkModeration(ctx, logger, nk, s); err != nil {
		return nil, err
	}
	ch, ok := decodeChannelID(send.GetChannelId())
	if !ok {
		return nil, ErrChatDenied
	}
	if err := h.authorizeChannel(ctx, logger, nk, s, send.GetChannelId(), ch); err != nil {
		if errors.Is(err, ErrChatBadChannel) {
			err = ErrChatDenied // a send names no channel it may probe
		}
		return nil, err
	}
	if !h.deps.Limiter.AllowAt(rateKey(s), h.deps.Now()) {
		return nil, ErrChatRateLimited
	}
	text, err := parseSendContent(send.GetContent())
	if err != nil {
		return nil, err
	}
	if err := ValidateLength(text); err != nil {
		return nil, err
	}
	masked, _ := h.deps.Filter.Mask(s.game, text)

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]string{"text": masked, "game": s.game}); err != nil {
		return nil, internal(logger, "encode content", err)
	}
	return &rtapi.Envelope{
		Cid: in.GetCid(),
		Message: &rtapi.Envelope_ChannelMessageSend{ChannelMessageSend: &rtapi.ChannelMessageSend{
			ChannelId: send.GetChannelId(),
			Content:   strings.TrimSuffix(buf.String(), "\n"),
		}},
	}, nil
}

// BeforeChannelMessageUpdate is the RegisterBeforeRt hook of
// "ChannelMessageUpdate". Edits are off in v1 (ADR-37), so it returns nil, which
// turns the message off. The client gets no reply.
func (h *Hooks) BeforeChannelMessageUpdate(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *rtapi.Envelope) (*rtapi.Envelope, error) {
	return nil, nil
}

// channelID is a decoded Nakama channel id.
type channelID struct {
	mode       int
	subject    string
	subcontext string
	label      string
}

// Nakama stream modes that appear in a channel id.
const (
	channelModeRoom  = 2
	channelModeGroup = 3
	channelModeDM    = 4
)

const nilUUID = "00000000-0000-0000-0000-000000000000"

// decodeChannelID splits a Nakama channel id "<mode>.<subject>.<subcontext>.<label>".
//
// nk.ChannelIdBuild is the only forward direction nakama-common offers, so the
// decode is this plugin's. The format is Nakama server behaviour and the Nakama
// source is not in the module cache. What the decode relies on, and what the
// chat leg must confirm on a running Nakama (the test in hooks_test.go fixes the
// assumption):
//
//	room:   "2" "" "" "<room name>"          -> "2...<room name>"
//	group:  "3" "<group id>" "" ""           -> "3.<group id>.."
//	direct: "4" "<user id>" "<user id>" ""   -> "4.<a>.<b>."
//
// A room name may itself contain dots, so only the first three dots split. A nil
// UUID is read as empty. An id that does not split into four parts, or whose mode
// is not a number, is not decodable and the callers refuse it.
func decodeChannelID(id string) (channelID, bool) {
	parts := strings.SplitN(id, ".", 4)
	if len(parts) != 4 {
		return channelID{}, false
	}
	mode, err := strconv.Atoi(parts[0])
	if err != nil {
		return channelID{}, false
	}
	c := channelID{mode: mode, subject: parts[1], subcontext: parts[2], label: parts[3]}
	if c.subject == nilUUID {
		c.subject = ""
	}
	if c.subcontext == nilUUID {
		c.subcontext = ""
	}
	return c, true
}

// BeforeListChannelMessages is the RegisterBeforeListChannelMessages hook: the
// REST history call. It applies the join check to the channel id, so a client
// cannot read a channel it could not join. It refuses:
//
//   - an id it cannot decode, and any direct-message id (mode 4);
//   - a room that is not a zone or party room of the session game passing the
//     join checks, or a whisper room (w.<h>) with no whisper_room record that
//     lists the caller, or whose partner is blocked in either direction;
//   - a group that is not a guild of the session game with the caller as member;
//   - a muted or banned caller, as a join would.
//
// The checks are authorizeChannel, the same ones every send makes.
func (h *Hooks) BeforeListChannelMessages(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, in *api.ListChannelMessagesRequest) (*api.ListChannelMessagesRequest, error) {
	s, err := h.caller(ctx)
	if err != nil {
		return nil, err
	}
	id := in.GetChannelId()
	ch, ok := decodeChannelID(id)
	if !ok {
		return nil, ErrChatBadChannel
	}
	if err := h.checkModeration(ctx, logger, nk, s); err != nil {
		return nil, err
	}
	if err := h.authorizeChannel(ctx, logger, nk, s, id, ch); err != nil {
		return nil, err
	}
	return in, nil
}

// authorizeChannel decides whether the session user may use a decoded channel
// now, for a history read or a send. id is the raw channel id (the key of the
// whisper_room record), ch its decoding. It does not check mute or ban; the
// callers do that first. It returns nil for a zone or party room of the session
// game the user passes the join check for, a whisper room whose record lists the
// user and has no block between the pair, and a guild channel of the session game
// the user belongs to. ErrChatBadChannel is a structural refusal, ErrChatDenied
// every other one, ErrChatInternal a reader failure.
func (h *Hooks) authorizeChannel(ctx context.Context, logger runtime.Logger, nk runtime.NakamaModule, s session, id string, ch channelID) error {
	switch ch.mode {
	case channelModeRoom:
		if ch.subject != "" || ch.subcontext != "" {
			return ErrChatBadChannel
		}
		if isWhisperRoomLabel(ch.label) {
			return h.authorizeWhisper(ctx, logger, nk, s, id)
		}
		room, err := ParseRoom(ch.label)
		if err != nil {
			return ErrChatBadChannel
		}
		return h.authorizeRoom(ctx, logger, nk, s, room)
	case channelModeGroup:
		if ch.subcontext != "" || ch.label != "" {
			return ErrChatBadChannel
		}
		return h.authorizeGuild(ctx, logger, nk, s, ch.subject)
	case channelModeDM:
		return ErrChatDenied
	default:
		return ErrChatBadChannel
	}
}

// authorizeWhisper checks a whisper room by its channel id: the whisper_room
// record of the session game must list the caller, and (when Blocks is set)
// neither user may have blocked the other. The record is the only proof of
// membership, so a third user, and the same pair in another game, are refused. A
// block is refused with the same ErrChatDenied as a non-member, so it is not
// revealed.
func (h *Hooks) authorizeWhisper(ctx context.Context, logger runtime.Logger, nk runtime.NakamaModule, s session, id string) error {
	users, found, err := h.whisperUsers(ctx, nk, s.game, id)
	if err != nil {
		return internal(logger, "whisper room", err)
	}
	if !found || !containsUser(users, s.userID) {
		return ErrChatDenied
	}
	if h.deps.Blocks == nil {
		return nil
	}
	for _, other := range users {
		if other == s.userID {
			continue
		}
		for _, pair := range [2][2]string{{s.userID, other}, {other, s.userID}} {
			blocked, err := h.deps.Blocks.Blocked(ctx, nk, s.game, pair[0], pair[1])
			if err != nil {
				return internal(logger, "block check", err)
			}
			if blocked {
				return ErrChatDenied
			}
		}
	}
	return nil
}

func containsUser(users []string, userID string) bool {
	for _, u := range users {
		if u == userID {
			return true
		}
	}
	return false
}

// Notification fields of a whisper (ADR-37, "Whisper delivery").
const (
	// WhisperNotificationSubject is the subject of the whisper notification.
	WhisperNotificationSubject = "whisper"
	// WhisperNotificationCode is the Nakama notification code. Nakama reserves
	// negative codes; a positive code is the plugin's. Other plugin packages
	// must use a different code.
	WhisperNotificationCode = 2001
	// WhisperKind is the "kind" content field.
	WhisperKind = "whisper"
)

// AfterChannelMessageSend is the RegisterAfterRt hook of "ChannelMessageSend".
// For a send to a whisper room it tells the other user, through a
// non-persistent notification with content {game, kind: "whisper", from} and no
// message text, that a whisper arrived: the target is usually not joined to the
// room. The target's client joins "whisper.<from>" and reads the history through
// the checked history call. A send to any other room does nothing.
//
// Nakama runs an after-hook asynchronously after the reply, so its error is only
// logged by Nakama; this hook logs what it can and returns it too.
func (h *Hooks) AfterChannelMessageSend(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, _, in *rtapi.Envelope) error {
	send := in.GetChannelMessageSend()
	if send == nil {
		return nil
	}
	ch, ok := decodeChannelID(send.GetChannelId())
	if !ok || ch.mode != channelModeRoom || !isWhisperRoomLabel(ch.label) {
		return nil
	}
	userID, _ := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if userID == "" {
		return nil // a server-side send: nobody to notify as
	}
	game, err := gamectx.GameFromContext(ctx, "")
	if err != nil {
		return err
	}
	users, found, err := h.whisperUsers(ctx, nk, game, send.GetChannelId())
	if err != nil {
		return internal(logger, "whisper room", err)
	}
	if !found || !containsUser(users, userID) {
		return nil
	}
	for _, other := range users {
		if other == userID {
			continue
		}
		content := map[string]interface{}{"game": game, "kind": WhisperKind, "from": userID}
		if err := nk.NotificationSend(ctx, other, WhisperNotificationSubject, content, WhisperNotificationCode, "", false); err != nil {
			return internal(logger, fmt.Sprintf("whisper notification to %s", other), err)
		}
	}
	return nil
}
