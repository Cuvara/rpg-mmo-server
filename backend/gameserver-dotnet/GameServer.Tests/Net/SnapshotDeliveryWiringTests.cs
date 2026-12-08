using System.Diagnostics;
using System.Globalization;
using GameServer.Diagnostics;
using GameServer.Net;
using GameServer.Net.Transport;
using GameServer.Observability;
using GameServer.Tests.Infrastructure;
using GameServer.World;
using Microsoft.Extensions.Logging.Abstractions;
using Xunit.Abstractions;

namespace GameServer.Tests.Net;

/// <summary>
/// The #473 delivery trace wired end to end on a real in-process KCP pair: a
/// <see cref="Connection"/> with <see cref="Connection.DeliveryTrace"/> set tracks every snapshot
/// frame its write task sends, on both write branches (the pooled Protobuf frame and the
/// <c>EncodeFrame</c> path JSON takes), and each frame comes back as one
/// <c>.delivery.csv</c> row keyed by the world tick the client saw.
/// </summary>
public class SnapshotDeliveryWiringTests(ITestOutputHelper output)
{
    private const int DeliveryColumns = 13;

    private static string[] Lines(string text) => text.Split('\n', StringSplitOptions.RemoveEmptyEntries);

    [Theory]
    [InlineData(WireEncoding.Proto)] // pooled frame branch
    [InlineData(WireEncoding.Json)]  // EncodeFrame branch
    public async Task EverySentSnapshot_BecomesOneAckedDeliveryRow_KeyedByItsWorldTick(WireEncoding encoding)
    {
        using var pair = await KcpPair.CreateAsync();
        using var world = new EcsWorld();
        world.AddEntity(TestHelpers.CreatePlayer("traced", x: 0, y: 0));
        world.AddEntity(TestHelpers.CreatePlayer("other", x: 2, y: 2));

        var traceWriter = new StringWriter();
        var deliveryWriter = new StringWriter();
        using var trace = new SnapshotTrace(traceWriter, capacity: 256, startFlusher: false);
        using var delivery = new SnapshotDeliveryTrace(deliveryWriter, capacity: 256, startFlusher: false);
        var conn = new Connection("traced", pair.ServerSide, NullLogger.Instance, encoding)
        {
            SnapshotTrace = trace,
            DeliveryTrace = delivery,
            // Protobuf at the current protocol; JSON keeps the unversioned (version 2) shape.
            PeerProtocolVersion = encoding == WireEncoding.Proto ? 3u : 0u,
        };
        Assert.NotNull(((IKcpDeliveryTracking)pair.ServerSide).DeliverySink);

        Task writer = conn.WriteLoopAsync();
        var received = new List<ulong>();
        try
        {
            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(15));
            for (ulong tick = 4; tick <= 40; tick += 4)
            {
                world.ReadAll(reader => conn.GatherSnapshotView(reader, radius: 50f, tick: tick, keyframeInterval: 30));
                // Read each snapshot before gathering the next, so none is coalesced away.
                Envelope env = (await WireProtocol.DecodeAsync(pair.ClientStream, cts.Token))!;
                Assert.Equal((uint)RpgMmo.Wire.V1.MsgType.Snapshot, env.Type);
                received.Add(WireProtocol.GetPayload<RpgMmo.Wire.V1.SnapshotMessage>(env).Tick);
            }

            // The client acknowledges what it read; wait until every record left the session
            // ring as acked (Stopwatch deadline, never the wall clock: #153).
            var wait = Stopwatch.StartNew();
            while (delivery.RowsAccepted < received.Count && wait.Elapsed < TimeSpan.FromSeconds(10))
                await Task.Delay(10);
        }
        finally
        {
            conn.Close();
            await writer;
        }
        trace.FlushPending();
        delivery.FlushPending();

        string[] rows = Lines(deliveryWriter.ToString());
        string[] traceRows = Lines(traceWriter.ToString());
        foreach (string l in rows.Take(4)) output.WriteLine(l);
        Assert.Equal(SnapshotDeliveryTrace.Header, rows[0]);
        Assert.Equal(received.Count, rows.Length - 1);
        Assert.Equal(received.Count, traceRows.Length - 1);

