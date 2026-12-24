using GameServer.Events;

namespace GameServer.Tests.Events;

/// <summary>
/// <see cref="AnalyticsSettings.TryParse"/> follows Go <c>analytics.ConfigFromEnv</c>
/// (<c>backend/nakama/analytics/config.go</c>) and never prints the key;
/// <see cref="AnalyticsPseudonym"/> reproduces the plan vector.
/// </summary>
public sealed class AnalyticsSettingsTests
{
    private const string ValidKey = AnalyticsTestSupport.PlanKeyHex;

    [Fact]
    public void PlayerId_MatchesThePlanVector()
    {
        byte[] key = Convert.FromHexString(AnalyticsTestSupport.PlanKeyHex);
        for (int i = 0; i < key.Length; i++) Assert.Equal((byte)i, key[i]);

        string id = AnalyticsPseudonym.PlayerId(key, AnalyticsTestSupport.PlanUserId);

        Assert.Equal(AnalyticsTestSupport.PlanPlayerId, id);
    }

    [Fact]
    public void PlayerId_IsKeyedAndPerUser()
    {
        byte[] key = Convert.FromHexString(AnalyticsTestSupport.PlanKeyHex);
        byte[] other = new byte[32];

        string a = AnalyticsPseudonym.PlayerId(key, "user-a");
        Assert.Equal(AnalyticsPseudonym.PlayerIdLength, a.Length);
        Assert.Matches("^[0-9a-f]{32}$", a);
        Assert.NotEqual(a, AnalyticsPseudonym.PlayerId(key, "user-b"));
        Assert.NotEqual(a, AnalyticsPseudonym.PlayerId(other, "user-a"));
        Assert.Equal(a, AnalyticsPseudonym.PlayerId(key, "user-a"));

        // A long user id takes the pooled-buffer path and still hashes the whole message.
        string longId = new('u', 600);
        Assert.NotEqual(AnalyticsPseudonym.PlayerId(key, longId), AnalyticsPseudonym.PlayerId(key, longId + "x"));
    }

    public static TheoryData<string?, bool, bool> KeyCases() => new()
    {
        // value, ok, enabled
        { null, true, false },
        { "", true, false },
        { ValidKey, true, true },
        { ValidKey[..63], false, false },
        { ValidKey + "0", false, false },
        { ValidKey.ToUpperInvariant(), false, false },
        { "g" + ValidKey[1..], false, false },
        { " " + ValidKey[1..], false, false },
    };

    [Theory]
    [MemberData(nameof(KeyCases))]
    public void TryParse_PlayerKey(string? key, bool ok, bool enabled)
    {
        bool parsed = AnalyticsSettings.TryParse(key, null, out var settings, out var error);

        Assert.Equal(ok, parsed);
        Assert.Equal(enabled, settings.Enabled);
        if (ok)
        {
            Assert.Null(error);
            Assert.Equal(AnalyticsSettings.DefaultStreamMaxLen, settings.StreamMaxLen);
            if (enabled) Assert.Equal(Convert.FromHexString(ValidKey), settings.PlayerKey);
            else Assert.Null(settings.PlayerKey);
        }
        else
        {
            Assert.NotNull(error);
            Assert.Contains(AnalyticsSettings.PlayerKeyEnv, error);
            // The text never carries the key, nor a long run of it.
            Assert.DoesNotContain(key!, error);
            Assert.DoesNotContain(key![..16], error, StringComparison.OrdinalIgnoreCase);
            Assert.Same(AnalyticsSettings.Disabled, settings);
        }
    }

    public static TheoryData<string?, bool, int> MaxLenCases() => new()
    {
        // value, ok, parsed MAXLEN
        { null, true, 20000 },
        { "", true, 20000 },
        { "   ", true, 20000 },          // Go trims first, then treats empty as absent
        { "999", false, 0 },
        { "1000", true, 1000 },
        { "1000000", true, 1000000 },
        { "1000001", false, 0 },
        { "20000 ", true, 20000 },       // Go strings.TrimSpace
        { "+20000", true, 20000 },       // Go strconv.ParseInt accepts a leading sign
        { "-20000", false, 0 },
        { "abc", false, 0 },
        { "20_000", false, 0 },          // ParseInt base 10 rejects underscores
        { "2e4", false, 0 },
        { "20000.0", false, 0 },
        { "99999999999999999999", false, 0 },
    };

    [Theory]
    [MemberData(nameof(MaxLenCases))]
    public void TryParse_StreamMaxLen(string? maxLen, bool ok, int expected)
    {
        bool parsed = AnalyticsSettings.TryParse(ValidKey, maxLen, out var settings, out var error);

        Assert.Equal(ok, parsed);
        if (ok)
        {
            Assert.Null(error);
            Assert.Equal(expected, settings.StreamMaxLen);
            Assert.True(settings.Enabled);
        }
        else
        {
            Assert.NotNull(error);
            Assert.Contains(AnalyticsSettings.StreamMaxLenEnv, error);
            // A MAXLEN error is reported while a valid key is set: the key must not leak.
            Assert.DoesNotContain(ValidKey, error);
            Assert.Same(AnalyticsSettings.Disabled, settings);
        }
    }

    [Fact]
    public void TryParse_MaxLenWithoutKey_IsDisabledButKeepsTheBound()
    {
        Assert.True(AnalyticsSettings.TryParse(null, "5000", out var settings, out var error), error);
        Assert.False(settings.Enabled);
        Assert.Equal(5000, settings.StreamMaxLen);
    }

    [Fact]
    public void ToString_NeverPrintsTheKey()
    {
        Assert.True(AnalyticsSettings.TryParse(ValidKey, null, out var settings, out _));
        string text = settings.ToString();
        Assert.DoesNotContain(ValidKey, text);
        Assert.Contains("[set]", text);
    }

    [Fact]
    public void Constants_MatchTheGoTwin()
    {
        Assert.Equal("ANALYTICS_PLAYER_KEY", AnalyticsSettings.PlayerKeyEnv);
        Assert.Equal("ANALYTICS_STREAM_MAXLEN", AnalyticsSettings.StreamMaxLenEnv);
        Assert.Equal(20000, AnalyticsSettings.DefaultStreamMaxLen);
        Assert.Equal(1000, AnalyticsSettings.MinStreamMaxLen);
        Assert.Equal(1000000, AnalyticsSettings.MaxStreamMaxLen);
        Assert.Equal(4096, AnalyticsSettings.QueueCapacity);
        Assert.Equal("analytics", EventStreams.Analytics);
        Assert.Equal("events:analytics", RedisEventStream.KeyPrefix + EventStreams.Analytics);
    }

    [Fact]
    public void DropReasonLabels_AreTheAdrSet()
    {
        Assert.Equal(AnalyticsDropReasons.Count, Enum.GetValues<AnalyticsDropReason>().Length);
        Assert.Equal(AnalyticsDropReasons.Count, AnalyticsDropReasons.All.Length);
        Assert.Equal(
            ["rate_session", "rate_process", "not_allowed", "too_large", "no_sink", "queue_full", "publish_failed"],
            AnalyticsDropReasons.All.Select(AnalyticsDropReasons.Label).ToArray());
        for (int i = 0; i < AnalyticsDropReasons.All.Length; i++)
            Assert.Equal(i, (int)AnalyticsDropReasons.All[i]);

        Assert.Equal(
            ["left", "disconnected", "kicked", "transferred"],
            Enum.GetValues<SessionEndReason>().Select(SessionEndReasons.Label).ToArray());
    }
}
