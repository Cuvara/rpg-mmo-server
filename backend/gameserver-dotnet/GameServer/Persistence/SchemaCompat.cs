using Microsoft.Extensions.Logging;

namespace GameServer.Persistence;

/// <summary>Schema compatibility state surfaced by boot logs, /status and metrics.</summary>
public readonly record struct SchemaState(bool Ahead, int DatabaseVersion, int BinaryVersion)
{
    /// <summary>No game database is configured.</summary>
    public static SchemaState None => new(false, 0, 0);
}

/// <summary>Emits the rollback warning and converts migration results to an operator signal.</summary>
public static class SchemaCompat
{
    /// <summary>Log one summary warning when a rollback binary finds unknown migrations.</summary>
    public static SchemaState Report(ILogger logger, MigrationResult result)
    {
        if (result.SchemaAhead)
        {
            logger.LogWarning(
                "schema ahead of binary: database at migration {DatabaseVersion}, binary knows up to {BinaryVersion} (unknown: {Unknown}) -- an older image is running on a newer schema (rollback); see RELEASE-RUNBOOK section 3",
                result.DatabaseMaxVersion, result.BinaryMaxVersion, string.Join(", ", result.UnknownVersions));
        }
        return new SchemaState(result.SchemaAhead, result.DatabaseMaxVersion, result.BinaryMaxVersion);
    }
}
