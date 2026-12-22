using Microsoft.Extensions.Logging.Abstractions;
using Microsoft.Extensions.Logging;
using System.Collections.Concurrent;
using GameServer.Games;
using GameServer.Registry;
using StackExchange.Redis;

namespace GameServer.Tests.Registry;

/// <summary>
/// The self-healing contract. The failure this replaces was structural: a
/// deploy-time shell script wrote one registry entry with a 3600s TTL and nothing
/// ever refreshed it, so a Redis wipe left every map unjoinable until a human
/// re-ran the script. These tests prove the server now repairs its own entry with
/// no intervention.
/// </summary>
[Collection(RedisCollection.Name)]
public class RegistrationServiceTests
{
    private readonly RedisFixture _redis;

    public RegistrationServiceTests(RedisFixture redis) => _redis = redis;

    private static RegistrationOptions Opts(string serverId, string mapId, TimeSpan ttl,
        string identityKey = TestIdentityKey) => new()
    {
        ServerId = serverId,
        MapId = mapId,
        PublicAddr = "203.0.113.7:9200",
        Transport = "kcp",
        Capacity = 64,
        Ttl = ttl,
        IdentityKey = identityKey
    };

    /// <summary>A fixed, valid base64 Ed25519 public key so the assertions can pin bytes.</summary>
    private const string TestIdentityKey = "ebVWLo/mVPlAeLES6KmLp5AfhTrmlb7X4OORC60ElmQ=";

    private async Task<(RedisServerRegistry reg, IConnectionMultiplexer mux)> ConnectAsync(TimeSpan ttl)
    {
        var mux = await ConnectionMultiplexer.ConnectAsync(RedisServerRegistry.BuildOptions(_redis.Addr, null));
        return (new RedisServerRegistry(mux, ttl, NullLogger.Instance), mux);
    }

    [SkippableFact]
    public async Task StartAsync_RegistersImmediately()
    {
        _redis.SkipUnlessAvailable(nameof(StartAsync_RegistersImmediately));
        var ttl = TimeSpan.FromSeconds(10);
        var (reg, mux) = await ConnectAsync(ttl);
        string serverId = $"gs-start-{Guid.NewGuid():N}"[..16];

        await using var svc = new RegistrationService(
            reg, Opts(serverId, "map_start", ttl), () => [], NullLogger.Instance);
        using var cts = new CancellationTokenSource();
        await svc.StartAsync(cts.Token);

        var hash = await mux.GetDatabase().HashGetAllAsync($"servers:id:{serverId}");
        Assert.NotEmpty(hash);
        Assert.Equal("203.0.113.7:9200",
            hash.First(e => e.Name == "addr").Value.ToString());
        // ADR-25. The gateway can only hand a client a key that got published here.
        Assert.Equal(TestIdentityKey,
            hash.First(e => e.Name == "identity_key").Value.ToString());

        cts.Cancel();
    }

    [SkippableFact]
    public async Task Heartbeat_KeepsTheEntryAliveBeyondItsTtl()
    {
        _redis.SkipUnlessAvailable(nameof(Heartbeat_KeepsTheEntryAliveBeyondItsTtl));
        // TTL 3s, so the heartbeat interval is 1s: the entry is refreshed three times per
        // TTL, the same 3x margin production runs at (15s TTL -> 5s interval). Waiting 8s
        // means the entry has outlived more than two and a half full TTLs — it can only
        // still be there because something refreshed it.
        //
        // This was a 2s TTL with a comment claiming a "~667ms" interval. It was not:
        // RegistryDefaults.HeartbeatInterval is Math.Max(1000, ttl/3), so a 2s TTL hits the
        // 1000ms floor and the test ran on a 2x margin while its comment described 3x. 3s
        // is the smallest TTL the floor does not distort, and the wait is raised with it so
        // the assertion still spans more than two TTLs — raising the TTL alone would have
        // left a 5s wait shorter than one TTL, which a dead heartbeat would also survive.
        var ttl = TimeSpan.FromSeconds(3);
        var (reg, mux) = await ConnectAsync(ttl);
        string serverId = $"gs-alive-{Guid.NewGuid():N}"[..16];

        await using var svc = new RegistrationService(
            reg, Opts(serverId, "map_alive", ttl), () => [], NullLogger.Instance);
        using var cts = new CancellationTokenSource();
        await svc.StartAsync(cts.Token);

        await Task.Delay(8000);

        Assert.True(await mux.GetDatabase().KeyExistsAsync($"servers:id:{serverId}"),
            "the entry expired despite a running heartbeat");

        cts.Cancel();
    }

