using System.Diagnostics;
using GameServer.Net.Transport;

namespace GameServer.Observability;

/// <summary>
/// The process's monotonic origin, so every <c>*_us</c> figure the server writes is
/// "microseconds since this process started" on one clock.
/// </summary>
/// <remarks>
/// <para><see cref="Stopwatch"/>, never <c>DateTime.UtcNow</c>: this host's realtime clock
/// runs fast and has stepped backwards (#153).</para>
///
/// <para>The origin is captured on first touch of this class. <c>Program.cs</c> touches it on
/// its first line, so "process start" means the first statement of the entry point, a few
/// milliseconds after the runtime itself started. Every reader compares these values with each
/// other (differences), never with another process's clock.</para>
/// </remarks>
public static class ProcessClock
{
    /// <summary>Stopwatch timestamp of the process's first statement.</summary>
    public static readonly long Origin = Stopwatch.GetTimestamp();

    // Integer division where the frequency allows it (1 GHz on Linux, 10 MHz on Windows):
    // exact, and immune to the overflow a "ticks * 1e6 / frequency" form hits after ~2.5 h
    // at 1 GHz.
    private static readonly long s_ticksPerUs =
        Stopwatch.Frequency % 1_000_000 == 0 ? Stopwatch.Frequency / 1_000_000 : 0;

    private static readonly double s_usPerTick = 1_000_000.0 / Stopwatch.Frequency;

    /// <summary>Microseconds from <see cref="Origin"/> to <paramref name="timestamp"/>.</summary>
    public static long ToMicroseconds(long timestamp)
    {
        long d = timestamp - Origin;
        return s_ticksPerUs > 0 ? d / s_ticksPerUs : (long)(d * s_usPerTick);
    }

    /// <summary>Microseconds since <see cref="Origin"/>, now.</summary>
    public static long NowMicroseconds() => ToMicroseconds(Stopwatch.GetTimestamp());
}

/// <summary>
/// One sent snapshot on one connection, as the write task saw it. Raw Stopwatch timestamps;
/// conversion to microseconds happens on the flush thread. 0 means "not recorded" and is
/// written as -1.
/// </summary>
public struct SnapshotTraceRow
{
    /// <summary>Process-unique connection number (<c>Connection.ConnectionId</c>).</summary>
    public long ConnId;

    /// <summary>The connection's user id. A reference, never a copy.</summary>
    public string UserId;

    /// <summary>The tick the client sees in this snapshot (<c>SnapshotMessage.Tick</c>).</summary>
    public ulong WorldTick;

    /// <summary>When the tick thread began gathering this connection's view.</summary>
    public long GatherTs;

    /// <summary>When the gathered view was published and its marker enqueued.</summary>
    public long EnqueueTs;

    /// <summary>When the write task started writing the encoded frame to the transport.</summary>
    public long WriteStartTs;

    /// <summary>When the transport write (KCP send + flush) returned.</summary>
    public long WriteEndTs;

    /// <summary>Frame bytes, envelope and length prefix included.</summary>
    public int Bytes;

    /// <summary>Items already in the data lane when this snapshot's marker was enqueued.</summary>
    public int QueueDepth;

    /// <summary>Cumulative items the data lane dropped (DropOldest) on this connection.</summary>
    public long DroppedOldestTotal;

    /// <summary>KCP session counters read at write end; all -1 when the transport is not KCP.</summary>
    public KcpSessionCounters Kcp;
}

