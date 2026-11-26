using Microsoft.Extensions.Logging.Abstractions;
using Npgsql;
using Shared.GameLogic.Content;

namespace GameServer.Tests.Persistence;

/// <summary>The same atomicity and idempotency contract runs against both stores.</summary>
public abstract class EconomyPersistenceContract : IAsyncLifetime
{
    protected abstract void SkipUnlessAvailable(string name);
    protected abstract Task<(ICharacterStore Store, IEconomyOutbox Outbox)> CreateAsync(int capacity = int.MaxValue);
    public virtual Task InitializeAsync() => Task.CompletedTask;
    public virtual Task DisposeAsync() => Task.CompletedTask;

    protected static CharacterState State(string id = "char") => new(id, "owner", "map_01", 1, 2, 0, 0, 80, 100, 1, 5);
    protected static CharacterChangeset Change(string operation, params CharacterEntry[] entries)
        => new(operation, "char", "test", 7, entries);
    protected static CharacterEntry Currency(long delta, long cap = 0) => new("experience", delta, false, cap, 0);
    protected static CharacterEntry Item(long delta, string? instance = null) => new("potion", delta, true, 0, 3, instance);
    protected static EconomyOp Operation(string id = "operation") => new(id, "char", "owner", "buy", 7,
        new EconomyOpChangeset([Item(2)], [new ResourceEntry("gold", -10)]), "pending", "account");

    [SkippableFact]
    public async Task ApplyAndReplay_ReturnOriginalResult_DespiteLaterChanges()
    {
        SkipUnlessAvailable(nameof(ApplyAndReplay_ReturnOriginalResult_DespiteLaterChanges));
        var (store, _) = await CreateAsync();
        await store.SaveCharacterAsync(State(), default);
        var cs = Change("reward", Currency(9_000_000_000), Item(4));
        var result = await store.ApplyCharacterChangesetAsync(cs, default);
        Assert.Equal(ChangesetStatus.Applied, result.Status);
        Assert.Equal(9_000_000_005, result.Balances["experience"]);
        Assert.Equal(new[] { 1, 3 }, result.ChangedItems.Select(i => i.Quantity).Order().ToArray());
        await store.ApplyCharacterChangesetAsync(Change("later", Currency(10), Item(-1)), default);

        var replay = await store.ApplyCharacterChangesetAsync(cs, default);
        Assert.Equal(ChangesetStatus.Replayed, replay.Status);
        Assert.Equal(result.Balances.OrderBy(b => b.Key), replay.Balances.OrderBy(b => b.Key));
        Assert.Equal(result.ChangedItems, replay.ChangedItems);
        Assert.Equal(9_000_000_015, (await store.ListCurrenciesAsync("char", default))["experience"]);
        Assert.Equal(3, (await store.ListItemsAsync("char", default)).Sum(i => i.Quantity));
    }

    [SkippableTheory]
    [InlineData("entries")]
    [InlineData("reason")]
    [InlineData("version")]
    [InlineData("character")]
    public async Task ReusedIdWithDifferentPayload_IsRefused(string difference)
    {
        SkipUnlessAvailable(nameof(ReusedIdWithDifferentPayload_IsRefused));
        var (store, _) = await CreateAsync();
        await store.SaveCharacterAsync(State(), default);
        await store.SaveCharacterAsync(State("other"), default);
        var original = Change("reward", Currency(10));
        await store.ApplyCharacterChangesetAsync(original, default);
        var reused = difference switch
        {
            "entries" => original with { Entries = [Currency(11)] },
            "reason" => original with { Reason = "different" },
            "version" => original with { CatalogVersion = 8 },
            _ => original with { CharacterId = "other" }
        };
        var result = await store.ApplyCharacterChangesetAsync(reused, default);
        Assert.Equal(ChangesetStatus.Refused, result.Status);
        Assert.Equal("operation_id_reused", result.RefusalReason);
        Assert.Equal(15, (await store.LoadCharacterAsync("char", "owner", default))!.Xp);
        Assert.Equal(5, (await store.LoadCharacterAsync("other", "owner", default))!.Xp);
    }

