using System.Collections.Concurrent;
using GameServer.Content;
using GameServer.Nakama;
using GameServer.Observability;
using GameServer.Persistence;
using Microsoft.Extensions.Logging;
using Shared.GameLogic.Content;
using Shared.GameLogic.EngineHooks;

namespace GameServer.Economy;

/// <summary>An intent resolved against one captured catalog snapshot.</summary>
public sealed record Changeset(string OperationId, string UserId, string CharacterId, string Reason,
    IReadOnlyList<ResourceEntry> Entries, string? InstanceId = null);

/// <summary>Rewards may clamp character credits; vendor operations and deliveries never clamp.</summary>
public sealed record ApplyOptions(bool ClampToCaps = false, bool Durable = false)
{
    public static readonly ApplyOptions Default = new();
    public static readonly ApplyOptions Rewards = new(true);
}

/// <summary>Only changed balances and bag rows; quantity zero denotes a removed stack.</summary>
public sealed record ChangesetOutcome(bool Applied, bool Replayed, bool Pending, string? RefusalReason,
    string? RefusalResource, long CatalogVersion, IReadOnlyDictionary<string, long> Balances,
    IReadOnlyList<CharacterItem> ChangedItems)
{
    public string OperationId { get; init; } = "";
    public string Reason { get; init; } = "";
}

/// <summary>Single entry point for character resources and account/character sagas.</summary>
public sealed class EconomyCore
{
    public const int AccountAttempts = 3;
    public static readonly TimeSpan AccountRetryBackoff = TimeSpan.FromMilliseconds(100);
    public static readonly TimeSpan OperationLease = TimeSpan.FromSeconds(60);
    private const string Compensating = "compensating:";
    private readonly ICharacterStore _characters;
    private readonly IEconomyOutbox _outbox;
    private readonly NakamaClient _nakama;
    private readonly Func<CatalogSnapshot> _catalog;
    private readonly ILogger _logger;
    private readonly GameMetrics? _metrics;
    private readonly int _bagCapacity;
    private readonly TimeProvider _clock;
    private readonly bool _accountAvailable;
    // Stripes bound lock memory while serializing a request with its reconciliation pass.
    private readonly SemaphoreSlim[] _operationGates = Enumerable.Range(0, 64).Select(_ => new SemaphoreSlim(1)).ToArray();
    private readonly SemaphoreSlim[] _levelGates = Enumerable.Range(0, 64).Select(_ => new SemaphoreSlim(1)).ToArray();
    private readonly ConcurrentDictionary<string, int> _levels = new(StringComparer.Ordinal);

    public event Action<string, string, ChangesetOutcome>? Applied;
    public event Action<string, string, int>? LevelChanged;

    public EconomyCore(ICharacterStore characters, IEconomyOutbox outbox, NakamaClient nakama,
        Func<CatalogSnapshot> catalog, ILogger logger, GameMetrics? metrics = null,
        int bagCapacity = int.MaxValue, TimeProvider? clock = null, bool accountAvailable = true)
    {
        ArgumentOutOfRangeException.ThrowIfNegative(bagCapacity);
        _characters = characters;
        _outbox = outbox;
        _nakama = nakama;
        _catalog = catalog;
        _logger = logger;
        _metrics = metrics;
        _bagCapacity = bagCapacity;
        _clock = clock ?? TimeProvider.System;
        _accountAvailable = accountAvailable;
    }

    /// <summary>Freeze reward entries once when cutting a batch; retries must reuse this result with Default options.</summary>
    public async Task<Changeset> PrepareRewardsAsync(Changeset cs, CatalogSnapshot snapshot, CancellationToken ct = default)
    {
        var resolved = Resolve(cs, snapshot);
        if (resolved.Error is not null) return cs;
        var balances = await _characters.ListCurrenciesAsync(cs.CharacterId, ct);
        var items = await _characters.ListItemsAsync(cs.CharacterId, ct);
        var entries = new List<CharacterEntry>();
        foreach (var entry in resolved.Character)
        {
            var adjusted = entry;
            if (!entry.IsItem && entry.Delta > 0)
            {
                long ceiling = entry.Cap == 0 ? long.MaxValue : entry.Cap;
                long available = Math.Max(0, ceiling - balances.GetValueOrDefault(entry.ResourceId));
                adjusted = entry with { Delta = Math.Min(entry.Delta, available) };
            }
            if (adjusted.Delta != 0) entries.Add(adjusted);
        }
        // Dropping an item reward is permitted only for an inventory refusal. Other errors
        // stay visible to ApplyAsync; no partially applied changeset is ever returned.
        while (entries.Count > 0)
        {
            var planned = CharacterChangesetPlanner.Plan(Character(cs, snapshot.Version, entries), balances, items, _bagCapacity);
            if (planned.RefusalReason != "inventory_full") break;
            int index = entries.FindIndex(e => e.ResourceId == planned.RefusalResource && e.IsItem && e.Delta > 0);
            if (index < 0) break;
            entries.RemoveAt(index);
            _metrics?.RecordEconomyRefusal("inventory_full");
        }
        return cs with { Entries = entries.Select(e => new ResourceEntry(e.ResourceId, e.Delta))
            .Concat(resolved.Account).ToArray() };
    }

