using System.Collections.Concurrent;
using System.Net;
using System.Net.Sockets;
using Microsoft.Extensions.Logging.Abstractions;
using GameServer.Agones;
using GameServer.Net;
using GameServer.Net.Transport;
using GameServer.Observability;
using GameServer.Persistence;
using GameServer.Registry;
using GameServer.Server;
using GameServer.Tests.Infrastructure;
using Shared.GameLogic.Components;

namespace GameServer.Tests.Server;

/// <summary>
/// The two mode-gated lifecycle behaviours of a dungeon instance (ADR-26 decisions 6
/// and 8): it never joins the map index, and it ends its own process once the party has
/// left for good.
///
/// <para>These use a short hold TTL rather than sleeping out the real 60s dungeon window.
/// That is possible because the window now comes from <c>ServerOptions.HoldTtl</c> alone —
/// it used to be hardcoded to 60s for dungeon mode, which made this untestable.</para>
/// </summary>
public class DungeonInstanceTests
{
    private const string JoinSecret = "dungeon-test-secret";
    private const string ServerId = "gs-dungeon";
    private static readonly TimeSpan ShortHold = TimeSpan.FromMilliseconds(400);

    /// <summary>
    /// What <c>Program.cs</c> falls back to when no map id is configured —
    /// <c>--map-id ?? GAMESERVER_MAP_ID ?? "map_01"</c> — which is exactly what a dungeon
    /// fleet pod gets, because that fleet pins no map id on purpose.
    /// </summary>
    private const string FallbackMapId = "map_01";

    // ── Decision 8: registration scope ──────────────────────────────────────

    /// <summary>
    /// A dungeon host narrows its own registration, whatever the options say. The mode is
    /// the authority, not the composition root: an instance in the map index would be
    /// handed to an unrelated player by <c>FindServer</c>.
    /// </summary>
    [Fact]
    public async Task DungeonHost_RegistersTheHashOnly()
    {
        var registry = new RecordingRegistry();
        await using var h = await Harness.StartAsync(mode: "dungeon", registry: registry);

        await h.WaitForAsync(() => registry.LastScope != null);
        Assert.Equal(RegistrationScope.HashOnly, registry.LastScope);
    }

    /// <summary>
    /// The fleet case (#334). A dungeon fleet pins no <c>GAMESERVER_MAP_ID</c>, so
    /// <c>Program.cs</c>'s fallback hands the pod <c>map_01</c> — the map fleet's own id.
    /// The scope must still be <c>HashOnly</c>: what keeps a dungeon out of the map index
    /// is the MODE, never the map id it happens to be carrying.
    /// </summary>
    [Fact]
    public async Task DungeonHost_CarryingTheFallbackMapId_StillRegistersTheHashOnly()
    {
        var registry = new RecordingRegistry();
        await using var h = await Harness.StartAsync(
            mode: "dungeon", registry: registry, mapId: FallbackMapId);

        await h.WaitForAsync(() => registry.LastScope != null);
        Assert.Equal(RegistrationScope.HashOnly, registry.LastScope);

        // And it really did carry that map id — otherwise this would pass against a host
        // that had simply been given a different one.
        Assert.True(registry.Registered.TryPeek(out var info));
        Assert.Equal(FallbackMapId, info!.MapId);
    }

    /// <summary>The control: a map server still indexes itself, the same as ever.</summary>
    [Fact]
    public async Task MapHost_StillRegistersIntoTheMapIndex()
    {
        var registry = new RecordingRegistry();
        await using var h = await Harness.StartAsync(mode: "map", registry: registry);

        await h.WaitForAsync(() => registry.LastScope != null);
        Assert.Equal(RegistrationScope.MapIndexed, registry.LastScope);
    }

    /// <summary>
    /// A dungeon pod still publishes the hash with its address — the gateway allocates the
    /// pod and then waits for exactly this entry to learn where to send the party.
    /// </summary>
    [Fact]
    public async Task DungeonHost_StillPublishesItsAddress()
    {
        var registry = new RecordingRegistry();
        await using var h = await Harness.StartAsync(mode: "dungeon", registry: registry);

        await h.WaitForAsync(() => registry.Registered.Count > 0);
        Assert.True(registry.Registered.TryPeek(out var info));
        Assert.Equal(ServerId, info!.ServerId);
        Assert.False(string.IsNullOrWhiteSpace(info.Addr));
    }

    // ── Decision 6: the shutdown rule, as a pure function ────────────────────

