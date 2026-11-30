using Shared.GameLogic.Content;

namespace GameServer.Persistence;

/// <summary>Resolved holder split, persisted so retries use the original catalog rules.</summary>
public sealed record EconomyOpChangeset(IReadOnlyList<CharacterEntry> CharacterEntries, IReadOnlyList<ResourceEntry> AccountEntries);

/// <summary>A cross-store operation and its durable reconciliation state.</summary>
public sealed record EconomyOp(string OperationId, string CharacterId, string UserId, string Reason, long CatalogVersion,
    EconomyOpChangeset Changeset, string State, string FirstSide, int Attempts = 0, string? LastError = null,
    bool Compensated = false, DateTimeOffset? LeaseUntil = null, DateTimeOffset CreatedAt = default, DateTimeOffset UpdatedAt = default);

/// <summary>Durable, leased work queue for account/character economy operations.</summary>
public interface IEconomyOutbox
{
    /// <summary>Read an operation, including terminal states, without claiming or changing it.</summary>
    Task<EconomyOp?> GetAsync(string operationId, CancellationToken ct = default);
    /// <summary>Insert once; false on an identical replay, throws on conflicting operation-id reuse.</summary>
    Task<bool> InsertAsync(EconomyOp op, CancellationToken ct = default);
    /// <summary>Claim an unfinished, unleased operation and increment its attempts; null if unavailable.</summary>
    Task<EconomyOp?> TryClaimAsync(string operationId, TimeSpan lease, CancellationToken ct = default);
    /// <summary>Claim up to max unfinished rows last updated before olderThan, skipping active leases.</summary>
    Task<IReadOnlyList<EconomyOp>> ClaimDueAsync(DateTimeOffset olderThan, TimeSpan lease, int max, CancellationToken ct = default);
    /// <summary>Persist the next state, error and compensation flag, and release the lease.</summary>
    Task UpdateStateAsync(string operationId, string state, string? lastError, bool compensated, CancellationToken ct = default);
    /// <summary>Count pending and debited rows, including leased rows.</summary>
    Task<long> CountPendingAsync(CancellationToken ct = default);
}

internal static class EconomyOutboxRules
{
    internal static bool Unfinished(EconomyOp op) => op.State is "pending" or "debited";
    internal static void State(string state)
    {
        if (state is not ("pending" or "debited" or "done" or "failed")) throw new ArgumentException("invalid outbox state", nameof(state));
    }
    internal static void Lease(TimeSpan lease)
    {
        if (lease <= TimeSpan.Zero) throw new ArgumentOutOfRangeException(nameof(lease));
    }
    internal static EconomyOp Snapshot(EconomyOp op)
    {
        ArgumentNullException.ThrowIfNull(op);
        CharacterChangesetPlanner.RequireOperationId(op.OperationId);
        MemoryCharacterStore.Require(op.CharacterId, nameof(op.CharacterId));
        MemoryCharacterStore.Require(op.UserId, nameof(op.UserId));
        MemoryCharacterStore.Require(op.Reason, nameof(op.Reason));
        State(op.State);
        if (op.FirstSide is not ("account" or "character")) throw new ArgumentException("invalid first side", nameof(op));
        if (op.Attempts < 0 || op.CatalogVersion < 0) throw new ArgumentOutOfRangeException(nameof(op));
        return op with { Changeset = Freeze(op.Changeset) };
    }
    internal static EconomyOpChangeset Freeze(EconomyOpChangeset changeset)
        => new(Array.AsReadOnly(changeset.CharacterEntries.ToArray()), Array.AsReadOnly(changeset.AccountEntries.ToArray()));
    internal static bool Same(EconomyOp a, EconomyOp b)
        => a.CharacterId == b.CharacterId && a.UserId == b.UserId && a.Reason == b.Reason
            && a.CatalogVersion == b.CatalogVersion && a.FirstSide == b.FirstSide
            && a.Changeset.CharacterEntries.SequenceEqual(b.Changeset.CharacterEntries)
            && a.Changeset.AccountEntries.Select(e => (e.ResourceId, e.Delta))
                .SequenceEqual(b.Changeset.AccountEntries.Select(e => (e.ResourceId, e.Delta)));
}

