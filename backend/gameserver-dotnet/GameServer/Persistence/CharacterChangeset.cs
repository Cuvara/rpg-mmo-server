using System.Collections.ObjectModel;
using System.Numerics;
using System.Text.Json;
using System.Text.Json.Serialization;

namespace GameServer.Persistence;

/// <summary>A resolved character resource delta, with the catalog's cap and stack rule.</summary>
public sealed record CharacterEntry(string ResourceId, long Delta, bool IsItem, long Cap, int StackMax, string? InstanceId = null);

/// <summary>An atomic character operation; the operation id must be reused on retries.</summary>
public sealed record CharacterChangeset(string OperationId, string CharacterId, string Reason, long CatalogVersion,
    IReadOnlyList<CharacterEntry> Entries);

/// <summary>Whether the operation changed resources, replayed a receipt, or moved nothing.</summary>
public enum ChangesetStatus
{
    /// <summary>Resources and receipt were committed together.</summary>
    Applied,
    /// <summary>The original receipt was returned without changing resources.</summary>
    Replayed,
    /// <summary>Nothing was written.</summary>
    Refused
}

/// <summary>Balances after the operation and changed bag rows (quantity zero means deleted).</summary>
public sealed record CharacterChangesetResult(ChangesetStatus Status, string? RefusalReason, string? RefusalResource,
    IReadOnlyDictionary<string, long> Balances, IReadOnlyList<CharacterItem> ChangedItems);

// Both stores use the same pure planner. It works on detached snapshots and never
// mutates a store, so a refusal cannot leak a preceding currency or stack change.
internal static class CharacterChangesetPlanner
{
    internal static CharacterChangeset Snapshot(CharacterChangeset cs)
    {
        ArgumentNullException.ThrowIfNull(cs);
        RequireOperationId(cs.OperationId);
        MemoryCharacterStore.Require(cs.CharacterId, nameof(cs.CharacterId));
        MemoryCharacterStore.Require(cs.Reason, nameof(cs.Reason));
        ArgumentNullException.ThrowIfNull(cs.Entries);
        if (cs.CatalogVersion < 0 || cs.Entries.Count is < 1 or > 64)
            throw new CharacterStoreException(CharacterStoreError.InvalidArgument, "invalid changeset version or entry count");
        var entries = cs.Entries.ToArray();
        var ids = new HashSet<string>(StringComparer.Ordinal);
        foreach (var e in entries)
        {
            ArgumentNullException.ThrowIfNull(e);
            MemoryCharacterStore.Require(e.ResourceId, nameof(e.ResourceId));
            if (!ids.Add(e.ResourceId) || e.Delta == 0 || e.Cap < 0 || (e.IsItem && e.StackMax < 1))
                throw new CharacterStoreException(CharacterStoreError.InvalidArgument, "invalid or duplicate entry");
        }
        return cs with { Entries = entries };
    }

    internal static void RequireOperationId(string operationId)
    {
        MemoryCharacterStore.Require(operationId, nameof(operationId));
        if (operationId.Length > 128 || operationId.Any(c =>
                !(char.IsAsciiLetterOrDigit(c) || c is '_' or '.' or ':' or '-')))
            throw new CharacterStoreException(CharacterStoreError.InvalidArgument, "invalid operation id");
    }

    internal static bool Same(CharacterChangeset a, CharacterChangeset b)
        => a.CharacterId == b.CharacterId && a.Reason == b.Reason && a.CatalogVersion == b.CatalogVersion
            && a.Entries.SequenceEqual(b.Entries);

    internal static CharacterChangesetResult Refuse(string reason, string? resource = null)
        => Freeze(new(ChangesetStatus.Refused, reason, resource, new Dictionary<string, long>(), []));

    internal static CharacterChangesetResult Freeze(CharacterChangesetResult result)
        => result with
        {
            Balances = new ReadOnlyDictionary<string, long>(new Dictionary<string, long>(result.Balances, StringComparer.Ordinal)),
            ChangedItems = Array.AsReadOnly(result.ChangedItems.ToArray())
        };

