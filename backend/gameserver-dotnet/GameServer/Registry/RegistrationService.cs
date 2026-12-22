using Microsoft.Extensions.Logging;

namespace GameServer.Registry;

/// <summary>Registry timing, mirrored from the Go <c>shared/constants</c>.</summary>
public static class RegistryDefaults
{
    /// <summary>
    /// <c>constants.ServerHeartbeatTTL</c> — a server must heartbeat within this
    /// window or the gateway stops handing clients to it. Must match the Go value:
    /// the gateway reads entries this server writes, so a longer TTL here means a
    /// crashed server keeps black-holing joins for the difference.
    /// </summary>
    public static readonly TimeSpan HeartbeatTtl = TimeSpan.FromSeconds(15);

    /// <summary>
    /// Refresh at a third of the TTL, so two consecutive heartbeats can be lost
    /// (network blip, Redis failover) before the entry actually expires.
    /// </summary>
    public static TimeSpan HeartbeatInterval(TimeSpan ttl) =>
        TimeSpan.FromMilliseconds(Math.Max(1000, ttl.TotalMilliseconds / 3));
}

/// <summary>
/// Everything the registration service needs to describe this server.
///
/// <para>A record so a host can derive one option set from another with <c>with</c> —
/// the dungeon host narrows <see cref="Scope"/> that way, from the mode rather than from
/// the composition root, so there is exactly one place that decides it.</para>
/// </summary>
public sealed record RegistrationOptions
{
    public required string ServerId { get; init; }
    public required string MapId { get; init; }

    /// <summary>The game this server serves, from <c>GAMESERVER_GAME_ID</c>.</summary>
    public string GameId { get; init; } = GameServer.Games.GameId.DefaultGameId;

    /// <summary>
    /// Address advertised to clients. The gateway hands this back verbatim in
    /// <c>MsgEnterWorldResp.ServerAddr</c>, so it must be dialable BY THE CLIENT
    /// — inside a container the listen address is typically <c>:9000</c> while
    /// clients must reach the published host port. Set
    /// <c>GAMESERVER_PUBLIC_ADDR</c> when the two differ.
    /// </summary>
    public required string PublicAddr { get; init; }

    /// <summary>
    /// Transport advertised in the registry's <c>transport</c> field. Always <c>kcp</c>,
    /// the only gameplay transport: the constructor refuses anything else, because the
    /// gateway refuses to hand out a server advertising another value.
    /// </summary>
    public string Transport { get; init; } = GameServer.Net.Transport.TransportKind.Kcp;
    public int Capacity { get; init; } = 100;
    public TimeSpan Ttl { get; init; } = RegistryDefaults.HeartbeatTtl;

    /// <summary>
    /// How far this server publishes itself: hash plus map index (the default, and what
    /// every map server does), or hash only. A dungeon instance is
    /// <see cref="RegistrationScope.HashOnly"/> — ADR-26 decision 8. See
    /// <see cref="RegistrationScope"/> for why the hash is never optional.
    /// </summary>
    public RegistrationScope Scope { get; init; } = RegistrationScope.MapIndexed;

    /// <summary>
    /// This pod's Ed25519 identity public key in base64 (ADR-25), taken from
    /// <see cref="GameServer.Net.Sealed.ServerIdentity.PublicKeyBase64"/>.
    /// </summary>
    /// <remarks>
    /// Publishing it is what lets the gateway hand it to a client, and republishing it on
    /// every heartbeat repair is what keeps a re-created entry complete — a repaired entry
    /// missing this field would silently stop a client from requiring identity against a
    /// server that is perfectly capable of it. That is why it lives on the options and is
    /// rebuilt by <c>BuildInfo</c> rather than being written once at first registration.
    /// </remarks>
    public string IdentityKey { get; init; } = "";

