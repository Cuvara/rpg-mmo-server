using GameServer.Net;
using GameServer.Snapshot;
using GameServer.Tests.Infrastructure;
using GameServer.World;
using RpgMmo.Wire.V1;
using Shared.GameLogic.Components;
using Xunit.Abstractions;

namespace GameServer.Tests.Snapshot;

/// <summary>
/// The snapshot path's per-tick allocation, and the guard that keeps it down.
///
/// <para><b>Why a paired A/B in one process.</b> Both arms run in the same binary over
/// the same inputs, so the comparison cannot be confounded by build, machine or day —
/// the failure mode of quoting a "before" measured on a tree that no longer exists.
/// Arm A rebuilds the pre-change shape by hand (a fresh <c>EntitySnapshot</c> per entity
/// per viewer, then <c>ToByteArray</c> twice and a framed copy); arm B is the shipped
/// path (pooled entities, reused serialization buffers).</para>
///
/// <para><b>Allocation only, deliberately.</b> No wall-clock assertion: this host's
/// spread on an unchanged binary is wide enough to swallow the effect, and the claim
/// being made is about garbage, not latency.</para>
///
/// <para><b>What makes this a guard rather than a benchmark.</b> The thresholds are
/// generous — they exist to fail if pooling is removed or quietly defeated (say by a
/// caller that starts holding messages across encodes, forcing a copy back), not to pin
/// an exact byte count that a runtime upgrade could move.</para>
/// </summary>
public class SnapshotAllocationTests(ITestOutputHelper output)
{
    private const int Keyframe = 30;
    private const int Ticks = 60;

    /// <summary>Entities visible to one viewer — the AOI slice, not the whole map.</summary>
    private const int VisiblePerViewer = 40;

    private static EntityState[] MakeWorld(int count, int tick)
    {
        var world = new EntityState[count];
        for (int i = 0; i < count; i++)
        {
            // Move every entity a little each tick, so deltas are non-empty and the
            // measurement is not of an idle stream that would flatter either arm.
            world[i] = TestHelpers.CreatePlayer(
                $"player-{i:D4}", x: i * 0.25f + tick * 0.1f, y: i * 0.5f - tick * 0.05f);
        }
        return world;
    }

    /// <summary>The pre-change shape: everything fresh, every tick.</summary>
    private static EntityState[][] PrebuiltWorlds()
    {
        // Built once, outside every measured region: the harness's own world-building
        // garbage would otherwise be counted against all three arms and flatter the two
        // that allocate least.
        var worlds = new EntityState[Ticks][];
        for (int t = 0; t < Ticks; t++) worlds[t] = MakeWorld(VisiblePerViewer, t);
        return worlds;
    }

    private static long MeasureLegacy(int viewers)
    {
        var states = new SnapshotDeltaState[viewers];
        for (int v = 0; v < viewers; v++) states[v] = new SnapshotDeltaState();
        var worlds = PrebuiltWorlds();

        // Warm up so first-call JIT and dictionary growth are not counted as steady state.
        RunLegacy(states, worlds, viewers, warmup: true);
        long before = GC.GetAllocatedBytesForCurrentThread();
        RunLegacy(states, worlds, viewers, warmup: false);
        return (GC.GetAllocatedBytesForCurrentThread() - before) / Ticks;
    }

    private static void RunLegacy(SnapshotDeltaState[] states, EntityState[][] worlds, int viewers, bool warmup)
    {
        int ticks = warmup ? 5 : Ticks;
        for (int t = 0; t < ticks; t++)
        {
            var world = worlds[t % worlds.Length];
            for (int v = 0; v < viewers; v++)
            {
                // Delta bookkeeping still comes from the real encoder — the arm under
                // study is what happens to the message afterwards, plus the per-entity
                // objects, which is what the legacy copy below reproduces.
                var snap = states[v].Encode(
                    (ulong)t, 0, world.AsSpan(), Keyframe, intern: true);

                var legacy = new SnapshotMessage
                {
                    Tick = snap.Tick, AckTick = snap.AckTick, Full = snap.Full
                };
                foreach (var e in snap.Entities)
                {
                    legacy.Entities.Add(new EntitySnapshot
                    {
                        Id = e.Id, Handle = e.Handle, X = e.X, Y = e.Y,
                        Hp = e.Hp, MaxHp = e.MaxHp, Type = e.Type, TypeName = e.TypeName
                    });
                }
                foreach (string r in snap.Removed) legacy.Removed.Add(r);

                byte[] frame = WireProtocol.Encode(
                    WireProtocol.NewEnvelope(MsgType.Snapshot, legacy, WireEncoding.Proto));
                if (frame.Length == 0) throw new InvalidOperationException("empty frame");
            }
        }
    }

