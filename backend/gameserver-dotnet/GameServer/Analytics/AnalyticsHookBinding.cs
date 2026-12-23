using Shared.GameLogic.EngineHooks;

namespace GameServer.Analytics;

/// <summary>
/// The engine side of the SGL custom-event hook (ADR 0004 section 4,
/// <see cref="AnalyticsHooks"/>): installs the engine sink and the engine reject sink (which
/// counts the events <see cref="AnalyticsHooks.Emit"/> drops) once at startup and gives the
/// custom-event emitter allocation-free access to a <see cref="CustomEventData"/> payload.
///
/// <para>This class is the only engine code that reads <see cref="AnalyticsHooks"/> and
/// <see cref="CustomEventData"/>, so every member the engine depends on, and every member the
/// docs call frozen for customers (<see cref="AnalyticsHooks.Emit"/>, the
/// <c>CustomEventData.Add*</c> methods, the name, key and allowlist checks and the length
/// limits), is referenced here and is part of the class (a) contract baseline
/// (<c>docs/SGL-ENGINE-CONTRACT.md</c>). It is content-agnostic: it knows no event name or
/// data key; those come from the game's SGL allowlists. Startup wiring and the sink itself are
/// not here (task F2 wires them in <c>Program.cs</c>).</para>
///
/// <para><b>Engine-owned limits.</b> The ADR 0004 section 3 limits are constants of this
/// class (<see cref="MaxSlots"/>, <see cref="MaxEventNames"/>, <see cref="MaxDataKeys"/>,
/// <see cref="MaxNameLength"/>, <see cref="MaxKeyLength"/>, <see cref="MaxTokenLength"/>,
/// <see cref="MaxDataBytes"/>, <see cref="MaxEventBytes"/>), not reads of the SGL properties.
/// In a customer build <c>AnalyticsHooks.cs</c> is customer source, so the SGL values and the
/// SGL <see cref="AnalyticsHooks.Validate"/> body are not trusted: <see cref="Install"/>
/// compares every SGL limit property with the engine constant and refuses on any mismatch.
/// The SGL <see cref="AnalyticsHooks.Validate"/> stays a first filter only. The custom-event
/// emitter (task F2) must apply the limits again in engine code before <c>XADD</c>: the name,
/// key and token patterns and lengths, and the real serialized byte count of the data and of
/// the whole event against these constants. It must also pass <see cref="Install"/> an
/// envelope reserve sized from the real envelope (the <c>game_id</c> and the framing it
/// writes), because with the SGL default reserve of 320 bytes the event limit can never bind
/// (320 + 32 + 512 is below 1024).</para>
///
/// <para><b>Threading.</b> <see cref="Install"/> and <see cref="Uninstall"/> run on the
/// startup and shutdown path, never concurrently with the tick. The readers run on whatever
/// thread calls the sink and allocate nothing.</para>
/// </summary>
public static class AnalyticsHookBinding
{
    /// <summary>Most slots (data keys) in one <see cref="CustomEventData"/> (ADR 0004 section 3).</summary>
    public const int MaxSlots = 8;

    /// <summary>Most declared event names per game (ADR 0004 section 3).</summary>
    public const int MaxEventNames = 32;

    /// <summary>Most declared data keys per game (ADR 0004 section 3).</summary>
    public const int MaxDataKeys = 32;

    /// <summary>Longest event name, in characters (ADR 0004 section 3).</summary>
    public const int MaxNameLength = 32;

    /// <summary>Longest data key, in characters (ADR 0004 section 3).</summary>
    public const int MaxKeyLength = 24;

    /// <summary>Longest token value, in characters (ADR 0004 section 3).</summary>
    public const int MaxTokenLength = 32;

    /// <summary>Most serialized data bytes in one custom event (ADR 0004 section 3).</summary>
    public const int MaxDataBytes = 512;

