namespace GameServer.Content;

/// <summary>The engine contract version implemented by this game server.</summary>
public static class EngineContract
{
    /// <summary>Major and minor contract version, mirrored from tools/sgl-template/engine-contract-version.</summary>
    public const string Version = "0.3";

    /// <summary>
    /// Returns whether an SGL contract can be loaded by this engine. Compatibility
    /// permits the same major and a server minor at least as high as the SGL minor.
    /// </summary>
    public static bool IsCompatible(string? sglContract)
    {
        if (!TryParse(Version, out int serverMajor, out int serverMinor)
            || !TryParse(sglContract, out int sglMajor, out int sglMinor))
            return false;

        return serverMajor == sglMajor && serverMinor >= sglMinor;
    }

    private static bool TryParse(string? value, out int major, out int minor)
    {
        major = 0;
        minor = 0;
        if (value is null) return false;

        ReadOnlySpan<char> text = value.AsSpan();
        int separator = text.IndexOf('.');
        if (separator <= 0 || separator == text.Length - 1 || text[(separator + 1)..].IndexOf('.') >= 0)
            return false;

        return int.TryParse(text[..separator], System.Globalization.NumberStyles.None,
                System.Globalization.CultureInfo.InvariantCulture, out major)
            && int.TryParse(text[(separator + 1)..], System.Globalization.NumberStyles.None,
                System.Globalization.CultureInfo.InvariantCulture, out minor);
    }
}