    /// <summary>The shipped path: pooled entities, reused buffers.</summary>
    private static long MeasurePooled(int viewers)
    {
        var states = new SnapshotDeltaState[viewers];
        var writers = new SnapshotFrameWriter[viewers];
        for (int v = 0; v < viewers; v++)
        {
            states[v] = new SnapshotDeltaState();
            writers[v] = new SnapshotFrameWriter();
        }
        var worlds = PrebuiltWorlds();

        RunPooled(states, writers, worlds, viewers, warmup: true);
        long before = GC.GetAllocatedBytesForCurrentThread();
        RunPooled(states, writers, worlds, viewers, warmup: false);
        return (GC.GetAllocatedBytesForCurrentThread() - before) / Ticks;
    }

    private static void RunPooled(
        SnapshotDeltaState[] states, SnapshotFrameWriter[] writers, EntityState[][] worlds, int viewers, bool warmup)
    {
        int ticks = warmup ? 5 : Ticks;
        for (int t = 0; t < ticks; t++)
        {
            var world = worlds[t % worlds.Length];
            for (int v = 0; v < viewers; v++)
            {
                var snap = states[v].Encode(
                    (ulong)t, 0, world.AsSpan(), Keyframe, intern: true);
                var frame = writers[v].WriteFrame((byte)MsgType.Snapshot, snap);
                if (frame.Length == 0) throw new InvalidOperationException("empty frame");
            }
        }
    }

    /// <summary>
    /// Middle arm: pooled entities, but the old <c>ToByteArray</c> serialization. Reported
    /// so the two changes can be attributed separately rather than credited as one number.
    /// </summary>
    private static long MeasurePooledEntitiesOnly(int viewers)
    {
        var states = new SnapshotDeltaState[viewers];
        for (int v = 0; v < viewers; v++) states[v] = new SnapshotDeltaState();
        var worlds = PrebuiltWorlds();

        RunPooledEntitiesOnly(states, worlds, viewers, warmup: true);
        long before = GC.GetAllocatedBytesForCurrentThread();
        RunPooledEntitiesOnly(states, worlds, viewers, warmup: false);
        return (GC.GetAllocatedBytesForCurrentThread() - before) / Ticks;
    }

    private static void RunPooledEntitiesOnly(SnapshotDeltaState[] states, EntityState[][] worlds, int viewers, bool warmup)
    {
        int ticks = warmup ? 5 : Ticks;
        for (int t = 0; t < ticks; t++)
        {
            var world = worlds[t % worlds.Length];
            for (int v = 0; v < viewers; v++)
            {
                var snap = states[v].Encode((ulong)t, 0, world.AsSpan(), Keyframe, intern: true);
                byte[] frame = WireProtocol.Encode(
                    WireProtocol.NewEnvelope(MsgType.Snapshot, snap, WireEncoding.Proto));
                if (frame.Length == 0) throw new InvalidOperationException("empty frame");
            }
        }
    }

    [Theory]
    [InlineData(50)]
    [InlineData(200)]
    public void PooledPath_AllocatesFarLessPerTick(int viewers)
    {
        long legacy = MeasureLegacy(viewers);
        long entitiesOnly = MeasurePooledEntitiesOnly(viewers);
        long pooled = MeasurePooled(viewers);

        output.WriteLine(
            $"{viewers} viewers x {VisiblePerViewer} visible: legacy {legacy:N0} B/tick, " +
            $"pooled-entities-only {entitiesOnly:N0} B/tick, " +
            $"pooled+reused-buffers {pooled:N0} B/tick, " +
            $"{(legacy == 0 ? 0 : 100.0 * pooled / legacy):F1}% of legacy");

        // Generous: the point is that per-entity and per-frame garbage is gone, not an
        // exact figure. Anything near parity means pooling was removed or defeated.
        Assert.True(pooled < legacy / 4,
            $"expected the pooled path to allocate far less; legacy {legacy}, pooled {pooled}");
    }

