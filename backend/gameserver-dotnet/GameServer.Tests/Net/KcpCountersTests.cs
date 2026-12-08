using System.Collections;
using System.Reflection;
using GameServer.Net.Transport;

namespace GameServer.Tests.Net;

/// <summary>
/// The diagnostics counters on <see cref="Kcp"/> and <see cref="KcpSession.ReadCounters"/>
/// (#473): queue and buffer depths, the waiting-for-ACK count, the fast versus timeout
/// retransmission split, and the three stream offsets the delivery trace keys on. Everything is
/// driven through an in-process peer pair on a fake clock; nothing sleeps.
/// </summary>
public sealed class KcpCountersTests
{
    /// <summary>Payload bytes per segment under the game profile with no crypto header.</summary>
    private const int Mss = KcpTuning.Mtu - Kcp.Overhead;

    [Fact]
    public void Send_CountsQueuedBytes_IncludingTheStreamTopUp_AndFlushMovesThemToFirstSent()
    {
        var p = new RawKcpPair();

        Assert.Equal(0, p.A.Send(new byte[100]));
        Assert.Equal(0, p.A.Send(new byte[3000]));

        // Stream mode tops the 100-byte segment up to one MSS, then 1774 bytes need two more.
        Assert.Equal(3100, p.A.BytesQueued);
        Assert.Equal(3, p.A.SndQueueCount);
        Assert.Equal(0, p.A.SndBufCount);
        Assert.Equal(0, p.A.UnackedCount);
        Assert.Equal(0, p.A.BytesFirstSent);

        p.A.Flush();
        Assert.Equal(0, p.A.SndQueueCount);
        Assert.Equal(3, p.A.SndBufCount);
        Assert.Equal(3, p.A.UnackedCount);
        Assert.Equal(3100, p.A.BytesFirstSent);
        Assert.Equal(0, p.A.BytesAcked);
        Assert.Equal(3, p.ToB.Count);

        p.DeliverToB();
        p.DeliverToA();

        Assert.Equal(3100, p.A.BytesAcked);
        Assert.Equal(0, p.A.SndBufCount);
        Assert.Equal(0, p.A.UnackedCount);
        Assert.Equal(0, p.A.WaitSnd);
        Assert.Equal(0, p.A.RetransmittedSegments);
        Assert.True(p.A.SmoothedRttMs >= 0);
    }

    [Fact]
    public void FullSendWindow_HoldsTheRestInSndQueue_AndFirstSentStopsAtTheWindow()
    {
        var p = new RawKcpPair();
        p.Handshake();
        // The peer ACKs from inside Input, before its reader drains the segment, so the window
        // it advertises is one short of its 128-segment receive window.
        int wnd = (int)p.A.RemoteWindow;
        Assert.Equal(KcpTuning.RecvWindow - 1, wnd);

        Assert.Equal(0, p.A.Send(new byte[200 * Mss]));
        p.A.Flush();

        Assert.Equal(wnd, p.A.SndBufCount);
        Assert.Equal(200 - wnd, p.A.SndQueueCount);
        Assert.Equal(wnd, p.A.UnackedCount);
        Assert.Equal((long)wnd * Mss + RawKcpPair.HandshakeBytes, p.A.BytesFirstSent);
        Assert.Equal(200L * Mss + RawKcpPair.HandshakeBytes, p.A.BytesQueued);

        // ACKs slide the window: the queued remainder goes out from inside Input.
        p.DeliverToB();
        p.DeliverToA();
        Assert.Equal(p.A.BytesQueued, p.A.BytesFirstSent);
        Assert.Equal(0, p.A.SndQueueCount);

        p.DeliverToB();
        p.DeliverToA();
        Assert.Equal(p.A.BytesQueued, p.A.BytesAcked);
        Assert.Equal(0, p.A.UnackedCount);
        Assert.Equal(0, p.A.WaitSnd);
    }

