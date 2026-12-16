using System.Collections.Concurrent;
using GameServer.Games;
using GameServer.Registry;
using Microsoft.Extensions.Logging.Abstractions;
using StackExchange.Redis;

namespace GameServer.Tests.Registry;

[Collection(RedisCollection.Name)]
public class AdmissionPublicationRedisTests(RedisFixture redis)
{
    private static ServerInfo Info(string id, string game = GameId.DefaultGameId) =>
        new(id, "map_admissions", "localhost:9200", "kcp", 100, 0, GameId: game);

    private async Task<ConnectionMultiplexer> ConnectAsync() =>
        await ConnectionMultiplexer.ConnectAsync(RedisServerRegistry.BuildOptions(redis.Addr, null));

    [SkippableTheory]
    [InlineData(RegistrationScope.MapIndexed, GameId.DefaultGameId)]
    [InlineData(RegistrationScope.HashOnly, "foo")]
    public async Task Reregistration_AtomicallyReplacesCountAndAdmittedUsers(
        RegistrationScope scope, string game)
    {
        redis.SkipUnlessAvailable(nameof(Reregistration_AtomicallyReplacesCountAndAdmittedUsers));
        using var mux = await ConnectAsync();
        await using var registry = new RedisServerRegistry(mux, TimeSpan.FromSeconds(15), NullLogger.Instance);
        string id = $"reregister-{Guid.NewGuid():N}";
        var info = Info(id, game);
        var db = mux.GetDatabase();
        string hash = $"servers:id:{id}";
        string admitted = $"servers:admitted:{game}:{id}";
        await registry.RegisterWithAdmissionsAsync(info, scope, ["old-a", "old-b", "old-c"], default);

        var writer = Task.Run(async () =>
        {
            for (int i = 0; i < 100; i++)
                await registry.RegisterWithAdmissionsAsync(info, scope,
                    i % 2 == 0 ? ["new"] : ["old-a", "old-b", "old-c"], default);
            await registry.RegisterWithAdmissionsAsync(info, scope, ["final"], default);
        });
        for (int i = 0; i < 100; i++)
        {
            var pair = (RedisResult[])(await db.ScriptEvaluateAsync(
                "return {redis.call('HGET', KEYS[1], 'player_count'), redis.call('SCARD', KEYS[2])}",
                [hash, admitted]))!;
            Assert.Equal((long)pair[0], (long)pair[1]);
            Assert.Contains((long)pair[0], new long[] { 1, 3 });
        }
        await writer;
        Assert.Equal("1", (await db.HashGetAsync(hash, "player_count")).ToString());
        Assert.Equal("final", Assert.Single(await db.SetMembersAsync(admitted)).ToString());
        Assert.Equal(scope == RegistrationScope.MapIndexed,
            await db.SetContainsAsync(RedisServerRegistry.MapIndexKey(game, info.MapId), id));
        Assert.InRange((await db.KeyTimeToLiveAsync(admitted))!.Value.TotalSeconds, 5, 15);

        await registry.RegisterWithAdmissionsAsync(info, scope, [], default);
        Assert.Equal("0", (await db.HashGetAsync(hash, "player_count")).ToString());
        Assert.False(await db.KeyExistsAsync(admitted));
    }

