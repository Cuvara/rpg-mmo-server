using System.Net;
using System.Text;
using System.Text.Json;
using GameServer.Content;
using GameServer.Economy;
using GameServer.Nakama;
using Microsoft.Extensions.Logging.Abstractions;
using Shared.GameLogic.Content;

namespace GameServer.Tests.Economy;

internal sealed class EconomyTestRig : IDisposable
{
    internal readonly ManualClock Clock = new();
    internal readonly RecordingCharacters Characters;
    internal readonly MemoryEconomyOutbox Outbox;
    internal readonly EconomyHandler Handler = new();
    internal readonly NakamaClient Nakama;
    internal readonly GameMetrics Metrics = new("test", "economy-tests-" + Guid.NewGuid().ToString("N"));
    internal CatalogSnapshot Snapshot;
    internal EconomyCore Core;

    internal EconomyTestRig(long experienceCap = 200, int bagCapacity = int.MaxValue, bool curve = false)
    {
        Characters = new(bagCapacity);
        Outbox = new(Clock);
        Nakama = new("http://localhost", "key", NullLogger.Instance, Handler);
        var seed = CatalogSnapshotFactory.LoadSeed(ContentLoader.ResolveDefaultDirectory()!);
        var catalog = new EconomyCatalog(EconomyCatalog.SchemaV1, "en",
            new[]
            {
                new CurrencyDefinition("gold", Text("Gold"), CurrencyHolder.Account, CurrencyKind.Soft),
                new CurrencyDefinition("experience", Text("Experience"), CurrencyHolder.Character, CurrencyKind.Progression, experienceCap)
            }, seed.Catalog.Items,
            new[] { new RewardTableDefinition("default", new[] { "*" }, new[] { new ResourceEntry("gold", 10) }) },
            levelCurve: curve ? new LevelCurve("experience", new long[] { 0, 100, 200 }) : null);
        Snapshot = new(1, "test", CatalogSource.Nakama, catalog, seed.Content, seed.Loot, seed.ContentBytes, seed.ContentHash);
        Core = NewCore();
    }

    internal EconomyCore NewCore(IEconomyOutbox? outbox = null) => new(Characters, outbox ?? Outbox, Nakama,
        () => Snapshot, NullLogger.Instance, Metrics, Characters.BagCapacity, Clock);

    internal Task InitializeAsync(long experience = 0) => Characters.Inner.SaveCharacterAsync(
        new("char", "user", "map", 0, 0, 0, 0, 100, 100, 1, experience), default);

    internal Changeset Buy(string operation = "gs.buy.test") => new(operation, "user", "char", "vendor_buy",
        new ResourceEntry[] { new("gold", -50), new("minor_health_potion", 1) });
    internal Changeset Sell(string operation = "gs.sell.test") => new(operation, "user", "char", "vendor_sell",
        new ResourceEntry[] { new("minor_health_potion", -1), new("gold", 20) });
    internal Task<ChangesetOutcome> ApplyAsync(Changeset changeset) => Core.ApplyAsync(changeset, Snapshot, ApplyOptions.Default);
    internal async Task ReconcileAsync(EconomyCore? core = null)
    {
        Clock.Advance(TimeSpan.FromSeconds(61));
        await using var reconciler = new EconomyReconciler(core ?? Core, Outbox, NullLogger.Instance, Metrics, Clock);
        await reconciler.ReconcileAsync();
    }

    internal void PublishExperienceRewards(long delta = 10)
    {
        var previous = Snapshot;
        var catalog = new EconomyCatalog(EconomyCatalog.SchemaV1, "en", previous.Catalog.Currencies, previous.Catalog.Items,
            new[] { new RewardTableDefinition("default", new[] { "*" }, new ResourceEntry[] { new("gold", 10), new("experience", delta) }) },
            levelCurve: previous.Catalog.LevelCurve);
        Snapshot = new(previous.Version + 1, "published", CatalogSource.Nakama, catalog, previous.Content,
            previous.Loot, previous.ContentBytes, previous.ContentHash);
    }

    internal static LocalizedText Text(string text) => new(new Dictionary<string, string> { ["en"] = text });
    public void Dispose() { Nakama.Dispose(); Metrics.Dispose(); }
}

