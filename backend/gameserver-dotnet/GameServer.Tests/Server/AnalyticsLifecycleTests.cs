using System.Net;
using System.Net.Sockets;
using System.Text.Json;
using GameServer.Events;
using GameServer.Net;
using GameServer.Net.Transport;
using GameServer.Server;
using GameServer.Tests.Commands;
using GameServer.Tests.Events;
using GameServer.Tests.Infrastructure;
using Microsoft.Extensions.Logging.Abstractions;
using RpgMmo.Wire.V1;

namespace GameServer.Tests.Server;

/// <summary>
/// The game server's analytics lifecycle (ADR 0004 section 1): a live in-process
/// <see cref="GameServerHost"/> with an enabled <see cref="AnalyticsEmitter"/> over a
/// recording stream. One stay yields exactly one <c>session_end</c> at the final release of
/// the entity (graceful leave, hold expiry, kick, transfer), a reconnect inside the hold
/// window does not end the stay, and a level change yields one <c>level</c> event.
/// </summary>
/// <remarks>
/// "Exactly one" is checked after the server and the emitter are disposed: the server's
/// shutdown ends every stay still open and the emitter drains its queue, so a stay that a
/// wrong teardown kept open, or a second <c>session_end</c>, shows in the final count without
/// a fixed sleep.
/// </remarks>
public class AnalyticsLifecycleTests
{
    private const string JoinSecret = "analytics-lifecycle-test-secret";
    private const string ServerId = "gs-analytics";
    private const string MapId = "map_analytics";

    [Fact]
    public async Task AGracefulLeave_YieldsOneSessionEnd_Left_WithTheEnvelopeAndMapId()
    {
        var stream = new AnalyticsRecordingStream();
        var time = new AnalyticsManualTime(AnalyticsTestSupport.Start);
        string userId = AnalyticsTestSupport.PlanUserId;

        await using (var h = await Harness.StartAsync(stream, time, hold: TimeSpan.FromSeconds(30)))
        {
            using var client = await h.JoinAsync(userId);
            await h.WaitForAsync(() => h.Server.EntityCount == 1, "player in the world");

            time.Advance(TimeSpan.FromSeconds(42));
            await SendDisconnectAsync(client.GetStream());

            await h.WaitForAsync(() => SessionEnds(stream).Count == 1, "session_end after a graceful leave");
            Assert.Equal(0, h.Server.PendingHolds);
        }

        var ends = SessionEnds(stream);
        using var doc = Assert.Single(ends);
        JsonElement root = doc.RootElement;
        Assert.Equal(AnalyticsEmitter.SchemaName, root.GetProperty("schema").GetString());
        Assert.Equal(AnalyticsEmitter.SchemaVersion, root.GetProperty("schema_version").GetInt32());
        Assert.Equal("session_end", root.GetProperty("type").GetString());
        Assert.Equal(global::GameServer.Games.GameId.DefaultGameId, root.GetProperty("game_id").GetString());
        // The plan vector: key 00..1f, this user id.
        Assert.Equal(AnalyticsTestSupport.PlanPlayerId, root.GetProperty("player_id").GetString());
        Assert.Equal("left", root.GetProperty("reason").GetString());
        Assert.Equal(42, root.GetProperty("duration_s").GetInt64());
        Assert.Equal(MapId, root.GetProperty("map_id").GetString());
        Assert.True(Guid.TryParse(root.GetProperty("event_id").GetString(), out _));
        Assert.Equal("2026-12-23T01:02:45.004Z", root.GetProperty("occurred_at").GetString());
        // No raw user id anywhere in the payload.
        Assert.DoesNotContain(userId, root.GetRawText(), StringComparison.Ordinal);
        Assert.All(stream.Events, e => Assert.Equal(EventStreams.Analytics, e.Stream));
    }

    [Fact]
    public async Task ADrop_ThenHoldExpiry_YieldsOneSessionEnd_Disconnected()
    {
        var stream = new AnalyticsRecordingStream();
        var time = new AnalyticsManualTime(AnalyticsTestSupport.Start);

        await using (var h = await Harness.StartAsync(stream, time, hold: TimeSpan.FromMilliseconds(200)))
        {
            var client = await h.JoinAsync("user-dropper");
            await h.WaitForAsync(() => h.Server.EntityCount == 1, "player in the world");

            time.Advance(TimeSpan.FromSeconds(9));
            client.Dispose();

            await h.WaitForAsync(() => SessionEnds(stream).Count == 1 && h.Server.EntityCount == 0,
                "session_end after the hold expired");
        }

        using var doc = Assert.Single(SessionEnds(stream));
        JsonElement root = doc.RootElement;
        Assert.Equal("disconnected", root.GetProperty("reason").GetString());
        Assert.Equal(9, root.GetProperty("duration_s").GetInt64());
        Assert.Equal(MapId, root.GetProperty("map_id").GetString());
        Assert.Equal(PlayerId("user-dropper"), root.GetProperty("player_id").GetString());
    }

