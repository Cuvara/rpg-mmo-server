using GameServer.Analytics;
using Shared.GameLogic.EngineHooks;

namespace GameServer.Tests.Analytics;

/// <summary>
/// Serializes every test that sets <see cref="AnalyticsHooks"/> static state (the sinks,
/// <see cref="AnalyticsHooks.EventEnvelopeBytes"/>, the allowlists). Other tests that set
/// that state must join this collection, or they race these.
/// </summary>
[CollectionDefinition(Name, DisableParallelization = true)]
public sealed class AnalyticsHooksCollection
{
    /// <summary>The collection name.</summary>
    public const string Name = "AnalyticsHooks";
}

/// <summary>
/// The SGL custom-event hook (ADR 0004 sections 3 and 4): <see cref="AnalyticsHooks.Emit"/>
/// returns NoSink without a sink, reaches a sink when the event is valid, and rejects every
/// limit and allowlist rule of section 3, telling <see cref="AnalyticsHooks.RejectSink"/> the
/// reason; the accepted and rejected paths allocate nothing.
/// </summary>
[Collection(AnalyticsHooksCollection.Name)]
public sealed class AnalyticsHooksTests : IDisposable
{
    private const string Player = "user-0001";
    private const string QuestCompleted = "quest.completed";

    /// <summary>A 32-character name: the longest valid name.</summary>
    private static readonly string Name32 = "n" + new string('a', 31);

    /// <summary>A 24-character key: the longest valid key.</summary>
    private static readonly string Key24 = "k" + new string('b', 23);

    /// <summary>A 32-character token: the longest valid token.</summary>
    private static readonly string Token32 = new string('t', 32);

    /// <summary>Eight distinct 24-character keys, for the largest valid payload.</summary>
    private static readonly string[] LongKeys = MakeLongKeys();

    private static readonly string[] TestNames = { QuestCompleted, "boss_kill", Name32 };

    private static readonly string[] TestKeys = BuildTestKeys();

    // Recording sink state. Static, so the sink is a static method group and the delegate
    // is created once per assignment, outside every measured region.
    private static int s_calls;
    private static string? s_lastEntityId;
    private static string? s_lastName;
    private static CustomEventData s_lastData;
    private static AnalyticsEmitResult s_sinkResult;

    // Recording reject sink state, static for the same reason.
    private static int s_rejectCalls;
    private static string? s_lastRejectEntityId;
    private static string? s_lastRejectName;
    private static AnalyticsRejectReason s_lastRejectReason;

    private readonly AnalyticsSink? _savedSink;
    private readonly AnalyticsRejectSink? _savedRejectSink;
    private readonly int _savedEnvelopeBytes;
    private readonly string[] _savedNames;
    private readonly string[] _savedKeys;

    public AnalyticsHooksTests()
    {
        _savedSink = AnalyticsHooks.Sink;
        _savedRejectSink = AnalyticsHooks.RejectSink;
        _savedEnvelopeBytes = AnalyticsHooks.EventEnvelopeBytes;
        _savedNames = AnalyticsHooks.AllowedEventNames.ToArray();
        _savedKeys = AnalyticsHooks.AllowedDataKeys.ToArray();

        s_calls = 0;
        s_lastEntityId = null;
        s_lastName = null;
        s_lastData = default;
        s_sinkResult = AnalyticsEmitResult.Accepted;
        s_rejectCalls = 0;
        s_lastRejectEntityId = null;
        s_lastRejectName = null;
        s_lastRejectReason = AnalyticsRejectReason.None;

        AnalyticsHooks.Sink = null;
        AnalyticsHooks.RejectSink = null;
        AnalyticsHooks.EventEnvelopeBytes = AnalyticsHooks.DefaultEventEnvelopeBytes;
        AnalyticsHooks.SetAllowlistsForTests(TestNames, TestKeys);
    }

    public void Dispose()
    {
        AnalyticsHooks.Sink = _savedSink;
        AnalyticsHooks.RejectSink = _savedRejectSink;
        AnalyticsHooks.EventEnvelopeBytes = _savedEnvelopeBytes;
        AnalyticsHooks.SetAllowlistsForTests(_savedNames, _savedKeys);
    }

    private static string[] MakeLongKeys()
    {
        var keys = new string[CustomEventData.MaxSlots];
        for (int i = 0; i < keys.Length; i++) keys[i] = (char)('a' + i) + new string('x', 23);
        return keys;
    }

    private static string[] BuildTestKeys()
    {
        var keys = new List<string> { "quest_id", "gold", "ratio", "elite", "zone", Key24 };
        for (int i = 0; i <= CustomEventData.MaxSlots; i++) keys.Add("k" + i);
        keys.AddRange(LongKeys);
        return keys.ToArray();
    }

    private static AnalyticsEmitResult RecordingSink(string entityId, string name, in CustomEventData data)
    {
        s_calls++;
        s_lastEntityId = entityId;
        s_lastName = name;
        s_lastData = data;
        return s_sinkResult;
    }

