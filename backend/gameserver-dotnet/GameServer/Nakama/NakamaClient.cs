using System.Net.Http.Headers;
using System.Text;
using System.Text.Json;
using System.Text.Json.Serialization;
using Microsoft.Extensions.Logging;

namespace GameServer.Nakama;

/// <summary>
/// Lightweight HTTP client for server-to-server Nakama RPC calls.
/// Uses <c>runtime.http_key</c> authentication to invoke RPCs registered
/// by the Nakama Go plugin — primarily the batched <c>reward_kills</c>; the
/// legacy per-kill pair (reward_kill, submit_kill) remains for compatibility.
/// </summary>
public sealed partial class NakamaClient : IDisposable
{
    private readonly HttpClient _http;
    private readonly ILogger _logger;
    private readonly string _baseUrl;
    private readonly string _httpKey;

    /// <summary>Gold awarded per enemy kill.</summary>
    public const int GoldPerKill = 10;

    public string GameId { get; }

    public NakamaClient(string baseUrl, string httpKey, ILogger logger, string? gameId = null)
        : this(baseUrl, httpKey, logger, handler: null, gameId: gameId) { }

    /// <param name="handler">
    /// Test seam: a fake <see cref="HttpMessageHandler"/> lets the batcher tests script
    /// Nakama's answers without a network. Null (production) uses the default handler.
    /// </param>
    public NakamaClient(string baseUrl, string httpKey, ILogger logger, HttpMessageHandler? handler, string? gameId = null)
    {
        _baseUrl = baseUrl.TrimEnd('/');
        _httpKey = httpKey;
        _logger = logger;
        GameId = global::GameServer.Games.GameId.GameOrDefault(gameId);
        _http = handler is null ? new HttpClient() : new HttpClient(handler);
        // 5s, not the 100s default. Every kill used to spawn fire-and-forget calls, so a
        // stalled Nakama accumulated ~4,000 in-flight tasks and sockets before the FIRST
        // default timeout fired (#233). Batched or not, no reward call is worth waiting
        // 100 seconds for.
        _http.Timeout = TimeSpan.FromSeconds(5);
        _http.DefaultRequestHeaders.Accept.Add(new MediaTypeWithQualityHeaderValue("application/json"));
    }

    /// <summary>
    /// Award gold to a player who killed an enemy. Fire-and-forget safe.
    /// </summary>
    public async Task RewardKillAsync(string userId, string victimId, string mapId)
    {
        try
        {
            var req = new RewardKillRequest { UserId = userId, VictimId = victimId, MapId = mapId, GameId = GameId };
            string payload = JsonSerializer.Serialize(req, NakamaJsonContext.Default.RewardKillRequest);
            string response = await CallRpcAsync("reward_kill", payload);
            _logger.LogDebug("Reward kill: user={UserId} victim={VictimId} response={Response}",
                userId, victimId, response);
        }
        catch (Exception ex)
        {
            _logger.LogWarning(ex, "Failed to reward kill for {UserId} (victim={VictimId})", userId, victimId);
        }
    }

    /// <summary>
    /// Increment the player's kill count on the leaderboard. Fire-and-forget safe.
    /// </summary>
    public async Task SubmitKillAsync(string userId)
    {
        try
        {
            var req = new SubmitKillRequest { UserId = userId, GameId = GameId };
            string payload = JsonSerializer.Serialize(req, NakamaJsonContext.Default.SubmitKillRequest);
            string response = await CallRpcAsync("submit_kill", payload);
            _logger.LogDebug("Submit kill: user={UserId} response={Response}", userId, response);
        }
        catch (Exception ex)
        {
            _logger.LogWarning(ex, "Failed to submit kill for {UserId}", userId);
        }
    }

    /// <summary>Reads this game's current catalog as a server caller, retaining server-only loot tables.</summary>
    public Task<CatalogGetResponse> CatalogGetAsync(string? ifHash = null, CancellationToken ct = default) =>
        CatalogGetAsync(GameId, ifHash, ct);

