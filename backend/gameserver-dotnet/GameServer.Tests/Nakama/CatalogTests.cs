using System.Net;
using System.Text.Json;
using GameServer.Content;
using GameServer.Nakama;
using Microsoft.Extensions.Logging;
using Microsoft.Extensions.Logging.Abstractions;

namespace GameServer.Tests.Nakama;

public sealed class CatalogTests
{
    [Fact]
    public async Task UnpublishedUsesSeedWithExactlyTenGoldAndNoExperienceReward()
    {
        var seed = Seed();
        var handler = new CatalogHandler(_ => Reply("{\"version\":0,\"published\":false}"));
        using var client = Client(handler);
        var snapshot = await CatalogLoader.LoadBootAsync(seed, client, NullLogger.Instance);
        Assert.Same(seed, snapshot);
        Assert.Equal(CatalogSource.Seed, snapshot.Source);
        var reward = Assert.Single(snapshot.Catalog.RewardTableFor("any_mob")!.Entries);
        Assert.Equal("gold", reward.ResourceId);
        Assert.Equal(10, reward.Delta);
        Assert.Null(snapshot.Catalog.LevelCurve);
        Assert.Equal("/v2/rpc/catalog_get", Assert.Single(handler.Requests).Path);
        Assert.Equal("?http_key=server-key", handler.Requests[0].Query);
        Assert.Equal("cuvara", handler.Requests[0].Payload.GetProperty("game_id").GetString());
    }

    [Fact]
    public async Task NakamaUnsetUsesSeed()
    {
        var seed = Seed();
        Assert.Same(seed, await CatalogLoader.LoadBootAsync(seed, null, NullLogger.Instance));
    }

    [Theory]
    [InlineData(false)]
    [InlineData(true)]
    public async Task UnreachableOrTimedOutNakamaUsesSeed(bool timeout)
    {
        var seed = Seed();
        var handler = new CatalogHandler(_ => timeout
            ? throw new TaskCanceledException("timeout") : throw new HttpRequestException("offline"));
        using var client = Client(handler);
        Assert.Same(seed, await CatalogLoader.LoadBootAsync(seed, client, NullLogger.Instance));
    }

    [Theory]
    [InlineData(HttpStatusCode.Unauthorized)]
    [InlineData(HttpStatusCode.Forbidden)]
    [InlineData(HttpStatusCode.BadRequest)]
    public async Task NonRetryableClientErrorsRefuseBoot(HttpStatusCode status)
    {
        using var client = Client(new CatalogHandler(_ => new HttpResponseMessage(status)));
        var error = await Assert.ThrowsAsync<ContentLoadException>(() =>
            CatalogLoader.LoadBootAsync(Seed(), client, NullLogger.Instance));
        Assert.Contains(((int)status).ToString(), error.Message);
        Assert.Contains("NAKAMA_HTTP_KEY", error.Message);
        Assert.DoesNotContain("server-key", error.Message);
    }

    [Theory]
    [InlineData(HttpStatusCode.RequestTimeout)]
    [InlineData(HttpStatusCode.TooManyRequests)]
    [InlineData(HttpStatusCode.ServiceUnavailable)]
    [InlineData(HttpStatusCode.NotFound)]
    [InlineData(HttpStatusCode.MethodNotAllowed)]
    public async Task RetryableHttpFailuresUseSeed(HttpStatusCode status)
    {
        var seed = Seed();
        using var client = Client(new CatalogHandler(_ => new HttpResponseMessage(status)));
        Assert.Same(seed, await CatalogLoader.LoadBootAsync(seed, client, NullLogger.Instance));
    }

    [Fact]
    public async Task MissingCatalogRpcWarnsAtBootAndPollingCanRecoverAfterDeployment()
    {
        var seed = Seed();
        int reads = 0;
        var logger = new RecordingLogger();
        var handler = new CatalogHandler(_ => ++reads <= 2
            ? new HttpResponseMessage(HttpStatusCode.NotFound) : Published(1, "deployed", "Deployed"));
        using var client = Client(handler);
        var live = new LiveCatalog(await CatalogLoader.LoadBootAsync(seed, client, logger));
        Assert.Same(seed, live.Current);
        Assert.Contains("HTTP 404", Assert.Single(logger.Warnings));
        await using var poller = new CatalogPoller(client, live, seed, logger, TimeSpan.Zero);
        await poller.PollOnceAsync();
        live.ApplyStaged();
        Assert.Same(seed, live.Current);
        await poller.PollOnceAsync();
        live.ApplyStaged();
        Assert.Equal(1, live.Current.Version);
        Assert.Equal(3, handler.Requests.Count);
    }

