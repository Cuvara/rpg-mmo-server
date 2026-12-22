package server

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/metrics"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

// Moderation enforcement on the gateway (ADR-37 decision 3): a check at MsgAuth
// and the eviction of live sessions on a ban or kick event. This package does
// not talk to Nakama itself; cmd/gateway wires a moderation.Client in as the
// ModerationChecker and starts the event poller with the Gateway as its sink.

// MsgAuth refusal strings (AuthResponse.Error). New values of the existing
// string field: no proto change. ADR-37 wants them in backend/shared later.
const (
	// AuthErrorBanned refuses a user banned in the game or on the account.
	AuthErrorBanned = "banned"
	// AuthErrorModerationUnavailable refuses a login when the moderation check
	// could not answer and the fail policy is closed.
	AuthErrorModerationUnavailable = "moderation_unavailable"
)

// Moderation event kinds the gateway acts on. Every other kind (mute, lift) is
// ignored by EvictModerated.
const (
	ModerationKindBan  = "ban"
	ModerationKindKick = "kick"
)

// DefaultModerationTimeout is the per-check deadline when
// ModerationPolicy.Timeout is not positive.
const DefaultModerationTimeout = time.Second

// ModerationKickGrace is how long after a moderation action a login still
// counts as "before" it. It covers clock skew between Nakama and the gateway
// and Nakama's event settle window. A connection or session that started later
// than action+grace is not evicted, so a replayed or late event never evicts a
// login made after the action (a login after a ban is refused at MsgAuth; a
// login after a kick is legitimate).
const ModerationKickGrace = 5 * time.Second

// ModerationChecker answers the MsgAuth moderation check.
type ModerationChecker interface {
	// Banned reports whether userID is banned in game (game record or account
	// record). A non-nil error means Nakama could not answer; the fail policy
	// decides.
	Banned(ctx context.Context, game, userID string) (bool, error)
}

// ModerationPolicy decides how the MsgAuth check treats Nakama failures.
type ModerationPolicy struct {
	// FailClosed refuses a login whose check failed
	// (GATEWAY_MODERATION_FAIL=closed). The default admits it and counts it,
	// because a Nakama outage must not lock every player out.
	FailClosed bool
	// Timeout is the per-check deadline; <= 0 means DefaultModerationTimeout.
	Timeout time.Duration
}

func (p ModerationPolicy) timeout() time.Duration {
	if p.Timeout <= 0 {
		return DefaultModerationTimeout
	}
	return p.Timeout
}

// WithModeration enables the MsgAuth moderation check. A nil checker skips the
// check entirely: no call and no metric per login.
func WithModeration(checker ModerationChecker, policy ModerationPolicy) Option {
	return func(g *Gateway) {
		g.moderation = checker
		g.moderationPolicy = policy
	}
}

// ModerationConfigured reports whether a moderation checker was wired in.
func (g *Gateway) ModerationConfigured() bool { return g.moderation != nil }

// checkModeration runs the MsgAuth moderation check for a verified (game, user).
// It returns the refusal string and latency label when the login must be
// refused, or "" to admit it. It logs and counts every outcome; the caller
// sends the refusal.
func (g *Gateway) checkModeration(cc *ClientConn, game, userID string) (refusal, latency string) {
	if g.moderation == nil {
		return "", ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), g.moderationPolicy.timeout())
	defer cancel()
	start := time.Now()
	banned, err := g.moderation.Banned(ctx, game, userID)
	g.metrics.ObserveModerationCheck(time.Since(start))
	switch {
	case err != nil && g.moderationPolicy.FailClosed:
		g.metrics.ModerationCheck(metrics.ModerationCheckErrorClosed)
		g.logAuthFailure(cc, slog.LevelWarn, userID, AuthErrorModerationUnavailable, err, "game", game)
		return AuthErrorModerationUnavailable, metrics.LatencyModerationUnavailable
	case err != nil:
		g.metrics.ModerationCheck(metrics.ModerationCheckErrorOpen)
		lvl := slog.LevelWarn
		if !cc.firstModerationOpenNotice() {
			lvl = slog.LevelDebug
		}
		g.logger.Log(context.Background(), lvl, "moderation check failed, admitting login (fail open)",
			"conn", cc.ID(), "ip", cc.RemoteIP(), "game", game, "user", userID, "err", err)
		return "", ""
	case banned:
		g.metrics.ModerationCheck(metrics.ModerationCheckBanned)
		g.logAuthFailure(cc, slog.LevelInfo, userID, AuthErrorBanned, nil, "game", game)
		return AuthErrorBanned, metrics.LatencyBanned
	default:
		g.metrics.ModerationCheck(metrics.ModerationCheckOK)
		return "", ""
	}
}

