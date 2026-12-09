using System.Diagnostics;
using GameServer.Net;
using GameServer.Net.Transport;
using GameServer.Observability;
using Microsoft.Extensions.Logging;
using Microsoft.Extensions.Logging.Abstractions;

namespace GameServer.Diagnostics;

/// <summary>One live KCP connection's counters in a <see cref="KcpCounterSampler"/> sample.</summary>
public struct KcpConnectionSample
{
    /// <summary>Process-unique connection number (<c>Connection.ConnectionId</c>).</summary>
    public long ConnId;

    /// <summary>The connection's user id.</summary>
    public string UserId;

    /// <summary>The session's counters at the sample.</summary>
    public KcpSessionCounters Counters;
}

/// <summary>
/// One sample folded over every live KCP connection: the worst session on each axis. What the
/// <c>gameserver_kcp_*_max</c> / <c>_min</c> / <c>_avg</c> gauges publish.
/// </summary>
/// <param name="Sessions">Live KCP connections in the sample.</param>
/// <param name="SndQueueMax">Largest <c>snd_queue</c> (segments outside the send window, never sent).</param>
/// <param name="SndBufMax">Largest <c>snd_buf</c> (segments inside the window, not yet removed by <c>una</c>).</param>
/// <param name="UnackedMax">Largest count of sent segments waiting for an ACK.</param>
/// <param name="RtoMaxMs">Largest retransmission timeout, in milliseconds.</param>
/// <param name="SrttMaxMs">Largest smoothed RTT, in milliseconds.</param>
/// <param name="SrttAvgMs">Mean smoothed RTT over sessions that have measured one (srtt above 0); 0 when none has.</param>
/// <param name="RemoteWindowMin">Smallest receive window a peer advertises; -1 with no session.</param>
public readonly record struct KcpSampleAggregates(
    int Sessions, int SndQueueMax, int SndBufMax, int UnackedMax, int RtoMaxMs, int SrttMaxMs,
    double SrttAvgMs, int RemoteWindowMin)
{
    /// <summary>No session sampled: every maximum 0, the window minimum -1.</summary>
    public static KcpSampleAggregates Empty => new(0, 0, 0, 0, 0, 0, 0, -1);
}

/// <summary>
/// Reads every live connection's KCP session counters once a second, off the tick thread
/// (#473), and publishes the latest sample for <c>/status</c> and the <c>gameserver_kcp_*</c>
/// gauges. When the snapshot trace is on it also appends one <see cref="KcpSampleTrace"/> row
/// per connection per sample.
/// </summary>
/// <remarks>
/// <para><b>Who takes which lock.</b> Only this sampler's own thread reads KCP sessions (one
/// session lock at a time, once per second). Scrape threads read the published view under a
/// lock of this class that the sampler holds only for a reference swap, so a scrape never
/// waits on a KCP session and a slow scrape never stalls the ARQ.</para>
///
/// <para><b>Allocation.</b> The connection list and both sample buffers are preallocated and
/// grow only when the connection count does; a steady-state sample allocates nothing.</para>
///
/// <para><b>Double buffer.</b> The sampler fills the back buffer without any lock, then swaps
/// it with the front under <see cref="_viewLock"/>. Readers copy out of the front while holding
/// the same lock, so the buffer the sampler fills next can never be one a reader is still in.</para>
/// </remarks>
public sealed class KcpCounterSampler : IDisposable
{
    /// <summary>Sample cadence of the background thread.</summary>
    public const int IntervalMs = 1000;

    private const int InitialCapacity = 16;

    private sealed class View
    {
        public KcpConnectionSample[] Items = new KcpConnectionSample[InitialCapacity];
        public int Count;
        public long SampleTs;
        public KcpSampleAggregates Aggregates = KcpSampleAggregates.Empty;
    }

    private readonly ConnectionManager _connections;
    private readonly KcpSampleTrace? _trace;
    private readonly ILogger _logger;
    private readonly object _sampleLock = new();
    private readonly object _viewLock = new();
    private readonly object _lifecycleLock = new();
    private Connection[] _conns = new Connection[InitialCapacity];
    private View _front = new();
    private View _back = new();
    private long _samples;
    private long _faults;

    private readonly ManualResetEventSlim _stop = new(false);
    private Thread? _thread;
    private int _disposed;