    /// <summary>
    /// The Shared.GameLogic identity published in the registry's <c>sgl_id</c> field.
    /// Defaults to the identity compiled into this binary,
    /// <see cref="global::Shared.GameLogic.SglIdentity.Id"/>, so the composition root
    /// does not have to pass it. Provenance only: the gateway never compares it.
    /// </summary>
    /// <remarks>
    /// Like <see cref="IdentityKey"/> it lives on the options and is rebuilt by
    /// <c>BuildInfo</c>, so an entry re-created by a heartbeat repair still carries it.
    /// </remarks>
    public string SglId { get; init; } = global::Shared.GameLogic.SglIdentity.Id;

    /// <summary>
    /// The Shared.GameLogic package version published in the registry's
    /// <c>sgl_version</c> field. Defaults to
    /// <see cref="global::Shared.GameLogic.SglIdentity.Version"/>. Provenance only.
    /// </summary>
    public string SglVersion { get; init; } = global::Shared.GameLogic.SglIdentity.Version;

    /// <summary>
    /// The engine contract version (<c>MAJOR.MINOR</c>) published in the registry's
    /// <c>engine_contract</c> field. Defaults to
    /// <see cref="global::GameServer.Content.EngineContract.Version"/>. Provenance only.
    /// </summary>
    public string EngineContract { get; init; } = global::GameServer.Content.EngineContract.Version;
}

/// <summary>
/// Keeps this server's registry entry alive for as long as the process is
/// serving, and takes it away when the process stops.
///
/// The design rule that matters: <b>every heartbeat is also a repair</b>. If the
/// entry is missing — Redis was wiped, failed over to an empty replica, or the
/// TTL lapsed while Redis was unreachable — the next heartbeat re-registers it
/// instead of reporting an error. That is what makes a Redis outage self-heal
/// within one heartbeat interval with no human intervention, which was the whole
/// failure mode of the deploy-time <c>register-gameserver.sh</c> this replaces.
///
/// A Redis outage never touches gameplay: every registry call is wrapped, and a
/// failure is logged and retried on the next tick of the loop while the tick loop
/// and connections carry on untouched.
/// </summary>
public sealed class RegistrationService : IAsyncDisposable
{
    private readonly IServerRegistry _registry;
    private readonly RegistrationOptions _options;
    private readonly ILogger _logger;
    private readonly Func<IReadOnlyCollection<string>> _admittedUsers;
    private readonly SemaphoreSlim _publishLock = new(1, 1);
    private readonly TimeSpan _interval;

    private Task? _loop;

    /// <summary>
    /// The address actually advertised. Seeded from <see cref="RegistrationOptions.PublicAddr"/>
    /// and replaceable up to <see cref="StartAsync"/> — see <see cref="OverridePublicAddr"/>.
    /// </summary>
    private string _publicAddr;

    /// <summary>Successful (re)registrations. Exposed for tests.</summary>
    internal int RegisterCount => _registerCount;
    private int _registerCount;

    /// <summary>Registrations refused because another game owns the entry. Exposed for tests.</summary>
    internal int RefusalCount => Volatile.Read(ref _refusalCount);
    private int _refusalCount;

    public RegistrationService(
        IServerRegistry registry,
        RegistrationOptions options,
        Func<IReadOnlyCollection<string>> admittedUsers,
        ILogger logger,
        TimeSpan? interval = null)
    {
        if (!GameServer.Net.Transport.TransportKind.IsValid(options.Transport))
        {
            throw new ArgumentException(
                $"registry transport \"{options.Transport}\" is not supported: realtime gameplay is KCP/UDP only " +
                $"(want \"{GameServer.Net.Transport.TransportKind.Kcp}\")", nameof(options));
        }
        _registry = registry;
        _options = options with
        {
            Transport = GameServer.Net.Transport.TransportKind.Kcp,
            GameId = GameServer.Games.GameId.GameOrDefault(options.GameId),
        };
        _admittedUsers = admittedUsers;
        _logger = logger;
        _interval = interval ?? RegistryDefaults.HeartbeatInterval(options.Ttl);
        _publicAddr = options.PublicAddr;
    }

    /// <summary>The address this service advertises. Diagnostics, logging and tests.</summary>
    public string PublicAddr => Volatile.Read(ref _publicAddr);