    /// <summary>
    /// Steady-state delta encode and frame write allocate exactly zero bytes, on every
    /// measured call, for protocol 2 and protocol 3 peers.
    /// </summary>
    /// <remarks>
    /// <para><b>Why this test used to flake, and what fixed it.</b> CI run 48127387822
    /// (attempt 1) failed once with "50 viewers, v3, encode 7848 B, frame 0 B" and passed on
    /// rerun. The 7848 B was not an object the encoder allocated. It was the unused tail of
    /// this thread's allocation context, credited to the counter by a background GC: at the
    /// end of <c>gc_heap::background_mark_phase</c> the runtime calls
    /// <c>repair_allocation_contexts(FALSE)</c>, whose <c>void_allocation</c> zeroes every
    /// thread's <c>alloc_ptr</c>/<c>alloc_limit</c> without subtracting the tail from
    /// <c>alloc_bytes</c>. <see cref="GC.GetAllocatedBytesForCurrentThread"/> is
    /// <c>alloc_bytes - (alloc_limit - alloc_ptr)</c>, so it jumps by that tail on a thread
    /// that allocated nothing. Full mechanism and source references: <see cref="ThreadAllocation"/>
    /// (SC-003). This test was missed by the SC-003 sweep because it read the counter per call
    /// with no empty-context start. It failed only when a background GC, triggered by other
    /// test classes allocating in parallel, finished its mark phase inside this window before
    /// any blocking GC had emptied the context the balanced way.</para>
    /// <para><b>How that was proved.</b> A scratch copy of this test (not committed) ran on
    /// .NET 10.0.11 Release with forced background GCs from a helper thread
    /// (<c>GC.Collect(2, Forced, blocking: false)</c> in a loop). Without an empty-context start,
    /// 20 of 60 windows failed, each with a single jump of 8192 B minus the bytes the thread
    /// had allocated into its current context before the window (6472, 1672, 7240, 4424, 776 B),
    /// split arbitrarily between encode and frame. With <see cref="ThreadAllocation.Begin"/> as
    /// the last statement before the window, 0 of 60 windows failed although every one of
    /// them overlapped a gen2 GC. Allocating a 4000 B array after the empty-context start
    /// brought the failure back as one jump of 4200 B (8192 - 3992), which is the voided tail
    /// that the mechanism predicts. With <c>DOTNET_gcConcurrent=0</c> the unfixed loop also
    /// read 0 of 180. Tiered JIT, Dynamic PGO, pool growth and the tick counter going back
    /// from 102 to 23 were ruled out: the voided-tail jump explains every observed value,
    /// and the empty-context start alone removes the failures while those factors are unchanged.</para>
    /// <para><b>Why the assertion is not weakened.</b> The window still asserts exactly zero
    /// for encode and frame on every call. <c>void_allocation</c> returns early on an empty
    /// context, and nothing in the window allocates, so the context stays empty and cannot be
    /// inflated. A real allocation inside the window refills the context and is still counted
    /// as at least its own size, so it still fails this test.</para>
    /// </remarks>
    [Theory]
    [InlineData(50, 0)]
    [InlineData(200, 0)]
    [InlineData(500, 0)]
    [InlineData(50, 3)]
    [InlineData(200, 3)]
    [InlineData(500, 3)]
    public void DeltaEncodeAndFrameWrite_AllocateNothingAfterWarmup(int viewers, uint peerProtocolVersion)
    {
        const int Calls = 60;
        const int WarmupCalls = 100;
        var states = new SnapshotDeltaState[viewers];
        var writers = new SnapshotFrameWriter[viewers];
        for (int i = 0; i < viewers; i++)
        {
            states[i] = new SnapshotDeltaState { PeerProtocolVersion = peerProtocolVersion };
            states[i].RequestFull();
            writers[i] = new SnapshotFrameWriter();
        }

        var views = new EntityView[VisiblePerViewer];
        for (int i = 0; i < views.Length; i++)
        {
            views[i] = new EntityView(i + 1, $"player-{i:D4}", "player",
                new Vec2(i, i * 0.5f), 100, 100, 5f, 1,
                global::Shared.GameLogic.Components.EntityAction.Moving, 1);
        }

        // Allocate pools and buffers first (the keyframe at tick 2 sizes every per-viewer
        // pool), then run delta calls so the encode and frame methods have been called many
        // times before the window. This warmup was not the cause of the CI flake (see remarks).
        RunDeltaEncodeAndFrame(states, writers, views, 2);
        for (int i = 0; i < WarmupCalls; i++)
            RunDeltaEncodeAndFrame(states, writers, views, (ulong)i + 3);

        long encodeBytes = 0;
        long frameBytes = 0;

        // Last statement before the window, with nothing allocating after it: empty this
        // thread's allocation context the balanced way, so a background GC that ends its mark
        // phase during the window has no unused tail to credit to the counter (SC-003).
        // Every per-call read below then sees only what the call itself allocated.
        ThreadAllocation.Begin();
        for (int tick = 0; tick < Calls; tick++)
        {
            for (int viewer = 0; viewer < viewers; viewer++)
            {
                for (int entity = 0; entity < views.Length; entity++)
                {
                    ref EntityView view = ref views[entity];
                    view = new EntityView(view.Key, view.Id, view.Type,
                        new Vec2(view.Position.X + 0.125f, view.Position.Y),
                        view.Hp, view.MaxHp, view.Speed, view.FacingBrad, view.Action, view.ActionSeq,
                        view.Z, view.VelX, view.VelY, view.VelZ, view.OwnerId, view.OwnerKey,
                        view.SpawnSeq, view.StatsVersion, view.StatusesVersion);
                }

                long before = GC.GetAllocatedBytesForCurrentThread();
                SnapshotMessage snapshot = states[viewer].Encode(
                    (ulong)tick + 23, (ulong)tick + 23, views.AsSpan(),
                    keyframeInterval: int.MaxValue, intern: true);
                long afterEncode = GC.GetAllocatedBytesForCurrentThread();
                _ = writers[viewer].WriteFrame((byte)MsgType.Snapshot, snapshot);
                long afterFrame = GC.GetAllocatedBytesForCurrentThread();
                encodeBytes += afterEncode - before;
                frameBytes += afterFrame - afterEncode;
            }
        }

        output.WriteLine($"{viewers} viewers x {VisiblePerViewer} visible, v{peerProtocolVersion}, {Calls} changed deltas: " +
                         $"encode {encodeBytes} B, frame {frameBytes} B");
        Assert.Equal(0L, encodeBytes);
        Assert.Equal(0L, frameBytes);
    }

