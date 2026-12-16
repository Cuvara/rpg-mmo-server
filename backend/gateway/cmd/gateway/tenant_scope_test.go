package main

import (
	"errors"
	"flag"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/gateway/registry"
	"github.com/duycuong/rpg-mmo/gateway/session"
)

func TestCheckTenantScope(t *testing.T) {
	tests := []struct {
		name, raw, games string
		wantIDs          []string
		wantErr          error
		wantGame         string
	}{
		{name: "unset preserves default"},
		{name: "unscoped admits multiple games", games: "cuvara,ember"},
		{name: "whitespace is unscoped", raw: "  ", games: "ember"},
		{name: "default tenant", raw: "cuvara", wantIDs: []string{"cuvara"}},
		{name: "non-default tenant", raw: "ember", games: "ember", wantIDs: []string{"ember"}},
		{name: "scope may exceed games", raw: "cuvara,ember", wantIDs: []string{"cuvara", "ember"}},
		{name: "normalizes and deduplicates", raw: " ember,cuvara,ember ", games: "cuvara,ember", wantIDs: []string{"ember", "cuvara"}},
		{name: "invalid identifier", raw: "Ember", wantErr: registry.ErrInvalidScope},
		{name: "empty list entry", raw: "cuvara,", wantErr: registry.ErrInvalidScope},
		{name: "implicit default outside scope", raw: "ember", wantErr: registry.ErrOutOfScope, wantGame: "cuvara"},
		{name: "configured game outside scope", raw: "cuvara", games: "cuvara,ember", wantErr: registry.ErrOutOfScope, wantGame: "ember"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			games, err := session.ParseGames(tt.games)
			if err != nil {
				t.Fatal(err)
			}
			scope, err := checkTenantScope(tt.raw, games)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("checkTenantScope error = %v, want %v", err, tt.wantErr)
			}
			if err != nil {
				for _, setting := range []string{registry.EnvTenantScope, "--tenant-scope"} {
					if !strings.Contains(err.Error(), setting) {
						t.Errorf("error %q does not name %s", err, setting)
					}
				}
				if tt.wantGame != "" && (!strings.Contains(err.Error(), session.EnvGames) || !strings.Contains(err.Error(), tt.wantGame)) {
					t.Errorf("error %q must name GAMES and rejected game %q", err, tt.wantGame)
				}
				return
			}
			if !reflect.DeepEqual(scope.IDs(), tt.wantIDs) {
				t.Errorf("scope IDs = %v, want %v", scope.IDs(), tt.wantIDs)
			}
		})
	}
}

func TestTenantScopeFlagOverridesEnvironment(t *testing.T) {
	for _, raw := range []string{"cuvara", ""} {
		t.Run("override="+raw, func(t *testing.T) {
			t.Setenv(registry.EnvTenantScope, "ember")
			fs := flag.NewFlagSet("gateway", flag.ContinueOnError)
			// Match main's env-backed default, including an explicit empty flag.
			scopeFlag := fs.String("tenant-scope", os.Getenv(registry.EnvTenantScope), "")
			if err := fs.Parse([]string{"--tenant-scope=" + raw}); err != nil {
				t.Fatal(err)
			}
			if _, err := checkTenantScope(*scopeFlag, session.DefaultGames()); err != nil {
				t.Fatal(err)
			}
		})
	}
}
