namespace GameServer.Server;

/// <summary>
/// What the join handshake does with a client whose <c>JoinTokenRequest.sgl_id</c> names
/// different <c>Shared.GameLogic</c> sources from this server's (<c>GAMESERVER_SGL_MISMATCH</c>).
/// </summary>
public enum SglMismatchPolicy
{
    /// <summary>
    /// Refuse with <see cref="Net.WireProtocol.ReasonSglVersionMismatch"/>. The default: a
    /// client predicting with different deterministic logic mispredicts and rubber-bands,
    /// which reads to a player as a bad network rather than as a stale build.
    /// </summary>
    Refuse,

    /// <summary>
    /// Admit, log both ids at Warning and count it. For a rollout window in which client
    /// and server builds are known to differ in ways that do not touch prediction.
    /// </summary>
    Warn,
}

/// <summary>
/// The join-time comparison of the client's advertised SGL content id with this server's
/// <c>Shared.GameLogic.SglIdentity.Id</c>, and the strict parsers for its two knobs.
/// </summary>
/// <remarks>
/// <para>
/// Pure and allocation-free on the decision, so the table is testable without a socket and
/// the handshake reads as one switch over <see cref="Verdict"/>, like the protocol version
/// check it sits next to.
/// </para>
/// <para>
/// Legacy policy: an empty id means a client built before the field existed (proto3 elides
/// an empty string, and the legacy JSON encoding omits it). It is admitted and counted by
/// default, because refusing every such client on the day the field ships would lock out
/// every real player. <c>GAMESERVER_REQUIRE_SGL_ID=1</c> is the flip once
/// <c>gameserver_handshakes_sgl_unidentified_total</c> is flat at zero.
/// </para>
/// </remarks>
public static class SglIdCheck
{
    /// <summary>
    /// Longest client-supplied id written to a log line. A real id is 76 characters
    /// (<c>sgl1-sha256:</c> + 64 hex); the cap only bounds what an arbitrary peer can put
    /// into the log.
    /// </summary>
    public const int MaxLoggedIdLength = 128;

    /// <summary>Outcome of comparing a peer's SGL id with this server's.</summary>
    public enum Verdict
    {
        /// <summary>The ids are equal (ordinal). Admitted.</summary>
        Matched,

        /// <summary>The peer advertised no id and the server does not require one. Admitted and counted.</summary>
        AdmittedUnidentified,

        /// <summary>The ids differ and the policy is <see cref="SglMismatchPolicy.Warn"/>. Admitted, logged and counted.</summary>
        AdmittedMismatch,

        /// <summary>The peer advertised no id and <c>GAMESERVER_REQUIRE_SGL_ID=1</c>. Refused.</summary>
        RefusedUnidentified,

        /// <summary>The ids differ and the policy is <see cref="SglMismatchPolicy.Refuse"/>. Refused.</summary>
        RefusedMismatch,
    }

    /// <summary>
    /// Decide whether a peer advertising <paramref name="peerId"/> may join a server whose
    /// own id is <paramref name="serverId"/>.
    /// </summary>
    /// <remarks>
    /// The comparison is ordinal and exact: the id is a content hash, so any difference,
    /// including case, names different sources. <paramref name="requireSglId"/> governs only
    /// the empty case and <paramref name="policy"/> only the different case; a require flag
    /// never refuses a matching id and warn mode never admits an empty one under require.
    /// </remarks>
    public static Verdict Check(string? peerId, string serverId, bool requireSglId, SglMismatchPolicy policy)
    {
        if (string.IsNullOrEmpty(peerId))
            return requireSglId ? Verdict.RefusedUnidentified : Verdict.AdmittedUnidentified;
        if (string.Equals(peerId, serverId, StringComparison.Ordinal))
            return Verdict.Matched;
        return policy == SglMismatchPolicy.Warn ? Verdict.AdmittedMismatch : Verdict.RefusedMismatch;
    }

    /// <summary>
    /// The peer's id as it may appear in a log line: truncated to
    /// <see cref="MaxLoggedIdLength"/> characters, with every character outside printable
    /// ASCII replaced by <c>?</c> so an unauthenticated peer cannot forge log lines with
    /// CR/LF or other control characters. Only called on the mismatch paths.
    /// </summary>
    public static string ForLog(string peerId)
    {
        bool truncated = peerId.Length > MaxLoggedIdLength;
        int length = truncated ? MaxLoggedIdLength : peerId.Length;
        return string.Create(truncated ? length + 3 : length, (peerId, length, truncated), static (span, state) =>
        {
            for (int i = 0; i < state.length; i++)
            {
                char c = state.peerId[i];
                span[i] = c >= 0x20 && c <= 0x7E ? c : '?';
            }
            if (state.truncated)
            {
                span[state.length] = '.';
                span[state.length + 1] = '.';
                span[state.length + 2] = '.';
            }
        });
    }

    /// <summary>
    /// Parse <c>GAMESERVER_REQUIRE_SGL_ID</c>. Unset or empty means <c>false</c>; only
    /// <c>0</c> and <c>1</c> are accepted, anything else fails with <paramref name="error"/>.
    /// </summary>
    /// <remarks>
    /// Strict on purpose: <c>true</c>, <c>yes</c> or a typo silently read as "off" would
    /// leave an operator believing the fleet refuses unidentified clients when it does not.
    /// </remarks>
    public static bool TryParseRequire(string? raw, out bool require, out string? error)
    {
        require = false;
        error = null;
        string value = raw?.Trim() ?? "";
        switch (value)
        {
            case "":
            case "0":
                return true;
            case "1":
                require = true;
                return true;
            default:
                error = $"unknown {ServerEnv.RequireSglId} value \"{value}\" (want \"0\" or \"1\")";
                return false;
        }
    }

    /// <summary>
    /// Parse <c>GAMESERVER_SGL_MISMATCH</c>. Unset or empty means
    /// <see cref="SglMismatchPolicy.Refuse"/>; <c>refuse</c> and <c>warn</c> are accepted
    /// (case-insensitive), anything else fails with <paramref name="error"/>.
    /// </summary>
    public static bool TryParseMismatchPolicy(string? raw, out SglMismatchPolicy policy, out string? error)
    {
        policy = SglMismatchPolicy.Refuse;
        error = null;
        string value = raw?.Trim() ?? "";
        if (value.Length == 0 || value.Equals("refuse", StringComparison.OrdinalIgnoreCase))
            return true;
        if (value.Equals("warn", StringComparison.OrdinalIgnoreCase))
        {
            policy = SglMismatchPolicy.Warn;
            return true;
        }
        error = $"unknown {ServerEnv.SglMismatch} value \"{value}\" (want \"refuse\" or \"warn\")";
        return false;
    }
}
