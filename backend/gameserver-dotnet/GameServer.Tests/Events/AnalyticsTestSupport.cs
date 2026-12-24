using System.Collections.Concurrent;
using System.Diagnostics;
using GameServer.Events;

namespace GameServer.Tests.Events;

/// <summary>
/// A manual clock for the analytics emitter: the buckets, <c>duration_s</c> and
/// <c>occurred_at</c> all read it, so a test moves time with <see cref="Advance"/> and never
/// sleeps. <see cref="Advance"/> allocates nothing, so allocation tests may call it.
/// </summary>
internal sealed class AnalyticsManualTime : TimeProvider
{
    private readonly DateTimeOffset _start;
    private long _ticks;

    public AnalyticsManualTime(DateTimeOffset start) => _start = start;

    /// <summary>One timestamp tick is 100 ns, like <see cref="TimeSpan"/> ticks.</summary>
    public override long TimestampFrequency => TimeSpan.TicksPerSecond;

    public override long GetTimestamp() => Interlocked.Read(ref _ticks);

    public override DateTimeOffset GetUtcNow() => _start.AddTicks(Interlocked.Read(ref _ticks));

    public void Advance(TimeSpan by) => Interlocked.Add(ref _ticks, by.Ticks);
}

/// <summary>An <see cref="IEventStream"/> that records every event and completes at once.</summary>
internal sealed class AnalyticsRecordingStream : IEventStream
{
    public ConcurrentQueue<(string Stream, GameEvent Event)> Events { get; } = new();

    public Task PublishAsync(string stream, GameEvent evt, CancellationToken ct)
    {
        Events.Enqueue((stream, evt));
        return Task.CompletedTask;
    }
}

/// <summary>
/// An <see cref="IEventStream"/> that records every event and holds each publish until
/// <see cref="Release"/>: the emitter's drain parks on the first event, so later events stay
/// in the emitter's queue.
/// </summary>
internal sealed class AnalyticsBlockingStream : IEventStream
{
    private readonly TaskCompletionSource _release = new(TaskCreationOptions.RunContinuationsAsynchronously);

    public TaskCompletionSource Entered { get; } = new(TaskCreationOptions.RunContinuationsAsynchronously);

    public ConcurrentQueue<GameEvent> Events { get; } = new();

    public Task PublishAsync(string stream, GameEvent evt, CancellationToken ct)
    {
        Events.Enqueue(evt);
        Entered.TrySetResult();
        return _release.Task;
    }

    public void Release() => _release.TrySetResult();
}

internal static class AnalyticsTestSupport
{
    /// <summary>The plan vector key: bytes 0x00 to 0x1f.</summary>
    public const string PlanKeyHex = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f";

    /// <summary>The plan vector user id.</summary>
    public const string PlanUserId = "3f2b8c1e-0a4d-4e6f-9b7a-1c2d3e4f5a6b";

    /// <summary>The plan vector pseudonym of <see cref="PlanUserId"/> under <see cref="PlanKeyHex"/>.</summary>
    public const string PlanPlayerId = "a4aa5484998d8bde985479ba4b235fdc";

    /// <summary>The start of every manual clock: 2026-12-23T01:02:03.004Z.</summary>
    public static readonly DateTimeOffset Start = new(2026, 12, 23, 1, 2, 3, 4, TimeSpan.Zero);

    public static AnalyticsSettings EnabledSettings()
    {
        Assert.True(AnalyticsSettings.TryParse(PlanKeyHex, null, out var settings, out var error), error);
        return settings;
    }

    /// <summary>
    /// Polls until <paramref name="done"/> or the budget expires. Stopwatch, never
    /// DateTime.UtcNow (#153). Only for the drain task; never for the buckets.
    /// </summary>
    public static async Task<bool> EventuallyAsync(Func<bool> done, int seconds = 10)
    {
        var sw = Stopwatch.StartNew();
        while (sw.Elapsed < TimeSpan.FromSeconds(seconds))
        {
            if (done()) return true;
            await Task.Delay(10);
        }
        return done();
    }
}
