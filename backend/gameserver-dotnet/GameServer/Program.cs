using System.Runtime.InteropServices;
using Microsoft.Extensions.Logging;
using Shared.GameLogic.Components;
using GameServer;
using GameServer.Agones;
using GameServer.Content;
using GameServer.Nakama;
using GameServer.Events;
using GameServer.Games;
using GameServer.Observability;
using GameServer.Observability.Logging;
using GameServer.Scaffolding;
using GameServer.Persistence;
using GameServer.Net.Transport;
using GameServer.Registry;
using GameServer.Server;

// The monotonic origin every *_us figure (snapshot trace) counts from: touched first, so it
// is as close to process start as this program gets.
_ = ProcessClock.Origin;

// ── Parse command-line args and environment variables ──

string mode = GetArg(args, "--mode") ?? Env(ServerEnv.Mode) ?? "map";
string addr = GetArg(args, "--addr") ?? Env(ServerEnv.Addr) ?? ":9000";
string? explicitMapId = GetArg(args, "--map-id") ?? Env(ServerEnv.MapId);
// The fallback is the hazard, not a missing value: a dungeon fleet pins NO map id on
// purpose, so every pod from it lands on "map_01" here. What stops that becoming three
// live servers for one map (ADR-2) is the registration scope -- a dungeon server writes
// its servers:id: hash and never joins servers:map: (ADR-26 decision 8) -- not this
// string. The warning below says so out loud, because a dungeon pod whose registry hash
// reads map_01 is otherwise a genuinely alarming thing to find.
string mapId = explicitMapId ?? "map_01";
string serverId = GetArg(args, "--server-id") ?? Env(ServerEnv.Id) ?? Env("POD_NAME") ?? $"gs-{Guid.NewGuid():N}"[..12];
string? configuredGameId = GetArg(args, "--game-id") ?? Env(ServerEnv.GameId);
bool gameOk = ServerGame.TryResolve(configuredGameId, serverId, out string gameId, out string? gameError);
int capacity = int.TryParse(GetArg(args, "--capacity") ?? Env(ServerEnv.Capacity), out var cap) ? cap : 100;
// Pre-join bounds (workspace audit F03). Capacity counts authenticated players only; these
// two bound the phase before that — how many accepted sockets may sit in the handshake at
// once, and how long each may take to deliver a complete join frame.
int maxPendingHandshakes = int.TryParse(
    GetArg(args, "--max-pending-handshakes") ?? Env(ServerEnv.MaxPendingHandshakes), out var mph) && mph > 0
    ? mph : ServerOptions.DefaultMaxPendingHandshakes;
// Wire protocol version floor. 0 (default) also admits a client that advertises no
// version at all -- see ServerOptions.MinProtocolVersion for why that is the shipping
// default and what has to be true before raising it.
uint minProtocolVersion = uint.TryParse(
    GetArg(args, "--min-protocol-version") ?? Env(ServerEnv.MinProtocolVersion), out var mpv)
    ? mpv : 0u;
// Shared.GameLogic content id check at the join (JoinTokenRequest.sgl_id). Both parsed
// strictly: a typo silently read as the default would leave an operator believing the
// fleet refuses (or tolerates) something it does not. Validated after the logger exists.
bool sglKnobsOk = SglIdCheck.TryParseRequire(
        GetArg(args, "--require-sgl-id") ?? Env(ServerEnv.RequireSglId), out bool requireSglId, out string? sglKnobError)
    & SglIdCheck.TryParseMismatchPolicy(
        GetArg(args, "--sgl-mismatch") ?? Env(ServerEnv.SglMismatch), out SglMismatchPolicy sglMismatch, out string? sglMismatchError);
int handshakeTimeoutMs = int.TryParse(
    GetArg(args, "--handshake-timeout-ms") ?? Env(ServerEnv.HandshakeTimeoutMs), out var hto) && hto > 0
    ? hto : (int)ServerOptions.DefaultHandshakeTimeout.TotalMilliseconds;
// Ingestion bounds (workspace audit F04): inputs one connection may queue between two tick
// drains, and the world-wide queue cap (0 = capacity x per-connection budget).
int maxInputsPerTick = int.TryParse(
    GetArg(args, "--max-inputs-per-tick") ?? Env(ServerEnv.MaxInputsPerTick), out var mipt) && mipt > 0
    ? mipt : GameServer.World.EcsWorld.DefaultMaxInputsPerConnection;
int maxPendingInputs = int.TryParse(
    GetArg(args, "--max-pending-inputs") ?? Env(ServerEnv.MaxPendingInputs), out var mpi) && mpi > 0
    ? mpi : 0;
// Downlink bound: bytes of snapshot payload one connection may be sent per snapshot.
// The counterpart to --max-inputs-per-tick, on the other direction of the wire, and the
// only thing bounding a snapshot's size other than the AOI radius — which bounds area,
// not how many entities stand inside it. Explicit 0 disables it; a negative or unparsable
// value falls back to the default rather than being treated as "off", because "off" must
// be something an operator asked for.
// Sealed transport on the gameplay hop. Two values, not three: a "preferred" mode is a
// downgrade attack with a friendly name.
//
// DEFAULTS TO `require`. A stock server encrypts the gameplay hop and refuses every client
// that cannot seal — which is every JSON client, and every protobuf client that does not
// run the ClientHello/ServerHello exchange. That refusal is the point: an unencrypted
// default is a default nobody chose, and the transport posture line at boot said so on
// every boot for as long as it was `off`.
//
// `off` restores the pre-sealing server exactly. It is a deliberate, reviewable choice —
// the local compose stack and the JSON interop tests set it explicitly — never a fallback
// this code reaches on its own. There is no value that means "seal if the client can":
// see the refusal below.
string sealedMode = (GetArg(args, "--sealed") ?? Env(ServerEnv.Sealed) ?? "require").Trim().ToLowerInvariant();

int maxSnapshotBytes = int.TryParse(
    GetArg(args, "--max-snapshot-bytes") ?? Env(ServerEnv.MaxSnapshotBytes), out var msb) && msb >= 0
    ? msb : GameServer.Snapshot.SnapshotDeltaState.DefaultMaxSnapshotBytes;
// Falls back to the shared constant, not to a literal. The client derives its own
// integration step from the same constant, and it is compiled into both sides, so a
// literal here means bumping GameConstants.DefaultTickRate moves the client and leaves
// the server behind — a desync with no error on either side, which reads to a player as
// rubber-banding rather than as a misconfiguration. The flag and the env var can still
// move the server alone, but that is no longer silent: the critical rate now rides the
// join response (`JoinTokenResponse.tick_rate`), so a client is told what to predict at
// instead of assuming — #93.
int tickRate = int.TryParse(GetArg(args, "--tick-rate") ?? Env(ServerEnv.TickRate), out var tr)
    ? tr : GameConstants.DefaultTickRate;
// Multi-rate simulation. The three groups are named for what they do, not for how fast
// they run, because how fast they run is configuration: SIM_CRITICAL_HZ / SIM_WORLD_HZ /
// SIM_BACKGROUND_HZ, injected by the deployment (GitHub Environment -> .env -> compose, or
// the Agones fleet env block). Changing a rate must never require touching a gameplay
// system, which is why no system reads these.
//
// GAMESERVER_TICK_RATE still works and still means what it meant: when it is set and the
// SIM_* variables are not, every group runs at that one rate and the server behaves exactly
// as it did before this existed.
// Checks flags as well as environment variables: `--tick-rate 30 --sim-world-hz 15`
// must mean the same thing as the equivalent env vars, or the two configuration channels
// would disagree about which one wins.
bool anySimVar = GetArg(args, "--sim-critical-hz") != null || Env("SIM_CRITICAL_HZ") != null
              || GetArg(args, "--sim-world-hz") != null || Env("SIM_WORLD_HZ") != null
              || GetArg(args, "--sim-background-hz") != null || Env("SIM_BACKGROUND_HZ") != null;
bool tickRateSet = (GetArg(args, "--tick-rate") ?? Env(ServerEnv.TickRate)) != null;
int criticalHz = int.TryParse(GetArg(args, "--sim-critical-hz") ?? Env("SIM_CRITICAL_HZ"), out var chz)
    ? chz
    : (tickRateSet && !anySimVar ? tickRate : SimulationRates.DefaultCriticalHz);
int worldHz = int.TryParse(GetArg(args, "--sim-world-hz") ?? Env("SIM_WORLD_HZ"), out var whz)
    ? whz
    : (tickRateSet && !anySimVar ? tickRate : SimulationRates.DefaultWorldHz);
int backgroundHz = int.TryParse(GetArg(args, "--sim-background-hz") ?? Env("SIM_BACKGROUND_HZ"), out var bhz)
    ? bhz
    : (tickRateSet && !anySimVar ? tickRate : SimulationRates.DefaultBackgroundHz);
// Delta snapshots between full keyframes. 0 or less = send a full snapshot every tick
// (pre-delta behaviour), the escape hatch for a client that cannot merge deltas.
int keyframeInterval = int.TryParse(GetArg(args, "--keyframe-interval") ?? Env(ServerEnv.KeyframeInterval), out var kf)
    ? kf : ServerDefaults.KeyframeInterval;
// AOI-gather worker threads. 1 = serial, the default and the pre-pool behaviour.
// Only takes effect above TickLoop.GatherParallelMinViewers viewers -- see
// ServerOptions.GatherWorkers for why it is opt-in.
int gatherWorkers = int.TryParse(GetArg(args, "--gather-workers") ?? Env(ServerEnv.GatherWorkers), out var gw) && gw > 0
    ? gw : 1;
float mapWidth = float.TryParse(GetArg(args, "--map-width") ?? Env(ServerEnv.MapWidth),
    System.Globalization.CultureInfo.InvariantCulture, out var mw) && mw > 0f
    ? mw : ServerDefaults.MapWidth;
float mapHeight = float.TryParse(GetArg(args, "--map-height") ?? Env(ServerEnv.MapHeight),
    System.Globalization.CultureInfo.InvariantCulture, out var mh) && mh > 0f
    ? mh : ServerDefaults.MapHeight;
// Captured raw and validated below, once the map size it is reported against is known.
// Deliberately NOT parsed with the "TryParse ? value : default" idiom the cheaper knobs
// use: the radius is the largest single lever on downstream bandwidth (population inside a
// circle grows with its square), so a typo that silently ran a fleet at the default while
// its manifest said something else is exactly the divergence that gets debugged from a
// bandwidth graph weeks later.
string? aoiRadiusRaw = GetArg(args, "--aoi-radius") ?? Env(GameServer.Server.AoiSettings.EnvVar);

bool useAgones = HasFlag(args, "--agones") || Env("AGONES_ENABLED") == "true";
bool enableEnemySpawner = Env(ServerEnv.Enemies) != "false"; // on by default, opt out with GAMESERVER_ENEMIES=false
int loadTestEntities = int.TryParse(
    GetArg(args, "--loadtest-entities") ?? Env("LOADTEST_ENTITIES"), out var lte) ? lte : 0;
// Nakama integration: server-to-server RPC for economy + leaderboard
string? nakamaUrl = Env("NAKAMA_URL"); // e.g. http://rpg-nakama:7350
string nakamaHttpKey = Env("NAKAMA_HTTP_KEY") ?? "defaulthttpkey";
// Path to a PEM certificate to PIN for the Nakama hop, when that hop runs Nakama's own
// TLS with a certificate no CA signed (ADR-24). Unset means .NET's own validation, which
// is right for http:// and for an https:// Nakama holding a CA-issued certificate -- and
// which correctly refuses a self-signed one. There is no accept-anything setting, here or
// anywhere else in this system (ADR-24 decision 4).
string? nakamaTlsPinPath = Env("NAKAMA_TLS_PIN");
// Secret the GATEWAY signs join tokens with, separate from the Nakama auth secret: this value
// is distributed to every game-server pod, so a compromised pod must not be able to
// mint Nakama-style auth tokens. REQUIRED (fatal if unset).
// Comma-separated ("current,previous") to rotate without dropping joins.
string joinTokenSecret = GetArg(args, "--join-token-secret") ?? Env("JOIN_TOKEN_SECRET") ?? "";
// Metrics listen address. Unset -> ":9101"; explicitly empty -> metrics disabled.
string metricsAddr = GetArg(args, "--metrics-addr")
    ?? Environment.GetEnvironmentVariable("METRICS_ADDR")
    ?? ":9101";
