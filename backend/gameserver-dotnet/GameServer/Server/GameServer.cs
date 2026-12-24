using System.Collections.Concurrent;
using System.Diagnostics;
using System.Threading.Channels;
using System.Net;
using System.Net.Sockets;
using Microsoft.Extensions.Logging;
using Shared.GameLogic.Components;
using Shared.GameLogic.EngineHooks;
using GameServer.Agones;

using GameServer.Events;
using GameServer.Input;
using GameServer.Net;
using GameServer.Net.Transport;
using GameServer.Observability;
using GameServer.Persistence;
using GameServer.Registry;
using GameServer.Snapshot;
using GameServer.World;
using GameServer.World.Components;

namespace GameServer.Server;

/// <summary>Server configuration options.</summary>
public class ServerOptions
{
    public string ServerAddr { get; set; } = ":9000";
    /// <summary>
    /// Realtime transport the listener speaks. Must be "kcp", the only gameplay transport;
    /// the listener refuses anything else. The string travels to clients through the
    /// registry and <c>EnterWorldResponse.Transport</c>.
    /// </summary>
    public string Transport { get; set; } = TransportKind.Kcp;
    /// <summary>
    /// Pre-shared AES-256 key for KCP (<c>TRANSPORT_KEY</c>). Empty means plaintext.
    /// </summary>
    public string TransportKey { get; set; } = "";
    /// <summary>
    /// Snapshot delivery trace sink (<c>GAMESERVER_SNAPSHOT_TRACE</c>, #473), handed to every
    /// joined connection. Null = off. Owned (and disposed) by the caller.
    /// </summary>
    public Observability.SnapshotTrace? SnapshotTrace { get; set; }
    /// <summary>
    /// Per-frame KCP delivery trace (<c>&lt;GAMESERVER_SNAPSHOT_TRACE&gt;.delivery.csv</c>, #473),
    /// attached to every joined connection's KCP session. Null = off. Owned (and disposed) by
    /// the caller.
    /// </summary>
    public Observability.SnapshotDeliveryTrace? SnapshotDeliveryTrace { get; set; }
    /// <summary>
    /// 1 Hz KCP session sample file (<c>&lt;GAMESERVER_SNAPSHOT_TRACE&gt;.kcp.csv</c>, #473) the
    /// always-on <see cref="Diagnostics.KcpCounterSampler"/> appends to. Null = no file (the
    /// sampler still runs for <c>/status</c> and the gauges). Owned (and disposed) by the caller.
    /// </summary>
    public Observability.KcpSampleTrace? KcpSampleTrace { get; set; }
    /// <summary>
    /// Flood-protection and backpressure limits for the KCP listener (session caps, rate
    /// limits, idle timeout, queue bounds). Defaults are the production values.
    /// </summary>
    public KcpListenerOptions KcpLimits { get; set; } = KcpListenerOptions.Default;
    public string ServerId { get; set; } = "";
    /// <summary>
    /// The game this server serves, from <c>GAMESERVER_GAME_ID</c> (ADR-33).
    /// Join tokens for another game are refused.
    /// </summary>
    public string GameId { get; set; } = GameServer.Games.GameId.DefaultGameId;
    public string MapId { get; set; } = "map_01";
    public string Mode { get; set; } = "map"; // "map" or "dungeon"
    /// <summary>
    /// Legacy single-rate setting. When <see cref="SimulationRates"/> is null every group
    /// runs at this rate, which is the pre-multi-rate server exactly.
    /// </summary>
    public int TickRate { get; set; } = GameConstants.DefaultTickRate;

    /// <summary>
    /// The multi-rate configuration. Null means "derive a uniform configuration from
    /// <see cref="TickRate"/>", which is what every existing test does and why none of them
    /// changed behaviour.
    /// </summary>
    public SimulationRates? SimulationRates { get; set; }

    public int Capacity { get; set; } = 100;

    /// <summary>
    /// Lowest wire protocol version a joining client may advertise
    /// (<c>GAMESERVER_MIN_PROTOCOL_VERSION</c>).
    /// </summary>
    /// <remarks>
    /// <para>
    /// Zero — the shipping default — also admits a client that advertises
    /// nothing, because proto3 elides a zero and every client built before the
    /// field is indistinguishable on the wire from one sending 0. Refusing them
    /// all on the day the field ships would close a hypothetical by breaking
    /// everything real.
    /// </para>
    /// <para>
    /// Set it to <see cref="WireProtocol.ProtocolVersion"/> once the fleet
    /// advertises; an unversioned client is then refused through the same named
    /// path as a mismatched one. <c>gameserver_unversioned_handshakes_total</c>
    /// going flat at zero is what says the flip is safe — flipping it while that
    /// counter still moves locks out real players.
    /// </para>
    /// </remarks>
    public uint MinProtocolVersion { get; set; }

    /// <summary>
    /// Refuse a joining client that advertises no <c>sgl_id</c>
    /// (<c>GAMESERVER_REQUIRE_SGL_ID=1</c>). Default false: such a client is a build from
    /// before the field and is admitted and counted, like an unversioned one. Flip it once
    /// <c>gameserver_handshakes_sgl_unidentified_total</c> is flat at zero.
    /// </summary>
    public bool RequireSglId { get; set; }

    /// <summary>
    /// What happens to a joining client whose <c>sgl_id</c> differs from this build's
    /// <c>SglIdentity.Id</c> (<c>GAMESERVER_SGL_MISMATCH</c>). Default
    /// <see cref="SglMismatchPolicy.Refuse"/>. See <see cref="SglIdCheck"/>.
    /// </summary>
    public SglMismatchPolicy SglMismatch { get; set; } = SglMismatchPolicy.Refuse;

    /// <summary>Default for <see cref="MaxPendingHandshakes"/>.</summary>
    public const int DefaultMaxPendingHandshakes = 256;

    /// <summary>Default for <see cref="HandshakeTimeout"/>.</summary>
    public static readonly TimeSpan DefaultHandshakeTimeout = TimeSpan.FromSeconds(5);

    /// <summary>
    /// Most accepted transports allowed to sit in the join handshake at once
    /// (<c>GAMESERVER_MAX_PENDING_HANDSHAKES</c>). An accept beyond it is closed on the
    /// spot and counted. Separate from <see cref="Capacity"/>, which counts only
    /// authenticated players: the pre-join phase used to have no bound at all.
    /// </summary>
    public int MaxPendingHandshakes { get; set; } = DefaultMaxPendingHandshakes;

    /// <summary>
    /// Absolute deadline for the whole join handshake — from accept to the join reply
    /// (<c>GAMESERVER_HANDSHAKE_TIMEOUT_MS</c>). A peer that has not delivered a complete,
    /// valid <c>MsgJoinToken</c> by then is closed and counted. Linked to host shutdown,
    /// so a pending read never outlives the server.
    /// </summary>
    public TimeSpan HandshakeTimeout { get; set; } = DefaultHandshakeTimeout;

    /// <summary>
    /// Most inputs one connection may queue between two tick drains
    /// (<c>GAMESERVER_MAX_INPUTS_PER_TICK</c>). Movement coalesces in place and costs one
    /// slot however often it is sent; the budget bounds edge-triggered actions. Values
    /// below 1 select <see cref="EcsWorld.DefaultMaxInputsPerConnection"/>.
    /// </summary>
    public int MaxInputsPerConnection { get; set; } = EcsWorld.DefaultMaxInputsPerConnection;

    /// <summary>
    /// Most inputs the whole pending queue may hold between two drains
    /// (<c>GAMESERVER_MAX_PENDING_INPUTS</c>). 0 (the default) derives it as
    /// <see cref="Capacity"/> × <see cref="MaxInputsPerConnection"/>: every admitted
    /// player spending their full budget at once still fits.
    /// </summary>
    public int MaxPendingInputs { get; set; }

    /// <summary>
    /// Most bytes of snapshot payload one connection may be sent per snapshot
    /// (<c>GAMESERVER_MAX_SNAPSHOT_BYTES</c>). Values &lt;= 0 disable the downlink budget
    /// and restore the pre-budget encoder exactly.
    /// </summary>
    /// <remarks>
    /// The downlink counterpart to <see cref="MaxInputsPerConnection"/>, and the two are
    /// not variations on one idea: that one bounds what a client may push at the
    /// simulation, this one bounds what the simulation may push at a client. Before it,
    /// the AOI radius was the only limit on a snapshot, and a radius bounds area rather
    /// than population — a crowd inside one circle produced a frame as large as the crowd.
    /// See <see cref="Snapshot.SnapshotDeltaState.MaxSnapshotBytes"/> for the shedding
    /// order and why deferring an entity cannot desynchronise the delta stream.
    /// </remarks>
    public int MaxSnapshotBytes { get; set; } = Snapshot.SnapshotDeltaState.DefaultMaxSnapshotBytes;

    /// <summary>
    /// Area-of-interest radius in world units (<c>GAMESERVER_AOI_RADIUS</c>), validated by
    /// <see cref="AoiSettings"/>.
    /// </summary>
    /// <remarks>
    /// The other half of <see cref="MaxSnapshotBytes"/>, and the half that acts first. The
    /// budget is a tail cap that deliberately does not engage during known-good play; the
    /// radius decides how much there is to cap in the first place, and population inside a
    /// circle grows with its SQUARE — halving the radius quarters the expected entity
    /// count, which is a far larger lever on downstream bandwidth than anything downstream
    /// of it. It also sets the spatial index's cell size (<c>EcsWorld</c>), so the two
    /// cannot be configured apart.
    /// </remarks>
    public AoiSettings Aoi { get; set; } = AoiSettings.Default;

    /// <summary>
    /// Replication-importance weights (<c>GAMESERVER_IMPORTANCE</c>), validated by
    /// <see cref="ImportanceSettings"/>. Defaults to the pre-importance ordering.
    /// </summary>
    /// <remarks>
    /// Decides the ORDER entities are emitted in when the downlink budget bites; it never
    /// decides how many bytes go out, which is <see cref="MaxSnapshotBytes"/>, nor which
    /// entities are candidates at all, which is <see cref="Aoi"/>.
    /// </remarks>
    public ImportanceSettings Importance { get; set; } = ImportanceSettings.Default;

    /// <summary>
    /// Per-importance send intervals (<c>GAMESERVER_REPLICATION_SCHEDULE</c>), validated by
    /// <see cref="ReplicationSchedule"/>. Defaults to off.
    /// </summary>
    public ReplicationSchedule ReplicationSchedule { get; set; } = ReplicationSchedule.Off;

    /// <summary>
    /// Whether field-level delta encoding may be used at all
    /// (<c>GAMESERVER_FIELD_DELTA</c>). Defaults to on.
    /// </summary>
    /// <remarks>
    /// <para>
    /// This is a KILL SWITCH, not a policy knob. Field-delta is otherwise enabled per
    /// connection purely by protocol version match, which makes the feature impossible to
    /// measure against itself: the control arm needs a client on version 1, and the server
    /// refuses one. Every bandwidth figure for this feature was therefore a before/after
    /// across two builds — see #381.
    /// </para>
    /// <para>
    /// Turning it off produces valid version-2 frames. <c>changed_fields == 0</c> is
    /// specified to mean "every field present", which is exactly what a sender that does
    /// not implement the feature emits, so a v2 client needs no knowledge of this setting
    /// and the same client can measure both arms minutes apart.
    /// </para>
    /// </remarks>
    public bool FieldDelta { get; set; } = true;

    /// <summary>
    /// Whether the gameplay hop requires a sealed session
    /// (<c>GAMESERVER_SEALED</c>: <c>off</c> or <c>require</c>).
    /// </summary>
    /// <remarks>
    /// <para>
    /// Two values, not three. A "preferred" mode is a downgrade attack with a friendly
    /// name: an attacker who can modify the handshake removes the offer, both ends
    /// conclude the other could do no better, and the session proceeds in the clear
    /// looking entirely healthy.
    /// </para>
    /// <para>
    /// <b>This property's default is not the server's default.</b> It is
    /// <see cref="Net.Sealed.SealedRequirement.Disabled"/> so that a unit test constructing
    /// <see cref="ServerOptions"/> for some unrelated reason does not silently acquire a
    /// handshake it never asked for. The value a real server runs with comes from
    /// <c>Program.cs</c>, where <c>GAMESERVER_SEALED</c> defaults to <c>require</c>, and
    /// <c>Program.cs</c> is the only production code that constructs this type.
    /// </para>
    /// <para>
    /// So do not read the initialiser below as "the server defaults to off". If a second
    /// production entry point is ever added, it must set this explicitly — an entry point
    /// that forgets gets an unencrypted server with no error, which is exactly the
    /// silent-default failure the <c>require</c> default exists to remove.
    /// </para>
    /// </remarks>
    public Net.Sealed.SealedRequirement SealedTransport { get; set; } = Net.Sealed.SealedRequirement.Disabled;

    /// <summary>
    /// This pod's Ed25519 identity, used to sign the sealed handshake (ADR-25).
    /// </summary>
    /// <remarks>
    /// <para>
    /// Defaults to a freshly generated pair rather than to null, so that an entry point or
    /// a test which forgets to set it still signs with a real per-process key instead of
    /// crashing or -- far worse -- sending an empty signature that a client would read as
    /// "this build predates ADR-25". There is no setter path that loads key material from
    /// configuration, and that omission is the design: see <see cref="Net.Sealed.ServerIdentity"/>.
    /// </para>
    /// <para>
    /// The public half must also reach the registry, or the gateway has nothing to hand the
    /// client and the signature cannot be checked by anyone. <c>Program.cs</c> generates one
    /// identity and passes it to both this and <c>RegistrationOptions.IdentityKey</c>;
    /// two separately generated identities would produce a signature that never verifies,
    /// which is a failure mode worth naming because it looks exactly like a man in the
    /// middle.
    /// </para>
    /// </remarks>
    public Net.Sealed.ServerIdentity ServerIdentity { get; set; } = Net.Sealed.ServerIdentity.Generate();
    /// <summary>
    /// HS256 secret (or comma-separated rotation list, "current,previous") that the
    /// gateway signs join tokens with — <c>JOIN_TOKEN_SECRET</c>. REQUIRED: the
    /// server refuses to start when this is empty.
    /// </summary>
    public string JoinTokenSecret { get; set; } = "";
    /// <summary>Play area for this map. Movement is clamped into these bounds.</summary>
    public MapBounds MapBounds { get; set; } = MapBounds.Default;

    /// <summary>
    /// The content set abilities resolve against, or null to run with none.
    /// </summary>
    /// <remarks>
    /// Null is a legitimate configuration and is what every test that does not care about
    /// abilities passes: <c>InputHandler</c> substitutes
    /// <see cref="Shared.GameLogic.Content.ContentDatabase.Empty"/>, so a cast then fails as
    /// "unknown ability" rather than as a null reference.
    /// </remarks>
    public Shared.GameLogic.Content.ContentDatabase? Content { get; set; }

    /// <summary>
    /// The map's collision world (ADR-28), loaded from <c>content/maps/&lt;map_id&gt;.json</c>
    /// by the composition root, or null for the flat protocol 2 world inside
    /// <see cref="MapBounds"/>. When set, its bounds REPLACE <see cref="MapBounds"/>.
    /// </summary>
    public Shared.GameLogic.World.MapGeometry? Geometry { get; set; }

    /// <summary>Loot tables rolled on death (server-only content), or null for no loot.</summary>
    public GameServer.Content.LootTables? Loot { get; set; }

    /// <summary>
    /// Seed of the deterministic loot RNG, or null to derive one from <see cref="MapId"/>.
    /// Never the wall clock: the same kills on the same server roll the same loot.
    /// </summary>
    public ulong? LootSeed { get; set; }

    /// <summary>
    /// Radius over which fresh player placements at the spawn point are spread
    /// (<see cref="ServerEnv.SpawnScatter"/>); 0 = all on the point.
    /// </summary>
    public float SpawnScatter { get; set; }

    /// <summary>
    /// Character store (ADR-31). When set, joins load the character named by the join
    /// token's <c>cid</c> (or the account's default character) through it and the save
    /// paths write <c>character_state</c>; when null, the legacy <see cref="PlayerStore"/>
    /// path is used unchanged.
    /// </summary>
    public ICharacterStore? CharacterStore { get; set; }

    /// <summary>The same live catalog served by /content and swapped by the simulation phase.</summary>
    public Content.LiveCatalog? LiveCatalog { get; set; }

    /// <summary>Durable with Postgres; memory for development hosts.</summary>
    public IEconomyOutbox? EconomyOutbox { get; set; }

    /// <summary>Must match the stack capacity configured on CharacterStore.</summary>
    public int BagCapacity { get; set; } = int.MaxValue;

    /// <summary>Validated vendor locations from this map's content.</summary>
    public IReadOnlyList<Shared.GameLogic.Content.VendorPoint> VendorPoints { get; set; }
        = Array.Empty<Shared.GameLogic.Content.VendorPoint>();

    /// <summary>
    /// Delta snapshots between full keyframes. 0 or less disables delta encoding
    /// (every snapshot is a full keyframe).
    /// </summary>
    public int KeyframeInterval { get; set; } = ServerDefaults.KeyframeInterval;

    /// <summary>
    /// Threads the AOI gather may spread itself over. <b>One is serial and is the
    /// default</b>, i.e. exactly the loop that shipped before the worker pool existed.
    ///
    /// <para>Above one, the gather is split across that many world-owned worker threads,
    /// but only once the tick has at least <c>TickLoop.GatherParallelMinViewers</c>
    /// viewers. It is opt-in rather than automatic because the measured gain is
    /// conditional: a gain at 500 viewers on both available measurements (1.8-2.4x at four
    /// workers phase-level, 2.0-2.7x through the tick), disputed at 200, and a loss at 50.
    /// Do not raise it without re-running <c>AoiGatherBenchmark</c> on the target hardware
    /// -- the numbers above come from a 12-core developer box that also hosts the load
    /// generator (ADR-7).</para>
    /// </summary>
    public int GatherWorkers { get; set; } = 1;

    /// <summary>Default maximum concurrent removal saves.</summary>
    public const int DefaultSaveConcurrency = 4;

    /// <summary>Maximum concurrent removal/on-demand saves.</summary>
    public int SaveConcurrency { get; set; } = DefaultSaveConcurrency;

    public TimeSpan HoldTtl { get; set; } = TimeSpan.FromSeconds(30);
    public TimeSpan SaveInterval { get; set; } = TimeSpan.FromSeconds(30);
    public IPlayerStore? PlayerStore { get; set; }
    public IAgonesSdk? AgonesSdk { get; set; }