    [Theory]
    [InlineData(HttpStatusCode.Unauthorized)]
    [InlineData(HttpStatusCode.Forbidden)]
    [InlineData(HttpStatusCode.TooManyRequests)]
    public async Task ClientErrorDuringPollingIsLoggedAndKeepsLiveVersion(HttpStatusCode status)
    {
        var seed = Seed();
        var live = new LiveCatalog(seed);
        var logger = new RecordingLogger();
        using var client = Client(new CatalogHandler(_ => new HttpResponseMessage(status)));
        await using var poller = new CatalogPoller(client, live, seed, logger, TimeSpan.Zero);
        await poller.PollOnceAsync();
        Assert.Same(seed, live.Current);
        Assert.Contains(((int)status).ToString(), Assert.Single(logger.Errors));
    }

    [Fact]
    public async Task OlderPublishedVersionIsLoggedAsIgnoredNotStaged()
    {
        var seed = Seed();
        using var initial = Client(new CatalogHandler(_ => Published(4, "four", "Fourth")));
        var live = new LiveCatalog(await CatalogLoader.LoadBootAsync(seed, initial, NullLogger.Instance));
        var logger = new RecordingLogger();
        using var client = Client(new CatalogHandler(_ => Published(3, "three", "Third")));
        await using var poller = new CatalogPoller(client, live, seed, logger, TimeSpan.Zero);
        await poller.PollOnceAsync();
        live.ApplyStaged();
        Assert.Equal(4, live.Current.Version);
        Assert.Contains("ignored: not newer than live version 4", Assert.Single(logger.Infos));
        Assert.DoesNotContain(logger.Infos, line => line.Contains("validated and staged"));
    }

    [Fact]
    public async Task CallerCancellationDoesNotFallBackToSeed()
    {
        using var stop = new CancellationTokenSource();
        stop.Cancel();
        using var client = Client(new CatalogHandler(_ => throw new OperationCanceledException(stop.Token)));
        await Assert.ThrowsAnyAsync<OperationCanceledException>(() =>
            CatalogLoader.LoadBootAsync(Seed(), client, NullLogger.Instance, stop.Token));
    }

    [Fact]
    public async Task PublishedBootUsesParsedCatalogAndServerLoot()
    {
        using var client = Client(new CatalogHandler(_ => Published(4, "published-four", "Fourth")));
        var snapshot = await CatalogLoader.LoadBootAsync(Seed(), client, NullLogger.Instance);
        Assert.Equal(4, snapshot.Version);
        Assert.Equal("published-four", snapshot.CatalogHash);
        Assert.Equal(CatalogSource.Nakama, snapshot.Source);
        Assert.Equal("Fourth", Assert.Single(snapshot.Catalog.Currencies).Name.Get("en", "en"));
        Assert.Equal("mob", Assert.Single(snapshot.Loot.Tables).EntityType);
        using var document = JsonDocument.Parse(snapshot.ContentBytes);
        Assert.Equal(4, document.RootElement.GetProperty("catalog_version").GetInt64());
        Assert.False(document.RootElement.GetProperty("economy").TryGetProperty("loot_tables", out _));
    }

    [Theory]
    [InlineData("{\"version\":1,\"hash\":\"bad\",\"published\":true,\"catalog\":{}}")]
    [InlineData("{\"version\":1,\"hash\":\"bad\",\"published\":true,\"not_modified\":true}")]
    [InlineData("{\"version\":1,\"hash\":\"bad\",\"published\":true,\"catalog\":null}")]
    [InlineData("{}")]
    public async Task InvalidPublishedResponseRefusesBoot(string payload)
    {
        using var client = Client(new CatalogHandler(_ => Reply(payload)));
        await Assert.ThrowsAsync<ContentLoadException>(() =>
            CatalogLoader.LoadBootAsync(Seed(), client, NullLogger.Instance));
    }

