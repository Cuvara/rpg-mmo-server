// Package load implements the load generator: N concurrent virtual players that
// walk the real wire protocol (Nakama -> Gateway -> GameServer) and record
// client-observed latency, throughput and error counters, alongside server-side
// Prometheus counters scraped from /metrics.
//
// It is deliberately a sibling of `smoketest`: the same handshake, the same
// shared/messages codec, the same delta-merge semantics. smoketest answers "does
// one player work"; loadtest answers "how many players before it stops working".
package load

import (
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/messages"
)

// AuthMode selects how a virtual player obtains its gateway JWT.
type AuthMode string

const (
	// AuthPresigned mints the gateway JWT locally with the shared HS256 secret,
	// exactly as Nakama's gateway_token RPC would. This is the DEFAULT and it is
	// a deliberate choice: the mission is to benchmark the realtime game path
	// (gateway handshake + game-server tick loop), and driving real Nakama auth
	// would fold Nakama's HTTP stack, its Postgres round-trips and its account
	// creation cost into a number that is supposed to describe the game server.
	// A ramp of 200 players would measure Nakama's login throughput, not the
	// tick budget. Use AuthNakama only when login throughput IS the question.
	AuthPresigned AuthMode = "presigned"
	// AuthNakama drives the real device-auth + gateway_token RPC path per player.
	AuthNakama AuthMode = "nakama"
)

// JoinMode selects how a virtual player reaches the game server.
type JoinMode string

const (
	// JoinGateway walks the production handshake: MsgAuth + MsgEnterWorld against
	// the gateway, then dial whatever ServerAddr/JoinToken it hands back. This is
	// the realistic path and the default.
	//
	// It cannot be swept to high player counts against a stock deployment, and
	// that is a deployment fact rather than a limitation of this tool. Two config
	// ceilings bite first, both far below where the tick loop breaks:
	//
	//   - GATEWAY_CONN_RATE_PER_MIN defaults to 10 connections per minute per
	//     source IP (shared/config). Every virtual player shares one source IP,
	//     so player 11 is rate-limited.
	//   - The server registry advertises capacity=100 and the gateway refuses
	//     allocation once PlayerCount >= Capacity (gateway/registry/registry.go).
	//
	// Use this mode to verify the full path and to measure the gateway itself;
	// use JoinDirect to find where the game server actually breaks.
	JoinGateway JoinMode = "gateway"
	// JoinDirect mints the join token locally with the join-token secret and
	// dials the game server straight away, skipping the gateway.
	//
	// This is not a cheat: ADR-3 says the gateway is a redirector that is
	// deliberately NOT in the gameplay data path, so a game-server capacity
	// number is not supposed to include it. The token is the real thing — an
	// HS256 JWT with the `sid` claim the server checks — so the server-side code
	// path from join onward is byte-for-byte the production one.
	JoinDirect JoinMode = "direct"
)

