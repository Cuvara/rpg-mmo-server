using System.Text;
using System.Text.Json;
using GameServer.Content;
using Microsoft.Extensions.Logging;

namespace GameServer.Nakama;

/// <summary>Startup read policy and the validation boundary for published Nakama catalogs.</summary>
public static class CatalogLoader
{
    /// <summary>Uses the seed before publication or on transport failure; invalid published content refuses boot.</summary>
    public static async Task<CatalogSnapshot> LoadBootAsync(CatalogSnapshot seed, NakamaClient? client,
        ILogger logger, CancellationToken ct = default)
    {
        if (client == null) return seed;
        CatalogGetResponse response;
        try
        {
            response = await client.CatalogGetAsync(ct: ct);
        }
        catch (HttpRequestException ex) when (IsNonRetryableClientError(ex))
        {
            throw new ContentLoadException($"catalog_get returned HTTP {(int)ex.StatusCode!.Value}; check Nakama configuration and NAKAMA_HTTP_KEY.", ex);
        }
        catch (Exception ex) when (ex is HttpRequestException ||
                                   (ex is OperationCanceledException && !ct.IsCancellationRequested))
        {
            logger.LogWarning("Nakama catalog unavailable at boot; using seed and retrying on the poll interval ({Reason})",
                ex is HttpRequestException http
                    ? http.StatusCode is { } status ? $"HTTP {(int)status}" : http.HttpRequestError.ToString()
                    : "timeout");
            return seed;
        }
        if (!response.Published)
        {
            if (response.Version != 0 || response.NotModified)
                throw new ContentLoadException("Invalid unpublished catalog_get response.");
            return seed;
        }
        return BuildPublished(response, seed);
    }

    internal static bool IsClientError(HttpRequestException ex) =>
        ex.StatusCode is { } status && (int)status >= 400 && (int)status < 500;

    internal static bool IsNonRetryableClientError(HttpRequestException ex) =>
        ex.StatusCode is System.Net.HttpStatusCode.BadRequest or
            System.Net.HttpStatusCode.Unauthorized or System.Net.HttpStatusCode.Forbidden;

    internal static CatalogSnapshot BuildPublished(CatalogGetResponse response, CatalogSnapshot seed)
    {
        if (!response.Published || response.NotModified || response.Catalog.ValueKind != JsonValueKind.Object)
            throw new ContentLoadException("Published catalog_get response must include a catalog object.");
        return CatalogSnapshotFactory.FromPublished(response.Version, response.Hash ?? "",
            Encoding.UTF8.GetBytes(response.Catalog.GetRawText()), seed);
    }
}