    /// <summary>Most serialized bytes of one whole custom event (ADR 0004 section 3).</summary>
    public const int MaxEventBytes = 1024;

    /// <summary>The SGL default of the reserved envelope bytes. Not a limit.</summary>
    public static int DefaultEventEnvelopeBytes => AnalyticsHooks.DefaultEventEnvelopeBytes;

    /// <summary>
    /// The eight custom-event limits, as one set, so the engine constants and the values an SGL
    /// declares can be compared field by field.
    /// </summary>
    internal readonly struct LimitSet
    {
        public LimitSet(int maxSlots, int maxEventNames, int maxDataKeys, int maxNameLength,
            int maxKeyLength, int maxTokenLength, int maxDataBytes, int maxEventBytes)
        {
            MaxSlots = maxSlots;
            MaxEventNames = maxEventNames;
            MaxDataKeys = maxDataKeys;
            MaxNameLength = maxNameLength;
            MaxKeyLength = maxKeyLength;
            MaxTokenLength = maxTokenLength;
            MaxDataBytes = maxDataBytes;
            MaxEventBytes = maxEventBytes;
        }

        public int MaxSlots { get; init; }
        public int MaxEventNames { get; init; }
        public int MaxDataKeys { get; init; }
        public int MaxNameLength { get; init; }
        public int MaxKeyLength { get; init; }
        public int MaxTokenLength { get; init; }
        public int MaxDataBytes { get; init; }
        public int MaxEventBytes { get; init; }
    }

    /// <summary>The engine-owned ADR 0004 section 3 values.</summary>
    internal static LimitSet EngineLimits => new LimitSet(MaxSlots, MaxEventNames, MaxDataKeys,
        MaxNameLength, MaxKeyLength, MaxTokenLength, MaxDataBytes, MaxEventBytes);

    /// <summary>The values the SGL the binary is built against declares.</summary>
    internal static LimitSet ReadSglLimits() => new LimitSet(CustomEventData.MaxSlots,
        AnalyticsHooks.MaxEventNames, AnalyticsHooks.MaxDataKeys, AnalyticsHooks.MaxNameLength,
        AnalyticsHooks.MaxKeyLength, AnalyticsHooks.MaxTokenLength, AnalyticsHooks.MaxDataBytes,
        AnalyticsHooks.MaxEventBytes);

    /// <summary>
    /// Compares the SGL limit values with the engine constants and appends one error line per
    /// mismatch. Startup only (allocates on mismatch).
    /// </summary>
    /// <param name="sgl">The values the SGL declares.</param>
    /// <param name="errors">Receives one line per mismatch.</param>
    /// <returns>True when every value matches.</returns>
    internal static bool CompareLimits(in LimitSet sgl, List<string> errors)
    {
        int before = errors.Count;
        Compare("CustomEventData.MaxSlots", sgl.MaxSlots, MaxSlots, errors);
        Compare("AnalyticsHooks.MaxEventNames", sgl.MaxEventNames, MaxEventNames, errors);
        Compare("AnalyticsHooks.MaxDataKeys", sgl.MaxDataKeys, MaxDataKeys, errors);
        Compare("AnalyticsHooks.MaxNameLength", sgl.MaxNameLength, MaxNameLength, errors);
        Compare("AnalyticsHooks.MaxKeyLength", sgl.MaxKeyLength, MaxKeyLength, errors);
        Compare("AnalyticsHooks.MaxTokenLength", sgl.MaxTokenLength, MaxTokenLength, errors);
        Compare("AnalyticsHooks.MaxDataBytes", sgl.MaxDataBytes, MaxDataBytes, errors);
        Compare("AnalyticsHooks.MaxEventBytes", sgl.MaxEventBytes, MaxEventBytes, errors);
        return errors.Count == before;
    }

    private static void Compare(string member, int sglValue, int engineValue, List<string> errors)
    {
        if (sglValue != engineValue)
            errors.Add($"SGL {member} is {sglValue}, the engine limit is {engineValue} (ADR 0004 section 3)");
    }