// Game-state database DSN. Unset -> in-memory player store (state lost on restart).
string? gameDbUrl = GetArg(args, "--game-db-url") ?? Env("GAME_DB_URL");
// Migrate-only mode: apply pending schema migrations, then exit without listening.
// CD runs this before the deploy step so migrations happen at a deterministic point.
bool migrateOnly = HasFlag(args, "--migrate-only") || Env(ServerEnv.MigrateOnly) == "true";
// Redis holding the server registry the gateway reads. Unset -> no self-registration
// (single-process / test default), and the gateway will not find this server.
string? redisAddr = GetArg(args, "--redis") ?? Env("REDIS_ADDR");
string? redisPassword = GetArg(args, "--redis-password") ?? Env("REDIS_PASSWORD");
// Realtime transport for the gameplay hop. KCP over UDP is the only one: unset or "kcp"
// is accepted, anything else (including "tcp") is fatal below, once a logger exists. The
// value is also what gets advertised to clients through the registry.
string? transportSetting = GetArg(args, "--transport") ?? Env(ServerEnv.Transport);
bool transportOk = TransportKind.ResolveConfigured(transportSetting, out string transport, out string? transportError);
// KCP flood-protection overrides. Unset keeps the compiled defaults
// (KcpListenerOptions.Default); a set value that does not parse as a positive number is
// fatal rather than silently ignored.
string? kcpMaxSessionsRaw = Env(ServerEnv.KcpMaxSessions);
string? kcpMaxSessionsPerIpRaw = Env(ServerEnv.KcpMaxSessionsPerIp);
string? kcpNewSessionsPerSecRaw = Env(ServerEnv.KcpNewSessionsPerSec);
string? kcpDatagramsPerSecRaw = Env(ServerEnv.KcpDatagramsPerSec);
// Pre-shared AES-256 key for KCP. The SAME variable and the same derivation as the
// Go side (backend/shared/transport): 64 hex chars are used verbatim, anything else
// is stretched with HKDF-SHA256. Empty = plaintext.
string transportKey = Env(TransportKind.KeyEnvVar) ?? "";
// Address ADVERTISED TO CLIENTS. The gateway returns it verbatim in
// MsgEnterWorldResp.ServerAddr, so it must be dialable BY THE CLIENT — which is not
// the listen address whenever a container maps ports (listen :9000, clients reach
// <host>:9200). Falls back to the listen address, which is correct for host mode.
string publicAddr = GetArg(args, "--public-addr") ?? Env(ServerEnv.PublicAddr) ?? addr;
// HOST ONLY, and Agones only. Replaces the host part of the address read from the Agones
// GameServer status while the PORT still comes from that status, because under
// portPolicy: Dynamic only Agones knows the port.
//
// Why this is not just GAMESERVER_PUBLIC_ADDR: status.address is the NODE address on the
// cluster network. Measured on k3d — the status reports 172.20.0.3 and a client cannot
// reach it (refused from WSL2, Test-NetConnection False from Windows), while 127.0.0.1,
// which the k3d serverlb publishes, answers from both. The host is a deployment fact the
// cluster cannot know; the port is one only the cluster knows. Hence two knobs:
//
//   GAMESERVER_PUBLIC_ADDR   full host:port, used when Agones is OFF
//   GAMESERVER_ADVERTISE_HOST  host only,    used when Agones is ON and the status read worked
//
// Exactly one of them applies to any given deployment. Setting this one with Agones off
// does nothing at all — see the start-up warning below.
string? advertiseHost = GetArg(args, "--advertise-host") ?? Env(ServerEnv.AdvertiseHost);
// Hold the registry entry back until Agones reports this GameServer Allocated, instead of
// publishing it right after Ready. OFF by default: a fleet that has not been migrated must
// behave exactly as it did before this option existed. Agones only — with no sidecar there
// is no allocation to wait for, and gating on one would mean never registering (the server
// logs and ignores it in that case).
bool registerOnAllocated =
    HasFlag(args, "--register-on-allocated") || Env(ServerEnv.RegisterOnAllocated) == "true";

// The bounded join deadline for an instanced dungeon (ADR-26). A dungeon pod that is
// allocated and then never joined would otherwise sit Allocated forever — Agones does not
// reclaim an Allocated pod — and the replica is lost until an operator releases it by hand.
// Seconds; 0 disables it. Dungeon mode only; ignored on a map server. See
// ServerOptions.DungeonJoinDeadline for why the default is 90s and not the 30s join-token TTL.
TimeSpan joinDeadline =
    double.TryParse(
        GetArg(args, "--join-deadline-seconds") ?? Env(ServerEnv.JoinDeadlineSeconds),
        System.Globalization.NumberStyles.Float,
        System.Globalization.CultureInfo.InvariantCulture,
        out var jds) && jds >= 0
        ? TimeSpan.FromSeconds(jds)
        : ServerOptions.DefaultDungeonJoinDeadline;

// ── Logging ──

// GAMESERVER_LOG_LEVEL / GAMESERVER_LOG_FORMAT (flags --log-level / --log-format win). Strict
// like every knob below: a refused value is fatal, and since the logger it would be reported
// through is the one being configured, the Critical line is written with the defaults
// (json, Information) -- the same line a shipper would otherwise never see.
bool logSettingsOk = LogSettings.TryParse(
    GetArg(args, "--log-level") ?? Env(ServerEnv.LogLevel),
    GetArg(args, "--log-format") ?? Env(ServerEnv.LogFormat),
    out LogSettings logSettings, out string? logSettingsError);

using var loggerFactory = ServerLogging.CreateFactory(logSettings, gameId, mapId, serverId);
var logger = loggerFactory.CreateLogger("Program");

if (!logSettingsOk)
{
    logger.LogCritical("{Error}", logSettingsError);
    return 2;
}

// Reject invalid game identity before migrations, registration or any connections.
if (!gameOk)
{
    logger.LogCritical("{Error}", gameError);
    return 2;
}

// Refuse an invalid pool/concurrency budget before opening any database connections,
// including in migrate-only mode. A DSN-supplied pool size cannot bypass this budget.
if (!PersistenceSettings.TryParse(
        Env(ServerEnv.DbMaxPoolSize), Env(ServerEnv.SaveConcurrency),
        out int dbMaxPoolSize, out int saveConcurrency, out string? persistenceError))
{
    logger.LogCritical("invalid persistence configuration: {Error}", persistenceError);
    return 2;
}
logger.LogInformation("Persistence limits: DB max pool size {MaxPoolSize}, save concurrency {SaveConcurrency}",
    dbMaxPoolSize, saveConcurrency);

// An unknown GAMESERVER_REQUIRE_SGL_ID / GAMESERVER_SGL_MISMATCH value fails startup.
if (!sglKnobsOk)
{
    // Report every invalid knob, not just the first, so one restart fixes them all.
    if (sglKnobError is not null) logger.LogCritical("{Error}", sglKnobError);
    if (sglMismatchError is not null) logger.LogCritical("{Error}", sglMismatchError);
    return 2;
}
// Read once here: the provenance variables never change while the process runs, so /status
// serves this object instead of touching the environment per request.
var sglStatus = GameServer.Observability.SglStatus.From(
    Shared.GameLogic.SglIdentity.Id, Shared.GameLogic.SglIdentity.Version,
    requireSglId, sglMismatch, Env);
logger.LogInformation(
    "SGL identity {SglId} version {SglVersion} (tree {SglTreeId}, tree kind {SglTreeIdKind}, " +
    "build {BuildId}): joins without sgl_id are {Unidentified}, mismatched joins are {Mismatch} " +
    "(GAMESERVER_REQUIRE_SGL_ID, GAMESERVER_SGL_MISMATCH)",
    sglStatus.Id,
    sglStatus.Version,
    sglStatus.TreeId,
    sglStatus.TreeIdKind,
    sglStatus.BuildId,
    requireSglId ? "refused" : "admitted and counted",
    sglMismatch == SglMismatchPolicy.Warn ? "admitted with a warning" : "refused");

// A server that cannot speak the transport its clients will dial must not get as far
// as migrations, registration or Agones Ready.
if (!transportOk)
{
    logger.LogCritical("{Error}", transportError);
    return 2;
}

// Analytics export (ADR 0004): ANALYTICS_PLAYER_KEY / ANALYTICS_STREAM_MAXLEN. Strict like
// every knob here: a present but malformed value is fatal. Unset or empty key = disabled,
// which is valid. The error text names the variable and never contains the key value, and
// nothing here logs the settings beyond their redacted form.
if (!AnalyticsSettings.TryParse(
        Env(AnalyticsSettings.PlayerKeyEnv), Env(AnalyticsSettings.StreamMaxLenEnv),
        out AnalyticsSettings analyticsSettings, out string? analyticsError))
{
    logger.LogCritical("invalid analytics configuration: {Error}", analyticsError);
    return 2;
}

static bool TryParseOptionalPositive(string? raw, out double? value)
{
    value = null;
    if (raw == null) return true;
    if (!double.TryParse(raw, System.Globalization.NumberStyles.Float,
            System.Globalization.CultureInfo.InvariantCulture, out double v) || v <= 0 || double.IsNaN(v) || double.IsInfinity(v))
        return false;
    value = v;
    return true;
}

KcpListenerOptions kcpLimits;
{
    if (!TryParseOptionalPositive(kcpMaxSessionsRaw, out double? maxSessions) ||
        !TryParseOptionalPositive(kcpMaxSessionsPerIpRaw, out double? maxPerIp) ||
        !TryParseOptionalPositive(kcpNewSessionsPerSecRaw, out double? newPerSec) ||
        !TryParseOptionalPositive(kcpDatagramsPerSecRaw, out double? dgPerSec) ||
        !KcpListenerOptions.TryFromOverrides(
            maxSessions is { } ms ? (int)Math.Min(ms, int.MaxValue) : null,
            maxPerIp is { } mp ? (int)Math.Min(mp, int.MaxValue) : null,
            newPerSec, dgPerSec, out kcpLimits, out string? kcpError))
    {
        logger.LogCritical(
            "invalid KCP limit configuration ({MaxSessions}={V1}, {PerIp}={V2}, {NewRate}={V3}, {DgRate}={V4}): " +
            "each must be a positive number when set",
            ServerEnv.KcpMaxSessions, kcpMaxSessionsRaw, ServerEnv.KcpMaxSessionsPerIp, kcpMaxSessionsPerIpRaw,
            ServerEnv.KcpNewSessionsPerSec, kcpNewSessionsPerSecRaw, ServerEnv.KcpDatagramsPerSec, kcpDatagramsPerSecRaw);
        return 2;
    }
}

if (!GameServer.Server.AoiSettings.TryCreate(
        aoiRadiusRaw, mapWidth, mapHeight,
        out GameServer.Server.AoiSettings? aoiParsed, out string? aoiError))
{
    // Same fail-fast rule as the simulation rates below, for the same reason.
    // Validated here rather than beside the other parsing because it needs a logger and
    // the startup banner needs it: a value refused after the banner has already claimed a
    // configuration is a value the operator reads twice and believes the first time.
    logger.LogCritical("invalid area-of-interest configuration: {Error}", aoiError);
    return 2;
}

GameServer.Server.AoiSettings aoi = aoiParsed!;

