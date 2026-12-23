using System;
using System.Collections.Generic;

// The test seam below (SetAllowlistsForTests / ResetAllowlistsForTests) is internal. The
// attribute names only the server test assembly; on the Unity client no such assembly
// exists, so it grants nothing there.
[assembly: System.Runtime.CompilerServices.InternalsVisibleTo("GameServer.Tests")]

namespace Shared.GameLogic.EngineHooks
{
    /// <summary>
    /// Outcome of one <see cref="AnalyticsHooks.Emit"/> call (ADR 0004 section 4).
    /// </summary>
    public enum AnalyticsEmitResult : byte
    {
        /// <summary>The engine sink took the event; it will be queued for export.</summary>
        Accepted = 0,

        /// <summary>
        /// No sink is set (the Unity client, tests, a server without analytics). Nothing
        /// leaves and nothing is counted.
        /// </summary>
        NoSink = 1,

        /// <summary>
        /// The event breaks a custom event limit or allowlist rule (ADR 0004 section 3), the
        /// entity id is null or empty, or the sink refused it (for example, the entity is not a
        /// connected player). The event is dropped.
        /// </summary>
        Rejected = 2,

        /// <summary>The sink dropped the event under a session or process rate limit.</summary>
        RateLimited = 3,
    }

    /// <summary>
    /// Why a custom event is not valid (<see cref="AnalyticsHooks.Validate"/>), or why
    /// <see cref="AnalyticsHooks.Emit"/> rejected it (<see cref="AnalyticsHooks.RejectSink"/>).
    /// <see cref="None"/> means valid. The engine maps reasons to drop counters:
    /// <see cref="DataTooLarge"/> and <see cref="EventTooLarge"/> are <c>too_large</c>; the
    /// others are <c>not_allowed</c>. New values are only ever appended, so the numeric value of
    /// an existing reason never changes.
    /// </summary>
    public enum AnalyticsRejectReason : byte
    {
        /// <summary>The event is valid.</summary>
        None = 0,

        /// <summary>The name is null or does not match <c>^[a-z][a-z0-9_.]{0,31}$</c>.</summary>
        NameInvalid,

        /// <summary>The name is valid but not in <see cref="AnalyticsHooks.AllowedEventNames"/>.</summary>
        NameNotAllowed,

        /// <summary>
        /// The data has more than <see cref="CustomEventData.MaxSlots"/> keys
        /// (<see cref="CustomEventData.Overflowed"/> is set).
        /// </summary>
        TooManyKeys,

        /// <summary>A key is null or does not match <c>^[a-z][a-z0-9_.]{0,23}$</c>.</summary>
        KeyInvalid,

        /// <summary>A key is valid but not in <see cref="AnalyticsHooks.AllowedDataKeys"/>.</summary>
        KeyNotAllowed,

        /// <summary>Two slots of the data have the same key.</summary>
        DuplicateKey,

        /// <summary>A number value is NaN or an infinity.</summary>
        NumberNotFinite,

        /// <summary>A token value is null or does not match <c>^[a-z0-9_.:-]{1,32}$</c>.</summary>
        TokenInvalid,

        /// <summary>
        /// <see cref="AnalyticsHooks.DataBytesUpperBound"/> of the data is above
        /// <see cref="AnalyticsHooks.MaxDataBytes"/>.
        /// </summary>
        DataTooLarge,

        /// <summary>
        /// <see cref="AnalyticsHooks.EventEnvelopeBytes"/> plus the name length plus the data
        /// bound is above <see cref="AnalyticsHooks.MaxEventBytes"/>.
        /// </summary>
        EventTooLarge,

        /// <summary>
        /// The entity id passed to <see cref="AnalyticsHooks.Emit"/> is null or empty.
        /// <see cref="AnalyticsHooks.Validate"/> never returns it; only <see cref="AnalyticsHooks.Emit"/>
        /// reports it, through <see cref="AnalyticsHooks.RejectSink"/>.
        /// </summary>
        EntityInvalid,
    }

    /// <summary>
    /// The kind of value in one <see cref="CustomEventData"/> slot (ADR 0004 section 3 value
    /// types). There are no arrays, no nested objects and no free text.
    /// </summary>
    public enum CustomEventValueKind : byte
    {
        /// <summary>A 64-bit signed integer.</summary>
        Integer = 0,

