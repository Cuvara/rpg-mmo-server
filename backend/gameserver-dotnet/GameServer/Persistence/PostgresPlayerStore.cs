using System.Data;
using System.Text;
using Microsoft.Extensions.Logging;
using Microsoft.Extensions.Logging.Abstractions;
using Npgsql;
using NpgsqlTypes;

namespace GameServer.Persistence;

/// <summary>
/// PostgreSQL-backed <see cref="IPlayerStore"/> for the game-state database.
///
/// Port of the Go <c>shared/storage/pgstore</c> package (player.go / migrate.go).
/// Semantics preserved 1:1:
/// <list type="bullet">
///   <item>Saves are upserts keyed by <c>user_id</c>, so the async batch saver can
///         call <see cref="SavePlayerAsync"/> unconditionally with no existence check.</item>
///   <item>Loading an unknown user returns <c>null</c> (the Go store returned
///         <c>storage.ErrNotFound</c>; the C# interface signals absence with null,
///         matching <see cref="MemoryPlayerStore"/>).</item>
///   <item><see cref="MigrateAsync"/> is idempotent and safe on every boot.</item>
/// </list>
///
/// NativeAOT notes: this type deliberately uses raw <see cref="NpgsqlCommand"/>s with
/// explicitly typed parameters and positional <see cref="NpgsqlDataReader"/> accessors.
/// No ORM, no reflection-based mapping, no dynamic type inference — everything the
/// AOT compiler needs is statically resolvable. Npgsql itself is trim/AOT-annotated.
/// </summary>
public sealed class PostgresPlayerStore : IPlayerStore, IAsyncDisposable
{
    /// <summary>Default per-command timeout, in seconds.</summary>
    public const int DefaultCommandTimeoutSeconds = 5;

    /// <summary>Default per-server Npgsql pool cap.</summary>
    public const int DefaultMaxPoolSize = 8;

    private const string UpsertPlayerSql = """
        INSERT INTO player_states (user_id, map_id, x, y, hp, max_hp, updated_at)
        VALUES (@user_id, @map_id, @x, @y, @hp, @max_hp, now())
        ON CONFLICT (user_id) DO UPDATE SET
            map_id     = EXCLUDED.map_id,
            x          = EXCLUDED.x,
            y          = EXCLUDED.y,
            hp         = EXCLUDED.hp,
            max_hp     = EXCLUDED.max_hp,
            updated_at = now()
        """;

    /// <summary>
    /// The map-independent half of a save (ADR-26 decision 5). The DO UPDATE clause
    /// touches <c>hp</c> and <c>max_hp</c> and NOTHING else, so <c>map_id</c>, <c>x</c>
    /// and <c>y</c> keep whatever the origin map's server last wrote. The INSERT half
    /// covers a player with no row yet: it writes an EMPTY map id, which
    /// <c>PlayerSpawn.SameMap</c> treats as unattributable, so the next join spawns them
    /// at the spawn point — the same place a missing row would have put them, but with
    /// their HP intact.
    /// </summary>
    private const string UpsertPlayerStatsSql = """
        INSERT INTO player_states (user_id, map_id, x, y, hp, max_hp, updated_at)
        VALUES (@user_id, '', 0, 0, @hp, @max_hp, now())
        ON CONFLICT (user_id) DO UPDATE SET
            hp         = EXCLUDED.hp,
            max_hp     = EXCLUDED.max_hp,
            updated_at = now()
        """;

    private const string LoadPlayerSql = """
        SELECT user_id, map_id, x, y, hp, max_hp
        FROM player_states
        WHERE user_id = @user_id
        """;

    private readonly NpgsqlDataSource _dataSource;
    private readonly int _commandTimeoutSeconds;

    private PostgresPlayerStore(NpgsqlDataSource dataSource, int commandTimeoutSeconds)
    {
        _dataSource = dataSource;
        _commandTimeoutSeconds = commandTimeoutSeconds;
    }

    /// <summary>
    /// The pooled data source, shared with <see cref="PostgresCharacterStore.Over"/> so the
    /// character store rides the same pool and the same disposal as this store.
    /// </summary>
    internal NpgsqlDataSource DataSource => _dataSource;

    /// <summary>Per-command timeout this store applies, in seconds.</summary>
    internal int CommandTimeoutSeconds => _commandTimeoutSeconds;