    /// <summary>True when an engine sink is installed.</summary>
    public static bool IsInstalled => AnalyticsHooks.Sink != null;

    /// <summary>
    /// Checks once that every SGL limit property equals the engine constant (ADR 0004
    /// section 3), that the game's declared allowlists are valid and that the envelope reserve
    /// is in range. When all pass it sets the envelope reserve, then the reject sink, then the
    /// sink, so <see cref="AnalyticsHooks.Emit"/> never sees the sink before the envelope and
    /// never rejects an event uncounted once the sink is set. On any failure nothing is set,
    /// one error line per failure is appended after the existing entries of
    /// <paramref name="errors"/>, and no custom event leaves the process. May allocate
    /// (startup only).
    /// </summary>
    /// <param name="sink">The engine sink. Not null.</param>
    /// <param name="rejectSink">The engine reject sink (<see cref="AnalyticsHooks.RejectSink"/>),
    /// which counts <c>not_allowed</c> and <c>too_large</c> drops. Not null.</param>
    /// <param name="envelopeBytes">Bytes reserved for the event envelope and the
    /// <c>name</c>/<c>data</c> framing (<see cref="AnalyticsHooks.EventEnvelopeBytes"/>); at
    /// least 0 and below <see cref="MaxEventBytes"/>.</param>
    /// <param name="errors">Receives one line per error, for the startup log.</param>
    /// <param name="eventNameCount">The number of declared event names, for the startup log.</param>
    /// <param name="dataKeyCount">The number of declared data keys, for the startup log.</param>
    /// <returns>True when the sink is installed.</returns>
    /// <exception cref="ArgumentNullException"><paramref name="sink"/>,
    /// <paramref name="rejectSink"/> or <paramref name="errors"/> is null.</exception>
    public static bool Install(AnalyticsSink sink, AnalyticsRejectSink rejectSink, int envelopeBytes,
        List<string> errors, out int eventNameCount, out int dataKeyCount)
    {
        ArgumentNullException.ThrowIfNull(sink);
        ArgumentNullException.ThrowIfNull(rejectSink);
        ArgumentNullException.ThrowIfNull(errors);

        // One read each: the customer bodies must return a cached list, and the counts logged
        // are the counts validated.
        IReadOnlyList<string> names = AnalyticsHooks.AllowedEventNames;
        IReadOnlyList<string> keys = AnalyticsHooks.AllowedDataKeys;
        eventNameCount = names?.Count ?? 0;
        dataKeyCount = keys?.Count ?? 0;

        int before = errors.Count;
        CompareLimits(ReadSglLimits(), errors);
        AnalyticsHooks.ValidateDeclarations(errors);
        if (envelopeBytes < 0 || envelopeBytes >= MaxEventBytes)
        {
            errors.Add($"envelope bytes {envelopeBytes} must be at least 0 and below {MaxEventBytes}");
        }
        if (errors.Count != before)
            return false;

        AnalyticsHooks.EventEnvelopeBytes = envelopeBytes;
        AnalyticsHooks.RejectSink = rejectSink;
        AnalyticsHooks.Sink = sink;
        return true;
    }

    /// <summary>
    /// Clears the sink, so <see cref="AnalyticsHooks.Emit"/> returns
    /// <see cref="AnalyticsEmitResult.NoSink"/> again, then the reject sink, and restores the
    /// default envelope reserve.
    /// </summary>
    public static void Uninstall()
    {
        AnalyticsHooks.Sink = null;
        AnalyticsHooks.RejectSink = null;
        AnalyticsHooks.EventEnvelopeBytes = DefaultEventEnvelopeBytes;
    }