    /// <summary>
    /// Host to advertise instead of the Agones node address — <c>GAMESERVER_ADVERTISE_HOST</c> /
    /// <c>--advertise-host</c>. <b>Host only, no port</b>, and read <b>only</b> when Agones is
    /// enabled and its status read succeeded.
    ///
    /// <para>It exists because <c>status.address</c> is the node's address on the cluster
    /// network and a client outside that network cannot dial it: on k3d the status says
    /// <c>172.20.0.3</c> and the address that answers is <c>127.0.0.1</c>, published by the
    /// serverlb. Agones knows the port and cannot know the host; this supplies the host and
    /// never the port.</para>
    ///
    /// <para>Not to be confused with <c>GAMESERVER_PUBLIC_ADDR</c>
    /// (<see cref="RegistrationOptions.PublicAddr"/>), which is a full <c>host:port</c> and
    /// is what gets advertised when Agones is <b>off</b>. Exactly one of the two applies in
    /// any given deployment.</para>
    /// </summary>
    public string? AdvertiseHost { get; set; }

    /// <summary>
    /// Hold the registry entry back until this pod's Agones GameServer reaches
    /// <c>Allocated</c>, instead of publishing it right after Ready —
    /// <c>GAMESERVER_REGISTER_ON_ALLOCATED</c> / <c>--register-on-allocated</c>.
    ///
    /// <para><b>Default false, which is the behaviour that shipped.</b> A fleet that has not
    /// been migrated must not change behaviour because this code exists; the flag is the
    /// migration.</para>
    ///
    /// <para><b>Inert unless Agones is enabled.</b> Outside a cluster — docker-compose, a
    /// local run, every test — there is no allocation to wait for, so gating on one would
    /// mean never registering at all. <see cref="IAgonesSdk.IsEnabled"/> is checked before
    /// this flag is honoured.</para>
    ///
    /// <para>What it buys: a <c>Ready</c> but unallocated replica holds no registry entry, so
    /// it is genuinely spare and <c>FindServer</c> cannot hand live players a pod Agones is
    /// free to delete on the next scale-down (ADR-18 decision 4, mechanism 2). It narrows
    /// ADR-14 decision 3, which put registration after Ready — Ready is still a precondition,
    /// it is simply no longer sufficient.</para>
    /// </summary>
    public bool RegisterOnAllocated { get; set; }

    /// <summary>
    /// The default join deadline: 90 seconds. See <see cref="DungeonJoinDeadline"/> for
    /// why it is not <c>constants.JoinTokenTTL</c>.
    /// </summary>
    public static readonly TimeSpan DefaultDungeonJoinDeadline = TimeSpan.FromSeconds(90);

    /// <summary>
    /// How long an instanced dungeon pod waits for its <b>first</b> player before ending its
    /// own run — <c>GAMESERVER_JOIN_DEADLINE_SECONDS</c> / <c>--join-deadline-seconds</c>.
    /// Zero or negative disables the deadline. Ignored outside dungeon mode.
    ///
    /// <para><b>Why it exists.</b> ADR-26 decision 6 will not shut down a pod that has never
    /// had a player, because a freshly scheduled pod must not race the party it was
    /// allocated for. The cost of that term, measured on dev, is that a pod which is
    /// allocated and then <i>never joined</i> satisfies the rule forever: it sits
    /// <c>Allocated</c>, Agones does not reclaim an Allocated pod (ADR-16), and the replica
    /// is gone until an operator releases it by hand. Two <c>cmd/dungeonprobe</c> runs
    /// consumed a two-replica fleet permanently. In production the same shape is any client
    /// that receives <c>{ServerAddr, JoinToken}</c> and dies before dialling.</para>
    ///
    /// <para><b>Why 90s and not the 30s join-token TTL.</b> ADR-26 named
    /// <c>constants.JoinTokenTTL</c> as the natural candidate, on the reasoning that the
    /// allocation is unusable by anyone once the token expires. That is true of the token
    /// and false of the deadline, because the two clocks do not start together: this one
    /// starts when the pod observes <c>Allocated</c>, and the gateway mints the token
    /// <i>after</i> that — it allocates, then waits up to
    /// <c>registry.DefaultAllocationWaitTimeout</c> (15s) for this pod to publish its
    /// registry entry, and only then signs a token that lives a further
    /// <c>constants.JoinTokenTTL</c> (30s). The last legitimate arrival is therefore ~45s
    /// after Allocated, and a 30s deadline would kill pods out from under parties still
    /// holding a valid token. 90s is twice that worst case: long enough that no honest join
    /// loses its instance, short enough that a leaked pod is reclaimed within a fleet's
    /// scale-up latency rather than never.</para>
    /// </summary>
    public TimeSpan DungeonJoinDeadline { get; set; } = DefaultDungeonJoinDeadline;

    /// <summary>
    /// Test seam: the clock the join-deadline watcher measures elapsed time on, to compare
    /// against <see cref="DungeonJoinDeadline"/>. Null (production) is
    /// <see cref="TimeProvider.System"/>, the same monotonic timestamp a <see cref="Stopwatch"/>
    /// reads, taken when the watch begins. A test that needs a short deadline to have "lapsed"
    /// supplies its own clock instead of sleeping, because with a real clock the deadline
    /// also races the test's own join: a host stall longer than the deadline between start
    /// and the join makes the instance release itself, correctly, under the player (#515).
    /// </summary>
    internal TimeProvider? JoinDeadlineClock { get; set; }

    public IEventStream? EventStream { get; set; }

    /// <summary>
    /// Analytics emitter for the <c>events:analytics</c> stream (ADR 0004 section 1): the
    /// server reports each stay to it (join, hold, final release) and each level change.
    /// Owned (and disposed) by the caller, after the server. When null the server creates a
    /// disabled emitter of its own, which counts every offered event as <c>no_sink</c>, and
    /// disposes it itself.
    /// </summary>
    public AnalyticsEmitter? Analytics { get; set; }

    public ILoggerFactory? LoggerFactory { get; set; }

    /// <summary>Optional metric instrument set. When null the server runs uninstrumented.</summary>
    public GameMetrics? Metrics { get; set; }

    /// <summary>
    /// Registry this server publishes itself into. When null the server does not
    /// self-register — the in-memory / single-process default, and what every test
    /// that does not care about the registry gets.
    /// </summary>
    public IServerRegistry? ServerRegistry { get; set; }

    /// <summary>
    /// Builds the per-tick simulation phase this host runs, or null for a host that
    /// simulates nothing of its own and only relays whatever entities exist.
    ///
    /// <para>A factory rather than an instance because the phase needs the world, which
    /// the host owns and creates. A factory rather than a flag because the core must not
    /// name any particular gameplay: the composition root in <c>Program.cs</c> decides
    /// what the game is, and this type stays content-agnostic. See
    /// <see cref="ISimulationPhase"/>.</para>
    ///
    /// <para>Default null. Tests and custom scenarios opt in explicitly.</para>
    /// </summary>
    public Func<EcsWorld, ILoggerFactory, Action<SimulationGroup, long, long>?, ISimulationPhase>?
        SimulationPhaseFactory { get; set; }

    /// <summary>
    /// Supplies the number published as <c>enemies_alive</c> on the status endpoint.
    ///
    /// <para>Set by the composition root, which knows what the game is. Null means the
    /// server publishes 0 — a content-free build has nothing to count, which is the
    /// correct answer rather than a missing feature.</para>
    ///
    /// <para>This replaced an <c>ISimulationPhase.TrackedEntityCount</c> member. That put
    /// the number behind a content-agnostic interface whose only consumer immediately
    /// renamed it after the content, and forced every future phase to summarise itself as
    /// a single unlabelled int — which stops composing as soon as there are two.</para>
    /// </summary>
    public Func<EcsWorld, int>? StatusEntityCount { get; set; }

    /// <summary>
    /// The number the status endpoint publishes as <c>bots_alive</c>: synthetic players in
    /// the world. Null means the server publishes 0.
    /// </summary>
    /// <remarks>
    /// A second function rather than a second use of <see cref="StatusEntityCount"/>,
    /// because they count different things and the endpoint publishes both. That is the
    /// composing the old single-int phase member could not do.
    /// </remarks>
    public Func<EcsWorld, int>? StatusBotCount { get; set; }

    /// <summary>
    /// The enemy population cap in force right now, published as <c>enemy_ai_max_now</c>.
    /// Null means the server publishes 0.
    /// </summary>
    /// <remarks>
    /// A function of the <b>world</b>, not of the connection count, and that distinction
    /// is the whole reason it exists. The cap scales on player entities; connections are a
    /// different number, and they differ by every synthetic player on the map. Deriving
    /// this from <c>players_online</c> reported a cap of 30 on a server actually running
    /// 1110 — a field that looked precise and was wrong by 37x.
    /// </remarks>
    public Func<EcsWorld, int>? StatusEnemyCap { get; set; }

    /// <summary>Nakama HTTP API base URL (e.g. <c>http://rpg-nakama:7350</c>). Null disables economy integration.</summary>
    public string? NakamaUrl { get; set; }

    /// <summary>Nakama <c>runtime.http_key</c> for server-to-server RPC calls.</summary>
    public string NakamaHttpKey { get; set; } = "";

    /// <summary>
    /// Transport for the Nakama hop. Null uses .NET's default handler and therefore .NET's
    /// own certificate validation, which is correct for <c>http://</c> and for an
    /// <c>https://</c> Nakama holding a CA-issued certificate.
    /// </summary>
    /// <remarks>
    /// The composition root sets this to <see cref="Nakama.NakamaTlsPin.CreatePinnedHandler"/>
    /// when <c>NAKAMA_TLS_PIN</c> names a certificate — the meta hop running its own TLS with
    /// a self-signed certificate (ADR-24). It is the same seam the batcher tests use to script
    /// Nakama's answers, which is why there is one property and not two.
    /// </remarks>
    public HttpMessageHandler? NakamaHttpHandler { get; set; }

    /// <summary>
    /// How this server describes itself in the registry. Required when
    /// <see cref="ServerRegistry"/> is set; ignored otherwise.
    /// </summary>
    public RegistrationOptions? Registration { get; set; }
}

/// <summary>
/// Main game server. Accepts KCP sessions, validates JWT tokens,
/// manages player entities with reconnect hold, runs the tick loop,
/// and periodically saves state.
/// Port of Go server/server.go.
/// </summary>
public sealed partial class GameServerHost : IAsyncDisposable
{
    /// <summary>Join refusal when the token names another game (ADR-33).</summary>
    public const string ReasonDifferentGame = "Token is for a different game";

    private readonly ServerOptions _options;
    private readonly EcsWorld _world;

    /// <summary>Resolved <see cref="ServerOptions.GatherWorkers"/>; 1 means serial.</summary>
    private readonly int _gatherWorkers;
    private readonly ConnectionManager _connections;

    /// <summary>Atomic capacity reservation for the join path; see <see cref="AdmissionController"/>.</summary>
    private readonly AdmissionController _admission;

    /// <summary>Bounded pool of accepted-but-not-joined transports; see <see cref="HandshakeGate"/>.</summary>
    private readonly HandshakeGate _handshakes;
    private readonly TickLoop _tickLoop;
    private readonly AsyncSaver _saver;
    private readonly InputHandler _inputHandler;

    /// <summary>The gameplay command channel (ADR-30); see <see cref="Commands.CommandRouter"/>.</summary>
    private readonly Commands.CommandRouter _commands;

    /// <summary>The command router, for tests.</summary>
    internal Commands.CommandRouter CommandRouter => _commands;

    /// <summary>
    /// Events produced by the current tick. Cleared by the tick loop before input runs and
    /// read by every connection's gather in the same tick — see
    /// <see cref="Snapshot.TickEventBuffer"/> for why its lifetime is exactly one tick.
    /// </summary>
    private readonly Snapshot.TickEventBuffer _tickEvents = new();
    private readonly IPlayerStore _playerStore;
    private readonly ICharacterStore? _characterStore;
    private readonly CharacterSessions _characterSessions = new();

    /// <summary>Character bound to each in-world player (ADR-31). Diagnostics and tests.</summary>
    public CharacterSessions Characters => _characterSessions;

    /// <summary>The play area: the map file's bounds when there is one, else <see cref="ServerOptions.MapBounds"/>.</summary>
    private readonly MapBounds _bounds;
    private readonly IAgonesSdk _agonesSdk;
    private readonly EventPublisher? _publisher;

    /// <summary>True when the server created <see cref="Analytics"/> and must dispose it.</summary>
    private readonly bool _ownsAnalytics;

    /// <summary>
    /// The analytics emitter of this server (ADR 0004): <see cref="ServerOptions.Analytics"/>
    /// or, when that is null, a disabled emitter the server owns. <c>Program.cs</c> installs
    /// <c>AnalyticsHooks.Sink</c> from it and reads its counters for <c>/status</c>. Every
    /// call on it is non-blocking, so the tick thread and the join path may call it.
    /// </summary>
    public AnalyticsEmitter Analytics { get; }
    private readonly Nakama.NakamaClient _nakamaClient;
    private readonly Nakama.KillRewardBatcher? _killBatcher;
    private readonly GameMetrics? _metrics;

    /// <summary>
    /// 1 Hz KCP counter sampler (#473): always on, its own thread, started once the listener is
    /// bound and stopped at shutdown. Never touched by the tick thread.
    /// </summary>
    private readonly Diagnostics.KcpCounterSampler _kcpSampler;

    /// <summary>
    /// Per-account refused-input tracking. Keyed by user id so it survives a reconnect —
    /// the existing per-connection input budget does not, which is the gap this closes.
    /// </summary>
    private readonly Input.InputAnomalyTracker _anomalies = new();

    /// <summary>
    /// Audits the ACCEPTED attack rate per account. Constructed in the body rather than
    /// initialised here because it needs the resolved tick rate.
    /// </summary>
    private readonly Input.AttackRateAudit _attackRates;

    /// <summary>
    /// Frame arrival-order measurement for ADR-22's open question on whether the
    /// nonce-as-sequence rule needs a sliding window.
    /// </summary>
    private readonly Observability.FrameOrderProbe _frameOrder = new();

    /// <summary>
    /// Bounded channel draining death events off the tick thread. The tick thread
    /// enqueues a value-type payload; a background task serializes and publishes.
    /// Bounded at 256 — a full channel drops writes (a missed kill event is
    /// acceptable; blocking the tick thread is not).
    /// </summary>
    private readonly Channel<PendingDeath> _deathChannel = Channel.CreateBounded<PendingDeath>(
        new BoundedChannelOptions(256)
        {
            FullMode = BoundedChannelFullMode.DropWrite,
            SingleReader = true,
            SingleWriter = false,
        });
    private readonly ILogger _logger;
    /// <summary>Keyring join tokens are verified against (JOIN_TOKEN_SECRET).</summary>
    private readonly JwtKeyring _joinKeys;
    /// <summary>Tracks consumed JTI values to prevent join token replay.</summary>
    private readonly JtiTracker _jtiTracker = new();
    private readonly ILoggerFactory _loggerFactory;

    /// <summary>
    /// The resolved simulation rates. Held past the constructor because the join response
    /// has to tell the client the CRITICAL rate to predict at (#93); without it the client
    /// falls back to its own hardcoded guess and desyncs silently.
    /// </summary>
    private readonly SimulationRates _rates;

    private readonly RegistrationService? _registration;

    /// <summary>
    /// The background wait for <c>Allocated</c> and the registration that follows it, when
    /// <see cref="ServerOptions.RegisterOnAllocated"/> is armed. Null on every other path.
    /// Held so shutdown can observe it rather than leave it dangling.
    /// </summary>
    private Task? _gatedRegistration;

    private ITransportListener? _listener;
    private CancellationTokenSource? _cts;

    /// <summary>
    /// Completed with the bound address once the listener is up, so a caller can learn the
    /// port an ephemeral (":0") bind actually got. Faulted if the bind throws and cancelled
    /// if the server shuts down before binding, so a waiter can never hang.
    /// </summary>
    private readonly TaskCompletionSource<string> _listening =
        new(TaskCreationOptions.RunContinuationsAsynchronously);

    /// <summary>
    /// The address the listener is bound to ("127.0.0.1:54321"), available as soon as the
    /// bind succeeds. Callers that listen on ":0" — tests, and any deployment that lets the
    /// kernel pick — must await this instead of choosing a port up front: picking a port,
    /// releasing it, and rebinding it later is a TOCTOU race another process can win.
    /// </summary>
    public Task<string> ListeningAddressAsync => _listening.Task;

    /// <summary>0 until the first ShutdownAsync caller wins the race, 1 afterwards.</summary>
    private int _shutdownStarted;

    /// <summary>
    /// Whether a teardown has been started. True as soon as a caller wins the race in
    /// <see cref="ShutdownAsync"/>, i.e. well before the teardown finishes — so a test
    /// asserting that a server has NOT decided to stop does not have to outwait the 2s
    /// client drain to find out.
    /// </summary>
    public bool ShutdownStarted => Volatile.Read(ref _shutdownStarted) != 0;

    /// <summary>0 until the first player join has reported Allocate to Agones, 1 afterwards.</summary>
    private int _allocateReported;

    /// <summary>Completed when the single real teardown finishes (or faults).</summary>
    private readonly TaskCompletionSource _shutdownComplete =
        new(TaskCreationOptions.RunContinuationsAsynchronously);

    /// <summary>Entity hold timers for reconnect (user ID -> hold CTS).</summary>
    private readonly ConcurrentDictionary<string, CancellationTokenSource> _holds = new();

    /// <summary>
    /// Whether this process is an instanced dungeon rather than an open-world map. Read
    /// once from <see cref="ServerOptions.Mode"/>, because three separate behaviours hang
    /// off it (ADR-26 decisions 5, 6 and 8) and a string compare at each of them is three
    /// chances to spell it differently.
    /// </summary>
    private readonly bool _isDungeon;

    /// <summary>The one spelling of dungeon mode. Case-insensitive; everything else is a map.</summary>
    /// <param name="mode">The configured <c>--mode</c> value.</param>
    /// <returns>True when <paramref name="mode"/> selects an instanced dungeon.</returns>
    internal static bool IsDungeonMode(string? mode) =>
        string.Equals(mode, "dungeon", StringComparison.OrdinalIgnoreCase);

    /// <summary>0 until a player has joined this process, 1 afterwards. Never resets.</summary>
    private int _everHadPlayer;

    /// <summary>
    /// Whether any player has ever joined this process. A dungeon pod that has not had one
    /// yet is a pod waiting for its party, not an empty instance — see
    /// <see cref="ShouldShutdownEmptyInstance"/>.
    /// </summary>
    public bool EverHadPlayer => Volatile.Read(ref _everHadPlayer) != 0;

    /// <summary>
    /// Entities currently in the world — the exact value the <c>gameserver_entities</c>
    /// gauge publishes. Exposed so lifecycle tests assert the number an operator sees
    /// rather than a parallel count that could agree while the gauge lies.
    /// </summary>
    public int EntityCount => _world.EntityCount;

    /// <summary>The server's world. Tests and diagnostics only.</summary>
    internal EcsWorld World => _world;

    /// <summary>The live connection of <paramref name="userId"/>, if any. Tests.</summary>
    internal Connection? ConnectionOf(string userId) => _connections.Get(userId);

