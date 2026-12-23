using System.Buffers;
using System.Security.Cryptography;
using System.Text;

namespace GameServer.Events;

/// <summary>
/// The pseudonymous <c>player_id</c> of ADR 0004 section 3: lowercase hex of the first 16
/// bytes of HMAC-SHA256 with <c>ANALYTICS_PLAYER_KEY</c> over <c>player:</c> plus the Nakama
/// user id. Byte for byte the Go <c>analytics.PlayerID</c> (<c>backend/nakama/analytics/pseudonym.go</c>).
/// The value is a pseudonym, not anonymous data; the raw user id never leaves the process.
/// </summary>
public static class AnalyticsPseudonym
{
    /// <summary>The domain-separation prefix of the player pseudonym.</summary>
    public const string PlayerPrefix = "player:";

    /// <summary>Length of a <see cref="PlayerId"/> result in characters.</summary>
    public const int PlayerIdLength = 32;

    /// <summary>
    /// Lowercase hex of the first 16 bytes of HMAC-SHA256(<paramref name="key"/>, UTF-8 of
    /// <c>"player:" + userId</c>). Allocates only the result string (and a pooled buffer for a
    /// message above 256 UTF-8 bytes).
    /// </summary>
    /// <param name="key">The 32-byte tenant key.</param>
    /// <param name="userId">The Nakama user id.</param>
    public static string PlayerId(ReadOnlySpan<byte> key, string userId)
    {
        ArgumentNullException.ThrowIfNull(userId);
        int length = PlayerPrefix.Length + Encoding.UTF8.GetByteCount(userId);
        byte[]? rented = null;
        Span<byte> message = length <= 256
            ? stackalloc byte[256]
            : (rented = ArrayPool<byte>.Shared.Rent(length));
        try
        {
            int written = Encoding.UTF8.GetBytes(PlayerPrefix, message);
            written += Encoding.UTF8.GetBytes(userId, message[written..]);

            Span<byte> mac = stackalloc byte[HMACSHA256.HashSizeInBytes];
            HMACSHA256.HashData(key, message[..written], mac);
            return Convert.ToHexStringLower(mac[..16]);
        }
        finally
        {
            if (rented is not null) ArrayPool<byte>.Shared.Return(rented, clearArray: true);
        }
    }
}