/// <summary>
/// Opt-in snapshot delivery trace (<c>GAMESERVER_SNAPSHOT_TRACE</c> = file path, #473): one CSV
/// line per (connection, sent snapshot). Splits a client-observed arrival gap into the part
/// the server spent (gather, queue, encode, KCP send) and the part the path spent.
/// </summary>
/// <remarks>
/// <para><b>The format is a contract</b> (C1, read by the rpg-factory testlab analyzer). The
/// columns are <see cref="Header"/>; change them only together with that analyzer.</para>
///
/// <para><b>Off the tick thread, bounded.</b> Rows are recorded by each connection's write
/// task into a fixed ring of structs under a short lock — no allocation per row — and a
/// dedicated background thread formats and flushes them every
/// <see cref="FlushIntervalMs"/>. A full ring drops the NEW row and counts it
/// (<see cref="RowsDropped"/>); it never blocks a writer and never grows.</para>
///
/// <para><b>Wire bytes are untouched</b>: the trace reads timestamps and counters around the
/// write and never sees the frame.</para>
/// </remarks>
public sealed class SnapshotTrace : CsvTraceWriter<SnapshotTraceRow>
{
    /// <summary>The environment variable naming the trace file. Unset or empty = off.</summary>
    public const string EnvVar = GameServer.ServerEnv.SnapshotTrace;

    /// <summary>CSV header, the first line of every trace file.</summary>
    public const string Header =
        "conn_id,user_id,world_tick,gather_us,enqueue_us,write_start_us,write_end_us,bytes," +
        "queue_depth,dropped_oldest_total,kcp_wait_snd,kcp_snd_wnd,kcp_rmt_wnd,kcp_retrans_total,kcp_rto_ms";

    /// <summary>
    /// The per-frame KCP delivery file written next to the trace (<c>&lt;path&gt;.delivery.csv</c>,
    /// <see cref="SnapshotDeliveryTrace"/>).
    /// </summary>
    public static string DeliveryPathFor(string tracePath) => tracePath + ".delivery.csv";

    /// <summary>
    /// The 1 Hz KCP session sample file written next to the trace (<c>&lt;path&gt;.kcp.csv</c>,
    /// <see cref="KcpSampleTrace"/>).
    /// </summary>
    public static string KcpSamplePathFor(string tracePath) => tracePath + ".kcp.csv";

    /// <summary>
    /// Create (truncate) <paramref name="path"/>, write the header and start the flusher.
    /// Throws when the file cannot be opened, so a bad path fails at startup rather than
    /// producing an empty trace nobody notices.
    /// </summary>
    public static SnapshotTrace Open(string path, int capacity = DefaultCapacity) =>
        new(OpenFile(path), capacity, startFlusher: true, path);

    /// <summary>A trace over any writer. <paramref name="startFlusher"/> false = flush only via
    /// <see cref="CsvTraceWriter{TRow}.FlushPending"/> and <see cref="CsvTraceWriter{TRow}.Dispose"/>
    /// (deterministic tests).</summary>
    internal SnapshotTrace(TextWriter writer, int capacity, bool startFlusher, string? path = null)
        : base(writer, Header, capacity, startFlusher, path, "snapshot-trace")
    {
    }

    /// <inheritdoc />
    protected override void WriteRow(TextWriter writer, char[] line, in SnapshotTraceRow r)
    {
        Span<char> b = line;
        int p = 0;
        Long(b, ref p, r.ConnId);
        b[p++] = ',';
        writer.Write(b[..p]);
        WriteCsvString(writer, r.UserId);

        p = 0;
        b[p++] = ',';
        ULong(b, ref p, r.WorldTick); b[p++] = ',';
        Long(b, ref p, Us(r.GatherTs)); b[p++] = ',';
        Long(b, ref p, Us(r.EnqueueTs)); b[p++] = ',';
        Long(b, ref p, Us(r.WriteStartTs)); b[p++] = ',';
        Long(b, ref p, Us(r.WriteEndTs)); b[p++] = ',';
        Long(b, ref p, r.Bytes); b[p++] = ',';
        Long(b, ref p, r.QueueDepth); b[p++] = ',';
        Long(b, ref p, r.DroppedOldestTotal); b[p++] = ',';
        Long(b, ref p, r.Kcp.WaitSnd); b[p++] = ',';
        Long(b, ref p, r.Kcp.SendWindow); b[p++] = ',';
        Long(b, ref p, r.Kcp.RemoteWindow); b[p++] = ',';
        Long(b, ref p, r.Kcp.RetransmittedSegments); b[p++] = ',';
        Long(b, ref p, r.Kcp.RtoMs);
        b[p++] = '\n';
        writer.Write(b[..p]);
    }
}