// Movement selects the input pattern every virtual player drives.
//
// The mode is the experiment control, not a cosmetic knob. The game server's
// tick does three O(n) things per connected client — an AOI distance scan over
// every entity, a delta diff against the last view sent, and JSON serialization
// of whatever changed — so the whole tick is O(n^2) three times over. Only the
// third term depends on whether entities actually moved:
//
//	MovementStill:   positions never change -> deltas are empty -> the JSON term
//	                 collapses to ~0 while the scan and diff terms stay O(n^2).
//	MovementCluster: every PLAYER moves every tick and stays inside every other
//	                 player's AOI -> the JSON term is fully O(n^2) in the players.
//	                 It does NOT hold the players near server-side entities: see
//	                 the MovementCluster comment below before using it with
//	                 LOADTEST_ENTITIES or an enemy spawner.
//
// Running the same player count in both modes isolates serialization cost from
// scan cost with no server-side change required.
const (
	// MovementStill sends zero-vector input: ack still advances (LastInputTick is
	// bumped before the deadzone check), but no position changes.
	MovementStill = "still"
	// MovementCluster moves every player along +X, for ever, at PlayerSpeed. They
	// spawn at the origin and stay mutually in-AOI, so for PLAYER-vs-PLAYER density
	// this is the worst-case dense-crowd shape.
	//
	// IT IS NOT THAT for any population that does not march with them. Players leave
	// the origin at 5 u/s against a 50-unit AOI radius, so they clear an
	// origin-centred crowd in ~10s and are ~300 units away by the end of a default
	// 60s window. Against server-side entities — LOADTEST_ENTITIES, which orbit the
	// origin, or a stock map's enemy spawner — the visible set therefore COLLAPSES
	// DURING THE RUN, and every per-client figure decays with it while the run still
	// reports the population it started with.
	//
	// Measured 2026-09-09, 1 player, 300 LOADTEST_ENTITIES, server-side snapshot
	// bytes/s sampled every 4s:
	//
	//	movement=still     117.6 kB/s flat for the whole run
	//	movement=cluster   113 -> 80 -> 50 -> 17 -> 0.6 kB/s by t=24s
	//
	// This mode is the DEFAULT, so a default-configuration run longer than ~25s
	// against a stationary entity population measures a nearly empty AOI. Use
	// MovementStill whenever the density under test comes from server-side entities
	// rather than from the players themselves; see TestClusterLeavesAStationaryCrowd.
	MovementCluster = "cluster"
	// MovementSpread gives each player a distinct heading in the +X/+Y quadrant.
	// NOTE: at the default 5 u/s and a 50-unit AOI radius, a 60s run cannot
	// actually separate more than ~9 players out of AOI, so this mode is NOT a
	// low-density control — it is only useful for exercising bounds clamping.
	// Use MovementStill as the "cheap serialization" control instead.
	MovementSpread = "spread"
)

// Abuse modes make a share of the virtual players send input the server is
// expected to REFUSE, so the rejection telemetry and the per-account anomaly
// score can be exercised deliberately instead of waited for.
//
// The harness is otherwise scrupulously well-behaved — it answers pings, sends
// normalised vectors and disconnects politely — which is correct for a benchmark
// and useless for testing a detector. These modes are the opposite of that, and
// only that: nothing here tries to gain an advantage, because the server already
// refuses all of it. The point is to produce the SIGNAL.
const (
	// AbuseNone is the default: every player behaves.
	AbuseNone = "none"
	// AbuseDirection sends a grossly oversized movement vector, which
	// MovementSystem.ResolveDirection refuses outright. Server-side reason:
	// invalid_direction — the one reason the shipped client cannot produce, and
	// so the only one that carries weight in the anomaly score.
	AbuseDirection = "direction"
	// AbuseStale replays the same input tick for ever. Server-side reason:
	// stale_tick.
	AbuseStale = "stale"
	// AbuseAttack attacks an entity id that does not exist. Server-side reason:
	// attack_target_unresolved.
	AbuseAttack = "attack"
)

