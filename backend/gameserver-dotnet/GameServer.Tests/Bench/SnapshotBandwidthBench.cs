using System.Diagnostics;
using System.Globalization;
using System.Text;
using Google.Protobuf;
using GameServer.Net.Transport;
using GameServer.Scaffolding;
using Microsoft.Extensions.Logging.Abstractions;
using Xunit.Abstractions;
using WireEntityType = RpgMmo.Wire.V1.EntityType;
using WireMsgType = RpgMmo.Wire.V1.MsgType;

namespace GameServer.Tests.Bench;

/// <summary>
/// The local instrument for <b>per-client downstream snapshot bandwidth</b>: it reproduces,
/// in process and with no wall clock, the entity mix of the D1 load run
/// (<c>backend/docs/measurements/2026-12-09-load-d1.md</c> sections 2, 5 and 7.2) and reports
/// what one stock sealed Protobuf client is sent, with a per-field byte attribution.
///
/// <para><b>What is reproduced.</b> N players walk along +X at the entity speed forever
/// (<c>loadtest -movement cluster</c>, <c>load/player.go movementVector</c>), one input per
/// player per world tick (the loadtest's 15 Hz input rate), all spawned at the origin. The
/// real <see cref="EnemySpawner"/> runs with its default settings (chase on, attacks on,
/// <c>min(300, 30 + 45 N)</c> enemies, so 300 at every level here) through the real
/// <see cref="TickLoop"/> at the shipped 60/15/5 Hz rates, AOI radius 50, keyframe interval
/// 30. Every player is a viewer whose <see cref="Connection.DeltaState"/> is configured by
/// <see cref="CreateViewer"/> like a stock sealed protobuf client (protocol 3, intern,
/// field delta, 8192-byte budget, legacy importance, replication schedule off).</para>
///
/// <para><b>What is measured.</b> After each base tick the bench drains every connection's
/// staged snapshot exactly as <c>Connection.WriteLoopAsync</c> does (claim the job, then
/// <c>DeltaState.Encode</c> with the staged events and protocol 3 gather) and frames it with
/// <see cref="SnapshotFrameWriter"/>. Nothing is sent: the bytes are counted. Time is
/// simulated ticks only, so the result does not depend on host load; what it cannot see is the
/// network (coalesced or dropped snapshots under tick overruns, KCP overhead).</para>
///
/// <para><b>One configuration point.</b> <see cref="ConfigureDeltaState"/> is the only place
/// that sets the encoder; a later arm switches one property there and re-runs the same binary
/// (MEASUREMENT.md section 4).</para>
///
/// <para>Gated like the other benches, so it never runs in CI:
/// <code>BENCH_TICK=1 dotnet test GameServer.Tests --filter FullyQualifiedName~SnapshotBandwidthBench \
///   --logger "console;verbosity=detailed"</code>
/// Optional: <c>BENCH_BW_LEVELS=25,50</c> limits the levels, <c>BENCH_BW_SECONDS=60</c> is the
/// measured window, <c>BENCH_BW_WARMUP_SECONDS=5</c> the warm-up, <c>BENCH_BW_RUN_ID</c> a
/// label that is printed with the table. <c>BENCH_BW_ARM</c> picks one server configuration from
/// <see cref="Arm.Resolve"/> (control, kf60, kf150, aoi40, aoi35, w20, w20bt, w15bt, cap3300) and
/// <c>BENCH_BW_MOVEMENT</c> one of cluster (default), engaged, engaged-tight, still. One arm per
/// invocation, so arms run as parallel processes; each prints <c>BWRESULT|...</c> lines.</para>
/// </summary>
public sealed class SnapshotBandwidthBench
{
    private readonly ITestOutputHelper _out;

    public SnapshotBandwidthBench(ITestOutputHelper output) => _out = output;

    private const string EnvVar = "BENCH_TICK";

    /// <summary>The loadtest's player speed (<c>load/config.go</c>: 5 u/s).</summary>
    private const float PlayerSpeed = 5f;

    /// <summary>The loadtest's input rate. Fixed across arms: it is a generator property, not a server lever.</summary>
    private const int InputHz = 15;

    // ── Arms: the single table of levers ────────────────────────────────────────────────

    /// <summary>
    /// One server configuration. <see cref="Resolve"/> is the only place a lever is defined;
    /// every arm is the stock control with the listed property changed (and nothing else).
    /// Record: <c>backend/docs/measurements/2026-12-09-bandwidth-i2.md</c> section 1.
    /// </summary>
    internal sealed record Arm(
        string Name,
        int WorldHz,
        float AoiRadius,
        int KeyframeInterval,
        int MaxSnapshotBytes,
        string ImportanceName,
        ReplicationSchedule Schedule)
    {
        public ReplicationImportance.Weights Weights =>
            ImportanceName == "balanced" ? ImportanceSettings.Balanced.Weights : ReplicationImportance.Weights.Legacy;

        /// <summary>The stock control: develop defaults (GAMESERVER_* and SIM_* unset).</summary>
        public static readonly Arm Control = new("control", SimulationRates.DefaultWorldHz,
            GameConstants.DefaultAoiRadius, GameConstants.DefaultKeyframeInterval,
            SnapshotDeltaState.DefaultMaxSnapshotBytes, "legacy", ReplicationSchedule.Off);

        public static Arm Resolve(string? name)
        {
            switch ((name ?? "control").Trim().ToLowerInvariant())
            {
                case "control": case "ctrl-a": case "ctrl-b": return Control;
                case "kf60": return Control with { Name = "kf60", KeyframeInterval = 60 };
                case "kf150": return Control with { Name = "kf150", KeyframeInterval = 150 };
                case "aoi40": return Control with { Name = "aoi40", AoiRadius = 40f };
                case "aoi35": return Control with { Name = "aoi35", AoiRadius = 35f };
                case "w20": return Control with { Name = "w20", WorldHz = 20 };
                case "w20bt": return Control with { Name = "w20bt", WorldHz = 20, ImportanceName = "balanced", Schedule = ReplicationSchedule.Tiered };
                case "w15bt": return Control with { Name = "w15bt", ImportanceName = "balanced", Schedule = ReplicationSchedule.Tiered };
                case "cap3300": return Control with { Name = "cap3300", MaxSnapshotBytes = 3300 };
                default: throw new ArgumentException($"BENCH_BW_ARM={name} is not a known arm");
            }
        }

        public SimulationRates Rates()
        {
            if (!SimulationRates.TryCreate(SimulationRates.DefaultCriticalHz, WorldHz,
                    SimulationRates.DefaultBackgroundHz, out var rates, out string? error))
                throw new InvalidOperationException(error);
            return rates!;
        }
    }

