using System.Net;
using System.Net.Sockets;
using System.Text.Json;
using Microsoft.Extensions.Logging.Abstractions;
using GameServer.Net;
using GameServer.Net.Transport;
using GameServer.Observability;
using GameServer.Server;
using GameServer.Tests.Infrastructure;

namespace GameServer.Tests.Server;

/// <summary>
/// Entities must not outlive the players they belong to.
///
/// <para>Nothing in the server ever removes a player entity except the reconnect-hold
/// task, so a hold that is never scheduled leaks that entity for the life of the
/// process — and every leaked entity is still scanned by AOI and diffed on every tick,
/// turning a bounded O(n²) per-tick cost into an unbounded one.</para>
///
/// <para>These use a very short hold TTL rather than sleeping out the real 30s.</para>
/// </summary>
public class EntityLifecycleTests
{
    private const string JoinSecret = "lifecycle-test-secret";
    private const string ServerId = "gs-lifecycle";
    private static readonly TimeSpan ShortHold = TimeSpan.FromMilliseconds(300);

    /// <summary>
    /// The idle timeout for tests that vanish a client: the only way the server learns of a
    /// vanished KCP peer. The server closes a session after this long without an inbound
    /// datagram (<c>KcpSession</c>, measured on <c>Environment.TickCount64</c>), and a live
    /// client's datagrams, ACKs included, are sent from one shared update thread. A host
    /// stall longer than the timeout therefore idles a LIVE client out, whether it is still
    /// joining or is about to be vanished on purpose (#515). 1000ms was inside the stall
    /// range seen under a parallel full run; 5000ms is not, and the waits for the vanished
    /// client are sized to it. The tests that disconnect cleanly use the production default
    /// instead, because they never rely on idle detection.
    /// </summary>
    private const int SafeIdleMs = 5000;

    /// <summary>
    /// The bound on the waits for a vanished client to be released: the idle timeout, the
    /// hold and the teardown, with room for a host stall of several idle timeouts on top.
    /// </summary>
    private static readonly TimeSpan VanishWait = TimeSpan.FromSeconds(30);

    /// <summary>
    /// #401: an ABRUPT disconnect — an RST, the shape <c>taskkill /F</c> on the client
    /// produces — must drop the connection out of the registry the snapshot broadcast
    /// iterates, not only out of <c>players_online</c>.
    /// </summary>
    /// <remarks>
    /// <para><b>The assertion is on <c>Connections</c>, deliberately.</b> The broadcast
    /// walks the connection registry, not the player entities
    /// (<c>TickLoop.CopyTo(_viewers)</c>), so a connection that outlives its player pays a
    /// full AOI scan, delta encode and socket write every world tick while
    /// <c>players_online</c> reads a truthful zero. Asserting <c>players_online == 0</c>
    /// after a disconnect passes whether or not that is happening, which is exactly why
    /// #401 had to be diagnosed from three 30s <c>snapshot_bytes</c> samples and a source
    /// read.</para>
    ///
    /// <para>The two numbers are also asserted to AGREE at each stage. They are measured by
    /// different means — <c>players_online</c> is a counter balanced by hand on join and
    /// leave, <c>Connections</c> is the live size of the registry — and a gap between them
    /// is the only local evidence that one of them is wrong.</para>
    /// </remarks>
    [Fact]
    public async Task AbruptDisconnect_DropsTheConnectionTheBroadcastIterates()
    {
        using var metrics = new GameMetrics("map_lifecycle", $"test.{Guid.NewGuid():N}");
        // The client must stay alive across the join and the two asserts below, and only then
        // vanish. With a 1 s idle timeout a host stall idled it out during JoinAsync, so the
        // join reply never came (the stream ended: DecodeAsync returned null).
        await using var h = await Harness.StartAsync(metrics, idleTimeoutMs: SafeIdleMs);

        var client = await h.JoinAsync("user-abrupt");

        Assert.Equal(1, h.Server.Connections);
        Assert.Equal(1, metrics.PlayersOnline);

        // Vanish, not a graceful close: the client stops sending and receiving without a
        // word, the way a killed process does. KCP has no RST, so the server learns of it
        // only through its idle timeout (shortened for this harness) or dead link.
        client.Abort();

        // Polled here rather than through Harness.WaitForAsync because that helper's
        // failure message names the ENTITY count, and a diagnostic that sends the next
        // reader to look at something that is not there is worse than a bare failure.
        //
        // BOTH numbers, not just the connection count. The teardown unregisters the
        // connection and then balances the gauge, two statements apart, so a wait on the
        // connection count alone returns inside that gap and the players_online assertion
        // below fails on a state that is one line old rather than on a defect. That is the
        // first thing this test did, and it read exactly like a real leak in the other
        // direction.
        var sw = System.Diagnostics.Stopwatch.StartNew();
        while ((h.Server.Connections != 0 || metrics.PlayersOnline != 0)
               && sw.Elapsed < VanishWait)
        {
            await Task.Delay(25);
        }

        Assert.True(h.Server.Connections == 0,
            $"the connection outlived its player: connections={h.Server.Connections}, " +
            $"players_online={metrics.PlayersOnline}, entities={h.Server.EntityCount}, " +
            $"holds={h.Server.PendingHolds} {VanishWait.TotalSeconds:F0}s after an abrupt disconnect. Every " +
            "registered connection costs an AOI scan, a delta encode and a socket write " +
            "per world tick, whatever players_online reads (#401)");
        Assert.Equal(0, metrics.PlayersOnline);
        Assert.Equal(metrics.PlayersOnline, h.Server.Connections);
    }