    /// <summary>
    /// Build a pooled store for <paramref name="dsn"/> and verify the server is
    /// reachable (round-trips a <c>SELECT 1</c>). Throws when the database cannot be
    /// reached — callers are expected to fail fast rather than silently degrade to
    /// a memory store.
    /// </summary>
    /// <param name="dsn">
    /// Either a libpq URL (<c>postgres://user:pw@host:5432/db?sslmode=disable</c>) or a
    /// native Npgsql keyword connection string.
    /// </param>
    /// <param name="ct">Cancellation token for the connectivity probe.</param>
    /// <param name="commandTimeoutSeconds">Per-command timeout applied to every query.</param>
    /// <param name="maxPoolSize">
    /// Maximum connections in this process's shared data source. Overrides a DSN-supplied
    /// <c>Maximum Pool Size</c> value, including one larger than the process knob.
    /// </param>
    public static async Task<PostgresPlayerStore> ConnectAsync(
        string dsn,
        CancellationToken ct = default,
        int commandTimeoutSeconds = DefaultCommandTimeoutSeconds,
        int maxPoolSize = DefaultMaxPoolSize)
    {
        if (string.IsNullOrWhiteSpace(dsn))
            throw new ArgumentException("empty DSN", nameof(dsn));

        string connectionString = BuildConnectionString(dsn, commandTimeoutSeconds, maxPoolSize);
        var dataSource = new NpgsqlDataSourceBuilder(connectionString).Build();

        try
        {
            await using var conn = await dataSource.OpenConnectionAsync(ct);
            await using var cmd = new NpgsqlCommand("SELECT 1", conn) { CommandTimeout = commandTimeoutSeconds };
            await cmd.ExecuteScalarAsync(ct);
        }
        catch (Exception ex)
        {
            await dataSource.DisposeAsync();
            throw new InvalidOperationException(
                $"postgres connect failed ({MaskDsn(dsn)}): {ex.Message}", ex);
        }

        return new PostgresPlayerStore(dataSource, commandTimeoutSeconds);
    }

    /// <summary>
    /// Apply every pending numbered migration (see <see cref="Migrator"/>).
    /// Idempotent — safe on every process start; concurrent servers are serialised
    /// by an advisory lock.
    /// </summary>
    /// <param name="ct">Cancellation token.</param>
    /// <param name="logger">Optional destination for per-migration progress lines.</param>
    /// <exception cref="MigrationDriftException">
    /// An already-applied migration was edited after it shipped.
    /// </exception>
    public Task<MigrationResult> MigrateAsync(CancellationToken ct = default, ILogger? logger = null)
        => new Migrator(_dataSource, logger ?? NullLogger.Instance).ApplyAsync(ct);

    /// <summary>Verify the connection is usable (health / readiness probes).</summary>
    public async Task PingAsync(CancellationToken ct = default)
    {
        await using var cmd = _dataSource.CreateCommand("SELECT 1");
        cmd.CommandTimeout = _commandTimeoutSeconds;
        await cmd.ExecuteScalarAsync(ct);
    }

    /// <inheritdoc />
    public async Task SavePlayerAsync(PlayerState state, CancellationToken ct)
    {
        ArgumentNullException.ThrowIfNull(state);
        if (string.IsNullOrEmpty(state.UserId))
            throw new ArgumentException("empty user id", nameof(state));

        await using var cmd = _dataSource.CreateCommand(UpsertPlayerSql);
        cmd.CommandTimeout = _commandTimeoutSeconds;
        cmd.Parameters.Add(new NpgsqlParameter("user_id", NpgsqlDbType.Text) { Value = state.UserId });
        cmd.Parameters.Add(new NpgsqlParameter("map_id", NpgsqlDbType.Text) { Value = state.MapId ?? string.Empty });
        cmd.Parameters.Add(new NpgsqlParameter("x", NpgsqlDbType.Real) { Value = state.X });
        cmd.Parameters.Add(new NpgsqlParameter("y", NpgsqlDbType.Real) { Value = state.Y });
        cmd.Parameters.Add(new NpgsqlParameter("hp", NpgsqlDbType.Integer) { Value = state.Hp });
        cmd.Parameters.Add(new NpgsqlParameter("max_hp", NpgsqlDbType.Integer) { Value = state.MaxHp });

        try
        {
            await cmd.ExecuteNonQueryAsync(ct);
        }
        catch (Exception ex) when (ex is not OperationCanceledException)
        {
            throw new InvalidOperationException($"pgstore save player {state.UserId}: {ex.Message}", ex);
        }
    }

