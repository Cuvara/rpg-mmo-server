package moderation

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// EventSettleWindow holds back the newest events of the feed.
//
// An event id carries the time the action STARTED, while the event becomes
// visible only when its MultiUpdate commits. A reader that saw a newer event
// first would move its cursor past an older event that commits later and never
// see it (ADR-37 review finding). moderation_events therefore returns only
// events whose seq is older than now - EventSettleWindow, which bounds the
// action-to-commit gap; the price is that a kick or ban reaches the gateway
// about EventSettleWindow later. An action that takes longer than the window to
// commit (a stalled database) can still be skipped: the gateway also checks
// moderation at MsgAuth, so the loss is bounded to a live session.
const EventSettleWindow = 2 * time.Second

// eventFetchSlack is the number of extra index rows read per page, so the
// event at the cursor itself and events sharing its seq never starve a page.
const eventFetchSlack = 8

var eventIDPattern = regexp.MustCompile(`^[0-9]{20}-[0-9a-f]{8}$`)

// The three index queries below are Nakama server behaviour that nakama-common
// cannot show (see doc.go, "to verify on a running Nakama"). Each lives in one
// helper, and every caller re-filters and re-sorts the rows in Go.

// queryEventsBetween selects events with minSeq <= seq <= maxSeq, widened by
// seqMargin on both ends: seq is a nanosecond timestamp above 2^53, and an index
// that stores numbers as float64 rounds it by up to a few hundred nanoseconds.
// The exact bounds are applied in Go on the integer seq and the string id.
func queryEventsBetween(minSeq, maxSeq int64) string {
	return fmt.Sprintf("+value.seq:>=%d +value.seq:<=%d", minSeq-seqMargin, maxSeq+seqMargin)
}

const seqMargin = int64(time.Microsecond)

// queryDueAccountBans selects native account bans whose ban_until is <= until.
func queryDueAccountBans(until int64) string {
	return fmt.Sprintf("+value.native_ban:true +value.ban_until:<=%d", until)
}

const (
	orderSeqAscending      = "seq"
	orderSeqDescending     = "-seq"
	orderBanUntilAscending = "ban_until"
)

type eventsRequest struct {
	GameID string `json:"game_id"`
	Scope  string `json:"scope"`
	Cursor string `json:"cursor"`
	Limit  int    `json:"limit"`
}

type eventsResponse struct {
	Events []Event `json:"events"`
	Cursor string  `json:"cursor"`
}

// cursorSeq extracts the seq from an event id cursor.
func cursorSeq(cursor string) (int64, error) {
	if !eventIDPattern.MatchString(cursor) {
		return 0, invalidArgument("cursor")
	}
	seq, err := strconv.ParseInt(cursor[:20], 10, 64)
	if err != nil {
		return 0, invalidArgument("cursor")
	}
	return seq, nil
}

// eventsRPC implements moderation_events. An empty cursor returns no events and
// the newest settled event id (empty when there is none); a cursor returns the
// events after it, ascending by id, up to limit.
func eventsRPC(ctx context.Context, logger runtime.Logger, store Store, payload string) (string, error) {
	var req eventsRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	game, err := resolveGame(ctx, req.GameID)
	if err != nil {
		return "", err
	}
	scope, err := scopeOrDefault(req.Scope)
	if err != nil {
		return "", err
	}
	limit, err := pageLimit(req.Limit)
	if err != nil {
		return "", err
	}
	index := EventIndex(game)
	if scope == ScopeAccount {
		index = AccountEventIndex
	}
	settled := now().UnixNano() - int64(EventSettleWindow)

	if req.Cursor == "" {
		rows, err := listEvents(ctx, logger, store, index, queryEventsBetween(0, settled), 1, orderSeqDescending)
		if err != nil {
			return "", err
		}
		newest := ""
		for _, event := range rows {
			if event.Seq <= settled && event.EventID > newest {
				newest = event.EventID
			}
		}
		return encode(eventsResponse{Events: []Event{}, Cursor: newest})
	}

	after, err := cursorSeq(req.Cursor)
	if err != nil {
		return "", err
	}
	rows, err := listEvents(ctx, logger, store, index, queryEventsBetween(after, settled), limit+eventFetchSlack, orderSeqAscending)
	if err != nil {
		return "", err
	}
	events := make([]Event, 0, limit)
	for _, event := range rows {
		if event.EventID > req.Cursor && event.Seq <= settled {
			events = append(events, event)
		}
	}
	sort.Slice(events, func(i, j int) bool { return events[i].EventID < events[j].EventID })
	if len(events) > limit {
		events = events[:limit]
	}
	cursor := req.Cursor
	if len(events) > 0 {
		cursor = events[len(events)-1].EventID
	}
	return encode(eventsResponse{Events: events, Cursor: cursor})
}

// maxIndexPages bounds how many index pages one call reads while it looks for
// valid rows behind rejected ones.
const maxIndexPages = 10