internal sealed class ManualClock : TimeProvider
{
    private DateTimeOffset _now = new(2026, 11, 26, 0, 0, 0, TimeSpan.Zero);
    public override DateTimeOffset GetUtcNow() => _now;
    internal void Advance(TimeSpan duration) => _now += duration;
}

internal sealed class RecordingCharacters : ICharacterStore
{
    internal readonly MemoryCharacterStore Inner;
    internal readonly int BagCapacity;
    internal readonly List<CharacterChangeset> Requests = new();
    internal readonly List<string> AppliedIds = new();
    internal Func<CharacterChangeset, CharacterChangesetResult?>? Refusal;
    internal bool TimeoutAfterNextApply;
    internal bool TimeoutBeforeNextApply;

    internal RecordingCharacters(int bagCapacity)
    {
        BagCapacity = bagCapacity;
        Inner = new(bagCapacity: bagCapacity);
    }

    public async Task<CharacterChangesetResult> ApplyCharacterChangesetAsync(CharacterChangeset cs, CancellationToken ct)
    {
        Requests.Add(cs);
        if (TimeoutBeforeNextApply) { TimeoutBeforeNextApply = false; throw new IOException("unavailable"); }
        var refusal = Refusal?.Invoke(cs);
        if (refusal is not null) return refusal;
        var result = await Inner.ApplyCharacterChangesetAsync(cs, ct);
        if (result.Status == ChangesetStatus.Applied) AppliedIds.Add(cs.OperationId);
        if (TimeoutAfterNextApply) { TimeoutAfterNextApply = false; throw new IOException("response lost after commit"); }
        return result;
    }
    internal static CharacterChangesetResult Refused(string reason) => new(ChangesetStatus.Refused, reason, null,
        new Dictionary<string, long>(), Array.Empty<CharacterItem>());
    public Task<CharacterState?> LoadCharacterAsync(string characterId, string userId, CancellationToken ct) => Inner.LoadCharacterAsync(characterId, userId, ct);
    public Task SaveCharacterAsync(CharacterState state, CancellationToken ct) => Inner.SaveCharacterAsync(state, ct);
    public Task<IReadOnlyDictionary<string, long>> ListCurrenciesAsync(string characterId, CancellationToken ct) => Inner.ListCurrenciesAsync(characterId, ct);
    public Task SaveCurrenciesAsync(string characterId, IReadOnlyDictionary<string, long> balances, CancellationToken ct) => Inner.SaveCurrenciesAsync(characterId, balances, ct);
    public Task<IReadOnlyList<CharacterItem>> ListItemsAsync(string characterId, CancellationToken ct) => Inner.ListItemsAsync(characterId, ct);
    public Task<ItemGrantResult> GrantItemAsync(string grantId, string characterId, string itemId, int quantity, CancellationToken ct) => Inner.GrantItemAsync(grantId, characterId, itemId, quantity, ct);
    public Task<ItemConsumeResult> ConsumeItemAsync(string grantId, string characterId, string instanceId, int quantity, CancellationToken ct) => Inner.ConsumeItemAsync(grantId, characterId, instanceId, quantity, ct);
    public Task<CharacterItem> EquipItemAsync(string characterId, string instanceId, string slot, CancellationToken ct) => Inner.EquipItemAsync(characterId, instanceId, slot, ct);
    public Task<CharacterItem> UnequipItemAsync(string characterId, string instanceId, CancellationToken ct) => Inner.UnequipItemAsync(characterId, instanceId, ct);
    public Task<CharacterItem> MoveItemAsync(string characterId, string instanceId, int bagIndex, CancellationToken ct) => Inner.MoveItemAsync(characterId, instanceId, bagIndex, ct);
}

internal sealed class EconomyHandler : HttpMessageHandler
{
    internal long Gold = 100;
    internal long GoldCap;
    internal readonly List<string> AppliedIds = new();
    internal readonly List<(string Operation, long Delta)> Requests = new();
    internal readonly Dictionary<string, long> Receipts = new(StringComparer.Ordinal);
    internal readonly List<EconomyDelivery> Deliveries = new();
    internal int Acks;
    internal int AckFailures;
    internal int UnknownBeforeApply;
    internal Func<string, bool>? TimeoutAfterApply;
    internal Action<string>? AfterApply;

