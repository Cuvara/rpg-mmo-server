using System.Diagnostics;
using System.Net;
using System.Threading.Channels;
using Microsoft.Extensions.Logging;
using Microsoft.Extensions.Logging.Abstractions;

namespace GameServer.Net.Transport;

/// <summary>Why a <see cref="KcpSession"/> stopped.</summary>
public enum KcpCloseReason
{
    /// <summary>Closed by the application (connection ended, handshake refused, shutdown).</summary>
    Local,
    /// <summary>No inbound datagram for <see cref="KcpListenerOptions.IdleTimeoutMs"/>.</summary>
    Idle,
    /// <summary>A segment reached KCP's dead-link retransmission limit.</summary>
    DeadLink,
    /// <summary>The send queue passed <see cref="KcpListenerOptions.SendQueueHardLimit"/>.</summary>
    SlowConsumer,
    /// <summary>An application frame could not be queued (too large for KCP).</summary>
    WriteRejected,
    /// <summary>A new conversation from the same endpoint replaced this one.</summary>
    Replaced,
    /// <summary>The listener was disposed.</summary>
    ListenerClosed,
}

/// <summary>
/// One KCP conversation with a remote peer: the ARQ state machine from
/// <see cref="Kcp"/> plus the buffering needed to expose it as a byte stream.
/// </summary>
/// <remarks>
/// <para>
/// Sessions do not own a socket. A <see cref="KcpListener"/> multiplexes every
/// session over one UDP socket — that is how kcp-go's listener works, and it is
/// why a peer is identified by its remote endpoint plus the conversation id.
/// </para>
/// <para>
/// <b>Bounded in both directions.</b> Inbound, reassembled bytes wait for the reader in a
/// queue capped at <see cref="KcpListenerOptions.MaxPendingReceiveBytes"/>; past it the
/// session stops draining the ARQ, KCP's receive window closes and the peer is throttled —
/// nothing is ever dropped from the reliable stream. Outbound, a writer waits once
/// <see cref="KcpListenerOptions.SendQueueSoftLimit"/> segments are queued or in flight
/// (the equivalent of a full TCP send buffer), and the session is closed as a slow or dead
/// consumer if the queue ever passes <see cref="KcpListenerOptions.SendQueueHardLimit"/>.
/// </para>
/// </remarks>
public sealed class KcpSession : IDisposable
{
    private readonly Kcp _kcp;
    private readonly object _lock = new();
    private readonly Action<ReadOnlyMemory<byte>> _send;
    private readonly KcpListenerOptions _limits;
    private readonly KcpListenerStats? _stats;
    private readonly ILogger _logger;
    // Unbounded as a container, bounded by _pendingRecvBytes: DrainLocked stops moving
    // messages out of the ARQ once the cap is reached, so this never holds more than the
    // cap plus one message. A bounded channel would instead have to block the shared
    // receive loop or drop reliable bytes, and both are wrong.
    private readonly Channel<byte[]> _received =
        Channel.CreateUnbounded<byte[]>(new UnboundedChannelOptions { SingleReader = true });
    private readonly byte[] _recvScratch = new byte[KcpTuning.MaxMessageSize];
    private readonly CancellationTokenSource _cts = new();
    private long _pendingRecvBytes;
    private bool _drainPaused;
    private TaskCompletionSource? _sendSpace;
    private TokenBucket _inbound;
    // Three-state close lifecycle; see Connection.cs for why a single flag is not
    // enough (it conflates "close begun" with "close complete", and Dispose()
    // needs the latter before it can free the CancellationTokenSource).
    private const int StateOpen = 0;
    private const int StateClosing = 1;
    private const int StateClosed = 2;
    private int _closeState;
    private long _lastActivityTicks = Environment.TickCount64;

    /// <summary>The peer this session talks to.</summary>
    public IPEndPoint Remote { get; }

    /// <summary>The conversation id shared with the peer.</summary>
    public uint Conv => _kcp.Conv;

    /// <summary>Why the session closed; meaningful once <see cref="IsClosed"/> is true.</summary>
    public KcpCloseReason CloseReason { get; private set; }

    /// <summary>True once <see cref="Close()"/> has begun.</summary>
    public bool IsClosed => Volatile.Read(ref _closeState) != StateOpen;

    /// <summary>Segments queued or in flight (KCP's <c>WaitSnd</c>).</summary>
    public int WaitSnd { get { lock (_lock) return _kcp.WaitSnd; } }