    private static void RecordingRejectSink(string? entityId, string? name, AnalyticsRejectReason reason)
    {
        s_rejectCalls++;
        s_lastRejectEntityId = entityId;
        s_lastRejectName = name;
        s_lastRejectReason = reason;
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

    private static void UseRecordingSink() => AnalyticsHooks.Sink = RecordingSink;

    private static void UseRecordingRejectSink() => AnalyticsHooks.RejectSink = RecordingRejectSink;

    /// <summary>
    /// Asserts that <paramref name="name"/> and <paramref name="data"/> fail validation with
    /// <paramref name="expected"/>; that Emit rejects them without a reject sink; and that
    /// Emit with a reject sink tells it exactly once, with the same reason and arguments.
    /// </summary>
    private static void AssertRejected(string name, in CustomEventData data, AnalyticsRejectReason expected)
    {
        Assert.Equal(expected, AnalyticsHooks.Validate(name, in data));
        UseRecordingSink();

        // Without a reject sink: still Rejected, only uncounted.
        AnalyticsHooks.RejectSink = null;
        Assert.Equal(AnalyticsEmitResult.Rejected, AnalyticsHooks.Emit(Player, name, in data));
        Assert.Equal(0, s_calls);
        Assert.Equal(0, s_rejectCalls);

        // With a reject sink: told once, with the reason.
        UseRecordingRejectSink();
        Assert.Equal(AnalyticsEmitResult.Rejected, AnalyticsHooks.Emit(Player, name, in data));
        Assert.Equal(0, s_calls);
        Assert.Equal(1, s_rejectCalls);
        Assert.Equal(expected, s_lastRejectReason);
        Assert.Same(Player, s_lastRejectEntityId);
        Assert.Same(name, s_lastRejectName);
    }

    // ---- NoSink, Accepted, pass-through ----------------------------------------------

    [Fact]
    public void Emit_WithNullSink_ReturnsNoSink()
    {
        var data = ValidData();

        Assert.Null(AnalyticsHooks.Sink);
        Assert.Equal(AnalyticsEmitResult.NoSink, AnalyticsHooks.Emit(Player, QuestCompleted, in data));
        Assert.Equal(0, s_calls);
    }

    [Fact]
    public void Emit_WithNullSink_DoesNotCallRejectSink()
    {
        // A reject sink without a sink: nothing leaves and nothing is counted, even for an
        // event that would be rejected.
        UseRecordingRejectSink();
        var valid = ValidData();
        var empty = new CustomEventData();

        Assert.Equal(AnalyticsEmitResult.NoSink, AnalyticsHooks.Emit(Player, QuestCompleted, in valid));
        Assert.Equal(AnalyticsEmitResult.NoSink, AnalyticsHooks.Emit("", QuestCompleted, in valid));
        Assert.Equal(AnalyticsEmitResult.NoSink, AnalyticsHooks.Emit(Player, "Not Valid", in empty));
        Assert.Equal(0, s_rejectCalls);
    }

    [Fact]
    public void Emit_WithNullSink_SkipsValidation()
    {
        var data = new CustomEventData();

        // Invalid name and entity id: without a sink nothing leaves and nothing is counted,
        // so the result is NoSink, not Rejected.
        Assert.Equal(AnalyticsEmitResult.NoSink, AnalyticsHooks.Emit("", "Not Valid", in data));
    }

    [Fact]
    public void Emit_ValidEvent_ReachesSinkWithSameArguments()
    {
        UseRecordingSink();
        var data = ValidData();

        Assert.Equal(AnalyticsRejectReason.None, AnalyticsHooks.Validate(QuestCompleted, in data));
        Assert.Equal(AnalyticsEmitResult.Accepted, AnalyticsHooks.Emit(Player, QuestCompleted, in data));

        Assert.Equal(1, s_calls);
        Assert.Equal(0, s_rejectCalls);
        Assert.Same(Player, s_lastEntityId);
        Assert.Same(QuestCompleted, s_lastName);
        Assert.Equal(4, s_lastData.Count);
        Assert.False(s_lastData.Overflowed);
        Assert.Equal("quest_id", s_lastData.GetKey(0));
        Assert.Equal(CustomEventValueKind.Token, s_lastData.GetKind(0));
        Assert.Equal("q.forest:01", s_lastData.GetToken(0));
        Assert.Equal(CustomEventValueKind.Integer, s_lastData.GetKind(1));
        Assert.Equal(250L, s_lastData.GetInteger(1));
        Assert.Equal(CustomEventValueKind.Number, s_lastData.GetKind(2));
        Assert.Equal(0.75, s_lastData.GetNumber(2));
        Assert.Equal(CustomEventValueKind.Boolean, s_lastData.GetKind(3));
        Assert.True(s_lastData.GetBoolean(3));
    }

    [Theory]
    [InlineData(AnalyticsEmitResult.RateLimited)]
    [InlineData(AnalyticsEmitResult.Rejected)]
    [InlineData(AnalyticsEmitResult.Accepted)]
    public void Emit_ReturnsTheSinkResult(AnalyticsEmitResult sinkResult)
    {
        UseRecordingSink();
        UseRecordingRejectSink();
        s_sinkResult = sinkResult;
        var data = ValidData();

        Assert.Equal(sinkResult, AnalyticsHooks.Emit(Player, QuestCompleted, in data));
        Assert.Equal(1, s_calls);

        // The engine sink owns its own Rejected and RateLimited counting: the reject sink
        // hears only about events Emit rejected before the sink.
        Assert.Equal(0, s_rejectCalls);
    }

    [Fact]
    public void Emit_EmptyData_IsAccepted()
    {
        UseRecordingSink();
        var data = default(CustomEventData);

        Assert.Equal(AnalyticsRejectReason.None, AnalyticsHooks.Validate(QuestCompleted, in data));
        Assert.Equal(AnalyticsEmitResult.Accepted, AnalyticsHooks.Emit(Player, QuestCompleted, in data));
    }

    // ---- entity id ----------------------------------------------------------------

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    public void Emit_NullOrEmptyEntityId_IsRejected(string? entityId)
    {
        UseRecordingSink();
        var data = ValidData();

        Assert.Equal(AnalyticsEmitResult.Rejected, AnalyticsHooks.Emit(entityId!, QuestCompleted, in data));
        Assert.Equal(0, s_calls);
        Assert.Equal(0, s_rejectCalls);
    }

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    public void Emit_NullOrEmptyEntityId_TellsRejectSinkEntityInvalid(string? entityId)
    {
        UseRecordingSink();
        UseRecordingRejectSink();
        var data = ValidData();

        Assert.Equal(AnalyticsEmitResult.Rejected, AnalyticsHooks.Emit(entityId!, QuestCompleted, in data));
        Assert.Equal(0, s_calls);
        Assert.Equal(1, s_rejectCalls);
        Assert.Equal(AnalyticsRejectReason.EntityInvalid, s_lastRejectReason);
        Assert.Equal(entityId, s_lastRejectEntityId);
        Assert.Same(QuestCompleted, s_lastRejectName);
    }

    [Fact]
    public void Emit_NullEntityIdAndInvalidName_ReportsEntityInvalidFirst()
    {
        UseRecordingSink();
        UseRecordingRejectSink();
        var data = new CustomEventData();

        Assert.Equal(AnalyticsEmitResult.Rejected, AnalyticsHooks.Emit(null!, "Not Valid", in data));
        Assert.Equal(1, s_rejectCalls);
        Assert.Equal(AnalyticsRejectReason.EntityInvalid, s_lastRejectReason);
    }

    [Fact]
    public void RejectReason_ExistingValuesAreStable_EntityInvalidIsLast()
    {
        // Values are only appended; the numeric values below are part of the contract.
        Assert.Equal(0, (int)AnalyticsRejectReason.None);
        Assert.Equal(1, (int)AnalyticsRejectReason.NameInvalid);
        Assert.Equal(2, (int)AnalyticsRejectReason.NameNotAllowed);
        Assert.Equal(3, (int)AnalyticsRejectReason.TooManyKeys);
        Assert.Equal(4, (int)AnalyticsRejectReason.KeyInvalid);
        Assert.Equal(5, (int)AnalyticsRejectReason.KeyNotAllowed);
        Assert.Equal(6, (int)AnalyticsRejectReason.DuplicateKey);
        Assert.Equal(7, (int)AnalyticsRejectReason.NumberNotFinite);
        Assert.Equal(8, (int)AnalyticsRejectReason.TokenInvalid);
        Assert.Equal(9, (int)AnalyticsRejectReason.DataTooLarge);
        Assert.Equal(10, (int)AnalyticsRejectReason.EventTooLarge);
        Assert.Equal(11, (int)AnalyticsRejectReason.EntityInvalid);
        Assert.Equal(AnalyticsRejectReason.EntityInvalid, Enum.GetValues<AnalyticsRejectReason>().Max());
    }

    // ---- name: pattern and allowlist ------------------------------------------------

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    [InlineData("Quest")]
    [InlineData("1quest")]
    [InlineData("_quest")]
    [InlineData(".quest")]
    [InlineData("quest-done")]
    [InlineData("quest done")]
    [InlineData("quest:done")]
    [InlineData("quést")]
    [InlineData("naaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")] // 33 characters
    public void Validate_InvalidName_IsNameInvalid(string? name)
    {
        var data = ValidData();
        AssertRejected(name!, in data, AnalyticsRejectReason.NameInvalid);
    }

    [Fact]
    public void Validate_NameNotInAllowlist_IsNameNotAllowed()
    {
        var data = ValidData();
        AssertRejected("level.up", in data, AnalyticsRejectReason.NameNotAllowed);
    }

    [Fact]
    public void Validate_DefaultEmptyAllowlist_RejectsEveryName()
    {
        AnalyticsHooks.ResetAllowlistsForTests();
        var data = default(CustomEventData);

        Assert.Empty(AnalyticsHooks.AllowedEventNames);
        Assert.Empty(AnalyticsHooks.AllowedDataKeys);
        AssertRejected(QuestCompleted, in data, AnalyticsRejectReason.NameNotAllowed);
    }

    [Fact]
    public void Validate_Name32Characters_IsAccepted()
    {
        UseRecordingSink();
        var data = ValidData();

        Assert.Equal(32, Name32.Length);
        Assert.Equal(AnalyticsRejectReason.None, AnalyticsHooks.Validate(Name32, in data));
        Assert.Equal(AnalyticsEmitResult.Accepted, AnalyticsHooks.Emit(Player, Name32, in data));
    }

    // ---- slot count ------------------------------------------------------------

    [Fact]
    public void Add_NinthKey_FailsAndSetsOverflowed_EventIsTooManyKeys()
    {
        var data = new CustomEventData();
        for (int i = 0; i < CustomEventData.MaxSlots; i++)
            Assert.True(data.AddInteger("k" + i, i));
        Assert.False(data.Overflowed);
        Assert.Equal(AnalyticsRejectReason.None, AnalyticsHooks.Validate(QuestCompleted, in data));

        Assert.False(data.AddInteger("k8", 8));
        Assert.True(data.Overflowed);
        Assert.Equal(CustomEventData.MaxSlots, data.Count);
        AssertRejected(QuestCompleted, in data, AnalyticsRejectReason.TooManyKeys);
    }

    [Fact]
    public void Add_EachKindOnFullData_Overflows()
    {
        var full = new CustomEventData();
        for (int i = 0; i < CustomEventData.MaxSlots; i++) full.AddBoolean("k" + i, false);

        var a = full; Assert.False(a.AddInteger("gold", 1)); Assert.True(a.Overflowed);
        var b = full; Assert.False(b.AddNumber("ratio", 1.0)); Assert.True(b.Overflowed);
        var c = full; Assert.False(c.AddBoolean("elite", true)); Assert.True(c.Overflowed);
        var d = full; Assert.False(d.AddToken("zone", "z1")); Assert.True(d.Overflowed);
        Assert.False(full.Overflowed);
    }

    // ---- keys: pattern, allowlist, duplicates -------------------------------------

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    [InlineData("Gold")]
    [InlineData("9gold")]
    [InlineData("_gold")]
    [InlineData("gold-amount")]
    [InlineData("gold:amount")]
    [InlineData("gold amount")]
    [InlineData("kbbbbbbbbbbbbbbbbbbbbbbbb")] // 25 characters
    public void Validate_InvalidKey_IsKeyInvalid(string? key)
    {
        var data = new CustomEventData();
        data.AddInteger(key!, 1);
        AssertRejected(QuestCompleted, in data, AnalyticsRejectReason.KeyInvalid);
    }

    [Fact]
    public void Validate_KeyNotInAllowlist_IsKeyNotAllowed()
    {
        var data = new CustomEventData();
        data.AddInteger("gold", 1);
        data.AddInteger("silver", 2);
        AssertRejected(QuestCompleted, in data, AnalyticsRejectReason.KeyNotAllowed);
    }

    [Fact]
    public void Validate_DuplicateKey_IsDuplicateKey()
    {
        var data = new CustomEventData();
        data.AddInteger("gold", 1);
        data.AddBoolean("elite", false);
        data.AddInteger("gold", 2);
        AssertRejected(QuestCompleted, in data, AnalyticsRejectReason.DuplicateKey);
    }

    [Fact]
    public void Validate_DuplicateKeyByValueNotReference_IsDuplicateKey()
    {
        var data = new CustomEventData();
        data.AddInteger("gold", 1);
        data.AddInteger(new string("gold".ToCharArray()), 2);
        AssertRejected(QuestCompleted, in data, AnalyticsRejectReason.DuplicateKey);
    }

    [Fact]
    public void Validate_Key24Characters_IsAccepted()
    {
        var data = new CustomEventData();
        data.AddInteger(Key24, 1);

        Assert.Equal(24, Key24.Length);
        Assert.Equal(AnalyticsRejectReason.None, AnalyticsHooks.Validate(QuestCompleted, in data));
    }

    // ---- values ----------------------------------------------------------------

    [Theory]
    [InlineData(double.NaN)]
    [InlineData(double.PositiveInfinity)]
    [InlineData(double.NegativeInfinity)]
    public void Validate_NonFiniteNumber_IsNumberNotFinite(double value)
    {
        var data = new CustomEventData();
        data.AddNumber("ratio", value);
        AssertRejected(QuestCompleted, in data, AnalyticsRejectReason.NumberNotFinite);
    }

    [Theory]
    [InlineData(double.MaxValue)]
    [InlineData(double.MinValue)]
    [InlineData(double.Epsilon)]
    [InlineData(-0.0)]
    public void Validate_FiniteNumberExtremes_AreAccepted(double value)
    {
        var data = new CustomEventData();
        data.AddNumber("ratio", value);

        Assert.Equal(AnalyticsRejectReason.None, AnalyticsHooks.Validate(QuestCompleted, in data));
        Assert.Equal(BitConverter.DoubleToInt64Bits(value), BitConverter.DoubleToInt64Bits(data.GetNumber(0)));
    }

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    [InlineData("Upper")]
    [InlineData("has space")]
    [InlineData("slash/no")]
    [InlineData("café")]
    [InlineData("ttttttttttttttttttttttttttttttttt")] // 33 characters
    public void Validate_InvalidToken_IsTokenInvalid(string? token)
    {
        var data = new CustomEventData();
        data.AddToken("zone", token!);
        AssertRejected(QuestCompleted, in data, AnalyticsRejectReason.TokenInvalid);
    }

    [Theory]
    [InlineData("a")]
    [InlineData("0")]
    [InlineData("_.:-")]
    [InlineData("map_01:zone-3.b")]
    [InlineData("tttttttttttttttttttttttttttttttt")] // 32 characters
    public void Validate_ValidToken_IsAccepted(string token)
    {
        var data = new CustomEventData();
        data.AddToken("zone", token);

        Assert.True(AnalyticsHooks.IsValidToken(token));
        Assert.Equal(AnalyticsRejectReason.None, AnalyticsHooks.Validate(QuestCompleted, in data));
    }

    [Fact]
    public void Validate_Token32Characters_IsAccepted()
    {
        UseRecordingSink();
        var data = new CustomEventData();
        data.AddToken("zone", Token32);

        Assert.Equal(32, Token32.Length);
        Assert.Equal(AnalyticsEmitResult.Accepted, AnalyticsHooks.Emit(Player, QuestCompleted, in data));
        Assert.Same(Token32, s_lastData.GetToken(0));
    }

    // ---- sizes -----------------------------------------------------------------

    [Fact]
    public void Validate_LargestValidPayload_FitsTheDataLimit()
    {
        // 8 slots of a 24-character key and a 32-character token: 2 braces + 7 commas
        // + 8 * (24 + 3 + 32 + 2) = 497 bytes. No valid payload is larger, so DataTooLarge
        // is reachable only through an oversized key or token (next test).
        var data = new CustomEventData();
        for (int i = 0; i < CustomEventData.MaxSlots; i++) data.AddToken(LongKeys[i], Token32);

        Assert.Equal(497, AnalyticsHooks.DataBytesUpperBound(in data));
        Assert.Equal(AnalyticsRejectReason.None, AnalyticsHooks.Validate(QuestCompleted, in data));
    }

    [Fact]
    public void Validate_DataOver512Bytes_IsDataTooLarge()
    {
        // 8 allowed keys with 60-character tokens: 2 + 7 + 8 * (2 + 3 + 60 + 2) = 545 bytes.
        var token60 = new string('t', 60);
        var data = new CustomEventData();
        for (int i = 0; i < CustomEventData.MaxSlots; i++) data.AddToken("k" + i, token60);

        Assert.Equal(545, AnalyticsHooks.DataBytesUpperBound(in data));
        AssertRejected(QuestCompleted, in data, AnalyticsRejectReason.DataTooLarge);
    }

    [Fact]
    public void Validate_EventOver1024Bytes_IsEventTooLarge()
    {
        var data = ValidData();
        int dataBytes = AnalyticsHooks.DataBytesUpperBound(in data);

        // Exactly at the limit: accepted.
        AnalyticsHooks.EventEnvelopeBytes = AnalyticsHooks.MaxEventBytes - QuestCompleted.Length - dataBytes;
        Assert.Equal(AnalyticsRejectReason.None, AnalyticsHooks.Validate(QuestCompleted, in data));

        // One byte over: rejected.
        AnalyticsHooks.EventEnvelopeBytes++;
        AssertRejected(QuestCompleted, in data, AnalyticsRejectReason.EventTooLarge);
    }

    [Fact]
    public void Validate_DefaultEnvelope_LargestValidEventFits()
    {
        var data = new CustomEventData();
        for (int i = 0; i < CustomEventData.MaxSlots; i++) data.AddToken(LongKeys[i], Token32);

        Assert.Equal(AnalyticsHooks.DefaultEventEnvelopeBytes, AnalyticsHooks.EventEnvelopeBytes);
        Assert.True(AnalyticsHooks.DefaultEventEnvelopeBytes + Name32.Length
            + AnalyticsHooks.DataBytesUpperBound(in data) <= AnalyticsHooks.MaxEventBytes);
        Assert.Equal(AnalyticsRejectReason.None, AnalyticsHooks.Validate(Name32, in data));
    }

    [Fact]
    public void EventEnvelopeBytes_Negative_Throws()
    {
        Assert.Throws<ArgumentOutOfRangeException>(() => AnalyticsHooks.EventEnvelopeBytes = -1);
        Assert.Equal(AnalyticsHooks.DefaultEventEnvelopeBytes, AnalyticsHooks.EventEnvelopeBytes);
    }

    [Fact]
    public void DataBytesUpperBound_Empty_IsTwo()
    {
        var data = default(CustomEventData);
        Assert.Equal(2, AnalyticsHooks.DataBytesUpperBound(in data)); // {}
    }

    [Theory]
    [InlineData(5L, 10)]                    // {"gold":5}
    [InlineData(0L, 10)]                    // {"gold":0}
    [InlineData(-123L, 13)]                 // {"gold":-123}
    [InlineData(9L, 10)]
    [InlineData(10L, 11)]
    [InlineData(long.MaxValue, 28)]         // 19 digits
    [InlineData(long.MinValue, 29)]         // '-' + 19 digits
    public void DataBytesUpperBound_Integer_IsExact(long value, int expected)
    {
        var data = new CustomEventData();
        data.AddInteger("gold", value);

        Assert.Equal(expected, AnalyticsHooks.DataBytesUpperBound(in data));
        Assert.Equal(("{\"gold\":" + value.ToString(System.Globalization.CultureInfo.InvariantCulture) + "}").Length, expected);
    }

    [Fact]
    public void DataBytesUpperBound_SmallCases_MatchTheirJsonText()
    {
        var two = new CustomEventData();
        two.AddBoolean("a", true);
        two.AddToken("b", "xy");
        Assert.Equal("{\"a\":true,\"b\":\"xy\"}".Length, AnalyticsHooks.DataBytesUpperBound(in two)); // 19

        var falseOnly = new CustomEventData();
        falseOnly.AddBoolean("a", false);
        Assert.Equal("{\"a\":false}".Length, AnalyticsHooks.DataBytesUpperBound(in falseOnly)); // 11

        var number = new CustomEventData();
        number.AddNumber("r", 0.5);
        Assert.Equal(2 + 1 + 3 + 24, AnalyticsHooks.DataBytesUpperBound(in number)); // 30, a bound
    }

    // ---- helpers ----------------------------------------------------------------

    [Fact]
    public void IsValidName_And_IsValidKey_DifferOnlyInLength()
    {
        string name25 = "n" + new string('a', 24);

        Assert.True(AnalyticsHooks.IsValidName(name25));
        Assert.False(AnalyticsHooks.IsValidKey(name25));
        Assert.True(AnalyticsHooks.IsValidName("a.b_c9"));
        Assert.True(AnalyticsHooks.IsValidKey("a.b_c9"));
        Assert.True(AnalyticsHooks.IsValidName("a"));
        Assert.True(AnalyticsHooks.IsValidKey("a"));
    }

    [Fact]
    public void IsAllowed_IsOrdinal()
    {
        Assert.True(AnalyticsHooks.IsAllowedName(QuestCompleted));
        Assert.False(AnalyticsHooks.IsAllowedName("QUEST.COMPLETED"));
        Assert.True(AnalyticsHooks.IsAllowedKey("gold"));
        Assert.False(AnalyticsHooks.IsAllowedKey("Gold"));
    }

    // ---- CustomEventData accessors --------------------------------------------------

    [Fact]
    public void Getters_OutOfRangeIndex_Throw()
    {
        var data = new CustomEventData();
        data.AddInteger("gold", 1);

        Assert.Throws<ArgumentOutOfRangeException>(() => data.GetKey(1));
        Assert.Throws<ArgumentOutOfRangeException>(() => data.GetKey(-1));
        Assert.Throws<ArgumentOutOfRangeException>(() => data.GetKind(1));
        Assert.Throws<ArgumentOutOfRangeException>(() => data.GetInteger(1));
        Assert.Throws<ArgumentOutOfRangeException>(() => default(CustomEventData).GetToken(0));
    }

    [Fact]
    public void Getters_KindMismatch_Throw()
    {
        var data = new CustomEventData();
        data.AddInteger("gold", 1);

        Assert.Throws<InvalidOperationException>(() => data.GetNumber(0));
        Assert.Throws<InvalidOperationException>(() => data.GetBoolean(0));
        Assert.Throws<InvalidOperationException>(() => data.GetToken(0));
        Assert.Equal(1L, data.GetInteger(0));
    }

    // ---- declarations ------------------------------------------------------------

    [Fact]
    public void ValidateDeclarations_DefaultAndTestLists_AreValid()
    {
        var errors = new List<string>();
        Assert.True(AnalyticsHooks.ValidateDeclarations(errors));
        Assert.Empty(errors);

        AnalyticsHooks.ResetAllowlistsForTests();
        Assert.True(AnalyticsHooks.ValidateDeclarations(errors));
        Assert.Empty(errors);
    }

    [Fact]
    public void ValidateDeclarations_33Names_Fails()
    {
        var names = new string[AnalyticsHooks.MaxEventNames + 1];
        for (int i = 0; i < names.Length; i++) names[i] = "event" + i;
        AnalyticsHooks.SetAllowlistsForTests(names, TestKeys);

        var errors = new List<string>();
        Assert.False(AnalyticsHooks.ValidateDeclarations(errors));
        var error = Assert.Single(errors);
        Assert.Contains("AllowedEventNames has 33 entries", error);
    }

    [Fact]
    public void ValidateDeclarations_33Keys_Fails()
    {
        var keys = new string[AnalyticsHooks.MaxDataKeys + 1];
        for (int i = 0; i < keys.Length; i++) keys[i] = "key" + i;
        AnalyticsHooks.SetAllowlistsForTests(TestNames, keys);

        var errors = new List<string>();
        Assert.False(AnalyticsHooks.ValidateDeclarations(errors));
        var error = Assert.Single(errors);
        Assert.Contains("AllowedDataKeys has 33 entries", error);
    }

    [Fact]
    public void ValidateDeclarations_InvalidEntries_Fail()
    {
        AnalyticsHooks.SetAllowlistsForTests(
            new[] { "ok.name", "Bad-Name", null! },
            new[] { "ok_key", "kbbbbbbbbbbbbbbbbbbbbbbbb" }); // 25 characters

        var errors = new List<string>();
        Assert.False(AnalyticsHooks.ValidateDeclarations(errors));
        Assert.Equal(3, errors.Count);
        Assert.Contains("AllowedEventNames[1] 'Bad-Name'", errors[0]);
        Assert.Contains("AllowedEventNames[2] '<null>'", errors[1]);
        Assert.Contains("AllowedDataKeys[1]", errors[2]);
    }

    [Fact]
    public void ValidateDeclarations_Duplicates_Fail()
    {
        AnalyticsHooks.SetAllowlistsForTests(
            new[] { "boss_kill", "quest.completed", "boss_kill" },
            new[] { "gold", "gold" });

        var errors = new List<string>();
        Assert.False(AnalyticsHooks.ValidateDeclarations(errors));
        Assert.Equal(2, errors.Count);
        Assert.Contains("AllowedEventNames[2] 'boss_kill' duplicates entry 0", errors[0]);
        Assert.Contains("AllowedDataKeys[1] 'gold' duplicates entry 0", errors[1]);
    }

    [Fact]
    public void ValidateDeclarations_KeepsEarlierErrorsAndReturnsOnlyItsOwn()
    {
        var errors = new List<string> { "earlier" };
        Assert.True(AnalyticsHooks.ValidateDeclarations(errors));
        Assert.Single(errors);
    }

    // ---- allocation --------------------------------------------------------------

    private static int EmitBatch(int iterations)
    {
        int accepted = 0;
        for (int i = 0; i < iterations; i++)
        {
            var data = new CustomEventData();
            data.AddToken("quest_id", "q.forest:01");
            data.AddInteger("gold", i);
            data.AddNumber("ratio", 0.75);
            data.AddBoolean("elite", (i & 1) == 0);
            if (AnalyticsHooks.Emit(Player, QuestCompleted, in data) == AnalyticsEmitResult.Accepted)
                accepted++;
        }
        return accepted;
    }

    [Fact]
    public void Emit_AcceptedPath_AllocatesNothing()
    {
        UseRecordingSink();
        UseRecordingRejectSink();
        const int Iterations = 10_000;

        // Warm up so first-call JIT and tier-up are not counted as steady state.
        Assert.Equal(1_000, EmitBatch(1_000));
        s_calls = 0;

        long before = GC.GetAllocatedBytesForCurrentThread();
        int accepted = EmitBatch(Iterations);
        long allocated = GC.GetAllocatedBytesForCurrentThread() - before;

        // The zero below is not vacuous: every iteration reached the sink.
        Assert.Equal(Iterations, accepted);
        Assert.Equal(Iterations, s_calls);
        Assert.Equal(0, s_rejectCalls);
        Assert.Equal(0L, allocated);
    }

    private static int EmitRejectedBatch(int iterations)
    {
        int rejected = 0;
        for (int i = 0; i < iterations; i++)
        {
            var data = new CustomEventData();
            data.AddInteger("gold", i);
            data.AddToken("zone", (i & 1) == 0 ? "Upper" : "z1"); // TokenInvalid on even i
            data.AddInteger("silver", i);                        // KeyNotAllowed on odd i
            if (AnalyticsHooks.Emit((i % 3) == 0 ? "" : Player, QuestCompleted, in data) == AnalyticsEmitResult.Rejected)
                rejected++;
        }
        return rejected;
    }

    [Fact]
    public void Emit_RejectedPathWithRejectSink_AllocatesNothing()
    {
        UseRecordingSink();
        UseRecordingRejectSink();
        const int Iterations = 10_000;

        Assert.Equal(1_000, EmitRejectedBatch(1_000));
        s_rejectCalls = 0;

        long before = GC.GetAllocatedBytesForCurrentThread();
        int rejected = EmitRejectedBatch(Iterations);
        long allocated = GC.GetAllocatedBytesForCurrentThread() - before;

        // Not vacuous: every iteration was rejected and reached the reject sink, never the sink.
        Assert.Equal(Iterations, rejected);
        Assert.Equal(Iterations, s_rejectCalls);
        Assert.Equal(0, s_calls);
        Assert.Equal(0L, allocated);
    }
}

/// <summary>
/// The engine side of the custom-event hook (<see cref="AnalyticsHookBinding"/>):
/// the ADR 0004 section 3 limits are engine constants that the SGL limit properties must equal,
/// <see cref="AnalyticsHookBinding.Install"/> sets the envelope reserve, the
/// reject sink and the sink only when every check passes and keeps earlier error lines, and
/// <see cref="AnalyticsHookBinding.Uninstall"/> restores the defaults.
/// </summary>
[Collection(AnalyticsHooksCollection.Name)]
public sealed class AnalyticsHookBindingTests : IDisposable
{
    private static readonly string[] ValidNames = { "quest.completed", "boss_kill" };
    private static readonly string[] ValidKeys = { "quest", "gold", "elite" };

