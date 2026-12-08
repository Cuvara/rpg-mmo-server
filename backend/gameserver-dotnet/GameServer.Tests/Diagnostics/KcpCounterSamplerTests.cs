using System.Diagnostics;
using GameServer.Diagnostics;
using GameServer.Net;
using GameServer.Net.Transport;
using GameServer.Observability;
using GameServer.Tests.Infrastructure;
using Microsoft.Extensions.Logging.Abstractions;
using Xunit.Abstractions;

namespace GameServer.Tests.Diagnostics;

/// <summary>
/// The always-on 1 Hz KCP counter sampler (#473): how one sample folds the live sessions, what
/// it publishes before the first sample, the per-connection rows it writes when the trace is on,
/// and that a steady-state sample allocates nothing.
/// </summary>
public class KcpCounterSamplerTests(ITestOutputHelper output)
{
    /// <summary>A transport whose KCP counters the test sets directly.</summary>
    internal sealed class FakeKcpTransport(KcpSessionCounters counters) : ITransportConnection, IKcpCountersSource
    {
        public KcpSessionCounters Counters = counters;
        public Stream Stream { get; } = Stream.Null;
        public string RemoteEndPoint => "fake-kcp";
        public KcpSessionCounters ReadKcpCounters() => Counters;
        public void Close() { }
        public void Dispose() { }
    }

    /// <summary>A transport that is not KCP: its connection reports <see cref="KcpSessionCounters.Unavailable"/>.</summary>
    private sealed class NonKcpTransport : ITransportConnection
    {
        public Stream Stream { get; } = Stream.Null;
        public string RemoteEndPoint => "not-kcp";
        public void Close() { }
        public void Dispose() { }
    }

    internal static KcpSessionCounters Counters(int sndQueue, int sndBuf, int unacked, int rto, int srtt, int rmtWnd,
        long fast = 0, long timeout = 0) =>
        new(sndQueue + sndBuf, 256, rmtWnd, fast + timeout, rto, sndQueue, sndBuf, unacked, fast, timeout, srtt,
            10_000, 9_000, 8_000);

    internal static Connection Add(ConnectionManager manager, string userId, ITransportConnection transport)
    {
        var conn = new Connection(userId, transport, NullLogger.Instance, WireEncoding.Proto);
        manager.Add(conn);
        return conn;
    }

    [Fact]
    public void BeforeTheFirstSample_EverythingIsEmpty_AndTheWindowMinimumIsMinusOne()
    {
        using var sampler = new KcpCounterSampler(new ConnectionManager(), trace: null);
        var agg = sampler.ReadAggregates(out long ts);
        Assert.Equal(0, ts);
        Assert.Equal(KcpSampleAggregates.Empty, agg);
        Assert.Equal(-1, agg.RemoteWindowMin);
        Assert.Empty(sampler.CopyLatest(out _, out _));
        Assert.Equal(-1, KcpCounterSampler.AgeMs(ts, Stopwatch.GetTimestamp()));
    }

    [Fact]
    public void OneSample_FoldsTheWorstSessionOnEachAxis_AndSkipsNonKcpConnections()
    {
        var manager = new ConnectionManager();
        var a = Add(manager, "a", new FakeKcpTransport(Counters(sndQueue: 0, sndBuf: 4, unacked: 3, rto: 200, srtt: 10, rmtWnd: 128)));
        var b = Add(manager, "b", new FakeKcpTransport(Counters(sndQueue: 9, sndBuf: 2, unacked: 1, rto: 600, srtt: 30, rmtWnd: 64)));
        // srtt 0 (no ACK measured yet): counts for the maxima, not for the average.
        Add(manager, "c", new FakeKcpTransport(Counters(sndQueue: 1, sndBuf: 1, unacked: 7, rto: 100, srtt: 0, rmtWnd: 256)));
        Add(manager, "d", new NonKcpTransport());

        using var sampler = new KcpCounterSampler(manager, trace: null);
        long now = Stopwatch.GetTimestamp();
        sampler.SampleNow(now);

        var agg = sampler.ReadAggregates(out long ts);
        Assert.Equal(now, ts);
        Assert.Equal(3, agg.Sessions);
        Assert.Equal(9, agg.SndQueueMax);
        Assert.Equal(4, agg.SndBufMax);
        Assert.Equal(7, agg.UnackedMax);
        Assert.Equal(600, agg.RtoMaxMs);
        Assert.Equal(30, agg.SrttMaxMs);
        Assert.Equal(20.0, agg.SrttAvgMs);
        Assert.Equal(64, agg.RemoteWindowMin);

        var conns = sampler.CopyLatest(out var same, out long ts2);
        Assert.Equal(agg, same);
        Assert.Equal(now, ts2);
        Assert.Equal(3, conns.Length);
        Assert.DoesNotContain(conns, c => c.UserId == "d");
        var sa = Assert.Single(conns, c => c.UserId == "a");
        Assert.Equal(a.ConnectionId, sa.ConnId);
        Assert.Equal(4, sa.Counters.SndBuf);
        Assert.Equal(b.ConnectionId, Assert.Single(conns, c => c.UserId == "b").ConnId);
        Assert.Equal(1, sampler.SamplesTaken);

        // The next sample replaces the published one; a closed and removed connection is gone.
        manager.Remove("b");
        sampler.SampleNow(now + 1);
        agg = sampler.ReadAggregates(out _);
        Assert.Equal(2, agg.Sessions);
        Assert.Equal(1, agg.SndQueueMax);
        Assert.Equal(10.0, agg.SrttAvgMs);
        Assert.Equal(128, agg.RemoteWindowMin);
    }