        /// <summary>A finite double.</summary>
        Number = 1,

        /// <summary>A boolean.</summary>
        Boolean = 2,

        /// <summary>A token string matching <c>^[a-z0-9_.:-]{1,32}$</c>.</summary>
        Token = 3,
    }

    /// <summary>
    /// The engine sink for custom events. The game server sets one at startup through
    /// <see cref="AnalyticsHooks.Sink"/>. It returns <see cref="AnalyticsEmitResult.Accepted"/>,
    /// <see cref="AnalyticsEmitResult.RateLimited"/> or <see cref="AnalyticsEmitResult.Rejected"/>
    /// (for example, when the entity is not a connected player). It must not keep a reference
    /// to <paramref name="data"/>: it copies what it needs before it returns.
    /// </summary>
    /// <param name="entityId">The player entity id (the Nakama user id); never null or empty.</param>
    /// <param name="name">The event name; valid and in the allowlist.</param>
    /// <param name="data">The event data; valid and inside the size limits.</param>
    public delegate AnalyticsEmitResult AnalyticsSink(string entityId, string name, in CustomEventData data);

    /// <summary>
    /// The engine reject sink for custom events. The game server sets one at startup through
    /// <see cref="AnalyticsHooks.RejectSink"/>, to count the events
    /// <see cref="AnalyticsHooks.Emit"/> rejects before they reach <see cref="AnalyticsSink"/>
    /// (drop counters <c>not_allowed</c> and <c>too_large</c>, ADR 0004 sections 3 and 4). It is
    /// called once per rejected event, on the thread that called <see cref="AnalyticsHooks.Emit"/>,
    /// and must not allocate, block or throw.
    /// </summary>
    /// <param name="entityId">The entity id as passed to <see cref="AnalyticsHooks.Emit"/>; may be
    /// null or empty (<see cref="AnalyticsRejectReason.EntityInvalid"/>).</param>
    /// <param name="name">The event name as passed to <see cref="AnalyticsHooks.Emit"/>; may be
    /// null or invalid. Do not export it: it has not passed validation.</param>
    /// <param name="reason">Why the event was rejected; never <see cref="AnalyticsRejectReason.None"/>.</param>
    public delegate void AnalyticsRejectSink(string? entityId, string? name, AnalyticsRejectReason reason);

    /// <summary>
    /// The data of one custom event: up to <see cref="MaxSlots"/> inline slots of key, kind and
    /// value, with no array and no allocation. Keys and tokens are stored as the string
    /// references the caller passes in. <c>default(CustomEventData)</c> is an empty, valid
    /// payload. Build it in a local variable and pass it to <see cref="AnalyticsHooks.Emit"/>
    /// with <c>in</c>. The Add methods do not validate keys or values;
    /// <see cref="AnalyticsHooks.Validate"/> does.
    /// </summary>
    public struct CustomEventData
    {
        /// <summary>
        /// Most keys in one event (ADR 0004 section 3). A contract value: a static property, not a
        /// <c>const</c>, so the engine reads the shipped value instead of inlining it.
        /// </summary>
        public static int MaxSlots => 8;

        private int _count;
        private bool _overflowed;

        private string? _key0, _key1, _key2, _key3, _key4, _key5, _key6, _key7;
        private string? _token0, _token1, _token2, _token3, _token4, _token5, _token6, _token7;
        private long _bits0, _bits1, _bits2, _bits3, _bits4, _bits5, _bits6, _bits7;
        private CustomEventValueKind _kind0, _kind1, _kind2, _kind3, _kind4, _kind5, _kind6, _kind7;

        /// <summary>The number of slots in use, 0 to <see cref="MaxSlots"/>.</summary>
        public readonly int Count => _count;

        /// <summary>
        /// True when an Add call was made with all <see cref="MaxSlots"/> slots in use. Such an
        /// event is <see cref="AnalyticsRejectReason.TooManyKeys"/>.
        /// </summary>
        public readonly bool Overflowed => _overflowed;

        /// <summary>Adds an integer value.</summary>
        /// <param name="key">The data key; an existing string reference.</param>
        /// <param name="value">The value.</param>
        /// <returns>False, and <see cref="Overflowed"/> set, when all slots are in use.</returns>
        public bool AddInteger(string key, long value) =>
            Add(key, CustomEventValueKind.Integer, value, null);

