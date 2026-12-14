namespace GameServer;

/// <summary>
/// The <c>GAMESERVER_*</c> environment variable names <c>Program.cs</c> reads directly,
/// declared as constants so that the deployment passthrough gates can see them.
/// </summary>
/// <remarks>
/// <para><b>Why this type exists.</b> A knob is two things: something the server reads,
/// and a line in each deployment manifest that lets a value reach the process. Docker and
/// Kubernetes both pass nothing a manifest did not declare, so the second half can be
/// missing while everything else looks right — the knob is documented, parsed, settable in
/// <c>deploy/.env</c>, and silently ignored. Six such instances have been found in this
/// repository. Five were inert; the sixth ran the server on a compiled-in
/// <c>GAMESERVER_MAX_SNAPSHOT_BYTES</c> of 8192, which truncated every keyframe at the
/// shipped enemy population and made the whole crowd blink out and back every two seconds
/// (#404).</para>
///
/// <para><b>Why constants rather than the inline string literals these replace.</b>
/// <c>ComposeEnvPassthroughTests</c> and <c>FleetEnvPassthroughTests</c> enumerate the
/// knobs by <b>reflecting over the assembly's <c>const string</c> fields</b>. A name
/// written as an inline literal inside a <c>Program.cs</c> expression exists nowhere
/// reflection can reach, so it is invisible to both gates — which is precisely where the
/// sixth instance lived, and where a seventh was found while closing it:
/// <c>GAMESERVER_FIELD_DELTA</c> had been added to <c>gameserver-dotnet</c> and never to
/// <c>gameserver-dotnet-map02</c>, so field-level delta encoding was on for the map anyone
/// would test on and off for the other. Declaring the name here is what brings a knob under
/// the gates; that is the whole mechanism, and it is the same one that exposed the fifth
/// instance when <c>GAMESERVER_IMPORTANCE_W_*</c> became constants in #398.</para>
///
/// <para><b>Being listed here does not mean "must appear in every manifest."</b> It means
/// "a gate has an opinion about this name." Several of these are deliberately NOT forwarded
/// — an Agones-only knob under compose, a one-shot mode, a per-map dimension — and each
/// such decision is recorded, with its reason, in the <c>Excluded</c> dictionary of the
/// gate it applies to. The point is that every name is now either passed through or
/// explicitly excused by somebody, and neither state can be reached by accident.</para>
///
/// <para>Values are the variable names themselves and must never be changed without
/// changing every manifest in <c>backend/deploy/</c> in the same commit: renaming one here
/// alone turns a working knob into a silently ignored one, which is the exact defect this
/// type exists to prevent.</para>
/// </remarks>
internal static class ServerEnv
{
    // ── Identity and placement: what this process is and where it listens ────

    /// <summary>Listen address, e.g. <c>:9000</c>. Per service/fleet, never shared.</summary>
    public const string Addr = "GAMESERVER_ADDR";

    /// <summary><c>map</c> or <c>dungeon</c>. Per service/fleet.</summary>
    public const string Mode = "GAMESERVER_MODE";

    /// <summary>
    /// Server id. On a fleet this must stay unset so <c>POD_NAME</c> wins — see the
    /// server-id chain comment in the fleet manifests.
    /// </summary>
    public const string Id = "GAMESERVER_ID";

    /// <summary>
    /// The game this server serves (ADR-33), per fleet/service and never per map.
    /// Unset or empty defaults to <c>GameServer.Games.GameId.DefaultGameId</c> (cuvara).
    /// A value failing <c>GameId.IsValidGameId</c> exits 2. A non-default game also
    /// requires the resolved server id to start with <c>&lt;game&gt;-</c> (D2 S1).
    /// </summary>
    public const string GameId = "GAMESERVER_GAME_ID";

    /// <summary>Map this server owns. Absent on a dungeon fleet on purpose (ADR-26).</summary>
    public const string MapId = "GAMESERVER_MAP_ID";

    /// <summary>
    /// Maximum number of PostgreSQL connections this server may keep in its shared data
    /// source pool. The process default is 8; size it so all servers sharing the role stay
    /// at or below the role's connection limit.
    /// </summary>
    public const string DbMaxPoolSize = "GAMESERVER_DB_MAX_POOL_SIZE";

    /// <summary>
    /// Maximum number of removal/on-demand player saves that may persist concurrently.
    /// The process default is 4 and values above <see cref="DbMaxPoolSize"/> are refused.
    /// </summary>
    public const string SaveConcurrency = "GAMESERVER_SAVE_CONCURRENCY";

    /// <summary>Full <c>host:port</c> advertised to clients. Read only when Agones is OFF.</summary>
    public const string PublicAddr = "GAMESERVER_PUBLIC_ADDR";

    /// <summary>Host half of the advertised address. Read only when Agones is ON.</summary>
    public const string AdvertiseHost = "GAMESERVER_ADVERTISE_HOST";