    /// <summary>Apply off the tick thread; a Pending outcome must retain the same id and entries.</summary>
    public async Task<ChangesetOutcome> ApplyAsync(Changeset cs, CatalogSnapshot snapshot, ApplyOptions opts,
        CancellationToken ct = default)
    {
        ArgumentNullException.ThrowIfNull(cs);
        ArgumentNullException.ThrowIfNull(snapshot);
        var gate = Gate(cs.OperationId);
        await gate.WaitAsync(ct);
        try
        {
            var resolved = Resolve(cs, snapshot);
            if (resolved.Error is not null) return Refuse(cs, snapshot.Version, resolved.Error, resolved.Resource);
            if (opts.ClampToCaps)
            {
                // This convenience path is a one-shot batch preparation. Reward workers call
                // PrepareRewardsAsync explicitly and retain the result for Unknown retries.
                cs = await PrepareRewardsAsync(cs, snapshot, ct);
                if (cs.Entries.Count == 0)
                {
                    var unchanged = Outcome(cs, snapshot.Version, applied: true);
                    Notify(Applied, handler => handler(cs.UserId, cs.CharacterId, unchanged));
                    return unchanged;
                }
                resolved = Resolve(cs, snapshot);
            }
            var op = new EconomyOp(cs.OperationId, cs.CharacterId, cs.UserId, cs.Reason, snapshot.Version,
                new(resolved.Character, resolved.Account), "pending", FirstSide(resolved.Character, resolved.Account));
            var existing = await _outbox.GetAsync(cs.OperationId, ct);
            if (existing is not null)
            {
                // A replay retains its original catalog rules, even after a live swap.
                if (!SameIntent(existing, op)) return Refuse(cs, snapshot.Version, "operation_id_reused");
                // A refused delivery has no receipt and must be retried with its delivery
                // id after bag space or cap headroom becomes available.
                if (existing.State == "failed" && existing.Changeset.AccountEntries.Count == 0 && !existing.Compensated)
                {
                    await _outbox.UpdateStateAsync(existing.OperationId, "pending", null, false, ct);
                    existing = existing with { State = "pending", LastError = null };
                }
                return await DriveOrReplayAsync(existing, snapshot, ct);
            }
            if (resolved.Account.Count > 0 && !_accountAvailable)
                return Refuse(cs, snapshot.Version, "store_unavailable");
            if (resolved.Account.Count == 0 && !opts.Durable)
            {
                var result = await ApplyCharacterAsync(op, compensation: false, ct);
                return await FinishAsync(op, result, snapshot, ct);
            }
            if (resolved.Character.Count > 0)
            {
                if (await _characters.LoadCharacterAsync(cs.CharacterId, cs.UserId, ct) is null)
                    return Refuse(cs, snapshot.Version, "store_unavailable");
                var balances = await _characters.ListCurrenciesAsync(cs.CharacterId, ct);
                var items = await _characters.ListItemsAsync(cs.CharacterId, ct);
                var precheck = CharacterChangesetPlanner.Plan(Character(cs, snapshot.Version, resolved.Character), balances, items, _bagCapacity);
                if (precheck.Status == ChangesetStatus.Refused)
                    return Refuse(cs, snapshot.Version, precheck.RefusalReason!, precheck.RefusalResource);
            }
            // Account-only work also gets a row before sending: a lost response can never
            // fall into the gap between the account commit and creating recovery work.
            await _outbox.InsertAsync(op, ct);
            return await DriveOrReplayAsync(op, snapshot, ct);
        }
        catch (InvalidOperationException ex) when (ex.Message == "operation_id_reused")
        {
            return Refuse(cs, snapshot.Version, "operation_id_reused");
        }
        catch (OperationCanceledException) when (ct.IsCancellationRequested) { throw; }
        catch (Exception ex)
        {
            _logger.LogWarning("Economy operation {OperationId} unavailable ({ErrorType}); retain its id", cs.OperationId, ex.GetType().Name);
            return Outcome(cs, snapshot.Version, pending: true);
        }
        finally { gate.Release(); }
    }

