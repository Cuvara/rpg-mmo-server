package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/events"
	"github.com/duycuong/rpg-mmo/gateway/metrics"
	"github.com/duycuong/rpg-mmo/gateway/registry"
	"github.com/duycuong/rpg-mmo/gateway/session"
	"github.com/duycuong/rpg-mmo/gateway/transfer"
	"github.com/duycuong/rpg-mmo/shared/constants"
	gameerrors "github.com/duycuong/rpg-mmo/shared/errors"
	"github.com/duycuong/rpg-mmo/shared/gameid"
	sharedjwt "github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/ratelimit"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/duycuong/rpg-mmo/shared/transport"
)

// userConnKey scopes duplicate-login tracking to one game and account.
type userConnKey struct {
	game string
	user string
}

// Gateway is the TCP server (optionally TLS, ADR-23) that handles client
// authentication and map assignment before redirecting the client to a game
// server. The gateway hop is always TCP; gameplay itself runs client <-> game
// server over KCP/UDP (transport.Gameplay) and never passes through here.
type Gateway struct {
	sessions              *session.SessionManager
	registry              *registry.RegistryService
	allocationCoordinator storage.AllocationCoordinator
	slotReservationTTL    time.Duration
	// dungeonIndex and partyMembers are nil on a deployment without dungeons.
	// Nil is a supported state, not an oversight: see assignDungeon.
	dungeonIndex storage.DungeonIndex
	partyMembers transfer.PartyMembership
	jwtSecret    string
	logger       *slog.Logger

	// authKeys verifies client auth tokens (JWT_SECRET, possibly a rotation
	// list). joinKeys seeds the cuvara join keyring (JOIN_TOKEN_SECRET,
	// defaulting to JWT_SECRET); gameJoinKeys seeds each other game's keys.
	// joinKeyrings is built once after all construction options are applied.
	authKeys     sharedjwt.Keyring
	joinKeys     sharedjwt.Keyring
	gameJoinKeys map[string]sharedjwt.Keyring
	joinKeyrings transfer.JoinKeyrings

	// connLimiter bounds accepts per source IP; msgRate/msgBurst seed each
	// connection's own inbound-frame bucket. Both are no-ops when unset.
	connLimiter *ratelimit.Limiter
	msgRate     float64
	msgBurst    float64

	// tlsConfig makes Run wrap the listener so this process terminates TLS
	// itself (ADR-23). Nil is plaintext and is the default. Immutable after
	// New, so Run reads it lock-free.
	tlsConfig *tls.Config

	// kickStream publishes duplicate-login supersede events for game servers
	// to consume (events:kick, ADR-5 Streams). Nil only when the option was
	// not passed; main.go always passes it, and publishSupersede logs loudly
	// if it is missing so an unwired publisher cannot be silent again (#211).
	kickStream storage.EventStream

	relay      events.EventRelay
	eventCount atomic.Int64
	// relayUp tracks whether the relay is subscribed. It starts false and is
	// set once Start succeeds, possibly after several retries (see
	// startRelayWithRetry), so readiness can reflect a degraded gateway.
	relayUp atomic.Bool

	// kickConsumer consumes gateway_superseded events from other gateway
	// instances and closes the local socket for the superseded user.
	// Nil when no kick stream is configured.
	kickConsumer *KickConsumer

	// metrics is nil when the gateway runs without instrumentation; every
	// recording helper is nil-safe.
	metrics *metrics.Metrics
	games   session.Games

	// enterWorldBudget caps how long one handleEnterWorld may block its
	// connection's read loop; EnterWorldBudget by default, overridden only by
	// tests that need the deadline to expire in milliseconds. Immutable after
	// the gateway starts serving.
	enterWorldBudget time.Duration

	// minProtocolVersion is the lowest wire protocol version this gateway will
	// admit on MsgAuth. Zero — the shipping default — also admits a client that
	// advertises nothing, because proto3 elides a zero and every client built
	// before the field is indistinguishable from one sending 0.
	//
	// Set it to messages.WireProtocolVersion once the fleet advertises and an
	// unversioned client is refused through the same named path as a mismatched
	// one. The gateway_unversioned_handshakes_total counter is what says that
	// flip is safe; flipping it while the counter is still moving locks out real
	// players. Immutable after the gateway starts serving.
	minProtocolVersion uint32

	// moderation answers "is this user banned in this game" at MsgAuth
	// (ADR-37 decision 3). Nil skips the check; cmd/gateway logs that once at
	// startup. moderationPolicy decides a check that errors or times out.
	// Immutable after New.
	moderation       ModerationChecker
	moderationPolicy ModerationPolicy
	// moderationRecheckInitial/Max bound the retry schedule of the background
	// recheck of a login admitted fail-open; zero means the defaults. Set only
	// by tests (withModerationRecheckBackoff). Immutable after New.
	moderationRecheckInitial time.Duration
	moderationRecheckMax     time.Duration
	// moderationRechecks counts running rechecks so Shutdown can wait for
	// them. Add happens under mu after a done check, so it never races Wait.
	moderationRechecks sync.WaitGroup

	mu        sync.Mutex
	listener  net.Listener
	conns     map[*ClientConn]struct{}
	userConns map[userConnKey]*ClientConn // (game, user) -> active connection
	done      chan struct{}
}

// Option customises a Gateway at construction time.
type Option func(*Gateway)

// WithAllocationCoordinator enables atomic map slot reservations across replicas.
// Nil preserves the original assignment path. Dungeon assignment is unchanged.
func WithAllocationCoordinator(c storage.AllocationCoordinator) Option {
	return func(g *Gateway) { g.allocationCoordinator = c }
}

// WithSlotReservationTTL sets the pending-join lifetime. Zero uses JoinTokenTTL;
// coordinated assignment rejects values outside (0, JoinTokenTTL].
func WithSlotReservationTTL(ttl time.Duration) Option {
	return func(g *Gateway) { g.slotReservationTTL = ttl }
}

// WithGames sets the verified games admitted at authentication. The zero value
// allows only the default game. Configure before serving requests.
func WithGames(games session.Games) Option {
	return func(g *Gateway) { g.games = games }
}

// WithDungeons enables dungeon entry: the party -> instance index and the
// authority that answers "is this user in that party".
//
// Both or neither. A gateway with an index but no membership check would
// allocate a pod for anyone who names a party id, which is the one thing
// ADR-26 decision 3 exists to prevent; a gateway with a membership check and
// no index has nowhere to record the answer, so four members would get four
// instances. Passing one without the other is therefore a programming error
// and is treated as "dungeons off" rather than half-on.
func WithDungeons(index storage.DungeonIndex, party transfer.PartyMembership) Option {
	return func(g *Gateway) {
		if index == nil || party == nil {
			return
		}
		g.dungeonIndex, g.partyMembers = index, party
	}
}

// WithMetrics attaches the Prometheus metric set. Without it the gateway is
// uninstrumented (all recording calls are no-ops).
func WithMetrics(m *metrics.Metrics) Option {
	return func(g *Gateway) { g.metrics = m }
}

// WithEventRelay attaches a cross-server event relay. The gateway starts it in
// Run and stops it in Shutdown.
func WithEventRelay(relay events.EventRelay) Option {
	return func(g *Gateway) { g.relay = relay }
}

// WithKickStream sets the event stream the gateway publishes duplicate-login
// supersede events to (logical stream constants.KickEventStream). The gateway
// only publishes; game servers consume. Without it, a duplicate login still
// evicts the local gateway socket but the old game-server connection stays —
// and handleAuth logs a warning saying exactly that.
func WithKickStream(stream storage.EventStream) Option {
	return func(g *Gateway) { g.kickStream = stream }
}

// KickStreamConfigured reports whether a kick stream was wired in — the
// wiring-level assertion handle (#204's shape): a test can prove the binary's
// construction path passes WithKickStream without simulating a duplicate login.
func (g *Gateway) KickStreamConfigured() bool { return g.kickStream != nil }

// WithKickConsumer attaches a cross-gateway kick consumer. The gateway starts
// it in Run and stops it in Shutdown.
func WithKickConsumer(kc *KickConsumer) Option {
	return func(g *Gateway) { g.kickConsumer = kc }
}

// KickConsumerConfigured reports whether a kick consumer was wired in.
func (g *Gateway) KickConsumerConfigured() bool { return g.kickConsumer != nil }

