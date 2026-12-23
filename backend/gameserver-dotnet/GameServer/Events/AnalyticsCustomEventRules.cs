using System.Collections.Frozen;
using GameServer.Analytics;
using Shared.GameLogic.EngineHooks;

namespace GameServer.Events;

/// <summary>
/// The custom-event allowlists the engine enforces (ADR 0004 section 3): the declared event
/// names and data keys, read once, checked against the engine patterns and limits, and frozen.
/// The analytics emitter builds one in its constructor (Program.cs builds the emitter before
/// <see cref="AnalyticsHookBinding.Install"/>, so this is the startup read of the same
/// declarations Install validates) and never reads the SGL lists again per event.
///
/// <para>In a customer build the SGL list bodies and <c>AnalyticsHooks.ValidateDeclarations</c>
/// are customer source, so the engine does not trust them: <see cref="Capture"/> checks every
/// entry with <see cref="AnalyticsCustomEventRules"/>. On any error both sets are empty, so
/// every custom event is refused (<c>not_allowed</c>) rather than exported under a list the
/// engine could not check.</para>
/// </summary>
public sealed class AnalyticsAllowlist
{
    private static readonly FrozenSet<string> Empty =
        FrozenSet.ToFrozenSet(Array.Empty<string>(), StringComparer.Ordinal);

    private readonly FrozenSet<string> _names;
    private readonly FrozenSet<string> _keys;

    private AnalyticsAllowlist(FrozenSet<string> names, FrozenSet<string> keys, IReadOnlyList<string> errors)
    {
        _names = names;
        _keys = keys;
        Errors = errors;
    }

    /// <summary>An allowlist with no name and no key: every custom event is refused.</summary>
    public static AnalyticsAllowlist None { get; } = new(Empty, Empty, Array.Empty<string>());

    /// <summary>The declaration errors found by <see cref="Capture"/>; empty when the lists were accepted.</summary>
    public IReadOnlyList<string> Errors { get; }

    /// <summary>The number of event names the engine enforces.</summary>
    public int EventNameCount => _names.Count;

    /// <summary>The number of data keys the engine enforces.</summary>
    public int DataKeyCount => _keys.Count;

    /// <summary>True when <paramref name="name"/> is a captured event name (ordinal). Allocation-free.</summary>
    /// <param name="name">The event name.</param>
    public bool IsAllowedName(string name) => _names.Contains(name);

    /// <summary>True when <paramref name="key"/> is a captured data key (ordinal). Allocation-free.</summary>
    /// <param name="key">The data key.</param>
    public bool IsAllowedKey(string key) => _keys.Contains(key);

    /// <summary>
    /// Copies the declared lists once and checks them in engine code: at most
    /// <see cref="AnalyticsHookBinding.MaxEventNames"/> names and
    /// <see cref="AnalyticsHookBinding.MaxDataKeys"/> keys, every name and key matching the
    /// engine pattern, no null and no duplicate. Returns the frozen sets, or empty sets and
    /// the errors when any check fails. Startup only (allocates); never throws.
    /// </summary>
    /// <param name="names">The declared event names; null is an error.</param>
    /// <param name="keys">The declared data keys; null is an error.</param>
    public static AnalyticsAllowlist Capture(IReadOnlyList<string>? names, IReadOnlyList<string>? keys)
    {
        var errors = new List<string>();
        string[] nameCopy = Copy(names, "AllowedEventNames", AnalyticsHookBinding.MaxEventNames, isKey: false, errors);
        string[] keyCopy = Copy(keys, "AllowedDataKeys", AnalyticsHookBinding.MaxDataKeys, isKey: true, errors);
        if (errors.Count != 0)
            return new AnalyticsAllowlist(Empty, Empty, errors.ToArray());
        return new AnalyticsAllowlist(
            FrozenSet.ToFrozenSet(nameCopy, StringComparer.Ordinal),
            FrozenSet.ToFrozenSet(keyCopy, StringComparer.Ordinal),
            Array.Empty<string>());
    }

