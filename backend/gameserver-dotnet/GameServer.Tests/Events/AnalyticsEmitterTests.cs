using System.Text;
using System.Text.Json;
using GameServer.Analytics;
using GameServer.Events;
using GameServer.Observability;
using GameServer.Tests.Analytics;
using Microsoft.Extensions.Logging.Abstractions;
using Shared.GameLogic.EngineHooks;

namespace GameServer.Tests.Events;

/// <summary>
/// The analytics emitter (ADR 0004 sections 1, 3 and 4): the envelope, stays and
/// <c>session_end</c>, every drop reason, the disabled emitter, and the allocation-free
/// custom-event sink. It sets <see cref="AnalyticsHooks"/> static state (allowlists, envelope
/// reserve), so it shares the <see cref="AnalyticsHooksCollection"/> and restores the state
/// in <see cref="Dispose"/>.
/// </summary>
[Collection(AnalyticsHooksCollection.Name)]
public sealed class AnalyticsEmitterTests : IDisposable
{
    private const string Quest = "quest.completed";
    private const string Map = "map_01";
    private const string User = AnalyticsTestSupport.PlanUserId;

    private static readonly string Name32 = "n" + new string('a', 31);
    private static readonly string[] LongKeys = MakeLongKeys();
    private static readonly string[] TestNames = [Quest, "boss_kill", Name32];
    private static readonly string[] TestKeys = ["quest_id", "gold", "ratio", "elite", .. LongKeys];

    private static readonly string[] EnvelopeFields =
        ["schema", "schema_version", "event_id", "type", "occurred_at", "game_id", "player_id"];

    private static readonly string[] ForbiddenFields =
    [
        "ip", "ip_address", "email", "device", "device_id", "username", "display_name",
        "position", "pos", "x", "y", "z", "user_id", "entity_id", "server_id", "transaction_id",
    ];

    private readonly int _savedEnvelopeBytes;
    private readonly string[] _savedNames;
    private readonly string[] _savedKeys;
    private readonly AnalyticsManualTime _time = new(AnalyticsTestSupport.Start);

    public AnalyticsEmitterTests()
    {
        _savedEnvelopeBytes = AnalyticsHooks.EventEnvelopeBytes;
        _savedNames = AnalyticsHooks.AllowedEventNames.ToArray();
        _savedKeys = AnalyticsHooks.AllowedDataKeys.ToArray();

        AnalyticsHooks.SetAllowlistsForTests(TestNames, TestKeys);
        AnalyticsHooks.EventEnvelopeBytes = AnalyticsEmitter.EnvelopeReserveBytes(null);
    }

    public void Dispose()
    {
        AnalyticsHooks.EventEnvelopeBytes = _savedEnvelopeBytes;
        AnalyticsHooks.SetAllowlistsForTests(_savedNames, _savedKeys);
    }

    private static string[] MakeLongKeys()
    {
        var keys = new string[CustomEventData.MaxSlots];
        for (int i = 0; i < keys.Length; i++) keys[i] = (char)('a' + i) + new string('x', 23);
        return keys;
    }

    private static CustomEventData ValidData()
    {
        var data = new CustomEventData();
        data.AddToken("quest_id", "q.forest:01");
        data.AddInteger("gold", 250);
        data.AddNumber("ratio", 0.75);
        data.AddBoolean("elite", true);
        return data;
    }

    private AnalyticsEmitter NewEmitter(IEventStream? stream, string? gameId = null, GameMetrics? metrics = null) =>
        new(stream, AnalyticsTestSupport.EnabledSettings(), gameId, NullLogger.Instance, metrics, _time);

    private static async Task<List<JsonElement>> DrainAsync(AnalyticsEmitter emitter, AnalyticsRecordingStream stream)
    {
        await emitter.DisposeAsync();
        var events = new List<JsonElement>();
        foreach (var (name, evt) in stream.Events)
        {
            Assert.Equal(EventStreams.Analytics, name);
            using var doc = JsonDocument.Parse(evt.Payload);
            JsonElement root = doc.RootElement.Clone();
            Assert.Equal(evt.Type, root.GetProperty("type").GetString());
            events.Add(root);
        }
        return events;
    }

    private static string[] FieldNames(JsonElement e) => e.EnumerateObject().Select(p => p.Name).ToArray();

    private static void AssertEnvelope(JsonElement e, string type, string gameId = "cuvara")
    {
        Assert.Equal("cuvara.analytics-event", e.GetProperty("schema").GetString());
        Assert.Equal(JsonValueKind.Number, e.GetProperty("schema_version").ValueKind);
        Assert.Equal("1", e.GetProperty("schema_version").GetRawText());
        Assert.Equal(type, e.GetProperty("type").GetString());
        Assert.Equal(gameId, e.GetProperty("game_id").GetString());
        Assert.Equal(AnalyticsTestSupport.PlanPlayerId, e.GetProperty("player_id").GetString());
        Assert.Matches("^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$",
            e.GetProperty("event_id").GetString());
        Assert.Matches(@"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$", e.GetProperty("occurred_at").GetString());
    }

