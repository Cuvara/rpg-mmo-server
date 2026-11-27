using System.Collections.Concurrent;
using GameServer.Content;
using GameServer.Nakama;
using Microsoft.Extensions.Logging;
using Shared.GameLogic.Content;

namespace GameServer.Economy;

/// <summary>Memory-only character rewards; unacknowledged batches can be lost on a process crash, like reward_kills.</summary>
public sealed class KillCharacterRewards : IAsyncDisposable
{
    public const int MaxConsecutiveRefusals = 6;
    private sealed record Batch(string UserId, string CharacterId, IReadOnlyDictionary<string, long> Kills,
        Changeset Changeset, CatalogSnapshot Snapshot, bool Prepared = false);
    private readonly ConcurrentQueue<(string UserId, string MobType)> _kills = new();
    private readonly List<Batch> _retry = new();
    private readonly Dictionary<string, DateTimeOffset> _retryAfter = new(StringComparer.Ordinal);
    private readonly Dictionary<string, int> _refusals = new(StringComparer.Ordinal);
    private readonly TimeProvider _clock;
    private readonly EconomyCore _core;
    private readonly Func<CatalogSnapshot> _catalog;
    private readonly Func<string, string?> _characterForUser;
    private readonly ILogger _logger;
    private readonly SemaphoreSlim _gate = new(1);
    private readonly CancellationTokenSource _stop = new();
    private Task? _loop;

    public KillCharacterRewards(EconomyCore core, Func<CatalogSnapshot> catalog,
        Func<string, string?> characterForUser, ILogger logger, TimeProvider? clock = null)
    {
        _core = core;
        _catalog = catalog;
        _characterForUser = characterForUser;
        _logger = logger;
        _clock = clock ?? TimeProvider.System;
    }

    /// <summary>Tick-thread path: only enqueue; do no store or Nakama I/O.</summary>
    public void Record(string userId, string mobType) => _kills.Enqueue((userId, mobType));

    public void Start() => _loop ??= Task.Run(RunAsync);

