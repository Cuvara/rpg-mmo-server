using System.Text;
using System.Text.Json;
using GameServer.Content;
using GameServer.Input;
using GameServer.Net;
using GameServer.Server;
using GameServer.World;
using Microsoft.Extensions.Logging.Abstractions;
using Shared.GameLogic.Components;
using Shared.GameLogic.Content;

namespace GameServer.Tests.Content;

public sealed class CatalogSnapshotTests
{
    [Fact]
    public void RepositorySeedReproducesTenGoldPerKillAndNoExperienceOrLevelChange()
    {
        var seed = Seed();
        Assert.Equal(0, seed.Version);
        Assert.Equal(CatalogSource.Seed, seed.Source);
        Assert.Equal(64, seed.CatalogHash.Length);
        Assert.Null(seed.Catalog.LevelCurve);
        Assert.True(seed.Catalog.TryGetCurrency("gold", out var gold));
        Assert.Equal(CurrencyHolder.Account, gold!.Holder);
        Assert.Equal(CurrencyKind.Soft, gold.Kind);
        Assert.True(gold.HudVisible);
        Assert.Equal(0, gold.Cap);
        Assert.True(seed.Catalog.TryGetCurrency("experience", out var experience));
        Assert.Equal(CurrencyHolder.Character, experience!.Holder);
        Assert.Equal(CurrencyKind.Progression, experience.Kind);
        Assert.True(experience.HudVisible);
        Assert.Equal(0, experience.Cap);
        var table = seed.Catalog.RewardTableFor("any_mob");
        Assert.NotNull(table);
        Assert.Equal("default", table!.Id);
        Assert.Equal("*", Assert.Single(table.MobTypes));
        var entry = Assert.Single(table.Entries);
        Assert.Equal("gold", entry.ResourceId);
        Assert.Equal(10, entry.Delta);
        Assert.DoesNotContain(table.Entries, e => e.ResourceId == "experience");
        using var document = JsonDocument.Parse(File.ReadAllBytes(Path.Combine(ContentDirectory(), "economy.json")));
        Assert.False(document.RootElement.TryGetProperty("items", out _));
        Assert.False(document.RootElement.TryGetProperty("loot_tables", out _));
        Assert.False(document.RootElement.TryGetProperty("level_curve", out _));
    }

    [Fact]
    public void SeedComposesItemsAndLootWithoutChangingExistingClientValues()
    {
        var repository = ContentLoader.Load(ContentDirectory());
        var seed = Seed();
        using var original = JsonDocument.Parse(repository.CanonicalBytes);
        using var served = JsonDocument.Parse(seed.ContentBytes);
        foreach (var key in new[] { "items", "abilities", "stats", "statuses" })
        {
            if (original.RootElement.TryGetProperty(key, out var value))
                Assert.Equal(value.GetRawText(), served.RootElement.GetProperty(key).GetRawText());
        }
        Assert.Equal(repository.Database.ItemCount, seed.Catalog.Items.Count);
        foreach (var item in repository.Database.Items)
        {
            Assert.True(seed.Catalog.TryGetItem(item.Id, out var actual));
            Assert.Equal(item.Name, actual!.LocalizedName.Get("en", "en"));
            Assert.Equal(item.Attack, actual.Attack);
            Assert.Equal(item.StackMax, actual.StackMax);
        }
        Assert.Equal(repository.Loot.Count, seed.Loot.Count);
        Assert.Equal(repository.Loot.Count, seed.Catalog.LootTables.Count);
        Assert.Equal(seed.ContentHash, seed.Content.Hash);
        Assert.Equal(0, served.RootElement.GetProperty("catalog_version").GetInt64());
    }

