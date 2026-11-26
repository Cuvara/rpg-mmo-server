using System.Net;
using System.Text.Json;
using GameServer.Content;
using GameServer.Economy;
using GameServer.Net;
using GameServer.Tests.Commands;
using GameServer.Tests.Infrastructure;
using GameServer.World;
using Microsoft.Extensions.Logging.Abstractions;
using RpgMmo.Wire.V1;
using Shared.GameLogic.Content;
using Shared.GameLogic.Gameplay;
using Envelope = GameServer.Net.Envelope;

namespace GameServer.Tests.Economy;

public sealed class ServerWiringTests
{
    private sealed class Fixture : IAsyncDisposable
    {
        internal readonly LiveCatalog Catalog;
        internal readonly MemoryCharacterStore Store;
        internal readonly MemoryEconomyOutbox Outbox;
        internal readonly WiringHandler Handler;
        internal readonly V3ServerHarness Host;

        private Fixture(LiveCatalog catalog, MemoryCharacterStore store, MemoryEconomyOutbox outbox,
            WiringHandler handler, V3ServerHarness host)
            => (Catalog, Store, Outbox, Handler, Host) = (catalog, store, outbox, handler, host);

        internal static async Task<Fixture> StartAsync(bool curve = false, bool shop = false,
            bool seedCharacter = true, MemoryCharacterStore? store = null, long experience = 0,
            int savedLevel = 1, bool accountEnabled = true, int bagCapacity = int.MaxValue,
            MemoryEconomyOutbox? outbox = null)
        {
            store ??= new MemoryCharacterStore(bagCapacity: bagCapacity);
            if (seedCharacter)
                await store.SaveCharacterAsync(new("char", "user", V3ServerHarness.MapId, 0, 0, 0, 0,
                    100, 100, savedLevel, experience), default);
            var seed = CatalogSnapshotFactory.LoadSeed(ContentLoader.ResolveDefaultDirectory()!);
            var content = V3ServerHarness.LoadContent();
            var catalog = new LiveCatalog(new CatalogSnapshot(0, seed.CatalogHash, CatalogSource.Seed,
                seed.Catalog, content.Database, seed.Loot, seed.ContentBytes, seed.ContentHash));
            if (curve || shop)
            {
                var item = new ItemDefinition("wolf_pelt", EconomyTestRig.Text("Pelt"), ItemSlot.None,
                    ItemRarity.Common, 99, 0, 0, 0, "en");
                var economy = new EconomyCatalog(EconomyCatalog.SchemaV1, "en", seed.Catalog.Currencies,
                    shop ? new[] { item } : seed.Catalog.Items, seed.Catalog.RewardTables,
                    vendors: shop ? new[] { new VendorDefinition("shop", EconomyTestRig.Text("Shop"), new[] { "pelt" }) } : null,
                    offers: shop ? new[] { new OfferDefinition("pelt", EconomyTestRig.Text("Pelt"),
                        new[] { new ResourceEntry("gold", 10) }, new[] { new ResourceEntry("wolf_pelt", 1) }, 0) } : null,
                    levelCurve: curve ? new LevelCurve("experience", new long[] { 0, 100, 200 }) : null);
                catalog = new LiveCatalog(new CatalogSnapshot(1, "published", CatalogSource.Nakama,
                    economy, content.Database, seed.Loot, seed.ContentBytes, "published-content"));
            }
            outbox ??= new MemoryEconomyOutbox();
            var handler = new WiringHandler();
            var metrics = new GameMetrics(V3ServerHarness.MapId, "wiring." + Guid.NewGuid().ToString("N"));
            var server = new GameServerHost(new ServerOptions
            {
                ServerAddr = ":0", ServerId = V3ServerHarness.ServerId, MapId = V3ServerHarness.MapId,
                TickRate = 20, JoinTokenSecret = V3ServerHarness.Secret,
                HoldTtl = TimeSpan.FromMilliseconds(100), SaveInterval = TimeSpan.FromHours(1),
                CharacterStore = store, EconomyOutbox = outbox, BagCapacity = bagCapacity,
                LiveCatalog = catalog, Content = content.Database,
                VendorPoints = new[] { new VendorPoint("point", "shop", 0, 0, 0) },
                NakamaUrl = accountEnabled ? "http://nakama.test" : null, NakamaHttpHandler = handler,
                Metrics = metrics, LoggerFactory = NullLoggerFactory.Instance,
                SimulationPhaseFactory = (_, _, _) => new CatalogSwapPhase(catalog),
            });
            var cts = new CancellationTokenSource();
            var (run, port) = await TestPorts.StartServerAsync(server, cts.Token);
            var host = new V3ServerHarness
            {
                Server = server, Store = store, Metrics = metrics, Cts = cts, RunTask = run, Port = port,
            };
            return new(catalog, store, outbox, handler, host);
        }

