using System.Text.Json;
using GameServer.Analytics;
using GameServer.Events;
using GameServer.Observability;
using GameServer.Tests.Events;
using Microsoft.Extensions.Logging.Abstractions;
using Shared.GameLogic.EngineHooks;

namespace GameServer.Tests.Analytics;

/// <summary>
/// Custom analytics events end to end (ADR 0004 sections 1, 3 and 4), wired the way
/// <c>Program.cs</c> wires them: <see cref="AnalyticsHookBinding.Install"/> with the
/// emitter's <see cref="AnalyticsEmitter.CustomSink"/> and
/// <see cref="AnalyticsEmitter.CustomRejectSink"/>, then rule code calls
/// <see cref="AnalyticsHooks.Emit"/>. An accepted event reaches <c>events:analytics</c> with
/// the envelope, its name and its data; a non-connected entity, an Emit-side reject and both
/// rate limits are counted by reason, each exactly once; an uninstalled sink gives NoSink.
/// Sets <see cref="AnalyticsHooks"/> static state, so it joins
/// <see cref="AnalyticsHooksCollection"/> and restores that state in <see cref="Dispose"/>.
/// </summary>
[Collection(AnalyticsHooksCollection.Name)]
public sealed class AnalyticsCustomSinkTests : IDisposable
{
    private const string Quest = "quest.completed";
    private const string Map = "map_01";
    private const string User = AnalyticsTestSupport.PlanUserId;

    private static readonly string[] TestNames = [Quest, "boss_kill"];
    private static readonly string[] TestKeys = ["quest_id", "gold", "ratio", "elite"];

    private readonly AnalyticsSink? _savedSink;
    private readonly AnalyticsRejectSink? _savedRejectSink;
    private readonly int _savedEnvelopeBytes;
    private readonly string[] _savedNames;
    private readonly string[] _savedKeys;
    private readonly AnalyticsManualTime _time = new(AnalyticsTestSupport.Start);

    public AnalyticsCustomSinkTests()
    {
        _savedSink = AnalyticsHooks.Sink;
        _savedRejectSink = AnalyticsHooks.RejectSink;
        _savedEnvelopeBytes = AnalyticsHooks.EventEnvelopeBytes;
        _savedNames = AnalyticsHooks.AllowedEventNames.ToArray();
        _savedKeys = AnalyticsHooks.AllowedDataKeys.ToArray();

        AnalyticsHookBinding.Uninstall();
        AnalyticsHooks.SetAllowlistsForTests(TestNames, TestKeys);
    }

    public void Dispose()
    {
        AnalyticsHookBinding.Uninstall();
        AnalyticsHooks.Sink = _savedSink;
        AnalyticsHooks.RejectSink = _savedRejectSink;
        AnalyticsHooks.EventEnvelopeBytes = _savedEnvelopeBytes;
        AnalyticsHooks.SetAllowlistsForTests(_savedNames, _savedKeys);
    }

    private AnalyticsEmitter NewEmitter(IEventStream? stream, GameMetrics? metrics = null) =>
        new(stream, AnalyticsTestSupport.EnabledSettings(), null, NullLogger.Instance, metrics, _time);

    /// <summary>Installs the emitter's sinks exactly as Program.cs does.</summary>
    private static void Install(AnalyticsEmitter emitter)
    {
        var errors = new List<string>();
        Assert.True(AnalyticsHookBinding.Install(emitter.CustomSink, emitter.CustomRejectSink,
            AnalyticsEmitter.EnvelopeReserveBytes(null), errors, out int names, out int keys),
            string.Join("; ", errors));
        Assert.Equal(TestNames.Length, names);
        Assert.Equal(TestKeys.Length, keys);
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

    /// <summary>Eight 60-character keys: the data bound is above 512 bytes (too_large).</summary>
    private static CustomEventData OversizedData()
    {
        var data = new CustomEventData();
        for (int i = 0; i < CustomEventData.MaxSlots; i++) data.AddToken((char)('a' + i) + new string('k', 59), "v");
        return data;
    }

    private static long TotalDropped(AnalyticsEmitter emitter)
    {
        long total = 0;
        foreach (AnalyticsDropReason reason in AnalyticsDropReasons.All) total += emitter.Dropped(reason);
        return total;
    }

    // ── Accepted ────────────────────────────────────────────────────────────

    [Fact]
    public async Task Emit_ConnectedPlayer_ReachesTheStreamWithEnvelopeNameAndData()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);
        Install(emitter);