    [SkippableFact]
    public async Task WipedRegistry_IsRepairedByTheNextHeartbeat_WithNoIntervention()
    {
        _redis.SkipUnlessAvailable(nameof(WipedRegistry_IsRepairedByTheNextHeartbeat_WithNoIntervention));
        // THE regression test for G1. Redis loses everything; nobody touches the
        // server; the entry must come back on its own.
        var ttl = TimeSpan.FromSeconds(3);
        var (reg, mux) = await ConnectAsync(ttl);
        string serverId = $"gs-heal-{Guid.NewGuid():N}"[..16];
        var db = mux.GetDatabase();

        await using var svc = new RegistrationService(
            reg, Opts(serverId, "map_heal", ttl), () => ["present-user"], NullLogger.Instance);
        using var cts = new CancellationTokenSource();
        await svc.StartAsync(cts.Token);
        Assert.True(await db.KeyExistsAsync($"servers:id:{serverId}"));

        // Simulate the wipe: the key and its index are gone, exactly as after a
        // FLUSHALL or a failover onto an empty replica.
        await db.KeyDeleteAsync($"servers:id:{serverId}");
        await db.KeyDeleteAsync($"servers:admitted:{GameId.DefaultGameId}:{serverId}");
        await db.KeyDeleteAsync("servers:map:map_heal");
        Assert.False(await db.KeyExistsAsync($"servers:id:{serverId}"));

        // One heartbeat interval is ttl/3 = 1s; allow a generous margin.
        //
        // Stopwatch, not DateTime.UtcNow: this host's CLOCK_REALTIME runs 10-17% fast and
        // has been observed stepping backwards (#153, #175), so a wall-clock deadline is
        // not the budget it claims to be — a forward step can end a "15s" wait early and
        // fail an assertion about the product for a reason that has nothing to do with it.
        var elapsed = System.Diagnostics.Stopwatch.StartNew();
        while (elapsed.Elapsed < TimeSpan.FromSeconds(15)
               && !await db.KeyExistsAsync($"servers:id:{serverId}"))
        {
            await Task.Delay(200);
        }

        Assert.True(await db.KeyExistsAsync($"servers:id:{serverId}"),
            "the registry entry never came back — a Redis wipe would still need a human");
        // The map index must be rebuilt too, otherwise the gateway's FindByMapID
        // finds nothing even though the hash exists.
        // ADR-25: the REPAIRED entry must carry the identity key, not just the address.
        // A repair that rebuilt the hash without it would leave a server every
        // identity-requiring client refuses, for as long as the pod lives, with the
        // gateway reporting a perfectly healthy registration.
        Assert.Equal(TestIdentityKey,
            (await db.HashGetAsync($"servers:id:{serverId}", "identity_key")).ToString());
        // The repaired entry keeps its Shared.GameLogic provenance too: BuildInfo rebuilds it
        // from the options on every registration, not only the first one.
        Assert.Equal(global::Shared.GameLogic.SglIdentity.Id,
            (await db.HashGetAsync($"servers:id:{serverId}", "sgl_id")).ToString());
        Assert.True(await db.SetContainsAsync("servers:map:map_heal", serverId),
            "the map index was not rebuilt, so the gateway still cannot find this server");
        var repaired = System.Diagnostics.Stopwatch.StartNew();
        while (repaired.Elapsed < TimeSpan.FromSeconds(5)
               && !await db.SetContainsAsync($"servers:admitted:{GameId.DefaultGameId}:{serverId}", "present-user"))
            await Task.Delay(20);
        Assert.Equal("1", (await db.HashGetAsync($"servers:id:{serverId}", "player_count")).ToString());
        Assert.True(await db.SetContainsAsync($"servers:admitted:{GameId.DefaultGameId}:{serverId}", "present-user"));

        cts.Cancel();
    }