    /// <summary>
    /// Read the ARQ counters the snapshot delivery trace records (#473), in one locked step so
    /// the fields describe one instant. Takes the session lock, so it is for the write task and
    /// the status scrape, never for a loop over every session on a hot path.
    /// </summary>
    public KcpSessionCounters ReadCounters()
    {
        lock (_lock)
        {
            return new KcpSessionCounters(
                _kcp.WaitSnd, (int)_kcp.SendWindow, (int)_kcp.RemoteWindow,
                _kcp.RetransmittedSegments, (int)_kcp.RtoMs,
                _kcp.SndQueueCount, _kcp.SndBufCount, _kcp.UnackedCount,
                _kcp.FastRetransmits, _kcp.TimeoutRetransmits, _kcp.SmoothedRttMs,
                _kcp.BytesQueued, _kcp.BytesFirstSent, _kcp.BytesAcked);
        }
    }

    /// <summary>
    /// Fold this session's new retransmissions into the listener-wide counters. Caller holds
    /// <see cref="_lock"/>; called after every ARQ step that can transmit.
    /// </summary>
    private void PublishRetransmitsLocked()
    {
        long fast = _kcp.FastRetransmits;
        long timeout = _kcp.TimeoutRetransmits;
        if (fast == _reportedFastRetransmits && timeout == _reportedTimeoutRetransmits) return;
        if (_stats != null)
        {
            long dFast = fast - _reportedFastRetransmits;
            long dTimeout = timeout - _reportedTimeoutRetransmits;
            Interlocked.Add(ref _stats._segmentsRetransmitted, dFast + dTimeout);
            if (dFast != 0) Interlocked.Add(ref _stats._fastRetransmits, dFast);
            if (dTimeout != 0) Interlocked.Add(ref _stats._timeoutRetransmits, dTimeout);
        }
        _reportedFastRetransmits = fast;
        _reportedTimeoutRetransmits = timeout;
    }

    private long _reportedFastRetransmits;
    private long _reportedTimeoutRetransmits;

    // ── Snapshot delivery tracking (#473) ────────────────────────────────────

    /// <summary>Capacity of the per-session delivery ring. Fixed: the ring never grows.</summary>
    public const int DeliveryRingCapacity = 128;

    /// <summary>One pending delivery record; mutable so the stamping walk updates it in place.</summary>
    private struct DeliverySlot
    {
        public ulong WorldTick;
        public long EndOffset;
        public long Bytes;
        public long HandedTs;
        public long FirstSentTs;
        public long FastRetransAtHand;
        public long TimeoutRetransAtHand;
    }

    private static readonly Func<long> s_stopwatchTimestamp = Stopwatch.GetTimestamp;
    private readonly Func<long> _timestamp;
    private IKcpDeliverySink? _deliverySink;
    private DeliverySlot[]? _deliveryRing;
    private int _ringHead;
    private int _ringCount;
    // Records [head, head + _ringSent) carry a first-sent stamp. End offsets grow along the
    // ring, so the stamped records are always a prefix and the walk never looks behind it.
    private int _ringSent;
    private long _lastTrackedEnd = -1;
    private long _seenFirstSent;
    private long _seenAcked;
    private long _lastFirstSentTs;
    private long _lastAckedTs;
    private long _deliverySinkFaults;

    /// <summary>
    /// Receives each tracked snapshot frame's delivery record once it leaves the ring (acknowledged,
    /// evicted or closed). Null (the default) turns tracking off: <see cref="TrackDelivery"/> is a
    /// no-op that costs one null check, and no ARQ step stamps anything.
    /// </summary>
    /// <remarks>
    /// The sink is called <b>under the session lock</b>, from the listener's receive or update
    /// thread or from the writer. It must not block, must not throw, and must not take any lock
    /// that can wait on a session lock (in particular it must not call back into this session).
    /// The first non-null sink allocates the fixed ring once; setting null drops pending records
    /// without handing them anywhere.
    /// </remarks>
    public IKcpDeliverySink? DeliverySink
    {
        get => Volatile.Read(ref _deliverySink);
        set
        {
            lock (_lock)
            {
                if (value != null)
                {
                    _deliveryRing ??= new DeliverySlot[DeliveryRingCapacity];
                    if (_deliverySink == null)
                    {
                        _seenFirstSent = _kcp.BytesFirstSent;
                        _seenAcked = _kcp.BytesAcked;
                    }
                }
                else
                {
                    _ringHead = _ringCount = _ringSent = 0;
                    _lastTrackedEnd = -1;
                }
                Volatile.Write(ref _deliverySink, value);
            }
        }
    }