    /// <summary>
    /// Every condition of the rule, including the three that are races against a live
    /// host. <c>true</c> only for a dungeon that has had a player, has none now, and has
    /// no reconnect hold still running.
    /// </summary>
    [Theory]
    // isDungeon, everHadPlayer, connections, pendingHolds, expected
    [InlineData(true, true, 0, 0, true)]    // the one case that shuts down
    [InlineData(false, true, 0, 0, false)]  // a map server is long-lived by definition
    [InlineData(true, false, 0, 0, false)]  // never had a player: a pod waiting for its party
    [InlineData(true, true, 1, 0, false)]   // somebody is still playing
    [InlineData(true, true, 0, 1, false)]   // somebody is still inside their hold window
    [InlineData(true, true, 2, 3, false)]
    [InlineData(false, false, 0, 0, false)]
    public void ShouldShutdownEmptyInstance_IsTrueOnlyForAFinishedDungeon(
        bool isDungeon, bool everHadPlayer, int connections, int pendingHolds, bool expected)
    {
        Assert.Equal(
            expected,
            GameServerHost.ShouldShutdownEmptyInstance(isDungeon, everHadPlayer, connections, pendingHolds));
    }

    [Theory]
    [InlineData("dungeon", true)]
    [InlineData("Dungeon", true)]
    [InlineData("DUNGEON", true)]
    [InlineData("map", false)]
    [InlineData("", false)]
    [InlineData(null, false)]
    public void IsDungeonMode_RecognisesTheModeCaseInsensitively(string? mode, bool expected) =>
        Assert.Equal(expected, GameServerHost.IsDungeonMode(mode));

    // ── Decision 6: the rule against a live host ─────────────────────────────

    /// <summary>
    /// The last member leaves, their hold expires with no reconnect, and the pod reports
    /// <c>Shutdown</c> to the sidecar and ends its own run. A pod that outlived its party
    /// could never be allocated again — the gateway's key is the party.
    /// </summary>
    [Fact]
    public async Task LastMemberLeaving_ShutsTheInstanceDown()
    {
        var agones = new RecordingAgonesSdk();
        await using var h = await Harness.StartAsync(mode: "dungeon", agones: agones);

        (await h.JoinAsync("delver-1")).Dispose();

        await h.WaitForShutdownAsync();
        Assert.Equal(1, agones.ShutdownCalls);
    }

    /// <summary>
    /// A map server in the same shape stays up. This is what stops the test above passing
    /// against a server that simply shuts down whenever it empties.
    /// </summary>
    [Fact]
    public async Task MapServerEmptying_DoesNotShutDown()
    {
        var agones = new RecordingAgonesSdk();
        await using var h = await Harness.StartAsync(mode: "map", agones: agones);

        (await h.JoinAsync("wanderer-1")).Dispose();
        await h.WaitForAsync(() => h.Server.EntityCount == 0);

        await h.AssertStaysUpAsync();
        Assert.Equal(0, agones.ShutdownCalls);
    }

    /// <summary>
    /// A pod that has never had a player must sit still. It was allocated for a party that
    /// has not dialled in yet; shutting down at boot would race the party to its own
    /// instance.
    /// </summary>
    [Fact]
    public async Task InstanceThatNeverHadAPlayer_DoesNotShutDownAtBoot()
    {
        var agones = new RecordingAgonesSdk();
        await using var h = await Harness.StartAsync(mode: "dungeon", agones: agones);

        Assert.False(h.Server.EverHadPlayer);
        await h.AssertStaysUpAsync();
        Assert.Equal(0, agones.ShutdownCalls);

        // And it is still serving: the party can still arrive.
        using var late = await h.JoinAsync("late-arrival");
        Assert.Equal(1, h.Server.EntityCount);
    }

    /// <summary>
    /// Reconnecting inside the hold window cancels the shutdown — a dropped mobile
    /// connection must not destroy the party's instance.
    /// </summary>
    [Fact]
    public async Task ReconnectInsideTheHold_CancelsTheShutdown()
    {
        var agones = new RecordingAgonesSdk();
        await using var h = await Harness.StartAsync(
            mode: "dungeon", agones: agones, hold: TimeSpan.FromSeconds(10));

        (await h.JoinAsync("delver-flaky")).Dispose();
        await h.WaitForAsync(() => h.Server.PendingHolds == 1);

        using var again = await h.JoinAsync("delver-flaky");
        Assert.Equal(0, h.Server.PendingHolds);

        await h.AssertStaysUpAsync();
        Assert.Equal(0, agones.ShutdownCalls);
        Assert.Equal(1, h.Server.EntityCount);
    }