    [Fact]
    public void StageOnlyBecomesLiveAtTheSwapPhaseAndRaisesChangedOnThatThread()
    {
        var seed = Seed();
        var live = new LiveCatalog(seed);
        var next = Published(seed, 1);
        int notifications = 0;
        int tickThread = Environment.CurrentManagedThreadId;
        live.Changed += (previous, current) =>
        {
            Assert.Same(seed, previous);
            Assert.Same(next, current);
            Assert.Same(next, live.Current);
            Assert.Equal(tickThread, Environment.CurrentManagedThreadId);
            notifications++;
        };
        live.Stage(next);
        Assert.Same(seed, live.Current);
        Assert.Equal(0, notifications);
        new CatalogSwapPhase(live).Tick(1);
        Assert.Same(next, live.Current);
        Assert.Equal(1, notifications);
        live.ApplyStaged();
        Assert.Equal(1, notifications);
    }

    [Fact]
    public void RealTickSwapsAfterCriticalAttackAndBeforeScheduledPhase()
    {
        var seed = Seed();
        var live = new LiveCatalog(seed);
        var next = Published(seed, 1);
        using var world = new EcsWorld();
        world.AddEntity(TestHelpers.CreateMob("m1", x: 1, y: 0, hp: 1000000, def: 0));
        world.AddEntity(TestHelpers.CreatePlayer("p1", x: 0, y: 0, atk: 1));
        CatalogSnapshot? duringAttack = null;
        var handler = new InputHandler(world, NullLogger.Instance, null, 60, MapBounds.Default,
            onAttackAccepted: (_, _) => duringAttack = live.Current);
        var phase = new ObservingPhase(live);
        var loop = new TickLoop(world, handler, new ConnectionManager(), 60,
            GameConstants.DefaultAoiRadius, NullLogger.Instance, simulationPhase: phase);
        Assert.True(live.Stage(next));
        world.PushInput("p1", new InputData(tick: 1, moveX: 0, moveY: 0, attackTargetId: "m1"));
        loop.TickOnce();
        Assert.Same(seed, duringAttack);
        Assert.Same(seed, phase.Before);
        Assert.Same(next, phase.After);
        Assert.Same(next, live.Current);
    }

    private sealed class ObservingPhase(LiveCatalog live) : ISimulationPhase
    {
        public CatalogSnapshot? Before { get; private set; }
        public CatalogSnapshot? After { get; private set; }
        public void Tick(ulong currentTick)
        {
            Before = live.Current;
            new CatalogSwapPhase(live).Tick(currentTick);
            After = live.Current;
        }
    }

    [Fact]
    public void NonPrimitiveEffectParametersAreRetainedAsRawJson()
    {
        string json = RichCatalog.Replace("\"text\":\"value\"", "\"text\":\"value\",\"object\":{\"a\":[1,null]},\"array\":[true,2],\"nothing\":null");
        var snapshot = CatalogSnapshotFactory.FromPublished(1, "complex", Bytes(json), Seed());
        var parameters = Assert.Single(snapshot.Catalog.Items).UseEffect!.Params;
        Assert.Equal("{\"a\":[1,null]}", parameters["object"]);
        Assert.Equal("[true,2]", parameters["array"]);
        Assert.Equal("null", parameters["nothing"]);
        using var served = JsonDocument.Parse(snapshot.ContentBytes);
        var roundTrip = CatalogJson.Parse(Bytes(served.RootElement.GetProperty("economy").GetRawText()));
        Assert.Equal(parameters["object"], Assert.Single(roundTrip.Items).UseEffect!.Params["object"]);
    }

    [Fact]
    public void NewestStagedVersionWinsAndOldOrEqualVersionsDoNothing()
    {
        var seed = Seed();
        var first = Published(seed, 1);
        var second = Published(seed, 2);
        var live = new LiveCatalog(seed);
        int notifications = 0;
        live.Changed += (_, _) => notifications++;
        Assert.True(live.Stage(second));
        Assert.False(live.Stage(first));
        live.ApplyStaged();
        Assert.Same(second, live.Current);
        Assert.False(live.Stage(seed));
        Assert.False(live.Stage(first));
        Assert.False(live.Stage(second));
        live.ApplyStaged();
        Assert.Same(second, live.Current);
        Assert.Equal(1, notifications);
    }

