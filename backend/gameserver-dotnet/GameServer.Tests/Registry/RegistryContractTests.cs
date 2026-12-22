using System.Text.Json;
using GameServer.Games;
using GameServer.Registry;
using StackExchange.Redis;

namespace GameServer.Tests.Registry;

/// <summary>Pure cross-language contract checks; no Redis connection is needed.</summary>
public class RegistryContractTests
{
    private static string FixturePath(string name)
    {
        var directory = new DirectoryInfo(AppContext.BaseDirectory);
        while (directory != null)
        {
            string candidate = Path.Combine(directory.FullName, "backend", "shared", "testdata", "multigame", name);
            if (File.Exists(candidate)) return candidate;
            directory = directory.Parent;
        }
        throw new FileNotFoundException($"Shared multigame fixture {name} not found above {AppContext.BaseDirectory}");
    }

    // Read the shared fixture's explicit default game rather than duplicating its id here.
    private static string FixtureDefaultGame()
    {
        using var document = JsonDocument.Parse(File.ReadAllText(FixturePath("registry.json")));
        return document.RootElement.GetProperty("map_index_keys").EnumerateArray()
            .Single(item => item.GetProperty("key").GetString() == "servers:map:map_01"
                && item.GetProperty("game").GetString() != "")
            .GetProperty("game").GetString()!;
    }

    [Fact]
    public void HashFields_MatchTheSharedFixtureInGoOrder()
    {
        using var document = JsonDocument.Parse(File.ReadAllText(FixturePath("registry.json")));
        var expected = document.RootElement.GetProperty("hash_fields").EnumerateArray()
            .Select(field => field.GetString()!).ToArray();
        Assert.Equal(expected, RedisServerRegistry.HashFields);
        Assert.Equal(11, RedisServerRegistry.HashFields.Length);
        Assert.Equal("sgl_version", RedisServerRegistry.HashFields[9]);
        Assert.Equal("engine_contract", RedisServerRegistry.HashFields[10]);
    }

    [Fact]
    public void MapIndexKeys_MatchTheSharedFixture()
    {
        using var document = JsonDocument.Parse(File.ReadAllText(FixturePath("registry.json")));
        foreach (var item in document.RootElement.GetProperty("map_index_keys").EnumerateArray())
        {
            Assert.Equal(item.GetProperty("key").GetString(), RedisServerRegistry.MapIndexKey(
                item.GetProperty("game").GetString(), item.GetProperty("map_id").GetString()!));
        }
        Assert.Equal("servers:map:map_01", RedisServerRegistry.MapIndexKey(null, "map_01"));
        Assert.Equal("servers:map:map_01", RedisServerRegistry.MapKey("map_01"));
    }

    [Fact]
    public void RegisterLua_MatchesTheSharedScriptIncludingTabs()
    {
        string expected = File.ReadAllText(FixturePath("register.lua")).Replace("\r\n", "\n").Trim();
        string actual = RedisServerRegistry.RegisterLua.Replace("\r\n", "\n").Trim();
        Assert.Equal(expected, actual);
    }

    [Fact]
    public void PublishAdmissionsLua_MatchesTheCanonicalGoScriptExactly()
    {
        var directory = new DirectoryInfo(AppContext.BaseDirectory);
        while (directory != null)
        {
            string candidate = Path.Combine(directory.FullName, "backend", "shared", "storage",
                "redisstore", "testdata", "publish_admissions.lua");
            if (File.Exists(candidate))
            {
                Assert.Equal(File.ReadAllText(candidate).Replace("\r\n", "\n"),
                    RedisServerRegistry.PublishAdmissionsLua.Replace("\r\n", "\n"));
                return;
            }
            directory = directory.Parent;
        }
        throw new FileNotFoundException($"Canonical admission script not found above {AppContext.BaseDirectory}");
    }