    /// <summary>Reads the selected game's catalog using runtime.http_key and an optional conditional hash.</summary>
    public async Task<CatalogGetResponse> CatalogGetAsync(string gameId, string? ifHash, CancellationToken ct = default)
    {
        var request = new CatalogGetRequest
        {
            GameId = global::GameServer.Games.GameId.GameOrDefault(gameId),
            IfHash = ifHash
        };
        string payload = JsonSerializer.Serialize(request, NakamaJsonContext.Default.CatalogGetRequest);
        string wrapped = JsonSerializer.Serialize(payload, NakamaJsonContext.Default.String);
        using var content = new StringContent(wrapped, Encoding.UTF8, "application/json");
        using var response = await _http.PostAsync(
            $"{_baseUrl}/v2/rpc/catalog_get?http_key={Uri.EscapeDataString(_httpKey)}", content, ct);
        response.EnsureSuccessStatusCode();
        string body = await response.Content.ReadAsStringAsync(ct);
        try
        {
            var envelope = JsonSerializer.Deserialize(body, NakamaJsonContext.Default.RpcEnvelope);
            if (string.IsNullOrEmpty(envelope?.Payload))
                throw new JsonException("catalog_get response has no payload.");
            return JsonSerializer.Deserialize(envelope.Payload, NakamaJsonContext.Default.CatalogGetResponse)
                ?? throw new JsonException("catalog_get response is null.");
        }
        catch (JsonException ex)
        {
            throw new Content.ContentLoadException("Invalid catalog_get response: " + ex.Message, ex);
        }
    }

    /// <summary>
    /// Grant gold and leaderboard score for a batch of kills in ONE Nakama call
    /// (the <c>reward_kills</c> RPC). Replaces the per-kill reward_kill + submit_kill
    /// pair, which cost 2 HTTP requests and 2 meta-DB transactions per mob kill (#233).
    /// </summary>
    /// <param name="batchId">
    /// Idempotency key. Must be the SAME value on every retry of the same batch: Nakama
    /// files a receipt under it in the transaction that grants the gold, and a re-sent
    /// id is replayed from the receipt without a second grant. A fresh id per attempt
    /// is the double-gold path.
    /// </param>
    /// <returns>
    /// The outcome the batcher's retry policy is built on.
    /// <see cref="KillRewardOutcome.Granted"/>: gold and score committed — done.
    /// <see cref="KillRewardOutcome.Partial"/>: gold committed, leaderboard write failed —
    /// resend the same id; the replay retries only the leaderboard.
    /// <see cref="KillRewardOutcome.NotGranted"/>: Nakama answered an error, and its
    /// contract is that an error means NOTHING was granted — resend the same id.
    /// <see cref="KillRewardOutcome.TooLarge"/>: rejected before any grant because
    /// <c>kills</c> exceeds Nakama's per-batch cap — split into smaller batches with new ids.
    /// <see cref="KillRewardOutcome.Unknown"/>: no answer arrived — the grant may or may not
    /// have committed, which is exactly the case the receipt exists for: resend the same id.
    /// </returns>
    public async Task<KillRewardOutcome> RewardKillsAsync(string userId, long kills, string mapId, string batchId) =>
        (await SendKillRewardsAsync(new RewardKillsRequest
        {
            UserId = userId, Kills = kills, MapId = mapId, BatchId = batchId, GameId = GameId
        })).Outcome;

    /// <summary>v2 rewards: a stable batch id, counts by mob type and the captured caller catalog version.</summary>
    public Task<KillRewardResult> RewardKillsAsync(string userId, IReadOnlyDictionary<string, long> killsByType,
        string mapId, string batchId, long catalogVersion, CancellationToken ct = default) =>
        SendKillRewardsAsync(new RewardKillsRequest
        {
            UserId = userId, KillsByType = killsByType, CatalogVersion = catalogVersion,
            MapId = mapId, BatchId = batchId, GameId = GameId
        }, ct);

    private async Task<KillRewardResult> SendKillRewardsAsync(RewardKillsRequest req, CancellationToken ct = default)
    {
        string payload = JsonSerializer.Serialize(req, NakamaJsonContext.Default.RewardKillsRequest);
        string wrappedPayload = JsonSerializer.Serialize(payload, NakamaJsonContext.Default.String);
        using var content = new StringContent(wrappedPayload, Encoding.UTF8, "application/json");
        string url = $"{_baseUrl}/v2/rpc/reward_kills?http_key={Uri.EscapeDataString(_httpKey)}";

        try
        {
            using var response = await _http.PostAsync(url, content, ct);
            string body = await response.Content.ReadAsStringAsync(ct);
            if (response.IsSuccessStatusCode)
                return ParseSuccessBody(body, req.UserId, req.BatchId);

            int code = ParseErrorCode(body);
            _logger.LogWarning("Nakama reward_kills failed for {UserId} (batch {BatchId}): {Status} code={Code}",
                req.UserId, req.BatchId, response.StatusCode, code);
            // Never split an ambiguous response, even if a proxy supplies a code 11 body.
            bool transient = response.StatusCode is System.Net.HttpStatusCode.RequestTimeout or
                System.Net.HttpStatusCode.TooManyRequests || (int)response.StatusCode >= 500;
            return KillRewardResult.WithOutcome(!transient && code == RpcCodeKillsOutOfRange
                ? KillRewardOutcome.TooLarge : KillRewardOutcome.NotGranted);
        }
        catch (OperationCanceledException) when (ct.IsCancellationRequested) { throw; }
        catch (Exception ex) when (ex is HttpRequestException or OperationCanceledException or IOException)
        {
            _logger.LogWarning("Nakama reward_kills response unavailable for {UserId} (batch {BatchId}, {ErrorType}); will resend the same batch id",
                req.UserId, req.BatchId, ex.GetType().Name);
            return KillRewardResult.WithOutcome(KillRewardOutcome.Unknown);
        }
    }