    [Fact]
    public void SelectiveAcks_LeaveOnlyTheGapUnacked_AndDuplicateAcksCountAsFastRetransmit()
    {
        var p = new RawKcpPair();
        Assert.Equal(0, p.A.Send(new byte[4 * Mss]));
        p.A.Flush();
        Assert.Equal(4, p.ToB.Count);

        p.ToB.Dequeue(); // sn 0 lost
        p.DeliverToB();
        Assert.Equal(3, p.ToA.Count); // one ACK datagram per input (ackNoDelay)

        p.DeliverOneToA(); // ACK sn 1
        Assert.Equal(4, p.A.SndBufCount);
        Assert.Equal(3, p.A.UnackedCount);
        Assert.Equal(0, p.A.BytesAcked);
        Assert.Equal(0, p.A.RetransmittedSegments);

        p.DeliverOneToA(); // ACK sn 2: sn 0 has two duplicates -> fast retransmit
        Assert.Equal(2, p.A.UnackedCount);
        Assert.Equal(1, p.A.FastRetransmits);
        Assert.Equal(0, p.A.TimeoutRetransmits);
        Assert.Equal(1, p.A.RetransmittedSegments);
        Assert.Single(p.ToB);

        p.DeliverOneToA(); // ACK sn 3
        Assert.Equal(1, p.A.UnackedCount);
        Assert.Equal(0, p.A.BytesAcked);

        p.DeliverToB();
        p.DeliverToA();
        Assert.Equal(4L * Mss, p.A.BytesAcked);
        Assert.Equal(0, p.A.UnackedCount);
        Assert.Equal(0, p.A.SndBufCount);
        Assert.Equal(1, p.A.FastRetransmits);
        Assert.Equal(0, p.A.TimeoutRetransmits);
    }

    [Fact]
    public void LostSegmentWithNoLaterAck_IsATimeoutRetransmit()
    {
        var p = new RawKcpPair();
        Assert.Equal(0, p.A.Send(new byte[10]));
        p.A.Update();
        Assert.Single(p.ToB);
        p.ToB.Clear();

        for (int i = 0; i < 100 && p.ToB.Count == 0; i++)
        {
            p.Now += KcpTuning.Interval;
            p.A.Update();
        }

        Assert.Single(p.ToB);
        Assert.Equal(1, p.A.TimeoutRetransmits);
        Assert.Equal(0, p.A.FastRetransmits);
        Assert.Equal(1, p.A.RetransmittedSegments);
        Assert.Equal(10, p.A.BytesFirstSent); // a retransmission is not a first send

        p.DeliverToB();
        p.DeliverToA();
        Assert.Equal(10, p.A.BytesAcked);
        Assert.Equal(0, p.A.UnackedCount);
    }

    [Fact]
    public void LossyPair_SplitsRetransmitsExactly_AndOffsetsConverge()
    {
        var p = new RawKcpPair();
        var rng = new Random(473);
        long target = 400_000;
        long queued = 0;

        for (int step = 0; step < 20_000; step++)
        {
            p.Now += KcpTuning.Interval;
            if (queued < target && step % 3 == 0)
            {
                int n = rng.Next(1, 3000);
                Assert.Equal(0, p.A.Send(new byte[n]));
                queued += n;
                p.A.Flush();
            }
            p.A.Update();
            p.B.Update();
            p.DeliverToB(_ => rng.NextDouble() < 0.25);
            p.DeliverToA(_ => rng.NextDouble() < 0.25);

            Assert.Equal(p.A.FastRetransmits + p.A.TimeoutRetransmits, p.A.RetransmittedSegments);
            Assert.True(p.A.BytesAcked <= p.A.BytesFirstSent);
            Assert.True(p.A.BytesFirstSent <= p.A.BytesQueued);
            Assert.Equal(CountUnackedByWalk(p.A), p.A.UnackedCount);
            Assert.False(p.A.DeadLinkReached);

            if (queued >= target && p.A.WaitSnd == 0) break;
        }

        Assert.Equal(queued, p.A.BytesQueued);
        Assert.Equal(queued, p.A.BytesFirstSent);
        Assert.Equal(queued, p.A.BytesAcked);
        Assert.Equal(0, p.A.UnackedCount);
        Assert.True(p.A.FastRetransmits > 0, "25% loss produced no fast retransmit");
        Assert.True(p.A.TimeoutRetransmits > 0, "25% loss produced no timeout retransmit");
        Assert.Equal(p.A.FastRetransmits + p.A.TimeoutRetransmits, p.A.RetransmittedSegments);
    }

