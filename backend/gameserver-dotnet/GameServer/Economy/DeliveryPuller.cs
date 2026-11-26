using GameServer.Content;
using GameServer.Nakama;
using GameServer.Observability;
using Microsoft.Extensions.Logging;
using Shared.GameLogic.Content;

namespace GameServer.Economy;

/// <summary>Pull pending character deliveries, write their receipt, then acknowledge them.</summary>
public sealed class DeliveryPuller : IAsyncDisposable
{
    public static readonly TimeSpan DefaultInterval = TimeSpan.FromSeconds(30);
    public const int PageSize = 50;
    private readonly EconomyCore _core;
    private readonly NakamaClient _nakama;
    private readonly Func<CatalogSnapshot> _catalog;
    private readonly Func<IReadOnlyList<(string UserId, string CharacterId)>> _bindings;
    private readonly ILogger _logger;
    private readonly GameMetrics? _metrics;
    private readonly SemaphoreSlim _gate = new(1);
    private readonly CancellationTokenSource _stop = new();
    private Task? _loop;

    public DeliveryPuller(EconomyCore core, NakamaClient nakama, Func<CatalogSnapshot> catalog,
        Func<IReadOnlyList<(string UserId, string CharacterId)>> bindings, ILogger logger, GameMetrics? metrics = null)
    {
        _core = core;
        _nakama = nakama;
        _catalog = catalog;
        _bindings = bindings;
        _logger = logger;
        _metrics = metrics;
    }

    public void Start() => _loop ??= Task.Run(RunAsync);

    /// <summary>Call off the tick thread when a character joins, after creating its state row.</summary>
    public async Task OnCharacterJoinAsync(string userId, string characterId, CancellationToken ct = default)
    {
        await _gate.WaitAsync(ct);
        try { await PullCharacterAsync(userId, characterId, ct); }
        finally { _gate.Release(); }
    }

    public async Task PullAsync(CancellationToken ct = default)
    {
        await _gate.WaitAsync(ct);
        try
        {
            foreach (var (userId, characterId) in _bindings())
                await PullCharacterAsync(userId, characterId, ct);
        }
        finally { _gate.Release(); }
    }

    private async Task PullCharacterAsync(string userId, string characterId, CancellationToken ct)
    {
        string? cursor = null;
        var cursors = new HashSet<string>(StringComparer.Ordinal);
        do
        {
            var page = await _nakama.DeliveryListPendingAsync(userId, characterId, PageSize, cursor, ct);
            if (page.Outcome is not (EconomyApplyOutcome.Applied or EconomyApplyOutcome.Replayed)) return;
            foreach (var delivery in page.Deliveries)
            {
                if ((!string.IsNullOrEmpty(delivery.CharacterId) && delivery.CharacterId != characterId)
                    || (!string.IsNullOrEmpty(delivery.UserId) && delivery.UserId != userId))
                {
                    _logger.LogError("Delivery {DeliveryId} has a mismatched owner or character", delivery.DeliveryId);
                    continue;
                }
                var snapshot = _catalog();
                if (delivery.Entries.Any(e => snapshot.Catalog.TryGetCurrency(e.ResourceId, out var currency)
                        && currency.Holder == CurrencyHolder.Account))
                {
                    _metrics?.RecordEconomyRefusal("wrong_holder");
                    _logger.LogError("Delivery {DeliveryId} contains an account resource; leaving it pending", delivery.DeliveryId);
                    continue;
                }
                var result = await _core.ApplyAsync(new(delivery.DeliveryId, userId, characterId, delivery.Reason, delivery.Entries),
                    snapshot, new ApplyOptions(Durable: true), ct);
                if (!result.Applied) continue; // Refused deliveries remain pending for a later pull.
                if (!result.Replayed) _metrics?.RecordEconomyDeliveryApplied();
                var ack = await _nakama.DeliveryAckAsync(userId, delivery.DeliveryId, characterId, ct);
                if (ack.Outcome != DeliveryAckOutcome.Acked)
                    _logger.LogWarning("Delivery {DeliveryId} acknowledgement unavailable ({Outcome}); next pull replays its receipt",
                        delivery.DeliveryId, ack.Outcome);
            }
            cursor = page.Cursor;
        } while (!string.IsNullOrEmpty(cursor) && cursors.Add(cursor));
    }

    private async Task RunAsync()
    {
        using var timer = new PeriodicTimer(DefaultInterval);
        try
        {
            while (await timer.WaitForNextTickAsync(_stop.Token))
            {
                try { await PullAsync(_stop.Token); }
                catch (OperationCanceledException) when (_stop.IsCancellationRequested) { throw; }
                catch (Exception ex) { _logger.LogError("Delivery pull unavailable ({ErrorType})", ex.GetType().Name); }
            }
        }
        catch (OperationCanceledException) when (_stop.IsCancellationRequested) { }
    }

    public async ValueTask DisposeAsync()
    {
        await _stop.CancelAsync();
        if (_loop is not null) await _loop;
        _stop.Dispose();
    }
}