    /// <summary>
    /// Two members leaving together, staggered so that the FIRST hold expires while the
    /// second is still running. At that moment the instance has no connections at all and
    /// one pending hold — the only thing that may keep it alive is the hold — and it must
    /// stay up. Then the second hold expires and the pod finishes.
    ///
    /// <para>The stagger is half the hold window, so the first expiry lands a full half
    /// window before the second and the assertion is not a photo finish.</para>
    /// </summary>
    [Fact]
    public async Task FirstHoldExpiring_DoesNotShutDownWhileTheSecondIsStillHeld()
    {
        var agones = new RecordingAgonesSdk();
        // Wide, because both assertions below are about WHEN something happens and this
        // suite shares a box with the load-bearing integration tests.
        var hold = TimeSpan.FromSeconds(5);
        await using var h = await Harness.StartAsync(mode: "dungeon", agones: agones, hold: hold);

        var first = await h.JoinAsync("delver-a");
        var second = await h.JoinAsync("delver-b");

        first.Dispose();
        await h.WaitForAsync(() => h.Server.PendingHolds == 1);

        // Stagger the second departure by half a hold window. Without this the two holds
        // are armed milliseconds apart and expire milliseconds apart, and the moment under
        // test — one member out, one still held — is too short to observe.
        await Task.Delay(hold / 2);

        // Both are now gone from the server's point of view: no connections, two holds.
        second.Dispose();
        await h.WaitForAsync(() => h.Server.PendingHolds == 2);

        // The first member's hold expires and takes their entity with it...
        await h.WaitForAsync(() => h.Server.EntityCount == 1, TimeSpan.FromSeconds(60));

        // ...and here is the case under test: nobody is connected, but the second member
        // is still inside their reconnect window, so the instance must NOT end.
        Assert.Equal(1, h.Server.PendingHolds);
        Assert.Equal(0, agones.ShutdownCalls);
        Assert.False(h.Server.ShutdownStarted);
        Assert.False(h.RunTaskCompleted);

        // Once that window lapses too, the pod finishes on its own.
        await h.WaitForShutdownAsync(TimeSpan.FromSeconds(60));
        Assert.Equal(1, agones.ShutdownCalls);
    }

    // ── The join deadline: the allocation leak (ADR-26 consequence) ──────────

    /// <summary>
    /// The deadline rule as a pure function. It is the exact complement of decision 6 on
    /// <c>everHadPlayer</c>, plus a handshake guard and an off switch.
    /// </summary>
    [Theory]
    // isDungeon, everHadPlayer, pendingHandshakes, waitedMs, deadlineMs, expected
    [InlineData(true, false, 0, 1000, 1000, true)]   // the one case that releases the pod
    [InlineData(true, false, 0, 1001, 1000, true)]   // and every case past it
    [InlineData(true, false, 0, 999, 1000, false)]   // not one tick early
    [InlineData(true, false, 0, 0, 1000, false)]     // freshly allocated: wait
    [InlineData(false, false, 0, 5000, 1000, false)] // a map server is allocated for nobody in particular
    [InlineData(true, true, 0, 5000, 1000, false)]   // had a player: decision 6's business, never this one
    [InlineData(true, false, 1, 5000, 1000, false)]  // the party is mid-handshake RIGHT NOW
    [InlineData(true, false, 3, 5000, 1000, false)]
    [InlineData(true, false, 0, 5000, 0, false)]     // deadline 0 disables the mechanism
    [InlineData(true, false, 0, 5000, -1, false)]    // as does a negative one
    public void ShouldShutdownUnjoinedInstance_IsTrueOnlyForAnExpiredUnjoinedDungeon(
        bool isDungeon, bool everHadPlayer, int pendingHandshakes,
        int waitedMs, int deadlineMs, bool expected)
    {
        Assert.Equal(
            expected,
            GameServerHost.ShouldShutdownUnjoinedInstance(
                isDungeon, everHadPlayer, pendingHandshakes,
                TimeSpan.FromMilliseconds(waitedMs), TimeSpan.FromMilliseconds(deadlineMs)));
    }

    /// <summary>
    /// The proof that the new path cannot weaken decision 6: over the whole cross product of
    /// their shared inputs, the two rules are never both true. Decision 6 requires
    /// <c>everHadPlayer</c>, the deadline requires its negation, so a pod mid-run and a pod
    /// that emptied after a real run are decided by decision 6 alone — exactly as before this
    /// change existed.
    /// </summary>
    [Fact]
    public void TheTwoShutdownRules_AreMutuallyExclusive()
    {
        foreach (bool isDungeon in new[] { true, false })
        foreach (bool everHadPlayer in new[] { true, false })
        foreach (int connections in new[] { 0, 1, 4 })
        foreach (int pendingHolds in new[] { 0, 1, 3 })
        foreach (int pendingHandshakes in new[] { 0, 1 })
        foreach (int waitedMs in new[] { 0, 500, 5000 })
        foreach (int deadlineMs in new[] { 0, 1000 })
        {
            bool decisionSix = GameServerHost.ShouldShutdownEmptyInstance(
                isDungeon, everHadPlayer, connections, pendingHolds);
            bool deadline = GameServerHost.ShouldShutdownUnjoinedInstance(
                isDungeon, everHadPlayer, pendingHandshakes,
                TimeSpan.FromMilliseconds(waitedMs), TimeSpan.FromMilliseconds(deadlineMs));

            Assert.False(decisionSix && deadline,
                $"both rules fired for isDungeon={isDungeon} everHadPlayer={everHadPlayer} " +
                $"connections={connections} holds={pendingHolds} handshakes={pendingHandshakes} " +
                $"waited={waitedMs}ms deadline={deadlineMs}ms");
        }
    }

