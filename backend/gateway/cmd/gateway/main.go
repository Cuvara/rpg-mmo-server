package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/duycuong/rpg-mmo/gateway/events"
	"github.com/duycuong/rpg-mmo/gateway/metrics"
	"github.com/duycuong/rpg-mmo/gateway/moderation"
	"github.com/duycuong/rpg-mmo/gateway/registry"
	"github.com/duycuong/rpg-mmo/gateway/server"
	"github.com/duycuong/rpg-mmo/gateway/session"
	"github.com/duycuong/rpg-mmo/gateway/transfer"
	"github.com/duycuong/rpg-mmo/shared/config"
	"github.com/duycuong/rpg-mmo/shared/constants"
	sharedjwt "github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/logger"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage"
	"github.com/duycuong/rpg-mmo/shared/storage/redisstore"
	"github.com/duycuong/rpg-mmo/shared/transport"
)

// Backend selects which storage implementations the gateway runs against.
const (
	backendMemory = "memory"
	backendRedis  = "redis"

	// streamLossSampleInterval is how often main samples the event stream's
	// consumer-group recovery count into the Prometheus counter. Group loss is
	// a rare, operator-visible event, so a coarse interval is plenty.
	streamLossSampleInterval = 10 * time.Second

	// Compose has no readiness traffic, so Redis health needs its own sampler.
	redisProbeInterval = 15 * time.Second
)

// Allocator modes: how the gateway reacts to a map no live server serves.
const (
	allocatorNone   = "none"
	allocatorAgones = "agones"
)