    [SkippableTheory]
    [InlineData(-6L, 0L, "insufficient_balance")]
    [InlineData(6L, 10L, "cap_exceeded")]
    [InlineData(long.MaxValue, 0L, "cap_exceeded")]
    [InlineData(long.MinValue, 0L, "insufficient_balance")]
    public async Task CurrencyRefusal_MovesNothing(long delta, long cap, string reason)
    {
        SkipUnlessAvailable(nameof(CurrencyRefusal_MovesNothing));
        var (store, _) = await CreateAsync();
        await store.SaveCharacterAsync(State(), default);
        var result = await store.ApplyCharacterChangesetAsync(Change("refused", Item(1), Currency(delta, cap)), default);
        Assert.Equal(ChangesetStatus.Refused, result.Status);
        Assert.Equal(reason, result.RefusalReason);
        Assert.Equal("experience", result.RefusalResource);
        Assert.Empty(result.Balances);
        Assert.Empty(result.ChangedItems);
        Assert.Empty(await store.ListItemsAsync("char", default));
        Assert.Equal(5, (await store.LoadCharacterAsync("char", "owner", default))!.Xp);
        // Refusals leave no successful receipt; retry can succeed after conditions change.
        Assert.Equal(ChangesetStatus.Applied,
            (await store.ApplyCharacterChangesetAsync(Change("refused", Currency(1)), default)).Status);
    }

    [SkippableFact]
    public async Task ItemRefusal_RollsBackCurrencyAndOtherItemChanges()
    {
        SkipUnlessAvailable(nameof(ItemRefusal_RollsBackCurrencyAndOtherItemChanges));
        var (store, _) = await CreateAsync();
        await store.SaveCharacterAsync(State(), default);
        await store.ApplyCharacterChangesetAsync(Change("initial", Item(2)), default);
        var result = await store.ApplyCharacterChangesetAsync(Change("too-many", Currency(10),
            new("other-item", 1, true, 0, 1), Item(-3)), default);
        Assert.Equal("insufficient_balance", result.RefusalReason);
        Assert.Equal("potion", result.RefusalResource);
        Assert.Equal(2, Assert.Single(await store.ListItemsAsync("char", default)).Quantity);
        Assert.Equal(5, (await store.LoadCharacterAsync("char", "owner", default))!.Xp);
    }

    [SkippableFact]
    public async Task InventoryFull_IsAtomic_AndExistingStackSpaceIsUsable()
    {
        SkipUnlessAvailable(nameof(InventoryFull_IsAtomic_AndExistingStackSpaceIsUsable));
        var (store, _) = await CreateAsync(capacity: 1);
        await store.SaveCharacterAsync(State(), default);
        await store.ApplyCharacterChangesetAsync(Change("initial", Item(2)), default);
        var refused = await store.ApplyCharacterChangesetAsync(Change("full", Currency(10), Item(2)), default);
        Assert.Equal("inventory_full", refused.RefusalReason);
        Assert.Equal("potion", refused.RefusalResource);
        Assert.Equal(2, Assert.Single(await store.ListItemsAsync("char", default)).Quantity);
        Assert.Equal(5, (await store.LoadCharacterAsync("char", "owner", default))!.Xp);
        var filled = await store.ApplyCharacterChangesetAsync(Change("fill", Item(1)), default);
        Assert.Equal(ChangesetStatus.Applied, filled.Status);
        Assert.Equal(3, Assert.Single(await store.ListItemsAsync("char", default)).Quantity);
    }

    [SkippableFact]
    public async Task ConsumeNamedStackFirst_ThenOtherBagStacks_NeverEquipment()
    {
        SkipUnlessAvailable(nameof(ConsumeNamedStackFirst_ThenOtherBagStacks_NeverEquipment));
        var (store, _) = await CreateAsync();
        await store.SaveCharacterAsync(State(), default);
        await store.ApplyCharacterChangesetAsync(Change("initial", Item(9)), default);
        var stacks = (await store.ListItemsAsync("char", default)).OrderBy(i => i.BagIndex).ToArray();
        await store.EquipItemAsync("char", stacks[0].InstanceId, "main_hand", default);
        var result = await store.ApplyCharacterChangesetAsync(Change("consume", Item(-4, stacks[2].InstanceId)), default);
        Assert.Equal(0, result.ChangedItems.Single(i => i.InstanceId == stacks[2].InstanceId).Quantity);
        Assert.Equal(2, result.ChangedItems.Single(i => i.InstanceId == stacks[1].InstanceId).Quantity);
        var remaining = await store.ListItemsAsync("char", default);
        Assert.Equal(3, remaining.Single(i => i.Container == ItemContainer.Equipped).Quantity);
        var refused = await store.ApplyCharacterChangesetAsync(Change("consume-equipped", Item(-3, stacks[0].InstanceId)), default);
        Assert.Equal("insufficient_balance", refused.RefusalReason);
        Assert.Equal(5, (await store.ListItemsAsync("char", default)).Sum(i => i.Quantity));
    }