        var data = ValidData();
        Assert.Equal(AnalyticsEmitResult.Accepted, AnalyticsHooks.Emit(User, Quest, in data));

        await emitter.DisposeAsync();
        Assert.Equal(1, emitter.Published);
        Assert.Equal(0, TotalDropped(emitter));

        var (streamName, evt) = Assert.Single(stream.Events);
        Assert.Equal(EventStreams.Analytics, streamName);
        Assert.Equal("custom", evt.Type);
        using var doc = JsonDocument.Parse(evt.Payload);
        JsonElement e = doc.RootElement;

        Assert.Equal(
            ["schema", "schema_version", "event_id", "type", "occurred_at", "game_id", "player_id", "name", "data"],
            e.EnumerateObject().Select(p => p.Name).ToArray());
        Assert.Equal("cuvara.analytics-event", e.GetProperty("schema").GetString());
        Assert.Equal(1, e.GetProperty("schema_version").GetInt32());
        Assert.Equal("custom", e.GetProperty("type").GetString());
        Assert.Equal("2026-12-23T01:02:03.004Z", e.GetProperty("occurred_at").GetString());
        Assert.Equal("cuvara", e.GetProperty("game_id").GetString());
        Assert.Equal(AnalyticsTestSupport.PlanPlayerId, e.GetProperty("player_id").GetString());
        Assert.Matches("^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$",
            e.GetProperty("event_id").GetString());
        Assert.Equal(Quest, e.GetProperty("name").GetString());

        JsonElement d = e.GetProperty("data");
        Assert.Equal(["quest_id", "gold", "ratio", "elite"], d.EnumerateObject().Select(p => p.Name).ToArray());
        Assert.Equal("q.forest:01", d.GetProperty("quest_id").GetString());
        Assert.Equal(250, d.GetProperty("gold").GetInt64());
        Assert.Equal(0.75, d.GetProperty("ratio").GetDouble());
        Assert.True(d.GetProperty("elite").GetBoolean());