// WithJoinTokenSecret sets the secret (or comma-separated rotation list) used
// to sign cuvara join tokens. Without it cuvara falls back to the auth JWT
// secret, which is the pre-split behaviour: one leaked secret then forges both
// client auth tokens and join tokens. Other games require their own option.
func WithJoinTokenSecret(spec string) Option {
	return func(g *Gateway) {
		if keys, err := sharedjwt.ParseKeyring(spec); err == nil {
			g.joinKeys = keys
		}
	}
}

// WithGameJoinTokenSecret sets a game's dedicated join-token signing keyring.
// Missing or invalid non-default secrets leave that game unroutable, with no
// fallback to the cuvara or auth secret. An empty game means cuvara.
func WithGameJoinTokenSecret(game, spec string) Option {
	if gameid.IsDefaultGame(game) {
		return WithJoinTokenSecret(spec)
	}
	return func(g *Gateway) {
		if !gameid.ValidGameID(game) {
			return
		}
		if keys, err := sharedjwt.ParseKeyring(spec); err == nil {
			g.gameJoinKeys[game] = keys
		}
	}
}

// WithTLS makes the gateway terminate TLS on its own listener (ADR-23).
//
// A nil config means plaintext, which is the default and the shipped state.
// There is deliberately no "prefer TLS" and no sniffing: a listener with a
// certificate serves TLS only and closes a plaintext client. ADR-22 decision 3
// applies unchanged — a protocol that can be talked down to cleartext will be,
// and the only reliable defence is having nothing to downgrade to.
//
// TLS is meaningful only over TCP; over KCP it is ignored and the boot posture
// says so. See LoadTLSConfig for how the certificate is read.
func WithTLS(cfg *tls.Config) Option {
	return func(g *Gateway) { g.tlsConfig = cfg }
}

// LoadTLSConfig builds a server TLS config from a certificate and key path.
//
// Both empty means "no TLS" and returns (nil, nil) — the default. Exactly one
// of them set is a configuration ERROR rather than a silent fallback to
// plaintext: an operator who set one and typo'd the other meant to have TLS,
// and starting anyway would hand them the plaintext listener they were trying
// to eliminate while their config file says otherwise.
//
// TLS 1.2 is the floor. It is not 1.3 because the client half is unwritten and
// pinning 1.3 before knowing what Unity's TLS stack negotiates on Android would
// be choosing a constraint blind; raise it once the client is measured.
func LoadTLSConfig(certPath, keyPath string) (*tls.Config, error) {
	certPath, keyPath = strings.TrimSpace(certPath), strings.TrimSpace(keyPath)
	switch {
	case certPath == "" && keyPath == "":
		return nil, nil
	case certPath == "":
		return nil, fmt.Errorf("gateway tls: key is set but certificate is not; set both or neither")
	case keyPath == "":
		return nil, fmt.Errorf("gateway tls: certificate is set but key is not; set both or neither")
	}
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, fmt.Errorf("gateway tls: load keypair (%s, %s): %w", certPath, keyPath, err)
	}
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}, nil
}

// WithConnRateLimit bounds accepted connections per source IP: `burst`
// instantly, then `ratePerSec` sustained. A non-positive rate disables it.
//
// The check happens right after Accept and before any goroutine or session is
// created, so a rejected connection costs one map lookup and a Close.
func WithConnRateLimit(ratePerSec, burst float64) Option {
	return func(g *Gateway) {
		if ratePerSec <= 0 {
			g.connLimiter = nil
			return
		}
		g.connLimiter = ratelimit.NewLimiter(ratePerSec, burst, ratelimit.DefaultIdleTTL)
	}
}

// WithMsgRateLimit bounds inbound frames per connection. A non-positive rate
// disables it.
func WithMsgRateLimit(ratePerSec, burst float64) Option {
	return func(g *Gateway) {
		g.msgRate = ratePerSec
		g.msgBurst = burst
	}
}

// WithMinProtocolVersion sets the lowest wire protocol version the gateway
// admits. Zero (the default) additionally admits clients that advertise no
// version at all; see Gateway.minProtocolVersion.
func WithMinProtocolVersion(v uint32) Option {
	return func(g *Gateway) {
		g.minProtocolVersion = v
	}
}

// New creates a new Gateway instance.
//
// jwtSecret is the client-auth secret and accepts a comma-separated rotation
// list ("current,previous"): the first entry signs anything the gateway issues,
// every entry verifies. It also seeds the join-token keyring unless
// WithJoinTokenSecret overrides it.
func New(
	sessions *session.SessionManager,
	reg *registry.RegistryService,
	jwtSecret string,
	logger *slog.Logger,
	opts ...Option,
) *Gateway {
	// ParseKeyring only fails on an empty spec. Leaving the zero Keyring in
	// that case is deliberate and fail-closed: a gateway started with no secret
	// rejects every token instead of accepting tokens signed with "".
	authKeys, _ := sharedjwt.ParseKeyring(jwtSecret)
	g := &Gateway{
		sessions:         sessions,
		registry:         reg,
		jwtSecret:        jwtSecret,
		authKeys:         authKeys,
		joinKeys:         authKeys,
		gameJoinKeys:     make(map[string]sharedjwt.Keyring),
		logger:           logger,
		enterWorldBudget: EnterWorldBudget,
		conns:            make(map[*ClientConn]struct{}),
		userConns:        make(map[userConnKey]*ClientConn),
		done:             make(chan struct{}),
	}
	for _, opt := range opts {
		opt(g)
	}
	// A zero default keyring keeps the gateway fail-closed, matching the
	// constructor's empty-auth-secret behavior.
	g.joinKeyrings, _ = transfer.NewJoinKeyrings(g.joinKeys, g.gameJoinKeys)
	return g
}

// Relay retry schedule: fast enough that a Redis restart is picked up within a
// few seconds, capped so a long outage does not hammer a recovering Redis.
const (
	relayRetryMin = 1 * time.Second
	relayRetryMax = 30 * time.Second
)

// startRelayWithRetry attempts relay.Start immediately and, if that fails,
// keeps retrying with exponential backoff until it succeeds or the gateway
// shuts down. The gateway serves traffic throughout: cross-server events are
// simply not delivered while the relay is down, which is a partial degradation
// rather than an outage.
func (g *Gateway) startRelayWithRetry() {
	if err := g.relay.Start(context.Background()); err == nil {
		g.relayUp.Store(true)
		g.metrics.SetRelayUp(true)
		return
	} else {
		g.logger.Error("event relay failed to start, continuing degraded and retrying",
			"err", err, "retry_in", relayRetryMin)
		g.metrics.SetRelayUp(false)
	}

	go func() {
		backoff := relayRetryMin
		for {
			select {
			case <-g.done:
				return
			case <-time.After(backoff):
			}

			if err := g.relay.Start(context.Background()); err != nil {
				backoff *= 2
				if backoff > relayRetryMax {
					backoff = relayRetryMax
				}
				g.logger.Warn("event relay still unavailable",
					"err", err, "retry_in", backoff)
				continue
			}
			g.relayUp.Store(true)
			g.metrics.SetRelayUp(true)
			g.logger.Info("event relay recovered")
			return
		}
	}()
}

// RelayUp reports whether the event relay is currently subscribed. False means
// the gateway is running degraded: cross-server events are not being delivered.
func (g *Gateway) RelayUp() bool { return g.relayUp.Load() }

// OnEvent implements events.Sink: it receives every cross-server event consumed
// by the relay.
//
// One event type is acted on here: server_down (published by the registry
// watcher) evicts the named server from the registry so FindServer stops
// handing out a dead address immediately instead of waiting out the registry
// TTL (#236).
//
// MVP limitation: shared/messages has no client-facing event message type, so
// every other event is logged and counted instead of being pushed to connected
// clients. Once agent-shared adds a MsgEvent, this method becomes the fan-out
// point (iterate g.conns, cc.Send). See gateway/docs/DESIGN.md.
func (g *Gateway) OnEvent(ev storage.Event) {
	g.eventCount.Add(1)
	g.metrics.RelayEvent()
	g.logger.Info("relayed event",
		"type", ev.Type,
		"bytes", len(ev.Payload),
		"clients", g.ConnCount(),
	)

	if ev.Type == registry.ServerDownChannel {
		g.handleServerDown(ev.Payload)
	}
}

// serverDownEvictTimeout bounds the registry write an eviction performs. OnEvent
// runs on the relay's consumer goroutine, so a hung store must not stall event
// consumption indefinitely.
const serverDownEvictTimeout = 5 * time.Second