    /// <summary>A clean join → disconnect leaves nothing behind once the hold expires.</summary>
    [Fact]
    public async Task CleanDisconnect_RemovesEntityAndZeroesTheGauge()
    {
        using var metrics = new GameMetrics("map_lifecycle", $"test.{Guid.NewGuid():N}");
        await using var h = await Harness.StartAsync(metrics);

        string userId = "user-clean";
        using (var client = await h.JoinAsync(userId))
        {
            Assert.Equal(1, h.Server.EntityCount);
            Assert.Equal(1, metrics.PlayersOnline);
        } // socket closes here

        await h.WaitForAsync(() => h.Server.EntityCount == 0);

        Assert.Equal(0, h.Server.EntityCount);
        Assert.Equal(0, metrics.PlayersOnline);
    }

    /// <summary>
    /// The regression. A client that vanishes between the entity being attached and the
    /// join response being written aborts <c>HandleConnectionAsync</c> mid-way. Before
    /// the fix that path never reached the hold scheduler, so the entity stayed in the
    /// world forever — matching the benchmark's "400 entities, 0 players, indefinitely".
    ///
    /// <para>Note the gauge that stayed correct: <c>players_online</c> is incremented
    /// after the write, so an abort before it leaves the player count right and only the
    /// entity count wrong. That asymmetry is what identified this path.</para>
    /// </summary>
    [Fact]
    public async Task ClientVanishingDuringJoin_StillReleasesItsEntity()
    {
        using var metrics = new GameMetrics("map_lifecycle", $"test.{Guid.NewGuid():N}");
        // No client has to survive here, but the peak wait below polls every 25 ms for an
        // attached entity, and with a 1 s idle timeout plus the 300 ms hold an entity can
        // be attached and released again inside one stalled poll interval. The longer
        // timeout keeps the entity visible long enough for the poll to see it.
        await using var h = await Harness.StartAsync(metrics, idleTimeoutMs: SafeIdleMs);

        // Several attempts, not one: whether the server gets far enough to attach the
        // entity before the RST lands is a timing race, and a single attempt that lost
        // that race would assert "0 entities" against a server that never created one —
        // passing for the wrong reason. The peak assertion below makes the test state
        // plainly that at least one entity really was attached.
        const int vanishers = 8;
        for (int i = 0; i < vanishers; i++)
        {
            var client = new KcpTestClient();
            await ConnectWithRetryAsync(client, h.Port);
            await SendJoinAsync(client.GetStream(), $"user-vanisher-{i}", JoinSecret);
            client.Abort(); // vanish, not a graceful close
        }

        // At least one join got far enough to attach an entity...
        await h.WaitForAsync(() => h.Server.EntityCount > 0, VanishWait);

        // ...and every one of them must be released again. Before the fix these were
        // never handed to the hold scheduler at all, so they stayed forever.
        await h.WaitForAsync(() => h.Server.EntityCount == 0, VanishWait);
        Assert.Equal(0, h.Server.EntityCount);

        // An aborted join must not decrement a counter it never incremented.
        Assert.Equal(0, metrics.PlayersOnline);
    }

