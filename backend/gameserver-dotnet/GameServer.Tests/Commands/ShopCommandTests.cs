using GameServer.Commands;
using GameServer.Content;
using GameServer.Economy;
using GameServer.Gameplay;
using GameServer.Net;
using GameServer.Persistence;
using GameServer.Tests.CoreV3;
using GameServer.Tests.Economy;
using GameServer.Tests.Infrastructure;
using Google.Protobuf;
using Microsoft.Extensions.Logging.Abstractions;
using RpgMmo.Wire.V1;
using Shared.GameLogic.Components;
using Shared.GameLogic.Content;
using Shared.GameLogic.Gameplay;

namespace GameServer.Tests.Commands;

public sealed class ShopCommandTests
{
    private sealed class Fixture : IAsyncDisposable
    {
        internal readonly EconomyTestRig Economy;
        internal readonly SimFixture Simulation = new();
        internal readonly CharacterSessions Sessions = new();
        internal readonly KcpPair Pair;
        internal readonly Connection Connection;
        internal readonly CommandRouter Router;
        internal readonly Task Writer;
        internal Vec3? Position = new Vec3(0, 0, 0);
        internal int CatalogReads;
        private uint _seq;

        private Fixture(KcpPair pair, int bagCapacity, uint protocolVersion)
        {
            Economy = new(bagCapacity: bagCapacity);
            Pair = pair;
            Simulation.AddPlayer("user", 0, 0);
            var state = new CharacterState("char", "user", "map", 0, 0, 0, 0, 100, 100, 1, 0);
            Sessions.Bind(new("char", "user", state));
            Publish();
            Connection = new("user", pair.ServerSide, NullLogger.Instance, WireEncoding.Proto)
            {
                PeerProtocolVersion = protocolVersion,
                JoinJti = "session-1",
            };
            Router = new(Simulation.World, Economy.Characters, Sessions, Simulation.Content.Database,
                "test", "boot", null, NullLogger.Instance,
                economy: Economy.Core, catalog: () => { CatalogReads++; return Economy.Snapshot; },
                vendorPoints: new[] { new VendorPoint("point", "shop", 0, 0, 0) },
                positionLookup: _ => Position);
            Writer = Connection.WriteLoopAsync();
        }

        internal static async Task<Fixture> CreateAsync(int bagCapacity = int.MaxValue, uint protocolVersion = 3)
        {
            var fixture = new Fixture(await KcpPair.CreateAsync(), bagCapacity, protocolVersion);
            await fixture.Economy.InitializeAsync();
            return fixture;
        }

        internal void Publish(bool vendor = true, bool offer = true, long level = 0, bool sellable = true,
            string give = "wolf_pelt", long giveAmount = 1, bool listed = true, ItemSlot slot = ItemSlot.None)
        {
            var previous = Economy.Snapshot;
            var item = new ItemDefinition("wolf_pelt", EconomyTestRig.Text("Pelt"), slot, ItemRarity.Common,
                99, 0, 0, 0, "en", sellValue: sellable ? new[] { new ResourceEntry("gold", 5) } : null);
            var catalog = new EconomyCatalog(EconomyCatalog.SchemaV1, "en", previous.Catalog.Currencies,
                new[] { item }, Array.Empty<RewardTableDefinition>(),
                vendors: vendor ? new[] { new VendorDefinition("shop", EconomyTestRig.Text("Shop"),
                    listed ? new[] { "pelt" } : Array.Empty<string>()) } : null,
                offers: offer ? new[] { new OfferDefinition("pelt", EconomyTestRig.Text("Pelt"),
                    new[] { new ResourceEntry("gold", 10) }, new[] { new ResourceEntry(give, giveAmount) }, level) } : null);
            var content = new ContentDatabase(catalog.Items, Simulation.Content.Database.Abilities,
                Simulation.Content.Database.Stats, Simulation.Content.Database.Statuses, "test");
            Economy.Snapshot = new(previous.Version + 1, "test", CatalogSource.Nakama, catalog, content,
                previous.Loot, previous.ContentBytes, previous.ContentHash);
        }

