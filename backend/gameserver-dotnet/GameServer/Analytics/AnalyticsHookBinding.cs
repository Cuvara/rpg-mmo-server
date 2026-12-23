using Shared.GameLogic.EngineHooks;

namespace GameServer.Analytics;

/// <summary>
/// The engine side of the SGL custom-event hook (ADR 0004 section 4,
/// <see cref="AnalyticsHooks"/>): installs the engine sink and the engine reject sink (which
/// counts the events <see cref="AnalyticsHooks.Emit"/> drops) once at startup and gives the
/// custom-event emitter allocation-free access to a <see cref="CustomEventData"/> payload.
///
/// <para>This class is the only engine code that reads <see cref="AnalyticsHooks"/> and
/// <see cref="CustomEventData"/>, so every member the engine depends on is referenced here and
/// is part of the class (a) contract baseline (<c>docs/SGL-ENGINE-CONTRACT.md</c>). It is
/// content-agnostic: it knows no event name or data key; those come from the game's SGL
/// allowlists. Startup wiring and the sink itself are not here (task F2 wires them in
/// <c>Program.cs</c>).</para>
///
/// <para><b>Threading.</b> <see cref="Install"/> and <see cref="Uninstall"/> run on the
/// startup and shutdown path, never concurrently with the tick. The readers run on whatever
/// thread calls the sink and allocate nothing.</para>
/// </summary>
public static class AnalyticsHookBinding
{
    /// <summary>Most slots in one <see cref="CustomEventData"/> (ADR 0004 section 3).</summary>
    public static int MaxSlots => CustomEventData.MaxSlots;

    /// <summary>Most serialized data bytes in one custom event (ADR 0004 section 3).</summary>
    public static int MaxDataBytes => AnalyticsHooks.MaxDataBytes;

    /// <summary>Most serialized bytes of one whole custom event (ADR 0004 section 3).</summary>
    public static int MaxEventBytes => AnalyticsHooks.MaxEventBytes;

    /// <summary>The SGL default of the reserved envelope bytes.</summary>
    public static int DefaultEventEnvelopeBytes => AnalyticsHooks.DefaultEventEnvelopeBytes;

    /// <summary>Most declared event names per game (ADR 0004 section 3).</summary>
    public static int MaxEventNames => AnalyticsHooks.MaxEventNames;

    /// <summary>Most declared data keys per game (ADR 0004 section 3).</summary>
    public static int MaxDataKeys => AnalyticsHooks.MaxDataKeys;

    /// <summary>True when an engine sink is installed.</summary>
    public static bool IsInstalled => AnalyticsHooks.Sink != null;

    /// <summary>
    /// Checks the game's declared allowlists once and, when they are valid, sets the envelope
    /// reserve, then the reject sink, then the sink, so <see cref="AnalyticsHooks.Emit"/> never
    /// sees the sink before the envelope and never rejects an event uncounted once the sink is
    /// set. On failure nothing is set and no custom event leaves the process. May allocate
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

    /// <summary>Validates one event against the limits and allowlists. Allocation-free.</summary>
    /// <param name="name">The event name.</param>
    /// <param name="data">The event data.</param>
    public static AnalyticsRejectReason Validate(string name, in CustomEventData data) =>
        AnalyticsHooks.Validate(name, in data);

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
