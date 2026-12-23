package matchmaking

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"sort"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/social"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Timeout reasons carried in the KindMatchmakerTimeout notification.
const (
	procReasonExpired      = "expired"
	procReasonPartyChanged = "party_changed"
)

// procEntry is a matchmaker entry with its properties parsed and validated.
type procEntry struct {
	entry   runtime.MatchmakerEntry
	userID  string
	ticket  string
	game    string
	content string
	partyID string // storage party id, empty for a solo ticket
	size    int    // players the ticket stands for
	created int64
}

// procGroupKey identifies one pool: entries only ever match inside it.
type procGroupKey struct {
	game    string
	content string
}

// procTimeout is a ticket the processor found expired or stale.
type procTimeout struct {
	entry   procEntry
	version string // storage version of the ticket record that was read
	reason  string
}

// Process is the RegisterMatchmakerProcessor callback (ADR-37 decision 5). It
// matches on player counts, not ticket counts: a ticket stands for a whole
// party and a party is never split. Only entries whose server-side ticket
// record is current take part; an expired ticket or a changed party times out
// and its owner is told.
func (h *Hooks) Process(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule,
	entries []runtime.MatchmakerEntry,
) [][]runtime.MatchmakerEntry {
	return h.processEntries(ctx, logger, nk, entries)
}

func (h *Hooks) processEntries(ctx context.Context, logger runtime.Logger, nk nakamaAPI,
	entries []runtime.MatchmakerEntry,
) [][]runtime.MatchmakerEntry {
	byGame := make(map[string][]procEntry)
	malformed := 0
	for _, e := range entries {
		pe, ok := h.parseProcEntry(e)
		if !ok {
			malformed++
			continue
		}
		byGame[pe.game] = append(byGame[pe.game], pe)
	}
	if malformed > 0 {
		logger.Debug("matchmaker processor skipped %d malformed or unknown entries", malformed)
	}

	games := make([]string, 0, len(byGame))
	for g := range byGame {
		games = append(games, g)
	}
	sort.Strings(games)

	var matches [][]runtime.MatchmakerEntry
	for _, game := range games {
		eligible := h.procEligible(ctx, logger, nk, game, byGame[game])
		matches = append(matches, h.procMatchGame(eligible)...)
	}
	return matches
}

// parseProcEntry validates the properties the BeforeRt hook wrote. An entry
// that does not parse, or whose game or content is not configured, is skipped.
func (h *Hooks) parseProcEntry(e runtime.MatchmakerEntry) (procEntry, bool) {
	if e == nil || e.GetPresence() == nil {
		return procEntry{}, false
	}
	props := e.GetProperties()
	game, _ := props[PropGame].(string)
	content, _ := props[PropContent].(string)
	partyID, _ := props[PropPartyID].(string)
	ct, ok := h.cfg.Lookup(game, content)
	if !ok {
		return procEntry{}, false
	}
	size, ok := procInt(props[PropPartySize])
	if !ok || size < 1 || size > ct.MaxPlayers-1 {
		return procEntry{}, false
	}
	if partyID == "" && size != 1 {
		return procEntry{}, false
	}
	userID := e.GetPresence().GetUserId()
	if userID == "" || e.GetTicket() == "" {
		return procEntry{}, false
	}
	return procEntry{
		entry:   e,
		userID:  userID,
		ticket:  e.GetTicket(),
		game:    game,
		content: content,
		partyID: partyID,
		size:    size,
		created: e.GetCreateTime(),
	}, true
}

// procInt reads an integral numeric property. Nakama delivers float64.
func procInt(v interface{}) (int, bool) {
	switch n := v.(type) {
	case float64:
		if n != math.Trunc(n) || n < 0 || n > math.MaxInt32 {
			return 0, false
		}
		return int(n), true
	case int:
		return n, true
	case int64:
		if n < 0 || n > math.MaxInt32 {
			return 0, false
		}
		return int(n), true
	}
	return 0, false
}

