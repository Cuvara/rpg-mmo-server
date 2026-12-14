using System.Collections.Concurrent;
using System.Globalization;
using System.Text.RegularExpressions;
using GameServer.Net;
using GameServer.Observability;
using GameServer.Persistence;
using GameServer.World;
using GameServer.World.Components;
using Microsoft.Extensions.Logging;
using RpgMmo.Wire.V1;
using Shared.GameLogic.Components;
using Xunit;

namespace GameServer.Tests.Server;

/// <summary>
/// The <c>hold_state</c> log line (issue #546): the entity's tick, position and hp at the
/// moment a disconnect marks it <c>Linkdead</c>, which is the state a hold freezes and a
/// graceful leave saves. The churn load harness judges a rejoin against it, because the
/// client's own last observation can lag damage taken just before the drop.
/// </summary>
public class HoldStateLogTests
{
    private static readonly Regex Line = new(
        @"^Player (?<user>\S+) hold_state kind=(?<kind>\S+) tick=(?<tick>\d+) x=(?<x>\S+) y=(?<y>\S+) hp=(?<hp>-?\d+)$",
        RegexOptions.CultureInvariant);

    private static GameMetrics NewMetrics() => new(HardeningHarness.MapId, $"test.{Guid.NewGuid():N}");

    private sealed class CapturingFactory : ILoggerFactory
    {
        public ConcurrentQueue<string> Messages { get; } = new();

        public ILogger CreateLogger(string categoryName) => new Sink(Messages);
        public void AddProvider(ILoggerProvider provider) { }
        public void Dispose() { }

        private sealed class Sink(ConcurrentQueue<string> messages) : ILogger
        {
            public IDisposable? BeginScope<TState>(TState state) where TState : notnull => null;
            public bool IsEnabled(LogLevel logLevel) => true;
            public void Log<TState>(LogLevel logLevel, EventId eventId, TState state,
                Exception? exception, Func<TState, Exception?, string> formatter) =>
                messages.Enqueue(formatter(state, exception));
        }
    }

    /// <summary>Put the entity in a recognisable state and return what the world then holds.</summary>
    private static (float X, float Y, int Hp) Stage(HardeningHarness h, string userId)
    {
        float x = 0, y = 0;
        int hp = 0;
        h.Server.World.UpdateComponents(writer =>
        {
            EntityHandle handle = writer.Resolve(userId);
            Assert.True(handle.IsValid);
            // A value that is not exactly representable in decimal, so a formatter that
            // rounds the way ToString() does would not round-trip it.
            writer.PositionOf(in handle).Value = new Vec2(12.345678f, -7.1f);
            ref Health health = ref writer.HealthOf(in handle);
            health.Hp = 37;
            x = writer.PositionOf(in handle).Value.X;
            y = writer.PositionOf(in handle).Value.Y;
            hp = health.Hp;
        });
        return (x, y, hp);
    }

    private static Match SingleLine(CapturingFactory logs, string userId, string kind)
    {
        var matches = logs.Messages
            .Select(m => Line.Match(m))
            .Where(m => m.Success && m.Groups["user"].Value == userId && m.Groups["kind"].Value == kind)
            .ToList();
        Assert.Single(matches);
        return matches[0];
    }

    private static void AssertState(Match m, (float X, float Y, int Hp) expected)
    {
        Assert.True(ulong.Parse(m.Groups["tick"].Value, CultureInfo.InvariantCulture) > 0, "tick must be the running server tick");
        // Parsed back and compared bit for bit: "R" must round-trip the float32.
        Assert.Equal(expected.X, float.Parse(m.Groups["x"].Value, CultureInfo.InvariantCulture));
        Assert.Equal(expected.Y, float.Parse(m.Groups["y"].Value, CultureInfo.InvariantCulture));
        Assert.Equal(expected.Hp, int.Parse(m.Groups["hp"].Value, CultureInfo.InvariantCulture));
    }

    [Fact]
    public async Task ADrop_LogsHoldState_WithKindHold_AndTheEntityStateAtTheDrop()
    {
        using var metrics = NewMetrics();
        using var logs = new CapturingFactory();
        await using var h = await HardeningHarness.StartAsync(
            metrics, capacity: 4, hold: TimeSpan.FromSeconds(10), loggerFactory: logs);

        var client = await h.JoinAsync("user-hold");
        await h.WaitForAsync(() => metrics.PlayersOnline == 1 && h.Server.EntityCount == 1, what: "player online");
        // Let the server run a few ticks so "tick > 0" is not satisfied by a fresh loop.
        await h.WaitForAsync(() => h.Server.CurrentTick > 0, what: "the tick loop to advance");
        var state = Stage(h, "user-hold");

        client.Dispose();
        await h.WaitForAsync(() => h.Server.PendingHolds == 1 && h.Server.IsLinkdead("user-hold"), what: "player held");

        var line = SingleLine(logs, "user-hold", "hold");
        AssertState(line, state);
        Assert.DoesNotContain(logs.Messages, m => m.Contains("kind=release", StringComparison.Ordinal));
    }

    [Fact]
    public async Task AGracefulLeave_LogsHoldState_WithKindRelease_AndTheEntityStateAtTheLeave()
    {
        using var metrics = NewMetrics();
        using var logs = new CapturingFactory();
        await using var h = await HardeningHarness.StartAsync(
            metrics, capacity: 4, hold: TimeSpan.FromSeconds(10),
            playerStore: new MemoryPlayerStore(), loggerFactory: logs);

        using var client = await h.JoinAsync("user-release");
        await h.WaitForAsync(() => metrics.PlayersOnline == 1 && h.Server.EntityCount == 1, what: "player online");
        await h.WaitForAsync(() => h.Server.CurrentTick > 0, what: "the tick loop to advance");
        var state = Stage(h, "user-release");

        var env = WireProtocol.NewEnvelope(MsgType.Disconnect, new DisconnectMessage { Reason = "quit" }, WireEncoding.Json);
        await client.GetStream().WriteAsync(WireProtocol.Encode(env));

        await h.WaitForAsync(() => metrics.PlayersOnline == 0 && h.Server.EntityCount == 0, what: "entity released");

        var line = SingleLine(logs, "user-release", "release");
        AssertState(line, state);
        Assert.DoesNotContain(logs.Messages, m => m.Contains("kind=hold ", StringComparison.Ordinal));
    }
}
