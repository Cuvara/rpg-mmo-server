using GameServer.Economy;
using GameServer.Nakama;
using Microsoft.Extensions.Logging.Abstractions;
using Shared.GameLogic.Content;

namespace GameServer.Tests.Economy;

public sealed class EconomyRewardsTests
{
    [Fact]
    public async Task SeedKillGrantsTenGoldThroughNakamaAndNoCharacterExperience()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        await using var rewards = new KillCharacterRewards(rig.Core, () => rig.Snapshot, _ => "char", NullLogger.Instance);
        rewards.Record("user", "wolf");
        await rewards.FlushAsync();
        var account = await rig.Nakama.RewardKillsAsync("user", new Dictionary<string, long> { ["wolf"] = 1 }, "map", "gs.kill.seed", 0);
        Assert.Equal(KillRewardOutcome.Granted, account.Outcome);
        Assert.Equal(10, account.Granted["gold"]);
        Assert.Equal(110, rig.Handler.Gold);
        Assert.Empty(rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds); // reward_kills owns this account credit, not economy_apply.
        Assert.Equal(0, (await rig.Characters.ListCurrenciesAsync("char", default))["experience"]);
    }

    [Fact]
    public async Task PublishedCharacterRewardTableIsBatchedPerMobTypeAndClamped()
    {
        using var rig = new EconomyTestRig(experienceCap: 15);
        await rig.InitializeAsync();
        rig.PublishExperienceRewards();
        await using var rewards = new KillCharacterRewards(rig.Core, () => rig.Snapshot, _ => "char", NullLogger.Instance);
        rewards.Record("user", "wolf");
        rewards.Record("user", "slime");
        await rewards.FlushAsync();
        var request = Assert.Single(rig.Characters.Requests);
        Assert.Equal(15, Assert.Single(request.Entries).Delta);
        Assert.StartsWith("gs.kill.", request.OperationId);
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Equal(15, (await rig.Characters.ListCurrenciesAsync("char", default))["experience"]);
    }

    [Fact]
    public async Task ExactMobTableAndWildcardRewardsAreAggregatedIntoOneCharacterChangeset()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        var previous = rig.Snapshot;
        var catalog = new EconomyCatalog(EconomyCatalog.SchemaV1, "en", previous.Catalog.Currencies, previous.Catalog.Items,
            new[]
            {
                new RewardTableDefinition("wolf", new[] { "wolf" }, new ResourceEntry[] { new("experience", 7) }),
                new RewardTableDefinition("fallback", new[] { "*" }, new ResourceEntry[] { new("experience", 3) })
            });
        rig.Snapshot = new(previous.Version + 1, "mob-rewards", previous.Source, catalog, previous.Content,
            previous.Loot, previous.ContentBytes, previous.ContentHash);
        await using var rewards = new KillCharacterRewards(rig.Core, () => rig.Snapshot, _ => "char", NullLogger.Instance);
        rewards.Record("user", "wolf");
        rewards.Record("user", "wolf");
        rewards.Record("user", "slime");
        await rewards.FlushAsync();
        Assert.Equal(17, Assert.Single(Assert.Single(rig.Characters.Requests).Entries).Delta);
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Equal(17, (await rig.Characters.ListCurrenciesAsync("char", default))["experience"]);
    }

    [Fact]
    public async Task UnknownRewardOutcomeRetainsExactFrozenIdEntriesAndCatalog()
    {
        using var rig = new EconomyTestRig(experienceCap: 15);
        await rig.InitializeAsync(10);
        rig.PublishExperienceRewards();
        rig.Characters.TimeoutAfterNextApply = true;
        await using var rewards = new KillCharacterRewards(rig.Core, () => rig.Snapshot, _ => "char", NullLogger.Instance);
        rewards.Record("user", "wolf");
        await rewards.FlushAsync();
        var first = Assert.Single(rig.Characters.Requests);
        Assert.Equal(5, Assert.Single(first.Entries).Delta);
        rig.PublishExperienceRewards(99);
        await rewards.FlushAsync();
        Assert.Equal(2, rig.Characters.Requests.Count);
        var retried = rig.Characters.Requests[1];
        Assert.Equal(first.OperationId, retried.OperationId);
        Assert.Equal(first.CatalogVersion, retried.CatalogVersion);
        Assert.Equal(first.Reason, retried.Reason);
        Assert.Equal(first.Entries.ToArray(), retried.Entries.ToArray());
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Equal(15, (await rig.Characters.ListCurrenciesAsync("char", default))["experience"]);
    }

    [Fact]
    public async Task RefusedRewardReclampsAndUsesANewOperationId()
    {
        using var rig = new EconomyTestRig(experienceCap: 15);
        await rig.InitializeAsync();
        rig.PublishExperienceRewards();
        bool first = true;
        rig.Characters.Refusal = _ =>
        {
            if (!first) return null;
            first = false;
            // Model another operation taking cap headroom between prepare and apply.
            rig.Characters.Inner.SaveCurrenciesAsync("char", new Dictionary<string, long> { ["experience"] = 12 }, default).GetAwaiter().GetResult();
            return RecordingCharacters.Refused("cap_exceeded");
        };
        await using var rewards = new KillCharacterRewards(rig.Core, () => rig.Snapshot, _ => "char", NullLogger.Instance, rig.Clock);
        rewards.Record("user", "wolf");
        await rewards.FlushAsync();
        rig.Clock.Advance(KillRewardBatcher.DefaultFlushInterval);
        await rewards.FlushAsync();
        Assert.Equal(2, rig.Characters.Requests.Count);
        Assert.NotEqual(rig.Characters.Requests[0].OperationId, rig.Characters.Requests[1].OperationId);
        Assert.Equal(10, Assert.Single(rig.Characters.Requests[0].Entries).Delta);
        Assert.Equal(3, Assert.Single(rig.Characters.Requests[1].Entries).Delta);
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Equal(15, (await rig.Characters.ListCurrenciesAsync("char", default))["experience"]);
    }

    [Fact]
    public async Task PersistentRefusalsBackOffPerUserAndEventuallyDropBatch()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        rig.PublishExperienceRewards();
        rig.Characters.Refusal = _ => RecordingCharacters.Refused("store_unavailable");
        await using var rewards = new KillCharacterRewards(rig.Core, () => rig.Snapshot, _ => "char", NullLogger.Instance, rig.Clock);
        rewards.Record("user", "wolf");
        for (int attempt = 1; attempt <= KillCharacterRewards.MaxConsecutiveRefusals; attempt++)
        {
            await rewards.FlushAsync();
            Assert.Equal(attempt, rig.Characters.Requests.Count);
            await rewards.FlushAsync();
            Assert.Equal(attempt, rig.Characters.Requests.Count);
            if (attempt < KillCharacterRewards.MaxConsecutiveRefusals)
            {
                var delay = TimeSpan.FromTicks(Math.Min(KillRewardBatcher.DefaultFlushInterval.Ticks * (1L << (attempt - 1)), KillRewardBatcher.MaxRetryBackoff.Ticks));
                rig.Clock.Advance(delay - TimeSpan.FromTicks(1));
                await rewards.FlushAsync();
                Assert.Equal(attempt, rig.Characters.Requests.Count);
                rig.Clock.Advance(TimeSpan.FromTicks(1));
            }
        }
        rig.Clock.Advance(KillRewardBatcher.MaxRetryBackoff);
        await rewards.FlushAsync();
        Assert.Equal(KillCharacterRewards.MaxConsecutiveRefusals, rig.Characters.Requests.Count);
        Assert.Empty(rig.Characters.AppliedIds);
    }

    [Fact]
    public async Task FrozenClampedRewardReplayIsANoOp()
    {
        using var rig = new EconomyTestRig(experienceCap: 15);
        await rig.InitializeAsync(10);
        var cs = new Changeset("gs.kill.frozen", "user", "char", "enemy_kills", new ResourceEntry[] { new("experience", 10) });
        var prepared = await rig.Core.PrepareRewardsAsync(cs, rig.Snapshot);
        Assert.Equal(5, Assert.Single(prepared.Entries).Delta);
        Assert.True((await rig.ApplyAsync(prepared)).Applied);
        Assert.True((await rig.ApplyAsync(prepared)).Replayed);
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Equal(15, (await rig.Characters.ListCurrenciesAsync("char", default))["experience"]);
    }

    [Fact]
    public async Task FullInventoryDropsItemCreditButKeepsCharacterCurrencyReward()
    {
        using var rig = new EconomyTestRig(bagCapacity: 0);
        await rig.InitializeAsync();
        var cs = new Changeset("gs.kill.full", "user", "char", "enemy_kills",
            new ResourceEntry[] { new("experience", 10), new("minor_health_potion", 1) });
        var prepared = await rig.Core.PrepareRewardsAsync(cs, rig.Snapshot);
        Assert.Equal("experience", Assert.Single(prepared.Entries).ResourceId);
        Assert.True((await rig.ApplyAsync(prepared)).Applied);
        Assert.Single(rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Empty(await rig.Characters.ListItemsAsync("char", default));
        Assert.Equal(10, (await rig.Characters.ListCurrenciesAsync("char", default))["experience"]);
    }

    [Fact]
    public async Task UnboundUserDropsCharacterRewards()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        rig.PublishExperienceRewards();
        await using var rewards = new KillCharacterRewards(rig.Core, () => rig.Snapshot, _ => null, NullLogger.Instance);
        rewards.Record("user", "wolf");
        await rewards.FlushAsync();
        Assert.Empty(rig.Characters.AppliedIds);
        Assert.Empty(rig.Handler.AppliedIds);
    }

    [Fact]
    public async Task CrossingThresholdRaisesLevelChangedOnceAndOldReceiptCannotDelevel()
    {
        using var rig = new EconomyTestRig(curve: true);
        await rig.InitializeAsync(90);
        var levels = new List<int>();
        rig.Core.LevelChanged += (_, _, level) => levels.Add(level);
        var cs = new Changeset("gs.experience", "user", "char", "test", new ResourceEntry[] { new("experience", 10) });
        Assert.True((await rig.ApplyAsync(cs)).Applied);
        Assert.True((await rig.ApplyAsync(cs)).Replayed);
        Assert.Equal(new[] { 2 }, levels);
        var later = cs with { OperationId = "gs.experience.later", Entries = new ResourceEntry[] { new("experience", 100) } };
        await rig.ApplyAsync(later);
        await rig.ApplyAsync(cs);
        Assert.Equal(new[] { 2, 3 }, levels);
        Assert.Equal(2, rig.Characters.AppliedIds.Count);
        Assert.Empty(rig.Handler.AppliedIds);
        Assert.Equal(200, (await rig.Characters.LoadCharacterAsync("char", "user", default))!.Xp);
    }
}