    [Fact]
    public async Task ConcurrentReadersAlwaysCaptureMatchingVersionCatalogAndDocument()
    {
        var seed = Seed();
        var versions = Enumerable.Range(1, 64).Select(v => Published(seed, v)).ToArray();
        var live = new LiveCatalog(versions[0]);
        using var start = new Barrier(5);
        int finished = 0;
        var readers = Enumerable.Range(0, 4).Select(_ => Task.Run(() =>
        {
            start.SignalAndWait();
            do
            {
                var snapshot = live.Current;
                Assert.Equal($"Catalog {snapshot.Version}", Assert.Single(snapshot.Catalog.Currencies).Name.Get("en", "en"));
                using var document = JsonDocument.Parse(snapshot.ContentBytes);
                Assert.Equal(snapshot.Version, document.RootElement.GetProperty("catalog_version").GetInt64());
                Assert.Equal(snapshot.ContentHash, ContentLoader.ComputeHash(snapshot.ContentBytes));
            } while (Volatile.Read(ref finished) == 0);
        })).ToArray();
        start.SignalAndWait();
        foreach (var snapshot in versions)
        {
            live.Stage(snapshot);
            live.ApplyStaged();
            Thread.Yield();
        }
        Volatile.Write(ref finished, 1);
        await Task.WhenAll(readers);
        Assert.Equal(64, live.Current.Version);
    }

    [Fact]
    public async Task ConcurrentStagersKeepTheLargestVersion()
    {
        var seed = Seed();
        var versions = Enumerable.Range(1, 32).Select(v => Published(seed, v)).ToArray();
        var live = new LiveCatalog(seed);
        await Task.WhenAll(versions.Reverse().Select(snapshot => Task.Run(() => live.Stage(snapshot))));
        live.ApplyStaged();
        Assert.Same(versions[^1], live.Current);
    }

    [Fact]
    public void InvalidPublishedCatalogIsRejectedAndOldSnapshotStaysLive()
    {
        var seed = Seed();
        var live = new LiveCatalog(seed);
        string invalid = PublishedJson(1).Replace("\"cap\":0", "\"cap\":-1")
            .Replace("\"en\":\"Catalog 1\"", "\"vi\":\"Catalog 1\"")
            .Replace("\"resource_id\":\"gold\"", "\"resource_id\":\"missing\"");
        var error = Assert.Throws<ContentLoadException>(() =>
            live.Stage(CatalogSnapshotFactory.FromPublished(1, "invalid", Bytes(invalid), seed)));
        Assert.Contains("invalid_cap", error.Message);
        Assert.Contains("missing_default_locale", error.Message);
        Assert.Contains("unresolved_reference", error.Message);
        live.ApplyStaged();
        Assert.Same(seed, live.Current);
    }

    [Fact]
    public void VersionAloneChangesServedContentHash()
    {
        var seed = Seed();
        byte[] sameCatalog = Bytes(PublishedJson(1));
        var first = CatalogSnapshotFactory.FromPublished(1, "same-catalog", sameCatalog, seed);
        var second = CatalogSnapshotFactory.FromPublished(2, "same-catalog", sameCatalog, seed);
        Assert.Equal(first.CatalogHash, second.CatalogHash);
        Assert.NotEqual(first.ContentHash, second.ContentHash);
        Assert.Equal(ContentLoader.ComputeHash(second.ContentBytes), second.ContentHash);
    }

    [Fact]
    public void LootTablesAreNeverServedForSeedOrPublishedCatalogs()
    {
        var seed = Seed();
        var published = CatalogSnapshotFactory.FromPublished(1, "published", Bytes(RichCatalog), seed);
        foreach (var snapshot in new[] { seed, published })
        {
            Assert.NotEmpty(snapshot.Catalog.LootTables);
            Assert.True(snapshot.Loot.Count > 0);
            using var document = JsonDocument.Parse(snapshot.ContentBytes);
            Assert.False(document.RootElement.TryGetProperty("loot", out _));
            Assert.False(document.RootElement.TryGetProperty("loot_tables", out _));
            Assert.False(document.RootElement.GetProperty("economy").TryGetProperty("loot_tables", out _));
        }
    }

