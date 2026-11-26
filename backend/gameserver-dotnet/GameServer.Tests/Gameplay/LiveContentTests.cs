using System.Text;
using GameServer.Content;
using GameServer.Tests.CoreV3;

namespace GameServer.Tests.Gameplay;

public class LiveContentTests
{
    [Fact]
    public void LootUsesThePublishedTableAfterASwap_AndCapturesOncePerDeath()
    {
        using var f = new SimFixture();
        var initial = Published(f.Content, version: 1, quantity: 1);
        var next = Published(f.Content, version: 2, quantity: 3);
        var live = new LiveCatalog(initial);
        int captures = 0;
        f.World.Gameplay.Configure(catalog: () => { captures++; return live.Current; });
        f.AddPlayer("player", 0, 0);

        Kill(f, "first", inputTick: 1);
        AssertDrop(f, "item-1", quantity: 1, despawnTick: f.Tick + 100);
        Assert.Equal(1, captures);

        Assert.True(live.Stage(next));
        Kill(f, "staged", inputTick: 2);
        AssertDrop(f, "item-2", quantity: 1, despawnTick: f.Tick + 100);
        Assert.Equal(2, captures);

        live.ApplyStaged();
        Kill(f, "swapped", inputTick: 3);
        AssertDrop(f, "item-3", quantity: 3, despawnTick: f.Tick + 200);
        Assert.Equal(3, captures);
        Assert.Equal(2, live.Current.Version);
        Assert.Same(f.Content.Database, f.World.Gameplay.Content); // Stat/ability/status content stays fixed.
    }

    [Fact]
    public void FixedContentConfigurationStillRollsItsLoot()
    {
        using var f = new SimFixture();
        f.AddPlayer("player", 0, 0);

        Kill(f, "victim", inputTick: 1);

        Assert.Null(f.World.Gameplay.CaptureCatalog());
        AssertDrop(f, "item-1", quantity: 2, despawnTick: f.Tick + 100);
    }

    [Fact]
    public void PlayerStatUpdateReplicatesAndPersistsLevel_AndPositionIncludesHeight()
    {
        using var f = new SimFixture();
        f.AddPlayer("player", 2, 3);
        f.AddMob("mob", 4, 5);
        f.World.UpdateComponents(w => w.PositionOf(w.Resolve("player")).Z = 7);
        uint before = Assert.Single(f.Views(), v => v.Id == "player").StatsVersion;

        Assert.False(f.World.TrySetPlayerStat("missing", "level", 9));
        Assert.False(f.World.TrySetPlayerStat("mob", "level", 9));
        Assert.False(f.World.TrySetPlayerStat("player", "missing_stat", 9));
        Assert.True(f.World.TrySetPlayerStat("player", "level", 9));
        Assert.True(f.World.TryGetPlayerPersistView("player", out var saved));
        Assert.Equal(9, saved.Level);
        EntityView updated = Assert.Single(f.Views(), v => v.Id == "player");
        Assert.True(updated.StatsVersion > before);
        f.World.ReadAll(reader =>
        {
            var stats = new StatValueData[reader.StatCount(updated.Key)];
            reader.CopyStats(updated.Key, stats);
            Assert.Contains(stats, s => s.StatId == f.World.Gameplay.StatIdFor("level") && s.Value == 9);
        });

        Assert.True(f.World.TrySetPlayerStat("player", "level", 9));
        Assert.Equal(updated.StatsVersion, Assert.Single(f.Views(), v => v.Id == "player").StatsVersion);
        Assert.True(f.World.TryGetPlayerPosition("player", out var position));
        Assert.Equal(2, position.X);
        Assert.Equal(3, position.Y);
        Assert.Equal(7, position.Z);
        Assert.False(f.World.TryGetPlayerPosition("missing", out _));
        Assert.False(f.World.TryGetPlayerPosition("mob", out _));
    }

    private static void Kill(SimFixture f, string mobId, ulong inputTick)
    {
        f.AddMob(mobId, 2, 1, hp: 6);
        f.Input("player", SimFixture.Cast(inputTick, SimFixture.Jab, mobId));
        f.Step();
        Assert.True(f.State(mobId).Dead);
    }

    private static void AssertDrop(SimFixture f, string id, int quantity, ulong despawnTick)
    {
        EntityView item = Assert.Single(f.Views(), v => v.Id == id && v.Type == "item");
        f.World.ReadAll(reader =>
        {
            Assert.True(reader.TryGetItemDrop(item.Key, out string itemId, out int count, out ulong despawn));
            Assert.Equal("wolf_pelt", itemId);
            Assert.Equal(quantity, count);
            Assert.Equal(despawnTick, despawn);
        });
    }

    private static CatalogSnapshot Published(LoadedContent repository, long version, int quantity) =>
        CatalogSnapshotFactory.FromPublished(version, $"test-{version}", Encoding.UTF8.GetBytes($$"""
        {"schema":"cuvara.economy-catalog/1","default_locale":"en",
         "items":[{"id":"wolf_pelt","name":{"en":"Pelt"},"slot":"none","rarity":"common","stack_max":99}],
         "loot_tables":[{"id":"mobs","entity_type":"mob","despawn_ticks":{{version * 100}},
           "entries":[{"item_id":"wolf_pelt","chance_permille":1000,"min":{{quantity}},"max":{{quantity}}}]}]}
        """), repository);
}
