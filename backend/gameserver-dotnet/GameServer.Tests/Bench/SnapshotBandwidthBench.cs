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
/// label that is printed with the table.</para>
/// </summary>
public sealed class SnapshotBandwidthBench
{
    private readonly ITestOutputHelper _out;

    public SnapshotBandwidthBench(ITestOutputHelper output) => _out = output;

    private const string EnvVar = "BENCH_TICK";

    private const float AoiRadius = GameConstants.DefaultAoiRadius;
    private const int KeyframeInterval = GameConstants.DefaultKeyframeInterval;

    /// <summary>The stock <c>GAMESERVER_MAX_SNAPSHOT_BYTES</c>.</summary>
    private const int MaxSnapshotBytes = SnapshotDeltaState.DefaultMaxSnapshotBytes;

    /// <summary>The loadtest's player speed (<c>load/config.go</c>: 5 u/s).</summary>
    private const float PlayerSpeed = 5f;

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
        s.MaxSnapshotBytes = MaxSnapshotBytes;              // GAMESERVER_MAX_SNAPSHOT_BYTES
        s.ImportanceWeights = ReplicationImportance.Weights.Legacy; // GAMESERVER_IMPORTANCE_PROFILE=legacy
        s.AoiRadius = AoiRadius;                            // GAMESERVER_AOI_RADIUS=50
        s.Schedule = ReplicationSchedule.Off;               // GAMESERVER_REPLICATION_SCHEDULE off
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
    }

    private sealed class Rig : IDisposable
    {
        public readonly EcsWorld World = new();
        public readonly ConnectionManager Connections = new();
        public readonly TickEventBuffer Events = new();
        public readonly SimulationRates Rates = SimulationRates.Default;
        public readonly TickLoop Loop;
        public readonly EnemySpawner Phase;
        public readonly Connection[] Conns;
        public readonly SnapshotFrameWriter[] Writers;
        public readonly string[] Ids;
        public readonly ulong[] InputTick;
        public readonly Dictionary<uint, WireEntityType>[] HandleTypes;

        /// <summary>
        /// +1 for loadtest <c>-movement cluster</c> (the default and the D1 mix); 0 with
        /// <c>BENCH_BW_MOVEMENT=still</c>, the loadtest's <c>-movement still</c>, a diagnostic
        /// arm that keeps every enemy in contact with the players.
        /// </summary>
        public static readonly float MoveX =
            string.Equals(Environment.GetEnvironmentVariable("BENCH_BW_MOVEMENT"), "still", StringComparison.OrdinalIgnoreCase)
                ? 0f : 1f;

        public Rig(int players)
        {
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
            }
        }

        /// <summary>One cluster input per player: +X, no target — what the loadtest sends at 15 Hz.</summary>
        public void PushInputs()
        {
            for (int i = 0; i < Conns.Length; i++)
            {
                World.PushInput(Ids[i], new InputData(++InputTick[i], MoveX, 0f, null));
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

        SimulationRates rates = SimulationRates.Default;
        _out.WriteLine($"run id: {runId}, movement: {(Rig.MoveX == 0f ? "still (diagnostic)" : "cluster")}");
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
        // Inputs at 15 Hz = once per world interval, like the loadtest's ticker.
        if (tickIndex % rig.Rates.WorldEvery == 0) rig.PushInputs();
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

    private void PrintDetail(Level l, int seconds)
    {
        long snapshots = l.Snapshots.Sum();
        double perClientSnaps = snapshots / (double)l.Players / seconds;
        var sb = new StringBuilder();
        sb.AppendLine($"world check: mean player x at end {l.MeanPlayerX:F0} (walking +X from the origin), " +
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
