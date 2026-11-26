package econ

import (
	"context"

	"github.com/heroiclabs/nakama-common/runtime"
)

// RequireServerCaller enforces the server-to-server boundary on economy RPCs.
// Every server-only RPC calls it FIRST, before parsing the payload.
//
// Nakama exposes every registered RPC to authenticated clients as well as to
// callers presenting runtime.http_key. The two are distinguishable only by the
// request context: a client-session call carries the caller's user id (and
// session id / expiry), a runtime.http_key call carries none of them
// (https://heroiclabs.com/docs/nakama/server-framework/introduction/). The
// server-only RPCs take the beneficiary user id from the payload, so a client
// reaching them could mint currency for anyone; this check must run BEFORE the
// payload is parsed or anything is granted.
//
// It rejects on any of the three session markers, not just the user id, so a
// future Nakama version populating them differently still fails closed.
func RequireServerCaller(ctx context.Context) error {
	if v, ok := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string); ok && v != "" {
		return ErrServerOnly
	}
	if v, ok := ctx.Value(runtime.RUNTIME_CTX_SESSION_ID).(string); ok && v != "" {
		return ErrServerOnly
	}
	if v, ok := ctx.Value(runtime.RUNTIME_CTX_USER_SESSION_EXP).(int64); ok && v != 0 {
		return ErrServerOnly
	}
	return nil
}

// SessionUserID returns the calling client's user id, or "" for a server
// (runtime.http_key) caller. Client-callable RPCs use it as the rate-limit
// key and, in purchase_validate, as the beneficiary.
func SessionUserID(ctx context.Context) string {
	v, _ := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	return v
}
