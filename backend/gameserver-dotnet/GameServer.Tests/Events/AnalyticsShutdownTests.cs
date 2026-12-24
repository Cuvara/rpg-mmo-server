using System.Text.Json;
using GameServer.Events;
using GameServer.Tests.Analytics;
using Microsoft.Extensions.Logging.Abstractions;

namespace GameServer.Tests.Events;

/// <summary>
/// Shutdown ends every open stay with one <c>session_end</c> each, and those events bypass
/// the per-process bucket (100 per second): a server shutting down with more than 100 open
/// stays must not drop the excess as <c>rate_process</c>. A <c>session_end</c> outside
/// shutdown still takes the process bucket. Joins <see cref="AnalyticsHooksCollection"/>
/// with the other emitter tests.
/// </summary>
[Collection(AnalyticsHooksCollection.Name)]
public sealed class AnalyticsShutdownTests
{
    private const string Map = "map_01";

    private readonly AnalyticsManualTime _time = new(AnalyticsTestSupport.Start);

    private AnalyticsEmitter NewEmitter(IEventStream stream) =>
        new(stream, AnalyticsTestSupport.EnabledSettings(), null, NullLogger.Instance, null, _time);

    [Theory]
    [InlineData(101)]
    [InlineData(250)]
    public async Task EndAllSessions_MoreThan100OpenStays_EmitsOneSessionEndEach(int stays)
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        for (int p = 0; p < stays; p++) emitter.PlayerConnected("user-" + p, Map);
        _time.Advance(TimeSpan.FromSeconds(42));

        // The clock does not move during shutdown, so the process bucket cannot refill.
        emitter.EndAllSessions(SessionEndReason.Disconnected);
        await emitter.DisposeAsync();

        Assert.Equal(0, emitter.Dropped(AnalyticsDropReason.RateProcess));
        Assert.Equal(new AnalyticsCounters(stays, 0, 0, 0, 0, 0, 0, 0), emitter.Counters());
        Assert.Equal(stays, stream.Events.Count);

        var playerIds = new HashSet<string>(StringComparer.Ordinal);
        foreach (var (name, evt) in stream.Events)
        {
            Assert.Equal(EventStreams.Analytics, name);
            Assert.Equal(AnalyticsEmitter.TypeSessionEnd, evt.Type);
            using var doc = JsonDocument.Parse(evt.Payload);
            JsonElement e = doc.RootElement;
            Assert.Equal("disconnected", e.GetProperty("reason").GetString());
            Assert.Equal(42, e.GetProperty("duration_s").GetInt64());
            Assert.Equal(Map, e.GetProperty("map_id").GetString());
            Assert.True(playerIds.Add(e.GetProperty("player_id").GetString()!), "one session_end per stay");
        }
        Assert.Equal(stays, playerIds.Count);
    }

    [Fact]
    public async Task EndAllSessions_DoesNotSpendTheProcessBucket()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        for (int p = 0; p < 150; p++) emitter.PlayerConnected("user-" + p, Map);
        emitter.EndAllSessions(SessionEndReason.Disconnected);

        // The process bucket is still full: 100 level events pass, the 101st does not.
        for (int i = 0; i < 100; i++) emitter.Level("offline-user", 2 + i, 1 + i);
        Assert.Equal(0, emitter.Dropped(AnalyticsDropReason.RateProcess));
        emitter.Level("offline-user", 500, 499);
        Assert.Equal(1, emitter.Dropped(AnalyticsDropReason.RateProcess));

        await emitter.DisposeAsync();
        Assert.Equal(250, emitter.Published);
    }

    [Fact]
    public async Task EndSession_OutsideShutdown_StillTakesTheProcessBucket()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        for (int p = 0; p < 101; p++) emitter.PlayerConnected("user-" + p, Map);

        for (int p = 0; p < 101; p++) emitter.EndSession("user-" + p, SessionEndReason.Left);

        await emitter.DisposeAsync();
        Assert.Equal(100, emitter.Published);
        Assert.Equal(1, emitter.Dropped(AnalyticsDropReason.RateProcess));
    }
}
