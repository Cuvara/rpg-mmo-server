package matchmaking

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestConfigFromEnv(t *testing.T) {
	tests := []struct {
		name         string
		env          map[string]string
		wantContents map[string]map[string]Content
		wantTTL      time.Duration
		wantErr      string // substring; empty means success
	}{
		{
			name:         "nil env",
			env:          nil,
			wantContents: map[string]map[string]Content{},
			wantTTL:      DefaultTicketTTL,
		},
		{
			name:         "empty content",
			env:          map[string]string{EnvContent: ""},
			wantContents: map[string]map[string]Content{},
			wantTTL:      DefaultTicketTTL,
		},
		{
			name:         "blank content",
			env:          map[string]string{EnvContent: "  \n\t"},
			wantContents: map[string]map[string]Content{},
			wantTTL:      DefaultTicketTTL,
		},
		{
			name:         "json null",
			env:          map[string]string{EnvContent: "null"},
			wantContents: map[string]map[string]Content{},
			wantTTL:      DefaultTicketTTL,
		},
		{
			name: "valid one game",
			env: map[string]string{
				EnvContent: `{"cuvara":{"dungeon_01":{"min_players":2,"max_players":4}}}`,
			},
			wantContents: map[string]map[string]Content{
				"cuvara": {"dungeon_01": {MinPlayers: 2, MaxPlayers: 4}},
			},
			wantTTL: DefaultTicketTTL,
		},
		{
			name: "valid two games and ttl",
			env: map[string]string{
				EnvContent: `{"cuvara":{"d.1":{"min_players":2,"max_players":2},"d-2":{"min_players":3,"max_players":64}},` +
					`"zeta":{"raid_A":{"min_players":2,"max_players":8}}}`,
				EnvTicketTTL: "90s",
			},
			wantContents: map[string]map[string]Content{
				"cuvara": {"d.1": {MinPlayers: 2, MaxPlayers: 2}, "d-2": {MinPlayers: 3, MaxPlayers: 64}},
				"zeta":   {"raid_A": {MinPlayers: 2, MaxPlayers: 8}},
			},
			wantTTL: 90 * time.Second,
		},
		{
			name:    "bad json",
			env:     map[string]string{EnvContent: `{"cuvara":`},
			wantErr: EnvContent,
		},
		{
			name:    "not an object",
			env:     map[string]string{EnvContent: `[1,2]`},
			wantErr: EnvContent,
		},
		{
			name:    "trailing data",
			env:     map[string]string{EnvContent: `{} {}`},
			wantErr: "after the JSON object",
		},
		{
			name:    "unknown field",
			env:     map[string]string{EnvContent: `{"cuvara":{"d":{"min_players":2,"max_players":4,"extra":1}}}`},
			wantErr: EnvContent,
		},
		{
			name:    "bad game uppercase",
			env:     map[string]string{EnvContent: `{"Bad":{"d":{"min_players":2,"max_players":4}}}`},
			wantErr: `invalid game id "Bad"`,
		},
		{
			name:    "reserved game id",
			env:     map[string]string{EnvContent: `{"other":{"d":{"min_players":2,"max_players":4}}}`},
			wantErr: `invalid game id "other"`,
		},
		{
			name:    "bad game empty",
			env:     map[string]string{EnvContent: `{"":{"d":{"min_players":2,"max_players":4}}}`},
			wantErr: "invalid game id",
		},
		{
			name:    "bad content id characters",
			env:     map[string]string{EnvContent: `{"cuvara":{"has space":{"min_players":2,"max_players":4}}}`},
			wantErr: `invalid content id "has space"`,
		},
		{
			name:    "bad content id empty",
			env:     map[string]string{EnvContent: `{"cuvara":{"":{"min_players":2,"max_players":4}}}`},
			wantErr: "invalid content id",
		},
		{
			name:    "bad content id too long",
			env:     map[string]string{EnvContent: `{"cuvara":{"` + strings.Repeat("a", 65) + `":{"min_players":2,"max_players":4}}}`},
			wantErr: "invalid content id",
		},
		{
			name:    "min greater than max",
			env:     map[string]string{EnvContent: `{"cuvara":{"d":{"min_players":5,"max_players":3}}}`},
			wantErr: "below min_players",
		},
		{
			name:    "min below 2",
			env:     map[string]string{EnvContent: `{"cuvara":{"d":{"min_players":1,"max_players":4}}}`},
			wantErr: "below 2",
		},
		{
			name:    "min missing",
			env:     map[string]string{EnvContent: `{"cuvara":{"d":{"max_players":4}}}`},
			wantErr: "below 2",
		},
		{
			name:    "max above 64",
			env:     map[string]string{EnvContent: `{"cuvara":{"d":{"min_players":2,"max_players":65}}}`},
			wantErr: "above 64",
		},
		{
			name:    "ttl not a duration",
			env:     map[string]string{EnvTicketTTL: "soon"},
			wantErr: EnvTicketTTL,
		},
		{
			name:    "ttl zero",
			env:     map[string]string{EnvTicketTTL: "0s"},
			wantErr: "greater than 0",
		},
		{
			name:    "ttl negative",
			env:     map[string]string{EnvTicketTTL: "-5m"},
			wantErr: "greater than 0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := ConfigFromEnv(tt.env)
			if tt.wantErr != "" {
				if !errors.Is(err, ErrConfig) {
					t.Fatalf("ConfigFromEnv error = %v, want it to wrap ErrConfig", err)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error %q does not contain %q", err, tt.wantErr)
				}
				if cfg.Contents != nil || cfg.TicketTTL != 0 {
					t.Errorf("failed ConfigFromEnv returned a partial config %+v", cfg)
				}
				return
			}
			if err != nil {
				t.Fatalf("ConfigFromEnv error = %v", err)
			}
			if cfg.Contents == nil {
				t.Fatal("Contents is nil, want a non-nil map")
			}
			if !reflect.DeepEqual(cfg.Contents, tt.wantContents) {
				t.Errorf("Contents = %v, want %v", cfg.Contents, tt.wantContents)
			}
			if cfg.TicketTTL != tt.wantTTL {
				t.Errorf("TicketTTL = %v, want %v", cfg.TicketTTL, tt.wantTTL)
			}
			if cfg.MatchWindow != MatchWindow {
				t.Errorf("MatchWindow = %v, want %v", cfg.MatchWindow, MatchWindow)
			}
			if cfg.Now != nil || cfg.Bans != nil {
				t.Errorf("Now and Bans must stay nil, got Now=%v Bans=%v", cfg.Now != nil, cfg.Bans)
			}
		})
	}
}