// handleServerDown evicts the named server only when its game matches the event.
// A missing game ID denotes the default game; duplicate events are harmless.
func (g *Gateway) handleServerDown(payload []byte) {
	var ev registry.ServerDownEvent
	if err := json.Unmarshal(payload, &ev); err != nil {
		g.logger.Warn("malformed server_down event", "err", err)
		return
	}
	if ev.ServerID == "" {
		g.logger.Warn("server_down event with empty server_id, ignoring", "game_id", constants.GameOrDefault(ev.GameID))
		return
	}

	gameID := constants.GameOrDefault(ev.GameID)
	ctx, cancel := context.WithTimeout(context.Background(), serverDownEvictTimeout)
	defer cancel()
	if err := g.registry.Evict(ctx, gameID, ev.ServerID); err != nil {
		// The registry TTL remains the backstop: a failed eviction degrades to
		// the pre-#236 behaviour instead of losing the event silently.
		g.logger.Warn("failed to evict dead server from registry; its TTL is now the only removal path",
			"game_id", gameID, "server_id", ev.ServerID, "map_id", ev.MapID, "err", err)
		return
	}
	g.logger.Info("evicted dead server from registry",
		"game_id", gameID, "server_id", ev.ServerID, "map_id", ev.MapID)
}

// EventCount returns how many events the relay has delivered so far.
func (g *Gateway) EventCount() int64 { return g.eventCount.Load() }

// ConnCount returns the number of currently tracked client connections.
func (g *Gateway) ConnCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.conns)
}

// Run starts the gateway listener on the given address. The gateway hop is
// always TCP (transport.KindTCP), optionally wrapped in TLS.
func (g *Gateway) Run(addr string) error {
	// The event relay is a degradable dependency, not a startup requirement.
	if g.relay != nil {
		g.startRelayWithRetry()
	}

	// The kick consumer is started alongside the relay. It is also degradable:
	// a gateway that cannot consume kick events still serves traffic -- the
	// worst case is an old socket lingering until the player notices.
	if g.kickConsumer != nil {
		if err := g.kickConsumer.Start(context.Background()); err != nil {
			g.logger.Error("kick consumer failed to start, cross-gateway kicks will not work",
				"err", err)
		}
	}

	ln, err := transport.Listen(transport.KindTCP, addr, transport.WithLogger(g.logger))
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	// TLS termination in THIS process (ADR-23), not at an edge. Wrapping the
	// listener is the whole change: TLS hands Accept a net.Conn like any other,
	// so the 4-byte-length framing, the codec and every handler below are
	// untouched.
	tlsActive := false
	if g.tlsConfig != nil {
		ln = tls.NewListener(ln, g.tlsConfig)
		tlsActive = true
	}

	g.mu.Lock()
	g.listener = ln
	g.mu.Unlock()
	g.connLimiter.StartCleanup(time.Minute)

	// Transport confidentiality posture, reported on every boot.
	//
	// The field this replaces was WRONG, not merely incomplete: it logged
	// `encrypted` as `g.transportKey != ""`, so a gateway on TCP with a key set
	// reported encrypted=true while putting every auth frame and join token on
	// the wire in cleartext — TCP has no packet-crypt layer and the key is
	// ignored. A security field that is confidently false is worse than one that
	// is missing, because nobody goes looking behind it.
	posture := transport.PostureTLS(transport.KindTCP, "", addr, tlsActive)
	if g.metrics != nil {
		g.metrics.SetTransportPosture(posture)
	}

	g.logger.Info("gateway listening",
		"addr", ln.Addr().String(),
		"transport", posture.Transport,
		"tls", posture.TLS,
		"encrypted", posture.Encrypted,
		"authenticated", posture.Authenticated,
		"cipher", posture.Cipher,
		"conn_limit", g.connLimiter.Enabled(),
		"msg_limit", g.msgRate > 0)

	if posture.Encrypted {
		g.logger.Info("transport posture", "summary", posture.Summary)
	} else {
		// Warn, every boot, including for the default configuration: plain TCP
		// has no encryption at all, and the auth frame and join token cross it.
		g.logger.Warn("transport posture", "summary", posture.Summary,
			"remedy", "set GATEWAY_TLS_CERT and GATEWAY_TLS_KEY, or terminate TLS in front of this listener")
	}

	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-g.done:
				return nil // clean shutdown
			default:
				g.logger.Error("accept error", "err", err)
				continue
			}
		}
		// Per-IP admission control happens before anything is allocated for
		// this connection — no goroutine, no session, no tracking entry — so a
		// connection flood costs one map lookup per attempt.
		if ip := remoteIP(conn); !g.connLimiter.Allow(ip) {
			g.metrics.RateLimited(metrics.RateLimitReasonConnection)
			g.logger.Warn("connection rate limited", "ip", ip)
			conn.Close()
			continue
		}
		cc := NewClientConn(conn, g.logger, ratelimit.NewBucket(g.msgRate, g.msgBurst))
		g.trackConn(cc, true)
		// Debug, not info: a TCP accept is reachable by anyone who can open a
		// socket, so it is the one event in this file an unauthenticated peer
		// can mint at will. Everything from MsgAuth onward costs the peer a
		// well-formed frame and is logged at info.
		g.logger.Debug("client connected",
			"conn", cc.ID(),
			"ip", cc.RemoteIP(),
			"transport", transport.KindTCP)
		go g.handleConn(cc)
	}
}

// Shutdown gracefully stops the gateway.
func (g *Gateway) Shutdown() {
	close(g.done)
	g.mu.Lock()
	if g.listener != nil {
		g.listener.Close()
	}
	for cc := range g.conns {
		cc.Close()
	}
	g.mu.Unlock()

	// Every recheck selects on g.done and on its connection, both closed
	// above; an in-flight check is bounded by the policy timeout.
	g.moderationRechecks.Wait()

	g.connLimiter.Stop()

	if g.relay != nil {
		if err := g.relay.Stop(); err != nil {
			g.logger.Error("stop event relay", "err", err)
		}
	}
	if g.kickConsumer != nil {
		if err := g.kickConsumer.Stop(); err != nil {
			g.logger.Error("stop kick consumer", "err", err)
		}
	}
}

// Addr returns the listener address, or empty string if not running.
func (g *Gateway) Addr() string {
	g.mu.Lock()
	ln := g.listener
	g.mu.Unlock()
	if ln == nil {
		return ""
	}
	return ln.Addr().String()
}

func (g *Gateway) trackConn(cc *ClientConn, add bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if add {
		g.conns[cc] = struct{}{}
		g.metrics.ConnOpened()
		return
	}
	if _, tracked := g.conns[cc]; tracked {
		delete(g.conns, cc)
		g.metrics.ConnClosed()
	}
}

// trackUser associates a userID with a connection for O(1) duplicate-login
// lookup. Returns the previous connection for that user, if any.
func (g *Gateway) trackUser(game, userID string, cc *ClientConn) *ClientConn {
	g.mu.Lock()
	defer g.mu.Unlock()
	old := g.userConns[userConnKey{constants.GameOrDefault(game), userID}]
	g.userConns[userConnKey{constants.GameOrDefault(game), userID}] = cc
	return old
}

// untrackUser removes a user->connection association. Only removes if the
// current mapping points to cc (avoid clearing a newer connection).
func (g *Gateway) untrackUser(game, userID string, cc *ClientConn) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.userConns[userConnKey{constants.GameOrDefault(game), userID}] == cc {
		delete(g.userConns, userConnKey{constants.GameOrDefault(game), userID})
	}
}

// findUserConn returns the connection for the given userID, or nil.
func (g *Gateway) findUserConn(game, userID string) *ClientConn {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.userConns[userConnKey{constants.GameOrDefault(game), userID}]
}

// findOwnedConn also covers overlapping local auth handlers whose tracking
// updates arrived in a different order from their atomic store claims.
func (g *Gateway) findOwnedConn(game, userID, token string) *ClientConn {
	g.mu.Lock()
	defer g.mu.Unlock()
	game = constants.GameOrDefault(game)
	matches := func(cc *ClientConn) bool {
		if cc == nil {
			return false
		}
		user, _, gid, ownedToken := cc.identitySession()
		return user == userID && gid == game && (token == "" || ownedToken == token)
	}
	if cc := g.userConns[userConnKey{game, userID}]; matches(cc) {
		return cc
	}
	if token != "" {
		for cc := range g.conns {
			if matches(cc) {
				return cc
			}
		}
	}
	return nil
}