    private static int s_calls;
    private static int s_rejectCalls;

    private static readonly AnalyticsSink TestSink = RecordingSink;
    private static readonly AnalyticsRejectSink TestRejectSink = RecordingRejectSink;

    private readonly AnalyticsSink? _savedSink;
    private readonly AnalyticsRejectSink? _savedRejectSink;
    private readonly int _savedEnvelopeBytes;
    private readonly string[] _savedNames;
    private readonly string[] _savedKeys;

    public AnalyticsHookBindingTests()
    {
        _savedSink = AnalyticsHooks.Sink;
        _savedRejectSink = AnalyticsHooks.RejectSink;
        _savedEnvelopeBytes = AnalyticsHooks.EventEnvelopeBytes;
        _savedNames = AnalyticsHooks.AllowedEventNames.ToArray();
        _savedKeys = AnalyticsHooks.AllowedDataKeys.ToArray();

        s_calls = 0;
        s_rejectCalls = 0;
        AnalyticsHooks.Sink = null;
        AnalyticsHooks.RejectSink = null;
        AnalyticsHooks.EventEnvelopeBytes = AnalyticsHooks.DefaultEventEnvelopeBytes;
        AnalyticsHooks.SetAllowlistsForTests(ValidNames, ValidKeys);
    }

    public void Dispose()
    {
        AnalyticsHooks.Sink = _savedSink;
        AnalyticsHooks.RejectSink = _savedRejectSink;
        AnalyticsHooks.EventEnvelopeBytes = _savedEnvelopeBytes;
        AnalyticsHooks.SetAllowlistsForTests(_savedNames, _savedKeys);
    }

