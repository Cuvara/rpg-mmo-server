using System.Text;
using GameServer.Content;
using GameServer.Gameplay;
using Shared.GameLogic.World;

namespace GameServer.Tests.Gameplay;

public class VendorPointMapTests
{
    [Fact]
    public void MapFileExposesVendorPointsWithoutRequiringAPublishedVendor()
    {
        string directory = Path.Combine(Path.GetTempPath(), "vendor-map-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(Path.Combine(directory, "maps"));
        try
        {
            File.WriteAllText(Path.Combine(directory, "maps", "test.json"), Document("""
                [{"id":"town_shop","vendorId":"not_yet_published","x":1,"y":2,"z":3}]
                """));

            MapLoadResult result = MapLoader.Load(directory, "test", MapBounds.Default);

            Assert.True(result.FromFile);
            var point = Assert.Single(result.Vendors);
            Assert.Equal("town_shop", point.Id);
            Assert.Equal("not_yet_published", point.VendorId);
            Assert.Equal(1, point.X);
            Assert.Equal(2, point.Y);
            Assert.Equal(3, point.Z);
        }
        finally { Directory.Delete(directory, recursive: true); }
    }

    [Fact]
    public void AbsentVendorsAndAbsentMapHaveEmptyPoints_AndTheGeometryOnlyOverloadStillWorks()
    {
        byte[] bytes = Encoding.UTF8.GetBytes("""
            {"bounds":{"minX":-20,"minY":-20,"maxX":20,"maxY":20}}
            """);

        var geometry = MapLoader.LoadFromBytes(bytes, "test", "test.json", out var vendors);
        Assert.Empty(vendors);
        Assert.Equal(geometry.Bounds, MapLoader.LoadFromBytes(bytes, "test", "test.json").Bounds);
        Assert.Empty(MapLoader.Load(null, "test", MapBounds.Default).Vendors);
    }

    [Fact]
    public void DevArenaIncludesTheGeneralStorePointNearDefaultSpawn()
    {
        string directory = ContentLoader.ResolveDefaultDirectory()
            ?? throw new DirectoryNotFoundException("Could not find backend/content.");

        MapLoadResult result = MapLoader.Load(directory, "dev_arena", MapBounds.Default);

        Assert.True(result.FromFile);
        var point = Assert.Single(result.Vendors);
        Assert.Equal("dev_vendor", point.Id);
        Assert.Equal("general_store", point.VendorId);
        Assert.Equal(1, point.X);
        Assert.Equal(-10, point.Y);
        Assert.Equal(0, point.Z);
    }

    [Theory]
    [InlineData("[null]")]
    [InlineData("[{}]")]
    [InlineData("[{\"id\":\"point\",\"vendorId\":\"vendor\",\"x\":0,\"y\":0}]")]
    [InlineData("[{\"id\":\"UpperCase\",\"vendorId\":\"vendor\",\"x\":0,\"y\":0,\"z\":0}]")]
    [InlineData("[{\"id\":\"point\",\"vendorId\":\"bad-vendor\",\"x\":0,\"y\":0,\"z\":0}]")]
    [InlineData("[{\"vendorId\":\"vendor\",\"x\":0,\"y\":0,\"z\":0}]")]
    [InlineData("[{\"id\":\"point\",\"x\":0,\"y\":0,\"z\":0}]")]
    [InlineData("[{\"id\":\"point\",\"vendorId\":\"vendor\",\"x\":1e100,\"y\":0,\"z\":0}]")]
    [InlineData("[{\"id\":\"point\",\"vendorId\":\"vendor\",\"x\":0,\"y\":-1e100,\"z\":0}]")]
    [InlineData("[{\"id\":\"point\",\"vendorId\":\"vendor\",\"x\":0,\"y\":0,\"z\":1e100}]")]
    [InlineData("[{\"id\":\"point\",\"vendorId\":\"vendor\",\"x\":0,\"y\":0,\"z\":0},{\"id\":\"point\",\"vendorId\":\"vendor\",\"x\":1,\"y\":0,\"z\":0}]")]
    [InlineData("{}")]
    public void InvalidVendorEntryRefusesTheMap(string vendors)
    {
        Assert.Throws<MapLoadException>(() =>
            MapLoader.LoadFromBytes(Encoding.UTF8.GetBytes(Document(vendors)), "test", "test.json"));
    }

    private static string Document(string vendors) =>
        "{\"bounds\":{\"minX\":-20,\"minY\":-20,\"maxX\":20,\"maxY\":20},\"vendors\":" + vendors + "}";
}
