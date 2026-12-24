using System.Text.Json;
using GameServer.Analytics;
using GameServer.Events;
using GameServer.Tests.Analytics;
using Microsoft.Extensions.Logging.Abstractions;
using Shared.GameLogic.EngineHooks;

namespace GameServer.Tests.Events;

/// <summary>
/// The engine-owned custom-event checks (ADR 0004 section 3): the patterns of
/// <see cref="AnalyticsCustomEventRules"/>, the allowlist capture of
/// <see cref="AnalyticsAllowlist"/> and the emitter's use of both. None of these read SGL rule
/// code. Sets <see cref="AnalyticsHooks"/> static state, so it joins
/// <see cref="AnalyticsHooksCollection"/> and restores that state in <see cref="Dispose"/>.
/// </summary>
[Collection(AnalyticsHooksCollection.Name)]
public sealed class AnalyticsEngineCheckTests : IDisposable
{
    private const string Quest = "quest.completed";
    private const string User = AnalyticsTestSupport.PlanUserId;

    private static readonly string[] TestNames = [Quest];
    private static readonly string[] TestKeys = ["quest_id", "gold", "ratio", "elite"];

    private readonly string[] _savedNames;
    private readonly string[] _savedKeys;
    private readonly AnalyticsManualTime _time = new(AnalyticsTestSupport.Start);

    public AnalyticsEngineCheckTests()
    {
        _savedNames = AnalyticsHooks.AllowedEventNames.ToArray();
        _savedKeys = AnalyticsHooks.AllowedDataKeys.ToArray();
        AnalyticsHooks.SetAllowlistsForTests(TestNames, TestKeys);
    }

    public void Dispose() => AnalyticsHooks.SetAllowlistsForTests(_savedNames, _savedKeys);

    private static readonly AnalyticsEmitter.CustomEventFilter AcceptAll =
        static (string name, in CustomEventData data) => AnalyticsRejectReason.None;

    // ── Patterns ────────────────────────────────────────────────────────────

    [Theory]
    [InlineData("a", true)]
    [InlineData("quest.completed", true)]
    [InlineData("boss_kill2", true)]
    [InlineData("n0123456789012345678901234567890", true)]    // 32 characters
    [InlineData("n01234567890123456789012345678901", false)]  // 33 characters
    [InlineData("", false)]
    [InlineData(null, false)]
    [InlineData("1quest", false)]
    [InlineData("_quest", false)]
    [InlineData("Quest", false)]
    [InlineData("quest-completed", false)]
    [InlineData("quest:completed", false)]
    [InlineData("quest completed", false)]
    [InlineData("quést", false)]
    public void IsValidName_MatchesTheAdrPattern(string? name, bool expected) =>
        Assert.Equal(expected, AnalyticsCustomEventRules.IsValidName(name));

    [Theory]
    [InlineData("gold", true)]
    [InlineData("k01234567890123456789012", true)]   // 24 characters
    [InlineData("k012345678901234567890123", false)] // 25 characters
    [InlineData("", false)]
    [InlineData(null, false)]
    [InlineData("Gold", false)]
    [InlineData("9gold", false)]
    [InlineData("gold-coins", false)]
    public void IsValidKey_MatchesTheAdrPattern(string? key, bool expected) =>
        Assert.Equal(expected, AnalyticsCustomEventRules.IsValidKey(key));

    [Theory]
    [InlineData("q.forest:01", true)]
    [InlineData("a", true)]
    [InlineData("0", true)]
    [InlineData("-_.:", true)]
    [InlineData("t0123456789012345678901234567890", true)]    // 32 characters
    [InlineData("t01234567890123456789012345678901", false)]  // 33 characters
    [InlineData("", false)]
    [InlineData(null, false)]
    [InlineData("player@example.com", false)]
    [InlineData("two words", false)]
    [InlineData("Upper", false)]
    [InlineData("slash/", false)]
    [InlineData("quote\"", false)]
    [InlineData("café", false)]
    public void IsValidToken_MatchesTheAdrPattern(string? token, bool expected) =>
        Assert.Equal(expected, AnalyticsCustomEventRules.IsValidToken(token));

    // ── Data size bound ─────────────────────────────────────────────────────

