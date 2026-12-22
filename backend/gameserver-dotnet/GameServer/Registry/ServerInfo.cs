namespace GameServer.Registry;

/// <summary>
/// A game server's registry entry, as the Go gateway reads it.
///
/// Field names here are the C# mirror of <c>shared/storage.ServerInfo</c>; the
/// Redis hash field names that carry them are defined in
/// <see cref="RedisServerRegistry"/> and MUST stay byte-identical to
/// <c>shared/storage/redisstore/registry.go</c>, because the gateway parses
/// them directly.
/// </summary>
/// <param name="ServerId">Registry id, unique per running server.</param>
/// <param name="MapId">Map this server owns. Also the index key.</param>
/// <param name="Addr">
/// The address handed to clients verbatim in <c>MsgEnterWorldResp.ServerAddr</c>.
/// It must be dialable BY THE CLIENT, which is not necessarily the address this
/// process listens on — see <see cref="RegistrationOptions.PublicAddr"/>.
/// </param>
/// <param name="Transport">Transport clients must use: always "kcp" (the gateway refuses any other value).</param>
/// <param name="Capacity">Maximum concurrent players.</param>
/// <param name="PlayerCount">Current player count, refreshed on join/leave.</param>
/// <param name="IdentityKey">
/// This pod's Ed25519 identity public key (ADR-25), standard base64 with padding of
/// exactly 32 raw bytes — <see cref="GameServer.Net.Sealed.ServerIdentity.PublicKeyBase64"/>.
/// The gateway reads it straight out of the hash and hands it to the client in
/// <c>MsgEnterWorldResp.ServerPublicKey</c>, so the field name and this encoding are a
/// cross-language contract with <c>shared/storage.ServerInfo.IdentityKey</c> and
/// <c>sealed.DecodeIdentityKey</c>.
///
/// Empty is legal and means "this server publishes no identity" — a pre-ADR-25 build. A
/// client that requires identity then refuses at the sealed handshake, which is the right
/// place for that decision; the registry never makes it.
/// </param>
/// <param name="GameId">
/// Game that owns this entry. Omitted or empty values mean the default game, preserving
/// existing constructors and the default game's map-index keys.
/// </param>
/// <param name="SglId">
/// The Shared.GameLogic identity this pod was built against,
/// <see cref="global::Shared.GameLogic.SglIdentity.Id"/> (<c>sgl1-sha256:&lt;hex&gt;</c>),
/// published in the hash field <c>sgl_id</c>. A cross-language contract with
/// <c>shared/storage.ServerInfo.SglID</c>.
///
/// Provenance only: it tells an operator which logic build a live pod runs. Empty is
/// legal and means a pod predating the field; the gateway never compares it, and the
/// join-time SGL check lives in the game server, not in the registry.
/// </param>
/// <param name="SglVersion">
/// The Shared.GameLogic package version this pod was built against,
/// <see cref="global::Shared.GameLogic.SglIdentity.Version"/>, published in the hash
/// field <c>sgl_version</c> (Go <c>shared/storage.ServerInfo.SglVersion</c>). Provenance
/// only, same rules as <paramref name="SglId"/>: empty means an older pod, never compared.
/// </param>
/// <param name="EngineContract">
/// The engine contract version (<c>MAJOR.MINOR</c>) this pod implements,
/// <see cref="global::GameServer.Content.EngineContract.Version"/>, published in the hash
/// field <c>engine_contract</c> (Go <c>shared/storage.ServerInfo.EngineContract</c>). Empty
/// means an entry written by a pod predating the field. The writer always sends it,
/// as an empty string when empty.
/// </param>
public sealed record ServerInfo(
    string ServerId,
    string MapId,
    string Addr,
    string Transport,
    int Capacity,
    int PlayerCount,
    string IdentityKey = "",
    string GameId = global::GameServer.Games.GameId.DefaultGameId,
    string SglId = "",
    string SglVersion = "",
    string EngineContract = "");
