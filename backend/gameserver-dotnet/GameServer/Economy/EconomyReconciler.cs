using GameServer.Observability;
using GameServer.Persistence;
using Microsoft.Extensions.Logging;

namespace GameServer.Economy;

/// <summary>Boot and periodic recovery; an attempt limit is an alarm, never a reason to abandon value.</summary>
public sealed class EconomyReconciler : IAsyncDisposable
{
    public static readonly TimeSpan DefaultInterval = TimeSpan.FromSeconds(30);
    public static readonly TimeSpan MinimumAge = TimeSpan.FromSeconds(10);
    public const int BatchSize = 100;
    public const int ErrorAfterAttempts = 10;
    private readonly EconomyCore _core;
    private readonly IEconomyOutbox _outbox;
    private readonly ILogger _logger;
    private readonly GameMetrics? _metrics;
    private readonly TimeProvider _clock;
    private readonly CancellationTokenSource _stop = new();
    private readonly SemaphoreSlim _gate = new(1);
    private Task? _loop;

    public EconomyReconciler(EconomyCore core, IEconomyOutbox outbox, ILogger logger,
        GameMetrics? metrics = null, TimeProvider? clock = null)
    {
        _core = core;
        _outbox = outbox;
        _logger = logger;
        _metrics = metrics;
        _clock = clock ?? TimeProvider.System;
    }

    /// <summary>Start once after the stores are ready. The first pass runs immediately at boot.</summary>
    public void Start() => _loop ??= Task.Run(RunAsync);

    /// <summary>One bounded recovery pass, also useful to the host's startup sequence.</summary>
    public async Task ReconcileAsync(CancellationToken ct = default)
    {
        await _gate.WaitAsync(ct);
        try
        {
            var rows = await _outbox.ClaimDueAsync(_clock.GetUtcNow() - MinimumAge, EconomyCore.OperationLease, BatchSize, ct);
            foreach (var row in rows)
            {
                _metrics?.RecordEconomyReconcilerRetry();
                if (row.Attempts >= ErrorAfterAttempts)
                    _logger.LogError("Economy operation {OperationId} remains {State} after {Attempts} attempts",
                        row.OperationId, row.State, row.Attempts);
                try { await _core.ResumeAsync(row, ct); }
                catch (OperationCanceledException) when (ct.IsCancellationRequested) { throw; }
                catch (Exception ex)
                {
                    _logger.LogError("Economy reconciliation {OperationId} unavailable ({ErrorType}); lease will expire",
                        row.OperationId, ex.GetType().Name);
                }
            }
            _metrics?.SetEconomyOutboxPending(await _outbox.CountPendingAsync(ct));
        }
        finally { _gate.Release(); }
    }

    private async Task RunAsync()
    {
        using var timer = new PeriodicTimer(DefaultInterval, _clock);
        try
        {
            do
            {
                try { await ReconcileAsync(_stop.Token); }
                catch (OperationCanceledException) when (_stop.IsCancellationRequested) { throw; }
                catch (Exception ex) { _logger.LogError("Economy recovery pass unavailable ({ErrorType})", ex.GetType().Name); }
            } while (await timer.WaitForNextTickAsync(_stop.Token));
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
