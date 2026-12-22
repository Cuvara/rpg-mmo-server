package moderation

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"time"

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
func eventsRPC(ctx context.Context, _ runtime.Logger, store Store, payload string) (string, error) {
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
		rows, err := listEvents(ctx, store, index, queryEventsBetween(0, settled), 1, orderSeqDescending)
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
	rows, err := listEvents(ctx, store, index, queryEventsBetween(after, settled), limit+eventFetchSlack, orderSeqAscending)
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

func listEvents(ctx context.Context, store Store, index, query string, limit int, order string) ([]Event, error) {
	objects, _, err := store.StorageIndexList(ctx, "", index, query, limit, []string{order}, "")
	if err != nil {
		return nil, storageError("list moderation events", err)
	}
	if objects == nil {
		return nil, nil
	}
	events := make([]Event, 0, len(objects.Objects))
	for _, object := range objects.Objects {
		var event Event
		if err := json.Unmarshal([]byte(object.Value), &event); err != nil || event.EventID == "" {
			return nil, fmt.Errorf("%w: invalid moderation event %s", ErrInternal, object.Key)
		}
		events = append(events, event)
	}
	return events, nil
}

// listDueAccountBans returns the user ids whose account record holds the native
// ban and whose timer has passed at nowUnix. The permanent sentinel never
// qualifies, whatever the index returned.
func listDueAccountBans(ctx context.Context, store Store, limit int, nowUnix int64) ([]string, error) {
	objects, _, err := store.StorageIndexList(ctx, "", AccountBanUntilIndex, queryDueAccountBans(nowUnix), limit,
		[]string{orderBanUntilAscending}, "")
	if err != nil {
		return nil, storageError("list due account bans", err)
	}
	if objects == nil {
		return nil, nil
	}
	var users []string
	for _, object := range objects.Objects {
		var record AccountRecord
		if err := json.Unmarshal([]byte(object.Value), &record); err != nil {
			return nil, fmt.Errorf("%w: invalid account moderation record %s", ErrInternal, object.Key)
		}
		if object.UserId == "" || object.UserId == SystemUserID {
			continue
		}
		if record.NativeBan && !active(record.BanUntil, time.Unix(nowUnix, 0)) {
			users = append(users, object.UserId)
		}
	}
	return users, nil
}