// Enemy AI. Same fail-fast rule, and for the sharpest version of the reason: these knobs
// decide how many entities exist and where they go, so a value that silently fell back to
// its default gives the operator the fight they were trying to change while every counter
// on /status reports a healthy server. Parsed here, before the banner, so the banner
// cannot claim a configuration that was refused.
if (!GameServer.Scaffolding.EnemyAiSettings.TryCreate(
        Env,
        Shared.GameLogic.Components.MapBounds.FromSize(mapWidth, mapHeight),
        out GameServer.Scaffolding.EnemyAiSettings? enemyAiParsed, out string? enemyAiError))
{
    logger.LogCritical("invalid enemy AI configuration: {Error}", enemyAiError);
    return 2;
}

GameServer.Scaffolding.EnemyAiSettings enemyAi = enemyAiParsed!;

// Synthetic players. Default OFF (GAMESERVER_BOTS unset or 0), so a normal deployment is
// untouched; same strict parse as everything else here.
if (!GameServer.Scaffolding.BotSettings.TryCreate(
        Env,
        Shared.GameLogic.Components.MapBounds.FromSize(mapWidth, mapHeight),
        out GameServer.Scaffolding.BotSettings? botsParsed, out string? botsError))
{
    logger.LogCritical("invalid bot configuration: {Error}", botsError);
    return 2;
}

GameServer.Scaffolding.BotSettings bots = botsParsed!;

// Spawn scatter (rpg-mmo-server#469). Strict: a typo must not silently stack every player on
// the spawn point again.
float spawnScatter = ServerDefaults.SpawnScatter;
string? spawnScatterRaw = Env(ServerEnv.SpawnScatter);
if (!string.IsNullOrWhiteSpace(spawnScatterRaw))
{
    if (!float.TryParse(spawnScatterRaw.Trim(), System.Globalization.NumberStyles.Float,
            System.Globalization.CultureInfo.InvariantCulture, out spawnScatter)
        || !float.IsFinite(spawnScatter) || spawnScatter < 0f || spawnScatter > 50f)
    {
        logger.LogCritical("invalid {Name}={Value}: expected a number of world units in 0..50",
            ServerEnv.SpawnScatter, spawnScatterRaw);
        return 2;
    }
}

// /debug/entities (dev/test only, see ServerEnv.DebugEntities). Strict like every knob above:
// a typo that silently left it off would make a test run report "no server positions" for a
// reason that names nothing.
bool debugEntities;
switch (Env(ServerEnv.DebugEntities)?.Trim().ToLowerInvariant())
{
    case null or "" or "off" or "false" or "0":
        debugEntities = false;
        break;
    case "on" or "true" or "1":
        debugEntities = true;
        break;
    default:
        logger.LogCritical(
            "invalid {Name}={Value}: expected on/off (true/false, 1/0)",
            ServerEnv.DebugEntities, Env(ServerEnv.DebugEntities));
        return 2;
}

// Snapshot delivery trace (dev/test only, see ServerEnv.SnapshotTrace, #473). A path that
// cannot be opened is fatal rather than a silent "off": a test run that asked for a trace and
// got none would report a clean server for a reason that names nothing.
// The same knob also turns on the two KCP files next to it (no knob of their own):
// <path>.delivery.csv, one line per tracked snapshot frame as KCP sent and acknowledged it,
// and <path>.kcp.csv, one line per live KCP connection per 1 Hz sample.
SnapshotTrace? snapshotTrace = null;
SnapshotDeliveryTrace? snapshotDeliveryTrace = null;
KcpSampleTrace? kcpSampleTrace = null;
string? snapshotTracePath = Env(ServerEnv.SnapshotTrace)?.Trim();
if (!string.IsNullOrEmpty(snapshotTracePath))
{
    string openingPath = snapshotTracePath;
    try
    {
        snapshotTrace = SnapshotTrace.Open(openingPath);
        openingPath = SnapshotTrace.DeliveryPathFor(snapshotTracePath);
        snapshotDeliveryTrace = SnapshotDeliveryTrace.Open(openingPath);
        openingPath = SnapshotTrace.KcpSamplePathFor(snapshotTracePath);
        kcpSampleTrace = KcpSampleTrace.Open(openingPath);
    }
    catch (Exception ex) when (ex is IOException or UnauthorizedAccessException or ArgumentException or NotSupportedException)
    {
        snapshotTrace?.Dispose();
        snapshotDeliveryTrace?.Dispose();
        logger.LogCritical("invalid {Name}={Value}: cannot create the trace file {Path}: {Error}",
            ServerEnv.SnapshotTrace, snapshotTracePath, openingPath, ex.Message);
        return 2;
    }
    logger.LogWarning(
        "{Name} is set: writing one CSV line per sent snapshot per connection to {Path}, " +
        "per-frame KCP delivery to {DeliveryPath} and 1 Hz KCP session samples to {KcpPath}. " +
        "Dev/test diagnostics; leave it unset in production",
        ServerEnv.SnapshotTrace, snapshotTracePath, snapshotDeliveryTrace.Path, kcpSampleTrace.Path);
}

if (!GameServer.Server.ImportanceSettings.TryCreate(
        GetArg(args, "--importance") ?? Env(GameServer.Server.ImportanceSettings.EnvVar),
        Env,
        out GameServer.Server.ImportanceSettings? importanceParsed, out string? importanceError))
{
    // Fail fast for the same reason as the rates and the AOI radius: a server whose
    // replication policy silently differs from the manifest that deployed it is a server
    // nobody can reason about from the outside.
    logger.LogCritical("invalid replication-importance configuration: {Error}", importanceError);
    return 2;
}

GameServer.Server.ImportanceSettings importance = importanceParsed!;

if (!GameServer.Server.ReplicationSchedule.TryCreate(
        GetArg(args, "--replication-schedule") ?? Env(GameServer.Server.ReplicationSchedule.EnvVar),
        importance.Enabled,
        // The raw configured rates: a schedule's bands only mean something next to the rate
        // that serves them, and at some rates they collapse into one. SimulationRates has
        // not validated these yet, so the gate skips unusable values rather than shadowing
        // the rate validator's own message.
        criticalHz,
        worldHz,
        out GameServer.Server.ReplicationSchedule? scheduleParsed, out string? scheduleError))
{
    logger.LogCritical("invalid replication schedule: {Error}", scheduleError);
    return 2;
}

GameServer.Server.ReplicationSchedule replicationSchedule = scheduleParsed!;

// Field-level delta kill switch. Parsed strictly rather than with the usual
// `Env("X") != "false"` shape, because that idiom reads every typo as ON: an operator who
// writes GAMESERVER_FIELD_DELTA=off gets the feature they were trying to disable, and the
// measurement they took to compare against it is quietly of the same arm twice. This is a
// toggle whose entire purpose is producing an honest control, so a value it does not
// understand is a configuration error, not a default.
string? fieldDeltaRaw = GetArg(args, "--field-delta") ?? Env(ServerEnv.FieldDelta);
bool fieldDelta;
switch (fieldDeltaRaw?.Trim().ToLowerInvariant())
{
    case null or "":
    case "1" or "true" or "on" or "yes":
        fieldDelta = true;
        break;
    case "0" or "false" or "off" or "no":
        fieldDelta = false;
        break;
    default:
        logger.LogCritical(
            "invalid GAMESERVER_FIELD_DELTA {Value}: expected one of on/true/1/yes or off/false/0/no",
            fieldDeltaRaw);
        return 2;
}


// Resolved once so a bad AGONES_SDK_HTTP_PORT warns once rather than in both the
// start-up banner and the SDK constructor. Meaningless when useAgones is false.
int agonesPort = useAgones ? HttpAgonesSdk.ResolvePort(logger) : HttpAgonesSdk.DefaultPort;

logger.LogInformation("GameServer .NET starting");
logger.LogInformation("  Mode:      {Mode}", mode);
if (GameServerHost.IsDungeonMode(mode) && explicitMapId == null)
{
    logger.LogWarning(
        "  Dungeon mode with no map id configured, so the default '{MapId}' applies. This " +
        "is expected on a dungeon fleet, which pins no GAMESERVER_MAP_ID: the value is " +
        "recorded in this pod's servers:id: hash and NOWHERE ELSE. A dungeon server does " +
        "not join servers:map:, so it cannot be found by map lookup and cannot become a " +
        "second live server for '{MapId}' (ADR-26 decision 8).",
        mapId, mapId);
}
if (GameServerHost.IsDungeonMode(mode))
{
    logger.LogInformation(
        joinDeadline > TimeSpan.Zero
            ? "  Join deadline: {Deadline}s — an instance whose party never arrives releases itself (ADR-26)"
            : "  Join deadline: DISABLED — an instance whose party never arrives will hold its Agones allocation forever (ADR-26)",
        joinDeadline.TotalSeconds);
}
logger.LogInformation("  Address:   {Addr}", addr);
logger.LogInformation("  Transport: {Transport}/udp{Encryption}", transport,
    string.IsNullOrWhiteSpace(transportKey) ? " (UNENCRYPTED)" : " (AES-256)");
logger.LogInformation("  KCP limits: {Limits}", kcpLimits);
logger.LogInformation("  MapId:     {MapId}", mapId);
logger.LogInformation("  ServerId:  {ServerId}", serverId);
logger.LogInformation("  GameId:    {GameId}", gameId);
logger.LogInformation("  Capacity:  {Capacity}", capacity);
logger.LogInformation("  Handshake: {Pending} pending max, {Timeout}ms deadline",
    maxPendingHandshakes, handshakeTimeoutMs);
logger.LogInformation("  Inputs:    {PerTick}/connection/tick, {Total} world-wide",
    maxInputsPerTick, maxPendingInputs > 0 ? maxPendingInputs.ToString() : $"{capacity}x{maxInputsPerTick}");
logger.LogInformation("  SimRates:  {Rates}", $"critical={criticalHz}Hz world={worldHz}Hz background={backgroundHz}Hz");
logger.LogInformation("  Snapshots: {Mode}", keyframeInterval > 0
    ? $"delta, keyframe every {keyframeInterval} snapshots"
    : "full every tick (delta disabled)");
logger.LogInformation("  MapSize:   {Width}x{Height} world units (centered on origin)", mapWidth, mapHeight);
logger.LogInformation("  AOI:       {Aoi}", aoi);
logger.LogInformation(
    "  Enemies:   {Enemies}",
    enableEnemySpawner ? enemyAi.ToString() : "OFF (GAMESERVER_ENEMIES=false)");
logger.LogInformation("  Bots:      {Bots}", bots);
if (bots.Enabled)
{
    // Said once, loudly, at the moment it becomes true. Bots are player-type entities, and
    // somebody reading a player count or a snapshot without knowing they are on will
    // conclude the server has users it does not have.
    logger.LogWarning(
        "{Count} SYNTHETIC PLAYERS are active (GAMESERVER_BOTS). They are real player " +
        "entities in the world and in every snapshot — enemies chase them, clients render " +
        "them, and they attack. They are NOT persisted, hold no connection and occupy no " +
        "capacity, so `players_online` counts real clients only and will read lower than " +
        "the map looks. This is a development and demo setting.",
        bots.Count);

    if (enableEnemySpawner)
    {
        // The compounding effect, computed rather than left to be discovered from a
        // snapshot size: bots are players to the enemy spawner, so the cap they buy is the
        // per-player allowance times the whole synthetic population.
        logger.LogWarning(
            "With those bots the enemy population cap is {Cap} before a single real player " +
            "joins ({Base} + {PerPlayer} x {Bots}). Lower GAMESERVER_ENEMY_MAX_PER_PLAYER if " +
            "that is more world than this box or this map should carry.",
            enemyAi.EffectiveMaxEnemies(bots.Count), enemyAi.MaxEnemies,
            enemyAi.MaxEnemiesPerPlayer, bots.Count);
    }
}
logger.LogInformation("  Importance:{Importance}", " " + importance);
logger.LogInformation("  Schedule:  {Schedule}", replicationSchedule.Describe(worldHz));
logger.LogInformation(
    "  FieldDelta: {FieldDelta}",
    fieldDelta
        ? "on — unchanged fields suppressed for protocol-2 protobuf clients"
        : "OFF — every field sent on every entity (GAMESERVER_FIELD_DELTA)");
