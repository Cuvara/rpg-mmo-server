using Shared.GameLogic.Content;

namespace GameServer.Tests.Economy;

public sealed class EconomyOutboxLookupTests
{
    [Theory]
    [InlineData("pending")]
    [InlineData("debited")]
    [InlineData("done")]
    [InlineData("failed")]
    public async Task LookupReadsEveryStateWithoutClaimingOrChangingAttempts(string state)
    {
        var outbox = new MemoryEconomyOutbox();
        var entry = new CharacterEntry("experience", 10, false, 0, 1);
        var op = new EconomyOp("lookup.test", "char", "user", "test", 1,
            new(new[] { entry }, Array.Empty<ResourceEntry>()), "pending", "character");
        Assert.Null(await outbox.GetAsync(op.OperationId));
        await outbox.InsertAsync(op);
        await outbox.UpdateStateAsync(op.OperationId, state, "reason", state == "failed");
        var first = await outbox.GetAsync(op.OperationId);
        var second = await outbox.GetAsync(op.OperationId);
        Assert.NotNull(first);
        Assert.Equal(state, first.State);
        Assert.Equal(0, first.Attempts);
        Assert.Null(first.LeaseUntil);
        Assert.Equal(first.UpdatedAt, second!.UpdatedAt);
        Assert.Equal("reason", first.LastError);
        Assert.Equal(state == "failed", first.Compensated);
        Assert.NotSame(first.Changeset.CharacterEntries, second.Changeset.CharacterEntries);
        Assert.Throws<NotSupportedException>(() => ((IList<CharacterEntry>)first.Changeset.CharacterEntries)[0] = entry with { Delta = 99 });
    }
}
