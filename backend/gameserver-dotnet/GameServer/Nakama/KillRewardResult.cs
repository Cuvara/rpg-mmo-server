namespace GameServer.Nakama;

/// <summary>v2 grant details. Nakama omits the gold balance on receipt replays.</summary>
public sealed record KillRewardResult(KillRewardOutcome Outcome, IReadOnlyDictionary<string, long> Granted,
    long? GoldBalance, long CatalogVersion, IReadOnlyList<string> Capped)
{
    internal static KillRewardResult WithOutcome(KillRewardOutcome outcome) =>
        new(outcome, new Dictionary<string, long>(), null, 0, Array.Empty<string>());
}
