package main

import (
	"fmt"

	"github.com/duycuong/rpg-mmo/gateway/registry"
	"github.com/duycuong/rpg-mmo/gateway/session"
)

// checkTenantScope validates allocation scope before any backend is constructed.
func checkTenantScope(raw string, games session.Games) (registry.Scope, error) {
	scope, err := registry.ParseScope(raw)
	if err != nil {
		return registry.Scope{}, fmt.Errorf("%s / --tenant-scope: %w", registry.EnvTenantScope, err)
	}
	for _, game := range games.IDs() {
		if !scope.Allows(game) {
			return registry.Scope{}, fmt.Errorf("%s entry %q is outside %s / --tenant-scope: %w", session.EnvGames, game, registry.EnvTenantScope, registry.ErrOutOfScope)
		}
	}
	return scope, nil
}