    [SkippableFact]
    public async Task RedisOutage_DoesNotKillTheService_AndItReRegistersOnReconnect()
    {
        _redis.SkipUnlessAvailable(nameof(RedisOutage_DoesNotKillTheService_AndItReRegistersOnReconnect));
        // A dedicated container, because this one gets stopped and started and must
        // not disturb the other tests in the collection.
        // SkipUnlessAvailable above already proved a docker daemon answers here, so a
        // dedicated container failing to start now is an infrastructure failure and must
        // not be laundered into a skip that reports green over unrun coverage (#175).
        // StartAsync, not TryStartAsync: the latter returns only the container and throws the
        // reason away, so this assertion used to fail with nothing but "could not be started".
        // It did exactly that during the #214 work — one run in ten — and the run could not
        // say whether the cause was the vsock transient this fixture now retries, a genuine
        // container fault, or something else. A reason that was computed and discarded is the
        // same defect as no reason at all.
        var started = await EphemeralRedis.StartAsync();
        await using var redis = started.Container;
        Assert.True(redis is not null,
            "docker is available but a dedicated redis container could not be started — " +
            $"an infrastructure failure, not a missing dependency. Cause: {started.Failure}");

        var ttl = TimeSpan.FromSeconds(3);
        var mux = await ConnectionMultiplexer.ConnectAsync(
            RedisServerRegistry.BuildOptions(redis!.Addr, null));
        var reg = new RedisServerRegistry(mux, ttl, NullLogger.Instance);
        string serverId = $"gs-outage-{Guid.NewGuid():N}"[..16];

        await using var svc = new RegistrationService(
            reg, Opts(serverId, "map_outage", ttl), () => [], NullLogger.Instance);
        using var cts = new CancellationTokenSource();
        await svc.StartAsync(cts.Token);
        Assert.True(await mux.GetDatabase().KeyExistsAsync($"servers:id:{serverId}"));

        // Redis goes away. The service must survive it — no crash, no unobserved
        // exception — and keep trying.
        redis.Stop();
        await Task.Delay(3000);

        // Redis comes back empty (no volume), which is the real disaster shape.
        redis.Start();

        // Stopwatch, not DateTime.UtcNow — same reason as above (#153, #175).
        var elapsed = System.Diagnostics.Stopwatch.StartNew();
        bool back = false;
        while (elapsed.Elapsed < TimeSpan.FromSeconds(45) && !back)
        {
            try { back = await mux.GetDatabase().KeyExistsAsync($"servers:id:{serverId}"); }
            catch { /* still reconnecting */ }
            if (!back) await Task.Delay(300);
        }

        Assert.True(back,
            "the server never re-registered after Redis came back — the outage would still need a human");

        cts.Cancel();
        await mux.CloseAsync();
        mux.Dispose();
    }