/// <summary>Thread-safe in-memory outbox with the same lease behavior as Postgres.</summary>
public sealed class MemoryEconomyOutbox : IEconomyOutbox
{
    private readonly object _gate = new();
    private readonly Dictionary<string, EconomyOp> _ops = new(StringComparer.Ordinal);
    private readonly TimeProvider _time;

    /// <summary>Build an empty outbox; the optional clock supports deterministic lease tests.</summary>
    public MemoryEconomyOutbox(TimeProvider? timeProvider = null) => _time = timeProvider ?? TimeProvider.System;

    /// <inheritdoc />
    public Task<EconomyOp?> GetAsync(string operationId, CancellationToken ct = default)
    {
        ct.ThrowIfCancellationRequested();
        lock (_gate)
            return Task.FromResult(_ops.TryGetValue(operationId, out var op)
                ? op with { Changeset = EconomyOutboxRules.Freeze(op.Changeset) } : null);
    }

    /// <inheritdoc />
    public Task<bool> InsertAsync(EconomyOp op, CancellationToken ct = default)
    {
        op = EconomyOutboxRules.Snapshot(op);
        ct.ThrowIfCancellationRequested();
        lock (_gate)
        {
            if (_ops.TryGetValue(op.OperationId, out var existing))
            {
                if (!EconomyOutboxRules.Same(existing, op)) throw new InvalidOperationException("operation_id_reused");
                return Task.FromResult(false);
            }
            var now = _time.GetUtcNow();
            _ops.Add(op.OperationId, op with
            {
                CreatedAt = op.CreatedAt == default ? now : op.CreatedAt,
                UpdatedAt = op.UpdatedAt == default ? now : op.UpdatedAt
            });
            return Task.FromResult(true);
        }
    }

    /// <inheritdoc />
    public Task<EconomyOp?> TryClaimAsync(string operationId, TimeSpan lease, CancellationToken ct = default)
    {
        EconomyOutboxRules.Lease(lease);
        ct.ThrowIfCancellationRequested();
        lock (_gate)
        {
            var now = _time.GetUtcNow();
            if (!_ops.TryGetValue(operationId, out var op) || !EconomyOutboxRules.Unfinished(op) || op.LeaseUntil > now)
                return Task.FromResult<EconomyOp?>(null);
            return Task.FromResult<EconomyOp?>(Claim(op, now, lease));
        }
    }

    /// <inheritdoc />
    public Task<IReadOnlyList<EconomyOp>> ClaimDueAsync(DateTimeOffset olderThan, TimeSpan lease, int max, CancellationToken ct = default)
    {
        EconomyOutboxRules.Lease(lease);
        ArgumentOutOfRangeException.ThrowIfNegative(max);
        ct.ThrowIfCancellationRequested();
        lock (_gate)
        {
            var now = _time.GetUtcNow();
            var due = _ops.Values.Where(op => EconomyOutboxRules.Unfinished(op) && op.UpdatedAt <= olderThan
                    && !(op.LeaseUntil > now)).OrderBy(op => op.UpdatedAt).ThenBy(op => op.OperationId, StringComparer.Ordinal)
                .Take(max).ToArray();
            return Task.FromResult<IReadOnlyList<EconomyOp>>(due.Select(op => Claim(op, now, lease)).ToArray());
        }
    }

    private EconomyOp Claim(EconomyOp op, DateTimeOffset now, TimeSpan lease)
    {
        var claimed = op with { LeaseUntil = now + lease, Attempts = checked(op.Attempts + 1), UpdatedAt = now };
        _ops[op.OperationId] = claimed;
        return claimed;
    }

    /// <inheritdoc />
    public Task UpdateStateAsync(string operationId, string state, string? lastError, bool compensated, CancellationToken ct = default)
    {
        EconomyOutboxRules.State(state);
        ct.ThrowIfCancellationRequested();
        lock (_gate)
        {
            if (!_ops.TryGetValue(operationId, out var op)) throw new KeyNotFoundException($"no economy operation {operationId}");
            _ops[operationId] = op with
            {
                State = state, LastError = lastError, Compensated = compensated, LeaseUntil = null, UpdatedAt = _time.GetUtcNow()
            };
        }
        return Task.CompletedTask;
    }

    /// <inheritdoc />
    public Task<long> CountPendingAsync(CancellationToken ct = default)
    {
        ct.ThrowIfCancellationRequested();
        lock (_gate) return Task.FromResult(_ops.Values.LongCount(EconomyOutboxRules.Unfinished));
    }
}
