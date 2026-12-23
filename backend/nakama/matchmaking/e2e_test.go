package matchmaking

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
)

// e2eWorld is one matchmaking world: a store, a movable clock and the hooks
// wired to both, exactly as Register wires them.
type e2eWorld struct {
	t     *testing.T
	store *memStore
	nk    *fakeNK
	now   time.Time
	hooks *Hooks
}

func newE2EWorld(t *testing.T) *e2eWorld {
	t.Helper()
	w := &e2eWorld{t: t, store: newMemStore(), now: fixedNow()}
	w.nk = newFakeNK(w.store)
	cfg := testTicketConfig(nil)
	cfg.Now = func() time.Time { return w.now }
	w.hooks = NewHooks(cfg)
	return w
}

// queue runs the realtime path of one ticket: the BeforeRt hook rewrites the
// client envelope, the AfterRt hook stores the ticket record, and the processor
// entry is built from the rewritten envelope the way Nakama builds it.
func (w *e2eWorld) queue(game, userID, content, ticket string) (*fakeEntry, error) {
	w.t.Helper()
	ctx := sessionCtx(userID, game)
	in := clientAdd(content)
	rewritten, err := w.hooks.BeforeMatchmakerAdd(ctx, noopLogger{}, nil, w.nk, in)
	if err != nil {
		return nil, err
	}
	if err := w.hooks.AfterMatchmakerAdd(ctx, noopLogger{}, nil, w.nk, ticketEnv(ticket), rewritten); err != nil {
		w.t.Fatalf("AfterMatchmakerAdd(%s): %v", userID, err)
	}

	add := rewritten.GetMatchmakerAdd()
	props := make(map[string]interface{}, len(add.GetStringProperties())+len(add.GetNumericProperties()))
	for k, v := range add.GetStringProperties() {
		props[k] = v
	}
	for k, v := range add.GetNumericProperties() {
		props[k] = v
	}
	return newFakeEntry(userID, ticket, w.now.Unix(), props), nil
}

func (w *e2eWorld) matchGet(game, matchID string) (MatchGetResponse, error) {
	w.t.Helper()
	out, err := w.hooks.MatchGetRPC(serverCtx(nil), noopLogger{}, nil, w.nk, rpcPayload(w.t, game, MatchPartyPrefix+matchID))
	if err != nil {
		return MatchGetResponse{}, err
	}
	var resp MatchGetResponse
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		w.t.Fatalf("decode match_get answer %q: %v", out, err)
	}
	return resp, nil
}

func e2eUsers(entries []runtime.MatchmakerEntry) []string {
	users := make([]string, 0, len(entries))
	for _, e := range entries {
		users = append(users, e.GetPresence().GetUserId())
	}
	sort.Strings(users)
	return users
}

