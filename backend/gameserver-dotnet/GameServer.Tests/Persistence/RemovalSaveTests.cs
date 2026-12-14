using System.Collections.Concurrent;
using System.Diagnostics.Metrics;
using System.Text.Json;
using GameServer.Tests.Infrastructure;
using Microsoft.Extensions.Logging;

namespace GameServer.Tests.Persistence;

public sealed class RemovalSaveTests
{
    [Fact]
    public async Task RemovalSavesNeverExceedConfiguredConcurrency()
    {
        using var world = new EcsWorld();
        for (int i = 0; i < 32; i++) world.AddEntity(TestHelpers.CreatePlayer($"p-{i}"));

        var store = new GatedStore();
        var saver = NewSaver(store, world, saveConcurrency: 4, attempts: 1);

        Task<bool>[] pending = Enumerable.Range(0, 32).Select(i => saver.SavePlayerAsync($"p-{i}")).ToArray();
        try
        {
            Assert.Equal(4, store.MaximumConcurrency);
            Assert.All(pending, task => Assert.False(task.IsCompleted));
            // All 32 snapshots must already be captured, including the 28 waiting for a slot.
            for (int i = 0; i < 32; i++) world.RemoveEntity($"p-{i}");
        }
        finally { store.Release.TrySetResult(); }
        bool[] results = await Task.WhenAll(pending).WaitAsync(TimeSpan.FromSeconds(10));

        Assert.All(results, result => Assert.True(result));
        Assert.Equal(32, store.Saved.Count);
        Assert.Equal(4, store.MaximumConcurrency);
    }

    [Theory]
    [InlineData(1)]
    [InlineData(2)]
    [InlineData(3)]
    [InlineData(4)]
    public async Task RetryUsesSnapshotCapturedBeforeEntityIsRemoved(int failures)
    {
        using var world = new EcsWorld();
        world.AddEntity(TestHelpers.CreatePlayer("gone", x: 42, y: -7, hp: 19));
        var store = new RemoveThenSucceedStore(world, failures);
        using var metrics = new GameMetrics("map_01", UniqueMeter());
        var saver = NewSaver(store, world, metrics: metrics, saveConcurrency: 1, attempts: 5);

        bool result = await saver.SavePlayerAsync("gone");

        Assert.True(result);
        var saved = Assert.Single(store.Saved);
        Assert.Equal(42, saved.X);
        Assert.Equal(-7, saved.Y);
        Assert.Equal(19, saved.Hp);
        Assert.False(world.TryGetPlayerPersistView("gone", out _));
        Assert.Equal(failures + 1, store.Attempts);
        Assert.Equal(failures, metrics.PlayerSavesError);
        Assert.Equal(failures, metrics.PlayerSaveRetries);
        Assert.Equal(1, metrics.PlayerSavesOk);
        Assert.Equal(0, metrics.PlayerSavesFailed);
    }

    [Fact]
    public async Task ExhaustedRetryBudgetReturnsFalseLogsErrorAndCountsGiveUp()
    {
        using var world = new EcsWorld();
        world.AddEntity(TestHelpers.CreatePlayer("never"));
        var store = new AlwaysFailingStore();
        var logger = new CapturingLogger();
        string meterName = UniqueMeter();
        var measurements = new Dictionary<string, long>();
        using var listener = new MeterListener
        {
            InstrumentPublished = (instrument, source) =>
            {
                if (instrument.Meter.Name == meterName) source.EnableMeasurementEvents(instrument);
            },
        };
        listener.SetMeasurementEventCallback<long>((instrument, value, _, _) =>
            measurements[instrument.Name] = measurements.GetValueOrDefault(instrument.Name) + value);
        listener.Start();
        using var metrics = new GameMetrics("map_01", meterName);
        metrics.PrimeCounters();
        Assert.Equal(0, measurements["gameserver.player.saves.failed"]);
        Assert.Equal(0, measurements["gameserver.player.save.retries"]);
        var saver = NewSaver(store, world, logger, metrics, saveConcurrency: 1, attempts: 5);

        Assert.False(await saver.SavePlayerAsync("never"));
        Assert.Equal(5, store.Attempts);
        Assert.Equal(5, metrics.PlayerSavesError);
        Assert.Equal(4, metrics.PlayerSaveRetries);
        Assert.Equal(1, metrics.PlayerSavesFailed);
        Assert.Equal(1, measurements["gameserver.player.saves.failed"]);
        Assert.Equal(4, measurements["gameserver.player.save.retries"]);
        var error = Assert.Single(logger.Entries.Where(e => e.Level == LogLevel.Error));
        Assert.Contains("never", error.Message, StringComparison.Ordinal);
        Assert.Contains("5 attempts", error.Message, StringComparison.Ordinal);
        Assert.Equal(nameof(InvalidOperationException), error.ExceptionType);
        Assert.Equal("permanent", error.ExceptionMessage);

        using var json = JsonDocument.Parse(JsonSerializer.SerializeToUtf8Bytes(
            new ServerStatus { PlayerSavesFailed = metrics.PlayerSavesFailed },
            ServerStatusContext.Default.ServerStatus));
        Assert.Equal(1, json.RootElement.GetProperty("player_saves_failed").GetInt64());
    }