    [SkippableFact]
    public async Task DebitFreesBagSpaceBeforeCredit_RegardlessOfEntryOrder()
    {
        SkipUnlessAvailable(nameof(DebitFreesBagSpaceBeforeCredit_RegardlessOfEntryOrder));
        var (store, _) = await CreateAsync(capacity: 1);
        await store.SaveCharacterAsync(State(), default);
        await store.ApplyCharacterChangesetAsync(Change("initial", Item(1)), default);
        var result = await store.ApplyCharacterChangesetAsync(Change("exchange",
            new("other-item", 1, true, 0, 1), Item(-1)), default);
        Assert.Equal(ChangesetStatus.Applied, result.Status);
        Assert.Equal("other-item", Assert.Single(await store.ListItemsAsync("char", default)).ItemId);
        Assert.Contains(result.ChangedItems, i => i.Quantity == 0 && i.ItemId == "potion");
    }

    [SkippableFact]
    public async Task ExperienceChangeset_SurvivesStaleSaveSweepAndReload()
    {
        SkipUnlessAvailable(nameof(ExperienceChangeset_SurvivesStaleSaveSweepAndReload));
        var (store, _) = await CreateAsync();
        await store.SaveCharacterAsync(State(), default);
        var stale = (await store.LoadCharacterAsync("char", "owner", default))!;
        await store.ApplyCharacterChangesetAsync(Change("experience", Currency(100)), default);
        await store.SaveCharacterAsync(stale with { X = 99, Hp = 2 }, default);
        Assert.Equal(105, (await store.ListCurrenciesAsync("char", default))["experience"]);
        var loaded = (await store.LoadCharacterAsync("char", "owner", default))!;
        Assert.Equal(105, loaded.Xp);
        Assert.Equal(99, loaded.X);
        Assert.Equal(2, loaded.Hp);
    }

    [SkippableFact]
    public async Task ConcurrentIdenticalChangesets_ApplyExactlyOnce()
    {
        SkipUnlessAvailable(nameof(ConcurrentIdenticalChangesets_ApplyExactlyOnce));
        var (store, _) = await CreateAsync();
        await store.SaveCharacterAsync(State(), default);
        var cs = Change("concurrent", Currency(10), Item(1));
        var results = await Task.WhenAll(Enumerable.Range(0, 8)
            .Select(_ => Task.Run(() => store.ApplyCharacterChangesetAsync(cs, default))));
        Assert.Single(results, r => r.Status == ChangesetStatus.Applied);
        Assert.Equal(7, results.Count(r => r.Status == ChangesetStatus.Replayed));
        Assert.Equal(15, (await store.LoadCharacterAsync("char", "owner", default))!.Xp);
        Assert.Equal(1, Assert.Single(await store.ListItemsAsync("char", default)).Quantity);
    }

    [SkippableFact]
    public async Task ConcurrentDistinctChangesets_DoNotLoseUpdates()
    {
        SkipUnlessAvailable(nameof(ConcurrentDistinctChangesets_DoNotLoseUpdates));
        var (store, _) = await CreateAsync();
        await store.SaveCharacterAsync(State(), default);
        var results = await Task.WhenAll(Enumerable.Range(0, 8)
            .Select(i => Task.Run(() => store.ApplyCharacterChangesetAsync(Change($"reward-{i}", Currency(1)), default))));
        Assert.All(results, r => Assert.Equal(ChangesetStatus.Applied, r.Status));
        Assert.Equal(13, (await store.LoadCharacterAsync("char", "owner", default))!.Xp);
    }