    /// <summary>Run the on-removal save for one player now. Tests only.</summary>
    internal Task<bool> SavePlayerNowAsync(string userId) => _saver.SavePlayerAsync(userId);

    /// <summary>
    /// Connections currently registered in <see cref="ConnectionManager"/> — the set the
    /// snapshot broadcast iterates, and the exact value the <c>gameserver_connections</c>
    /// gauge and <c>/status</c>'s <c>connections</c> publish.
    /// </summary>
    /// <remarks>
    /// <b>Deliberately distinct from <c>players_online</c>, and the two disagreeing is the
    /// diagnostic signal.</b> <c>players_online</c> is an independently balanced counter
    /// (<see cref="GameMetrics.PlayerJoined"/>/<see cref="GameMetrics.PlayerLeft"/>), not
    /// derived from this set, so a leaked registration or a missed balance shows up as a
    /// gap between them and nowhere else. Broadcast cost is paid per CONNECTION, so this is
    /// the number that explains snapshot bandwidth; <c>players_online</c> is the number an
    /// operator reads to decide a pod is idle. #401 was diagnosed from three 30s samples
    /// and a source read precisely because this number was not published.
    /// </remarks>
    public int Connections => _connections.Count;

    /// <summary>
    /// Per-connection delivery state folded over every live connection, for <c>/status</c>
    /// (#473): the deepest data lane, total DropOldest drops, and the worst KCP session. Takes
    /// each session's lock once; scrape thread only.
    /// </summary>
    public DeliveryStats ReadDeliveryStats()
    {
        var stats = new DeliveryStats { KcpRemoteWindowMin = -1 };
        _connections.ForEach(conn =>
        {
            int depth = conn.SendQueueDepth;
            if (depth > stats.SendQueueDepthMax) stats.SendQueueDepthMax = depth;
            stats.SendDroppedOldest += conn.SendDroppedOldest;
            var k = conn.ReadKcpCounters();
            if (k.WaitSnd < 0) return;
            if (k.WaitSnd > stats.KcpWaitSndMax) stats.KcpWaitSndMax = k.WaitSnd;
            if (k.RtoMs > stats.KcpRtoMaxMs) stats.KcpRtoMaxMs = k.RtoMs;
            if (stats.KcpRemoteWindowMin < 0 || k.RemoteWindow < stats.KcpRemoteWindowMin)
                stats.KcpRemoteWindowMin = k.RemoteWindow;
        });
        return stats;
    }

    /// <summary>
    /// The always-on 1 Hz KCP counter sampler (#473). Its published sample is what
    /// <c>/status</c>'s <c>kcp_connections</c> and the <c>gameserver_kcp_*_max</c> gauges read;
    /// reading it never takes a KCP session lock.
    /// </summary>
    public Diagnostics.KcpCounterSampler KcpSampler => _kcpSampler;

    /// <summary>See <see cref="ReadDeliveryStats"/>.</summary>
    public sealed class DeliveryStats
    {
        /// <summary>Deepest drop-oldest data lane over live connections.</summary>
        public int SendQueueDepthMax;
        /// <summary>DropOldest drops summed over live connections (closed ones are gone).</summary>
        public long SendDroppedOldest;
        /// <summary>Largest KCP WaitSnd (segments queued or unacknowledged) over live sessions.</summary>
        public int KcpWaitSndMax;
        /// <summary>Largest current KCP retransmission timeout, in milliseconds.</summary>
        public int KcpRtoMaxMs;
        /// <summary>Smallest receive window a peer advertises; -1 with no KCP session.</summary>
        public int KcpRemoteWindowMin;
    }

    /// <summary>Reconnect holds currently pending. Diagnostics and tests.</summary>
    public int PendingHolds => _holds.Count;

    /// <summary>
    /// Whether <paramref name="userId"/>'s entity is held out of enemies' reach for a
    /// reconnect (<see cref="PlayerTag.Linkdead"/>). False for an unknown id. Tests only:
    /// it takes the world write lock and allocates a closure, so it is not for the tick path.
    /// </summary>
    internal bool IsLinkdead(string userId)
    {
        bool linkdead = false;
        _world.UpdateComponents(writer =>
        {
            EntityHandle handle = writer.Resolve(userId);
            if (handle.IsValid) linkdead = writer.PlayerTagOf(in handle).Linkdead;
        });
        return linkdead;
    }

    /// <summary>
    /// Accepted transports currently inside the join handshake — the value the
    /// <c>gameserver_handshakes_pending</c> gauge and <c>/status</c> publish.
    /// </summary>
    public int PendingHandshakes => _handshakes.Pending;

    /// <summary>
    /// Counters of the KCP listener (sessions, flood-protection refusals, datagram drops),
    /// or null before the listener is bound.
    /// </summary>
    public KcpListenerStats? TransportStats => _listener?.Stats;

    /// <summary>Capacity reservations taken and not yet committed or released. Diagnostics and tests.</summary>
    public int PendingReservations => _admission.PendingReservations;

    /// <summary>Inputs queued for the next tick. Diagnostics and tests.</summary>
    public int PendingInputCount => _world.PendingInputCount;

    /// <summary>Current simulation tick number.</summary>
    public ulong CurrentTick => _tickLoop.CurrentTick;

    /// <summary>
    /// The <b>measured</b> base-tick rate in Hz over the last completed window — as opposed
    /// to <see cref="ServerOptions.SimulationRates"/>, which is what was configured. 0 until
    /// the first window completes.
    ///
    /// <para>Derived entirely from <see cref="System.Diagnostics.Stopwatch"/>. Publishing
    /// this is what stops an observer deriving a rate from <c>current_tick / uptime</c>,
    /// which mixes clocks and reported a healthy 60Hz loop as 54Hz (#147, #153).</para>
    /// </summary>
    public double AchievedTickHz => _tickLoop.AchievedTickHz;

    /// <summary>Number of enemies currently alive.</summary>
    /// <summary>
    /// The number the status endpoint publishes as <c>enemies_alive</c>.
    ///
    /// <para>The core does not compute it and does not know what it counts. The
    /// composition root supplies <see cref="ServerOptions.StatusEntityCount"/> — it is
    /// the one place that is allowed to know what the game is — and the property name is
    /// kept because the Unity DOTS sample polls <c>/status</c> and reads that field. The
    /// name is a wire contract; what fills it is not.</para>
    /// </summary>
    public int EnemiesAlive => _options.StatusEntityCount?.Invoke(_world) ?? 0;

    /// <summary>
    /// The number the status endpoint publishes as <c>bots_alive</c>. Supplied by the
    /// composition root for the same reason <see cref="EnemiesAlive"/> is.
    /// </summary>
    public int BotsAlive => _options.StatusBotCount?.Invoke(_world) ?? 0;

    /// <summary>The number the status endpoint publishes as <c>enemy_ai_max_now</c>.</summary>
    public int EnemyCapNow => _options.StatusEnemyCap?.Invoke(_world) ?? 0;

    /// <summary>
    /// Attack-path counters for <c>/status</c>. Single-writer (tick thread), read
    /// without synchronisation — see <see cref="Input.InputHandler.AttackTelemetry"/>.
    /// </summary>
    public Input.InputHandler.AttackTelemetry AttackStats => _inputHandler.Attacks;

    /// <summary>Ability-path counters, for <c>/status</c>.</summary>
    public Input.InputHandler.AbilityTelemetry AbilityStats => _inputHandler.Abilities;

    /// <summary>
    /// Events dropped because one tick produced more than <see cref="Snapshot.TickEventBuffer.Capacity"/>.
    /// </summary>
    public long TickEventsDropped => _tickEvents.Dropped;

    /// <summary>
    /// Per-account refused-input counts and anomaly scores. Observation only.
    /// </summary>
    public Input.InputAnomalyTracker Anomalies => _anomalies;

    /// <summary>
    /// The resolver every damage and death in this world goes through. For the debug kill
    /// hook (<c>Scaffolding.DebugKillPhase</c>), which must reach death the way play does.
    /// </summary>
    internal Gameplay.CombatResolver Combat => _inputHandler.Combat;

    /// <summary>The accepted-attack-rate audit (roadmap A4). Observation only.</summary>
    public Input.AttackRateAudit AttackRates => _attackRates;

    /// <summary>Frame arrival-order measurement. See <see cref="Observability.FrameOrderProbe"/>.</summary>
    public Observability.FrameOrderProbe FrameOrder => _frameOrder;

    /// <summary>
    /// The AOI radius this host actually built its world and tick loop with. Tests.
    /// </summary>
    /// <remarks>
    /// <see cref="ServerOptions.Aoi"/> has to reach TWO places — the spatial index's cell
    /// size and the gather radius — and wiring only one of them produces a server that is
    /// entirely correct and quietly slower, which no snapshot assertion can see. These
    /// expose what was wired rather than what was asked for, so a test can compare them.
    /// </remarks>
    internal float WiredAoiRadius => _tickLoop.AoiRadius;

    /// <summary>The spatial index cell size this host's world was built with. Tests.</summary>
    internal float WiredAoiCellSize => _world.AoiIndexCellSize;

    public GameServerHost(ServerOptions options)
    {
        _options = options;
        _isDungeon = IsDungeonMode(options.Mode);
        _loggerFactory = options.LoggerFactory ?? GameServer.Observability.Logging.ServerLogging.CreateFactory(
            GameServer.Observability.Logging.LogSettings.Default, options.GameId, options.MapId, options.ServerId);
        _logger = _loggerFactory.CreateLogger<GameServerHost>();

        // Join tokens are verified against JOIN_TOKEN_SECRET (required, enforced
        // by Program.cs at startup). Both may be a "current,previous" rotation
        // list; every entry verifies.
        _joinKeys = JwtKeyring.Parse(options.JoinTokenSecret);
        if (!_joinKeys.IsValid)
        {
            // Fail closed, loudly: no key means no join can ever succeed.
            _logger.LogWarning(
                "No join-token secret configured (JOIN_TOKEN_SECRET is empty) -- " +
                "every join will be rejected");
        }

        _metrics = options.Metrics;
        // Worker slots exist for the gather; the simulation schedule is still serial.
        // One slot is the old world exactly.
        _gatherWorkers = options.GatherWorkers < 1 ? 1 : options.GatherWorkers;
        _world = new EcsWorld(_gatherWorkers, options.Aoi.Radius);
        _metrics?.SetEntityCountProvider(() => _world.EntityCount);
        _connections = new ConnectionManager();
        _admission = new AdmissionController(_connections, options.Capacity);
        _handshakes = new HandshakeGate(options.MaxPendingHandshakes);
        _metrics?.SetPendingHandshakesProvider(() => _handshakes.Pending);
        _metrics?.SetConnectionCountProvider(() => _connections.Count);
        _kcpSampler = new Diagnostics.KcpCounterSampler(_connections, options.KcpSampleTrace,
            _loggerFactory.CreateLogger<Diagnostics.KcpCounterSampler>());
        _metrics?.SetKcpSampler(_kcpSampler);

        // Ingestion bounds (F04). The world-wide bound defaults to "every admitted player
        // spending their whole per-tick budget at once", which is the largest drain a
        // rule-abiding population can produce; anything above it is a flood.
        int perConnection = options.MaxInputsPerConnection < 1
            ? EcsWorld.DefaultMaxInputsPerConnection
            : options.MaxInputsPerConnection;
        int worldWide = options.MaxPendingInputs > 0
            ? options.MaxPendingInputs
            : (int)Math.Min(int.MaxValue, (long)Math.Max(1, options.Capacity) * perConnection);
        _world.ConfigureInputBounds(perConnection, worldWide);

        _playerStore = options.PlayerStore ?? new MemoryPlayerStore();
        _agonesSdk = options.AgonesSdk ?? new NoopAgonesSdk();
        _liveCatalog = options.LiveCatalog ?? CreateLocalCatalog(options);
        _liveCatalog.Changed += OnCatalogChanged;

        _nakamaClient = new Nakama.NakamaClient(
            string.IsNullOrWhiteSpace(options.NakamaUrl) ? "http://economy.disabled" : options.NakamaUrl,
            options.NakamaHttpKey,
            _loggerFactory.CreateLogger<Nakama.NakamaClient>(),
            string.IsNullOrWhiteSpace(options.NakamaUrl) ? new DisabledEconomyHandler() : options.NakamaHttpHandler,
            options.GameId);
        if (!string.IsNullOrWhiteSpace(options.NakamaUrl))
        {
            // One reward_kills call per killer per flush, instead of two HTTP RPCs and
            // two meta-DB transactions per kill (#233).
            _killBatcher = new Nakama.KillRewardBatcher(
                _nakamaClient,
                options.MapId,
                _loggerFactory.CreateLogger<Nakama.KillRewardBatcher>(),
                _metrics,
                catalogVersion: () => _liveCatalog.Current.Version,
                granted: OnKillRewardsGranted);
        }

        var eventStream = options.EventStream ?? new NoopEventStream();
        _publisher = new EventPublisher(eventStream, _loggerFactory.CreateLogger<EventPublisher>(), _metrics, gameId: options.GameId);

        // Analytics (ADR 0004): the caller's emitter, or a disabled one this server owns.
        _ownsAnalytics = options.Analytics is null;
        Analytics = options.Analytics ?? new AnalyticsEmitter(null, AnalyticsSettings.Disabled,
            options.GameId, _loggerFactory.CreateLogger<AnalyticsEmitter>(), _metrics);

        SimulationRates rates = options.SimulationRates ?? SimulationRates.Uniform(options.TickRate);
        _rates = rates;

        // Core v3 world (ADR-28..31): geometry, content for stat defaults, loot, and the base
        // rate the hitbox history, statuses and projectiles step at. Configured before the
        // input handler is built, which reads the geometry.
        _bounds = options.Geometry?.Bounds ?? options.MapBounds;
        _world.Gameplay.Configure(
            geometry: options.Geometry ?? Shared.GameLogic.World.MapGeometry.Flat(_bounds),
            content: _liveCatalog.Current.Content,
            loot: _liveCatalog.Current.Loot,
            baseHz: rates.BaseHz,
            lootSeed: options.LootSeed ?? DeriveLootSeed(options.MapId),
            catalog: () => _liveCatalog.Current);
        _world.Gameplay.SpawnScatter = options.SpawnScatter;
        _characterStore = options.CharacterStore;
        if (_characterStore != null)
        {
            var outbox = options.EconomyOutbox ?? new MemoryEconomyOutbox();
            _economy = new Economy.EconomyCore(_characterStore, outbox, _nakamaClient,
                () => _liveCatalog.Current, _loggerFactory.CreateLogger<Economy.EconomyCore>(),
                _metrics, bagCapacity: options.BagCapacity, accountAvailable: !string.IsNullOrWhiteSpace(options.NakamaUrl));
            _economy.Applied += OnEconomyApplied;
            _economy.LevelChanged += OnLevelChanged;
            _reconciler = new Economy.EconomyReconciler(_economy, outbox,
                _loggerFactory.CreateLogger<Economy.EconomyReconciler>(), _metrics);
            _characterRewards = new Economy.KillCharacterRewards(_economy, () => _liveCatalog.Current,
                userId => _characterSessions.TryGet(userId, out var binding) ? binding.CharacterId : null,
                _loggerFactory.CreateLogger<Economy.KillCharacterRewards>());
            if (!string.IsNullOrWhiteSpace(options.NakamaUrl))
                _deliveries = new Economy.DeliveryPuller(_economy, _nakamaClient, () => _liveCatalog.Current,
                    EconomyBindings, _loggerFactory.CreateLogger<Economy.DeliveryPuller>(), _metrics);
        }

        // Same two inputs the per-attack cooldown uses, so the audit's bound is derived
        // from the rule it is auditing rather than restated next to it.
        _attackRates = new Input.AttackRateAudit(
            rates.MovementHz,
            TuningHooks.AttackCooldownTicks(rates.MovementHz));

        _inputHandler = new InputHandler(
            _world,
            _loggerFactory.CreateLogger<InputHandler>(),
            OnEntityDeath,
            // MovementHz, which is also the value published as JoinTokenResponse.tick_rate:
            // the rate a client predicts at has to be the rate this handler integrates at,
            // and reading the same property in both places is what keeps them from drifting
            // (docs/API.md, "tick_rate is the client's prediction rate").
            //
            // It is the base-timeline rate for a second reason too: the attack cooldown is
            // counted in base ticks (Combat.CooldownUntilTick is compared against the base
            // tick), so AttackCooldownTicks must be derived from the rate that advances it.
            // Passing the world rate here would make a 500ms cooldown last 2s.
            rates.MovementHz,
            _bounds,
            // Refused input feeds two places at once: the per-reason counters (both
            // surfaces) and the per-account anomaly score. Wired here rather than inside
            // InputHandler so that class keeps no dependency on the observability stack —
            // a dozen tests construct it directly.
            (userId, reason) =>
            {
                _metrics?.RecordInputRejected(reason);
                if (_anomalies.Record(userId, reason))
                {
                    // First crossing of the threshold in this decay window. Logged at
                    // Warning because it is the one moment an operator can act on; the
                    // score itself is on /status for anyone looking. It does NOT act on
                    // the player - see InputAnomalyTracker for why observation comes
                    // before enforcement.
                    _logger.LogWarning(
                        "Input anomaly threshold crossed for {UserId} (latest reason {Reason}). " +
                        "Observation only, no action taken.",
                        userId, InputRejection.Label(reason));
                    _metrics?.RecordAnomalyAlert();
                }
            },
            // Accepted attacks feed the rate audit. Keyed on the account so it survives the
            // reconnect that resets the entity's cooldown -- which is the hole it exists to
            // see (AttackRateAudit).
            (userId, tick) =>
            {
                if (_attackRates.RecordAccepted(userId, tick))
                {
                    _logger.LogWarning(
                        "Accepted attack rate for {UserId} exceeded what the cooldown permits " +
                        "({Permitted} in {Window} ticks). Observation only, no action taken.",
                        userId, _attackRates.Permitted, _attackRates.WindowTicks);
                    _metrics?.RecordAttackRateViolation();
                }
            },
            _tickEvents,
            options.Content,
            // How long a one-shot action stays latched, in BASE ticks: exactly one world
            // interval. Actions are written on the critical group and sampled by the
            // snapshot gather on the world group, so at the 60/15 default only one write
            // in four can ever be observed. Without this an attack reaches the wire on a
            // one-in-four coin flip and reads as "the animation sometimes does not play".
            //
            // Derived from the schedule rather than configured, for the same reason the
            // cooldown is: the value that makes it correct is the sampling period, and a
            // second knob that can disagree with the schedule is a knob that will.
            oneShotHoldTicks: rates.WorldEvery);

        // The observer is handed to the phase at construction rather than set afterwards:
        // a phase must hold no mutable instance state (ADR-12), and a settable observer is
        // precisely that.
        GameMetrics? metrics = _metrics;
        Action<SimulationGroup, long, long>? onGroupRan = metrics == null
            ? null
            : (group, start, end) => metrics.RecordGroupRun(group, start, end);
        ISimulationPhase? simulationPhase =
            options.SimulationPhaseFactory?.Invoke(_world, _loggerFactory, onGroupRan);

        _tickLoop = new TickLoop(
            _world,
            _inputHandler,
            _tickEvents,
            _connections,
            rates,
            options.Aoi.Radius,
            _loggerFactory.CreateLogger<TickLoop>(),
            _metrics,
            options.KeyframeInterval,
            simulationPhase,
            AchievedRateMeter.DefaultWindowSeconds,
            _gatherWorkers);

        // Wired here rather than next to the entity-count provider above, because the tick
        // loop that owns the meter does not exist until this line.
        _metrics?.SetAchievedTickHzProvider(() => _tickLoop.AchievedTickHz);

        _saver = new AsyncSaver(
            _playerStore,
            _world,
            options.MapId,
            options.SaveInterval,
            _loggerFactory.CreateLogger<AsyncSaver>(),
            _metrics,
            // A dungeon instance writes HP and nothing else. Writing the row in full here
            // would stamp the instance's id over the player's origin map, and they would
            // come back to that map's spawn point rather than where they left — a silent
            // permanent teleport as the price of a dungeon run (ADR-26 decision 5).
            _isDungeon ? PlayerSaveScope.StatsOnly : PlayerSaveScope.Full,
            characters: _characterStore,
            sessions: _characterSessions,
            saveConcurrency: options.SaveConcurrency);

        _commands = new Commands.CommandRouter(
            _world,
            _characterStore,
            _characterSessions,
            options.Content,
            options.ServerId,
            // Process start in ms, hex: grant ids of this run cannot collide with a previous
            // run of the same server id (see CommandRouter's constructor).
            DateTimeOffset.UtcNow.ToUnixTimeMilliseconds().ToString("x"),
            _metrics,
            _loggerFactory.CreateLogger<Commands.CommandRouter>(),
            _saver.SavePlayerAsync,
            economy: _economy,
            catalog: () => _liveCatalog.Current,
            vendorPoints: options.VendorPoints,
            pushResourcesChanged: false);

        if (options.ServerRegistry != null)
        {
            if (options.Registration == null)
            {
                throw new ArgumentException(
                    $"{nameof(ServerOptions.Registration)} is required when {nameof(ServerOptions.ServerRegistry)} is set",
                    nameof(options));
            }

            // The MODE decides the scope, not the composition root: a dungeon pod must
            // never reach the map index, whoever built the options and whatever they put
            // in them (ADR-26 decision 8). The hash is still written — it is where the
            // gateway reads this instance's dialable address from.
            var registration = _isDungeon
                ? options.Registration with { Scope = RegistrationScope.HashOnly }
                : options.Registration;

            _registration = new RegistrationService(
                options.ServerRegistry,
                registration,
                _connections.SnapshotUserIds,
                _loggerFactory.CreateLogger<RegistrationService>());
        }
    }

