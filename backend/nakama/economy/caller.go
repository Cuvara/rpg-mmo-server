package economy

import (
	"context"

	"github.com/duycuong/rpg-mmo/nakama/econ"
)

// ErrServerOnly is returned by every economy mutation RPC when the caller is a
// client session rather than the game server. It is the same value as
// econ.ErrServerOnly (code 7, "server-only rpc"), so errors.Is matches either.
var ErrServerOnly = econ.ErrServerOnly

// requireServerCaller enforces the server-to-server boundary on economy
// mutation RPCs (reward_kill, reward_kills, submit_kill). It delegates to
// econ.RequireServerCaller, which every economy v1 server-only RPC shares;
// see there for why it must run before the payload is parsed.
func requireServerCaller(ctx context.Context) error {
	return econ.RequireServerCaller(ctx)
}