// TestEndToEndTicketsToMatchGet follows one match the whole way: a party leader
// and a solo player queue, the processor forms one match, the matched hook
// writes the record, match_get answers every member, and once the window has
// passed match_get refuses.
func TestEndToEndTicketsToMatchGet(t *testing.T) {
	w := newE2EWorld(t)
	seedPartyOf(t, w.store, "cuvara", "p1", "u1", "u1", "u2")

	// A party member that is not the leader cannot queue; nothing is written.
	if _, err := w.queue("cuvara", "u2", "crypt", "t-u2"); !errors.Is(err, ErrNotPartyLeader) {
		t.Fatalf("non-leader queue err = %v, want ErrNotPartyLeader", err)
	}
	if _, ok := readTicketRecord(t, w.store, "cuvara", "u2"); ok {
		t.Fatal("a refused ticket left a ticket record")
	}

	leader, err := w.queue("cuvara", "u1", "crypt", "t-u1")
	if err != nil {
		t.Fatalf("leader queue: %v", err)
	}
	solo, err := w.queue("cuvara", "u3", "crypt", "t-u3")
	if err != nil {
		t.Fatalf("solo queue: %v", err)
	}

	// The entries carry the server's values, not the forged client ones.
	if got := leader.GetProperties()[PropGame]; got != "cuvara" {
		t.Errorf("leader game property = %v, want cuvara", got)
	}
	if got := leader.GetProperties()[PropPartyID]; got != "p1" {
		t.Errorf("leader party property = %v, want p1", got)
	}
	if got := leader.GetProperties()[PropPartySize]; got != float64(2) {
		t.Errorf("leader party size = %v, want 2", got)
	}
	if got := solo.GetProperties()[PropPartyID]; got != "" {
		t.Errorf("solo party property = %v, want empty", got)
	}
	for _, u := range []string{"u1", "u3"} {
		if _, ok := readTicketRecord(t, w.store, "cuvara", u); !ok {
			t.Fatalf("no ticket record for %s", u)
		}
	}

	matches := w.hooks.Process(context.Background(), noopLogger{}, nil, w.nk, toEntries(leader, solo))
	if len(matches) != 1 {
		t.Fatalf("Process formed %d matches, want 1", len(matches))
	}
	if got, want := e2eUsers(matches[0]), []string{"u1", "u3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("matched entries = %v, want %v", got, want)
	}

	matchID, err := w.hooks.Matched(context.Background(), noopLogger{}, nil, w.nk, matches[0])
	if err != nil {
		t.Fatalf("Matched: %v", err)
	}
	if matchID != "" {
		t.Errorf("Matched returned %q, want empty (relayed match)", matchID)
	}

	records := make([]*Match, 0, 1)
	// One record, system-owned, found through the notification the members get.
	for _, n := range w.store.notifications() {
		if n.Subject != KindMatchFound {
			continue
		}
		id, _ := n.Content["match_id"].(string)
		resp, err := w.matchGet("cuvara", id)
		if err != nil {
			t.Fatalf("match_get for %s: %v", n.UserID, err)
		}
		records = append(records, &Match{ID: resp.MatchID, Members: resp.Members})
		if resp.GameID != "cuvara" || resp.Content != "crypt" {
			t.Errorf("match_get game/content = %s/%s, want cuvara/crypt", resp.GameID, resp.Content)
		}
		if got, want := sorted(resp.Members...), []string{"u1", "u2", "u3"}; !reflect.DeepEqual(got, want) {
			t.Errorf("match_get members = %v, want %v", got, want)
		}
		if resp.ExpiresAt != resp.CreatedAt+int64(MatchWindow/time.Second) {
			t.Errorf("match window = %d s, want %d", resp.ExpiresAt-resp.CreatedAt, MatchWindow/time.Second)
		}
	}
	if got, want := w.sc().notified(KindMatchFound), []string{"u1", "u2", "u3"}; !reflect.DeepEqual(got, want) {
		t.Errorf("match_found sent to %v, want every member %v", got, want)
	}
	if len(records) != 3 {
		t.Fatalf("read the match through %d notifications, want 3", len(records))
	}
	id := records[0].ID
	for _, r := range records {
		if r.ID != id {
			t.Errorf("members got different match ids: %s and %s", id, r.ID)
		}
	}
	if len(w.sc().matches("cuvara")) != 1 {
		t.Errorf("%d match records, want 1", len(w.sc().matches("cuvara")))
	}
	for _, u := range []string{"u1", "u3"} {
		if w.sc().hasTicket("cuvara", u) {
			t.Errorf("ticket record of %s survives the match", u)
		}
	}

	// Another game never resolves this match.
	if _, err := w.matchGet("zeta", id); !errors.Is(err, ErrMatchNotFound) {
		t.Errorf("match_get in zeta err = %v, want ErrMatchNotFound", err)
	}

	// Inside the window the answer still holds; at expires_at it is refused.
	w.now = w.now.Add(MatchWindow - time.Second)
	if _, err := w.matchGet("cuvara", id); err != nil {
		t.Errorf("match_get one second before expiry: %v", err)
	}
	w.now = w.now.Add(time.Second)
	if _, err := w.matchGet("cuvara", id); !errors.Is(err, ErrMatchExpired) {
		t.Errorf("match_get at expiry err = %v, want ErrMatchExpired", err)
	}
}