    /// <summary>
    /// The poll interval tracks the deadline so a short one is still observed with
    /// resolution to spare, is capped at a second so a 90s wait is not a busy loop, and is
    /// floored so a pathological deadline cannot spin.
    /// </summary>
    [Theory]
    [InlineData(90_000, 1000)]  // capped at 1s
    [InlineData(4_000, 1000)]   // exactly at the cap
    [InlineData(2_000, 500)]    // a quarter
    [InlineData(400, 100)]
    [InlineData(100, 50)]       // floored
    [InlineData(4, 50)]         // floored hard
    public void JoinDeadlinePollInterval_TracksTheDeadlineWithinBounds(int deadlineMs, int expectedMs) =>
        Assert.Equal(
            TimeSpan.FromMilliseconds(expectedMs),
            GameServerHost.JoinDeadlinePollInterval(TimeSpan.FromMilliseconds(deadlineMs)));

    /// <summary>
    /// <b>The leak, closed.</b> A dungeon pod that is allocated and never joined releases
    /// itself once the deadline lapses — and, the other half of the assertion, <b>not
    /// before</b>. Without the "not before" leg this would pass against a pod that shut down
    /// at boot, which is the exact regression <c>everHadPlayer</c> was added to prevent.
    /// </summary>
    [Fact]
    public async Task InstanceThatIsNeverJoined_ReleasesItselfAfterTheDeadline()
    {
        var agones = new RecordingAgonesSdk();
        var deadline = TimeSpan.FromSeconds(3);
        await using var h = await Harness.StartAsync(
            mode: "dungeon", agones: agones, joinDeadline: deadline);

        // Not before. A third of the deadline in, the pod must still be waiting for its
        // party — this is the boot case the old rule protects.
        await Task.Delay(deadline / 3);
        Assert.False(h.Server.EverHadPlayer);
        Assert.False(h.Server.ShutdownStarted, "the instance gave up before its deadline");
        Assert.Equal(0, agones.ShutdownCalls);

        // And after: it reports Shutdown to the sidecar and ends its own run, so Agones can
        // reclaim the replica instead of holding it Allocated forever.
        await h.WaitForShutdownAsync(TimeSpan.FromSeconds(60));
        Assert.Equal(1, agones.ShutdownCalls);
        Assert.False(h.Server.EverHadPlayer);
    }

    /// <summary>
    /// The control for the two tests that drive the deadline with <see cref="ManualClock"/>.
    /// The deadline is an hour, which real time cannot reach inside a test run, so the only
    /// thing that can release the instance is the injected clock passing it. A watcher that
    /// ignored the injected clock would stay up forever and fail the last assertion.
    /// </summary>
    [Fact]
    public async Task InstanceThatIsNeverJoined_ReleasesItselfWhenTheClockPassesTheDeadline()
    {
        var agones = new RecordingAgonesSdk();
        var deadline = TimeSpan.FromHours(1);
        var clock = new ManualClock();
        await using var h = await Harness.StartAsync(
            mode: "dungeon", agones: agones, joinDeadline: deadline, joinClock: clock);

        // The clock has not reached the deadline: the instance stays up.
        await h.AssertStaysUpAsync();
        Assert.Equal(0, agones.ShutdownCalls);

        clock.Set(deadline);
        await h.WaitForShutdownAsync(TimeSpan.FromSeconds(60));
        Assert.Equal(1, agones.ShutdownCalls);
        Assert.False(h.Server.EverHadPlayer);
    }

    /// <summary>A deadline clock the test advances by hand; it reads zero until it is set.</summary>
    private sealed class ManualClock : TimeProvider
    {
        private long _ticks;

        public override long TimestampFrequency => TimeSpan.TicksPerSecond;

        public override long GetTimestamp() => Interlocked.Read(ref _ticks);

        public void Set(TimeSpan value) => Interlocked.Exchange(ref _ticks, value.Ticks);
    }