        // No raw user id anywhere in the payload.
        Assert.DoesNotContain(User, System.Text.Encoding.UTF8.GetString(evt.Payload));
    }

    // ── Rejected by the sink ────────────────────────────────────────────────

    [Fact]
    public async Task Emit_EntityThatIsNotAConnectedPlayer_IsCountedNotAllowed()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected("held-user", Map);
        emitter.PlayerDisconnected("held-user");
        Install(emitter);

        var data = ValidData();
        Assert.Equal(AnalyticsEmitResult.Rejected, AnalyticsHooks.Emit("stranger", Quest, in data));
        Assert.Equal(AnalyticsEmitResult.Rejected, AnalyticsHooks.Emit("held-user", Quest, in data));

        Assert.Equal(2, emitter.Dropped(AnalyticsDropReason.NotAllowed));
        Assert.Equal(2, TotalDropped(emitter));

        await emitter.DisposeAsync();
        Assert.Empty(stream.Events);
    }

    [Fact]
    public async Task Emit_PastThePlayerBucket_IsCountedRateSession()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);
        Install(emitter);

        var data = ValidData();
        for (int i = 0; i < 10; i++)
            Assert.Equal(AnalyticsEmitResult.Accepted, AnalyticsHooks.Emit(User, Quest, in data));
        Assert.Equal(AnalyticsEmitResult.RateLimited, AnalyticsHooks.Emit(User, Quest, in data));
        Assert.Equal(1, emitter.Dropped(AnalyticsDropReason.RateSession));

        // One second refills one token.
        _time.Advance(TimeSpan.FromSeconds(1));
        Assert.Equal(AnalyticsEmitResult.Accepted, AnalyticsHooks.Emit(User, Quest, in data));
        Assert.Equal(AnalyticsEmitResult.RateLimited, AnalyticsHooks.Emit(User, Quest, in data));
        Assert.Equal(2, emitter.Dropped(AnalyticsDropReason.RateSession));

        await emitter.DisposeAsync();
        Assert.Equal(11, emitter.Published);
        Assert.Equal(2, TotalDropped(emitter));
    }

    [Fact]
    public async Task Emit_PastTheProcessBucket_IsCountedRateProcess()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        for (int p = 0; p < 11; p++) emitter.PlayerConnected("user-" + p, Map);
        Install(emitter);

        var data = ValidData();
        for (int p = 0; p < 10; p++)
            for (int i = 0; i < 10; i++)
                Assert.Equal(AnalyticsEmitResult.Accepted, AnalyticsHooks.Emit("user-" + p, Quest, in data));

        // user-10 has a full player bucket, but the process bucket (100) is empty.
        Assert.Equal(AnalyticsEmitResult.RateLimited, AnalyticsHooks.Emit("user-10", Quest, in data));
        Assert.Equal(1, emitter.Dropped(AnalyticsDropReason.RateProcess));
        Assert.Equal(0, emitter.Dropped(AnalyticsDropReason.RateSession));

        await emitter.DisposeAsync();
        Assert.Equal(100, emitter.Published);
        Assert.Equal(1, TotalDropped(emitter));
    }

    // ── Rejected by Emit (the reject sink) ──────────────────────────────────

    [Fact]
    public async Task Emit_SideRejects_AreCountedOnceEach_TooLargeAndNotAllowed()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);
        Install(emitter);

        var big = OversizedData();
        Assert.Equal(AnalyticsRejectReason.DataTooLarge, AnalyticsHooks.Validate(Quest, in big));
        Assert.Equal(AnalyticsEmitResult.Rejected, AnalyticsHooks.Emit(User, Quest, in big));
        Assert.Equal(1, emitter.Dropped(AnalyticsDropReason.TooLarge));
        Assert.Equal(1, TotalDropped(emitter));

        var data = ValidData();
        Assert.Equal(AnalyticsRejectReason.NameNotAllowed, AnalyticsHooks.Validate("not.declared", in data));
        Assert.Equal(AnalyticsEmitResult.Rejected, AnalyticsHooks.Emit(User, "not.declared", in data));
        Assert.Equal(1, emitter.Dropped(AnalyticsDropReason.NotAllowed));
        Assert.Equal(2, TotalDropped(emitter));

        // EntityInvalid is not_allowed too.
        Assert.Equal(AnalyticsEmitResult.Rejected, AnalyticsHooks.Emit("", Quest, in data));
        Assert.Equal(2, emitter.Dropped(AnalyticsDropReason.NotAllowed));
        Assert.Equal(1, emitter.Dropped(AnalyticsDropReason.TooLarge));
        Assert.Equal(3, TotalDropped(emitter));

        await emitter.DisposeAsync();
        Assert.Empty(stream.Events);
        Assert.Equal(0, emitter.Published);
    }

    [Theory]
    [InlineData(AnalyticsRejectReason.DataTooLarge, AnalyticsDropReason.TooLarge)]
    [InlineData(AnalyticsRejectReason.EventTooLarge, AnalyticsDropReason.TooLarge)]
    [InlineData(AnalyticsRejectReason.NameInvalid, AnalyticsDropReason.NotAllowed)]
    [InlineData(AnalyticsRejectReason.NameNotAllowed, AnalyticsDropReason.NotAllowed)]
    [InlineData(AnalyticsRejectReason.TooManyKeys, AnalyticsDropReason.NotAllowed)]
    [InlineData(AnalyticsRejectReason.KeyInvalid, AnalyticsDropReason.NotAllowed)]
    [InlineData(AnalyticsRejectReason.KeyNotAllowed, AnalyticsDropReason.NotAllowed)]
    [InlineData(AnalyticsRejectReason.DuplicateKey, AnalyticsDropReason.NotAllowed)]
    [InlineData(AnalyticsRejectReason.NumberNotFinite, AnalyticsDropReason.NotAllowed)]
    [InlineData(AnalyticsRejectReason.TokenInvalid, AnalyticsDropReason.NotAllowed)]
    [InlineData(AnalyticsRejectReason.EntityInvalid, AnalyticsDropReason.NotAllowed)]
    public async Task OnCustomEventRejected_MapsEveryReasonToOneCounter(
        AnalyticsRejectReason reason, AnalyticsDropReason expected)
    {
        var emitter = NewEmitter(new AnalyticsRecordingStream());

        emitter.OnCustomEventRejected("user", "name", reason);

        Assert.Equal(1, emitter.Dropped(expected));
        Assert.Equal(1, TotalDropped(emitter));
        await emitter.DisposeAsync();
    }

    [Fact]
    public async Task OnCustomEventRejected_EveryDeclaredReasonIsMapped()
    {
        // A reason added to SGL later lands in not_allowed, never uncounted: every value
        // other than None counts exactly one drop.
        var emitter = NewEmitter(new AnalyticsRecordingStream());
        int n = 0;
        foreach (AnalyticsRejectReason reason in Enum.GetValues<AnalyticsRejectReason>())
        {
            emitter.OnCustomEventRejected(null, null, reason);
            if (reason != AnalyticsRejectReason.None) n++;
            Assert.Equal(n, TotalDropped(emitter));
        }
        await emitter.DisposeAsync();
    }

    /// <summary>
    /// The Emit-side reject path through the installed reject sink allocates nothing, for a
    /// size reject and an allowlist reject alike, and counts every call.
    /// </summary>
    [Fact]
    public async Task Emit_SideRejectPath_AllocatesNothing()
    {
        var metrics = new GameMetrics(Map, "test.analytics.reject." + Guid.NewGuid().ToString("N"));
        var emitter = NewEmitter(new AnalyticsRecordingStream(), metrics);
        emitter.PlayerConnected(User, Map);
        Install(emitter);

        var big = OversizedData();
        var data = ValidData();

        static int Batch(int n, in CustomEventData big, in CustomEventData data)
        {
            int rejected = 0;
            for (int i = 0; i < n; i++)
            {
                if (AnalyticsHooks.Emit(User, Quest, in big) == AnalyticsEmitResult.Rejected) rejected++;
                if (AnalyticsHooks.Emit(User, "not.declared", in data) == AnalyticsEmitResult.Rejected) rejected++;
            }
            return rejected;
        }

        const int Warmup = 2_000;
        const int Iterations = 10_000;
        Assert.Equal(2 * Warmup, Batch(Warmup, in big, in data));
        long tooLargeBefore = emitter.Dropped(AnalyticsDropReason.TooLarge);
        long notAllowedBefore = emitter.Dropped(AnalyticsDropReason.NotAllowed);

        long before = GC.GetAllocatedBytesForCurrentThread();
        int rejected = Batch(Iterations, in big, in data);
        long allocated = GC.GetAllocatedBytesForCurrentThread() - before;

        // Not vacuous: every call was rejected and counted once.
        Assert.Equal(2 * Iterations, rejected);
        Assert.Equal(tooLargeBefore + Iterations, emitter.Dropped(AnalyticsDropReason.TooLarge));
        Assert.Equal(notAllowedBefore + Iterations, emitter.Dropped(AnalyticsDropReason.NotAllowed));
        Assert.Equal(0L, allocated);

        await emitter.DisposeAsync();
        metrics.Dispose();
    }

    // ── Engine check behind a customer SGL that validates nothing ───────────

    /// <summary>A first filter that accepts everything: a customer SGL whose Validate returns None.</summary>
    private static readonly AnalyticsEmitter.CustomEventFilter AcceptAll =
        static (string name, in CustomEventData data) => AnalyticsRejectReason.None;

    public enum BadEvent
    {
        EmailToken,
        ChatLineToken,
        EmptyToken,
        LongToken,
        UnknownKey,
        DuplicateKey,
        BadKeyPattern,
        BadName,
        UndeclaredName,
        NaN,
        PositiveInfinity,
        NegativeInfinity,
        TooManySlots,
        OversizedData,
    }

    private static (string Name, CustomEventData Data, AnalyticsDropReason Reason) Build(BadEvent kind)
    {
        var data = new CustomEventData();
        string name = Quest;
        AnalyticsDropReason reason = AnalyticsDropReason.NotAllowed;
        switch (kind)
        {
            case BadEvent.EmailToken:
                data.AddToken("quest_id", "player@example.com");
                break;
            case BadEvent.ChatLineToken:
                data.AddToken("quest_id", "meet me at the north gate");
                break;
            case BadEvent.EmptyToken:
                data.AddToken("quest_id", "");
                break;
            case BadEvent.LongToken:
                data.AddToken("quest_id", new string('a', AnalyticsHookBinding.MaxTokenLength + 1));
                break;
            case BadEvent.UnknownKey:
                data.AddInteger("not_declared", 1);
                break;
            case BadEvent.DuplicateKey:
                data.AddInteger("gold", 1);
                data.AddInteger("gold", 2);
                break;
            case BadEvent.BadKeyPattern:
                data.AddInteger("Gold", 1);
                break;
            case BadEvent.BadName:
                name = "Quest-Completed";
                data.AddInteger("gold", 1);
                break;
            case BadEvent.UndeclaredName:
                name = "not.declared";
                data.AddInteger("gold", 1);
                break;
            case BadEvent.NaN:
                data.AddNumber("ratio", double.NaN);
                break;
            case BadEvent.PositiveInfinity:
                data.AddNumber("ratio", double.PositiveInfinity);
                break;
            case BadEvent.NegativeInfinity:
                data.AddNumber("ratio", double.NegativeInfinity);
                break;
            case BadEvent.TooManySlots:
                for (int i = 0; i <= CustomEventData.MaxSlots; i++) data.AddInteger("gold", i);
                break;
            case BadEvent.OversizedData:
                data = OversizedData();
                reason = AnalyticsDropReason.TooLarge;
                break;
        }
        return (name, data, reason);
    }

    /// <summary>
    /// The installed sink called directly (the public <see cref="AnalyticsHooks.Sink"/> getter,
    /// so <see cref="AnalyticsHooks.Emit"/> is bypassed) under a first filter that passes
    /// everything: the engine check alone refuses the event, counts it by reason and
    /// publishes nothing.
    /// </summary>
    [Theory]
    [InlineData(BadEvent.EmailToken)]
    [InlineData(BadEvent.ChatLineToken)]
    [InlineData(BadEvent.EmptyToken)]
    [InlineData(BadEvent.LongToken)]
    [InlineData(BadEvent.UnknownKey)]
    [InlineData(BadEvent.DuplicateKey)]
    [InlineData(BadEvent.BadKeyPattern)]
    [InlineData(BadEvent.BadName)]
    [InlineData(BadEvent.UndeclaredName)]
    [InlineData(BadEvent.NaN)]
    [InlineData(BadEvent.PositiveInfinity)]
    [InlineData(BadEvent.NegativeInfinity)]
    [InlineData(BadEvent.TooManySlots)]
    [InlineData(BadEvent.OversizedData)]
    public async Task SinkCalledDirectly_UnderAnAcceptAllSgl_TheEngineCheckRefusesAndCounts(BadEvent kind)
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.FirstFilter = AcceptAll;
        emitter.PlayerConnected(User, Map);
        Install(emitter);

        var (name, data, reason) = Build(kind);
        AnalyticsSink sink = AnalyticsHooks.Sink!;
        Assert.Equal(AnalyticsEmitResult.Rejected, sink(User, name, in data));

        Assert.Equal(1, emitter.Dropped(reason));
        Assert.Equal(1, TotalDropped(emitter));

        await emitter.DisposeAsync();
        Assert.Empty(stream.Events);
        Assert.Equal(0, emitter.Published);
    }

    [Fact]
    public async Task SinkCalledDirectly_UnderAnAcceptAllSgl_ValidDataIsStillPublished()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.FirstFilter = AcceptAll;
        emitter.PlayerConnected(User, Map);
        Install(emitter);

        var data = ValidData();
        Assert.Equal(AnalyticsEmitResult.Accepted, AnalyticsHooks.Sink!(User, Quest, in data));

        await emitter.DisposeAsync();
        Assert.Equal(1, emitter.Published);
        Assert.Equal(0, TotalDropped(emitter));
        Assert.Single(stream.Events);
    }

    /// <summary>
    /// The allowlists are the engine's copy from the emitter's construction: a list the SGL
    /// declares later is not read per event.
    /// </summary>
    [Fact]
    public async Task SinkCalledDirectly_AllowlistIsTheCopyCapturedAtStartup()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.FirstFilter = AcceptAll;
        emitter.PlayerConnected(User, Map);
        Install(emitter);

        AnalyticsHooks.SetAllowlistsForTests(["late.name", Quest], ["late_key", "gold"]);

        var late = new CustomEventData();
        late.AddInteger("gold", 1);
        Assert.Equal(AnalyticsEmitResult.Rejected, AnalyticsHooks.Sink!(User, "late.name", in late));
        var lateKey = new CustomEventData();
        lateKey.AddInteger("late_key", 1);
        Assert.Equal(AnalyticsEmitResult.Rejected, AnalyticsHooks.Sink!(User, Quest, in lateKey));
        Assert.Equal(2, emitter.Dropped(AnalyticsDropReason.NotAllowed));

        // "ratio" is no longer declared in SGL, but it is in the engine copy.
        var ratio = new CustomEventData();
        ratio.AddNumber("ratio", 0.5);
        Assert.Equal(AnalyticsEmitResult.Accepted, AnalyticsHooks.Sink!(User, Quest, in ratio));

        await emitter.DisposeAsync();
        Assert.Equal(1, emitter.Published);
        Assert.Equal(2, TotalDropped(emitter));
    }

    /// <summary>The engine check on the direct-sink path allocates nothing, on every reject reason.</summary>
    [Fact]
    public async Task SinkCalledDirectly_EngineRejectPath_AllocatesNothing()
    {
        var metrics = new GameMetrics(Map, "test.analytics.engine." + Guid.NewGuid().ToString("N"));
        var emitter = NewEmitter(new AnalyticsRecordingStream(), metrics);
        emitter.FirstFilter = AcceptAll;
        emitter.PlayerConnected(User, Map);
        Install(emitter);

        BadEvent[] kinds = Enum.GetValues<BadEvent>();
        var names = new string[kinds.Length];
        var payloads = new CustomEventData[kinds.Length];
        for (int k = 0; k < kinds.Length; k++)
        {
            var built = Build(kinds[k]);
            names[k] = built.Name;
            payloads[k] = built.Data;
        }
        AnalyticsSink sink = AnalyticsHooks.Sink!;

        static int Batch(int n, AnalyticsSink sink, string[] names, CustomEventData[] payloads)
        {
            int rejected = 0;
            for (int i = 0; i < n; i++)
            {
                for (int k = 0; k < names.Length; k++)
                {
                    if (sink(User, names[k], in payloads[k]) == AnalyticsEmitResult.Rejected) rejected++;
                }
            }
            return rejected;
        }

        const int Warmup = 500;
        const int Iterations = 2_000;
        Assert.Equal(Warmup * kinds.Length, Batch(Warmup, sink, names, payloads));
        long droppedBefore = TotalDropped(emitter);

        long before = GC.GetAllocatedBytesForCurrentThread();
        int rejected = Batch(Iterations, sink, names, payloads);
        long allocated = GC.GetAllocatedBytesForCurrentThread() - before;

        Assert.Equal(Iterations * kinds.Length, rejected);
        Assert.Equal(droppedBefore + Iterations * kinds.Length, TotalDropped(emitter));
        Assert.Equal(0L, allocated);

        await emitter.DisposeAsync();
        metrics.Dispose();
    }

    // ── Disabled emitter, no sink ───────────────────────────────────────────

    [Fact]
    public async Task DisabledEmitter_WithTheSinkInstalled_CountsEveryOfferedEventNoSink()
    {
        // No key: what Program.cs builds with ANALYTICS_PLAYER_KEY unset. It still installs
        // the sink, so an offered event is counted instead of vanishing.
        var emitter = new AnalyticsEmitter(null, AnalyticsSettings.Disabled, null, NullLogger.Instance, null, _time);
        Install(emitter);

        var data = ValidData();
        var big = OversizedData();
        Assert.Equal(AnalyticsEmitResult.NoSink, AnalyticsHooks.Emit(User, Quest, in data));
        Assert.Equal(AnalyticsEmitResult.Rejected, AnalyticsHooks.Emit(User, Quest, in big));
        Assert.Equal(AnalyticsEmitResult.Rejected, AnalyticsHooks.Emit(User, "not.declared", in data));

        Assert.Equal(3, emitter.Dropped(AnalyticsDropReason.NoSink));
        Assert.Equal(3, TotalDropped(emitter));
        await emitter.DisposeAsync();
    }

    [Fact]
    public async Task Uninstalled_EmitReturnsNoSink_AndNothingIsCounted()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = NewEmitter(stream);
        emitter.PlayerConnected(User, Map);
        Install(emitter);

        var data = ValidData();
        Assert.Equal(AnalyticsEmitResult.Accepted, AnalyticsHooks.Emit(User, Quest, in data));

        AnalyticsHookBinding.Uninstall();
        Assert.False(AnalyticsHookBinding.IsInstalled);
        Assert.Null(AnalyticsHooks.RejectSink);
        Assert.Equal(AnalyticsEmitResult.NoSink, AnalyticsHooks.Emit(User, Quest, in data));
        var big = OversizedData();
        Assert.Equal(AnalyticsEmitResult.NoSink, AnalyticsHooks.Emit(User, Quest, in big));

        await emitter.DisposeAsync();
        Assert.Equal(1, emitter.Published);
        Assert.Equal(0, TotalDropped(emitter));
        Assert.Single(stream.Events);
    }
}
