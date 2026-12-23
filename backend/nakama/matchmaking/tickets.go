package matchmaking

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/social"
	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
)

// membershipIndex is the slice of the social package's per-user party index
// this package reads: {"party_id": "..."}. The social type is unexported, and
// the record is part of the storage contract (collection, key and JSON shape),
// so it is read here with the exported collection and key constants.
type membershipIndex struct {
	PartyID string `json:"party_id"`
}

// ticketSpec is everything the server decides about a ticket. It is computed
// once per ticket from server state and the one client value that is used (the
// requested content id), never from the client's own properties.
type ticketSpec struct {
	Game         string
	Content      string
	Bounds       Content
	PartyID      string
	PartyVersion string
	PartySize    int
}

// sessionUserID returns the caller's user id, or "" when the invocation has no
// client session (a runtime.http_key call or a server-side invocation).
func sessionUserID(ctx context.Context) string {
	userID, _ := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	sessionID, _ := ctx.Value(runtime.RUNTIME_CTX_SESSION_ID).(string)
	if userID == "" || sessionID == "" {
		return ""
	}
	return userID
}

// resolveGame returns the session game. An invalid GAMES configuration is logged
// and answered as ErrInternal; any other refusal (a game not on the allow-list)
// is returned as is.
func resolveGame(ctx context.Context, logger runtime.Logger) (string, error) {
	game, err := gamectx.GameFromContext(ctx, "")
	if err == nil {
		return game, nil
	}
	if errors.Is(err, gamectx.ErrGamesConfig) {
		logger.Error("matchmaking: invalid %s configuration: %v", gamectx.EnvGames, err)
		return "", ErrInternal
	}
	return "", err
}

// clientError returns err when it is already a client-facing runtime error.
// Anything else is an unexpected failure: it is logged with op and answered as
// ErrInternal, because storage error strings leak schema.
func clientError(logger runtime.Logger, op string, err error) error {
	var re *runtime.Error
	if errors.As(err, &re) {
		return err
	}
	logger.Error("matchmaking: %s: %v", op, err)
	return ErrInternal
}

// resolveTicket computes the server-owned ticket values for userID in game and
// refuses what the ticket rules refuse (ADR-37 decision 5). It is the single
// resolver used by BeforeMatchmakerAdd and, as a fallback, by
// AfterMatchmakerAdd. Refusals are *runtime.Error values; any other error is an
// unexpected storage or ban-check failure.
func (h *Hooks) resolveTicket(ctx context.Context, nk nakamaAPI, game, userID, requestedContent string) (*ticketSpec, error) {
	if h.cfg.Bans != nil {
		banned, err := h.cfg.Bans.IsBanned(ctx, game, userID)
		if err != nil {
			// Fail closed: a ban that cannot be checked is not a ban that is absent.
			return nil, fmt.Errorf("ban check %s: %w", userID, err)
		}
		if banned {
			return nil, ErrBanned
		}
	}

	bounds, ok := h.cfg.Lookup(game, requestedContent)
	if !ok {
		return nil, ErrUnknownContent
	}

	spec := &ticketSpec{Game: game, Content: requestedContent, Bounds: bounds, PartySize: 1}

	partyID, err := readPartyIndex(ctx, nk, game, userID)
	if err != nil {
		return nil, err
	}
	if partyID != "" {
		party, version, err := readPartyVersioned(ctx, nk, game, partyID)
		if err != nil {
			return nil, err
		}
		// A membership index whose party record is gone is stale: the caller is
		// solo.
		if party != nil {
			if party.LeaderID != userID {
				return nil, ErrNotPartyLeader
			}
			spec.PartyID = party.ID
			spec.PartyVersion = version
			spec.PartySize = len(party.Members)
			if spec.PartySize >= bounds.MaxPlayers {
				return nil, ErrPartyTooLarge
			}
		}
	}
	return spec, nil
}

