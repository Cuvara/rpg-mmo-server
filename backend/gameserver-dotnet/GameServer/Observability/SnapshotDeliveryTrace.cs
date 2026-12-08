using GameServer.Net.Transport;

namespace GameServer.Observability;

/// <summary>
/// One <see cref="KcpDeliveryRecord"/> that left a connection's KCP delivery ring, tagged with
/// the connection it belongs to. Raw values; conversion happens on the flush thread.
/// </summary>
public struct SnapshotDeliveryRow
{
    /// <summary>Process-unique connection number (<c>Connection.ConnectionId</c>).</summary>
    public long ConnId;

    /// <summary>The connection's user id. A reference, never a copy.</summary>
    public string UserId;

    /// <summary>The session's record of the frame.</summary>
    public KcpDeliveryRecord Record;
}

/// <summary>
/// Per-frame KCP delivery trace (<c>&lt;GAMESERVER_SNAPSHOT_TRACE&gt;.delivery.csv</c>, #473): one
/// CSV line per tracked snapshot frame per connection, written when the frame leaves the KCP
/// session's delivery ring (acknowledged, evicted or closed). Splits the server's send path
/// into hand-over to KCP, first transmission and cumulative acknowledgement.
/// </summary>
/// <remarks>
/// <para>On whenever the snapshot trace is on (same knob, no new one). Rows come from
/// <see cref="CreateSink"/> sinks, which the KCP session calls <b>under its session lock</b>:
/// <see cref="CsvTraceWriter{TRow}.Record"/> takes only this trace's short ring lock and never
/// blocks, allocates or throws, which is the contract <see cref="IKcpDeliverySink"/> asks for.</para>
///
/// <para><c>first_sent_us</c> can precede <c>handed_us</c> by microseconds: the KCP write
/// flushes inline, so the frame is usually on the wire before the writer stamps the hand-over.
/// <c>first_sent_us - handed_us</c> above zero is time the frame waited for the send window.
/// The same race can put <c>acked_us</c> a few microseconds before <c>handed_us</c> on a
/// loopback-fast ACK that the receive thread processes between the write and the stamp.</para>
/// </remarks>
public sealed class SnapshotDeliveryTrace : CsvTraceWriter<SnapshotDeliveryRow>
{
    /// <summary>CSV header, the first line of every delivery file.</summary>
    public const string Header =
        "conn_id,user_id,world_tick,handed_us,first_sent_us,acked_us,stream_end_offset,bytes," +
        "retrans_fast_at_hand,retrans_timeout_at_hand,retrans_fast_at_ack,retrans_timeout_at_ack,outcome";

    /// <summary>Create (truncate) <paramref name="path"/>, write the header and start the flusher.</summary>
    public static SnapshotDeliveryTrace Open(string path, int capacity = DefaultCapacity) =>
        new(OpenFile(path), capacity, startFlusher: true, path);

    /// <summary>A trace over any writer; see <see cref="SnapshotTrace"/>'s test constructor.</summary>
    internal SnapshotDeliveryTrace(TextWriter writer, int capacity, bool startFlusher, string? path = null)
        : base(writer, Header, capacity, startFlusher, path, "snapshot-delivery-trace")
    {
    }

    /// <summary>
    /// A sink for one connection's KCP session. Allocated once per connection when the trace is
    /// attached, never per frame.
    /// </summary>
    public IKcpDeliverySink CreateSink(long connId, string userId) => new ConnectionSink(this, connId, userId);

    /// <summary>The <c>outcome</c> column for <paramref name="outcome"/>.</summary>
    public static string OutcomeLabel(KcpDeliveryOutcome outcome) => outcome switch
    {
        KcpDeliveryOutcome.Acked => "acked",
        KcpDeliveryOutcome.Evicted => "evicted",
        KcpDeliveryOutcome.Closed => "closed",
        _ => "unknown",
    };

    /// <inheritdoc />
    protected override void WriteRow(TextWriter writer, char[] line, in SnapshotDeliveryRow row)
    {
        ref readonly KcpDeliveryRecord r = ref row.Record;
        Span<char> b = line;
        int p = 0;
        Long(b, ref p, row.ConnId);
        b[p++] = ',';
        writer.Write(b[..p]);
        WriteCsvString(writer, row.UserId);

        p = 0;
        b[p++] = ',';
        ULong(b, ref p, r.WorldTick); b[p++] = ',';
        Long(b, ref p, Us(r.HandedTs)); b[p++] = ',';
        Long(b, ref p, Us(r.FirstSentTs)); b[p++] = ',';
        Long(b, ref p, Us(r.AckedTs)); b[p++] = ',';
        Long(b, ref p, r.EndOffset); b[p++] = ',';
        Long(b, ref p, r.Bytes); b[p++] = ',';
        Long(b, ref p, r.FastRetransAtHand); b[p++] = ',';
        Long(b, ref p, r.TimeoutRetransAtHand); b[p++] = ',';
        Long(b, ref p, r.FastRetransAtAck); b[p++] = ',';
        Long(b, ref p, r.TimeoutRetransAtAck); b[p++] = ',';
        Text(b, ref p, OutcomeLabel(r.Outcome));
        b[p++] = '\n';
        writer.Write(b[..p]);
    }

    /// <summary>One connection's sink: tags each record with the connection and records it.</summary>
    private sealed class ConnectionSink(SnapshotDeliveryTrace trace, long connId, string userId) : IKcpDeliverySink
    {
        public void OnDelivered(in KcpDeliveryRecord record)
        {
            var row = new SnapshotDeliveryRow { ConnId = connId, UserId = userId, Record = record };
            trace.Record(in row);
        }
    }
}
