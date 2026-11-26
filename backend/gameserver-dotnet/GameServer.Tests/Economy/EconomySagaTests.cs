using GameServer.Economy;
using Shared.GameLogic.Content;

namespace GameServer.Tests.Economy;

public sealed class EconomySagaTests
{
    [Fact]
    public async Task CharacterOnlyReplayChangesBalancesAndBagOnce()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        var cs = new Changeset("gs.test.character", "user", "char", "test",
            new ResourceEntry[] { new("experience", 10), new("minor_health_potion", 2) });
        int events = 0;
        rig.Core.Applied += (_, _, _) => events++;
        Assert.True((await rig.ApplyAsync(cs)).Applied);
        Assert.True((await rig.ApplyAsync(cs)).Replayed);
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Equal(10, (await rig.Characters.ListCurrenciesAsync("char", default))["experience"]);
        Assert.Equal(2, Assert.Single(await rig.Characters.ListItemsAsync("char", default)).Quantity);
        Assert.Equal(2, events);
    }

    [Fact]
    public async Task BuyDebitsAccountThenCreditsCharacterAndReplaysOncePerStore()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        var cs = rig.Buy();
        rig.Handler.AfterApply = _ => Assert.Empty(rig.Characters.AppliedIds);
        var result = await rig.ApplyAsync(cs);
        Assert.True(result.Applied);
        Assert.Equal(50, result.Balances["gold"]);
        Assert.Single(result.ChangedItems);
        Assert.True((await rig.ApplyAsync(cs)).Replayed);
        Assert.Single(rig.Handler.AppliedIds);
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Equal(50, rig.Handler.Gold);
        Assert.Equal(1, Assert.Single(await rig.Characters.ListItemsAsync("char", default)).Quantity);
        Assert.Equal("done", (await rig.Outbox.GetAsync(cs.OperationId))!.State);
    }

    [Fact]
    public async Task SellDebitsCharacterBeforeAccountAndReplaysOncePerStore()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        await rig.Characters.Inner.GrantItemAsync("seed", "char", "minor_health_potion", 2, default);
        rig.Handler.AfterApply = _ => Assert.Single(rig.Characters.AppliedIds);
        var cs = rig.Sell();
        Assert.True((await rig.ApplyAsync(cs)).Applied);
        Assert.True((await rig.ApplyAsync(cs)).Replayed);
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Single(rig.Handler.AppliedIds);
        Assert.Equal(120, rig.Handler.Gold);
        Assert.Equal(1, Assert.Single(await rig.Characters.ListItemsAsync("char", default)).Quantity);
    }

    [Theory]
    [InlineData("insufficient_balance")]
    [InlineData("cap_exceeded")]
    [InlineData("inventory_full")]
    [InlineData("unknown_resource")]
    public async Task CertainCharacterRefusalMovesNothing(string refusal)
    {
        using var rig = new EconomyTestRig(bagCapacity: refusal == "inventory_full" ? 0 : int.MaxValue);
        await rig.InitializeAsync();
        var entries = refusal switch
        {
            "insufficient_balance" => new ResourceEntry[] { new("experience", -1), new("gold", 10) },
            "cap_exceeded" => new ResourceEntry[] { new("experience", 201), new("gold", -10) },
            "inventory_full" => new ResourceEntry[] { new("minor_health_potion", 1), new("gold", -10) },
            _ => new ResourceEntry[] { new("missing", 1), new("gold", -10) }
        };
        var outcome = await rig.ApplyAsync(new("gs.refused", "user", "char", "test", entries));
        Assert.Equal(refusal, outcome.RefusalReason);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Empty(rig.Characters.AppliedIds);
        Assert.Empty(await rig.Characters.ListItemsAsync("char", default));
        Assert.Equal(100, rig.Handler.Gold);
        Assert.Equal(0, await rig.Outbox.CountPendingAsync());
    }

    [Theory]
    [InlineData(false)]
    [InlineData(true)]
    public async Task DisabledAccountStoreRefusesBeforeOutboxOrEitherStore(bool mixed)
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        var core = new EconomyCore(rig.Characters, rig.Outbox, rig.Nakama, () => rig.Snapshot,
            Microsoft.Extensions.Logging.Abstractions.NullLogger.Instance, rig.Metrics, clock: rig.Clock, accountAvailable: false);
        var cs = mixed ? rig.Buy() : new Changeset("gs.account.disabled", "user", "char", "test",
            new ResourceEntry[] { new("gold", 10) });
        Assert.Equal("store_unavailable", (await core.ApplyAsync(cs, rig.Snapshot, ApplyOptions.Default)).RefusalReason);
        Assert.Null(await rig.Outbox.GetAsync(cs.OperationId));
        Assert.Empty(rig.Characters.Requests);
        Assert.Empty(rig.Handler.Requests);
        Assert.Equal(100, rig.Handler.Gold);
    }

    [Fact]
    public async Task RefusedAccountDebitLeavesCharacterUntouched()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        rig.Handler.Gold = 0;
        Assert.Equal("insufficient_balance", (await rig.ApplyAsync(rig.Buy())).RefusalReason);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Empty(rig.Characters.AppliedIds);
        Assert.Equal("failed", (await rig.Outbox.GetAsync("gs.buy.test"))!.State);
    }

    [Fact]
    public async Task MissingCharacterIsRefusedBeforeAnAccountDebit()
    {
        using var rig = new EconomyTestRig();
        Assert.Equal("store_unavailable", (await rig.ApplyAsync(rig.Buy())).RefusalReason);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Empty(rig.Characters.AppliedIds);
        Assert.Equal(100, rig.Handler.Gold);
    }

    [Fact]
    public async Task AccountTimeoutAfterDebitReconcilerReplaysExactlyOneDebit()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        bool timeout = true;
        rig.Handler.TimeoutAfterApply = _ => { bool previous = timeout; timeout = false; return previous; };
        Assert.True((await rig.ApplyAsync(rig.Buy())).Pending);
        Assert.Single(rig.Handler.AppliedIds);
        Assert.Empty(rig.Characters.AppliedIds);
        await rig.ReconcileAsync();
        Assert.Single(rig.Handler.AppliedIds);
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Equal(50, rig.Handler.Gold);
        Assert.Equal("done", (await rig.Outbox.GetAsync("gs.buy.test"))!.State);
        Assert.Equal(0, rig.Metrics.EconomyOutboxPending);
    }

    [Theory]
    [InlineData(false)]
    [InlineData(true)]
    public async Task RestartBetweenStepsFinishesFromEitherDurableState(bool stateWritten)
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        var crashingCore = rig.NewCore(new CrashOutbox(rig.Outbox, stateWritten));
        Assert.True((await crashingCore.ApplyAsync(rig.Buy(), rig.Snapshot, ApplyOptions.Default)).Pending);
        Assert.Single(rig.Handler.AppliedIds);
        Assert.Empty(rig.Characters.AppliedIds);
        await rig.ReconcileAsync(rig.NewCore());
        Assert.Single(rig.Handler.AppliedIds);
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Equal(50, rig.Handler.Gold);
        Assert.Equal("done", (await rig.Outbox.GetAsync("gs.buy.test"))!.State);
    }

    [Fact]
    public async Task RefusedCharacterAfterDebitCompensatesWithDerivedIdAndCannotLaterGrant()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        rig.Handler.AfterApply = _ => rig.Characters.Refusal = _ => RecordingCharacters.Refused("inventory_full");
        var cs = rig.Buy();
        Assert.Equal("inventory_full", (await rig.ApplyAsync(cs)).RefusalReason);
        Assert.Equal(new[] { cs.OperationId, cs.OperationId + ":comp" }, rig.Handler.AppliedIds);
        Assert.Empty(rig.Characters.AppliedIds);
        Assert.Equal(100, rig.Handler.Gold);
        Assert.True((await rig.Outbox.GetAsync(cs.OperationId))!.Compensated);
        rig.Characters.Refusal = null;
        var restarted = rig.NewCore();
        Assert.Equal("inventory_full", (await restarted.ApplyAsync(cs, rig.Snapshot, ApplyOptions.Default)).RefusalReason);
        Assert.Equal(2, rig.Handler.AppliedIds.Count);
        Assert.Empty(rig.Characters.AppliedIds);
    }

    [Fact]
    public async Task UnknownCompensationIsRetriedWithoutReattemptingTheRefusedCredit()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        int timeout = 1;
        rig.Handler.AfterApply = _ => rig.Characters.Refusal = _ => RecordingCharacters.Refused("inventory_full");
        rig.Handler.TimeoutAfterApply = op => op.EndsWith(":comp") && Interlocked.Exchange(ref timeout, 0) != 0;
        Assert.True((await rig.ApplyAsync(rig.Buy())).Pending);
        Assert.Equal(100, rig.Handler.Gold);
        Assert.StartsWith("compensating:", (await rig.Outbox.GetAsync("gs.buy.test"))!.LastError);
        int attempts = rig.Characters.Requests.Count;
        rig.Characters.Refusal = null;
        await rig.ReconcileAsync(rig.NewCore());
        Assert.Equal(attempts, rig.Characters.Requests.Count);
        Assert.Empty(rig.Characters.AppliedIds);
        Assert.Equal(2, rig.Handler.AppliedIds.Count);
        Assert.Equal(100, rig.Handler.Gold);
        var row = await rig.Outbox.GetAsync("gs.buy.test");
        Assert.Equal("failed", row!.State);
        Assert.True(row.Compensated);
    }

    [Theory]
    [InlineData(true)]
    [InlineData(false)]
    public async Task CharacterTimeoutOnEitherLegReplaysOneChangePerStore(bool firstSide)
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        if (firstSide) await rig.Characters.Inner.GrantItemAsync("seed", "char", "minor_health_potion", 2, default);
        rig.Characters.TimeoutAfterNextApply = true;
        var cs = firstSide ? rig.Sell() : rig.Buy();
        Assert.True((await rig.ApplyAsync(cs)).Pending);
        await rig.ReconcileAsync();
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Single(rig.Handler.AppliedIds);
        Assert.Equal(firstSide ? 120 : 50, rig.Handler.Gold);
        Assert.Equal(1, Assert.Single(await rig.Characters.ListItemsAsync("char", default)).Quantity);
    }

    [Fact]
    public async Task RefusedAccountCreditRestoresCharacterDebitExactlyOnce()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        await rig.Characters.Inner.GrantItemAsync("seed", "char", "minor_health_potion", 1, default);
        rig.Handler.GoldCap = 100;
        var cs = rig.Sell();
        Assert.Equal("cap_exceeded", (await rig.ApplyAsync(cs)).RefusalReason);
        Assert.Equal(new[] { cs.OperationId, cs.OperationId + ":comp" }, rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Equal(1, Assert.Single(await rig.Characters.ListItemsAsync("char", default)).Quantity);
        Assert.Equal(100, rig.Handler.Gold);
    }

    [Fact]
    public async Task AccountTimeoutAfterCreditFinishesSellWithoutASecondCredit()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        await rig.Characters.Inner.GrantItemAsync("seed", "char", "minor_health_potion", 2, default);
        int timeout = 1;
        rig.Handler.TimeoutAfterApply = _ => Interlocked.Exchange(ref timeout, 0) != 0;
        var cs = rig.Sell();
        Assert.True((await rig.ApplyAsync(cs)).Pending);
        Assert.Equal("debited", (await rig.Outbox.GetAsync(cs.OperationId))!.State);
        await rig.ReconcileAsync();
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Single(rig.Handler.AppliedIds);
        Assert.Equal(120, rig.Handler.Gold);
        Assert.Equal(1, Assert.Single(await rig.Characters.ListItemsAsync("char", default)).Quantity);
    }

    [Fact]
    public async Task CharacterCompensationTimeoutReplaysTheRefundWithoutASecondItem()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        await rig.Characters.Inner.GrantItemAsync("seed", "char", "minor_health_potion", 1, default);
        rig.Handler.GoldCap = 100;
        rig.Characters.Refusal = cs =>
        {
            if (cs.OperationId.EndsWith(":comp")) rig.Characters.TimeoutAfterNextApply = true;
            return null;
        };
        var cs = rig.Sell();
        Assert.True((await rig.ApplyAsync(cs)).Pending);
        rig.Characters.Refusal = null;
        await rig.ReconcileAsync();
        Assert.Equal(new[] { cs.OperationId, cs.OperationId + ":comp" }, rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Equal(1, Assert.Single(await rig.Characters.ListItemsAsync("char", default)).Quantity);
        Assert.Equal("failed", (await rig.Outbox.GetAsync(cs.OperationId))!.State);
        Assert.True((await rig.Outbox.GetAsync(cs.OperationId))!.Compensated);
    }

    [Fact]
    public async Task RefusedCompensationStaysRecoverableBeyondTheAlarmAttemptCount()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        await rig.Characters.Inner.GrantItemAsync("seed", "char", "minor_health_potion", 1, default);
        rig.Handler.GoldCap = 100;
        rig.Characters.Refusal = cs => cs.OperationId.EndsWith(":comp") ? RecordingCharacters.Refused("inventory_full") : null;
        var cs = rig.Sell();
        Assert.True((await rig.ApplyAsync(cs)).Pending);
        for (int attempt = 0; attempt < EconomyReconciler.ErrorAfterAttempts; attempt++) await rig.ReconcileAsync();
        var pending = await rig.Outbox.GetAsync(cs.OperationId);
        Assert.Equal("debited", pending!.State);
        Assert.True(pending.Attempts >= EconomyReconciler.ErrorAfterAttempts);
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
        rig.Characters.Refusal = null;
        await rig.ReconcileAsync();
        Assert.Equal(2, rig.Characters.AppliedIds.Count);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Equal(1, Assert.Single(await rig.Characters.ListItemsAsync("char", default)).Quantity);
        Assert.Equal("failed", (await rig.Outbox.GetAsync(cs.OperationId))!.State);
        Assert.Equal(0, await rig.Outbox.CountPendingAsync());
    }

    [Fact]
    public async Task AccountOnlyUnknownRetriesThreeTimesThenRemainsDurableUntilRecovery()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        rig.Handler.UnknownBeforeApply = 3;
        var cs = new Changeset("gs.account", "user", "char", "test", new ResourceEntry[] { new("gold", 10) });
        Assert.True((await rig.ApplyAsync(cs)).Pending);
        Assert.Equal(3, rig.Handler.Requests.Count);
        Assert.Empty(rig.Handler.AppliedIds);
        await rig.ReconcileAsync();
        Assert.Single(rig.Handler.AppliedIds);
        Assert.Empty(rig.Characters.AppliedIds);
        Assert.Equal(110, rig.Handler.Gold);
    }

    [Fact]
    public async Task ConflictingOperationIdRefusesWithoutAnyAdditionalMutation()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        var cs = rig.Buy();
        await rig.ApplyAsync(cs);
        var changed = cs with { Entries = new ResourceEntry[] { new("gold", -1), new("minor_health_potion", 1) } };
        Assert.Equal("operation_id_reused", (await rig.ApplyAsync(changed)).RefusalReason);
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Single(rig.Handler.AppliedIds);
        Assert.Equal(50, rig.Handler.Gold);
    }

    [Fact]
    public async Task CompletedSagaReplayRetainsOriginalCatalogAfterPublishAndRestart()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        await rig.ApplyAsync(rig.Buy());
        long original = rig.Snapshot.Version;
        rig.PublishExperienceRewards();
        var result = await rig.NewCore().ApplyAsync(rig.Buy(), rig.Snapshot, ApplyOptions.Default);
        Assert.True(result.Replayed);
        Assert.Equal(original, result.CatalogVersion);
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Single(rig.Handler.AppliedIds);
    }

    [Theory]
    [InlineData("")]
    [InlineData("has space")]
    [InlineData("nonascii_é")]
    public async Task InvalidOperationIdDoesNotMoveEitherStore(string id)
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        Assert.Equal("invalid_field", (await rig.ApplyAsync(rig.Buy(id))).RefusalReason);
        Assert.Empty(rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
    }

    [Theory]
    [InlineData("duplicate_resource")]
    [InlineData("zero_delta")]
    [InlineData("too_many_entries")]
    [InlineData("delta_out_of_range")]
    public async Task MalformedEntriesRefuseBeforeEitherStoreIsCalled(string reason)
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        ResourceEntry[] entries = reason switch
        {
            "duplicate_resource" => new ResourceEntry[] { new("gold", 10), new("gold", -1) },
            "zero_delta" => new ResourceEntry[] { new("gold", 0) },
            "delta_out_of_range" => new ResourceEntry[] { new("gold", long.MinValue) },
            _ => Array.Empty<ResourceEntry>()
        };
        Assert.Equal(reason, (await rig.ApplyAsync(new("gs.bad.entries", "user", "char", "test", entries))).RefusalReason);
        Assert.Empty(rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Empty(rig.Characters.Requests);
        Assert.Empty(rig.Handler.Requests);
    }

    [Fact]
    public void CompensationIdFitsBackendLimit() => Assert.Equal(128, EconomyCore.CompensationId(new string('a', 128)).Length);
}
