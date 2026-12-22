package moderation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// ownerSwap answers every read with a different owner on each object.
type ownerSwap struct {
	*fakeStore
	owner string
}

func (o ownerSwap) StorageRead(ctx context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error) {
	objects, err := o.fakeStore.StorageRead(ctx, reads)
	for _, object := range objects {
		object.UserId = o.owner
	}
	return objects, err
}

const feedStart = "00000000000000000001-00000000"

func forgedEventValue(t *testing.T, id string, seq int64, user string) string {
	t.Helper()
	return mustJSON(t, Event{Seq: seq, EventID: id, Kind: KindBan, UserID: user, Scope: ScopeAccount, Until: PermanentUntil})
}

// TestForgedEventsAreNotReturned: a row a client wrote into an unprotected event
// collection is not returned, does not move the cursor and does not starve the
// page, in each event collection.
func TestForgedEventsAreNotReturned(t *testing.T) {
	cases := []struct {
		name       string
		scope      string
		collection string
		ban        string
	}{
		{"game events", ScopeGame, Collection("gamea", EventCollection), `{"game_id":"gamea","user_id":"victim","actor":"op","reason":"r","permanent":true}`},
		{"account events", ScopeAccount, AccountEventCollection, `{"game_id":"gamea","user_id":"victim","actor":"op","reason":"r","permanent":true,"scope":"account"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			at := coreClock(t)
			f := newFakeStore()
			mustCall(t, RPCBan, f, tc.ban)
			*at = at.Add(time.Minute)
			settledSeq := at.Add(-30 * time.Second).UnixNano()

			// A forged id that sorts after every real id, owned by an attacker.
			lateSeq := at.Add(-10 * time.Second).UnixNano()
			late := fmt.Sprintf("%020d-%s", lateSeq, "ffffffff")
			f.Put(tc.collection, late, "attacker", forgedEventValue(t, late, lateSeq, "victim"))
			// Many forged rows in front of the real event must not starve the page.
			earlySeq := at.Add(-time.Minute - time.Second).UnixNano()
			for i := 0; i < 20; i++ {
				id := fmt.Sprintf("%020d-%08x", earlySeq-int64(i), i)
				f.Put(tc.collection, id, "attacker", forgedEventValue(t, id, earlySeq-int64(i), "victim"))
			}
			// System-owned rows that are not genuine events.
			wrongKey := fmt.Sprintf("%020d-%s", settledSeq, "aaaaaaaa")
			f.Put(tc.collection, "not-the-event-id", "", forgedEventValue(t, wrongKey, settledSeq, "victim"))
			badID := "bad-id"
			f.Put(tc.collection, badID, "", forgedEventValue(t, badID, settledSeq, "victim"))
			mismatch := fmt.Sprintf("%020d-%s", settledSeq, "bbbbbbbb")
			f.Put(tc.collection, mismatch, "", forgedEventValue(t, mismatch, settledSeq+1, "victim"))
			f.Put(tc.collection, "corrupt", "", fmt.Sprintf(`{"seq":%d,"event_id":5}`, settledSeq))

			request := func(cursor string) eventsResponse {
				return decodeInto[eventsResponse](t, mustCall(t, RPCEvents, f, js(map[string]any{"game_id": "gamea", "scope": tc.scope, "cursor": cursor, "limit": 5})))
			}
			got := request(feedStart)
			if len(got.Events) != 1 || got.Events[0].Kind != KindBan || got.Events[0].UserID != "victim" {
				t.Fatalf("events = %+v, want the one real ban", got.Events)
			}
			if got.Cursor != got.Events[0].EventID || got.Cursor >= late {
				t.Fatalf("cursor = %q moved past the real event (forged id %q)", got.Cursor, late)
			}
			if again := request(got.Cursor); len(again.Events) != 0 || again.Cursor != got.Cursor {
				t.Fatalf("forged rows leaked after the real event: %+v", again)
			}
			if start := request(""); start.Cursor != got.Cursor {
				t.Fatalf("empty-cursor answer = %q, want the real newest %q", start.Cursor, got.Cursor)
			}

			// A new real event after the forgery is still delivered.
			*at = at.Add(time.Minute)
			mustCall(t, RPCBan, f, strings.Replace(tc.ban, `"victim"`, `"victim2"`, 1))
			*at = at.Add(time.Minute)
			next := request(got.Cursor)
			if len(next.Events) != 1 || next.Events[0].UserID != "victim2" {
				t.Fatalf("real event after forgery = %+v", next.Events)
			}
		})
	}
}

// TestSweepIgnoresForgedAccountRecords: a record a client wrote into the account
// collection under a foreign key, or a system-owned row that is not a user
// record, never triggers UsersUnbanId.
func TestSweepIgnoresForgedAccountRecords(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()
	due := mustJSON(t, AccountRecord{BanUntil: at.Unix() - 100, NativeBan: true})
	f.Put(AccountRecordCollection, "not-current", "mallory", due)
	f.Put(AccountRecordCollection, RecordKey, "", due)
	f.Put(AccountRecordCollection, RecordKey, "broken", fmt.Sprintf(`{"native_ban":true,"ban_until":%d,"reason":5}`, at.Unix()-100))
	out := decodeInto[struct {
		Lifted int `json:"lifted"`
		Failed int `json:"failed"`
	}](t, mustCall(t, RPCLiftExpired, f, `{}`))
	if out.Lifted != 0 || out.Failed != 0 || f.Calls(methodUsersUnban) != 0 {
		t.Fatalf("sweep = %+v, unban calls %d", out, f.Calls(methodUsersUnban))
	}
	if len(f.Objects(AccountAuditCollection)) != 0 || len(f.Objects(AccountEventCollection)) != 0 {
		t.Fatal("forged record produced an audit or an event")
	}
}

// TestLoadRecordsRequiresOwner: a record row owned by someone else is refused.
func TestLoadRecordsRequiresOwner(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()
	seedAccount(t, f, "owner", AccountRecord{BanUntil: at.Unix() + 100, NativeBan: true})
	if _, err := GetStatus(serverCtx(), f, "", "owner", *at); err != nil {
		t.Fatal(err)
	}
	reader := ownerSwap{f, "someone-else"}
	if _, _, err := LoadAccountRecord(serverCtx(), reader, "owner"); !errors.Is(err, ErrInternal) {
		t.Fatalf("owner mismatch error = %v", err)
	}
}

// TestSweepAdvancesPastFailures: rows that fail to lift do not hide the due bans
// behind them when the failures exceed one page.
func TestSweepAdvancesPastFailures(t *testing.T) {
	at := coreClock(t)
	f := newFakeStore()
	for i, user := range []string{"due-1", "due-2", "due-3"} {
		seedAccount(t, f, user, AccountRecord{BanUntil: at.Unix() - int64(300-100*i), NativeBan: true})
	}
	f.FailOn(methodUsersUnban, errors.New("nakama down"), 2)
	out := decodeInto[struct {
		Lifted int `json:"lifted"`
		Failed int `json:"failed"`
	}](t, mustCall(t, RPCLiftExpired, f, `{"limit":1}`))
	if out.Lifted != 1 || out.Failed != 2 {
		t.Fatalf("sweep = %+v, want 1 lifted and 2 failed", out)
	}
}

func TestIsProtectedCollection(t *testing.T) {
	protected := []string{
		RecordCollection, AuditCollection, EventCollection, ReportCollection,
		AccountRecordCollection, AccountAuditCollection, AccountEventCollection,
		"gamea.moderation", "gamea.moderation_audit", "gamea.moderation_event", "gamea.moderation_report",
		"a.b.moderation_event", "x.account_moderation", "x.account_moderation_audit", "x.account_moderation_event",
	}
	open := []string{
		"", "moderations", "moderation_events", "gamea.moderation_event.x", "gamea.moderation.", "gamea",
		"social_party", "gamea.profile", "account", "moderation-audit", "Moderation", "gamea.account_moderation_x",
	}
	for _, name := range protected {
		if !IsProtectedCollection(name) {
			t.Errorf("IsProtectedCollection(%q) = false, want true", name)
		}
	}
	for _, name := range open {
		if IsProtectedCollection(name) {
			t.Errorf("IsProtectedCollection(%q) = true, want false", name)
		}
	}
}