    /// <summary>Delivery sink calls that threw (the exception is swallowed). Diagnostics and tests.</summary>
    internal long DeliverySinkFaults => Interlocked.Read(ref _deliverySinkFaults);

    /// <summary>Delivery records waiting in the ring for their acknowledgement. Diagnostics and tests.</summary>
    internal int PendingDeliveries { get { lock (_lock) return _ringCount; } }

    /// <summary>
    /// Records a snapshot frame for delivery tracking. Call right after the frame's
    /// <see cref="Write"/> (and the stream flush) returned: the frame's end offset is the stream
    /// offset queued so far, and the record is stamped when KCP first transmits that offset and
    /// when the peer cumulatively acknowledges it. A no-op when <see cref="DeliverySink"/> is null
    /// or the session is closed. Allocation-free; takes the session lock once.
    /// </summary>
    /// <param name="worldTick">World tick of the snapshot, the key the client correlates by.</param>
    /// <param name="handedTs"><see cref="Stopwatch.GetTimestamp"/> when the write returned.</param>
    public void TrackDelivery(ulong worldTick, long handedTs)
    {
        if (Volatile.Read(ref _deliverySink) == null) return;
        lock (_lock)
        {
            TrackDeliveryLocked(worldTick, handedTs, _kcp.BytesQueued, _kcp.BytesFirstSent, _kcp.BytesAcked);
        }
    }

    /// <summary>
    /// Test seam for the allocation proof: <see cref="TrackDelivery"/> against explicit stream
    /// offsets instead of the ARQ's, so the measurement excludes KCP's own send-path allocations.
    /// </summary>
    internal void TrackDeliveryAt(ulong worldTick, long handedTs, long endOffset, long firstSent, long acked)
    {
        lock (_lock) TrackDeliveryLocked(worldTick, handedTs, endOffset, firstSent, acked);
    }

    /// <summary>Test seam: the post-ARQ-step stamp against explicit stream offsets.</summary>
    internal void StampDeliveriesAt(long firstSent, long acked)
    {
        lock (_lock) StampDeliveriesLocked(firstSent, acked);
    }

    private void TrackDeliveryLocked(ulong worldTick, long handedTs, long end, long firstSent, long acked)
    {
        var sink = _deliverySink;
        var ring = _deliveryRing;
        if (sink == null || ring == null || IsClosed) return;

        StampDeliveriesLocked(firstSent, acked);

        long bytes = _lastTrackedEnd < 0 ? -1 : end - _lastTrackedEnd;
        _lastTrackedEnd = end;
        bool alreadySent = firstSent >= end;
        var slot = new DeliverySlot
        {
            WorldTick = worldTick,
            EndOffset = end,
            Bytes = bytes,
            HandedTs = handedTs,
            // Already on the wire (the write's inline flush): the stamp of that flush.
            FirstSentTs = alreadySent ? _lastFirstSentTs : 0,
            FastRetransAtHand = _kcp.FastRetransmits,
            TimeoutRetransAtHand = _kcp.TimeoutRetransmits,
        };

        if (acked >= end)
        {
            // Everything before it was handed out by the stamp above, so order holds.
            EmitLocked(sink, in slot, _lastAckedTs, KcpDeliveryOutcome.Acked);
            return;
        }

        if (_ringCount == DeliveryRingCapacity)
        {
            EmitLocked(sink, in ring[_ringHead], 0, KcpDeliveryOutcome.Evicted);
            PopHeadLocked();
        }

        ring[(_ringHead + _ringCount) % DeliveryRingCapacity] = slot;
        _ringCount++;
        // The stamp above resolved every older record up to firstSent, so when this one is
        // already sent the sent prefix is the whole ring.
        if (alreadySent) _ringSent = _ringCount;
    }

    /// <summary>
    /// Stamps pending records whose end offset KCP has now first-sent or had acknowledged, and
    /// hands acknowledged ones to the sink. Caller holds <see cref="_lock"/>; runs after every
    /// ARQ step. Walks only the unresolved head of the ring, so it is amortised O(1), and reads
    /// the clock only when an offset moved.
    /// </summary>
    private void StampDeliveriesLocked()
    {
        if (_deliverySink == null) return;
        StampDeliveriesLocked(_kcp.BytesFirstSent, _kcp.BytesAcked);
    }