    /// <summary>The arm of this invocation (<c>BENCH_BW_ARM</c>, default the stock control).</summary>
    private static readonly Arm CurrentArm = Arm.Resolve(Environment.GetEnvironmentVariable("BENCH_BW_ARM"));

    private static float AoiRadius => CurrentArm.AoiRadius;
    private static int KeyframeInterval => CurrentArm.KeyframeInterval;
    private static int MaxSnapshotBytes => CurrentArm.MaxSnapshotBytes;

    /// <summary>Per sealed frame: 10 header bytes + 16 AEAD tag (<c>docs/SEALED-FRAMING.md</c> section 2).</summary>
    private const int SealedOverheadPerFrame = 26;

    /// <summary>D1 client-measured downstream, KiB/s, at 25/50/100/200 (load-d1.md 5.2).</summary>
    private static readonly Dictionary<int, double> D1KiBps = new()
    {
        [25] = 29.7, [50] = 36.8, [100] = 57.6, [200] = 93.5,
    };

    // ── Configuration: the single place a later arm switches a property ─────────────────

    /// <summary>
    /// Configure one viewer's encoder like a stock sealed protobuf client, mirroring what
    /// <c>GameServer.HandleJoin</c> sets after the join (GameServer.cs ~1975-1996).
    /// </summary>
    internal static Connection CreateViewer(string userId, SimulationRates rates)
    {
        // PeerProtocolVersion is init-only and also drives the gather (v3 capture), so it is set
        // at construction, as GameServer.HandleJoin does; it also sets DeltaState's copy.
        var conn = new Connection(userId, new NullTransport(), NullLogger.Instance, WireEncoding.Proto)
        {
            PeerProtocolVersion = 3,
        };
        ConfigureDeltaState(conn.DeltaState, rates);
        return conn;
    }

    /// <summary>The encoder properties of a stock sealed protobuf client. A later arm edits this method.</summary>
    internal static void ConfigureDeltaState(SnapshotDeltaState s, SimulationRates rates)
    {
        Arm arm = CurrentArm;
        s.MaxSnapshotBytes = arm.MaxSnapshotBytes;          // GAMESERVER_MAX_SNAPSHOT_BYTES (stock 8192)
        s.ImportanceWeights = arm.Weights;                  // GAMESERVER_IMPORTANCE_PROFILE (stock legacy)
        s.AoiRadius = arm.AoiRadius;                        // GAMESERVER_AOI_RADIUS (stock 50)
        s.Schedule = arm.Schedule;                          // GAMESERVER_REPLICATION_SCHEDULE (stock off)
        s.TickHz = rates.BaseHz;
        s.WorldEvery = rates.WorldEvery;
        s.FieldDelta = true;                                // GAMESERVER_FIELD_DELTA on, peer >= v2
    }

    private sealed class NullTransport : ITransportConnection
    {
        public Stream Stream { get; } = Stream.Null;
        public string RemoteEndPoint => "bench";
        public void Close() { }
        public void Dispose() { }
    }

    // ── Field attribution slots ─────────────────────────────────────────────────────────

    private enum F
    {
        MessageHeader,   // tick, ack_tick, full, ack_applied_tick
        EntityWrapper,   // tag + length prefix of each entities[] element
        Id,              // id string (introduction only)
        TypeName,        // type_name string
        Type,            // type enum
        Handle,
        X,
        Y,
        FacingBrad,
        Action,
        ActionSeq,
        Hp,
        MaxHp,
        Speed,
        ChangedFields,
        ZVel,            // z, vel_x, vel_y, vel_z
        OwnerSpawn,      // owner, spawn_seq, owner_id
        StatsStatuses,   // stats, stats_removed, statuses, statuses_removed
        RemovedList,     // removed[] strings
        Events,
        Count,
    }

    private static readonly string[] FieldNames =
    {
        "message header (tick,ack,full,ack_applied)", "entity wrapper (tag+len)", "id", "type_name", "type",
        "handle", "x", "y", "facing_brad", "action", "action_seq", "hp", "max_hp", "speed",
        "changed_fields", "z/vel_x/vel_y/vel_z", "owner/spawn_seq/owner_id", "stats/statuses (+removed)",
        "removed list", "events",
    };

    private static int Tag(int field) => CodedOutputStream.ComputeTagSize(field);