    /// <summary>Re-drive an already claimed row, using its persisted holder split and catalog rules.</summary>
    public async Task<ChangesetOutcome> ResumeAsync(EconomyOp op, CancellationToken ct = default)
    {
        var gate = Gate(op.OperationId);
        await gate.WaitAsync(ct);
        try
        {
            var latest = await _outbox.GetAsync(op.OperationId, ct);
            if (latest?.State is "done" or "failed") return await DriveOrReplayAsync(latest, _catalog(), ct);
            return await DriveClaimedAsync(latest ?? op, _catalog(), ct);
        }
        finally { gate.Release(); }
    }

    private async Task<ChangesetOutcome> DriveOrReplayAsync(EconomyOp op, CatalogSnapshot snapshot, CancellationToken ct)
    {
        var claimed = await _outbox.TryClaimAsync(op.OperationId, OperationLease, ct);
        if (claimed is not null) return await DriveClaimedAsync(claimed, snapshot, ct);
        var stored = await _outbox.GetAsync(op.OperationId, ct);
        if (stored?.State == "failed") return Refuse(Intent(stored), stored.CatalogVersion,
            Refusal(stored.LastError).Reason, Refusal(stored.LastError).Resource);
        if (stored?.State == "done")
        {
            var character = await ApplyCharacterAsync(stored, false, ct);
            // The durable terminal state proves completion even if a receipt store is offline.
            if (character.Unknown || character.Refused) character = SideResult.Empty;
            var account = _accountAvailable ? await ApplyAccountAsync(stored, false, 1, ct) : SideResult.Empty;
            if (account.Unknown || account.Refused) account = SideResult.Empty;
            return await FinishAsync(stored, Merge(character, account) with { Replayed = true }, snapshot, ct);
        }
        return Outcome(Intent(op), op.CatalogVersion, pending: true);
    }

    private async Task<ChangesetOutcome> DriveClaimedAsync(EconomyOp op, CatalogSnapshot snapshot, CancellationToken ct)
    {
        if (op.LastError?.StartsWith(Compensating, StringComparison.Ordinal) == true)
            return await CompensateAsync(op, snapshot, ct);
        SideResult first = SideResult.Empty;
        if (op.State == "pending")
        {
            first = await ApplySideAsync(op, op.FirstSide, false, ct);
            if (first.Refused)
            {
                await _outbox.UpdateStateAsync(op.OperationId, "failed", Error(first), false, ct);
                return Refuse(Intent(op), op.CatalogVersion, first.Reason!, first.Resource);
            }
            if (first.Unknown)
            {
                await _outbox.UpdateStateAsync(op.OperationId, "pending", null, false, ct);
                return Outcome(Intent(op), op.CatalogVersion, pending: true);
            }
            await _outbox.UpdateStateAsync(op.OperationId, "debited", null, false, ct);
            var claimed = await _outbox.TryClaimAsync(op.OperationId, OperationLease, ct);
            if (claimed is null) return Outcome(Intent(op), op.CatalogVersion, pending: true);
            op = claimed;
        }
        else
        {
            // Replaying the first receipt recovers the changed rows and after-balances
            // for a complete push even when a process died between the two stores.
            first = op.FirstSide == "account" && !_accountAvailable
                ? SideResult.Empty : await ApplySideAsync(op, op.FirstSide, false, ct);
            if (first.Unknown) return await LeavePendingAsync(op, null, ct);
            if (first.Refused) return await LeavePendingAsync(op, Error(first), ct);
        }
        var secondSide = op.FirstSide == "account" ? "character" : "account";
        var second = await ApplySideAsync(op, secondSide, false, ct);
        if (second.Unknown) return await LeavePendingAsync(op, null, ct);
        if (second.Refused)
        {
            // Persist the compensation decision BEFORE sending it. Never retry a refused
            // second leg after a refund may have committed but its response was lost.
            string error = Compensating + Error(second);
            await _outbox.UpdateStateAsync(op.OperationId, "debited", error, false, ct);
            var claimed = await _outbox.TryClaimAsync(op.OperationId, OperationLease, ct);
            if (claimed is null) return Outcome(Intent(op), op.CatalogVersion, pending: true);
            return await CompensateAsync(claimed, snapshot, ct);
        }
        await _outbox.UpdateStateAsync(op.OperationId, "done", null, false, ct);
        return await FinishAsync(op, Merge(first, second), snapshot, ct);
    }

