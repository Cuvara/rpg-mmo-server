package moderation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/runtime"
)

// RPC ids. The server-only ids are called by the hub or the gateway with
// runtime.http_key; RPCReportPlayer is the only client-callable one.
const (
	RPCBan           = "moderation_ban"
	RPCMute          = "moderation_mute"
	RPCLift          = "moderation_lift"
	RPCKick          = "moderation_kick"
	RPCGet           = "moderation_get"
	RPCCheck         = "moderation_check"
	RPCEvents        = "moderation_events"
	RPCAuditList     = "moderation_audit_list"
	RPCReportsList   = "moderation_reports_list"
	RPCReportResolve = "moderation_report_resolve"
	RPCLiftExpired   = "moderation_lift_expired"

	RPCReportPlayer = "report_player"
)

// ServerRPCs lists every server-only RPC id. Register registers these plus
// RPCReportPlayer; a test asserts that every id here refuses a client session.
var ServerRPCs = []string{
	RPCBan, RPCMute, RPCLift, RPCKick, RPCGet, RPCCheck, RPCEvents,
	RPCAuditList, RPCReportsList, RPCReportResolve, RPCLiftExpired,
}

// Page sizes shared by the list RPCs and the event feed.
const (
	defaultListLimit = 100
	maxListLimit     = 500
)

// handler is an RPC body that works on the narrow Store, so tests drive it with
// the fake. wrapRPC adapts it to Nakama's signature.
type handler func(ctx context.Context, logger runtime.Logger, store Store, payload string) (string, error)

func wrapRPC(h handler) func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, string) (string, error) {
	return func(ctx context.Context, logger runtime.Logger, _ *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
		return h(ctx, logger, nk, payload)
	}
}

// serverOnly runs h only for a server caller. The caller check is the FIRST
// thing the RPC does, before the payload is looked at, and the logger travels
// to the actions through the context for compensation logging.
func serverOnly(h handler) handler {
	return func(ctx context.Context, logger runtime.Logger, store Store, payload string) (string, error) {
		if err := econ.RequireServerCaller(ctx); err != nil {
			return "", err
		}
		return publicErrors(h)(WithLogger(ctx, logger), logger, store, payload)
	}
}

// publicErrors converts the wrapped package errors into plain *runtime.Error
// values. Nakama reads the status code of a *runtime.Error returned directly and
// treats any other error (including a wrapped one) as an internal error, so a
// wrapped InvalidArgument would reach the caller as code 13. Internal errors
// keep their detail in the server log only.
func publicErrors(h handler) handler {
	return func(ctx context.Context, logger runtime.Logger, store Store, payload string) (string, error) {
		out, err := h(ctx, logger, store, payload)
		if err == nil {
			return out, nil
		}
		var coded *runtime.Error
		if !errors.As(err, &coded) {
			logger.Error("moderation: rpc failed: %v", err)
			return "", ErrInternal
		}
		if coded.Code == internalCode {
			logger.Error("moderation: rpc failed: %v", err)
			return "", ErrInternal
		}
		if err == error(coded) {
			return "", err
		}
		return "", runtime.NewError(err.Error(), coded.Code)
	}
}

const internalCode = 13

// serverHandlers maps every server-only RPC id to its guarded handler. Register
// and the tests both use it, so no server-only RPC can skip the caller check.
func serverHandlers() map[string]handler {
	return map[string]handler{
		RPCBan:           serverOnly(banRPC),
		RPCMute:          serverOnly(muteRPC),
		RPCLift:          serverOnly(liftRPC),
		RPCKick:          serverOnly(kickRPC),
		RPCGet:           serverOnly(getRPC),
		RPCCheck:         serverOnly(checkRPC),
		RPCEvents:        serverOnly(eventsRPC),
		RPCAuditList:     serverOnly(auditListRPC),
		RPCReportsList:   serverOnly(reportsListRPC),
		RPCReportResolve: serverOnly(reportResolveRPC),
		RPCLiftExpired:   serverOnly(liftExpiredRPC),
	}
}

func decode(payload string, request any) error {
	if !strings.HasPrefix(strings.TrimSpace(payload), "{") || json.Unmarshal([]byte(payload), request) != nil {
		return ErrInvalidPayload
	}
	return nil
}

func encode(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("%w: encode response: %w", ErrInternal, err)
	}
	return string(data), nil
}

// resolveGame validates the payload game id against the GAMES allow-list. A
// server caller has no session, so the payload selects the game (empty = default).
func resolveGame(ctx context.Context, gameID string) (string, error) {
	return gamectx.GameFromContext(ctx, gameID)
}

// durationUntil turns the ban/mute duration fields into an absolute expiry:
// exactly one of duration_seconds > 0 and permanent.
func durationUntil(durationSeconds int64, permanent bool) (int64, error) {
	switch {
	case permanent && durationSeconds != 0:
		return 0, invalidArgument("duration_seconds")
	case permanent:
		return PermanentUntil, nil
	case durationSeconds <= 0 || durationSeconds > MaxDurationSeconds:
		return 0, invalidArgument("duration_seconds")
	}
	return now().Unix() + durationSeconds, nil
}

// pageLimit applies the default and the maximum of the list RPCs.
func pageLimit(limit int) (int, error) {
	switch {
	case limit < 0 || limit > maxListLimit:
		return 0, invalidArgument("limit")
	case limit == 0:
		return defaultListLimit, nil
	}
	return limit, nil
}

// scopeOrDefault validates a scope string; empty means game.
func scopeOrDefault(scope string) (string, error) {
	switch scope {
	case "", ScopeGame:
		return ScopeGame, nil
	case ScopeAccount:
		return ScopeAccount, nil
	}
	return "", invalidArgument("scope")
}
