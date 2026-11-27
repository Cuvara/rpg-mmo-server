using System.Text;
using System.Text.Json;
using GameServer.Commands;
using GameServer.Content;
using GameServer.Gameplay;
using Shared.GameLogic.World;

namespace GameServer.Tests.Content;

public class VendorPointContentTests
{
    [Fact]
    public void LoadedMapPointsAppearInSeedAndPublishedContent()
    {
        var map = LoadMap("""
            [{"id":"town_shop","vendorId":"general_store","x":1,"y":-2,"z":3},
             {"id":"camp_shop","vendorId":"camp_store","x":4,"y":5,"z":6}]
            """);
        var seed = CatalogSnapshotFactory.WithVendorPoints(Seed(), "test_map", map.Vendors);
        const string catalog = """
            {"schema":"cuvara.economy-catalog/1","default_locale":"en",
             "currencies":[{"id":"gold","name":{"en":"Gold"},"holder":"account","kind":"soft","cap":0}],
             "items":[],"reward_tables":[{"id":"default","mob_types":["*"],"entries":[{"resource_id":"gold","delta":10}]}],
             "loot_tables":[],"vendors":[],"offers":[],"bundles":[]}
            """;
        var published = CatalogSnapshotFactory.FromPublished(1, "published", Encoding.UTF8.GetBytes(catalog), seed);

        foreach (var snapshot in new[] { seed, published })
        {
            using var document = JsonDocument.Parse(snapshot.ContentBytes);
            var points = document.RootElement.GetProperty("vendor_points");
            Assert.Equal(2, points.GetArrayLength());
            for (int i = 0; i < map.Vendors.Count; i++)
            {
                var expected = map.Vendors[i];
                var point = points[i];
                Assert.Equal("test_map", point.GetProperty("map_id").GetString());
                Assert.Equal(expected.Id, point.GetProperty("id").GetString());
                Assert.Equal(expected.VendorId, point.GetProperty("vendor_id").GetString());
                var position = point.GetProperty("position");
                Assert.Equal(expected.X, position.GetProperty("x").GetSingle());
                Assert.Equal(expected.Y, position.GetProperty("y").GetSingle());
                Assert.Equal(expected.Z, position.GetProperty("z").GetSingle());
                Assert.Equal(CommandLimits.PickupRange, point.GetProperty("interaction_radius").GetSingle());
            }
            Assert.Equal(snapshot.ContentHash, snapshot.Content.Hash);
        }
    }

    [Fact]
    public void MovingOrAddingAPointChangesTheContentHash()
    {
        var seed = Seed();
        var original = LoadMap("""[{"id":"shop","vendorId":"store","x":1,"y":2,"z":3}]""");
        var moved = LoadMap("""[{"id":"shop","vendorId":"store","x":2,"y":2,"z":3}]""");
        var added = LoadMap("""[{"id":"shop","vendorId":"store","x":1,"y":2,"z":3},{"id":"shop2","vendorId":"store","x":4,"y":5,"z":6}]""");
        var first = CatalogSnapshotFactory.WithVendorPoints(seed, "test_map", original.Vendors);

        Assert.Equal(first.ContentHash, CatalogSnapshotFactory.WithVendorPoints(seed, "test_map", original.Vendors).ContentHash);
        Assert.NotEqual(first.ContentHash, CatalogSnapshotFactory.WithVendorPoints(seed, "test_map", moved.Vendors).ContentHash);
        Assert.NotEqual(first.ContentHash, CatalogSnapshotFactory.WithVendorPoints(seed, "test_map", added.Vendors).ContentHash);
    }

    private static CatalogSnapshot Seed() => CatalogSnapshotFactory.LoadSeed(ContentLoader.ResolveDefaultDirectory()
        ?? throw new DirectoryNotFoundException("Could not find backend/content from the test binary."));

    private static MapLoadResult LoadMap(string vendors)
    {
        string directory = Path.Combine(Path.GetTempPath(), "vendor-content-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(Path.Combine(directory, "maps"));
        try
        {
            File.WriteAllText(Path.Combine(directory, "maps", "test_map.json"),
                "{\"bounds\":{\"minX\":-20,\"minY\":-20,\"maxX\":20,\"maxY\":20},\"vendors\":" + vendors + "}");
            return MapLoader.Load(directory, "test_map", MapBounds.Default);
        }
        finally { Directory.Delete(directory, recursive: true); }
    }
}