    /// <summary>Start the server and listen for connections.</summary>
    public async Task RunAsync(string addr, CancellationToken ct)
    {
        _cts = CancellationTokenSource.CreateLinkedTokenSource(ct);

        // Bind the KCP listener. It yields a reliable ordered stream per session, so
        // everything above the listener is transport-agnostic.
        try
        {
            _listener = TransportFactory.Listen(_options.Transport, addr, _options.TransportKey, _logger,
                _options.KcpLimits);
            var listener = _listener;
            _metrics?.SetKcpStatsProvider(() => listener.Stats);
            _kcpSampler.Start();
        }
        catch (Exception ex)
        {
            // Anyone awaiting ListeningAddressAsync must observe the bind failure rather
            // than wait for an address that will never arrive.
            _listening.TrySetException(ex);
            throw;
        }

        // Log the actual bound address (important when port=0 for ephemeral port allocation)
        var actualAddr = _listener.LocalEndPoint;

        // Publish the bound address before anything else can await it. The socket is already
        // listening at this point, so a client that connects on this signal lands in the
        // accept backlog even if the accept loop has not started yet.
        _listening.TrySetResult(actualAddr);

        _logger.LogInformation(
            "Game server listening on {Addr} via {Transport} (mode={Mode}, map={MapId}, id={ServerId})",
            actualAddr, _listener.Kind, _options.Mode, _options.MapId, _options.ServerId);

        // Mark ready with Agones. The listener is already bound at this point, so Ready
        // never claims a server that is not accepting. HttpAgonesSdk swallows sidecar
        // failures, so this cannot throw and cannot delay the registration below by more
        // than its request timeout.
        await _agonesSdk.ReadyAsync();

        // Learn the address Agones gave us, and advertise THAT (ADR-15 decision 2, option A).
        //
        // Under `portPolicy: Dynamic` the host port is chosen by the scheduler, so no
        // configuration can name it: the fleet manifest passes `--addr=:9000` and sets no
        // GAMESERVER_PUBLIC_ADDR, and without this read the server registers the hostless
        // `:9000`, which the gateway hands to the client verbatim and the client cannot
        // dial. That — not the health loop — is why the Agones path has never carried a
        // player.
        //
        // The read sits HERE and nowhere else: after ReadyAsync, because the address only
        // exists once the pod is scheduled, and before StartAsync, because the first thing
        // written to Redis must already be the right value rather than a wrong one repaired
        // a heartbeat later.
        //
        // Every failure mode falls back to the configured address, which is what running
        // outside a cluster must keep doing. GetAddressAsync never throws and returns null
        // on anything it cannot use.
        if (_agonesSdk.IsEnabled && _registration != null)
        {
            var assigned = await _agonesSdk.GetAddressAsync();
            if (assigned != null)
            {
                var configured = _registration.PublicAddr;

                // The port is always Agones'. Only the host can be overridden, and it has to
                // be: status.address is the node address on the cluster network, which a
                // client outside that network cannot dial (measured on k3d — the status says
                // 172.20.0.3 and the address that answers is 127.0.0.1, published by the
                // serverlb). Configuration supplying the port instead would put us straight
                // back into the bug this whole path exists to fix.
                var hostOverride = AgonesGameServerAddress.NormalizeHostOverride(
                    _options.AdvertiseHost, _logger);
                var advertised = hostOverride == null ? assigned : assigned.WithHost(hostOverride);

                _registration.OverridePublicAddr(advertised.ToString());

                // One line, deliberately naming where each half came from. When this is
                // wrong in production it is wrong silently — the server runs, the registry
                // looks healthy, and only the client knows — so the diagnosis has to be
                // sitting in the log before anyone goes looking for it.
                _logger.LogInformation(
                    "Advertising {Advertised} (host from {HostSource}, port {Port} from Agones status); " +
                    "configured value '{Configured}' not used",
                    advertised,
                    hostOverride == null
                        ? "Agones status.address"
                        : "GAMESERVER_ADVERTISE_HOST",
                    advertised.Port,
                    configured);

                if (hostOverride == null)
                {
                    // Not an error — inside the cluster it is right — but it is the single
                    // most likely reason a client cannot connect to a working server.
                    _logger.LogInformation(
                        "GAMESERVER_ADVERTISE_HOST is unset, so clients are handed the Agones node " +
                        "address '{Host}'. That is correct only where the node itself is reachable; " +
                        "set it to the host clients actually dial (the load-balancer or ingress " +
                        "address) if they are outside the cluster network.",
                        advertised.Address);
                }
            }
            else
            {
                // GAMESERVER_ADVERTISE_HOST is deliberately NOT applied here. Without the
                // status read there is no Agones port to pair it with, and pairing the
                // override host with a CONFIGURED port would invent an address that was
                // never assigned to anything — a plausible-looking value pointing nowhere,
                // which is worse to debug than the honestly-wrong configured one.
                _logger.LogWarning(
                    "Agones is enabled but its GameServer status could not be read; advertising " +
                    "the configured address '{Configured}' unchanged. Under portPolicy: Dynamic " +
                    "that value is almost certainly not dialable by a client. " +
                    "GAMESERVER_ADVERTISE_HOST is not applied without a port from Agones.",
                    _registration.PublicAddr);
            }
        }

        // Publish ourselves into the server registry the gateway reads, and keep the
        // entry alive. Done after the listener is up so we never advertise an address
        // that is not accepting yet — and after the bind, so a port=0 ephemeral listen
        // advertises the port it actually got.
        //
        // It is also deliberately after ReadyAsync (ADR-14 decision 3): registering first
        // would advertise an address that Agones may still be about to kill, which is the
        // ordering that lets the two writers — Agones over pod lifecycle, this server over
        // the Redis `map_id -> server` entry — disagree about whether the server exists.
        // On shutdown the order reverses: deregister first, then Agones Shutdown.
        //
        // Under GAMESERVER_REGISTER_ON_ALLOCATED the entry is held back further still, until
        // Agones reports this GameServer as Allocated (ADR-18 decision 4, mechanism 2). That
        // narrows ADR-14 decision 3 rather than reversing it: Ready still comes first and is
        // still a precondition — it has simply stopped being sufficient, because on a fleet
        // whose replicas all carry one GAMESERVER_MAP_ID a second Ready pod is a second live
        // server for that map with no allocation involved.
        //
        // The wait runs OFF this path, in the background, and that is load-bearing in two
        // ways: the health loop below has to be pinging while a buffer pod sits unallocated
        // (a pod that blocks here never pings and Agones kills it), and the listener has to
        // be accepting, because a client that reaches a just-allocated pod directly should
        // not be refused while the state read is still in flight.
        if (_registration != null)
        {
            if (_options.RegisterOnAllocated && _agonesSdk.IsEnabled)
            {
                var gateLogger = _loggerFactory.CreateLogger("AgonesAllocationGate");
                var gateCt = _cts.Token;
                _gatedRegistration = Task.Run(async () =>
                {
                    try
                    {
                        if (!await AgonesAllocationGate.WaitForAllocatedAsync(
                                _agonesSdk, gateCt, gateLogger))
                        {
                            // Cancelled: shutting down before ever being allocated. Nothing
                            // was published, so there is nothing to take away.
                            return;
                        }

                        await _registration.StartAsync(gateCt);
                    }
                    catch (OperationCanceledException) { /* shutdown raced the gate */ }
                    catch (Exception ex)
                    {
                        // An unobserved exception here would take the process down at a GC
                        // rather than at the fault. Registration failure is already
                        // non-fatal everywhere else and stays so here.
                        _logger.LogError(ex,
                            "Gated registration failed; this server will not appear in the registry");
                    }
                }, CancellationToken.None);
            }
            else
            {
                if (_options.RegisterOnAllocated && !_agonesSdk.IsEnabled)
                {
                    // Honouring the flag here would mean waiting for an allocation that
                    // cannot happen, i.e. never registering. Say so rather than hanging.
                    _logger.LogWarning(
                        "GAMESERVER_REGISTER_ON_ALLOCATED is set but Agones is disabled, so it is " +
                        "IGNORED — there is no GameServer object to reach Allocated. Registering " +
                        "at startup as usual.");
                }

                await _registration.StartAsync(_cts.Token);
            }
        }

        // The bounded join deadline (ADR-26). Dungeon mode only — a map server is
        // allocated for nobody in particular, so "nobody joined" is not a fault there — and
        // only when a positive deadline is configured. It runs in the background for the
        // same reason the allocation gate does: it may wait a long time for Allocated, and
        // the listener has to be accepting and the health loop pinging throughout.
        //
        // Fire-and-forget rather than held: ShutdownAsync must not await this task, because
        // this task is one of the callers of ShutdownAsync.
        if (_isDungeon && _options.DungeonJoinDeadline > TimeSpan.Zero)
        {
            var deadlineCt = _cts.Token;
            _ = Task.Run(async () =>
            {
                try { await WatchJoinDeadlineAsync(deadlineCt); }
                catch (OperationCanceledException) { /* shutdown raced the deadline */ }
                catch (Exception ex)
                {
                    // Unobserved, this would take the process down at a GC rather than at
                    // the fault. A failed deadline watch must degrade to the pre-existing
                    // behaviour (the pod leaks), not to a crash.
                    _logger.LogError(ex,
                        "The dungeon join-deadline watch failed; this instance will not " +
                        "release itself if its party never arrives");
                }
            }, CancellationToken.None);
        }

        // Start background tasks
        _reconciler?.Start(); // Includes the boot recovery pass.
        _characterRewards?.Start();
        _deliveries?.Start();
        var tickTask = _tickLoop.RunAsync(_cts.Token);
        var saveTask = _saver.RunAsync(_cts.Token);
        var deathDrainTask = DrainDeathEventsAsync(_cts.Token);

        // The health loop only runs against a real SDK (ADR-14 decision 4). Pinging
        // NoopAgonesSdk logged "health loop started" and then reported nothing to anyone,
        // which reads in a log exactly like a working liveness contract.
        //
        // 2s, against the dotnet fleet manifest's health periodSeconds: 5 — two pings per
        // window, so one dropped request is not a strike. Once the manifest's
        // `disabled: true` comes off, a tick loop that starves this task long enough is a
        // pod restart; ADR-13's overload path (drop the backlog, resynchronise) is what
        // keeps a merely-slow server from being killed as a dead one.
        var healthTask = _agonesSdk.IsEnabled
            ? AgonesHealthLoop.RunAsync(_agonesSdk, TimeSpan.FromSeconds(2), _cts.Token,
                _loggerFactory.CreateLogger("AgonesHealth"))
            : Task.CompletedTask;

        // Accept loop
        var acceptTask = AcceptLoopAsync(_cts.Token);

        // Wait for any to complete (usually cancellation)
        await Task.WhenAny(tickTask, saveTask, acceptTask);

        // Shut down
        await ShutdownAsync();
    }

    /// <summary>
    /// Graceful shutdown: stop accepting, close connections, final save, agones shutdown.
    /// Idempotent and safe to call concurrently: the first caller performs the teardown,
    /// every other caller awaits that same teardown and observes the same outcome.
    /// RunAsync calls this at its tail while the owner (test harness, SIGTERM handler,
    /// Agones drain) usually calls it too — without the guard the two racers both walk
    /// the hold table and one cancels a CancellationTokenSource the other already
    /// disposed, throwing ObjectDisposedException out of a pod that should have drained.
    /// </summary>
    public async Task ShutdownAsync()
    {
        // Only the first caller runs the teardown; the rest await its completion so
        // "shutdown returned" always means "final save finished", never "someone else
        // started one".
        if (Interlocked.Exchange(ref _shutdownStarted, 1) != 0)
        {
            await _shutdownComplete.Task;
            return;
        }

        try
        {
            _logger.LogInformation("Shutting down game server...");

            // The CTS is never disposed before the run task completes (see DisposeAsync),
            // but a caller-supplied linked token can still be torn down underneath us.
            try { _cts?.Cancel(); } catch (ObjectDisposedException) { /* already gone */ }

            // If we are shutting down before the bind ever completed, release anyone waiting
            // on the address instead of leaving them on a task that will never finish.
            _listening.TrySetCanceled();

            // Drain the hold table by removal so each CTS has exactly one owner. The
            // reconnect path (HandleConnectionAsync) races us for the same entries and
            // also takes ownership via TryRemove, so whoever wins disposes it once.
            foreach (var userId in _holds.Keys)
            {
                if (!_holds.TryRemove(userId, out var holdCts))
                    continue;
                try { holdCts.Cancel(); } catch (ObjectDisposedException) { /* already gone */ }
                holdCts.Dispose();
            }

            // Notify connected clients before closing: send MsgDisconnect with
            // reason "server_shutdown" so clients can reconnect to another server
            // rather than waiting for a timeout. The 2s grace period lets KCP deliver
            // (and retransmit) it; clients that have already disconnected will ignore it.
            await DrainClientsAsync();

            // Every stay still open ends here, once (this teardown runs once): the players
            // connected or held at shutdown get one session_end each. A teardown that
            // finishes later (a connection closed by CloseAll below, a hold timer) finds no
            // open stay and emits nothing. The emitter itself is disposed after the server
            // (by DisposeAsync below, or by its owner), so these events can still drain.
            Analytics.EndAllSessions(SessionEndReason.Disconnected);

            _connections.CloseAll();

            // The listener goes last. Every KCP session shares its one UDP socket, so
            // closing it before the drain above would have silently discarded the
            // shutdown notification for every client. Cancelling _cts already stopped
            // the accept loop; disposing also closes any session still mid-handshake.
            try { _listener?.Dispose(); } catch { /* ignore */ }
            _kcpSampler.Dispose();

            // Settle the allocation gate before deregistering. It is already cancelled by
            // the Cancel above, but it can be mid-flight between "state read said Allocated"
            // and "StartAsync", and a registration landing AFTER the deregistration would
            // leave an entry pointing at a server that is gone until the 15s TTL reaped it —
            // the gateway would hand clients a black hole for that whole window. Bounded, so
            // a wedged sidecar read cannot hold up a drain.
            if (_gatedRegistration != null)
            {
                try { await _gatedRegistration.WaitAsync(TimeSpan.FromSeconds(5)); }
                catch { /* cancelled, faulted or too slow; deregistration below covers it */ }
            }

            // Leave the registry before the final save: the point is to stop the
            // gateway handing new clients to a server that is going away, rather than
            // making them wait out the heartbeat TTL on a black hole.
            if (_registration != null)
            {
                await _registration.DeregisterAsync();
            }

            // Finish economy writes before the final level save and pool disposal.
            await StopEconomyAsync();

            // Final save
            await _saver.SaveAllAsync();

            // Agones shutdown
            await _agonesSdk.ShutdownAsync();

            _logger.LogInformation("Game server shutdown complete");
            _shutdownComplete.TrySetResult();
        }
        catch (Exception ex)
        {
            // Propagate to concurrent callers too, so a failed drain is not silently
            // reported as success to whoever awaited us.
            _shutdownComplete.TrySetException(ex);
            throw;
        }
    }

    /// <summary>
    /// Report Allocate to Agones the first time a player lands here (ADR-14).
    ///
    /// <para>Exactly once per process, and never on the join's critical path: Agones' own
    /// allocation call already moves the GameServer to Allocated when the gateway allocates
    /// through the API, so this is the self-allocating case (a client that reaches a Ready
    /// pod directly) and a slow sidecar must not delay the player's join response by even
    /// one request timeout.</para>
    ///
    /// <para>Not balanced by anything on the way down. Agones has no un-allocate: an
    /// Allocated GameServer leaves that state by being shut down, which is what
    /// <see cref="ShutdownAsync"/> reports. So a map server that empties stays Allocated
    /// until it is drained — correct for the dungeon lifecycle, and for a map server it
    /// means the fleet will not re-hand this pod out. Revisit alongside ADR-2's map-fleet
    /// allocator policy, which is a precondition of ADR-14 stage 5 anyway.</para>
    /// </summary>
    private void NotifyAgonesAllocatedOnce()
    {
        if (!_agonesSdk.IsEnabled)
            return;
        if (Interlocked.Exchange(ref _allocateReported, 1) != 0)
            return;

        _ = Task.Run(async () =>
        {
            try
            {
                await _agonesSdk.AllocateAsync();
            }
            catch (Exception ex)
            {
                // HttpAgonesSdk does not throw; this guards a custom implementation from
                // taking the process down through an unobserved task exception.
                _logger.LogWarning(ex, "Agones Allocate failed");
            }
        });
    }