    [SkippableTheory]
    [InlineData(GameId.DefaultGameId, GameId.DefaultGameId, false, false)]
    [InlineData("foo", "foo", false, false)]
    [InlineData(GameId.DefaultGameId, "", true, false)]
    [InlineData("foo", "foo", false, true)]
    [InlineData("foo", "bar", false, false)]
    [InlineData(GameId.DefaultGameId, "foo", true, false)]
    public async Task Deregistration_DeletesAdmissionsOnlyForTheOwningGame(
        string game, string requestedGame, bool legacy, bool gameBlind)
    {
        redis.SkipUnlessAvailable(nameof(Deregistration_DeletesAdmissionsOnlyForTheOwningGame));
        using var mux = await ConnectAsync();
        await using var registry = new RedisServerRegistry(mux, TimeSpan.FromSeconds(15), NullLogger.Instance);
        string id = $"deregister-{Guid.NewGuid():N}";
        var info = Info(id, game);
        var db = mux.GetDatabase();
        string hash = $"servers:id:{id}";
        string admitted = $"servers:admitted:{game}:{id}";
        string requestedSet = $"servers:admitted:{GameId.GameOrDefault(requestedGame)}:{id}";
        await registry.RegisterWithAdmissionsAsync(info, RegistrationScope.MapIndexed, ["present"], default);
        if (legacy) await db.HashDeleteAsync(hash, "game_id");
        bool allowed = gameBlind || game == GameId.GameOrDefault(requestedGame);
        if (!allowed) await db.SetAddAsync(requestedSet, "stale");

        if (gameBlind) await registry.DeregisterAsync(id, info.MapId, default);
        else await registry.DeregisterAsync(id, requestedGame, info.MapId, default);

        Assert.Equal(!allowed, await db.KeyExistsAsync(hash));
        Assert.Equal(!allowed, await db.KeyExistsAsync(admitted));
        Assert.Equal(!allowed, await db.SetContainsAsync(RedisServerRegistry.MapIndexKey(game, info.MapId), id));
        if (!allowed)
        {
            Assert.True(await db.SetContainsAsync(admitted, "present"));
            Assert.True(await db.SetContainsAsync(requestedSet, "stale"));
            await Assert.ThrowsAsync<RegistryGameMismatchException>(() =>
                registry.RegisterWithAdmissionsAsync(info with { GameId = requestedGame },
                    RegistrationScope.MapIndexed, ["replacement"], default));
            Assert.True(await db.SetContainsAsync(admitted, "present"));
            Assert.True(await db.SetContainsAsync(requestedSet, "stale"));
        }
    }

    [SkippableFact]
    public async Task MapLookup_IgnoresAdjacentAdmissionSets()
    {
        redis.SkipUnlessAvailable(nameof(MapLookup_IgnoresAdjacentAdmissionSets));
        using var mux = await ConnectAsync();
        await using var registry = new RedisServerRegistry(mux, TimeSpan.FromSeconds(15), NullLogger.Instance);
        string map = $"lookup_{Guid.NewGuid():N}";
        var db = mux.GetDatabase();
        foreach (string game in new[] { GameId.DefaultGameId, "foo" })
        {
            string id = $"{game}-{map}";
            await registry.RegisterWithAdmissionsAsync(Info(id, game) with { MapId = map },
                RegistrationScope.MapIndexed, ["present"], default);
            await db.SetAddAsync($"servers:admitted:{game}:expired-{map}", "stale");
            await db.SetAddAsync(RedisServerRegistry.MapIndexKey(game, map), $"expired-{map}");
        }
        foreach (string game in new[] { "", GameId.DefaultGameId, "foo" })
        {
            string effectiveGame = GameId.GameOrDefault(game);
            var found = Assert.Single(await registry.FindByGameAndMapAsync(game, map, default));
            Assert.Equal($"{effectiveGame}-{map}", found.ServerId);
            Assert.Equal(1, found.PlayerCount);
            Assert.True(await db.SetContainsAsync($"servers:admitted:{effectiveGame}:{found.ServerId}", "present"));
        }
    }