    /// <summary>
    /// <b>A pod mid-run is never killed by the deadline.</b> The player is still connected
    /// long after a deadline that has lapsed several times over; the instance must not
    /// notice. This is the failure that would destroy a live party's dungeon.
    /// </summary>
    [Fact]
    public async Task InstanceMidRun_IsNeverKilledByTheDeadline()
    {
        var agones = new RecordingAgonesSdk();
        var deadline = TimeSpan.FromMilliseconds(200);
        var clock = new ManualClock();
        await using var h = await Harness.StartAsync(
            mode: "dungeon", agones: agones,
            hold: TimeSpan.FromSeconds(30),
            joinDeadline: deadline, joinClock: clock);

        // The join runs against a clock that has not started, so no host stall can make the
        // deadline fire under it: with a real 200ms clock the instance released itself, as it
        // should, whenever the join took longer than that, and the join reply read null (#515).
        using var delver = await h.JoinAsync("delver-mid-run");
        Assert.True(h.Server.EverHadPlayer);

        // The deadline now lapses several times over, by the clock rather than by sleeping.
        clock.Set(deadline * 10);
        await h.AssertStaysUpAsync();
        Assert.Equal(0, agones.ShutdownCalls);
        Assert.Equal(1, h.Server.EntityCount);
    }

    /// <summary>
    /// <b>A pod that had a player and emptied follows decision 6, not the deadline.</b> The
    /// deadline here is far shorter than the reconnect hold, so if the two paths were not
    /// mutually exclusive the pod would die while the member was still inside their window —
    /// a dropped mobile connection destroying the party's instance.
    ///
    /// <para>The shutdown that does eventually happen is decision 6's: it lands when the
    /// HOLD expires, not when the deadline did.</para>
    /// </summary>
    [Fact]
    public async Task InstanceThatEmptied_FollowsDecisionSixAndNotTheDeadline()
    {
        var agones = new RecordingAgonesSdk();
        // The hold runs on real time and is the one clock this test cannot inject, so it is
        // long enough that no host stall can expire it during the stays-up check below.
        var hold = TimeSpan.FromSeconds(10);
        var deadline = TimeSpan.FromMilliseconds(200);
        var clock = new ManualClock();
        await using var h = await Harness.StartAsync(
            mode: "dungeon", agones: agones,
            hold: hold,
            joinDeadline: deadline, joinClock: clock);

        // Joined against a clock that has not started; see InstanceMidRun_IsNeverKilledByTheDeadline.
        (await h.JoinAsync("delver-dropped")).Dispose();
        await h.WaitForAsync(() => h.Server.PendingHolds == 1);
        clock.Set(deadline * 10);

        // Past the deadline by the injected clock, well short of the hold: nobody is
        // connected and the deadline has lapsed, and the pod must still be up because a
        // player DID arrive. AssertStaysUpAsync waits ~1.2s, a small fraction of the hold.
        Assert.True(h.Server.EverHadPlayer);
        Assert.Equal(1, h.Server.PendingHolds);
        await h.AssertStaysUpAsync(
            "the instance shut down while the reconnect hold was still pending, after the " +
            "join deadline lapsed: the deadline must not end a pod that had a player");
        Assert.Equal(1, h.Server.PendingHolds);
        Assert.Equal(0, agones.ShutdownCalls);

        // Then the hold lapses and decision 6 — not the deadline — ends the instance.
        await h.WaitForShutdownAsync(TimeSpan.FromSeconds(60));
        Assert.Equal(1, agones.ShutdownCalls);
    }

    /// <summary>
    /// A map server is allocated for nobody in particular, so "nobody joined" is not a fault
    /// there and the deadline must not be armed at all. Without this, a quiet map server
    /// would end itself every time the last player logged off for the night.
    /// </summary>
    [Fact]
    public async Task MapServerThatIsNeverJoined_IsNotKilledByTheDeadline()
    {
        var agones = new RecordingAgonesSdk();
        await using var h = await Harness.StartAsync(
            mode: "map", agones: agones, joinDeadline: TimeSpan.FromMilliseconds(200));

        await h.AssertStaysUpAsync();
        Assert.Equal(0, agones.ShutdownCalls);
    }

    /// <summary>
    /// Zero is the off switch, and it is the whole off switch — no second flag. A deployment
    /// that sets it accepts the leak knowingly, and the start-up banner says so.
    /// </summary>
    [Fact]
    public async Task ZeroDeadline_DisablesTheMechanismEntirely()
    {
        var agones = new RecordingAgonesSdk();
        await using var h = await Harness.StartAsync(
            mode: "dungeon", agones: agones, joinDeadline: TimeSpan.Zero);

        await h.AssertStaysUpAsync();
        Assert.Equal(0, agones.ShutdownCalls);
        Assert.False(h.Server.EverHadPlayer);
    }

    // ── Decision 6 on the decision 7 return: MsgTransferMap out ──────────────

