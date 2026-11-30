using GameServer.Server;
using GameServer.Tests.Commands;
using Microsoft.Extensions.Logging.Abstractions;

namespace GameServer.Tests.Server;

public class EconomyLevelStatTests
{
    [Fact]
    public async Task EconomyLevelUpdatesPlayerStatAndIgnoresMissingPlayer()
    {
        await using var host = new GameServerHost(new ServerOptions
        {
            ServerAddr = ":0",
            ServerId = "gs-level-test",
            MapId = "map-level-test",
            TickRate = 20,
            JoinTokenSecret = "economy-level-test-secret-32bytes!!",
            Content = V3ServerHarness.LoadContent().Database,
            LoggerFactory = NullLoggerFactory.Instance,
        });
        host.World.AddEntity(TestHelpers.CreatePlayer("player"));

        host.SetEconomyLevel("player", 9);
        Assert.True(host.World.TryGetPlayerPersistView("player", out var updated));
        Assert.Equal(9, updated.Level);

        host.SetEconomyLevel("missing", 4);
        Assert.False(host.World.TryGetPlayerPersistView("missing", out _));
        Assert.True(host.World.TryGetPlayerPersistView("player", out var unchanged));
        Assert.Equal(9, unchanged.Level);
    }
}
