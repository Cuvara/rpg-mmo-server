using GameServer.Economy;
using GameServer.Persistence;
using Microsoft.Extensions.Logging.Abstractions;
using Shared.GameLogic.Content;

namespace GameServer.Tests.Economy;

public sealed class EconomyCoreOfflineTests
{
    [Fact]
    public async Task PendingAccountFirstRowIsRefusedOffline()
    {
        using var rig = new EconomyTestRig();
        var op = new EconomyOp("gs.offline.pending", "char", "user", "test", rig.Snapshot.Version,
            new([], new ResourceEntry[] { new("gold", 10) }), "pending", "account");
        await rig.Outbox.InsertAsync(op);

        await rig.ReconcileAsync(OfflineCore(rig));

        var stored = await rig.Outbox.GetAsync(op.OperationId);
        Assert.Equal("failed", stored!.State);
        Assert.Equal("store_unavailable", stored.LastError);
        Assert.Empty(rig.Handler.Requests);
    }

    [Theory]
    [InlineData("pending")]
    [InlineData("debited")]
    public async Task CharacterFirstRowIsRefundedWhenAccountStoreIsDisabled(string state)
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync(experience: 100);
        var entry = new CharacterEntry("experience", -10, false, 200, 1);
        var op = new EconomyOp("gs.offline.character." + state, "char", "user", "test", rig.Snapshot.Version,
            new(new[] { entry }, new ResourceEntry[] { new("gold", 10) }), state, "character");
        if (state == "debited")
            await rig.Characters.ApplyCharacterChangesetAsync(new(op.OperationId, "char", "test", op.CatalogVersion, new[] { entry }), default);
        await rig.Outbox.InsertAsync(op);

        await rig.ReconcileAsync(OfflineCore(rig));

        var stored = await rig.Outbox.GetAsync(op.OperationId);
        Assert.Equal("failed", stored!.State);
        Assert.Equal("compensating:store_unavailable", stored.LastError);
        Assert.True(stored.Compensated);
        Assert.Equal(100, (await rig.Characters.ListCurrenciesAsync("char", default))["experience"]);
        Assert.Contains(EconomyCore.CompensationId(op.OperationId), rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.Requests);
    }

    [Fact]
    public async Task DebitedAccountFirstRowCompletesCharacterLegOffline()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        var op = new EconomyOp("gs.offline.account.debited", "char", "user", "test", rig.Snapshot.Version,
            new(new[] { new CharacterEntry("experience", 10, false, 200, 1) }, new ResourceEntry[] { new("gold", -10) }),
            "debited", "account");
        await rig.Outbox.InsertAsync(op);

        await rig.ReconcileAsync(OfflineCore(rig));

        Assert.Equal("done", (await rig.Outbox.GetAsync(op.OperationId))!.State);
        Assert.Equal(10, (await rig.Characters.ListCurrenciesAsync("char", default))["experience"]);
        Assert.Empty(rig.Handler.Requests);
    }

    [Fact]
    public async Task AccountCompensationRemainsPendingOffline()
    {
        using var rig = new EconomyTestRig();
        var op = new EconomyOp("gs.offline.compensation", "char", "user", "test", rig.Snapshot.Version,
            new([], new ResourceEntry[] { new("gold", -10) }), "debited", "account")
            with { LastError = "compensating:inventory_full" };
        await rig.Outbox.InsertAsync(op);

        await rig.ReconcileAsync(OfflineCore(rig));

        var stored = await rig.Outbox.GetAsync(op.OperationId);
        Assert.Equal("debited", stored!.State);
        Assert.Equal("compensating:inventory_full", stored.LastError);
        Assert.False(stored.Compensated);
        Assert.Empty(rig.Handler.Requests);
    }

    [Fact]
    public async Task DoneReplayReturnsAccountBalanceWhenAvailable()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        var cs = rig.Buy();
        Assert.True((await rig.ApplyAsync(cs)).Applied);
        int requests = rig.Handler.Requests.Count;

        var replay = await rig.NewCore().ApplyAsync(cs, rig.Snapshot, ApplyOptions.Default);

        Assert.True(replay.Applied);
        Assert.True(replay.Replayed);
        Assert.False(replay.Pending);
        Assert.Equal(50, replay.Balances["gold"]);
        Assert.Equal(requests + 1, rig.Handler.Requests.Count);
    }

    [Theory]
    [InlineData(false)]
    [InlineData(true)]
    public async Task DoneReplayRemainsDoneWhenAccountStoreIsUnreachable(bool accountDisabled)
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        var cs = rig.Buy();
        Assert.True((await rig.ApplyAsync(cs)).Applied);
        int requests = rig.Handler.Requests.Count;
        rig.Handler.UnknownBeforeApply = 10;
        var core = accountDisabled ? OfflineCore(rig) : rig.NewCore();

        var replay = await core.ApplyAsync(cs, rig.Snapshot, ApplyOptions.Default);

        Assert.True(replay.Applied);
        Assert.True(replay.Replayed);
        Assert.False(replay.Pending);
        Assert.Null(replay.RefusalReason);
        Assert.Equal(requests + (accountDisabled ? 0 : 1), rig.Handler.Requests.Count);
        Assert.Equal("done", (await rig.Outbox.GetAsync(cs.OperationId))!.State);
    }

    private static EconomyCore OfflineCore(EconomyTestRig rig) => new(rig.Characters, rig.Outbox, rig.Nakama,
        () => rig.Snapshot, NullLogger.Instance, rig.Metrics, clock: rig.Clock, accountAvailable: false);
}