    private static AnalyticsEmitResult RecordingSink(string entityId, string name, in CustomEventData data)
    {
        s_calls++;
        return AnalyticsEmitResult.Accepted;
    }

    private static void RecordingRejectSink(string? entityId, string? name, AnalyticsRejectReason reason) =>
        s_rejectCalls++;

    private static void AssertNothingSet()
    {
        Assert.Null(AnalyticsHooks.Sink);
        Assert.Null(AnalyticsHooks.RejectSink);
        Assert.Equal(AnalyticsHooks.DefaultEventEnvelopeBytes, AnalyticsHooks.EventEnvelopeBytes);
        Assert.False(AnalyticsHookBinding.IsInstalled);
    }

    // ── Engine-owned limits ──────────────────────────────────────────────────

    [Fact]
    public void Limits_AreTheAdrSection3Values()
    {
        Assert.Equal(8, AnalyticsHookBinding.MaxSlots);
        Assert.Equal(32, AnalyticsHookBinding.MaxEventNames);
        Assert.Equal(32, AnalyticsHookBinding.MaxDataKeys);
        Assert.Equal(32, AnalyticsHookBinding.MaxNameLength);
        Assert.Equal(24, AnalyticsHookBinding.MaxKeyLength);
        Assert.Equal(32, AnalyticsHookBinding.MaxTokenLength);
        Assert.Equal(512, AnalyticsHookBinding.MaxDataBytes);
        Assert.Equal(1024, AnalyticsHookBinding.MaxEventBytes);
    }

