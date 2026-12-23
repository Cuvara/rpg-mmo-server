package matchmaking

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/shared/gameid"
)

// Environment variables read by ConfigFromEnv.
const (
	// EnvContent configures the queueable content per game as a JSON object:
	//
	//	{"<game>":{"<content>":{"min_players":N,"max_players":M}}}
	//
	// Absent or empty means no content: every ticket is refused as unknown
	// content. No default content is invented; the player counts of a piece of
	// content are a gameplay value and belong to the game's configuration, not
	// to plumbing.
	EnvContent = "MATCHMAKING_CONTENT"
	// EnvTicketTTL is a Go duration (for example "5m") after which a ticket
	// record is expired and the processor skips it.
	EnvTicketTTL = "MATCHMAKING_TICKET_TTL"
)

const (
	// DefaultTicketTTL is the ticket lifetime when EnvTicketTTL is unset. It is
	// a plumbing default (how long an unmatched ticket stays alive), not a
	// gameplay value.
	DefaultTicketTTL = 5 * time.Minute

	// MatchWindow is how long a match record stays enterable: ADR-37 sets
	// expires_at 120 s after created_at.
	MatchWindow = 120 * time.Second

	// MaxContentPlayers bounds a content's max_players. It keeps the
	// processor's packing and the ticket max_count small.
	MaxContentPlayers = 64
)

// ErrConfig wraps every configuration error from ConfigFromEnv.
var ErrConfig = errors.New("matchmaking config")

// contentIDPattern is the allowed shape of a content id (a map or dungeon id).
var contentIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// Content holds the player bounds of one queueable piece of content.
type Content struct {
	MinPlayers int `json:"min_players"`
	MaxPlayers int `json:"max_players"`
}

// BanChecker answers whether a user is banned from a game. A nil BanChecker in
// Config means no ban check. The wiring task connects it to the moderation
// package.
type BanChecker interface {
	IsBanned(ctx context.Context, game, userID string) (bool, error)
}

// Config is the matchmaking configuration shared by every hook and the RPC.
type Config struct {
	// Contents maps game -> content id -> player bounds.
	Contents map[string]map[string]Content
	// TicketTTL is the lifetime of a ticket record.
	TicketTTL time.Duration
	// MatchWindow is the lifetime of a match record, from created_at.
	MatchWindow time.Duration
	// Now is the clock; nil means time.Now. Tests set it.
	Now func() time.Time
	// Bans is the ban check; nil means none.
	Bans BanChecker
}

// ConfigFromEnv builds a Config from the Nakama runtime environment map. Every
// validation error wraps ErrConfig.
func ConfigFromEnv(env map[string]string) (Config, error) {
	cfg := Config{
		Contents:    make(map[string]map[string]Content),
		TicketTTL:   DefaultTicketTTL,
		MatchWindow: MatchWindow,
	}

	if raw := strings.TrimSpace(env[EnvContent]); raw != "" {
		contents, err := parseContents(raw)
		if err != nil {
			return Config{}, err
		}
		cfg.Contents = contents
	}

	if raw := strings.TrimSpace(env[EnvTicketTTL]); raw != "" {
		ttl, err := time.ParseDuration(raw)
		if err != nil {
			return Config{}, fmt.Errorf("%w: %s %q: %w", ErrConfig, EnvTicketTTL, raw, err)
		}
		if ttl <= 0 {
			return Config{}, fmt.Errorf("%w: %s %q must be greater than 0", ErrConfig, EnvTicketTTL, raw)
		}
		cfg.TicketTTL = ttl
	}
	return cfg, nil
}

// parseContents decodes and validates the EnvContent JSON.
func parseContents(raw string) (map[string]map[string]Content, error) {
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	var parsed map[string]map[string]Content
	if err := dec.Decode(&parsed); err != nil {
		return nil, fmt.Errorf("%w: %s is not valid: %w", ErrConfig, EnvContent, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %s has data after the JSON object", ErrConfig, EnvContent)
	}

	contents := make(map[string]map[string]Content, len(parsed))
	// Sorted so the first reported error is deterministic.
	games := make([]string, 0, len(parsed))
	for game := range parsed {
		games = append(games, game)
	}
	sort.Strings(games)
	for _, game := range games {
		if !gameid.ValidGameID(game) {
			return nil, fmt.Errorf("%w: %s has invalid game id %q", ErrConfig, EnvContent, game)
		}
		byContent := parsed[game]
		ids := make([]string, 0, len(byContent))
		for id := range byContent {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		out := make(map[string]Content, len(byContent))
		for _, id := range ids {
			if !contentIDPattern.MatchString(id) {
				return nil, fmt.Errorf("%w: %s game %q has invalid content id %q", ErrConfig, EnvContent, game, id)
			}
			c := byContent[id]
			switch {
			case c.MinPlayers < 2:
				return nil, fmt.Errorf("%w: %s %s/%s min_players %d is below 2", ErrConfig, EnvContent, game, id, c.MinPlayers)
			case c.MaxPlayers < c.MinPlayers:
				return nil, fmt.Errorf("%w: %s %s/%s max_players %d is below min_players %d",
					ErrConfig, EnvContent, game, id, c.MaxPlayers, c.MinPlayers)
			case c.MaxPlayers > MaxContentPlayers:
				return nil, fmt.Errorf("%w: %s %s/%s max_players %d is above %d",
					ErrConfig, EnvContent, game, id, c.MaxPlayers, MaxContentPlayers)
			}
			out[id] = c
		}
		contents[game] = out
	}
	return contents, nil
}

// Lookup returns the player bounds of a content in a game. The second result
// is false when the game or the content is not configured. A content never
// resolves across games.
func (c Config) Lookup(game, content string) (Content, bool) {
	ct, ok := c.Contents[game][content]
	return ct, ok
}

// now returns the configured clock reading, or time.Now when Now is nil.
func (c Config) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Hooks holds the configuration for every matchmaker hook and the match_get
// RPC. The hooks and the RPC are methods on *Hooks.
type Hooks struct {
	cfg Config
}

// NewHooks returns the hook set for cfg. A zero TicketTTL or MatchWindow takes
// its plumbing default.
func NewHooks(cfg Config) *Hooks {
	if cfg.TicketTTL <= 0 {
		cfg.TicketTTL = DefaultTicketTTL
	}
	if cfg.MatchWindow <= 0 {
		cfg.MatchWindow = MatchWindow
	}
	return &Hooks{cfg: cfg}
}