        internal async Task<(CommandResult Result, List<ServerPush> Pushes)> SendAsync(uint opcode, byte[] payload, uint? requestSeq = null)
        {
            uint seq = requestSeq ?? ++_seq;
            Router.OnRequest(Connection, WireProtocol.NewEnvelope(MsgType.Command, new CommandRequest
            {
                Seq = seq, Opcode = opcode, Payload = ByteString.CopyFrom(payload),
            }, WireEncoding.Proto));
            var pushes = new List<ServerPush>();
            using var deadline = new CancellationTokenSource(TimeSpan.FromSeconds(10));
            while (true)
            {
                var envelope = await WireProtocol.DecodeAsync(Pair.ClientStream, deadline.Token);
                Assert.NotNull(envelope);
                if (envelope.Type == (uint)MsgType.ServerPush)
                    pushes.Add(WireProtocol.GetPayload<ServerPush>(envelope));
                if (envelope.Type != (uint)MsgType.CommandResult) continue;
                var result = WireProtocol.GetPayload<CommandResult>(envelope);
                Assert.Equal(seq, result.Seq);
                return (result, pushes);
            }
        }

        internal Task<(CommandResult Result, List<ServerPush> Pushes)> BuyAsync(string vendor = "shop", string offer = "pelt") =>
            SendAsync(GameplayOpcodes.Buy, new BuyRequest { VendorId = vendor, OfferId = offer }.ToByteArray());

        internal async Task<string> SeedItemAsync(int quantity = 2)
        {
            var result = await Economy.Characters.ApplyCharacterChangesetAsync(new("seed", "char", "seed",
                Economy.Snapshot.Version, new[] { new CharacterEntry("wolf_pelt", quantity, true, 0, 99) }), default);
            Economy.Characters.Requests.Clear();
            Economy.Characters.AppliedIds.Clear();
            return Assert.Single(result.ChangedItems).InstanceId;
        }

        public async ValueTask DisposeAsync()
        {
            Connection.Close();
            await Writer;
            Connection.Dispose();
            Pair.Dispose();
            Simulation.Dispose();
            Economy.Dispose();
        }
    }

    private static ResourcesChanged Resources(List<ServerPush> pushes)
    {
        var push = Assert.Single(pushes.Where(p => p.Opcode == GameplayOpcodes.ResourcesChanged));
        Assert.True(ResourcesChanged.TryRead(push.Payload.Span, out var changed));
        return changed!;
    }

    [Fact]
    public async Task ShopList_UsesLiveOffersAndOneCapturedVersion()
    {
        await using var fixture = await Fixture.CreateAsync();
        var (result, pushes) = await fixture.SendAsync(GameplayOpcodes.ShopList,
            new ShopListRequest { VendorId = "shop" }.ToByteArray());
        Assert.True(result.Ok, result.Error);
        Assert.True(ShopView.TryRead(result.Payload.Span, out var decoded));
        var view = decoded!;
        Assert.Equal("shop", view.VendorId);
        Assert.Equal((ulong)fixture.Economy.Snapshot.Version, view.CatalogVersion);
        var offer = Assert.Single(view.Offers);
        Assert.Equal("pelt", offer.OfferId);
        Assert.Equal(10, Assert.Single(offer.Cost).Delta);
        Assert.Equal(1, Assert.Single(offer.Give).Delta);
        Assert.Equal(1, fixture.CatalogReads);
        Assert.Empty(pushes);
        Assert.Empty(fixture.Economy.Characters.Requests);
        Assert.Empty(fixture.Economy.Handler.Requests);

        fixture.Publish(offer: false);
        var (next, _) = await fixture.SendAsync(GameplayOpcodes.ShopList,
            new ShopListRequest { VendorId = "shop" }.ToByteArray());
        Assert.True(ShopView.TryRead(next.Payload.Span, out var updated));
        Assert.Empty(updated!.Offers);
    }