// procEligible validates one game's entries against storage and returns the
// ones that may match. It reads storage in batches (one read for all ticket
// records, one for all parties), handles the timeouts it finds and fails closed
// on a read error.
func (h *Hooks) procEligible(ctx context.Context, logger runtime.Logger, nk nakamaAPI, game string,
	entries []procEntry,
) []procEntry {
	now := h.cfg.now().Unix()

	// One ticket record per distinct owner.
	collection := gamectx.Scoped(game, TicketCollection)
	reads := make([]*runtime.StorageRead, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		if seen[e.userID] {
			continue
		}
		seen[e.userID] = true
		reads = append(reads, &runtime.StorageRead{Collection: collection, Key: TicketKey, UserID: e.userID})
	}
	objs, err := nk.StorageRead(ctx, reads)
	if err != nil {
		logger.Error("matchmaker processor: read tickets for game %q: %v", game, err)
		return nil
	}
	type stored struct {
		rec     TicketRecord
		version string
	}
	tickets := make(map[string]stored, len(objs))
	for _, o := range objs {
		if o.GetCollection() != collection || o.GetKey() != TicketKey {
			continue
		}
		var rec TicketRecord
		if err := json.Unmarshal([]byte(o.GetValue()), &rec); err != nil {
			logger.Debug("matchmaker processor: corrupt ticket record of %s: %v", o.GetUserId(), err)
			continue
		}
		tickets[o.GetUserId()] = stored{rec: rec, version: o.GetVersion()}
	}

	var timeouts []procTimeout
	var pending []procEntry // ticket is current; party entries still need the party check
	versions := make(map[string]string)
	for _, e := range entries {
		st, ok := tickets[e.userID]
		if !ok || st.rec.Ticket != e.ticket || st.rec.PartyID != e.partyID {
			continue // orphaned or requeued ticket
		}
		versions[e.userID] = st.version
		if st.rec.ExpiresAt <= now {
			timeouts = append(timeouts, procTimeout{entry: e, version: st.version, reason: procReasonExpired})
			continue
		}
		pending = append(pending, e)
	}

	// One party read for every distinct party of the pending entries.
	partyCollection := gamectx.Scoped(game, social.PartyCollection)
	var partyReads []*runtime.StorageRead
	seenParty := make(map[string]bool)
	for _, e := range pending {
		if e.partyID == "" || seenParty[e.partyID] {
			continue
		}
		seenParty[e.partyID] = true
		partyReads = append(partyReads, &runtime.StorageRead{Collection: partyCollection, Key: e.partyID})
	}
	parties := make(map[string]procParty)
	failed := false
	if len(partyReads) > 0 {
		pobjs, err := nk.StorageRead(ctx, partyReads)
		if err != nil {
			logger.Error("matchmaker processor: read parties for game %q: %v", game, err)
			failed = true
		} else {
			for _, o := range pobjs {
				if o.GetCollection() != partyCollection {
					continue
				}
				var p social.Party
				if err := json.Unmarshal([]byte(o.GetValue()), &p); err != nil {
					logger.Debug("matchmaker processor: corrupt party record %s: %v", o.GetKey(), err)
					continue
				}
				parties[o.GetKey()] = procParty{party: p, version: o.GetVersion()}
			}
		}
	}

	var eligible []procEntry
	if !failed {
		for _, e := range pending {
			if e.partyID == "" {
				eligible = append(eligible, e)
				continue
			}
			p, ok := parties[e.partyID]
			if !ok || p.version != tickets[e.userID].rec.PartyVersion || p.party.LeaderID != e.userID {
				timeouts = append(timeouts, procTimeout{entry: e, version: versions[e.userID], reason: procReasonPartyChanged})
				continue
			}
			eligible = append(eligible, e)
		}
	}

	h.procTimeouts(ctx, logger, nk, game, timeouts)
	return eligible
}

// procParty pairs a party record with its storage version.
type procParty struct {
	party   social.Party
	version string
}

// procTimeouts deletes the ticket records of timed-out entries in one
// MultiUpdate and tells each owner. A conflict (the user requeued meanwhile) is
// logged and ignored: nobody is notified and the next run re-evaluates.
func (h *Hooks) procTimeouts(ctx context.Context, logger runtime.Logger, nk nakamaAPI, game string, timeouts []procTimeout) {
	if len(timeouts) == 0 {
		return
	}
	deletes := make([]*runtime.StorageDelete, 0, len(timeouts))
	unique := timeouts[:0:0]
	seen := make(map[string]bool, len(timeouts))
	for _, t := range timeouts {
		if seen[t.entry.userID] {
			continue
		}
		seen[t.entry.userID] = true
		unique = append(unique, t)
		deletes = append(deletes, ticketDelete(game, t.entry.userID, t.version))
	}
	if _, _, err := nk.MultiUpdate(ctx, nil, nil, deletes, nil, false); err != nil {
		logger.Warn("matchmaker processor: delete %d timed-out tickets in game %q: %v", len(deletes), game, err)
		return
	}
	for _, t := range unique {
		extra := map[string]interface{}{"ticket": t.entry.ticket, "reason": t.reason}
		if err := notify(ctx, nk, game, KindMatchmakerTimeout, NotificationCodeMatchmakerTimeout,
			[]string{t.entry.userID}, extra); err != nil {
			logger.Warn("matchmaker processor: %v", err)
		}
	}
}