        long prevEnd = -1;
        for (int i = 1; i < rows.Length; i++)
        {
            string[] f = rows[i].Split(',');
            Assert.Equal(DeliveryColumns, f.Length);
            long V(int j) => long.Parse(f[j], CultureInfo.InvariantCulture);

            Assert.Equal(conn.ConnectionId, V(0));
            Assert.Equal("traced", f[1]);
            Assert.Equal((long)received[i - 1], V(2));
            Assert.Equal("acked", f[12]);

            long handed = V(3), firstSent = V(4), acked = V(5);
            Assert.True(handed > 0 && firstSent > 0 && acked > 0, $"row {i}: a stamp is missing: {rows[i]}");
            // The write flushes inline, so the frame is normally on the wire a few microseconds
            // BEFORE the hand-over stamp taken right after it (first_sent <= handed is the
            // no-stall case). It can never be acknowledged before it was first sent.
            Assert.True(firstSent <= acked, $"row {i}: acked before first sent: {rows[i]}");

            long end = V(6), bytes = V(7);
            Assert.True(end > prevEnd, $"row {i}: stream_end_offset did not grow");
            if (i == 1) Assert.Equal(-1, bytes);
            else Assert.Equal(end - prevEnd, bytes);
            prevEnd = end;

            // Same frame in the snapshot trace: its write_end_us IS this file's handed_us,
            // the stamp taken inside the write mutex.
            string[] t = traceRows[i].Split(',');
            Assert.Equal(f[2], t[2]);
            Assert.Equal(f[3], t[6]);
            long frameBytes = long.Parse(t[7], CultureInfo.InvariantCulture);
            if (i > 1) Assert.True(bytes >= frameBytes, $"row {i}: {bytes} stream bytes < {frameBytes}-byte frame");
        }
        Assert.Equal(0, delivery.RowsDropped);
    }

    [Fact]
    public async Task TraceOff_AttachesNoSink_AndTracksNothing()
    {
        using var pair = await KcpPair.CreateAsync();
        var conn = new Connection("plain", pair.ServerSide, NullLogger.Instance, WireEncoding.Proto);
        Assert.Null(conn.DeliveryTrace);
        Assert.Null(((IKcpDeliveryTracking)pair.ServerSide).DeliverySink);

        using var delivery = new SnapshotDeliveryTrace(new StringWriter(), capacity: 4, startFlusher: false);
        conn.DeliveryTrace = delivery;
        Assert.NotNull(((IKcpDeliveryTracking)pair.ServerSide).DeliverySink);
        conn.DeliveryTrace = null;
        Assert.Null(((IKcpDeliveryTracking)pair.ServerSide).DeliverySink);
        conn.Close();
    }

    /// <summary>
    /// The sampler over a real session reads real counters (not the -1 of "unavailable"), and
    /// with the trace on writes them as one <c>.kcp.csv</c> row per connection.
    /// </summary>
    [Fact]
    public async Task TheSampler_ReadsARealSession()
    {
        using var pair = await KcpPair.CreateAsync();
        using var world = new EcsWorld();
        world.AddEntity(TestHelpers.CreatePlayer("sampled", x: 0, y: 0));
        var manager = new ConnectionManager();
        var conn = new Connection("sampled", pair.ServerSide, NullLogger.Instance, WireEncoding.Proto) { PeerProtocolVersion = 3 };
        manager.Add(conn);
        var sw = new StringWriter();
        using var kcpTrace = new KcpSampleTrace(sw, capacity: 4, startFlusher: false);
        using var sampler = new KcpCounterSampler(manager, kcpTrace);
        KcpConnectionSample[] samples;
        KcpSampleAggregates agg;
        Task writer = conn.WriteLoopAsync();
        try
        {
            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(15));
            world.ReadAll(reader => conn.GatherSnapshotView(reader, radius: 50f, tick: 4, keyframeInterval: 30));
            await WireProtocol.DecodeAsync(pair.ClientStream, cts.Token);
            sampler.SampleNow(Stopwatch.GetTimestamp());
            samples = sampler.CopyLatest(out agg, out _);
        }
        finally
        {
            conn.Close();
            await writer;
        }

        var s = Assert.Single(samples);
        Assert.Equal(conn.ConnectionId, s.ConnId);
        Assert.Equal(KcpTuning.SendWindow, s.Counters.SendWindow);
        Assert.True(s.Counters.BytesQueued > 0, "no bytes queued");
        Assert.True(s.Counters.BytesFirstSent > 0, "no bytes sent");
        Assert.True(s.Counters.SndQueue >= 0 && s.Counters.SrttMs >= 0);
        Assert.Equal(1, agg.Sessions);
        Assert.True(agg.RemoteWindowMin > 0);

        kcpTrace.FlushPending();
        string[] lines = Lines(sw.ToString());
        Assert.Equal(2, lines.Length);
        Assert.Equal(conn.ConnectionId.ToString(CultureInfo.InvariantCulture), lines[1].Split(',')[1]);
    }
}
