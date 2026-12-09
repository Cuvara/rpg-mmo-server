using System.Net;
using GameServer.Net.Transport;
using GameServer.Tests.Infrastructure;
using Microsoft.Extensions.Logging.Abstractions;

namespace GameServer.Tests.Net;

/// <summary>
/// Per-session snapshot delivery tracking (#473): <see cref="KcpSession.TrackDelivery"/> records a
/// frame's end offset, the ARQ steps stamp when KCP first sends it and when the peer acknowledges
/// it, and the record reaches the <see cref="IKcpDeliverySink"/>. Proven on an in-process session
/// pair with fake clocks for the three cases the soak has to tell apart: an inline flush, a frame
/// stalled behind a full send window, and a frame that needed a retransmission.
/// </summary>
public sealed class KcpDeliveryTrackingTests
{
    private const int Mss = KcpTuning.Mtu - Kcp.Overhead;

    [Fact]
    public void InlineFlush_FirstSentIsTheWriteFlush_AckedIsTheAckInput()
    {
        using var pair = new KcpSessionPair();
        var sink = new ArraySink(16);
        pair.Server.DeliverySink = sink;

        pair.Ts = 100;
        pair.Server.Write(new byte[500]);
        pair.Server.TrackDelivery(7, handedTs: 150);
        Assert.Equal(1, pair.Server.PendingDeliveries);
        Assert.Equal(0, sink.Count);

        pair.DeliverToClient();
        pair.Ts = 180;
        pair.DeliverToServer();

        Assert.Equal(1, sink.Count);
        var r = sink.Items[0];
        Assert.Equal(7UL, r.WorldTick);
        Assert.Equal(500, r.EndOffset);
        Assert.Equal(-1, r.Bytes);
        Assert.Equal(150, r.HandedTs);
        Assert.Equal(100, r.FirstSentTs);
        Assert.Equal(180, r.AckedTs);
        Assert.Equal(KcpDeliveryOutcome.Acked, r.Outcome);
        Assert.Equal(0, r.FastRetransAtHand + r.TimeoutRetransAtHand + r.FastRetransAtAck + r.TimeoutRetransAtAck);
        Assert.Equal(0, pair.Server.PendingDeliveries);

        pair.Ts = 200;
        pair.Server.Write(new byte[300]);
        pair.Server.TrackDelivery(8, handedTs: 210);
        pair.DeliverToClient();
        pair.Ts = 230;
        pair.DeliverToServer();

        Assert.Equal(2, sink.Count);
        r = sink.Items[1];
        Assert.Equal(8UL, r.WorldTick);
        Assert.Equal(800, r.EndOffset);
        Assert.Equal(300, r.Bytes);
        Assert.Equal(200, r.FirstSentTs);
        Assert.Equal(230, r.AckedTs);
    }

    [Fact]
    public void WindowStalledFrame_FirstSentWaitsForTheAckThatOpensTheWindow()
    {
        using var pair = new KcpSessionPair();
        pair.Handshake();
        var sink = new ArraySink(16);
        pair.Server.DeliverySink = sink;

        // Full segments fill the window exactly: min(snd_wnd 128, the window the client
        // advertised, which is 127 because it ACKs before its reader drains).
        int wnd = pair.Server.ReadCounters().RemoteWindow;
        Assert.Equal(KcpTuning.RecvWindow - 1, wnd);
        pair.Ts = 100;
        pair.Server.Write(new byte[wnd * Mss]);
        pair.Server.TrackDelivery(1, handedTs: 110);

        // The next frame cannot leave: it waits in snd_queue.
        pair.Ts = 200;
        pair.Server.Write(new byte[500]);
        pair.Server.TrackDelivery(2, handedTs: 210);

        var c = pair.Server.ReadCounters();
        Assert.Equal(1, c.SndQueue);
        Assert.Equal(wnd, c.SndBuf);
        Assert.Equal(wnd, c.Unacked);
        Assert.True(c.BytesFirstSent < c.BytesQueued);

        // The client ACKs the window; the first ACK slides it and frame 2 goes out inside Input.
        pair.DeliverToClient();
        pair.Ts = 300;
        pair.DeliverToServer();

        Assert.Equal(1, sink.Count);
        var big = sink.Items[0];
        Assert.Equal(1UL, big.WorldTick);
        Assert.Equal(100, big.FirstSentTs);
        Assert.Equal(300, big.AckedTs);
        Assert.Equal(1, pair.Server.PendingDeliveries);

        pair.DeliverToClient();
        pair.Ts = 400;
        pair.DeliverToServer();

        Assert.Equal(2, sink.Count);
        var stalled = sink.Items[1];
        Assert.Equal(2UL, stalled.WorldTick);
        Assert.Equal(210, stalled.HandedTs);
        Assert.Equal(300, stalled.FirstSentTs); // after the hand: a window stall, not path delay
        Assert.True(stalled.FirstSentTs > stalled.HandedTs);
        Assert.Equal(400, stalled.AckedTs);
        Assert.Equal(500, stalled.Bytes);
        Assert.Equal(KcpDeliveryOutcome.Acked, stalled.Outcome);
    }