    /// <summary>
    /// An aborted join must not corrupt the online count for players who really are
    /// connected — <c>players_online</c> is an independent counter, not derived from the
    /// connection table, so an unbalanced decrement is invisible until it goes wrong.
    /// </summary>
    [Fact]
    public async Task AbortedJoin_DoesNotDisturbAnotherPlayersOnlineCount()
    {
        using var metrics = new GameMetrics("map_lifecycle", $"test.{Guid.NewGuid():N}");
        // The stayer is a LIVE client that must still be online at the end. With a 1 s
        // idle timeout, a host stall of that length (its ACKs come from one shared update
        // thread) let the server idle the stayer out, so EntityCount and PlayersOnline
        // dropped to 0 and the final asserts failed on a player this test never vanished
        // (#515). The doomed clients only need to be found eventually, so the idle timeout
        // is long enough to be safe for the stayer and the wait for them is sized to it.
        await using var h = await Harness.StartAsync(metrics, idleTimeoutMs: SafeIdleMs);

        using var stayer = await h.JoinAsync("user-stayer");
        // Wait, do not assert immediately: the server records PlayerJoined() AFTER
        // writing JoinTokenResp (deliberately, so an aborted write cannot increment a
        // counter the finally block would then have to unwind). So a client that has
        // read the response is racing the increment, with no happens-before between
        // them. Asserting straight away passed only because the write used to be
        // slower than the test; it failed on a fast CI runner once the JSON path
        // stopped round-tripping its own payload through JsonDocument.Parse.
        await h.WaitForAsync(() => metrics.PlayersOnline == 1);

        for (int i = 0; i < 5; i++)
        {
            var doomed = new KcpTestClient();
            await ConnectWithRetryAsync(doomed, h.Port);
            await SendJoinAsync(doomed.GetStream(), $"user-doomed-{i}", JoinSecret);
            doomed.Abort();
        }

        // Only the aborted joins' entities go away; the stayer keeps both entity and count.
        await h.WaitForAsync(() => h.Server.EntityCount == 1, VanishWait);
        Assert.Equal(1, h.Server.EntityCount);
        Assert.Equal(1, metrics.PlayersOnline);
    }

    /// <summary>
    /// A cohort that joins and leaves together must return the world to empty — this is
    /// the shape the load test drives, and the one that used to pin the gauge at its peak.
    /// </summary>
    [Fact]
    public async Task CohortJoinAndLeave_ReturnsEntityCountToZero()
    {
        const int cohort = 25;
        using var metrics = new GameMetrics("map_lifecycle", $"test.{Guid.NewGuid():N}");
        await using var h = await Harness.StartAsync(metrics, capacity: cohort + 5);

        var clients = new List<KcpTestClient>();
        for (int i = 0; i < cohort; i++)
        {
            clients.Add(await h.JoinAsync($"cohort-{i}"));
        }
        Assert.Equal(cohort, h.Server.EntityCount);
        Assert.Equal(cohort, metrics.PlayersOnline);

        foreach (var c in clients) c.Dispose();

        await h.WaitForAsync(() => h.Server.EntityCount == 0);
        Assert.Equal(0, h.Server.EntityCount);
        Assert.Equal(0, metrics.PlayersOnline);
    }