    private async Task AcceptLoopAsync(CancellationToken ct)
    {
        while (!ct.IsCancellationRequested)
        {
            ITransportConnection accepted;
            try
            {
                accepted = await _listener!.AcceptAsync(ct);
            }
            catch (OperationCanceledException) { break; }
            catch (ObjectDisposedException) { break; }
            catch (ChannelClosedException) { break; }
            catch (Exception ex)
            {
                _logger.LogWarning(ex, "Accept error");
                continue;
            }

            // Bounded pending pool (F03): beyond GAMESERVER_MAX_PENDING_HANDSHAKES the
            // socket is closed here, synchronously, with no reply — a peer that has not
            // authenticated is owed nothing, and a reply would be one more write a flood
            // could make us pay for. Counted so an operator can see it happening.
            if (!_handshakes.TryEnter())
            {
                _metrics?.RecordHandshakeRejected(HandshakeRejectReason.PoolFull);
                _logger.LogWarning(
                    "Handshake from {Remote} refused: pending-handshake pool full ({Max}). " +
                    "This is the configured pre-join bound (GAMESERVER_MAX_PENDING_HANDSHAKES)",
                    accepted.RemoteEndPoint, _handshakes.Max);
                try { accepted.Dispose(); } catch { /* ignore */ }
                continue;
            }

            // Handle connection on a background task (fire-and-forget). The gate slot is
            // owned by the handler from here and released in its finally.
            _ = Task.Run(() => HandleConnectionAsync(accepted, ct), CancellationToken.None);
        }
    }

    private async Task HandleConnectionAsync(ITransportConnection accepted, CancellationToken ct)
    {
        Connection? conn = null;
        Connection? tempConn = null;
        // The world holds an entity for this user and the reconnect hold owes it a
        // removal. Set once the entity is created or reattached; never cleared.
        bool entityAttached = false;
        // PlayerJoined() was recorded for this connection, so PlayerLeft() must balance
        // it — and must NOT be called otherwise, or an aborted join would decrement
        // another player's count.
        bool countedOnline = false;
        // The HandshakeGate slot taken by the accept loop is ours until the join commits
        // (or fails); the finally releases it if we never got that far.
        bool inHandshake = true;
        // A capacity reservation is held and not yet committed. Released by the finally
        // on every failure path between TryReserve and Commit.
        bool reserved = false;
        // userId is needed by the finally block, so it lives outside the try.
        string userId = "";

        // The handshake deadline (F03): absolute, from accept, and LINKED to host shutdown
        // so a read parked on a silent peer unwinds on stop as well as on timeout. It
        // covers everything the peer controls — delivering a complete, valid join frame
        // and reading the reply to a rejected one. The player-store load and the join
        // reply after a successful verification are server-side work and run on the host
        // token alone: a slow database is not the peer's fault, and cancelling it would
        // tear down a player who had already been admitted.
        using var handshakeCts = CancellationTokenSource.CreateLinkedTokenSource(ct);
        handshakeCts.CancelAfter(_options.HandshakeTimeout);
        var handshakeToken = handshakeCts.Token;
        try
        {
            // Use a temporary logger-only connection for the handshake
            var connLogger = _loggerFactory.CreateLogger<Connection>();
            tempConn = new Connection("pending", accepted, connLogger);

            // Step 1: Read MsgJoinToken. Every way this can fail is classified and
            // counted: the peer went silent (timeout), the host is stopping (not a
            // rejection), or the bytes were not a frame — a short length prefix, a body
            // cut off mid-way, an impossible length, an undecodable envelope (malformed).
            Envelope? env;
            try
            {
                env = await tempConn.ReadOneAsync(handshakeToken);
            }
            catch (Exception ex)
            {
                if (ct.IsCancellationRequested)
                {
                    return;
                }
                if (handshakeToken.IsCancellationRequested)
                {
                    _metrics?.RecordHandshakeRejected(HandshakeRejectReason.Timeout);
                    _logger.LogDebug(
                        "Handshake from {Remote} timed out: no complete join frame within {Timeout}ms " +
                        "(GAMESERVER_HANDSHAKE_TIMEOUT_MS)",
                        accepted.RemoteEndPoint, _options.HandshakeTimeout.TotalMilliseconds);
                    return;
                }
                _metrics?.RecordHandshakeRejected(HandshakeRejectReason.Malformed);
                _logger.LogDebug(ex, "Handshake from {Remote} refused: malformed first frame",
                    accepted.RemoteEndPoint);
                return;
            }

            if (env == null)
            {
                // Clean EOF before any frame: the peer hung up. Not a rejection — nothing
                // was refused — but the transport is still ours to dispose (finally).
                return;
            }

            if ((MsgType)env.Type != MsgType.JoinToken)
            {
                _metrics?.RecordHandshakeRejected(HandshakeRejectReason.Malformed);
                await SendError(tempConn, "Expected JoinToken message", handshakeToken);
                return;
            }

            JoinTokenRequest joinReq;
            try
            {
                joinReq = WireProtocol.GetPayload<JoinTokenRequest>(env);
            }
            catch (Exception ex)
            {
                _metrics?.RecordHandshakeRejected(HandshakeRejectReason.Malformed);
                _logger.LogDebug(ex, "Handshake from {Remote} refused: undecodable JoinToken payload",
                    accepted.RemoteEndPoint);
                await SendError(tempConn, "Malformed JoinToken message", handshakeToken);
                return;
            }

            // Step 1b: Check the wire protocol version.
            //
            // Before the JWT, deliberately. A peer that cannot speak this schema is
            // refused whether or not its join token is good: the refusal is about the
            // connection being unusable, not about who is on the far end. Answering
            // "protocol_version_mismatch" to a valid token is far more useful to an
            // operator than answering "Invalid or expired token" to a client whose real
            // problem is that it is a build behind — and it declines to spend an HMAC
            // verification on a connection that is already refused.
            //
            // This check is INDEPENDENT of the gateway's check on MsgAuth, and that
            // duplication is deliberate. Under ADR-3 these are two connections to two
            // separately deployed processes; the gateway never carries a snapshot, so it
            // cannot vouch for a client's ability to read one. It is this hop, not the
            // gateway's, that a version disagreement actually corrupts.
            switch (WireProtocol.CheckProtocolVersion(joinReq.ProtocolVersion, _options.MinProtocolVersion))
            {
                case WireProtocol.VersionVerdict.Accepted:
                    break;

                case WireProtocol.VersionVerdict.AcceptedUnversioned:
                    // Admitted on trust, and counted: an admission nobody can see is
                    // behaviourally identical to having no check at all.
                    _metrics?.RecordUnversionedHandshake();
                    _logger.LogDebug(
                        "Handshake from {Remote} advertised no protocol version (this server speaks {Version})",
                        accepted.RemoteEndPoint, WireProtocol.ProtocolVersion);
                    break;

                default:
                    _metrics?.RecordHandshakeRejected(HandshakeRejectReason.ProtocolVersion);
                    _logger.LogWarning(
                        "Handshake from {Remote} refused: client speaks protocol version {ClientVersion}, this server speaks {ServerVersion} (minimum {MinVersion})",
                        accepted.RemoteEndPoint, joinReq.ProtocolVersion,
                        WireProtocol.ProtocolVersion, _options.MinProtocolVersion);
                    await SendError(tempConn, WireProtocol.ReasonProtocolVersionMismatch, handshakeToken);
                    return;
            }

            // Step 1c: Check the Shared.GameLogic content id.
            //
            // The wire version can agree while the deterministic logic the client predicts
            // with (movement, combat, validation) does not. A client on other SGL sources
            // parses every snapshot and is still wrong about where it should be: the
            // symptom is rubber-banding, which reads as a bad network, not a stale build.
            // Naming it here, before the JWT, follows the protocol version check's
            // reasoning: it is about the build on the far end, not the credential, and it
            // is refused through the SAME named SendError path (sealed listeners included,
            // since the sealed handshake only runs after a successful join reply).
            string serverSglId = global::Shared.GameLogic.SglIdentity.Id;
            switch (SglIdCheck.Check(joinReq.SglId, serverSglId, _options.RequireSglId, _options.SglMismatch))
            {
                case SglIdCheck.Verdict.Matched:
                    break;

                case SglIdCheck.Verdict.AdmittedUnidentified:
                    // A build from before the field. Admitted on trust and counted, the
                    // same migration instrument as an unversioned handshake.
                    _metrics?.RecordSglUnidentifiedHandshake();
                    _logger.LogDebug(
                        "Handshake from {Remote} advertised no SGL id (this server runs {ServerSglId})",
                        accepted.RemoteEndPoint, serverSglId);
                    break;

                case SglIdCheck.Verdict.AdmittedMismatch:
                    // GAMESERVER_SGL_MISMATCH=warn. One handshake per connection, so this
                    // logs both ids once per connection.
                    _metrics?.RecordSglMismatchWarned();
                    _logger.LogWarning(
                        "Handshake from {Remote} admitted despite an SGL mismatch (GAMESERVER_SGL_MISMATCH=warn): " +
                        "client runs {ClientSglId}, this server runs {ServerSglId}",
                        accepted.RemoteEndPoint, SglIdCheck.ForLog(joinReq.SglId), serverSglId);
                    break;

                case SglIdCheck.Verdict.RefusedUnidentified:
                    _metrics?.RecordHandshakeRejected(HandshakeRejectReason.SglVersion);
                    _logger.LogWarning(
                        "Handshake from {Remote} refused: client advertised no SGL id and " +
                        "GAMESERVER_REQUIRE_SGL_ID=1 (this server runs {ServerSglId})",
                        accepted.RemoteEndPoint, serverSglId);
                    await SendError(tempConn, WireProtocol.ReasonSglVersionMismatch, handshakeToken);
                    return;

                default:
                    _metrics?.RecordHandshakeRejected(HandshakeRejectReason.SglVersion);
                    _logger.LogWarning(
                        "Handshake from {Remote} refused: client runs SGL {ClientSglId}, this server runs {ServerSglId}",
                        accepted.RemoteEndPoint, SglIdCheck.ForLog(joinReq.SglId), serverSglId);
                    await SendError(tempConn, WireProtocol.ReasonSglVersionMismatch, handshakeToken);
                    return;
            }

            // Step 2: Verify JWT
            var claims = _joinKeys.Verify(joinReq.Token);
            if (claims == null)
            {
                await SendError(tempConn, "Invalid or expired token", handshakeToken);
                return;
            }

            // Step 3: Check server ID claim — mandatory, no empty bypass
            if (string.IsNullOrEmpty(claims.ServerId) || claims.ServerId != _options.ServerId)
            {
                await SendError(tempConn, "Token is for a different server", handshakeToken);
                return;
            }

            // Step 3a: Check game ID before consuming the token or reserving capacity.
            string tokenGame = Games.GameId.GameOrDefault(claims.GameId);
            string serverGame = Games.GameId.GameOrDefault(_options.GameId);
            if (!string.Equals(tokenGame, serverGame, StringComparison.Ordinal))
            {
                _logger.LogWarning(
                    "Join rejected for {UserId}: token is for game {TokenGame}, this server serves {ServerGame}",
                    claims.UserId, tokenGame, serverGame);
                await SendError(tempConn, ReasonDifferentGame, handshakeToken);
                return;
            }

            // Step 3b: JTI replay protection
            if (string.IsNullOrEmpty(claims.Jti) || !_jtiTracker.TryConsume(claims.Jti))
            {
                await SendError(tempConn, "Token already used", handshakeToken);
                return;
            }

            userId = claims.UserId;

            // Step 4: Reserve a capacity slot — ATOMICALLY, before the awaited player load
            // below. The check used to read Count here and Add after the load, so every
            // join in flight during that await saw the same free slot and all of them got
            // in. The reservation holds the slot across the await and is released on every
            // failure path (finally); a user rejoining over a live connection replaces it
            // and takes no second slot. See AdmissionController.
            if (!_admission.TryReserve(userId, out int occupancy))
            {
                // LOG IT. This refusal used to be silent: SendError told the client and
                // nothing told the operator, so a server turning players away and a server
                // that was broken produced identical logs — zero lines either way. That is
                // how a 120-player run stopped dead at 100 joins with no explanation on the
                // server side at all (#145).
                //
                // Warning, not Information: the number being hit is an admission limit that
                // was chosen (GAMESERVER_CAPACITY), so hitting it is the signal that the
                // choice needs revisiting — and it is exactly the same event the gateway
                // sees as "this server is full, skip it" when it reads PlayerCount and
                // Capacity out of the registry.
                _logger.LogWarning(
                    "Join rejected for {UserId}: server at capacity {Occupancy}/{Capacity}. " +
                    "This is the configured admission limit (GAMESERVER_CAPACITY), not a resource limit",
                    userId, occupancy, _options.Capacity);
                await SendError(tempConn, "Server is full", handshakeToken);
                return;
            }
            reserved = true;

            // Cancel any pending entity hold for this user (reconnect)
            if (_holds.TryRemove(userId, out var holdCts))
            {
                holdCts.Cancel();
                holdCts.Dispose();
                _logger.LogInformation("Player {UserId} reconnected, hold cancelled", userId);
            }

            // Acquire or reattach entity. ADR-31: the join token's cid names the character;
            // no cid is the account's default character, whose id is the user id.
            string characterId = CharacterIds.Resolve(claims.CharacterId, userId);
            var existing = _world.GetEntity(userId);

            // A held entity is the character the user left as. Rejoining as a DIFFERENT
            // character persists and drops the held one, then loads the requested one —
            // otherwise the second character would silently inherit the first one's body.
            if (existing != null && _characterStore != null &&
                _characterSessions.TryGet(userId, out CharacterBinding heldAs) &&
                !string.Equals(heldAs.CharacterId, characterId, StringComparison.Ordinal))
            {
                await _saver.SavePlayerAsync(userId);
                _world.RemoveEntity(userId);
                existing = null;
            }

            if (existing == null && _characterStore != null)
            {
                // Character path (ADR-31). The store falls back to the account's
                // player_states row on a character's first load, so a protocol 2 player keeps
                // their position and HP across the migration. Saved coordinates — now with
                // height — are reused only on the map that wrote them (PlayerSpawn).
                CharacterState? loaded;
                try
                {
                    loaded = await _characterStore.LoadCharacterAsync(characterId, userId, ct);
                }
                catch (CharacterStoreException ex) when (ex.Error == CharacterStoreError.OwnershipMismatch)
                {
                    _logger.LogWarning(
                        "Join refused for {UserId}: character {CharacterId} belongs to another account",
                        userId, characterId);
                    await SendError(tempConn, "character does not belong to this account", handshakeToken);
                    return;
                }

                var spawn = PlayerSpawn.Resolve(loaded, _options.MapId, _bounds, _world.Gameplay.DefaultSpawn());
                // A fresh placement at the spawn point is spread per player; a restored
                // position is where the player left and is kept exactly.
                PlaceJoiningPlayer(_world, userId, !spawn.PositionRestored, new Vec2(spawn.Position.X, spawn.Position.Y), placedAt =>
                {
                    if (!spawn.PositionRestored)
                    {
                        spawn = spawn with { Position = new Vec3(placedAt.X, placedAt.Y, spawn.Position.Z) };
                    }
                    if (spawn.DiscardedMapId != null)
                    {
                        _logger.LogInformation(
                            "Character {CharacterId} of {UserId} last saved on map {SavedMapId}; spawning at the " +
                            "{MapId} spawn point instead of stale coordinates",
                            characterId, userId, spawn.DiscardedMapId, _options.MapId);
                    }

                    _characterSessions.Bind(new CharacterBinding(
                        characterId,
                        userId,
                        loaded ?? new CharacterState(
                            characterId, userId, _options.MapId,
                            spawn.Position.X, spawn.Position.Y, spawn.Position.Z, 0f,
                            spawn.Hp, spawn.MaxHp, Level: 1, Xp: 0)));

                    _world.AddEntity(new EntityState
                    {
                        Id = userId,
                        Type = "player",
                        Position = new Vec2(spawn.Position.X, spawn.Position.Y),
                        Hp = spawn.Hp,
                        MaxHp = spawn.MaxHp,
                        Speed = ServerDefaults.DefaultPlayerSpeed,
                        Attack = ServerDefaults.DefaultPlayerAttack,
                        Defense = ServerDefaults.DefaultPlayerDefense
                    });
                });
                PlaceSpawnedPlayer(userId, spawn.Position.Z, spawn.Level, spawn.Yaw);
                if (loaded == null && !await _saver.SavePlayerAsync(userId))
                    throw new IOException("Could not create the joining character state");
            }
            else if (existing == null)
            {
                // Legacy path: no character store configured. PlayerSpawn owns the policy:
                // saved coordinates are only reused when the row belongs to THIS map, because
                // player_states holds one row per player and a row written by another
                // map's server describes a position that does not exist here. HP and
                // max HP are map-independent and carry across either way. A new player spawns
                // at the map's "default" spawn point when the map file has one (ADR-28).
                var saved = await _playerStore.LoadPlayerAsync(userId, ct);
                bool hasMapSpawn = _world.Gameplay.TryGetDefaultSpawn(out Vec3 mapSpawn);
                var spawn = PlayerSpawn.Resolve(
                    saved, _options.MapId, _bounds, hasMapSpawn ? new Vec2(mapSpawn.X, mapSpawn.Y) : null);
                PlaceJoiningPlayer(_world, userId, !spawn.PositionRestored, spawn.Position, placedAt =>
                {
                    if (!spawn.PositionRestored) spawn = spawn with { Position = placedAt };

                    if (spawn.DiscardedMapId != null)
                    {
                        _logger.LogInformation(
                            "Player {UserId} last saved on map {SavedMapId}; spawning at {MapId} spawn point " +
                            "instead of stale coordinates ({X:F2}, {Y:F2})",
                            userId, spawn.DiscardedMapId, _options.MapId, saved!.X, saved.Y);
                    }

                    _world.AddEntity(new EntityState
                    {
                        Id = userId,
                        Type = "player",
                        Position = spawn.Position,
                        Hp = spawn.Hp,
                        MaxHp = spawn.MaxHp,
                        Speed = ServerDefaults.DefaultPlayerSpeed,
                        Attack = ServerDefaults.DefaultPlayerAttack,
                        Defense = ServerDefaults.DefaultPlayerDefense
                    });
                });
                if (hasMapSpawn && !spawn.PositionRestored)
                {
                    PlaceSpawnedPlayer(userId, mapSpawn.Z, null, null);
                }
            }
            else
            {
                // REATTACHING an existing entity to a NEW connection: clear the input
                // cursor, because every field in it is per-SESSION client bookkeeping and
                // this is a new session.
                //
                // Without this, a client that restarts its own input-tick counter has ALL
                // of its input refused until it climbs back past the pre-disconnect value.
                // Measured: a 5s session reached tick 88, and after reconnecting inside the
                // hold window the next session had its first 88 frames rejected as
                // stale_tick before anything moved again. The freeze lasts as long as the
                // previous session did -- ten minutes of play means ten minutes of a player
                // who cannot move. See docs/BENCHMARK.md Part XII.
                //
                // The shipped client only trips this when the bootstrap is recreated
                // (process restart, scene reload) rather than on an in-process reconnect,
                // where its counter keeps climbing -- i.e. exactly the "crashed and came
                // straight back" case.
                //
                // Resetting opens no replay hole. The monotonic tick check exists to reject
                // stale input WITHIN a session, and the session boundary is precisely what
                // ends that scope: a new session needs a fresh single-use join token, input
                // stays monotonic within it, and replaying one's own old movement gains
                // nothing because the server integrates position from its own speed stat.
                // This is the same rule ADR-22 settles for the crypto counter -- the
                // counter's scope must follow the SESSION, not the entity.
                //
                // The whole cursor and not just LastInputTick: the held direction and
                // LastMoveTick are also last-session state, and a stale LastMoveTick makes
                // the first accepted input of the new session integrate a step sized from
                // however long the player was away.
                _world.UpdateComponents(userId, static (id, writer) =>
                {
                    EntityHandle handle = writer.Resolve(id);
                    if (!handle.IsValid) return;
                    writer.InputCursorOf(in handle) = default;
                    // Back in reach: the hold that made it untargetable is over.
                    writer.PlayerTagOf(in handle).Linkdead = false;
                });
            }

            // From here the world holds an entity for this user, so teardown is
            // MANDATORY on every exit path — see the finally block. Before this flag
            // existed, any throw between here and OnPlayerDisconnected (most easily the
            // WriteOneAsync below, against a client that gave up during the handshake)
            // left the entity in the world with no hold scheduled, i.e. leaked forever.
            entityAttached = true;

            // Create the real connection with the verified user ID, reusing the same
            // accepted transport connection (no reconnect, no second handshake).
            // JoinJti tags the connection with the join token that produced it —
            // the discriminator a session_superseded event (duplicate-login kick)
            // matches on, so a kick can only ever hit the login it names.
            conn = new Connection(userId, accepted, connLogger, tempConn.Encoding)
            {
                JoinJti = claims.Jti,
                // Recorded per connection (it also sets DeltaState.PeerProtocolVersion): it
                // decides the snapshot shape and whether the command channel is open. 0 for an
                // unversioned peer, which gets the version 2 shape.
                PeerProtocolVersion = joinReq.ProtocolVersion,
                // Derived, not received. The gateway computed the same value from the same
                // secret and jti and gave it to the client; nothing carrying it crosses
                // this hop. See GameServer.Net.Security.SessionKey.
                SessionKey = Net.Security.SessionKey.Derive(_options.JoinTokenSecret, claims.Jti),
            };
            conn.DeltaState.MaxSnapshotBytes = _options.MaxSnapshotBytes;
            conn.SnapshotTrace = _options.SnapshotTrace;
            // Attaches this connection's sink to its KCP session; null leaves tracking off.
            conn.DeliveryTrace = _options.SnapshotDeliveryTrace;
        conn.DeltaState.ImportanceWeights = _options.Importance.Weights;
        // The distance factor normalises by this, so a connection scored against the wrong
        // radius would weight distance wrongly on every candidate -- invisibly, because the
        // ordering would still look plausible.
        conn.DeltaState.AoiRadius = _options.Aoi.Radius;
        conn.DeltaState.Schedule = _options.ReplicationSchedule;
        // The BASE rate, not the world rate: the encoder compares against the tick it is
        // handed, and that is TickLoop.CurrentTick, which advances at the critical rate even
        // though snapshots are only built on world ticks. See SnapshotDeltaState.TickHz.
        conn.DeltaState.TickHz = _tickLoop.Rates.BaseHz;
        conn.DeltaState.WorldEvery = _tickLoop.Rates.WorldEvery;
        // Field-level delta requires the client to have proved it speaks protocol version 2 or
        // later (an advertised version, not AcceptedUnversioned) AND to be using Protobuf, which
        // the encoder re-checks via intern. An unversioned client cannot merge partial entities
        // safely. Version 2 and 3 peers both merge partial entities; version 3 adds mask bits
        // 0x0200-0x2000, which the encoder only writes for a version 3 peer.
        conn.DeltaState.FieldDelta =
            _options.FieldDelta && joinReq.ProtocolVersion >= WireProtocol.MinSupportedProtocolVersion;

            // Register connection, retiring the reservation under the same lock it was
            // taken under. The one way this fails: the reservation was a replacement of a
            // live connection, that connection was torn down during the load above, and
            // another user has since taken the freed slot. Refuse rather than exceed the
            // limit. conn is nulled so the finally tears the entity down as a pre-Connection
            // failure (hold scheduled) rather than treating it as superseded.
            if (!_admission.Commit(conn))
            {
                reserved = false;
                _logger.LogWarning(
                    "Join rejected for {UserId}: server at capacity {Occupancy}/{Capacity} " +
                    "after the connection being replaced disconnected mid-join " +
                    "(GAMESERVER_CAPACITY)",
                    userId, _admission.Occupancy, _options.Capacity);
                await SendError(tempConn, "Server is full", handshakeToken);
                conn.Dispose();
                conn = null;
                return;
            }
            reserved = false;

            // The handshake is over: this transport is a player now, counted under
            // GAMESERVER_CAPACITY rather than the pending pool.
            inHandshake = false;
            _handshakes.Exit();

            // Record the join BEFORE sending the response: the transport may
            // deliver the frame to the client before our FlushAsync Task
            // completes, so any observer that acts on the response (tests,
            // monitoring) must see the counters already updated.  If the
            // subsequent WriteOneAsync throws, the finally block calls
            // OnPlayerDisconnected which calls PlayerLeft — the counter stays
            // balanced.
            _metrics?.PlayerJoined();
            // Opens the analytics stay, or keeps it when this join reattaches a held entity:
            // a reconnect inside the hold window continues the stay that the first join
            // opened (ADR 0004 session_end). Non-blocking.
            Analytics.PlayerConnected(userId, _options.MapId);
            // players_online is an independent counter, not derived from _connections,
            // so it must be balanced exactly once and only if it was incremented.
            countedOnline = true;
            // Fire-and-forget: the gateway's capacity view should be fresh, but a slow
            // or down Redis must never delay a player entering the world.
            _registration?.NotifyPlayerCountChanged();
            NotifyAgonesAllocatedOnce();
            // Latched here, next to the Agones allocate report, because it means the same
            // thing: this process has served a player. A dungeon instance that empties may
            // shut itself down; one that has never filled may not (ADR-26 decision 6).
            Volatile.Write(ref _everHadPlayer, 1);
            _logger.LogInformation("Player {UserId} joined (total: {Count})", userId, _connections.Count);

            await RestoreEconomyLevelAsync(userId, characterId, ct);

            // Step 5: Send JoinTokenResp
            //
            // TickRate is the CRITICAL rate, not the world rate: it is the cadence of
            // input, movement integration and combat, which is exactly what the client
            // predicts. The world rate governs the snapshot cadence, which the client
            // observes from the snapshots themselves and does not have to be told.
            //
            // It rides only the success path. A rejected join has no session to predict
            // in, and the caller has not proved it is entitled to anything, so answering
            // an unauthenticated peer with the server's simulation configuration would be
            // giving away tuning data for nothing. Absent means 0, which the schema
            // defines as "refuse to predict" — the correct answer to a failed join.
            // An encoding that cannot seal is decided HERE, in the join reply, not after
            // it. The answer needs no handshake -- a JSON client can never carry a sealed
            // frame -- so there is nothing to wait for, and telling the client in its own
            // join reply is the difference between "rejected: encoding_cannot_seal" and a
            // socket that closes for no stated reason a few frames later.
            //
            // Measured before this change, against a `require` listener: the client was
            // told Ok=true, counted as online, reported IN WORLD, and was then closed on
            // its fifth input with a bare `broken pipe`. The Unity client's reconnect
            // policy then rejoined and was closed again, 21 times, naming nothing.
            if (_options.SealedTransport == Net.Sealed.SealedRequirement.Required
                && conn.Encoding != WireEncoding.Proto)
            {
                _logger.LogWarning(
                    "Refusing {UserId} at the join: encryption is required and this client's " +
                    "encoding cannot seal ({Reason})",
                    userId, Net.Sealed.SealedRefusalReason.EncodingCannotSeal);

                var refusal = WireProtocol.NewEnvelope(MsgType.JoinTokenResp,
                    new JoinTokenResponse
                    {
                        Ok = false,
                        Error = Net.Sealed.SealedRefusalReason.EncodingCannotSeal,
                        // Same reasoning as SendError: every refusal names the
                        // Shared.GameLogic build it came from.
                        SglId = global::Shared.GameLogic.SglIdentity.Id,
                    },
                    conn.Encoding);
                await conn.WriteOneAsync(refusal);
                await DrainReasonDeliveryAsync(conn, Net.Sealed.SealedRefusalReason.EncodingCannotSeal,
                    handshakeToken);
                return;
            }

            var resp = WireProtocol.NewEnvelope(MsgType.JoinTokenResp,
                new JoinTokenResponse
            {
                Ok = true,
                UserId = userId,
                TickRate = (uint)_rates.MovementHz,
                // Negotiated, not ours: a protocol 2 client accepts only an exact echo.
                ProtocolVersion = WireProtocol.NegotiatedProtocolVersion(joinReq.ProtocolVersion),
                CharacterId = claims.CharacterId, // ADR-31: the join token's cid, "" = default
                // Echoed on success too: a client that sent none (a build from before the
                // field) still learns what this server runs, and one admitted under
                // GAMESERVER_SGL_MISMATCH=warn can see it is mismatched.
                SglId = global::Shared.GameLogic.SglIdentity.Id,
            },
                conn.Encoding);
            await conn.WriteOneAsync(resp);

            // Step 5b: the sealed-session handshake, when this listener requires one.
            //
            // Between the join reply and the loops on purpose: the client needs the join
            // reply before it can know the session is real, and no frame may be written
            // half-sealed. Every failure closes the connection — there is no cleartext
            // fallback on any path, because a protocol that can be talked down to
            // cleartext will be.
            if (_options.SealedTransport == Net.Sealed.SealedRequirement.Required)
            {
                var peer = new Net.Sealed.SealedPeerCapabilities(
                    SealedHandshakeCompleted: false,
                    // The JSON encoding cannot carry a sealed frame at all, so a JSON
                    // client is refused rather than served in the clear. That effectively
                    // deprecates JSON for any deployment that requires encryption.
                    EncodingCanSeal: conn.Encoding == WireEncoding.Proto);

                Net.Sealed.SealedRefusal encodingCheck =
                    Net.Sealed.SealedPolicy.RefusalFor(_options.SealedTransport, peer);
                if (encodingCheck.Refused && encodingCheck.Reason == Net.Sealed.SealedRefusalReason.EncodingCannotSeal)
                {
                    _logger.LogWarning(
                        "Refusing {UserId}: encryption is required and this client's encoding cannot seal ({Reason})",
                        userId, encodingCheck.Reason);
                    return;
                }

                Net.Sealed.SealedHandshakeServer.Outcome outcome;
                try
                {
                    outcome = await Net.Sealed.SealedHandshakeServer.RunAsync(
                        conn, _options.JoinTokenSecret, claims.Jti, _options.ServerIdentity,
                        _logger, handshakeToken);
                }
                catch (OperationCanceledException) when (!ct.IsCancellationRequested)
                {
                    // The handshake deadline expired while the read was parked on a silent
                    // peer. That is the COMMONEST refusal in practice -- it is what a
                    // client with sealing switched off looks like -- and it used to escape
                    // as an exception, past the refusal branch below, to the handler's
                    // catch-all. The peer was closed with nothing said.
                    //
                    // The guard is on `ct`, not on the linked token: both are cancelled on
                    // host shutdown, and a server that is stopping should close quietly
                    // rather than accuse the player of anything.
                    outcome = Net.Sealed.SealedHandshakeServer.Outcome.NoHello;
                }

                if (outcome != Net.Sealed.SealedHandshakeServer.Outcome.Ok)
                {
                    _logger.LogWarning(
                        "Refusing {UserId}: sealed handshake failed ({Outcome})", userId, outcome);

                    // SAY SO before closing. This path cannot be decided in the join reply
                    // -- the client must know the join was accepted before it will run the
                    // key exchange -- so by the time we know, the client already believes
                    // it is in the world. Closing silently makes that belief permanent:
                    // the client sees PeerClosed, the reconnect policy rejoins, and it
                    // loops. Measured at 21 rejoin cycles for one Unity client, with
                    // nothing in any log naming encryption.
                    //
                    // A kick is the one signal that stops it: DisconnectCause.Kicked maps
                    // to ReconnectDecision.Never in the client's policy, so the player is
                    // told why once instead of being bounced forever. The frame is
                    // cleartext, which is correct here and only here -- no sealed session
                    // was ever established, there is nothing to downgrade, and the reason
                    // string carries no secret.
                    try
                    {
                        var kick = WireProtocol.NewEnvelope(MsgType.Kick,
                            new RpgMmo.Wire.V1.KickMessage
                            {
                                Reason = Net.Sealed.SealedRefusalReason.NoSealedSession,
                            },
                            conn.Encoding);
                        await conn.WriteOneAsync(kick);
                        await DrainReasonDeliveryAsync(conn,
                            Net.Sealed.SealedRefusalReason.NoSealedSession, ct);
                    }
                    catch (Exception kickEx)
                    {
                        // A peer that has already gone is the normal case here, not a
                        // fault: the refusal stands either way.
                        _logger.LogDebug(kickEx,
                            "could not tell {UserId} why the sealed handshake refusal happened", userId);
                    }

                    return;
                }
            }

            // Step 6: Start read/write loops + heartbeat
            var writeTask = conn.WriteLoopAsync();
            var readTask = conn.ReadLoopAsync(OnMessageReceived);
            var heartbeatTask = conn.HeartbeatLoopAsync();

            // The connection is fully negotiated and its control lane is running.
            // This task is awaited on shutdown before the stores are disposed.
            ScheduleJoinDeliveries(userId, characterId);

            await Task.WhenAny(readTask, writeTask, heartbeatTask);
        }
        catch (Exception ex)
        {
            _logger.LogWarning(ex, "Connection handler error");
        }
        finally
        {
            // Step 7: hold the entity for the reconnect window. This runs from the
            // finally block, not the happy path, because an abort after the entity was
            // attached leaks it otherwise: nothing else ever removes an entity, so a
            // missed hold is permanent, and every leaked entity keeps being scanned by
            // AOI and diffed on every tick for the life of the process.
            // A transfer already did the whole teardown itself — entity removed,
            // PlayerLeft recorded, connection unregistered. Running it again here is
            // what double-decremented players_online and scheduled a hold for an
            // entity that was no longer in the world (#230).
            // conn can still be null here: the entity attaches a few lines before the
            // Connection is constructed, and a throw in that gap must still tear down —
            // that gap is exactly why this runs from the finally.
            // Kicked is the duplicate-login analogue of Transferred: KickPlayerAsync
            // already removed the entity, balanced PlayerLeft and unregistered the
            // connection, and a kicked login must get NO reconnect hold — a newer
            // login owns the user and this one's join token is spent.
            if (reserved)
            {
                // A reservation that never committed must not keep its slot: an aborted
                // join is not a player.
                _admission.Release(userId);
            }

            if (entityAttached && !(conn?.Transferred ?? false) && !(conn?.Kicked ?? false))
            {
                OnPlayerDisconnected(userId, countedOnline, conn, graceful: conn?.Left ?? false);
            }
            conn?.Dispose();

            // Guaranteed transport disposal on EVERY exit path (F03). Before this, only the
            // paths that remembered to call tempConn.Close() closed the socket, and a throw
            // between accept and the session Connection — an undecodable frame, a write to
            // a peer that had already gone — left the accepted transport open with nothing
            // owning it. Both Close paths are idempotent, so closing twice is free.
            tempConn?.Dispose();
            try { accepted.Dispose(); } catch { /* ignore */ }

            if (inHandshake)
            {
                _handshakes.Exit();
            }
        }
    }