if (aoi.CoversWholeMap)
{
    // Not a refusal: legitimate in a small dungeon instance, a mistake on an open map, and
    // the server cannot tell which it is looking at. Said once, at the moment it becomes
    // true, rather than left to be inferred from a bandwidth graph.
    logger.LogWarning(
        "AOI radius {Radius} reaches every corner of a {Width}x{Height} map, so interest " +
        "management filters nothing: every entity appears in every snapshot for every " +
        "client, and downstream bandwidth is O(entities x players).",
        aoi.Radius, mapWidth, mapHeight);
}
logger.LogInformation("  Agones:    {Agones}", useAgones
    ? $"HTTP sidecar at localhost:{agonesPort}"
    : "disabled (no-op SDK)");
if (useAgones)
{
    logger.LogInformation("  Advertise: {Advertise}",
        string.IsNullOrWhiteSpace(advertiseHost)
            ? "host from the Agones GameServer status (GAMESERVER_ADVERTISE_HOST unset), port from Agones"
            : $"host '{advertiseHost}' (GAMESERVER_ADVERTISE_HOST), port from Agones");
}
logger.LogInformation("  Register:  {Register}",
    registerOnAllocated && useAgones
        ? "on Agones Allocated (a Ready-but-unallocated pod holds no registry entry)"
        : registerOnAllocated
            ? "at startup (GAMESERVER_REGISTER_ON_ALLOCATED set but Agones is disabled -- IGNORED)"
            : "at startup, right after Ready (default)");
// ── The Nakama hop's trust decision (ADR-24) ──
//
// Three settings have to agree and none of them implies another: whether Nakama
// terminates TLS, whether NAKAMA_URL says https, and whether this server has the
// certificate. Every disagreement below is refused or named out loud rather than
// discovered as a reward RPC that silently stopped working.
bool nakamaIsHttps = nakamaUrl is not null &&
    nakamaUrl.StartsWith("https://", StringComparison.OrdinalIgnoreCase);
HttpMessageHandler? nakamaHttpHandler = null;
byte[]? nakamaPinnedCertificate = null;
string nakamaTrust = "n/a";

if (!string.IsNullOrWhiteSpace(nakamaTlsPinPath))
{
    if (string.IsNullOrWhiteSpace(nakamaUrl))
    {
        logger.LogWarning("NAKAMA_TLS_PIN is set but NAKAMA_URL is not -- there is no Nakama hop to pin. Ignored.");
    }
    else if (!nakamaIsHttps)
    {
        // Refused, not downgraded. A pin against a plaintext URL is an operator who
        // believes this hop is protected and is wrong about it, and the whole point of
        // ADR-24's "set together or not at all" is that half-configured fails loudly.
        logger.LogCritical(
            "NAKAMA_TLS_PIN is set but NAKAMA_URL is '{Url}', which is not https -- refusing to start. " +
            "Pinning a certificate on a plaintext hop protects nothing while reading as though it does. " +
            "Move NAKAMA_URL to https:// (Nakama must be running NAKAMA_TLS_CERT/_KEY), or unset the pin.",
            nakamaUrl);
        return 2;
    }
    else
    {
        try
        {
            byte[] pin = GameServer.Nakama.NakamaTlsPin.LoadDerFromPemFile(nakamaTlsPinPath);
            nakamaPinnedCertificate = pin;
            nakamaHttpHandler = GameServer.Nakama.NakamaTlsPin.CreatePinnedHandler(pin);
            nakamaTrust = $"pinned to {nakamaTlsPinPath} (sha256:{GameServer.Nakama.NakamaTlsPin.Fingerprint(pin)})";
        }
        catch (Exception ex)
        {
            // Fatal rather than a fall back to platform validation. Falling back would be
            // the safe DIRECTION -- it refuses a self-signed Nakama -- but it turns "your
            // pin file is wrong" into "every reward RPC fails with a certificate error",
            // which is a much longer walk to the same answer.
            logger.LogCritical(ex,
                "NAKAMA_TLS_PIN='{Path}' could not be loaded -- refusing to start.", nakamaTlsPinPath);
            return 2;
        }
    }
}
else if (nakamaIsHttps)
{
    nakamaTrust = "platform trust store (no NAKAMA_TLS_PIN) -- a self-signed Nakama WILL be refused";
}
else if (!string.IsNullOrWhiteSpace(nakamaUrl))
{
    nakamaTrust = "none -- PLAINTEXT hop, the http_key crosses it in a URL query string";
}

logger.LogInformation("  Nakama:    {Nakama}", string.IsNullOrWhiteSpace(nakamaUrl) ? "disabled (NAKAMA_URL unset)" : nakamaUrl);
if (!string.IsNullOrWhiteSpace(nakamaUrl))
{
    logger.LogInformation("  NakamaTLS: {Trust}", nakamaTrust);
}
logger.LogInformation("  Metrics:   {Metrics}", string.IsNullOrWhiteSpace(metricsAddr) ? "disabled" : metricsAddr);
logger.LogInformation("  GameDB:    {GameDb}",
    string.IsNullOrWhiteSpace(gameDbUrl) ? "memory" : PostgresPlayerStore.MaskDsn(gameDbUrl));
logger.LogInformation("  Registry:  {Registry}",
    string.IsNullOrWhiteSpace(redisAddr)
        ? "disabled (REDIS_ADDR unset -- the gateway will NOT find this server)"
        : $"redis {redisAddr}, advertising '{publicAddr}' ({transport})");
logger.LogInformation("  Events:    {Events}",
    string.IsNullOrWhiteSpace(redisAddr)
        ? "noop (REDIS_ADDR unset -- cross-server events are discarded)"
        : $"redis streams {redisAddr} -> {RedisEventStream.KeyPrefix}{EventStreams.Game}");
logger.LogInformation("  Kicks:     {Kicks}",
    string.IsNullOrWhiteSpace(redisAddr)
        ? "disabled (REDIS_ADDR unset -- duplicate-login supersede events are never acted on)"
        : $"consuming {RedisKickConsumer.StreamKey} as group {RedisKickConsumer.GroupPrefix}{serverId}");
// A HOSTLESS advertised address (empty, 0.0.0.0, :: or [::] as the host part) is
// not dialable by a client: the gateway hands the value back verbatim, so only
// clients that rewrite it to loopback themselves will connect (a C# socket dial
// throws outright). Two shapes reach here and both deserve a word, but they are
// not equally wrong:
//   - unset, so publicAddr fell back to the listen address. Correct for host-mode
//     deploys, wrong in a container with a published port. Informational.
//   - explicitly SET and still hostless. The operator meant to advertise a mapped
//     port but omitted the host, so it is wrong in every topology. A real warning.
// Never fatal either way: the comment on publicAddr above documents that a bare
// listen address IS correct for host mode, so refusing to start or to register
// would break a supported topology.
// Under Agones the hostless value is EXPECTED and is not the value that gets registered:
// the host server reads the assigned address from the sidecar between Ready and
// registration and advertises that instead (ADR-15 decision 2, option A). Saying
// "clients will fail to connect" here would be wrong and would train operators to
// ignore the line in the one topology where it still means something.
// Set but inert: GAMESERVER_ADVERTISE_HOST only ever applies on the Agones path. Silence
// here would leave an operator believing they had configured the advertised address while
// the server advertised something else entirely.
if (!string.IsNullOrWhiteSpace(advertiseHost) && !useAgones)
{
    logger.LogWarning(
        "  GAMESERVER_ADVERTISE_HOST is set to '{Host}' but Agones is disabled, so it is " +
        "IGNORED — it only replaces the host of an address read from the Agones GameServer " +
        "status. Without Agones the advertised address is GAMESERVER_PUBLIC_ADDR " +
        "(currently '{PublicAddr}'), which takes a full host:port.",
        advertiseHost, publicAddr);
}

if (!string.IsNullOrWhiteSpace(redisAddr) && IsHostlessAddr(publicAddr) && useAgones)
{
    logger.LogInformation(
        "  The advertised address '{Addr}' has no host part, which is expected under Agones: " +
        "the address handed to clients is read from the GameServer status after Ready and " +
        "registered in its place. If that read fails, this value is registered instead and " +
        "clients will not be able to dial it.", publicAddr);
}
else if (!string.IsNullOrWhiteSpace(redisAddr) && !useAgones && AdvertisedAddress.IsLoopbackHost(publicAddr))
{
    logger.LogWarning(
        "  GAMESERVER_PUBLIC_ADDR is set to '{PublicAddr}', which is a loopback address. " +
        "Clients on other machines cannot reach it; set it to a host or IP reachable by clients. " +
        "Loopback is valid for local development.", publicAddr);
}
else if (!string.IsNullOrWhiteSpace(redisAddr) && IsHostlessAddr(publicAddr))
{
    if (publicAddr == addr)
    {
        logger.LogInformation(
            "  GAMESERVER_PUBLIC_ADDR is unset, so clients will be handed the listen address '{Addr}'. " +
            "That is correct for host deployments; in containers with a published port, set it to " +
            "<host>:<published-port> or clients will fail to connect.", publicAddr);
    }
    else
    {
        logger.LogWarning(
            "  GAMESERVER_PUBLIC_ADDR is set to '{PublicAddr}', which has no host part. Clients are handed " +
            "that value verbatim and cannot dial it. Set it to <host>:<published-port> -- " +
            "'127.0.0.1:{Port}' for a local stack, '<public-host>:{Port}' on a VPS.",
            publicAddr, AddrPort(publicAddr), AddrPort(publicAddr));
    }
}

// ── Migrate-only mode (CD schema step) ──
//
// Applies pending migrations and exits. No listener, no tick loop, no metrics —
// this is meant to run as a one-shot step before the servers are (re)started, so
// the schema is already current by the time any of them boot.

if (migrateOnly)
{
    if (string.IsNullOrWhiteSpace(gameDbUrl))
    {
        logger.LogCritical("--migrate-only requires --game-db-url / GAME_DB_URL");
        return 2;
    }

    try
    {
        await using var migrateStore = await PostgresPlayerStore.ConnectAsync(
            gameDbUrl, CancellationToken.None, maxPoolSize: dbMaxPoolSize);
        var result = await migrateStore.MigrateAsync(CancellationToken.None, logger);
        logger.LogInformation("migrate-only complete ({Applied} applied, {Existing} already present)",
            result.Applied.Count, result.AlreadyApplied.Count);
        return 0;
    }
    catch (Exception ex)
    {
        logger.LogCritical(ex, "migration failed ({Dsn})", PostgresPlayerStore.MaskDsn(gameDbUrl));
        return 1;
    }
}

// ── Validate ──

if (!SimulationRates.TryCreate(criticalHz, worldHz, backgroundHz, out SimulationRates? simRates, out string? simError))
{
    // Fail fast, do not fall back. A server that silently substitutes a default for an
    // unusable rate is a server whose behaviour does not match its configuration, and the
    // operator has no way to find out — the same class of silent divergence as the tick
    // rate never reaching the client (#93).
    logger.LogCritical("invalid simulation rate configuration: {Error}", simError);
    return 2;
}

// TryCreate guarantees this on success; the local makes that guarantee visible to the
// compiler instead of asserting it at each use site.
SimulationRates simulationRates = simRates!;