    /// <summary>Hold registration back until Agones reports Allocated. Agones only.</summary>
    public const string RegisterOnAllocated = "GAMESERVER_REGISTER_ON_ALLOCATED";

    // ── Admission and pre-join bounds ────────────────────────────────────────

    /// <summary>Authenticated-player admission limit, published to the registry.</summary>
    public const string Capacity = "GAMESERVER_CAPACITY";

    /// <summary>Accepted sockets that may sit in the handshake at once.</summary>
    public const string MaxPendingHandshakes = "GAMESERVER_MAX_PENDING_HANDSHAKES";

    /// <summary>How long one handshake may take to deliver a complete join frame.</summary>
    public const string HandshakeTimeoutMs = "GAMESERVER_HANDSHAKE_TIMEOUT_MS";

    /// <summary>Wire protocol version floor. 0 also admits a client advertising none.</summary>
    public const string MinProtocolVersion = "GAMESERVER_MIN_PROTOCOL_VERSION";

    /// <summary>
    /// Refuse a join that advertises no <c>sgl_id</c> with <c>sgl_version_mismatch</c>.
    /// <c>0</c> (default, admit and count) or <c>1</c>; anything else fails startup.
    /// </summary>
    public const string RequireSglId = "GAMESERVER_REQUIRE_SGL_ID";

    /// <summary>
    /// What a join whose <c>sgl_id</c> differs from this build's <c>SglIdentity.Id</c> gets:
    /// <c>refuse</c> (default, <c>sgl_version_mismatch</c>) or <c>warn</c> (admit, log both
    /// ids, count). Anything else fails startup.
    /// </summary>
    public const string SglMismatch = "GAMESERVER_SGL_MISMATCH";

    /// <summary>
    /// Provenance only: the content id of the <c>Shared.GameLogic</c> source tree this build
    /// was made from, as stamped by the build. Published on <c>/status</c> (<c>sgl.tree_id</c>)
    /// and in the startup log. Never compared with anything and never parsed; empty when unset.
    /// </summary>
    public const string SglTreeId = "GAMESERVER_SGL_TREE_ID";

    /// <summary>
    /// Provenance only: how <see cref="SglTreeId"/> was computed (for example the hash scheme).
    /// Published as <c>sgl.tree_id_kind</c>. Never compared and never parsed; empty when unset.
    /// </summary>
    public const string SglTreeIdKind = "GAMESERVER_SGL_TREE_ID_KIND";

    /// <summary>
    /// Provenance only: the identifier of the build that produced this binary (CI run, image
    /// tag or commit). Published as <c>sgl.build_id</c>. Never compared and never parsed;
    /// empty when unset.
    /// </summary>
    public const string BuildId = "GAMESERVER_BUILD_ID";

    /// <summary>Bounded join deadline for an instanced dungeon (ADR-26). Dungeon mode only.</summary>
    public const string JoinDeadlineSeconds = "GAMESERVER_JOIN_DEADLINE_SECONDS";

    // ── Ingestion and downlink bounds ────────────────────────────────────────

    /// <summary>Inputs one connection may queue between two tick drains.</summary>
    public const string MaxInputsPerTick = "GAMESERVER_MAX_INPUTS_PER_TICK";

    /// <summary>World-wide input queue cap. 0 = capacity x per-connection budget.</summary>
    public const string MaxPendingInputs = "GAMESERVER_MAX_PENDING_INPUTS";

    /// <summary>
    /// Snapshot payload bytes one connection may be sent per snapshot. The knob whose
    /// absence from compose was the sixth passthrough instance and the first visible one.
    /// </summary>
    public const string MaxSnapshotBytes = "GAMESERVER_MAX_SNAPSHOT_BYTES";

    /// <summary>Delta snapshots between full keyframes. 0 or less = full snapshot per tick.</summary>
    public const string KeyframeInterval = "GAMESERVER_KEYFRAME_INTERVAL";

    /// <summary>Field-level delta encoding. Found missing from map02 while closing #404.</summary>
    public const string FieldDelta = "GAMESERVER_FIELD_DELTA";

    // ── Simulation shape ─────────────────────────────────────────────────────

    /// <summary>
    /// Legacy single-rate scalar. Superseded by <c>SIM_CRITICAL_HZ</c>/<c>SIM_WORLD_HZ</c>/
    /// <c>SIM_BACKGROUND_HZ</c>, and inert wherever any of those is set.
    /// </summary>
    public const string TickRate = "GAMESERVER_TICK_RATE";

    /// <summary>AOI-gather worker threads. 1 = serial, the default.</summary>
    public const string GatherWorkers = "GAMESERVER_GATHER_WORKERS";

    /// <summary>Map width in world units. A property of the map, not of a deployment.</summary>
    public const string MapWidth = "GAMESERVER_MAP_WIDTH";