// readPartyIndex returns the party id of userID's membership index in game, or
// "" when the user is in no party. It reads only game's own collection.
func readPartyIndex(ctx context.Context, nk nakamaAPI, game, userID string) (string, error) {
	collection := gamectx.Scoped(game, social.MembershipCollection)
	objs, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: collection,
		Key:        social.MembershipKey,
		UserID:     userID,
	}})
	if err != nil {
		return "", fmt.Errorf("read membership %s: %w", userID, err)
	}
	for _, o := range objs {
		if o.GetCollection() != collection || o.GetKey() != social.MembershipKey {
			continue
		}
		var m membershipIndex
		if err := json.Unmarshal([]byte(o.GetValue()), &m); err != nil {
			return "", fmt.Errorf("corrupt membership record %s: %w", userID, err)
		}
		return m.PartyID, nil
	}
	return "", nil
}

// escapeQueryValue backslash-escapes every byte of s that is not an ASCII letter,
// digit or '_', so a value can never inject matchmaker query syntax. Game ids
// match ^[a-z][a-z0-9]{1,23}$ and content ids [A-Za-z0-9_.-]{1,64} (checked by
// the configuration), so in practice only '.' and '-' are escaped; the escaping
// holds the line if either restriction ever loosens.
func escapeQueryValue(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_':
			b.WriteByte(c)
		default:
			b.WriteByte('\\')
			b.WriteByte(c)
		}
	}
	return b.String()
}

// ticketQuery is the only query a ticket carries: same game, same content, and
// nothing else. The processor, not the client, owns matching beyond that.
func ticketQuery(game, content string) string {
	return "+properties." + PropGame + ":" + escapeQueryValue(game) +
		" +properties." + PropContent + ":" + escapeQueryValue(content)
}

// BeforeMatchmakerAdd is the BeforeRt hook on MatchmakerAdd. It accepts a ticket
// only from a solo player or from the leader of a storage party, and overwrites
// the message with server values: properties, counts and query. The client's
// requested content id (string property "content") is the only client value
// used, and only after it passes the game's content configuration.
func (h *Hooks) BeforeMatchmakerAdd(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, in *rtapi.Envelope) (*rtapi.Envelope, error) {
	userID := sessionUserID(ctx)
	if userID == "" {
		return nil, ErrUnauthenticated
	}
	add := in.GetMatchmakerAdd()
	if add == nil {
		return nil, ErrInvalidPayload
	}
	game, err := resolveGame(ctx, logger)
	if err != nil {
		return nil, err
	}

	var api nakamaAPI = nk
	spec, err := h.resolveTicket(ctx, api, game, userID, add.GetStringProperties()[PropContent])
	if err != nil {
		return nil, clientError(logger, "resolve ticket", err)
	}

	// Overwrite, never merge: every client key is dropped.
	add.StringProperties = map[string]string{
		PropGame:         spec.Game,
		PropContent:      spec.Content,
		PropPartyID:      spec.PartyID,
		PropPartyVersion: spec.PartyVersion,
	}
	add.NumericProperties = map[string]float64{PropPartySize: float64(spec.PartySize)}
	add.MinCount = 2
	add.MaxCount = int32(spec.Bounds.MaxPlayers)
	add.CountMultiple = nil
	add.Query = ticketQuery(spec.Game, spec.Content)
	return in, nil
}