if (sealedMode is not ("off" or "require"))
{
    logger.LogCritical(
        "unknown GAMESERVER_SEALED value {Value} (want \"off\" or \"require\"). There is no " +
        "\"preferred\" mode: a negotiable encryption setting is a downgrade attack with a " +
        "friendly name.", sealedMode);
    return 2;
}
#if CUSTOMER_COMMAND_TEST_HOOK
// Test-only (plan s15 cmd-roundtrip): this block exists only in a build made with
// -p:CustomerCommandTestHook=true, which no publish accepts. Strict parse like the other knobs.
bool installTestCustomerCommands;
switch (Environment.GetEnvironmentVariable("GAMESERVER_TEST_CUSTOMER_COMMANDS"))
{
    case null:
    case "":
    case "0":
        installTestCustomerCommands = false;
        break;
    case "1":
        installTestCustomerCommands = true;
        break;
    default:
        logger.LogCritical("invalid GAMESERVER_TEST_CUSTOMER_COMMANDS value (want 1 or 0/unset)");
        return 2;
}
#endif
var sealedRequirement = sealedMode == "require"
    ? GameServer.Net.Sealed.SealedRequirement.Required
    : GameServer.Net.Sealed.SealedRequirement.Disabled;

// Transport confidentiality posture, reported on EVERY boot. The configuration most likely
// to be deployed by accident (no TRANSPORT_KEY, so KCP in cleartext) must not be the one
// that says nothing. See TransportPosture.
var transportPosture = TransportPosture.For(transport, transportKey, addr);

if (transportPosture.Encrypted)
{
    // Still not silent when it is working: "encrypted but not authenticated" is a real
    // limitation an operator needs in front of them, not a footnote in a design doc.
    logger.LogInformation(
        "Transport posture: {Transport}, {Summary} (cipher={Cipher}, encrypted={Encrypted}, authenticated={Authenticated}, addr={Addr})",
        transportPosture.Transport, transportPosture.Summary, transportPosture.Cipher,
        transportPosture.Encrypted, transportPosture.Authenticated, addr);
}
else if (sealedRequirement == GameServer.Net.Sealed.SealedRequirement.Required)
{
    // The transport IS plaintext and the summary above is accurate about it -- but
    // "PLAINTEXT, set TRANSPORT_KEY" is the wrong thing to shout at an operator who has
    // already solved gameplay confidentiality a layer up, and better: the sealed session
    // is authenticated, which TRANSPORT_KEY's pre-shared key is not.
    //
    // Reported at Information rather than Warning for that reason, and it states what is
    // still readable rather than implying nothing is. A boot line that said "encrypted"
    // flat out would be the same overclaim as describing the client as verifying the
    // server's binding.
    logger.LogInformation(
        "Transport posture: {Transport}, {Summary} (cipher={Cipher}, encrypted={Encrypted}, authenticated={Authenticated}, addr={Addr}) " +
        "-- but a SEALED SESSION is required on the gameplay hop, so gameplay frames are encrypted and authenticated above this transport. " +
        "Still readable on the wire: the join handshake before the sealed session exists (MsgJoinToken and its reply, and the sealed hello exchange), " +
        "and the whole gateway hop.",
        transportPosture.Transport, transportPosture.Summary, transportPosture.Cipher,
        transportPosture.Encrypted, transportPosture.Authenticated, addr);
}
else
{
    logger.LogWarning(
        "Transport posture: {Transport}, {Summary} (cipher={Cipher}, encrypted={Encrypted}, authenticated={Authenticated}, addr={Addr}). " +
        "Set {KeyVar} (32-byte hex), or require the sealed session (GAMESERVER_SEALED=require).",
        transportPosture.Transport, transportPosture.Summary, transportPosture.Cipher,
        transportPosture.Encrypted, transportPosture.Authenticated, addr, TransportKind.KeyEnvVar);
}

// The sealed posture is reported on EVERY boot, for the same reason the transport posture
// is: the configuration most likely to be deployed by accident must not be the one that
// says nothing. `off` is now a deliberate choice, so it gets a line saying what that
// choice costs rather than silence.
if (sealedRequirement == GameServer.Net.Sealed.SealedRequirement.Required)
{
    logger.LogInformation(
        "Sealed session: REQUIRED (chacha20-poly1305 over authenticated X25519). Clients that cannot seal are refused: " +
        "a JSON client is closed after the join reply and no setting fixes it, and a protobuf client that sends no " +
        "sealed hello is closed at the handshake deadline. A Unity client must set NetworkSettings.RequireSealedSession.");
}
else
{
    logger.LogWarning(
        "Sealed session: OFF -- gameplay frames travel in the clear on this listener. This is not the default " +
        "(GAMESERVER_SEALED defaults to \"require\"); something set it to \"off\" for this process.");
}

// ── Per-pod identity (ADR-25) ──
//
// Generated here, once, in memory. NOT read from configuration and NOT persisted: there is
// deliberately no flag, no environment variable and no file path that can supply one,
// because the moment such a path exists somebody mounts a fleet-wide private key into the
// process most exposed to player-controlled input. Rotation is pod replacement -- the Fleet
// already does it on every scale, rollout and crash -- so there is nothing to roll here.
//
// Unconditional, not gated on `sealedRequirement`. The key is cheap, and publishing it even
// when this listener is not sealing keeps the registry entry uniform, so a gateway never has
// to explain why one entry has the field and another does not.
var serverIdentity = GameServer.Net.Sealed.ServerIdentity.Generate();

// Logged at every boot, like the transport and sealed postures, because a claim about
// identity that is not visible in the log is a claim nobody can check against a live pod.
// The line states the limit as well as the fact: this key reaches the client over the
// gateway hop, and while that hop is plaintext (ADR-23's TLS is implemented and off
// everywhere) a client that checks the signature has learned that its peer holds THIS key,
// not that this key is ours. An attacker on the client's path substitutes it in
// enter_world_resp and forges a signature that verifies.
logger.LogInformation(
    "Server identity: ed25519 {IdentityKey} -- generated for THIS POD at startup, never persisted, dies with the " +
    "process. Published to the registry as identity_key and handed to clients in enter_world_resp. A client can " +
    "verify the sealed handshake signature with it, but that proves the gameplay peer holds this key -- it is only " +
    "an identity guarantee once the gateway hop that delivers the key is itself authenticated (ADR-23 TLS, off " +
    "everywhere today). See ADR-25 decision 6.",
    serverIdentity.PublicKeyBase64);

// JOIN_TOKEN_SECRET is mandatory: a game server that cannot verify join tokens
// must not start, otherwise every client that tries to join gets a cryptic rejection.
if (string.IsNullOrEmpty(joinTokenSecret))
{
    logger.LogCritical("JOIN_TOKEN_SECRET is required but not set -- refusing to start. " +
                       "Set JOIN_TOKEN_SECRET to a dedicated secret (and the matching value on the gateway). " +
                       "Do not reuse the Nakama auth secret: a compromised game-server pod must not be able to forge auth tokens.");
    return 2;
}
var joinKeyring = JwtKeyring.Parse(joinTokenSecret);
if (!joinKeyring.IsValid)
{
    logger.LogCritical("JOIN_TOKEN_SECRET contains no usable secrets -- refusing to start");
    return 2;
}
logger.LogInformation("  JoinToken: JOIN_TOKEN_SECRET, {Count} key(s){Rotating}",
    joinKeyring.Count,
    joinKeyring.Count > 1 ? " -- rotation in progress, previous key(s) still accepted" : "");

// ── Metrics (OpenTelemetry -> Prometheus) ──

using var metrics = new GameMetrics(mapId, gameId: gameId);

// Published as gauges as well as on /status: a scrape must be able to answer "is this
// server encrypted" without a human reading a log line from boot time. Registered here,
// immediately after the meter exists, so no scrape can observe the default-constructed
// (unlabelled) state.
metrics.SetTransportPosture(
    transportPosture.Transport, transportPosture.Cipher,
    transportPosture.Encrypted, transportPosture.Authenticated);
await using var metricsEndpoint = MetricsEndpoint.TryStart(metricsAddr, metrics, serverId, logger);

// AFTER TryStart, never before: TryStart is what builds the MeterProvider, and a
// measurement recorded with nothing subscribed to the meter is silently dropped. Priming
// in the GameMetrics constructor looked right, passed its tests, and produced no series at
// all on a live scrape. See GameMetrics.PrimeCounters.
metrics.PrimeCounters();

// ── Game content (items, and whatever content types follow) ──
//
// Loaded and validated BEFORE the listener opens. A server that cannot vouch for its
// content refuses to start rather than serving an unknowable subset of the intended
// game: every downstream symptom — a missing item, a wrong stat, a loot table pointing
// at nothing — would otherwise be attributed to whichever system noticed first instead
// of to the file that was wrong.
//
// When nothing is configured the directory is found by walking up from the BINARY, not
// from the working directory. A relative default is resolved against the working
// directory, which belongs to whoever launched the process rather than to the deployment:
// it works under `dotnet run` from the module directory and fails everywhere else. It
// failed every integration test on first contact, because those launch the server from
// their own directory.
string? contentDir = GetArg(args, "--content-dir") ?? Env("CONTENT_DIR")
    ?? ContentLoader.ResolveDefaultDirectory();
CatalogSnapshot seed;
CatalogSnapshot content;
if (!int.TryParse(Env("GAMESERVER_CATALOG_POLL_SECONDS") ?? "30", out int catalogPollSeconds) ||
    catalogPollSeconds < 0 || (long)catalogPollSeconds * 1000 > uint.MaxValue - 1)
{
    logger.LogCritical("GAMESERVER_CATALOG_POLL_SECONDS must be a non-negative integer within the timer range (0 disables polling).");
    return 1;
}
// Each client owns its handler; catalog shutdown must not close the reward client's TLS connection pool.
using var catalogClient = string.IsNullOrWhiteSpace(nakamaUrl) ? null : new NakamaClient(
    nakamaUrl, nakamaHttpKey, loggerFactory.CreateLogger<NakamaClient>(),
    nakamaPinnedCertificate == null ? null : NakamaTlsPin.CreatePinnedHandler(nakamaPinnedCertificate), gameId);
if (contentDir == null)
{
    logger.LogCritical(
        "No content directory was configured and none was found by searching upward from {Base}. " +
        "Set --content-dir or CONTENT_DIR to the directory holding {File}.",
        AppContext.BaseDirectory, ContentLoader.ItemsFileName);
    return 1;
}

try
{
    seed = CatalogSnapshotFactory.LoadSeed(contentDir);
    content = await CatalogLoader.LoadBootAsync(seed, catalogClient, logger);
}
catch (ContentLoadException ex)
{
    // The message already enumerates every problem found, so it is logged as-is rather
    // than wrapped: re-describing it here would push the detail an author needs down
    // below a summary that says less.
    logger.LogCritical("{Message}", ex.Message);
    return 1;
}
GameManifestResult manifest = GameManifest.Check(contentDir, gameId);
if (manifest.Refusal != null)
{
    logger.LogCritical("{Message}", manifest.Refusal);
    return 1;
}
if (manifest.Warning != null)
    logger.LogWarning("{Message}", manifest.Warning);
else
    logger.LogInformation("Content manifest: game {GameId}, Shared.GameLogic version {Version} (server {ServerVersion})",
        manifest.GameId, manifest.Version, GameManifest.CompiledSharedGameLogicVersion);

// ── Map geometry (ADR-28) ──
//
// content/maps/<map_id>.json when it exists; the flat protocol 2 world inside the configured
// size when it does not. A map file that exists but does not parse or validate refuses the
// boot, exactly as content does: the client predicts against the same geometry.
GameServer.Gameplay.MapLoadResult map;
try
{
    map = GameServer.Gameplay.MapLoader.Load(
        contentDir, mapId, Shared.GameLogic.Components.MapBounds.FromSize(mapWidth, mapHeight));
}
catch (GameServer.Gameplay.MapLoadException ex)
{
    logger.LogCritical("{Message}", ex.Message);
    return 1;
}

