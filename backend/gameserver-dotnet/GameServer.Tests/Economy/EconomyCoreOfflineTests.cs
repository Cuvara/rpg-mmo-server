using GameServer.Economy;
using GameServer.Persistence;
using Microsoft.Extensions.Logging.Abstractions;
using Shared.GameLogic.Content;

namespace GameServer.Tests.Economy;

public sealed class EconomyCoreOfflineTests
{
    [Theory]
    [InlineData("pending")]
    [InlineData("debited")]
    public async Task ReconciliationRefusesLeftoverAccountRowsWhenAccountStoreIsDisabled(string state)
    {
        using var rig = new EconomyTestRig();
        var op = new EconomyOp("gs.offline." + state, "char", "user", "test", rig.Snapshot.Version,
            new([], new ResourceEntry[] { new("gold", 10) }), state, "account");
        await rig.Outbox.InsertAsync(op);
        var offline = OfflineCore(rig);

        await rig.ReconcileAsync(offline);

        var stored = await rig.Outbox.GetAsync(op.OperationId);
        Assert.Equal("failed", stored!.State);
        Assert.Equal("store_unavailable", stored.LastError);
        Assert.Equal(0, await rig.Outbox.CountPendingAsync());
        Assert.Empty(rig.Handler.Requests);
        var replay = await offline.ApplyAsync(new(op.OperationId, "user", "char", "test",
            new ResourceEntry[] { new("gold", 10) }), rig.Snapshot, ApplyOptions.Default);
        Assert.Equal("store_unavailable", replay.RefusalReason);
        Assert.False(replay.Pending);
    }

    [Theory]
    [InlineData(false)]
    [InlineData(true)]
    public async Task DoneReplayDoesNotContactAccountStore(bool accountDisabled)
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
        Assert.Equal(requests, rig.Handler.Requests.Count);
        Assert.Equal("done", (await rig.Outbox.GetAsync(cs.OperationId))!.State);
    }

    private static EconomyCore OfflineCore(EconomyTestRig rig) => new(rig.Characters, rig.Outbox, rig.Nakama,
        () => rig.Snapshot, NullLogger.Instance, rig.Metrics, clock: rig.Clock, accountAvailable: false);
}
