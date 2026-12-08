using GameServer.Net.Transport;

namespace GameServer.Observability;

/// <summary>One live KCP connection's counters at one 1 Hz sample. Raw values.</summary>
public struct KcpSampleRow
{
    /// <summary>Stopwatch timestamp of the sample (one value for every row of the sample).</summary>
    public long SampleTs;

    /// <summary>Process-unique connection number (<c>Connection.ConnectionId</c>).</summary>
    public long ConnId;

    /// <summary>The connection's user id. A reference, never a copy.</summary>
    public string UserId;

    /// <summary>The session's counters at the sample.</summary>
    public KcpSessionCounters Counters;
}

/// <summary>
/// 1 Hz KCP session sample trace (<c>&lt;GAMESERVER_SNAPSHOT_TRACE&gt;.kcp.csv</c>, #473): one CSV
/// line per live KCP connection per second, written by
/// <see cref="GameServer.Diagnostics.KcpCounterSampler"/> when the snapshot trace is on. Shows
/// the send queue, window and retransmission state evolving over a soak, per connection.
/// </summary>
public sealed class KcpSampleTrace : CsvTraceWriter<KcpSampleRow>
{
    /// <summary>CSV header, the first line of every sample file.</summary>
    public const string Header =
        "sample_us,conn_id,user_id,wait_snd,snd_queue,snd_buf,unacked,snd_wnd,rmt_wnd,rto_ms,srtt_ms," +
        "retrans_fast_total,retrans_timeout_total,bytes_queued,bytes_first_sent,bytes_acked";

    /// <summary>Create (truncate) <paramref name="path"/>, write the header and start the flusher.</summary>
    public static KcpSampleTrace Open(string path, int capacity = DefaultCapacity) =>
        new(OpenFile(path), capacity, startFlusher: true, path);

    /// <summary>A trace over any writer; see <see cref="SnapshotTrace"/>'s test constructor.</summary>
    internal KcpSampleTrace(TextWriter writer, int capacity, bool startFlusher, string? path = null)
        : base(writer, Header, capacity, startFlusher, path, "kcp-sample-trace")
    {
    }

    /// <inheritdoc />
    protected override void WriteRow(TextWriter writer, char[] line, in KcpSampleRow row)
    {
        ref readonly KcpSessionCounters k = ref row.Counters;
        Span<char> b = line;
        int p = 0;
        Long(b, ref p, Us(row.SampleTs)); b[p++] = ',';
        Long(b, ref p, row.ConnId);
        b[p++] = ',';
        writer.Write(b[..p]);
        WriteCsvString(writer, row.UserId);

        p = 0;
        b[p++] = ',';
        Long(b, ref p, k.WaitSnd); b[p++] = ',';
        Long(b, ref p, k.SndQueue); b[p++] = ',';
        Long(b, ref p, k.SndBuf); b[p++] = ',';
        Long(b, ref p, k.Unacked); b[p++] = ',';
        Long(b, ref p, k.SendWindow); b[p++] = ',';
        Long(b, ref p, k.RemoteWindow); b[p++] = ',';
        Long(b, ref p, k.RtoMs); b[p++] = ',';
        Long(b, ref p, k.SrttMs); b[p++] = ',';
        Long(b, ref p, k.FastRetransmits); b[p++] = ',';
        Long(b, ref p, k.TimeoutRetransmits); b[p++] = ',';
        Long(b, ref p, k.BytesQueued); b[p++] = ',';
        Long(b, ref p, k.BytesFirstSent); b[p++] = ',';
        Long(b, ref p, k.BytesAcked);
        b[p++] = '\n';
        writer.Write(b[..p]);
    }
}