        /// <summary>
        /// Adds a number value. A NaN or an infinity is stored and later rejected by
        /// <see cref="AnalyticsHooks.Validate"/>.
        /// </summary>
        /// <param name="key">The data key; an existing string reference.</param>
        /// <param name="value">The value.</param>
        /// <returns>False, and <see cref="Overflowed"/> set, when all slots are in use.</returns>
        public bool AddNumber(string key, double value) =>
            Add(key, CustomEventValueKind.Number, BitConverter.DoubleToInt64Bits(value), null);

        /// <summary>Adds a boolean value.</summary>
        /// <param name="key">The data key; an existing string reference.</param>
        /// <param name="value">The value.</param>
        /// <returns>False, and <see cref="Overflowed"/> set, when all slots are in use.</returns>
        public bool AddBoolean(string key, bool value) =>
            Add(key, CustomEventValueKind.Boolean, value ? 1L : 0L, null);

        /// <summary>
        /// Adds a token value. The token is stored as the given reference, not copied.
        /// </summary>
        /// <param name="key">The data key; an existing string reference.</param>
        /// <param name="token">The token; an existing string reference.</param>
        /// <returns>False, and <see cref="Overflowed"/> set, when all slots are in use.</returns>
        public bool AddToken(string key, string token) =>
            Add(key, CustomEventValueKind.Token, 0L, token);

        /// <summary>The key of a slot.</summary>
        /// <param name="index">0 to <see cref="Count"/> - 1.</param>
        /// <exception cref="ArgumentOutOfRangeException">The index is outside the used slots.</exception>
        public readonly string GetKey(int index)
        {
            CheckIndex(index);
            return KeyAt(index)!;
        }

        /// <summary>The value kind of a slot.</summary>
        /// <param name="index">0 to <see cref="Count"/> - 1.</param>
        /// <exception cref="ArgumentOutOfRangeException">The index is outside the used slots.</exception>
        public readonly CustomEventValueKind GetKind(int index)
        {
            CheckIndex(index);
            return KindAt(index);
        }

        /// <summary>The integer value of a slot.</summary>
        /// <param name="index">0 to <see cref="Count"/> - 1.</param>
        /// <exception cref="ArgumentOutOfRangeException">The index is outside the used slots.</exception>
        /// <exception cref="InvalidOperationException">The slot is not an integer.</exception>
        public readonly long GetInteger(int index)
        {
            CheckKind(index, CustomEventValueKind.Integer);
            return BitsAt(index);
        }

        /// <summary>The number value of a slot.</summary>
        /// <param name="index">0 to <see cref="Count"/> - 1.</param>
        /// <exception cref="ArgumentOutOfRangeException">The index is outside the used slots.</exception>
        /// <exception cref="InvalidOperationException">The slot is not a number.</exception>
        public readonly double GetNumber(int index)
        {
            CheckKind(index, CustomEventValueKind.Number);
            return BitConverter.Int64BitsToDouble(BitsAt(index));
        }

        /// <summary>The boolean value of a slot.</summary>
        /// <param name="index">0 to <see cref="Count"/> - 1.</param>
        /// <exception cref="ArgumentOutOfRangeException">The index is outside the used slots.</exception>
        /// <exception cref="InvalidOperationException">The slot is not a boolean.</exception>
        public readonly bool GetBoolean(int index)
        {
            CheckKind(index, CustomEventValueKind.Boolean);
            return BitsAt(index) != 0L;
        }

        /// <summary>The token value of a slot.</summary>
        /// <param name="index">0 to <see cref="Count"/> - 1.</param>
        /// <exception cref="ArgumentOutOfRangeException">The index is outside the used slots.</exception>
        /// <exception cref="InvalidOperationException">The slot is not a token.</exception>
        public readonly string GetToken(int index)
        {
            CheckKind(index, CustomEventValueKind.Token);
            return TokenAt(index)!;
        }

        // Unchecked slot readers for AnalyticsHooks; the caller keeps index < Count.
        internal readonly string? KeyAt(int index)
        {
            switch (index)
            {
                case 0: return _key0;
                case 1: return _key1;
                case 2: return _key2;
                case 3: return _key3;
                case 4: return _key4;
                case 5: return _key5;
                case 6: return _key6;
                default: return _key7;
            }
        }