    [Fact]
    public void CompareLimits_ThisSgl_MatchesTheEngine()
    {
        var errors = new List<string>();
        Assert.True(AnalyticsHookBinding.CompareLimits(
            AnalyticsHookBinding.ReadSglLimits(), errors));
        Assert.Empty(errors);
        Assert.Equal(AnalyticsHookBinding.EngineLimits,
            AnalyticsHookBinding.ReadSglLimits());
    }

    public static TheoryData<string, int> MismatchCases => new()
    {
        { "CustomEventData.MaxSlots", 0 },
        { "AnalyticsHooks.MaxEventNames", 1 },
        { "AnalyticsHooks.MaxDataKeys", 2 },
        { "AnalyticsHooks.MaxNameLength", 3 },
        { "AnalyticsHooks.MaxKeyLength", 4 },
        { "AnalyticsHooks.MaxTokenLength", 5 },
        { "AnalyticsHooks.MaxDataBytes", 6 },
        { "AnalyticsHooks.MaxEventBytes", 7 },
    };

    private static AnalyticsHookBinding.LimitSet WithChanged(int field)
    {
        AnalyticsHookBinding.LimitSet e = AnalyticsHookBinding.EngineLimits;
        return field switch
        {
            0 => e with { MaxSlots = e.MaxSlots + 1 },
            1 => e with { MaxEventNames = e.MaxEventNames + 1 },
            2 => e with { MaxDataKeys = e.MaxDataKeys + 1 },
            3 => e with { MaxNameLength = e.MaxNameLength + 1 },
            4 => e with { MaxKeyLength = e.MaxKeyLength + 1 },
            5 => e with { MaxTokenLength = e.MaxTokenLength + 1 },
            6 => e with { MaxDataBytes = 1 << 20 },
            7 => e with { MaxEventBytes = e.MaxEventBytes - 1 },
            _ => throw new ArgumentOutOfRangeException(nameof(field)),
        };
    }

