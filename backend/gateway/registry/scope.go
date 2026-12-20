package registry

import (
	"errors"
	"fmt"
	"strings"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/gameid"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

const EnvTenantScope = "GATEWAY_TENANT_SCOPE"

var (
	ErrInvalidScope = errors.New("invalid tenant scope")
	ErrOutOfScope   = errors.New("game is outside this gateway's tenant scope")
)

// Scope is the set of games a gateway may allocate. Its zero value is unscoped.
type Scope struct {
	ids []string
	set map[string]bool
}

// ParseScope parses a comma-separated list of game ids; empty is unscoped.
func ParseScope(raw string) (Scope, error) {
	if strings.TrimSpace(raw) == "" {
		return Scope{}, nil
	}
	return NewScope(strings.Split(raw, ",")...)
}

// NewScope validates and deduplicates ids, retaining their first-seen order.
func NewScope(ids ...string) (Scope, error) {
	if len(ids) == 0 {
		return Scope{}, nil
	}
	out := Scope{ids: make([]string, 0, len(ids)), set: make(map[string]bool)}
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if !gameid.ValidGameID(id) {
			return Scope{}, fmt.Errorf("%w: %q", ErrInvalidScope, raw)
		}
		if !out.set[id] {
			out.set[id] = true
			out.ids = append(out.ids, id)
		}
	}
	return out, nil
}

// Configured reports whether the scope restricts games.
func (s Scope) Configured() bool { return len(s.ids) > 0 }

// IDs returns a copy of the allowed ids, or nil for an unscoped gateway.
func (s Scope) IDs() []string {
	if !s.Configured() {
		return nil
	}
	return append([]string(nil), s.ids...)
}

// Allows reports whether the requested game belongs to the scope.
func (s Scope) Allows(game string) bool {
	if !s.Configured() {
		return true
	}
	return s.set[constants.GameOrDefault(game)]
}

// Admits checks both ownership and scope. An absent game_id belongs only to
// the default game, preserving the existing ADR-33 registry contract.
func (s Scope) Admits(info storage.ServerInfo, requestedGame string) bool {
	requestedGame = constants.GameOrDefault(requestedGame)
	return constants.GameOrDefault(info.GameID) == requestedGame && s.Allows(requestedGame)
}
