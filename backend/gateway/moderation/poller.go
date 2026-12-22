package moderation

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
)

// EventSource reads the moderation feed. *Client implements it.
type EventSource interface {
	Events(ctx context.Context, scope, game, cursor string, limit int) (EventsPage, error)
}

// Sink applies one moderation action to the gateway's sessions of (game,
// userID). kind is KindBan or KindKick; at is when the action happened (the
// event seq). *server.Gateway satisfies it.
type Sink interface {
	EvictModerated(ctx context.Context, game, userID, kind string, at time.Time)
}

// PollMetrics counts polls per stream scope. *metrics.Metrics satisfies it
// and is nil safe.
type PollMetrics interface {
	ModerationPollResult(scope string, ok bool)
}

// DefaultPollInterval is the poll period when PollerConfig.Interval is unset
// (GATEWAY_MODERATION_POLL, ADR-37 decision 3).
const DefaultPollInterval = 5 * time.Second

// MaxPagesPerTick bounds how many pages one stream reads per tick, so a large
// backlog cannot hold a tick for long; the rest is read on the next tick.
const MaxPagesPerTick = 10

// cursorRefreshEvery re-saves an unchanged cursor so its key outlives a quiet
// feed (DefaultCursorTTL is far longer).
const cursorRefreshEvery = time.Hour

// zeroCursor is the cursor of a feed that was empty when the stream started.
// It sorts before every event id and matches Nakama's cursor format, so the
// first event ever written is read. It is used only when Nakama answered that
// the feed is empty; that is "start at newest" for an empty feed.
const zeroCursor = "00000000000000000000-00000000"

// PollerConfig configures a Poller.
type PollerConfig struct {
	// Source is the feed, normally *Client. Required.
	Source EventSource
	// Games are the game ids in the gateway's scope (games.IDs()). Each gets a
	// game stream, and each receives every account event. Empty ids mean the
	// default game; an empty list means the default game only.
	Games []string
	// Interval between polls; <= 0 means DefaultPollInterval.
	Interval time.Duration
	// Limit is the page size; <= 0 means DefaultEventsLimit, and it is capped
	// at MaxEventsLimit.
	Limit int
	// Cursors persists the stream cursors. Required.
	Cursors CursorStore
	// Sink receives every ban and kick. Required.
	Sink Sink
	// Metrics counts polls; nil counts nothing.
	Metrics PollMetrics
	// Logger; nil means slog.Default().
	Logger *slog.Logger
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

type stream struct {
	scope   string
	game    string // game id of the call and of the cursor key
	cursor  string
	started bool
	savedAt time.Time
}

// Poller follows the moderation feed and hands bans and kicks to a Sink. One
// Poller runs one Run loop; it is not meant to be shared.
type Poller struct {
	cfg     PollerConfig
	games   []string
	streams []*stream
	log     *slog.Logger
	now     func() time.Time
}

// NewPoller builds a poller. A missing Source, Sink or Cursors is reported by
// Run, not here.
func NewPoller(cfg PollerConfig) *Poller {
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultPollInterval
	}
	if cfg.Limit <= 0 {
		cfg.Limit = DefaultEventsLimit
	}
	if cfg.Limit > MaxEventsLimit {
		cfg.Limit = MaxEventsLimit
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}

	seen := make(map[string]bool)
	var games []string
	for _, game := range cfg.Games {
		game = constants.GameOrDefault(game)
		if !seen[game] {
			seen[game] = true
			games = append(games, game)
		}
	}
	if len(games) == 0 {
		games = []string{constants.DefaultGameID}
	}

	streams := make([]*stream, 0, len(games)+1)
	for _, game := range games {
		streams = append(streams, &stream{scope: ScopeGame, game: game})
	}
	streams = append(streams, &stream{scope: ScopeAccount, game: constants.DefaultGameID})

	return &Poller{cfg: cfg, games: games, streams: streams, log: log.With("component", "moderation_poller"), now: now}
}