    [SkippableFact]
    public async Task Publish_ReplacesTheWholeSetAndCount_AndClearsAnEmptySnapshot()
    {
        redis.SkipUnlessAvailable(nameof(Publish_ReplacesTheWholeSetAndCount_AndClearsAnEmptySnapshot));
        using var mux = await ConnectAsync();
        await using var registry = new RedisServerRegistry(mux, TimeSpan.FromSeconds(15), NullLogger.Instance);
        string id = $"admissions-{Guid.NewGuid():N}";
        string hash = $"servers:id:{id}";
        string admitted = $"servers:admitted:foo:{id}";
        var db = mux.GetDatabase();
        await registry.RegisterAsync(Info(id, "foo"), RegistrationScope.MapIndexed, default);

        Assert.True(await registry.PublishAdmissionsAsync(id, "foo", ["alice", "bob"], default));
        Assert.Equal("2", (await db.HashGetAsync(hash, "player_count")).ToString());
        Assert.Equal(new[] { "alice", "bob" }, (await db.SetMembersAsync(admitted)).Select(v => v.ToString()).Order());
        Assert.False(await db.KeyExistsAsync($"servers:admitted:{GameId.DefaultGameId}:{id}"));

        Assert.True(await registry.PublishAdmissionsAsync(id, "foo", ["carol"], default));
        Assert.Equal("1", (await db.HashGetAsync(hash, "player_count")).ToString());
        Assert.Equal("carol", Assert.Single(await db.SetMembersAsync(admitted)).ToString());

        Assert.True(await registry.PublishAdmissionsAsync(id, "foo", [], default));
        Assert.Equal("0", (await db.HashGetAsync(hash, "player_count")).ToString());
        Assert.False(await db.KeyExistsAsync(admitted));
    }

    [SkippableFact]
    public async Task Publish_RefreshesTheSetTtl_WithoutExtendingTheHashTtl()
    {
        redis.SkipUnlessAvailable(nameof(Publish_RefreshesTheSetTtl_WithoutExtendingTheHashTtl));
        using var mux = await ConnectAsync();
        var ttl = TimeSpan.FromSeconds(15);
        await using var registry = new RedisServerRegistry(mux, ttl, NullLogger.Instance);
        string id = $"admissions-{Guid.NewGuid():N}";
        string hash = $"servers:id:{id}";
        string admitted = $"servers:admitted:{GameId.DefaultGameId}:{id}";
        var db = mux.GetDatabase();
        await registry.RegisterAsync(Info(id), RegistrationScope.MapIndexed, default);
        await registry.PublishAdmissionsAsync(id, "", ["alice"], default);
        long hashExpiry = (long)await db.ExecuteAsync("PEXPIRETIME", hash);
        Assert.True(await db.KeyExpireAsync(admitted, TimeSpan.FromSeconds(1)));
        long shortExpiry = (long)await db.ExecuteAsync("PEXPIRETIME", admitted);

        Assert.True(await registry.PublishAdmissionsAsync(id, "", ["alice"], default));

        long refreshedExpiry = (long)await db.ExecuteAsync("PEXPIRETIME", admitted);
        Assert.True(refreshedExpiry > shortExpiry + 10_000);
        Assert.InRange((await db.KeyTimeToLiveAsync(admitted))!.Value.TotalMilliseconds, 10_000, ttl.TotalMilliseconds);
        Assert.Equal(hashExpiry, (long)await db.ExecuteAsync("PEXPIRETIME", hash));
    }

    [SkippableFact]
    public async Task Publish_RefusesAMissingHashWithoutChangingAnExistingSet()
    {
        redis.SkipUnlessAvailable(nameof(Publish_RefusesAMissingHashWithoutChangingAnExistingSet));
        using var mux = await ConnectAsync();
        await using var registry = new RedisServerRegistry(mux, TimeSpan.FromSeconds(15), NullLogger.Instance);
        string id = $"missing-{Guid.NewGuid():N}";
        string admitted = $"servers:admitted:{GameId.DefaultGameId}:{id}";
        var db = mux.GetDatabase();
        await db.SetAddAsync(admitted, "previous-user");
        await db.KeyExpireAsync(admitted, TimeSpan.FromSeconds(30));
        long expiry = (long)await db.ExecuteAsync("PEXPIRETIME", admitted);

        Assert.False(await registry.PublishAdmissionsAsync(id, "", ["new-user"], default));

        Assert.False(await db.KeyExistsAsync($"servers:id:{id}"));
        Assert.Equal("previous-user", Assert.Single(await db.SetMembersAsync(admitted)).ToString());
        Assert.Equal(expiry, (long)await db.ExecuteAsync("PEXPIRETIME", admitted));
    }

