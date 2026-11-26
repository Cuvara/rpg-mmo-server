using GameServer.Content;
using Microsoft.Extensions.Logging;

namespace GameServer.Nakama;

/// <summary>Checks Nakama in the background and stages validated versions for the tick thread after the critical group.</summary>
public sealed class CatalogPoller : IAsyncDisposable
{
    private readonly NakamaClient _client;
    private readonly LiveCatalog _live;
    private readonly CatalogSnapshot _seed;
    private readonly ILogger _logger;
    private readonly TimeSpan _interval;
    private readonly CancellationTokenSource _stop = new();
    private readonly SemaphoreSlim _pollGate = new(1);
    private Task? _run;
    private string _checkedHash;

    /// <summary>Creates a poller; a zero interval disables the loop. The client remains caller-owned.</summary>
    public CatalogPoller(NakamaClient client, LiveCatalog live, CatalogSnapshot seed, ILogger logger, TimeSpan interval)
    {
        if (interval < TimeSpan.Zero || interval.TotalMilliseconds > uint.MaxValue - 1)
            throw new ArgumentOutOfRangeException(nameof(interval));
        _client = client;
        _live = live;
        _seed = seed;
        _logger = logger;
        _interval = interval;
        _checkedHash = live.Current.CatalogHash;
    }

    /// <summary>Starts one background loop. Versions are only made live by CatalogSwapPhase.</summary>
    public void Start(CancellationToken ct = default)
    {
        if (_run != null || _interval == TimeSpan.Zero) return;
        _run = Task.Run(async () =>
        {
            using var linked = CancellationTokenSource.CreateLinkedTokenSource(ct, _stop.Token);
            try
            {
                using var timer = new PeriodicTimer(_interval);
                while (await timer.WaitForNextTickAsync(linked.Token))
                    await PollOnceAsync(linked.Token);
            }
            catch (OperationCanceledException) when (linked.IsCancellationRequested) { }
        });
    }

    /// <summary>Performs one background read and validation; failures leave the current snapshot unchanged.</summary>
    public async Task PollOnceAsync(CancellationToken ct = default)
    {
        await _pollGate.WaitAsync(ct);
        try
        {
            var response = await _client.CatalogGetAsync(_checkedHash, ct);
            if (!response.Published || response.NotModified || response.Hash == _checkedHash) return;
            try
            {
                // Even callers invoking this seam directly never parse/validate on the tick thread.
                var snapshot = await Task.Run(() => CatalogLoader.BuildPublished(response, _seed), ct);
                bool staged = _live.Stage(snapshot);
                _checkedHash = snapshot.CatalogHash;
                if (staged)
                    _logger.LogInformation("Catalog version {Version} validated and staged for game {GameId}",
                        snapshot.Version, _client.GameId);
                else
                    _logger.LogInformation("Catalog version {Version} ignored: not newer than live version {LiveVersion} or an already staged version for game {GameId}",
                        snapshot.Version, _live.Current.Version, _client.GameId);
            }
            catch (ContentLoadException ex)
            {
                // Poll the rejected hash until it changes, avoiding repeated validation and log noise.
                if (!string.IsNullOrEmpty(response.Hash)) _checkedHash = response.Hash;
                _logger.LogError("Rejected catalog version {Version} for game {GameId}; keeping live version {LiveVersion}: {Errors}",
                    response.Version, _client.GameId, _live.Current.Version, ex.Message);
            }
        }
        catch (OperationCanceledException) when (ct.IsCancellationRequested) { throw; }
        catch (HttpRequestException ex) when (CatalogLoader.IsClientError(ex))
        {
            _logger.LogError("Catalog poll failed for game {GameId} with HTTP {StatusCode}; keeping live version {LiveVersion} and retrying next interval",
                _client.GameId, (int)ex.StatusCode!.Value, _live.Current.Version);
        }
        catch (Exception ex)
        {
            // Do not include request exception text: it can contain the http_key-bearing URL.
            _logger.LogWarning("Catalog poll failed for game {GameId} ({ErrorType}); retrying next interval",
                _client.GameId, ex.GetType().Name);
        }
        finally { _pollGate.Release(); }
    }

    /// <summary>Cancels and joins the background loop before the server or Nakama client is disposed.</summary>
    public async ValueTask DisposeAsync()
    {
        await _stop.CancelAsync();
        if (_run != null) await _run;
        _stop.Dispose();
        _pollGate.Dispose();
    }
}
