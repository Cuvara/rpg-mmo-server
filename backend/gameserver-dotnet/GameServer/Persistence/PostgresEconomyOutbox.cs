using System.Text.Json;
using Npgsql;
using NpgsqlTypes;

namespace GameServer.Persistence;

/// <summary>Postgres outbox; atomic claims skip rows held by other reconcilers.</summary>
public sealed class PostgresEconomyOutbox : IEconomyOutbox
{
    private const string Columns = "operation_id, character_id, user_id, reason, catalog_version, changeset::text, "
        + "state, first_side, attempts, last_error, compensated, lease_until, created_at, updated_at";
    private readonly NpgsqlDataSource _dataSource;
    private readonly int _commandTimeoutSeconds;

    /// <summary>Use an existing migrated pool, owned and disposed by the caller.</summary>
    public PostgresEconomyOutbox(NpgsqlDataSource dataSource,
        int commandTimeoutSeconds = PostgresPlayerStore.DefaultCommandTimeoutSeconds)
    {
        ArgumentNullException.ThrowIfNull(dataSource);
        _dataSource = dataSource;
        _commandTimeoutSeconds = commandTimeoutSeconds;
    }

    /// <summary>Share the player store's pool and command timeout.</summary>
    public static PostgresEconomyOutbox Over(PostgresPlayerStore players)
        => new(players.DataSource, players.CommandTimeoutSeconds);

    private NpgsqlCommand Command(string sql)
    {
        var command = _dataSource.CreateCommand(sql);
        command.CommandTimeout = _commandTimeoutSeconds;
        return command;
    }

    /// <inheritdoc />
    public async Task<EconomyOp?> GetAsync(string operationId, CancellationToken ct = default)
    {
        await using var command = Command($"SELECT {Columns} FROM economy_ops WHERE operation_id = @operation_id");
        Add(command, "operation_id", NpgsqlDbType.Text, operationId);
        await using var reader = await command.ExecuteReaderAsync(ct);
        return await reader.ReadAsync(ct) ? Read(reader) : null;
    }

    /// <inheritdoc />
    public async Task<bool> InsertAsync(EconomyOp op, CancellationToken ct = default)
    {
        op = EconomyOutboxRules.Snapshot(op);
        await using var insert = Command("""
            INSERT INTO economy_ops (operation_id, character_id, user_id, reason, catalog_version,
                changeset, state, first_side, attempts, last_error, compensated, lease_until, created_at, updated_at)
            VALUES (@operation_id, @character_id, @user_id, @reason, @catalog_version,
                @changeset, @state, @first_side, @attempts, @last_error, @compensated, @lease_until,
                COALESCE(@created_at, now()), COALESCE(@updated_at, now()))
            ON CONFLICT (operation_id) DO NOTHING
            """);
        Add(insert, "operation_id", NpgsqlDbType.Text, op.OperationId);
        Add(insert, "character_id", NpgsqlDbType.Text, op.CharacterId);
        Add(insert, "user_id", NpgsqlDbType.Text, op.UserId);
        Add(insert, "reason", NpgsqlDbType.Text, op.Reason);
        Add(insert, "catalog_version", NpgsqlDbType.Bigint, op.CatalogVersion);
        Add(insert, "changeset", NpgsqlDbType.Jsonb, JsonSerializer.Serialize(op.Changeset, EconomyPersistenceJson.Default.EconomyOpChangeset));
        Add(insert, "state", NpgsqlDbType.Text, op.State);
        Add(insert, "first_side", NpgsqlDbType.Text, op.FirstSide);
        Add(insert, "attempts", NpgsqlDbType.Integer, op.Attempts);
        Add(insert, "last_error", NpgsqlDbType.Text, op.LastError);
        Add(insert, "compensated", NpgsqlDbType.Boolean, op.Compensated);
        Add(insert, "lease_until", NpgsqlDbType.TimestampTz, op.LeaseUntil?.ToUniversalTime());
        Add(insert, "created_at", NpgsqlDbType.TimestampTz, op.CreatedAt == default ? null : op.CreatedAt.ToUniversalTime());
        Add(insert, "updated_at", NpgsqlDbType.TimestampTz, op.UpdatedAt == default ? null : op.UpdatedAt.ToUniversalTime());
        if (await insert.ExecuteNonQueryAsync(ct) == 1) return true;
        await using var read = Command($"SELECT {Columns} FROM economy_ops WHERE operation_id = @operation_id");
        Add(read, "operation_id", NpgsqlDbType.Text, op.OperationId);
        await using var reader = await read.ExecuteReaderAsync(ct);
        if (!await reader.ReadAsync(ct) || !EconomyOutboxRules.Same(Read(reader), op))
            throw new InvalidOperationException("operation_id_reused");
        return false;
    }

