package moderation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/storage"
)

// --- fakes ---

type sourceCall struct {
	scope, game, cursor string
	limit               int
}

// fakeSource is an in-memory moderation feed with Nakama's cursor rules: an
// empty cursor returns no events and the newest id (empty for an empty feed);
// a cursor returns the events after it, ascending, up to limit.
type fakeSource struct {
	mu     sync.Mutex
	feeds  map[string][]Event // by streamKey(scope, game)
	fail   map[string]bool
	calls  []sourceCall
	nextID int
}

func newFakeSource() *fakeSource {
	return &fakeSource{feeds: map[string][]Event{}, fail: map[string]bool{}}
}

func streamKey(scope, game string) string { return scope + "|" + game }

// add appends an event at seq (Unix ns) and returns it.
func (f *fakeSource) add(scope, game, kind, user string, seq int64) Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	e := Event{Seq: seq, EventID: fmt.Sprintf("%020d-%08x", seq, f.nextID), Kind: kind, UserID: user, Scope: scope}
	key := streamKey(scope, game)
	f.feeds[key] = append(f.feeds[key], e)
	sort.Slice(f.feeds[key], func(i, j int) bool { return f.feeds[key][i].EventID < f.feeds[key][j].EventID })
	return e
}

func (f *fakeSource) setFail(scope, game string, fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail[streamKey(scope, game)] = fail
}

func (f *fakeSource) Events(_ context.Context, scope, game, cursor string, limit int) (EventsPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, sourceCall{scope, game, cursor, limit})
	key := streamKey(scope, game)
	if f.fail[key] {
		return EventsPage{}, errors.New("nakama unavailable")
	}
	feed := f.feeds[key]
	if cursor == "" {
		newest := ""
		if len(feed) > 0 {
			newest = feed[len(feed)-1].EventID
		}
		return EventsPage{Events: []Event{}, Cursor: newest}, nil
	}
	events := []Event{}
	for _, e := range feed {
		if e.EventID > cursor && len(events) < limit {
			events = append(events, e)
		}
	}
	next := cursor
	if len(events) > 0 {
		next = events[len(events)-1].EventID
	}
	return EventsPage{Events: events, Cursor: next}, nil
}

func (f *fakeSource) callsFor(scope, game string) []sourceCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []sourceCall
	for _, c := range f.calls {
		if c.scope == scope && c.game == game {
			out = append(out, c)
		}
	}
	return out
}

type eviction struct {
	game, user, kind string
	at               time.Time
}

type fakeSink struct {
	mu      sync.Mutex
	got     []eviction
	onEvict func(eviction)
}

func (s *fakeSink) EvictModerated(_ context.Context, game, userID, kind string, at time.Time) {
	e := eviction{game, userID, kind, at}
	s.mu.Lock()
	s.got = append(s.got, e)
	hook := s.onEvict
	s.mu.Unlock()
	if hook != nil {
		hook(e)
	}
}

func (s *fakeSink) evictions() []eviction {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]eviction(nil), s.got...)
}

type pollResult struct {
	scope string
	ok    bool
}

type fakeMetrics struct {
	mu  sync.Mutex
	got []pollResult
}

func (m *fakeMetrics) ModerationPollResult(scope string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.got = append(m.got, pollResult{scope, ok})
}

// failingCursors wraps a store and fails Load or Save on demand.
type failingCursors struct {
	CursorStore
	failLoad, failSave bool
}

func (f *failingCursors) Load(ctx context.Context, scope, game string) (string, bool, error) {
	if f.failLoad {
		return "", false, errors.New("redis down")
	}
	return f.CursorStore.Load(ctx, scope, game)
}