func main() {
	tenantScope := flag.String("tenant-scope", os.Getenv(registry.EnvTenantScope), "Comma-separated game ids this gateway may allocate for (overrides GATEWAY_TENANT_SCOPE; empty is unscoped)")
	addr := flag.String("addr", "", "Listen address (overrides GATEWAY_ADDR)")
	backend := flag.String("backend", "", "Store backend: memory or redis (default: redis when REDIS_ADDR is set, else memory)")
	instanceID := flag.String("instance-id", "", "Gateway instance id, used as the event-stream consumer name (default: hostname)")
	allocatorMode := flag.String("allocator", "", "Game server allocator: none or agones (overrides ALLOCATOR; default none)")
	allocNamespace := flag.String("allocator-namespace", "", "Kubernetes namespace holding the Agones fleets (overrides ALLOCATOR_NAMESPACE)")
	allocFleetMap := flag.String("allocator-fleet-map", "", "Agones Fleet for map servers (overrides ALLOCATOR_FLEET_MAP)")
	nakamaURL := flag.String("nakama-url", "", "Base URL of Nakama (overrides NAKAMA_URL), used for two server-to-server calls with NAKAMA_HTTP_KEY: party membership (party_get) or matchmaker match membership (match_get, a party_id of the form m:<match id>) before allocating a dungeon instance, and moderation (a ban check at MsgAuth plus a poll of the ban/kick feed, ADR-37). Unset = dungeons are unavailable and moderation is disabled; map play is unaffected. Auth tokens are still verified locally (ADR-3); the ban check is the one Nakama call on the login path, bounded by GATEWAY_MODERATION_TIMEOUT and governed by GATEWAY_MODERATION_FAIL")
	allocFleetDungeon := flag.String("allocator-fleet-dungeon", "", "Agones Fleet for dungeon servers (overrides ALLOCATOR_FLEET_DUNGEON). No default: no dungeon fleet is deployed yet, and unset makes a dungeon allocation fail immediately and legibly")
	metricsAddr := flag.String("metrics-addr", "", "Prometheus metrics listen address, e.g. :9102 (overrides METRICS_ADDR; \"off\" or an empty METRICS_ADDR disables it)")
	allocWaitTimeout := flag.Duration("allocation-wait-timeout", 0, "How long to wait for a freshly allocated game server to register itself before failing the join as retryable (overrides ALLOCATION_WAIT_TIMEOUT; default 15s). The wait blocks the client connection's read loop, which is also what records its MsgPong, so a value above 20s (pongTimeout-pingInterval) would let the heartbeat disconnect the client mid-allocation; the gateway refuses to start above it")
	allocPollInterval := flag.Duration("allocation-poll-interval", 0, "How often to re-check the registry while waiting for an allocated game server (overrides ALLOCATION_POLL_INTERVAL; default 250ms)")
	allocMismatchTTL := flag.Duration("allocation-mismatch-ttl", 0, "How long to refuse further allocations for a map after an allocated server turned out to serve a different map (overrides ALLOCATION_MISMATCH_TTL; default 60s, negative disables). Agones cannot un-allocate, so without this a client retrying an unservable map drains the fleet one GameServer per attempt")
	slotReservationTTL := flag.Duration("slot-reservation-ttl", constants.JoinTokenTTL, "Pending map slot reservation lifetime on Redis (must be positive and no greater than the 30s join-token lifetime)")
	allocKubeconfig := flag.String("allocator-kubeconfig", "", "Kubeconfig path for the allocator (default: in-cluster config, then $KUBECONFIG, then ~/.kube/config)")
	tlsCert := flag.String("tls-cert", "", "PEM certificate making the gateway terminate TLS itself (overrides GATEWAY_TLS_CERT). Requires --tls-key. Unset = plaintext, which is the default. Covers the client<->gateway hop only: the client<->Nakama meta hop mints the auth token and is separate (ADR-23)")
	tlsKey := flag.String("tls-key", "", "PEM private key for --tls-cert (overrides GATEWAY_TLS_KEY). Setting exactly one of the two is a startup error, not a fallback to plaintext")
	joinTokenSecret := flag.String("join-token-secret", "", "HS256 secret (comma-separated list to rotate) for gateway->gameserver join tokens (overrides JOIN_TOKEN_SECRET; REQUIRED)")
	connRate := flag.Float64("conn-rate-per-min", -1, "Max accepted connections per minute per source IP (overrides GATEWAY_CONN_RATE_PER_MIN; 0 disables)")
	msgRate := flag.Float64("msg-rate-per-sec", -1, "Max inbound messages per second per connection (overrides GATEWAY_MSG_RATE_PER_SEC; 0 disables)")
	minProtoVersion := flag.Uint("min-protocol-version", 0, "Lowest wire protocol version a client may advertise on MsgAuth (default 0, which also admits clients advertising nothing). Set to 1 once every client advertises: an unversioned client is then refused with reason \"protocol_version_mismatch\" instead of being admitted on trust. Watch gateway_unversioned_handshakes_total go flat at zero before flipping it -- flipping while it still moves locks out real players")
	requireSglID := flag.Bool("require-sgl-id", false, "Refuse an EnterWorld whose client sends no SGL id or engine contract, with reason \"sgl_version_mismatch\" / \"engine_contract_mismatch\" (overrides GATEWAY_REQUIRE_SGL_ID; default false, which admits legacy clients). Watch gateway_sgl_compat_total{outcome=\"not_checked\"} go flat before turning it on")
	sglMismatch := flag.String("sgl-mismatch", "", "What an SGL id or engine contract mismatch does at EnterWorld: refuse or warn (overrides GATEWAY_SGL_MISMATCH; default refuse). warn admits the client and logs and counts the mismatch, for a rollout")
	flag.Parse()
	requireSglIDSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "require-sgl-id" {
			requireSglIDSet = true
		}
	})

	cfg, cfgErr := config.LoadWithError()
	if cfgErr != nil {
		// The error names only variable names and file paths, never secret
		// contents. Logger configuration itself may be invalid, so report this
		// startup failure directly to stderr before constructing the logger.
		fmt.Fprintln(os.Stderr, "invalid secret configuration:", cfgErr)
		os.Exit(1)
	}
	log := logger.New(cfg.LogLevel)
	if err := validateSlotReservationTTL(*slotReservationTTL); err != nil {
		log.Error("invalid slot reservation TTL", "err", err)
		os.Exit(1)
	}

	games, gamesErr := session.ParseGames(os.Getenv(session.EnvGames))
	if gamesErr != nil {
		log.Error("invalid games configuration", "err", gamesErr)
		os.Exit(1)
	}
	log.Info("configured games", "games", games.IDs())
	scope, scopeErr := checkTenantScope(*tenantScope, games)
	if scopeErr != nil {
		log.Error("invalid tenant scope configuration", "err", scopeErr)
		os.Exit(1)
	}
	log.Info("tenant scope", "configured", scope.Configured(), "games", scope.IDs())
	compatPolicy, compatErr := resolveCompatPolicy(sglCompatFlags{
		requireSet: requireSglIDSet, require: *requireSglID, mismatch: *sglMismatch,
	}, os.Getenv)
	if compatErr != nil {
		log.Error("invalid sgl compatibility configuration", "err", compatErr)
		os.Exit(1)
	}
	log.Info("sgl compatibility policy",
		"require_sgl_id", compatPolicy.RequireSglID, "sgl_mismatch", string(compatPolicy.Mode))

	listenAddr := cfg.GatewayAddr
	if *addr != "" {
		listenAddr = *addr
	}

	if err := checkRemovedTransportSettings(os.Getenv, log); err != nil {
		log.Error("invalid transport configuration", "err", err)
		os.Exit(1)
	}

	// Moderation tuning (ADR-37). Parsed up front and fatal when invalid: a
	// mistyped fail policy would silently select the opposite posture.
	modSettings, modErr := parseModerationSettings(os.Getenv)
	if modErr != nil {
		log.Error("invalid moderation configuration", "err", modErr)
		os.Exit(1)
	}

	// --- Security configuration -------------------------------------------
	//
	// Security inputs, each with an explicit "insecure default" that is legal
	// for local dev and loudly logged so nobody ships it:
	//   JWT_SECRET         — Nakama-issued client auth token.
	//   JOIN_TOKEN_SECRET  — gateway-issued join token. REQUIRED (fatal if unset).
	//   JOIN_TOKEN_SECRET_<GAME> — a non-default game's join token. Missing or
	//                      unparseable warns and that game's EnterWorld is refused.
	//   No key may appear in JWT_SECRET and any join keyring, or in the join
	//   keyrings of two games: FATAL (MG-02, checkKeyringSeparation).
	//   GATEWAY_TLS_CERT/_KEY — TLS on this listener (ADR-23). Both empty =
	//                      plaintext, the default; exactly one set is FATAL.
	// GATEWAY_TLS_CERT / GATEWAY_TLS_KEY — the
	// only one that is authenticated (ADR-23). Unset is plaintext and is the
	// default; a bad or half-set pair is FATAL rather than a fall back, because
	// falling back hands an operator the plaintext listener they were trying to
	// remove while their configuration says they removed it.
	tlsCertPath, tlsKeyPath := cfg.GatewayTLSCert, cfg.GatewayTLSKey
	if *tlsCert != "" {
		tlsCertPath = *tlsCert
	}
	if *tlsKey != "" {
		tlsKeyPath = *tlsKey
	}
	tlsConf, terr := server.LoadTLSConfig(tlsCertPath, tlsKeyPath)
	if terr != nil {
		log.Error("invalid gateway TLS configuration", "err", terr)
		os.Exit(1)
	}

	joinSecret := cfg.JoinTokenSecret
	if *joinTokenSecret != "" {
		joinSecret = *joinTokenSecret
	}
	if joinSecret == "" {
		log.Error("JOIN_TOKEN_SECRET is required but not set -- refusing to start. " +
			"Set JOIN_TOKEN_SECRET to a dedicated secret (and the matching value on every game server). " +
			"Do NOT reuse JWT_SECRET: a compromised game-server pod must not be able to forge auth tokens.")
		os.Exit(1)
	}
	// Every join keyring the gateway will sign with, in games.IDs() order, for
	// the key-separation check below. The default game's keyring is always
	// present: WithJoinTokenSecret installs it whether or not GAMES lists it.
	defaultJoinSetting := "JOIN_TOKEN_SECRET"
	if *joinTokenSecret != "" {
		defaultJoinSetting = "--join-token-secret"
	}
	defaultJoin := gameKeyring{Game: constants.DefaultGameID, Setting: defaultJoinSetting, Spec: joinSecret}
	var joinKeyrings []gameKeyring
	if !games.Allowed(constants.DefaultGameID) {
		joinKeyrings = append(joinKeyrings, defaultJoin)
	}
	var gameJoinOptions []server.Option
	for _, game := range games.IDs() {
		if game == constants.DefaultGameID {
			joinKeyrings = append(joinKeyrings, defaultJoin)
			continue
		}
		envName := "JOIN_TOKEN_SECRET_" + strings.ToUpper(game)
		secret, secretErr := config.LookupSecret(envName)
		if secretErr != nil {
			log.Error("invalid game join-token secret configuration", "game", game, "setting", envName, "err", secretErr)
			os.Exit(1)
		}
		// Parse exactly as WithGameJoinTokenSecret does, so a setting it would
		// drop (blank, or separators only such as ",,") warns here instead of
		// vanishing. The error is not logged: it quotes the setting's value.
		if _, perr := sharedjwt.ParseKeyring(secret); perr != nil {
			log.Warn("game join-token secret is missing or unparseable; EnterWorld for this game is refused",
				"game", game, "setting", envName)
			continue
		}
		joinKeyrings = append(joinKeyrings, gameKeyring{Game: game, Setting: envName, Spec: secret})
		gameJoinOptions = append(gameJoinOptions, server.WithGameJoinTokenSecret(game, secret))
	}
	// MG-02: no key may be both an auth key and a join key, or a join key of
	// two games. Each key is compared on its own (a rotation entry counts), and
	// the gateway refuses to start rather than warn: a game-server pod holding
	// an auth key can mint auth tokens for any user and any game. This runs
	// before the metrics listener and any backend wiring. The error names
	// settings and games only, never a key.
	if err := checkKeyringSeparation(cfg.JWTSecret, joinKeyrings); err != nil {
		log.Error("refusing to start: a key is shared across keyrings; give JWT_SECRET and every game's join-token secret their own keys",
			"err", err)
		os.Exit(1)
	}
	if cfg.JWTSecret == "dev-secret-change-me" {
		log.Warn("JWT_SECRET is the built-in development default -- anyone can forge auth tokens. Set JWT_SECRET before exposing this gateway.")
	}

	// Rate limits: flags win, then env (via config), then the built-in
	// defaults. A negative flag means "unset"; 0 explicitly disables a limiter.
	connRatePerMin := cfg.GatewayConnRatePerMin
	if *connRate >= 0 {
		connRatePerMin = *connRate
	}
	msgRatePerSec := cfg.GatewayMsgRatePerSec
	if *msgRate >= 0 {
		msgRatePerSec = *msgRate
	}
	connBurst := cfg.GatewayConnBurst
	if connBurst < 1 {
		connBurst = 1
	}
	msgBurst := cfg.GatewayMsgBurst
	if msgBurst < 1 {
		msgBurst = 1
	}

	// Metrics listener: separate port from the realtime listener, started before
	// anything else so a crash-looping gateway is still scrapeable/probeable.
	met, promReg := metrics.NewDefault()
	met.SetGames(games.IDs())
	// Readiness checks are registered below once the backend is known — the
	// metrics listener starts first on purpose, so probes work even if backend
	// wiring fails.
	ready := metrics.NewReadiness()
	metricsSrv, err := metrics.ServeWithChecks(resolveMetricsAddr(*metricsAddr), promReg, ready, log)
	if err != nil {
		log.Error("metrics listener failed", "err", err)
		os.Exit(1)
	}

	mode, err := resolveBackend(*backend)
	if err != nil {
		log.Error("invalid backend", "err", err)
		os.Exit(1)
	}

	// Bound background probes from backend wiring through graceful shutdown.
	rootCtx, stopRoot := context.WithCancel(context.Background())
	defer stopRoot()
	var (
		redisProbeDone        <-chan struct{}
		sessionStore          storage.SessionStore
		serverRegistry        storage.ServerRegistry
		eventStream           storage.EventStream
		allocationCoordinator storage.AllocationCoordinator
		closers               []func() error
		// redisStream is non-nil only on the Redis backend; it exposes the
		// consumer-group recovery counter that feeds
		// gateway_stream_group_loss_total.
		redisStream *redisstore.EventStream
		// dungeonIndex is non-nil only on the Redis backend. Redis-only on
		// purpose: the party -> instance mapping is cross-process state by
		// definition -- four party members may arrive at four gateway
		// processes, and an in-process index would give each of them its own
		// dungeon. A nil index means "dungeons off", which server.WithDungeons
		// treats as a supported state rather than an error.
		dungeonIndex storage.DungeonIndex
	)

	switch mode {
	case backendRedis:
		consumer := *instanceID
		if consumer == "" {
			consumer, _ = os.Hostname()
		}
		if consumer == "" {
			consumer = "gateway"
		}
		// One shared client/pool for all three Redis-backed stores.
		client := redisstore.NewRedisClient(cfg.RedisAddr, cfg.RedisPassword)
		sess := redisstore.NewSessionStoreWithClient(client)
		reg := redisstore.NewServerRegistryWithClient(client, 0)
		allocationCoordinator = redisstore.NewAllocationCoordinatorWithClient(client)
		stream := redisstore.NewEventStreamWithClient(client, "gateway", consumer)
		stream.SetLogger(log)
		sessionStore, serverRegistry, eventStream = sess, reg, stream
		// The party -> instance index shares the one pool above. Redis-only on
		// purpose: it is cross-process state by definition -- four party members
		// may arrive at four gateway processes, and an in-process index would
		// give each of them its own dungeon.
		dungeonIndex = redisstore.NewDungeonIndexWithClient(client)
		closers = append(closers, stream.Close, client.Close)

		// Redis is a real dependency of login and map assignment, so it gates
		// readiness (not liveness — see metrics.HandlerWithChecks). Both HTTP
		// readiness and the periodic sampler use the same bounded PING check.
		checkRedis := func(ctx context.Context) error {
			return redisstore.Ping(ctx, client, redisstore.DefaultDialTimeout)
		}
		ready.Register("redis", func(ctx context.Context) error {
			err := checkRedis(ctx)
			met.SetRedisUp(err == nil)
			return err
		})
		probeDone := make(chan struct{})
		redisProbeDone = probeDone
		go func() {
			defer close(probeDone)
			var sampled, wasUp bool
			metrics.RunProbe(rootCtx, redisProbeInterval, redisstore.DefaultDialTimeout, checkRedis, func(err error) {
				up := err == nil
				met.SetRedisUp(up)
				if sampled && up != wasUp {
					if up {
						log.Info("redis dependency recovered")
					} else {
						log.Warn("redis dependency unreachable", "err", err)
					}
				}
				sampled, wasUp = true, up
			})
		}()
		redisStream = stream
		log.Info("using redis backend", "addr", cfg.RedisAddr, "consumer", consumer)
	default:
		sessionStore = storage.NewMemorySessionStore()
		serverRegistry = storage.NewMemoryServerRegistry()
		eventStream = storage.NewMemoryEventStream()
		closers = append(closers, eventStream.Close)
		log.Info("using in-memory backend (single process)")
	}

	// The gateway_id labels every session this instance creates, enabling
	// cross-gateway duplicate-login coordination.
	gatewayID := *instanceID
	if gatewayID == "" {
		gatewayID, _ = os.Hostname()
	}
	if gatewayID == "" {
		gatewayID = "gateway"
	}
	sessions := session.NewSessionManager(sessionStore, gatewayID)

	// Allocator: with --allocator=agones the registry asks the Agones allocation
	// API for a GameServer whenever no live server can serve a map. Without it
	// an unserved map is simply an error (the pre-Agones behaviour).
	//
	// alloc stays nil unless Agones is configured; regOpts collects the
	// allocation-tuning options. Both are consumed by the single wireRegistry
	// call below, which is the only place this binary builds a RegistryService.
	var (
		alloc   registry.Allocator
		regOpts = []registry.Option{registry.WithCoordinator(allocationCoordinator), registry.WithScope(scope), registry.WithCompatPolicy(compatPolicy)}
	)
	allocMode, err := resolveAllocator(*allocatorMode)
	if err != nil {
		log.Error("invalid allocator", "err", err)
		os.Exit(1)
	}
	if allocMode == allocatorAgones {
		agonesCfg := registry.AgonesConfig{
			Namespace: firstNonEmpty(*allocNamespace, os.Getenv("ALLOCATOR_NAMESPACE"), registry.DefaultNamespace),
			FleetMap:  firstNonEmpty(*allocFleetMap, os.Getenv("ALLOCATOR_FLEET_MAP"), registry.DefaultFleetMap),
			// No default fleet: dungeon allocation is unconfigured until a
			// dungeon fleet exists (ADR-14 stage 6).
			FleetDungeon: firstNonEmpty(*allocFleetDungeon, os.Getenv("ALLOCATOR_FLEET_DUNGEON")),
			Kubeconfig:   firstNonEmpty(*allocKubeconfig, os.Getenv("ALLOCATOR_KUBECONFIG")),
		}
		agonesCfg.Games = make(map[string]registry.GameFleets)
		for _, game := range games.IDs() {
			if game == constants.DefaultGameID {
				continue
			}
			agonesCfg.Games[game] = registry.GameFleets{
				Map:       os.Getenv(registry.FleetEnvName(registry.KindMap, game)),
				Dungeon:   os.Getenv(registry.FleetEnvName(registry.KindDungeon, game)),
				Namespace: os.Getenv("ALLOCATOR_NAMESPACE_" + strings.ToUpper(game)),
			}
		}
		// An allocated pod is not dialable the moment the allocation API
		// answers: it still has to boot, bind, report Ready and self-register.
		// The registry waits for its own entry before a join token is minted,
		// bounded by these two knobs (flag wins, then env, then default).
		waitTimeout := resolveDuration(*allocWaitTimeout, "ALLOCATION_WAIT_TIMEOUT", registry.DefaultAllocationWaitTimeout, log)
		pollInterval := resolveDuration(*allocPollInterval, "ALLOCATION_POLL_INTERVAL", registry.DefaultAllocationPollInterval, log)
		// Fail fast on a wait that could never resolve inline. handleEnterWorld
		// now runs under server.EnterWorldBudget (issue #235), so a large wait
		// no longer starves the heartbeat — the handler answers the retryable
		// "server is starting" at the budget while the allocation runs on
		// detached. But a wait above MaxHandlerBlockingWait remains a
		// misconfiguration worth refusing: it guarantees every cold-map join
		// takes at least one retry, and the value was chosen against a ceiling
		// that no longer applies. Same fail-fast precedent as a missing
		// JOIN_TOKEN_SECRET.
		if waitTimeout > server.MaxHandlerBlockingWait {
			log.Error("allocation wait would starve the client heartbeat; refusing to start",
				"allocation_wait_timeout", waitTimeout,
				"max_handler_blocking_wait", server.MaxHandlerBlockingWait,
				"why", "EnterWorld blocks the connection's read loop for the wait, "+
					"and that loop is what records MsgPong; a wait this long lets the "+
					"heartbeat time out and disconnect the client mid-allocation",
				"fix", "lower --allocation-wait-timeout / ALLOCATION_WAIT_TIMEOUT")
			os.Exit(1)
		}
		agonesAlloc, aerr := registry.NewAgonesAllocator(agonesCfg)
		if aerr != nil {
			log.Error("agones allocator init failed", "err", aerr)
			os.Exit(1)
		}
		mismatchTTL := resolveMismatchTTL(*allocMismatchTTL, log)
		alloc = agonesAlloc
		regOpts = append(regOpts,
			registry.WithAllocationWait(waitTimeout, pollInterval),
			registry.WithMapMismatchTTL(mismatchTTL))
		log.Info("agones allocator enabled",
			"allocation_mismatch_ttl", mismatchTTL,
			"namespace", agonesCfg.Namespace,
			"fleet_map", agonesCfg.FleetMap,
			"fleet_dungeon", firstNonEmpty(agonesCfg.FleetDungeon, "(unconfigured)"),
			"allocation_wait_timeout", waitTimeout,
			"allocation_poll_interval", pollInterval,
		)
	} else {
		log.Info("allocator disabled (unserved maps return an error)")
	}

	// Registry + liveness watcher. rootCtx bounds every background loop this
	// binary owns; the shutdown handler below cancels it.
	reg, watcher := wireRegistry(rootCtx, serverRegistry, eventStreamPublisher{stream: eventStream}, met, log, alloc, regOpts...)

	// The stream owns the recovery count (it lives in shared/, which must not
	// import the gateway's metrics package), so main samples it into the
	// counter. Sampling a monotonic count and adding the delta keeps the
	// Prometheus counter monotonic too.
	if redisStream != nil {
		go func() {
			ticker := time.NewTicker(streamLossSampleInterval)
			defer ticker.Stop()
			var reported int64
			for range ticker.C {
				if cur := redisStream.GroupLosses(); cur > reported {
					met.StreamGroupLost(cur - reported)
					reported = cur
				}
			}
		}()
	}

	// The relay's sink is the gateway and the gateway owns the relay, so the sink
	// is a closure: it only fires after Run starts the relay, when gw is set.
	var gw *server.Gateway
	relay := events.NewRelay(eventStream, events.DefaultStream,
		events.SinkFunc(func(ev storage.Event) { gw.OnEvent(ev) }), log)
	// The kick consumer subscribes to the same event stream the gateway
	// publishes gateway_kick events on. Different logical stream name
	// (constants.GatewayKickStream vs constants.KickEventStream), same
	// backend. On Redis these are different stream keys on the same client;
	// on the memory backend MemoryEventStream dispatches by stream name.
	kickConsumer := server.NewKickConsumer(
		eventStream, gatewayID,
		func(game, userID, jti, sessionToken string) {
			gw.FindAndCloseConnection(game, userID, jti, sessionToken)
		},
		log,
	)

	// Party membership is asked over Nakama's server-to-server HTTP key -- the
	// same internal channel the game server uses for rewards (ADR-24). It is
	// consulted once per dungeon entry and never on the login or gameplay path.
	//
	// The same URL, key and pin also serve moderation (ADR-37): the ban check at
	// MsgAuth and the ban/kick feed poller. Both are off when either is unset.
	var (
		partyMembers transfer.PartyMembership
		modClient    *moderation.Client
	)
	if nURL := firstNonEmpty(*nakamaURL, os.Getenv("NAKAMA_URL")); nURL != "" {
		nKey, nKeyErr := config.LookupSecret("NAKAMA_HTTP_KEY")
		if nKeyErr != nil {
			log.Error("invalid Nakama HTTP key configuration", "err", nKeyErr)
			os.Exit(1)
		}
		if nKey == "" {
			// Refusing here rather than defaulting: Nakama's published default
			// key reaches the server-only RPCs, and ADR-24 records that every
			// deployed compose environment once ran it unknowingly.
			log.Warn("NAKAMA_URL is set but NAKAMA_HTTP_KEY is empty; dungeon entry stays disabled rather than calling Nakama with no key")
			log.Warn("moderation check disabled: NAKAMA_HTTP_KEY is empty, so banned players are NOT refused at login and live sessions are NOT evicted")
		} else {
			// The pin travels with the URL (ADR-24). A wrong combination is a
			// STARTUP failure rather than a per-entry one: before this, an https
			// URL with no pin started cleanly and then failed every dungeon
			// entry with an x509 error the client saw as "internal error", while
			// map play carried on working and nothing else looked wrong.
			pin := os.Getenv("NAKAMA_TLS_PIN")
			pm, perr := transfer.NewNakamaPartyTLS(nURL, nKey, pin, 0)
			if perr != nil {
				log.Error("dungeon entry cannot be enabled", "err", perr)
				os.Exit(2)
			}
			partyMembers = pm
			// One NakamaParty serves party_get and match_get, so enabling
			// dungeon entry also enables matchmaker match entry (ADR-37 decision 5).
			log.Info("dungeon entry enabled", "nakama_url", nURL, "nakama_tls_pin", pin != "", "match_entry", true)

			// The same pin rules apply, so a wrong URL/pin combination was
			// already refused above; an error here is still fatal.
			mc, merr := moderation.NewClient(nURL, nKey, pin, modSettings.clientTimeout())
			if merr != nil {
				log.Error("moderation cannot be enabled", "err", merr)
				os.Exit(2)
			}
			modClient = mc
		}
	} else {
		log.Warn("moderation check disabled: NAKAMA_URL is not set, so banned players are NOT refused at login and live sessions are NOT evicted")
	}
	if modClient != nil {
		log.Info("moderation enabled",
			"fail_policy", failPolicyName(modSettings.FailClosed),
			"check_timeout", modSettings.Timeout,
			"poll_interval", modSettings.Poll)
	}

	gwOptions := []server.Option{
		server.WithAllocationCoordinator(allocationCoordinator),
		server.WithSlotReservationTTL(*slotReservationTTL),
		server.WithEventRelay(relay),
		server.WithMetrics(met),
		server.WithGames(games),
		// Duplicate-login supersede events publish into the SAME event stream
		// backend the relay consumes from (events:kick vs events:game are
		// different keys on the same store). On the memory backend the stream
		// has no cross-process consumer, which matches the memory backend's
		// single-process scope; on Redis the C# game servers consume it.
		server.WithKickStream(eventStream),
		server.WithKickConsumer(kickConsumer),
		server.WithTLS(tlsConf),
		server.WithJoinTokenSecret(joinSecret),
		// Dungeons need BOTH the cross-process index and the membership
		// authority; WithDungeons treats one-without-the-other as off, so a
		// deployment missing either keeps working for map play and refuses
		// dungeon entry legibly (ADR-26 decision 3).
		server.WithDungeons(dungeonIndex, partyMembers),
		// The per-IP limiter is configured per minute (the natural unit for a
		// login rate) but the bucket refills per second.
		server.WithConnRateLimit(connRatePerMin/60, connBurst),
		server.WithMsgRateLimit(msgRatePerSec, msgBurst),
		server.WithMinProtocolVersion(uint32(*minProtoVersion)),
	}
	gwOptions = append(gwOptions, gameJoinOptions...)
	if modClient != nil {
		// Only a non-nil client is wired: a typed-nil pointer inside the
		// interface would make the server believe a checker exists.
		gwOptions = append(gwOptions, server.WithModeration(modClient, modSettings.policy()))
	}
	gw = server.New(sessions, reg, cfg.JWTSecret, log, gwOptions...)

	// The poller follows Nakama's ban/kick feed and evicts this gateway's live
	// sessions. Its cursors live in the session store under this gateway's id,
	// so a restart with a stable --instance-id resumes where it stopped.
	var moderationDone <-chan struct{}
	if modClient != nil {
		poller := moderation.NewPoller(moderation.PollerConfig{
			Source:   modClient,
			Games:    games.IDs(),
			Interval: modSettings.Poll,
			Cursors:  moderation.NewSessionStoreCursors(sessionStore, gatewayID, moderation.DefaultCursorTTL),
			Sink:     gw,
			Metrics:  met,
			Logger:   log,
		})
		done := make(chan struct{})
		moderationDone = done
		go func() {
			defer close(done)
			if err := poller.Run(rootCtx); err != nil {
				log.Error("moderation poller stopped", "err", err)
			}
		}()
	}

	// Graceful shutdown on SIGINT/SIGTERM.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigCh
		log.Info("shutting down gateway")
		gw.Shutdown()
		// Cancel the background loops first, then wait for the watcher's poll
		// loop to actually exit before the stores it reads are closed.
		stopRoot()
		if redisProbeDone != nil {
			<-redisProbeDone
		}
		if moderationDone != nil {
			<-moderationDone
		}
		watcher.Stop()
		if serr := metricsSrv.Shutdown(); serr != nil {
			log.Warn("stop metrics listener", "err", serr)
		}
		for _, c := range closers {
			if err := c(); err != nil {
				log.Warn("close resource", "err", err)
			}
		}
	}()

	log.Info("starting gateway",
		slog.String("addr", listenAddr),
		slog.String("backend", mode),
		slog.String("transport", transport.KindTCP),
		slog.String("gameplay_transport", transport.Gameplay),
		slog.Float64("conn_rate_per_min", connRatePerMin),
		slog.Float64("msg_rate_per_sec", msgRatePerSec),
		slog.Uint64("wire_protocol_version", uint64(messages.WireProtocolVersion)),
		slog.Uint64("min_protocol_version", uint64(*minProtoVersion)),
		slog.Bool("require_sgl_id", compatPolicy.RequireSglID),
		slog.String("sgl_mismatch", string(compatPolicy.Mode)))
	if err := gw.Run(listenAddr); err != nil {
		log.Error("gateway exited with error", "err", err)
		os.Exit(1)
	}
}

