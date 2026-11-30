using System.Net;
using System.Text;
using System.Text.Json;
using System.Text.Json.Serialization;
using System.Text.Json.Serialization.Metadata;
using Microsoft.Extensions.Logging;
using Shared.GameLogic.Content;

namespace GameServer.Nakama;

/// <summary>Unknown results must be retried using the original operation id.</summary>
public enum EconomyApplyOutcome { Applied, Replayed, Refused, Unknown }

public sealed record EconomyApplyResult(EconomyApplyOutcome Outcome, string? Reason,
    string? Resource, IReadOnlyDictionary<string, long> Balances);

public enum DeliveryAckOutcome { Acked, Refused, Unknown }

public sealed record DeliveryAckResult(DeliveryAckOutcome Outcome, string? Reason,
    bool Replayed = false);

/// <summary>Exact econ.Delivery storage shape; empty CharacterId targets any character of the user.</summary>
public sealed class EconomyDelivery
{
    public string DeliveryId { get; set; } = "";
    public string UserId { get; set; } = "";
    public string CharacterId { get; set; } = "";
    public List<ResourceEntry> Entries { get; set; } = new();
    public string Reason { get; set; } = "";
    public string Actor { get; set; } = "";
    public string Source { get; set; } = "";
    public long CatalogVersion { get; set; }
    public string State { get; set; } = "";
    public long CreatedAt { get; set; }
    public long AckedAt { get; set; }
    public string AppliedCharacterId { get; set; } = "";
}

public sealed record DeliveryListPendingResult(EconomyApplyOutcome Outcome, string? Reason,
    IReadOnlyList<EconomyDelivery> Deliveries, string Cursor);

public sealed partial class NakamaClient
{
    /// <summary>Applies an account changeset once. This method never replaces an operation id.</summary>
    public async Task<EconomyApplyResult> EconomyApplyAsync(string userId, string operationId,
        string reason, long catalogVersion, IReadOnlyList<ResourceEntry> entries,
        string? source = null, CancellationToken ct = default)
    {
        var request = new EconomyApplyRequest(GameId, userId, operationId, reason, catalogVersion, entries, source);
        var reply = await EconomyRpcAsync("economy_apply", request, EconomyJsonContext.Default.EconomyApplyRequest, ct);
        if (reply.Payload is { } payload)
        {
            try
            {
                var response = JsonSerializer.Deserialize(payload, EconomyJsonContext.Default.EconomyApplyResponse);
                if (response is { Success: true, Balances: not null } && response.OperationId == operationId)
                    return new(response.Replayed ? EconomyApplyOutcome.Replayed : EconomyApplyOutcome.Applied,
                        null, null, response.Balances);
            }
            catch (JsonException) { }
        }
        var refusal = ParseRefusal(reply, includeDeliveryErrors: false);
        return new(refusal.Reason is null ? EconomyApplyOutcome.Unknown : EconomyApplyOutcome.Refused,
            refusal.Reason, refusal.Resource, new Dictionary<string, long>());
    }

    /// <summary>Lists a page without conflating an unavailable store with an empty page.</summary>
    public async Task<DeliveryListPendingResult> DeliveryListPendingAsync(string userId, string characterId,
        int limit = 0, string? cursor = null, CancellationToken ct = default)
    {
        var request = new DeliveryListRequest(GameId, userId, characterId, limit, cursor);
        var reply = await EconomyRpcAsync("delivery_list_pending", request, EconomyJsonContext.Default.DeliveryListRequest, ct);
        if (reply.Payload is { } payload)
        {
            try
            {
                var response = JsonSerializer.Deserialize(payload, EconomyJsonContext.Default.DeliveryListResponse);
                if (response is not null)
                    return new(EconomyApplyOutcome.Applied, null, response.Deliveries ?? new(), response.Cursor ?? "");
            }
            catch (JsonException) { }
        }
        var refusal = ParseRefusal(reply, includeDeliveryErrors: true);
        return new(refusal.Reason is null ? EconomyApplyOutcome.Unknown : EconomyApplyOutcome.Refused,
            refusal.Reason, Array.Empty<EconomyDelivery>(), "");
    }

    /// <summary>Acks only after the caller has applied the delivery id as its character operation id.</summary>
    public async Task<DeliveryAckResult> DeliveryAckAsync(string userId, string deliveryId, string characterId,
        CancellationToken ct = default)
    {
        var request = new DeliveryAckRequest(GameId, userId, deliveryId, characterId);
        var reply = await EconomyRpcAsync("delivery_ack", request, EconomyJsonContext.Default.DeliveryAckRequest, ct);
        if (reply.Payload is { } payload)
        {
            try
            {
                var response = JsonSerializer.Deserialize(payload, EconomyJsonContext.Default.DeliveryAckResponse);
                if (response is { Success: true })
                    return new(DeliveryAckOutcome.Acked, null, response.Replayed);
            }
            catch (JsonException) { }
        }
        var refusal = ParseRefusal(reply, includeDeliveryErrors: true);
        return new(refusal.Reason is null ? DeliveryAckOutcome.Unknown : DeliveryAckOutcome.Refused, refusal.Reason);
    }

