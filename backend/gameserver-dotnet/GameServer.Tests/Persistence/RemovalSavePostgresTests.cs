using System.Collections.Concurrent;
using Microsoft.Extensions.Logging.Abstractions;
using Npgsql;

namespace GameServer.Tests.Persistence;

/// <summary>Regression for #545, including a control that must observe SQLSTATE 53300.</summary>
[Collection(PostgresCollection.Name)]
public sealed class RemovalSavePostgresTests(PostgresFixture pg)
{
    private const int Players = 32;
    private const int RoleLimit = 4;

    [SkippableFact]
    public async Task ThirtyTwoRemovalSavesLandUnderSmallRoleConnectionLimit()
    {
        pg.SkipUnlessAvailable(nameof(ThirtyTwoRemovalSavesLandUnderSmallRoleConnectionLimit));
        await using var database = await LimitedRoleDatabase.CreateAsync(pg.Dsn);
        await using var store = await PostgresPlayerStore.ConnectAsync(database.RoleDsn, maxPoolSize: RoleLimit);
        await store.MigrateAsync();
        var characters = PostgresCharacterStore.Over(store);
        var sessions = new CharacterSessions();
        using var world = NewWorld();
        for (int i = 0; i < Players; i++)
        {
            string id = Id(i);
            sessions.Bind(new CharacterBinding(id, id,
                new CharacterState(id, id, "map_old", 0, 0, 0, 0, 100, 100, 1, 0)));
        }
        using var metrics = new GameMetrics("map_burst", UniqueMeter());
        var saver = new AsyncSaver(store, world, "map_burst", TimeSpan.FromSeconds(30),
            NullLogger.Instance, metrics, characters: characters, sessions: sessions,
            saveConcurrency: RoleLimit);

        // The removal save is exactly the path hold expiry calls. Start every snapshot
        // together, then remove all entities and bindings while the burst is still in flight.
        Task<bool>[] pending = Enumerable.Range(0, Players).Select(i => saver.SavePlayerAsync(Id(i))).ToArray();
        for (int i = 0; i < Players; i++)
        {
            world.RemoveEntity(Id(i));
            sessions.Unbind(Id(i));
        }
        bool[] results = await Task.WhenAll(pending).WaitAsync(TimeSpan.FromSeconds(60));

        Assert.All(results, result => Assert.True(result));
        Assert.Equal(Players, metrics.PlayerSavesOk);
        Assert.Equal(0, metrics.PlayerSavesError);
        Assert.Equal(0, metrics.PlayerSavesFailed);
        for (int i = 0; i < Players; i++)
        {
            var saved = await store.LoadPlayerAsync(Id(i), default);
            Assert.Equal(new PlayerState(Id(i), i + 0.5f, -i - 0.25f, 20 + i, 100, "map_burst"), saved);
            var character = await characters.LoadCharacterAsync(Id(i), Id(i), default);
            Assert.NotNull(character);
            Assert.Equal(saved!.X, character.X);
            Assert.Equal(saved.Y, character.Y);
            Assert.Equal(saved.Hp, character.Hp);
            Assert.Equal(saved.MaxHp, character.MaxHp);
            Assert.Equal(saved.MapId, character.MapId);
        }
        Assert.Equal(Players, await database.RowCountAsync("player_states"));
        Assert.Equal(Players, await database.RowCountAsync("character_state"));
    }

    [SkippableFact]
    public async Task UnboundedSingleAttemptControlObservesTooManyConnections53300()
    {
        pg.SkipUnlessAvailable(nameof(UnboundedSingleAttemptControlObservesTooManyConnections53300));
        await using var database = await LimitedRoleDatabase.CreateAsync(pg.Dsn);
        await using var store = await PostgresPlayerStore.ConnectAsync(
            database.RoleDsn, commandTimeoutSeconds: 30, maxPoolSize: 100);
        await store.MigrateAsync();
        using var world = NewWorld();
        using var metrics = new GameMetrics("map_burst", UniqueMeter());
        var recorder = new FailureRecordingStore(store);
        var saver = new AsyncSaver(recorder, world, "map_burst", TimeSpan.FromSeconds(30),
            NullLogger.Instance, metrics, saveConcurrency: Players, removalSaveAttempts: 1);

        await using var blocker = await database.OpenAdminAsync();
        await using var transaction = await blocker.BeginTransactionAsync();
        await using (var command = new NpgsqlCommand("LOCK TABLE player_states IN ACCESS EXCLUSIVE MODE", blocker, transaction))
            await command.ExecuteNonQueryAsync();

        // A table lock keeps the first four role connections occupied. With pool 100 /
        // concurrency 32, opening a fifth connection must fail; fast upserts cannot hide it.
        Task<bool>[] pending = Enumerable.Range(0, Players).Select(i => saver.SavePlayerAsync(Id(i))).ToArray();
        bool[] results;
        try
        {
            await recorder.ConnectionLimitFailure.Task.WaitAsync(TimeSpan.FromSeconds(15));
        }
        finally
        {
            await transaction.RollbackAsync();
            results = await Task.WhenAll(pending).WaitAsync(TimeSpan.FromSeconds(60));
        }

        Assert.NotEmpty(recorder.SqlStates.Where(state => state == PostgresErrorCodes.TooManyConnections));
        Assert.Contains(false, results);
        Assert.Equal(results.Count(result => !result), metrics.PlayerSavesFailed);
        Assert.Equal(0, metrics.PlayerSaveRetries);
        Assert.Equal(Players, recorder.Attempts);
    }