// systemOwned reports whether a storage row belongs to the system user. Nakama
// lists the system owner as the nil UUID; an empty owner is accepted too.
func systemOwned(userID string) bool {
	return userID == "" || userID == SystemUserID
}

// validEvent decodes one index row and reports whether it is a genuine event of
// the feed: system owned, key equal to the event id, id in the canonical
// format, and seq equal to the id prefix. Only the server writes events, but a
// client may write into a collection nobody has protected yet (see
// IsProtectedCollection); a forged row must neither be returned nor move a
// cursor, so every other row is rejected here.
func validEvent(object *api.StorageObject) (Event, bool) {
	var event Event
	if object == nil || !systemOwned(object.UserId) {
		return event, false
	}
	if err := json.Unmarshal([]byte(object.Value), &event); err != nil {
		return Event{}, false
	}
	if event.EventID == "" || object.Key != event.EventID || !eventIDPattern.MatchString(event.EventID) {
		return Event{}, false
	}
	if prefix, err := strconv.ParseInt(event.EventID[:20], 10, 64); err != nil || prefix != event.Seq {
		return Event{}, false
	}
	return event, true
}

// listEvents returns up to limit valid events. Rejected rows are logged and
// skipped, never an error, and the index cursor is followed (at most
// maxIndexPages pages) so rejected rows cannot starve a page.
func listEvents(ctx context.Context, logger runtime.Logger, store Store, index, query string, limit int, order string) ([]Event, error) {
	events := make([]Event, 0, limit)
	cursor := ""
	for page := 0; page < maxIndexPages; page++ {
		objects, next, err := store.StorageIndexList(ctx, "", index, query, limit, []string{order}, cursor)
		if err != nil {
			return nil, storageError("list moderation events", err)
		}
		if objects == nil {
			return events, nil
		}
		for _, object := range objects.Objects {
			event, ok := validEvent(object)
			if !ok {
				if object != nil {
					logger.Warn("moderation: skipped invalid row %s/%s in event index %s", object.Collection, object.Key, index)
				}
				continue
			}
			events = append(events, event)
		}
		if len(events) >= limit || next == "" {
			return events, nil
		}
		cursor = next
	}
	return events, nil
}

// validAccountRecord decodes one row of the account record index and reports
// whether it is a record the sweep may act on: owned by a user (never the
// system), stored under the account record key and collection.
func validAccountRecord(object *api.StorageObject) (AccountRecord, bool) {
	var record AccountRecord
	if object == nil || systemOwned(object.UserId) || object.Key != RecordKey || object.Collection != AccountRecordCollection {
		return record, false
	}
	if err := json.Unmarshal([]byte(object.Value), &record); err != nil {
		return AccountRecord{}, false
	}
	return record, true
}

// listDueAccountBans returns the user ids whose account record holds the native
// ban and whose timer has passed at nowUnix. The permanent sentinel never
// qualifies, whatever the index returned. It reads up to maxIndexPages index
// pages of limit rows, so a page of rows that fail to lift does not hide the
// ones behind it; it collects every candidate before the caller lifts any,
// because lifting changes the index.
func listDueAccountBans(ctx context.Context, logger runtime.Logger, store Store, limit int, nowUnix int64) ([]string, error) {
	var users []string
	seen := make(map[string]bool)
	cursor := ""
	for page := 0; page < maxIndexPages; page++ {
		objects, next, err := store.StorageIndexList(ctx, "", AccountBanUntilIndex, queryDueAccountBans(nowUnix), limit,
			[]string{orderBanUntilAscending}, cursor)
		if err != nil {
			return nil, storageError("list due account bans", err)
		}
		if objects == nil {
			return users, nil
		}
		for _, object := range objects.Objects {
			record, ok := validAccountRecord(object)
			if !ok {
				if object != nil {
					logger.Warn("moderation: skipped invalid row %s/%s in account ban index", object.Collection, object.Key)
				}
				continue
			}
			if record.NativeBan && !active(record.BanUntil, time.Unix(nowUnix, 0)) && !seen[object.UserId] {
				seen[object.UserId] = true
				users = append(users, object.UserId)
			}
		}
		if next == "" {
			return users, nil
		}
		cursor = next
	}
	return users, nil
}

// protectedNames are the base names of every moderation collection.
var protectedNames = []string{
	RecordCollection, AuditCollection, EventCollection, ReportCollection,
	AccountRecordCollection, AccountAuditCollection, AccountEventCollection,
}

// IsProtectedCollection reports whether a storage collection is written by the
// moderation package only: the game record, audit, event and report collections
// in any game scope and the three account collections. It matches on the part
// after the last '.', like econ.IsSystemCollection, so it fails closed for any
// game id. A client write or delete touching such a collection must be refused
// by the storage before-hooks (nakama-wireup composes this into the ledger
// hooks next to econ.IsSystemCollection): the event feed, the sweep and the
// status lookups trust these rows.
func IsProtectedCollection(name string) bool {
	base := name
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		base = name[i+1:]
	}
	for _, protected := range protectedNames {
		if base == protected {
			return true
		}
	}
	return false
}
