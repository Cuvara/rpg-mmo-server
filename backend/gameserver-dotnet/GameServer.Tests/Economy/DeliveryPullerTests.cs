using GameServer.Economy;
using GameServer.Nakama;
using Microsoft.Extensions.Logging.Abstractions;
using Shared.GameLogic.Content;

namespace GameServer.Tests.Economy;

public sealed class DeliveryPullerTests
{
    [Fact]
    public async Task DeliveryAppliesOnceAndThenAcknowledges()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        rig.Handler.Deliveries.Add(Delivery());
        await using var puller = Puller(rig);
        await puller.OnCharacterJoinAsync("user", "char");
        await puller.PullAsync();
        Assert.Equal(1, rig.Handler.Acks);
        Assert.Empty(rig.Handler.Deliveries);
        Assert.Equal("delivery.1", Assert.Single(rig.Characters.AppliedIds));
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Equal(2, Assert.Single(await rig.Characters.ListItemsAsync("char", default)).Quantity);
    }

    [Fact]
    public async Task AckFailureReplaysAfterRestartAndCatalogSwapWithoutGrantingAgain()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        rig.Handler.Deliveries.Add(Delivery());
        rig.Handler.AckFailures = 1;
        await using (var first = Puller(rig)) await first.PullAsync();
        rig.PublishExperienceRewards();
        rig.Core = rig.NewCore();
        await using var restarted = Puller(rig);
        await restarted.PullAsync();
        Assert.Equal(2, rig.Handler.Acks);
        Assert.Empty(rig.Handler.Deliveries);
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Equal(2, Assert.Single(await rig.Characters.ListItemsAsync("char", default)).Quantity);
    }

    [Theory]
    [InlineData("gold", "char")]
    [InlineData("minor_health_potion", "another_character")]
    public async Task AccountEntryOrMismatchedCharacterIsNeverAppliedOrAcked(string resource, string character)
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        var delivery = Delivery();
        delivery.CharacterId = character;
        delivery.Entries = new() { new(resource, 1) };
        rig.Handler.Deliveries.Add(delivery);
        await using var puller = Puller(rig);
        await puller.PullAsync();
        Assert.Equal(0, rig.Handler.Acks);
        Assert.Single(rig.Handler.Deliveries);
        Assert.Empty(rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
    }

    [Fact]
    public async Task RefusedDeliveryIsNotAckedAndCanBeAppliedLaterWithTheSameId()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        rig.Handler.Deliveries.Add(Delivery());
        rig.Characters.Refusal = _ => RecordingCharacters.Refused("inventory_full");
        await using var puller = Puller(rig);
        await puller.PullAsync();
        Assert.Equal(0, rig.Handler.Acks);
        Assert.Empty(rig.Characters.AppliedIds);
        rig.Characters.Refusal = null;
        await puller.PullAsync();
        Assert.Equal(1, rig.Handler.Acks);
        Assert.Equal("delivery.1", Assert.Single(rig.Characters.AppliedIds));
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Equal(2, Assert.Single(await rig.Characters.ListItemsAsync("char", default)).Quantity);
    }

    private static EconomyDelivery Delivery() => new()
    {
        DeliveryId = "delivery.1", UserId = "user", CharacterId = "char", Reason = "operator_grant", CatalogVersion = 1,
        Entries = new() { new ResourceEntry("minor_health_potion", 2) }
    };

    private static DeliveryPuller Puller(EconomyTestRig rig) => new(rig.Core, rig.Nakama, () => rig.Snapshot,
        () => new[] { ("user", "char") }, NullLogger.Instance, rig.Metrics);
}