    [Theory]
    [MemberData(nameof(MismatchCases))]
    public void CompareLimits_OneMismatch_OneErrorLineNamingTheMember(string member, int field)
    {
        var errors = new List<string> { "earlier error" };
        Assert.False(AnalyticsHookBinding.CompareLimits(WithChanged(field), errors));
        Assert.Equal(2, errors.Count);
        Assert.Equal("earlier error", errors[0]);
        Assert.Contains(member, errors[1]);
        Assert.Contains("ADR 0004 section 3", errors[1]);
    }

    [Fact]
    public void CompareLimits_EveryMismatch_OneLineEach()
    {
        var all = new AnalyticsHookBinding.LimitSet(0, 0, 0, 0, 0, 0, 0, 0);
        var errors = new List<string>();
        Assert.False(AnalyticsHookBinding.CompareLimits(all, errors));
        Assert.Equal(8, errors.Count);
    }

    // ── Install ──────────────────────────────────────────────────────────────

    [Fact]
    public void Install_Valid_SetsEnvelopeRejectSinkAndSink_AndReportsCounts()
    {
        var errors = new List<string>();
        bool ok = AnalyticsHookBinding.Install(TestSink, TestRejectSink, 400, errors,
            out int eventNameCount, out int dataKeyCount);

        Assert.True(ok);
        Assert.Empty(errors);
        Assert.Equal(ValidNames.Length, eventNameCount);
        Assert.Equal(ValidKeys.Length, dataKeyCount);
        Assert.Equal(400, AnalyticsHooks.EventEnvelopeBytes);
        Assert.Same(TestRejectSink, AnalyticsHooks.RejectSink);
        Assert.Same(TestSink, AnalyticsHooks.Sink);
        Assert.True(AnalyticsHookBinding.IsInstalled);

        // The installed sink is reached through the binding's Emit forwarder.
        var data = default(CustomEventData);
        Assert.True(AnalyticsHookBinding.AddToken(ref data, "quest", "q_001"));
        Assert.Equal(AnalyticsEmitResult.Accepted,
            AnalyticsHookBinding.Emit("user-0001", "quest.completed", in data));
        Assert.Equal(1, s_calls);
        Assert.Equal(0, s_rejectCalls);
    }