        internal readonly string? TokenAt(int index)
        {
            switch (index)
            {
                case 0: return _token0;
                case 1: return _token1;
                case 2: return _token2;
                case 3: return _token3;
                case 4: return _token4;
                case 5: return _token5;
                case 6: return _token6;
                default: return _token7;
            }
        }

        internal readonly long BitsAt(int index)
        {
            switch (index)
            {
                case 0: return _bits0;
                case 1: return _bits1;
                case 2: return _bits2;
                case 3: return _bits3;
                case 4: return _bits4;
                case 5: return _bits5;
                case 6: return _bits6;
                default: return _bits7;
            }
        }

        internal readonly CustomEventValueKind KindAt(int index)
        {
            switch (index)
            {
                case 0: return _kind0;
                case 1: return _kind1;
                case 2: return _kind2;
                case 3: return _kind3;
                case 4: return _kind4;
                case 5: return _kind5;
                case 6: return _kind6;
                default: return _kind7;
            }
        }

        private bool Add(string key, CustomEventValueKind kind, long bits, string? token)
        {
            if (_count >= MaxSlots)
            {
                _overflowed = true;
                return false;
            }

            switch (_count)
            {
                case 0: _key0 = key; _kind0 = kind; _bits0 = bits; _token0 = token; break;
                case 1: _key1 = key; _kind1 = kind; _bits1 = bits; _token1 = token; break;
                case 2: _key2 = key; _kind2 = kind; _bits2 = bits; _token2 = token; break;
                case 3: _key3 = key; _kind3 = kind; _bits3 = bits; _token3 = token; break;
                case 4: _key4 = key; _kind4 = kind; _bits4 = bits; _token4 = token; break;
                case 5: _key5 = key; _kind5 = kind; _bits5 = bits; _token5 = token; break;
                case 6: _key6 = key; _kind6 = kind; _bits6 = bits; _token6 = token; break;
                default: _key7 = key; _kind7 = kind; _bits7 = bits; _token7 = token; break;
            }

            _count++;
            return true;
        }

        private readonly void CheckIndex(int index)
        {
            if ((uint)index >= (uint)_count)
                ThrowIndexOutOfRange(index);
        }

        private readonly void CheckKind(int index, CustomEventValueKind expected)
        {
            CheckIndex(index);
            if (KindAt(index) != expected)
                ThrowKindMismatch(index, KindAt(index), expected);
        }

        // Throw helpers keep the getters small; the exception allocates only on misuse.
        private static void ThrowIndexOutOfRange(int index) =>
            throw new ArgumentOutOfRangeException(nameof(index), index, "The slot index is outside the used slots.");

        private static void ThrowKindMismatch(int index, CustomEventValueKind actual, CustomEventValueKind expected) =>
            throw new InvalidOperationException(
                "Slot " + index.ToString(System.Globalization.CultureInfo.InvariantCulture)
                + " holds " + actual.ToString() + ", not " + expected.ToString() + ".");
    }

    /// <summary>
    /// SGL custom-event hook (ADR 0004 sections 3 and 4). Customer game logic calls
    /// <see cref="Emit"/> from a rule when a game event is worth exporting; the engine sets
    /// <see cref="Sink"/> once at startup and forwards accepted events to the analytics stream.
    /// The signatures are frozen. Only the bodies of <see cref="AllowedEventNames"/> and
    /// <see cref="AllowedDataKeys"/> are customer-replaceable; every other body is engine-owned
    /// and must be kept as shipped, because it enforces the custom event limits.
    ///
    /// <para><b>No effect on simulation state.</b> <see cref="Emit"/> reads only state that is
    /// fixed after startup and changes nothing the simulation reads, so golden vectors do not
    /// change. On the Unity client and in tests <see cref="Sink"/> is null, so code the client
    /// replays for prediction produces no event. A rule must still not call <see cref="Emit"/>
    /// from a path that runs twice for one tick (prediction replay on the server side), or the
    /// event is exported twice.</para>
    ///
    /// <para><b>No personal data.</b> The limits lower the risk of personal data leaving
    /// through a custom event, but they cannot prove that a token is not a name. The customer
    /// must never put personal data in a custom event: no IP address, email address, device
    /// id, username or display name, chat or other free text, store transaction id, position
    /// data or raw Nakama user id (ADR 0004 section 3).</para>
    ///
    /// <para><b>Threads.</b> <see cref="Emit"/> and <see cref="Validate"/> read
    /// <see cref="Sink"/>, <see cref="RejectSink"/>, <see cref="EventEnvelopeBytes"/> and the
    /// allowlists, which the
    /// engine sets once at startup, before any rule runs. They are safe to call from any
    /// thread after that.</para>
    /// </summary>
    public static class AnalyticsHooks
    {
        /// <summary>Most event names in <see cref="AllowedEventNames"/>. A contract value.</summary>
        public static int MaxEventNames => 32;