    protected override async Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken ct)
    {
        using var outer = JsonDocument.Parse(await request.Content!.ReadAsStringAsync(ct));
        using var payload = JsonDocument.Parse(outer.RootElement.GetString()!);
        var root = payload.RootElement;
        string path = request.RequestUri!.AbsolutePath;
        if (path.EndsWith("delivery_list_pending")) return Reply(new { deliveries = Deliveries.Select(d => new
        {
            delivery_id = d.DeliveryId, user_id = d.UserId, character_id = d.CharacterId,
            entries = d.Entries.Select(e => new { resource_id = e.ResourceId, delta = e.Delta }),
            reason = d.Reason, catalog_version = d.CatalogVersion
        }), cursor = "" });
        if (path.EndsWith("delivery_ack"))
        {
            Acks++;
            if (AckFailures-- > 0) throw new TaskCanceledException("ack response lost");
            Deliveries.RemoveAll(d => d.DeliveryId == root.GetProperty("delivery_id").GetString());
            return Reply(new { success = true, replayed = false });
        }
        if (path.EndsWith("reward_kills"))
        {
            long kills = root.GetProperty("kills_by_type").EnumerateObject().Sum(p => p.Value.GetInt64());
            Gold += kills * 10;
            return Reply(new { status = "granted", gold_balance = Gold, granted = new { gold = kills * 10 }, catalog_version = 0 });
        }
        string operation = root.GetProperty("operation_id").GetString()!;
        long delta = root.GetProperty("entries").EnumerateArray().Sum(e => e.GetProperty("delta").GetInt64());
        Requests.Add((operation, delta));
        if (UnknownBeforeApply-- > 0) throw new HttpRequestException("offline");
        bool replayed = Receipts.TryGetValue(operation, out long after);
        if (!replayed)
        {
            if (Gold + delta < 0) return Error("insufficient_balance: gold");
            if (GoldCap > 0 && Gold + delta > GoldCap) return Error("cap_exceeded: gold");
            Gold += delta;
            after = Gold;
            Receipts[operation] = after;
            AppliedIds.Add(operation);
            AfterApply?.Invoke(operation);
        }
        if (TimeoutAfterApply?.Invoke(operation) == true) throw new TaskCanceledException("response lost after commit");
        return Reply(new { success = true, replayed, operation_id = operation, balances = new { gold = after } });
    }

    private static HttpResponseMessage Reply<T>(T payload) => new(HttpStatusCode.OK)
    {
        Content = new StringContent(JsonSerializer.Serialize(new { payload = JsonSerializer.Serialize(payload) }), Encoding.UTF8, "application/json")
    };
    private static HttpResponseMessage Error(string message) => new(HttpStatusCode.BadRequest)
    {
        Content = new StringContent(JsonSerializer.Serialize(new { code = 9, message }))
    };
}

internal sealed class CrashOutbox(IEconomyOutbox inner, bool afterStateWrite) : IEconomyOutbox
{
    private bool _crash = true;
    public Task<EconomyOp?> GetAsync(string operationId, CancellationToken ct = default) => inner.GetAsync(operationId, ct);
    public Task<bool> InsertAsync(EconomyOp op, CancellationToken ct = default) => inner.InsertAsync(op, ct);
    public Task<EconomyOp?> TryClaimAsync(string operationId, TimeSpan lease, CancellationToken ct = default) => inner.TryClaimAsync(operationId, lease, ct);
    public Task<IReadOnlyList<EconomyOp>> ClaimDueAsync(DateTimeOffset olderThan, TimeSpan lease, int max, CancellationToken ct = default) => inner.ClaimDueAsync(olderThan, lease, max, ct);
    public Task<long> CountPendingAsync(CancellationToken ct = default) => inner.CountPendingAsync(ct);
    public async Task UpdateStateAsync(string operationId, string state, string? lastError, bool compensated, CancellationToken ct = default)
    {
        if (_crash && state == "debited")
        {
            _crash = false;
            if (afterStateWrite) await inner.UpdateStateAsync(operationId, state, lastError, compensated, ct);
            throw new IOException("process stopped between stores");
        }
        await inner.UpdateStateAsync(operationId, state, lastError, compensated, ct);
    }
}