    [Fact]
    public async Task Buy_TakesCatalogCostAndGrantsOnce_WithBothPushesBeforeResult()
    {
        await using var fixture = await Fixture.CreateAsync();
        var (result, pushes) = await fixture.BuyAsync();
        Assert.True(result.Ok, result.Error);
        Assert.Empty(result.Payload);
        Assert.Equal(90, fixture.Economy.Handler.Gold);
        Assert.Equal(1, Assert.Single(await fixture.Economy.Characters.ListItemsAsync("char", default)).Quantity);
        var changed = Resources(pushes);
        Assert.Equal(90, Assert.Single(changed.Balances).Amount);
        Assert.Equal("wolf_pelt", Assert.Single(changed.Items).ItemId);
        Assert.StartsWith("gs.buy.", changed.OperationId);
        Assert.Equal("vendor_buy", changed.Reason);
        Assert.Equal((ulong)fixture.Economy.Snapshot.Version, changed.CatalogVersion);
        Assert.Single(pushes.Where(p => p.Opcode == GameplayOpcodes.InventoryChanged));
        Assert.Single(fixture.Economy.Handler.AppliedIds);
        Assert.Single(fixture.Economy.Characters.AppliedIds);
        Assert.Equal(1, fixture.CatalogReads);
    }

    [Fact]
    public async Task Sell_OnlyConsumesOneFromTheNamedBagStack()
    {
        await using var fixture = await Fixture.CreateAsync();
        string instance = await fixture.SeedItemAsync();
        var (result, pushes) = await fixture.SendAsync(GameplayOpcodes.Sell,
            new SellRequest { VendorId = "shop", InstanceId = instance }.ToByteArray());
        Assert.True(result.Ok, result.Error);
        Assert.Equal(105, fixture.Economy.Handler.Gold);
        var remaining = Assert.Single(await fixture.Economy.Characters.ListItemsAsync("char", default));
        Assert.Equal(instance, remaining.InstanceId);
        Assert.Equal(1, remaining.Quantity);
        var changed = Resources(pushes);
        Assert.Equal(1u, Assert.Single(changed.Items).Quantity);
        Assert.Equal(105, Assert.Single(changed.Balances).Amount);
        Assert.StartsWith("gs.sell.", changed.OperationId);
        Assert.Equal("vendor_sell", changed.Reason);
        Assert.Single(pushes.Where(p => p.Opcode == GameplayOpcodes.InventoryChanged));
    }

    [Fact]
    public async Task Sell_LastUnitPushesTheRemovedRowWithQuantityZero()
    {
        await using var fixture = await Fixture.CreateAsync();
        string instance = await fixture.SeedItemAsync(1);
        var (result, pushes) = await fixture.SendAsync(GameplayOpcodes.Sell,
            new SellRequest { VendorId = "shop", InstanceId = instance }.ToByteArray());
        Assert.True(result.Ok);
        var removed = Assert.Single(Resources(pushes).Items);
        Assert.Equal(instance, removed.InstanceId);
        Assert.Equal(0u, removed.Quantity);
        Assert.Empty(await fixture.Economy.Characters.ListItemsAsync("char", default));
    }

    private static string SpawnPickup(Fixture fixture)
    {
        string entityId = "";
        fixture.Simulation.World.UpdateComponents(w => entityId = CombatResolver.SpawnItem(w, "wolf_pelt", 1,
            new Vec2(0.5f, 0), 1000));
        return entityId;
    }

    [Fact]
    public async Task Pickup_ResponseLostAfterCommitRetriesTheSameOperationAndPushesOnce()
    {
        await using var fixture = await Fixture.CreateAsync();
        string entityId = SpawnPickup(fixture);
        fixture.Economy.Characters.TimeoutAfterNextApply = true;
        var (result, pushes) = await fixture.SendAsync(GameplayOpcodes.Pickup,
            new PickupRequest { EntityId = entityId }.ToByteArray());
        Assert.True(result.Ok, result.Error);
        Assert.Null(fixture.Simulation.World.GetEntity(entityId));
        Assert.Single(await fixture.Economy.Characters.ListItemsAsync("char", default));
        Assert.Single(fixture.Economy.Characters.AppliedIds);
        Assert.Equal(2, fixture.Economy.Characters.Requests.Count);
        Assert.Single(fixture.Economy.Characters.Requests.Select(r => r.OperationId).Distinct());
        Assert.Equal(fixture.Router.PickupGrantId(entityId, 1000), Resources(pushes).OperationId);
        Assert.Single(pushes.Where(p => p.Opcode == GameplayOpcodes.InventoryChanged));
        Assert.Equal(1, fixture.CatalogReads);
    }