    [Theory]
    [InlineData(0)]
    [InlineData(1)]
    public async Task RetryBackoffIsExponentialAndBounded(double jitter)
    {
        using var world = new EcsWorld();
        world.AddEntity(TestHelpers.CreatePlayer("backoff"));
        var delays = new List<TimeSpan>();
        var saver = new AsyncSaver(new AlwaysFailingStore(), world, "map_01", TimeSpan.FromSeconds(30),
            new CapturingLogger(), retryDelay: delay => { delays.Add(delay); return Task.CompletedTask; },
            retryJitter: () => jitter);

        Assert.False(await saver.SavePlayerAsync("backoff"));
        Assert.Equal(4, delays.Count);
        for (int i = 0; i < delays.Count; i++)
        {
            double exponential = 250 * Math.Pow(2, i);
            Assert.InRange(delays[i].TotalMilliseconds, exponential * 0.8, exponential);
            Assert.Equal(exponential * (0.8 + 0.2 * jitter), delays[i].TotalMilliseconds, precision: 3);
        }
        Assert.InRange(delays.Sum(delay => delay.TotalMilliseconds), 0, 3_750);
    }

    [Fact]
    public async Task RetryKeepsTheOriginalCharacterBindingWhenRejoinReplacesIt()
    {
        using var world = new EcsWorld();
        world.AddEntity(TestHelpers.CreatePlayer("account", 12, 34, hp: 56));
        var players = new RemoveThenSucceedStore(world, failures: 1);
        var characters = new MemoryCharacterStore();
        var sessions = new CharacterSessions();
        var original = new CharacterState("account", "account", "old", 0, 0, 9, 0, 100, 100, 3, 0);
        sessions.Bind(new CharacterBinding("account", "account", original));
        var saver = new AsyncSaver(players, world, "map_01", TimeSpan.FromSeconds(30), new CapturingLogger(),
            characters: characters, sessions: sessions, retryDelay: _ =>
            {
                sessions.Unbind("account");
                sessions.Bind(new CharacterBinding("new-character", "account", original with { CharacterId = "new-character" }));
                world.AddEntity(TestHelpers.CreatePlayer("account", 99, 99, hp: 1));
                return Task.CompletedTask;
            });

        Assert.True(await saver.SavePlayerAsync("account"));
        Assert.Null(await characters.LoadCharacterAsync("new-character", "account", default));
        var saved = await characters.LoadCharacterAsync("account", "account", default);
        Assert.NotNull(saved);
        Assert.Equal(12, saved.X);
        Assert.Equal(34, saved.Y);
        Assert.Equal(56, saved.Hp);
        Assert.Equal(3, saved.Level);
        Assert.Equal(2, players.Attempts);
    }

    [Fact]
    public async Task MissingEntityDoesNotAttemptPersistence()
    {
        using var world = new EcsWorld();
        var store = new AlwaysFailingStore();
        Assert.False(await NewSaver(store, world).SavePlayerAsync("missing"));
        Assert.Equal(0, store.Attempts);
    }

    private static AsyncSaver NewSaver(
        IPlayerStore store, EcsWorld world, ILogger? logger = null,
        GameServer.Observability.GameMetrics? metrics = null,
        int saveConcurrency = 4, int attempts = 5)
        => new(store, world, "map_01", TimeSpan.FromSeconds(30), logger ?? new CapturingLogger(), metrics,
            saveConcurrency: saveConcurrency,
            retryDelay: static _ => Task.CompletedTask,
            retryJitter: static () => 0.5,
            removalSaveAttempts: attempts);

    private static string UniqueMeter() => $"rpg.gameserver.test.{Guid.NewGuid():N}";

    private sealed class GatedStore : IPlayerStore
    {
        private int _active;
        public int MaximumConcurrency;
        public ConcurrentBag<PlayerState> Saved { get; } = [];
        public TaskCompletionSource Release { get; } = new(TaskCreationOptions.RunContinuationsAsynchronously);

        public async Task SavePlayerAsync(PlayerState state, CancellationToken ct)
        {
            int active = Interlocked.Increment(ref _active);
            UpdateMaximum(active);
            await Release.Task.WaitAsync(ct);
            Saved.Add(state);
            Interlocked.Decrement(ref _active);
        }

        public Task<PlayerState?> LoadPlayerAsync(string userId, CancellationToken ct)
            => Task.FromResult<PlayerState?>(null);

        private void UpdateMaximum(int value)
        {
            while (true)
            {
                int old = Volatile.Read(ref MaximumConcurrency);
                if (value <= old || Interlocked.CompareExchange(ref MaximumConcurrency, value, old) == old) return;
            }
        }
    }

    private sealed class RemoveThenSucceedStore(EcsWorld world, int failures) : IPlayerStore
    {
        public int Attempts;
        public List<PlayerState> Saved { get; } = [];

        public Task SavePlayerAsync(PlayerState state, CancellationToken ct)
        {
            if (Interlocked.Increment(ref Attempts) <= failures)
            {
                world.RemoveEntity(state.UserId);
                throw new InvalidOperationException("transient");
            }

            lock (Saved) Saved.Add(state);
            return Task.CompletedTask;
        }

        public Task<PlayerState?> LoadPlayerAsync(string userId, CancellationToken ct)
            => Task.FromResult<PlayerState?>(null);
    }

    private sealed class AlwaysFailingStore : IPlayerStore
    {
        public int Attempts;
        public Task SavePlayerAsync(PlayerState state, CancellationToken ct)
        {
            Interlocked.Increment(ref Attempts);
            throw new InvalidOperationException("permanent");
        }

        public Task<PlayerState?> LoadPlayerAsync(string userId, CancellationToken ct)
            => Task.FromResult<PlayerState?>(null);
    }
}