    // Who disposes _stop: the last of Dispose and the sampler thread to let go of it. Each side
    // exchanges this to 1 once it is done with the event; the side that finds it already 1 is
    // second and disposes. So a thread still running after Dispose's join timeout keeps a live
    // event, and disposes it itself when it leaves Run.
    private int _stopReleased;
    private int _runExitedCleanly;

    /// <summary>A sampler over <paramref name="connections"/>; writes rows into <paramref name="trace"/> when non-null.</summary>
    public KcpCounterSampler(ConnectionManager connections, KcpSampleTrace? trace, ILogger? logger = null)
    {
        _connections = connections;
        _trace = trace;
        _logger = logger ?? NullLogger.Instance;
    }

    /// <summary>The trace the sampler writes into, or null when the trace is off.</summary>
    public KcpSampleTrace? Trace => _trace;

    /// <summary>Samples taken so far.</summary>
    public long SamplesTaken => Interlocked.Read(ref _samples);

    /// <summary>Samples that threw (the sampler keeps running). Diagnostics and tests.</summary>
    public long Faults => Interlocked.Read(ref _faults);

    /// <summary>
    /// How long <see cref="Dispose"/> waits for the sampler thread before it returns without it.
    /// 5 s by default; tests shorten it to force the timeout path.
    /// </summary>
    internal TimeSpan JoinTimeout { get; init; } = TimeSpan.FromSeconds(5);

    /// <summary>The background thread, or null before <see cref="Start"/>. Tests.</summary>
    internal Thread? SamplerThread
    {
        get { lock (_lifecycleLock) return _thread; }
    }

    /// <summary>True once the sampler thread has left its loop normally, without an exception. Tests.</summary>
    internal bool RunExitedCleanly => Volatile.Read(ref _runExitedCleanly) != 0;

    /// <summary>Start the 1 Hz background thread. Idempotent.</summary>
    public void Start()
    {
        lock (_lifecycleLock)
        {
            if (_thread != null || Volatile.Read(ref _disposed) != 0) return;
            _thread = new Thread(Run) { IsBackground = true, Name = "kcp-sampler" };
            _thread.Start();
        }
    }

    private void Run()
    {
        try
        {
            while (!_stop.Wait(IntervalMs))
            {
                try
                {
                    SampleNow(Stopwatch.GetTimestamp());
                }
                catch (Exception ex)
                {
                    // Never let a diagnostic kill its own thread; say so once.
                    if (Interlocked.Increment(ref _faults) == 1)
                        _logger.LogWarning(ex, "KCP counter sample failed; the sampler keeps running and counts further failures");
                }
            }
            Volatile.Write(ref _runExitedCleanly, 1);
        }
        finally
        {
            // Last one out disposes the stop signal (see _stopReleased).
            if (Interlocked.Exchange(ref _stopReleased, 1) != 0) _stop.Dispose();
        }
    }