    [Fact]
    public void ServerInfo_ExistingPositionalConstructorsDefaultToTheSharedGame()
    {
        var withoutIdentity = new ServerInfo("gs-1", "map_01", "localhost:9200", "kcp", 100, 0);
        var withIdentity = new ServerInfo("gs-1", "map_01", "localhost:9200", "kcp", 100, 0, "public-key");
        Assert.Equal(FixtureDefaultGame(), withoutIdentity.GameId);
        Assert.Equal(FixtureDefaultGame(), withIdentity.GameId);
        Assert.Equal(GameId.DefaultGameId, FixtureDefaultGame());
    }

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    [InlineData(GameId.DefaultGameId)]
    public void BuildRegisterArgs_WritesTheExplicitDefaultGame(string? gameId)
    {
        var info = new ServerInfo("gs-1", "map_01", "localhost:9200", "kcp", 100, 7, "public-key");
        if (gameId != null) info = info with { GameId = gameId };
        var args = RedisServerRegistry.BuildRegisterArgs(info, TimeSpan.FromMilliseconds(15001));

        Assert.Equal(13, args.Length);
        Assert.Equal(FixtureDefaultGame(), args[0].ToString());
        Assert.Equal(15001L, (long)args[1]);
        Assert.Equal(FixtureDefaultGame(), args[9].ToString());
        // A ServerInfo built without SGL provenance writes empty fields, never omits them.
        Assert.Equal("", args[10].ToString());
        Assert.Equal("", args[11].ToString());
        // engine_contract is ARGV[13]: always passed, empty when the record carries none.
        Assert.Equal("", args[12].ToString());
    }

    [Fact]
    public void BuildRegisterArgs_KeepsTheGoFieldOrderForAnotherGame()
    {
        var info = new ServerInfo("foo-1", "map_01", "localhost:9200", "kcp", 100, 7, "public-key", "foo",
            TestSglId, "0.9.0", "0.2");
        var args = RedisServerRegistry.BuildRegisterArgs(info, TimeSpan.FromMilliseconds(15001));

        Assert.Equal(new RedisValue[]
        {
            GameId.DefaultGameId, 15001L, "foo-1", "map_01", "localhost:9200", "kcp", 100, 7, "public-key", "foo",
            TestSglId, "0.9.0", "0.2",
        }, args);
    }

    private const string TestSglId = "sgl1-sha256:381899a3ec72d6b8fba3d684eacfb4f5cf74c461a149fdb398a1e3f4e5c488b5";

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    public void FromHashEntries_MissingOrEmptyGameMeansTheDefault(string? gameId)
    {
        var entries = new List<HashEntry>
        {
            new("server_id", "gs-legacy"), new("map_id", "map_01"), new("addr", "localhost:9200"),
            new("transport", "kcp"), new("capacity", "100"), new("player_count", "7"),
        };
        if (gameId != null) entries.Add(new HashEntry("game_id", gameId));

        var info = RedisServerRegistry.FromHashEntries(entries.ToArray());
        Assert.Equal(FixtureDefaultGame(), info.GameId);
        Assert.Equal("", info.IdentityKey);
        Assert.Equal("", info.SglId);
        Assert.Equal("", info.SglVersion);
        Assert.Equal("", info.EngineContract);
        Assert.Equal("gs-legacy", info.ServerId);
        Assert.Equal(100, info.Capacity);
        Assert.Equal(7, info.PlayerCount);
    }

    [Fact]
    public void FromHashEntries_ReadsAllElevenFields()
    {
        var info = RedisServerRegistry.FromHashEntries(
        [
            new("server_id", "foo-1"), new("map_id", "map_01"), new("addr", "localhost:9200"),
            new("transport", "kcp"), new("capacity", "100"), new("player_count", "7"),
            new("identity_key", "public-key"), new("game_id", "foo"),
            new("sgl_id", TestSglId), new("sgl_version", "0.9.0"), new("engine_contract", "0.2"),
        ]);
        Assert.Equal(new ServerInfo("foo-1", "map_01", "localhost:9200", "kcp", 100, 7, "public-key", "foo",
            TestSglId, "0.9.0", "0.2"), info);
    }