// Config holds every knob of a load run.
type Config struct {
	// --- topology ---
	NakamaURL          string
	ServerKey          string
	GatewayAddr        string
	GatewayTLS         bool
	GatewayCA          string
	GatewayTLSInsecure bool
	// TransportKey is the pre-shared KCP key (TRANSPORT_KEY) the game servers
	// were started with; empty = plaintext. The gateway hop is always TCP and
	// the game-server hop always KCP, so there is no transport to choose.
	TransportKey string
	JWTSecret    string
	MapID        string

	// --- direct-join topology (JoinDirect only) ---
	JoinMode        JoinMode
	GameServerAddr  string // dialed directly, e.g. 127.0.0.1:9200
	ServerID        string // must equal the server's GAMESERVER_ID (the `sid` claim)
	JoinTokenSecret string // JOIN_TOKEN_SECRET, falling back to JWTSecret

	// --- load shape ---
	Players  int
	RampRate float64       // players started per second; <=0 means all at once
	Duration time.Duration // measurement window AFTER the ramp completes
	TickRate int           // client input sends per second
	AuthMode AuthMode
	Movement string
	// Teardown defaults to graceful. Evidence is opt-in via an explicit flag.
	Teardown       string
	RecordTeardown bool
	// Attack is opt-in real combat; empty preserves historical movement-only runs.
	Attack string

	// RunID fixes the run identifier that user ids are derived from
	// ("lt-<runID>-<idx>"). Empty means a fresh random one per run, which is the
	// default and what keeps concurrent runs from colliding.
	//
	// Setting it explicitly is what makes a RECONNECT measurable: run once, stop,
	// run again with the same value, and the same accounts come back to a server
	// that is still holding their entities. That is the only way to exercise the
	// path where a client restarts its own input-tick counter against server-side
	// state that remembers the old one.
	RunID string

	// Abuse is the misbehaviour pattern used by the abusive share of players.
	Abuse string

	// AbusePlayers is how many players misbehave, selected by index so a run is
	// reproducible. Zero means none, whatever Abuse is set to.
	AbusePlayers int

	// Encoding selects the wire encoding every virtual player speaks. The server
	// answers in whatever encoding it is addressed in, so flipping this A/B-tests
	// JSON against Protobuf against one unchanged server binary — the comparison
	// stays controlled instead of spanning two builds.
	Encoding messages.Encoding

	// BaselineEntities is how many entities the server holds with zero players
	// in it — the enemy spawner's population on a stock map server, for one.
	// The validity gate rejects a level whose server reports more entities than
	// players, because that is the signature of a dirty server; without this
	// knob a server that spawns enemies by design fails that gate on every
	// level and the sweep produces nothing. It is a declared expectation, not a
	// measurement: the run still records what the server actually reported.
	BaselineEntities int

	// Sealed runs the sealed-session handshake on the gameplay hop and encrypts
	// every frame after it.
	//
	// Configured on BOTH ends, never negotiated on the wire: the server has
	// GAMESERVER_SEALED and this is its counterpart. A wire-negotiated setting
	// would be a downgrade attack — an attacker strips the offer and both ends
	// conclude the other could do no better.
	Sealed bool

	// --- churn (disconnect/rejoin) ---
	//
	// ChurnInterval is the gap between two drops ACROSS THE WHOLE FLEET (not per
	// bot): every interval the scheduler picks the next idle bot, round robin by
	// index, and drops it. Zero is the default and means churn is off; with it off
	// none of the fields below is read and a run is exactly what it was before
	// churn existed. See churn.go.
	ChurnInterval time.Duration
	// ChurnOffline is how long a dropped bot stays offline before it rejoins.
	ChurnOffline time.Duration
	// ChurnMode is ChurnAbrupt or ChurnGraceful.
	ChurnMode string
	// ChurnHold is the server's reconnect hold window (EntityHoldTTL 30s on a map,
	// DungeonHoldTTL 60s in a dungeon). The harness cannot read it off the server, so
	// it is declared; ChurnOffline is validated against it.
	ChurnHold time.Duration
	// ChurnPosTolerance is the position tolerance, in world units, of the
	// informational in-process comparison with the bot's own record
	// (continuity_vs_record). Zero means derive it from the server's own rates and
	// the entity's speed (PositionTolerance). churnjudge, which gives the G5
	// continuity verdict, compares with the server's hold_state line within
	// float32 rounding and does not read it.
	ChurnPosTolerance float64

	// --- plumbing ---
	Timeout      time.Duration
	HoldGateway  bool // keep the gateway socket open for the whole run
	GSMetricsURL string
	GWMetricsURL string
	JSONOut      string
	Label        string
	Warmup       time.Duration // discarded after the last player joins
}

// Churn modes.
const (
	// ChurnAbrupt closes the sockets without sending MsgDisconnect: a link drop. The
	// server learns about it only from its own liveness checks (heartbeat pong
	// timeout, 30s in Connection.cs) and then HOLDS the entity for the hold window.
	// A rejoin that arrives before the server noticed supersedes the stale
	// connection instead (GameServer teardown "superseded by a newer connection").
	// Both paths must resume the same entity.
	ChurnAbrupt = "abrupt"
	// ChurnGraceful sends MsgDisconnect (GameServer.cs, case MsgType.Disconnect:
	// MarkLeft + Close) before closing. The server saves and releases the entity at
	// once with a zero hold, so the rejoin restores from the saved state rather than
	// from a held entity. It does NOT exercise the hold window.
	ChurnGraceful = "graceful"
)

