using GameServer.Server;

namespace GameServer.Content;

/// <summary>Publishes complete catalog snapshots on the tick thread between phases.</summary>
public sealed class LiveCatalog
{
    private CatalogSnapshot _current;
    private CatalogSnapshot? _staged;

    /// <summary>Starts with a factory-validated boot snapshot.</summary>
    public LiveCatalog(CatalogSnapshot initial) => _current = initial ?? throw new ArgumentNullException(nameof(initial));

    /// <summary>Capture once per operation to read version and data from the same snapshot.</summary>
    public CatalogSnapshot Current => Volatile.Read(ref _current);

    /// <summary>Raised on the tick thread after the new snapshot becomes current.</summary>
    public event Action<CatalogSnapshot, CatalogSnapshot>? Changed;

    /// <summary>Stages a newer validated snapshot from any thread; returns false if live or staged is at least as new.</summary>
    public bool Stage(CatalogSnapshot snapshot)
    {
        ArgumentNullException.ThrowIfNull(snapshot);
        while (snapshot.Version > Current.Version)
        {
            var staged = Volatile.Read(ref _staged);
            if (staged != null && staged.Version >= snapshot.Version) return false;
            if (ReferenceEquals(Interlocked.CompareExchange(ref _staged, snapshot, staged), staged)) return true;
        }
        return false;
    }

    /// <summary>Applies at most one staged snapshot. Called only by the simulation thread.</summary>
    public void ApplyStaged()
    {
        var staged = Interlocked.Exchange(ref _staged, null);
        var previous = Current;
        if (staged == null || staged.Version <= previous.Version) return;
        Volatile.Write(ref _current, staged);
        Changed?.Invoke(previous, staged);
    }
}

/// <summary>The first simulation phase applies changes after the critical group and before scheduled phases and snapshot broadcast.</summary>
public sealed class CatalogSwapPhase : ISimulationPhase
{
    private readonly LiveCatalog _catalog;

    /// <summary>Uses the server's live holder.</summary>
    public CatalogSwapPhase(LiveCatalog catalog) => _catalog = catalog ?? throw new ArgumentNullException(nameof(catalog));

    /// <summary>Applies a staged version on the tick thread, never concurrently with a phase.</summary>
    public void Tick(ulong currentTick) => _catalog.ApplyStaged();
}