if (map.FromFile)
{
    logger.LogInformation(
        "Map geometry loaded from {Path}: bounds {Bounds}, {Boxes} boxes, {Spawns} spawns, {Portals} portals, heightfield {HasHeightfield}",
        map.Path, map.Geometry.Bounds, map.Geometry.Boxes.Length, map.Geometry.Spawns.Length,
        map.Geometry.Portals.Length, map.Geometry.HeightField != null);

    // The map's bounds are the play area now; enemies and bots must be placed inside the
    // same rectangle the motor clamps to, so their settings are rebuilt against it.
    if (GameServer.Scaffolding.EnemyAiSettings.TryCreate(Env, map.Geometry.Bounds, out var mapEnemyAi, out _))
        enemyAi = mapEnemyAi!;
    if (GameServer.Scaffolding.BotSettings.TryCreate(Env, map.Geometry.Bounds, out var mapBots, out _))
        bots = mapBots!;
}
else
{
    logger.LogInformation("No map file for {MapId}; flat world {Width}x{Height} (protocol 2 geometry)",
        mapId, mapWidth, mapHeight);
}

seed = CatalogSnapshotFactory.WithVendorPoints(seed, mapId, map.Vendors);
content = CatalogSnapshotFactory.WithVendorPoints(content, mapId, map.Vendors);
var liveCatalog = new LiveCatalog(content);
logger.LogInformation(
    "Content loaded from {Dir}: catalog version {Version}, source {Source}, {Items} items, " +
    "{Abilities} abilities, {Stats} stats, {Statuses} statuses, {Loot} loot tables, hash {Hash}",
    contentDir, content.Version, content.Source, content.Content.ItemCount, content.Content.AbilityCount,
    content.Content.StatCount, content.Content.StatusCount, content.Loot.Count, content.ContentHash);

// ── Player store (postgres when GAME_DB_URL is set, otherwise in-memory) ──

IPlayerStore playerStore = new MemoryPlayerStore();
PostgresPlayerStore? postgresStore = null;
SchemaState schemaState = SchemaState.None;
// Character store (ADR-31): chosen with the player store, sharing its pool. Joins load the
// character named by the join token's cid through it, and the save sweep writes
// character_state (plus the legacy player_states row for an account's default character).
ICharacterStore characterStore = new MemoryCharacterStore(playerStore);
IEconomyOutbox economyOutbox = new MemoryEconomyOutbox();

if (!string.IsNullOrWhiteSpace(gameDbUrl))
{
    // Fail fast: a configured-but-unreachable database must not silently degrade
    // to a memory store, which would lose player state without any signal.
    try
    {
        postgresStore = await PostgresPlayerStore.ConnectAsync(
            gameDbUrl, CancellationToken.None, maxPoolSize: dbMaxPoolSize);
        var migrationResult = await postgresStore.MigrateAsync(CancellationToken.None, logger);
        schemaState = SchemaCompat.Report(logger, migrationResult);
        playerStore = postgresStore;
        characterStore = PostgresCharacterStore.Over(postgresStore);
        economyOutbox = PostgresEconomyOutbox.Over(postgresStore);
        logger.LogInformation("using postgres player store ({Dsn})", PostgresPlayerStore.MaskDsn(gameDbUrl));
    }
    catch (Exception ex)
    {
        logger.LogCritical(ex, "postgres player store unavailable ({Dsn}) -- refusing to start",
            PostgresPlayerStore.MaskDsn(gameDbUrl));
        if (postgresStore is not null) await postgresStore.DisposeAsync();
        return 1;
    }
}
else
{
    logger.LogInformation("using in-memory player store (GAME_DB_URL unset -- state is lost on restart)");
}
metrics.SetSchemaAhead(schemaState.Ahead);

// ── Server registry (self-registration + heartbeat) ──
//
// Connecting never blocks startup and never fails it: the multiplexer is built with
// AbortOnConnectFail=false, so a server booting while Redis is down still comes up
// and registers itself as soon as Redis is reachable.

RedisServerRegistry? serverRegistry = null;
RegistrationOptions? registrationOptions = null;
if (!string.IsNullOrWhiteSpace(redisAddr))
{
    try
    {
        serverRegistry = await RedisServerRegistry.ConnectAsync(
            redisAddr, redisPassword, RegistryDefaults.HeartbeatTtl,
            loggerFactory.CreateLogger<RedisServerRegistry>());
        registrationOptions = new RegistrationOptions
        {
            ServerId = serverId,
            GameId = gameId,
            MapId = mapId,
            PublicAddr = publicAddr,
            Transport = transport,
            Capacity = capacity,
            Ttl = RegistryDefaults.HeartbeatTtl,
            // ADR-25. Rebuilt into every registration AND every heartbeat repair, so an
            // entry that Redis lost and the loop re-created is never missing the key.
            IdentityKey = serverIdentity.PublicKeyBase64
        };
    }
    catch (Exception ex)
    {
        // Deliberately non-fatal: a registry outage must not take the map offline for
        // players already connected, and the heartbeat loop cannot retry a connection
        // that was never created — so log loudly and run unregistered.
        logger.LogError(ex,
            "Could not connect to Redis at {Addr}; running WITHOUT self-registration, " +
            "so the gateway will not hand any client to this server", redisAddr);
    }
}

// ── Event stream (cross-server events, ADR-5) ──
//
// Redis-backed when REDIS_ADDR is configured — the same selector as the registry above,
// because it is the same Redis (deploy manifests pass one REDIS_ADDR/REDIS_PASSWORD pair
// to the gameserver container). Noop otherwise. The stream holds its OWN multiplexer
// rather than sharing the registry's: the registry deregisters during host drain while
// the event stream flushes after it, and independent lifetimes cost one idle connection.
// Like the registry, a failure here is deliberately non-fatal: events are telemetry/feed
// (the authoritative reward path is the kill batcher), so the map must not stay offline
// for want of them.

RedisEventStream? redisEventStream = null;
if (!string.IsNullOrWhiteSpace(redisAddr))
{
    try
    {
        redisEventStream = await RedisEventStream.ConnectAsync(
            redisAddr, redisPassword,
            loggerFactory.CreateLogger<RedisEventStream>(), metrics);
    }
    catch (Exception ex)
    {
        logger.LogError(ex,
            "Could not build the Redis event stream for {Addr}; falling back to Noop, " +
            "so cross-server events from this server are DISCARDED", redisAddr);
    }
}

// ── Analytics emitter (events:analytics, ADR 0004) ──
//
// Same REDIS_ADDR/REDIS_PASSWORD as the event stream above, but its own RedisEventStream
// instance (own multiplexer, MAXLEN ~ ANALYTICS_STREAM_MAXLEN, queue 4096 drop-oldest), so
// analytics can never crowd events:game. The gateway never reads this stream. Disabled
// (every offered event counted no_sink) when the key or Redis is missing, or when the
// stream cannot be built; never fatal, like the event stream. Disposed after the server.
AnalyticsEmitter analytics = await AnalyticsEmitter.CreateAsync(
    analyticsSettings, redisAddr, redisPassword, gameId, loggerFactory, metrics);

// ── Agones SDK ──

// ADR-14 decision 1: the real client speaks the sidecar's HTTP interface, not gRPC, so the
// module keeps its NativeAOT and no-external-dependencies rules. Off by default and
// selected only by --agones / AGONES_ENABLED=true; the no-op branch is byte-for-byte the
// behaviour that shipped before, including no health loop (the host skips it when the SDK
// reports IsEnabled == false).
IAgonesSdk agonesSdk = useAgones
    ? new HttpAgonesSdk(loggerFactory.CreateLogger<HttpAgonesSdk>(), $"http://localhost:{agonesPort}/")
    : new NoopAgonesSdk();

// ── Build server options ──

// The enemy phase, once the factory below has built it. Captured so /status can publish
// what enemy-side combat has actually done: the counters live on the phase, and the phase
// is created inside the server's constructor because it needs the world the server owns.
// Null while the server is being constructed and for a build with GAMESERVER_ENEMIES=false,
// which the status assembly reads as zero rather than as a missing field.
GameServer.Scaffolding.EnemySpawner? enemyPhase = null;

// The debug kill hook (POST /debug/kill) when GAMESERVER_DEBUG_ENTITIES is on: the queue the
// HTTP thread fills and the tick drains, and the resolver it kills through, read back from the
// server once the server exists. Both stay null otherwise.
GameServer.Scaffolding.DebugKillQueue? debugKills = debugEntities ? new GameServer.Scaffolding.DebugKillQueue() : null;
GameServer.Gameplay.CombatResolver? debugKillCombat = null;

var options = new ServerOptions
{
    SpawnScatter = spawnScatter,
    ServerAddr = addr,
    Transport = transport,
    TransportKey = transportKey,
    KcpLimits = kcpLimits,
    ServerId = serverId,
    GameId = gameId,
    MapId = mapId,
    Mode = mode,
    TickRate = tickRate,
    SimulationRates = simulationRates,
    KeyframeInterval = keyframeInterval,
    GatherWorkers = gatherWorkers,
    MapBounds = map.Geometry.Bounds,
    Capacity = capacity,
    MaxPendingHandshakes = maxPendingHandshakes,
    MinProtocolVersion = minProtocolVersion,
    RequireSglId = requireSglId,
    SglMismatch = sglMismatch,
    // The same database the /content endpoint serves. Abilities have to resolve against
    // exactly the set the client downloaded, or a cast the client believes in is refused as
    // "unknown ability" — the hash on both sides is what makes that checkable.
    Content = content.Content,
    Geometry = map.Geometry,
    Loot = content.Loot,
    HandshakeTimeout = TimeSpan.FromMilliseconds(handshakeTimeoutMs),
    MaxInputsPerConnection = maxInputsPerTick,
    MaxPendingInputs = maxPendingInputs,
    MaxSnapshotBytes = maxSnapshotBytes,
    SnapshotTrace = snapshotTrace,
    SnapshotDeliveryTrace = snapshotDeliveryTrace,
    KcpSampleTrace = kcpSampleTrace,
    Aoi = aoi,
    Importance = importance,
    ReplicationSchedule = replicationSchedule,
    FieldDelta = fieldDelta,
    SealedTransport = sealedRequirement,
    ServerIdentity = serverIdentity,
    JoinTokenSecret = joinTokenSecret,
    HoldTtl = mode == "dungeon" ? TimeSpan.FromSeconds(60) : TimeSpan.FromSeconds(30),
    SaveInterval = TimeSpan.FromSeconds(30),
    SaveConcurrency = saveConcurrency,
    PlayerStore = playerStore,
    CharacterStore = characterStore,
    EconomyOutbox = economyOutbox,
    LiveCatalog = liveCatalog,
    VendorPoints = map.Vendors,
    BagCapacity = int.MaxValue, // Same existing unlimited stack policy as both character stores.
    AgonesSdk = agonesSdk,
    AdvertiseHost = advertiseHost,
    RegisterOnAllocated = registerOnAllocated,
    DungeonJoinDeadline = joinDeadline,
    // Redis Streams when REDIS_ADDR is configured (RedisEventStream XADDs into
    // `events:game`, the stream the gateway's relay consumes — ADR-5); Noop
    // otherwise, and cross-server events are generated (entity_killed) and then
    // discarded.
    EventStream = (IEventStream?)redisEventStream ?? new NoopEventStream(),
    // Owned here, disposed after the server (whose dispose ends the open stays).
    Analytics = analytics,
    LoggerFactory = loggerFactory,
    Metrics = metrics,
    ServerRegistry = serverRegistry,
    Registration = registrationOptions,
    // The composition root decides what the game is. The core host only knows it has
    // a phase to tick; see ISimulationPhase.
    // Enemies and bots compose; the load-test spawner still does not, because it tags its
    // entities EnemyAi and would be chased and reaped by the enemy systems it replaces.
    // Captured so /status can publish what enemy-side combat has actually done. The phase
    // is built by the factory below, inside the server's constructor, so there is no
    // instance to read until then — and nothing reads this before the server is running.
    SimulationPhaseFactory = (world, loggerFactory, onGroupRan) =>
        {
            var phases = new List<GameServer.Server.ISimulationPhase>(4) { new CatalogSwapPhase(liveCatalog) };
            if (loadTestEntities > 0)
            {
                phases.Add(new GameServer.Scaffolding.LoadTestSpawner(world, simulationRates, loadTestEntities, loggerFactory.CreateLogger<GameServer.Scaffolding.LoadTestSpawner>(), onGroupRan));
            }
            else
            {
                if (enableEnemySpawner)
                {
                    enemyPhase = new EnemySpawner(world, simulationRates, loggerFactory.CreateLogger<EnemySpawner>(), onGroupRan, enemyAi);
                    phases.Add(enemyPhase);
                }
                if (bots.Enabled)
                {
                    // After the enemies, so the brain aims at this tick's world — see
                    // CompositeSimulationPhase.
                    phases.Add(new GameServer.Scaffolding.BotPlayerSpawner(world, simulationRates, bots, loggerFactory.CreateLogger<GameServer.Scaffolding.BotPlayerSpawner>(), onGroupRan));
                }
            }
            if (debugKills != null)
            {
                // Last, so a debug kill lands after this tick's player.respawn run and is
                // undone by the next one, as an enemy kill is — see DebugKillPhase. The
                // resolver is read back from the server once it exists (debugKillCombat).
                phases.Add(new GameServer.Scaffolding.DebugKillPhase(
                    world, debugKills, () => Volatile.Read(ref debugKillCombat),
                    loggerFactory.CreateLogger<GameServer.Scaffolding.DebugKillPhase>()));
            }
            return phases.Count == 1
                ? phases[0]
                : new GameServer.Scaffolding.CompositeSimulationPhase(phases.ToArray());
        },
    // The composition root is the one place allowed to know what the game is, so it is
    // where the status endpoint's entity count comes from. The JSON field stays
    // `enemies_alive` — the Unity DOTS sample polls /status and reads it.
    StatusEntityCount = (loadTestEntities > 0 || enableEnemySpawner)
        ? static world => world.CountWith<GameServer.World.Components.EnemyAi>()
        : null,
    StatusBotCount = bots.Enabled
        ? static world => world.CountWith<GameServer.Scaffolding.BotTag>()
        : null,
    // From the WORLD's player entities, never from the connection count: bots are player
    // entities the cap scales on and connections they are not, so the two differ by the
    // whole synthetic population.
    StatusEnemyCap = enableEnemySpawner
        ? world => enemyAi.EffectiveMaxEnemies(world.CountWith<GameServer.World.Components.PlayerTag>())
        : null,
    NakamaUrl = nakamaUrl,
    NakamaHttpKey = nakamaHttpKey,
    NakamaHttpHandler = nakamaHttpHandler
};