    private Task OnMessageReceived(Connection conn, Envelope env)
    {
        switch ((MsgType)env.Type)
        {
            case MsgType.Input:
                // A kicked session is owed a reason, not a say: while its reason drains, a
                // replacement may own the entity and this connection's input must not move it.
                if (conn.Kicked) return Task.CompletedTask;
                // Bounded ingest (F04): movement coalesces in place, edge-triggered
                // actions are budgeted per connection per drain, and the queue as a whole
                // is capped. Nothing here awaits or allocates beyond the decode, so a
                // flood on this connection costs this read task and nothing shared.
                var input = WireProtocol.GetPayload<InputMessage>(env);

                // ADR-22 measurement: does a frame ever reach this point out of order?
                // Observed HERE, on the read loop's own stack, before the input is queued —
                // the same position a decrypt's sequence check would occupy. Two long
                // comparisons and no allocation.
                _frameOrder.Observe(ref conn.HighestInputTickSeen, input.Tick);

                var ingest = _world.PushInput(conn.UserId, new InputData(
                    input.Tick,
                    input.MoveX,
                    input.MoveY,
                    input.AttackTargetId,
                    input.AbilityId,
                    input.AbilityTargetId,
                    // Read unconditionally rather than only when AbilityId is non-zero: the
                    // aim is meaningless without an ability and the simulation says so, and
                    // a branch here would be a second place that has to agree about which
                    // field gates which. Two float copies cost less than that agreement.
                    new Vec2(input.AimX, input.AimY)), conn.Ingress,
                    // Protocol 3 fields 9-13 (ADR-28/29). Read for every peer: a version 2
                    // client cannot send them, so they decode as the zero "not sent" values
                    // and the input is exactly a protocol 2 input.
                    new InputExtras(input.Jump, input.AimZ, input.RenderTick, input.RenderAlpha, input.SpawnSeq));
                switch (ingest)
                {
                    case InputIngestResult.Coalesced:
                        _metrics?.RecordInputCoalesced();
                        break;
                    case InputIngestResult.DroppedConnectionBudget:
                    case InputIngestResult.DroppedQueueFull:
                        _metrics?.RecordInputDropped(ingest);
                        break;
                }
                break;

            case MsgType.Resync:
                // Client lost or distrusts its reconstructed state: promote the next
                // snapshot for this connection to a full keyframe. Payload is ignored.
                conn.DeltaState.RequestFull();
                _metrics?.RecordResyncRequested();
                break;

            case MsgType.TransferMap:
                // Exactly one transfer in flight per connection (F04). A second request
                // while the first is still saving used to start a second save-and-teardown
                // against the same entity. Refused on the send queue, never awaited: the
                // read loop must not block on a reply.
                if (!conn.TryBeginTransfer())
                {
                    _metrics?.RecordTransferRejected();
                    // Control lane: a reply the client is waiting for must not be the item the
                    // snapshot queue drops when it is full.
                    conn.SendControl(WireProtocol.NewEnvelope(MsgType.TransferMapResp,
                        new TransferMapResponse { Ok = false, Error = "transfer already in progress" },
                        conn.Encoding));
                    break;
                }
                // Fire-and-forget: the transfer handler is async (save + respond),
                // but the read loop must not block on it.
                _ = HandleTransferMapAsync(conn, env);
                break;

            case MsgType.Command:
                // ADR-30 command channel. Non-blocking here: decode, version gate, rate limit,
                // then the connection's worker runs the handler (store I/O) off this loop and
                // off the tick thread, and answers on the control lane.
                _commands.OnRequest(conn, env);
                break;

            case MsgType.Ping:
                conn.HandlePing(WireProtocol.GetPayload<PingMessage>(env));
                break;

            case MsgType.Pong:
                conn.RecordPong();
                break;

            case MsgType.Disconnect:
                // A graceful leave, not a drop: the player chose to go and the client will not
                // reconnect, so the teardown saves and releases the entity now instead of
                // holding it for the reconnect window. Marked BEFORE Close(), for the reason
                // MarkTransferred is: closing ends the read loop and the handler's finally
                // reads the flag.
                conn.MarkLeft();
                conn.Close();
                break;

            default:
                // Unknown message types are ignored for forward compatibility. Keep the
                // type id available to operators without allocating when Debug is disabled.
                _metrics?.RecordUnknownMessageType();
                if (_logger.IsEnabled(LogLevel.Debug))
                    _logger.LogDebug("Ignoring unknown message type {MessageType}", env.Type);
                break;
        }
        return Task.CompletedTask;
    }

