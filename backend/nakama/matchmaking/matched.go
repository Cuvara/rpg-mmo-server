package matchmaking

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/social"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Cancel reasons sent in a match_cancelled notification. The client reacts to
// every one of them the same way: it queues again.
const (
	cancelReasonPartyChanged = "party_changed"
	cancelReasonTicketGone   = "ticket_gone"
	cancelReasonConflict     = "conflict"
)

// ticketRead is one ticket record with the storage version it was read at.
type ticketRead struct {
	record  *TicketRecord
	version string
}

// partyRead is one party record with the storage version it was read at.
type partyRead struct {
	party   *social.Party
	version string
}

// Matched is the MatchmakerMatched hook (ADR-37 decision 5, "Match record").
// The processor has already chosen the tickets; this hook re-checks that every
// ticket and party is still what the processor saw, expands the tickets into
// members and writes the match record together with the deletes of the ticket
// records, in one MultiUpdate.
//
// It returns "" on every path: ADR-37 names no authoritative Nakama match, and
// an empty match id is what Nakama requires for a relayed (non-authoritative)
// match. A refusal is not an error either: it sends match_cancelled so the
// players queue again and returns "", nil. The hook never returns an error,
// because Nakama would then drop the match without telling anyone.
func (h *Hooks) Matched(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, entries []runtime.MatchmakerEntry) (string, error) {
	var api nakamaAPI = nk

	game, content, ok := matchedScope(logger, entries)
	if !ok {
		return "", nil
	}
	bounds, ok := h.cfg.Lookup(game, content)
	if !ok {
		// The configuration changed between the ticket and the match, or the
		// ticket was forged past the BeforeRt hook. Nothing to enter, so the
		// players are told to queue again.
		logger.Error("matchmaker matched: content %q is not configured for game %q", content, game)
		h.cancelMatch(ctx, logger, api, game, entryUsers(entries), cancelReasonTicketGone)
		return "", nil
	}

	// Re-read every ticket record, then every party record of those tickets:
	// one StorageRead batch each.
	entryUserIDs := entryUsers(entries)
	tickets, err := matchedReadTickets(ctx, api, game, entryUserIDs)
	if err != nil {
		logger.Error("matchmaker matched: %v", err)
		h.cancelMatch(ctx, logger, api, game, entryUserIDs, cancelReasonConflict)
		return "", nil
	}
	partyIDs := make([]string, 0, len(entries))
	for _, userID := range entryUserIDs {
		if t := tickets[userID]; t != nil && t.record.PartyID != "" {
			partyIDs = append(partyIDs, t.record.PartyID)
		}
	}
	parties, err := matchedReadParties(ctx, api, game, partyIDs)
	if err != nil {
		logger.Error("matchmaker matched: %v", err)
		h.cancelMatch(ctx, logger, api, game, entryUserIDs, cancelReasonConflict)
		return "", nil
	}

	// Everyone who must hear about an abort: every entry user and every member
	// of every party that is still readable.
	notifyUsers := append([]string(nil), entryUserIDs...)
	for _, p := range parties {
		notifyUsers = append(notifyUsers, p.party.Members...)
	}

	members := make([]string, 0, bounds.MaxPlayers)
	ticketIDs := make([]string, 0, len(entries))
	deletes := make([]*runtime.StorageDelete, 0, len(entries))
	for _, e := range entries {
		userID := e.GetPresence().GetUserId()
		t := tickets[userID]
		if t == nil || t.record.Ticket != e.GetTicket() || t.record.Content != content {
			h.cancelMatch(ctx, logger, api, game, notifyUsers, cancelReasonTicketGone)
			return "", nil
		}
		if t.record.PartyID == "" {
			members = append(members, userID)
		} else {
			p := parties[t.record.PartyID]
			if p == nil || p.party.LeaderID != userID || p.version != t.record.PartyVersion {
				h.cancelMatch(ctx, logger, api, game, notifyUsers, cancelReasonPartyChanged)
				return "", nil
			}
			members = append(members, p.party.Members...)
		}
		ticketIDs = append(ticketIDs, e.GetTicket())
		deletes = append(deletes, ticketDelete(game, userID, t.version))
	}

	seen := make(map[string]struct{}, len(members))
	for _, m := range members {
		if _, dup := seen[m]; dup || m == "" {
			// One user in two tickets, or in a ticket and a party: the pool
			// cannot be entered as one instance party.
			logger.Warn("matchmaker matched: duplicate or empty member %q", m)
			h.cancelMatch(ctx, logger, api, game, notifyUsers, cancelReasonPartyChanged)
			return "", nil
		}
		seen[m] = struct{}{}
	}
	if len(members) < bounds.MinPlayers || len(members) > bounds.MaxPlayers {
		logger.Warn("matchmaker matched: %d members outside [%d, %d] for %s/%s",
			len(members), bounds.MinPlayers, bounds.MaxPlayers, game, content)
		h.cancelMatch(ctx, logger, api, game, notifyUsers, cancelReasonPartyChanged)
		return "", nil
	}

	matchID, err := newMatchID()
	if err != nil {
		logger.Error("matchmaker matched: %v", err)
		h.cancelMatch(ctx, logger, api, game, notifyUsers, cancelReasonConflict)
		return "", nil
	}
	now := h.cfg.now()
	match := &Match{
		ID:        matchID,
		GameID:    game,
		Content:   content,
		Members:   members,
		Tickets:   ticketIDs,
		CreatedAt: now.Unix(),
		ExpiresAt: now.Add(h.cfg.MatchWindow).Unix(),
	}

	// One atomic update: the match record appears only if every ticket record
	// is still at the version read, so a concurrent requeue (which overwrites
	// the ticket record) fails the whole update and no match is half-made.
	if _, _, err := api.MultiUpdate(ctx, nil, []*runtime.StorageWrite{matchWrite(game, match)}, deletes, nil, false); err != nil {
		logger.Warn("matchmaker matched: write match %s: %v", matchID, err)
		h.cancelMatch(ctx, logger, api, game, notifyUsers, cancelReasonConflict)
		return "", nil
	}

	extra := map[string]any{
		"match_id":   matchID,
		"party_id":   MatchPartyPrefix + matchID,
		"content":    content,
		"expires_at": match.ExpiresAt,
	}
	// The record exists, so a failed send is not a failed match: the logged
	// error is all there is, the client can still enter with the id it knows.
	if err := notify(ctx, api, game, KindMatchFound, NotificationCodeMatchFound, members, extra); err != nil {
		logger.Error("matchmaker matched: %v", err)
	}
	return "", nil
}

