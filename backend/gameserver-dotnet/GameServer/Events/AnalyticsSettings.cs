using System.Globalization;

namespace GameServer.Events;

/// <summary>
/// Configuration of the analytics emitter (ADR 0004 sections 1 and 3), parsed from the
/// environment with the same rules as the Nakama twin, Go <c>analytics.ConfigFromEnv</c>
/// (<c>backend/nakama/analytics/config.go</c>), because one tenant environment feeds both.
///
/// <para><b>Rules.</b> <see cref="PlayerKeyEnv"/> unset or empty means disabled (valid);
/// present, it must be exactly 64 lowercase hex characters (32 bytes), not trimmed.
/// <see cref="StreamMaxLenEnv"/> is trimmed of white space; empty means
/// <see cref="DefaultStreamMaxLen"/>; otherwise it must be a base-10 integer (an optional
/// leading sign, as Go <c>strconv.ParseInt</c>) in [<see cref="MinStreamMaxLen"/>,
/// <see cref="MaxStreamMaxLen"/>]. An error text never contains the key value.</para>
/// </summary>
public sealed class AnalyticsSettings
{
    /// <summary>Environment variable of the per-tenant pseudonym key (64 lowercase hex characters).</summary>
    public const string PlayerKeyEnv = "ANALYTICS_PLAYER_KEY";

    /// <summary>Environment variable of the approximate <c>MAXLEN</c> of <c>events:analytics</c>.</summary>
    public const string StreamMaxLenEnv = "ANALYTICS_STREAM_MAXLEN";

    /// <summary>The <c>MAXLEN ~</c> when <see cref="StreamMaxLenEnv"/> is unset (Go <c>DefaultMaxLen</c>).</summary>
    public const int DefaultStreamMaxLen = 20000;

    /// <summary>Smallest accepted <see cref="StreamMaxLenEnv"/> (Go <c>MinMaxLen</c>).</summary>
    public const int MinStreamMaxLen = 1000;

    /// <summary>Largest accepted <see cref="StreamMaxLenEnv"/> (Go <c>MaxMaxLen</c>).</summary>
    public const int MaxStreamMaxLen = 1000000;

    /// <summary>Bound of each in-process analytics queue, drop-oldest (Go <c>QueueCapacity</c>).</summary>
    public const int QueueCapacity = 4096;

    /// <summary>Decoded key length in bytes.</summary>
    public const int PlayerKeyBytes = 32;

    /// <summary>A disabled configuration: no key, default <c>MAXLEN</c>.</summary>
    public static AnalyticsSettings Disabled { get; } = new(null, DefaultStreamMaxLen);

    private AnalyticsSettings(byte[]? playerKey, int streamMaxLen)
    {
        PlayerKey = playerKey;
        StreamMaxLen = streamMaxLen;
    }

    /// <summary>The 32-byte pseudonym key, or null when disabled. Never log it.</summary>
    public byte[]? PlayerKey { get; }

    /// <summary>True when a key is present; the emitter also needs Redis to publish.</summary>
    public bool Enabled => PlayerKey is not null;

    /// <summary>The approximate <c>MAXLEN</c> of <c>events:analytics</c>.</summary>
    public int StreamMaxLen { get; }

    /// <summary>Redacted text: never prints the key.</summary>
    public override string ToString() =>
        $"AnalyticsSettings{{PlayerKey:{(Enabled ? "[set]" : "[unset]")}, StreamMaxLen:{StreamMaxLen}}}";

    /// <summary>
    /// Parses the two environment values. Returns false with an error text (for the startup
    /// log; <c>Program.cs</c> exits 2) when a present value is invalid; the text names the
    /// variable and never contains the key value. An unset or empty key gives
    /// <see cref="Disabled"/> semantics with the parsed <c>MAXLEN</c>.
    /// </summary>
    /// <param name="playerKey">The <see cref="PlayerKeyEnv"/> value, or null.</param>
    /// <param name="streamMaxLen">The <see cref="StreamMaxLenEnv"/> value, or null.</param>
    /// <param name="settings">The parsed settings; <see cref="Disabled"/> on error.</param>
    /// <param name="error">Null on success, otherwise one line that names the variable.</param>
    public static bool TryParse(string? playerKey, string? streamMaxLen,
        out AnalyticsSettings settings, out string? error)
    {
        settings = Disabled;

        byte[]? key = null;
        if (!string.IsNullOrEmpty(playerKey))
        {
            if (!TryParseKey(playerKey, out key, out error))
                return false;
        }

        int maxLen = DefaultStreamMaxLen;
        string trimmed = (streamMaxLen ?? string.Empty).Trim();
        if (trimmed.Length != 0)
        {
            if (!long.TryParse(trimmed, NumberStyles.AllowLeadingSign, CultureInfo.InvariantCulture, out long n)
                || n < MinStreamMaxLen || n > MaxStreamMaxLen)
            {
                error = $"{StreamMaxLenEnv} must be an integer in [{MinStreamMaxLen}, {MaxStreamMaxLen}], " +
                        $"got \"{trimmed}\"";
                return false;
            }
            maxLen = (int)n;
        }

        settings = key is null && maxLen == DefaultStreamMaxLen ? Disabled : new AnalyticsSettings(key, maxLen);
        error = null;
        return true;
    }

    private static bool TryParseKey(string raw, out byte[]? key, out string? error)
    {
        key = null;
        if (raw.Length != 2 * PlayerKeyBytes)
        {
            error = $"{PlayerKeyEnv} must be exactly {2 * PlayerKeyBytes} lowercase hex characters, " +
                    $"got {raw.Length} characters";
            return false;
        }
        for (int i = 0; i < raw.Length; i++)
        {
            char c = raw[i];
            if ((c < '0' || c > '9') && (c < 'a' || c > 'f'))
            {
                error = $"{PlayerKeyEnv} must be exactly {2 * PlayerKeyBytes} lowercase hex characters, " +
                        $"found an invalid character at position {i}";
                return false;
            }
        }
        key = Convert.FromHexString(raw);
        error = null;
        return true;
    }
}