    [Fact]
    public async Task NewVersionOnlyChangesLiveCatalogAndContentHashOnTick()
    {
        var seed = Seed();
        var live = new LiveCatalog(seed);
        using var client = Client(new CatalogHandler(_ => Published(1, "new-hash", "New")));
        var logger = new RecordingLogger();
        await using var poller = new CatalogPoller(client, live, seed, logger, TimeSpan.Zero);
        await poller.PollOnceAsync();
        Assert.Contains("Catalog version 1 validated and staged", Assert.Single(logger.Infos));
        Assert.Same(seed, live.Current);
        new CatalogSwapPhase(live).Tick(1);
        var snapshot = live.Current;
        Assert.Equal(1, snapshot.Version);
        Assert.NotEqual(seed.ContentHash, snapshot.ContentHash);
        Assert.Equal(ContentLoader.ComputeHash(snapshot.ContentBytes), snapshot.ContentHash);
    }

    [Fact]
    public async Task NotModifiedSendsIfHashAndStagesNothing()
    {
        var seed = Seed();
        var live = new LiveCatalog(seed);
        var handler = new CatalogHandler(_ => Reply("{\"version\":1,\"hash\":\"same\",\"published\":true,\"not_modified\":true}"));
        using var client = Client(handler);
        await using var poller = Poller(client, live, seed);
        await poller.PollOnceAsync();
        live.ApplyStaged();
        Assert.Same(seed, live.Current);
        Assert.Equal(seed.CatalogHash, Assert.Single(handler.Requests).Payload.GetProperty("if_hash").GetString());
    }

    [Fact]
    public async Task InvalidCatalogKeepsOldVersionAndSuppressesRevalidationUntilHashChanges()
    {
        var seed = Seed();
        var live = new LiveCatalog(seed);
        int reads = 0;
        var logger = new RecordingLogger();
        var handler = new CatalogHandler(_ => ++reads < 3
            ? Reply("{\"version\":1,\"hash\":\"invalid\",\"published\":true,\"catalog\":{}}")
            : Published(2, "fixed", "Fixed"));
        using var client = Client(handler);
        await using var poller = new CatalogPoller(client, live, seed, logger, TimeSpan.Zero);
        await poller.PollOnceAsync();
        live.ApplyStaged();
        Assert.Same(seed, live.Current);
        await poller.PollOnceAsync();
        Assert.Single(logger.Errors);
        Assert.Equal("invalid", handler.Requests[1].Payload.GetProperty("if_hash").GetString());
        await poller.PollOnceAsync();
        live.ApplyStaged();
        Assert.Equal(2, live.Current.Version);
    }

    [Fact]
    public async Task HttpFailureRetriesWithSameHashThenStagesRecoveredVersion()
    {
        var seed = Seed();
        var live = new LiveCatalog(seed);
        int reads = 0;
        var handler = new CatalogHandler(_ => ++reads == 1
            ? new HttpResponseMessage(HttpStatusCode.ServiceUnavailable) : Published(1, "recovered", "Recovered"));
        using var client = Client(handler);
        await using var poller = Poller(client, live, seed);
        await poller.PollOnceAsync();
        live.ApplyStaged();
        Assert.Same(seed, live.Current);
        await poller.PollOnceAsync();
        Assert.All(handler.Requests, r => Assert.Equal(seed.CatalogHash, r.Payload.GetProperty("if_hash").GetString()));
        live.ApplyStaged();
        Assert.Equal(1, live.Current.Version);
    }

    [Fact]
    public async Task TwoGamesOnOneStackReadAndPollSeparateCatalogs()
    {
        var seed = Seed();
        var firstHandler = new CatalogHandler(ForGame);
        var secondHandler = new CatalogHandler(ForGame);
        using var firstClient = Client(firstHandler);
        using var secondClient = Client(secondHandler, "foo");
        var first = new LiveCatalog(await CatalogLoader.LoadBootAsync(seed, firstClient, NullLogger.Instance));
        var second = new LiveCatalog(await CatalogLoader.LoadBootAsync(seed, secondClient, NullLogger.Instance));
        Assert.Equal("cuvara", Assert.Single(first.Current.Catalog.Currencies).Name.Get("en", "en"));
        Assert.Equal("foo", Assert.Single(second.Current.Catalog.Currencies).Name.Get("en", "en"));
        await using var firstPoller = Poller(firstClient, first, seed);
        await using var secondPoller = Poller(secondClient, second, seed);
        await firstPoller.PollOnceAsync();
        await secondPoller.PollOnceAsync();
        Assert.All(firstHandler.Requests, r => Assert.Equal("cuvara", r.Payload.GetProperty("game_id").GetString()));
        Assert.All(secondHandler.Requests, r => Assert.Equal("foo", r.Payload.GetProperty("game_id").GetString()));
        Assert.Equal("cuvara-hash", firstHandler.Requests[1].Payload.GetProperty("if_hash").GetString());
        Assert.Equal("foo-hash", secondHandler.Requests[1].Payload.GetProperty("if_hash").GetString());

        static HttpResponseMessage ForGame(JsonElement request)
        {
            string game = request.GetProperty("game_id").GetString()!;
            return Published(1, game + "-hash", game);
        }
    }