    /// <summary>
    /// Replace the advertised address before registration starts.
    ///
    /// <para>This exists for exactly one caller: under Agones with
    /// <c>portPolicy: Dynamic</c> the dialable address is chosen by the scheduler and is
    /// only readable from the GameServer status once the pod is scheduled — after the host
    /// has been constructed, so it cannot come in through
    /// <see cref="RegistrationOptions"/> (ADR-15 decision 2, option A).</para>
    ///
    /// <para>Only valid before <see cref="StartAsync"/>. Changing the address afterwards
    /// would leave the entry already in Redis pointing at the old value until the next
    /// heartbeat repaired it — a window in which the gateway hands clients an address
    /// nothing is listening on — so it throws rather than half-applying.</para>
    /// </summary>
    /// <param name="addr">Non-empty <c>host:port</c> to advertise instead.</param>
    /// <exception cref="InvalidOperationException">Registration has already started.</exception>
    public void OverridePublicAddr(string addr)
    {
        if (string.IsNullOrWhiteSpace(addr))
            throw new ArgumentException("advertised address must not be empty", nameof(addr));
        if (_loop != null)
            throw new InvalidOperationException(
                $"{nameof(OverridePublicAddr)} must be called before {nameof(StartAsync)}");

        Volatile.Write(ref _publicAddr, addr);
    }

    private ServerInfo BuildInfo(int playerCount) => new(
        _options.ServerId,
        _options.MapId,
        PublicAddr,
        _options.Transport,
        _options.Capacity,
        playerCount,
        _options.IdentityKey,
        GameServer.Games.GameId.GameOrDefault(_options.GameId),
        _options.SglId,
        _options.SglVersion,
        _options.EngineContract);

    /// <summary>
    /// Register immediately, then start the heartbeat loop.
    /// A failed initial registration is NOT fatal — the loop retries, so a server
    /// that boots while Redis is down still joins the registry once Redis returns.
    /// </summary>
    public async Task StartAsync(CancellationToken ct)
    {
        if (!await TryRegisterAsync(ct))
        {
            _logger.LogWarning(
                "Initial registry registration failed for {ServerId} (game={GameId}); the heartbeat loop will keep retrying every {Interval}s",
                _options.ServerId, _options.GameId, _interval.TotalSeconds);
        }

        _loop = Task.Run(() => RunAsync(ct), CancellationToken.None);
    }

    /// <summary>Heartbeat loop: refresh the TTL, re-register whenever the entry is gone.</summary>
    private async Task RunAsync(CancellationToken ct)
    {
        _logger.LogInformation(
            "Registry heartbeat started for {ServerId} (game={GameId}, every {Interval}s, ttl {Ttl}s)",
            _options.ServerId, _options.GameId, _interval.TotalSeconds, _options.Ttl.TotalSeconds);

        while (!ct.IsCancellationRequested)
        {
            try
            {
                await Task.Delay(_interval, ct);
            }
            catch (OperationCanceledException) { break; }

            try
            {
                bool alive = await _registry.HeartbeatAsync(_options.ServerId, _options.GameId, ct);
                if (!alive)
                {
                    // Missing entries are repaired; foreign entries are refused by
                    // registration until they expire, without extending their TTL.
                    _logger.LogWarning(
                        "Registry entry for {ServerId} (game={GameId}) is gone or belongs to another game — re-registering",
                        _options.ServerId, _options.GameId);
                    await TryRegisterAsync(ct);
                }
                else
                {
                    // Refresh even an unchanged snapshot: the admitted set has a TTL.
                    await PublishAdmissionsAsync(ct);
                }
            }
            catch (OperationCanceledException) { break; }
            catch (Exception ex)
            {
                // Redis down. Keep serving; the next iteration retries.
                _logger.LogWarning(ex,
                    "Registry heartbeat failed for {ServerId} (game={GameId}); retrying in {Interval}s",
                    _options.ServerId, _options.GameId, _interval.TotalSeconds);
            }
        }

        _logger.LogInformation("Registry heartbeat stopped for {ServerId} (game={GameId})", _options.ServerId, _options.GameId);
    }