    [SkippableFact]
    public async Task PlayerCount_IsPublishedWhenItChanges()
    {
        _redis.SkipUnlessAvailable(nameof(PlayerCount_IsPublishedWhenItChanges));
        var ttl = TimeSpan.FromSeconds(10);
        var (reg, mux) = await ConnectAsync(ttl);
        string serverId = $"gs-count-{Guid.NewGuid():N}"[..16];
        var db = mux.GetDatabase();

        IReadOnlyCollection<string> players = [];
        await using var svc = new RegistrationService(
            reg, Opts(serverId, "map_count", ttl), () => Volatile.Read(ref players), NullLogger.Instance);
        using var cts = new CancellationTokenSource();
        await svc.StartAsync(cts.Token);

        Assert.Equal("0", (await db.HashGetAsync($"servers:id:{serverId}", "player_count")).ToString());

        Volatile.Write(ref players, ["alice", "bob", "carol"]);
        svc.NotifyPlayerCountChanged();
        await WaitForAdmissionsAsync(db, serverId, ["alice", "bob", "carol"]);
        Assert.Equal("3", (await db.HashGetAsync($"servers:id:{serverId}", "player_count")).ToString());

        Volatile.Write(ref players, ["carol"]);
        svc.NotifyPlayerCountChanged();
        await WaitForAdmissionsAsync(db, serverId, ["carol"]);
        Assert.Equal("1", (await db.HashGetAsync($"servers:id:{serverId}", "player_count")).ToString());

        // An equal count can hide a leave followed by a join; membership still changes.
        Volatile.Write(ref players, ["dave"]);
        svc.NotifyPlayerCountChanged();
        await WaitForAdmissionsAsync(db, serverId, ["dave"]);

        cts.Cancel();
    }

    [SkippableFact]
    public async Task Deregister_RemovesTheEntryImmediately()
    {
        _redis.SkipUnlessAvailable(nameof(Deregister_RemovesTheEntryImmediately));
        var ttl = TimeSpan.FromSeconds(30);
        var (reg, mux) = await ConnectAsync(ttl);
        string serverId = $"gs-stop-{Guid.NewGuid():N}"[..16];
        var db = mux.GetDatabase();

        await using var svc = new RegistrationService(
            reg, Opts(serverId, "map_stop", ttl), () => [], NullLogger.Instance);
        using var cts = new CancellationTokenSource();
        await svc.StartAsync(cts.Token);
        Assert.True(await db.KeyExistsAsync($"servers:id:{serverId}"));

        await svc.DeregisterAsync();

        // Gone now, not in 30 seconds: a shutting-down server must stop attracting
        // joins immediately rather than black-holing them for a whole TTL.
        Assert.False(await db.KeyExistsAsync($"servers:id:{serverId}"));

        cts.Cancel();
    }

    private static async Task WaitForAdmissionsAsync(IDatabase db, string serverId, string[] expected)
    {
        var elapsed = System.Diagnostics.Stopwatch.StartNew();
        string key = $"servers:admitted:{GameId.DefaultGameId}:{serverId}";
        while (elapsed.Elapsed < TimeSpan.FromSeconds(5))
        {
            var actual = (await db.SetMembersAsync(key)).Select(value => value.ToString()).Order().ToArray();
            if (actual.SequenceEqual(expected.Order())) return;
            await Task.Delay(20);
        }
        Assert.Equal(expected.Order(), (await db.SetMembersAsync(key)).Select(value => value.ToString()).Order());
    }

    [SkippableFact]
    public async Task Heartbeat_RepublishesAdmissionsEvenWhenMembershipAndCountAreUnchanged()
    {
        _redis.SkipUnlessAvailable(nameof(Heartbeat_RepublishesAdmissionsEvenWhenMembershipAndCountAreUnchanged));
        var ttl = TimeSpan.FromSeconds(10);
        var (reg, mux) = await ConnectAsync(ttl);
        using var connection = mux;
        using var cts = new CancellationTokenSource();
        string serverId = $"gs-admissions-{Guid.NewGuid():N}";
        await using var svc = new RegistrationService(reg, Opts(serverId, "map_admissions", ttl),
            () => ["alice", "bob"], NullLogger.Instance, TimeSpan.FromMilliseconds(50));
        try
        {
            await svc.StartAsync(cts.Token);
            var db = mux.GetDatabase();
            string admittedKey = $"servers:admitted:{GameId.DefaultGameId}:{serverId}";
            Assert.Equal(2, await db.SetLengthAsync(admittedKey));
            // Model an expired/lost admitted set while the hash survives. An unchanged
            // membership must be republished by the next heartbeat without notification.
            await db.KeyDeleteAsync(admittedKey);
            await WaitForAdmissionsAsync(db, serverId, ["alice", "bob"]);
            Assert.Equal("2", (await db.HashGetAsync($"servers:id:{serverId}", "player_count")).ToString());
            Assert.InRange((await db.KeyTimeToLiveAsync(admittedKey))!.Value.TotalSeconds, 5, 10);
        }
        finally { cts.Cancel(); }
    }
}