// FindAndCloseConnection matches the login token first, falling back to the
// last join-token jti only for events from a legacy gateway.
func (g *Gateway) FindAndCloseConnection(game, userID, jti, sessionToken string) {
	cc := g.findOwnedConn(game, userID, sessionToken)
	if cc == nil {
		return
	}
	if (sessionToken != "" && cc.SessionToken() != sessionToken) ||
		(sessionToken == "" && (jti == "" || cc.JoinTokenJTI() != jti)) {
		g.logger.Debug("stale kick", "game", constants.GameOrDefault(game), "user", userID, "conn", cc.ID())
		return
	}
	g.evictMatchedDuplicate(cc, metrics.DuplicateKickRemote, sessionToken, jti, true)
}

// authTimeout is how long an unauthenticated connection may idle before the
// gateway closes it. Prevents connection-slot exhaustion from clients that
// connect but never send MsgAuth.
const authTimeout = 30 * time.Second

func (g *Gateway) handleConn(cc *ClientConn) {
	start := time.Now()
	ip := cc.RemoteIP()
	defer func() {
		// A dropped socket must not leave a session record behind, otherwise the
		// store leaks entries until the TTL expires (and a Redis-backed store
		// would keep reporting the player as online).
		userID := g.cleanupSession(cc)
		cc.Close()
		g.trackConn(cc, false)
		// Only a connection that reached auth gets an info line, so the
		// close side matches the open side: one line per *session*, while a
		// scanner that connects and says nothing stays at debug.
		if userID == "" {
			g.logger.Debug("client disconnected",
				"conn", cc.ID(), "ip", ip, "dur_ms", time.Since(start).Milliseconds())
			return
		}
		g.logger.Info("client disconnected",
			"conn", cc.ID(), "user", userID, "ip", ip,
			"dur_ms", time.Since(start).Milliseconds())
	}()

	// Unauthenticated connections get a hard read deadline: if no MsgAuth
	// arrives within authTimeout the read returns an error and ReadLoop exits,
	// which triggers the deferred cleanup above.
	if err := cc.SetReadDeadline(time.Now().Add(authTimeout)); err != nil {
		g.logger.Debug("set auth deadline", "conn", cc.ID(), "ip", cc.RemoteIP(), "err", err)
	}

	go cc.WriteLoop()
	go cc.HeartbeatLoop()
	cc.ReadLoop(g.handleMessage)
}

// cleanupSession destroys the session bound to a connection, if any, and
// returns the user it belonged to ("" when the connection never authenticated
// or was already cleaned up). Callers use the return value to decide whether
// there was a session worth reporting — ClearIdentity is atomic, so exactly one
// caller can ever see a non-empty result for a given session.
func (g *Gateway) cleanupSession(cc *ClientConn) string {
	game, userID, token := cc.clearSessionIdentity()
	if userID == "" {
		return ""
	}
	g.untrackUser(game, userID, cc)
	if _, err := g.sessions.ReleaseGameSession(context.Background(), game, userID, token); err != nil {
		g.logger.Warn("destroy session", "conn", cc.ID(), "user", userID, "err", err)
	}
	return userID
}

func (g *Gateway) handleMessage(cc *ClientConn, env messages.Envelope) {
	if cc.duplicateEvicted.Load() {
		return
	}
	// Per-connection flood control.
	if cc.limited {
		return
	}
	if !cc.allowMessage() {
		cc.limited = true
		g.metrics.RateLimited(metrics.RateLimitReasonMessage)
		g.logger.Warn("message rate limited",
			"conn", cc.ID(), "ip", cc.RemoteIP(), "user", cc.UserID(), "type", env.Type)
		resp, err := cc.Reply(messages.MsgAuthResp, messages.AuthResponse{
			OK:              false,
			Error:           "rate limited",
			ProtocolVersion: messages.WireProtocolVersion,
		})
		if err != nil {
			cc.Close()
			return
		}
		cc.SendAndClose(resp)
		return
	}

	// Heartbeat messages are handled before session checks: a MsgPong that
	// refreshes the timeout must not be rejected because a Redis blip made the
	// session lookup fail, and pings carry no session semantics at all.
	switch env.Type {
	case messages.MsgPing:
		g.handlePing(cc, env)
		return
	case messages.MsgPong:
		cc.RecordPong()
		g.refreshSessionOnPong(cc)
		return
	}

	// MsgAuth is the only frame accepted without a live session.
	if env.Type != messages.MsgAuth && !g.checkSession(cc, env.Type) {
		return
	}

	switch env.Type {
	case messages.MsgAuth:
		g.handleAuth(cc, env)
	case messages.MsgEnterWorld:
		g.handleEnterWorld(cc, env)
	case messages.MsgDisconnect:
		g.handleDisconnect(cc)
	default:
		// Latched: this is reachable once per inbound frame, and the gateway
		// accepts only three message types, so a client speaking the wrong
		// protocol version would otherwise emit a warning per frame forever.
		lvl := slog.LevelWarn
		if !cc.firstUnexpectedMessage() {
			lvl = slog.LevelDebug
		}
		g.logger.Log(context.Background(), lvl, "unexpected message type",
			"conn", cc.ID(), "user", cc.UserID(), "type", env.Type, "state", cc.State())
	}
}

// refreshSessionOnPong re-arms the session TTL when a heartbeat MsgPong arrives
// on an authenticated connection, so a client that holds the gateway socket
// open sending only heartbeats keeps its session alive — the "refreshed by
// activity" contract in gameserver-dotnet/docs/API.md (#231). Without this the
// only refresh was checkSession on enter_world, so a player parked on one map
// for over SessionTTL (1h) had the session expire under a live connection and
// the next map transfer fail with "session expired".
//
// A lost kick signal converges here: a live successor evicts this socket.
// It is deliberately cheap and quiet:
//   - store writes are bounded to one per sessionRefreshInterval per
//     connection, so a 10s heartbeat does not EXPIRE-spam the store;
//   - store errors fail open, like checkSession: the refresh is skipped, the
//     connection lives on, and a session actually gone is detected (and
//     reported) by checkSession on the next real frame.
func (g *Gateway) refreshSessionOnPong(cc *ClientConn) {
	userID, state, game, token := cc.identitySession()
	if state == StateConnected || userID == "" {
		return // unauthenticated: no session to keep alive
	}
	if !cc.shouldRefreshSession(time.Now()) {
		return
	}
	ctx := context.Background()
	owned, err := g.sessions.RefreshOwnedGameSession(ctx, game, userID, token)
	if err != nil {
		return
	}
	if !owned {
		g.evictIfSuperseded(ctx, cc, game, userID, token)
	}
}

// evictIfSuperseded distinguishes a successor from an expired or unreadable
// record, preserving fail-open handling of store failures.
func (g *Gateway) evictIfSuperseded(ctx context.Context, cc *ClientConn, game, userID, token string) bool {
	if token == "" {
		return false
	}
	sd, err := g.sessions.GetGameSession(ctx, game, userID)
	if err == nil && sd.OwnerToken != token {
		g.evictDuplicate(cc, metrics.DuplicateKickOwnershipCheck)
		return true
	}
	return false
}

// checkSession validates that the connection still owns a live session in the
// store and refreshes its TTL (activity heartbeat). Returns false — after
// replying with the appropriate error — when the session is gone.
func (g *Gateway) checkSession(cc *ClientConn, msgType messages.MsgType) bool {
	connUser, connState, game, token := cc.identitySession()
	if connState == StateConnected || connUser == "" {
		if msgType == messages.MsgEnterWorld {
			g.metrics.EnterWorldResult("", false)
			g.sendEnterWorldError(cc, "not authenticated", metrics.LatencyNotAuthenticated)
		} else {
			g.sendAuthError(cc, "not authenticated")
		}
		return false
	}

	ctx := context.Background()
	sd, err := g.sessions.GetGameSession(ctx, game, connUser)

	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		g.metrics.SessionCheckResult(game, metrics.SessionCheckStoreError)
		g.logger.Error("session store unavailable, failing open",
			"conn", cc.ID(), "user", connUser, "err", err)
		return true
	}
	if err != nil {
		g.metrics.SessionCheckResult(game, metrics.SessionCheckExpired)
		g.logger.Info("session expired", "conn", cc.ID(), "user", connUser, "err", err)
		oldGame, oldUser := cc.ClearIdentityGame()
		g.untrackUser(oldGame, oldUser, cc)
		if msgType == messages.MsgEnterWorld {
			g.metrics.EnterWorldResult(game, false)
			g.sendEnterWorldError(cc, "session expired", metrics.LatencyNotAuthenticated)
		} else {
			g.sendAuthError(cc, "session expired")
		}
		return false
	}
	if token != "" && sd.OwnerToken != token {
		g.evictDuplicate(cc, metrics.DuplicateKickOwnershipCheck)
		return false
	}
	g.metrics.SessionCheckResult(game, metrics.SessionCheckOK)

	// Sliding TTL: any client activity keeps the session alive.
	owned, err := g.sessions.RefreshOwnedGameSession(ctx, game, connUser, token)
	if err != nil {
		g.logger.Warn("refresh session", "conn", cc.ID(), "user", connUser, "err", err)
	} else if !owned && g.evictIfSuperseded(ctx, cc, game, connUser, token) {
		return false
	}
	return true
}