    [Fact]
    public void LocalizedAssetsVisualKeysAndAllCatalogKindsSurviveParsingAndServing()
    {
        var published = CatalogSnapshotFactory.FromPublished(1, "published", Bytes(RichCatalog), Seed());
        var item = Assert.Single(published.Catalog.Items);
        Assert.Equal("Pelt", item.Name);
        Assert.Equal("Da", item.LocalizedName.Get("vi", "en"));
        Assert.Equal("Pelt", item.LocalizedName.Get("fr", "en"));
        Assert.Equal("A pelt", item.Description!.Get("fr", "en"));
        Assert.Equal("drops/wolf_pelt", item.VisualKey);
        Assert.Equal("https://assets.example/pelt.png", item.Icon!.Url);
        Assert.Equal(new string('a', 64), item.Icon.Sha256);
        Assert.Equal(1, item.Icon.Width);
        Assert.Equal(1, item.Icon.Height);
        Assert.Equal("gold", Assert.Single(item.SellValue).ResourceId);
        Assert.Equal(ItemUseEffectType.GrantChangeset, item.UseEffect!.Type);
        Assert.Equal(10L, Assert.Single(item.UseEffect.Entries!).Delta);
        Assert.IsType<long>(item.UseEffect.Params["integer"]);
        Assert.IsType<double>(item.UseEffect.Params["fraction"]);
        Assert.Equal(true, item.UseEffect.Params["flag"]);
        Assert.Equal("value", item.UseEffect.Params["text"]);
        Assert.Equal("offer", Assert.Single(Assert.Single(published.Catalog.Vendors).OfferIds));
        Assert.Equal("offer", Assert.Single(published.Catalog.Offers).Id);
        Assert.Equal("product", Assert.Single(published.Catalog.Bundles).Products["fake"]);
        using var served = JsonDocument.Parse(published.ContentBytes);
        // The sanitized public catalog remains readable by the same source-generated parser.
        var roundTrip = CatalogJson.Parse(Bytes(served.RootElement.GetProperty("economy").GetRawText()));
        Assert.Equal(item.Icon.Sha256, Assert.Single(roundTrip.Items).Icon!.Sha256);
        Assert.Equal(item.VisualKey, Assert.Single(roundTrip.Items).VisualKey);
        Assert.Equal("Pelt", served.RootElement.GetProperty("items")[0].GetProperty("name").GetString());
    }

    [Theory]
    [InlineData("\"holder\":\"account\"", "\"holder\":\"other\"", "invalid_holder")]
    [InlineData("\"kind\":\"soft\"", "\"kind\":\"other\"", "invalid_kind")]
    [InlineData("\"slot\":\"none\"", "\"slot\":\"3\"", "invalid_slot")]
    [InlineData("\"rarity\":\"common\"", "\"rarity\":\"mythic\"", "invalid_rarity")]
    [InlineData("\"type\":\"grant_changeset\"", "\"type\":\"unknown\"", "invalid_use_effect")]
    public void UnknownAndNumericEnumSpellingsAreRejected(string original, string replacement, string reason)
    {
        var error = Assert.Throws<ContentLoadException>(() => CatalogJson.Parse(Bytes(RichCatalog.Replace(original, replacement))));
        Assert.Contains(reason, error.Message);
    }

    [Theory]
    [InlineData("null")]
    [InlineData("{}")]
    [InlineData("true")]
    public void GrantChangesetRequiresAnEntriesArray(string value)
    {
        string json = RichCatalog.Replace("\"entries\":[{\"resource_id\":\"gold\",\"delta\":10}],\"integer\"",
            "\"entries\":" + value + ",\"integer\"");
        var error = Assert.Throws<ContentLoadException>(() => CatalogJson.Parse(Bytes(json)));
        Assert.Contains("invalid_use_effect: params.entries must be an array", error.Message);
    }