/// <summary>Ownership and retry behavior without Redis or Docker.</summary>
public class RegistrationServiceUnitTests
{
    private static RegistrationOptions Options => new()
    {
        ServerId = "foo-server", MapId = "map_01", PublicAddr = "localhost:9200",
    };

    [Theory]
    [InlineData(null, GameId.DefaultGameId)]
    [InlineData("", GameId.DefaultGameId)]
    [InlineData("foo", "foo")]
    public async Task BuildInfo_CarriesConfiguredGameOrDefault(string? gameId, string expected)
    {
        var registry = new MemoryRegistry();
        var options = gameId == null ? Options : Options with { GameId = gameId };
        using var cts = new CancellationTokenSource();
        await using var service = new RegistrationService(registry, options,
            () => ["a", "b", "c", "d", "e", "f", "g"],
            NullLogger.Instance, TimeSpan.FromDays(1));
        try
        {
            await service.StartAsync(cts.Token);
            Assert.Equal(expected, registry.LastInfo!.GameId);
            Assert.Equal(7, registry.LastInfo.PlayerCount);
            Assert.Equal(1, service.RegisterCount);
        }
        finally { cts.Cancel(); }
    }

    // The composition root never names the SGL identity: the options default to the one
    // compiled into this binary, so every registration publishes it without Program.cs.
    [Fact]
    public async Task BuildInfo_DefaultsTheSglIdentityToTheCompiledOne()
    {
        var registry = new MemoryRegistry();
        using var cts = new CancellationTokenSource();
        await using var service = new RegistrationService(registry, Options, () => [],
            NullLogger.Instance, TimeSpan.FromDays(1));
        try
        {
            await service.StartAsync(cts.Token);
            Assert.Equal(global::Shared.GameLogic.SglIdentity.Id, registry.LastInfo!.SglId);
            Assert.Equal(global::Shared.GameLogic.SglIdentity.Version, registry.LastInfo.SglVersion);
            Assert.Equal(global::GameServer.Content.EngineContract.Version, registry.LastInfo.EngineContract);
            Assert.StartsWith("sgl1-sha256:", registry.LastInfo.SglId);
        }
        finally { cts.Cancel(); }
    }

    [Fact]
    public async Task BuildInfo_CarriesAnExplicitSglIdentity()
    {
        var registry = new MemoryRegistry();
        using var cts = new CancellationTokenSource();
        await using var service = new RegistrationService(registry,
            Options with { SglId = "sgl1-sha256:" + new string('a', 64), SglVersion = "9.9.9", EngineContract = "9.1" },
            () => [], NullLogger.Instance, TimeSpan.FromDays(1));
        try
        {
            await service.StartAsync(cts.Token);
            Assert.Equal("sgl1-sha256:" + new string('a', 64), registry.LastInfo!.SglId);
            Assert.Equal("9.9.9", registry.LastInfo.SglVersion);
            Assert.Equal("9.1", registry.LastInfo.EngineContract);
        }
        finally { cts.Cancel(); }
    }