    [Fact]
    public async Task Pickup_ConfirmedRefusalRestoresTheWorldDrop()
    {
        await using var fixture = await Fixture.CreateAsync(bagCapacity: 0);
        string entityId = SpawnPickup(fixture);
        var (result, pushes) = await fixture.SendAsync(GameplayOpcodes.Pickup,
            new PickupRequest { EntityId = entityId }.ToByteArray());
        Assert.Equal(GameplayErrors.InventoryFull, result.Error);
        Assert.Empty(pushes);
        Assert.Empty(await fixture.Economy.Characters.ListItemsAsync("char", default));
        Assert.Single(fixture.Simulation.World.GetEntitiesInRange(new Vec2(0, 0), 3).Where(e => e.Type == "item"));
    }

    [Fact]
    public async Task Pickup_UnknownOutcomeKeepsTheDropRemovedAndNeverMintsANewId()
    {
        await using var fixture = await Fixture.CreateAsync();
        string entityId = SpawnPickup(fixture);
        fixture.Economy.Characters.Refusal = _ => throw new IOException("unknown outcome");
        var (result, pushes) = await fixture.SendAsync(GameplayOpcodes.Pickup,
            new PickupRequest { EntityId = entityId }.ToByteArray());
        Assert.Equal(GameplayErrors.Unavailable, result.Error);
        Assert.Empty(pushes);
        Assert.Null(fixture.Simulation.World.GetEntity(entityId));
        Assert.Equal(CommandLimits.GrantAttempts, fixture.Economy.Characters.Requests.Count);
        Assert.Single(fixture.Economy.Characters.Requests.Select(r => r.OperationId).Distinct());
        Assert.Empty(await fixture.Economy.Characters.ListItemsAsync("char", default));
    }

    [Theory]
    [InlineData("insufficient_balance")]
    [InlineData("cap_exceeded")]
    [InlineData("inventory_full")]
    [InlineData("out_of_range")]
    [InlineData("height_out_of_range")]
    [InlineData("missing_position")]
    [InlineData("missing_offer")]
    [InlineData("unlisted_offer")]
    [InlineData("missing_vendor")]
    [InlineData("missing_point")]
    [InlineData("level_too_low")]
    [InlineData("unknown_resource")]
    [InlineData("unbound_character")]
    public async Task Buy_RefusesBeforeAnyValueMoves(string failure)
    {
        await using var fixture = await Fixture.CreateAsync(bagCapacity: failure == "inventory_full" ? 0 : int.MaxValue);
        string vendor = "shop";
        switch (failure)
        {
            case "insufficient_balance": fixture.Economy.Handler.Gold = 0; break;
            case "cap_exceeded": fixture.Publish(give: "experience", giveAmount: 201); break;
            case "out_of_range": fixture.Position = new(CommandLimits.PickupRange + 1, 0, 0); break;
            case "height_out_of_range": fixture.Position = new(0, 0, CommandLimits.PickupRange + 1); break;
            case "missing_position": fixture.Position = null; break;
            case "missing_offer": fixture.Publish(offer: false); break;
            case "unlisted_offer": fixture.Publish(listed: false); break;
            case "missing_vendor": fixture.Publish(vendor: false); break;
            case "missing_point": vendor = "elsewhere"; break;
            case "level_too_low": fixture.Publish(level: 2); break;
            case "unknown_resource": fixture.Publish(give: "unknown"); break;
            case "unbound_character": fixture.Sessions.Unbind("user"); break;
        }
        long goldBefore = fixture.Economy.Handler.Gold;
        var (result, pushes) = await fixture.BuyAsync(vendor);
        string expected = failure switch
        {
            "missing_offer" or "unlisted_offer" => GameplayErrors.NotForSale,
            "missing_vendor" or "missing_point" or "unknown_resource" => GameplayErrors.NotFound,
            "height_out_of_range" or "missing_position" => GameplayErrors.OutOfRange,
            "unbound_character" => GameplayErrors.Unavailable,
            _ => failure,
        };
        Assert.False(result.Ok);
        Assert.Equal(expected, result.Error);
        Assert.Empty(pushes);
        Assert.Equal(goldBefore, fixture.Economy.Handler.Gold);
        Assert.Empty(fixture.Economy.Handler.AppliedIds);
        Assert.Empty(fixture.Economy.Characters.AppliedIds);
        Assert.Empty(await fixture.Economy.Characters.ListItemsAsync("char", default));
        Assert.Equal(0, (await fixture.Economy.Characters.ListCurrenciesAsync("char", default))["experience"]);
    }