// moderationKickReason maps a moderation kind to its MsgKick reason, or ""
// for a kind the gateway ignores.
func moderationKickReason(kind string) string {
	switch kind {
	case ModerationKindBan:
		return KickReasonAccountBanned
	case ModerationKindKick:
		return KickReasonModeratorKick
	default:
		return ""
	}
}

// EvictModerated applies one moderation action to this gateway's sessions of
// (game, userID). kind is "ban" or "kick"; any other kind is ignored. at is
// when the action happened (the event's seq).
//
// It closes this gateway's socket for the user with MsgKick then MsgDisconnect
// (reason account_banned or moderator_kick), and publishes one
// session_superseded on events:kick for the game-server connection the
// game-scoped session names. Both are skipped for a login that started after
// at+ModerationKickGrace. It is safe to call more than once for the same
// action: the socket is evicted once, and the game server ignores a jti with no
// live connection. It satisfies moderation.Sink.
func (g *Gateway) EvictModerated(ctx context.Context, game, userID, kind string, at time.Time) {
	reason := moderationKickReason(kind)
	if reason == "" || userID == "" {
		return
	}
	game = constants.GameOrDefault(game)
	deadline := at.Add(ModerationKickGrace)

	// Read the session FIRST: closing the local socket releases it.
	sd, sessErr := g.sessions.GetGameSession(ctx, game, userID)

	if cc := g.findUserConn(game, userID); cc != nil {
		g.evictModeratedConn(cc, game, userID, kind, reason, deadline)
	}

	if sessErr != nil {
		if !errors.Is(sessErr, storage.ErrNotFound) {
			g.logger.Warn("moderation eviction: read session failed, game-server connection not kicked",
				"game", game, "user", userID, "kind", kind, "err", sessErr)
		}
		return
	}
	if sd.ServerID == "" || sd.JoinTokenJTI == "" {
		return // never joined a game server: nothing to kick there
	}
	if !time.Unix(sd.CreatedAt, 0).Before(deadline) {
		g.logger.Debug("moderation eviction: session started after the action, not kicked",
			"game", game, "user", userID, "kind", kind, "server", sd.ServerID)
		return
	}
	if err := g.publishGameServerKick(game, userID, sd); err != nil {
		g.logger.Error("moderation eviction: publish game-server kick failed",
			"game", game, "user", userID, "kind", kind, "server", sd.ServerID, "err", err)
		return
	}
	g.metrics.ModerationEviction(kind, metrics.ModerationPathGameServer)
	g.logger.Info("moderation eviction published", "game", game, "user", userID, "kind", kind,
		"server", sd.ServerID, "old_gateway", sd.GatewayID, "new_gateway", g.sessions.GatewayID())
}

// evictModeratedConn closes cc once for a moderation action, when cc is still
// (game, userID) and authenticated before deadline. It shares the eviction
// guard with the duplicate-login path, so a socket is evicted at most once
// whichever path gets there first. It releases the session the socket owns,
// which the deferred cleanup in handleConn would otherwise do on close.
func (g *Gateway) evictModeratedConn(cc *ClientConn, game, userID, kind, reason string, deadline time.Time) bool {
	cc.mu.Lock()
	if cc.userID != userID || constants.GameOrDefault(cc.game) != game ||
		!cc.authenticatedAt.Before(deadline) || !cc.duplicateEvicted.CompareAndSwap(false, true) {
		cc.mu.Unlock()
		return false
	}
	cc.mu.Unlock()
	g.metrics.ModerationEviction(kind, metrics.ModerationPathLocal)
	g.logger.Info("moderation kick", "conn", cc.ID(), "game", game, "user", userID, "kind", kind)
	g.sendKickAndClose(cc, reason)
	g.cleanupSession(cc)
	return true
}