// handleAuth verifies a client token and opens a session.
//
// Logging note: req.Token and anything derived from it never appear in a log
// line. The token is the credential — a log that contains one is a log that can
// be replayed — so failures report a `reason` and the verifier's error (which
// says *why* a token was rejected, e.g. expired vs bad signature, without
// quoting it) and nothing else.
func (g *Gateway) handleAuth(cc *ClientConn, env messages.Envelope) {
	start := time.Now()
	latencyResult := metrics.LatencyOK
	defer func() { g.metrics.ObserveAuthDuration(latencyResult, time.Since(start)) }()
	var req messages.AuthRequest
	if err := env.UnmarshalPayload(&req); err != nil {
		latencyResult = metrics.LatencyMalformedRequest
		g.metrics.AuthResult("", false)
		g.logAuthFailure(cc, slog.LevelWarn, "", "malformed_request", err)
		g.sendAuthError(cc, "invalid auth request")
		return
	}

	// The version check runs BEFORE the token is verified, deliberately. A peer
	// that cannot speak this schema is refused whether or not its credential is
	// good: the refusal is about the connection being unusable, not about who is
	// on the far end, and answering "protocol_version_mismatch" to a valid token
	// is more useful to an operator than answering "invalid token" to a client
	// whose real problem is that it is a version behind. It also declines to
	// spend an HMAC verification on a connection that is already refused.
	switch messages.CheckProtocolVersion(req.ProtocolVersion, g.minProtocolVersion) {
	case messages.VersionAccepted:
		// Nothing to record: this is the expected path.

	case messages.VersionAcceptedUnversioned:
		// Admitted on trust. Counted, and logged once per connection, because an
		// invisible fallback is behaviourally identical to having no check.
		g.metrics.UnversionedHandshake()
		// Debug, not Info: a healthy session has a documented per-session log
		// budget (TestSessionVolumeIsBoundedPerSession) and this notice is not
		// worth a line of it on every login during the whole migration window.
		// gateway_unversioned_handshakes_total is the instrument that matters;
		// this line only helps when someone is already looking at one connection.
		if cc.firstUnversionedNotice() {
			g.logger.Debug("client advertised no protocol version",
				"conn", cc.ID(), "ip", cc.RemoteIP(),
				"gateway_version", messages.WireProtocolVersion)
		}

	case messages.VersionRefused:
		latencyResult = metrics.LatencyProtocolVersionMismatch
		g.metrics.AuthResult("", false)
		g.metrics.ProtocolVersionRefused()
		g.logAuthFailure(cc, slog.LevelWarn, "", messages.ReasonProtocolVersionMismatch,
			messages.ProtocolVersionMismatchError(req.ProtocolVersion, g.minProtocolVersion))
		// SendAndClose, not Send: unlike a bad token, this is not retryable on
		// the same connection. Nothing the client can do without a new build
		// will change the answer, so holding the socket open would only let it
		// retry into the same refusal.
		g.sendAuthRefusalAndClose(cc, messages.ReasonProtocolVersionMismatch)
		return
	}

	claims, err := session.VerifyClientClaimsKeyring(req.Token, g.authKeys)
	if err != nil {
		latencyResult = metrics.LatencyInvalidToken
		g.metrics.AuthResult("", false)
		g.logAuthFailure(cc, slog.LevelWarn, "", "invalid_token", err)
		g.sendAuthError(cc, "invalid token")
		return
	}
	game := claims.Game()
	if !g.games.Allowed(game) {
		latencyResult = metrics.LatencyGameNotConfigured
		g.metrics.AuthResult("", false)
		g.logAuthFailure(cc, slog.LevelWarn, claims.UserID, "game_not_configured", nil, "game", game)
		g.sendAuthError(cc, "game not configured")
		return
	}
	userID := claims.UserID
	// The moderation check runs before ClaimGameSession: a banned user must get
	// no session, and must not evict a live login through the duplicate path.
	refusal, latency, moderationUnchecked := g.checkModeration(cc, game, userID)
	if refusal != "" {
		latencyResult = latency
		g.metrics.AuthResult(game, false)
		g.sendAuthRefusalAndClose(cc, refusal)
		return
	}
	// The character this login plays (ADR-31). Nakama checked ownership when it
	// minted the token; the gateway only carries the claim forward into the join
	// token. Empty = the account's default character (every pre-protocol-3 token).
	characterID := claims.CharacterID

	ctx := context.Background()

	oldToken := cc.SessionToken()
	token, existing, err := g.sessions.ClaimGameSession(ctx, game, userID)
	if err != nil {
		latencyResult = metrics.LatencySessionStore
		g.metrics.AuthResult(game, false)
		g.logAuthFailure(cc, slog.LevelError, userID, "session_store", err)
		g.sendAuthError(cc, "session creation failed")
		return
	}
	if existing != nil && (existing.OwnerToken != oldToken || oldToken == "" && g.findUserConn(game, userID) != cc) {
		if existing.CreatedAt == 0 && existing.GatewayID == "" && existing.OwnerToken == "" {
			g.logger.Warn("previous session record has no ownership metadata", "game", game, "user", userID)
		}
		if existing.GatewayID == g.sessions.GatewayID() {
			if old := g.findOwnedConn(game, userID, existing.OwnerToken); old != nil && old != cc {
				g.evictMatchedDuplicate(old, metrics.DuplicateKickLocal, existing.OwnerToken, "", existing.OwnerToken != "")
			}
		}
		g.publishSupersede(game, userID, *existing)
		g.logger.Info("duplicate login detected", "conn", cc.ID(), "game", game, "user", userID,
			"old_gateway", existing.GatewayID, "new_gateway", g.sessions.GatewayID())
	}

	// A socket may re-authenticate into another game or account. Retire its
	// previous tracking key before replacing the latched identity, otherwise a
	// later login to that old game could find and evict this game's socket.
	if previousUser := cc.UserID(); previousUser != "" {
		previousGame := cc.Game()
		if previousGame != game || previousUser != userID {
			g.untrackUser(previousGame, previousUser, cc)
		}
	}
	cc.setAuthenticatedGameAt(userID, characterID, game, start, token)
	if cc.duplicateEvicted.Load() {
		// A kick may have won against the socket's previous identity while
		// this claim was in flight. Do not leave an owner without a socket.
		if _, releaseErr := g.sessions.ReleaseGameSession(ctx, game, userID, token); releaseErr != nil {
			g.logger.Warn("release aborted session claim", "conn", cc.ID(), "user", userID, "err", releaseErr)
		}
		return
	}
	g.trackUser(game, userID, cc)

	// A kick can arrive before trackUser. Re-read after tracking so the loser
	// of simultaneous claims still evicts itself if that event found no socket.
	current, verifyErr := g.sessions.GetGameSession(ctx, game, userID)
	if verifyErr == nil && current.OwnerToken != token {
		g.metrics.AuthResult(game, false)
		g.evictDuplicate(cc, metrics.DuplicateKickSelfCheck)
		return
	}
	if verifyErr != nil {
		g.logger.Warn("verify session ownership, failing open", "conn", cc.ID(), "user", userID, "err", verifyErr)
	}
	if cc.duplicateEvicted.Load() {
		return
	}
	g.metrics.AuthResult(game, true)
	if moderationUnchecked {
		// Admitted fail-open: keep asking Nakama in the background, so a ban
		// this login slipped past is enforced once Nakama answers again.
		g.startModerationRecheck(cc, game, userID, token)
	}

	// Once per session: MsgAuth is sent once per connection, and a client that
	// re-authenticates on a live socket is the duplicate-login case above, which
	// is itself rare and separately logged.
	g.logger.Info("auth ok",
		"conn", cc.ID(), "game", game, "user", userID, "ip", cc.RemoteIP(),
		"dur_ms", time.Since(start).Milliseconds())

	// Auth succeeded: remove the unauthenticated read deadline so the
	// connection is no longer time-limited.
	if derr := cc.ClearReadDeadline(); derr != nil {
		g.logger.Debug("clear auth deadline", "user", userID, "err", derr)
	}

	resp, err := cc.Reply(messages.MsgAuthResp, messages.AuthResponse{
		OK:     true,
		UserID: userID,
		// The negotiated version, not ours: a protocol 2 client accepts only an
		// exact echo. See messages.NegotiatedProtocolVersion.
		ProtocolVersion: messages.NegotiatedProtocolVersion(req.ProtocolVersion),
	})
	if err != nil {
		g.logger.Error("marshal auth response", "err", err)
		return
	}
	cc.Send(resp)
}