    /// <summary>
    /// Reconnecting inside the hold window keeps the entity: the fix must not turn the
    /// hold into an unconditional delete.
    /// </summary>
    [Fact]
    public async Task ReconnectWithinHold_KeepsTheEntity()
    {
        using var metrics = new GameMetrics("map_lifecycle", $"test.{Guid.NewGuid():N}");
        // Long enough that the reconnect lands comfortably inside the window.
        await using var h = await Harness.StartAsync(metrics, hold: TimeSpan.FromSeconds(10));

        string userId = "user-reconnector";
        (await h.JoinAsync(userId)).Dispose();

        // Wait for the server to actually observe the drop before reconnecting.
        // Reconnecting first would race the old connection's teardown and briefly
        // double-count the player — a test artefact, not a server bug.
        await h.WaitForAsync(() => h.Server.PendingHolds == 1);
        Assert.Equal(0, metrics.PlayersOnline);

        using var again = await h.JoinAsync(userId);
        Assert.Equal(1, h.Server.EntityCount);
        Assert.Equal(1, metrics.PlayersOnline);

        // And it still leaves properly afterwards.
        again.Dispose();
        await h.WaitForAsync(() => h.Server.EntityCount == 0, TimeSpan.FromSeconds(20));
        Assert.Equal(0, h.Server.EntityCount);
    }

    // ── Harness ─────────────────────────────────────────────────────────────

    private sealed class Harness : IAsyncDisposable
    {
        public required GameServerHost Server { get; init; }
        public required int Port { get; init; }
        public required CancellationTokenSource Cts { get; init; }
        public required Task RunTask { get; init; }

        public static async Task<Harness> StartAsync(
            GameMetrics metrics, int capacity = 100, TimeSpan? hold = null,
            int? idleTimeoutMs = null)
        {
            var options = new ServerOptions
            {
                ServerAddr = ":0",
                ServerId = ServerId,
                MapId = "map_lifecycle",
                Mode = "map",
                Transport = TransportKind.Kcp,
                // A vanished KCP peer is only ever detected by silence, so the tests that
                // vanish a client ask for a short idle timeout (SafeIdleMs). Every other
                // test leaves the production default: it disconnects cleanly and has no use
                // for a one-second budget, which a live client can lose to a host stall
                // longer than a second (its ACKs come from one shared update thread) and
                // then be dropped by the server mid-test, so the entity count it asserts on
                // is already gone (#515).
                KcpLimits = idleTimeoutMs is int idle
                    ? KcpListenerOptions.Default with { IdleTimeoutMs = idle }
                    : KcpListenerOptions.Default,
                TickRate = 20,
                Capacity = capacity,
                JoinTokenSecret = JoinSecret,
                HoldTtl = hold ?? ShortHold,
                SaveInterval = TimeSpan.FromHours(1), // the periodic sweep is not under test
                Metrics = metrics,
                LoggerFactory = NullLoggerFactory.Instance
            };

            var server = new GameServerHost(options);
            var cts = new CancellationTokenSource();

            // Binds ":0" and reports the port it got — no guess to lose, and the wait for
            // the listener is the bind itself rather than a probe-and-retry loop.
            var (runTask, port) = await TestPorts.StartServerAsync(server, cts.Token);

            return new Harness { Server = server, Port = port, Cts = cts, RunTask = runTask };
        }

        /// <summary>Join and wait until the server reports the player as online.</summary>
        public async Task<KcpTestClient> JoinAsync(string userId)
        {
            var client = new KcpTestClient();
            await ConnectWithRetryAsync(client, Port);
            var stream = client.GetStream();
            await SendJoinAsync(stream, userId, JoinSecret);

            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(15));
            var env = await WireProtocol.DecodeAsync(stream, cts.Token);
            Assert.NotNull(env);
            var resp = WireProtocol.GetPayload<JoinTokenResponse>(env!);
            Assert.True(resp.Ok, resp.Error);
            return client;
        }