    /// <summary>
    /// The normal end of a run: the last party member sends <c>MsgTransferMap</c> home. A
    /// transfer removes the entity outright and schedules no hold, so no hold expiry will
    /// ever fire, and the join deadline does not apply to a pod that had a player. The
    /// transfer path itself must therefore end the instance, exactly as a kick does.
    ///
    /// <para>The hold window is set far longer than the wait, so a shutdown here cannot
    /// have come from a hold expiring: the transfer is the only cause left.</para>
    /// </summary>
    [Fact]
    public async Task LastMemberTransferringOut_ShutsTheInstanceDown()
    {
        var agones = new RecordingAgonesSdk();
        await using var h = await Harness.StartAsync(
            mode: "dungeon", agones: agones, hold: TimeSpan.FromMinutes(5));

        using var client = await h.JoinAsync("delver-home");
        var resp = await Harness.TransferAsync(client, FallbackMapId);
        Assert.True(resp.Ok, resp.Error);

        await h.WaitForShutdownAsync();
        Assert.Equal(1, agones.ShutdownCalls);
        Assert.Equal(0, h.Server.PendingHolds);
    }

    /// <summary>
    /// One member goes home while another is still in the instance: the pod must stay up
    /// for the one still playing. When that member goes home too, the pod finishes.
    /// </summary>
    [Fact]
    public async Task TransferOutWithAMemberStillConnected_DoesNotShutDown()
    {
        var agones = new RecordingAgonesSdk();
        await using var h = await Harness.StartAsync(
            mode: "dungeon", agones: agones, hold: TimeSpan.FromMinutes(5));

        using var leaver = await h.JoinAsync("delver-leaver");
        using var stayer = await h.JoinAsync("delver-stayer");

        Assert.True((await Harness.TransferAsync(leaver, FallbackMapId)).Ok);
        await h.WaitForAsync(() => h.Server.EntityCount == 1);

        await h.AssertStaysUpAsync("the instance shut down with a member still connected");
        Assert.Equal(0, agones.ShutdownCalls);

        // The control in the other direction: the same pod does finish once the second
        // member transfers out, so the assertion above is not about a pod that never stops.
        Assert.True((await Harness.TransferAsync(stayer, FallbackMapId)).Ok);
        await h.WaitForShutdownAsync();
        Assert.Equal(1, agones.ShutdownCalls);
    }

    /// <summary>
    /// A map server whose last player transfers to another map stays up: a quiet map is
    /// not a finished one (ADR-2). This stops the first test passing against a server
    /// that simply shuts down after any transfer.
    /// </summary>
    [Fact]
    public async Task MapServerLastPlayerTransferringOut_DoesNotShutDown()
    {
        var agones = new RecordingAgonesSdk();
        await using var h = await Harness.StartAsync(mode: "map", agones: agones);

        using var client = await h.JoinAsync("wanderer-leaving");
        Assert.True((await Harness.TransferAsync(client, "map_elsewhere")).Ok);
        await h.WaitForAsync(() => h.Server.EntityCount == 0);

        await h.AssertStaysUpAsync();
        Assert.Equal(0, agones.ShutdownCalls);
    }

    /// <summary>
    /// The refusals stay refusals on a dungeon: an empty map id, or the instance's own id,
    /// leaves the player in place and the instance up.
    /// </summary>
    [Fact]
    public async Task RefusedTransfers_LeaveThePlayerInPlaceAndTheInstanceUp()
    {
        var agones = new RecordingAgonesSdk();
        await using var h = await Harness.StartAsync(mode: "dungeon", agones: agones);

        using var client = await h.JoinAsync("delver-confused");

        var empty = await Harness.TransferAsync(client, "");
        Assert.False(empty.Ok);
        Assert.Contains("map_id is required", empty.Error);

        var own = await Harness.TransferAsync(client, "dungeon_test");
        Assert.False(own.Ok);
        Assert.Contains("already on this map", own.Error);

        Assert.Equal(1, h.Server.EntityCount);
        Assert.False(h.Server.ShutdownStarted);
        Assert.Equal(0, agones.ShutdownCalls);
    }

    /// <summary>
    /// The save at the boundary on the way out (ADR-26 decision 5). The transfer handler
    /// forces a save before it removes the entity; on a dungeon that save is
    /// <see cref="PlayerSaveScope.StatsOnly"/>: the HP the run cost
    /// is written, and the origin map's id and coordinates stay as the origin map left
    /// them, so the return join restores the player where they stood.
    ///
    /// <para><c>DungeonPersistenceTests</c> covers the saver in isolation; this covers the
    /// host's own transfer path, which is the save the return depends on.</para>
    /// </summary>
    [Fact]
    public async Task TransferOutOfADungeon_SavesHpOnly_LeavingTheOriginRowIntact()
    {
        const string userId = "delver-saved";
        const float originX = 42.5f, originY = -17.25f;
        var store = new MemoryPlayerStore();
        await store.SavePlayerAsync(
            new PlayerState(userId, originX, originY, 100, 100, FallbackMapId), default);

        await using var h = await Harness.StartAsync(
            mode: "dungeon", hold: TimeSpan.FromMinutes(5), playerStore: store);

        using var client = await h.JoinAsync(userId);

        // Damage inside the dungeon, and a position far from the origin one.
        h.Server.World.UpdateComponents(w =>
        {
            var hd = w.Resolve(userId);
            w.HealthOf(hd).Hp = 60;
            w.PositionOf(hd).Value = new Vec2(-400f, 380f);
        });

        Assert.True((await Harness.TransferAsync(client, FallbackMapId)).Ok);
        await h.WaitForAsync(() => h.Server.EntityCount == 0);

        var row = await store.LoadPlayerAsync(userId, default);
        Assert.NotNull(row);
        Assert.Equal(60, row!.Hp);
        Assert.Equal(FallbackMapId, row.MapId);
        Assert.Equal(originX, row.X);
        Assert.Equal(originY, row.Y);
    }