    /// <inheritdoc />
    public async Task<EconomyOp?> TryClaimAsync(string operationId, TimeSpan lease, CancellationToken ct = default)
    {
        EconomyOutboxRules.Lease(lease);
        await using var command = Command($"""
            WITH due AS (
                SELECT operation_id FROM economy_ops
                WHERE operation_id = @operation_id AND state IN ('pending', 'debited')
                    AND (lease_until IS NULL OR lease_until <= now())
                FOR UPDATE SKIP LOCKED
            )
            UPDATE economy_ops SET lease_until = now() + @lease, attempts = attempts + 1, updated_at = now()
            WHERE operation_id IN (SELECT operation_id FROM due)
            RETURNING {Columns}
            """);
        Add(command, "operation_id", NpgsqlDbType.Text, operationId);
        Add(command, "lease", NpgsqlDbType.Interval, lease);
        await using var reader = await command.ExecuteReaderAsync(ct);
        return await reader.ReadAsync(ct) ? Read(reader) : null;
    }

    /// <inheritdoc />
    public async Task<IReadOnlyList<EconomyOp>> ClaimDueAsync(DateTimeOffset olderThan, TimeSpan lease, int max, CancellationToken ct = default)
    {
        EconomyOutboxRules.Lease(lease);
        ArgumentOutOfRangeException.ThrowIfNegative(max);
        await using var command = Command($"""
            WITH due AS (
                SELECT operation_id FROM economy_ops
                WHERE state IN ('pending', 'debited') AND updated_at <= @older_than
                    AND (lease_until IS NULL OR lease_until <= now())
                ORDER BY updated_at, operation_id LIMIT @max
                FOR UPDATE SKIP LOCKED
            )
            UPDATE economy_ops SET lease_until = now() + @lease, attempts = attempts + 1, updated_at = now()
            WHERE operation_id IN (SELECT operation_id FROM due)
            RETURNING {Columns}
            """);
        Add(command, "older_than", NpgsqlDbType.TimestampTz, olderThan.ToUniversalTime());
        Add(command, "lease", NpgsqlDbType.Interval, lease);
        Add(command, "max", NpgsqlDbType.Integer, max);
        var result = new List<EconomyOp>();
        await using var reader = await command.ExecuteReaderAsync(ct);
        while (await reader.ReadAsync(ct)) result.Add(Read(reader));
        return result;
    }

    /// <inheritdoc />
    public async Task UpdateStateAsync(string operationId, string state, string? lastError, bool compensated, CancellationToken ct = default)
    {
        EconomyOutboxRules.State(state);
        await using var command = Command("""
            UPDATE economy_ops SET state = @state, last_error = @last_error, compensated = @compensated,
                lease_until = NULL, updated_at = now() WHERE operation_id = @operation_id
            """);
        Add(command, "operation_id", NpgsqlDbType.Text, operationId);
        Add(command, "state", NpgsqlDbType.Text, state);
        Add(command, "last_error", NpgsqlDbType.Text, lastError);
        Add(command, "compensated", NpgsqlDbType.Boolean, compensated);
        if (await command.ExecuteNonQueryAsync(ct) == 0) throw new KeyNotFoundException($"no economy operation {operationId}");
    }

    /// <inheritdoc />
    public async Task<long> CountPendingAsync(CancellationToken ct = default)
    {
        await using var command = Command("SELECT count(*) FROM economy_ops WHERE state IN ('pending', 'debited')");
        return (long)(await command.ExecuteScalarAsync(ct))!;
    }

    private static void Add(NpgsqlCommand command, string name, NpgsqlDbType type, object? value)
        => command.Parameters.Add(new NpgsqlParameter(name, type) { Value = value ?? DBNull.Value });

    private static EconomyOp Read(NpgsqlDataReader reader)
        => new(reader.GetString(0), reader.GetString(1), reader.GetString(2), reader.GetString(3), reader.GetInt64(4),
            EconomyOutboxRules.Freeze(JsonSerializer.Deserialize(reader.GetString(5), EconomyPersistenceJson.Default.EconomyOpChangeset)!),
            reader.GetString(6), reader.GetString(7), reader.GetInt32(8), reader.IsDBNull(9) ? null : reader.GetString(9),
            reader.GetBoolean(10), reader.IsDBNull(11) ? null : reader.GetFieldValue<DateTimeOffset>(11),
            reader.GetFieldValue<DateTimeOffset>(12), reader.GetFieldValue<DateTimeOffset>(13));
}