// logAuthFailure reports a rejected login. The first failure on a connection is
// logged at the given level; every later one on the same connection drops to
// debug, because MsgAuth is client-driven and a socket looping bad tokens must
// not be able to drive log volume — the message limiter alone still permits 60
// frames a second. userID is "" when the token never verified,
// which is most of the time — the whole point is that we do not know who this is.
//
// The token itself is never an argument here, by construction.
func (g *Gateway) logAuthFailure(cc *ClientConn, level slog.Level, userID, reason string, err error, extra ...any) {
	attrs := []any{"conn", cc.ID(), "ip", cc.RemoteIP(), "reason", reason, "err", err}
	if userID != "" {
		attrs = append(attrs, "user", userID)
	}
	attrs = append(attrs, extra...)
	if !cc.firstAuthFailure() {
		level = slog.LevelDebug
	}
	g.logger.Log(context.Background(), level, "auth failed", attrs...)
}

// Machine-readable kick reasons. They travel in both MsgKick and the paired
// MsgDisconnect, so the two frames never disagree about why a client was
// evicted.
const (
	KickReasonDuplicateLogin = "duplicate_login"
	// KickReasonAccountBanned evicts a user after a moderation ban (ADR-37).
	KickReasonAccountBanned = "account_banned"
	// KickReasonModeratorKick evicts a user after a moderation kick (ADR-37).
	KickReasonModeratorKick = "moderator_kick"
)

// kickLocalUser finds a local connection for userID and evicts it with
// MsgKick(reason) followed by MsgDisconnect(reason), then closes it.
func (g *Gateway) kickLocalUser(game, userID string) {
	old := g.findUserConn(game, userID)
	if old == nil {
		return
	}
	g.evictDuplicate(old, metrics.DuplicateKickLocal)
}

// evictDuplicate accounts for a socket once even if a kick races a self-check.
func (g *Gateway) evictDuplicate(cc *ClientConn, path string) {
	g.evictMatchedDuplicate(cc, path, "", "", false)
}

func (g *Gateway) evictMatchedDuplicate(cc *ClientConn, path, token, jti string, match bool) {
	cc.mu.Lock()
	if cc.userID == "" || (match && ((token != "" && cc.sessionToken != token) ||
		(token == "" && (jti == "" || cc.joinTokenJTI != jti)))) || !cc.duplicateEvicted.CompareAndSwap(false, true) {
		cc.mu.Unlock()
		return
	}
	user, game := cc.userID, constants.GameOrDefault(cc.game)
	cc.mu.Unlock()
	g.metrics.DuplicateLoginKick(game, path)
	g.logger.Info("duplicate login kick", "conn", cc.ID(), "game", game, "user", user, "path", path)
	g.sendKickAndClose(cc, KickReasonDuplicateLogin)
	oldGame, oldUser := cc.ClearIdentityGame()
	g.untrackUser(oldGame, oldUser, cc)
}

// sendKickAndClose evicts a connection with two frames — MsgKick then
// MsgDisconnect, both carrying the same reason — and closes once they flush.
//
// Both are sent because they address different clients, not because the
// information differs. MsgKick is the typed eviction signal; MsgDisconnect is
// what every client built before MsgKick existed already acts on, and an old
// client silently ignores an unknown type 15. Sending only MsgKick would strand
// those clients on a socket that simply stops answering.
//
// Order matters and is part of the contract: a client that understands MsgKick
// reads the reason from it and MUST treat the MsgDisconnect that follows as the
// same eviction rather than a second event. Reversing the order would make a new
// client act on the weaker frame first. See gateway/docs/API.md.
//
// Both frames use NewEnvelope (JSON) rather than cc.Reply: this runs on the
// *evicting* connection's goroutine, and cc.enc may only be read from the
// evicted connection's own ReadLoop.
func (g *Gateway) sendKickAndClose(cc *ClientConn, reason string) {
	// Every eviction funnels through here, so this one line covers both the
	// local duplicate-login kick and one arriving from another gateway. Once
	// per evicted session by construction.
	g.logger.Info("client evicted", "conn", cc.ID(), "user", cc.UserID(), "reason", reason)

	kick, kickErr := messages.NewEnvelope(messages.MsgKick, messages.KickMessage{
		Reason: reason,
	})
	disc, discErr := messages.NewEnvelope(messages.MsgDisconnect, messages.DisconnectMessage{
		Reason: reason,
	})
	if kickErr != nil || discErr != nil {
		// Encoding a two-field struct cannot realistically fail, but a close
		// with no explanation still beats leaving the socket open.
		g.logger.Error("encode kick frames", "conn", cc.ID(), "user", cc.UserID(), "reason", reason,
			"kick_err", kickErr, "disconnect_err", discErr)
		cc.Close()
		return
	}
	cc.Send(kick)
	// SendAndClose on the *last* frame only: WriteLoop half-closes once the
	// queue drains, so both frames are on the wire before the FIN.
	cc.SendAndClose(disc)
}

func (g *Gateway) sendAuthError(cc *ClientConn, msg string) {
	resp, err := cc.Reply(messages.MsgAuthResp, messages.AuthResponse{
		OK:    false,
		Error: msg,
		// Echoed on every failure, not only a version refusal: a client that
		// cannot parse this frame's OTHER fields still learns which schema the
		// gateway speaks, which is the one thing that tells it whether the
		// failure is its credential or its build.
		ProtocolVersion: messages.WireProtocolVersion,
	})
	if err != nil {
		return
	}
	cc.Send(resp)
}

// sendAuthRefusalAndClose answers a version-refused client and hangs up.
//
// Send + Close would race: Close can RST the socket before the kernel has
// flushed the frame, and the client would see a bare disconnect instead of the
// named reason — which is precisely the failure this whole mechanism exists to
// remove. SendAndClose flushes first.
func (g *Gateway) sendAuthRefusalAndClose(cc *ClientConn, reason string) {
	resp, err := cc.Reply(messages.MsgAuthResp, messages.AuthResponse{
		OK:              false,
		Error:           reason,
		ProtocolVersion: messages.WireProtocolVersion,
	})
	if err != nil {
		cc.Close()
		return
	}
	cc.SendAndClose(resp)
}