    private sealed record EconomyRpcReply(string? Payload = null, int? Code = null,
        string? Message = null, bool Transient = false);

    private async Task<EconomyRpcReply> EconomyRpcAsync<T>(string rpc, T request, JsonTypeInfo<T> type,
        CancellationToken ct)
    {
        try
        {
            string payload = JsonSerializer.Serialize(request, type);
            string wrapped = JsonSerializer.Serialize(payload, NakamaJsonContext.Default.String);
            using var content = new StringContent(wrapped, Encoding.UTF8, "application/json");
            using var response = await _http.PostAsync(
                $"{_baseUrl}/v2/rpc/{rpc}?http_key={Uri.EscapeDataString(_httpKey)}", content, ct);
            string body = await response.Content.ReadAsStringAsync(ct);
            if (response.IsSuccessStatusCode)
            {
                var envelope = JsonSerializer.Deserialize(body, NakamaJsonContext.Default.RpcEnvelope);
                return new(Payload: envelope?.Payload);
            }
            // A transient HTTP status wins over any error text supplied by a proxy.
            if (response.StatusCode is HttpStatusCode.RequestTimeout or HttpStatusCode.TooManyRequests ||
                (int)response.StatusCode >= 500)
                return new(Transient: true);
            var error = JsonSerializer.Deserialize(body, NakamaJsonContext.Default.RpcError);
            return new(Code: error?.Code, Message: error?.Message, Transient: error?.Code == 13);
        }
        catch (OperationCanceledException) when (ct.IsCancellationRequested) { throw; }
        catch (Exception ex) when (ex is HttpRequestException or OperationCanceledException or JsonException or IOException)
        {
            // Exception text can contain the authenticated URL; log only its type.
            _logger.LogWarning("Nakama {Rpc} response unavailable ({ErrorType}); retry using the same operation id",
                rpc, ex.GetType().Name);
            return new(Transient: true);
        }
    }

    private static (string? Reason, string? Resource) ParseRefusal(EconomyRpcReply reply, bool includeDeliveryErrors)
    {
        if (reply.Transient || string.IsNullOrWhiteSpace(reply.Message)) return default;
        if (reply.Code is not (9 or 3 or 11) && !(includeDeliveryErrors && reply.Code is 5 or 7)) return default;
        var parts = reply.Message.Split(':', 2, StringSplitOptions.TrimEntries);
        string reason = parts[0];
        if (reason.Length == 0) return default;
        // 3/11 must carry the documented machine-readable reason prefix.
        if (reply.Code is 3 or 11 && !reason.All(c => c is >= 'a' and <= 'z' or '_')) return default;
        return (reason, parts.Length == 2 && parts[1].Length > 0 ? parts[1] : null);
    }
}

internal sealed record EconomyApplyRequest(string GameId, string UserId, string OperationId,
    string Reason, long CatalogVersion, IReadOnlyList<ResourceEntry> Entries,
    [property: JsonIgnore(Condition = JsonIgnoreCondition.WhenWritingNull)] string? Source);

internal sealed class EconomyApplyResponse
{
    public bool Success { get; set; }
    public bool Replayed { get; set; }
    public string OperationId { get; set; } = "";
    public Dictionary<string, long>? Balances { get; set; }
}

internal sealed record DeliveryListRequest(string GameId, string UserId, string CharacterId, int Limit, string? Cursor);
internal sealed class DeliveryListResponse
{
    [JsonRequired] public List<EconomyDelivery>? Deliveries { get; set; }
    public string? Cursor { get; set; }
}
internal sealed record DeliveryAckRequest(string GameId, string UserId, string DeliveryId, string CharacterId);
internal sealed class DeliveryAckResponse
{
    public bool Success { get; set; }
    public bool Replayed { get; set; }
}

[JsonSourceGenerationOptions(PropertyNamingPolicy = JsonKnownNamingPolicy.SnakeCaseLower)]
[JsonSerializable(typeof(EconomyApplyRequest))]
[JsonSerializable(typeof(EconomyApplyResponse))]
[JsonSerializable(typeof(DeliveryListRequest))]
[JsonSerializable(typeof(DeliveryListResponse))]
[JsonSerializable(typeof(DeliveryAckRequest))]
[JsonSerializable(typeof(DeliveryAckResponse))]
internal sealed partial class EconomyJsonContext : JsonSerializerContext;