func (f *failingCursors) Save(ctx context.Context, scope, game, cursor string) error {
	if f.failSave {
		return errors.New("redis down")
	}
	return f.CursorStore.Save(ctx, scope, game, cursor)
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

type harness struct {
	src     *fakeSource
	sink    *fakeSink
	metrics *fakeMetrics
	store   *storage.MemorySessionStore
	cursors CursorStore
}

func newHarness() *harness {
	store := storage.NewMemorySessionStore()
	return &harness{
		src:     newFakeSource(),
		sink:    &fakeSink{},
		metrics: &fakeMetrics{},
		store:   store,
		cursors: NewSessionStoreCursors(store, "gw-1", 0),
	}
}

func (h *harness) poller(games []string, limit int) *Poller {
	return NewPoller(PollerConfig{
		Source:  h.src,
		Games:   games,
		Limit:   limit,
		Cursors: h.cursors,
		Sink:    h.sink,
		Metrics: h.metrics,
		Logger:  quietLogger(),
	})
}

func (h *harness) stored(t *testing.T, scope, game string) (string, bool) {
	t.Helper()
	cursor, found, err := h.cursors.Load(context.Background(), scope, game)
	if err != nil {
		t.Fatalf("load cursor: %v", err)
	}
	return cursor, found
}

func users(evs []eviction) []string {
	out := make([]string, 0, len(evs))
	for _, e := range evs {
		out = append(out, e.game+"/"+e.user+"/"+e.kind)
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// --- tests ---

func TestPollerStartsAtNewest(t *testing.T) {
	tests := []struct {
		name       string
		existing   int
		wantCursor func(last Event) string
	}{
		{name: "non-empty feed", existing: 2, wantCursor: func(last Event) string { return last.EventID }},
		{name: "empty feed", existing: 0, wantCursor: func(Event) string { return zeroCursor }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness()
			var last Event
			for i := 0; i < tt.existing; i++ {
				last = h.src.add(ScopeGame, "cuvara", KindBan, fmt.Sprintf("old%d", i), int64(1000+i))
			}
			p := h.poller([]string{"cuvara"}, 10)
			ctx := context.Background()

			p.tick(ctx)
			if got := h.sink.evictions(); len(got) != 0 {
				t.Fatalf("events before start were applied: %v", users(got))
			}
			cursor, found := h.stored(t, ScopeGame, "cuvara")
			if !found || cursor != tt.wantCursor(last) {
				t.Fatalf("stored cursor = %q found %v, want %q", cursor, found, tt.wantCursor(last))
			}
			if c, found := h.stored(t, ScopeAccount, "cuvara"); !found || c != zeroCursor {
				t.Fatalf("account cursor = %q found %v", c, found)
			}

			h.src.add(ScopeGame, "cuvara", KindKick, "new", 5000)
			p.tick(ctx)
			if got := users(h.sink.evictions()); !equal(got, []string{"cuvara/new/kick"}) {
				t.Fatalf("evictions = %v", got)
			}
		})
	}
}

func TestPollerCursorSurvivesRestart(t *testing.T) {
	h := newHarness()
	ctx := context.Background()
	h.src.add(ScopeGame, "cuvara", KindBan, "before-start", 100)

	first := h.poller([]string{"cuvara"}, 10)
	first.tick(ctx) // starts at newest
	h.src.add(ScopeGame, "cuvara", KindBan, "seen-by-first", 200)
	first.tick(ctx)
	if got := users(h.sink.evictions()); !equal(got, []string{"cuvara/seen-by-first/ban"}) {
		t.Fatalf("first poller evictions = %v", got)
	}

	// The gateway stops; events happen while it is down.
	h.src.add(ScopeGame, "cuvara", KindBan, "while-down-1", 300)
	h.src.add(ScopeGame, "cuvara", KindKick, "while-down-2", 400)

	// A new poller over the same store (same gateway id) resumes after the
	// last applied event: it replays exactly the events it missed, and asks
	// Nakama for no "newest" cursor.
	h.sink = &fakeSink{}
	callsBefore := len(h.src.callsFor(ScopeGame, "cuvara"))
	second := h.poller([]string{"cuvara"}, 10)
	second.tick(ctx)
	if got := users(h.sink.evictions()); !equal(got, []string{"cuvara/while-down-1/ban", "cuvara/while-down-2/kick"}) {
		t.Fatalf("second poller evictions = %v", got)
	}
	for _, c := range h.src.callsFor(ScopeGame, "cuvara")[callsBefore:] {
		if c.cursor == "" {
			t.Fatal("restarted poller asked for the newest cursor instead of resuming")
		}
	}

	// A different gateway id has no stored cursor and starts at newest.
	other := NewPoller(PollerConfig{Source: h.src, Games: []string{"cuvara"}, Cursors: NewSessionStoreCursors(h.store, "gw-2", 0),
		Sink: &fakeSink{}, Logger: quietLogger()})
	other.tick(ctx)
	if got := other.cfg.Sink.(*fakeSink).evictions(); len(got) != 0 {
		t.Fatalf("new gateway id replayed history: %v", users(got))
	}
}

func TestPollerResumesFromStoredCursor(t *testing.T) {
	h := newHarness()
	ctx := context.Background()
	e1 := h.src.add(ScopeGame, "g2", KindBan, "u1", 100)
	h.src.add(ScopeGame, "g2", KindBan, "u2", 200)
	h.src.add(ScopeGame, "g2", KindKick, "u3", 300)
	if err := h.cursors.Save(ctx, ScopeGame, "g2", e1.EventID); err != nil {
		t.Fatal(err)
	}
	h.poller([]string{"g2"}, 10).tick(ctx)
	if got := users(h.sink.evictions()); !equal(got, []string{"g2/u2/ban", "g2/u3/kick"}) {
		t.Fatalf("evictions = %v", got)
	}
}

func TestPollerAppliesBansAndKicksOnly(t *testing.T) {
	h := newHarness()
	ctx := context.Background()
	p := h.poller([]string{"cuvara"}, 10)
	p.tick(ctx)

	seqBan := time.Date(2026, 12, 22, 10, 0, 0, 123456789, time.UTC).UnixNano()
	h.src.add(ScopeGame, "cuvara", KindBan, "banned", seqBan)
	h.src.add(ScopeGame, "cuvara", KindMute, "muted", seqBan+1)
	h.src.add(ScopeGame, "cuvara", KindLift, "lifted", seqBan+2)
	h.src.add(ScopeGame, "cuvara", KindBan, "", seqBan+3)
	h.src.add(ScopeGame, "cuvara", "unknown", "weird", seqBan+4)
	h.src.add(ScopeGame, "cuvara", KindKick, "kicked", seqBan+5)
	p.tick(ctx)

	got := h.sink.evictions()
	want := []eviction{
		{"cuvara", "banned", KindBan, time.Unix(0, seqBan)},
		{"cuvara", "kicked", KindKick, time.Unix(0, seqBan+5)},
	}
	if len(got) != len(want) {
		t.Fatalf("evictions = %v", users(got))
	}
	for i := range want {
		if got[i].game != want[i].game || got[i].user != want[i].user || got[i].kind != want[i].kind || !got[i].at.Equal(want[i].at) {
			t.Fatalf("eviction %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	// Ignored events still move the cursor.
	if cursor, _ := h.stored(t, ScopeGame, "cuvara"); cursor != h.src.feeds[streamKey(ScopeGame, "cuvara")][5].EventID {
		t.Fatalf("cursor = %q, did not move past ignored events", cursor)
	}
}

func TestPollerAccountEventsFanOutPerGame(t *testing.T) {
	tests := []struct {
		name  string
		games []string
		want  []string
	}{
		{name: "two games", games: []string{"cuvara", "g2"}, want: []string{"cuvara/u1/ban", "g2/u1/ban", "cuvara/u2/kick", "g2/u2/kick"}},
		{name: "duplicates and empty id collapse", games: []string{"", "cuvara", "g3", "g3"}, want: []string{"cuvara/u1/ban", "g3/u1/ban", "cuvara/u2/kick", "g3/u2/kick"}},
		{name: "no games means the default game", games: nil, want: []string{"cuvara/u1/ban", "cuvara/u2/kick"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness()
			ctx := context.Background()
			p := h.poller(tt.games, 10)
			p.tick(ctx)
			h.src.add(ScopeAccount, "cuvara", KindBan, "u1", 100)
			h.src.add(ScopeAccount, "cuvara", KindKick, "u2", 200)
			p.tick(ctx)
			if got := users(h.sink.evictions()); !equal(got, tt.want) {
				t.Fatalf("evictions = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPollerGameEventsStayInTheirGame(t *testing.T) {
	h := newHarness()
	ctx := context.Background()
	p := h.poller([]string{"cuvara", "g2"}, 10)
	p.tick(ctx)
	h.src.add(ScopeGame, "g2", KindBan, "u1", 100)
	p.tick(ctx)
	if got := users(h.sink.evictions()); !equal(got, []string{"g2/u1/ban"}) {
		t.Fatalf("evictions = %v", got)
	}
}

func TestPollerPagesUntilShortPage(t *testing.T) {
	tests := []struct {
		name      string
		events    int
		limit     int
		wantFirst int // evictions after the first poll tick
		wantPages int // page calls of the first poll tick
	}{
		{name: "one short page", events: 3, limit: 10, wantFirst: 3, wantPages: 1},
		{name: "exact multiple reads an empty page", events: 4, limit: 2, wantFirst: 4, wantPages: 3},
		{name: "five over pages of two", events: 5, limit: 2, wantFirst: 5, wantPages: 3},
		{name: "backlog capped per tick", events: 25, limit: 2, wantFirst: 2 * MaxPagesPerTick, wantPages: MaxPagesPerTick},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness()
			ctx := context.Background()
			p := h.poller([]string{"cuvara"}, tt.limit)
			p.tick(ctx)
			var last Event
			for i := 0; i < tt.events; i++ {
				last = h.src.add(ScopeGame, "cuvara", KindKick, fmt.Sprintf("u%02d", i), int64(100+i))
			}
			before := len(h.src.callsFor(ScopeGame, "cuvara"))
			p.tick(ctx)
			if got := len(h.sink.evictions()); got != tt.wantFirst {
				t.Fatalf("evictions after one tick = %d, want %d", got, tt.wantFirst)
			}
			if pages := len(h.src.callsFor(ScopeGame, "cuvara")) - before; pages != tt.wantPages {
				t.Fatalf("pages = %d, want %d", pages, tt.wantPages)
			}
			for _, c := range h.src.callsFor(ScopeGame, "cuvara")[before:] {
				if c.limit != tt.limit {
					t.Fatalf("page limit = %d, want %d", c.limit, tt.limit)
				}
			}
			p.tick(ctx)
			if got := len(h.sink.evictions()); got != tt.events {
				t.Fatalf("evictions after two ticks = %d, want %d", got, tt.events)
			}
			if cursor, _ := h.stored(t, ScopeGame, "cuvara"); cursor != last.EventID {
				t.Fatalf("cursor = %q, want %q", cursor, last.EventID)
			}
		})
	}
}

func TestPollerPersistsCursorAfterApply(t *testing.T) {
	h := newHarness()
	ctx := context.Background()
	p := h.poller([]string{"cuvara"}, 10)
	p.tick(ctx)
	startCursor, _ := h.stored(t, ScopeGame, "cuvara")

	e := h.src.add(ScopeGame, "cuvara", KindBan, "u1", 100)
	var storedDuringApply string
	h.sink.onEvict = func(eviction) { storedDuringApply, _ = h.stored(t, ScopeGame, "cuvara") }
	p.tick(ctx)
	if storedDuringApply != startCursor {
		t.Fatalf("cursor was saved before the event was applied: %q", storedDuringApply)
	}
	if cursor, _ := h.stored(t, ScopeGame, "cuvara"); cursor != e.EventID {
		t.Fatalf("cursor after apply = %q, want %q", cursor, e.EventID)
	}
}

func TestPollerFailingStreamDoesNotStopOthers(t *testing.T) {
	h := newHarness()
	ctx := context.Background()
	p := h.poller([]string{"cuvara", "g2"}, 10)
	p.tick(ctx)
	h.metrics.got = nil

	h.src.setFail(ScopeGame, "cuvara", true)
	h.src.add(ScopeGame, "cuvara", KindBan, "lost-for-now", 100)
	h.src.add(ScopeGame, "g2", KindBan, "u2", 100)
	h.src.add(ScopeAccount, "cuvara", KindKick, "u3", 100)
	p.tick(ctx)
	if got := users(h.sink.evictions()); !equal(got, []string{"g2/u2/ban", "cuvara/u3/kick", "g2/u3/kick"}) {
		t.Fatalf("evictions = %v", got)
	}
	wantMetrics := []pollResult{{ScopeGame, false}, {ScopeGame, true}, {ScopeAccount, true}}
	if len(h.metrics.got) != len(wantMetrics) {
		t.Fatalf("metrics = %v", h.metrics.got)
	}
	for i := range wantMetrics {
		if h.metrics.got[i] != wantMetrics[i] {
			t.Fatalf("metrics = %v, want %v", h.metrics.got, wantMetrics)
		}
	}

	// The failed stream catches up once Nakama answers again.
	h.src.setFail(ScopeGame, "cuvara", false)
	h.sink = &fakeSink{}
	p.cfg.Sink = h.sink
	p.tick(ctx)
	if got := users(h.sink.evictions()); !equal(got, []string{"cuvara/lost-for-now/ban"}) {
		t.Fatalf("catch-up evictions = %v", got)
	}
}

func TestPollerNakamaDownAtStart(t *testing.T) {
	h := newHarness()
	ctx := context.Background()
	h.src.add(ScopeGame, "cuvara", KindBan, "history", 100)
	h.src.setFail(ScopeGame, "cuvara", true)
	p := h.poller([]string{"cuvara"}, 10)

	for range 3 {
		p.tick(ctx)
	}
	if _, found := h.stored(t, ScopeGame, "cuvara"); found {
		t.Fatal("a cursor was stored although Nakama never answered")
	}
	for _, c := range h.src.callsFor(ScopeGame, "cuvara") {
		if c.cursor != "" {
			t.Fatalf("unstarted stream polled with cursor %q (start from the beginning?)", c.cursor)
		}
	}
	if n := len(h.src.callsFor(ScopeGame, "cuvara")); n != 3 {
		t.Fatalf("start attempts = %d, want one per tick (3)", n)
	}

	// An event during the outage is older than the start point, so it is not
	// applied (the MsgAuth check covers those logins); later events are.
	h.src.add(ScopeGame, "cuvara", KindBan, "during-outage", 200)
	h.src.setFail(ScopeGame, "cuvara", false)
	p.tick(ctx)
	h.src.add(ScopeGame, "cuvara", KindKick, "after", 300)
	p.tick(ctx)
	if got := users(h.sink.evictions()); !equal(got, []string{"cuvara/after/kick"}) {
		t.Fatalf("evictions = %v", got)
	}
}

func TestPollerCursorStoreFailures(t *testing.T) {
	t.Run("load error retries and never asks for newest", func(t *testing.T) {
		h := newHarness()
		ctx := context.Background()
		e1 := h.src.add(ScopeGame, "cuvara", KindBan, "u1", 100)
		if err := h.cursors.Save(ctx, ScopeGame, "cuvara", e1.EventID); err != nil {
			t.Fatal(err)
		}
		h.src.add(ScopeGame, "cuvara", KindBan, "u2", 200)
		fc := &failingCursors{CursorStore: h.cursors, failLoad: true}
		h.cursors = fc
		p := h.poller([]string{"cuvara"}, 10)
		p.tick(ctx)
		if n := len(h.src.callsFor(ScopeGame, "cuvara")); n != 0 {
			t.Fatalf("calls with an unknown stored cursor = %d, want 0", n)
		}
		fc.failLoad = false
		p.tick(ctx)
		if got := users(h.sink.evictions()); !equal(got, []string{"cuvara/u2/ban"}) {
			t.Fatalf("evictions = %v", got)
		}
	})
	t.Run("save error keeps the in-memory cursor", func(t *testing.T) {
		h := newHarness()
		ctx := context.Background()
		fc := &failingCursors{CursorStore: h.cursors, failSave: true}
		h.cursors = fc
		p := h.poller([]string{"cuvara"}, 10)
		p.tick(ctx)
		h.src.add(ScopeGame, "cuvara", KindBan, "u1", 100)
		p.tick(ctx)
		p.tick(ctx)
		if got := users(h.sink.evictions()); !equal(got, []string{"cuvara/u1/ban"}) {
			t.Fatalf("evictions = %v (applied twice?)", got)
		}
	})
}

func TestPollerRefreshesQuietCursor(t *testing.T) {
	h := newHarness()
	ctx := context.Background()
	now := time.Unix(1_000_000, 0)
	var saves int
	counting := &countingCursors{CursorStore: h.cursors, saves: &saves}
	p := NewPoller(PollerConfig{Source: h.src, Games: []string{"cuvara"}, Cursors: counting, Sink: h.sink,
		Logger: quietLogger(), Now: func() time.Time { return now }})
	p.tick(ctx) // start: one save per stream
	afterStart := saves
	p.tick(ctx)
	if saves != afterStart {
		t.Fatalf("quiet feed saved %d times within the refresh window", saves-afterStart)
	}
	now = now.Add(cursorRefreshEvery)
	p.tick(ctx)
	if saves != afterStart+2 {
		t.Fatalf("saves = %d, want a refresh of both streams (%d)", saves, afterStart+2)
	}
}

type countingCursors struct {
	CursorStore
	saves *int
}

func (c *countingCursors) Save(ctx context.Context, scope, game, cursor string) error {
	*c.saves++
	return c.CursorStore.Save(ctx, scope, game, cursor)
}

func TestPollerRunReturnsOnCancel(t *testing.T) {
	h := newHarness()
	p := NewPoller(PollerConfig{Source: h.src, Games: []string{"cuvara"}, Interval: 10 * time.Millisecond,
		Cursors: h.cursors, Sink: h.sink, Metrics: h.metrics, Logger: quietLogger()})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	for {
		h.metrics.mu.Lock()
		n := len(h.metrics.got)
		h.metrics.mu.Unlock()
		if n >= 4 { // two ticks of two streams
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Run did not poll")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v, want nil on cancel", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestPollerRunRefusesIncompleteConfig(t *testing.T) {
	h := newHarness()
	tests := []struct {
		name string
		cfg  PollerConfig
	}{
		{name: "no source", cfg: PollerConfig{Sink: h.sink, Cursors: h.cursors}},
		{name: "no sink", cfg: PollerConfig{Source: h.src, Cursors: h.cursors}},
		{name: "no cursors", cfg: PollerConfig{Source: h.src, Sink: h.sink}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := NewPoller(tt.cfg).Run(context.Background()); err == nil {
				t.Fatal("Run accepted an incomplete config")
			}
		})
	}
}

func TestNewPollerDefaults(t *testing.T) {
	p := NewPoller(PollerConfig{Limit: MaxEventsLimit + 100})
	if p.cfg.Interval != DefaultPollInterval || p.cfg.Limit != MaxEventsLimit {
		t.Fatalf("interval %v limit %d", p.cfg.Interval, p.cfg.Limit)
	}
	if p = NewPoller(PollerConfig{}); p.cfg.Limit != DefaultEventsLimit {
		t.Fatalf("default limit = %d", p.cfg.Limit)
	}
	if len(p.streams) != 2 || p.streams[0].scope != ScopeGame || p.streams[1].scope != ScopeAccount ||
		p.streams[1].game != "cuvara" {
		t.Fatalf("streams = %+v", p.streams)
	}
}