// failPolicyName names the MsgAuth moderation fail policy for logs.
func failPolicyName(closed bool) string {
	if closed {
		return moderationFailClosed
	}
	return moderationFailOpen
}

func validateSlotReservationTTL(ttl time.Duration) error {
	if ttl <= 0 || ttl > constants.JoinTokenTTL {
		return fmt.Errorf("--slot-reservation-ttl must be > 0 and <= %s", constants.JoinTokenTTL)
	}
	return nil
}

// resolveMetricsAddr picks the metrics listen address from the --metrics-addr
// flag, the METRICS_ADDR env var, or DefaultAddr. "off"/"none"/"disabled" (and
// an explicitly exported empty METRICS_ADDR) turn the listener off; the empty
// string returned here means "disabled".
func resolveMetricsAddr(flagValue string) string {
	addr := flagValue
	if addr == "" {
		env, ok := os.LookupEnv("METRICS_ADDR")
		if !ok {
			return metrics.DefaultAddr
		}
		addr = env
	}
	switch addr {
	case "", "off", "none", "disabled":
		return ""
	}
	return addr
}

// resolveBackend picks the store backend from the --backend flag, the
// GATEWAY_BACKEND env var, or the presence of an explicit REDIS_ADDR.
func resolveBackend(flagValue string) (string, error) {
	mode := flagValue
	if mode == "" {
		mode = os.Getenv("GATEWAY_BACKEND")
	}
	if mode == "" {
		// config.Load defaults RedisAddr to localhost:6379, so only an explicitly
		// exported REDIS_ADDR opts into the Redis backend.
		if os.Getenv("REDIS_ADDR") != "" {
			mode = backendRedis
		} else {
			mode = backendMemory
		}
	}
	if mode != backendMemory && mode != backendRedis {
		return "", fmt.Errorf("unknown backend %q (want %q or %q)", mode, backendMemory, backendRedis)
	}
	return mode, nil
}