    /// <summary>
    /// Add one entity's per-field wire cost to <paramref name="acc"/> and return its total inner
    /// size. proto3 elides a default scalar, so a field costs bytes only when it is non-default
    /// (optional <c>speed</c>: only when present).
    /// </summary>
    private static int AttributeEntity(EntitySnapshot e, long[] acc)
    {
        int total = 0;
        void Add(F f, int bytes) { acc[(int)f] += bytes; total += bytes; }

        if (e.Id.Length > 0) Add(F.Id, Tag(1) + CodedOutputStream.ComputeStringSize(e.Id));
        if (e.TypeName.Length > 0) Add(F.TypeName, Tag(2) + CodedOutputStream.ComputeStringSize(e.TypeName));
        if (e.X != 0f) Add(F.X, Tag(3) + 4);
        if (e.Y != 0f) Add(F.Y, Tag(4) + 4);
        if (e.Hp != 0) Add(F.Hp, Tag(5) + CodedOutputStream.ComputeInt32Size(e.Hp));
        if (e.MaxHp != 0) Add(F.MaxHp, Tag(6) + CodedOutputStream.ComputeInt32Size(e.MaxHp));
        if (e.Type != WireEntityType.Unspecified) Add(F.Type, Tag(7) + CodedOutputStream.ComputeEnumSize((int)e.Type));
        if (e.Handle != 0) Add(F.Handle, Tag(8) + CodedOutputStream.ComputeUInt32Size(e.Handle));
        if (e.HasSpeed) Add(F.Speed, Tag(9) + 4);
        if (e.FacingBrad != 0) Add(F.FacingBrad, Tag(10) + CodedOutputStream.ComputeUInt32Size(e.FacingBrad));
        if (e.Action != RpgMmo.Wire.V1.EntityAction.Unspecified)
            Add(F.Action, Tag(11) + CodedOutputStream.ComputeEnumSize((int)e.Action));
        if (e.ActionSeq != 0) Add(F.ActionSeq, Tag(12) + CodedOutputStream.ComputeUInt32Size(e.ActionSeq));
        if (e.ChangedFields != 0) Add(F.ChangedFields, Tag(13) + CodedOutputStream.ComputeUInt32Size(e.ChangedFields));

        int zv = 0;
        if (e.Z != 0f) zv += Tag(14) + 4;
        if (e.VelX != 0f) zv += Tag(15) + 4;
        if (e.VelY != 0f) zv += Tag(16) + 4;
        if (e.VelZ != 0f) zv += Tag(17) + 4;
        if (zv > 0) Add(F.ZVel, zv);

        int os = 0;
        if (e.Owner != 0) os += Tag(18) + CodedOutputStream.ComputeUInt32Size(e.Owner);
        if (e.SpawnSeq != 0) os += Tag(19) + CodedOutputStream.ComputeUInt32Size(e.SpawnSeq);
        if (e.OwnerId.Length > 0) os += Tag(24) + CodedOutputStream.ComputeStringSize(e.OwnerId);
        if (os > 0) Add(F.OwnerSpawn, os);

        int ss = 0;
        for (int i = 0; i < e.Stats.Count; i++)
        {
            int n = e.Stats[i].CalculateSize();
            ss += Tag(20) + CodedOutputStream.ComputeLengthSize(n) + n;
        }
        for (int i = 0; i < e.Statuses.Count; i++)
        {
            int n = e.Statuses[i].CalculateSize();
            ss += Tag(22) + CodedOutputStream.ComputeLengthSize(n) + n;
        }
        if (e.StatsRemoved.Count > 0 || e.StatusesRemoved.Count > 0)
        {
            // Packed repeated uint32: tag + length + varints.
            int sr = 0;
            for (int i = 0; i < e.StatsRemoved.Count; i++) sr += CodedOutputStream.ComputeUInt32Size(e.StatsRemoved[i]);
            if (sr > 0) ss += Tag(21) + CodedOutputStream.ComputeLengthSize(sr) + sr;
            int tr = 0;
            for (int i = 0; i < e.StatusesRemoved.Count; i++) tr += CodedOutputStream.ComputeUInt32Size(e.StatusesRemoved[i]);
            if (tr > 0) ss += Tag(23) + CodedOutputStream.ComputeLengthSize(tr) + tr;
        }
        if (ss > 0) Add(F.StatsStatuses, ss);

        return total;
    }

    // ── Per-level accumulation ──────────────────────────────────────────────────────────

    /// <summary>Mention counters for one entity type (player or enemy).</summary>
    private sealed class MentionCounts
    {
        public long Total, Full, Partial, PartialXyOnly, WithFacing, PartialWithFacing;
    }

    private sealed class Level
    {
        public int Players;
        public long[] PayloadBytes = Array.Empty<long>();   // per client
        public long[] FramedBytes = Array.Empty<long>();
        public long[] Snapshots = Array.Empty<long>();
        public long[] AoiSum = Array.Empty<long>();
        public readonly long[] Field = new long[(int)F.Count];
        public long PayloadMax;                             // largest single payload
        public long AoiMax;
        public long AoiPlayersSum, AoiEnemiesSum, AoiSamples;
        public long Keyframes, KeyframePayload;
        public readonly MentionCounts Player = new();
        public readonly MentionCounts Enemy = new();
        public long MentionsOther, MentionsUnresolved;
        public long Residual;                               // attributed - CalculateSize, must be 0
        public long Shed, RemovalsDeferred, BudgetedSnapshots, DeferredByInterval;
        public int MaxShedAge;
        public double MeanEnemies;
        public int Entities;
        public long Coalesced;
        public long AttacksDecided, AttacksThrottled;
        public double MeanPlayerX;
        public int MeasuredWorldTicks;

        /// <summary>Payload bytes (all clients) per 5-second window of the measured period.</summary>
        public readonly long[] BucketPayload = new long[256];
        public readonly long[] BucketAoi = new long[256];
        public readonly long[] BucketSnapshots = new long[256];
        public int Bucket;

        /// <summary>Per-entity update gap histogram, in base ticks (index = gap, last bin clamps).</summary>
        public readonly long[] GapHist = new long[GapBins];
        public long GapSamples;
        public int GapMaxTicks;

        /// <summary>Server's own <c>MaxUpdateGap</c> (base ticks), max over viewers; high-water since join.</summary>
        public int ServerMaxUpdateGapTicks;
    }

    private const int GapBins = 4096;

    /// <summary>
    /// Per-viewer tracker of the per-entity update gap, defined like
    /// <c>SnapshotDeltaState._owedFrom</c>/<c>NoteSent</c>: an entity is owed from the later of its
    /// last send and the previous snapshot of this client (a mover that stood still was not stale
    /// while it stood still), and the wait ends at the snapshot that carries it. Unlike the server's
    /// gauge, which records only withheld entities, every delivery of a changed entity is sampled
    /// (an undeferred mover reads one world interval), so a p99 over the population is meaningful.
    /// Keyframe deliveries end a wait but are not sampled (they list unchanged entities too).
    /// </summary>
    private sealed class GapTracker
    {
        private sealed class Track
        {
            public bool Delivered, HasOwed;
            public float X, Y;
            public ulong LastSent, OwedFrom, MentionTick, SeenTick;
        }