    // ── Harness ─────────────────────────────────────────────────────────────

    private sealed class Harness : IAsyncDisposable
    {
        public required GameServerHost Server { get; init; }
        public required int Port { get; init; }
        public required CancellationTokenSource Cts { get; init; }
        public required Task RunTask { get; init; }

        /// <summary>Whether the server's own run loop has finished.</summary>
        public bool RunTaskCompleted => RunTask.IsCompleted;

        public static async Task<Harness> StartAsync(
            string mode,
            RecordingAgonesSdk? agones = null,
            RecordingRegistry? registry = null,
            TimeSpan? hold = null,
            string? mapId = null,
            TimeSpan? joinDeadline = null,
            TimeProvider? joinClock = null,
            IPlayerStore? playerStore = null)
        {
            string effectiveMapId = mapId ?? (mode == "dungeon" ? "dungeon_test" : "map_test");
            var options = new ServerOptions
            {
                ServerAddr = ":0",
                ServerId = ServerId,
                MapId = effectiveMapId,
                Mode = mode,
                Transport = TransportKind.Kcp,
                TickRate = 20,
                Capacity = 8,
                JoinTokenSecret = JoinSecret,
                HoldTtl = hold ?? ShortHold,
                DungeonJoinDeadline = joinDeadline ?? ServerOptions.DefaultDungeonJoinDeadline,
                JoinDeadlineClock = joinClock,
                PlayerStore = playerStore,
                SaveInterval = TimeSpan.FromHours(1),
                AgonesSdk = agones,
                ServerRegistry = registry,
                Registration = registry == null ? null : new RegistrationOptions
                {
                    ServerId = ServerId,
                    MapId = effectiveMapId,
                    PublicAddr = "127.0.0.1:9999",
                },
                LoggerFactory = NullLoggerFactory.Instance,
            };

            var server = new GameServerHost(options);
            var cts = new CancellationTokenSource();
            var (runTask, port) = await TestPorts.StartServerAsync(server, cts.Token);

            return new Harness { Server = server, Port = port, Cts = cts, RunTask = runTask };
        }

        /// <summary>Join and wait until the server accepts the player.</summary>
        public async Task<KcpTestClient> JoinAsync(string userId)
        {
            var client = new KcpTestClient();
            for (int attempt = 0; attempt < 60; attempt++)
            {
                try { await client.ConnectAsync(IPAddress.Loopback, Port); break; }
                catch (SocketException) { await Task.Delay(100); }
            }

            var stream = client.GetStream();
            var env = WireProtocol.NewEnvelope(
                MsgType.JoinToken,
                new JoinTokenRequest { Token = TestHelpers.CreateTestJwt(userId, ServerId, JoinSecret) },
                WireEncoding.Json);
            await stream.WriteAsync(WireProtocol.Encode(env));
            await stream.FlushAsync();

            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(15));
            var reply = await WireProtocol.DecodeAsync(stream, cts.Token);
            Assert.NotNull(reply);
            var resp = WireProtocol.GetPayload<JoinTokenResponse>(reply!);
            Assert.True(resp.Ok, resp.Error);
            return client;
        }