    [Fact]
    public async Task AReconnectInsideTheHold_DoesNotEndTheStay_OneSessionEndCoversTheFirstJoin()
    {
        var stream = new AnalyticsRecordingStream();
        var time = new AnalyticsManualTime(AnalyticsTestSupport.Start);

        await using (var h = await Harness.StartAsync(stream, time, hold: TimeSpan.FromSeconds(30)))
        {
            var first = await h.JoinAsync("user-flaky");
            await h.WaitForAsync(() => h.Server.EntityCount == 1, "first join in the world");

            time.Advance(TimeSpan.FromSeconds(5));
            first.Dispose();
            await h.WaitForAsync(() => h.Server.PendingHolds == 1 && h.Server.Connections == 0, "player held");
            Assert.Empty(SessionEnds(stream));

            time.Advance(TimeSpan.FromSeconds(3));
            using var second = await h.JoinAsync("user-flaky");
            await h.WaitForAsync(() => h.Server.PendingHolds == 0 && h.Server.Connections == 1, "reattached");
            Assert.Equal(1, h.Server.EntityCount);
            Assert.Empty(SessionEnds(stream));

            time.Advance(TimeSpan.FromSeconds(4));
            await SendDisconnectAsync(second.GetStream());
            await h.WaitForAsync(() => SessionEnds(stream).Count == 1, "session_end after the leave");
        }

        using var doc = Assert.Single(SessionEnds(stream));
        JsonElement root = doc.RootElement;
        Assert.Equal("left", root.GetProperty("reason").GetString());
        // From the FIRST join: 5 + 3 + 4 seconds.
        Assert.Equal(12, root.GetProperty("duration_s").GetInt64());
        Assert.Equal(PlayerId("user-flaky"), root.GetProperty("player_id").GetString());
    }

    [Fact]
    public async Task ADuplicateLoginKick_YieldsOneSessionEnd_Kicked()
    {
        var stream = new AnalyticsRecordingStream();
        var time = new AnalyticsManualTime(AnalyticsTestSupport.Start);

        await using (var h = await Harness.StartAsync(stream, time, hold: TimeSpan.FromSeconds(30)))
        {
            string jti = Guid.NewGuid().ToString("N");
            using var client = await h.JoinAsync("user-kicked", jti);
            await h.WaitForAsync(() => h.Server.EntityCount == 1, "player in the world");

            time.Advance(TimeSpan.FromSeconds(7));
            Assert.True(await h.Server.KickPlayerAsync("user-kicked", jti));

            await h.WaitForAsync(() => SessionEnds(stream).Count == 1 && h.Server.EntityCount == 0,
                "session_end after the kick");
            Assert.Equal(0, h.Server.PendingHolds);
        }

        using var doc = Assert.Single(SessionEnds(stream));
        JsonElement root = doc.RootElement;
        Assert.Equal("kicked", root.GetProperty("reason").GetString());
        Assert.Equal(7, root.GetProperty("duration_s").GetInt64());
        Assert.Equal(PlayerId("user-kicked"), root.GetProperty("player_id").GetString());
    }

    [Fact]
    public async Task ATransfer_YieldsOneSessionEnd_Transferred()
    {
        var stream = new AnalyticsRecordingStream();
        var time = new AnalyticsManualTime(AnalyticsTestSupport.Start);

        await using (var h = await Harness.StartAsync(stream, time, hold: TimeSpan.FromSeconds(30)))
        {
            using var client = await h.JoinAsync("user-transfer");
            await h.WaitForAsync(() => h.Server.EntityCount == 1, "player in the world");

            time.Advance(TimeSpan.FromSeconds(3));
            var net = client.GetStream();
            var request = WireProtocol.NewEnvelope(MsgType.TransferMap,
                new TransferMapRequest { MapId = "map_other" }, WireEncoding.Json);
            await net.WriteAsync(WireProtocol.Encode(request));
            await net.FlushAsync();
            var reply = await HardeningHarness.ReadUntilAsync(net, MsgType.TransferMapResp);
            Assert.True(WireProtocol.GetPayload<TransferMapResponse>(reply).Ok);

            await h.WaitForAsync(() => SessionEnds(stream).Count == 1 && h.Server.EntityCount == 0,
                "session_end after the transfer");
            Assert.Equal(0, h.Server.PendingHolds);
        }

        using var doc = Assert.Single(SessionEnds(stream));
        JsonElement root = doc.RootElement;
        Assert.Equal("transferred", root.GetProperty("reason").GetString());
        Assert.Equal(3, root.GetProperty("duration_s").GetInt64());
        Assert.Equal(MapId, root.GetProperty("map_id").GetString());
    }