// Defaults matching the dev deployment (deploy/docker-compose.yml).
const (
	// DefaultChurnOffline is how long a dropped bot stays away by default.
	DefaultChurnOffline = 5 * time.Second
	// DefaultChurnHold mirrors constants.EntityHoldTTL, the map-server hold window
	// (ServerOptions.HoldTtl, Program.cs: 30s map, 60s dungeon).
	DefaultChurnHold = constants.EntityHoldTTL

	DefaultNakamaURL   = "http://localhost:7350"
	DefaultServerKey   = "defaultkey"
	DefaultGatewayAddr = ":8000"
	DefaultMapID       = "map_01"
	DefaultTimeout     = 15 * time.Second
	// DefaultTickRate matches GameConstants.DefaultTickRate (15Hz). A client that
	// sends faster gains nothing: the tick loop coalesces to the newest input per
	// player per tick.
	DefaultTickRate     = 15
	DefaultDuration     = 60 * time.Second
	DefaultWarmup       = 5 * time.Second
	DefaultGSMetricsURL = "http://localhost:9101/metrics"
	DefaultGWMetricsURL = "http://localhost:9102/metrics"
	// DefaultGameServerAddr / DefaultServerID match deploy/docker-compose.yml's
	// published port and GAMESERVER_ID. Only used by JoinDirect.
	DefaultGameServerAddr = "127.0.0.1:9200"
	DefaultServerID       = "gs-dotnet-map_01"
)

// TickBudget is the acceptance threshold from ADR-7: at 15Hz a tick must finish
// inside its period, 1/15s = 66.67ms. gameserver_tick_duration_seconds p99 above
// this means the server cannot hold its simulation rate.
const TickBudget = time.Second / DefaultTickRate

