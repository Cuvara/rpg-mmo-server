using System.Globalization;
using GameServer.Server;

namespace GameServer.Persistence;

/// <summary>Strict startup parsing for the pool and removal-save concurrency bounds.</summary>
internal static class PersistenceSettings
{
    internal static bool TryParse(
        string? poolRaw, string? concurrencyRaw,
        out int maxPoolSize, out int saveConcurrency, out string? error)
    {
        error = null;
        maxPoolSize = PostgresPlayerStore.DefaultMaxPoolSize;
        saveConcurrency = ServerOptions.DefaultSaveConcurrency;
        if (!TryPositive(poolRaw, ref maxPoolSize))
        {
            error = $"{ServerEnv.DbMaxPoolSize}={poolRaw} must be an integer >= 1";
            return false;
        }
        if (!TryPositive(concurrencyRaw, ref saveConcurrency))
        {
            error = $"{ServerEnv.SaveConcurrency}={concurrencyRaw} must be an integer >= 1";
            return false;
        }
        if (saveConcurrency > maxPoolSize)
        {
            error = $"{ServerEnv.SaveConcurrency}={saveConcurrency} must be <= {ServerEnv.DbMaxPoolSize}={maxPoolSize}";
            return false;
        }
        return true;
    }

    private static bool TryPositive(string? raw, ref int value)
    {
        if (string.IsNullOrEmpty(raw)) return true;
        return int.TryParse(raw, NumberStyles.Integer, CultureInfo.InvariantCulture, out value) && value >= 1;
    }
}