    [Fact]
    public async Task ALevelChange_YieldsALevelEvent_WithPreviousLevel_OmittedWithoutAnEntity()
    {
        var stream = new AnalyticsRecordingStream();
        var time = new AnalyticsManualTime(AnalyticsTestSupport.Start);
        var emitter = new AnalyticsEmitter(stream, AnalyticsTestSupport.EnabledSettings(), gameId: null,
            NullLogger.Instance, metrics: null, time);
        try
        {
            await using (var host = new GameServerHost(new ServerOptions
            {
                ServerAddr = ":0",
                ServerId = ServerId,
                MapId = MapId,
                TickRate = 20,
                JoinTokenSecret = JoinSecret,
                Content = V3ServerHarness.LoadContent().Database,
                Analytics = emitter,
                LoggerFactory = NullLoggerFactory.Instance,
            }))
            {
                Assert.Same(emitter, host.Analytics);
                host.World.AddEntity(TestHelpers.CreatePlayer("player"));
                host.SetEconomyLevel("player", 3);

                host.ApplyEconomyLevelChange("player", 4);
                Assert.True(host.World.TryGetPlayerPersistView("player", out var view));
                Assert.Equal(4, view.Level);

                // No entity in the world: the event still goes out, without previous_level.
                host.ApplyEconomyLevelChange("missing", 2);
                // Below 1: no event at all.
                host.ApplyEconomyLevelChange("player", 0);

                Assert.True(await AnalyticsTestSupport.EventuallyAsync(() => Levels(stream).Count == 2));
            }
        }
        finally
        {
            await emitter.DisposeAsync();
        }

        var levels = Levels(stream);
        Assert.Equal(2, levels.Count);
        JsonElement withEntity = levels[0].RootElement;
        Assert.Equal("level", withEntity.GetProperty("type").GetString());
        Assert.Equal(PlayerId("player"), withEntity.GetProperty("player_id").GetString());
        Assert.Equal(4, withEntity.GetProperty("level").GetInt32());
        Assert.Equal(3, withEntity.GetProperty("previous_level").GetInt32());

        JsonElement withoutEntity = levels[1].RootElement;
        Assert.Equal(PlayerId("missing"), withoutEntity.GetProperty("player_id").GetString());
        Assert.Equal(2, withoutEntity.GetProperty("level").GetInt32());
        Assert.False(withoutEntity.TryGetProperty("previous_level", out _));
        foreach (var d in levels) d.Dispose();
        Assert.Empty(SessionEnds(stream));
    }

    [Fact]
    public async Task WithoutAnEmitter_TheServerOwnsADisabledOne_CountingNoSink()
    {
        await using var host = new GameServerHost(new ServerOptions
        {
            ServerAddr = ":0",
            ServerId = ServerId,
            MapId = MapId,
            TickRate = 20,
            JoinTokenSecret = JoinSecret,
            Content = V3ServerHarness.LoadContent().Database,
            LoggerFactory = NullLoggerFactory.Instance,
        });
        Assert.False(host.Analytics.Enabled);

        host.World.AddEntity(TestHelpers.CreatePlayer("player"));
        host.ApplyEconomyLevelChange("player", 5);
        Assert.Equal(1, host.Analytics.Dropped(AnalyticsDropReason.NoSink));
        Assert.Equal(0, host.Analytics.Published);
    }

    // ── plumbing ────────────────────────────────────────────────────────────────

    private static string PlayerId(string userId) =>
        AnalyticsPseudonym.PlayerId(Convert.FromHexString(AnalyticsTestSupport.PlanKeyHex), userId);

    private static List<JsonDocument> SessionEnds(AnalyticsRecordingStream stream) =>
        OfType(stream, AnalyticsEmitter.TypeSessionEnd);

    private static List<JsonDocument> Levels(AnalyticsRecordingStream stream) =>
        OfType(stream, AnalyticsEmitter.TypeLevel);

