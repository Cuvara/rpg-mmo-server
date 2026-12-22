using System.Globalization;
using GameServer.Games;
using Microsoft.Extensions.Logging;
using StackExchange.Redis;

namespace GameServer.Registry;

/// <summary>
/// Redis-backed server registry, wire-compatible with the Go gateway.
///
/// Layout (authoritative source: <c>shared/storage/redisstore/registry.go</c>):
/// <code>
///   servers:id:{server_id}   HASH  server_id, map_id, addr, transport,
///                                  capacity, player_count, identity_key, game_id,
///                                  sgl_id, sgl_version, engine_contract (+ TTL)
///   servers:map:{map_id}     SET   default-game server ids on that map (no TTL)
///   servers:map:{game}:{map_id} SET server ids for another game (no TTL)
///   servers:admitted:{game}:{server_id} SET current connection user ids (+ registry TTL)
///
/// Hash fields: server_id, map_id, addr, transport, capacity, player_count,
/// identity_key, game_id, sgl_id, sgl_version, engine_contract. Mirrors shared/storage/redisstore/registry.go byte for byte.
/// </code>
/// The hash is the source of truth: a server disappears on its own once it stops
/// heartbeating, and the gateway prunes the map index lazily on lookup. Key
/// names, field names and value formats must stay byte-identical to the Go side
/// — the gateway reads these hashes directly, with no translation layer.
/// Missing or empty game_id means the default game. Registration atomically refuses
/// to overwrite a live server id belonging to another game before changing any keys.
/// The game server alone writes the admitted set, replacing it together with player_count
/// in one script on connection changes, registration and every heartbeat. The gateway
/// reads it to exclude admitted users from pending allocation reservations (#612).
/// Empty snapshots delete the set; non-empty snapshots refresh its registry TTL.
///
/// Standalone Redis (or a Sentinel-managed primary) only: the registration script
/// spans two keys in different hash slots, so this layout does not work on Redis
/// Cluster. See <see cref="StandaloneCommandMap"/>.
/// </summary>
public sealed class RedisServerRegistry : IServerRegistry
{
    // Mirrors constants.ServerRegistryKey ("servers:") plus the Go prefixes.
    private const string IdPrefix = "servers:id:";
    private const string MapPrefix = "servers:map:";
    private const string AdmittedPrefix = "servers:admitted:";

    // Field names as the gateway's infoFromFields() reads them.
    private const string FieldServerId = "server_id";
    private const string FieldMapId = "map_id";
    private const string FieldAddr = "addr";
    private const string FieldTransport = "transport";
    private const string FieldCapacity = "capacity";
    private const string FieldPlayerCount = "player_count";
    // ADR-25. Written by this process, read by the Go gateway's infoFromFields()
    // with no translation layer, so the name and the base64 encoding of its value
    // must change on both sides in one commit or not at all.
    private const string FieldIdentityKey = "identity_key";
    private const string FieldGameId = "game_id";
    // Provenance only: the Shared.GameLogic identity this pod was built against
    // (SglIdentity.Id, "sgl1-sha256:<hex>") and its package version. Read by the Go
    // registry's infoFromFields(); absent on entries written by older pods, which
    // both readers treat as "", never as an error. The gateway never compares them.
    private const string FieldSglId = "sgl_id";
    private const string FieldSglVersion = "sgl_version";
    // The engine contract version (MAJOR.MINOR) this pod implements,
    // GameServer.Content.EngineContract.Version. Same provenance rules as sgl_id:
    // absent on entries written by older pods, read as "" by both readers.
    private const string FieldEngineContract = "engine_contract";

    internal static readonly string[] HashFields =
    [
        FieldServerId, FieldMapId, FieldAddr, FieldTransport,
        FieldCapacity, FieldPlayerCount, FieldIdentityKey, FieldGameId,
        FieldSglId, FieldSglVersion, FieldEngineContract,
    ];