func TestEmptyConfigRefusesEveryContent(t *testing.T) {
	cfg, err := ConfigFromEnv(map[string]string{})
	if err != nil {
		t.Fatalf("ConfigFromEnv error = %v", err)
	}
	for _, game := range []string{"cuvara", "zeta", ""} {
		for _, content := range []string{"dungeon_01", "map_01", ""} {
			if c, ok := cfg.Lookup(game, content); ok {
				t.Errorf("Lookup(%q, %q) = %+v, true on an empty config", game, content, c)
			}
		}
	}
}

func TestConfigLookup(t *testing.T) {
	cfg := Config{Contents: map[string]map[string]Content{
		"cuvara": {"d1": {MinPlayers: 2, MaxPlayers: 4}},
		"zeta":   {"d2": {MinPlayers: 3, MaxPlayers: 6}},
	}}
	tests := []struct {
		name          string
		game, content string
		want          Content
		wantOK        bool
	}{
		{name: "found default game", game: "cuvara", content: "d1", want: Content{2, 4}, wantOK: true},
		{name: "found other game", game: "zeta", content: "d2", want: Content{3, 6}, wantOK: true},
		{name: "content of another game", game: "cuvara", content: "d2"},
		{name: "other game does not see default content", game: "zeta", content: "d1"},
		{name: "unknown game", game: "third", content: "d1"},
		{name: "unknown content", game: "cuvara", content: "nope"},
		{name: "empty content", game: "cuvara", content: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := cfg.Lookup(tt.game, tt.content)
			if ok != tt.wantOK || got != tt.want {
				t.Errorf("Lookup(%q, %q) = %+v, %v; want %+v, %v", tt.game, tt.content, got, ok, tt.want, tt.wantOK)
			}
		})
	}

	var zero Config
	if _, ok := zero.Lookup("cuvara", "d1"); ok {
		t.Error("Lookup on the zero Config found content")
	}
}

func TestConfigNow(t *testing.T) {
	before := time.Now()
	got := Config{}.now()
	if got.Before(before) || got.After(time.Now()) {
		t.Errorf("now() with a nil clock = %v, want the current time", got)
	}

	cfg := Config{Now: fixedNow}
	if !cfg.now().Equal(fixedNow()) {
		t.Errorf("now() with a clock = %v, want %v", cfg.now(), fixedNow())
	}
}

func TestNewHooksDefaults(t *testing.T) {
	h := NewHooks(Config{})
	if h.cfg.TicketTTL != DefaultTicketTTL || h.cfg.MatchWindow != MatchWindow {
		t.Errorf("NewHooks(Config{}) ttl=%v window=%v, want %v and %v",
			h.cfg.TicketTTL, h.cfg.MatchWindow, DefaultTicketTTL, MatchWindow)
	}

	h = NewHooks(Config{TicketTTL: time.Minute, MatchWindow: 10 * time.Second})
	if h.cfg.TicketTTL != time.Minute || h.cfg.MatchWindow != 10*time.Second {
		t.Errorf("NewHooks kept ttl=%v window=%v, want 1m and 10s", h.cfg.TicketTTL, h.cfg.MatchWindow)
	}
}

func TestPlumbingConstants(t *testing.T) {
	if MatchWindow != 120*time.Second {
		t.Errorf("MatchWindow = %v, ADR-37 sets 120s", MatchWindow)
	}
	if MaxContentPlayers != 64 {
		t.Errorf("MaxContentPlayers = %d, want 64", MaxContentPlayers)
	}
}