    /// <summary>
    /// For keys and tokens that pass their patterns the bound is the exact serialized size,
    /// and the largest valid data object stays below the 512-byte limit.
    /// </summary>
    [Fact]
    public void DataBytesUpperBound_IsExactForTokensAndBooleans_AndTheLargestValidDataFits()
    {
        var data = new CustomEventData();
        for (int i = 0; i < CustomEventData.MaxSlots; i++)
        {
            string key = (char)('a' + i) + new string('k', AnalyticsHookBinding.MaxKeyLength - 1);
            if (i % 2 == 0) data.AddToken(key, new string('t', AnalyticsHookBinding.MaxTokenLength));
            else data.AddBoolean(key, false);
        }

        int bound = AnalyticsCustomEventRules.DataBytesUpperBound(in data);
        Assert.Equal(Serialized(in data), bound);
        Assert.True(bound <= AnalyticsHookBinding.MaxDataBytes);

        var tokens = new CustomEventData();
        for (int i = 0; i < CustomEventData.MaxSlots; i++)
        {
            tokens.AddToken((char)('a' + i) + new string('k', AnalyticsHookBinding.MaxKeyLength - 1),
                new string('t', AnalyticsHookBinding.MaxTokenLength));
        }
        Assert.Equal(497, AnalyticsCustomEventRules.DataBytesUpperBound(in tokens));
        Assert.Equal(497, Serialized(in tokens));
    }

    [Fact]
    public void DataBytesUpperBound_IsNeverBelowTheSerializedSize()
    {
        var data = new CustomEventData();
        data.AddInteger("a", long.MinValue);
        data.AddNumber("b", -2.2250738585072014E-308);
        data.AddNumber("c", double.MaxValue);
        data.AddToken("d", "café \"<x>\" \u0001");   // escaped characters
        data.AddBoolean("e", true);
        Assert.True(AnalyticsCustomEventRules.DataBytesUpperBound(in data) >= Serialized(in data));
    }

    private static int Serialized(in CustomEventData data)
    {
        var buffer = new System.Buffers.ArrayBufferWriter<byte>();
        using (var w = new Utf8JsonWriter(buffer))
        {
            w.WriteStartObject();
            for (int i = 0; i < data.Count; i++)
            {
                string key = data.GetKey(i);
                switch (data.GetKind(i))
                {
                    case CustomEventValueKind.Integer: w.WriteNumber(key, data.GetInteger(i)); break;
                    case CustomEventValueKind.Number: w.WriteNumber(key, data.GetNumber(i)); break;
                    case CustomEventValueKind.Boolean: w.WriteBoolean(key, data.GetBoolean(i)); break;
                    default: w.WriteString(key, data.GetToken(i)); break;
                }
            }
            w.WriteEndObject();
        }
        return buffer.WrittenCount;
    }

    // ── Check ───────────────────────────────────────────────────────────────

    [Fact]
    public void Check_RunsInTheSglOrder_AndUsesOnlyTheGivenAllowlist()
    {
        AnalyticsAllowlist allow = AnalyticsAllowlist.Capture(TestNames, TestKeys);
        Assert.Empty(allow.Errors);
        int envelope = AnalyticsEmitter.EnvelopeReserveBytes(null);

        var ok = new CustomEventData();
        ok.AddToken("quest_id", "q.forest:01");
        ok.AddInteger("gold", 1);
        ok.AddNumber("ratio", 0.5);
        ok.AddBoolean("elite", true);
        Assert.Equal(AnalyticsRejectReason.None, AnalyticsCustomEventRules.Check(Quest, in ok, allow, envelope));

        Assert.Equal(AnalyticsRejectReason.NameInvalid, AnalyticsCustomEventRules.Check(null, in ok, allow, envelope));
        Assert.Equal(AnalyticsRejectReason.NameInvalid, AnalyticsCustomEventRules.Check("Bad", in ok, allow, envelope));
        Assert.Equal(AnalyticsRejectReason.NameNotAllowed, AnalyticsCustomEventRules.Check("boss_kill", in ok, allow, envelope));

        // The engine copy decides: the same event under the empty allowlist is refused.
        Assert.Equal(AnalyticsRejectReason.NameNotAllowed,
            AnalyticsCustomEventRules.Check(Quest, in ok, AnalyticsAllowlist.None, envelope));

        // Whole event: an envelope that leaves no room for the name and the data.
        Assert.Equal(AnalyticsRejectReason.EventTooLarge,
            AnalyticsCustomEventRules.Check(Quest, in ok, allow, AnalyticsHookBinding.MaxEventBytes - 10));

        var dup = new CustomEventData();
        dup.AddInteger("gold", 1);
        dup.AddBoolean("gold", true);
        Assert.Equal(AnalyticsRejectReason.DuplicateKey, AnalyticsCustomEventRules.Check(Quest, in dup, allow, envelope));
    }