    /// <summary>gRPC OUT_OF_RANGE — the plugin's <c>CodeKillsOutOfRange</c> for a batch over its cap.</summary>
    internal const int RpcCodeKillsOutOfRange = 11;

    private KillRewardResult ParseSuccessBody(string body, string userId, string batchId)
    {
        try
        {
            // Nakama envelope: {"payload":"<json string>"}; the inner document is the RPC response.
            var envelope = JsonSerializer.Deserialize(body, NakamaJsonContext.Default.RpcEnvelope);
            if (string.IsNullOrEmpty(envelope?.Payload))
            {
                return KillRewardResult.WithOutcome(KillRewardOutcome.Granted);
            }
            var resp = JsonSerializer.Deserialize(envelope.Payload, NakamaJsonContext.Default.RewardKillsResponse);
            if (resp is not null && string.Equals(resp.Status, "partial", StringComparison.Ordinal))
            {
                _logger.LogWarning(
                    "Nakama reward_kills partial for {UserId} (batch {BatchId}): gold granted, leaderboard failed ({Error}); will resend",
                    userId, batchId, resp.LeaderboardError);
                return Result(KillRewardOutcome.Partial, resp);
            }
            return Result(KillRewardOutcome.Granted, resp);
        }
        catch (JsonException ex)
        {
            // 2xx with an unparseable body: the grant happened (Nakama only answers 2xx
            // after commit); treat as granted rather than resend forever.
            _logger.LogWarning(ex, "Nakama reward_kills 2xx with unparseable body for {UserId} (batch {BatchId})", userId, batchId);
            return KillRewardResult.WithOutcome(KillRewardOutcome.Granted);
        }
    }

    private static KillRewardResult Result(KillRewardOutcome outcome, RewardKillsResponse? response) =>
        new(outcome, response?.Granted ?? new Dictionary<string, long>(), response?.Balance,
            response?.CatalogVersion ?? 0, response?.Capped ?? Array.Empty<string>());

    private static int ParseErrorCode(string body)
    {
        try
        {
            var err = JsonSerializer.Deserialize(body, NakamaJsonContext.Default.RpcError);
            return err?.Code ?? -1;
        }
        catch (JsonException)
        {
            return -1;
        }
    }

    /// <summary>
    /// Call a Nakama RPC with server-to-server auth (runtime.http_key).
    /// </summary>
    private async Task<string> CallRpcAsync(string rpcId, string jsonPayload)
    {
        // Nakama RPC endpoint expects: {"payload": "<escaped-json-string>"}
        string wrappedPayload = JsonSerializer.Serialize(jsonPayload, NakamaJsonContext.Default.String);
        var content = new StringContent(wrappedPayload, Encoding.UTF8, "application/json");

        string url = $"{_baseUrl}/v2/rpc/{rpcId}?http_key={_httpKey}";
        var response = await _http.PostAsync(url, content);

        string body = await response.Content.ReadAsStringAsync();
        if (!response.IsSuccessStatusCode)
        {
            _logger.LogWarning("Nakama RPC {RpcId} failed: {Status} {Body}", rpcId, response.StatusCode, body);
        }

        return body;
    }

    public void Dispose() => _http.Dispose();
}

// ── RPC request DTOs ──

/// <summary>Outcome of a batched kill-reward call. See <see cref="NakamaClient.RewardKillsAsync"/>.</summary>
public enum KillRewardOutcome
{
    /// <summary>Nakama confirmed gold and score. Done.</summary>
    Granted,

    /// <summary>Gold committed, leaderboard write failed. Resend the SAME batch id; only the leaderboard is retried.</summary>
    Partial,

    /// <summary>Nakama answered with an error, which its contract defines as "nothing granted". Resend the same id.</summary>
    NotGranted,