    /// <summary>
    /// The result a sink returns for an event that passed validation: <see cref="AnalyticsEmitResult.Rejected"/>
    /// when the entity is not a connected player, <see cref="AnalyticsEmitResult.RateLimited"/>
    /// when a session or process limit is reached, otherwise <see cref="AnalyticsEmitResult.Accepted"/>.
    /// </summary>
    /// <param name="isConnectedPlayer">The entity id names a connected player.</param>
    /// <param name="withinRateLimit">The session and process limits allow one more event.</param>
    public static AnalyticsEmitResult SinkResult(bool isConnectedPlayer, bool withinRateLimit)
    {
        if (!isConnectedPlayer)
            return AnalyticsEmitResult.Rejected;
        return withinRateLimit ? AnalyticsEmitResult.Accepted : AnalyticsEmitResult.RateLimited;
    }

    /// <summary>
    /// True when a reject reason is a size limit (drop counter <c>too_large</c>); every other
    /// reason other than <see cref="AnalyticsRejectReason.None"/> (including
    /// <see cref="AnalyticsRejectReason.EntityInvalid"/>) is <c>not_allowed</c>.
    /// </summary>
    /// <param name="reason">The reason from <see cref="Validate"/> or the reject sink.</param>
    public static bool IsSizeRejection(AnalyticsRejectReason reason) =>
        reason == AnalyticsRejectReason.DataTooLarge || reason == AnalyticsRejectReason.EventTooLarge;

    /// <summary>
    /// Runs the SGL <see cref="AnalyticsHooks.Validate"/> on one event. Allocation-free. In a
    /// customer build this body is customer source, so it is a first filter only: the emitter
    /// must check the limits again in engine code (see the class remarks).
    /// </summary>
    /// <param name="name">The event name.</param>
    /// <param name="data">The event data.</param>
    public static AnalyticsRejectReason Validate(string name, in CustomEventData data) =>
        AnalyticsHooks.Validate(name, in data);

    /// <summary>
    /// Forwards to <see cref="AnalyticsHooks.Emit"/>, the frozen customer entry point, so the
    /// engine can emit a custom event through the same path as game rules (and so the member
    /// is in the contract baseline). Allocation-free.
    /// </summary>
    /// <param name="entityId">The player entity id.</param>
    /// <param name="name">The event name.</param>
    /// <param name="data">The event data.</param>
    public static AnalyticsEmitResult Emit(string entityId, string name, in CustomEventData data) =>
        AnalyticsHooks.Emit(entityId, name, in data);

    /// <summary>Adds an integer slot (<see cref="CustomEventData.AddInteger"/>). Allocation-free.</summary>
    /// <param name="data">The event data.</param>
    /// <param name="key">The data key.</param>
    /// <param name="value">The value.</param>
    /// <returns>False when the slots are full.</returns>
    public static bool AddInteger(ref CustomEventData data, string key, long value) =>
        data.AddInteger(key, value);

    /// <summary>Adds a number slot (<see cref="CustomEventData.AddNumber"/>). Allocation-free.</summary>
    /// <param name="data">The event data.</param>
    /// <param name="key">The data key.</param>
    /// <param name="value">The value.</param>
    /// <returns>False when the slots are full.</returns>
    public static bool AddNumber(ref CustomEventData data, string key, double value) =>
        data.AddNumber(key, value);

    /// <summary>Adds a boolean slot (<see cref="CustomEventData.AddBoolean"/>). Allocation-free.</summary>
    /// <param name="data">The event data.</param>
    /// <param name="key">The data key.</param>
    /// <param name="value">The value.</param>
    /// <returns>False when the slots are full.</returns>
    public static bool AddBoolean(ref CustomEventData data, string key, bool value) =>
        data.AddBoolean(key, value);

    /// <summary>Adds a token slot (<see cref="CustomEventData.AddToken"/>). Allocation-free.</summary>
    /// <param name="data">The event data.</param>
    /// <param name="key">The data key.</param>
    /// <param name="token">The token value.</param>
    /// <returns>False when the slots are full.</returns>
    public static bool AddToken(ref CustomEventData data, string key, string token) =>
        data.AddToken(key, token);