        private readonly Dictionary<string, Track> _tracks = new(StringComparer.Ordinal);
        private readonly Dictionary<uint, Track> _byHandle = new();
        private ulong _prevSnapTick;
        private bool _hasPrev;

        public void Observe(ulong tick, SnapshotMessage msg, GameServer.World.EntityView[] buffer, int n,
            Level? lvl)
        {
            if (msg.Full) _byHandle.Clear();
            for (int k = 0; k < msg.Entities.Count; k++)
            {
                EntitySnapshot e = msg.Entities[k];
                if (e.Handle == 0) continue;
                Track? t = null;
                if (e.Id.Length > 0)
                {
                    if (!_tracks.TryGetValue(e.Id, out t)) { t = new Track(); _tracks[e.Id] = t; }
                    _byHandle[e.Handle] = t;
                }
                else if (!_byHandle.TryGetValue(e.Handle, out t)) continue;
                t.MentionTick = tick;
            }

            ulong prev = _hasPrev ? _prevSnapTick : tick;
            for (int k = 0; k < n; k++)
            {
                ref readonly var v = ref buffer[k];
                if (!_tracks.TryGetValue(v.Id, out Track? t)) { t = new Track(); _tracks[v.Id] = t; }
                t.SeenTick = tick;
                float x = v.Position.X, y = v.Position.Y;
                bool moved = t.Delivered && (x != t.X || y != t.Y);
                if (t.MentionTick == tick)
                {
                    if (!msg.Full && t.Delivered && (t.HasOwed || moved) && lvl != null)
                    {
                        ulong from = t.HasOwed ? t.OwedFrom : Math.Max(t.LastSent, prev);
                        if (tick > from) Sample(lvl, tick - from);
                    }
                    t.Delivered = true; t.X = x; t.Y = y; t.LastSent = tick; t.HasOwed = false;
                }
                else if (moved && !t.HasOwed)
                {
                    t.HasOwed = true;
                    t.OwedFrom = Math.Max(t.LastSent, prev);
                }
            }

            // Like the server's PruneOwed: a wait ends when the entity leaves the visible set, so an
            // entity that was out of range is not "owed" for the time it was out (found by the
            // first run: aoi35/aoi40 read 4-9 s gaps from entities re-entering the radius).
            foreach (Track t in _tracks.Values)
            {
                if (t.SeenTick != tick) t.HasOwed = false;
            }
            for (int k = 0; k < msg.Removed.Count; k++) _tracks.Remove(msg.Removed[k]);
            _prevSnapTick = tick;
            _hasPrev = true;
        }

        private static void Sample(Level lvl, ulong gapTicks)
        {
            int g = gapTicks > int.MaxValue ? int.MaxValue : (int)gapTicks;
            lvl.GapHist[Math.Min(g, GapBins - 1)]++;
            lvl.GapSamples++;
            if (g > lvl.GapMaxTicks) lvl.GapMaxTicks = g;
        }
    }

    private sealed class Rig : IDisposable
    {
        public readonly EcsWorld World = new();
        public readonly ConnectionManager Connections = new();
        public readonly TickEventBuffer Events = new();
        public readonly SimulationRates Rates = CurrentArm.Rates();
        public readonly TickLoop Loop;
        public readonly EnemySpawner Phase;
        public readonly Connection[] Conns;
        public readonly SnapshotFrameWriter[] Writers;
        public readonly string[] Ids;
        public readonly ulong[] InputTick;
        public readonly Dictionary<uint, WireEntityType>[] HandleTypes;
        public readonly GapTracker[] Gaps;

        /// <summary>
        /// <c>BENCH_BW_MOVEMENT</c>: <c>cluster</c> (default, the loadtest's <c>-movement cluster</c> and the
        /// D1 mix: walk +X forever), <c>engaged</c> (closed circle of radius 20 u),
        /// <c>engaged-tight</c> (radius 8 u, a sensitivity arm) or <c>still</c> (the loadtest's
        /// <c>-movement still</c>, a diagnostic). Radii are fixed by the record, never tuned.
        /// </summary>
        public static readonly string Movement =
            (Environment.GetEnvironmentVariable("BENCH_BW_MOVEMENT") ?? "cluster").Trim().ToLowerInvariant();

        /// <summary>Circle radius in units for the engaged movements; 0 for the straight/still ones.</summary>
        public static float LoopRadius => Movement switch
        {
            "engaged" => 20f,
            "engaged-tight" => 8f,
            "cluster" or "still" => 0f,
            _ => throw new ArgumentException($"BENCH_BW_MOVEMENT={Movement} is not a known movement"),
        };

        public Rig(int players)
        {
            _ = LoopRadius; // validate the movement name up front
            var bounds = MapBounds.Default;
            var handler = new InputHandler(World, NullLogger.Instance, onDeath: null,
                tickRate: Rates.MovementHz, bounds: bounds, events: Events,
                oneShotHoldTicks: Rates.WorldEvery);
            Phase = new EnemySpawner(World, Rates, NullLogger.Instance);
            Loop = new TickLoop(World, handler, Events, Connections, Rates, AoiRadius,
                NullLogger.Instance, metrics: null, keyframeInterval: KeyframeInterval,
                simulationPhase: Phase);

            Conns = new Connection[players];
            Writers = new SnapshotFrameWriter[players];
            Ids = new string[players];
            InputTick = new ulong[players];
            HandleTypes = new Dictionary<uint, WireEntityType>[players];
            Gaps = new GapTracker[players];
            for (int i = 0; i < players; i++)
            {
                string id = $"lt-bench-{i:D5}";
                Ids[i] = id;
                // loadtest players all spawn at the origin and walk +X.
                World.AddEntity(TestHelpers.CreatePlayer(id, x: 0f, y: 0f, speed: PlayerSpeed));
                Connection conn = CreateViewer(id, Rates);
                Conns[i] = conn;
                Connections.Add(conn);
                Writers[i] = new SnapshotFrameWriter();
                HandleTypes[i] = new Dictionary<uint, WireEntityType>();
                Gaps[i] = new GapTracker();
            }
        }

        private int _inputIndex;