    private static string UniqueMeter() => $"rpg.gameserver.test.{Guid.NewGuid():N}";
    private static string Id(int i) => $"burst-{i:D2}";

    private static EcsWorld NewWorld()
    {
        var world = new EcsWorld();
        for (int i = 0; i < Players; i++)
            world.AddEntity(TestHelpers.CreatePlayer(Id(i), i + 0.5f, -i - 0.25f, hp: 20 + i));
        return world;
    }

    private sealed class FailureRecordingStore(IPlayerStore inner) : IPlayerStore
    {
        public int Attempts;
        public ConcurrentBag<string> SqlStates { get; } = [];
        public TaskCompletionSource ConnectionLimitFailure { get; } = new(TaskCreationOptions.RunContinuationsAsynchronously);

        public async Task SavePlayerAsync(PlayerState state, CancellationToken ct)
        {
            Interlocked.Increment(ref Attempts);
            try { await inner.SavePlayerAsync(state, ct); }
            catch (Exception ex)
            {
                for (Exception? cause = ex; cause != null; cause = cause.InnerException)
                {
                    if (cause is not PostgresException postgres) continue;
                    SqlStates.Add(postgres.SqlState);
                    if (postgres.SqlState == PostgresErrorCodes.TooManyConnections)
                        ConnectionLimitFailure.TrySetResult();
                }
                throw;
            }
        }

        public Task<PlayerState?> LoadPlayerAsync(string userId, CancellationToken ct)
            => inner.LoadPlayerAsync(userId, ct);
    }

    private sealed class LimitedRoleDatabase(string adminDsn, string role, string database, string password) : IAsyncDisposable
    {
        private NpgsqlConnectionStringBuilder Connection(string? db = null)
            => new(PostgresPlayerStore.BuildConnectionString(adminDsn)) { Pooling = false, Database = db ?? database };

        public string RoleDsn => new NpgsqlConnectionStringBuilder(Connection().ConnectionString)
        {
            Username = role, Password = password, Pooling = true,
        }.ConnectionString;

        public static async Task<LimitedRoleDatabase> CreateAsync(string adminDsn)
        {
            string suffix = Guid.NewGuid().ToString("N");
            var scope = new LimitedRoleDatabase(adminDsn, $"burst_role_{suffix}", $"burst_db_{suffix}", suffix);
            await using var admin = new NpgsqlConnection(PostgresPlayerStore.BuildConnectionString(adminDsn));
            await admin.OpenAsync();
            try
            {
                await using (var roleCommand = new NpgsqlCommand(
                    $"CREATE ROLE {scope.RoleName} LOGIN NOSUPERUSER CONNECTION LIMIT {RoleLimit} PASSWORD '{suffix}'", admin))
                    await roleCommand.ExecuteNonQueryAsync();
                await using (var databaseCommand = new NpgsqlCommand(
                    $"CREATE DATABASE {scope.DatabaseName} OWNER {scope.RoleName}", admin))
                    await databaseCommand.ExecuteNonQueryAsync();
            }
            catch
            {
                await scope.DisposeAsync();
                throw;
            }
            return scope;
        }

        // Identifiers and passwords above are made only from fixed prefixes and Guid N;
        // no input or arbitrary SQL fragments enter these test-only administration commands.
        private string RoleName => role;
        private string DatabaseName => database;

        public async Task<NpgsqlConnection> OpenAdminAsync()
        {
            var connection = new NpgsqlConnection(Connection().ConnectionString);
            try { await connection.OpenAsync(); }
            catch { await connection.DisposeAsync(); throw; }
            return connection;
        }

        public async Task<long> RowCountAsync(string table)
        {
            Assert.Contains(table, new[] { "player_states", "character_state" });
            await using var connection = await OpenAdminAsync();
            await using var command = new NpgsqlCommand($"SELECT count(*) FROM {table}", connection);
            return (long)(await command.ExecuteScalarAsync())!;
        }

        public async ValueTask DisposeAsync()
        {
            await using var admin = new NpgsqlConnection(PostgresPlayerStore.BuildConnectionString(adminDsn));
            await admin.OpenAsync();
            await using (var command = new NpgsqlCommand($"DROP DATABASE IF EXISTS {database} WITH (FORCE)", admin))
                await command.ExecuteNonQueryAsync();
            await using (var command = new NpgsqlCommand($"DROP ROLE IF EXISTS {role}", admin))
                await command.ExecuteNonQueryAsync();
        }
    }
}