    /// <summary>The SGL event name check (<see cref="AnalyticsHooks.IsValidName"/>). Customer source in a customer build.</summary>
    /// <param name="name">The event name; may be null.</param>
    public static bool IsValidName(string? name) => AnalyticsHooks.IsValidName(name);

    /// <summary>The SGL data key check (<see cref="AnalyticsHooks.IsValidKey"/>). Customer source in a customer build.</summary>
    /// <param name="key">The data key; may be null.</param>
    public static bool IsValidKey(string? key) => AnalyticsHooks.IsValidKey(key);

    /// <summary>True when the event name is declared (<see cref="AnalyticsHooks.IsAllowedName"/>).</summary>
    /// <param name="name">The event name.</param>
    public static bool IsAllowedName(string name) => AnalyticsHooks.IsAllowedName(name);

    /// <summary>True when the data key is declared (<see cref="AnalyticsHooks.IsAllowedKey"/>).</summary>
    /// <param name="key">The data key.</param>
    public static bool IsAllowedKey(string key) => AnalyticsHooks.IsAllowedKey(key);

    /// <summary>
    /// Upper bound of the serialized data object; the engine serializer never writes more.
    /// Allocation-free.
    /// </summary>
    /// <param name="data">The event data.</param>
    public static int DataBytesUpperBound(in CustomEventData data) =>
        AnalyticsHooks.DataBytesUpperBound(in data);

    /// <summary>True when a token value matches <c>^[a-z0-9_.:-]{1,32}$</c>. Allocation-free.</summary>
    /// <param name="token">The token value; may be null.</param>
    public static bool IsValidToken(string? token) => AnalyticsHooks.IsValidToken(token);

    /// <summary>The number of slots in use.</summary>
    /// <param name="data">The event data.</param>
    public static int Count(in CustomEventData data) => data.Count;

    /// <summary>True when the producer tried to add more than <see cref="MaxSlots"/> slots.</summary>
    /// <param name="data">The event data.</param>
    public static bool Overflowed(in CustomEventData data) => data.Overflowed;

    /// <summary>The key of a slot.</summary>
    /// <param name="data">The event data.</param>
    /// <param name="index">0 to <see cref="Count"/> - 1.</param>
    public static string GetKey(in CustomEventData data, int index) => data.GetKey(index);

    /// <summary>The value kind of a slot.</summary>
    /// <param name="data">The event data.</param>
    /// <param name="index">0 to <see cref="Count"/> - 1.</param>
    public static CustomEventValueKind GetKind(in CustomEventData data, int index) => data.GetKind(index);

    /// <summary>The integer value of a slot (<see cref="CustomEventValueKind.Integer"/>).</summary>
    /// <param name="data">The event data.</param>
    /// <param name="index">0 to <see cref="Count"/> - 1.</param>
    public static long GetInteger(in CustomEventData data, int index) => data.GetInteger(index);

    /// <summary>The number value of a slot (<see cref="CustomEventValueKind.Number"/>).</summary>
    /// <param name="data">The event data.</param>
    /// <param name="index">0 to <see cref="Count"/> - 1.</param>
    public static double GetNumber(in CustomEventData data, int index) => data.GetNumber(index);

    /// <summary>The boolean value of a slot (<see cref="CustomEventValueKind.Boolean"/>).</summary>
    /// <param name="data">The event data.</param>
    /// <param name="index">0 to <see cref="Count"/> - 1.</param>
    public static bool GetBoolean(in CustomEventData data, int index) => data.GetBoolean(index);

    /// <summary>The token value of a slot (<see cref="CustomEventValueKind.Token"/>).</summary>
    /// <param name="data">The event data.</param>
    /// <param name="index">0 to <see cref="Count"/> - 1.</param>
    public static string GetToken(in CustomEventData data, int index) => data.GetToken(index);
}