    /// <summary>
    /// Handle a client request to transfer to a different map.
    /// </summary>
    /// <remarks>
    /// The flow is client-driven:
    /// <list type="number">
    ///   <item>Client sends MsgTransferMap(map_id) to the current game server.</item>
    ///   <item>Game server validates, saves state, responds, removes entity, closes connection.</item>
    ///   <item>Client sends MsgEnterWorld(new_map_id) to the gateway (existing flow).</item>
    ///   <item>Gateway assigns the new map server and mints a join token.</item>
    ///   <item>Client connects to the new server with the join token.</item>
    /// </list>
    /// The entity is removed immediately (not held) because this is an intentional
    /// transfer, not a disconnect: there is nothing to reconnect to.
    /// </remarks>
    private async Task HandleTransferMapAsync(Connection conn, Envelope env)
    {
        try
        {
            var req = WireProtocol.GetPayload<TransferMapRequest>(env);

            // Validate: the target map must differ from the current one.
            if (string.IsNullOrEmpty(req.MapId))
            {
                await SendTransferError(conn, "map_id is required");
                return;
            }
            if (req.MapId == _options.MapId)
            {
                await SendTransferError(conn, "already on this map");
                return;
            }

            // Force an immediate save so the destination server sees fresh state.
            await _saver.SavePlayerAsync(conn.UserId);

            // Tell the client the transfer is accepted.
            var resp = WireProtocol.NewEnvelope(MsgType.TransferMapResp,
                new TransferMapResponse { Ok = true }, conn.Encoding);
            await conn.WriteOneAsync(resp);

            _logger.LogInformation(
                "Player {UserId} transferring from {FromMap} to {ToMap}",
                conn.UserId, _options.MapId, req.MapId);

            // Clean removal: cancel any existing hold, remove the entity from the
            // world, and close the connection. No hold is scheduled because the
            // player is intentionally leaving, not disconnecting.
            if (_holds.TryRemove(conn.UserId, out var holdCts))
            {
                holdCts.Cancel();
                holdCts.Dispose();
            }

            // Marked BEFORE Close(): closing ends the read loop, which ends the
            // connection handler, whose finally consults this flag. Set after, and the
            // handler can race in and run the full disconnect teardown a second time —
            // the double PlayerLeft and phantom hold of #230.
            conn.MarkTransferred();

            // By identity, not by user id: if a reconnect somehow replaced this
            // connection mid-transfer, its registration must not be destroyed here.
            bool removed = _connections.RemoveIfCurrent(conn);
            if (removed)
            {
                _world.RemoveEntity(conn.UserId);
                // The final release of this stay: the player leaves for another server.
                Analytics.EndSession(conn.UserId, SessionEndReason.Transferred);
            }
            _metrics?.PlayerLeft();
            _registration?.NotifyPlayerCountChanged();

            // A transfer removes the entity outright and schedules no hold, exactly like a
            // kick, so nothing else would ever notice that this was the last member of the
            // party: the hold-expiry task never runs, and the join deadline does not apply
            // once a player has joined. Without this check, the normal ADR-26 return (the
            // last member sends MsgTransferMap home) left the dungeon pod Allocated forever.
            // Only when this connection was the registered one: a replacement that took over
            // mid-transfer is still playing and owns the entity.
            if (removed)
            {
                ShutdownIfInstanceFinished();
            }
            conn.Close();
        }
        catch (Exception ex)
        {
            _logger.LogWarning(ex, "Transfer map failed for {UserId}", conn.UserId);
            try { await SendTransferError(conn, "internal error"); }
            catch { /* connection may already be dead */ }
        }
        finally
        {
            // Release the connection's single transfer slot. On the success path the
            // connection is closed and nothing can use the slot again; on every refusal
            // and failure the player is still here and may retry.
            conn.EndTransfer();
        }
    }

    /// <summary>
    /// Force-close the connection a <c>session_superseded</c> event names: a newer
    /// login for <paramref name="userId"/> has superseded the one that joined with
    /// join-token <paramref name="jti"/>. Returns true when a connection was
    /// actually kicked.
    /// </summary>
    /// <remarks>
    /// <para><b>The jti match is the safety property.</b> The event carries the OLD
    /// session's join-token jti; only a connection holding exactly that jti is
    /// touched. The newer login's connection joined with a different, freshly
    /// minted jti, so a late or redelivered event matches nothing — newest login
    /// wins, and at-least-once delivery is idempotent without any dedup state.</para>
    ///
    /// <para><b>Full teardown, no reconnect hold</b> — the transfer handler's shape
    /// (#230): save, notify the client (MsgKick then MsgDisconnect, both
    /// <c>reason=duplicate_login</c> — the same two-frame ordering contract the
    /// gateway's local kick honours), mark the connection so the handler's
    /// <c>finally</c> skips its own teardown, remove entity + balance the gauge,
    /// close. No hold is scheduled: the kicked login's token is spent and the user
    /// belongs to the newer login, which loads whatever state the save persisted.</para>
    ///
    /// <para>A user with NO live connection here is left entirely alone — including
    /// a pending reconnect hold. The hold may belong to a newer login that joined
    /// and dropped after this event was published; the jti on the event names a
    /// connection, and with the connection gone there is nothing it can safely
    /// claim. A held entity the same user reattaches later is that user's own
    /// state, not a security concern.</para>
    /// </remarks>
    public async Task<bool> KickPlayerAsync(string userId, string jti)
    {
        var conn = _connections.Get(userId);
        if (conn is null || string.IsNullOrEmpty(jti) || conn.JoinJti != jti)
        {
            _logger.LogInformation(
                "Supersede for {UserId} matched no connection (conn={HasConn}, jti match={Match}); no-op",
                userId, conn is not null, conn is not null && conn.JoinJti == jti);
            return false;
        }

        try
        {
            // Persist before the entity leaves the world — same reason as the hold
            // path: after removal the periodic saver can no longer see it.
            await _saver.SavePlayerAsync(userId);
        }
        catch (Exception ex)
        {
            // The kick must proceed: two live logins for one user is the state
            // this exists to end, and ADR-6 accepts a bounded position/HP loss.
            _logger.LogWarning(ex, "Save before duplicate-login kick failed for {UserId}", userId);
        }

        // Marked BEFORE the notification, and before Close(), like MarkTransferred:
        // closing ends the read loop, whose finally consults the flag — set after, and
        // the handler races in with a second teardown plus the 30s hold this kick
        // exists to prevent. Early also fences the old client's input off the entity
        // for the length of the drain.
        conn.MarkKicked();

        // Best-effort notification, MsgKick then MsgDisconnect — the frames must
        // never disagree about why (the gateway's eviction contract). The drain window
        // keeps a replacement login's ConnectionManager.Add from closing this
        // connection mid-drain; the close it asked for runs at EndReasonDrain.
        conn.BeginReasonDrain();
        try
        {
            var kick = WireProtocol.NewEnvelope(MsgType.Kick,
                new RpgMmo.Wire.V1.KickMessage { Reason = Events.KickEvents.ReasonDuplicateLogin },
                conn.Encoding);
            var disc = WireProtocol.NewEnvelope(MsgType.Disconnect,
                new RpgMmo.Wire.V1.DisconnectMessage { Reason = Events.KickEvents.ReasonDuplicateLogin },
                conn.Encoding);
            await conn.WriteOneAsync(kick);
            await conn.WriteOneAsync(disc);
            await DrainReasonDeliveryAsync(conn, Events.KickEvents.ReasonDuplicateLogin);
        }
        catch (Exception ex)
        {
            _logger.LogDebug(ex, "Kick notification to {UserId} failed (peer already gone?)", userId);
        }
        finally
        {
            conn.EndReasonDrain();
        }

        // By identity: if a newer connection somehow replaced this one between the
        // jti check and here, its registration (and entity) must not be destroyed.
        if (_connections.RemoveIfCurrent(conn))
        {
            // Ended first, right after the removal claim: a replacement login that joins
            // from here on opens a new stay instead of reusing this one.
            Analytics.EndSession(userId, SessionEndReason.Kicked);
            if (_holds.TryRemove(userId, out var holdCts))
            {
                holdCts.Cancel();
                holdCts.Dispose();
            }
            _world.RemoveEntity(userId);
            _metrics?.PlayerLeft();
            _registration?.NotifyPlayerCountChanged();

            // A kick removes the entity outright and schedules no hold, so nothing else
            // would ever notice that this was the last member of the party.
            ShutdownIfInstanceFinished();
        }
        else
        {
            // A replacement login registered while the reason drained. It owns the
            // entity and the registration; neither is touched. This connection is
            // Kicked, so its handler's finally skips teardown and its own join
            // counter would never be balanced -- balance it here, once.
            _metrics?.PlayerLeft();
            _registration?.NotifyPlayerCountChanged();
        }
        conn.Close();

        _metrics?.RecordPlayerKicked();
        _logger.LogInformation(
            "Player {UserId} kicked: session superseded by a newer login (reason={Reason})",
            userId, Events.KickEvents.ReasonDuplicateLogin);
        return true;
    }

    private async Task SendTransferError(Connection conn, string error)
    {
        var resp = WireProtocol.NewEnvelope(MsgType.TransferMapResp,
            new TransferMapResponse { Ok = false, Error = error }, conn.Encoding);
        await conn.WriteOneAsync(resp);
    }

    /// <summary>
    /// Whether an instance that has just lost an entity should now end its own process.
    ///
    /// <para>Pure, and static, so the rule can be tested exhaustively without a socket:
    /// every one of the four conditions below has a case that gets it wrong, and three of
    /// them are races that are painful to stage against a live host.</para>
    ///
    /// <list type="bullet">
    ///   <item><b>Dungeon only.</b> A map server is long-lived by definition (ADR-2, one
    ///   live server per map id); an empty map is a quiet map, not a finished one.</item>
    ///   <item><b>It must have had a player.</b> Otherwise a freshly scheduled pod shuts
    ///   itself down at boot, before the party it was allocated for can dial in.</item>
    ///   <item><b>No live connections.</b> Somebody is still playing.</item>
    ///   <item><b>No pending holds.</b> Two members leaving together schedule two holds;
    ///   the first to expire must not take the pod down while the second is still inside
    ///   its 60s reconnect window.</item>
    /// </list>
    /// </summary>
    /// <param name="isDungeon">Whether this process runs an instanced dungeon.</param>
    /// <param name="everHadPlayer">Whether any player has ever joined this process.</param>
    /// <param name="connections">Live player connections right now.</param>
    /// <param name="pendingHolds">Reconnect holds still running right now.</param>
    /// <returns>True when the instance is finished and should report Shutdown to Agones.</returns>
    internal static bool ShouldShutdownEmptyInstance(
        bool isDungeon, bool everHadPlayer, int connections, int pendingHolds) =>
        isDungeon && everHadPlayer && connections == 0 && pendingHolds == 0;

    /// <summary>
    /// Whether a dungeon instance whose party never arrived should now end its own process —
    /// the bounded join deadline that closes ADR-26's measured allocation leak.
    ///
    /// <para><b>This does not weaken <see cref="ShouldShutdownEmptyInstance"/>; it cannot.</b>
    /// That rule requires <c>everHadPlayer</c> and this one requires <c>!everHadPlayer</c>,
    /// so for any input at most one of the two is true and neither can ever fire on the
    /// other's case. A pod mid-run, and a pod that emptied after a real run, are both
    /// <c>everHadPlayer == true</c> and are therefore decided by decision 6 alone, exactly
    /// as before. <c>GameServerHost_ShutdownRulesAreMutuallyExclusive</c> pins that.</para>
    ///
    /// <list type="bullet">
    ///   <item><b>Dungeon only.</b> A map server is long-lived by definition (ADR-2) and is
    ///   allocated for nobody in particular, so "nobody joined" is not a fault there.</item>
    ///   <item><b>It must never have had a player.</b> The complement of decision 6.</item>
    ///   <item><b>No handshake in flight.</b> A socket that has been accepted and is still
    ///   inside the join handshake has not set <c>everHadPlayer</c> yet. Shutting down on
    ///   the deadline instant would kill the party it exists to wait for, with the arrival
    ///   already on the wire. Non-zero means "wait another slice", not "never".</item>
    ///   <item><b>A positive deadline.</b> Zero or negative disables the mechanism, which
    ///   is how a deployment opts out without a second flag.</item>
    /// </list>
    /// </summary>
    /// <param name="isDungeon">Whether this process runs an instanced dungeon.</param>
    /// <param name="everHadPlayer">Whether any player has ever joined this process.</param>
    /// <param name="pendingHandshakes">Accepted sockets still inside the join handshake.</param>
    /// <param name="waited">Monotonic time since the clock started — see
    /// <see cref="WatchJoinDeadlineAsync"/> for where that is. Must come from a
    /// <see cref="Stopwatch"/>: this host's <c>CLOCK_REALTIME</c> runs 10-17% fast and has
    /// been observed stepping backwards (#153), so a wall-clock budget silently shrinks
    /// under exactly the load it exists to tolerate.</param>
    /// <param name="deadline">The configured deadline; zero or less disables it.</param>
    /// <returns>True when the allocation has expired unused and the pod should report
    /// Shutdown to Agones.</returns>
    internal static bool ShouldShutdownUnjoinedInstance(
        bool isDungeon, bool everHadPlayer, int pendingHandshakes,
        TimeSpan waited, TimeSpan deadline) =>
        isDungeon && !everHadPlayer && pendingHandshakes == 0
        && deadline > TimeSpan.Zero && waited >= deadline;

    /// <summary>
    /// End the process when this dungeon instance has emptied for good.
    ///
    /// <para>Called from the paths that can leave the world without players: a reconnect
    /// hold expiring, a duplicate-login kick, and a successful <c>MsgTransferMap</c> (the
    /// ADR-26 decision 7 return). The last two remove the entity outright and so schedule
    /// no hold of their own. The pod is the only party that knows both that the
    /// last member left and that their hold lapsed without a reconnect, which is why this
    /// is neither a timer nor an external reaper (ADR-26 decision 6).</para>
    ///
    /// <para><see cref="ShutdownAsync"/> is idempotent and reports <c>Shutdown</c> to the
    /// Agones sidecar at its tail, so this adds no second teardown path — it only decides
    /// when the existing one runs. Fire-and-forget: the caller is a hold task, and the
    /// teardown it starts drains connections and waits on the final save.</para>
    /// </summary>
    private void ShutdownIfInstanceFinished()
    {
        if (!ShouldShutdownEmptyInstance(_isDungeon, EverHadPlayer, _connections.Count, _holds.Count))
            return;
        if (Volatile.Read(ref _shutdownStarted) != 0)
            return;

        _logger.LogInformation(
            "Dungeon instance {ServerId} is empty and no reconnect hold is pending; shutting down",
            _options.ServerId);

        _ = Task.Run(async () =>
        {
            try { await ShutdownAsync(); }
            catch (Exception ex)
            {
                _logger.LogError(ex, "Dungeon instance shutdown failed for {ServerId}", _options.ServerId);
            }
        });
    }

    /// <summary>
    /// How often the join deadline is re-evaluated once the clock is running. Capped at a
    /// quarter of the deadline so a short deadline (tests, a tuned fleet) is still observed
    /// with resolution to spare, and floored at 50ms so a pathologically short one does not
    /// become a busy loop.
    /// </summary>
    internal static TimeSpan JoinDeadlinePollInterval(TimeSpan deadline)
    {
        var quarter = TimeSpan.FromTicks(deadline.Ticks / 4);
        var capped = quarter < TimeSpan.FromSeconds(1) ? quarter : TimeSpan.FromSeconds(1);
        return capped < TimeSpan.FromMilliseconds(50) ? TimeSpan.FromMilliseconds(50) : capped;
    }