    /// <inheritdoc />
    /// <remarks>
    /// One statement, so the merge is atomic — no read-modify-write window in which a
    /// concurrent full save could be lost. See <see cref="UpsertPlayerStatsSql"/>.
    /// </remarks>
    public async Task SavePlayerStatsAsync(string userId, int hp, int maxHp, CancellationToken ct)
    {
        if (string.IsNullOrEmpty(userId))
            throw new ArgumentException("empty user id", nameof(userId));

        await using var cmd = _dataSource.CreateCommand(UpsertPlayerStatsSql);
        cmd.CommandTimeout = _commandTimeoutSeconds;
        cmd.Parameters.Add(new NpgsqlParameter("user_id", NpgsqlDbType.Text) { Value = userId });
        cmd.Parameters.Add(new NpgsqlParameter("hp", NpgsqlDbType.Integer) { Value = hp });
        cmd.Parameters.Add(new NpgsqlParameter("max_hp", NpgsqlDbType.Integer) { Value = maxHp });

        try
        {
            await cmd.ExecuteNonQueryAsync(ct);
        }
        catch (Exception ex) when (ex is not OperationCanceledException)
        {
            throw new InvalidOperationException($"pgstore save player stats {userId}: {ex.Message}", ex);
        }
    }

    /// <inheritdoc />
    /// <remarks>Returns <c>null</c> when no row exists, matching <see cref="MemoryPlayerStore"/>.</remarks>
    public async Task<PlayerState?> LoadPlayerAsync(string userId, CancellationToken ct)
    {
        if (string.IsNullOrEmpty(userId)) return null;

        await using var cmd = _dataSource.CreateCommand(LoadPlayerSql);
        cmd.CommandTimeout = _commandTimeoutSeconds;
        cmd.Parameters.Add(new NpgsqlParameter("user_id", NpgsqlDbType.Text) { Value = userId });

        try
        {
            await using var reader = await cmd.ExecuteReaderAsync(CommandBehavior.SingleRow, ct);
            if (!await reader.ReadAsync(ct)) return null; // not found

            return new PlayerState(
                UserId: reader.GetString(0),
                X: reader.GetFloat(2),
                Y: reader.GetFloat(3),
                Hp: reader.GetInt32(4),
                MaxHp: reader.GetInt32(5),
                MapId: reader.GetString(1));
        }
        catch (Exception ex) when (ex is not OperationCanceledException)
        {
            throw new InvalidOperationException($"pgstore load player {userId}: {ex.Message}", ex);
        }
    }

    /// <summary>Remove a player row. Deleting a missing player is a no-op.</summary>
    public async Task DeletePlayerAsync(string userId, CancellationToken ct = default)
    {
        await using var cmd = _dataSource.CreateCommand("DELETE FROM player_states WHERE user_id = @user_id");
        cmd.CommandTimeout = _commandTimeoutSeconds;
        cmd.Parameters.Add(new NpgsqlParameter("user_id", NpgsqlDbType.Text) { Value = userId });
        await cmd.ExecuteNonQueryAsync(ct);
    }

    /// <summary>
    /// Translate a libpq-style DSN into an Npgsql keyword connection string.
    /// Keyword connection strings are passed through with the timeout and pool cap applied.
    /// The pool cap overrides any <c>Maximum Pool Size</c> supplied in the DSN.
    /// </summary>
    public static string BuildConnectionString(
        string dsn,
        int commandTimeoutSeconds = DefaultCommandTimeoutSeconds,
        int maxPoolSize = DefaultMaxPoolSize)
    {
        if (maxPoolSize < 1) throw new ArgumentOutOfRangeException(nameof(maxPoolSize), "must be at least 1");
        NpgsqlConnectionStringBuilder builder;
        bool connectTimeoutSet;

        if (LooksLikeUrl(dsn))
        {
            var uri = new Uri(dsn);
            builder = new NpgsqlConnectionStringBuilder
            {
                Host = uri.Host,
                Port = uri.IsDefaultPort || uri.Port <= 0 ? 5432 : uri.Port,
                Database = Uri.UnescapeDataString(uri.AbsolutePath.TrimStart('/'))
            };

            if (!string.IsNullOrEmpty(uri.UserInfo))
            {
                var parts = uri.UserInfo.Split(':', 2);
                builder.Username = Uri.UnescapeDataString(parts[0]);
                if (parts.Length == 2) builder.Password = Uri.UnescapeDataString(parts[1]);
            }

            connectTimeoutSet = ApplyQuery(builder, uri.Query);
        }
        else
        {
            builder = new NpgsqlConnectionStringBuilder(dsn);
            connectTimeoutSet = builder.ContainsKey("Timeout");
        }

        if (string.IsNullOrEmpty(builder.Database))
            throw new ArgumentException($"DSN has no database name ({MaskDsn(dsn)})", nameof(dsn));

        builder.CommandTimeout = commandTimeoutSeconds;
        // One cap for the player, character and economy stores and the migrator.
        builder.MaxPoolSize = maxPoolSize;
        // Keep the connect timeout bounded so boot fails fast on an unreachable DB.
        if (!connectTimeoutSet) builder.Timeout = 10;

        // Npgsql defaults GSS Encryption Mode to Prefer, so every connect attempts a
        // Kerberos handshake first. The runtime image has no krb5 library — it is an
        // Alpine runtime-deps image and we authenticate with a password — so the
        // attempt could only ever fail and fall back, after printing
        //
        //   Cannot load library libgssapi_krb5.so.2
        //
        // to stdout, outside the logger, on every boot. That is a real error line in
        // the log for a feature nobody asked for. Turn the attempt off rather than
        // shipping a Kerberos stack to silence it.
        //
        // Only Prefer is rewritten. Require and Disable are deliberate operator
        // choices and are left exactly as given — Require on a deployment that does
        // have Kerberos must still fail loudly rather than be quietly downgraded.
        // (The test for "did the caller set this?" cannot be ContainsKey: Npgsql's
        // builder answers true for every keyword it knows, set or not.)
        if (builder.GssEncryptionMode == GssEncryptionMode.Prefer)
            builder.GssEncryptionMode = GssEncryptionMode.Disable;

        return builder.ConnectionString;
    }