// Run polls every Interval until ctx is done, starting with one poll right
// away. It returns nil when ctx is cancelled and an error only for an invalid
// configuration.
func (p *Poller) Run(ctx context.Context) error {
	switch {
	case p.cfg.Source == nil:
		return errors.New("moderation poller: no event source")
	case p.cfg.Sink == nil:
		return errors.New("moderation poller: no sink")
	case p.cfg.Cursors == nil:
		return errors.New("moderation poller: no cursor store")
	}
	ticker := time.NewTicker(p.cfg.Interval)
	defer ticker.Stop()
	for {
		p.tick(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// tick polls every stream once. A failing stream is logged and counted and
// does not stop the others.
func (p *Poller) tick(ctx context.Context) {
	for _, s := range p.streams {
		if ctx.Err() != nil {
			return
		}
		ok := p.pollStream(ctx, s)
		if p.cfg.Metrics != nil {
			p.cfg.Metrics.ModerationPollResult(s.scope, ok)
		}
	}
}

func (p *Poller) pollStream(ctx context.Context, s *stream) bool {
	if !s.started && !p.start(ctx, s) {
		return false
	}
	for range MaxPagesPerTick {
		res, err := p.cfg.Source.Events(ctx, s.scope, s.game, s.cursor, p.cfg.Limit)
		if err != nil {
			if ctx.Err() == nil {
				p.log.Warn("moderation events poll failed", "scope", s.scope, "game", s.game, "error", err)
			}
			return false
		}
		for _, event := range res.Events {
			p.apply(ctx, s, event)
		}
		next := res.Cursor
		if next == "" && len(res.Events) > 0 {
			next = res.Events[len(res.Events)-1].EventID
		}
		advanced := next > s.cursor
		if advanced {
			s.cursor = next
		}
		// Saved after the page is applied: a crash in between replays the
		// page, which the Sink makes harmless (grace rule for kicks, status
		// re-check for bans).
		if advanced || p.now().Sub(s.savedAt) >= cursorRefreshEvery {
			p.save(ctx, s)
		}
		if len(res.Events) < p.cfg.Limit || !advanced {
			break
		}
	}
	return true
}

// start loads the stream's stored cursor, or asks Nakama for the newest event
// when none is stored. It never starts from the beginning of a non-empty feed:
// when the store or Nakama cannot answer, the stream stays unstarted and the
// next tick retries.
func (p *Poller) start(ctx context.Context, s *stream) bool {
	cursor, found, err := p.cfg.Cursors.Load(ctx, s.scope, s.game)
	if err != nil {
		if ctx.Err() == nil {
			p.log.Warn("moderation cursor load failed", "scope", s.scope, "game", s.game, "error", err)
		}
		return false
	}
	if found && cursor != "" {
		s.cursor, s.started, s.savedAt = cursor, true, time.Time{}
		p.log.Info("moderation stream resumed", "scope", s.scope, "game", s.game, "cursor", cursor)
		return true
	}

	res, err := p.cfg.Source.Events(ctx, s.scope, s.game, "", p.cfg.Limit)
	if err != nil {
		if ctx.Err() == nil {
			p.log.Warn("moderation stream start failed, retrying next poll", "scope", s.scope, "game", s.game, "error", err)
		}
		return false
	}
	s.cursor = res.Cursor
	if s.cursor == "" {
		s.cursor = zeroCursor
	}
	s.started = true
	p.save(ctx, s)
	p.log.Info("moderation stream started at newest", "scope", s.scope, "game", s.game, "cursor", s.cursor)
	return true
}

func (p *Poller) save(ctx context.Context, s *stream) {
	if err := p.cfg.Cursors.Save(ctx, s.scope, s.game, s.cursor); err != nil {
		// The in-memory cursor still advances; only a restart before the next
		// successful save replays (or, for a fresh start, re-reads the newest).
		if ctx.Err() == nil {
			p.log.Warn("moderation cursor save failed", "scope", s.scope, "game", s.game, "error", err)
		}
		return
	}
	s.savedAt = p.now()
}

// apply hands one event to the Sink: a game event to its own game, an account
// event to every game of the gateway. Only bans and kicks with a user id act.
func (p *Poller) apply(ctx context.Context, s *stream, event Event) {
	if event.UserID == "" || (event.Kind != KindBan && event.Kind != KindKick) {
		return
	}
	at := time.Unix(0, event.Seq)
	if event.Seq <= 0 && event.CreatedAt > 0 {
		at = time.Unix(event.CreatedAt, 0)
	}
	targets := []string{s.game}
	if s.scope == ScopeAccount {
		targets = p.games
	}
	for _, game := range targets {
		p.cfg.Sink.EvictModerated(ctx, game, event.UserID, event.Kind, at)
	}
	p.log.Info("moderation event applied", "scope", s.scope, "kind", event.Kind, "user_id", event.UserID,
		"event_id", event.EventID, "games", len(targets), "lag", p.now().Sub(at))
}