        internal Task<V3ServerHarness.Client> JoinAsync(string user = "user", uint protocol = 3)
            => Host.JoinAsync(user, protocol, WireEncoding.Proto, user == "user" ? "char" : user);

        internal async Task<ChangesetOutcome> GrantExperienceAsync(long amount, string operation = "gs.xp.test")
            => await Host.Server.EconomyCore!.ApplyAsync(new(operation, "user", "char", "test",
                new[] { new ResourceEntry("experience", amount) }), Catalog.Current, ApplyOptions.Default);

        internal int Level()
        {
            Assert.True(Host.Server.World.TryGetPlayerPersistView("user", out var view));
            return view.Level!.Value;
        }

        public async ValueTask DisposeAsync()
        {
            await Host.DisposeAsync();
            await Host.Server.DisposeAsync();
        }
    }

    private sealed class WiringHandler : DelegatingHandler
    {
        internal readonly EconomyHandler Economy = new();
        internal readonly List<string> KillPayloads = new();
        private readonly Dictionary<string, long> _killReceipts = new();
        internal WiringHandler() { InnerHandler = Economy; }

        protected override async Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken ct)
        {
            if (request.RequestUri!.AbsolutePath.EndsWith("reward_kills"))
            {
                using var outer = JsonDocument.Parse(await request.Content!.ReadAsStringAsync(ct));
                string payload = outer.RootElement.GetString()!;
                using var inner = JsonDocument.Parse(payload);
                var root = inner.RootElement;
                string batchId = root.GetProperty("batch_id").GetString()!;
                long amount = root.GetProperty("kills_by_type").EnumerateObject().Sum(p => p.Value.GetInt64()) * 10;
                lock (KillPayloads)
                {
                    KillPayloads.Add(payload);
                    if (!_killReceipts.TryGetValue(batchId, out long balance))
                    {
                        Economy.Gold += amount;
                        _killReceipts[batchId] = balance = Economy.Gold;
                    }
                    // Use Nakama's documented `balance` field; the core test helper only
                    // needs reward amounts and doesn't model this push contract.
                    string response = JsonSerializer.Serialize(new
                    {
                        success = true, status = "granted", balance,
                        granted = new { gold = amount }, catalog_version = root.GetProperty("catalog_version").GetInt64(),
                    });
                    return new HttpResponseMessage(HttpStatusCode.OK)
                    {
                        Content = new StringContent(JsonSerializer.Serialize(new { payload = response })),
                    };
                }
            }
            return await base.SendAsync(request, ct);
        }
    }

    private static async Task<ServerPush> ReadPushAsync(V3ServerHarness.Client client, uint opcode)
    {
        using var deadline = new CancellationTokenSource(TimeSpan.FromSeconds(10));
        while (true)
        {
            Envelope? envelope = await WireProtocol.DecodeAsync(client.Stream, deadline.Token);
            Assert.NotNull(envelope);
            if (envelope.Type != (uint)MsgType.ServerPush) continue;
            var push = WireProtocol.GetPayload<ServerPush>(envelope);
            if (push.Opcode == opcode) return push;
        }
    }

    [Fact]
    public async Task ExperienceRaisesWorldLevelAndLevelSurvivesAReconnect()
    {
        var store = new MemoryCharacterStore();
        await using (var first = await Fixture.StartAsync(curve: true, store: store))
        {
            using var client = await first.JoinAsync();
            Assert.Equal(1, first.Level());
            Assert.True((await first.GrantExperienceAsync(100)).Applied);
            Assert.Equal(2, first.Level());
            var push = await ReadPushAsync(client, GameplayOpcodes.ResourcesChanged);
            Assert.True(ResourcesChanged.TryRead(push.Payload.Span, out var changed));
            Assert.Equal(100, Assert.Single(changed!.Balances).Amount);
            Assert.True(await first.Host.Server.SavePlayerNowAsync("user"));
            Assert.Equal(2, (await store.LoadCharacterAsync("char", "user", default))!.Level);
        }
        // New host and connection: no in-memory core level cache or held entity survives.
        await using var second = await Fixture.StartAsync(curve: true, store: store, seedCharacter: false);
        using var reconnected = await second.JoinAsync();
        Assert.Equal(2, second.Level());
        Assert.Equal(100, (await store.ListCurrenciesAsync("char", default))["experience"]);
    }

    [Fact]
    public async Task JoinDerivesLevelFromExperienceEvenWhenTheSavedLevelIsStale()
    {
        await using var fixture = await Fixture.StartAsync(curve: true, experience: 200, savedLevel: 1);
        using var client = await fixture.JoinAsync();
        Assert.Equal(3, fixture.Level());
    }

    [Fact]
    public async Task SeedWithoutALevelCurvePreservesTheSavedLevel()
    {
        await using var fixture = await Fixture.StartAsync(experience: 200, savedLevel: 7);
        using var client = await fixture.JoinAsync();
        Assert.Equal(7, fixture.Level());
    }

    [Fact]
    public async Task CatalogSwapPushesVersionAndContentHashToEveryProtocolThreeConnection()
    {
        await using var fixture = await Fixture.StartAsync();
        using var first = await fixture.JoinAsync();
        using var second = await fixture.JoinAsync("other");
        using var legacy = await fixture.JoinAsync("legacy", 2);
        var old = fixture.Catalog.Current;
        Assert.True(fixture.Catalog.Stage(new CatalogSnapshot(1, "catalog-1", CatalogSource.Nakama,
            old.Catalog, old.Content, old.Loot, old.ContentBytes, "content-1")));
        foreach (var client in new[] { first, second })
        {
            var push = await ReadPushAsync(client, GameplayOpcodes.CatalogVersionChanged);
            Assert.True(CatalogVersionChanged.TryRead(push.Payload.Span, out var changed));
            Assert.Equal(1UL, changed!.Version);
            Assert.Equal("content-1", changed.ContentHash);
        }
        // A pong is ordered behind any incorrectly enqueued control push.
        await legacy.SendAsync(WireProtocol.NewEnvelope(MsgType.Ping, new PingMessage(), legacy.Encoding));
        var skipped = new List<Envelope>();
        await legacy.ReadUntilAsync(MsgType.Pong, skipped: skipped);
        Assert.DoesNotContain(skipped, envelope => envelope.Type == (uint)MsgType.ServerPush
            && WireProtocol.GetPayload<ServerPush>(envelope).Opcode == GameplayOpcodes.CatalogVersionChanged);
    }

    [Fact]
    public async Task SeedKillUsesMobTypeV2AndGrantsTenGoldWithoutExperience()
    {
        await using var fixture = await Fixture.StartAsync();
        using var client = await fixture.JoinAsync();
        fixture.Host.Server.World.AddEntity(new EntityState
        {
            Id = "mob-test", Type = "mob", Hp = 0, MaxHp = 1, Position = new Vec2(1, 0),
        });
        fixture.Host.Server.World.UpdateComponents(writer =>
        {
            var target = writer.Resolve("mob-test");
            var killer = writer.Resolve("user");
            var killerState = writer.Compose(killer);
            fixture.Host.Server.Combat.Kill(writer, target, writer.IdRefOf(target).Stable, "user",
                writer.IdRefOf(killer).Stable, killerState, 1);
        });
        await fixture.Host.Server.FlushKillRewardsAsync();
        string payload;
        lock (fixture.Handler.KillPayloads) payload = Assert.Single(fixture.Handler.KillPayloads);
        using var json = JsonDocument.Parse(payload);
        Assert.Equal(1, json.RootElement.GetProperty("kills_by_type").GetProperty("mob").GetInt64());
        Assert.Equal(0, json.RootElement.GetProperty("catalog_version").GetInt64());
        Assert.False(json.RootElement.TryGetProperty("kills", out _));
        Assert.Equal(110, fixture.Handler.Economy.Gold);
        Assert.Equal(0, (await fixture.Store.LoadCharacterAsync("char", "user", default))!.Xp);
        Assert.Equal(0, (await fixture.Store.ListCurrenciesAsync("char", default)).GetValueOrDefault("experience"));
        var push = await ReadPushAsync(client, GameplayOpcodes.ResourcesChanged);
        Assert.True(ResourcesChanged.TryRead(push.Payload.Span, out var resources));
        var balance = Assert.Single(resources!.Balances);
        Assert.Equal("gold", balance.ResourceId);
        Assert.Equal(110, balance.Amount);
    }

    [Fact]
    public async Task SweepDoesNotOverwriteExperienceFromAnAppliedChangeset()
    {
        await using var fixture = await Fixture.StartAsync(curve: true);
        using var client = await fixture.JoinAsync();
        Assert.True(fixture.Host.Server.Characters.TryGet("user", out var binding));
        Assert.Equal(0, binding.Loaded.Xp);
        Assert.True((await fixture.GrantExperienceAsync(100)).Applied);
        await fixture.Host.Server.SaveAllPlayersNowAsync();
        var saved = await fixture.Store.LoadCharacterAsync("char", "user", default);
        Assert.Equal(100, saved!.Xp);
        Assert.Equal(2, saved.Level);
        Assert.Equal(100, (await fixture.Store.ListCurrenciesAsync("char", default))["experience"]);
    }

    [Fact]
    public async Task BuyProducesExactlyOneResourcesChangedPush()
    {
        await using var fixture = await Fixture.StartAsync(shop: true);
        using var client = await fixture.JoinAsync();
        var (result, pushes) = await client.CommandAsync(GameplayOpcodes.Buy,
            new BuyRequest { VendorId = "shop", OfferId = "pelt" }.ToByteArray());
        Assert.True(result.Ok, result.Error);
        var push = Assert.Single(pushes, p => p.Opcode == GameplayOpcodes.ResourcesChanged);
        Assert.True(ResourcesChanged.TryRead(push.Payload.Span, out var resources));
        Assert.Equal(90, Assert.Single(resources!.Balances).Amount);
        Assert.Equal("wolf_pelt", Assert.Single(resources.Items).ItemId);
        // A following command is a control-lane barrier that catches delayed duplicates.
        var (_, later) = await client.CommandAsync(GameplayOpcodes.Inventory, Array.Empty<byte>());
        Assert.DoesNotContain(later, p => p.Opcode == GameplayOpcodes.ResourcesChanged);
        Assert.Equal(90, fixture.Handler.Economy.Gold);
        Assert.Single(await fixture.Store.ListItemsAsync("char", default));
    }

    [Fact]
    public async Task HostPassesStoreBagCapacityToCoreBeforeAccountDebit()
    {
        await using var fixture = await Fixture.StartAsync(shop: true, bagCapacity: 0);
        using var client = await fixture.JoinAsync();
        var (result, pushes) = await client.CommandAsync(GameplayOpcodes.Buy,
            new BuyRequest { VendorId = "shop", OfferId = "pelt" }.ToByteArray());
        Assert.False(result.Ok);
        Assert.Equal(GameplayErrors.InventoryFull, result.Error);
        Assert.Equal(100, fixture.Handler.Economy.Gold);
        Assert.Empty(fixture.Handler.Economy.Requests);
        Assert.Empty(pushes);
    }

    [Fact]
    public async Task JoinCreatesNewCharacterBeforePullingAndAcknowledgingDelivery()
    {
        await using var fixture = await Fixture.StartAsync(seedCharacter: false);
        fixture.Handler.Economy.Deliveries.Add(new()
        {
            DeliveryId = "delivery.join", UserId = "user", CharacterId = "char",
            Entries = new() { new ResourceEntry("experience", 25) }, Reason = "delivery", CatalogVersion = 0,
        });
        using var client = await fixture.JoinAsync();
        var push = await ReadPushAsync(client, GameplayOpcodes.ResourcesChanged);
        Assert.True(ResourcesChanged.TryRead(push.Payload.Span, out var resources));
        Assert.Equal("delivery.join", resources!.OperationId);
        Assert.Equal(25, Assert.Single(resources.Balances).Amount);
        await fixture.Host.WaitForAsync(() => fixture.Handler.Economy.Acks == 1, "delivery acknowledged");
        Assert.Equal(25, (await fixture.Store.LoadCharacterAsync("char", "user", default))!.Xp);
    }

    [Fact]
    public async Task BootStartsReconciliationOfTheConfiguredOutbox()
    {
        var outbox = new MemoryEconomyOutbox();
        var old = DateTimeOffset.UtcNow - TimeSpan.FromMinutes(1);
        Assert.True(await outbox.InsertAsync(new("gs.boot.pending", "char", "user", "test", 0,
            new(Array.Empty<CharacterEntry>(), new[] { new ResourceEntry("gold", 5) }),
            "pending", "account", CreatedAt: old, UpdatedAt: old)));
        await using var fixture = await Fixture.StartAsync(outbox: outbox);
        await fixture.Host.WaitForAsync(() => fixture.Handler.Economy.AppliedIds.Count == 1, "boot reconciliation");
        // Shutdown waits for recovery to settle before returning.
        await fixture.Host.Server.ShutdownAsync();
        Assert.Equal("done", (await outbox.GetAsync("gs.boot.pending"))!.State);
        Assert.Equal(105, fixture.Handler.Economy.Gold);
        Assert.Equal("gs.boot.pending", Assert.Single(fixture.Handler.Economy.AppliedIds));
        Assert.Equal(0, await outbox.CountPendingAsync());
    }

    [Fact]
    public async Task CharacterChangesetsWorkWhenTheNakamaHopIsDisabled()
    {
        await using var fixture = await Fixture.StartAsync(curve: true, accountEnabled: false);
        using var client = await fixture.JoinAsync();
        Assert.True((await fixture.GrantExperienceAsync(100)).Applied);
        Assert.Equal(2, fixture.Level());
        var push = await ReadPushAsync(client, GameplayOpcodes.ResourcesChanged);
        Assert.True(ResourcesChanged.TryRead(push.Payload.Span, out var resources));
        Assert.Equal(100, Assert.Single(resources!.Balances).Amount);
        Assert.Empty(fixture.Handler.Economy.Requests);
    }
}