// TestEndToEndTimeoutAndCancel covers the other two ends of a ticket: an
// unmatched ticket times out through the processor, and a cancelled ticket is
// skipped.
func TestEndToEndTimeoutAndCancel(t *testing.T) {
	w := newE2EWorld(t)

	a, err := w.queue("cuvara", "u1", "crypt", "t-u1")
	if err != nil {
		t.Fatalf("queue u1: %v", err)
	}
	b, err := w.queue("cuvara", "u3", "crypt", "t-u3")
	if err != nil {
		t.Fatalf("queue u3: %v", err)
	}

	// u3 cancels: the record goes and the processor skips the ticket.
	remove := removeEnv("t-u3")
	if _, err := w.hooks.BeforeMatchmakerRemove(sessionCtx("u3", "cuvara"), noopLogger{}, nil, w.nk, remove); err != nil {
		t.Fatalf("BeforeMatchmakerRemove: %v", err)
	}
	if got := w.hooks.Process(context.Background(), noopLogger{}, nil, w.nk, toEntries(a, b)); len(got) != 0 {
		t.Fatalf("Process matched %d groups with one live ticket, want 0", len(got))
	}

	// The remaining ticket outlives its TTL: the processor deletes the record and
	// tells the owner, and nothing is matched.
	w.now = w.now.Add(w.hooks.cfg.TicketTTL + time.Second)
	if got := w.hooks.Process(context.Background(), noopLogger{}, nil, w.nk, toEntries(a)); len(got) != 0 {
		t.Fatalf("Process matched %d groups for an expired ticket, want 0", len(got))
	}
	if w.sc().hasTicket("cuvara", "u1") {
		t.Error("expired ticket record survives")
	}
	if got, want := w.sc().notified(KindMatchmakerTimeout), []string{"u1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("matchmaker_timeout sent to %v, want %v", got, want)
	}
}

// TestEndToEndTicketRefusals runs the ticket rules through the full hook: solo
// and party tickets are accepted, and the refusals leave no record.
func TestEndToEndTicketRefusals(t *testing.T) {
	w := newE2EWorld(t)
	seedPartyOf(t, w.store, "cuvara", "p1", "u1", "u1", "u2")

	tests := []struct {
		name    string
		game    string
		user    string
		content string
		wantErr *runtime.Error // nil with refused false means accepted
		refused bool           // refused, error not pinned
	}{
		{"solo accepted", "cuvara", "u3", "crypt", nil, false},
		{"party leader accepted", "cuvara", "u1", "crypt", nil, false},
		{"party member refused", "cuvara", "u2", "crypt", ErrNotPartyLeader, false},
		{"unknown content refused", "cuvara", "u3", "no-such-content", ErrUnknownContent, false},
		{"content of another game refused", "cuvara", "u3", "vault", ErrUnknownContent, false},
		{"game outside GAMES refused", "ghost", "u4", "crypt", nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := w.queue(tc.game, tc.user, tc.content, "t-"+tc.name)
			switch {
			case tc.refused:
				if err == nil {
					t.Fatal("ticket accepted, want a refusal")
				}
			case tc.wantErr == nil:
				if err != nil {
					t.Fatalf("err = %v, want accepted", err)
				}
			case !errors.Is(err, tc.wantErr):
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
		})
	}

	// A message of rtapi.Envelope that is not a MatchmakerAdd is refused, not
	// processed: the hook never reads a client value out of another message.
	if _, err := w.hooks.BeforeMatchmakerAdd(sessionCtx("u3", "cuvara"), noopLogger{}, nil, w.nk, &rtapi.Envelope{}); !errors.Is(err, ErrInvalidPayload) {
		t.Errorf("empty envelope err = %v, want ErrInvalidPayload", err)
	}
}

// sc exposes the storage inspection helpers of the other tests on this world's
// store.
func (w *e2eWorld) sc() *scene { return &scene{t: w.t, store: w.store} }