    internal static CharacterChangesetResult Plan(CharacterChangeset cs, IReadOnlyDictionary<string, long> currencies,
        IReadOnlyList<CharacterItem> items, int bagCapacity)
    {
        var balances = new Dictionary<string, long>(StringComparer.Ordinal);
        var bag = items.Where(i => i.Container == ItemContainer.Bag).ToDictionary(i => i.InstanceId, StringComparer.Ordinal);
        var changed = new Dictionary<string, CharacterItem>(StringComparer.Ordinal);
        foreach (var e in cs.Entries.Where(e => !e.IsItem))
        {
            BigInteger after = (BigInteger)currencies.GetValueOrDefault(e.ResourceId) + e.Delta;
            if (after < 0) return Refuse("insufficient_balance", e.ResourceId);
            if (after > long.MaxValue || (e.Cap != 0 && after > e.Cap)) return Refuse("cap_exceeded", e.ResourceId);
            balances[e.ResourceId] = (long)after;
        }

        // Debit all bag items before allocating credits, so a sold stack frees its slot.
        foreach (var e in cs.Entries.Where(e => e.IsItem && e.Delta < 0))
        {
            BigInteger remaining = -(BigInteger)e.Delta; // long.MinValue is a valid refusal, never overflow.
            var stacks = bag.Values.Where(i => i.ItemId == e.ResourceId)
                .OrderBy(i => i.InstanceId == e.InstanceId ? 0 : 1).ThenBy(i => i.BagIndex)
                .ThenBy(i => i.InstanceId, StringComparer.Ordinal).ToArray();
            if (stacks.Aggregate(BigInteger.Zero, (sum, i) => sum + i.Quantity) < remaining)
                return Refuse("insufficient_balance", e.ResourceId);
            foreach (var stack in stacks)
            {
                int take = (int)BigInteger.Min(remaining, stack.Quantity);
                var after = stack with { Quantity = stack.Quantity - take };
                changed[stack.InstanceId] = after;
                if (after.Quantity == 0) bag.Remove(stack.InstanceId); else bag[stack.InstanceId] = after;
                remaining -= take;
                if (remaining == 0) break;
            }
        }

        foreach (var e in cs.Entries.Where(e => e.IsItem && e.Delta > 0))
        {
            long remaining = e.Delta;
            foreach (var stack in bag.Values.Where(i => i.ItemId == e.ResourceId && i.Quantity < e.StackMax)
                         .OrderBy(i => i.BagIndex).ThenBy(i => i.InstanceId, StringComparer.Ordinal).ToArray())
            {
                int add = (int)Math.Min(remaining, (long)e.StackMax - stack.Quantity);
                var after = stack with { Quantity = stack.Quantity + add };
                bag[stack.InstanceId] = changed[stack.InstanceId] = after;
                remaining -= add;
                if (remaining == 0) break;
            }
            long needed = remaining / e.StackMax + (remaining % e.StackMax == 0 ? 0 : 1);
            if (needed > (long)bagCapacity - bag.Count) return Refuse("inventory_full", e.ResourceId);
            var usedIndices = bag.Values.Where(i => i.BagIndex.HasValue).Select(i => i.BagIndex!.Value).ToHashSet();
            int next = 0;
            while (remaining > 0)
            {
                while (usedIndices.Contains(next)) next++;
                int quantity = (int)Math.Min(remaining, e.StackMax);
                var stack = new CharacterItem(Guid.NewGuid().ToString(), cs.CharacterId, e.ResourceId, quantity,
                    ItemContainer.Bag, null, next, cs.OperationId);
                usedIndices.Add(next);
                bag.Add(stack.InstanceId, stack);
                changed.Add(stack.InstanceId, stack);
                remaining -= quantity;
            }
        }
        return Freeze(new(ChangesetStatus.Applied, null, null, balances, changed.Values.ToArray()));
    }
}

// Explicit metadata is required for every persisted JSON shape (NativeAOT).
[JsonSerializable(typeof(CharacterChangeset))]
[JsonSerializable(typeof(CharacterEntry[]))]
[JsonSerializable(typeof(CharacterChangesetResult))]
[JsonSerializable(typeof(EconomyOpChangeset))]
internal partial class EconomyPersistenceJson : JsonSerializerContext;

/// <summary>In-memory character changesets and receipts, under the character store's transaction lock.</summary>
public sealed partial class MemoryCharacterStore
{
    private readonly int _bagCapacity;
    private readonly Dictionary<string, (CharacterChangeset Changeset, CharacterChangesetResult Result)> _changesets = new(StringComparer.Ordinal);

    /// <inheritdoc />
    public Task<CharacterChangesetResult> ApplyCharacterChangesetAsync(CharacterChangeset cs, CancellationToken ct)
    {
        cs = CharacterChangesetPlanner.Snapshot(cs);
        ct.ThrowIfCancellationRequested();
        lock (_gate)
        {
            if (_changesets.TryGetValue(cs.OperationId, out var receipt))
                return Task.FromResult(CharacterChangesetPlanner.Same(receipt.Changeset, cs)
                    ? receipt.Result with { Status = ChangesetStatus.Replayed }
                    : CharacterChangesetPlanner.Refuse("operation_id_reused"));
            RequireCharacter(cs.CharacterId);
            var currencies = _currencies.TryGetValue(cs.CharacterId, out var stored)
                ? new Dictionary<string, long>(stored, StringComparer.Ordinal) : new(StringComparer.Ordinal);
            currencies.TryAdd("experience", _states[cs.CharacterId].Xp);
            var result = CharacterChangesetPlanner.Plan(cs, currencies,
                _items.Values.Where(i => i.CharacterId == cs.CharacterId).ToArray(), _bagCapacity);
            if (result.Status == ChangesetStatus.Refused) return Task.FromResult(result);
            if (!_currencies.TryGetValue(cs.CharacterId, out stored))
                _currencies[cs.CharacterId] = stored = new(StringComparer.Ordinal);
            foreach (var (id, amount) in result.Balances) stored[id] = amount;
            if (result.Balances.TryGetValue("experience", out long xp))
                _states[cs.CharacterId] = _states[cs.CharacterId] with { Xp = xp };
            foreach (var row in result.ChangedItems)
                if (row.Quantity == 0) _items.Remove(row.InstanceId); else _items[row.InstanceId] = row;
            _changesets.Add(cs.OperationId, (cs, result));
            return Task.FromResult(result);
        }
    }
}