// resolveAllocator picks the allocator mode from the --allocator flag or the
// ALLOCATOR env var, defaulting to none.
func resolveAllocator(flagValue string) (string, error) {
	mode := flagValue
	if mode == "" {
		mode = os.Getenv("ALLOCATOR")
	}
	if mode == "" {
		mode = allocatorNone
	}
	if mode != allocatorNone && mode != allocatorAgones {
		return "", fmt.Errorf("unknown allocator %q (want %q or %q)", mode, allocatorNone, allocatorAgones)
	}
	return mode, nil
}

// resolveDuration picks a duration from the flag (wins when positive), then the
// named env var, then def. An unparseable or non-positive env value is logged
// and ignored rather than failing start-up: a bad tuning knob must not take the
// gateway down.
// resolveMismatchTTL resolves --allocation-mismatch-ttl / ALLOCATION_MISMATCH_TTL.
//
// It cannot reuse resolveDuration because a NEGATIVE value is meaningful here:
// it disables the memory of "this fleet does not serve that map" and restores
// the unbounded allocate-per-retry behaviour. That is an escape hatch for an
// operator who knows their fleet's map changes under a running gateway, not a
// default, so it is logged loudly when taken.
func resolveMismatchTTL(flagValue time.Duration, log *slog.Logger) time.Duration {
	ttl := flagValue
	if ttl == 0 {
		if raw := os.Getenv("ALLOCATION_MISMATCH_TTL"); raw != "" {
			d, err := time.ParseDuration(raw)
			if err != nil {
				log.Warn("invalid duration in environment, using default",
					"env", "ALLOCATION_MISMATCH_TTL", "value", raw, "default", registry.DefaultMapMismatchTTL)
				return registry.DefaultMapMismatchTTL
			}
			ttl = d
		}
	}
	if ttl < 0 {
		log.Warn("allocation mismatch memory disabled; a client retrying a map no fleet serves will allocate a GameServer per attempt and Agones cannot un-allocate them",
			"allocation_mismatch_ttl", ttl)
	}
	if ttl == 0 {
		return registry.DefaultMapMismatchTTL
	}
	return ttl
}