        /// <summary>
        /// Send <c>MsgTransferMap</c> on a joined client and return the reply, skipping the
        /// snapshots the tick loop pushes in between (a reply is not guaranteed to be the
        /// next frame on the wire; see <c>TransferMapTests.ReadUntilAsync</c>).
        /// </summary>
        public static async Task<TransferMapResponse> TransferAsync(KcpTestClient client, string mapId)
        {
            var stream = client.GetStream();
            var req = WireProtocol.NewEnvelope(
                MsgType.TransferMap, new TransferMapRequest { MapId = mapId }, WireEncoding.Json);
            await stream.WriteAsync(WireProtocol.Encode(req));
            await stream.FlushAsync();

            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(15));
            while (true)
            {
                var env = await WireProtocol.DecodeAsync(stream, cts.Token);
                Assert.NotNull(env);
                if (env!.Type == (byte)MsgType.TransferMapResp)
                    return WireProtocol.GetPayload<TransferMapResponse>(env);
                Assert.True(
                    env.Type is (byte)MsgType.Snapshot or (byte)MsgType.Pong or (byte)MsgType.Resync,
                    $"unexpected message type {env.Type} while waiting for TransferMapResp");
            }
        }

        /// <summary>Poll until <paramref name="predicate"/> holds, or fail loudly.</summary>
        public async Task WaitForAsync(Func<bool> predicate, TimeSpan? timeout = null)
        {
            var limit = timeout ?? TimeSpan.FromSeconds(20);
            var sw = System.Diagnostics.Stopwatch.StartNew();
            while (sw.Elapsed < limit)
            {
                if (predicate()) return;
                await Task.Delay(25);
            }
            Assert.Fail(
                $"condition not met within {limit.TotalSeconds:F0}s " +
                $"(entities={Server.EntityCount}, holds={Server.PendingHolds}, " +
                $"runTaskCompleted={RunTask.IsCompleted})");
        }

        /// <summary>Wait for the server's own run loop to finish — the instance ended itself.</summary>
        public async Task WaitForShutdownAsync(TimeSpan? timeout = null)
        {
            var limit = timeout ?? TimeSpan.FromSeconds(20);
            var completed = await Task.WhenAny(RunTask, Task.Delay(limit));
            if (completed != RunTask)
            {
                Assert.Fail(
                    $"the instance did not shut itself down within {limit.TotalSeconds:F0}s " +
                    $"(entities={Server.EntityCount}, holds={Server.PendingHolds})");
            }
            await RunTask;
        }

        /// <summary>
        /// Assert the server is STILL running after comfortably longer than a hold window.
        /// A fixed wait, because the proposition under test is the absence of an event.
        /// </summary>
        public async Task AssertStaysUpAsync(string? because = null)
        {
            await Task.Delay(ShortHold + ShortHold + TimeSpan.FromMilliseconds(600));
            // ShutdownStarted, not RunTask.IsCompleted: a teardown takes a further 2s to
            // drain its clients, so waiting on the task would let a server that HAD
            // decided to stop still look alive at this point.
            Assert.False(Server.ShutdownStarted, because ?? "the server shut itself down and should not have");
            Assert.False(RunTask.IsCompleted, because ?? "the server shut itself down and should not have");
        }

        public async ValueTask DisposeAsync()
        {
            Cts.Cancel();
            await Server.ShutdownAsync();
            try { await RunTask; } catch (OperationCanceledException) { /* expected */ }
            Cts.Dispose();
        }
    }

    /// <summary>Records the Agones lifecycle calls; never talks to a sidecar.</summary>
    private sealed class RecordingAgonesSdk : IAgonesSdk
    {
        private int _shutdownCalls;

        /// <summary>How many times <c>Shutdown</c> was reported.</summary>
        public int ShutdownCalls => Volatile.Read(ref _shutdownCalls);

        // False, exactly like NoopAgonesSdk: enabling it would start the health loop and
        // the allocate report, neither of which is under test here.
        public bool IsEnabled => false;

        public Task ReadyAsync() => Task.CompletedTask;

        public Task ShutdownAsync()
        {
            Interlocked.Increment(ref _shutdownCalls);
            return Task.CompletedTask;
        }

        public Task AllocateAsync() => Task.CompletedTask;
        public Task HealthAsync() => Task.CompletedTask;
        public Task<AgonesGameServerAddress?> GetAddressAsync() => Task.FromResult<AgonesGameServerAddress?>(null);
        public Task<string?> GetStateAsync() => Task.FromResult<string?>(null);
    }

    /// <summary>In-memory registry that remembers the scope it was registered under.</summary>
    private sealed class RecordingRegistry : IServerRegistry
    {
        public readonly ConcurrentQueue<ServerInfo> Registered = new();

        /// <summary>The scope of the most recent registration, or null if never registered.</summary>
        public RegistrationScope? LastScope { get; private set; }

        public Task RegisterAsync(ServerInfo info, RegistrationScope scope, CancellationToken ct)
        {
            Registered.Enqueue(info);
            LastScope = scope;
            return Task.CompletedTask;
        }

        public Task<bool> HeartbeatAsync(string serverId, CancellationToken ct) => Task.FromResult(true);
        public Task DeregisterAsync(string serverId, string mapId, CancellationToken ct) => Task.CompletedTask;
        public Task<bool> UpdatePlayerCountAsync(string serverId, int count, CancellationToken ct)
            => Task.FromResult(true);
        public ValueTask DisposeAsync() => ValueTask.CompletedTask;
    }
}