// LoadConfig builds a Config from environment defaults, then applies CLI flags.
// getenv is injected for testability (pass os.Getenv in production).
func LoadConfig(getenv func(string) string, args []string) (Config, error) {
	cfg := Config{
		NakamaURL:    envOr(getenv, "NAKAMA_URL", DefaultNakamaURL),
		ServerKey:    envOr(getenv, "NAKAMA_SERVER_KEY", DefaultServerKey),
		GatewayAddr:  envOr(getenv, "GATEWAY_ADDR", DefaultGatewayAddr),
		TransportKey: getenv("TRANSPORT_KEY"),
		JWTSecret:    getenv("JWT_SECRET"),
		MapID:        envOr(getenv, "LOADTEST_MAP_ID", DefaultMapID),
		Players:      10,
		RampRate:     20,
		Duration:     DefaultDuration,
		TickRate:     DefaultTickRate,
		AuthMode:     AuthPresigned,
		Movement:     MovementCluster,
		Teardown:     ChurnGraceful,
		// Protobuf is what the Unity client speaks (ADR-9); JSON is the legacy
		// arm. A sweep that does not say which encoding it drove measures the
		// wrong wire by default — and did, for one sweep, before this default.
		Encoding:        messages.EncodingProto,
		JoinMode:        JoinGateway,
		GameServerAddr:  envOr(getenv, "GAMESERVER_PUBLIC_ADDR", DefaultGameServerAddr),
		ServerID:        envOr(getenv, "GAMESERVER_ID", DefaultServerID),
		JoinTokenSecret: getenv("JOIN_TOKEN_SECRET"),
		Timeout:         DefaultTimeout,
		HoldGateway:     true,
		GSMetricsURL:    envOr(getenv, "GAMESERVER_METRICS_URL", DefaultGSMetricsURL),
		GWMetricsURL:    envOr(getenv, "GATEWAY_METRICS_URL", DefaultGWMetricsURL),
		Warmup:          DefaultWarmup,
		ChurnOffline:    DefaultChurnOffline,
		ChurnMode:       ChurnAbrupt,
		ChurnHold:       DefaultChurnHold,
	}

	authMode := string(cfg.AuthMode)
	joinMode := string(cfg.JoinMode)
	encoding := cfg.Encoding.String()
	fs := flag.NewFlagSet("loadtest", flag.ContinueOnError)
	fs.StringVar(&joinMode, "join", joinMode, "Join path: gateway (default, realistic) or direct (skip the gateway; needed above its conn-rate/capacity ceilings)")
	fs.StringVar(&cfg.GameServerAddr, "gameserver-addr", cfg.GameServerAddr, "Game server address dialed by -join=direct")
	fs.StringVar(&cfg.ServerID, "server-id", cfg.ServerID, "Game server id for the join token's sid claim (-join=direct)")
	fs.StringVar(&cfg.JoinTokenSecret, "join-token-secret", cfg.JoinTokenSecret, "JOIN_TOKEN_SECRET; defaults to the JWT secret, as the server does")
	fs.StringVar(&cfg.NakamaURL, "nakama-url", cfg.NakamaURL, "Nakama HTTP base URL (only used with -auth=nakama)")
	fs.StringVar(&cfg.ServerKey, "server-key", cfg.ServerKey, "Nakama server key")
	fs.StringVar(&cfg.GatewayAddr, "gateway-addr", cfg.GatewayAddr, "Gateway address")
	fs.BoolVar(&cfg.GatewayTLS, "gateway-tls", false, "Use TLS for the gateway TCP hop")
	fs.StringVar(&cfg.GatewayCA, "gateway-ca", "", "PEM CA file for gateway TLS (system roots by default)")
	fs.BoolVar(&cfg.GatewayTLSInsecure, "gateway-tls-insecure", false, "Skip gateway TLS certificate verification (test stacks only)")
	fs.StringVar(&cfg.TransportKey, "transport-key", cfg.TransportKey, "Pre-shared KCP key of the game servers (env TRANSPORT_KEY; empty = plaintext)")
	fs.StringVar(&cfg.JWTSecret, "jwt-secret", cfg.JWTSecret, "Shared HS256 secret (env JWT_SECRET)")
	fs.StringVar(&cfg.MapID, "map-id", cfg.MapID, "Map ID to enter")
	fs.IntVar(&cfg.Players, "players", cfg.Players, "Number of concurrent virtual players")
	fs.Float64Var(&cfg.RampRate, "ramp", cfg.RampRate, "Players started per second (<=0 = all at once)")
	fs.DurationVar(&cfg.Duration, "duration", cfg.Duration, "Measurement window after the ramp completes")
	fs.IntVar(&cfg.TickRate, "tick-rate", cfg.TickRate, "Client input sends per second")
	fs.StringVar(&authMode, "auth", authMode, "Auth path: presigned (default, benchmarks the game path) or nakama (adds real login cost)")
	fs.StringVar(&cfg.Movement, "movement", cfg.Movement, "Input pattern: cluster, still or spread")
	fs.StringVar(&cfg.Teardown, "teardown", cfg.Teardown, "Final burst: graceful (MsgDisconnect) or abrupt (socket close); explicit use records teardown evidence")
	fs.StringVar(&cfg.Attack, "attack", cfg.Attack, "Real combat: off (default) or nearest (chase and attack live mobs)")
	fs.StringVar(&cfg.RunID, "run-id", cfg.RunID, "Fix the run id user ids are derived from (default: random per run). Reusing one makes the same accounts reconnect, which is how the reconnect path is measured")
	fs.StringVar(&cfg.Abuse, "abuse", cfg.Abuse, "Misbehaviour for the abusive share: none, direction (oversized move vector), stale (replayed input tick) or attack (nonexistent target). Exercises the server's input-rejection telemetry; the server refuses all of it, so nothing here gains an advantage")
	fs.IntVar(&cfg.AbusePlayers, "abuse-players", cfg.AbusePlayers, "How many players misbehave, chosen by index (0 = none)")
	fs.StringVar(&encoding, "encoding", encoding, "Wire encoding: proto (default — what the client speaks, ADR-9) or json (legacy arm)")
	fs.IntVar(&cfg.BaselineEntities, "baseline-entities", cfg.BaselineEntities, "Entities the server holds with no players (e.g. its enemy spawner); tolerated by the not-empty-at-start validity check")
	fs.BoolVar(&cfg.Sealed, "sealed", cfg.Sealed, "Run the sealed-session handshake on the gameplay hop and encrypt every frame after it (must match the server's GAMESERVER_SEALED)")
	fs.DurationVar(&cfg.ChurnInterval, "churn-interval", cfg.ChurnInterval, "Disconnect/rejoin churn: gap between drops across the whole fleet (0 = churn off, the default). Each drop takes the next idle bot round robin; a dropped bot rejoins with the SAME user id after -churn-offline and its entity, position and hp are checked on the first keyframe")
	fs.DurationVar(&cfg.ChurnOffline, "churn-offline", cfg.ChurnOffline, "Churn: how long a dropped bot stays offline before it rejoins; must be shorter than -churn-hold")
	fs.StringVar(&cfg.ChurnMode, "churn-mode", cfg.ChurnMode, "Churn drop kind: abrupt (close the sockets, no MsgDisconnect: a link drop the server must detect and hold) or graceful (MsgDisconnect first: the server releases the entity at once)")
	fs.DurationVar(&cfg.ChurnHold, "churn-hold", cfg.ChurnHold, "Churn: the server's reconnect hold window (30s on a map, 60s in a dungeon: GAMESERVER HoldTtl); a declared value, validated against -churn-offline")
	fs.Float64Var(&cfg.ChurnPosTolerance, "churn-pos-tolerance", cfg.ChurnPosTolerance, "Churn: position tolerance in world units of the informational comparison with the bot's own record (0 = derive from the entity speed, the snapshot period and the server's input coast window); churnjudge does not use it")
	fs.DurationVar(&cfg.Timeout, "timeout", cfg.Timeout, "Per-operation network timeout")
	fs.BoolVar(&cfg.HoldGateway, "hold-gateway", cfg.HoldGateway, "Keep the gateway socket open for the whole run (as a real client does)")
	fs.StringVar(&cfg.GSMetricsURL, "gameserver-metrics", cfg.GSMetricsURL, "Game server /metrics URL ('' to skip)")
	fs.StringVar(&cfg.GWMetricsURL, "gateway-metrics", cfg.GWMetricsURL, "Gateway /metrics URL ('' to skip)")
	fs.StringVar(&cfg.JSONOut, "json", cfg.JSONOut, "Write the machine-readable result to this path ('-' for stdout)")
	fs.StringVar(&cfg.Label, "label", cfg.Label, "Free-form label recorded in the JSON result")
	fs.DurationVar(&cfg.Warmup, "warmup", cfg.Warmup, "Settling time discarded after the last player joins")
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	cfg.AuthMode = AuthMode(authMode)
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "teardown" {
			cfg.RecordTeardown = true
		}
	})
	cfg.JoinMode = JoinMode(joinMode)
	enc, err := messages.ParseEncoding(encoding)
	if err != nil {
		return cfg, err
	}
	cfg.Encoding = enc
	// Mirror the server's own fallback: an unset JOIN_TOKEN_SECRET means join
	// tokens are signed and verified with JWT_SECRET (Program.cs:141).
	if cfg.JoinTokenSecret == "" {
		cfg.JoinTokenSecret = cfg.JWTSecret
	}
	return cfg, cfg.Validate()
}