func resolveDuration(flagValue time.Duration, envKey string, def time.Duration, log *slog.Logger) time.Duration {
	if flagValue > 0 {
		return flagValue
	}
	raw := os.Getenv(envKey)
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		log.Warn("invalid duration in environment, using default", "env", envKey, "value", raw, "default", def)
		return def
	}
	return d
}

// firstNonEmpty returns the first non-empty string, or "" when all are empty.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// wireRegistry builds the gateway's RegistryService together with the
// RegistryWatcher that keeps its view of live game servers honest, and starts
// the watcher's poll loop on ctx.
//
// It is the ONLY place this binary constructs a RegistryService, on purpose:
// the watcher used to exist with no caller at all (issue #204), so server death
// was noticed only when the registry TTL expired and until then the gateway
// kept handing clients the address of a server that would not answer — the
// split-map fault of #203. Routing every construction through one function
// means the wiring cannot be dropped again without breaking the build, and
// TestWireRegistry_* fails if the watcher stops being constructed or attached.
//
// Agones health checks cover pod liveness; this covers something else — the
// gateway's own registry view — which is why both exist.
func wireRegistry(
	ctx context.Context,
	serverRegistry storage.ServerRegistry,
	pub registry.Publisher,
	met *metrics.Metrics,
	log *slog.Logger,
	alloc registry.Allocator,
	opts ...registry.Option,
) (*registry.RegistryService, *registry.RegistryWatcher) {
	watcher := registry.NewRegistryWatcher(serverRegistry, pub, log)

	opts = append([]registry.Option{
		registry.WithMetrics(met),
		registry.WithLogger(log),
		registry.WithWatcher(watcher),
	}, opts...)

	var svc *registry.RegistryService
	if alloc != nil {
		svc = registry.NewRegistryServiceWithAllocator(serverRegistry, alloc, opts...)
	} else {
		svc = registry.NewRegistryService(serverRegistry, opts...)
	}

	watcher.Start(ctx)
	return svc, watcher
}