    /// <summary>
    /// Take one sample now, stamped <paramref name="nowTs"/> (a Stopwatch timestamp), and publish
    /// it. The background thread calls this once per <see cref="IntervalMs"/>; tests call it
    /// directly. Allocation-free once the buffers fit the connection count.
    /// </summary>
    internal void SampleNow(long nowTs)
    {
        lock (_sampleLock)
        {
            int n = _connections.CopyTo(_conns);
            while (n > _conns.Length)
            {
                _conns = new Connection[Math.Max(n, _conns.Length * 2)];
                n = _connections.CopyTo(_conns);
            }

            var back = _back;
            if (back.Items.Length < n)
                back.Items = new KcpConnectionSample[Math.Max(n, back.Items.Length * 2)];

            var trace = _trace;
            int count = 0;
            int sndQueueMax = 0, sndBufMax = 0, unackedMax = 0, rtoMax = 0, srttMax = 0, rmtWndMin = -1;
            long srttSum = 0;
            int srttCount = 0;
            for (int i = 0; i < n; i++)
            {
                var conn = _conns[i];
                _conns[i] = null!; // do not keep a closed connection alive until the next sample
                KcpSessionCounters k = conn.ReadKcpCounters();
                if (k.WaitSnd < 0) continue; // not a KCP transport (a test double)

                ref var item = ref back.Items[count++];
                item.ConnId = conn.ConnectionId;
                item.UserId = conn.UserId;
                item.Counters = k;

                if (k.SndQueue > sndQueueMax) sndQueueMax = k.SndQueue;
                if (k.SndBuf > sndBufMax) sndBufMax = k.SndBuf;
                if (k.Unacked > unackedMax) unackedMax = k.Unacked;
                if (k.RtoMs > rtoMax) rtoMax = k.RtoMs;
                if (k.SrttMs > srttMax) srttMax = k.SrttMs;
                if (k.SrttMs > 0)
                {
                    srttSum += k.SrttMs;
                    srttCount++;
                }
                if (rmtWndMin < 0 || k.RemoteWindow < rmtWndMin) rmtWndMin = k.RemoteWindow;

                if (trace != null)
                {
                    var row = new KcpSampleRow { SampleTs = nowTs, ConnId = item.ConnId, UserId = item.UserId, Counters = k };
                    trace.Record(in row);
                }
            }

            // Release the user ids the slots beyond this sample still referenced.
            if (back.Count > count) Array.Clear(back.Items, count, back.Count - count);
            back.Count = count;
            back.SampleTs = nowTs;
            back.Aggregates = new KcpSampleAggregates(
                count, sndQueueMax, sndBufMax, unackedMax, rtoMax, srttMax,
                srttCount == 0 ? 0 : srttSum / (double)srttCount, rmtWndMin);

            lock (_viewLock)
            {
                _back = _front;
                _front = back;
            }
            Interlocked.Increment(ref _samples);
        }
    }

    /// <summary>
    /// The latest sample's aggregates and its timestamp (0 before the first sample). Any thread;
    /// takes no KCP session lock and allocates nothing.
    /// </summary>
    public KcpSampleAggregates ReadAggregates(out long sampleTs)
    {
        lock (_viewLock)
        {
            sampleTs = _front.SampleTs;
            return _front.Aggregates;
        }
    }

    /// <summary>The latest sample's aggregates. Any thread; no KCP session lock, no allocation.</summary>
    public KcpSampleAggregates LatestAggregates => ReadAggregates(out _);

    /// <summary>
    /// A copy of the latest sample's per-connection values, with that same sample's aggregates
    /// and timestamp (0 before the first sample). Scrape threads only: allocates the returned
    /// array. Takes no KCP session lock.
    /// </summary>
    public KcpConnectionSample[] CopyLatest(out KcpSampleAggregates aggregates, out long sampleTs)
    {
        lock (_viewLock)
        {
            aggregates = _front.Aggregates;
            sampleTs = _front.SampleTs;
            var copy = new KcpConnectionSample[_front.Count];
            Array.Copy(_front.Items, copy, copy.Length);
            return copy;
        }
    }

    /// <summary>
    /// Milliseconds since the latest sample at <paramref name="nowTs"/>, or -1 before the first.
    /// </summary>
    public static long AgeMs(long sampleTs, long nowTs) =>
        sampleTs == 0 ? -1 : (long)((nowTs - sampleTs) * 1000.0 / Stopwatch.Frequency);

    /// <summary>
    /// Stop the background thread. Idempotent; does not dispose the trace (the caller owns it).
    /// Waits up to <see cref="JoinTimeout"/> for the thread. When the thread does not stop in
    /// time (a sample stuck on a session), Dispose returns without it and leaves the stop signal
    /// alive: the thread still waits on that signal, so the thread disposes it when it leaves.
    /// </summary>
    public void Dispose()
    {
        if (Interlocked.Exchange(ref _disposed, 1) != 0) return;
        _stop.Set();
        Thread? t;
        // The lifecycle lock, not the sample lock: a sample in progress must not hold Dispose up
        // past its join timeout.
        lock (_lifecycleLock) t = _thread;
        if (t == null)
        {
            // No thread ever started, and Start refuses to start one now.
            _stop.Dispose();
            return;
        }

        if (!t.Join(JoinTimeout))
            _logger.LogWarning(
                "KCP counter sampler thread did not stop within {TimeoutMs} ms; it is left to finish its sample and exit on its own",
                (long)JoinTimeout.TotalMilliseconds);

        // Last one out disposes the stop signal (see _stopReleased).
        if (Interlocked.Exchange(ref _stopReleased, 1) != 0) _stop.Dispose();
    }
}