    private static List<JsonDocument> OfType(AnalyticsRecordingStream stream, string type)
    {
        var result = new List<JsonDocument>();
        foreach (var (_, evt) in stream.Events)
        {
            if (evt.Type != type) continue;
            result.Add(JsonDocument.Parse(evt.Payload));
        }
        return result;
    }

    private static async Task SendDisconnectAsync(Stream stream)
    {
        var env = WireProtocol.NewEnvelope(MsgType.Disconnect, new DisconnectMessage { Reason = "quit" }, WireEncoding.Json);
        await stream.WriteAsync(WireProtocol.Encode(env));
        await stream.FlushAsync();
    }

    /// <summary>
    /// A live server on an ephemeral port with an enabled emitter the harness owns. Disposal
    /// order is the production one: the server first (its shutdown ends the open stays), the
    /// emitter after it (draining the queue into the stream).
    /// </summary>
    private sealed class Harness : IAsyncDisposable
    {
        public required GameServerHost Server { get; init; }
        public required AnalyticsEmitter Emitter { get; init; }
        public required int Port { get; init; }
        public required CancellationTokenSource Cts { get; init; }
        public required Task RunTask { get; init; }

        public static async Task<Harness> StartAsync(IEventStream stream, TimeProvider time, TimeSpan hold)
        {
            var emitter = new AnalyticsEmitter(stream, AnalyticsTestSupport.EnabledSettings(), gameId: null,
                NullLogger.Instance, metrics: null, time);
            var server = new GameServerHost(new ServerOptions
            {
                ServerAddr = ":0",
                ServerId = ServerId,
                MapId = MapId,
                Mode = "map",
                Transport = TransportKind.Kcp,
                TickRate = 20,
                Capacity = 16,
                JoinTokenSecret = JoinSecret,
                HoldTtl = hold,
                SaveInterval = TimeSpan.FromHours(1),
                Analytics = emitter,
                LoggerFactory = NullLoggerFactory.Instance,
            });
            Assert.Same(emitter, server.Analytics);
            var cts = new CancellationTokenSource();
            var (runTask, port) = await TestPorts.StartServerAsync(server, cts.Token);
            return new Harness { Server = server, Emitter = emitter, Port = port, Cts = cts, RunTask = runTask };
        }

        public async Task<KcpTestClient> JoinAsync(string userId, string? jti = null)
        {
            var client = new KcpTestClient();
            for (int attempt = 0; ; attempt++)
            {
                try
                {
                    await client.ConnectAsync(IPAddress.Loopback, Port);
                    break;
                }
                catch (SocketException) when (attempt < 60)
                {
                    await Task.Delay(50);
                }
            }

            var stream = client.GetStream();
            var join = WireProtocol.NewEnvelope(MsgType.JoinToken, new JoinTokenRequest
            {
                Token = TestHelpers.CreateTestJwt(userId, ServerId, JoinSecret, jti: jti),
                ProtocolVersion = WireProtocol.ProtocolVersion,
            }, WireEncoding.Json);
            await stream.WriteAsync(WireProtocol.Encode(join));
            await stream.FlushAsync();
            var reply = await HardeningHarness.ReadUntilAsync(stream, MsgType.JoinTokenResp);
            var resp = WireProtocol.GetPayload<JoinTokenResponse>(reply);
            Assert.True(resp.Ok, resp.Error);
            return client;
        }

        /// <summary>Poll until <paramref name="predicate"/> holds (Stopwatch, never DateTime.UtcNow, #153).</summary>
        public async Task WaitForAsync(Func<bool> predicate, string what, TimeSpan? timeout = null)
        {
            var limit = timeout ?? TimeSpan.FromSeconds(15);
            var sw = System.Diagnostics.Stopwatch.StartNew();
            while (sw.Elapsed < limit)
            {
                if (predicate()) return;
                await Task.Delay(20);
            }
            Assert.Fail($"{what} not met within {limit.TotalSeconds:F0}s " +
                        $"(entities={Server.EntityCount}, holds={Server.PendingHolds}, " +
                        $"connections={Server.Connections}, published={Emitter.Published})");
        }

        public async ValueTask DisposeAsync()
        {
            Cts.Cancel();
            await Server.ShutdownAsync();
            try { await RunTask; } catch (OperationCanceledException) { /* expected */ }
            await Server.DisposeAsync();
            await Emitter.DisposeAsync();
            Cts.Dispose();
        }
    }
}