    [Theory]
    [InlineData(0)]
    [InlineData(1023)]
    public void Install_EnvelopeAtTheBounds_Succeeds(int envelopeBytes)
    {
        var errors = new List<string>();
        Assert.True(AnalyticsHookBinding.Install(TestSink, TestRejectSink, envelopeBytes,
            errors, out _, out _));
        Assert.Equal(envelopeBytes, AnalyticsHooks.EventEnvelopeBytes);
    }

    [Fact]
    public void Install_InvalidDeclarations_SetsNothing_KeepsEarlierErrors()
    {
        AnalyticsHooks.SetAllowlistsForTests(new[] { "Bad-Name" }, ValidKeys);
        var errors = new List<string> { "earlier error" };

        bool ok = AnalyticsHookBinding.Install(TestSink, TestRejectSink, 400, errors,
            out int eventNameCount, out int dataKeyCount);

        Assert.False(ok);
        Assert.True(errors.Count >= 2);
        Assert.Equal("earlier error", errors[0]);
        Assert.Equal(1, eventNameCount);
        Assert.Equal(ValidKeys.Length, dataKeyCount);
        AssertNothingSet();
    }

    [Theory]
    [InlineData(-1)]
    [InlineData(1024)]
    [InlineData(4096)]
    public void Install_EnvelopeOutOfRange_SetsNothing_KeepsEarlierErrors(int envelopeBytes)
    {
        var errors = new List<string> { "earlier error" };

        bool ok = AnalyticsHookBinding.Install(TestSink, TestRejectSink, envelopeBytes,
            errors, out _, out _);

        Assert.False(ok);
        Assert.Equal(2, errors.Count);
        Assert.Equal("earlier error", errors[0]);
        Assert.Contains("envelope bytes", errors[1]);
        AssertNothingSet();
    }