    [Theory]
    [InlineData("missing", GameplayErrors.NotFound)]
    [InlineData("equipped", GameplayErrors.NotFound)]
    [InlineData("not_for_sale", GameplayErrors.NotForSale)]
    [InlineData("catalog_item_missing", GameplayErrors.NotForSale)]
    public async Task Sell_RefusalLeavesBothStoresUnchanged(string failure, string expected)
    {
        await using var fixture = await Fixture.CreateAsync();
        string instance = await fixture.SeedItemAsync();
        if (failure == "missing") instance = "missing";
        if (failure == "equipped")
            await fixture.Economy.Characters.EquipItemAsync("char", instance, "weapon", default);
        if (failure == "not_for_sale") fixture.Publish(sellable: false);
        if (failure == "catalog_item_missing")
        {
            var previous = fixture.Economy.Snapshot;
            var catalog = new EconomyCatalog(EconomyCatalog.SchemaV1, "en", previous.Catalog.Currencies,
                Array.Empty<ItemDefinition>(), Array.Empty<RewardTableDefinition>(), vendors: previous.Catalog.Vendors);
            fixture.Economy.Snapshot = new(previous.Version + 1, "test", CatalogSource.Nakama, catalog,
                previous.Content, previous.Loot, previous.ContentBytes, previous.ContentHash);
        }
        var (result, pushes) = await fixture.SendAsync(GameplayOpcodes.Sell,
            new SellRequest { VendorId = "shop", InstanceId = instance }.ToByteArray());
        Assert.Equal(expected, result.Error);
        Assert.False(result.Ok);
        Assert.Empty(pushes);
        Assert.Equal(100, fixture.Economy.Handler.Gold);
        Assert.Empty(fixture.Economy.Handler.Requests);
        Assert.Empty(fixture.Economy.Characters.Requests);
        Assert.Equal(2, Assert.Single(await fixture.Economy.Characters.ListItemsAsync("char", default)).Quantity);
    }

    [Fact]
    public async Task Buy_LevelRequirementReadsTheCurrentReplicatedStat()
    {
        await using var fixture = await Fixture.CreateAsync();
        fixture.Publish(level: 2);
        Assert.True(fixture.Simulation.World.TrySetPlayerStat("user", "level", 2));
        Assert.True((await fixture.BuyAsync()).Result.Ok);
    }

    [Fact]
    public async Task EquipAndUse_ReadTheCapturedLiveCatalog()
    {
        await using var fixture = await Fixture.CreateAsync();
        string instance = await fixture.SeedItemAsync();
        fixture.Publish(slot: ItemSlot.Weapon);
        var (equipped, _) = await fixture.SendAsync(GameplayOpcodes.Equip,
            new EquipRequest { InstanceId = instance, Slot = "weapon" }.ToByteArray());
        Assert.True(equipped.Ok); // boot content defines this item as non-equippable
        await fixture.Economy.Characters.UnequipItemAsync("char", instance, default);
        var (used, pushes) = await fixture.SendAsync(GameplayOpcodes.UseItem,
            new UseItemRequest { InstanceId = instance }.ToByteArray());
        Assert.True(used.Ok);
        Assert.Equal(fixture.Router.UseGrantId("session-1", 2), Resources(pushes).OperationId);
        Assert.Equal(1, Assert.Single(await fixture.Economy.Characters.ListItemsAsync("char", default)).Quantity);
        Assert.Equal(2, fixture.CatalogReads);
    }