// ── Graceful shutdown on SIGINT / SIGTERM ──

using var cts = new CancellationTokenSource();

// SIGTERM is the signal that actually matters: it is what Docker, Kubernetes and
// an Agones drain send. It used to be handled through AppDomain.ProcessExit, which
// cancels the token but does NOT wait for Main to unwind — the runtime terminates
// the process while shutdown is still in flight, so on SIGTERM the final save never
// ran and (now) the registry entry was never removed. Only SIGINT (Ctrl-C, via
// Console.CancelKeyPress) shut down properly, which is the one signal production
// never sends.
//
// PosixSignalRegistration handles both, and setting Cancel = true suppresses the
// runtime's default terminate-now behaviour so Main really does get to finish:
// drain connections, deregister, final save, then exit. It is NativeAOT-safe.
void RequestShutdown(PosixSignalContext ctx)
{
    ctx.Cancel = true; // we own the shutdown; do not let the runtime kill us mid-drain
    logger.LogInformation("Received {Signal}, shutting down...", ctx.Signal);
    cts.Cancel();
}

using var sigInt = PosixSignalRegistration.Create(PosixSignal.SIGINT, RequestShutdown);
using var sigTerm = PosixSignalRegistration.Create(PosixSignal.SIGTERM, RequestShutdown);

// ── Run ──

var server = new GameServerHost(options);

#if CUSTOMER_COMMAND_TEST_HOOK
if (installTestCustomerCommands)
{
    server.CommandRouter.UseCustomerHooks(new GameServer.Commands.TestHook.IntegrationTestCommandHooks());
    logger.LogWarning(
        "TEST HOOK ACTIVE: IntegrationTestCommandHooks replaces the customer command hooks " +
        "(opcodes 1500 EchoCounter and 1501 Refuse, push 2500). This build is for integration tests only.");
}
#endif

// ── Custom analytics events (AnalyticsHooks, ADR 0004 section 4) ──
//
// Installed ONCE, after the server exists. Installed even when the emitter is disabled:
// without a sink AnalyticsHooks.Emit returns NoSink and nothing in the engine sees the call,
// so the event would go uncounted. With the sink installed a disabled emitter counts every
// offered custom event (and every Emit-side reject) as no_sink, which is what /status and
// gameserver_analytics_events_dropped_total promise. An install failure (an invalid game
// allowlist declaration) does not exit: custom events are telemetry, the declarations
// belong to the game's SGL build and a restart cannot fix them, so the map keeps serving
// players and custom events return NoSink (uncounted, because no sink is installed);
// session_end and level events are unaffected.
var analyticsInstallErrors = new List<string>();
bool analyticsSinkInstalled = GameServer.Analytics.AnalyticsHookBinding.Install(
    analytics.CustomSink, analytics.CustomRejectSink, AnalyticsEmitter.EnvelopeReserveBytes(gameId),
    analyticsInstallErrors, out int analyticsEventNames, out int analyticsDataKeys);
if (!analyticsSinkInstalled)
{
    foreach (string error in analyticsInstallErrors)
    {
        logger.LogError("analytics: custom-event declarations refused: {Error}", error);
    }
}
// The engine enforces its own copy of the allowlists, captured and checked in engine code
// when the emitter was built (AnalyticsAllowlist). A declaration the engine refuses leaves
// both lists empty: every custom event is then not_allowed, even if the SGL check passed.
foreach (string error in analytics.Allowlist.Errors)
{
    logger.LogError("analytics: custom-event declarations refused by the engine check: {Error}", error);
}
string analyticsCustom = analyticsSinkInstalled
    ? analytics.Allowlist.Errors.Count == 0
        ? $"custom names {analyticsEventNames}, keys {analyticsDataKeys}"
        : $"custom sink installed, every custom event refused ({analytics.Allowlist.Errors.Count} engine declaration error(s))"
    : $"custom sink NOT installed ({analyticsInstallErrors.Count} declaration error(s))";
logger.LogInformation("  Analytics: {Analytics}",
    analytics.Enabled
        ? $"enabled -> {RedisEventStream.KeyPrefix}{EventStreams.Analytics} maxlen {analyticsSettings.StreamMaxLen}, {analyticsCustom}"
        : !analyticsSettings.Enabled
            ? $"disabled ({AnalyticsSettings.PlayerKeyEnv} unset), {analyticsCustom}"
            : string.IsNullOrWhiteSpace(redisAddr)
                ? $"disabled (REDIS_ADDR unset), {analyticsCustom}"
                : $"disabled (the analytics stream could not be built), {analyticsCustom}");

// ── Duplicate-login kick consumer (events:kick, ADR-5) ──
//
// The other half of the gateway's supersede publish: without it a user who logs in
// again keeps their old game connection alive here forever. Same REDIS_ADDR selector
// and same non-fatal failure policy as the registry and event stream above — a map
// must not stay offline for want of the kick path, but the failure is loud because
// running without it silently re-opens the two-live-logins gap.
RedisKickConsumer? kickConsumer = null;
if (!string.IsNullOrWhiteSpace(redisAddr))
{
    try
    {
        kickConsumer = await RedisKickConsumer.ConnectAsync(
            redisAddr, redisPassword, serverId,
            p => server.KickPlayerAsync(p.UserId, p.Jti),
            loggerFactory.CreateLogger<RedisKickConsumer>(), gameId: gameId);
    }
    catch (Exception ex)
    {
        logger.LogError(ex,
            "Could not start the duplicate-login kick consumer for {Addr}; supersede " +
            "events for this server will NOT be acted on (a re-logging-in user keeps " +
            "their old connection here)", redisAddr);
    }
}
// Monotonic, not DateTime.UtcNow. `current_tick / uptime_seconds` is how an observer
// derives an achieved tick rate, and the tick loop is paced by Stopwatch (CLOCK_MONOTONIC);
// dividing it by a wall-clock duration measures the host's clock drift as well as the
// server. On this box that drift is 10-17% and it already produced one filed-and-closed
// non-defect (#147, diagnosed in #153). Both terms of that quotient now come from the same
// clock. See ServerStatus.UptimeSeconds.
var uptime = System.Diagnostics.Stopwatch.StartNew();

// Serve the content set clients need. The canonical bytes are handed over verbatim —
// see SetContentProvider for why this is not a re-serialisation.
metricsEndpoint?.SetContentProvider(() =>
{
    var snapshot = liveCatalog.Current;
    return (snapshot.ContentBytes, snapshot.ContentHash);
});

// The debug surface (/debug/entities, /debug/kill), one switch. The kill hook exists only
// where the world is already readable; it is applied on the tick thread by DebugKillPhase,
// and this only hands that phase the resolver and the port.
if (debugEntities)
{
    Volatile.Write(ref debugKillCombat, server.Combat);
}
GameServer.Observability.DebugSurface.Enable(
    metricsEndpoint, debugEntities,
    () => GameServer.Observability.DebugEntitiesDocument.Write(
        server.World, server.CurrentTick, uptime.Elapsed.TotalSeconds),
    debugKills == null ? null : debugKills.Submit);