    private static string[] Copy(IReadOnlyList<string>? list, string what, int max, bool isKey, List<string> errors)
    {
        if (list is null)
        {
            errors.Add($"{what} is null");
            return Array.Empty<string>();
        }

        var copy = new List<string>();
        try
        {
            // One enumeration, bounded: a list that claims a small Count but yields more
            // entries is still capped at max + 1.
            foreach (string entry in list)
            {
                copy.Add(entry);
                if (copy.Count > max) break;
            }
        }
        catch (Exception ex)
        {
            errors.Add($"{what} could not be read: {ex.GetType().Name}");
            return Array.Empty<string>();
        }

        if (copy.Count > max)
        {
            errors.Add($"{what} declares more than {max} entries (ADR 0004 section 3)");
            return Array.Empty<string>();
        }

        var seen = new HashSet<string>(StringComparer.Ordinal);
        for (int i = 0; i < copy.Count; i++)
        {
            string entry = copy[i];
            bool valid = isKey ? AnalyticsCustomEventRules.IsValidKey(entry) : AnalyticsCustomEventRules.IsValidName(entry);
            if (!valid)
            {
                errors.Add(isKey
                    ? $"{what}[{i}] does not match ^[a-z][a-z0-9_.]{{0,{AnalyticsHookBinding.MaxKeyLength - 1}}}$"
                    : $"{what}[{i}] does not match ^[a-z][a-z0-9_.]{{0,{AnalyticsHookBinding.MaxNameLength - 1}}}$");
                continue;
            }
            if (!seen.Add(entry))
                errors.Add($"{what}[{i}] is a duplicate");
        }
        return copy.ToArray();
    }
}

/// <summary>
/// The ADR 0004 section 3 custom-event limits, checked in engine code (hand-written character
/// loops, no <c>Regex</c>, no allocation) with the engine constants of
/// <see cref="AnalyticsHookBinding"/>. In a customer build the SGL
/// <c>AnalyticsHooks.Validate</c>, <c>IsValidName</c>, <c>IsValidKey</c> and
/// <c>IsValidToken</c> bodies are customer source, and <c>AnalyticsHooks.Sink</c> has a public
/// getter, so the emitter runs <see cref="Check"/> on every custom event after the SGL first
/// filter and before the event is queued.
/// </summary>
public static class AnalyticsCustomEventRules
{
    /// <summary>
    /// Upper bound of the characters <see cref="System.Text.Json.Utf8JsonWriter"/> writes for
    /// one finite double (the shortest round-trip form is at most 24, for example
    /// <c>-2.2250738585072014E-308</c>).
    /// </summary>
    public const int MaxNumberChars = 32;

    /// <summary>Upper bound of the characters of one 64-bit integer (<c>-9223372036854775808</c>).</summary>
    public const int MaxIntegerChars = 20;

    /// <summary>Bytes of one escaped UTF-16 code unit (<c>\uXXXX</c>), the most a JSON string character can take.</summary>
    private const int MaxEscapedCharBytes = 6;

    /// <summary>True when <paramref name="name"/> matches <c>^[a-z][a-z0-9_.]{0,31}$</c>. Allocation-free.</summary>
    /// <param name="name">The event name; may be null.</param>
    public static bool IsValidName(string? name) => IsIdentifier(name, AnalyticsHookBinding.MaxNameLength);

    /// <summary>True when <paramref name="key"/> matches <c>^[a-z][a-z0-9_.]{0,23}$</c>. Allocation-free.</summary>
    /// <param name="key">The data key; may be null.</param>
    public static bool IsValidKey(string? key) => IsIdentifier(key, AnalyticsHookBinding.MaxKeyLength);

    /// <summary>True when <paramref name="token"/> matches <c>^[a-z0-9_.:-]{1,32}$</c>. Allocation-free.</summary>
    /// <param name="token">The token value; may be null.</param>
    public static bool IsValidToken(string? token)
    {
        if (token is null || token.Length == 0 || token.Length > AnalyticsHookBinding.MaxTokenLength)
            return false;
        for (int i = 0; i < token.Length; i++)
        {
            if (!IsTokenChar(token[i])) return false;
        }
        return true;
    }

    /// <summary>
    /// Upper bound of the serialized <c>data</c> object, braces and commas included: every
    /// key and token character outside <c>[a-z0-9_.:-]</c> is counted as an escaped
    /// <c>\uXXXX</c>. Exact for keys and tokens that pass their patterns. Allocation-free.
    /// </summary>
    /// <param name="data">The event data; at most <see cref="AnalyticsHookBinding.MaxSlots"/> slots are read.</param>
    /// <returns>The bound in bytes; a slot of an unknown kind adds its key only.</returns>
    public static int DataBytesUpperBound(in CustomEventData data)
    {
        int count = Math.Min(AnalyticsHookBinding.Count(in data), AnalyticsHookBinding.MaxSlots);
        long bytes = 2; // { }
        for (int i = 0; i < count; i++)
        {
            if (i > 0) bytes += 1; // ,
            bytes += StringBytesUpperBound(AnalyticsHookBinding.GetKey(in data, i)) + 1; // "key":
            switch (AnalyticsHookBinding.GetKind(in data, i))
            {
                case CustomEventValueKind.Integer:
                    bytes += MaxIntegerChars;
                    break;
                case CustomEventValueKind.Number:
                    bytes += MaxNumberChars;
                    break;
                case CustomEventValueKind.Boolean:
                    bytes += 5;
                    break;
                case CustomEventValueKind.Token:
                    bytes += StringBytesUpperBound(AnalyticsHookBinding.GetToken(in data, i));
                    break;
                default:
                    // An unknown kind: Check refuses the event after the size checks.
                    break;
            }
        }
        return bytes > int.MaxValue ? int.MaxValue : (int)bytes;
    }