// handleEnterWorld assigns a game server for the requested map and mints the
// join token the client presents to it.
//
// Logging note: result.JoinToken is deliberately absent from every line here.
// It is a bearer credential for the game server — logging one would let anyone
// with log access join as that player. The server id and address it names are
// logged instead, which is what an operator actually needs to follow a client
// to the next hop.
func (g *Gateway) handleEnterWorld(cc *ClientConn, env messages.Envelope) {
	start := time.Now()
	userID, state, game, token := cc.identitySession()
	if state != StateAuthenticated && state != StateInWorld {
		g.metrics.EnterWorldResult("", false)
		g.logger.Warn("enter world failed",
			"conn", cc.ID(), "ip", cc.RemoteIP(), "reason", "not_authenticated")
		g.sendEnterWorldError(cc, "not authenticated", metrics.LatencyNotAuthenticated)
		return
	}

	var req messages.EnterWorldRequest
	if err := env.UnmarshalPayload(&req); err != nil {
		g.metrics.EnterWorldResult(game, false)
		g.logger.Warn("enter world failed",
			"conn", cc.ID(), "user", userID, "reason", "malformed_request", "err", err)
		g.sendEnterWorldError(cc, "invalid enter world request", metrics.LatencyMalformedRequest)
		return
	}

	// The same field names a map or dungeon content. Validate before any
	// registry lookup, membership request or allocation can observe it.
	if !gameid.ValidMapID(req.MapID) {
		g.metrics.EnterWorldResult(game, false)
		g.logger.Warn("enter world failed",
			"conn", cc.ID(), "user", userID, "game", game, "reason", "invalid_map_id")
		g.sendEnterWorldError(cc, "invalid map id", metrics.LatencyInvalidMapID)
		return
	}
	joinKeys, ok := g.joinKeyrings.For(game)
	if !ok {
		g.metrics.EnterWorldResult(game, false)
		g.logger.Warn("enter world failed",
			"conn", cc.ID(), "user", userID, "game", game, "reason", "game_not_routable")
		g.sendEnterWorldError(cc, "game not routable", metrics.LatencyGameNotRoutable)
		return
	}

	// ADR-31: the character comes from the gateway token's `cid` claim, where
	// Nakama checked ownership — never from this request. A request that names
	// a character is only a consistency check against the token: a client that
	// selected one character and authenticated with a token for another (a
	// stale token after switching characters) is refused rather than silently
	// placed as the wrong character. Empty in the request means "whatever the
	// token says", which is every protocol 2 client.
	characterID := cc.CharacterID()
	if req.CharacterID != "" && req.CharacterID != characterID {
		g.metrics.EnterWorldResult(game, false)
		g.logger.Warn("enter world failed",
			"conn", cc.ID(), "user", userID, "reason", msgCharacterMismatch,
			"requested_character", req.CharacterID, "token_character", characterID)
		g.sendEnterWorldError(cc, msgCharacterMismatch, metrics.LatencyCharacterMismatch)
		return
	}

	// One deadline over the WHOLE assignment path. Each leg beneath it —
	// registry lookup retries, the Agones allocation call, the wait for the
	// allocated pod to self-register — carries its own timeout, and stacked
	// worst-case they exceed MaxHandlerBlockingWait, which means the heartbeat
	// would kill this connection mid-allocation (issue #235). The budget keeps
	// the block strictly inside the heartbeat window with margin for the
	// write-back below; on expiry the client gets the retryable "server is
	// starting, retry shortly" while the allocation leader carries on detached
	// (registry.allocateOnce), so a later retry finds the server ready.
	ctx, cancel := context.WithTimeout(context.Background(), g.enterWorldBudget)
	defer cancel()

	// One message, two things it can ask for (ADR-26 decision 1). A non-empty
	// party id means "an instance of this content for this party"; empty means
	// the map flow that has always existed. The branch is here rather than in a
	// second handler so both share this budget, this auth check and these error
	// paths -- two copies of them would drift.
	//
	// The client's SGL build (gateway DESIGN.md "SGL compatibility at
	// EnterWorld") travels into both paths: the registry prefers a compatible
	// server, and the final server is judged before any token is minted. Empty
	// fields are a legacy client, admitted unless --require-sgl-id is set.
	client := registry.ClientBuild{SglID: req.SglID, EngineContract: req.EngineContract}
	var result transfer.AssignResult
	var err error
	if req.PartyID != "" {
		result, err = g.assignDungeon(ctx, userID, characterID, game, req.PartyID, req.MapID, joinKeys, client)
	} else {
		result, err = transfer.AssignMapCharacterWithOptions(ctx, userID, characterID, game, req.MapID, g.registry, joinKeys, transfer.AssignOptions{
			Coordinator: g.allocationCoordinator, ReservationTTL: g.slotReservationTTL,
			Metrics: g.metrics, Logger: g.logger, Client: client,
		})
	}
	if cc.duplicateEvicted.Load() {
		return
	}
	if decision, refused := registry.CompatRefusal(err); refused {
		g.metrics.EnterWorldResult(game, false)
		g.metrics.SglCompat(string(decision.Outcome))
		g.logger.Warn("enter world refused: sgl compatibility",
			"conn", cc.ID(), "user", userID, "game", game, "map", req.MapID, "party", req.PartyID,
			"reason", decision.Reason,
			"client_sgl_id", registry.LogValue(client.SglID),
			"client_engine_contract", registry.LogValue(client.EngineContract),
			"server_id", decision.Server.ServerID,
			"server_sgl_id", decision.Server.SglID,
			"server_engine_contract", decision.Server.EngineContract,
			"dur_ms", time.Since(start).Milliseconds())
		g.sendEnterWorldRefusal(cc, decision)
		return
	}
	if err != nil {
		g.metrics.EnterWorldResult(game, false)
		g.logger.Error("enter world failed",
			"conn", cc.ID(), "user", userID, "game", game, "map", req.MapID, "party", req.PartyID,
			"reason", "no_assignment", "err", err,
			"dur_ms", time.Since(start).Milliseconds())
		g.sendEnterWorldError(cc, clientSafeAssignError(err), metrics.LatencyNoAssignment)
		return
	}
	// Update session with server and map association (task 2c). On its own
	// context, not the budget one: an assignment that resolved near the
	// deadline must still record where the client went.
	owned, uerr := g.sessions.UpdateOwnedGameSession(context.Background(), game, userID, token, func(sd *session.SessionData) {
		sd.ServerID = result.ServerID
		sd.MapID = req.MapID
		// The jti of the token minted above. This is what a later duplicate
		// login publishes in its supersede event, so the game server can kick
		// exactly the connection this assignment produced (kick.go). Updated
		// on every assignment — a map transfer re-enters this path, so the
		// session always names the CURRENT game-server connection's jti.
		sd.JoinTokenJTI = result.JTI
	})
	if uerr != nil {
		g.logger.Warn("update session server association",
			"user", userID, "server", result.ServerID, "map", req.MapID, "err", uerr)
	}
	if uerr == nil && !owned {
		g.evictDuplicate(cc, metrics.DuplicateKickOwnershipCheck)
		return
	}
	if cc.duplicateEvicted.Load() {
		return
	}
	g.metrics.EnterWorldResult(game, true)
	g.metrics.SglCompat(string(result.Compat.Outcome))
	if result.Compat.Outcome == registry.CompatMismatchWarned {
		// --sgl-mismatch=warn admitted a client refuse mode would have refused.
		// One line per admission so the rollout can see who it would lock out.
		g.logger.Warn("enter world admitted despite sgl mismatch (warn mode)",
			"conn", cc.ID(), "user", userID, "game", game, "map", req.MapID, "party", req.PartyID,
			"reason", result.Compat.Reason,
			"client_sgl_id", registry.LogValue(client.SglID),
			"client_engine_contract", registry.LogValue(client.EngineContract),
			"server_id", result.ServerID,
			"server_sgl_id", result.ServerSglID,
			"server_engine_contract", result.ServerEngineContract)
	}
	cc.SetInWorld()
	cc.SetJoinTokenJTI(result.JTI)
	// Report only assignments whose session association was not superseded.
	g.logger.Info("enter world assigned",
		"conn", cc.ID(), "user", userID, "game", game, "map", req.MapID, "party", req.PartyID,
		"server", result.ServerID, "server_addr", result.ServerAddr,
		"transport", result.Transport, "server_key", len(result.ServerPublicKey) > 0,
		"dur_ms", time.Since(start).Milliseconds())

	resp, err := cc.Reply(messages.MsgEnterWorldResp, messages.EnterWorldResponse{
		ServerAddr: result.ServerAddr,
		JoinToken:  result.JoinToken,
		Transport:  result.Transport,
		// ADR-25. Forwarded verbatim from the registry entry; the gateway never
		// generates, stores or validates this key, it only relays the one the pod
		// published. Empty when that pod predates ADR-25 — logged above as
		// server_key=false so an operator can see WHY a client that requires
		// identity refused, without having to read the registry by hand.
		ServerPublicKey: result.ServerPublicKey,
		// The assigned server's SGL build, echoed from its registry entry so a
		// client can show or log what it joined. Empty for a server that
		// publishes neither.
		ServerSglID:          result.ServerSglID,
		ServerEngineContract: result.ServerEngineContract,
	})
	if err != nil {
		g.logger.Error("marshal enter world response", "err", err)
		return
	}
	cc.Send(resp)
	g.observeSessionSetup(cc, metrics.LatencyOK)
}

// handleDisconnect processes an explicit client MsgDisconnect: destroy the
// session, then close the socket.
//
// It logs the session end itself rather than leaving it to handleConn's defer:
// cleanupSession clears the identity here, so by the time the defer runs the
// user is already gone and it can only emit the anonymous debug line.
func (g *Gateway) handleDisconnect(cc *ClientConn) {
	g.logger.Info("client disconnect", "conn", cc.ID(), "user", cc.UserID(), "ip", cc.RemoteIP())
	g.cleanupSession(cc)
	cc.CloseGracefully()
}