        /// <summary>Most data keys in <see cref="AllowedDataKeys"/> per game. A contract value.</summary>
        public static int MaxDataKeys => 32;

        /// <summary>Longest event name, in characters. A contract value.</summary>
        public static int MaxNameLength => 32;

        /// <summary>Longest data key, in characters. A contract value.</summary>
        public static int MaxKeyLength => 24;

        /// <summary>Longest token value, in characters. A contract value.</summary>
        public static int MaxTokenLength => 32;

        /// <summary>Most bytes of the serialized <c>data</c> object. A contract value.</summary>
        public static int MaxDataBytes => 512;

        /// <summary>Most bytes of the whole serialized event. A contract value.</summary>
        public static int MaxEventBytes => 1024;

        /// <summary>The default of <see cref="EventEnvelopeBytes"/>.</summary>
        public static int DefaultEventEnvelopeBytes => 320;

        // Allowlist storage behind the default property bodies. Replaced only through the
        // internal test seam below; never written by the engine.
        private static string[] s_allowedEventNames = Array.Empty<string>();
        private static string[] s_allowedDataKeys = Array.Empty<string>();

        private static int s_eventEnvelopeBytes = DefaultEventEnvelopeBytes;

        /// <summary>
        /// Engine-set: the sink that receives valid custom events. The game server sets it once
        /// at startup. It is null on the Unity client and in tests, and then
        /// <see cref="Emit"/> returns <see cref="AnalyticsEmitResult.NoSink"/> and does nothing.
        /// </summary>
        public static AnalyticsSink? Sink { get; set; }

        /// <summary>
        /// Engine-set: the sink told about every event <see cref="Emit"/> rejects itself (a null
        /// or empty entity id, or a failed <see cref="Validate"/>), with the reason, so the
        /// engine can count drops. The game server sets it once at startup, next to
        /// <see cref="Sink"/>. It is null on the Unity client and in tests; then a rejected event
        /// is still <see cref="AnalyticsEmitResult.Rejected"/>, only uncounted. It is not called
        /// when <see cref="Sink"/> is null (nothing is counted then) nor when the event reaches
        /// <see cref="Sink"/>, whatever <see cref="Sink"/> returns. The signature and the body
        /// are engine-owned.
        /// </summary>
        public static AnalyticsRejectSink? RejectSink { get; set; }

        /// <summary>
        /// Customer hook value: the declared event names, at most <see cref="MaxEventNames"/>,
        /// each matching <c>^[a-z][a-z0-9_.]{0,31}$</c>, no duplicates. The engine reads it
        /// once at startup and checks it with <see cref="ValidateDeclarations"/>. The signature
        /// is frozen; the body is customer-replaceable and must return the same cached array
        /// on every call (a <c>static readonly</c> field), never a new one, because
        /// <see cref="Emit"/> reads it. The default body returns an empty list, so the default
        /// game exports no custom event.
        /// </summary>
        public static IReadOnlyList<string> AllowedEventNames => s_allowedEventNames;

        /// <summary>
        /// Customer hook value: the declared data keys of the game, at most
        /// <see cref="MaxDataKeys"/>, each matching <c>^[a-z][a-z0-9_.]{0,23}$</c>, no
        /// duplicates. The engine reads it once at startup and checks it with
        /// <see cref="ValidateDeclarations"/>. The signature is frozen; the body is
        /// customer-replaceable and must return the same cached array on every call. The
        /// default body returns an empty list.
        /// </summary>
        public static IReadOnlyList<string> AllowedDataKeys => s_allowedDataKeys;