    /// <summary>
    /// Checks one custom event in engine code. The checks run in the SGL order and the first
    /// failure is returned: name pattern, name allowlist, slot count
    /// (<see cref="AnalyticsHookBinding.MaxSlots"/>, not overflowed), data size
    /// (<see cref="DataBytesUpperBound"/> against <see cref="AnalyticsHookBinding.MaxDataBytes"/>),
    /// whole event size (<paramref name="envelopeBytes"/> plus name plus data against
    /// <see cref="AnalyticsHookBinding.MaxEventBytes"/>), then per slot: key pattern, key
    /// allowlist, duplicate key, known value kind, finite number, token pattern.
    /// Allocation-free; never throws for a well-formed <paramref name="data"/>.
    /// </summary>
    /// <param name="name">The event name; may be null.</param>
    /// <param name="data">The event data.</param>
    /// <param name="allowlist">The allowlists captured at startup.</param>
    /// <param name="envelopeBytes">The real envelope bytes, framing included (<see cref="AnalyticsEmitter.EnvelopeReserveBytes"/>).</param>
    public static AnalyticsRejectReason Check(string? name, in CustomEventData data,
        AnalyticsAllowlist allowlist, int envelopeBytes)
    {
        if (!IsValidName(name))
            return AnalyticsRejectReason.NameInvalid;
        if (!allowlist.IsAllowedName(name!))
            return AnalyticsRejectReason.NameNotAllowed;

        int count = AnalyticsHookBinding.Count(in data);
        if (AnalyticsHookBinding.Overflowed(in data) || count < 0 || count > AnalyticsHookBinding.MaxSlots)
            return AnalyticsRejectReason.TooManyKeys;

        int dataBytes = DataBytesUpperBound(in data);
        if (dataBytes > AnalyticsHookBinding.MaxDataBytes)
            return AnalyticsRejectReason.DataTooLarge;
        if ((long)envelopeBytes + name!.Length + dataBytes > AnalyticsHookBinding.MaxEventBytes)
            return AnalyticsRejectReason.EventTooLarge;

        for (int i = 0; i < count; i++)
        {
            string? key = AnalyticsHookBinding.GetKey(in data, i);
            if (!IsValidKey(key))
                return AnalyticsRejectReason.KeyInvalid;
            if (!allowlist.IsAllowedKey(key!))
                return AnalyticsRejectReason.KeyNotAllowed;
            for (int j = 0; j < i; j++)
            {
                if (string.Equals(AnalyticsHookBinding.GetKey(in data, j), key, StringComparison.Ordinal))
                    return AnalyticsRejectReason.DuplicateKey;
            }

            switch (AnalyticsHookBinding.GetKind(in data, i))
            {
                case CustomEventValueKind.Integer:
                case CustomEventValueKind.Boolean:
                    break;
                case CustomEventValueKind.Number:
                    if (!double.IsFinite(AnalyticsHookBinding.GetNumber(in data, i)))
                        return AnalyticsRejectReason.NumberNotFinite;
                    break;
                case CustomEventValueKind.Token:
                    if (!IsValidToken(AnalyticsHookBinding.GetToken(in data, i)))
                        return AnalyticsRejectReason.TokenInvalid;
                    break;
                default:
                    // A kind the engine serializer does not know.
                    return AnalyticsRejectReason.TokenInvalid;
            }
        }

        return AnalyticsRejectReason.None;
    }

    private static bool IsIdentifier(string? value, int maxLength)
    {
        if (value is null || value.Length == 0 || value.Length > maxLength)
            return false;
        char first = value[0];
        if (first < 'a' || first > 'z')
            return false;
        for (int i = 1; i < value.Length; i++)
        {
            char c = value[i];
            bool ok = (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '.';
            if (!ok) return false;
        }
        return true;
    }

    private static bool IsTokenChar(char c) =>
        (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == ':' || c == '-';

    /// <summary>Quoted JSON string bytes, upper bound; a null string counts as <c>""</c>.</summary>
    private static long StringBytesUpperBound(string? value)
    {
        if (value is null) return 2;
        long bytes = 2;
        for (int i = 0; i < value.Length; i++)
        {
            bytes += IsTokenChar(value[i]) ? 1 : MaxEscapedCharBytes;
        }
        return bytes;
    }
}