    private async Task<ChangesetOutcome> CompensateAsync(EconomyOp op, CatalogSnapshot snapshot, CancellationToken ct)
    {
        var result = await ApplySideAsync(op, op.FirstSide, true, ct);
        if (result.Unknown || result.Refused)
        {
            if (result.Refused) _logger.LogError("Economy compensation {OperationId} refused: {Reason}; retained for reconciliation",
                CompensationId(op.OperationId), result.Reason);
            return await LeavePendingAsync(op, op.LastError, ct);
        }
        await _outbox.UpdateStateAsync(op.OperationId, "failed", op.LastError, true, ct);
        _metrics?.RecordEconomyCompensation();
        // A refund changes resources too. Publish its actual after-values, then report
        // the original second-leg refusal to the caller.
        var compensation = op with { OperationId = CompensationId(op.OperationId), Reason = op.Reason + ":comp" };
        await FinishAsync(compensation, result, snapshot, ct);
        var refusal = Refusal(op.LastError);
        return Refuse(Intent(op), op.CatalogVersion, refusal.Reason, refusal.Resource);
    }

    private async Task<ChangesetOutcome> LeavePendingAsync(EconomyOp op, string? error, CancellationToken ct)
    {
        await _outbox.UpdateStateAsync(op.OperationId, op.State, error, false, ct);
        return Outcome(Intent(op), op.CatalogVersion, pending: true);
    }

    private Task<SideResult> ApplySideAsync(EconomyOp op, string side, bool compensation, CancellationToken ct) => side == "character"
        ? ApplyCharacterAsync(op, compensation, ct)
        : ApplyAccountAsync(op, compensation, op.Changeset.CharacterEntries.Count == 0 ? AccountAttempts : 1, ct);

    private async Task<SideResult> ApplyCharacterAsync(EconomyOp op, bool compensation, CancellationToken ct)
    {
        if (op.Changeset.CharacterEntries.Count == 0) return SideResult.Empty;
        try
        {
            var entries = compensation ? op.Changeset.CharacterEntries.Select(e => e with { Delta = checked(-e.Delta) }).ToArray()
                : op.Changeset.CharacterEntries;
            var result = await _characters.ApplyCharacterChangesetAsync(new(compensation ? CompensationId(op.OperationId) : op.OperationId,
                op.CharacterId, compensation ? op.Reason + ":comp" : op.Reason, op.CatalogVersion, entries), ct);
            _metrics?.RecordEconomyChangeset("character", result.Status.ToString().ToLowerInvariant());
            return new(result.Status == ChangesetStatus.Refused, false, result.Status == ChangesetStatus.Replayed,
                result.RefusalReason, result.RefusalResource, result.Balances, result.ChangedItems);
        }
        catch (OperationCanceledException) when (ct.IsCancellationRequested) { throw; }
        catch (CharacterStoreException)
        {
            // Typed validation/ownership failures guarantee that no transaction moved
            // resources; a second-leg failure must therefore trigger compensation.
            _metrics?.RecordEconomyChangeset("character", "refused");
            return new(true, false, false, "store_unavailable", null, new Dictionary<string, long>(), []);
        }
        catch (Exception ex)
        {
            _logger.LogWarning("Character economy {OperationId} unavailable ({ErrorType})", op.OperationId, ex.GetType().Name);
            _metrics?.RecordEconomyChangeset("character", "unknown");
            return SideResult.Unavailable;
        }
    }