    [Fact]
    public void SnapshotBytesAndLootCollectionsCannotBeMutatedByCallers()
    {
        byte[] input = Bytes(RichCatalog);
        var snapshot = CatalogSnapshotFactory.FromPublished(1, "published", input, Seed());
        string expected = Encoding.UTF8.GetString(snapshot.ContentBytes);
        Array.Fill(input, (byte)' ');
        byte[] output = snapshot.ContentBytes;
        Array.Fill(output, (byte)' ');
        Assert.Equal(expected, Encoding.UTF8.GetString(snapshot.ContentBytes));
        var tables = Assert.IsAssignableFrom<IList<LootTable>>(snapshot.Loot.Tables);
        Assert.Throws<NotSupportedException>(() => tables[0] = tables[0]);
        var entries = Assert.IsAssignableFrom<IList<LootEntry>>(tables[0].Entries);
        Assert.Throws<NotSupportedException>(() => entries[0] = entries[0]);
    }

    private static string ContentDirectory() => ContentLoader.ResolveDefaultDirectory()
        ?? throw new DirectoryNotFoundException("Could not find backend/content from the test binary.");
    private static CatalogSnapshot Seed() => CatalogSnapshotFactory.LoadSeed(ContentDirectory());
    private static byte[] Bytes(string json) => Encoding.UTF8.GetBytes(json);
    private static CatalogSnapshot Published(CatalogSnapshot seed, long version) =>
        CatalogSnapshotFactory.FromPublished(version, $"catalog-{version}", Bytes(PublishedJson(version)), seed);

    private static string PublishedJson(long version) => $$"""
        {"schema":"cuvara.economy-catalog/1","default_locale":"en",
         "currencies":[{"id":"gold","name":{"en":"Catalog {{version}}"},"holder":"account","kind":"soft","cap":0}],
         "items":[],"reward_tables":[{"id":"default","mob_types":["*"],"entries":[{"resource_id":"gold","delta":10}]}],
         "loot_tables":[],"vendors":[],"offers":[],"bundles":[]}
        """;

    private const string RichCatalog = """
        {"schema":"cuvara.economy-catalog/1","default_locale":"en",
         "currencies":[{"id":"gold","name":{"en":"Gold"},"holder":"account","kind":"soft","cap":0}],
         "items":[{"id":"wolf_pelt","name":{"en":"Pelt","vi":"Da"},"description":{"en":"A pelt"},
           "slot":"none","rarity":"common","stack_max":1,"sell_value":[{"resource_id":"gold","delta":10}],
           "icon":{"url":"https://assets.example/pelt.png","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","width":1,"height":1},
           "visual_key":"drops/wolf_pelt","use_effect":{"type":"grant_changeset","params":{
             "entries":[{"resource_id":"gold","delta":10}],"integer":1,"fraction":0.5,"flag":true,"text":"value"}}}],
         "reward_tables":[{"id":"default","mob_types":["*"],"entries":[{"resource_id":"gold","delta":10}]}],
         "loot_tables":[{"id":"mob_default","entity_type":"mob","despawn_ticks":3600,
           "entries":[{"item_id":"wolf_pelt","chance_permille":600,"min":1,"max":1}]}],
         "vendors":[{"id":"vendor","name":{"en":"Vendor"},"offer_ids":["offer"]}],
         "offers":[{"id":"offer","name":{"en":"Offer"},"cost":[{"resource_id":"gold","delta":10}],
           "give":[{"resource_id":"wolf_pelt","delta":1}],"level_requirement":0}],
         "bundles":[{"id":"bundle","name":{"en":"Bundle"},"products":{"fake":"product"},
           "give":[{"resource_id":"wolf_pelt","delta":1}]}]}
        """;
}