    /// <summary>Map height in world units. A property of the map, not of a deployment.</summary>
    public const string MapHeight = "GAMESERVER_MAP_HEIGHT";

    /// <summary>Spawn the scaffolding enemy population.</summary>
    public const string Enemies = "GAMESERVER_ENEMIES";

    // ── Transport and lifecycle ──────────────────────────────────────────────

    /// <summary>
    /// Realtime transport for the gameplay hop. KCP/UDP is the only one: unset or
    /// <c>kcp</c> is accepted, any other value is fatal at startup. On a fleet the port's
    /// <c>protocol:</c> must be UDP.
    /// </summary>
    public const string Transport = "GAMESERVER_TRANSPORT";

    /// <summary>KCP listener: cap on live sessions (default 4096).</summary>
    public const string KcpMaxSessions = "GAMESERVER_KCP_MAX_SESSIONS";

    /// <summary>KCP listener: cap on live sessions per source IP (default 16; loopback exempt).</summary>
    public const string KcpMaxSessionsPerIp = "GAMESERVER_KCP_MAX_SESSIONS_PER_IP";

    /// <summary>KCP listener: new sessions per second, listener-wide (default 200, burst 2x).</summary>
    public const string KcpNewSessionsPerSec = "GAMESERVER_KCP_NEW_SESSIONS_PER_SEC";

    /// <summary>KCP listener: inbound datagrams per second per session (default 500, burst 2x).</summary>
    public const string KcpDatagramsPerSec = "GAMESERVER_KCP_DATAGRAMS_PER_SEC";

    /// <summary>Sealed transport posture on the gameplay hop: <c>require</c> or <c>off</c>.</summary>
    public const string Sealed = "GAMESERVER_SEALED";

    /// <summary>
    /// Apply pending migrations and exit without listening. A ONE-SHOT INVOCATION MODE, not
    /// a deployment setting: a long-running service that reads it true never serves.
    /// </summary>
    public const string MigrateOnly = "GAMESERVER_MIGRATE_ONLY";

    /// <summary>
    /// <c>on</c> serves <c>/debug/entities</c> on the metrics port: every entity's id, type,
    /// position, HP and dead flag, read under the world's read lock off the tick thread. For
    /// automated test runs (rpg-factory testlab) that need server-authoritative positions.
    /// The same switch serves <c>POST /debug/kill</c>, which takes a player's HP to 0 on the tick
    /// thread through the normal death path (<c>Scaffolding.DebugKillPhase</c>).
    /// Off by default and never set by a fleet manifest: it exposes the whole world state and
    /// lets anyone reaching the metrics port kill any player.
    /// </summary>
    public const string DebugEntities = "GAMESERVER_DEBUG_ENTITIES";

    /// <summary>
    /// File path for the opt-in snapshot delivery trace (#473): one CSV line per (connection,
    /// sent snapshot) with gather, enqueue and write timestamps, queue depth and KCP session
    /// counters (see <c>Observability.SnapshotTrace</c>). Unset or empty = off, at the cost of
    /// one null check per gather and per write. The file is truncated at startup; a path that
    /// cannot be opened exits 2. Dev and test only, never set by a fleet manifest.
    /// </summary>
    public const string SnapshotTrace = "GAMESERVER_SNAPSHOT_TRACE";

    /// <summary>
    /// Radius in world units over which a player placed at the spawn point (a new character, a
    /// cross-map arrival or a respawn) is spread, so players do not start on one point and drag
    /// every enemy onto it (rpg-mmo-server#469). <c>0</c> = everybody on the point. Default
    /// <c>3</c> (see <c>ServerDefaults.SpawnScatter</c>). Decimal, 0..50, strict.
    /// </summary>
    public const string SpawnScatter = "GAMESERVER_SPAWN_SCATTER";

    // ── Logging ──────────────────────────────────────────────────────────────

    /// <summary>
    /// Minimum level written to stdout: <c>Trace</c>, <c>Debug</c>, <c>Information</c>,
    /// <c>Warning</c>, <c>Error</c> or <c>Critical</c> (ASCII case-insensitive; no numbers, no
    /// <c>None</c>). Unset or empty = <c>Information</c>, which logs exactly the events the
    /// server logged before this knob existed. Any other value exits 2.
    /// Also <c>--log-level</c>, which wins over the variable.
    /// </summary>
    public const string LogLevel = "GAMESERVER_LOG_LEVEL";

    /// <summary>
    /// Shape of each stdout log line: <c>json</c> (one JSON object per line, for a log shipper)
    /// or <c>text</c> (the console logger's default multi-line output, for reading locally).
    /// Unset or empty = <c>json</c>. Any other value exits 2.
    /// Also <c>--log-format</c>, which wins over the variable.
    /// </summary>
    public const string LogFormat = "GAMESERVER_LOG_FORMAT";
}