// Client-facing messages for EnterWorld failures.
const (
	msgNoServerAvailable = "no server available for map"
	// msgServerStarting is a retryable EnterWorld failure: a game server was
	// allocated for the map but has not finished booting and registering
	// itself. The client must be able to tell this apart from
	// msgNoServerAvailable ("this map is full" — do not retry) and retry
	// shortly instead. It names no internal detail. It is not the only
	// retryable failure — see msgFleetBusy, which is the other one and means
	// something different: there, no server was allocated at all.
	msgServerStarting = "server is starting, retry shortly"
	// msgUnknownMap is the terminal EnterWorld failure: no fleet or server in
	// this deployment hosts the requested map. It must not read like
	// msgServerStarting — a client that retries this one drives the very
	// allocation leak registry.rememberMismatch exists to bound — and it must not
	// read like msgNoServerAvailable either, which means "this map exists but is
	// full". It names no fleet, namespace or server id.
	msgUnknownMap = "map is not available"
	// msgNotInParty is terminal and is the client's own fault: they asked for an
	// instance of a party they are not in. It must not read like
	// msgServerStarting, because retrying cannot change the answer, and it must
	// not read like msgInternalError, because that is what an operator will
	// search the logs for when something is actually broken here.
	msgNotInParty = "not a member of that party"
	// msgUnknownParty is the other client-fault case and is kept separate from
	// the one above on purpose: "the party is gone" and "you are not in it" send
	// a player to different places in a UI, and collapsing them would make a
	// disbanded party look like a permissions bug.
	msgUnknownParty = "party does not exist"
	// msgFleetBusy is the second retryable EnterWorld failure: the map has no
	// live server and the allocation API answered `UnAllocated` — every
	// GameServer in the fleet is taken and none is Ready at this instant
	// (registry.ErrNoCapacity). It is deliberately NOT msgNoServerAvailable:
	// that one means "this map exists and is full", a stable condition ADR-2
	// forbids growing out of, whereas this one routinely clears in seconds as
	// the Fleet controller brings a replacement pod to Ready (measured 5.38s on
	// k3d, ADR-18). It is also not msgServerStarting: nothing was allocated
	// here, so there is no booting server of the client's to wait for.
	//
	// Retrying this one is safe in the way retrying the others is not. An
	// `UnAllocated` answer is a decoded 2xx body stating that no GameServer was
	// handed out, so a retry costs one allocation POST and leaks no pod — and
	// the retry that finally succeeds usually costs not even that: pods
	// self-register at startup before any allocation (ADR-18), so once the
	// replacement is Ready the next EnterWorld resolves it straight from the
	// registry with no allocator call at all. It names no fleet or namespace.
	msgFleetBusy = "all servers busy, retry shortly"
	// msgCharacterMismatch is terminal: EnterWorldRequest.character_id names a
	// character other than the one the gateway token's `cid` claim carries
	// (ADR-31). The client must fetch a new gateway token for the character it
	// selected (gateway_token with character_id) and re-authenticate; retrying
	// on this connection cannot change the answer. A machine-readable token
	// rather than a sentence, so a client can branch on it.
	msgCharacterMismatch = "character_mismatch"
	// msgServerTransport: the selected game server does not advertise the KCP
	// gameplay transport (a stale or misconfigured deployment). Terminal.
	msgServerTransport = "server_transport_unsupported"
	msgNotImplemented  = "not implemented"
	msgInternalError   = "internal error"
)

func clientSafeAssignError(err error) string {
	// An SGL compatibility refusal is checked first: it is terminal (the client
	// must update, not retry) and its reason is already a client-facing token.
	if decision, ok := registry.CompatRefusal(err); ok {
		return decision.Reason
	}
	switch {
	// ErrServerStarting is checked first: it is the more specific condition and
	// must not be flattened into the do-not-retry message.
	case errors.Is(err, registry.ErrServerStarting):
		return msgServerStarting
	// A map the deployment cannot serve is terminal for this client: retrying
	// cannot make a fleet host a different map, and every retry allocates.
	case errors.Is(err, registry.ErrFleetMapMismatch):
		return msgUnknownMap
	// A momentarily exhausted fleet is checked before ErrNoServerAvailable and
	// must stay ahead of it: allocateAndWait wraps both sentinels into one error
	// (`"%w %s: allocate: %w"`), so the broader capacity sentinel would swallow
	// this one and report a self-correcting condition as terminal. Narrow on
	// purpose — only ErrNoCapacity, which proves nothing was allocated. Any
	// other allocator failure (transport error, non-2xx, undecodable body) may
	// have allocated a pod whose response was lost, and telling a client to
	// retry that is exactly how un-reclaimable pods pile up.
	case errors.Is(err, registry.ErrNoCapacity):
		return msgFleetBusy
	case errors.Is(err, registry.ErrNoServerAvailable), errors.Is(err, registry.ErrOutOfScope):
		return msgNoServerAvailable
	// The two party failures are the client's own fault and terminal. They are
	// checked before the generic cases so a membership refusal is never reported
	// as an internal error -- which would send an operator hunting a fault that
	// is not there, and a player retrying something that cannot succeed.
	// A server advertising a non-gameplay transport is a deployment fault, and
	// retrying lands on the same entry until an operator fixes it. Named, so the
	// client log says what is wrong instead of "internal error".
	case errors.Is(err, transfer.ErrServerTransport):
		return msgServerTransport
	case errors.Is(err, transfer.ErrNotAPartyMember):
		return msgNotInParty
	case errors.Is(err, transfer.ErrPartyUnknown):
		return msgUnknownParty
	case gameerrors.Is(err, gameerrors.ErrNotImplemented):
		return msgNotImplemented
	default:
		return msgInternalError
	}
}

// assignDungeon resolves a dungeon entry, or explains why it cannot.
//
// The dependencies are assembled here rather than held on Gateway because two
// of them are optional in a way the map path's are not: a deployment with no
// dungeon fleet and no Nakama URL is a valid deployment today, and it must fail
// a dungeon request legibly rather than panic on a nil field. That is the same
// posture the allocator already takes for an unconfigured dungeon fleet.
func (g *Gateway) assignDungeon(ctx context.Context, userID, characterID, game, partyID, contentID string, joinKeys sharedjwt.Keyring, client registry.ClientBuild) (transfer.AssignResult, error) {
	if g.dungeonIndex == nil || g.partyMembers == nil {
		return transfer.AssignResult{}, fmt.Errorf("assign dungeon: %w",
			gameerrors.New(gameerrors.ErrNotImplemented,
				"dungeons are not configured on this deployment (NAKAMA_URL and a dungeon fleet are required)"))
	}

	return transfer.AssignDungeon(ctx, userID, partyID, contentID, transfer.DungeonDeps{
		Registry:    g.registry,
		Index:       g.dungeonIndex,
		Party:       g.partyMembers,
		GameID:      game,
		JoinKeys:    joinKeys,
		CharacterID: characterID,
		Client:      client,
	})
}

func (g *Gateway) handlePing(cc *ClientConn, env messages.Envelope) {
	var req messages.PingMessage
	if err := env.UnmarshalPayload(&req); err != nil {
		return
	}
	resp, err := cc.Reply(messages.MsgPong, messages.PongMessage{
		Timestamp:  req.Timestamp,
		ServerTime: time.Now().UnixMilli(),
	})
	if err != nil {
		return
	}
	cc.Send(resp)
}

func (g *Gateway) sendEnterWorldError(cc *ClientConn, msg, result string) {
	resp, err := cc.Reply(messages.MsgEnterWorldResp, messages.EnterWorldResponse{
		Error: msg,
	})
	if err != nil {
		return
	}
	cc.Send(resp)
	g.observeSessionSetup(cc, result)
}

// sendEnterWorldRefusal answers an EnterWorld refused by the SGL compatibility
// check. Error is the machine-readable reason (sgl_version_mismatch or
// engine_contract_mismatch, both terminal); ServerSglID and ServerEngineContract
// are the best candidate's values, so the client can tell the player which
// build the world runs.
func (g *Gateway) sendEnterWorldRefusal(cc *ClientConn, decision registry.CompatDecision) {
	resp, err := cc.Reply(messages.MsgEnterWorldResp, messages.EnterWorldResponse{
		Error:                decision.Reason,
		ServerSglID:          decision.Server.SglID,
		ServerEngineContract: decision.Server.EngineContract,
	})
	if err != nil {
		return
	}
	cc.Send(resp)
	g.observeSessionSetup(cc, metrics.LatencySglMismatch)
}

func (g *Gateway) observeSessionSetup(cc *ClientConn, result string) {
	if start := cc.takeSessionSetupStart(); !start.IsZero() {
		g.metrics.ObserveSessionSetupDuration(result, time.Since(start))
	}
}