    [Fact]
    public void ZeroRemoteWindow_StallsTheFrameUntilTheWindowReopens()
    {
        using var pair = new KcpSessionPair();
        var sink = new ArraySink(16);
        pair.Server.DeliverySink = sink;

        // The client advertises a zero window: every segment it sends says wnd = 0.
        pair.ClientWindowOverride = 0;
        pair.Client.Write(new byte[10]);
        pair.DeliverToServer();
        Assert.Equal(0, pair.Server.ReadCounters().RemoteWindow);

        pair.Ts = 100;
        pair.Server.Write(new byte[200]);
        pair.Server.TrackDelivery(5, handedTs: 110);
        Assert.Equal(0, pair.Server.ReadCounters().BytesFirstSent);

        // The window reopens with the client's next datagram.
        pair.ClientWindowOverride = null;
        pair.Client.Write(new byte[10]);
        pair.Ts = 250;
        pair.DeliverToServer();
        pair.Server.Tick(); // first Update flushes: the queued frame leaves now
        pair.DeliverToClient();
        pair.Ts = 300;
        pair.DeliverToServer();

        Assert.Equal(1, sink.Count);
        var r = sink.Items[0];
        Assert.Equal(5UL, r.WorldTick);
        Assert.Equal(250, r.FirstSentTs);
        Assert.Equal(300, r.AckedTs);
    }

    [Fact]
    public void RetransmittedFrame_KeepsItsFirstSendStamp_AndRecordsTheTimeoutRetransmit()
    {
        using var pair = new KcpSessionPair();
        var sink = new ArraySink(16);
        pair.Server.DeliverySink = sink;

        pair.Ts = 90;
        pair.Server.Write(new byte[500]);
        pair.Server.TrackDelivery(9, handedTs: 100);
        pair.ToClient.Clear(); // the first transmission is lost

        pair.Ts = 300;
        for (int i = 0; i < 100 && pair.ToClient.Count == 0; i++)
        {
            pair.NowMs += KcpTuning.Interval;
            pair.Server.Tick();
        }
        Assert.Single(pair.ToClient);
        Assert.Equal(0, sink.Count);

        pair.DeliverToClient();
        pair.Ts = 500;
        pair.DeliverToServer();

        Assert.Equal(1, sink.Count);
        var r = sink.Items[0];
        Assert.Equal(90, r.FirstSentTs); // the retransmission does not move the first-send stamp
        Assert.Equal(500, r.AckedTs);
        Assert.Equal(0, r.TimeoutRetransAtHand);
        Assert.Equal(1, r.TimeoutRetransAtAck);
        Assert.Equal(0, r.FastRetransAtHand);
        Assert.Equal(0, r.FastRetransAtAck);
        Assert.Equal(1, pair.Stats.TimeoutRetransmits);
    }

