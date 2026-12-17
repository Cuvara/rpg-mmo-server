using GameServer.Snapshot;
using GameServer.World;
using RpgMmo.Wire.V1;
using Shared.GameLogic.Components;
using Xunit;
using SimAction = Shared.GameLogic.Components.EntityAction;
using WireEventType = RpgMmo.Wire.V1.GameEventType;

namespace GameServer.Tests.Snapshot;

/// <summary>Events still address entities removed by the same delta.</summary>
public sealed class KillingBlowEventTests
{
    private static EntityView View(int key) =>
        new(key, $"e{key}", "player", new Vec2(key, 0f), 100, 100, 4f,
            facingBrad: 1, SimAction.Idle, actionSeq: 1);

    private static PendingGameEvent Damage() =>
        new(GameEventData.Damage("e1", "e2", 100), sourceKey: 1, targetKey: 2);

    private static PendingGameEvent Death() =>
        new(GameEventData.Death("e1", "e2"), sourceKey: 1, targetKey: 2);

    private static SnapshotMessage Encode(
        SnapshotDeltaState state, ulong tick, EntityView[] views,
        PendingGameEvent[] events, bool intern) =>
        state.Encode(tick, 0, views.AsSpan(), keyframeInterval: 1000, intern: intern,
            events: events.AsSpan(), observerKey: 1);

    [Fact]
    public void KillingBlow_UnbudgetedDelta_RetainsRemovedVictimAndSourceHandles()
    {
        var state = new SnapshotDeltaState(0);
        SnapshotMessage first = Encode(state, 1, new[] { View(1), View(2) },
            System.Array.Empty<PendingGameEvent>(), intern: true);
        uint attacker = first.Entities.Single(e => e.Id == "e1").Handle;
        uint victim = first.Entities.Single(e => e.Id == "e2").Handle;

        SnapshotMessage delta = Encode(state, 2, new[] { View(1) },
            new[] { Damage(), Death() }, intern: true);

        Assert.Contains("e2", delta.Removed);
        var damage = Assert.Single(delta.Events, e => e.Type == WireEventType.Damage);
        var death = Assert.Single(delta.Events, e => e.Type == WireEventType.Death);
        Assert.Equal(attacker, damage.Source);
        Assert.Equal(victim, damage.Target);
        Assert.Equal(victim, death.Target);
    }

    [Fact]
    public void KillingBlow_BudgetedDelta_RetainsRemovedVictimAndSourceHandles()
    {
        var state = new SnapshotDeltaState(0) { MaxSnapshotBytes = 4096 };
        SnapshotMessage first = Encode(state, 1, new[] { View(1), View(2) },
            System.Array.Empty<PendingGameEvent>(), intern: true);
        uint attacker = first.Entities.Single(e => e.Id == "e1").Handle;
        uint victim = first.Entities.Single(e => e.Id == "e2").Handle;

        SnapshotMessage delta = Encode(state, 2, new[] { View(1) },
            new[] { Damage(), Death() }, intern: true);

        Assert.Contains("e2", delta.Removed);
        var damage = Assert.Single(delta.Events, e => e.Type == WireEventType.Damage);
        var death = Assert.Single(delta.Events, e => e.Type == WireEventType.Death);
        Assert.Equal(attacker, damage.Source);
        Assert.Equal(victim, damage.Target);
        Assert.Equal(victim, death.Target);
    }

    [Fact]
    public void KillingBlow_JsonDelta_RetainsRemovedParticipantIds()
    {
        var state = new SnapshotDeltaState(0);
        Encode(state, 1, new[] { View(1), View(2) },
            System.Array.Empty<PendingGameEvent>(), intern: false);

        SnapshotMessage delta = Encode(state, 2, new[] { View(1) },
            new[] { Damage(), Death() }, intern: false);

        var damage = Assert.Single(delta.Events, e => e.Type == WireEventType.Damage);
        Assert.Equal("e1", damage.SourceId);
        Assert.Equal("e2", damage.TargetId);
        Assert.Equal(0u, damage.Source);
        Assert.Equal(0u, damage.Target);
    }

    [Fact]
    public void EventForNeverSentParticipant_RemainsHidden()
    {
        var state = new SnapshotDeltaState(0);
        Encode(state, 1, new[] { View(1) },
            System.Array.Empty<PendingGameEvent>(), intern: true);

        SnapshotMessage delta = Encode(state, 2, new[] { View(1) },
            new[] { Damage() }, intern: true);

        var damage = Assert.Single(delta.Events);
        Assert.Equal(0u, damage.Target);
        Assert.NotEqual(0u, damage.Source); // the attacker is still visible
        Assert.Equal("", damage.TargetId);
    }

    [Fact]
    public void RemovedParticipantFallback_IsClearedBeforeNextTick()
    {
        var state = new SnapshotDeltaState(0);
        Encode(state, 1, new[] { View(1), View(2) },
            System.Array.Empty<PendingGameEvent>(), intern: true);
        Encode(state, 2, new[] { View(1) }, new[] { Damage() }, intern: true);

        SnapshotMessage next = Encode(state, 3, new[] { View(1) },
            new[] { Damage() }, intern: true);

        var damage = Assert.Single(next.Events);
        Assert.Equal(0u, damage.Target);
        Assert.NotEqual(0u, damage.Source); // the attacker is still visible
    }
}