    [Fact]
    public void Install_NullArguments_Throw()
    {
        var errors = new List<string>();
        Assert.Throws<ArgumentNullException>(() =>
            AnalyticsHookBinding.Install(null!, TestRejectSink, 0, errors, out _, out _));
        Assert.Throws<ArgumentNullException>(() =>
            AnalyticsHookBinding.Install(TestSink, null!, 0, errors, out _, out _));
        Assert.Throws<ArgumentNullException>(() =>
            AnalyticsHookBinding.Install(TestSink, TestRejectSink, 0, null!, out _, out _));
        AssertNothingSet();
    }

    // ── Uninstall ────────────────────────────────────────────────────────────

    [Fact]
    public void Uninstall_RestoresNoSinkNullRejectSinkAndDefaultReserve()
    {
        var errors = new List<string>();
        Assert.True(AnalyticsHookBinding.Install(TestSink, TestRejectSink, 500, errors,
            out _, out _));

        AnalyticsHookBinding.Uninstall();

        AssertNothingSet();
        var data = default(CustomEventData);
        Assert.Equal(AnalyticsEmitResult.NoSink,
            AnalyticsHookBinding.Emit("user-0001", "quest.completed", in data));
        Assert.Equal(0, s_calls);
    }

    // ── Sink and reject mapping ──────────────────────────────────────────────

    [Theory]
    [InlineData(false, false, AnalyticsEmitResult.Rejected)]
    [InlineData(false, true, AnalyticsEmitResult.Rejected)]
    [InlineData(true, false, AnalyticsEmitResult.RateLimited)]
    [InlineData(true, true, AnalyticsEmitResult.Accepted)]
    public void SinkResult_MapsConnectionAndRateLimit(bool connected, bool withinRateLimit, AnalyticsEmitResult expected) =>
        Assert.Equal(expected, AnalyticsHookBinding.SinkResult(connected, withinRateLimit));

    [Theory]
    [InlineData(AnalyticsRejectReason.None, false)]
    [InlineData(AnalyticsRejectReason.NameInvalid, false)]
    [InlineData(AnalyticsRejectReason.NameNotAllowed, false)]
    [InlineData(AnalyticsRejectReason.TooManyKeys, false)]
    [InlineData(AnalyticsRejectReason.KeyInvalid, false)]
    [InlineData(AnalyticsRejectReason.KeyNotAllowed, false)]
    [InlineData(AnalyticsRejectReason.DuplicateKey, false)]
    [InlineData(AnalyticsRejectReason.NumberNotFinite, false)]
    [InlineData(AnalyticsRejectReason.TokenInvalid, false)]
    [InlineData(AnalyticsRejectReason.DataTooLarge, true)]
    [InlineData(AnalyticsRejectReason.EventTooLarge, true)]
    [InlineData(AnalyticsRejectReason.EntityInvalid, false)]
    public void IsSizeRejection_ClassifiesEveryReason(AnalyticsRejectReason reason, bool expected) =>
        Assert.Equal(expected, AnalyticsHookBinding.IsSizeRejection(reason));

    [Fact]
    public void IsSizeRejection_TheoryCoversEveryReason() =>
        Assert.Equal(12, Enum.GetValues<AnalyticsRejectReason>().Length);

    // ── Forwarders ───────────────────────────────────────────────────────────

    [Fact]
    public void Forwarders_ReachTheSglMembers()
    {
        var data = default(CustomEventData);
        Assert.True(AnalyticsHookBinding.AddInteger(ref data, "gold", 42));
        Assert.True(AnalyticsHookBinding.AddNumber(ref data, "quest", 1.5));
        Assert.True(AnalyticsHookBinding.AddBoolean(ref data, "elite", true));
        Assert.True(AnalyticsHookBinding.AddToken(ref data, "zone", "z_01"));
        Assert.Equal(4, AnalyticsHookBinding.Count(in data));
        Assert.Equal(42L, AnalyticsHookBinding.GetInteger(in data, 0));
        Assert.Equal(1.5, AnalyticsHookBinding.GetNumber(in data, 1));
        Assert.True(AnalyticsHookBinding.GetBoolean(in data, 2));
        Assert.Equal("z_01", AnalyticsHookBinding.GetToken(in data, 3));

        Assert.True(AnalyticsHookBinding.IsValidName("quest.completed"));
        Assert.False(AnalyticsHookBinding.IsValidName("Quest"));
        Assert.True(AnalyticsHookBinding.IsValidKey("gold"));
        Assert.False(AnalyticsHookBinding.IsValidKey(new string('k', 25)));
        Assert.True(AnalyticsHookBinding.IsAllowedName("boss_kill"));
        Assert.False(AnalyticsHookBinding.IsAllowedName("boss_slain"));
        Assert.True(AnalyticsHookBinding.IsAllowedKey("elite"));
        Assert.False(AnalyticsHookBinding.IsAllowedKey("zone"));
    }
}