    [Fact]
    public void NoKcpSession_PublishesAnEmptySample()
    {
        var manager = new ConnectionManager();
        Add(manager, "x", new NonKcpTransport());
        using var sampler = new KcpCounterSampler(manager, trace: null);
        sampler.SampleNow(Stopwatch.GetTimestamp());
        var agg = sampler.ReadAggregates(out long ts);
        Assert.NotEqual(0, ts);
        Assert.Equal(0, agg.Sessions);
        Assert.Equal(-1, agg.RemoteWindowMin);
        Assert.Equal(0.0, agg.SrttAvgMs);
    }

    [Fact]
    public void WithTheTraceOn_EachSampleWritesOneRowPerLiveKcpConnection()
    {
        var manager = new ConnectionManager();
        var a = Add(manager, "a", new FakeKcpTransport(Counters(0, 4, 3, 200, 10, 128, fast: 2, timeout: 1)));
        Add(manager, "b", new FakeKcpTransport(Counters(9, 2, 1, 600, 30, 64)));
        Add(manager, "n", new NonKcpTransport());
        var sw = new StringWriter();
        using var trace = new KcpSampleTrace(sw, capacity: 64, startFlusher: false);
        using var sampler = new KcpCounterSampler(manager, trace);

        long t1 = Stopwatch.GetTimestamp();
        sampler.SampleNow(t1);
        sampler.SampleNow(t1 + Stopwatch.Frequency);
        trace.FlushPending();

        string[] lines = sw.ToString().Split('\n', StringSplitOptions.RemoveEmptyEntries);
        Assert.Equal(KcpSampleTrace.Header, lines[0]);
        Assert.Equal(1 + 2 * 2, lines.Length);
        string rowA = Assert.Single(lines.Skip(1).Take(2), l => l.Split(',')[2] == "a");
        Assert.Equal(
            $"{ProcessClock.ToMicroseconds(t1)},{a.ConnectionId},a,4,0,4,3,256,128,200,10,2,1,10000,9000,8000",
            rowA);
        Assert.Equal(4, trace.RowsWritten);
    }

    [Fact]
    public void TheBackgroundThread_SamplesAboutOncePerSecond_AndStopsOnDispose()
    {
        var manager = new ConnectionManager();
        Add(manager, "a", new FakeKcpTransport(Counters(1, 1, 1, 100, 5, 128)));
        var sampler = new KcpCounterSampler(manager, trace: null);
        sampler.Start();
        var sw = Stopwatch.StartNew();
        while (sampler.SamplesTaken == 0 && sw.Elapsed < TimeSpan.FromSeconds(10)) Thread.Sleep(20);
        Assert.True(sampler.SamplesTaken >= 1, "the sampler thread never sampled");
        Assert.True(sw.Elapsed >= TimeSpan.FromMilliseconds(KcpCounterSampler.IntervalMs / 2),
            $"first sample after {sw.Elapsed.TotalMilliseconds} ms, expected about {KcpCounterSampler.IntervalMs}");
        sampler.Dispose();
        long after = sampler.SamplesTaken;
        Thread.Sleep(KcpCounterSampler.IntervalMs + 200);
        Assert.Equal(after, sampler.SamplesTaken);
        Assert.Equal(0, sampler.Faults);
    }

    /// <summary>
    /// The per-second read path allocates nothing once its buffers fit the connection count:
    /// copy the connection list, read each session's counters, fold, record the trace rows and
    /// swap the published view. Trace on and off.
    /// </summary>
    [Theory]
    [InlineData(false)]
    [InlineData(true)]
    public void ASteadyStateSample_AllocatesNothing(bool traced)
    {
        var manager = new ConnectionManager();
        for (int i = 0; i < 40; i++)
            Add(manager, $"p{i}", new FakeKcpTransport(Counters(i % 3, i % 5, i % 4, 200 + i, 10 + i, 128 - i)));
        Add(manager, "n", new NonKcpTransport());
        var sw = new StringWriter();
        using var trace = new KcpSampleTrace(sw, capacity: 1 << 14, startFlusher: false);
        using var sampler = new KcpCounterSampler(manager, traced ? trace : null);

        long ts = Stopwatch.GetTimestamp();
        using var pressure = BackgroundGcPressure.Start();
        for (int trial = 0; trial < 20; trial++)
        {
            for (int i = 0; i < 20; i++) sampler.SampleNow(++ts);
            trace.FlushPending();

            long before = ThreadAllocation.Begin();
            for (int i = 0; i < 100; i++) sampler.SampleNow(++ts);
            // The scrape-side aggregate read is allocation-free too (gauges call it).
            for (int i = 0; i < 100; i++) _ = sampler.ReadAggregates(out _);
            long allocated = GC.GetAllocatedBytesForCurrentThread() - before;
            if (allocated != 0) output.WriteLine($"traced={traced} trial {trial}: {allocated} bytes");
            Assert.Equal(0L, allocated);
            trace.FlushPending();
        }

        Assert.Equal(40, sampler.LatestAggregates.Sessions);
        Assert.Equal(traced ? 20 * 120 * 40 : 0, trace.RowsWritten);
        Assert.Equal(0, trace.RowsDropped);
    }
}
