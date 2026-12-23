using System.Text.Json;
using GameServer.Events;
using GameServer.Observability;

namespace GameServer.Tests.Observability;

/// <summary>
/// <c>/status</c> carries the <c>analytics</c> block exactly as <c>docs/METRICS.md</c>
/// documents it (ADR 0004): <c>enabled</c>, <c>stream</c>, <c>stream_maxlen</c>,
/// <c>published</c> and a <c>dropped</c> object with one counter per reason, serialized
/// through the source-generated context.
/// </summary>
public class ServerStatusAnalyticsTests
{
    private static readonly string[] BlockFields =
        ["enabled", "stream", "stream_maxlen", "published", "dropped"];

    private static readonly string[] DroppedFields =
    [
        "rate_session", "rate_process", "not_allowed", "too_large", "no_sink", "queue_full", "publish_failed",
    ];

    private static JsonElement Serialize(ServerStatus status) =>
        JsonDocument.Parse(JsonSerializer.SerializeToUtf8Bytes(status, ServerStatusContext.Default.ServerStatus))
            .RootElement.Clone();

    private static string[] FieldNames(JsonElement e) => e.EnumerateObject().Select(p => p.Name).ToArray();

    [Fact]
    public void AnalyticsBlock_HasTheDocumentedFieldNamesAndValues()
    {
        var counters = new AnalyticsCounters(
            Published: 11, RateSession: 1, RateProcess: 2, NotAllowed: 3, TooLarge: 4,
            NoSink: 5, QueueFull: 6, PublishFailed: 7);

        JsonElement a = Serialize(new ServerStatus
        {
            Analytics = AnalyticsStatus.From(enabled: true, streamMaxLen: 50000, in counters),
        }).GetProperty("analytics");

        Assert.Equal(BlockFields, FieldNames(a));
        Assert.True(a.GetProperty("enabled").GetBoolean());
        Assert.Equal("events:analytics", a.GetProperty("stream").GetString());
        Assert.Equal(50000, a.GetProperty("stream_maxlen").GetInt32());
        Assert.Equal(11, a.GetProperty("published").GetInt64());

        JsonElement d = a.GetProperty("dropped");
        Assert.Equal(DroppedFields, FieldNames(d));
        for (int i = 0; i < DroppedFields.Length; i++)
        {
            Assert.Equal(i + 1, d.GetProperty(DroppedFields[i]).GetInt64());
        }
    }

    /// <summary>The dropped field names are the drop reason labels the metric uses.</summary>
    [Fact]
    public void DroppedFieldNames_AreTheMetricReasonLabels()
    {
        Assert.Equal(DroppedFields, AnalyticsDropReasons.All.Select(AnalyticsDropReasons.Label).ToArray());
    }

    /// <summary>The block is always present: a default status reports a disabled emitter, not a missing block.</summary>
    [Fact]
    public void DefaultStatus_HasADisabledBlockWithTheDefaultMaxLen()
    {
        JsonElement a = Serialize(new ServerStatus()).GetProperty("analytics");

        Assert.Equal(BlockFields, FieldNames(a));
        Assert.False(a.GetProperty("enabled").GetBoolean());
        Assert.Equal("events:analytics", a.GetProperty("stream").GetString());
        Assert.Equal(AnalyticsSettings.DefaultStreamMaxLen, a.GetProperty("stream_maxlen").GetInt32());
        Assert.Equal(0, a.GetProperty("published").GetInt64());
        Assert.Equal(DroppedFields, FieldNames(a.GetProperty("dropped")));
    }

    /// <summary>The block is built from a disabled emitter's counters: an offered event shows as no_sink.</summary>
    [Fact]
    public void DisabledEmitter_CountsAreReportedAsNoSink()
    {
        var emitter = new AnalyticsEmitter(null, AnalyticsSettings.Disabled, null,
            Microsoft.Extensions.Logging.Abstractions.NullLogger.Instance);
        emitter.EndSession("user-1", SessionEndReason.Left);

        JsonElement a = Serialize(new ServerStatus
        {
            Analytics = AnalyticsStatus.From(emitter.Enabled, AnalyticsSettings.DefaultStreamMaxLen, emitter.Counters()),
        }).GetProperty("analytics");

        Assert.False(a.GetProperty("enabled").GetBoolean());
        Assert.Equal(1, a.GetProperty("dropped").GetProperty("no_sink").GetInt64());
    }
}