        /// <summary>
        /// Engine-set: bytes the engine reserves for the event envelope and the
        /// <c>name</c>/<c>data</c> framing when <see cref="Validate"/> checks
        /// <see cref="MaxEventBytes"/> before serialization. The engine sets it once at startup
        /// (it knows its <c>game_id</c> length). Default
        /// <see cref="DefaultEventEnvelopeBytes"/>.
        /// </summary>
        /// <exception cref="ArgumentOutOfRangeException">The value is negative.</exception>
        public static int EventEnvelopeBytes
        {
            get => s_eventEnvelopeBytes;
            set
            {
                if (value < 0)
                    throw new ArgumentOutOfRangeException(nameof(value), value, "EventEnvelopeBytes must not be negative.");
                s_eventEnvelopeBytes = value;
            }
        }

        /// <summary>
        /// Hook: emits one custom event for a player. Allocation-free and without effect on
        /// simulation state. The signature is frozen; the body is engine-owned.
        /// The order is: no sink gives <see cref="AnalyticsEmitResult.NoSink"/> (validation is
        /// skipped and <see cref="RejectSink"/> is not called: nothing leaves, nothing is
        /// counted); a null or empty <paramref name="entityId"/> calls <see cref="RejectSink"/>
        /// with <see cref="AnalyticsRejectReason.EntityInvalid"/> and gives
        /// <see cref="AnalyticsEmitResult.Rejected"/>; a failed <see cref="Validate"/> calls
        /// <see cref="RejectSink"/> with its reason and gives
        /// <see cref="AnalyticsEmitResult.Rejected"/>; otherwise the sink's result.
        /// </summary>
        /// <param name="entityId">The player entity id (the Nakama user id). The logic never
        /// sees or sets the exported pseudonymous <c>player_id</c>.</param>
        /// <param name="name">The event name, from <see cref="AllowedEventNames"/>.</param>
        /// <param name="data">The event data. No personal data.</param>
        public static AnalyticsEmitResult Emit(string entityId, string name, in CustomEventData data)
        {
            // One read: the sink is set once at startup, and a local keeps the null check
            // and the call on the same instance.
            AnalyticsSink? sink = Sink;
            if (sink == null)
                return AnalyticsEmitResult.NoSink;

            if (string.IsNullOrEmpty(entityId))
            {
                RejectSink?.Invoke(entityId, name, AnalyticsRejectReason.EntityInvalid);
                return AnalyticsEmitResult.Rejected;
            }

            AnalyticsRejectReason reason = Validate(name, in data);
            if (reason != AnalyticsRejectReason.None)
            {
                RejectSink?.Invoke(entityId, name, reason);
                return AnalyticsEmitResult.Rejected;
            }

            return sink(entityId, name, in data);
        }

        /// <summary>
        /// Validates one custom event against the ADR 0004 section 3 limits and the declared
        /// allowlists. Allocation-free. The signature is frozen; the body is engine-owned.
        /// The checks run in this order and the first failure is returned: name pattern, name
        /// allowlist, slot count (<see cref="CustomEventData.Overflowed"/>), data size, whole
        /// event size, then per slot in order: key pattern, key allowlist, duplicate key,
        /// finite number, token pattern.
        /// </summary>
        /// <remarks>
        /// The size checks run before the per-slot checks. With valid keys and tokens the data
        /// bound is at most 497 bytes (8 slots of a 24-character key and a 32-character token),
        /// below <see cref="MaxDataBytes"/>, so the order matters only for invalid input: an
        /// oversized key or token is reported as <see cref="AnalyticsRejectReason.DataTooLarge"/>
        /// when it pushes the data over the limit, and the limit stays an enforced guard rather
        /// than a check no input can reach.
        /// </remarks>
        /// <param name="name">The event name.</param>
        /// <param name="data">The event data.</param>
        public static AnalyticsRejectReason Validate(string name, in CustomEventData data)
        {
            if (!IsValidName(name))
                return AnalyticsRejectReason.NameInvalid;
            if (!IsAllowedName(name))
                return AnalyticsRejectReason.NameNotAllowed;

            int count = data.Count;
            if (data.Overflowed || count > CustomEventData.MaxSlots)
                return AnalyticsRejectReason.TooManyKeys;

            int dataBytes = DataBytesUpperBound(in data);
            if (dataBytes > MaxDataBytes)
                return AnalyticsRejectReason.DataTooLarge;
            if ((long)EventEnvelopeBytes + name.Length + dataBytes > MaxEventBytes)
                return AnalyticsRejectReason.EventTooLarge;

            for (int i = 0; i < count; i++)
            {
                string? key = data.KeyAt(i);
                if (!IsValidKey(key))
                    return AnalyticsRejectReason.KeyInvalid;
                if (!IsAllowedKey(key!))
                    return AnalyticsRejectReason.KeyNotAllowed;
                for (int j = 0; j < i; j++)
                {
                    if (string.Equals(data.KeyAt(j), key, StringComparison.Ordinal))
                        return AnalyticsRejectReason.DuplicateKey;
                }

                switch (data.KindAt(i))
                {
                    case CustomEventValueKind.Number:
                        double number = BitConverter.Int64BitsToDouble(data.BitsAt(i));
                        if (double.IsNaN(number) || double.IsInfinity(number))
                            return AnalyticsRejectReason.NumberNotFinite;
                        break;
                    case CustomEventValueKind.Token:
                        if (!IsValidToken(data.TokenAt(i)))
                            return AnalyticsRejectReason.TokenInvalid;
                        break;
                }
            }

            return AnalyticsRejectReason.None;
        }