    /// <summary>Rejected before any grant: kills exceeds Nakama's per-batch cap. Split into smaller batches with new ids.</summary>
    TooLarge,

    /// <summary>No answer arrived; the grant may or may not have committed. Resend the SAME batch id — the receipt dedupes.</summary>
    Unknown,
}

internal sealed class RpcEnvelope
{
    [JsonPropertyName("payload")] public string? Payload { get; set; }
}

internal sealed class CatalogGetRequest
{
    [JsonPropertyName("game_id")] public string GameId { get; set; } = "";
    [JsonPropertyName("if_hash"), JsonIgnore(Condition = JsonIgnoreCondition.WhenWritingNull)]
    public string? IfHash { get; set; }
}

/// <summary>Nakama's catalog_get reply; an unpublished or unchanged reply carries no catalog.</summary>
public sealed class CatalogGetResponse
{
    /// <summary>Published version, or zero before the first publish.</summary>
    [JsonPropertyName("version")] public long Version { get; set; }
    /// <summary>Stored catalog hash used for conditional polling.</summary>
    [JsonPropertyName("hash")] public string? Hash { get; set; }
    /// <summary>Whether this game has a published catalog.</summary>
    [JsonRequired, JsonPropertyName("published")] public bool Published { get; set; }
    /// <summary>True when the conditional hash matched and no document was returned.</summary>
    [JsonPropertyName("not_modified")] public bool NotModified { get; set; }
    /// <summary>Full server catalog, including loot tables.</summary>
    [JsonPropertyName("catalog")] public JsonElement Catalog { get; set; }
}

internal sealed class RpcError
{
    [JsonPropertyName("code")] public int? Code { get; set; }
    [JsonPropertyName("message")] public string? Message { get; set; }
}

internal sealed class RewardKillsResponse
{
    [JsonPropertyName("success")] public bool Success { get; set; }
    [JsonPropertyName("status")] public string? Status { get; set; }
    [JsonPropertyName("replayed")] public bool Replayed { get; set; }
    [JsonPropertyName("leaderboard_error")] public string? LeaderboardError { get; set; }
    [JsonPropertyName("granted")] public Dictionary<string, long>? Granted { get; set; }
    [JsonPropertyName("balance")] public long? Balance { get; set; }
    [JsonPropertyName("catalog_version")] public long CatalogVersion { get; set; }
    [JsonPropertyName("capped")] public string[]? Capped { get; set; }
}

internal sealed class RewardKillsRequest
{
    [JsonPropertyName("game_id")] public string GameId { get; set; } = "";
    [JsonPropertyName("user_id")] public string UserId { get; set; } = "";
    [JsonPropertyName("kills"), JsonIgnore(Condition = JsonIgnoreCondition.WhenWritingDefault)] public long Kills { get; set; }
    [JsonPropertyName("kills_by_type"), JsonIgnore(Condition = JsonIgnoreCondition.WhenWritingNull)]
    public IReadOnlyDictionary<string, long>? KillsByType { get; set; }
    [JsonPropertyName("catalog_version")] public long CatalogVersion { get; set; }
    [JsonPropertyName("map_id")] public string MapId { get; set; } = "";
    [JsonPropertyName("batch_id")] public string BatchId { get; set; } = "";
}

internal sealed class RewardKillRequest
{
    [JsonPropertyName("game_id")] public string GameId { get; set; } = "";
    [JsonPropertyName("user_id")] public string UserId { get; set; } = "";
    [JsonPropertyName("victim_id")] public string VictimId { get; set; } = "";
    [JsonPropertyName("map_id")] public string MapId { get; set; } = "";
}

internal sealed class SubmitKillRequest
{
    [JsonPropertyName("game_id")] public string GameId { get; set; } = "";
    [JsonPropertyName("user_id")] public string UserId { get; set; } = "";
}

/// <summary>AOT-safe JSON serialization context for Nakama RPC payloads.</summary>
[JsonSerializable(typeof(RewardKillRequest))]
[JsonSerializable(typeof(CatalogGetRequest))]
[JsonSerializable(typeof(CatalogGetResponse))]
[JsonSerializable(typeof(RewardKillsRequest))]
[JsonSerializable(typeof(SubmitKillRequest))]
[JsonSerializable(typeof(RpcEnvelope))]
[JsonSerializable(typeof(RpcError))]
[JsonSerializable(typeof(RewardKillsResponse))]
[JsonSerializable(typeof(string))]
internal sealed partial class NakamaJsonContext : JsonSerializerContext;