    private async Task<SideResult> ApplyAccountAsync(EconomyOp op, bool compensation, int attempts, CancellationToken ct)
    {
        if (op.Changeset.AccountEntries.Count == 0) return SideResult.Empty;
        if (!_accountAvailable)
            return compensation ? SideResult.Unavailable : SideResult.Empty with { Refused = true, Reason = "store_unavailable" };
        var entries = compensation ? op.Changeset.AccountEntries.Select(e => new ResourceEntry(e.ResourceId, checked(-e.Delta))).ToArray()
            : op.Changeset.AccountEntries;
        for (int attempt = 0; ; attempt++)
        {
            var result = await _nakama.EconomyApplyAsync(op.UserId, compensation ? CompensationId(op.OperationId) : op.OperationId,
                compensation ? op.Reason + ":comp" : op.Reason, op.CatalogVersion, entries, "gameserver", ct);
            _metrics?.RecordEconomyChangeset("account", result.Outcome.ToString().ToLowerInvariant());
            if (result.Outcome != EconomyApplyOutcome.Unknown || attempt + 1 >= attempts)
                return new(result.Outcome == EconomyApplyOutcome.Refused, result.Outcome == EconomyApplyOutcome.Unknown,
                    result.Outcome == EconomyApplyOutcome.Replayed, result.Reason, result.Resource, result.Balances, []);
            await Task.Delay(AccountRetryBackoff * (1 << attempt), _clock, ct);
        }
    }

    private async Task<ChangesetOutcome> FinishAsync(EconomyOp op, SideResult result, CatalogSnapshot snapshot, CancellationToken ct)
    {
        if (result.Refused) return Refuse(Intent(op), op.CatalogVersion, result.Reason!, result.Resource);
        if (result.Unknown) return Outcome(Intent(op), op.CatalogVersion, pending: true);
        var outcome = Outcome(Intent(op), op.CatalogVersion, applied: true, replayed: result.Replayed,
            balances: result.Balances, items: result.Items);
        Notify(Applied, handler => handler(op.UserId, op.CharacterId, outcome));
        var curve = snapshot.Catalog.LevelCurve;
        if (curve is not null && result.Balances.TryGetValue(curve.ResourceId, out long experience))
        {
            var levelGate = _levelGates[(uint)StringComparer.Ordinal.GetHashCode(op.CharacterId) % (uint)_levelGates.Length];
            await levelGate.WaitAsync(ct);
            try
            {
                var state = await _characters.LoadCharacterAsync(op.CharacterId, op.UserId, ct);
                // A replay can carry an old after-balance. Level always derives from the
                // current persisted resource, so replaying an earlier receipt cannot delevel.
                var current = await _characters.ListCurrenciesAsync(op.CharacterId, ct);
                experience = current.GetValueOrDefault(curve.ResourceId, experience);
                int previous = _levels.GetOrAdd(op.CharacterId, state?.Level ?? 1);
                int level = ContentHooks.LevelFor(curve, experience, previous);
                _levels[op.CharacterId] = level;
                if (level != previous) Notify(LevelChanged, handler => handler(op.UserId, op.CharacterId, level));
            }
            finally { levelGate.Release(); }
        }
        return outcome;
    }

    private void Notify<T>(T? handlers, Action<T> invoke) where T : Delegate
    {
        if (handlers is null) return;
        foreach (T handler in handlers.GetInvocationList())
            try { invoke(handler); }
            catch (Exception ex) { _logger.LogError("Economy event handler failed ({ErrorType})", ex.GetType().Name); }
    }

    public static string CompensationId(string operationId) => operationId[..Math.Min(operationId.Length, 123)] + ":comp";

    private SemaphoreSlim Gate(string operationId) => _operationGates[(uint)StringComparer.Ordinal.GetHashCode(operationId ?? "") % (uint)_operationGates.Length];

    private static CharacterChangeset Character(Changeset cs, long version, IReadOnlyList<CharacterEntry> entries)
        => new(cs.OperationId, cs.CharacterId, cs.Reason, version, entries);
    private static Changeset Intent(EconomyOp op) => new(op.OperationId, op.UserId, op.CharacterId, op.Reason, []);
    private static string FirstSide(IReadOnlyList<CharacterEntry> character, IReadOnlyList<ResourceEntry> account)
        => character.Count == 0 || (account.Any(e => e.Delta < 0) && !character.Any(e => e.Delta < 0)) ? "account" : "character";

    private static bool SameIntent(EconomyOp a, EconomyOp b)
        => a.UserId == b.UserId && a.CharacterId == b.CharacterId && a.Reason == b.Reason
            && a.Changeset.CharacterEntries.Select(e => (e.ResourceId, e.Delta, e.IsItem, e.InstanceId))
                .SequenceEqual(b.Changeset.CharacterEntries.Select(e => (e.ResourceId, e.Delta, e.IsItem, e.InstanceId)))
            && a.Changeset.AccountEntries.Select(e => (e.ResourceId, e.Delta))
                .SequenceEqual(b.Changeset.AccountEntries.Select(e => (e.ResourceId, e.Delta)));