    /// <summary>Register, swallowing transport errors. Returns whether it succeeded.</summary>
    private async Task<bool> TryRegisterAsync(CancellationToken ct)
    {
        await _publishLock.WaitAsync(ct);
        try
        {
            var userIds = _admittedUsers();
            await _registry.RegisterWithAdmissionsAsync(BuildInfo(userIds.Count), _options.Scope, userIds, ct);
            Interlocked.Increment(ref _registerCount);
            try
            {
                // Redis registration already published this atomic pair. Also publish
                // through the interface for registries with a separate notification hook.
                if (!await _registry.PublishAdmissionsAsync(_options.ServerId, _options.GameId, userIds, ct))
                    _logger.LogWarning("Registry admissions publish after registration refused for {ServerId} (game={GameId})",
                        _options.ServerId, _options.GameId);
            }
            catch (OperationCanceledException) { throw; }
            catch (Exception ex)
            {
                // The entry was registered successfully; a later publish failure must
                // not report it as unregistered. The next heartbeat retries publication.
                _logger.LogWarning(ex, "Registry admissions publish after registration failed for {ServerId} (game={GameId})",
                    _options.ServerId, _options.GameId);
            }
            return true;
        }
        catch (OperationCanceledException) { throw; }
        catch (RegistryGameMismatchException ex)
        {
            Interlocked.Increment(ref _refusalCount);
            _logger.LogError(ex,
                "Registry entry {ServerId} belongs to another game; refusing to overwrite it, this server ({GameId}) stays unregistered until the entry expires",
                _options.ServerId, _options.GameId);
            return false;
        }
        catch (Exception ex)
        {
            _logger.LogWarning(ex, "Registry registration failed for {ServerId} (game={GameId})", _options.ServerId, _options.GameId);
            return false;
        }
        finally { _publishLock.Release(); }
    }

    /// <summary>
    /// Publish the admitted users and their count, even if the count is unchanged.
    /// Snapshots are taken inside the semaphore so an older queued notification
    /// cannot overwrite newer admissions. Registration uses the same semaphore.
    /// </summary>
    public async Task PublishAdmissionsAsync(CancellationToken ct)
    {
        await _publishLock.WaitAsync(ct);
        try
        {
            var userIds = _admittedUsers();
            await _registry.PublishAdmissionsAsync(_options.ServerId, _options.GameId, userIds, ct);
            // A false result means the entry is absent or foreign; the next heartbeat
            // attempts registration with the current count.
        }
        catch (OperationCanceledException) { throw; }
        catch (Exception ex)
        {
            _logger.LogDebug(ex, "Registry admissions update failed for {ServerId} (game={GameId})", _options.ServerId, _options.GameId);
        }
        finally { _publishLock.Release(); }
    }

    /// <summary>
    /// Fire-and-forget admissions publish, for the connection hot path: joining
    /// or leaving must never block on Redis.
    /// </summary>
    public void NotifyPlayerCountChanged()
    {
        _ = Task.Run(async () =>
        {
            try { await PublishAdmissionsAsync(CancellationToken.None); }
            catch { /* best effort; the heartbeat loop reconciles */ }
        });
    }

    /// <summary>
    /// Remove the entry so the gateway stops handing clients to a server that is
    /// going away, instead of waiting out the TTL.
    /// </summary>
    public async Task DeregisterAsync()
    {
        try
        {
            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(5));
            await _registry.DeregisterAsync(_options.ServerId, _options.GameId, _options.MapId, cts.Token);
        }
        catch (Exception ex)
        {
            // Not fatal: the TTL removes the entry within seconds anyway.
            _logger.LogWarning(ex, "Registry deregistration failed for {ServerId} (game={GameId})", _options.ServerId, _options.GameId);
        }
    }

    public async ValueTask DisposeAsync()
    {
        if (_loop != null)
        {
            try { await _loop.WaitAsync(TimeSpan.FromSeconds(5)); }
            catch { /* loop already cancelled or stuck; do not block shutdown */ }
        }
        await _registry.DisposeAsync();
    }
}
