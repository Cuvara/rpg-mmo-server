using GameServer.Content;
using GameServer.Economy;
using GameServer.Net;
using GameServer.Persistence;
using Google.Protobuf;
using Microsoft.Extensions.Logging;
using Shared.GameLogic.Content;
using Shared.GameLogic.Gameplay;

namespace GameServer.Server;

public sealed partial class GameServerHost
{
    private readonly LiveCatalog _liveCatalog;
    private readonly EconomyCore? _economy;
    private readonly EconomyReconciler? _reconciler;
    private readonly KillCharacterRewards? _characterRewards;
    private readonly DeliveryPuller? _deliveries;
    private readonly object _joinDeliveriesLock = new();
    private readonly List<Task> _joinDeliveries = new();
    private readonly CancellationTokenSource _economyStop = new();
    private bool _economyStopping;

    internal EconomyCore? EconomyCore => _economy;

    // Run the periodic sweep body directly without a wall-clock delay in integration tests.
    internal Task SaveAllPlayersNowAsync() => _saver.SaveAllAsync();

    // Standalone hosts may provide just content (as command/transport fixtures do).
    // Production always supplies the factory-validated live holder from Program.
    private static LiveCatalog CreateLocalCatalog(ServerOptions options)
    {
        var content = options.Content ?? ContentDatabase.Empty;
        var catalog = new EconomyCatalog(EconomyCatalog.SchemaV1, "en", items: content.Items);
        return new LiveCatalog(new CatalogSnapshot(0, "local", CatalogSource.Seed, catalog,
            content, options.Loot ?? LootTables.Empty, Array.Empty<byte>(), content.Hash));
    }

    private IReadOnlyList<(string UserId, string CharacterId)> EconomyBindings()
    {
        var result = new List<(string, string)>();
        // Only connected characters; a held body can pull again when it rejoins.
        _connections.ForEach(conn =>
        {
            if (_characterSessions.TryGet(conn.UserId, out var binding))
                result.Add((conn.UserId, binding.CharacterId));
        });
        return result;
    }

    private void OnEconomyApplied(string userId, string characterId, ChangesetOutcome outcome)
    {
        if (!_characterSessions.TryGet(userId, out var binding) || binding.CharacterId != characterId) return;
        SendEconomyPush(_connections.Get(userId), GameplayOpcodes.ResourcesChanged,
            Commands.CommandRouter.ToResourcesChanged(outcome).ToByteArray());
    }

    private void OnKillRewardsGranted(string userId, IReadOnlyDictionary<string, long> granted,
        long goldBalance, long catalogVersion)
    {
        if (goldBalance < 0) return; // An absent balance must never be displayed as zero.
        var changed = new ResourcesChanged { CatalogVersion = (ulong)catalogVersion, Reason = "kill_reward" };
        changed.Balances.Add(new Balance { ResourceId = "gold", Amount = goldBalance });
        SendEconomyPush(_connections.Get(userId), GameplayOpcodes.ResourcesChanged, changed.ToByteArray());
    }

    private void OnCatalogChanged(CatalogSnapshot previous, CatalogSnapshot current)
    {
        byte[] payload = new CatalogVersionChanged
        {
            Version = (ulong)current.Version,
            ContentHash = current.ContentHash,
        }.ToByteArray();
        // Changed runs on the tick thread. SendControl enqueues; it never writes a stream.
        _connections.ForEach(conn => SendEconomyPush(conn, GameplayOpcodes.CatalogVersionChanged, payload));
    }

    private static void SendEconomyPush(Connection? conn, uint opcode, byte[] payload)
    {
        if (conn == null || conn.PeerProtocolVersion < 3) return;
        conn.SendControl(WireProtocol.NewEnvelope(MsgType.ServerPush, new RpgMmo.Wire.V1.ServerPush
        {
            Opcode = opcode,
            Payload = ByteString.CopyFrom(payload),
        }, conn.Encoding));
    }

    private void OnLevelChanged(string userId, string characterId, int level)
    {
        if (!_characterSessions.TryGet(userId, out var binding) || binding.CharacterId != characterId) return;
        SetEconomyLevel(userId, level);
    }

    private void SetEconomyLevel(string userId, int level)
    {
        _world.WithEntity(userId, level, static (writer, in handle, value) =>
        {
            if (writer.RecordOf(in handle) is not { } record) return;
            uint stat = writer.Gameplay.StatIdFor("level");
            if (stat != 0) writer.Gameplay.TrySetBaseStat(record, stat, value);
        });
    }

    private async Task RestoreEconomyLevelAsync(string userId, string characterId, CancellationToken ct)
    {
        if (_characterStore == null || !_characterSessions.TryGet(userId, out var binding)
            || binding.CharacterId != characterId) return;
        var snapshot = _liveCatalog.Current;
        var curve = snapshot.Catalog.LevelCurve;
        if (curve == null) return; // Keep the saved/world level when no progression curve is published.
        var balances = await _characterStore.ListCurrenciesAsync(characterId, ct);
        long experience = balances.GetValueOrDefault(curve.ResourceId,
            curve.ResourceId == "experience" ? binding.Loaded.Xp : 0);
        SetEconomyLevel(userId, EconomyLevels.LevelFor(curve, experience, binding.Loaded.Level));
    }

    private void ScheduleJoinDeliveries(string userId, string characterId)
    {
        if (_deliveries == null) return;
        lock (_joinDeliveriesLock)
        {
            if (_economyStopping) return;
            _joinDeliveries.RemoveAll(task => task.IsCompleted);
            _joinDeliveries.Add(PullJoinedCharacterAsync(userId, characterId));
        }
    }

    private async Task PullJoinedCharacterAsync(string userId, string characterId)
    {
        try { await _deliveries!.OnCharacterJoinAsync(userId, characterId, _economyStop.Token); }
        catch (OperationCanceledException) when (_economyStop.IsCancellationRequested) { }
        catch (Exception ex) { _logger.LogWarning(ex, "Join delivery pull failed for {CharacterId}", characterId); }
    }

    private async Task StopEconomyAsync()
    {
        Task[] joins;
        lock (_joinDeliveriesLock)
        {
            _economyStopping = true;
            joins = _joinDeliveries.ToArray();
        }
        await _economyStop.CancelAsync();
        await Task.WhenAll(joins);
        if (_deliveries != null) await _deliveries.DisposeAsync();
        if (_characterRewards != null) await _characterRewards.DisposeAsync();
        if (_killBatcher != null) await _killBatcher.DisposeAsync();
        if (_reconciler != null) await _reconciler.DisposeAsync();
        _economyStop.Dispose();
    }

    internal async Task FlushKillRewardsAsync()
    {
        if (_killBatcher != null) await _killBatcher.FlushAsync();
        if (_characterRewards != null) await _characterRewards.FlushAsync();
    }

    // Character-only commands remain available without a Nakama deployment. Account
    // writes get the normal recoverable unavailable answer without attempting DNS/HTTP.
    private sealed class DisabledEconomyHandler : HttpMessageHandler
    {
        protected override Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken ct)
            => Task.FromResult(new HttpResponseMessage(System.Net.HttpStatusCode.ServiceUnavailable));
    }
}