// procMatchGame groups one game's eligible entries by content and packs each
// group, in a deterministic content order.
func (h *Hooks) procMatchGame(eligible []procEntry) [][]runtime.MatchmakerEntry {
	groups := make(map[procGroupKey][]procEntry)
	for _, e := range eligible {
		k := procGroupKey{game: e.game, content: e.content}
		groups[k] = append(groups[k], e)
	}
	keys := make([]procGroupKey, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].game != keys[j].game {
			return keys[i].game < keys[j].game
		}
		return keys[i].content < keys[j].content
	})

	var out [][]runtime.MatchmakerEntry
	for _, k := range keys {
		ct, ok := h.cfg.Lookup(k.game, k.content)
		if !ok {
			continue
		}
		pool := procDedupe(groups[k])
		for _, m := range procPack(pool, ct) {
			match := make([]runtime.MatchmakerEntry, len(m))
			for i, e := range m {
				match[i] = e.entry
			}
			out = append(out, match)
		}
	}
	return out
}

// procDedupe orders a pool oldest first (create time, then ticket id) and
// drops later entries of a user or party already present.
func procDedupe(pool []procEntry) []procEntry {
	sort.SliceStable(pool, func(i, j int) bool {
		if pool[i].created != pool[j].created {
			return pool[i].created < pool[j].created
		}
		return pool[i].ticket < pool[j].ticket
	})
	users := make(map[string]bool, len(pool))
	parties := make(map[string]bool)
	out := pool[:0]
	for _, e := range pool {
		if users[e.userID] || (e.partyID != "" && parties[e.partyID]) {
			continue
		}
		users[e.userID] = true
		if e.partyID != "" {
			parties[e.partyID] = true
		}
		out = append(out, e)
	}
	return out
}

// procPack forms matches from an age-ordered pool. The oldest unused entry is
// the anchor; a 0/1 subset-sum over the other unused entries picks the subset
// that brings the player total as close to MaxPlayers as possible while
// reaching MinPlayers, preferring older entries on a tie. An anchor that finds
// no fit stays in the pool.
func procPack(pool []procEntry, ct Content) [][]procEntry {
	used := make([]bool, len(pool))
	reach := make([]bool, ct.MaxPlayers+1)
	item := make([]int, ct.MaxPlayers+1)
	var matches [][]procEntry

	for a := range pool {
		if used[a] {
			continue
		}
		anchor := pool[a].size
		for i := range reach {
			reach[i] = false
			item[i] = -1
		}
		reach[anchor] = true
		for i := range pool {
			if i == a || used[i] {
				continue
			}
			sz := pool[i].size
			// Descending sums keep each entry in at most once; a sum is
			// recorded only the first time it is reached, which keeps the
			// older entries.
			for s := ct.MaxPlayers; s >= anchor+sz; s-- {
				if !reach[s] && reach[s-sz] {
					reach[s] = true
					item[s] = i
				}
			}
		}

		lo := ct.MinPlayers
		if lo < anchor+1 {
			lo = anchor + 1
		}
		best := -1
		for s := ct.MaxPlayers; s >= lo; s-- {
			if reach[s] {
				best = s
				break
			}
		}
		if best < 0 {
			continue
		}

		chosen := []int{}
		for cur := best; cur > anchor; {
			i := item[cur]
			chosen = append(chosen, i)
			cur -= pool[i].size
		}
		sort.Ints(chosen)
		match := make([]procEntry, 0, len(chosen)+1)
		match = append(match, pool[a])
		used[a] = true
		for _, i := range chosen {
			match = append(match, pool[i])
			used[i] = true
		}
		matches = append(matches, match)
	}
	return matches
}
