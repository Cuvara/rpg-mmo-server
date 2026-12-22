package server

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/metrics"
	"github.com/duycuong/rpg-mmo/gateway/session"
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
// than action+grace is not evicted by a kick, so a replayed or late kick never
// evicts a login made after it (a login after a kick is legitimate).
//
// A ban applies the rule only when the user is not banned any more: a login
// after a ban can exist when the MsgAuth check failed open, so EvictModerated
// asks Nakama again before the rule may spare a login (see EvictModerated).
const ModerationKickGrace = 5 * time.Second

// Retry schedule of the background recheck of a login admitted fail-open: the
// first try after DefaultModerationRecheckInitial, doubling up to
// DefaultModerationRecheckMax between tries until Nakama answers.
const (
	DefaultModerationRecheckInitial = 2 * time.Second
	DefaultModerationRecheckMax     = 30 * time.Second
)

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

// withModerationRecheckBackoff overrides the fail-open recheck schedule. Tests
// only: production uses the defaults.
func withModerationRecheckBackoff(initial, max time.Duration) Option {
	return func(g *Gateway) {
		g.moderationRecheckInitial = initial
		g.moderationRecheckMax = max
	}
}

func (g *Gateway) moderationRecheckBackoff() (initial, max time.Duration) {
	initial, max = g.moderationRecheckInitial, g.moderationRecheckMax
	if initial <= 0 {
		initial = DefaultModerationRecheckInitial
	}
	if max <= 0 {
		max = DefaultModerationRecheckMax
	}
	if max < initial {
		max = initial
	}
	return initial, max
}

// ModerationConfigured reports whether a moderation checker was wired in.
func (g *Gateway) ModerationConfigured() bool { return g.moderation != nil }