    private static void RunDeltaEncodeAndFrame(
        SnapshotDeltaState[] states, SnapshotFrameWriter[] writers, EntityView[] views, ulong tick)
    {
        for (int viewer = 0; viewer < states.Length; viewer++)
        {
            SnapshotMessage snapshot = states[viewer].Encode(
                tick, tick, views.AsSpan(), keyframeInterval: int.MaxValue, intern: true);
            _ = writers[viewer].WriteFrame((byte)MsgType.Snapshot, snapshot);
        }
    }

    /// <summary>
    /// The reused-buffer writer must produce exactly the bytes the allocating path did.
    /// <see cref="SnapshotByteIdentityTests"/> guards the message contents; this guards
    /// the framing and envelope wrapping, which that test does not reach because it
    /// frames through <see cref="WireProtocol.Encode"/> itself.
    /// </summary>
    [Fact]
    public void WriteFrame_IsByteIdenticalToTheAllocatingPath()
    {
        var state = new SnapshotDeltaState();
        var writer = new SnapshotFrameWriter();

        for (int t = 0; t < 40; t++)
        {
            var world = MakeWorld(12, t);
            var snap = state.Encode((ulong)t, (ulong)t, world.AsSpan(), Keyframe, intern: true);

            byte[] expected = WireProtocol.Encode(
                WireProtocol.NewEnvelope(MsgType.Snapshot, snap, WireEncoding.Proto));
            byte[] actual = writer.WriteFrame((byte)MsgType.Snapshot, snap).ToArray();

            Assert.Equal(expected, actual);
        }
    }

    /// <summary>
    /// Reuse must not leak state between snapshots: an entity that stops being interned,
    /// or one whose id was written once, must not carry a stale field into a later frame.
    /// This is the failure a pool introduces and a fresh object cannot.
    /// </summary>
    [Fact]
    public void PooledEntities_CarryNoStaleFieldsBetweenTicks()
    {
        var state = new SnapshotDeltaState();

        // Keyframe: both id and handle are written for every entity.
        var world = MakeWorld(3, 0);
        var full = state.Encode(1, 0, world.AsSpan(), Keyframe, intern: true);
        Assert.True(full.Full);
        Assert.All(full.Entities, e => Assert.False(string.IsNullOrEmpty(e.Id)));

        // Delta with the same entities moved: handles only, no ids re-sent.
        var moved = MakeWorld(3, 1);
        var delta = state.Encode(2, 0, moved.AsSpan(), Keyframe, intern: true);
        Assert.False(delta.Full);
        Assert.NotEmpty(delta.Entities);
        Assert.All(delta.Entities, e =>
        {
            Assert.True(string.IsNullOrEmpty(e.Id), $"stale id '{e.Id}' survived pooling");
            Assert.NotEqual(0u, e.Handle);
        });
    }
}