    [SkippableTheory]
    [InlineData("bar", "foo", false)]
    [InlineData(null, "foo", false)]
    [InlineData("", "foo", false)]
    [InlineData(null, "", true)]
    [InlineData("", "", true)]
    public async Task Publish_ChecksGameOwnership_IncludingLegacyDefaultHashes(
        string? storedGame, string requestedGame, bool allowed)
    {
        redis.SkipUnlessAvailable(nameof(Publish_ChecksGameOwnership_IncludingLegacyDefaultHashes));
        using var mux = await ConnectAsync();
        await using var registry = new RedisServerRegistry(mux, TimeSpan.FromSeconds(15), NullLogger.Instance);
        string id = $"ownership-{Guid.NewGuid():N}";
        string hash = $"servers:id:{id}";
        string admitted = $"servers:admitted:{GameId.GameOrDefault(requestedGame)}:{id}";
        var db = mux.GetDatabase();
        await registry.RegisterAsync(Info(id, storedGame ?? GameId.DefaultGameId), RegistrationScope.HashOnly, default);
        if (storedGame == null) await db.HashDeleteAsync(hash, "game_id");
        else if (storedGame == "") await db.HashSetAsync(hash, "game_id", "");
        await db.SetAddAsync(admitted, "previous-user");
        await db.KeyExpireAsync(admitted, TimeSpan.FromSeconds(30));
        long hashExpiry = (long)await db.ExecuteAsync("PEXPIRETIME", hash);
        long setExpiry = (long)await db.ExecuteAsync("PEXPIRETIME", admitted);
        var originalHash = await db.HashGetAllAsync(hash);

        Assert.Equal(allowed, await registry.PublishAdmissionsAsync(id, requestedGame, ["new-user"], default));

        Assert.Equal(hashExpiry, (long)await db.ExecuteAsync("PEXPIRETIME", hash));
        Assert.Equal(allowed ? "new-user" : "previous-user", Assert.Single(await db.SetMembersAsync(admitted)).ToString());
        if (allowed)
            Assert.Equal("1", (await db.HashGetAsync(hash, "player_count")).ToString());
        else
        {
            Assert.Equal(originalHash.OrderBy(e => e.Name.ToString()),
                (await db.HashGetAllAsync(hash)).OrderBy(e => e.Name.ToString()));
            Assert.Equal(setExpiry, (long)await db.ExecuteAsync("PEXPIRETIME", admitted));
        }
    }

    [SkippableFact]
    public async Task ConcurrentReaders_AlwaysObserveMatchingCountAndAdmittedMembership()
    {
        redis.SkipUnlessAvailable(nameof(ConcurrentReaders_AlwaysObserveMatchingCountAndAdmittedMembership));
        using var mux = await ConnectAsync();
        await using var registry = new RedisServerRegistry(mux, TimeSpan.FromSeconds(15), NullLogger.Instance);
        string id = $"atomic-{Guid.NewGuid():N}";
        var db = mux.GetDatabase();
        await registry.RegisterAsync(Info(id), RegistrationScope.HashOnly, default);
        await registry.PublishAdmissionsAsync(id, "", ["alice"], default);
        var writer = Task.Run(async () =>
        {
            for (int i = 0; i < 100; i++)
                Assert.True(await registry.PublishAdmissionsAsync(id, "",
                    i % 2 == 0 ? ["alice", "bob", "carol"] : ["dave"], default));
        });
        for (int i = 0; i < 100; i++)
        {
            // One atomic read models the gateway's capacity script observing both keys.
            var pair = (RedisResult[])(await db.ScriptEvaluateAsync(
                "return {redis.call('HGET', KEYS[1], 'player_count'), redis.call('SCARD', KEYS[2])}",
                [$"servers:id:{id}", $"servers:admitted:{GameId.DefaultGameId}:{id}"]))!;
            Assert.Equal((long)pair[0], (long)pair[1]);
            Assert.Contains((long)pair[0], new long[] { 1, 3 });
        }
        await writer;
    }
}