        /// <summary>Poll until <paramref name="predicate"/> holds, or fail loudly.</summary>
        public async Task WaitForAsync(Func<bool> predicate, TimeSpan? timeout = null)
        {
            var limit = timeout ?? TimeSpan.FromSeconds(15);
            var sw = System.Diagnostics.Stopwatch.StartNew();
            while (sw.Elapsed < limit)
            {
                if (predicate()) return;
                await Task.Delay(25);
            }
            Assert.Fail(
                $"condition not met within {limit.TotalSeconds:F0}s " +
                $"(entities={Server.EntityCount}) — the entity was never released");
        }

        public async ValueTask DisposeAsync()
        {
            Cts.Cancel();
            await Server.ShutdownAsync();
            try { await RunTask; } catch (OperationCanceledException) { /* expected */ }
            Cts.Dispose();
        }
    }

    /// <summary>
    /// The #229 regression. A client rejoins while its old TCP connection is still alive
    /// (a mobile blip: the socket died client-side, the server's heartbeat has not noticed
    /// yet). <c>ConnectionManager.Add</c> replaces and closes the old connection, whose
    /// handler teardown then runs — and before the identity check, that teardown removed
    /// whatever connection it found under the user id: the NEW one. The player was kicked
    /// milliseconds after a successful rejoin and the online gauge under-counted.
    /// </summary>
    [Fact]
    public async Task FastRejoin_WhileOldConnectionStillOpen_KeepsTheNewConnectionAlive()
    {
        using var metrics = new GameMetrics("map_lifecycle", $"test.{Guid.NewGuid():N}");
        await using var h = await Harness.StartAsync(metrics, hold: TimeSpan.FromSeconds(10));

        string userId = "user-fast-rejoin";

        // First connection stays OPEN — this is the half-dead socket the server has not
        // noticed losing. Disposing it here would turn the test into the ordinary
        // disconnect-then-reconnect case, which was never broken.
        var stale = await h.JoinAsync(userId);

        // Rejoin under the same user while the stale connection is registered.
        using var fresh = await h.JoinAsync(userId);

        // The stale handler's teardown has now run (Add closed its transport). Give it a
        // moment to do its damage, then require the world settled on exactly one player —
        // the fresh one — with no hold scheduled: a hold parks the entity of a player who
        // is present.
        await h.WaitForAsync(() =>
            metrics.PlayersOnline == 1 && h.Server.PendingHolds == 0);
        Assert.Equal(1, h.Server.EntityCount);

        // The proof the fresh connection survived: the server still answers on it. Under
        // the bug it was closed by the stale teardown, so this read hits EOF instead.
        var stream = fresh.GetStream();
        var ping = WireProtocol.NewEnvelope(
            MsgType.Ping, new PingMessage { Timestamp = 42 }, WireEncoding.Json);
        await stream.WriteAsync(WireProtocol.Encode(ping));
        await stream.FlushAsync();

        using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(15));
        var env = await WireProtocol.DecodeAsync(stream, cts.Token);
        Assert.NotNull(env); // any frame will do — snapshots and pongs both prove liveness

        stale.Dispose();
    }

    internal static async Task SendJoinAsync(Stream stream, string userId, string secret)
    {
        var env = WireProtocol.NewEnvelope(
            MsgType.JoinToken,
            new JoinTokenRequest { Token = TestHelpers.CreateTestJwt(userId, ServerId, secret) },
            WireEncoding.Json);
        byte[] frame = WireProtocol.Encode(env);
        await stream.WriteAsync(frame);
        await stream.FlushAsync();
    }

    internal static async Task ConnectWithRetryAsync(KcpTestClient client, int port)
    {
        for (int attempt = 0; attempt < 60; attempt++)
        {
            try
            {
                await client.ConnectAsync(IPAddress.Loopback, port);
                return;
            }
            catch (SocketException)
            {
                await Task.Delay(100);
            }
        }
        throw new TimeoutException($"server never started listening on :{port}");
    }

}