    // ── Envelope ────────────────────────────────────────────────────────────

    [Fact]
    public async Task SessionEnd_EnvelopeFieldsInOrder()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);
        _time.Advance(TimeSpan.FromSeconds(42.9));
        emitter.EndSession(User, SessionEndReason.Left);

        var e = Assert.Single(await DrainAsync(emitter, stream));
        Assert.Equal([.. EnvelopeFields, "reason", "duration_s", "map_id"], FieldNames(e));
        AssertEnvelope(e, "session_end");
        Assert.Equal("left", e.GetProperty("reason").GetString());
        Assert.Equal("42", e.GetProperty("duration_s").GetRawText());
        Assert.Equal(Map, e.GetProperty("map_id").GetString());
    }

    [Theory]
    [InlineData(SessionEndReason.Left, "left")]
    [InlineData(SessionEndReason.Disconnected, "disconnected")]
    [InlineData(SessionEndReason.Kicked, "kicked")]
    [InlineData(SessionEndReason.Transferred, "transferred")]
    public async Task SessionEnd_CarriesTheReason(SessionEndReason reason, string label)
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);
        emitter.EndSession(User, reason);

        var e = Assert.Single(await DrainAsync(emitter, stream));
        Assert.Equal(label, e.GetProperty("reason").GetString());
        Assert.Equal("0", e.GetProperty("duration_s").GetRawText());
    }

    [Fact]
    public async Task Level_WithAndWithoutPreviousLevel()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);
        emitter.Level(User, 5, 4);
        emitter.Level(User, 6, null);
        // No open stay: the pseudonym is computed on the spot and is the same value.
        emitter.EndSession(User, SessionEndReason.Left);
        emitter.Level(User, 7, null);

        var events = await DrainAsync(emitter, stream);
        Assert.Equal(4, events.Count);

        Assert.Equal([.. EnvelopeFields, "level", "previous_level"], FieldNames(events[0]));
        AssertEnvelope(events[0], "level");
        Assert.Equal(5, events[0].GetProperty("level").GetInt32());
        Assert.Equal(4, events[0].GetProperty("previous_level").GetInt32());

        Assert.Equal([.. EnvelopeFields, "level"], FieldNames(events[1]));
        Assert.Equal(6, events[1].GetProperty("level").GetInt32());

        Assert.Equal("session_end", events[2].GetProperty("type").GetString());

        Assert.Equal([.. EnvelopeFields, "level"], FieldNames(events[3]));
        AssertEnvelope(events[3], "level");
        Assert.Equal(7, events[3].GetProperty("level").GetInt32());
    }

    [Fact]
    public async Task Custom_DataSlotsInOrderWithEachValueKind()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream, gameId: "testgame2");
        emitter.PlayerConnected(User, Map);

        var data = new CustomEventData();
        data.AddToken("quest_id", "q.forest:01");
        data.AddInteger("gold", -9223372036854775808);
        data.AddNumber("ratio", 0.75);
        data.AddBoolean("elite", false);
        Assert.Equal(AnalyticsEmitResult.Accepted, emitter.OnCustomEvent(User, Quest, in data));

        var e = Assert.Single(await DrainAsync(emitter, stream));
        Assert.Equal([.. EnvelopeFields, "name", "data"], FieldNames(e));
        AssertEnvelope(e, "custom", gameId: "testgame2");
        Assert.Equal(Quest, e.GetProperty("name").GetString());

        JsonElement d = e.GetProperty("data");
        Assert.Equal(["quest_id", "gold", "ratio", "elite"], FieldNames(d));
        Assert.Equal(JsonValueKind.String, d.GetProperty("quest_id").ValueKind);
        Assert.Equal("q.forest:01", d.GetProperty("quest_id").GetString());
        Assert.Equal("-9223372036854775808", d.GetProperty("gold").GetRawText());
        Assert.Equal(0.75, d.GetProperty("ratio").GetDouble());
        Assert.Equal(JsonValueKind.False, d.GetProperty("elite").ValueKind);
    }

    [Fact]
    public async Task Custom_IntegerIsAJsonIntegerAndNumberIsAJsonNumber()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);
        var data = new CustomEventData();
        data.AddInteger("gold", 250);
        data.AddNumber("ratio", 2.0);
        data.AddBoolean("elite", true);
        emitter.OnCustomEvent(User, Quest, in data);

        var e = Assert.Single(await DrainAsync(emitter, stream));
        JsonElement d = e.GetProperty("data");
        Assert.Equal("250", d.GetProperty("gold").GetRawText());
        Assert.Equal(JsonValueKind.Number, d.GetProperty("ratio").ValueKind);
        Assert.Equal(2.0, d.GetProperty("ratio").GetDouble());
        Assert.Equal(JsonValueKind.True, d.GetProperty("elite").ValueKind);
    }

    [Fact]
    public async Task OccurredAt_IsUtcWithThreeFractionalDigits_AndEventIdIsVersion7()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);
        emitter.Level(User, 2, 1);
        // Sub-millisecond time is truncated, as Go's ".000" layout does.
        _time.Advance(TimeSpan.FromTicks(9_999));
        emitter.Level(User, 3, 2);

        var events = await DrainAsync(emitter, stream);
        Assert.Equal(2, events.Count);
        foreach (var e in events)
        {
            Assert.Equal("2026-12-23T01:02:03.004Z", e.GetProperty("occurred_at").GetString());

            string id = e.GetProperty("event_id").GetString()!;
            Assert.Equal(id.ToLowerInvariant(), id);
            var guid = Guid.Parse(id);
            Assert.Equal(7, guid.Version);
            // The first 48 bits are the Unix milliseconds of occurred_at.
            long ms = Convert.ToInt64(id.Replace("-", "")[..12], 16);
            Assert.Equal(AnalyticsTestSupport.Start.ToUnixTimeMilliseconds(), ms);
        }
        Assert.NotEqual(events[0].GetProperty("event_id").GetString(), events[1].GetProperty("event_id").GetString());
    }

    [Fact]
    public async Task Payloads_CarryNoRawIdAndNoForbiddenField()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);
        var data = ValidData();
        emitter.OnCustomEvent(User, Quest, in data);
        emitter.Level(User, 2, 1);
        emitter.EndSession(User, SessionEndReason.Kicked);
        await emitter.DisposeAsync();

        Assert.Equal(3, stream.Events.Count);
        foreach (var (_, evt) in stream.Events)
        {
            string text = Encoding.UTF8.GetString(evt.Payload);
            Assert.DoesNotContain(User, text);
            Assert.DoesNotContain(AnalyticsTestSupport.PlanKeyHex, text);
            using var doc = JsonDocument.Parse(evt.Payload);
            AssertNoForbiddenField(doc.RootElement);
        }
    }

    private static void AssertNoForbiddenField(JsonElement e)
    {
        if (e.ValueKind != JsonValueKind.Object) return;
        foreach (var p in e.EnumerateObject())
        {
            Assert.DoesNotContain(p.Name, ForbiddenFields);
            AssertNoForbiddenField(p.Value);
        }
    }

    // ── Envelope reserve ─────────────────────────────────────────────────────

    [Theory]
    [InlineData(null)]
    [InlineData("testgame2")]
    [InlineData("abcdefghijklmnopqrstuvwx")]   // the longest valid game id, 24 characters
    public async Task EnvelopeReserve_KeepsEveryValidEventWithinTheEventLimit(string? gameId)
    {
        int reserve = AnalyticsEmitter.EnvelopeReserveBytes(gameId);
        Assert.InRange(reserve, 1, AnalyticsHookBinding.MaxEventBytes - 1);
        // With the largest name and data the size limits allow, the whole-event check can
        // never be the limit that bites: the reserve leaves room.
        Assert.True(reserve + AnalyticsHooks.MaxNameLength + AnalyticsHookBinding.MaxDataBytes
                    <= AnalyticsHookBinding.MaxEventBytes);
        AnalyticsHooks.EventEnvelopeBytes = reserve;

        var cases = new List<CustomEventData>();
        var numbers = new CustomEventData();
        var tokens = new CustomEventData();
        var integers = new CustomEventData();
        foreach (string key in LongKeys)
        {
            numbers.AddNumber(key, -1.7976931348623157E+308);
            tokens.AddToken(key, new string('t', 32));
            integers.AddInteger(key, long.MinValue);
        }
        cases.Add(numbers);
        cases.Add(tokens);
        cases.Add(integers);
        cases.Add(default);

        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream, gameId);
        emitter.PlayerConnected(User, Map);
        foreach (var data in cases)
        {
            Assert.Equal(AnalyticsRejectReason.None, AnalyticsHookBinding.Validate(Name32, in data));
            _time.Advance(TimeSpan.FromSeconds(1));
            Assert.Equal(AnalyticsEmitResult.Accepted, emitter.OnCustomEvent(User, Name32, in data));
        }
        await emitter.DisposeAsync();

        var payloads = stream.Events.Select(x => x.Event.Payload).ToArray();
        Assert.Equal(cases.Count, payloads.Length);
        for (int i = 0; i < payloads.Length; i++)
        {
            var data = cases[i];
            int bound = reserve + Name32.Length + AnalyticsHookBinding.DataBytesUpperBound(in data);
            Assert.True(payloads[i].Length <= bound, $"case {i}: {payloads[i].Length} > bound {bound}");
            Assert.True(payloads[i].Length <= AnalyticsHookBinding.MaxEventBytes);
        }
        // The empty-data case is exact: the reserve is the envelope with an empty name and data.
        Assert.Equal(reserve + Name32.Length, payloads[^1].Length);
        Assert.Equal(0, emitter.Dropped(AnalyticsDropReason.TooLarge));
    }

    // ── Stays ───────────────────────────────────────────────────────────────

    [Fact]
    public async Task ReconnectInsideTheHold_YieldsOneSessionEnd_WithTheDurationFromTheFirstJoin()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);

        emitter.PlayerConnected(User, Map);
        _time.Advance(TimeSpan.FromSeconds(5.9));
        emitter.PlayerDisconnected(User);
        _time.Advance(TimeSpan.FromSeconds(10));
        emitter.PlayerConnected(User, "map_other");   // reconnect inside the hold
        _time.Advance(TimeSpan.FromSeconds(3));
        emitter.PlayerDisconnected(User);
        _time.Advance(TimeSpan.FromSeconds(30));
        emitter.EndSession(User, SessionEndReason.Disconnected);   // hold expired

        var e = Assert.Single(await DrainAsync(emitter, stream));
        Assert.Equal("disconnected", e.GetProperty("reason").GetString());
        Assert.Equal("48", e.GetProperty("duration_s").GetRawText());   // floor(5.9 + 10 + 3 + 30)
        Assert.Equal(Map, e.GetProperty("map_id").GetString());          // the stay's first map
    }

    [Fact]
    public async Task DoubleEndSession_EmitsOnce_AndANewJoinOpensANewStay()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);
        _time.Advance(TimeSpan.FromSeconds(7));
        emitter.EndSession(User, SessionEndReason.Transferred);
        emitter.EndSession(User, SessionEndReason.Left);
        emitter.EndSession("never-joined", SessionEndReason.Left);

        _time.Advance(TimeSpan.FromSeconds(100));
        emitter.PlayerConnected(User, Map);
        _time.Advance(TimeSpan.FromSeconds(2));
        emitter.EndSession(User, SessionEndReason.Left);

        var events = await DrainAsync(emitter, stream);
        Assert.Equal(2, events.Count);
        Assert.Equal("transferred", events[0].GetProperty("reason").GetString());
        Assert.Equal("7", events[0].GetProperty("duration_s").GetRawText());
        Assert.Equal("left", events[1].GetProperty("reason").GetString());
        Assert.Equal("2", events[1].GetProperty("duration_s").GetRawText());
        Assert.Equal(2, emitter.Published);
    }

    [Fact]
    public async Task EndAllSessions_EmitsOnePerOpenStay()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected("user-a", Map);
        emitter.PlayerConnected("user-b", Map);
        emitter.PlayerDisconnected("user-b");
        emitter.EndAllSessions(SessionEndReason.Left);
        emitter.EndAllSessions(SessionEndReason.Left);

        var events = await DrainAsync(emitter, stream);
        Assert.Equal(2, events.Count);
        Assert.All(events, e => Assert.Equal("left", e.GetProperty("reason").GetString()));
        Assert.NotEqual(events[0].GetProperty("player_id").GetString(), events[1].GetProperty("player_id").GetString());
    }

    // ── Disabled ────────────────────────────────────────────────────────────

    public static TheoryData<bool, bool> DisabledCases() => new()
    {
        // stream present, key present
        { false, true },
        { true, false },
        { false, false },
    };

    [Theory]
    [MemberData(nameof(DisabledCases))]
    public async Task DisabledEmitter_CountsNoSinkForEveryType(bool withStream, bool withKey)
    {
        var stream = new AnalyticsRecordingStream();
        var settings = withKey ? AnalyticsTestSupport.EnabledSettings() : AnalyticsSettings.Disabled;
        var emitter = new AnalyticsEmitter(withStream ? stream : null, settings, null, NullLogger.Instance, null, _time);
        Assert.False(emitter.Enabled);

        emitter.PlayerConnected(User, Map);
        var data = ValidData();
        Assert.Equal(AnalyticsEmitResult.NoSink, emitter.OnCustomEvent(User, Quest, in data));
        emitter.Level(User, 2, 1);
        emitter.EndSession(User, SessionEndReason.Left);
        await emitter.DisposeAsync();

        Assert.Equal(new AnalyticsCounters(0, 0, 0, 0, 0, 3, 0, 0), emitter.Counters());
        Assert.Empty(stream.Events);
    }

    [Fact]
    public async Task CreateAsync_IsDisabledWithoutKeyOrRedis()
    {
        var factory = NullLoggerFactory.Instance;
        await using var noKey = await AnalyticsEmitter.CreateAsync(
            AnalyticsSettings.Disabled, "127.0.0.1:6379", null, null, factory, null);
        await using var noRedis = await AnalyticsEmitter.CreateAsync(
            AnalyticsTestSupport.EnabledSettings(), null, null, null, factory, null);
        await using var blankRedis = await AnalyticsEmitter.CreateAsync(
            AnalyticsTestSupport.EnabledSettings(), "  ", null, null, factory, null);

        Assert.False(noKey.Enabled);
        Assert.False(noRedis.Enabled);
        Assert.False(blankRedis.Enabled);
        Assert.Equal("cuvara", noRedis.GameId);
    }

    // ── Drop reasons ────────────────────────────────────────────────────────

    [Fact]
    public async Task RateSession_AfterBurstTen_ThenRefillsOnePerSecond()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);
        var data = ValidData();

        for (int i = 0; i < 10; i++)
            Assert.Equal(AnalyticsEmitResult.Accepted, emitter.OnCustomEvent(User, Quest, in data));
        Assert.Equal(AnalyticsEmitResult.RateLimited, emitter.OnCustomEvent(User, Quest, in data));
        Assert.Equal(1, emitter.Dropped(AnalyticsDropReason.RateSession));

        // Half-second steps keep the refill exact in binary floating point.
        _time.Advance(TimeSpan.FromMilliseconds(500));
        Assert.Equal(AnalyticsEmitResult.RateLimited, emitter.OnCustomEvent(User, Quest, in data));
        _time.Advance(TimeSpan.FromMilliseconds(500));
        Assert.Equal(AnalyticsEmitResult.Accepted, emitter.OnCustomEvent(User, Quest, in data));
        Assert.Equal(AnalyticsEmitResult.RateLimited, emitter.OnCustomEvent(User, Quest, in data));

        // Level events share the player's bucket.
        emitter.Level(User, 2, 1);
        Assert.Equal(4, emitter.Dropped(AnalyticsDropReason.RateSession));

        // A long idle refills to the burst, not beyond it.
        _time.Advance(TimeSpan.FromHours(1));
        int accepted = 0;
        for (int i = 0; i < 20; i++)
            if (emitter.OnCustomEvent(User, Quest, in data) == AnalyticsEmitResult.Accepted) accepted++;
        Assert.Equal(10, accepted);

        await emitter.DisposeAsync();
        Assert.Equal(21, emitter.Published);
        Assert.Equal(14, emitter.Dropped(AnalyticsDropReason.RateSession));
        Assert.Equal(0, emitter.Dropped(AnalyticsDropReason.RateProcess));
    }

    [Fact]
    public async Task RateProcess_After100EventsAcrossPlayersAndTypes()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        var data = ValidData();

        for (int p = 0; p < 11; p++) emitter.PlayerConnected("user-" + p, Map);
        for (int p = 0; p < 9; p++)
            for (int i = 0; i < 10; i++)
                Assert.Equal(AnalyticsEmitResult.Accepted, emitter.OnCustomEvent("user-" + p, Quest, in data));
        for (int i = 0; i < 9; i++) emitter.Level("user-9", 2 + i, 1 + i);
        emitter.EndSession("user-10", SessionEndReason.Left);   // the 100th event: session_end counts too

        // user-9 still has a session token, but the process bucket is empty.
        Assert.Equal(AnalyticsEmitResult.RateLimited, emitter.OnCustomEvent("user-9", Quest, in data));
        emitter.EndSession("user-0", SessionEndReason.Left);
        emitter.Level("offline-user", 3, null);
        Assert.Equal(3, emitter.Dropped(AnalyticsDropReason.RateProcess));
        Assert.Equal(0, emitter.Dropped(AnalyticsDropReason.RateSession));

        // The rate_process drop did not spend user-9's session token.
        _time.Advance(TimeSpan.FromMilliseconds(10));   // refills exactly 1 process token
        Assert.Equal(AnalyticsEmitResult.Accepted, emitter.OnCustomEvent("user-9", Quest, in data));

        await emitter.DisposeAsync();
        Assert.Equal(101, emitter.Published);
    }

    [Fact]
    public async Task NotAllowed_UnknownName_UnknownKey_InvalidLevel_AndNotAConnectedPlayer()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);
        emitter.PlayerConnected("held-user", Map);
        emitter.PlayerDisconnected("held-user");
        var data = ValidData();

        Assert.Equal(AnalyticsEmitResult.Rejected, emitter.OnCustomEvent(User, "unknown.name", in data));

        var unknownKey = new CustomEventData();
        unknownKey.AddInteger("not_declared", 1);
        Assert.Equal(AnalyticsEmitResult.Rejected, emitter.OnCustomEvent(User, Quest, in unknownKey));

        Assert.Equal(AnalyticsEmitResult.Rejected, emitter.OnCustomEvent("stranger", Quest, in data));
        Assert.Equal(AnalyticsEmitResult.Rejected, emitter.OnCustomEvent("held-user", Quest, in data));
        Assert.Equal(AnalyticsEmitResult.Rejected, emitter.OnCustomEvent("", Quest, in data));
        emitter.Level(User, 0, null);

        Assert.Equal(6, emitter.Dropped(AnalyticsDropReason.NotAllowed));

        // A reconnect makes the held player eligible again.
        emitter.PlayerConnected("held-user", Map);
        Assert.Equal(AnalyticsEmitResult.Accepted, emitter.OnCustomEvent("held-user", Quest, in data));

        await emitter.DisposeAsync();
        Assert.Equal(1, emitter.Published);
        Assert.Equal(0, emitter.Dropped(AnalyticsDropReason.TooLarge));
    }

    [Fact]
    public async Task TooLarge_OversizedData()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);

        // Eight 60-character keys: the data bound passes 512 bytes, and the size check runs
        // before the key checks, so this is a size rejection.
        var big = new CustomEventData();
        for (int i = 0; i < CustomEventData.MaxSlots; i++)
            big.AddToken((char)('a' + i) + new string('k', 59), "v");
        Assert.True(AnalyticsHookBinding.DataBytesUpperBound(in big) > AnalyticsHookBinding.MaxDataBytes);

        Assert.Equal(AnalyticsEmitResult.Rejected, emitter.OnCustomEvent(User, Quest, in big));
        Assert.Equal(1, emitter.Dropped(AnalyticsDropReason.TooLarge));
        Assert.Equal(0, emitter.Dropped(AnalyticsDropReason.NotAllowed));

        // The whole-event limit: a reserve that leaves no room for the name.
        AnalyticsHooks.EventEnvelopeBytes = AnalyticsHookBinding.MaxEventBytes - 10;
        var data = ValidData();
        Assert.Equal(AnalyticsEmitResult.Rejected, emitter.OnCustomEvent(User, Quest, in data));
        Assert.Equal(2, emitter.Dropped(AnalyticsDropReason.TooLarge));

        await emitter.DisposeAsync();
        Assert.Empty(stream.Events);
    }

    [Fact]
    public async Task QueueFull_WhenTheStreamBlocks_DropsOldestAndCounts()
    {
        var stream = new AnalyticsBlockingStream();
        var emitter = NewEmitter(stream);

        emitter.Level("user-0", 2, 1);
        await stream.Entered.Task.WaitAsync(TimeSpan.FromSeconds(10));   // the drain holds event 1

        const int More = AnalyticsSettings.QueueCapacity + 25;
        for (int i = 0; i < More; i++)
        {
            _time.Advance(TimeSpan.FromSeconds(1));
            emitter.Level("user-0", 3, 2);
        }
        Assert.Equal(25, emitter.Dropped(AnalyticsDropReason.QueueFull));

        stream.Release();
        Assert.True(await AnalyticsTestSupport.EventuallyAsync(
            () => stream.Events.Count == 1 + AnalyticsSettings.QueueCapacity),
            $"stream saw {stream.Events.Count} events");
        await emitter.DisposeAsync();

        Assert.Equal(1 + AnalyticsSettings.QueueCapacity, emitter.Published);
        Assert.Equal(25, emitter.Dropped(AnalyticsDropReason.QueueFull));

        // After shutdown an offer is dropped and counted, never thrown.
        emitter.Level("user-0", 4, 3);
        Assert.Equal(26, emitter.Dropped(AnalyticsDropReason.QueueFull));
    }

    [Fact]
    public async Task PublishFailed_ThroughTheOwnedRedisEventStream()
    {
        var keys = new List<string>();
        var emitter = await AnalyticsEmitter.CreateWithOwnedStreamAsync(
            AnalyticsTestSupport.EnabledSettings(), null, NullLogger.Instance, null, _time,
            (onDropped, onFailed, onPublished) => Task.FromResult(new RedisEventStream(
                (stream, _) =>
                {
                    lock (keys) keys.Add(RedisEventStream.KeyPrefix + stream);
                    throw new InvalidOperationException("redis is dead");
                },
                NullLogger.Instance, retryDelays: [], streamLabel: EventStreams.Analytics,
                onDropped: onDropped, onPublishFailure: onFailed, onPublished: onPublished)));
        Assert.True(emitter.Enabled);

        emitter.Level(User, 2, 1);
        emitter.Level(User, 3, 2);
        Assert.True(await AnalyticsTestSupport.EventuallyAsync(
            () => emitter.Dropped(AnalyticsDropReason.PublishFailed) == 2));
        await emitter.DisposeAsync();

        Assert.Equal(0, emitter.Published);
        Assert.Equal(2, emitter.Dropped(AnalyticsDropReason.PublishFailed));
        Assert.All(keys, k => Assert.Equal("events:analytics", k));
    }

    [Fact]
    public async Task OwnedRedisEventStream_CountsDeliveriesAndItsOwnQueueDrops()
    {
        var entered = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        var release = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        var metrics = new GameMetrics(Map, "test.analytics." + Guid.NewGuid().ToString("N"));
        var emitter = await AnalyticsEmitter.CreateWithOwnedStreamAsync(
            AnalyticsTestSupport.EnabledSettings(), null, NullLogger.Instance, metrics, _time,
            (onDropped, onFailed, onPublished) => Task.FromResult(new RedisEventStream(
                async (_, _) =>
                {
                    entered.TrySetResult();
                    await release.Task;
                },
                NullLogger.Instance, queueCapacity: 1, retryDelays: [], streamLabel: EventStreams.Analytics,
                onDropped: onDropped, onPublishFailure: onFailed, onPublished: onPublished)));

        emitter.Level(User, 2, 1);
        await entered.Task.WaitAsync(TimeSpan.FromSeconds(10));   // event 1 is in the XADD
        emitter.Level(User, 3, 2);                                  // event 2 waits in the stream queue
        emitter.Level(User, 4, 3);                                  // event 3 displaces event 2
        Assert.True(await AnalyticsTestSupport.EventuallyAsync(
            () => emitter.Dropped(AnalyticsDropReason.QueueFull) == 1));

        release.SetResult();
        Assert.True(await AnalyticsTestSupport.EventuallyAsync(() => emitter.Published == 2));
        await emitter.DisposeAsync();
        metrics.Dispose();

        Assert.Equal(new AnalyticsCounters(2, 0, 0, 0, 0, 0, 1, 0), emitter.Counters());
    }

    [Fact]
    public async Task EveryReason_IsCountedInTheEmitterCounters()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);
        var data = ValidData();

        emitter.OnCustomEvent(User, "unknown.name", in data);                // not_allowed
        var big = new CustomEventData();
        for (int i = 0; i < CustomEventData.MaxSlots; i++) big.AddToken((char)('a' + i) + new string('k', 59), "v");
        emitter.OnCustomEvent(User, Quest, in big);                          // too_large
        for (int i = 0; i < 11; i++) emitter.OnCustomEvent(User, Quest, in data);   // 10 accepted, 1 rate_session
        emitter.CountDrop(AnalyticsDropReason.QueueFull);
        emitter.CountDrop(AnalyticsDropReason.PublishFailed);
        emitter.CountDrop(AnalyticsDropReason.NoSink);
        emitter.CountDrop(AnalyticsDropReason.RateProcess);
        await emitter.DisposeAsync();

        Assert.Equal(new AnalyticsCounters(10, 1, 1, 1, 1, 1, 1, 1), emitter.Counters());
        foreach (var reason in AnalyticsDropReasons.All) Assert.Equal(1, emitter.Dropped(reason));
    }

    // ── Allocation ──────────────────────────────────────────────────────────

    private const int Warmup = 2_000;
    private const int Iterations = 10_000;

    private static long Measure(Func<int> batch, out int hits)
    {
        long before = GC.GetAllocatedBytesForCurrentThread();
        hits = batch();
        return GC.GetAllocatedBytesForCurrentThread() - before;
    }

    /// <summary>
    /// The accepted path allocates nothing. The stream blocks, so the drain parks on one event
    /// and the measured writes never wake a waiting reader; the warm-up fills the queue to its
    /// bound, so the channel's buffer never grows inside the measured region and every
    /// accepted write displaces one queued event (counted queue_full).
    /// </summary>
    [Fact]
    public async Task OnCustomEvent_AcceptedPath_AllocatesNothing()
    {
        var stream = new AnalyticsBlockingStream();
        var metrics = new GameMetrics(Map, "test.analytics.alloc." + Guid.NewGuid().ToString("N"));
        var emitter = NewEmitter(stream, metrics: metrics);
        emitter.PlayerConnected(User, Map);

        int Batch(int n)
        {
            int accepted = 0;
            for (int i = 0; i < n; i++)
            {
                _time.Advance(TimeSpan.FromSeconds(1));
                var data = new CustomEventData();
                data.AddToken("quest_id", "q.forest:01");
                data.AddInteger("gold", i);
                data.AddNumber("ratio", 0.75);
                data.AddBoolean("elite", (i & 1) == 0);
                if (emitter.OnCustomEvent(User, Quest, in data) == AnalyticsEmitResult.Accepted) accepted++;
            }
            return accepted;
        }

        Assert.Equal(1, Batch(1));
        await stream.Entered.Task.WaitAsync(TimeSpan.FromSeconds(10));
        Assert.Equal(AnalyticsSettings.QueueCapacity + Warmup, Batch(AnalyticsSettings.QueueCapacity + Warmup));
        long queueFullBefore = emitter.Dropped(AnalyticsDropReason.QueueFull);

        long allocated = Measure(() => Batch(Iterations), out int hits);

        Assert.Equal(Iterations, hits);
        Assert.Equal(queueFullBefore + Iterations, emitter.Dropped(AnalyticsDropReason.QueueFull));
        Assert.Equal(0L, allocated);

        stream.Release();
        await emitter.DisposeAsync();
        metrics.Dispose();
    }

    public static TheoryData<string> RejectionPaths() => new()
    {
        "not_allowed_name",
        "not_allowed_entity",
        "rate_session",
        "rate_process",
        "no_sink",
        "too_large",
    };

    [Theory]
    [MemberData(nameof(RejectionPaths))]
    public async Task OnCustomEvent_RejectionPath_AllocatesNothing(string path)
    {
        var stream = new AnalyticsRecordingStream();
        var metrics = new GameMetrics(Map, "test.analytics.alloc." + Guid.NewGuid().ToString("N"));
        var emitter = path == "no_sink"
            ? new AnalyticsEmitter(null, AnalyticsTestSupport.EnabledSettings(), null, NullLogger.Instance, metrics, _time)
            : NewEmitter(stream, metrics: metrics);

        string entity = User;
        string name = Quest;
        AnalyticsDropReason reason;
        AnalyticsEmitResult expected;
        bool big = false;
        switch (path)
        {
            case "not_allowed_name":
                emitter.PlayerConnected(User, Map);
                name = "unknown.name";
                reason = AnalyticsDropReason.NotAllowed;
                expected = AnalyticsEmitResult.Rejected;
                break;
            case "not_allowed_entity":
                entity = "stranger";
                reason = AnalyticsDropReason.NotAllowed;
                expected = AnalyticsEmitResult.Rejected;
                break;
            case "rate_session":
                emitter.PlayerConnected(User, Map);
                var first = ValidData();
                for (int i = 0; i < 10; i++) emitter.OnCustomEvent(User, Quest, in first);
                reason = AnalyticsDropReason.RateSession;
                expected = AnalyticsEmitResult.RateLimited;
                break;
            case "rate_process":
                var fill = ValidData();
                for (int p = 0; p < 10; p++)
                {
                    emitter.PlayerConnected("filler-" + p, Map);
                    for (int i = 0; i < 10; i++) emitter.OnCustomEvent("filler-" + p, Quest, in fill);
                }
                emitter.PlayerConnected(User, Map);
                reason = AnalyticsDropReason.RateProcess;
                expected = AnalyticsEmitResult.RateLimited;
                break;
            case "no_sink":
                reason = AnalyticsDropReason.NoSink;
                expected = AnalyticsEmitResult.NoSink;
                break;
            default:
                emitter.PlayerConnected(User, Map);
                big = true;
                reason = AnalyticsDropReason.TooLarge;
                expected = AnalyticsEmitResult.Rejected;
                break;
        }

        string[] bigKeys = new string[CustomEventData.MaxSlots];
        for (int i = 0; i < bigKeys.Length; i++) bigKeys[i] = (char)('a' + i) + new string('k', 59);

        int Batch(int n)
        {
            int hits = 0;
            for (int i = 0; i < n; i++)
            {
                var data = new CustomEventData();
                if (big)
                {
                    for (int k = 0; k < bigKeys.Length; k++) data.AddToken(bigKeys[k], "v");
                }
                else
                {
                    data.AddToken("quest_id", "q.forest:01");
                    data.AddInteger("gold", i);
                    data.AddNumber("ratio", 0.75);
                    data.AddBoolean("elite", true);
                }
                if (emitter.OnCustomEvent(entity, name, in data) == expected) hits++;
            }
            return hits;
        }

        Assert.Equal(Warmup, Batch(Warmup));
        long before = emitter.Dropped(reason);

        long allocated = Measure(() => Batch(Iterations), out int hits);

        // The zero is not vacuous: every iteration took the path under test and was counted.
        Assert.Equal(Iterations, hits);
        Assert.Equal(before + Iterations, emitter.Dropped(reason));
        Assert.Equal(0L, allocated);

        await emitter.DisposeAsync();
        metrics.Dispose();
    }

    [Fact]
    public async Task CustomSink_IsOneCachedDelegateOverOnCustomEvent()
    {
        await using var emitter = NewEmitter(new AnalyticsRecordingStream());
        Assert.Same(emitter.CustomSink, emitter.CustomSink);
        emitter.PlayerConnected(User, Map);
        var data = ValidData();
        Assert.Equal(AnalyticsEmitResult.Accepted, emitter.CustomSink(User, Quest, in data));
    }
}