public class AdmissionPublicationOrderingTests
{
    [Fact]
    public async Task ConcurrentNotifications_SnapshotInsideTheLock_AndFinishWithTheLatestUsers()
    {
        var registry = new BlockingRegistry();
        IReadOnlyCollection<string> users = ["initial"];
        int snapshots = 0;
        IReadOnlyCollection<string> Snapshot()
        {
            Interlocked.Increment(ref snapshots);
            return Volatile.Read(ref users);
        }
        using var cts = new CancellationTokenSource();
        await using var service = new RegistrationService(registry, new RegistrationOptions
        {
            ServerId = "ordered-server", MapId = "map_01", PublicAddr = "localhost:9200",
        }, Snapshot, NullLogger.Instance, TimeSpan.FromDays(1));
        try
        {
            await service.StartAsync(cts.Token);
            Assert.Equal(new[] { "initial" }, Assert.Single(registry.Published));
            registry.BlockNext = true;
            Volatile.Write(ref users, ["before"]);
            service.NotifyPlayerCountChanged();
            await registry.Entered.Task.WaitAsync(TimeSpan.FromSeconds(5));
            int beforeQueued = Volatile.Read(ref snapshots);

            // A direct async call reaches the semaphore synchronously, so this check
            // proves a queued publish cannot take its snapshot before acquiring it.
            var queued = service.PublishAdmissionsAsync(default);
            Assert.Equal(beforeQueued, Volatile.Read(ref snapshots));
            await Task.WhenAll(Enumerable.Range(0, 32).Select(_ => Task.Run(service.NotifyPlayerCountChanged)));
            Volatile.Write(ref users, ["latest-a", "latest-b"]);
            registry.Release.TrySetResult();
            await queued.WaitAsync(TimeSpan.FromSeconds(5));
            await registry.AllPublished.Task.WaitAsync(TimeSpan.FromSeconds(5));

            Assert.Equal(1, registry.MaxConcurrent);
            Assert.Equal(new[] { "before" }, registry.Published.ElementAt(1));
            Assert.All(registry.Published.Skip(2), ids => Assert.Equal(new[] { "latest-a", "latest-b" }, ids));
            Assert.Equal(35, registry.Published.Count); // registration + blocked + queued + 32 notifications
        }
        finally
        {
            registry.Release.TrySetResult();
            cts.Cancel();
        }
    }

    private sealed class BlockingRegistry : IServerRegistry
    {
        public bool BlockNext;
        private int _active;
        public int MaxConcurrent;
        public ConcurrentQueue<string[]> Published { get; } = new();
        public TaskCompletionSource Entered { get; } = new(TaskCreationOptions.RunContinuationsAsynchronously);
        public TaskCompletionSource Release { get; } = new(TaskCreationOptions.RunContinuationsAsynchronously);
        public TaskCompletionSource AllPublished { get; } = new(TaskCreationOptions.RunContinuationsAsynchronously);

        public async Task<bool> PublishAdmissionsAsync(
            string serverId, string gameId, IReadOnlyCollection<string> userIds, CancellationToken ct)
        {
            int active = Interlocked.Increment(ref _active);
            RecordConcurrency(active);
            try
            {
                if (BlockNext)
                {
                    BlockNext = false;
                    Entered.TrySetResult();
                    await Release.Task.WaitAsync(ct);
                }
                Published.Enqueue(userIds.ToArray());
                if (Published.Count == 35) AllPublished.TrySetResult();
                return true;
            }
            finally { Interlocked.Decrement(ref _active); }
        }

        private void RecordConcurrency(int value)
        {
            int current;
            do { current = Volatile.Read(ref MaxConcurrent); }
            while (value > current && Interlocked.CompareExchange(ref MaxConcurrent, value, current) != current);
        }

        public Task RegisterAsync(ServerInfo info, RegistrationScope scope, CancellationToken ct) => Task.CompletedTask;
        public Task<bool> HeartbeatAsync(string serverId, CancellationToken ct) => Task.FromResult(true);
        public Task<bool> UpdatePlayerCountAsync(string serverId, int count, CancellationToken ct) =>
            throw new InvalidOperationException("Admissions must use the atomic publisher");
        public Task DeregisterAsync(string serverId, string mapId, CancellationToken ct) => Task.CompletedTask;
        public ValueTask DisposeAsync() => ValueTask.CompletedTask;
    }
}
