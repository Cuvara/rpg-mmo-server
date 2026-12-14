using Npgsql;

namespace GameServer.Tests.Persistence;

public sealed class PersistenceSettingsTests
{
    [Theory]
    [InlineData(null, null, 8, 4)]
    [InlineData("", "", 8, 4)]
    [InlineData("4", "4", 4, 4)]
    [InlineData("1", "1", 1, 1)]
    [InlineData("12", "3", 12, 3)]
    [InlineData(" 8 ", " 2 ", 8, 2)]
    public void ValidBounds(string? poolRaw, string? concurrencyRaw, int expectedPool, int expectedConcurrency)
    {
        Assert.True(PersistenceSettings.TryParse(poolRaw, concurrencyRaw, out int pool, out int concurrency, out var error), error);
        Assert.Equal(expectedPool, pool);
        Assert.Equal(expectedConcurrency, concurrency);
    }

    [Theory]
    [InlineData("0")]
    [InlineData("-1")]
    [InlineData("1.5")]
    [InlineData("1e2")]
    [InlineData("four")]
    [InlineData("2147483648")]
    [InlineData(" ")]
    public void InvalidBoundsNameTheRejectedKnob(string raw)
    {
        Assert.False(PersistenceSettings.TryParse(raw, "1", out _, out _, out string? poolError));
        Assert.Contains(ServerEnv.DbMaxPoolSize, poolError);
        Assert.False(PersistenceSettings.TryParse("8", raw, out _, out _, out string? concurrencyError));
        Assert.Contains(ServerEnv.SaveConcurrency, concurrencyError);
    }

    [Theory]
    [InlineData("3", null)]
    [InlineData("4", "5")]
    public void ConcurrencyAbovePoolIsRejected(string poolRaw, string? concurrencyRaw)
    {
        Assert.False(PersistenceSettings.TryParse(poolRaw, concurrencyRaw, out _, out _, out string? error));
        Assert.Contains(ServerEnv.SaveConcurrency, error);
        Assert.Contains(ServerEnv.DbMaxPoolSize, error);
    }

    [Theory]
    [InlineData("postgres://u:pw@localhost/game?sslmode=disable")]
    [InlineData("Host=localhost;Database=game;Maximum Pool Size=100")]
    [InlineData("Host=localhost;Database=game;Maximum Pool Size=2")]
    public void PoolCapIsAppliedAfterTheDsn(string dsn)
    {
        var capped = new NpgsqlConnectionStringBuilder(PostgresPlayerStore.BuildConnectionString(dsn, maxPoolSize: 4));
        Assert.Equal(4, capped.MaxPoolSize);
        var defaults = new NpgsqlConnectionStringBuilder(PostgresPlayerStore.BuildConnectionString(dsn));
        Assert.Equal(8, defaults.MaxPoolSize);
        Assert.Throws<ArgumentOutOfRangeException>(() => PostgresPlayerStore.BuildConnectionString(dsn, maxPoolSize: 0));
    }
}
