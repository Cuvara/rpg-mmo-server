namespace GameServer.Events;

/// <summary>
/// Why an analytics event did not reach the <c>events:analytics</c> stream (ADR 0004
/// section 4). Every drop is counted by reason on <c>/status</c> and as
/// <c>gameserver_analytics_events_dropped_total{reason}</c>. The numeric values index the
/// counter arrays; do not reorder.
/// </summary>
public enum AnalyticsDropReason : byte
{
    /// <summary>The per-player token bucket (1 event per second, burst 10) is empty.</summary>
    RateSession = 0,

    /// <summary>The per-process bucket (100 events per second across all types) is empty.</summary>
    RateProcess = 1,

    /// <summary>
    /// The event breaks an allowlist or value rule, names an entity that is not a connected
    /// player, or carries an invalid level.
    /// </summary>
    NotAllowed = 2,

    /// <summary>The event breaks a size limit (data above 512 bytes or event above 1024 bytes).</summary>
    TooLarge = 3,

    /// <summary>The emitter is disabled (no <c>ANALYTICS_PLAYER_KEY</c> or no Redis).</summary>
    NoSink = 4,

    /// <summary>A bounded queue was full (oldest dropped) or already closed.</summary>
    QueueFull = 5,

    /// <summary>The stream did not take the event after its retry budget.</summary>
    PublishFailed = 6,
}

/// <summary>Labels of <see cref="AnalyticsDropReason"/>. Cached strings, no allocation.</summary>
public static class AnalyticsDropReasons
{
    /// <summary>Number of <see cref="AnalyticsDropReason"/> values.</summary>
    public const int Count = 7;

    private static readonly string[] Labels =
    [
        "rate_session",
        "rate_process",
        "not_allowed",
        "too_large",
        "no_sink",
        "queue_full",
        "publish_failed",
    ];

    /// <summary>Every reason in counter order.</summary>
    public static readonly AnalyticsDropReason[] All =
    [
        AnalyticsDropReason.RateSession,
        AnalyticsDropReason.RateProcess,
        AnalyticsDropReason.NotAllowed,
        AnalyticsDropReason.TooLarge,
        AnalyticsDropReason.NoSink,
        AnalyticsDropReason.QueueFull,
        AnalyticsDropReason.PublishFailed,
    ];

    /// <summary>
    /// The metric and <c>/status</c> label of a reason: <c>rate_session</c>,
    /// <c>rate_process</c>, <c>not_allowed</c>, <c>too_large</c>, <c>no_sink</c>,
    /// <c>queue_full</c> or <c>publish_failed</c>. An unknown value gives <c>unknown</c>.
    /// </summary>
    /// <param name="reason">The drop reason.</param>
    public static string Label(AnalyticsDropReason reason)
    {
        int i = (int)reason;
        return (uint)i < (uint)Labels.Length ? Labels[i] : "unknown";
    }
}

/// <summary>Why a player's stay on this server ended (<c>session_end.reason</c>, ADR 0004 section 1).</summary>
public enum SessionEndReason : byte
{
    /// <summary>The player left gracefully.</summary>
    Left = 0,

    /// <summary>The connection dropped and the hold window expired.</summary>
    Disconnected = 1,

    /// <summary>The player was kicked.</summary>
    Kicked = 2,

    /// <summary>The player was transferred to another server.</summary>
    Transferred = 3,
}

/// <summary>Labels of <see cref="SessionEndReason"/>. Cached strings, no allocation.</summary>
public static class SessionEndReasons
{
    private static readonly string[] Labels = ["left", "disconnected", "kicked", "transferred"];

    /// <summary>
    /// The wire label of a reason: <c>left</c>, <c>disconnected</c>, <c>kicked</c> or
    /// <c>transferred</c>. An unknown value gives <c>disconnected</c>.
    /// </summary>
    /// <param name="reason">The session end reason.</param>
    public static string Label(SessionEndReason reason)
    {
        int i = (int)reason;
        return (uint)i < (uint)Labels.Length ? Labels[i] : Labels[(int)SessionEndReason.Disconnected];
    }
}