    private void StampDeliveriesLocked(long sent, long acked)
    {
        var sink = _deliverySink;
        if (sink == null) return;
        if (sent == _seenFirstSent && acked == _seenAcked) return;

        long now = _timestamp();
        var ring = _deliveryRing!;
        if (sent != _seenFirstSent)
        {
            _seenFirstSent = sent;
            _lastFirstSentTs = now;
            while (_ringSent < _ringCount)
            {
                ref var slot = ref ring[(_ringHead + _ringSent) % DeliveryRingCapacity];
                if (slot.EndOffset > sent) break;
                slot.FirstSentTs = now;
                _ringSent++;
            }
        }
        if (acked != _seenAcked)
        {
            _seenAcked = acked;
            _lastAckedTs = now;
            while (_ringCount > 0)
            {
                ref var slot = ref ring[_ringHead];
                if (slot.EndOffset > acked) break;
                EmitLocked(sink, in slot, now, KcpDeliveryOutcome.Acked);
                PopHeadLocked();
            }
        }
    }

    private void PopHeadLocked()
    {
        _ringHead = (_ringHead + 1) % DeliveryRingCapacity;
        _ringCount--;
        if (_ringSent > 0) _ringSent--;
    }

    /// <summary>Hands one record to the sink. Caller holds <see cref="_lock"/>.</summary>
    private void EmitLocked(IKcpDeliverySink sink, in DeliverySlot slot, long ackedTs, KcpDeliveryOutcome outcome)
    {
        var record = new KcpDeliveryRecord
        {
            WorldTick = slot.WorldTick,
            EndOffset = slot.EndOffset,
            Bytes = slot.Bytes,
            HandedTs = slot.HandedTs,
            FirstSentTs = slot.FirstSentTs,
            AckedTs = ackedTs,
            FastRetransAtHand = slot.FastRetransAtHand,
            TimeoutRetransAtHand = slot.TimeoutRetransAtHand,
            FastRetransAtAck = _kcp.FastRetransmits,
            TimeoutRetransAtAck = _kcp.TimeoutRetransmits,
            Outcome = outcome,
        };
        try
        {
            sink.OnDelivered(in record);
        }
        catch (Exception)
        {
            // A faulty sink must not break the ARQ step it rides on. Counted, not logged:
            // this runs under the session lock.
            Interlocked.Increment(ref _deliverySinkFaults);
        }
    }

    /// <summary>Hands every pending record to the sink with <paramref name="outcome"/>. Caller holds <see cref="_lock"/>.</summary>
    private void DrainDeliveriesLocked(KcpDeliveryOutcome outcome)
    {
        var sink = _deliverySink;
        var ring = _deliveryRing;
        if (sink == null || ring == null) return;
        while (_ringCount > 0)
        {
            EmitLocked(sink, in ring[_ringHead], 0, outcome);
            PopHeadLocked();
        }
    }

    /// <summary>Reassembled bytes waiting for the reader.</summary>
    public long PendingReceiveBytes => Interlocked.Read(ref _pendingRecvBytes);

    /// <summary>Raised once when the session stops, so the listener can drop it from its table.</summary>
    public event Action<KcpSession>? Closed;

    /// <summary>
    /// Creates a session for <paramref name="conv"/> with the default limits, sending
    /// datagrams through <paramref name="send"/> — which the listener wires to its shared socket.
    /// </summary>
    public KcpSession(uint conv, IPEndPoint remote, Action<ReadOnlyMemory<byte>> send, int headerSize)
        : this(conv, remote, send, headerSize, KcpListenerOptions.Default, null, NullLogger.Instance)
    {
    }

    /// <summary>Creates a session bound by <paramref name="limits"/>, counting into <paramref name="stats"/>.</summary>
    public KcpSession(uint conv, IPEndPoint remote, Action<ReadOnlyMemory<byte>> send, int headerSize,
        KcpListenerOptions limits, KcpListenerStats? stats, ILogger logger)
        : this(conv, remote, send, headerSize, limits, stats, logger, kcpClock: null, timestamp: null)
    {
    }