    [Fact]
    public void SessionReadCounters_ReportsEveryField_AndListenerStatsSplitRetransmits()
    {
        using var pair = new KcpSessionPair();
        pair.Ts = 1;
        pair.Server.Write(new byte[3 * Mss]);

        var c = pair.Server.ReadCounters();
        Assert.Equal(3, c.WaitSnd);
        Assert.Equal(KcpTuning.SendWindow, c.SendWindow);
        Assert.Equal(0, c.SndQueue);
        Assert.Equal(3, c.SndBuf);
        Assert.Equal(3, c.Unacked);
        Assert.Equal(3L * Mss, c.BytesQueued);
        Assert.Equal(3L * Mss, c.BytesFirstSent);
        Assert.Equal(0, c.BytesAcked);
        Assert.Equal(0, c.RetransmittedSegments);

        // Lose sn 0: two later ACKs fast-retransmit it.
        pair.ToClient.Dequeue();
        pair.DeliverToClient();
        pair.DeliverToServer();
        // The retransmission is lost too: the RTO has to fire.
        pair.ToClient.Clear();
        for (int i = 0; i < 1000 && pair.ToClient.Count == 0; i++)
        {
            pair.NowMs += KcpTuning.Interval;
            pair.Server.Tick();
        }
        pair.DeliverToClient();
        pair.DeliverToServer();

        c = pair.Server.ReadCounters();
        Assert.Equal(1, c.FastRetransmits);
        Assert.Equal(1, c.TimeoutRetransmits);
        Assert.Equal(2, c.RetransmittedSegments);
        Assert.Equal(3L * Mss, c.BytesAcked);
        Assert.Equal(0, c.Unacked);
        Assert.Equal(0, c.WaitSnd);
        Assert.True(c.SrttMs >= 0);
        Assert.True(c.RtoMs > 0);

        Assert.Equal(1, pair.Stats.FastRetransmits);
        Assert.Equal(1, pair.Stats.TimeoutRetransmits);
        Assert.Equal(2, pair.Stats.SegmentsRetransmitted);
    }

    [Fact]
    public void Unavailable_IsMinusOneEverywhere_AndTheFiveFieldReadingKeepsTraceColumnsFirst()
    {
        var u = KcpSessionCounters.Unavailable;
        Assert.Equal(new KcpSessionCounters(-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1), u);

        var legacy = new KcpSessionCounters(4, 128, 127, 2, 30);
        Assert.Equal(4, legacy.WaitSnd);
        Assert.Equal(128, legacy.SendWindow);
        Assert.Equal(127, legacy.RemoteWindow);
        Assert.Equal(2, legacy.RetransmittedSegments);
        Assert.Equal(30, legacy.RtoMs);
        Assert.Equal(-1, legacy.SndQueue);
        Assert.Equal(-1, legacy.BytesAcked);
    }

    private static readonly FieldInfo SndBufField =
        typeof(Kcp).GetField("_sndBuf", BindingFlags.Instance | BindingFlags.NonPublic)!;

    /// <summary>The O(n) reference the incremental counter must agree with.</summary>
    private static int CountUnackedByWalk(Kcp kcp)
    {
        int n = 0;
        foreach (var seg in (IEnumerable)SndBufField.GetValue(kcp)!)
        {
            var acked = (bool)seg.GetType().GetField("Acked")!.GetValue(seg)!;
            if (!acked) n++;
        }
        return n;
    }
}

/// <summary>
/// Two raw <see cref="Kcp"/> state machines on one fake millisecond clock, with the datagrams
/// between them held in queues so a test decides what arrives and what is lost.
/// </summary>
internal sealed class RawKcpPair
{
    /// <summary>Bytes <see cref="Handshake"/> sends from A.</summary>
    public const int HandshakeBytes = 1;

    private readonly byte[] _scratch = new byte[KcpTuning.MaxMessageSize];

    public uint Now;
    public readonly Kcp A;
    public readonly Kcp B;
    public readonly Queue<byte[]> ToB = new();
    public readonly Queue<byte[]> ToA = new();

    public RawKcpPair()
    {
        A = new Kcp(1, (buf, n) => ToB.Enqueue(buf.AsSpan(0, n).ToArray()), () => Now);
        B = new Kcp(1, (buf, n) => ToA.Enqueue(buf.AsSpan(0, n).ToArray()), () => Now);
        KcpTuning.Apply(A, 0);
        KcpTuning.Apply(B, 0);
    }

    /// <summary>One round trip, so A learns B's real receive window (it starts at 32).</summary>
    public void Handshake()
    {
        A.Send(new byte[HandshakeBytes]);
        A.Flush();
        DeliverToB();
        DeliverToA();
    }

    /// <summary>Delivers every queued datagram to B (minus the dropped ones) and drains B's reader.</summary>
    public void DeliverToB(Func<byte[], bool>? drop = null)
    {
        while (ToB.Count > 0)
        {
            var d = ToB.Dequeue();
            if (drop != null && drop(d)) continue;
            Assert.Equal(0, B.Input(d, ackNoDelay: true));
            while (B.Recv(_scratch) >= 0) { }
        }
    }

    /// <summary>Delivers every queued datagram to A, minus the dropped ones.</summary>
    public void DeliverToA(Func<byte[], bool>? drop = null)
    {
        while (ToA.Count > 0)
        {
            var d = ToA.Dequeue();
            if (drop != null && drop(d)) continue;
            Assert.Equal(0, A.Input(d, ackNoDelay: true));
        }
    }

    /// <summary>Delivers exactly one datagram to A.</summary>
    public void DeliverOneToA() => Assert.Equal(0, A.Input(ToA.Dequeue(), ackNoDelay: true));
}