    [Fact]
    public void FullRing_EvictsTheOldest_AndCloseHandsOutEveryPendingRecord()
    {
        using var pair = new KcpSessionPair();
        var sink = new ArraySink(512);
        pair.Server.DeliverySink = sink;

        pair.Ts = 42;
        for (int i = 0; i <= KcpSession.DeliveryRingCapacity; i++)
        {
            pair.Server.Write(new byte[10]);
            pair.Server.TrackDelivery((ulong)i, handedTs: 1000 + i);
        }

        Assert.Equal(1, sink.Count);
        Assert.Equal(KcpDeliveryOutcome.Evicted, sink.Items[0].Outcome);
        Assert.Equal(0UL, sink.Items[0].WorldTick);
        Assert.Equal(42, sink.Items[0].FirstSentTs);
        Assert.Equal(0, sink.Items[0].AckedTs);
        Assert.Equal(KcpSession.DeliveryRingCapacity, pair.Server.PendingDeliveries);

        pair.Server.Close();

        Assert.Equal(1 + KcpSession.DeliveryRingCapacity, sink.Count);
        for (int i = 1; i <= KcpSession.DeliveryRingCapacity; i++)
        {
            Assert.Equal((ulong)i, sink.Items[i].WorldTick);
            Assert.Equal(KcpDeliveryOutcome.Closed, sink.Items[i].Outcome);
            Assert.Equal(10, sink.Items[i].Bytes);
            Assert.Equal(0, sink.Items[i].AckedTs);
        }

        pair.Server.TrackDelivery(999, 0); // closed: a no-op
        Assert.Equal(1 + KcpSession.DeliveryRingCapacity, sink.Count);
        Assert.Equal(0, pair.Server.PendingDeliveries);
    }

    [Fact]
    public void NoSink_TrackDeliveryIsANoOp()
    {
        using var pair = new KcpSessionPair();
        pair.Server.Write(new byte[100]);
        pair.Server.TrackDelivery(1, 1);
        Assert.Equal(0, pair.Server.PendingDeliveries);
    }

    [Fact]
    public void ThrowingSink_IsCountedAndDoesNotBreakTheArq()
    {
        using var pair = new KcpSessionPair();
        pair.Server.DeliverySink = new ThrowingSink();

        pair.Server.Write(new byte[100]);
        pair.Server.TrackDelivery(1, 1);
        pair.DeliverToClient();
        pair.DeliverToServer();

        Assert.Equal(1, pair.Server.DeliverySinkFaults);
        Assert.Equal(0, pair.Server.PendingDeliveries);
        Assert.Equal(100, pair.Server.ReadCounters().BytesAcked);
    }

    [Fact]
    public void TransportConnection_ExposesDeliveryTracking()
    {
        using var pair = new KcpSessionPair();
        var conn = new KcpTransportConnection(pair.Server);
        var tracking = Assert.IsAssignableFrom<IKcpDeliveryTracking>(conn);
        var sink = new ArraySink(4);

        tracking.DeliverySink = sink;
        Assert.Same(sink, pair.Server.DeliverySink);
        conn.Stream.Write(new byte[64]);
        tracking.TrackDelivery(3, 1);
        Assert.Equal(1, pair.Server.PendingDeliveries);
    }

    [Fact]
    public void TrackingStampingAndSink_AllocateNothingInSteadyState()
    {
        using var pair = new KcpSessionPair();
        var sink = new ArraySink(1024);
        pair.Server.DeliverySink = sink;
        var session = pair.Server;

        // The record lifecycle against explicit offsets: track (not yet sent), then the stamp
        // that a flush and an ACK input would run (first-sent for this one, ack for the previous).
        long i = 0;
        void Cycle(int n)
        {
            for (int k = 0; k < n; k++, i++)
            {
                long end = (i + 1) * 100;
                session.TrackDeliveryAt((ulong)i, i, end, end - 100, end - 200);
                session.StampDeliveriesAt(end, end - 100);
                _ = session.ReadCounters();
            }
        }

        Cycle(2_000); // warm-up: JIT and first-touch out of the measurement
        // Begin() empties this thread's allocation context first, so a background GC in a
        // parallel test cannot credit the unused tail of the context to the window (PR #537).
        long before = ThreadAllocation.Begin();
        Cycle(20_000);
        long allocated = GC.GetAllocatedBytesForCurrentThread() - before;

        Assert.Equal(0, allocated);
        Assert.True(sink.Total >= 20_000, $"sink saw {sink.Total} records");
        Assert.Equal(0, sink.Faults);

        // The public entry point on a full ring: every call evicts the oldest into the sink.
        session.Write(new byte[10]);
        for (int k = 0; k < 2 * KcpSession.DeliveryRingCapacity; k++) session.TrackDelivery((ulong)k, k);
        long evictedBefore = sink.Total;
        before = ThreadAllocation.Begin();
        for (int k = 0; k < 20_000; k++) session.TrackDelivery((ulong)k, k);
        allocated = GC.GetAllocatedBytesForCurrentThread() - before;

        Assert.Equal(0, allocated);
        Assert.Equal(evictedBefore + 20_000, sink.Total);
    }