    [SkippableFact]
    public async Task ConcurrentReuseAcrossCharacters_HasOneWinner()
    {
        SkipUnlessAvailable(nameof(ConcurrentReuseAcrossCharacters_HasOneWinner));
        var (store, _) = await CreateAsync();
        await store.SaveCharacterAsync(State(), default);
        await store.SaveCharacterAsync(State("other"), default);
        var cs = Change("same-id", Currency(10));
        var results = await Task.WhenAll(
            Task.Run(() => store.ApplyCharacterChangesetAsync(cs, default)),
            Task.Run(() => store.ApplyCharacterChangesetAsync(cs with { CharacterId = "other" }, default)));
        Assert.Single(results, r => r.Status == ChangesetStatus.Applied);
        Assert.Single(results, r => r.RefusalReason == "operation_id_reused");
        Assert.Equal(20, (await store.LoadCharacterAsync("char", "owner", default))!.Xp
            + (await store.LoadCharacterAsync("other", "owner", default))!.Xp);
    }

    [SkippableFact]
    public async Task UnknownCharacter_ThrowsCharacterNotFound()
    {
        SkipUnlessAvailable(nameof(UnknownCharacter_ThrowsCharacterNotFound));
        var (store, _) = await CreateAsync();
        var error = await Assert.ThrowsAsync<CharacterStoreException>(() =>
            store.ApplyCharacterChangesetAsync(Change("missing", Currency(1)), default));
        Assert.Equal(CharacterStoreError.CharacterNotFound, error.Error);
    }

    [SkippableFact]
    public async Task Outbox_InsertIsIdempotent_AndPayloadReuseConflicts()
    {
        SkipUnlessAvailable(nameof(Outbox_InsertIsIdempotent_AndPayloadReuseConflicts));
        var (_, outbox) = await CreateAsync();
        var op = Operation();
        Assert.True(await outbox.InsertAsync(op));
        Assert.False(await outbox.InsertAsync(op));
        var error = await Assert.ThrowsAsync<InvalidOperationException>(() => outbox.InsertAsync(op with { UserId = "other" }));
        Assert.Contains("operation_id_reused", error.Message);
        Assert.Equal(1, await outbox.CountPendingAsync());
        var claimed = (await outbox.TryClaimAsync(op.OperationId, TimeSpan.FromMinutes(1)))!;
        Assert.Equal("gold", Assert.Single(claimed.Changeset.AccountEntries).ResourceId);
        Assert.Equal(-10, Assert.Single(claimed.Changeset.AccountEntries).Delta);
        Assert.Equal(Item(2), Assert.Single(claimed.Changeset.CharacterEntries));
    }

    [SkippableFact]
    public async Task Outbox_ClaimSkipsLeasedRows_AndStateUpdateReleasesLease()
    {
        SkipUnlessAvailable(nameof(Outbox_ClaimSkipsLeasedRows_AndStateUpdateReleasesLease));
        var (_, outbox) = await CreateAsync();
        await outbox.InsertAsync(Operation("first"));
        await outbox.InsertAsync(Operation("second"));
        var first = (await outbox.TryClaimAsync("first", TimeSpan.FromMinutes(1)))!;
        Assert.Equal(1, first.Attempts);
        Assert.NotNull(first.LeaseUntil);
        Assert.Null(await outbox.TryClaimAsync("first", TimeSpan.FromMinutes(1)));
        var due = await outbox.ClaimDueAsync(DateTimeOffset.UtcNow.AddMinutes(1), TimeSpan.FromMinutes(1), 10);
        Assert.Equal("second", Assert.Single(due).OperationId);
        await outbox.UpdateStateAsync("first", "debited", "timeout", false);
        var retry = (await outbox.TryClaimAsync("first", TimeSpan.FromMinutes(1)))!;
        Assert.Equal(2, retry.Attempts);
        Assert.Equal("debited", retry.State);
        Assert.Equal("timeout", retry.LastError);
        await outbox.UpdateStateAsync("first", "failed", "cap_exceeded", true);
        await outbox.UpdateStateAsync("second", "done", null, false);
        Assert.Equal(0, await outbox.CountPendingAsync());
        Assert.Null(await outbox.TryClaimAsync("first", TimeSpan.FromMinutes(1)));
        Assert.Empty(await outbox.ClaimDueAsync(DateTimeOffset.UtcNow.AddMinutes(1), TimeSpan.FromMinutes(1), 10));
        Assert.False(await outbox.InsertAsync(Operation("first"))); // settled rows are never reset by retries
    }