    // An entry written by a pod that predates engine_contract (the ten-field hash) reads
    // back with an empty engine contract and nothing else changed.
    [Fact]
    public void FromHashEntries_WithoutEngineContractReadsEmpty()
    {
        var info = RedisServerRegistry.FromHashEntries(
        [
            new("server_id", "foo-1"), new("map_id", "map_01"), new("addr", "localhost:9200"),
            new("transport", "kcp"), new("capacity", "100"), new("player_count", "7"),
            new("identity_key", "public-key"), new("game_id", "foo"),
            new("sgl_id", TestSglId), new("sgl_version", "0.9.0"),
        ]);
        Assert.Equal(new ServerInfo("foo-1", "map_01", "localhost:9200", "kcp", 100, 7, "public-key", "foo",
            TestSglId, "0.9.0"), info);
        Assert.Equal("", info.EngineContract);
    }

    // The register+admissions wrapper copies admitted user ids from ARGV[14] on; ARGV[13] is
    // engine_contract and must never land in the admitted set.
    [Fact]
    public void RegisterWithAdmissionsWrapper_StartsAdmissionsAfterEngineContract()
    {
        Assert.Equal(13, RedisServerRegistry.BuildRegisterArgs(
            new ServerInfo("gs-1", "map_01", "localhost:9200", "kcp", 100, 0), TimeSpan.FromSeconds(15)).Length);
        Assert.Contains("for i = 14, #ARGV do", RedisServerRegistry.RegisterWithAdmissionsLua);
        Assert.DoesNotContain("for i = 13, #ARGV do", RedisServerRegistry.RegisterWithAdmissionsLua);
    }

    // An entry written by a pod that predates the SGL fields (the eight-field ADR-33 hash)
    // still reads back, with empty provenance and nothing else changed.
    [Fact]
    public void FromHashEntries_WithoutSglFieldsReadsEmptyProvenance()
    {
        var info = RedisServerRegistry.FromHashEntries(
        [
            new("server_id", "foo-1"), new("map_id", "map_01"), new("addr", "localhost:9200"),
            new("transport", "kcp"), new("capacity", "100"), new("player_count", "7"),
            new("identity_key", "public-key"), new("game_id", "foo"),
        ]);
        Assert.Equal(new ServerInfo("foo-1", "map_01", "localhost:9200", "kcp", 100, 7, "public-key", "foo"), info);
        Assert.Equal("", info.SglId);
        Assert.Equal("", info.SglVersion);
    }

    // Round trip through the write-side argument builder: the values BuildRegisterArgs hands
    // the script, paired with the field names in the script's HSET order (HashFields), read
    // back by FromHashEntries as the record they came from. No Redis needed.
    [Theory]
    [InlineData("", "", "")]
    [InlineData(TestSglId, "0.9.0", "0.2")]
    public void BuildRegisterArgs_RoundTripsThroughFromHashEntries(string sglId, string sglVersion, string engineContract)
    {
        var info = new ServerInfo("foo-1", "map_01", "localhost:9200", "kcp", 100, 7, "public-key", "foo",
            sglId, sglVersion, engineContract);
        var args = RedisServerRegistry.BuildRegisterArgs(info, TimeSpan.FromMilliseconds(15001));
        var entries = RedisServerRegistry.HashFields
            .Select((field, i) => new HashEntry(field, args[i + 2]))
            .ToArray();

        Assert.Equal(info, RedisServerRegistry.FromHashEntries(entries));
    }

    // RegisterLua spans servers:id:{id} and the map index key (different slots). With CLUSTER
    // available, StackExchange.Redis treats any server that answers CLUSTER NODES (miniredis,
    // which the integration suite runs) as a cluster and refuses that script client-side, so
    // the server never registers. The registry, the event stream and the kick consumer all
    // build their connection here, so pin it for every address/password shape.
    [Theory]
    [InlineData("127.0.0.1:6379", null)]
    [InlineData("redis:6379", "secret")]
    [InlineData("", null)]
    public void BuildOptions_DisablesClusterAutoDetection(string addr, string? password)
    {
        var options = RedisServerRegistry.BuildOptions(addr, password);

        Assert.Same(RedisServerRegistry.StandaloneCommandMap, options.CommandMap);
        Assert.Equal("$CLUSTER=", options.CommandMap.ToString());
        Assert.Contains("$CLUSTER=", options.ToString());
        Assert.False(options.AbortOnConnectFail);
    }
}