    /// <summary>
    /// Test seam: <paramref name="kcpClock"/> drives the ARQ's millisecond clock and
    /// <paramref name="timestamp"/> the delivery stamps; null means the real clocks.
    /// </summary>
    internal KcpSession(uint conv, IPEndPoint remote, Action<ReadOnlyMemory<byte>> send, int headerSize,
        KcpListenerOptions limits, KcpListenerStats? stats, ILogger logger,
        Func<uint>? kcpClock, Func<long>? timestamp)
    {
        Remote = remote;
        _timestamp = timestamp ?? s_stopwatchTimestamp;
        _send = send;
        _limits = limits;
        _stats = stats;
        _logger = logger;
        _inbound = new TokenBucket(limits.DatagramsPerSecondPerSession, limits.DatagramBurstPerSession);

        // One reusable datagram buffer per session. KCP only calls output from inside
        // Input/Update/Flush, which all run under _lock, and the listener's SendTo seals and
        // sends synchronously (Socket.SendTo copies), so the bytes are dead once _send
        // returns. Allocating a fresh array per datagram cost one allocation per packet for
        // every player at the snapshot rate.
        var outBuf = new byte[headerSize + KcpTuning.Mtu + Kcp.Overhead];
        Action<byte[], int> output = (buf, size) =>
        {
            // Reserve room for the crypt header the caller fills in; below the KCP
            // layer the datagram is opaque, which is exactly kcp-go's split.
            var packet = headerSize + size <= outBuf.Length ? outBuf : new byte[headerSize + size];
            buf.AsSpan(0, size).CopyTo(packet.AsSpan(headerSize));
            _send(packet.AsMemory(0, headerSize + size));
        };
        _kcp = kcpClock == null ? new Kcp(conv, output) : new Kcp(conv, output, kcpClock);

        KcpTuning.Apply(_kcp, headerSize);
    }

    /// <summary>
    /// Per-session inbound rate limit. Called only from the listener's receive loop, so the
    /// bucket needs no lock. A refused datagram is dropped (KCP retransmits it); the session
    /// is not closed, because a burst is not proof of malice.
    /// </summary>
    internal bool TryAdmitDatagram() => _inbound.TryTake();

    /// <summary>Feeds a decrypted datagram from the listener's receive loop into the ARQ.</summary>
    /// <returns>False when the KCP state machine refused the datagram.</returns>
    internal bool OnDatagram(ReadOnlySpan<byte> data)
    {
        _lastActivityTicks = Environment.TickCount64;
        lock (_lock)
        {
            if (_kcp.Input(data, ackNoDelay: true) < 0) return false;
            PublishRetransmitsLocked();
            StampDeliveriesLocked();
            DrainLocked();
            ReleaseSendWaitersLocked();
        }
        return true;
    }

    /// <summary>Runs the periodic ARQ update. Called by the listener's update loop.</summary>
    internal void Tick()
    {
        bool dead;
        lock (_lock)
        {
            _kcp.Update();
            PublishRetransmitsLocked();
            StampDeliveriesLocked();
            dead = _kcp.DeadLinkReached;
            if (!dead) ReleaseSendWaitersLocked();
        }

        if (dead)
        {
            _logger.LogInformation(
                "KCP session {Remote} conv={Conv} closed: dead link (a segment hit the retransmission limit unacknowledged)",
                Remote, Conv);
            Close(KcpCloseReason.DeadLink);
            return;
        }

        if (Environment.TickCount64 - _lastActivityTicks > _limits.IdleTimeoutMs)
        {
            _logger.LogInformation("KCP session {Remote} conv={Conv} closed: no datagram for {Ms}ms",
                Remote, Conv, _limits.IdleTimeoutMs);
            Close(KcpCloseReason.Idle);
        }
    }

    /// <summary>
    /// Moves complete messages out of the ARQ and into the read queue, stopping once the
    /// reader is <see cref="KcpListenerOptions.MaxPendingReceiveBytes"/> behind. What is
    /// left in the ARQ keeps KCP's receive queue full, so the advertised window shrinks to
    /// zero and the peer stops sending until the reader catches up.
    /// </summary>
    private void DrainLocked()
    {
        while (true)
        {
            if (Interlocked.Read(ref _pendingRecvBytes) >= _limits.MaxPendingReceiveBytes)
            {
                Volatile.Write(ref _drainPaused, true);
                return;
            }
            int n = _kcp.Recv(_recvScratch);
            if (n < 0) break;
            if (n == 0) continue;
            var chunk = _recvScratch.AsSpan(0, n).ToArray();
            if (!_received.Writer.TryWrite(chunk)) break; // completed: the reader is gone
            Interlocked.Add(ref _pendingRecvBytes, n);
        }
        Volatile.Write(ref _drainPaused, false);
    }

    private void ReleaseSendWaitersLocked()
    {
        if (_sendSpace != null && _kcp.WaitSnd < _limits.SendQueueSoftLimit)
        {
            _sendSpace.TrySetResult();
            _sendSpace = null;
        }
    }