// Validate rejects configurations the runner cannot execute.
func (c Config) Validate() error {
	if (c.Teardown != "" || c.RecordTeardown) && c.Teardown != ChurnGraceful && c.Teardown != ChurnAbrupt {
		return fmt.Errorf("teardown must be graceful or abrupt, got %q", c.Teardown)
	}
	if c.JWTSecret == "" {
		return fmt.Errorf("JWT_SECRET is required (env or -jwt-secret)")
	}
	if c.BaselineEntities < 0 {
		return fmt.Errorf("-baseline-entities must be >= 0, got %d", c.BaselineEntities)
	}
	if c.Players <= 0 {
		return fmt.Errorf("players must be > 0, got %d", c.Players)
	}
	if c.TickRate <= 0 {
		return fmt.Errorf("tick-rate must be > 0, got %d", c.TickRate)
	}
	if c.Duration <= 0 {
		return fmt.Errorf("duration must be > 0, got %s", c.Duration)
	}
	if c.Timeout <= 0 {
		return fmt.Errorf("timeout must be > 0, got %s", c.Timeout)
	}
	if c.Warmup < 0 {
		return fmt.Errorf("warmup must be >= 0, got %s", c.Warmup)
	}
	switch c.AuthMode {
	case AuthPresigned, AuthNakama:
	default:
		return fmt.Errorf("auth must be %q or %q, got %q", AuthPresigned, AuthNakama, c.AuthMode)
	}
	switch c.Movement {
	case MovementStill, MovementCluster, MovementSpread:
	default:
		return fmt.Errorf("movement must be one of still|cluster|spread, got %q", c.Movement)
	}

	switch c.Attack {
	case "", "off", "nearest":
	default:
		return fmt.Errorf("attack must be one of off|nearest, got %q", c.Attack)
	}
	if c.Attack == "nearest" && c.AbusePlayers > 0 && c.Abuse != "" && c.Abuse != AbuseNone {
		return fmt.Errorf("attack=nearest cannot be combined with active abuse players")
	}

	switch c.Abuse {
	case "", AbuseNone, AbuseDirection, AbuseStale, AbuseAttack:
	default:
		return fmt.Errorf("abuse must be one of none|direction|stale|attack, got %q", c.Abuse)
	}

	if c.AbusePlayers < 0 {
		return fmt.Errorf("abuse-players must be >= 0, got %d", c.AbusePlayers)
	}
	if c.AbusePlayers > c.Players {
		return fmt.Errorf("abuse-players (%d) exceeds players (%d)", c.AbusePlayers, c.Players)
	}
	switch c.JoinMode {
	case JoinGateway:
	case JoinDirect:
		if c.GameServerAddr == "" {
			return fmt.Errorf("join=direct requires -gameserver-addr")
		}
		if c.JoinTokenSecret == "" {
			return fmt.Errorf("join=direct requires a join-token secret (JOIN_TOKEN_SECRET or JWT_SECRET)")
		}
	default:
		return fmt.Errorf("join must be %q or %q, got %q", JoinGateway, JoinDirect, c.JoinMode)
	}
	return c.validateChurn()
}