    // Shared verbatim with shared/testdata/multigame/register.lua and the Go registry.
    // A single key writes only the hash; the optional second key adds map membership.
    internal const string RegisterLua = @"-- ADR-33 S1: register a server only if servers:id:{id} is absent or names the same game.
-- KEYS[1] servers:id:{server_id}; KEYS[2] (optional) the map index key.
-- ARGV[1] default game id; ARGV[2] ttl in ms; ARGV[3..13] server_id, map_id, addr,
-- transport, capacity, player_count, identity_key, game_id, sgl_id, sgl_version,
-- engine_contract.
if redis.call('EXISTS', KEYS[1]) == 1 then
	local current = redis.call('HGET', KEYS[1], 'game_id')
	if not current or current == '' then
		current = ARGV[1]
	end
	if current ~= ARGV[10] then
		return 0
	end
end
redis.call('HSET', KEYS[1], 'server_id', ARGV[3], 'map_id', ARGV[4], 'addr', ARGV[5], 'transport', ARGV[6], 'capacity', ARGV[7], 'player_count', ARGV[8], 'identity_key', ARGV[9], 'game_id', ARGV[10], 'sgl_id', ARGV[11], 'sgl_version', ARGV[12], 'engine_contract', ARGV[13])
redis.call('PEXPIRE', KEYS[1], ARGV[2])
if #KEYS > 1 then
	redis.call('SADD', KEYS[2], ARGV[3])
end
return 1
";

    /// <summary>
    /// Sets player_count only if the hash still exists, so a stale writer cannot
    /// resurrect an expired entry as a TTL-less (immortal) one. Byte-for-byte the
    /// Go updatePlayerCountScript.
    /// </summary>
    private const string UpdatePlayerCountLua = @"
if redis.call('EXISTS', KEYS[1]) == 0 then
	return 0
end
redis.call('HSET', KEYS[1], 'player_count', ARGV[1])
return 1
";

    // Check ownership in the same command as the write, including legacy default-game hashes.
    private const string GameHeartbeatLua = @"
if redis.call('EXISTS', KEYS[1]) == 0 then
    return 0
end
local current = redis.call('HGET', KEYS[1], 'game_id')
if not current or current == '' then
    current = ARGV[1]
end
if current ~= ARGV[2] then
    return 0
end
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return 1
";

    private const string GameUpdatePlayerCountLua = @"
if redis.call('EXISTS', KEYS[1]) == 0 then
    return 0
end
local current = redis.call('HGET', KEYS[1], 'game_id')
if not current or current == '' then
    current = ARGV[1]
end
if current ~= ARGV[2] then
    return 0
end
redis.call('HSET', KEYS[1], 'player_count', ARGV[3])
return 1
";