        /// <summary>
        /// One input per player at the loadtest's 15 Hz, no target. <c>cluster</c>: +X. Engaged: the
        /// heading turns by <c>speed / radius</c> rad/s, so the walk is a closed circle through the
        /// spawn. <c>still</c>: no movement.
        /// </summary>
        public void PushInputs()
        {
            float mx = 1f, my = 0f;
            float r = LoopRadius;
            if (Movement == "still") mx = 0f;
            else if (r > 0f)
            {
                double theta = (PlayerSpeed / r) * (_inputIndex + 0.5) / InputHz;
                mx = (float)Math.Cos(theta);
                my = (float)Math.Sin(theta);
            }
            _inputIndex++;
            for (int i = 0; i < Conns.Length; i++)
            {
                World.PushInput(Ids[i], new InputData(++InputTick[i], mx, my, null));
            }
        }

        public void Dispose()
        {
            Connections.CloseAll();
            foreach (var c in Conns) { try { c.Dispose(); } catch { } }
        }
    }

    // ── Run ─────────────────────────────────────────────────────────────────────────────

    [SkippableFact]
    public void SnapshotBandwidthPerClient()
    {
        Skip.If(Environment.GetEnvironmentVariable(EnvVar) != "1",
            $"Set {EnvVar}=1 to run the snapshot-bandwidth benchmark.");

        int measureSeconds = EnvInt("BENCH_BW_SECONDS", 60);
        // 0 is allowed: it measures from the first snapshot, which is how a loadtest client's
        // downstream counter reads when it counts from join.
        int warmupSeconds = int.TryParse(Environment.GetEnvironmentVariable("BENCH_BW_WARMUP_SECONDS"), out int ws) && ws >= 0 ? ws : 5;
        int[] levels = ParseLevels(Environment.GetEnvironmentVariable("BENCH_BW_LEVELS")) ?? new[] { 25, 50, 100, 200 };
        string runId = Environment.GetEnvironmentVariable("BENCH_BW_RUN_ID") ?? "local";

        SimulationRates rates = CurrentArm.Rates();
        _out.WriteLine($"run id: {runId}, arm: {CurrentArm.Name}, movement: {Rig.Movement}" +
                       (Rig.LoopRadius > 0f ? $" (circle radius {Rig.LoopRadius} u)" : ""));
        _out.WriteLine($"arm config: world {CurrentArm.WorldHz} Hz, AOI {CurrentArm.AoiRadius}, keyframe {CurrentArm.KeyframeInterval}, " +
                       $"max_snapshot_bytes {CurrentArm.MaxSnapshotBytes}, importance {CurrentArm.ImportanceName}, schedule {CurrentArm.Schedule.Profile}, " +
                       $"input rate {InputHz} Hz");
        _out.WriteLine($"clock: simulated ticks only (no wall clock). rates {rates.CriticalHz}/{rates.WorldHz}/{rates.BackgroundHz} Hz, " +
                       $"warmup {warmupSeconds}s, measured {measureSeconds}s, AOI radius {AoiRadius}, keyframe interval {KeyframeInterval}");
        _out.WriteLine($"viewer config: protocol 3, intern on, field delta on, max_snapshot_bytes {MaxSnapshotBytes}, " +
                       "importance legacy, replication schedule off");
        _out.WriteLine($"cores: {Environment.ProcessorCount}, GC {(System.Runtime.GCSettings.IsServerGC ? "server" : "workstation")}, " +
                       $"runtime {Environment.Version}");
        _out.WriteLine("");

        var results = new List<Level>();
        foreach (int players in levels) results.Add(RunLevel(players, rates, warmupSeconds, measureSeconds));

        PrintSummary(results, measureSeconds);
        PrintResultLines(results, measureSeconds, runId, rates);
        foreach (Level l in results) PrintDetail(l, measureSeconds);

        foreach (Level l in results)
        {
            Assert.Equal(0, l.Residual);               // attribution sums to the encoded size
            Assert.Equal(0, l.MentionsUnresolved);     // every mention's type was resolvable
        }
    }

    private static int EnvInt(string name, int fallback) =>
        int.TryParse(Environment.GetEnvironmentVariable(name), out int v) && v > 0 ? v : fallback;

    private static int[]? ParseLevels(string? s)
    {
        if (string.IsNullOrWhiteSpace(s)) return null;
        var list = new List<int>();
        foreach (string part in s.Split(',', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries))
        {
            if (int.TryParse(part, out int v) && v > 0) list.Add(v);
        }
        return list.Count == 0 ? null : list.ToArray();
    }

    private Level RunLevel(int players, SimulationRates rates, int warmupSeconds, int measureSeconds)
    {
        using var rig = new Rig(players);
        var lvl = new Level
        {
            Players = players,
            PayloadBytes = new long[players],
            FramedBytes = new long[players],
            Snapshots = new long[players],
            AoiSum = new long[players],
        };

        int ticksPerSecond = rates.CriticalHz;
        int warmupTicks = warmupSeconds * ticksPerSecond;
        int measureTicks = measureSeconds * ticksPerSecond;

        // Warm-up: the enemy population and every encoder reach steady state. Staged jobs are
        // drained (so the delta state advances exactly as in production) but not counted.
        for (int t = 0; t < warmupTicks; t++) Step(rig, t, lvl, count: false);

        // Cumulative shed counters are differenced against this baseline.
        long shed0 = 0, rem0 = 0, budgeted0 = 0, interval0 = 0;
        long coalesced0 = 0;
        foreach (Connection c in rig.Conns)
        {
            shed0 += c.DeltaState.EntitiesShed;
            rem0 += c.DeltaState.RemovalsDeferred;
            budgeted0 += c.DeltaState.BudgetedSnapshots;
            interval0 += c.DeltaState.EntitiesDeferredByInterval;
            coalesced0 += c.SnapshotsCoalesced;
        }

        for (int t = 0; t < measureTicks; t++)
        {
            lvl.Bucket = Math.Min(t / (5 * ticksPerSecond), lvl.BucketPayload.Length - 1);
            Step(rig, warmupTicks + t, lvl, count: true);
        }

        foreach (Connection c in rig.Conns)
        {
            lvl.Shed += c.DeltaState.EntitiesShed;
            lvl.RemovalsDeferred += c.DeltaState.RemovalsDeferred;
            lvl.BudgetedSnapshots += c.DeltaState.BudgetedSnapshots;
            lvl.DeferredByInterval += c.DeltaState.EntitiesDeferredByInterval;
            lvl.Coalesced += c.SnapshotsCoalesced;
            lvl.MaxShedAge = Math.Max(lvl.MaxShedAge, c.DeltaState.MaxShedAge);
            lvl.ServerMaxUpdateGapTicks = Math.Max(lvl.ServerMaxUpdateGapTicks, c.DeltaState.MaxUpdateGap);
        }
        lvl.Shed -= shed0;
        lvl.RemovalsDeferred -= rem0;
        lvl.BudgetedSnapshots -= budgeted0;
        lvl.DeferredByInterval -= interval0;
        lvl.Coalesced -= coalesced0;
        lvl.Entities = rig.World.EntityCount;
        lvl.MeanEnemies = rig.Phase.AliveCount;
        lvl.AttacksDecided = rig.Phase.Attacks.Decided;
        lvl.AttacksThrottled = rig.Phase.Attacks.Throttled;
        double sumX = 0;
        rig.World.ReadAll(reader =>
        {
            for (int i = 0; i < rig.Ids.Length; i++)
            {
                reader.TryGetSnapshotAnchor(rig.Ids[i], out var anchor, out _);
                sumX += anchor.X;
            }
        });
        lvl.MeanPlayerX = sumX / rig.Ids.Length;
        return lvl;
    }