        /// <summary>
        /// True when <paramref name="name"/> matches <c>^[a-z][a-z0-9_.]{0,31}$</c>.
        /// Allocation-free.
        /// </summary>
        /// <param name="name">The event name; may be null.</param>
        public static bool IsValidName(string? name) => IsIdentifier(name, MaxNameLength);

        /// <summary>
        /// True when <paramref name="key"/> matches <c>^[a-z][a-z0-9_.]{0,23}$</c>.
        /// Allocation-free.
        /// </summary>
        /// <param name="key">The data key; may be null.</param>
        public static bool IsValidKey(string? key) => IsIdentifier(key, MaxKeyLength);

        /// <summary>
        /// True when <paramref name="token"/> matches <c>^[a-z0-9_.:-]{1,32}$</c>.
        /// Allocation-free.
        /// </summary>
        /// <param name="token">The token value; may be null.</param>
        public static bool IsValidToken(string? token)
        {
            if (token == null || token.Length == 0 || token.Length > MaxTokenLength)
                return false;
            for (int i = 0; i < token.Length; i++)
            {
                char c = token[i];
                bool ok = (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
                    || c == '_' || c == '.' || c == ':' || c == '-';
                if (!ok)
                    return false;
            }
            return true;
        }

        /// <summary>
        /// True when <paramref name="name"/> is in <see cref="AllowedEventNames"/> (ordinal).
        /// Allocation-free.
        /// </summary>
        /// <param name="name">The event name.</param>
        public static bool IsAllowedName(string name) => Contains(AllowedEventNames, name);

        /// <summary>
        /// True when <paramref name="key"/> is in <see cref="AllowedDataKeys"/> (ordinal).
        /// Allocation-free.
        /// </summary>
        /// <param name="key">The data key.</param>
        public static bool IsAllowedKey(string key) => Contains(AllowedDataKeys, key);

        /// <summary>
        /// Upper bound, in bytes, of the UTF-8 JSON object <c>{"k":v,...}</c> for
        /// <paramref name="data"/> without whitespace: 2 braces, one comma between slots, and
        /// per slot the key length + 3 (<c>"k":</c>) plus the value bytes, where an integer is
        /// its decimal digits including <c>-</c>, a number is 24 (the longest round-trip double
        /// text), a boolean is 4 or 5 and a token is its length + 2. Valid keys and tokens are
        /// ASCII and need no escaping. The engine's serializer must never write more than this
        /// bound. Allocation-free; a null key or token counts as length 0.
        /// </summary>
        /// <param name="data">The event data.</param>
        public static int DataBytesUpperBound(in CustomEventData data)
        {
            int count = data.Count;
            long bytes = 2 + (count > 0 ? count - 1 : 0);
            for (int i = 0; i < count; i++)
            {
                string? key = data.KeyAt(i);
                bytes += (key == null ? 0 : key.Length) + 3;
                switch (data.KindAt(i))
                {
                    case CustomEventValueKind.Integer:
                        bytes += IntegerTextLength(data.BitsAt(i));
                        break;
                    case CustomEventValueKind.Number:
                        bytes += 24;
                        break;
                    case CustomEventValueKind.Boolean:
                        bytes += data.BitsAt(i) != 0L ? 4 : 5;
                        break;
                    default:
                        string? token = data.TokenAt(i);
                        bytes += (token == null ? 0 : token.Length) + 2;
                        break;
                }
            }
            return bytes > int.MaxValue ? int.MaxValue : (int)bytes;
        }

        /// <summary>
        /// Startup check of the declared allowlists: at most <see cref="MaxEventNames"/> names
        /// and <see cref="MaxDataKeys"/> keys, every entry valid, no duplicates. The engine
        /// calls it once at startup and refuses to emit when it fails; it may allocate.
        /// </summary>
        /// <param name="errors">Receives one line per error.</param>
        /// <returns>True when no error was found.</returns>
        /// <exception cref="ArgumentNullException"><paramref name="errors"/> is null.</exception>
        public static bool ValidateDeclarations(List<string> errors)
        {
            if (errors == null)
                throw new ArgumentNullException(nameof(errors));

            int before = errors.Count;
            CheckDeclaredList(AllowedEventNames, "AllowedEventNames", MaxEventNames, isKey: false, errors);
            CheckDeclaredList(AllowedDataKeys, "AllowedDataKeys", MaxDataKeys, isKey: true, errors);
            return errors.Count == before;
        }

        /// <summary>
        /// Test seam: replaces the storage behind the default allowlist bodies. A null array
        /// counts as empty. Tests restore the previous lists (or call
        /// <see cref="ResetAllowlistsForTests"/>) when they finish.
        /// </summary>
        internal static void SetAllowlistsForTests(string[]? names, string[]? keys)
        {
            s_allowedEventNames = names ?? Array.Empty<string>();
            s_allowedDataKeys = keys ?? Array.Empty<string>();
        }

        /// <summary>Test seam: restores the default (empty) allowlists.</summary>
        internal static void ResetAllowlistsForTests() => SetAllowlistsForTests(null, null);

        private static bool IsIdentifier(string? value, int maxLength)
        {
            if (value == null || value.Length == 0 || value.Length > maxLength)
                return false;
            char first = value[0];
            if (first < 'a' || first > 'z')
                return false;
            for (int i = 1; i < value.Length; i++)
            {
                char c = value[i];
                bool ok = (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '.';
                if (!ok)
                    return false;
            }
            return true;
        }

        private static bool Contains(IReadOnlyList<string>? list, string? value)
        {
            if (list == null || value == null)
                return false;
            int count = list.Count;
            for (int i = 0; i < count; i++)
            {
                if (string.Equals(list[i], value, StringComparison.Ordinal))
                    return true;
            }
            return false;
        }

        private static int IntegerTextLength(long value)
        {
            int length = 1;
            ulong magnitude;
            if (value < 0)
            {
                length++;
                // -(value + 1) + 1 avoids overflow at long.MinValue.
                magnitude = (ulong)(-(value + 1)) + 1UL;
            }
            else
            {
                magnitude = (ulong)value;
            }
            while (magnitude >= 10UL)
            {
                magnitude /= 10UL;
                length++;
            }
            return length;
        }

        private static void CheckDeclaredList(
            IReadOnlyList<string>? list, string listName, int max, bool isKey, List<string> errors)
        {
            if (list == null)
            {
                errors.Add(listName + " is null.");
                return;
            }

            int count = list.Count;
            if (count > max)
            {
                errors.Add(listName + " has " + count.ToString(System.Globalization.CultureInfo.InvariantCulture)
                    + " entries; at most " + max.ToString(System.Globalization.CultureInfo.InvariantCulture) + " are allowed.");
            }

            for (int i = 0; i < count; i++)
            {
                string? entry = list[i];
                string at = listName + "[" + i.ToString(System.Globalization.CultureInfo.InvariantCulture) + "]";
                bool valid = isKey ? IsValidKey(entry) : IsValidName(entry);
                if (!valid)
                {
                    errors.Add(at + " '" + (entry ?? "<null>") + "' does not match "
                        + (isKey ? "^[a-z][a-z0-9_.]{0,23}$" : "^[a-z][a-z0-9_.]{0,31}$") + ".");
                    continue;
                }

                for (int j = 0; j < i; j++)
                {
                    if (string.Equals(list[j], entry, StringComparison.Ordinal))
                    {
                        errors.Add(at + " '" + entry + "' duplicates entry "
                            + j.ToString(System.Globalization.CultureInfo.InvariantCulture) + ".");
                        break;
                    }
                }
            }
        }
    }
}