    /// <summary>
    /// Waits until the send queue is below <see cref="KcpListenerOptions.SendQueueSoftLimit"/>.
    /// This is where a slow peer pushes back on the writer, the way a full TCP send buffer
    /// does; it completes synchronously in the common case.
    /// </summary>
    /// <exception cref="IOException">The session closed while waiting.</exception>
    public async ValueTask WaitForSendSpaceAsync(CancellationToken ct)
    {
        while (true)
        {
            Task wait;
            lock (_lock)
            {
                if (IsClosed) throw new IOException("KCP session closed");
                if (_kcp.WaitSnd < _limits.SendQueueSoftLimit) return;
                _sendSpace ??= new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
                wait = _sendSpace.Task;
            }

            await wait.WaitAsync(ct);
        }
    }

    /// <summary>Waits for every queued or in-flight segment to be acknowledged.</summary>
    /// <returns>True when the send queue drains; false on close or timeout.</returns>
    public async Task<bool> WaitForSendDrainAsync(TimeSpan timeout, CancellationToken ct)
    {
        var sw = Stopwatch.StartNew();
        while (true)
        {
            if (WaitSnd == 0) return true;
            if (IsClosed) return false;
            TimeSpan remaining = timeout - sw.Elapsed;
            if (remaining <= TimeSpan.Zero) return false;
            await Task.Delay(remaining < TimeSpan.FromMilliseconds(5)
                ? remaining : TimeSpan.FromMilliseconds(5), ct);
        }
    }

    /// <summary>
    /// Queues application bytes and flushes immediately. Immediate flush mirrors
    /// the Go side's <c>SetWriteDelay(false)</c>: waiting for the next update would
    /// add up to a full interval of latency to every frame.
    /// </summary>
    /// <exception cref="IOException">
    /// The session is closed, the write is larger than one maximum wire frame
    /// (<see cref="KcpTuning.MaxWriteBytes"/>), KCP refused it, or the send queue passed the
    /// hard limit. All but the first close the session and are logged, so the failure is
    /// visible at both ends rather than leaving a stream with a hole in it. (Before this,
    /// <see cref="Kcp.Send"/>'s return code was ignored and a refused frame vanished.)
    /// </exception>
    public void Write(ReadOnlySpan<byte> data)
    {
        if (IsClosed) throw new IOException("KCP session closed");
        if (data.IsEmpty) return;

        // Checked BEFORE Send, so the stream stays all-or-nothing: nothing of a refused
        // frame is ever queued.
        if (data.Length > KcpTuning.MaxWriteBytes)
        {
            RejectWrite($"{data.Length}-byte write exceeds the maximum frame of {KcpTuning.MaxWriteBytes} bytes");
        }

        int rc = 0;
        int waitSnd;
        int length = data.Length;
        lock (_lock)
        {
            // Split like kcp-go's UDPSession.Write: a single Send may not span more than
            // 255 fragments, and the stream does not care where the pieces break.
            while (!data.IsEmpty && rc == 0)
            {
                int n = Math.Min(data.Length, KcpTuning.WriteChunkBytes);
                rc = _kcp.Send(data[..n]);
                data = data[n..];
            }
            waitSnd = _kcp.WaitSnd;
            if (rc == 0 && waitSnd <= _limits.SendQueueHardLimit)
            {
                _kcp.Flush();
                PublishRetransmitsLocked();
                StampDeliveriesLocked();
            }
        }

        if (rc < 0)
        {
            RejectWrite($"KCP refused a {length}-byte write (code {rc}: " +
                        (rc == -2 ? "more than 255 fragments" : "empty write") + ")");
        }

        if (waitSnd > _limits.SendQueueHardLimit)
        {
            if (_stats != null) Interlocked.Increment(ref _stats._closedSlowConsumer);
            _logger.LogWarning(
                "KCP session {Remote} conv={Conv} closed as a slow or dead consumer: {WaitSnd} segments queued or in flight, " +
                "hard limit {Limit}", Remote, Conv, waitSnd, _limits.SendQueueHardLimit);
            Close(KcpCloseReason.SlowConsumer);
            throw new IOException(
                $"KCP send queue exceeded {_limits.SendQueueHardLimit} segments; session closed as a slow consumer");
        }
    }

    private void RejectWrite(string why)
    {
        if (_stats != null) Interlocked.Increment(ref _stats._writesRejected);
        _logger.LogWarning("KCP session {Remote} conv={Conv} closed: {Why}", Remote, Conv, why);
        Close(KcpCloseReason.WriteRejected);
        throw new IOException(why + "; session closed");
    }