    public async Task FlushAsync(CancellationToken ct = default)
    {
        await _gate.WaitAsync(ct);
        var pending = new List<Batch>(_retry);
        int processed = 0;
        try
        {
            _retry.Clear();
            var grouped = new Dictionary<string, Dictionary<string, long>>(StringComparer.Ordinal);
            // Cut a finite batch; kills arriving during I/O belong to the next flush.
            int count = _kills.Count;
            for (int i = 0; i < count && _kills.TryDequeue(out var kill); i++)
            {
                if (!grouped.TryGetValue(kill.UserId, out var types)) grouped[kill.UserId] = types = new(StringComparer.Ordinal);
                types[kill.MobType] = checked(types.GetValueOrDefault(kill.MobType) + 1);
            }
            foreach (var (userId, kills) in grouped)
            {
                string? characterId = _characterForUser(userId);
                if (string.IsNullOrEmpty(characterId))
                {
                    _logger.LogWarning("Dropping character kill rewards for unbound user {UserId}", userId);
                    continue;
                }
                pending.Add(Cut(userId, characterId, kills, _catalog()));
            }
            for (; processed < pending.Count; processed++)
            {
                var batch = pending[processed];
                if (batch.Changeset.Entries.Count == 0) continue;
                if (_retryAfter.TryGetValue(batch.UserId, out var due) && _clock.GetUtcNow() < due)
                {
                    _retry.Add(batch);
                    continue;
                }
                // A retry is pinned to the original character, never a newly selected one.
                if (_characterForUser(batch.UserId) != batch.CharacterId)
                {
                    _logger.LogWarning("Dropping character kill reward batch {OperationId}: user unbound", batch.Changeset.OperationId);
                    continue;
                }
                if (!batch.Prepared)
                {
                    batch = batch with { Changeset = await _core.PrepareRewardsAsync(batch.Changeset, batch.Snapshot, ct), Prepared = true };
                    pending[processed] = batch;
                }
                if (batch.Changeset.Entries.Count == 0) continue;
                var outcome = await _core.ApplyAsync(batch.Changeset, batch.Snapshot, ApplyOptions.Default, ct);
                if (outcome.Pending) _retry.Add(batch); // exact frozen id, catalog, and entries
                else if (!outcome.Applied)
                {
                    int refusals = _refusals.GetValueOrDefault(batch.UserId) + 1;
                    if (refusals >= MaxConsecutiveRefusals)
                    {
                        // ApplyAsync has already recorded the refusal by reason.
                        _logger.LogError("Dropping character reward batch {OperationId} after {Refusals} refusals: {Reason}",
                            batch.Changeset.OperationId, refusals, outcome.RefusalReason);
                        _retryAfter.Remove(batch.UserId);
                        _refusals.Remove(batch.UserId);
                        continue;
                    }
                    _refusals[batch.UserId] = refusals;
                    long ticks = Math.Min(KillRewardBatcher.DefaultFlushInterval.Ticks * (1L << (refusals - 1)),
                        KillRewardBatcher.MaxRetryBackoff.Ticks);
                    _retryAfter[batch.UserId] = _clock.GetUtcNow() + TimeSpan.FromTicks(ticks);
                    _logger.LogWarning("Character reward batch {OperationId} refused: {Reason}; retrying after {Delay}",
                        batch.Changeset.OperationId, outcome.RefusalReason, TimeSpan.FromTicks(ticks));
                    _retry.Add(Cut(batch.UserId, batch.CharacterId, batch.Kills, _catalog()));
                }
                else
                {
                    _retryAfter.Remove(batch.UserId);
                    _refusals.Remove(batch.UserId);
                }
            }
            foreach (var userId in _retryAfter.Keys.Where(id => !_retry.Any(batch => batch.UserId == id)).ToArray())
            {
                _retryAfter.Remove(userId);
                _refusals.Remove(userId);
            }
        }
        catch
        {
            // In particular, failed reads while preparing a batch must not lose kills.
            _retry.AddRange(pending.Skip(processed));
            throw;
        }
        finally { _gate.Release(); }
    }

    private Batch Cut(string userId, string characterId, IReadOnlyDictionary<string, long> kills,
        CatalogSnapshot snapshot)
    {
        var totals = new Dictionary<string, long>(StringComparer.Ordinal);
        foreach (var (mobType, count) in kills)
        {
            var table = snapshot.Catalog.RewardTableFor(mobType);
            if (table is null) continue;
            foreach (var entry in table.Entries)
            {
                bool character = snapshot.Catalog.TryGetCurrency(entry.ResourceId, out var currency)
                    ? currency.Holder == CurrencyHolder.Character : snapshot.Catalog.TryGetItem(entry.ResourceId, out _);
                if (character) totals[entry.ResourceId] = checked(totals.GetValueOrDefault(entry.ResourceId) + checked(entry.Delta * count));
            }
        }
        var cs = new Changeset("gs.kill." + Guid.NewGuid().ToString("N"), userId, characterId, "enemy_kills",
            totals.Select(e => new ResourceEntry(e.Key, e.Value)).ToArray());
        return new(userId, characterId, kills, cs, snapshot);
    }

    private async Task RunAsync()
    {
        using var timer = new PeriodicTimer(KillRewardBatcher.DefaultFlushInterval);
        try
        {
            while (await timer.WaitForNextTickAsync(_stop.Token))
            {
                try { await FlushAsync(_stop.Token); }
                catch (OperationCanceledException) when (_stop.IsCancellationRequested) { throw; }
                catch (Exception ex) { _logger.LogError("Character reward flush unavailable ({ErrorType})", ex.GetType().Name); }
            }
        }
        catch (OperationCanceledException) when (_stop.IsCancellationRequested) { }
    }

    public async ValueTask DisposeAsync()
    {
        await _stop.CancelAsync();
        if (_loop is not null) await _loop;
        await FlushAsync();
        _stop.Dispose();
    }
}
