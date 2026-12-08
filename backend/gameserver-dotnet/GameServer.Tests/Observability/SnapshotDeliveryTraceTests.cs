using System.Diagnostics;
using System.Globalization;
using GameServer.Net.Transport;
using GameServer.Observability;
using GameServer.Tests.Infrastructure;
using GameServer.Tests.Net;
using Xunit.Abstractions;

namespace GameServer.Tests.Observability;

/// <summary>
/// The two KCP files written next to the snapshot trace (#473): <c>.delivery.csv</c>
/// (<see cref="SnapshotDeliveryTrace"/>) and <c>.kcp.csv</c> (<see cref="KcpSampleTrace"/>):
/// their pinned headers, their row format, and that the delivery sink a KCP session calls under
/// its lock allocates nothing.
/// </summary>
public class SnapshotDeliveryTraceTests(ITestOutputHelper output)
{
    private static string[] Lines(string text) => text.Split('\n', StringSplitOptions.RemoveEmptyEntries);

    [Fact]
    public void Headers_AreTheDocumentedColumnSets()
    {
        // Pinned literally: docs/METRICS.md and the soak analysis read these by name.
        Assert.Equal(
            "conn_id,user_id,world_tick,handed_us,first_sent_us,acked_us,stream_end_offset,bytes," +
            "retrans_fast_at_hand,retrans_timeout_at_hand,retrans_fast_at_ack,retrans_timeout_at_ack,outcome",
            SnapshotDeliveryTrace.Header);
        Assert.Equal(13, SnapshotDeliveryTrace.Header.Split(',').Length);

        Assert.Equal(
            "sample_us,conn_id,user_id,wait_snd,snd_queue,snd_buf,unacked,snd_wnd,rmt_wnd,rto_ms,srtt_ms," +
            "retrans_fast_total,retrans_timeout_total,bytes_queued,bytes_first_sent,bytes_acked",
            KcpSampleTrace.Header);
        Assert.Equal(16, KcpSampleTrace.Header.Split(',').Length);
    }

    [Fact]
    public void FilePaths_AreDerivedFromTheTracePath()
    {
        Assert.Equal("/tmp/t.csv.delivery.csv", SnapshotTrace.DeliveryPathFor("/tmp/t.csv"));
        Assert.Equal("/tmp/t.csv.kcp.csv", SnapshotTrace.KcpSamplePathFor("/tmp/t.csv"));
    }

    [Fact]
    public void DeliveryRows_CarryEveryField_MinusOneForMissingStamps_AndTheOutcomeLabel()
    {
        var sw = new StringWriter();
        var trace = new SnapshotDeliveryTrace(sw, capacity: 8, startFlusher: false);
        long t0 = Stopwatch.GetTimestamp();
        var sink = trace.CreateSink(42, "user,\"x\"");

        sink.OnDelivered(new KcpDeliveryRecord
        {
            WorldTick = 9, EndOffset = 1200, Bytes = 600, HandedTs = t0, FirstSentTs = t0, AckedTs = t0,
            FastRetransAtHand = 1, TimeoutRetransAtHand = 2, FastRetransAtAck = 3, TimeoutRetransAtAck = 4,
            Outcome = KcpDeliveryOutcome.Acked,
        });
        sink.OnDelivered(new KcpDeliveryRecord
        {
            WorldTick = 10, EndOffset = 1800, Bytes = -1, HandedTs = t0, FirstSentTs = 0, AckedTs = 0,
            Outcome = KcpDeliveryOutcome.Evicted,
        });
        sink.OnDelivered(new KcpDeliveryRecord { WorldTick = 11, HandedTs = t0, Outcome = KcpDeliveryOutcome.Closed });
        trace.FlushPending();

        string[] lines = Lines(sw.ToString());
        Assert.Equal(SnapshotDeliveryTrace.Header, lines[0]);
        Assert.Equal(4, lines.Length);
        long us = ProcessClock.ToMicroseconds(t0);
        Assert.Equal($"42,\"user,\"\"x\"\"\",9,{us},{us},{us},1200,600,1,2,3,4,acked", lines[1]);
        Assert.Equal($"42,\"user,\"\"x\"\"\",10,{us},-1,-1,1800,-1,0,0,0,0,evicted", lines[2]);
        Assert.EndsWith(",closed", lines[3]);
        Assert.Equal(3, trace.RowsWritten);
        Assert.Equal(0, trace.RowsDropped);
    }