    [Fact]
    public async Task Mismatch_LeavesServiceUnregistered_LogsError_AndDoesNotEscapeStart()
    {
        var registry = new MemoryRegistry { Refuse = true };
        var logger = new RecordingLogger();
        using var cts = new CancellationTokenSource();
        await using var service = new RegistrationService(registry, Options with { GameId = "foo" },
            () => [], logger, TimeSpan.FromDays(1));
        try
        {
            await service.StartAsync(cts.Token);
            Assert.Equal(0, service.RegisterCount);
            Assert.Equal(1, service.RefusalCount);
            Assert.Null(registry.LastInfo);
            var error = Assert.Single(logger.Entries.Where(entry => entry.Level == LogLevel.Error));
            Assert.IsType<RegistryGameMismatchException>(error.Error);
            Assert.Contains("foo-server", error.Message);
            Assert.Contains("(foo)", error.Message);
            Assert.Contains("refusing to overwrite", error.Message);
        }
        finally { cts.Cancel(); }
    }

    [Fact]
    public async Task HeartbeatAndCountPublish_UseOnlyGameAwareOverloads()
    {
        var registry = new MemoryRegistry();
        IReadOnlyCollection<string> players = ["a", "b", "c"];
        using var cts = new CancellationTokenSource();
        await using var service = new RegistrationService(registry, Options with { GameId = "foo" },
            () => Volatile.Read(ref players), NullLogger.Instance, TimeSpan.FromMilliseconds(10));
        try
        {
            await service.StartAsync(cts.Token);
            var heartbeat = await registry.Heartbeat.Task.WaitAsync(TimeSpan.FromSeconds(5));
            var update = await registry.CountUpdate.Task.WaitAsync(TimeSpan.FromSeconds(5));
            Assert.Equal(("foo-server", "foo"), heartbeat);
            Assert.Equal(("foo-server", "foo", 3), update);
            Assert.Equal(0, registry.LegacyCalls);
        }
        finally { cts.Cancel(); }
    }

    [Fact]
    public async Task ForeignHeartbeat_RetriesRefusedRegistration_ThenRegistersWhenOwnershipClears()
    {
        var registry = new MemoryRegistry { Refuse = true };
        using var cts = new CancellationTokenSource();
        await using var service = new RegistrationService(registry, Options with { GameId = "foo" },
            () => [], NullLogger.Instance, TimeSpan.FromMilliseconds(10));
        try
        {
            await service.StartAsync(cts.Token);
            await registry.SecondRefusal.Task.WaitAsync(TimeSpan.FromSeconds(5));
            Assert.Equal(0, service.RegisterCount);
            Assert.True(service.RefusalCount >= 1);
            registry.Refuse = false;
            var info = await registry.Registered.Task.WaitAsync(TimeSpan.FromSeconds(5));
            Assert.Equal("foo", info.GameId);
            Assert.Equal(0, registry.LegacyCalls);
        }
        finally { cts.Cancel(); }
    }

    [Theory]
    [InlineData(null, GameId.DefaultGameId)]
    [InlineData("", GameId.DefaultGameId)]
    [InlineData("foo", "foo")]
    public async Task Deregister_UsesGameAwareOverloadWithConfiguredGame(string? gameId, string expected)
    {
        var registry = new MemoryRegistry();
        var options = gameId == null ? Options : Options with { GameId = gameId };
        await using var service = new RegistrationService(registry, options, () => [], NullLogger.Instance);

        await service.DeregisterAsync();

        Assert.Equal((options.ServerId, expected, options.MapId), registry.LastDeregister);
        Assert.Equal(0, registry.LegacyCalls);
    }