    [SkippableFact]
    public async Task Outbox_DueCutoffAndMaximumAreHonored()
    {
        SkipUnlessAvailable(nameof(Outbox_DueCutoffAndMaximumAreHonored));
        var (_, outbox) = await CreateAsync();
        var yesterday = DateTimeOffset.UtcNow.AddDays(-1);
        await outbox.InsertAsync(Operation("first") with { CreatedAt = yesterday, UpdatedAt = yesterday });
        await outbox.InsertAsync(Operation("second") with { CreatedAt = yesterday, UpdatedAt = yesterday });
        await outbox.InsertAsync(Operation("recent"));
        var claimed = await outbox.ClaimDueAsync(DateTimeOffset.UtcNow.AddHours(-1), TimeSpan.FromMinutes(1), 1);
        Assert.Single(claimed);
        Assert.NotEqual("recent", claimed[0].OperationId);
        Assert.Empty(await outbox.ClaimDueAsync(DateTimeOffset.UtcNow.AddDays(-2), TimeSpan.FromMinutes(1), 10));
        Assert.Empty(await outbox.ClaimDueAsync(DateTimeOffset.UtcNow.AddMinutes(1), TimeSpan.FromMinutes(1), 0));
        Assert.Equal(3, await outbox.CountPendingAsync());
    }

    [SkippableFact]
    public async Task Outbox_ConcurrentClaimsHaveOneWinner()
    {
        SkipUnlessAvailable(nameof(Outbox_ConcurrentClaimsHaveOneWinner));
        var (_, outbox) = await CreateAsync();
        await outbox.InsertAsync(Operation());
        var results = await Task.WhenAll(Enumerable.Range(0, 8)
            .Select(_ => Task.Run(() => outbox.TryClaimAsync("operation", TimeSpan.FromMinutes(1)))));
        Assert.Single(results, r => r is not null);
    }
}

public sealed class MemoryEconomyPersistenceTests : EconomyPersistenceContract
{
    protected override void SkipUnlessAvailable(string name) { }
    protected override Task<(ICharacterStore, IEconomyOutbox)> CreateAsync(int capacity = int.MaxValue)
        => Task.FromResult<(ICharacterStore, IEconomyOutbox)>((new MemoryCharacterStore(bagCapacity: capacity), new MemoryEconomyOutbox()));

    [Fact]
    public async Task ExpiredLease_IsClaimedAgain_WithIncrementedAttempts()
    {
        var clock = new ManualTime();
        var outbox = new MemoryEconomyOutbox(clock);
        await outbox.InsertAsync(Operation());
        await outbox.TryClaimAsync("operation", TimeSpan.FromSeconds(10));
        clock.Now = clock.Now.AddSeconds(11);
        var claimed = Assert.Single(await outbox.ClaimDueAsync(clock.Now, TimeSpan.FromSeconds(10), 1));
        Assert.Equal(2, claimed.Attempts);
        Assert.Equal(clock.Now.AddSeconds(10), claimed.LeaseUntil);
    }

    private sealed class ManualTime : TimeProvider
    {
        internal DateTimeOffset Now = new(2026, 1, 1, 0, 0, 0, TimeSpan.Zero);
        public override DateTimeOffset GetUtcNow() => Now;
    }
}

[Collection(PostgresCollection.Name)]
public sealed class PostgresEconomyPersistenceTests : EconomyPersistenceContract
{
    private readonly PostgresFixture _pg;
    private readonly List<NpgsqlDataSource> _opened = [];
    public PostgresEconomyPersistenceTests(PostgresFixture pg) => _pg = pg;
    protected override void SkipUnlessAvailable(string name) => _pg.SkipUnlessAvailable(name);

    private async Task<NpgsqlDataSource> DatabaseAsync()
    {
        var database = $"economy_{Guid.NewGuid():N}";
        await using (var admin = new NpgsqlConnection(PostgresPlayerStore.BuildConnectionString(_pg.Dsn)))
        {
            await admin.OpenAsync();
            await using var create = new NpgsqlCommand($"CREATE DATABASE {database}", admin);
            await create.ExecuteNonQueryAsync();
        }
        var connection = new NpgsqlConnectionStringBuilder(PostgresPlayerStore.BuildConnectionString(_pg.Dsn)) { Database = database };
        var ds = new NpgsqlDataSourceBuilder(connection.ConnectionString).Build();
        _opened.Add(ds);
        await new Migrator(ds, NullLogger.Instance).ApplyAsync();
        return ds;
    }