// eventStreamPublisher adapts the gateway's existing event stream to
// registry.Publisher, so a server_down event travels the channel the gateway
// already has instead of pulling in a second pub/sub dependency. On the Redis
// backend that is Redis Streams (consumer-group ACK, ADR-5); in-memory
// otherwise.
type eventStreamPublisher struct {
	stream storage.EventStream
}

// Publish forwards the watcher's payload as an event whose type is the
// watcher's channel name.
func (p eventStreamPublisher) Publish(ctx context.Context, channel string, message []byte) error {
	if p.stream == nil {
		return nil
	}
	return p.stream.Publish(ctx, events.DefaultStream, storage.Event{Type: channel, Payload: message})
}

// checkRemovedTransportSettings refuses or flags the transport settings that
// existed while TCP was a gameplay option.
//
// The gateway hop is always TCP (optionally TLS) and gameplay is always KCP, so
// neither has a knob any more. A stale environment must not be able to look as
// if it changed anything:
//   - GATEWAY_TRANSPORT=kcp would have moved the client's auth hop to UDP, which
//     no client speaks. Refused, so the misconfiguration fails at deploy time
//     instead of as every login timing out. "tcp" or unset is accepted and is
//     what the gateway does anyway.
//   - ALLOCATOR_TRANSPORT never reached a client (the transport handed out comes
//     from the game server's own registry entry) and is now gone. Any value is
//     ignored with a warning naming the variable, so the operator can delete it.
//   - TRANSPORT_KEY only ever encrypted a KCP gateway listener. The key that
//     matters now belongs to the game servers and the client; on the gateway it
//     does nothing, and saying so beats letting it read as protection.
func checkRemovedTransportSettings(getenv func(string) string, log *slog.Logger) error {
	if v := transport.Normalize(getenv("GATEWAY_TRANSPORT")); v != "" && v != transport.KindTCP {
		return fmt.Errorf("GATEWAY_TRANSPORT=%q is not supported: the client<->gateway hop is TCP (optionally TLS); "+
			"realtime gameplay is %s/UDP between client and game server and is not configured on the gateway", v, transport.Gameplay)
	}
	if getenv("GATEWAY_TRANSPORT") != "" {
		log.Warn("GATEWAY_TRANSPORT is obsolete and ignored; the gateway always listens on TCP", "remedy", "delete the variable")
	}
	if v := getenv("ALLOCATOR_TRANSPORT"); v != "" {
		log.Warn("ALLOCATOR_TRANSPORT is obsolete and ignored; game servers register their own transport and gameplay is always "+transport.Gameplay,
			"value", v, "remedy", "delete the variable")
	}
	if getenv(transport.KeyEnvVar) != "" {
		log.Warn(transport.KeyEnvVar+" is set on the gateway, where it does nothing: the gateway hop is TCP. The key belongs to the game servers and clients (KCP)",
			"remedy", "remove it from the gateway environment")
	}
	return nil
}