    // ── Allowlist capture ───────────────────────────────────────────────────

    [Fact]
    public void Capture_AcceptsValidDeclarations()
    {
        AnalyticsAllowlist allow = AnalyticsAllowlist.Capture(TestNames, TestKeys);
        Assert.Empty(allow.Errors);
        Assert.Equal(1, allow.EventNameCount);
        Assert.Equal(4, allow.DataKeyCount);
        Assert.True(allow.IsAllowedName(Quest));
        Assert.False(allow.IsAllowedName("Quest.completed"));
        Assert.True(allow.IsAllowedKey("gold"));
        Assert.False(allow.IsAllowedKey("silver"));
    }

    public static TheoryData<string[]?, string[]?> InvalidDeclarations() => new()
    {
        { null, TestKeys },
        { TestNames, null },
        { ["Bad-Name"], TestKeys },
        { [Quest, Quest], TestKeys },
        { TestNames, ["gold", "gold"] },
        { TestNames, ["k012345678901234567890123"] },
        { TestNames, [null!] },
        { Enumerable.Range(0, AnalyticsHookBinding.MaxEventNames + 1).Select(i => "n" + i).ToArray(), TestKeys },
        { TestNames, Enumerable.Range(0, AnalyticsHookBinding.MaxDataKeys + 1).Select(i => "k" + i).ToArray() },
    };

    [Theory]
    [MemberData(nameof(InvalidDeclarations))]
    public void Capture_RefusesInvalidDeclarations_WithEmptySets(string[]? names, string[]? keys)
    {
        AnalyticsAllowlist allow = AnalyticsAllowlist.Capture(names, keys);
        Assert.NotEmpty(allow.Errors);
        Assert.Equal(0, allow.EventNameCount);
        Assert.Equal(0, allow.DataKeyCount);
        Assert.False(allow.IsAllowedName(Quest));
    }

    /// <summary>
    /// A declaration the engine refuses (here an invalid name next to a valid one) leaves the
    /// emitter with empty lists: even a valid event is <c>not_allowed</c> and nothing is
    /// published, though a first filter that passes everything let it through.
    /// </summary>
    [Fact]
    public async Task Emitter_WithRefusedDeclarations_RefusesEveryCustomEvent()
    {
        AnalyticsHooks.SetAllowlistsForTests([Quest, "Bad-Name"], TestKeys);
        var stream = new AnalyticsRecordingStream();
        var emitter = new AnalyticsEmitter(stream, AnalyticsTestSupport.EnabledSettings(), null,
            NullLogger.Instance, null, _time);
        emitter.FirstFilter = AcceptAll;
        emitter.PlayerConnected(User, "map_01");

        Assert.NotEmpty(emitter.Allowlist.Errors);
        var data = new CustomEventData();
        data.AddInteger("gold", 1);
        Assert.Equal(AnalyticsEmitResult.Rejected, emitter.OnCustomEvent(User, Quest, in data));
        Assert.Equal(1, emitter.Dropped(AnalyticsDropReason.NotAllowed));

        await emitter.DisposeAsync();
        Assert.Empty(stream.Events);
        Assert.Equal(0, emitter.Published);
    }

    /// <summary>The emitter captures the declarations once, in its constructor.</summary>
    [Fact]
    public async Task Emitter_CapturesTheDeclarationsOnce()
    {
        var stream = new AnalyticsRecordingStream();
        var emitter = new AnalyticsEmitter(stream, AnalyticsTestSupport.EnabledSettings(), null,
            NullLogger.Instance, null, _time);
        emitter.FirstFilter = AcceptAll;
        emitter.PlayerConnected(User, "map_01");
        Assert.Empty(emitter.Allowlist.Errors);
        Assert.Equal(1, emitter.Allowlist.EventNameCount);

        AnalyticsHooks.SetAllowlistsForTests(["other.name"], ["gold"]);
        var data = new CustomEventData();
        data.AddInteger("gold", 1);
        Assert.Equal(AnalyticsEmitResult.Rejected, emitter.OnCustomEvent(User, "other.name", in data));
        Assert.Equal(AnalyticsEmitResult.Accepted, emitter.OnCustomEvent(User, Quest, in data));

        await emitter.DisposeAsync();
        Assert.Equal(1, emitter.Published);
        Assert.Equal(1, emitter.Dropped(AnalyticsDropReason.NotAllowed));
    }
}
