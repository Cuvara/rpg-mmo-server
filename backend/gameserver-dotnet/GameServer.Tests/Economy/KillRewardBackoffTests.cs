using GameServer.Economy;
using GameServer.Nakama;
using Microsoft.Extensions.Logging.Abstractions;

namespace GameServer.Tests.Economy;

public class KillRewardBackoffTests
{
    [Fact]
    public async Task YoungerBatchInheritsRefusalBackoffWhenOlderBatchIsPending()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        rig.PublishExperienceRewards();
        rig.Characters.Refusal = _ => RecordingCharacters.Refused("store_unavailable");
        await using var rewards = new KillCharacterRewards(rig.Core, () => rig.Snapshot, _ => "char", NullLogger.Instance, rig.Clock);

        rewards.Record("user", "wolf");
        await rewards.FlushAsync();
        rewards.Record("user", "wolf");
        rig.Clock.Advance(KillRewardBatcher.DefaultFlushInterval);
        rig.Characters.TimeoutBeforeNextApply = true;
        await rewards.FlushAsync();
        Assert.Equal(3, rig.Characters.Requests.Count);

        rig.Clock.Advance(KillRewardBatcher.DefaultFlushInterval);
        await rewards.FlushAsync();
        Assert.Equal(3, rig.Characters.Requests.Count);
        rig.Clock.Advance(KillRewardBatcher.DefaultFlushInterval);
        await rewards.FlushAsync();
        Assert.True(rig.Characters.Requests.Count > 3);
    }

    [Fact]
    public async Task RefusalsAreBoundedAndBackoffIsCapped()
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
            if (attempt == KillCharacterRewards.MaxConsecutiveRefusals) break;
            long ticks = Math.Min(KillRewardBatcher.DefaultFlushInterval.Ticks * (1L << (attempt - 1)),
                KillRewardBatcher.MaxRetryBackoff.Ticks);
            rig.Clock.Advance(TimeSpan.FromTicks(ticks - 1));
            await rewards.FlushAsync();
            Assert.Equal(attempt, rig.Characters.Requests.Count);
            rig.Clock.Advance(TimeSpan.FromTicks(1));
        }
        rig.Clock.Advance(KillRewardBatcher.MaxRetryBackoff);
        await rewards.FlushAsync();
        Assert.Equal(KillCharacterRewards.MaxConsecutiveRefusals, rig.Characters.Requests.Count);
    }

    [Fact]
    public async Task SuccessfulApplyClearsPreviousRefusals()
    {
        using var rig = new EconomyTestRig();
        await rig.InitializeAsync();
        rig.PublishExperienceRewards();
        rig.Characters.Refusal = _ => RecordingCharacters.Refused("store_unavailable");
        await using var rewards = new KillCharacterRewards(rig.Core, () => rig.Snapshot, _ => "char", NullLogger.Instance, rig.Clock);
        rewards.Record("user", "wolf");
        await rewards.FlushAsync();
        rig.Clock.Advance(KillRewardBatcher.DefaultFlushInterval);
        rig.Characters.Refusal = null;
        await rewards.FlushAsync();
        Assert.Single(rig.Characters.AppliedIds);

        rig.Characters.Refusal = _ => RecordingCharacters.Refused("store_unavailable");
        rewards.Record("user", "wolf");
        await rewards.FlushAsync();
        Assert.Equal(3, rig.Characters.Requests.Count);
        rig.Clock.Advance(KillRewardBatcher.DefaultFlushInterval);
        await rewards.FlushAsync();
        Assert.Equal(4, rig.Characters.Requests.Count);
    }
}