    [Fact]
    public async Task FailedPostRegistrationPublish_LogsPublicationFailureAndKeepsRegistrationSuccessful()
    {
        var registry = new MemoryRegistry { FailCountUpdate = true };
        var logger = new RecordingLogger();
        using var cts = new CancellationTokenSource();
        await using var service = new RegistrationService(registry, Options, () => ["present"],
            logger, TimeSpan.FromDays(1));
        try
        {
            await service.StartAsync(cts.Token);
            Assert.Equal(1, service.RegisterCount);
            Assert.Equal(1, registry.LastInfo!.PlayerCount);
            var failure = Assert.Single(logger.Entries, e => e.Error != null);
            Assert.Contains("admissions publish after registration failed", failure.Message);
            Assert.DoesNotContain(logger.Entries, e => e.Message.StartsWith("Registry registration failed")
                || e.Message.StartsWith("Initial registry registration failed"));
        }
        finally { cts.Cancel(); }
    }

    private sealed class MemoryRegistry : IServerRegistry
    {
        public volatile bool Refuse;
        public bool FailCountUpdate;
        public ServerInfo? LastInfo;
        public int LegacyCalls;
        public (string ServerId, string GameId, string MapId)? LastDeregister;
        private int _refusals;
        public TaskCompletionSource<(string, string)> Heartbeat { get; } =
            new(TaskCreationOptions.RunContinuationsAsynchronously);
        public TaskCompletionSource<(string, string, int)> CountUpdate { get; } =
            new(TaskCreationOptions.RunContinuationsAsynchronously);
        public TaskCompletionSource SecondRefusal { get; } = new(TaskCreationOptions.RunContinuationsAsynchronously);
        public TaskCompletionSource<ServerInfo> Registered { get; } = new(TaskCreationOptions.RunContinuationsAsynchronously);

        public Task RegisterAsync(ServerInfo info, RegistrationScope scope, CancellationToken ct)
        {
            if (Refuse)
            {
                if (Interlocked.Increment(ref _refusals) >= 2) SecondRefusal.TrySetResult();
                throw new RegistryGameMismatchException(info.ServerId, info.GameId);
            }
            LastInfo = info;
            Registered.TrySetResult(info);
            return Task.CompletedTask;
        }

        public Task<bool> HeartbeatAsync(string serverId, string gameId, CancellationToken ct)
        {
            Heartbeat.TrySetResult((serverId, gameId));
            return Task.FromResult(LastInfo != null);
        }

        public Task<bool> UpdatePlayerCountAsync(string serverId, string gameId, int count, CancellationToken ct)
        {
            if (FailCountUpdate) throw new InvalidOperationException("Publish unavailable");
            CountUpdate.TrySetResult((serverId, gameId, count));
            return Task.FromResult(LastInfo != null);
        }

        public Task<bool> HeartbeatAsync(string serverId, CancellationToken ct)
        {
            Interlocked.Increment(ref LegacyCalls);
            return Task.FromResult(true);
        }

        public Task<bool> UpdatePlayerCountAsync(string serverId, int count, CancellationToken ct)
        {
            Interlocked.Increment(ref LegacyCalls);
            return Task.FromResult(true);
        }

        public Task DeregisterAsync(string serverId, string gameId, string mapId, CancellationToken ct)
        {
            LastDeregister = (serverId, gameId, mapId);
            return Task.CompletedTask;
        }

        public Task DeregisterAsync(string serverId, string mapId, CancellationToken ct)
        {
            Interlocked.Increment(ref LegacyCalls);
            return Task.CompletedTask;
        }
        public ValueTask DisposeAsync() => ValueTask.CompletedTask;
    }

    private sealed class RecordingLogger : ILogger
    {
        public ConcurrentQueue<(LogLevel Level, string Message, Exception? Error)> Entries { get; } = new();
        public IDisposable? BeginScope<TState>(TState state) where TState : notnull => null;
        public bool IsEnabled(LogLevel logLevel) => true;
        public void Log<TState>(LogLevel logLevel, EventId eventId, TState state, Exception? exception,
            Func<TState, Exception?, string> formatter) =>
            Entries.Enqueue((logLevel, formatter(state, exception), exception));
    }
}