    /// <summary>One base tick: client inputs on world ticks, the real tick, then the write-task drain.</summary>
    private static void Step(Rig rig, int tickIndex, Level lvl, bool count)
    {
        // Inputs at the loadtest's fixed 15 Hz whatever the world rate (a generator property).
        if (tickIndex % (rig.Rates.CriticalHz / InputHz) == 0) rig.PushInputs();
        rig.Loop.TickOnce();

        for (int i = 0; i < rig.Conns.Length; i++)
        {
            Connection conn = rig.Conns[i];
            if (!conn.TakePendingSnapshot(out var buffer, out int n, out ulong tick, out ulong ackTick,
                    out int keyframeInterval, out var anchor, out var events, out int eventCount,
                    out int observerKey, out var v3, out ulong ackAppliedTick))
            {
                continue;
            }

            SnapshotMessage msg = conn.DeltaState.Encode(
                tick, ackTick, buffer.AsSpan(0, n), keyframeInterval,
                intern: true, observer: anchor,
                events: events.AsSpan(0, eventCount), observerKey: observerKey,
                v3: v3, ackAppliedTick: ackAppliedTick);

            ReadOnlyMemory<byte> frame = rig.Writers[i].WriteFrame((byte)WireMsgType.Snapshot, msg);

            rig.Gaps[i].Observe(tick, msg, buffer, n, count ? lvl : null);

            if (!count)
            {
                TrackHandleTypes(rig.HandleTypes[i], msg);
                continue;
            }

            lvl.MeasuredWorldTicks++;
            int payload = msg.CalculateSize();
            lvl.BucketPayload[lvl.Bucket] += payload;
            lvl.BucketAoi[lvl.Bucket] += n;
            lvl.BucketSnapshots[lvl.Bucket]++;
            lvl.PayloadBytes[i] += payload;
            lvl.FramedBytes[i] += frame.Length;
            lvl.Snapshots[i]++;
            lvl.AoiSum[i] += n;
            if (payload > lvl.PayloadMax) lvl.PayloadMax = payload;
            if (n > lvl.AoiMax) lvl.AoiMax = n;
            lvl.AoiSamples++;
            for (int k = 0; k < n; k++)
            {
                if (string.Equals(buffer[k].Type, EntityTypes.Player, StringComparison.Ordinal)) lvl.AoiPlayersSum++;
                else if (string.Equals(buffer[k].Type, EntityTypes.Mob, StringComparison.Ordinal)) lvl.AoiEnemiesSum++;
            }
            if (msg.Full) { lvl.Keyframes++; lvl.KeyframePayload += payload; }

            Attribute(rig.HandleTypes[i], msg, payload, lvl);
        }
    }

    private static void TrackHandleTypes(Dictionary<uint, WireEntityType> table, SnapshotMessage msg)
    {
        if (msg.Full) table.Clear();
        for (int k = 0; k < msg.Entities.Count; k++)
        {
            EntitySnapshot e = msg.Entities[k];
            if (e.Handle != 0 && e.Type != WireEntityType.Unspecified) table[e.Handle] = e.Type;
        }
    }