    // Canonical copy: shared/storage/redisstore/testdata/publish_admissions.lua.
    internal const string PublishAdmissionsLua = @"-- publish_admissions.lua
-- KEYS[1] servers:id:{server_id}; KEYS[2] servers:admitted:{game}:{server_id}
-- ARGV[1] default game id; ARGV[2] this server's game id; ARGV[3] ttl ms;
-- ARGV[4..] admitted user ids (the whole set; player_count = #ARGV - 3).
if redis.call('EXISTS', KEYS[1]) == 0 then
    return 0
end
local current = redis.call('HGET', KEYS[1], 'game_id')
if not current or current == '' then
    current = ARGV[1]
end
if current ~= ARGV[2] then
    return 0
end
redis.call('HSET', KEYS[1], 'player_count', #ARGV - 3)
redis.call('DEL', KEYS[2])
for i = 4, #ARGV do
    redis.call('SADD', KEYS[2], ARGV[i])
end
if #ARGV > 3 then
    redis.call('PEXPIRE', KEYS[2], ARGV[3])
end
return 1
";

    // Reuse both canonical scripts in one Redis call. KEYS: hash, admitted set,
    // optional map index. ARGV: the 13 register arguments (ARGV[1..13], the last
    // being engine_contract), then the admitted user ids from ARGV[14].
    // The wrapper preserves the shared register.lua contract and removes the
    // re-registration window where a new count could coexist with an old set.
    internal const string RegisterWithAdmissionsLua =
        "local function register(KEYS, ARGV)\n" + RegisterLua + "end\n" +
        "local function publish(KEYS, ARGV)\n" + PublishAdmissionsLua + "end\n" +
        "local registerKeys = { KEYS[1] }\n" +
        "if #KEYS > 2 then registerKeys[2] = KEYS[3] end\n" +
        "if register(registerKeys, ARGV) == 0 then return 0 end\n" +
        "local admissions = { ARGV[1], ARGV[10], ARGV[2] }\n" +
        "for i = 14, #ARGV do admissions[#admissions + 1] = ARGV[i] end\n" +
        "return publish({ KEYS[1], KEYS[2] }, admissions)\n";

    private const string GameDeregisterLua = @"
if redis.call('EXISTS', KEYS[1]) == 0 then
    return nil
end
local current = redis.call('HGET', KEYS[1], 'game_id')
if not current or current == '' then
    current = ARGV[1]
end
if current ~= ARGV[2] then
    return false
end
local map = redis.call('HGET', KEYS[1], 'map_id')
redis.call('DEL', KEYS[1], KEYS[2])
return map or ARGV[3]
";

    private readonly IConnectionMultiplexer _mux;
    private readonly bool _ownsMux;
    private readonly TimeSpan _ttl;
    private readonly ILogger _logger;

    /// <summary>TTL armed on every register/heartbeat.</summary>
    public TimeSpan Ttl => _ttl;

    public RedisServerRegistry(
        IConnectionMultiplexer mux,
        TimeSpan ttl,
        ILogger logger,
        bool ownsMux = false)
    {
        _mux = mux;
        _ttl = ttl > TimeSpan.Zero ? ttl : RegistryDefaults.HeartbeatTtl;
        _logger = logger;
        _ownsMux = ownsMux;
    }

    /// <summary>
    /// Connect to Redis and return a registry over that connection.
    /// </summary>
    /// <remarks>
    /// <c>AbortOnConnectFail = false</c> is deliberate and load-bearing: it lets the
    /// server boot while Redis is down and lets the multiplexer reconnect by itself
    /// afterwards, instead of throwing at startup and leaving the map permanently
    /// unregistered. Combined with the re-register-on-missing rule in
    /// <see cref="RegistrationService"/>, that is what makes a Redis wipe self-heal.
    /// </remarks>
    public static async Task<RedisServerRegistry> ConnectAsync(
        string addr, string? password, TimeSpan ttl, ILogger logger)
    {
        var options = BuildOptions(addr, password);
        var mux = await ConnectionMultiplexer.ConnectAsync(options);
        return new RedisServerRegistry(mux, ttl, logger, ownsMux: true);
    }

    /// <summary>
    /// Build the connection options from a Go-style <c>host:port</c> address.
    /// </summary>
    internal static ConfigurationOptions BuildOptions(string addr, string? password)
    {
        var options = ConfigurationOptions.Parse(string.IsNullOrWhiteSpace(addr) ? "localhost:6379" : addr);
        if (!string.IsNullOrEmpty(password))
        {
            options.Password = password;
        }
        // Never abort on a failed initial connect: the game server must come up and
        // keep serving even if Redis is unreachable, then register once it returns.
        options.AbortOnConnectFail = false;
        options.ConnectRetry = 3;
        options.ClientName = "gameserver";
        options.CommandMap = StandaloneCommandMap;
        return options;
    }

    /// <summary>
    /// The command map every game-server Redis connection uses: <c>CLUSTER</c> disabled.
    /// </summary>
    /// <remarks>
    /// The registry key scheme is <b>not cluster-safe</b>: <see cref="RegisterLua"/> takes
    /// <c>servers:id:{server_id}</c> and the map index key in one script, and the two hash
    /// to different slots. The supported topology is a standalone Redis (or a Sentinel-managed
    /// primary), never Redis Cluster.
    /// <para>
    /// StackExchange.Redis decides "cluster" partly by sending <c>CLUSTER NODES</c> during
    /// auto-configuration; a server that answers it is treated as a cluster, and every
    /// multi-key command whose keys hash to different slots is then refused client-side
    /// ("Multi-key operations must involve a single slot"). A real standalone Redis refuses
    /// <c>CLUSTER NODES</c>, so this changes nothing there. miniredis — the Redis the
    /// <c>-tags integration</c> suite runs — answers it with a fake one-node topology, which
    /// made every registration fail there. A real Redis Cluster is still detected with this
    /// map (it reports cluster mode in <c>INFO</c>), so pointing the server at one keeps
    /// failing loudly at registration instead of silently half-writing.
    /// </para>
    /// </remarks>
    internal static readonly CommandMap StandaloneCommandMap =
        CommandMap.Create(new HashSet<string>(StringComparer.OrdinalIgnoreCase) { "CLUSTER" }, available: false);

    internal static string ServerKey(string serverId) => IdPrefix + serverId;
    internal static string MapKey(string mapId) => MapIndexKey(null, mapId);

    internal static string MapIndexKey(string? gameId, string mapId) =>
        GameId.IsDefaultGame(gameId) ? MapPrefix + mapId : MapPrefix + gameId + ":" + mapId;

    internal static RedisValue[] BuildRegisterArgs(ServerInfo info, TimeSpan ttl) =>
    [
        GameId.DefaultGameId, (long)ttl.TotalMilliseconds,
        info.ServerId, info.MapId, info.Addr, info.Transport,
        info.Capacity, info.PlayerCount, info.IdentityKey, GameId.GameOrDefault(info.GameId),
        info.SglId, info.SglVersion, info.EngineContract ?? "",
    ];

    private IDatabase Db => _mux.GetDatabase();

    /// <inheritdoc />
    public Task RegisterAsync(ServerInfo info, RegistrationScope scope, CancellationToken ct) =>
        RegisterCoreAsync(info, scope, null, ct);

    /// <inheritdoc />
    public Task RegisterWithAdmissionsAsync(
        ServerInfo info, RegistrationScope scope, IReadOnlyCollection<string> userIds, CancellationToken ct) =>
        RegisterCoreAsync(info with { PlayerCount = userIds.Count }, scope, userIds, ct);

    private async Task RegisterCoreAsync(
        ServerInfo info, RegistrationScope scope, IReadOnlyCollection<string>? userIds, CancellationToken ct)
    {
        ct.ThrowIfCancellationRequested();
        string gameId = GameId.GameOrDefault(info.GameId);
        var keys = new List<RedisKey> { ServerKey(info.ServerId) };
        var args = new List<RedisValue>(BuildRegisterArgs(info, _ttl));
        if (userIds != null)
        {
            keys.Add($"{AdmittedPrefix}{gameId}:{info.ServerId}");
            foreach (string userId in userIds) args.Add(userId);
        }
        if (scope == RegistrationScope.MapIndexed) keys.Add(MapIndexKey(gameId, info.MapId));
        var result = await Db.ScriptEvaluateAsync(
            userIds == null ? RegisterLua : RegisterWithAdmissionsLua, keys.ToArray(), args.ToArray());
        if ((long)result == 0)
            throw new RegistryGameMismatchException(info.ServerId, gameId);

        _logger.LogInformation(
            "Registered {ServerId} in Redis: game={GameId} map={MapId} addr={Addr} transport={Transport} capacity={Capacity} ttl={Ttl}s scope={Scope} identity={IdentityKey} sgl={SglId} sgl_version={SglVersion} engine_contract={EngineContract}",
            info.ServerId, gameId, info.MapId, info.Addr, info.Transport, info.Capacity, (int)_ttl.TotalSeconds, scope,
            string.IsNullOrEmpty(info.IdentityKey) ? "(none)" : info.IdentityKey,
            string.IsNullOrEmpty(info.SglId) ? "(none)" : info.SglId,
            string.IsNullOrEmpty(info.SglVersion) ? "(none)" : info.SglVersion,
            string.IsNullOrEmpty(info.EngineContract) ? "(none)" : info.EngineContract);
    }

    /// <inheritdoc />
    public async Task<bool> HeartbeatAsync(string serverId, CancellationToken ct)
    {
        ct.ThrowIfCancellationRequested();
        // KeyExpire returns false when the key does not exist — which is exactly the
        // "Redis was wiped or we expired" signal the caller re-registers on.
        return await Db.KeyExpireAsync(ServerKey(serverId), _ttl);
    }

    /// <inheritdoc />
    public async Task<bool> HeartbeatAsync(string serverId, string gameId, CancellationToken ct)
    {
        ct.ThrowIfCancellationRequested();
        var result = await Db.ScriptEvaluateAsync(GameHeartbeatLua,
            [ServerKey(serverId)],
            [GameId.DefaultGameId, GameId.GameOrDefault(gameId), (long)_ttl.TotalMilliseconds]);
        return (long)result == 1;
    }

    /// <inheritdoc />
    public async Task DeregisterAsync(string serverId, string mapId, CancellationToken ct)
    {
        ct.ThrowIfCancellationRequested();
        var key = (RedisKey)ServerKey(serverId);
        var db = Db;

        // Prefer the map id recorded in Redis: if this process was started with one
        // map id and the entry says another, the index membership to remove is the
        // one Redis actually holds.
        var stored = await db.HashGetAsync(key, [(RedisValue)FieldMapId, FieldGameId]);
        string effectiveMap = stored[0].HasValue ? stored[0].ToString() : mapId;
        string gameId = GameId.GameOrDefault(stored[1].ToString());

        await DeregisterAsync(serverId, gameId, effectiveMap, ct);
    }

    /// <inheritdoc />
    public async Task DeregisterAsync(string serverId, string gameId, string mapId, CancellationToken ct)
    {
        ct.ThrowIfCancellationRequested();
        string effectiveGame = GameId.GameOrDefault(gameId);
        var db = Db;
        string? storedMap = (string?)await db.ScriptEvaluateAsync(GameDeregisterLua,
            [ServerKey(serverId), $"{AdmittedPrefix}{effectiveGame}:{serverId}"],
            [GameId.DefaultGameId, effectiveGame, mapId]);
        // A string (including an empty one) means the hash was deleted; a null
        // result means absent or foreign. Never remove a foreign game's index.
        string effectiveMap = storedMap ?? mapId;
        if (!string.IsNullOrEmpty(effectiveMap))
            await db.SetRemoveAsync(MapIndexKey(effectiveGame, effectiveMap), serverId);

        if (storedMap == null)
            _logger.LogWarning(
                "Skipped deregistering {ServerId} from Redis: entry is absent or belongs to another game (game={GameId}, map={MapId})",
                serverId, effectiveGame, effectiveMap);
        else
            _logger.LogInformation("Deregistered {ServerId} from Redis (game={GameId}, map={MapId})",
                serverId, effectiveGame, effectiveMap);
    }

    /// <summary>
    /// Return live servers on a game's map, ignoring expired index members and entries
    /// owned by another game. An omitted or empty game id selects the default game.
    /// </summary>
    public async Task<IReadOnlyList<ServerInfo>> FindByGameAndMapAsync(
        string? gameId, string mapId, CancellationToken ct)
    {
        ct.ThrowIfCancellationRequested();
        string effectiveGame = GameId.GameOrDefault(gameId);
        var db = Db;
        var ids = await db.SetMembersAsync(MapIndexKey(effectiveGame, mapId));
        // Issue all reads before awaiting so StackExchange.Redis can pipeline them.
        var reads = new Task<HashEntry[]>[ids.Length];
        for (int i = 0; i < ids.Length; i++)
            reads[i] = db.HashGetAllAsync(ServerKey(ids[i].ToString()));
        var hashes = await Task.WhenAll(reads);
        var result = new List<ServerInfo>(ids.Length);
        foreach (var entries in hashes)
        {
            ct.ThrowIfCancellationRequested();
            if (entries.Length == 0) continue;
            var info = FromHashEntries(entries);
            if (string.Equals(info.GameId, effectiveGame, StringComparison.Ordinal))
                result.Add(info);
        }
        return result;
    }

    internal static ServerInfo FromHashEntries(HashEntry[] entries)
    {
        var fields = new Dictionary<string, string>(entries.Length, StringComparer.Ordinal);
        foreach (var entry in entries) fields[entry.Name.ToString()] = entry.Value.ToString();
        string Field(string name) => fields.GetValueOrDefault(name, "");
        int.TryParse(Field(FieldCapacity), NumberStyles.Integer, CultureInfo.InvariantCulture, out int capacity);
        int.TryParse(Field(FieldPlayerCount), NumberStyles.Integer, CultureInfo.InvariantCulture, out int playerCount);
        return new ServerInfo(
            Field(FieldServerId), Field(FieldMapId), Field(FieldAddr), Field(FieldTransport),
            capacity, playerCount, Field(FieldIdentityKey), GameId.GameOrDefault(Field(FieldGameId)),
            Field(FieldSglId), Field(FieldSglVersion), Field(FieldEngineContract));
    }

    /// <inheritdoc />
    public async Task<bool> UpdatePlayerCountAsync(string serverId, int count, CancellationToken ct)
    {
        ct.ThrowIfCancellationRequested();
        var result = await Db.ScriptEvaluateAsync(
            UpdatePlayerCountLua,
            [ServerKey(serverId)],
            [count]);
        return (long)result == 1;
    }

    /// <inheritdoc />
    public async Task<bool> UpdatePlayerCountAsync(string serverId, string gameId, int count, CancellationToken ct)
    {
        ct.ThrowIfCancellationRequested();
        var result = await Db.ScriptEvaluateAsync(GameUpdatePlayerCountLua,
            [ServerKey(serverId)],
            [GameId.DefaultGameId, GameId.GameOrDefault(gameId), count]);
        return (long)result == 1;
    }

    /// <inheritdoc />
    public async Task<bool> PublishAdmissionsAsync(
        string serverId, string gameId, IReadOnlyCollection<string> userIds, CancellationToken ct)
    {
        ct.ThrowIfCancellationRequested();
        string effectiveGame = GameId.GameOrDefault(gameId);
        var args = new RedisValue[userIds.Count + 3];
        args[0] = GameId.DefaultGameId;
        args[1] = effectiveGame;
        args[2] = (long)_ttl.TotalMilliseconds;
        int index = 3;
        foreach (string userId in userIds) args[index++] = userId;
        var result = await Db.ScriptEvaluateAsync(PublishAdmissionsLua,
            [ServerKey(serverId), $"{AdmittedPrefix}{effectiveGame}:{serverId}"], args);
        return (long)result == 1;
    }

    public async ValueTask DisposeAsync()
    {
        if (_ownsMux)
        {
            await _mux.CloseAsync();
            _mux.Dispose();
        }
    }
}