// Wire up the /status JSON endpoint with live server state.
metricsEndpoint?.SetStatusProvider(() =>
{
    // Rates come from the RESOLVED SimulationRates, never from the legacy `tickRate`
    // scalar. `tickRate` is `--tick-rate` / GAMESERVER_TICK_RATE, which no deployment
    // sets, so reading it here reported the compiled-in default forever regardless of
    // what the server was running — #144.
    var delivery = server.ReadDeliveryStats();
    var status = new ServerStatus
    {
        Ok = true,
        // MEASURED, from Stopwatch. Published alongside the configured rates precisely so
        // that no reader has to divide current_tick by uptime_seconds to get one — that
        // arithmetic mixed a monotonic counter with a wall clock and produced #147.
        AchievedTickHz = server.AchievedTickHz,
        CurrentTick = server.CurrentTick,
        PlayersOnline = metrics.PlayersOnline,
        // From the ConnectionManager, NOT from PlayersOnline: publishing a derived copy
        // would make the two agree by construction and destroy the only signal that says
        // one of them is wrong (#401).
        Connections = server.Connections,
        Capacity = capacity,
        Entities = server.EntityCount,
        EnemiesAlive = server.EnemiesAlive,
        PlayerSavesOk = metrics.PlayerSavesOk,
        PlayerSavesError = metrics.PlayerSavesError,
        PlayerSavesFailed = metrics.PlayerSavesFailed,
        DbMaxPoolSize = dbMaxPoolSize,
        SaveConcurrency = saveConcurrency,
        PlayerSaveErrorRatio = metrics.PlayerSaveErrorRatio,
        AttacksReceived = server.AttackStats.Received,
        AttacksUnresolved = server.AttackStats.Unresolved,
        AttacksRejected = server.AttackStats.Rejected,
        AttacksAccepted = server.AttackStats.Accepted,
        AttackRateViolations = server.AttackRates.Violations,
        AttackKills = server.AttackStats.Kills,
        LastAttackRejection = server.AttackStats.LastRejection,
        // CONFIGURED, not reachable -- see the note on EventStream below and #407.
        Redis = serverRegistry != null ? "connected" : "disconnected",
        // CONFIGURED, not healthy. These two are null checks on objects built at startup:
        // once the handle exists they answer the same thing for the life of the process,
        // whatever happens to the dependency. Read `event_stream_health` for health (#407).
        EventStream = redisEventStream != null ? "redis" : "noop",
        EventStreamHealth =
            redisEventStream == null ? "disabled"
            : redisEventStream.ConsecutiveFailures > 0 ? "failing"
            : redisEventStream.Published > 0 ? "ok"
            : "idle",
        EventStreamConsecutiveFailures = redisEventStream?.ConsecutiveFailures ?? 0,
        EventsDropped = redisEventStream?.Dropped ?? 0,
        EventPublishFailures = redisEventStream?.PublishFailures ?? 0,
        // The emitter's own counters: the same ones that feed the Prometheus counters.
        Analytics = AnalyticsStatus.From(analytics.Enabled, analyticsSettings.StreamMaxLen, analytics.Counters()),
        KickConsumer = kickConsumer != null ? "redis" : "disabled",
        PlayersKicked = metrics.PlayersKicked,
        HandshakesPending = server.PendingHandshakes,
        HandshakesRejected = metrics.HandshakesRejected,
        InputsDropped = metrics.InputsDropped,
        Transport = transportPosture.Transport,
        TransportKeyConfigured = transportPosture.KeyConfigured,
        TransportEncrypted = transportPosture.Encrypted,
        TransportAuthenticated = transportPosture.Authenticated,
        TransportCipher = transportPosture.Cipher,
        TransportPostureSummary = transportPosture.Summary,
        SealedRequired = sealedRequirement == GameServer.Net.Sealed.SealedRequirement.Required,
        SealedCipher = sealedRequirement == GameServer.Net.Sealed.SealedRequirement.Required
            ? "chacha20-poly1305"
            : "none",
        FrameOrderObserved = server.FrameOrder.FramesObserved,
        FrameOrderInversions = server.FrameOrder.Inversions,
        FrameOrderDuplicates = server.FrameOrder.Duplicates,
        FrameOrderLargestBackwardJump = server.FrameOrder.LargestBackwardJump,
        FrameOrderForwardGaps = server.FrameOrder.ForwardGaps,
        InputsRejected = metrics.InputsRejectedTotal,
        // Every reason, always, including the ones at zero. That is the whole point of the
        // bounded enum: the healthy reading for these is zero, and a missing key would be
        // indistinguishable from a build without the feature.
        InputsRejectedByReason = GameServer.Input.InputRejection.All.ToDictionary(
            GameServer.Input.InputRejection.Label,
            metrics.InputsRejected),
        AnomalyAccountsTracked = server.Anomalies.TrackedAccounts,
        AnomalyAccountsOverThreshold = server.Anomalies.AccountsOverThreshold(),
        AnomalyAlerts = metrics.AnomalyAlerts,
        AnomalyAccountsDropped = server.Anomalies.DroppedAccounts,
        AnomalyTopAccounts = server.Anomalies.TopByScore(10)
            .Select(a => new GameServer.Observability.AnomalousAccount
            {
                UserId = a.UserId,
                Rejections = a.Total,
                Score = a.Score,
                Alerts = a.Alerts,
                ByReason = GameServer.Input.InputRejection.All.ToDictionary(
                    GameServer.Input.InputRejection.Label,
                    r => a.ByReason[(int)r]),
            })
            .ToList(),
        MaxSnapshotBytes = maxSnapshotBytes,
        AoiRadius = aoi.Radius,
        AoiCoversWholeMap = aoi.CoversWholeMap,
        MapId = mapId,
        // The same bounds ServerOptions.MapBounds hands the motor and the enemy/bot settings
        // were rebuilt against: one rectangle, read from one place.
        MapBounds = GameServer.Observability.MapBoundsStatus.From(map.Geometry.Bounds, map.FromFile),
        // Built once at startup (identity, provenance env, policy in force); immutable after.
        Sgl = sglStatus,
        ImportanceProfile = importance.Profile,
        ImportanceWeights = importance.ToString(),
        ReplicationSchedule = replicationSchedule.Describe(worldHz),
        EnemyAi = enableEnemySpawner ? enemyAi.ToString() : "off",
        EnemyAiMaxNow = server.EnemyCapNow,
        EnemyAttacksDecided = enemyPhase?.Attacks.Decided ?? 0,
        EnemyAttacksThrottled = enemyPhase?.Attacks.Throttled ?? 0,
        PlayerRespawns = enemyPhase?.Attacks.Respawns ?? 0,
        Bots = bots.ToString(),
        BotsAlive = server.BotsAlive,
        FieldDelta = fieldDelta,
        SnapshotDeferredByInterval = metrics.SnapshotDeferredByInterval,
        SnapshotMaxStateAge = metrics.MaxStateAge,
        SnapshotMaxUpdateGapMs = metrics.MaxUpdateGapMs,
        SnapshotBytes = metrics.SnapshotBytes,
        SnapshotEntitiesShed = metrics.SnapshotEntitiesShed,
        SnapshotAnchorMissing = metrics.SnapshotAnchorMissing,
        SnapshotEntitiesGathered = metrics.SnapshotEntitiesGathered,
        SnapshotMaxGather = metrics.MaxGather,
        SnapshotRemovalsDeferred = metrics.SnapshotRemovalsDeferred,
        SnapshotMaxShedAge = metrics.MaxShedAge,
        SnapshotSendQueueDepthMax = delivery.SendQueueDepthMax,
        SnapshotSendDroppedOldest = delivery.SendDroppedOldest,
        KcpWaitSndMax = delivery.KcpWaitSndMax,
        KcpRtoMaxMs = delivery.KcpRtoMaxMs,
        KcpRemoteWindowMin = delivery.KcpRemoteWindowMin,
        KcpSegmentsRetransmitted = server.TransportStats?.SegmentsRetransmitted ?? 0,
        SnapshotTraceRowsWritten = snapshotTrace?.RowsWritten ?? -1,
        SnapshotTraceRowsDropped = snapshotTrace?.RowsDropped ?? -1,
        TransfersRejected = metrics.TransfersRejected,
        CommandsReceived = metrics.CommandsReceived,
        CommandsAccepted = metrics.CommandsAccepted,
        CommandsRejected = metrics.CommandsRejected,
        Postgres = postgresStore != null ? "connected" : "disconnected",
        UptimeSeconds = (long)uptime.Elapsed.TotalSeconds
    };
    status.ApplySchema(schemaState);
    status.ApplyRates(simulationRates);
    // The 1 Hz sample's published view: no KCP session lock on this scrape thread.
    status.ApplyKcpSample(server.KcpSampler, System.Diagnostics.Stopwatch.GetTimestamp(),
        snapshotDeliveryTrace, kcpSampleTrace);
    return status;
});

CatalogPoller? catalogPoller = catalogClient == null ? null : new CatalogPoller(
    catalogClient, liveCatalog, seed, loggerFactory.CreateLogger<CatalogPoller>(), TimeSpan.FromSeconds(catalogPollSeconds));
try
{
    catalogPoller?.Start(cts.Token);
    await server.RunAsync(addr, cts.Token);
}
catch (OperationCanceledException)
{
    // Normal shutdown
}
catch (Exception ex)
{
    logger.LogCritical(ex, "Game server crashed");
    Environment.ExitCode = 1;
}
finally
{
    if (catalogPoller != null) await catalogPoller.DisposeAsync();
    // The kick consumer first: its handler calls into the server, so no supersede
    // event may land mid-teardown. Graceful dispose also destroys this server's
    // consumer group in Redis (see RedisKickConsumer).
    if (kickConsumer is not null) await kickConsumer.DisposeAsync();
    // Order matters: drain the server (final save) before closing the DB pool — and before
    // disposing the Agones client, whose HttpClient the drain's ShutdownAsync still needs.
    await server.DisposeAsync();
    // After the server, whose dispose ends every open stay (one session_end each): first
    // stop custom events, then let the emitter drain its queue into its stream.
    GameServer.Analytics.AnalyticsHookBinding.Uninstall();
    await analytics.DisposeAsync();
    // After the server: its dispose drains EventPublisher's queue INTO the event
    // stream's queue, and this flushes that queue to Redis (bounded window).
    if (redisEventStream is not null) await redisEventStream.DisposeAsync();
    if (agonesSdk is IDisposable disposableAgones) disposableAgones.Dispose();
    if (postgresStore is not null) await postgresStore.DisposeAsync();
    if (snapshotTrace is not null)
    {
        // After the server: its connections stop recording before the last flush.
        snapshotTrace.Dispose();
        logger.LogInformation(
            "Snapshot trace closed: {Written} rows written, {Dropped} dropped{Failure}",
            snapshotTrace.RowsWritten, snapshotTrace.RowsDropped,
            snapshotTrace.Failure is { } f ? $", write failed: {f}" : "");
    }
    if (snapshotDeliveryTrace is not null)
    {
        // After the server: closing the connections drained every pending record into it.
        snapshotDeliveryTrace.Dispose();
        logger.LogInformation(
            "Snapshot delivery trace closed: {Written} rows written, {Dropped} dropped{Failure}",
            snapshotDeliveryTrace.RowsWritten, snapshotDeliveryTrace.RowsDropped,
            snapshotDeliveryTrace.Failure is { } f ? $", write failed: {f}" : "");
    }
    if (kcpSampleTrace is not null)
    {
        // After the server: its shutdown stopped the sampler.
        kcpSampleTrace.Dispose();
        logger.LogInformation(
            "KCP sample trace closed: {Written} rows written, {Dropped} dropped{Failure}",
            kcpSampleTrace.RowsWritten, kcpSampleTrace.RowsDropped,
            kcpSampleTrace.Failure is { } f ? $", write failed: {f}" : "");
    }
}

logger.LogInformation("GameServer .NET exited");
return Environment.ExitCode;

// ── Helpers ──

/// <summary>
/// Read <c>--name value</c> or <c>--name=value</c> from the command line.
///
/// <para>The <c>=</c> form used to be dropped silently: the loop only compared
/// <c>args[i] == name</c> and took the next element, so <c>--map-id=map_02</c> matched
/// nothing and the server started on the default map with no warning. That is not
/// hypothetical — <c>deploy/agones/fleet-map-dotnet-dev.yaml</c> passes
/// <c>--mode=map --map-id=map_01 --addr=:9000</c>, all three of which have been ignored
/// for as long as the manifest has existed. It went unnoticed only because those values
/// happen to equal the defaults; the first fleet with a non-default map would have
/// silently served the wrong one.</para>
/// </summary>
static string? GetArg(string[] args, string name)
{
    for (int i = 0; i < args.Length; i++)
    {
        if (args[i] == name)
        {
            return i + 1 < args.Length ? args[i + 1] : null;
        }

        if (args[i].StartsWith(name + "=", StringComparison.Ordinal))
        {
            return args[i][(name.Length + 1)..];
        }
    }
    return null;
}

static bool HasFlag(string[] args, string name)
{
    return args.Contains(name);
}

static string? Env(string name)
{
    var val = Environment.GetEnvironmentVariable(name);
    return string.IsNullOrEmpty(val) ? null : val;
}

/// <summary>
/// True when <paramref name="addr"/> carries no usable host part, i.e. it is a
/// listen-style address rather than something a client can dial. The host list
/// matches the Go reference client's NormalizeDialAddr
/// (backend/smoketest/smoke/helpers.go:231-241), so both sides agree on which
/// addresses are "listen-style".
/// </summary>
static bool IsHostlessAddr(string addr)
{
    int i = addr.LastIndexOf(':');
    if (i < 0) return false; // no port at all -- not a listen-style address
    var host = addr[..i].Trim('[', ']');
    return host is "" or "0.0.0.0" or "::";
}

/// <summary>
/// Port part of a host:port pair, or the whole string when it has no colon.
/// Used only to build a corrective suggestion in log messages.
/// </summary>
static string AddrPort(string addr)
{
    int i = addr.LastIndexOf(':');
    return i < 0 ? addr : addr[(i + 1)..];
}