    /// <summary>
    /// End a dungeon instance whose party never arrived (ADR-26, the allocation leak).
    ///
    /// <para><b>Where the clock starts, and how the pod knows.</b> Not at boot. A dungeon
    /// fleet carries spare <c>Ready</c> replicas on purpose (ADR-18 unlocks exactly that
    /// shape for a fleet pinning no map id), and a pod parked in that buffer for an hour is
    /// not leaking — Agones can still scale it away. The clock therefore starts when the pod
    /// observes its own GameServer at <c>Allocated</c>, which it <b>can</b> do: the sidecar's
    /// <c>GET /gameserver</c> carries <c>status.state</c>, surfaced as
    /// <see cref="IAgonesSdk.GetStateAsync"/> and already polled by
    /// <see cref="AgonesAllocationGate"/> for the registration gate. That gate is reused here
    /// verbatim rather than re-implemented. When <c>RegisterOnAllocated</c> is also armed the
    /// two waits poll independently, which costs one extra small sidecar GET per second per
    /// unallocated pod and keeps the two mechanisms from sharing a failure.</para>
    ///
    /// <para><b>With Agones disabled</b> — compose, a local run, every test — there is no
    /// allocation to observe and no allocator to leak a pod to, so the clock starts at boot:
    /// a dungeon process started by hand was started for a party that is about to arrive.
    /// That is the only honest fallback; waiting for a state that can never be read would
    /// disable the mechanism silently.</para>
    ///
    /// <para><see cref="Stopwatch"/>, never <c>DateTime.UtcNow</c>: this host's
    /// <c>CLOCK_REALTIME</c> runs 10-17% fast and has been seen stepping backwards (#153),
    /// and a wall-clock budget would shrink under exactly the load this exists to
    /// tolerate.</para>
    ///
    /// <para>Fire-and-forget teardown, the same shape
    /// <see cref="ShutdownIfInstanceFinished"/> uses, and for the same reason: this task must
    /// not be what <see cref="ShutdownAsync"/> waits on, or a shutdown started from here
    /// would wait on itself.</para>
    /// </summary>
    private async Task WatchJoinDeadlineAsync(CancellationToken ct)
    {
        var deadline = _options.DungeonJoinDeadline;

        if (_agonesSdk.IsEnabled)
        {
            var gateLogger = _loggerFactory.CreateLogger("DungeonJoinDeadline");
            if (!await AgonesAllocationGate.WaitForAllocatedAsync(_agonesSdk, ct, gateLogger)
                    .ConfigureAwait(false))
            {
                // Cancelled before ever being allocated. A Ready pod that is shutting down
                // was never leaking, so there is nothing for this path to say.
                return;
            }

            _logger.LogInformation(
                "Dungeon instance {ServerId} is Allocated; its party has {Deadline}s to join " +
                "before the instance releases itself (ADR-26 join deadline)",
                _options.ServerId, deadline.TotalSeconds);
        }
        else
        {
            _logger.LogInformation(
                "Dungeon instance {ServerId} has {Deadline}s to receive its first player " +
                "before it releases itself (ADR-26 join deadline; Agones is disabled, so the " +
                "clock starts at start-up rather than at Allocated)",
                _options.ServerId, deadline.TotalSeconds);
        }

        var clock = _options.JoinDeadlineClock ?? TimeProvider.System;
        long started = clock.GetTimestamp();
        TimeSpan waited() => clock.GetElapsedTime(started);
        var slice = JoinDeadlinePollInterval(deadline);

        while (!ct.IsCancellationRequested)
        {
            // The rule is consulted FIRST and is the sole authority on whether this pod
            // dies. The EverHadPlayer branch below it only stops the polling and says so in
            // the log — it must never be what protects a live party, because then a wrong
            // rule would be invisible to every test that drives a real host.
            if (ShouldShutdownUnjoinedInstance(
                    _isDungeon, EverHadPlayer, PendingHandshakes, waited(), deadline))
            {
                if (Volatile.Read(ref _shutdownStarted) != 0)
                    return;

                _logger.LogWarning(
                    "Dungeon instance {ServerId} was never joined within {Deadline}s; releasing " +
                    "it rather than leaking the allocation. In production this is a client that " +
                    "received its address and join token and died before dialling (ADR-26).",
                    _options.ServerId, deadline.TotalSeconds);

                _ = Task.Run(async () =>
                {
                    try { await ShutdownAsync(); }
                    catch (Exception ex)
                    {
                        _logger.LogError(ex,
                            "Join-deadline shutdown failed for {ServerId}", _options.ServerId);
                    }
                });
                return;
            }

            if (EverHadPlayer)
            {
                // The party arrived and the rule has already declined. The instance's life
                // is decision 6's business from here, and this task has nothing further to
                // decide, ever.
                _logger.LogInformation(
                    "Dungeon instance {ServerId} received its first player after {Elapsed:F1}s; " +
                    "the join deadline no longer applies",
                    _options.ServerId, waited().TotalSeconds);
                return;
            }

            try { await Task.Delay(slice, ct).ConfigureAwait(false); }
            catch (OperationCanceledException) { return; }
        }
    }

    /// <param name="countedOnline">
    /// Whether <see cref="GameMetrics.PlayerJoined"/> was recorded for this connection.
    /// An aborted join never incremented it, and decrementing anyway would corrupt the
    /// count for the players who really are online.
    /// </param>
    /// <param name="conn">
    /// The connection this teardown belongs to, or null when the handler died before
    /// constructing one. Removal is by IDENTITY, not by user id: when a reconnect has
    /// already replaced this connection, removing by id would close the replacement —
    /// the player got kicked milliseconds after a successful rejoin (#229).
    /// </param>
    private void OnPlayerDisconnected(string userId, bool countedOnline, Connection? conn, bool graceful = false)
    {
        // Whether THIS connection was still the registered one. When it was not, a
        // newer connection owns the user now: this teardown balances its own join
        // counter and stops — no hold, no entity removal, and above all no touching
        // the replacement's registration.
        bool wasCurrent = conn is null
            ? _connections.Get(userId) is null   // died pre-Connection: nothing registered for us
            : _connections.RemoveIfCurrent(conn);

        if (countedOnline)
        {
            // Balances this connection's own PlayerJoined. A superseding reconnect
            // recorded its own join, so the gauge stays correct in both branches.
            _metrics?.PlayerLeft();
        }
        _registration?.NotifyPlayerCountChanged();

        if (!wasCurrent)
        {
            _logger.LogInformation(
                "Player {UserId} teardown skipped hold: superseded by a newer connection", userId);
            return;
        }

        // The stay stays open through the hold; only the final release below ends it.
        Analytics.PlayerDisconnected(userId);

        // One source for the window: ServerOptions.HoldTtl, which the composition root
        // already sets to 60s for a dungeon and 30s for a map. It used to be hardcoded to
        // 60s here as well, so a dungeon host could not be given a shorter window — which
        // made the empty-instance shutdown below untestable without a real 60s wait.
        //
        // A graceful leave (the client sent `disconnect`) gets no window at all. It goes
        // through this same path with a zero delay rather than a separate removal, so it
        // keeps everything the hold path guarantees: out of reach at once (Linkdead), saved
        // before removal, and a reconnect that lands during the save keeps its entity.
        // Releasing at once also means a player can leave mid-combat without staying in the
        // world. Whether that should be restricted (a combat-logout rule) is a gameplay
        // decision, and this does not make one.
        var holdTtl = graceful ? TimeSpan.Zero : _options.HoldTtl;

        var holdCts = new CancellationTokenSource();
        // Replace rather than overwrite: a superseded hold's CTS would otherwise never
        // be cancelled or disposed, and its timer would keep running to fire a removal
        // this one already owns.
        if (_holds.TryRemove(userId, out var superseded))
        {
            superseded.Cancel();
            superseded.Dispose();
        }
        _holds[userId] = holdCts;

        // Out of reach for the hold. A held entity is still a player in the world, so
        // without this enemies chased and killed it, respawn moved it to the spawn point,
        // and the eviction save persisted that -- a dropped connection cost the player
        // their position. See PlayerTag.Linkdead. Cleared by the reattach below.
        //
        // The entity's tick, position and hp are read in this same update, so the
        // hold_state line below carries exactly the state the hold freezes (and the
        // graceful save persists). The load harness (#546) judges a churn rejoin against
        // it, because the client's last observation can lag damage taken just before
        // the drop. NaN/-1 when the entity cannot be resolved; the line is never skipped.
        ulong holdTick = 0;
        float holdX = float.NaN, holdY = float.NaN;
        int holdHp = -1;
        _world.UpdateComponents(writer =>
        {
            holdTick = _tickLoop.CurrentTick;
            EntityHandle handle = writer.Resolve(userId);
            if (!handle.IsValid) return;
            writer.PlayerTagOf(in handle).Linkdead = true;
            Vec2 at = writer.PositionOf(in handle).Value;
            holdX = at.X;
            holdY = at.Y;
            holdHp = writer.HealthOf(in handle).Hp;
        });

        // One line per disconnect, not per tick. "R" round-trips a float32 exactly.
        _logger.LogInformation(
            "Player {UserId} hold_state kind={Kind} tick={Tick} x={X} y={Y} hp={Hp}",
            userId,
            graceful ? "release" : "hold",
            holdTick,
            holdX.ToString("R", System.Globalization.CultureInfo.InvariantCulture),
            holdY.ToString("R", System.Globalization.CultureInfo.InvariantCulture),
            holdHp);

        if (graceful)
        {
            _logger.LogInformation("Player {UserId} left; saving and releasing the entity", userId);
        }
        else
        {
            _logger.LogInformation("Player {UserId} disconnected, holding entity for {Ttl}",
                userId, holdTtl);
        }

        // Fire-and-forget: remove entity after hold TTL unless reconnected
        _ = Task.Run(async () =>
        {
            try
            {
                await Task.Delay(holdTtl, holdCts.Token);

                // Persist BEFORE removing: once the entity leaves the world the
                // periodic AsyncSaver can no longer see it, so skipping this
                // would discard everything the player did since the last save
                // tick (up to SaveInterval, 30s) instead of at most one tick.
                await _saver.SavePlayerAsync(userId);

                // Claim the removal atomically: TryRemove(KeyValuePair) only succeeds
                // while THIS hold is still the registered one. A reconnect during the
                // save above cancels and removes it first, and must not then have its
                // freshly reattached entity deleted out from under it.
                if (_holds.TryRemove(new KeyValuePair<string, CancellationTokenSource>(userId, holdCts))
                    && _connections.Get(userId) == null)
                {
                    _world.RemoveEntity(userId);
                    _logger.LogInformation("Entity hold expired for {UserId}, entity removed", userId);

                    // The final release, after the save: one session_end for the whole stay.
                    Analytics.EndSession(userId,
                        graceful ? SessionEndReason.Left : SessionEndReason.Disconnected);

                    // Checked AFTER the removal above, so the hold this task owns is
                    // already out of _holds and cannot count itself as a reason to stay.
                    ShutdownIfInstanceFinished();
                }
                else
                {
                    _logger.LogInformation(
                        "Entity hold for {UserId} superseded by a reconnect; entity kept", userId);
                }
            }
            catch (OperationCanceledException)
            {
                // Reconnected before hold expired
            }
            catch (Exception ex)
            {
                // The removal must not be lost to an unexpected failure: nothing else
                // ever removes an entity, so swallowing this silently would leak it.
                _logger.LogError(ex, "Entity hold for {UserId} failed; removing anyway", userId);
                _holds.TryRemove(new KeyValuePair<string, CancellationTokenSource>(userId, holdCts));
                if (_connections.Get(userId) == null)
                {
                    _world.RemoveEntity(userId);
                    Analytics.EndSession(userId,
                        graceful ? SessionEndReason.Left : SessionEndReason.Disconnected);
                }
            }
            finally
            {
                holdCts.Dispose();
            }
        });
    }

    /// <summary>
    /// Send MsgDisconnect(reason="server_shutdown") to every connected client and
    /// wait briefly for the message to reach the wire before connections are torn
    /// down. Best effort: a client that already hung up silently fails the write.
    /// </summary>
    private async Task DrainClientsAsync()
    {
        var disconnectMsg = new RpgMmo.Wire.V1.DisconnectMessage { Reason = "server_shutdown" };

        _connections.ForEach(conn =>
        {
            try
            {
                var env = WireProtocol.NewEnvelope(MsgType.Disconnect, disconnectMsg, conn.Encoding);
                // Fire-and-forget per connection: WriteOneAsync may throw if the
                // peer is already gone, but that is fine — we are shutting down.
                _ = conn.WriteOneAsync(env);
            }
            catch (Exception ex)
            {
                _logger.LogDebug(ex, "Failed to send shutdown disconnect to {UserId}", conn.UserId);
            }
        });

        _logger.LogInformation(
            "Sent shutdown notification to {Count} client(s), waiting 2s for drain",
            _connections.Count);

        // Give KCP time to deliver (and if needed retransmit) the notification before
        // CloseAll tears the sessions down.
        await Task.Delay(TimeSpan.FromSeconds(2));
    }

    /// <summary>
    /// A loot seed that is a pure function of the map id (FNV-1a 64): deterministic per
    /// server, different between maps, and never the wall clock.
    /// </summary>
    internal static ulong DeriveLootSeed(string? mapId)
    {
        ulong h = 14695981039346656037UL;
        foreach (char c in mapId ?? string.Empty)
        {
            h ^= c;
            h *= 1099511628211UL;
        }

        return h;
    }

    /// <summary>
    /// Run a join's placement and entity insertion. For a fresh placement (<paramref name="fresh"/>)
    /// the spawn slot is chosen and reserved in one world-read-lock section
    /// (<see cref="EcsWorld.ReserveJoinSpawn"/>) and the reservation is released in a
    /// <c>finally</c> that starts immediately after it, so nothing that throws in
    /// <paramref name="admit"/> can leak it. Join handshakes are serialised per connection, not
    /// globally, and a joining player is invisible to the position copy until
    /// <c>AddEntity</c>; the reservation is what makes in-flight joins count as occupants.
    /// <paramref name="admit"/> receives the placed position (or <paramref name="point"/> when
    /// not fresh), must add the entity and must not await. A join racing a walker is left to the
    /// clearance margin.
    /// </summary>
    internal static void PlaceJoiningPlayer(EcsWorld world, string userId, bool fresh, Vec2 point, Action<Vec2> admit,
        System.Buffers.ArrayPool<Vec2>? pool = null)
    {
        if (!fresh)
        {
            admit(point);
            return;
        }

        pool ??= System.Buffers.ArrayPool<Vec2>.Shared;
        // The position copy may grow `buffer` past the rental (Array.Resize swaps in a plain
        // array). Return the rented array itself, never the replacement.
        Vec2[] rented = pool.Rent(64);
        Vec2[] buffer = rented;
        Vec2 placed;
        try { placed = world.ReserveJoinSpawn(userId, point, ref buffer); }
        finally { pool.Return(rented); }

        try { admit(placed); }
        finally
        {
            // The entity is visible to the next placement now, or the join failed.
            world.Gameplay.ReleaseSpawnReservation(userId);
        }
    }

    /// <summary>
    /// Place a freshly spawned player: height (never below the ground under it), the
    /// <c>level</c> stat from the character row, and facing from its saved yaw.
    /// </summary>
    private void PlaceSpawnedPlayer(string userId, float z, int? level, float? yaw)
    {
        _world.WithEntity(userId, (z, level, yaw), static (writer, in h, args) =>
        {
            ref Position p = ref writer.PositionOf(in h);
            float ground = writer.Gameplay.GroundAt(p.Value.X, p.Value.Y);
            p.Z = args.z > ground ? args.z : ground;
            ref Locomotion loc = ref writer.LocomotionOf(in h);
            loc.Grounded = p.Z <= ground;
            loc.VelocityZ = 0f;
            if (args.yaw is float yawRadians && float.IsFinite(yawRadians))
            {
                uint brad = Net.FacingCodec.FromRadians(yawRadians);
                if (brad != Net.FacingCodec.NotSent) loc.FacingBrad = brad;
            }

            if (args.level is int lv && writer.RecordOf(in h) is { } rec)
            {
                uint levelId = writer.Gameplay.StatIdFor("level");
                if (levelId != 0) writer.Gameplay.TrySetBaseStat(rec, levelId, lv);
            }
        });
    }

    private void OnEntityDeath(EntityState victim, EntityState killer)
    {
        // EntityState.Type is the simulation's mob type (currently "mob"). Both
        // paths retain it so exact tables and wildcard fallbacks resolve consistently.
        if (killer.Type == "player" && victim.Type == "mob")
        {
            _killBatcher?.RecordKill(killer.Id, victim.Type);
            _characterRewards?.Record(killer.Id, victim.Type);
        }
        // Enqueue only — no serialization, no I/O on the tick thread.
        _deathChannel.Writer.TryWrite(new PendingDeath(
            victim.Id, victim.Type, killer.Id, killer.Type, _options.MapId, _options.ServerId));
    }

    /// <summary>
    /// Background loop that drains <see cref="_deathChannel"/> and performs the
    /// serialization and publication that used to run inline in
    /// <see cref="OnEntityDeath"/> under the world write lock.
    /// </summary>
    private async Task DrainDeathEventsAsync(CancellationToken ct)
    {
        await foreach (var d in _deathChannel.Reader.ReadAllAsync(ct))
        {
            if (_publisher != null)
            {
                var payload = new DeathPayload(d.VictimId, d.VictimType, d.KillerId, d.MapId, d.ServerId);
                _publisher.QueueDeath("entity_killed", payload);
            }
        }
    }

    /// <param name="ct">
    /// The handshake deadline: a rejected peer that will not read its reply must not hold
    /// the handler past <c>GAMESERVER_HANDSHAKE_TIMEOUT_MS</c> either.
    /// </param>
    private async Task SendError(Connection conn, string error, CancellationToken ct = default)
    {
        // ProtocolVersion is echoed on EVERY rejection, not only a version refusal.
        // Unlike TickRate this is not privileged tuning, and it is the only way a
        // client learns whether its failure is its credential or its build. A refusal
        // that does not say which version it failed against is as opaque as the parse
        // error this whole mechanism replaces.
        //
        // SglId is echoed on every rejection for the same reason. A client refused with
        // sgl_version_mismatch must learn which Shared.GameLogic build it failed against,
        // and one refused for anything else can still tell that it is on other sources.
        // It is a content hash of public client code, not privileged configuration.
        var resp = WireProtocol.NewEnvelope(MsgType.JoinTokenResp,
            new JoinTokenResponse
            {
                Ok = false,
                Error = error,
                ProtocolVersion = WireProtocol.ProtocolVersion,
                SglId = global::Shared.GameLogic.SglIdentity.Id,
            }, conn.Encoding);
        await conn.WriteOneAsync(resp, ct);
        await DrainReasonDeliveryAsync(conn, error, ct);
    }

    private async Task DrainReasonDeliveryAsync(
        Connection conn, string reason, CancellationToken ct = default)
    {
        if (!await conn.DrainTransportAsync(TimeSpan.FromSeconds(2), ct))
        {
            _logger.LogWarning(
                "Reason-bearing response was not acknowledged before transport drain timeout " +
                "for {UserId} (reason={Reason})",
                conn.UserId, reason);
        }
    }

    private static (string host, int port) ParseAddr(string addr)
    {
        // Handle formats: ":9000", "0.0.0.0:9000", "localhost:9000"
        int colonIdx = addr.LastIndexOf(':');
        if (colonIdx < 0)
            return ("", int.Parse(addr));

        string host = addr[..colonIdx];
        int port = int.Parse(addr[(colonIdx + 1)..]);
        return (host, port);
    }

    public async ValueTask DisposeAsync()
    {
        await ShutdownAsync();
        if (_registration != null)
        {
            await _registration.DisposeAsync();
        }
        _liveCatalog.Changed -= OnCatalogChanged;
        _nakamaClient?.Dispose();
        // Disposed only here, once the run loop is guaranteed done with it — disposing
        // it inside ShutdownAsync would hand RunAsync's background tasks a dead token
        // source while they are still unwinding.
        _cts?.Dispose();
        _world.Dispose();
        if (_ownsAnalytics)
        {
            await Analytics.DisposeAsync();
        }
    }

    /// <summary>Value-type payload queued from the tick thread to the death-drain task.</summary>
    private readonly record struct PendingDeath(
        string VictimId, string VictimType, string KillerId, string KillerType,
        string MapId, string ServerId);
}