    private static (IReadOnlyList<CharacterEntry> Character, IReadOnlyList<ResourceEntry> Account, string? Error, string? Resource)
        Resolve(Changeset cs, CatalogSnapshot snapshot)
    {
        try { CharacterChangesetPlanner.RequireOperationId(cs.OperationId); }
        catch (CharacterStoreException) { return ([], [], "invalid_field", "operation_id"); }
        if (string.IsNullOrWhiteSpace(cs.CharacterId) || string.IsNullOrWhiteSpace(cs.UserId) || string.IsNullOrWhiteSpace(cs.Reason))
            return ([], [], "invalid_field", null);
        if (cs.Entries is null || cs.Entries.Count is < 1 or > 64) return ([], [], "too_many_entries", null);
        var character = new List<CharacterEntry>();
        var account = new List<ResourceEntry>();
        var seen = new HashSet<string>(StringComparer.Ordinal);
        foreach (var entry in cs.Entries)
        {
            if (entry is null) return ([], [], "invalid_field", null);
            if (!seen.Add(entry.ResourceId)) return ([], [], "duplicate_resource", entry.ResourceId);
            if (entry.Delta == 0) return ([], [], "zero_delta", entry.ResourceId);
            // Every debit must have a representable inverse for compensation.
            if (entry.Delta == long.MinValue) return ([], [], "delta_out_of_range", entry.ResourceId);
            if (snapshot.Catalog.TryGetCurrency(entry.ResourceId, out var currency))
            {
                if (currency.Holder == CurrencyHolder.Account) account.Add(entry);
                else if (currency.Holder == CurrencyHolder.Character) character.Add(new(entry.ResourceId, entry.Delta, false, currency.Cap, 1));
                else return ([], [], "wrong_holder", entry.ResourceId);
            }
            else if (snapshot.Catalog.TryGetItem(entry.ResourceId, out var item))
                character.Add(new(entry.ResourceId, entry.Delta, true, 0, item.StackMax, entry.Delta < 0 ? cs.InstanceId : null));
            else return ([], [], "unknown_resource", entry.ResourceId);
        }
        return (character.ToArray(), account.ToArray(), null, null);
    }

    private ChangesetOutcome Refuse(Changeset cs, long version, string reason, string? resource = null)
    {
        _metrics?.RecordEconomyRefusal(reason);
        return Outcome(cs, version) with { RefusalReason = reason, RefusalResource = resource };
    }

    private static ChangesetOutcome Outcome(Changeset cs, long version, bool applied = false, bool replayed = false,
        bool pending = false, IReadOnlyDictionary<string, long>? balances = null, IReadOnlyList<CharacterItem>? items = null)
        => new(applied, replayed, pending, null, null, version, balances ?? new Dictionary<string, long>(), items ?? [])
        { OperationId = cs.OperationId, Reason = cs.Reason };

    private sealed record SideResult(bool Refused, bool Unknown, bool Replayed, string? Reason, string? Resource,
        IReadOnlyDictionary<string, long> Balances, IReadOnlyList<CharacterItem> Items)
    {
        internal static readonly SideResult Empty = new(false, false, true, null, null, new Dictionary<string, long>(), []);
        internal static readonly SideResult Unavailable = Empty with { Unknown = true };
    }
    private static SideResult Merge(SideResult a, SideResult b) => new(a.Refused || b.Refused, a.Unknown || b.Unknown,
        a.Replayed && b.Replayed, a.Reason ?? b.Reason, a.Resource ?? b.Resource,
        a.Balances.Concat(b.Balances).ToDictionary(p => p.Key, p => p.Value, StringComparer.Ordinal), a.Items.Concat(b.Items).ToArray());
    private static string Error(SideResult result) => result.Reason + (result.Resource is null ? "" : ":" + result.Resource);
    private static (string Reason, string? Resource) Refusal(string? error)
    {
        if (error?.StartsWith(Compensating, StringComparison.Ordinal) == true) error = error[Compensating.Length..];
        var parts = (error ?? "store_unavailable").Split(':', 2);
        return (parts[0], parts.Length == 2 ? parts[1] : null);
    }
}