    [Fact]
    public async Task UseItem_SameSequenceConsumesOnlyOnce()
    {
        await using var fixture = await Fixture.CreateAsync();
        string instance = await fixture.SeedItemAsync();
        byte[] payload = new UseItemRequest { InstanceId = instance }.ToByteArray();
        var (first, _) = await fixture.SendAsync(GameplayOpcodes.UseItem, payload, 42);
        var (replay, _) = await fixture.SendAsync(GameplayOpcodes.UseItem, payload, 42);
        Assert.True(first.Ok, first.Error);
        Assert.True(replay.Ok, replay.Error);
        Assert.Equal(1, Assert.Single(await fixture.Economy.Characters.ListItemsAsync("char", default)).Quantity);
        Assert.Single(fixture.Economy.Characters.AppliedIds);
    }

    [Fact]
    public async Task UseItem_ItemMissingFromCatalogReturnsNotFound()
    {
        await using var fixture = await Fixture.CreateAsync();
        string instance = await fixture.SeedItemAsync();
        var previous = fixture.Economy.Snapshot;
        var catalog = new EconomyCatalog(EconomyCatalog.SchemaV1, "en", previous.Catalog.Currencies,
            Array.Empty<ItemDefinition>(), Array.Empty<RewardTableDefinition>());
        fixture.Economy.Snapshot = new(previous.Version + 1, "test", CatalogSource.Nakama, catalog,
            previous.Content, previous.Loot, previous.ContentBytes, previous.ContentHash);
        var (result, _) = await fixture.SendAsync(GameplayOpcodes.UseItem,
            new UseItemRequest { InstanceId = instance }.ToByteArray());
        Assert.Equal(GameplayErrors.NotFound, result.Error);
        Assert.Equal(2, Assert.Single(await fixture.Economy.Characters.ListItemsAsync("char", default)).Quantity);
    }

    [Theory]
    [InlineData(GameplayOpcodes.ShopList)]
    [InlineData(GameplayOpcodes.Buy)]
    [InlineData(GameplayOpcodes.Sell)]
    public async Task ProtocolTwo_RefusesEveryShopOpcode(uint opcode)
    {
        await using var fixture = await Fixture.CreateAsync(protocolVersion: 2);
        var (result, pushes) = await fixture.SendAsync(opcode, Array.Empty<byte>());
        Assert.Equal(GameplayErrors.UnknownOpcode, result.Error);
        Assert.Empty(pushes);
        Assert.Equal(0, fixture.CatalogReads);
        Assert.Empty(fixture.Economy.Handler.Requests);
        Assert.Empty(fixture.Economy.Characters.Requests);
    }

    [Theory]
    [InlineData(GameplayOpcodes.ShopList)]
    [InlineData(GameplayOpcodes.Buy)]
    [InlineData(GameplayOpcodes.Sell)]
    public async Task ShopCommands_RejectMissingIntentsAndMalformedPayloads(uint opcode)
    {
        await using var fixture = await Fixture.CreateAsync();
        foreach (byte[] payload in new[] { Array.Empty<byte>(), new byte[] { 0x0A, 0x7F, 0x01 } })
        {
            var (result, pushes) = await fixture.SendAsync(opcode, payload);
            Assert.Equal(GameplayErrors.InvalidPayload, result.Error);
            Assert.Empty(pushes);
        }
        Assert.Empty(fixture.Economy.Characters.Requests);
        Assert.Empty(fixture.Economy.Handler.Requests);
    }

    [Fact]
    public void ShopRequests_ExposeOnlyIntents()
    {
        Assert.Equal(new[] { "VendorId" }, typeof(ShopListRequest).GetProperties().Select(p => p.Name).OrderBy(n => n));
        Assert.Equal(new[] { "OfferId", "VendorId" }, typeof(BuyRequest).GetProperties().Select(p => p.Name).OrderBy(n => n));
        Assert.Equal(new[] { "InstanceId", "VendorId" }, typeof(SellRequest).GetProperties().Select(p => p.Name).OrderBy(n => n));
    }
}