    protected override async Task<(ICharacterStore, IEconomyOutbox)> CreateAsync(int capacity = int.MaxValue)
    {
        var ds = await DatabaseAsync();
        return (new PostgresCharacterStore(ds, bagCapacity: capacity), new PostgresEconomyOutbox(ds));
    }

    public override async Task DisposeAsync()
    {
        foreach (var ds in _opened) await ds.DisposeAsync();
    }

    [SkippableFact]
    public async Task FailedReceiptInsert_RollsBackCurrenciesItemsAndLegacyXp()
    {
        SkipUnlessAvailable(nameof(FailedReceiptInsert_RollsBackCurrenciesItemsAndLegacyXp));
        var ds = await DatabaseAsync();
        var store = new PostgresCharacterStore(ds);
        await store.SaveCharacterAsync(State(), default);
        await using (var constraint = ds.CreateCommand("ALTER TABLE character_changesets ADD CHECK (reason <> 'test')"))
            await constraint.ExecuteNonQueryAsync();
        await Assert.ThrowsAsync<InvalidOperationException>(() =>
            store.ApplyCharacterChangesetAsync(Change("rollback", Currency(10), Item(2)), default));
        Assert.Equal(5, (await store.ListCurrenciesAsync("char", default))["experience"]);
        Assert.Empty(await store.ListItemsAsync("char", default));
        await using var query = ds.CreateCommand("SELECT xp FROM character_state WHERE character_id = 'char'");
        Assert.Equal(5L, await query.ExecuteScalarAsync());
        await using var receipts = ds.CreateCommand("SELECT count(*) FROM character_changesets");
        Assert.Equal(0L, await receipts.ExecuteScalarAsync());
    }

    [SkippableFact]
    public async Task ExperienceDualWrite_UpdatesLegacyColumn_AndReplaysAfterStoreRestart()
    {
        SkipUnlessAvailable(nameof(ExperienceDualWrite_UpdatesLegacyColumn_AndReplaysAfterStoreRestart));
        var ds = await DatabaseAsync();
        var store = new PostgresCharacterStore(ds);
        await store.SaveCharacterAsync(State(), default);
        var cs = Change("xp", Currency(100));
        await store.ApplyCharacterChangesetAsync(cs, default);
        await store.SaveCharacterAsync(State() with { X = 99 }, default);
        await using var query = ds.CreateCommand("SELECT xp FROM character_state WHERE character_id = 'char'");
        Assert.Equal(105L, await query.ExecuteScalarAsync());
        var restarted = new PostgresCharacterStore(ds);
        Assert.Equal(ChangesetStatus.Replayed, (await restarted.ApplyCharacterChangesetAsync(cs, default)).Status);
        Assert.Equal(105, (await restarted.LoadCharacterAsync("char", "owner", default))!.Xp);
    }

    [SkippableFact]
    public async Task Outbox_LockedRowIsSkipped_AndExpiredLeaseIsReclaimed()
    {
        SkipUnlessAvailable(nameof(Outbox_LockedRowIsSkipped_AndExpiredLeaseIsReclaimed));
        var ds = await DatabaseAsync();
        var outbox = new PostgresEconomyOutbox(ds);
        await outbox.InsertAsync(Operation("locked"));
        await outbox.InsertAsync(Operation("other"));
        await using var connection = await ds.OpenConnectionAsync();
        await using var transaction = await connection.BeginTransactionAsync();
        await using (var lockRow = new NpgsqlCommand("SELECT operation_id FROM economy_ops WHERE operation_id = 'locked' FOR UPDATE", connection, transaction))
            await lockRow.ExecuteScalarAsync();
        Assert.Null(await outbox.TryClaimAsync("locked", TimeSpan.FromMinutes(1)));
        Assert.Equal("other", Assert.Single(await outbox.ClaimDueAsync(DateTimeOffset.UtcNow.AddMinutes(1), TimeSpan.FromMinutes(1), 10)).OperationId);
        await transaction.RollbackAsync();
        await using (var expire = ds.CreateCommand("UPDATE economy_ops SET lease_until = now() - interval '1 minute' WHERE operation_id = 'other'"))
            await expire.ExecuteNonQueryAsync();
        Assert.Equal(2, (await outbox.TryClaimAsync("other", TimeSpan.FromMinutes(1)))!.Attempts);
    }
}