// ChurnEnabled reports whether the run drops and rejoins bots.
func (c Config) ChurnEnabled() bool { return c.ChurnInterval > 0 }

// validateChurn checks the churn knobs. With churn off (the default) only a
// negative interval is refused and nothing else is read.
func (c Config) validateChurn() error {
	if c.ChurnInterval < 0 {
		return fmt.Errorf("churn-interval must be >= 0, got %s", c.ChurnInterval)
	}
	if !c.ChurnEnabled() {
		return nil
	}
	switch c.ChurnMode {
	case ChurnAbrupt, ChurnGraceful:
	default:
		return fmt.Errorf("churn-mode must be %q or %q, got %q", ChurnAbrupt, ChurnGraceful, c.ChurnMode)
	}
	if c.ChurnOffline <= 0 {
		return fmt.Errorf("churn-offline must be > 0, got %s", c.ChurnOffline)
	}
	if c.ChurnHold <= 0 {
		return fmt.Errorf("churn-hold must be > 0, got %s", c.ChurnHold)
	}
	// The gate is a rejoin INSIDE the hold window; an offline period at or past it
	// is a different test (an expiry) and would read as a continuity failure.
	if c.ChurnOffline >= c.ChurnHold {
		return fmt.Errorf("churn-offline (%s) must be shorter than the hold window -churn-hold (%s): a rejoin after the hold expires is not a continuity case",
			c.ChurnOffline, c.ChurnHold)
	}
	if c.ChurnPosTolerance < 0 {
		return fmt.Errorf("churn-pos-tolerance must be >= 0, got %g", c.ChurnPosTolerance)
	}
	return nil
}

// InputInterval is the wall-clock gap between two MsgInput frames per player.
func (c Config) InputInterval() time.Duration {
	return time.Second / time.Duration(c.TickRate)
}

// RampDuration is how long the ramp phase takes at the configured rate.
func (c Config) RampDuration() time.Duration {
	if c.RampRate <= 0 {
		return 0
	}
	return time.Duration(float64(c.Players) / c.RampRate * float64(time.Second))
}

func envOr(getenv func(string) string, key, def string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return def
}

// NormalizeDialAddr rewrites listen-style addresses (":8000", "0.0.0.0:9000",
// "[::]:9200") into dialable loopback addresses. Real host:port pairs pass
// through untouched. Mirrors smoke.NormalizeDialAddr.
func NormalizeDialAddr(addr string) string {
	host, port := splitHostPort(addr)
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		return "127.0.0.1:" + port
	}
	return addr
}

func splitHostPort(addr string) (host, port string) {
	i := strings.LastIndex(addr, ":")
	if i < 0 {
		return addr, ""
	}
	host = strings.Trim(addr[:i], "[]")
	return host, addr[i+1:]
}