    /// <summary>
    /// Redact the password from a DSN so it can be safely logged.
    /// Handles both URL (<c>user:pw@host</c>) and keyword (<c>Password=pw</c>) forms.
    /// </summary>
    public static string MaskDsn(string? dsn)
    {
        if (string.IsNullOrEmpty(dsn)) return "";

        if (LooksLikeUrl(dsn))
        {
            int schemeEnd = dsn.IndexOf("://", StringComparison.Ordinal) + 3;
            int at = dsn.IndexOf('@', schemeEnd);
            if (at < 0) return dsn;

            string userInfo = dsn[schemeEnd..at];
            int colon = userInfo.IndexOf(':');
            if (colon < 0) return dsn;

            return string.Concat(dsn.AsSpan(0, schemeEnd + colon + 1), "****", dsn.AsSpan(at));
        }

        var sb = new StringBuilder();
        foreach (var segment in dsn.Split(';'))
        {
            if (segment.Length == 0) continue;
            int eq = segment.IndexOf('=');
            string key = (eq < 0 ? segment : segment[..eq]).Trim();
            bool secret = key.Equals("password", StringComparison.OrdinalIgnoreCase)
                          || key.Equals("pwd", StringComparison.OrdinalIgnoreCase);
            if (sb.Length > 0) sb.Append(';');
            sb.Append(secret ? $"{key}=****" : segment);
        }
        return sb.ToString();
    }

    private static bool LooksLikeUrl(string dsn)
        => dsn.StartsWith("postgres://", StringComparison.OrdinalIgnoreCase)
           || dsn.StartsWith("postgresql://", StringComparison.OrdinalIgnoreCase);

    /// <summary>Apply libpq query-string options. Returns true if connect_timeout was set.</summary>
    private static bool ApplyQuery(NpgsqlConnectionStringBuilder builder, string query)
    {
        if (string.IsNullOrEmpty(query)) return false;
        bool connectTimeoutSet = false;

        foreach (var pair in query.TrimStart('?').Split('&', StringSplitOptions.RemoveEmptyEntries))
        {
            var kv = pair.Split('=', 2);
            string key = Uri.UnescapeDataString(kv[0]).Trim();
            string value = kv.Length == 2 ? Uri.UnescapeDataString(kv[1]).Trim() : "";
            if (key.Length == 0) continue;

            switch (key.ToLowerInvariant())
            {
                case "sslmode":
                    builder.SslMode = ParseSslMode(value);
                    break;
                case "connect_timeout":
                    if (int.TryParse(value, out int t)) { builder.Timeout = t; connectTimeoutSet = true; }
                    break;
                case "application_name":
                    builder.ApplicationName = value;
                    break;
                case "dbname":
                    builder.Database = value;
                    break;
                default:
                    // Unknown libpq keys are ignored rather than fatal — the DSN may be
                    // shared with psql/pgx tooling that understands more options than Npgsql.
                    break;
            }
        }

        return connectTimeoutSet;
    }

    private static SslMode ParseSslMode(string value) => value.ToLowerInvariant() switch
    {
        "disable" => SslMode.Disable,
        "allow" => SslMode.Allow,
        "prefer" => SslMode.Prefer,
        "require" => SslMode.Require,
        "verify-ca" or "verify_ca" => SslMode.VerifyCA,
        "verify-full" or "verify_full" => SslMode.VerifyFull,
        _ => throw new ArgumentException($"unknown sslmode '{value}'")
    };

    /// <inheritdoc />
    public ValueTask DisposeAsync() => _dataSource.DisposeAsync();
}