    [Fact]
    public async Task ZeroIntervalDisablesBackgroundRequests()
    {
        var seed = Seed();
        var handler = new CatalogHandler(_ => throw new InvalidOperationException("disabled"));
        using var client = Client(handler);
        await using (var poller = Poller(client, new LiveCatalog(seed), seed))
            poller.Start();
        Assert.Empty(handler.Requests);
    }

    private static CatalogSnapshot Seed() => CatalogSnapshotFactory.LoadSeed(
        ContentLoader.ResolveDefaultDirectory() ?? throw new DirectoryNotFoundException("backend/content missing"));
    private static NakamaClient Client(CatalogHandler handler, string? game = null) =>
        new("http://nakama.test:7350", "server-key", NullLogger.Instance, handler, game);
    private static CatalogPoller Poller(NakamaClient client, LiveCatalog live, CatalogSnapshot seed) =>
        new(client, live, seed, NullLogger.Instance, TimeSpan.Zero);

    private static HttpResponseMessage Published(long version, string hash, string name) => Reply($$$"""
        {"version":{{{version}}},"hash":"{{{hash}}}","published":true,"catalog":{
          "schema":"cuvara.economy-catalog/1","default_locale":"en",
          "currencies":[{"id":"gold","name":{"en":"{{{name}}}"},"holder":"account","kind":"soft","cap":0}],
          "items":[{"id":"pelt","name":{"en":"Pelt"},"slot":"none","rarity":"common","stack_max":1}],
          "reward_tables":[{"id":"default","mob_types":["*"],"entries":[{"resource_id":"gold","delta":10}]}],
          "loot_tables":[{"id":"mob_default","entity_type":"mob","despawn_ticks":3600,
            "entries":[{"item_id":"pelt","chance_permille":600,"min":1,"max":1}]}],
          "vendors":[],"offers":[],"bundles":[]}}
        """);

    private static HttpResponseMessage Reply(string payload) => new(HttpStatusCode.OK)
    {
        Content = new StringContent("{\"payload\":" + JsonSerializer.Serialize(payload) + "}")
    };

    private sealed class CatalogHandler(Func<JsonElement, HttpResponseMessage> respond) : HttpMessageHandler
    {
        public List<(string Path, string Query, JsonElement Payload)> Requests { get; } = new();
        protected override async Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken ct)
        {
            string wrapped = await request.Content!.ReadAsStringAsync(ct);
            using var payload = JsonDocument.Parse(JsonSerializer.Deserialize<string>(wrapped)!);
            var captured = payload.RootElement.Clone();
            Requests.Add((request.RequestUri!.AbsolutePath, request.RequestUri.Query, captured));
            return respond(captured);
        }
    }

    private sealed class RecordingLogger : ILogger
    {
        public List<string> Errors { get; } = new();
        public List<string> Infos { get; } = new();
        public List<string> Warnings { get; } = new();
        public IDisposable? BeginScope<TState>(TState state) where TState : notnull => null;
        public bool IsEnabled(LogLevel logLevel) => true;
        public void Log<TState>(LogLevel logLevel, EventId eventId, TState state, Exception? exception,
            Func<TState, Exception?, string> formatter)
        {
            if (logLevel == LogLevel.Error) Errors.Add(formatter(state, exception));
            if (logLevel == LogLevel.Information) Infos.Add(formatter(state, exception));
            if (logLevel == LogLevel.Warning) Warnings.Add(formatter(state, exception));
        }
    }
}