    /// <summary>Attribute one snapshot's payload to fields and count mentions by type.</summary>
    private static void Attribute(Dictionary<uint, WireEntityType> table, SnapshotMessage msg, int payload, Level lvl)
    {
        long[] acc = lvl.Field;
        long attributed = 0;

        // Message header.
        int header = 0;
        if (msg.Tick != 0) header += Tag(1) + CodedOutputStream.ComputeUInt64Size(msg.Tick);
        if (msg.AckTick != 0) header += Tag(2) + CodedOutputStream.ComputeUInt64Size(msg.AckTick);
        if (msg.Full) header += Tag(3) + 1;
        if (msg.AckAppliedTick != 0) header += Tag(7) + CodedOutputStream.ComputeUInt64Size(msg.AckAppliedTick);
        acc[(int)F.MessageHeader] += header;
        attributed += header;

        if (msg.Full) table.Clear();
        for (int k = 0; k < msg.Entities.Count; k++)
        {
            EntitySnapshot e = msg.Entities[k];
            int inner = AttributeEntity(e, acc);
            int wrapper = Tag(4) + CodedOutputStream.ComputeLengthSize(inner);
            acc[(int)F.EntityWrapper] += wrapper;
            attributed += wrapper + inner;

            // Resolve the mention's type: the type is on introductions and keyframes, and a
            // partial entity names a handle already bound earlier.
            WireEntityType type;
            if (e.Type != WireEntityType.Unspecified)
            {
                type = e.Type;
                if (e.Handle != 0) table[e.Handle] = type;
            }
            else if (e.Handle != 0 && table.TryGetValue(e.Handle, out type)) { }
            else { lvl.MentionsUnresolved++; continue; }

            MentionCounts? mc = type == WireEntityType.Player ? lvl.Player
                              : type == WireEntityType.Mob ? lvl.Enemy
                              : null;
            if (mc == null) { lvl.MentionsOther++; continue; }

            mc.Total++;
            bool partial = e.ChangedFields != 0;
            bool facing = e.FacingBrad != 0;
            if (partial)
            {
                mc.Partial++;
                // Only x and/or y changed: the mask names no other field.
                if ((e.ChangedFields & ~(SnapshotFieldBits.X | SnapshotFieldBits.Y)) == 0) mc.PartialXyOnly++;
                if ((e.ChangedFields & SnapshotFieldBits.FacingBrad) != 0) mc.PartialWithFacing++;
            }
            else
            {
                mc.Full++;
            }
            if (facing) mc.WithFacing++;
        }

        for (int k = 0; k < msg.Removed.Count; k++)
        {
            int r = Tag(5) + CodedOutputStream.ComputeStringSize(msg.Removed[k]);
            acc[(int)F.RemovedList] += r;
            attributed += r;
        }

        for (int k = 0; k < msg.Events.Count; k++)
        {
            int n = msg.Events[k].CalculateSize();
            int ev = Tag(6) + CodedOutputStream.ComputeLengthSize(n) + n;
            acc[(int)F.Events] += ev;
            attributed += ev;
        }

        lvl.Residual += attributed - payload;
    }

    // ── Reporting ───────────────────────────────────────────────────────────────────────

    private static double Pct(long[] sortedAscending, double p)
    {
        if (sortedAscending.Length == 0) return 0;
        int idx = (int)Math.Round(p * (sortedAscending.Length - 1));
        return sortedAscending[idx];
    }

    private static string K(double v) => v.ToString("F1", CultureInfo.InvariantCulture);

    private void PrintSummary(List<Level> levels, int seconds)
    {
        _out.WriteLine("== Per-client downstream (KiB/s = bytes/s / 1024; mean, p50, max across clients) ==");
        _out.WriteLine($"{"players",8} {"payload mean",13} {"p50",8} {"max",8} {"framed mean",12} {"sealed est.",12} {"D1 measured",12} {"gap vs D1",10}");
        foreach (Level l in levels)
        {
            long[] payload = l.PayloadBytes.Select(b => b).OrderBy(b => b).ToArray();
            long[] framed = l.FramedBytes.Select(b => b).OrderBy(b => b).ToArray();
            double payloadMean = payload.Average() / seconds / 1024.0;
            double framedMean = framed.Average() / seconds / 1024.0;
            double sealedMean = (l.FramedBytes.Average() + SealedOverheadPerFrame * l.Snapshots.Average()) / seconds / 1024.0;
            string d1 = D1KiBps.TryGetValue(l.Players, out double v) ? K(v) : "n/a";
            string gap = D1KiBps.TryGetValue(l.Players, out v) ? $"{(sealedMean / v - 1) * 100:+0.0;-0.0}%" : "n/a";
            _out.WriteLine($"{l.Players,8} {K(payloadMean),13} {K(Pct(payload, 0.5) / seconds / 1024.0),8} {K(payload[^1] / (double)seconds / 1024.0),8} " +
                           $"{K(framedMean),12} {K(sealedMean),12} {d1,12} {gap,10}");
        }
        _out.WriteLine("(payload = SnapshotMessage bytes; framed = + 4B length prefix + Envelope; sealed est. = framed + " +
                       $"{SealedOverheadPerFrame} B per frame, an ESTIMATE from SEALED-FRAMING.md section 2; D1 = loadtest rx column, sealed frames)");
        _out.WriteLine("");
    }

    private static double GapMs(long ticks, SimulationRates rates) => ticks * 1000.0 / rates.BaseHz;

    private static long GapPercentileTicks(Level l, double p)
    {
        if (l.GapSamples == 0) return 0;
        long target = (long)Math.Ceiling(p * l.GapSamples), seen = 0;
        for (int g = 0; g < l.GapHist.Length; g++)
        {
            seen += l.GapHist[g];
            if (seen >= target) return g;
        }
        return l.GapHist.Length - 1;
    }

    /// <summary>
    /// One machine-readable line per level (<c>BWRESULT|...</c>), parsed by the record's tables.
    /// Fields: run|arm|movement|players|sealedKiBps|payloadKiBps|snapsPerClientS|aoiMean|shedPerClientS|
    /// shedPct|maxShedAge|keyframeSharePct|gapP99ms|gapMaxms|gapSamples|serverMaxGapMs|attacksDecided.
    /// </summary>
    private void PrintResultLines(List<Level> levels, int seconds, string runId, SimulationRates rates)
    {
        _out.WriteLine("== Machine-readable (BWRESULT|run|arm|movement|players|sealedKiBps|payloadKiBps|snapsPerClientS|aoiMean|" +
                       "shedPerClientS|shedPct|maxShedAge|kfSharePct|gapP99ms|gapMaxMs|gapSamples|serverMaxGapMs|attacksDecided) ==");
        foreach (Level l in levels)
        {
            long snapshots = l.Snapshots.Sum();
            double payload = l.PayloadBytes.Average() / seconds / 1024.0;
            double sealed_ = (l.FramedBytes.Average() + SealedOverheadPerFrame * l.Snapshots.Average()) / seconds / 1024.0;
            double aoi = l.AoiSum.Sum() / (double)Math.Max(snapshots, 1);
            double shedPerClientS = l.Shed / (double)l.Players / seconds;
            double shedPct = 100.0 * l.Shed / Math.Max(l.AoiSum.Sum(), 1);
            double kf = 100.0 * l.KeyframePayload / Math.Max(l.PayloadBytes.Sum(), 1);
            _out.WriteLine(string.Join("|", "BWRESULT", runId, CurrentArm.Name, Rig.Movement, l.Players,
                K(sealed_), K(payload), (snapshots / (double)l.Players / seconds).ToString("F2", CultureInfo.InvariantCulture),
                K(aoi), K(shedPerClientS), shedPct.ToString("F2", CultureInfo.InvariantCulture), l.MaxShedAge, K(kf),
                K(GapMs(GapPercentileTicks(l, 0.99), rates)), K(GapMs(l.GapMaxTicks, rates)), l.GapSamples,
                K(GapMs(l.ServerMaxUpdateGapTicks, rates)), l.AttacksDecided));
        }
        _out.WriteLine("(gap = per-entity wait of a changed entity, simulated ms, windowed; serverMaxGap = SnapshotDeltaState.MaxUpdateGap, " +
                       "a high-water since join that includes the warm-up and the join keyframe; maxShedAge likewise)");
        _out.WriteLine("");
    }