    /// <summary>Waits for the next chunk of application bytes, or null when the session ends.</summary>
    public async ValueTask<byte[]?> ReadChunkAsync(CancellationToken ct)
    {
        byte[] chunk;
        using (var linked = CancellationTokenSource.CreateLinkedTokenSource(ct, _cts.Token))
        {
            try
            {
                chunk = await _received.Reader.ReadAsync(linked.Token);
            }
            catch (ChannelClosedException) { return null; }
            catch (OperationCanceledException) when (_cts.IsCancellationRequested) { return null; }
        }

        long pending = Interlocked.Add(ref _pendingRecvBytes, -chunk.Length);
        if (pending < _limits.MaxPendingReceiveBytes && Volatile.Read(ref _drainPaused) && !IsClosed)
        {
            // The reader caught up: resume moving messages out of the ARQ. Recv flags a
            // window update once its queue drops below the window, and the next Update
            // sends it, which is what lets the throttled peer resume.
            lock (_lock)
            {
                if (Volatile.Read(ref _drainPaused)) DrainLocked();
            }
        }
        return chunk;
    }

    /// <summary>
    /// The peer finished sending: the reader drains what has already been reassembled and
    /// then sees end-of-stream, the same sequence a TCP FIN produces. KCP has no such signal
    /// on the wire; this exists for in-process peers (tests) that can deliver one.
    /// </summary>
    internal void PeerFinished() => _received.Writer.TryComplete();

    /// <summary>Closes the session. Idempotent.</summary>
    public void Close() => Close(KcpCloseReason.Local);

    /// <summary>Closes the session, recording why. Idempotent: the first reason wins.</summary>
    public void Close(KcpCloseReason reason)
    {
        if (Interlocked.CompareExchange(ref _closeState, StateClosing, StateOpen) != StateOpen) return;
        try
        {
            CloseReason = reason;
            if (_stats != null)
            {
                if (reason == KcpCloseReason.Idle) Interlocked.Increment(ref _stats._closedIdle);
                else if (reason == KcpCloseReason.DeadLink) Interlocked.Increment(ref _stats._closedDeadLink);
            }
            _received.Writer.TryComplete();
            _cts.Cancel();
            lock (_lock)
            {
                _sendSpace?.TrySetException(new IOException("KCP session closed"));
                _sendSpace = null;
                DrainDeliveriesLocked(KcpDeliveryOutcome.Closed);
            }
            Closed?.Invoke(this);
        }
        finally
        {
            // In a finally: Closed?.Invoke runs subscriber code, and a throw from
            // it must not strand the state at Closing and spin Dispose() forever.
            Volatile.Write(ref _closeState, StateClosed);
        }
    }

    public void Dispose()
    {
        Close();

        // Same reasoning as Connection.Dispose: Close() returning early means
        // "another thread owns the close", not "the close has finished", so the
        // token source must not be freed until that thread is actually done with
        // it.
        var spin = new SpinWait();
        while (Volatile.Read(ref _closeState) != StateClosed) spin.SpinOnce();

        _cts.Dispose();
    }
}

/// <summary>
/// One reading of a session's ARQ state (see <see cref="KcpSession.ReadCounters"/>).
/// </summary>
/// <remarks>
/// The first five members are positional in the snapshot trace CSV
/// (<c>GAMESERVER_SNAPSHOT_TRACE</c>), whose columns are a contract with the testlab
/// analyzer: keep them first and in this order. -1 in any field means "not reported".
/// </remarks>
/// <param name="WaitSnd">Segments queued or in flight, not yet acknowledged.</param>
/// <param name="SendWindow">Local send window, in segments.</param>
/// <param name="RemoteWindow">Receive window the peer last advertised, in segments.</param>
/// <param name="RetransmittedSegments">Cumulative segments sent more than once (fast plus timeout).</param>
/// <param name="RtoMs">Current retransmission timeout, in milliseconds.</param>
/// <param name="SndQueue">Segments in <c>snd_queue</c>: accepted but outside the send window, never sent.</param>
/// <param name="SndBuf">Segments in <c>snd_buf</c>: inside the send window, not yet removed by <c>una</c>.</param>
/// <param name="Unacked">Segments in <c>snd_buf</c> the peer has not acknowledged (waiting for ACK).</param>
/// <param name="FastRetransmits">Cumulative fast and early retransmissions (duplicate-ACK evidence).</param>
/// <param name="TimeoutRetransmits">Cumulative retransmissions on RTO expiry.</param>
/// <param name="SrttMs">Smoothed round-trip time this side measures, in milliseconds; 0 before the first ACK.</param>
/// <param name="BytesQueued">Cumulative application bytes accepted for sending (stream offset).</param>
/// <param name="BytesFirstSent">Cumulative payload bytes on their first transmission (stream offset).</param>
/// <param name="BytesAcked">Cumulative payload bytes acknowledged in order by <c>una</c> (stream offset).</param>
public readonly record struct KcpSessionCounters(
    int WaitSnd, int SendWindow, int RemoteWindow, long RetransmittedSegments, int RtoMs,
    int SndQueue, int SndBuf, int Unacked, long FastRetransmits, long TimeoutRetransmits, int SrttMs,
    long BytesQueued, long BytesFirstSent, long BytesAcked)
{
    /// <summary>
    /// The original five-field reading; every newer field is -1 (not reported). Kept for callers
    /// and test doubles that only know the trace columns.
    /// </summary>
    public KcpSessionCounters(int WaitSnd, int SendWindow, int RemoteWindow, long RetransmittedSegments, int RtoMs)
        : this(WaitSnd, SendWindow, RemoteWindow, RetransmittedSegments, RtoMs, -1, -1, -1, -1, -1, -1, -1, -1, -1)
    {
    }

    /// <summary>Every field -1: the transport is not KCP (an in-process test double).</summary>
    public static KcpSessionCounters Unavailable => new(-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1);
}