// AfterMatchmakerAdd is the AfterRt hook on MatchmakerAdd. It writes the ticket
// record, one per user and game: a requeue overwrites the record, so the older
// ticket id no longer matches and the processor skips it. Errors are logged and
// returned (Nakama ignores an AfterRt error beyond logging it).
//
// Nakama hands this hook the envelope the BeforeRt hook returned, so the
// rewritten properties are normally present and are used as is. When they are
// not (game differs from the session game, or content is missing), the ticket
// values are recomputed with the same resolver the BeforeRt hook uses.
func (h *Hooks) AfterMatchmakerAdd(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, out, in *rtapi.Envelope) error {
	userID := sessionUserID(ctx)
	if userID == "" {
		return ErrUnauthenticated
	}
	ticket := out.GetMatchmakerTicket().GetTicket()
	if ticket == "" {
		logger.Error("matchmaking: matchmaker add answered without a ticket id for %s", userID)
		return ErrInternal
	}
	game, err := resolveGame(ctx, logger)
	if err != nil {
		return err
	}

	var api nakamaAPI = nk
	props := in.GetMatchmakerAdd().GetStringProperties()
	spec, ok := h.specFromProperties(game, in.GetMatchmakerAdd())
	if !ok {
		spec, err = h.resolveTicket(ctx, api, game, userID, props[PropContent])
		if err != nil {
			return clientError(logger, "recompute ticket", err)
		}
	}

	now := h.cfg.now()
	rec := &TicketRecord{
		Ticket:       ticket,
		UserID:       userID,
		Content:      spec.Content,
		PartyID:      spec.PartyID,
		PartyVersion: spec.PartyVersion,
		PartySize:    spec.PartySize,
		CreatedAt:    now.Unix(),
		ExpiresAt:    now.Add(h.cfg.TicketTTL).Unix(),
	}
	// Version "": unconditional overwrite of the user's one live record.
	if _, err := api.StorageWrite(ctx, []*runtime.StorageWrite{ticketWrite(game, rec, "")}); err != nil {
		logger.Error("matchmaking: write ticket record %s: %v", userID, err)
		return ErrInternal
	}
	return nil
}

// specFromProperties reads the server-written properties back from add. It
// reports false unless they are complete and consistent with game and the
// configured content, in which case the caller recomputes them.
func (h *Hooks) specFromProperties(game string, add *rtapi.MatchmakerAdd) (*ticketSpec, bool) {
	props := add.GetStringProperties()
	if props[PropGame] != game {
		return nil, false
	}
	bounds, ok := h.cfg.Lookup(game, props[PropContent])
	if !ok {
		return nil, false
	}
	size, ok := add.GetNumericProperties()[PropPartySize]
	if !ok || size < 1 || size != float64(int(size)) || int(size) >= bounds.MaxPlayers {
		return nil, false
	}
	return &ticketSpec{
		Game:         game,
		Content:      props[PropContent],
		Bounds:       bounds,
		PartyID:      props[PropPartyID],
		PartyVersion: props[PropPartyVersion],
		PartySize:    int(size),
	}, true
}

// BeforeMatchmakerRemove is the BeforeRt hook on MatchmakerRemove. It deletes
// the caller's ticket record when the cancelled ticket is the recorded one, so
// the processor skips it. It never refuses: Nakama itself refuses a ticket of
// another session, and an orphaned own ticket must stay cancellable. The record
// key is per caller, so another user's record cannot be reached.
//
// A failed read or delete is logged and the cancel proceeds: the record expires
// by itself and a ticket Nakama removed never reaches the processor again.
func (h *Hooks) BeforeMatchmakerRemove(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, in *rtapi.Envelope) (*rtapi.Envelope, error) {
	userID := sessionUserID(ctx)
	if userID == "" {
		return nil, ErrUnauthenticated
	}
	remove := in.GetMatchmakerRemove()
	if remove == nil {
		return nil, ErrInvalidPayload
	}
	game, err := resolveGame(ctx, logger)
	if err != nil {
		return nil, err
	}

	var api nakamaAPI = nk
	rec, version, err := readTicket(ctx, api, game, userID)
	if err != nil {
		logger.Error("matchmaking: read ticket record for cancel: %v", err)
		return in, nil
	}
	if rec == nil || rec.Ticket != remove.GetTicket() {
		return in, nil
	}
	if err := api.StorageDelete(ctx, []*runtime.StorageDelete{ticketDelete(game, userID, version)}); err != nil {
		// A version conflict means a requeue replaced the record between the read
		// and the delete: the new record belongs to the new ticket and stays.
		logger.Warn("matchmaking: delete ticket record %s: %v", userID, err)
	}
	return in, nil
}