    private void PrintDetail(Level l, int seconds)
    {
        long snapshots = l.Snapshots.Sum();
        double perClientSnaps = snapshots / (double)l.Players / seconds;
        var sb = new StringBuilder();
        sb.AppendLine($"world check: mean player x at end {l.MeanPlayerX:F0} (movement {Rig.Movement}; cluster walks +X from the origin), " +
                      $"enemy attacks decided {l.AttacksDecided} / throttled {l.AttacksThrottled} over the whole run " +
                      "(D1 server-wide: 220/408/814/1944 at 25/50/100/200)");
        sb.AppendLine($"-- {l.Players} players -- world entities at end {l.Entities} (enemies {l.MeanEnemies:F0}), " +
                      $"snapshots/client/s {perClientSnaps:F2}, coalesced {l.Coalesced}");

        long[] aoiPerClient = l.AoiSum.Zip(l.Snapshots, (a, s) => s == 0 ? 0 : a / s).OrderBy(x => x).ToArray();
        sb.AppendLine($"AOI population: mean {l.AoiSum.Sum() / (double)Math.Max(snapshots, 1):F1}, max {l.AoiMax}, " +
                      $"per-client mean min/p50/max {aoiPerClient[0]}/{Pct(aoiPerClient, 0.5):F0}/{aoiPerClient[^1]}; " +
                      $"mean players {l.AoiPlayersSum / (double)Math.Max(l.AoiSamples, 1):F1}, mean enemies {l.AoiEnemiesSum / (double)Math.Max(l.AoiSamples, 1):F1}");
        long[] snap = l.PayloadBytes.Zip(l.Snapshots, (b, s) => s == 0 ? 0 : b / s).OrderBy(x => x).ToArray();
        var series = new StringBuilder();
        for (int b = 0; b * 5 < seconds && b < l.BucketPayload.Length; b++)
        {
            long bs = l.BucketSnapshots[b];
            if (bs == 0) continue;
            double secs = Math.Min(5, seconds - b * 5);
            series.Append($" {b * 5}s:{l.BucketPayload[b] / (double)l.Players / secs / 1024.0:F1}K/{l.BucketAoi[b] / (double)bs:F0}");
        }
        sb.AppendLine($"payload KiB/s per client and mean AOI by 5 s window of the measured period (start:KiB/s/AOI):{series}");
        sb.AppendLine($"payload per snapshot: mean {l.PayloadBytes.Sum() / (double)Math.Max(snapshots, 1):F0} B, max {l.PayloadMax} B " +
                      $"(cap {MaxSnapshotBytes}); keyframes {l.Keyframes} ({100.0 * l.Keyframes / Math.Max(snapshots, 1):F1}% of snapshots, " +
                      $"{100.0 * l.KeyframePayload / Math.Max(l.PayloadBytes.Sum(), 1):F1}% of payload bytes)");
        sb.AppendLine($"frame overhead per snapshot (length prefix + envelope): " +
                      $"{(l.FramedBytes.Sum() - l.PayloadBytes.Sum()) / (double)Math.Max(snapshots, 1):F1} B");
        sb.AppendLine($"shed (measured window): entities_shed {l.Shed} ({l.Shed / (double)l.Players / seconds:F2}/client/s, " +
                      $"{100.0 * l.Shed / Math.Max(l.AoiSum.Sum(), 1):F2}% of gathered AOI entries), removals_deferred {l.RemovalsDeferred}, " +
                      $"budgeted_snapshots {l.BudgetedSnapshots}, deferred_by_interval {l.DeferredByInterval}, max_shed_age {l.MaxShedAge}");

        sb.AppendLine("entity mentions per snapshot (measured window):");
        AppendMentions(sb, "player", l.Player, snapshots);
        AppendMentions(sb, "enemy ", l.Enemy, snapshots);
        sb.AppendLine($"  other-type mentions {l.MentionsOther}, unresolved {l.MentionsUnresolved}");

        long payloadTotal = l.PayloadBytes.Sum();
        sb.AppendLine($"payload byte attribution (all clients, measured window; total {payloadTotal} B, residual {l.Residual}):");
        sb.AppendLine($"  {"field",-44}{"bytes",14}{"% of payload",14}{"B/client/s",12}");
        var order = Enumerable.Range(0, (int)F.Count).OrderByDescending(i => l.Field[i]).ToList();
        foreach (int i in order)
        {
            if (l.Field[i] == 0) continue;
            sb.AppendLine($"  {FieldNames[i],-44}{l.Field[i],14}{100.0 * l.Field[i] / Math.Max(payloadTotal, 1),13:F1}%{l.Field[i] / (double)l.Players / seconds,12:F0}");
        }
        _out.WriteLine(sb.ToString());
    }

    private static void AppendMentions(StringBuilder sb, string name, MentionCounts m, long snapshots)
    {
        double per = Math.Max(snapshots, 1);
        sb.AppendLine($"  {name}: {m.Total / per:F1}/snapshot; full {m.Full / per:F1}, partial {m.Partial / per:F1} " +
                      $"(x/y only {m.PartialXyOnly / per:F1}, with facing_brad {m.PartialWithFacing / per:F1}); " +
                      $"carrying facing_brad (any mention) {m.WithFacing / per:F1}");
    }
}