/// <summary>How a <see cref="KcpDeliveryRecord"/> left its session's delivery ring.</summary>
public enum KcpDeliveryOutcome
{
    /// <summary>The peer cumulatively acknowledged every byte of the frame.</summary>
    Acked,
    /// <summary>The ring was full when a newer frame was tracked; the oldest record was handed out unresolved.</summary>
    Evicted,
    /// <summary>The session closed with the record still pending.</summary>
    Closed,
}

/// <summary>
/// The delivery history of one tracked snapshot frame on one KCP session (#473): when the writer
/// handed it to the session, when KCP first put its last byte on the wire, and when the peer
/// acknowledged it. Timestamps are <see cref="Stopwatch.GetTimestamp"/> ticks; 0 means "never".
/// </summary>
/// <remarks>
/// <c>FirstSentTs - HandedTs</c> above zero is time the frame waited in <c>snd_queue</c> for the
/// send window (a window stall); <c>AckedTs - FirstSentTs</c> is the path round trip plus any
/// retransmission. A retransmit counter that moved between hand and ack means a segment of this
/// frame, or one before it, was resent while it was pending.
/// </remarks>
public readonly struct KcpDeliveryRecord
{
    /// <summary>World tick of the snapshot; the client correlates its arrival log by it.</summary>
    public ulong WorldTick { get; init; }
    /// <summary>Stream offset just past the frame's last byte (<see cref="Kcp.BytesQueued"/> at hand time).</summary>
    public long EndOffset { get; init; }
    /// <summary>Stream bytes since the previous tracked record's end offset, or -1 for the first record.</summary>
    public long Bytes { get; init; }
    /// <summary>When the write that queued the frame returned.</summary>
    public long HandedTs { get; init; }
    /// <summary>When KCP first transmitted the frame's last byte; 0 = never.</summary>
    public long FirstSentTs { get; init; }
    /// <summary>When the peer's cumulative ACK covered the frame's last byte; 0 = never (evicted or closed).</summary>
    public long AckedTs { get; init; }
    /// <summary>Session fast and early retransmissions when the frame was handed.</summary>
    public long FastRetransAtHand { get; init; }
    /// <summary>Session timeout retransmissions when the frame was handed.</summary>
    public long TimeoutRetransAtHand { get; init; }
    /// <summary>Session fast and early retransmissions when the record left the ring (ack, eviction or close).</summary>
    public long FastRetransAtAck { get; init; }
    /// <summary>Session timeout retransmissions when the record left the ring (ack, eviction or close).</summary>
    public long TimeoutRetransAtAck { get; init; }
    /// <summary>How the record left the ring.</summary>
    public KcpDeliveryOutcome Outcome { get; init; }
}

/// <summary>
/// Receives <see cref="KcpDeliveryRecord"/>s from a <see cref="KcpSession"/>. Called under the
/// session lock: an implementation must not block, must not throw, and must not take any lock
/// that can wait on a session lock.
/// </summary>
public interface IKcpDeliverySink
{
    /// <summary>One record left the session's delivery ring.</summary>
    /// <param name="record">The record; valid only for the duration of the call.</param>
    void OnDelivered(in KcpDeliveryRecord record);
}