// checkModeration runs the MsgAuth moderation check for a verified (game, user).
// It returns the refusal string and latency label when the login must be
// refused, or "" to admit it. unchecked is true when the login is admitted only
// because the check failed open; the caller then starts a recheck once the
// login is established. It logs and counts every outcome; the caller sends the
// refusal.
func (g *Gateway) checkModeration(cc *ClientConn, game, userID string) (refusal, latency string, unchecked bool) {
	if g.moderation == nil {
		return "", "", false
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
		return AuthErrorModerationUnavailable, metrics.LatencyModerationUnavailable, false
	case err != nil:
		g.metrics.ModerationCheck(metrics.ModerationCheckErrorOpen)
		lvl := slog.LevelWarn
		if !cc.firstModerationOpenNotice() {
			lvl = slog.LevelDebug
		}
		g.logger.Log(context.Background(), lvl, "moderation check failed, admitting login (fail open)",
			"conn", cc.ID(), "ip", cc.RemoteIP(), "game", game, "user", userID, "err", err)
		return "", "", true
	case banned:
		g.metrics.ModerationCheck(metrics.ModerationCheckBanned)
		g.logAuthFailure(cc, slog.LevelInfo, userID, AuthErrorBanned, nil, "game", game)
		return AuthErrorBanned, metrics.LatencyBanned, false
	default:
		g.metrics.ModerationCheck(metrics.ModerationCheckOK)
		return "", "", false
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

// moderationTarget is one moderation action resolved against this gateway.
type moderationTarget struct {
	game, userID, kind, reason string
	// deadline is action time + ModerationKickGrace. With grace set, a login
	// that started at or after it is spared.
	deadline time.Time
	grace    bool
	// token, when set, limits the action to the login holding that session
	// token (the fail-open recheck); "" acts on any login of (game, userID).
	token string
}

// EvictModerated applies one moderation action to this gateway's sessions of
// (game, userID). kind is "ban" or "kick"; any other kind is ignored. at is
// when the action happened (the event's seq).
//
// It closes this gateway's socket for the user with MsgKick then MsgDisconnect
// (reason account_banned or moderator_kick), and publishes one
// session_superseded on events:kick for the game-server connection the
// game-scoped session names.
//
// Grace rule: a kick spares a login that started at or after
// at+ModerationKickGrace, so a replayed or late kick never evicts a login made
// after it. A ban spares such a login only when Nakama says the user is no
// longer banned (the ban was lifted since). When a checker is configured and
// the rule would spare a socket or session, EvictModerated re-checks the user
// under the policy timeout: banned, or no answer, evicts without the rule,
// because a ban event is authoritative and a later login can only be one the
// MsgAuth check admitted fail-open. Without a checker the rule applies.
//
// It is safe to call more than once for the same action: the socket is evicted
// once, and the game server ignores a jti with no live connection. It
// satisfies moderation.Sink.
func (g *Gateway) EvictModerated(ctx context.Context, game, userID, kind string, at time.Time) {
	reason := moderationKickReason(kind)
	if reason == "" || userID == "" {
		return
	}
	t := moderationTarget{
		game: constants.GameOrDefault(game), userID: userID, kind: kind, reason: reason,
		deadline: at.Add(ModerationKickGrace), grace: true,
	}

	// Read the session FIRST: closing the local socket releases it.
	sd, sessErr := g.sessions.GetGameSession(ctx, t.game, userID)
	cc := g.findUserConn(t.game, userID)

	if kind == ModerationKindBan && g.moderation != nil && graceSpares(t, cc, sd, sessErr) {
		t.grace = !g.banStillApplies(ctx, t.game, userID)
	}
	g.applyModeration(t, cc, sd, sessErr)
}

// graceSpares reports whether the grace rule alone keeps the action off cc or
// off the session's game-server connection.
func graceSpares(t moderationTarget, cc *ClientConn, sd session.SessionData, sessErr error) bool {
	if cc != nil {
		if since, ok := cc.authenticatedSince(t.game, t.userID); ok && !since.Before(t.deadline) {
			return true
		}
	}
	return sessErr == nil && sd.ServerID != "" && sd.JoinTokenJTI != "" &&
		!time.Unix(sd.CreatedAt, 0).Before(t.deadline)
}

// banStillApplies asks the checker whether userID is banned in game now, for a
// ban event whose grace rule would spare a login. An error counts as banned:
// the event is authoritative, so the failure goes toward enforcement.
func (g *Gateway) banStillApplies(ctx context.Context, game, userID string) bool {
	checkCtx, cancel := context.WithTimeout(ctx, g.moderationPolicy.timeout())
	defer cancel()
	banned, err := g.moderation.Banned(checkCtx, game, userID)
	switch {
	case err != nil:
		g.logger.Warn("moderation eviction: ban re-check failed, evicting logins after the ban too",
			"game", game, "user", userID, "err", err)
		return true
	case banned:
		g.logger.Info("moderation eviction: user still banned, evicting logins after the ban too",
			"game", game, "user", userID)
		return true
	default:
		g.logger.Debug("moderation eviction: ban lifted since, grace rule applies",
			"game", game, "user", userID)
		return false
	}
}

// applyModeration evicts cc and publishes the game-server kick for sd, as t
// allows. sd and sessErr must be read before cc is closed, because the close
// releases the session.
func (g *Gateway) applyModeration(t moderationTarget, cc *ClientConn, sd session.SessionData, sessErr error) {
	if cc != nil {
		g.evictModeratedConn(cc, t)
	}

	if sessErr != nil {
		if !errors.Is(sessErr, storage.ErrNotFound) {
			g.logger.Warn("moderation eviction: read session failed, game-server connection not kicked",
				"game", t.game, "user", t.userID, "kind", t.kind, "err", sessErr)
		}
		return
	}
	if sd.ServerID == "" || sd.JoinTokenJTI == "" {
		return // never joined a game server: nothing to kick there
	}
	if t.token != "" && sd.OwnerToken != t.token {
		return // the session belongs to another login now
	}
	if t.grace && !time.Unix(sd.CreatedAt, 0).Before(t.deadline) {
		g.logger.Debug("moderation eviction: session started after the action, not kicked",
			"game", t.game, "user", t.userID, "kind", t.kind, "server", sd.ServerID)
		return
	}
	if err := g.publishGameServerKick(t.game, t.userID, sd); err != nil {
		g.logger.Error("moderation eviction: publish game-server kick failed",
			"game", t.game, "user", t.userID, "kind", t.kind, "server", sd.ServerID, "err", err)
		return
	}
	g.metrics.ModerationEviction(t.kind, metrics.ModerationPathGameServer)
	g.logger.Info("moderation eviction published", "game", t.game, "user", t.userID, "kind", t.kind,
		"server", sd.ServerID, "old_gateway", sd.GatewayID, "new_gateway", g.sessions.GatewayID())
}

// evictModeratedConn closes cc once for a moderation action, when cc is still
// (game, userID), holds t.token when one is set, and, under the grace rule,
// authenticated before t.deadline. It shares the eviction guard with the
// duplicate-login path, so a socket is evicted at most once whichever path gets
// there first. It releases the session the socket owns, which the deferred
// cleanup in handleConn would otherwise do on close.
func (g *Gateway) evictModeratedConn(cc *ClientConn, t moderationTarget) bool {
	cc.mu.Lock()
	if cc.userID != t.userID || constants.GameOrDefault(cc.game) != t.game ||
		(t.token != "" && cc.sessionToken != t.token) ||
		(t.grace && !cc.authenticatedAt.Before(t.deadline)) ||
		!cc.duplicateEvicted.CompareAndSwap(false, true) {
		cc.mu.Unlock()
		return false
	}
	cc.mu.Unlock()
	g.metrics.ModerationEviction(t.kind, metrics.ModerationPathLocal)
	g.logger.Info("moderation kick", "conn", cc.ID(), "game", t.game, "user", t.userID, "kind", t.kind)
	g.sendKickAndClose(cc, t.reason)
	g.cleanupSession(cc)
	return true
}

// startModerationRecheck starts the background recheck of a login admitted
// because the MsgAuth moderation check failed open. Without it a ban the login
// slipped past would never be enforced: the ban event was applied before the
// login, or carries an action time the grace rule compares against.
//
// The recheck asks the checker again, each try under the policy timeout, first
// after the initial delay and then with doubling delays up to the cap, until
// Nakama answers. Banned: the login is evicted as by a ban event, without the
// grace rule (socket with account_banned, plus one session_superseded for its
// game-server connection). Not banned: the mark is cleared and the recheck
// ends. It also ends when the connection closes, when its identity changes
// (re-auth, eviction, teardown), and on Shutdown. Retries are not counted in
// gateway_moderation_checks_total, which counts logins; an eviction is counted
// in gateway_moderation_evictions_total{kind="ban"}.
func (g *Gateway) startModerationRecheck(cc *ClientConn, game, userID, token string) {
	if g.moderation == nil {
		return
	}
	g.mu.Lock()
	select {
	case <-g.done:
		g.mu.Unlock()
		return
	default:
	}
	g.moderationRechecks.Add(1)
	g.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	if !cc.armModerationRecheck(userID, token, cancel) {
		cancel()
		g.moderationRechecks.Done()
		return
	}
	go g.runModerationRecheck(ctx, cc, game, userID, token)
}

// runModerationRecheck is the recheck loop of startModerationRecheck. ctx is
// cancelled by any identity change of cc.
func (g *Gateway) runModerationRecheck(ctx context.Context, cc *ClientConn, game, userID, token string) {
	defer g.moderationRechecks.Done()
	delay, maxDelay := g.moderationRecheckBackoff()
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for attempt := 1; ; attempt++ {
		select {
		case <-ctx.Done():
			return
		case <-cc.Done():
			return
		case <-g.done:
			return
		case <-timer.C:
		}

		checkCtx, cancel := context.WithTimeout(ctx, g.moderationPolicy.timeout())
		banned, err := g.moderation.Banned(checkCtx, game, userID)
		cancel()
		if ctx.Err() != nil {
			return // the login ended or changed while the check ran
		}
		if err != nil {
			delay = min(delay*2, maxDelay)
			g.logger.Debug("moderation recheck failed, retrying",
				"conn", cc.ID(), "game", game, "user", userID, "attempt", attempt,
				"next_in_ms", delay.Milliseconds(), "err", err)
			timer.Reset(delay)
			continue
		}
		if !banned {
			cc.finishModerationRecheck(token)
			g.logger.Info("moderation recheck passed for a fail-open login",
				"conn", cc.ID(), "game", game, "user", userID, "attempts", attempt)
			return
		}

		g.logger.Info("moderation recheck: fail-open login is banned, evicting",
			"conn", cc.ID(), "game", game, "user", userID, "attempts", attempt)
		t := moderationTarget{
			game: constants.GameOrDefault(game), userID: userID, kind: ModerationKindBan,
			reason: KickReasonAccountBanned, token: token,
		}
		// Read the session before the local close releases it.
		sd, sessErr := g.sessions.GetGameSession(context.Background(), t.game, userID)
		g.applyModeration(t, cc, sd, sessErr)
		return
	}
}