    /// <summary>Copies records into a preallocated array, wrapping; never allocates.</summary>
    private sealed class ArraySink(int capacity) : IKcpDeliverySink
    {
        public readonly KcpDeliveryRecord[] Items = new KcpDeliveryRecord[capacity];
        public long Total;
        public int Faults;

        /// <summary>Records seen, capped at the capacity (the first <c>Count</c> items are in order).</summary>
        public int Count => (int)Math.Min(Total, Items.Length);

        public void OnDelivered(in KcpDeliveryRecord record)
        {
            if (record.Outcome != KcpDeliveryOutcome.Acked && record.Outcome != KcpDeliveryOutcome.Evicted
                && record.Outcome != KcpDeliveryOutcome.Closed) Faults++;
            Items[Total % Items.Length] = record;
            Total++;
        }
    }

    private sealed class ThrowingSink : IKcpDeliverySink
    {
        public void OnDelivered(in KcpDeliveryRecord record) => throw new InvalidOperationException("sink fault");
    }
}

/// <summary>
/// A server and a client <see cref="KcpSession"/> wired back to back through queues, on a fake
/// ARQ clock (<see cref="NowMs"/>) and a fake delivery-stamp clock (<see cref="Ts"/>).
/// </summary>
internal sealed class KcpSessionPair : IDisposable
{
    private static readonly IPEndPoint Ep = new(IPAddress.Loopback, 1);

    public uint NowMs;
    public long Ts;
    public readonly KcpListenerStats Stats = new();
    public readonly KcpSession Server;
    public readonly KcpSession Client;
    public readonly Queue<byte[]> ToClient = new();
    public readonly Queue<byte[]> ToServer = new();

    /// <summary>When set, rewrites the window field of every client segment (a zero-window peer).</summary>
    public ushort? ClientWindowOverride;

    public KcpSessionPair()
    {
        Server = new KcpSession(1, Ep, m => ToClient.Enqueue(m.ToArray()), 0,
            KcpListenerOptions.Default, Stats, NullLogger.Instance, () => NowMs, () => Ts);
        Client = new KcpSession(1, Ep, m => ToServer.Enqueue(RewriteWindow(m.ToArray())), 0,
            KcpListenerOptions.Default, null, NullLogger.Instance, () => NowMs, () => Ts);
    }

    private byte[] RewriteWindow(byte[] datagram)
    {
        if (ClientWindowOverride is not { } wnd) return datagram;
        for (int off = 0; off + Kcp.Overhead <= datagram.Length;)
        {
            System.Buffers.Binary.BinaryPrimitives.WriteUInt16LittleEndian(datagram.AsSpan(off + 6), wnd);
            int len = (int)System.Buffers.Binary.BinaryPrimitives.ReadUInt32LittleEndian(datagram.AsSpan(off + 20));
            off += Kcp.Overhead + len;
        }
        return datagram;
    }

    /// <summary>One round trip, so the server learns the client's real receive window.</summary>
    public void Handshake()
    {
        Server.Write(new byte[1]);
        DeliverToClient();
        DeliverToServer();
    }

    public void DeliverToClient()
    {
        while (ToClient.Count > 0) Assert.True(Client.OnDatagram(ToClient.Dequeue()));
    }

    public void DeliverToServer()
    {
        while (ToServer.Count > 0) Assert.True(Server.OnDatagram(ToServer.Dequeue()));
    }

    public void Dispose()
    {
        Server.Dispose();
        Client.Dispose();
    }
}
