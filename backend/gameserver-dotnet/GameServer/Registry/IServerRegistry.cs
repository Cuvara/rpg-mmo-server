namespace GameServer.Registry;

/// <summary>
/// How far a server publishes itself into the registry.
///
/// <para>The registry has two lookup keys: the <c>servers:id:{server_id}</c> HASH, which is the
/// source of truth and carries the dialable address, and the <c>servers:map:{map_id}</c>
/// SET, which is the index <c>FindServer</c> searches. A map server writes both. A
/// dungeon instance writes only the hash (ADR-26 decision 8): the gateway allocates the
/// pod, learns its name, and then waits for exactly that hash to read the address from,
/// so the hash is mandatory — while an entry in the map index would let
/// <c>FindServer</c> hand one party's instance to an unrelated player, and on a dungeon
/// fleet (which pins no <c>GAMESERVER_MAP_ID</c>) the index key would be the empty
/// one. Both scopes also publish the <c>servers:admitted:{game}:{server_id}</c> SET
/// atomically with the hash's player count; that set is not a map index.</para>
/// </summary>
public enum RegistrationScope
{
    /// <summary>Write the hash and add the server to its map index. Map servers.</summary>
    MapIndexed,

    /// <summary>
    /// Write the hash only, leaving the map index untouched. Dungeon instances, which are
    /// found through the gateway's per-party key and must never be found by map lookup.
    /// </summary>
    HashOnly,
}
/// <summary>
/// The server-registry operations a game server needs to publish and maintain
/// its own liveness. This is the write side of the registry; the gateway owns
/// the read side (<c>FindByMapID</c>) and is not modelled here.
/// </summary>
public interface IServerRegistry : IAsyncDisposable
{
    /// <summary>
    /// Write the server hash, arm its heartbeat TTL, and — when
    /// <paramref name="scope"/> is <see cref="RegistrationScope.MapIndexed"/> — index it
    /// under its map. Registering an already-registered server overwrites it only when
    /// it belongs to the same game; another game's entry is refused. Re-registration
    /// after a Redis outage must be idempotent.
    /// </summary>
    /// <param name="info">How this server describes itself to the gateway.</param>
    /// <param name="scope">
    /// Whether the map index is written as well as the hash. The hash is written either
    /// way: it is what the gateway reads the dialable address from, for a dungeon pod as
    /// much as for a map server, and it is what carries the heartbeat TTL that makes a
    /// dead server disappear on its own.
    /// </param>
    /// <param name="ct">Cancellation token.</param>
    Task RegisterAsync(ServerInfo info, RegistrationScope scope, CancellationToken ct);

    /// <summary>
    /// Register using one admitted-user snapshot. Redis atomically writes the hash,
    /// map membership and admitted set; registries without a set write its count.
    /// </summary>
    Task RegisterWithAdmissionsAsync(
        ServerInfo info, RegistrationScope scope, IReadOnlyCollection<string> userIds, CancellationToken ct) =>
        RegisterAsync(info with { PlayerCount = userIds.Count }, scope, ct);

    /// <summary>
    /// Re-arm the TTL of a live entry.
    /// </summary>
    /// <returns>
    /// <c>false</c> when the entry no longer exists — it expired, or Redis lost
    /// it. The caller must treat that as "re-register me", which is what makes
    /// the server self-healing after a Redis wipe.
    /// </returns>
    Task<bool> HeartbeatAsync(string serverId, CancellationToken ct);

    /// <summary>Re-arm only an entry belonging to this game; false means absent or foreign.</summary>
    Task<bool> HeartbeatAsync(string serverId, string gameId, CancellationToken ct) =>
        HeartbeatAsync(serverId, ct);

    /// <summary>Remove the hash, admitted set and map-index entry. Used on graceful shutdown.</summary>
    Task DeregisterAsync(string serverId, string mapId, CancellationToken ct);

    /// <summary>Remove only this game's hash and admitted set; clean up its own map-index entry.</summary>
    Task DeregisterAsync(string serverId, string gameId, string mapId, CancellationToken ct) =>
        DeregisterAsync(serverId, mapId, ct);

    /// <summary>
    /// Set the live player count.
    /// </summary>
    /// <returns>
    /// <c>false</c> when the entry is gone, so a stale writer cannot resurrect an
    /// expired (and therefore TTL-less) entry. Mirrors the Lua guard in the Go
    /// implementation.
    /// </returns>
    Task<bool> UpdatePlayerCountAsync(string serverId, int count, CancellationToken ct);

    /// <summary>Update only an entry belonging to this game; false means absent or foreign.</summary>
    Task<bool> UpdatePlayerCountAsync(string serverId, string gameId, int count, CancellationToken ct) =>
        UpdatePlayerCountAsync(serverId, count, ct);

    /// <summary>
    /// Publish the complete admitted-user snapshot with its player count. Redis writes
    /// both atomically; registries without admission tracking update only the count.
    /// </summary>
    /// <returns>False when the entry is absent or belongs to another game.</returns>
    Task<bool> PublishAdmissionsAsync(
        string serverId, string gameId, IReadOnlyCollection<string> userIds, CancellationToken ct) =>
        UpdatePlayerCountAsync(serverId, gameId, userIds.Count, ct);
}