// matchedScope returns the common game and content of the entries. ok is false
// (with the reason logged) when there are no entries, an entry has no user, or
// the entries disagree: one match never crosses games or content.
func matchedScope(logger runtime.Logger, entries []runtime.MatchmakerEntry) (game, content string, ok bool) {
	if len(entries) == 0 {
		logger.Error("matchmaker matched: no entries")
		return "", "", false
	}
	for i, e := range entries {
		if e == nil || e.GetPresence() == nil || e.GetPresence().GetUserId() == "" {
			logger.Error("matchmaker matched: entry %d has no user", i)
			return "", "", false
		}
		props := e.GetProperties()
		g, _ := props[PropGame].(string)
		c, _ := props[PropContent].(string)
		if g == "" || c == "" {
			logger.Error("matchmaker matched: entry %d (ticket %s) has no game or content", i, e.GetTicket())
			return "", "", false
		}
		if i == 0 {
			game, content = g, c
			continue
		}
		if g != game || c != content {
			logger.Error("matchmaker matched: entries differ: %s/%s and %s/%s", game, content, g, c)
			return "", "", false
		}
	}
	return game, content, true
}

// entryUsers returns the user id of every entry, in order.
func entryUsers(entries []runtime.MatchmakerEntry) []string {
	users := make([]string, 0, len(entries))
	for _, e := range entries {
		users = append(users, e.GetPresence().GetUserId())
	}
	return users
}

// cancelMatch tells every user that the match did not happen, so the client
// queues again. A failed send is logged: it cannot be handled any better.
func (h *Hooks) cancelMatch(ctx context.Context, logger runtime.Logger, nk nakamaAPI, game string, userIDs []string, reason string) {
	err := notify(ctx, nk, game, KindMatchCancelled, NotificationCodeMatchCancelled,
		uniqueStrings(userIDs), map[string]any{"reason": reason})
	if err != nil {
		logger.Error("matchmaker matched: %v", err)
	}
}

// uniqueStrings returns the values without repeats, in first-seen order.
func uniqueStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// matchedReadTickets reads the ticket record of every user in one batch. A
// user without a record is absent from the result.
func matchedReadTickets(ctx context.Context, nk nakamaAPI, game string, userIDs []string) (map[string]*ticketRead, error) {
	collection := gamectx.Scoped(game, TicketCollection)
	reads := make([]*runtime.StorageRead, 0, len(userIDs))
	for _, userID := range userIDs {
		reads = append(reads, &runtime.StorageRead{Collection: collection, Key: TicketKey, UserID: userID})
	}
	objs, err := nk.StorageRead(ctx, reads)
	if err != nil {
		return nil, fmt.Errorf("read tickets: %w", err)
	}
	out := make(map[string]*ticketRead, len(objs))
	for _, o := range objs {
		if o.GetCollection() != collection || o.GetKey() != TicketKey {
			continue
		}
		var r TicketRecord
		if err := json.Unmarshal([]byte(o.GetValue()), &r); err != nil {
			return nil, fmt.Errorf("corrupt ticket record %s: %w", o.GetUserId(), err)
		}
		out[o.GetUserId()] = &ticketRead{record: &r, version: o.GetVersion()}
	}
	return out, nil
}

// matchedReadParties reads the party record of every id in one batch. An id
// without a record is absent from the result.
func matchedReadParties(ctx context.Context, nk nakamaAPI, game string, partyIDs []string) (map[string]*partyRead, error) {
	out := make(map[string]*partyRead, len(partyIDs))
	partyIDs = uniqueStrings(partyIDs)
	if len(partyIDs) == 0 {
		return out, nil
	}
	collection := gamectx.Scoped(game, social.PartyCollection)
	reads := make([]*runtime.StorageRead, 0, len(partyIDs))
	for _, id := range partyIDs {
		reads = append(reads, &runtime.StorageRead{Collection: collection, Key: id, UserID: ""})
	}
	objs, err := nk.StorageRead(ctx, reads)
	if err != nil {
		return nil, fmt.Errorf("read parties: %w", err)
	}
	for _, o := range objs {
		if o.GetCollection() != collection {
			continue
		}
		var p social.Party
		if err := json.Unmarshal([]byte(o.GetValue()), &p); err != nil {
			return nil, fmt.Errorf("corrupt party record %s: %w", o.GetKey(), err)
		}
		out[o.GetKey()] = &partyRead{party: &p, version: o.GetVersion()}
	}
	return out, nil
}