    [Fact]
    public void KcpSampleRows_CarryEveryCounter()
    {
        var sw = new StringWriter();
        var trace = new KcpSampleTrace(sw, capacity: 4, startFlusher: false);
        long t0 = Stopwatch.GetTimestamp();
        var k = new KcpSessionCounters(5, 256, 128, 7, 300, 1, 2, 3, 4, 3, 25, 1000, 900, 800);
        trace.Record(new KcpSampleRow { SampleTs = t0, ConnId = 3, UserId = "p1", Counters = k });
        trace.FlushPending();

        string[] lines = Lines(sw.ToString());
        Assert.Equal(KcpSampleTrace.Header, lines[0]);
        Assert.Equal($"{ProcessClock.ToMicroseconds(t0)},3,p1,5,1,2,3,256,128,300,25,4,3,1000,900,800", lines[1]);
    }

    [Fact]
    public void AFullRing_DropsTheNewRowAndCounts()
    {
        var sw = new StringWriter();
        var trace = new SnapshotDeliveryTrace(sw, capacity: 2, startFlusher: false);
        var sink = trace.CreateSink(1, "u");
        for (int i = 0; i < 5; i++) sink.OnDelivered(new KcpDeliveryRecord { WorldTick = (ulong)i });
        Assert.Equal(3, trace.RowsDropped);
        trace.FlushPending();
        string[] lines = Lines(sw.ToString());
        Assert.Equal(3, lines.Length);
        Assert.StartsWith("1,u,0,", lines[1]);
        Assert.StartsWith("1,u,1,", lines[2]);
    }

    /// <summary>
    /// The sink runs under the KCP session lock on the receive, update and writer threads, so
    /// it must allocate nothing: driven through a real <see cref="KcpSession"/>'s tracking seams
    /// (track, stamp, emit to the sink, record into the ring), steady state allocates 0 bytes.
    /// </summary>
    [Fact]
    public void TheSinkRecordPath_AllocatesNothing()
    {
        using var pair = new KcpSessionPair();
        var sw = new StringWriter();
        using var trace = new SnapshotDeliveryTrace(sw, capacity: 4096, startFlusher: false);
        pair.Server.DeliverySink = trace.CreateSink(7, "p1");

        ulong tick = 0;
        long end = 0;
        void Round()
        {
            // One frame acknowledged on the spot (emitted from TrackDelivery), one frame that
            // waits in the ring and is stamped sent, then acknowledged, by the ARQ-step seam.
            tick++;
            end += 100;
            pair.Ts += 10;
            pair.Server.TrackDeliveryAt(tick, pair.Ts, end, firstSent: end, acked: end);
            tick++;
            end += 100;
            pair.Ts += 10;
            pair.Server.TrackDeliveryAt(tick, pair.Ts, end, firstSent: end - 100, acked: end - 100);
            pair.Ts += 10;
            pair.Server.StampDeliveriesAt(end, end - 100);
            pair.Ts += 10;
            pair.Server.StampDeliveriesAt(end, end);
        }

        using var pressure = BackgroundGcPressure.Start();
        for (int trial = 0; trial < 20; trial++)
        {
            for (int i = 0; i < 100; i++) Round();
            trace.FlushPending(); // outside the window: formatting is the flush thread's cost

            long before = ThreadAllocation.Begin();
            for (int i = 0; i < 200; i++) Round();
            long allocated = GC.GetAllocatedBytesForCurrentThread() - before;
            if (allocated != 0) output.WriteLine($"trial {trial}: {allocated} bytes");
            Assert.Equal(0L, allocated);
            trace.FlushPending();
        }

        Assert.Equal(0, pair.Server.DeliverySinkFaults);
        Assert.Equal(0, trace.RowsDropped);
        Assert.Equal(20 * 300 * 2, trace.RowsWritten);
        string[] lines = Lines(sw.ToString());
        Assert.All(lines.Skip(1), l => Assert.EndsWith(",acked", l));
        string[] first = lines[1].Split(',');
        Assert.Equal("7", first[0]);
        Assert.Equal("p1", first[1]);
        Assert.Equal("1", first[2]);
        Assert.Equal(100, long.Parse(first[6], CultureInfo.InvariantCulture));
    }
}
