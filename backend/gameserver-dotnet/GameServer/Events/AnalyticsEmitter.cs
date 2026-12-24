using System.Buffers;
using System.Collections.Concurrent;
using System.Globalization;
using System.Text.Json;
using System.Threading.Channels;
using GameServer.Analytics;
using GameServer.Observability;
using Microsoft.Extensions.Logging;
using Shared.GameLogic.EngineHooks;

namespace GameServer.Events;

/// <summary>
/// Counters of one <see cref="AnalyticsEmitter"/>: events published and events dropped by
/// reason (ADR 0004 section 4). Read by <c>/status</c>.
/// </summary>
/// <param name="Published">Events the stream took (for the owned Redis stream: the <c>XADD</c> succeeded).</param>
/// <param name="RateSession">Dropped by the per-player token bucket.</param>
/// <param name="RateProcess">Dropped by the per-process bucket.</param>
/// <param name="NotAllowed">Dropped by an allowlist, value or connected-player rule.</param>
/// <param name="TooLarge">Dropped by a size limit.</param>
/// <param name="NoSink">Dropped because the emitter is disabled.</param>
/// <param name="QueueFull">Dropped by a full or closed queue (the emitter's or the stream's).</param>
/// <param name="PublishFailed">Dropped by the stream after its retry budget, or a serialization fault.</param>
public readonly record struct AnalyticsCounters(
    long Published,
    long RateSession,
    long RateProcess,
    long NotAllowed,
    long TooLarge,
    long NoSink,
    long QueueFull,
    long PublishFailed);

/// <summary>
/// The game server analytics emitter (ADR 0004 sections 1, 3 and 4): builds
/// <c>session_end</c>, <c>level</c> and <c>custom</c> events and appends them to the
/// <c>events:analytics</c> Redis stream (<see cref="EventStreams.Analytics"/>) through its own
/// <see cref="RedisEventStream"/> instance.
///
/// <para><b>Envelope.</b> Compact UTF-8 JSON, field order exactly as the Nakama twin
/// (<c>backend/nakama/analytics/envelope.go</c>): <c>schema</c>, <c>schema_version</c>,
/// <c>event_id</c> (lowercase UUID version 7), <c>type</c>, <c>occurred_at</c> (UTC,
/// <c>yyyy-MM-ddTHH:mm:ss.fffZ</c>), <c>game_id</c>, <c>player_id</c> (the
/// <see cref="AnalyticsPseudonym"/>), then the type fields: <c>session_end</c> has
/// <c>reason</c>, <c>duration_s</c>, <c>map_id</c>; <c>level</c> has <c>level</c> and
/// <c>previous_level</c> (omitted when unknown); <c>custom</c> has <c>name</c> and
/// <c>data</c>. No raw user id, entity id, position, IP address or server id is written.</para>
///
/// <para><b>Stays.</b> A stay opens at the first join (<see cref="PlayerConnected"/>), stays
/// open while the player is held after a disconnect (<see cref="PlayerDisconnected"/>), and
/// ends at the final release (<see cref="EndSession"/>), which emits exactly one
/// <c>session_end</c>. A reconnect inside the hold reuses the stay and keeps its start, so
/// <c>duration_s</c> counts from the first join.</para>
///
/// <para><b>Limits.</b> The per-player token bucket (1 event per second sustained, burst 10)
/// applies to <c>custom</c> and <c>level</c> events of a player with an open stay. The
/// per-process bucket (100 events per second, burst 100) applies to every type:
/// <c>custom</c>, <c>level</c> and <c>session_end</c>, except the <c>session_end</c> events of
/// <see cref="EndAllSessions"/> at shutdown (bounded by the player count; the queue bound
/// stays). A <c>custom</c> event is checked twice before it is queued: first by the SGL
/// <see cref="AnalyticsHookBinding.Validate"/> (a first filter only: in a customer build its
/// body is customer source, and <see cref="AnalyticsHooks.Sink"/> has a public getter, so a
/// caller can bypass <see cref="AnalyticsHooks.Emit"/>), then by the engine-owned
/// <see cref="AnalyticsCustomEventRules.Check"/> against the <see cref="AnalyticsAllowlist"/>
/// this emitter captured once in its constructor and the real envelope size. It must also name
/// a connected player. The drain measures the serialized <c>data</c> object and the whole event
/// again (<see cref="AnalyticsHookBinding.MaxDataBytes"/>,
/// <see cref="AnalyticsHookBinding.MaxEventBytes"/>). Every drop is counted by
/// <see cref="AnalyticsDropReason"/>, here and in <see cref="GameMetrics"/>.</para>
///
/// <para><b>Threading.</b> Nothing blocks the caller: the caller thread validates, takes the
/// buckets (a short lock on the stay and one process lock) and makes one
/// <see cref="ChannelWriter{T}.TryWrite"/> into a bounded queue
/// (<see cref="AnalyticsSettings.QueueCapacity"/>, drop-oldest, counted as
/// <c>queue_full</c>). <see cref="OnCustomEvent"/> and all its rejection paths allocate
/// nothing. A background task serializes with a reused <see cref="Utf8JsonWriter"/> (no
/// reflection, NativeAOT safe) and publishes. No public member throws into its caller.</para>
///
/// <para><b>Disabled.</b> Without a key or without a stream the emitter is disabled: every
/// offered event is counted as <c>no_sink</c> and no task runs.</para>
/// </summary>
public sealed class AnalyticsEmitter : IAsyncDisposable
{
    /// <summary>The SGL first filter of a custom event (the signature of <see cref="AnalyticsHookBinding.Validate"/>).</summary>
    internal delegate AnalyticsRejectReason CustomEventFilter(string name, in CustomEventData data);

    /// <summary>The <c>schema</c> field value.</summary>
    public const string SchemaName = "cuvara.analytics-event";

    /// <summary>The <c>schema_version</c> field value.</summary>
    public const int SchemaVersion = 1;

    /// <summary>The <c>type</c> of a session end event.</summary>
    public const string TypeSessionEnd = "session_end";

    /// <summary>The <c>type</c> of a level event.</summary>
    public const string TypeLevel = "level";

    /// <summary>The <c>type</c> of a custom event.</summary>
    public const string TypeCustom = "custom";

    /// <summary>Sustained per-player rate, events per second.</summary>
    public const double SessionRatePerSecond = 1;

    /// <summary>Per-player burst.</summary>
    public const double SessionBurst = 10;

    /// <summary>Sustained per-process rate, events per second, across all types.</summary>
    public const double ProcessRatePerSecond = 100;

    /// <summary>Per-process burst.</summary>
    public const double ProcessBurst = 100;

    /// <summary>Bounded wait of <see cref="DisposeAsync"/> for the queue to drain.</summary>
    public static readonly TimeSpan DrainTimeout = TimeSpan.FromSeconds(2);

    private static readonly JsonEncodedText PropSchema = JsonEncodedText.Encode("schema");
    private static readonly JsonEncodedText PropSchemaVersion = JsonEncodedText.Encode("schema_version");
    private static readonly JsonEncodedText PropEventId = JsonEncodedText.Encode("event_id");
    private static readonly JsonEncodedText PropType = JsonEncodedText.Encode("type");
    private static readonly JsonEncodedText PropOccurredAt = JsonEncodedText.Encode("occurred_at");
    private static readonly JsonEncodedText PropGameId = JsonEncodedText.Encode("game_id");
    private static readonly JsonEncodedText PropPlayerId = JsonEncodedText.Encode("player_id");
    private static readonly JsonEncodedText PropReason = JsonEncodedText.Encode("reason");
    private static readonly JsonEncodedText PropDuration = JsonEncodedText.Encode("duration_s");
    private static readonly JsonEncodedText PropMapId = JsonEncodedText.Encode("map_id");
    private static readonly JsonEncodedText PropLevel = JsonEncodedText.Encode("level");
    private static readonly JsonEncodedText PropPreviousLevel = JsonEncodedText.Encode("previous_level");
    private static readonly JsonEncodedText PropName = JsonEncodedText.Encode("name");
    private static readonly JsonEncodedText PropData = JsonEncodedText.Encode("data");
    private static readonly JsonEncodedText ValueSchema = JsonEncodedText.Encode(SchemaName);

    private const string OccurredAtFormat = "yyyy-MM-dd'T'HH:mm:ss.fff'Z'";

    private static readonly Action<ILogger, string, long, Exception?> LogDropWarning =
        LoggerMessage.Define<string, long>(LogLevel.Warning, new EventId(1, "AnalyticsDropped"),
            "Analytics events dropped: reason {Reason}, {Dropped} so far");

    private static readonly Action<ILogger, string, long, Exception?> LogDropDebug =
        LoggerMessage.Define<string, long>(LogLevel.Debug, new EventId(1, "AnalyticsDropped"),
            "Analytics events dropped: reason {Reason}, {Dropped} so far");

    private enum EventKind : byte
    {
        SessionEnd,
        Level,
        Custom,
    }

    /// <summary>One queued event. Copied by value into the channel: no allocation.</summary>
    private readonly struct Pending
    {
        public readonly EventKind Kind;
        public readonly string PlayerId;
        public readonly DateTimeOffset OccurredAt;
        public readonly string? MapId;
        public readonly SessionEndReason Reason;
        public readonly long DurationSeconds;
        public readonly int Level;
        public readonly int PreviousLevel;
        public readonly bool HasPreviousLevel;
        public readonly string? Name;
        public readonly CustomEventData Data;

        public Pending(EventKind kind, string playerId, DateTimeOffset occurredAt, string? mapId,
            SessionEndReason reason, long durationSeconds, int level, int previousLevel,
            bool hasPreviousLevel, string? name, in CustomEventData data)
        {
            Kind = kind;
            PlayerId = playerId;
            OccurredAt = occurredAt;
            MapId = mapId;
            Reason = reason;
            DurationSeconds = durationSeconds;
            Level = level;
            PreviousLevel = previousLevel;
            HasPreviousLevel = hasPreviousLevel;
            Name = name;
            Data = data;
        }
    }

    /// <summary>One open stay of a player on this server. The bucket fields are guarded by <c>lock(this)</c>.</summary>
    private sealed class Stay
    {
        public readonly string PlayerId;
        public readonly string MapId;
        public readonly long StartTimestamp;
        public volatile bool Connected;
        public double Tokens;
        public long LastRefill;

        public Stay(string playerId, string mapId, long startTimestamp)
        {
            PlayerId = playerId;
            MapId = mapId;
            StartTimestamp = startTimestamp;
            Connected = true;
            Tokens = SessionBurst;
            LastRefill = startTimestamp;
        }
    }

    private readonly IEventStream? _stream;
    private readonly IAsyncDisposable? _ownedStream;
    private readonly bool _countOnHandOff;
    private readonly byte[]? _key;
    private readonly ILogger _logger;
    private readonly GameMetrics? _metrics;
    private readonly TimeProvider _time;
    private readonly long _frequency;

    private readonly ConcurrentDictionary<string, Stay> _stays = new(StringComparer.Ordinal);
    private readonly object _staysGate = new();

    private readonly object _processGate = new();
    private double _processTokens;
    private long _processLast;

    private readonly Channel<Pending>? _queue;
    private readonly Task? _drain;
    private readonly ArrayBufferWriter<byte> _buffer = new(AnalyticsHookBinding.MaxEventBytes * 2);
    private readonly Utf8JsonWriter _writer;

    private readonly AnalyticsAllowlist _allowlist;
    private readonly int _envelopeBytes;

    private readonly long[] _drops = new long[AnalyticsDropReasons.Count];
    private long _published;
    private int _disposed;

    /// <summary>
    /// Creates an emitter over <paramref name="stream"/> (tests, and the disabled default when
    /// <paramref name="stream"/> is null). The emitter does not own the stream. With this
    /// constructor an event counts as published when <see cref="IEventStream.PublishAsync"/>
    /// returns.
    /// </summary>
    /// <param name="stream">The stream that receives the events; null disables the emitter.</param>
    /// <param name="settings">The parsed settings; a disabled setting disables the emitter.</param>
    /// <param name="gameId">The server game (<c>GAMESERVER_GAME_ID</c>); null means the default game.</param>
    /// <param name="logger">Logger for drop lines. It never receives a key or a payload.</param>
    /// <param name="metrics">Game metrics for the analytics counters, or null.</param>
    /// <param name="time">Clock for buckets, durations and <c>occurred_at</c>; null means the system clock.</param>
    public AnalyticsEmitter(IEventStream? stream, AnalyticsSettings settings, string? gameId,
        ILogger logger, GameMetrics? metrics = null, TimeProvider? time = null)
        : this(stream, ownedStream: null, countOnHandOff: true, settings, gameId, logger, metrics, time)
    {
    }

    private AnalyticsEmitter(IEventStream? stream, IAsyncDisposable? ownedStream, bool countOnHandOff,
        AnalyticsSettings settings, string? gameId, ILogger logger, GameMetrics? metrics,
        TimeProvider? time)
    {
        ArgumentNullException.ThrowIfNull(settings);
        ArgumentNullException.ThrowIfNull(logger);

        _logger = logger;
        _metrics = metrics;
        _time = time ?? TimeProvider.System;
        _frequency = _time.TimestampFrequency;
        _ownedStream = ownedStream;
        _countOnHandOff = countOnHandOff;
        GameId = global::GameServer.Games.GameId.GameOrDefault(gameId);
        _writer = new Utf8JsonWriter(_buffer);
        // The one read of the declared lists (Program.cs builds the emitter before
        // AnalyticsHookBinding.Install, which validates the same static declarations); the
        // engine checks and freezes them here and never reads the SGL lists per event.
        _allowlist = AnalyticsAllowlist.Capture(AnalyticsHooks.AllowedEventNames, AnalyticsHooks.AllowedDataKeys);
        _envelopeBytes = EnvelopeReserveBytes(gameId);
        CustomSink = OnCustomEvent;
        CustomRejectSink = OnCustomEventRejected;

        _processTokens = ProcessBurst;
        _processLast = _time.GetTimestamp();

        if (stream is not null && settings.Enabled)
        {
            _stream = stream;
            _key = settings.PlayerKey;
            _queue = Channel.CreateBounded<Pending>(
                new BoundedChannelOptions(AnalyticsSettings.QueueCapacity)
                {
                    SingleReader = true,
                    FullMode = BoundedChannelFullMode.DropOldest,
                },
                OnQueueItemDropped);
            _drain = Task.Run(DrainAsync);
        }
    }

    /// <summary>
    /// Creates the production emitter. Only when <paramref name="settings"/> is enabled and
    /// <paramref name="redisAddr"/> is set, it connects a second <see cref="RedisEventStream"/>
    /// (its own multiplexer, <c>MAXLEN ~</c> <see cref="AnalyticsSettings.StreamMaxLen"/>,
    /// queue <see cref="AnalyticsSettings.QueueCapacity"/> drop-oldest) whose drops count as
    /// <c>queue_full</c> and failures as <c>publish_failed</c>; the emitter owns and disposes
    /// it. Otherwise, or when the connection cannot be built, it returns a disabled emitter.
    /// Never throws.
    /// </summary>
    /// <param name="settings">The parsed settings.</param>
    /// <param name="redisAddr">Redis host:port (<c>REDIS_ADDR</c>), or null.</param>
    /// <param name="redisPassword">Redis AUTH password, or null.</param>
    /// <param name="gameId">The server game, or null for the default game.</param>
    /// <param name="loggerFactory">Logger factory.</param>
    /// <param name="metrics">Game metrics, or null.</param>
    public static Task<AnalyticsEmitter> CreateAsync(AnalyticsSettings settings, string? redisAddr,
        string? redisPassword, string? gameId, ILoggerFactory loggerFactory, GameMetrics? metrics)
    {
        ArgumentNullException.ThrowIfNull(settings);
        ArgumentNullException.ThrowIfNull(loggerFactory);
        ILogger logger = loggerFactory.CreateLogger<AnalyticsEmitter>();
        if (!settings.Enabled || string.IsNullOrWhiteSpace(redisAddr))
        {
            return Task.FromResult(new AnalyticsEmitter(null, settings, gameId, logger, metrics));
        }

        ILogger streamLogger = loggerFactory.CreateLogger<RedisEventStream>();
        return CreateWithOwnedStreamAsync(settings, gameId, logger, metrics, time: null,
            (onDropped, onFailed, onPublished) => RedisEventStream.ConnectAsync(
                redisAddr, redisPassword, streamLogger, metrics, settings.StreamMaxLen,
                EventStreams.Analytics, onDropped, onFailed, onPublished));
    }

    /// <summary>
    /// Builds an emitter that owns a <see cref="RedisEventStream"/> made by
    /// <paramref name="connect"/>, wired to count the stream's drops (<c>queue_full</c>),
    /// failures (<c>publish_failed</c>) and successes (<see cref="Published"/>). The production
    /// path and the test seam (a stream over an injected sink) share this wiring.
    /// </summary>
    internal static async Task<AnalyticsEmitter> CreateWithOwnedStreamAsync(
        AnalyticsSettings settings, string? gameId, ILogger logger, GameMetrics? metrics,
        TimeProvider? time, Func<Action, Action, Action, Task<RedisEventStream>> connect)
    {
        AnalyticsEmitter? emitter = null;
        RedisEventStream stream;
        try
        {
            stream = await connect(
                () => emitter?.CountDrop(AnalyticsDropReason.QueueFull),
                () => emitter?.CountDrop(AnalyticsDropReason.PublishFailed),
                () => emitter?.CountPublished()).ConfigureAwait(false);
        }
        catch (Exception ex)
        {
            logger.LogError(ex,
                "Could not build the analytics event stream; analytics events from this server " +
                "are counted as no_sink and DISCARDED");
            return new AnalyticsEmitter(null, settings, gameId, logger, metrics, time);
        }

        emitter = new AnalyticsEmitter(stream, stream, countOnHandOff: false, settings, gameId,
            logger, metrics, time);
        return emitter;
    }

    /// <summary>True when events are published: a key and a stream are both present.</summary>
    public bool Enabled => _queue is not null;

    /// <summary>The <c>game_id</c> of every event (<c>GameId.GameOrDefault</c> of the configured game).</summary>
    public string GameId { get; }

    /// <summary>
    /// The custom-event allowlists this emitter enforces, captured and checked once in the
    /// constructor. When <see cref="AnalyticsAllowlist.Errors"/> is not empty both lists are
    /// empty and every custom event is <c>not_allowed</c>.
    /// </summary>
    public AnalyticsAllowlist Allowlist => _allowlist;

    /// <summary>
    /// The SGL first filter of <see cref="OnCustomEvent"/>, <see cref="AnalyticsHookBinding.Validate"/>
    /// by default. Tests replace it with a filter that accepts everything, to model a customer
    /// SGL whose <c>Validate</c> returns <c>None</c>; the engine check still runs.
    /// </summary>
    internal CustomEventFilter FirstFilter { get; set; } = DefaultFirstFilter;

    private static readonly CustomEventFilter DefaultFirstFilter = AnalyticsHookBinding.Validate;

    /// <summary>
    /// <see cref="OnCustomEvent"/> as one cached <see cref="AnalyticsSink"/> delegate, for
    /// <see cref="AnalyticsHookBinding.Install"/>.
    /// </summary>
    public AnalyticsSink CustomSink { get; }

    /// <summary>
    /// <see cref="OnCustomEventRejected"/> as one cached <see cref="AnalyticsRejectSink"/>
    /// delegate, for <see cref="AnalyticsHookBinding.Install"/>.
    /// </summary>
    public AnalyticsRejectSink CustomRejectSink { get; }

    /// <summary>Events published (see <see cref="AnalyticsCounters.Published"/>).</summary>
    public long Published => Interlocked.Read(ref _published);

    /// <summary>Events dropped for <paramref name="reason"/>.</summary>
    /// <param name="reason">The drop reason.</param>
    public long Dropped(AnalyticsDropReason reason)
    {
        int i = (int)reason;
        return (uint)i < (uint)_drops.Length ? Interlocked.Read(ref _drops[i]) : 0;
    }

    /// <summary>A snapshot of every counter.</summary>
    public AnalyticsCounters Counters() => new(
        Published,
        Dropped(AnalyticsDropReason.RateSession),
        Dropped(AnalyticsDropReason.RateProcess),
        Dropped(AnalyticsDropReason.NotAllowed),
        Dropped(AnalyticsDropReason.TooLarge),
        Dropped(AnalyticsDropReason.NoSink),
        Dropped(AnalyticsDropReason.QueueFull),
        Dropped(AnalyticsDropReason.PublishFailed));

    /// <summary>
    /// The bytes of a <c>custom</c> event envelope for <paramref name="gameId"/> with an empty
    /// <c>name</c> and an empty <c>data</c> object, including the <c>name</c>/<c>data</c>
    /// framing. Pass it to <see cref="AnalyticsHookBinding.Install"/>: an event that passes
    /// <see cref="AnalyticsHookBinding.Validate"/> with this reserve then serializes to at most
    /// <see cref="AnalyticsHookBinding.MaxEventBytes"/>. Allocates (startup only).
    /// </summary>
    /// <param name="gameId">The server game, or null for the default game.</param>
    public static int EnvelopeReserveBytes(string? gameId)
    {
        var buffer = new ArrayBufferWriter<byte>(512);
        using var writer = new Utf8JsonWriter(buffer);
        WriteEnvelope(writer, TypeCustom, Guid.Empty, DateTimeOffset.UnixEpoch,
            global::GameServer.Games.GameId.GameOrDefault(gameId),
            new string('0', AnalyticsPseudonym.PlayerIdLength));
        writer.WriteString(PropName, string.Empty);
        writer.WritePropertyName(PropData);
        writer.WriteStartObject();
        writer.WriteEndObject();
        writer.WriteEndObject();
        writer.Flush();
        return buffer.WrittenCount;
    }

    /// <summary>
    /// A player joined this server. Opens a stay when none is open (start time, map id and
    /// the pseudonym, computed once here) and marks it connected; a reconnect inside the hold
    /// reuses the open stay and keeps its start. No-op when disabled.
    /// </summary>
    /// <param name="userId">The Nakama user id.</param>
    /// <param name="mapId">The map of this server.</param>
    public void PlayerConnected(string userId, string mapId)
    {
        if (!Enabled || string.IsNullOrEmpty(userId)) return;
        try
        {
            // Lookup and mark under the gate (join path only, not hot): a concurrent EndSession
            // either removes the stay before this join, which then opens a new one, or after
            // the mark. Marking a stay already removed would leave the join with no open stay.
            Stay? open;
            lock (_staysGate)
            {
                if (_stays.TryGetValue(userId, out open))
                {
                    open.Connected = true;
                    return;
                }
            }

            string playerId = AnalyticsPseudonym.PlayerId(_key!, userId);
            long now = _time.GetTimestamp();
            lock (_staysGate)
            {
                if (_stays.TryGetValue(userId, out open))
                {
                    open.Connected = true;
                    return;
                }
                _stays[userId] = new Stay(playerId, mapId ?? string.Empty, now);
            }
        }
        catch (Exception ex)
        {
            _logger.LogWarning(ex, "Analytics: could not open a stay");
        }
    }

    /// <summary>
    /// A player's connection dropped; the entity is held. The stay stays open and is marked
    /// not connected, so custom events for it are refused until a reconnect.
    /// </summary>
    /// <param name="userId">The Nakama user id.</param>
    public void PlayerDisconnected(string userId)
    {
        if (string.IsNullOrEmpty(userId)) return;
        if (_stays.TryGetValue(userId, out Stay? open))
        {
            open.Connected = false;
        }
    }

    /// <summary>
    /// The player's entity was finally released. Removes the open stay and emits exactly one
    /// <c>session_end</c> with <paramref name="reason"/>, <c>duration_s</c> (whole seconds since
    /// the stay started) and <c>map_id</c>. No-op when no stay is open, so a second call
    /// emits nothing. When disabled, counts <c>no_sink</c>.
    /// </summary>
    /// <param name="userId">The Nakama user id.</param>
    /// <param name="reason">Why the stay ended.</param>
    public void EndSession(string userId, SessionEndReason reason)
    {
        try
        {
            if (!Enabled)
            {
                CountDrop(AnalyticsDropReason.NoSink);
                return;
            }
            if (string.IsNullOrEmpty(userId)) return;

            Stay? stay;
            lock (_staysGate)
            {
                if (!_stays.TryRemove(userId, out stay)) return;
            }
            EmitSessionEnd(stay, reason, bypassProcessBucket: false);
        }
        catch (Exception ex)
        {
            _logger.LogWarning(ex, "Analytics: could not end a session");
        }
    }

    /// <summary>
    /// Ends every open stay with <paramref name="reason"/> (server shutdown), one
    /// <c>session_end</c> each. These events bypass the per-process bucket: that bucket exists
    /// against custom-event abuse (ADR 0004 section 4), while shutdown events are generated by
    /// the server, one per open stay, so the player count bounds them. With the bucket, a
    /// shutdown with more than 100 open stays dropped the excess as <c>rate_process</c>. The
    /// queue bound (<see cref="AnalyticsSettings.QueueCapacity"/>, drop-oldest) still applies.
    /// </summary>
    /// <param name="reason">Why the stays ended.</param>
    public void EndAllSessions(SessionEndReason reason)
    {
        if (!Enabled) return;
        try
        {
            KeyValuePair<string, Stay>[] all;
            lock (_staysGate)
            {
                all = _stays.ToArray();
                _stays.Clear();
            }
            foreach (var pair in all)
            {
                EmitSessionEnd(pair.Value, reason, bypassProcessBucket: true);
            }
        }
        catch (Exception ex)
        {
            _logger.LogWarning(ex, "Analytics: could not end the open sessions");
        }
    }

    /// <summary>
    /// The player's level changed. Emits one <c>level</c> event with <paramref name="level"/>
    /// (at least 1; a lower value is <c>not_allowed</c>) and <paramref name="previousLevel"/>,
    /// omitted when null. Uses the open stay's pseudonym and bucket, or computes the pseudonym
    /// when no stay is open (then only the process bucket applies). When disabled, counts
    /// <c>no_sink</c>.
    /// </summary>
    /// <param name="userId">The Nakama user id.</param>
    /// <param name="level">The new level.</param>
    /// <param name="previousLevel">The level before, or null when the world has no entity for the player.</param>
    public void Level(string userId, int level, int? previousLevel)
    {
        try
        {
            if (!Enabled)
            {
                CountDrop(AnalyticsDropReason.NoSink);
                return;
            }
            if (string.IsNullOrEmpty(userId) || level < 1)
            {
                CountDrop(AnalyticsDropReason.NotAllowed);
                return;
            }

            string playerId;
            if (_stays.TryGetValue(userId, out Stay? stay))
            {
                if (!TryTakeSessionAndProcess(stay, out AnalyticsDropReason limited))
                {
                    CountDrop(limited);
                    return;
                }
                playerId = stay.PlayerId;
            }
            else
            {
                if (!TryTakeProcess(_time.GetTimestamp()))
                {
                    CountDrop(AnalyticsDropReason.RateProcess);
                    return;
                }
                playerId = AnalyticsPseudonym.PlayerId(_key!, userId);
            }

            CustomEventData none = default;
            Enqueue(new Pending(EventKind.Level, playerId, _time.GetUtcNow(), mapId: null,
                default, 0, level, previousLevel.GetValueOrDefault(), previousLevel.HasValue,
                name: null, in none));
        }
        catch (Exception ex)
        {
            _logger.LogWarning(ex, "Analytics: could not emit a level event");
        }
    }

    /// <summary>
    /// The engine sink of the SGL custom-event hook (signature of <see cref="AnalyticsSink"/>).
    /// Order: disabled gives <c>no_sink</c> and <see cref="AnalyticsEmitResult.NoSink"/>; a
    /// failed SGL first filter (<see cref="AnalyticsHookBinding.Validate"/>) or a failed engine
    /// check (<see cref="AnalyticsCustomEventRules.Check"/> with <see cref="Allowlist"/>) gives
    /// <c>too_large</c> (size) or <c>not_allowed</c> and
    /// <see cref="AnalyticsEmitResult.Rejected"/>; an entity that is not a connected player
    /// gives <c>not_allowed</c> and <see cref="AnalyticsEmitResult.Rejected"/>; an empty
    /// per-player bucket gives <c>rate_session</c> and an empty process bucket
    /// <c>rate_process</c>, both <see cref="AnalyticsEmitResult.RateLimited"/>; otherwise the
    /// event is queued and <see cref="AnalyticsEmitResult.Accepted"/> is returned. A queue
    /// closed by shutdown gives <c>queue_full</c> and <see cref="AnalyticsEmitResult.NoSink"/>.
    /// Allocation-free on every path; never throws.
    /// </summary>
    /// <param name="entityId">The player entity id (the Nakama user id).</param>
    /// <param name="name">The event name.</param>
    /// <param name="data">The event data; copied before return.</param>
    public AnalyticsEmitResult OnCustomEvent(string entityId, string name, in CustomEventData data)
    {
        try
        {
            if (!Enabled)
            {
                CountDrop(AnalyticsDropReason.NoSink);
                return AnalyticsEmitResult.NoSink;
            }

            if (string.IsNullOrEmpty(entityId) || name is null)
            {
                CountDrop(AnalyticsDropReason.NotAllowed);
                return AnalyticsEmitResult.Rejected;
            }

            // The SGL filter first (customer source in a customer build), then the engine
            // check, which never reads SGL rule code or the SGL lists.
            AnalyticsRejectReason reject = FirstFilter(name, in data);
            if (reject == AnalyticsRejectReason.None)
                reject = AnalyticsCustomEventRules.Check(name, in data, _allowlist, _envelopeBytes);
            if (reject != AnalyticsRejectReason.None)
            {
                CountDrop(AnalyticsHookBinding.IsSizeRejection(reject)
                    ? AnalyticsDropReason.TooLarge
                    : AnalyticsDropReason.NotAllowed);
                return AnalyticsEmitResult.Rejected;
            }

            if (!_stays.TryGetValue(entityId, out Stay? stay) || !stay.Connected)
            {
                CountDrop(AnalyticsDropReason.NotAllowed);
                return AnalyticsHookBinding.SinkResult(isConnectedPlayer: false, withinRateLimit: true);
            }

            if (!TryTakeSessionAndProcess(stay, out AnalyticsDropReason limited))
            {
                CountDrop(limited);
                return AnalyticsHookBinding.SinkResult(isConnectedPlayer: true, withinRateLimit: false);
            }

            bool queued = Enqueue(new Pending(EventKind.Custom, stay.PlayerId, _time.GetUtcNow(),
                mapId: null, default, 0, 0, 0, false, name, in data));
            return queued
                ? AnalyticsHookBinding.SinkResult(isConnectedPlayer: true, withinRateLimit: true)
                : AnalyticsEmitResult.NoSink;
        }
        catch (Exception)
        {
            // Never throw into rule code. Nothing is logged: the input is customer data.
            CountDrop(AnalyticsDropReason.NotAllowed);
            return AnalyticsEmitResult.Rejected;
        }
    }

    /// <summary>
    /// The engine reject sink of the SGL custom-event hook (signature of
    /// <see cref="AnalyticsRejectSink"/>): <see cref="AnalyticsHooks.Emit"/> calls it once for
    /// every event it rejects before the sink (an invalid entity id, a failed allowlist,
    /// value or size rule). Counts each call exactly once: a size reason
    /// (<see cref="AnalyticsHookBinding.IsSizeRejection"/>) as <c>too_large</c>, every other
    /// reason, including <see cref="AnalyticsRejectReason.EntityInvalid"/>, as
    /// <c>not_allowed</c>. A disabled emitter counts <c>no_sink</c> instead, the same as
    /// <see cref="OnCustomEvent"/>, so with no key every offered event is <c>no_sink</c>.
    /// <see cref="AnalyticsRejectReason.None"/> is not a rejection and counts nothing.
    /// Allocation-free (no string is built, nothing is logged per event); never throws.
    /// </summary>
    /// <param name="entityId">The entity id passed to Emit; not read (customer data).</param>
    /// <param name="name">The event name passed to Emit; not read (customer data).</param>
    /// <param name="reason">Why Emit rejected the event.</param>
    public void OnCustomEventRejected(string? entityId, string? name, AnalyticsRejectReason reason)
    {
        if (reason == AnalyticsRejectReason.None) return;
        if (!Enabled)
        {
            CountDrop(AnalyticsDropReason.NoSink);
            return;
        }
        CountDrop(AnalyticsHookBinding.IsSizeRejection(reason)
            ? AnalyticsDropReason.TooLarge
            : AnalyticsDropReason.NotAllowed);
    }

    /// <summary>Counts one drop by reason, in the emitter and in <see cref="GameMetrics"/>.</summary>
    internal void CountDrop(AnalyticsDropReason reason)
    {
        int i = (int)reason;
        if ((uint)i >= (uint)_drops.Length) return;
        long n = Interlocked.Increment(ref _drops[i]);
        _metrics?.RecordAnalyticsDropped(reason);
        if (n == 1 || n % 1000 == 0)
        {
            LogDrop(reason, n);
        }
    }

    private void CountPublished()
    {
        Interlocked.Increment(ref _published);
        _metrics?.RecordAnalyticsPublished();
    }

    private void LogDrop(AnalyticsDropReason reason, long count)
    {
        // A disabled emitter drops every event as no_sink by design: debug, not a warning.
        if (reason == AnalyticsDropReason.NoSink)
        {
            if (_logger.IsEnabled(LogLevel.Debug))
                LogDropDebug(_logger, AnalyticsDropReasons.Label(reason), count, null);
            return;
        }
        if (_logger.IsEnabled(LogLevel.Warning))
            LogDropWarning(_logger, AnalyticsDropReasons.Label(reason), count, null);
    }

    private void OnQueueItemDropped(Pending dropped) => CountDrop(AnalyticsDropReason.QueueFull);

    private void EmitSessionEnd(Stay stay, SessionEndReason reason, bool bypassProcessBucket)
    {
        long now = _time.GetTimestamp();
        if (!bypassProcessBucket && !TryTakeProcess(now))
        {
            CountDrop(AnalyticsDropReason.RateProcess);
            return;
        }
        long elapsed = now - stay.StartTimestamp;
        long seconds = elapsed > 0 ? elapsed / _frequency : 0;
        CustomEventData none = default;
        Enqueue(new Pending(EventKind.SessionEnd, stay.PlayerId, _time.GetUtcNow(), stay.MapId,
            reason, seconds, 0, 0, false, name: null, in none));
    }

    private bool Enqueue(in Pending item)
    {
        if (_queue!.Writer.TryWrite(item)) return true;
        // Completed by DisposeAsync. Overflow does not land here: DropOldest takes the write
        // and the displaced item reaches OnQueueItemDropped.
        CountDrop(AnalyticsDropReason.QueueFull);
        return false;
    }

    private bool TryTakeSessionAndProcess(Stay stay, out AnalyticsDropReason limited)
    {
        long now = _time.GetTimestamp();
        lock (stay)
        {
            Refill(ref stay.Tokens, ref stay.LastRefill, now, SessionRatePerSecond, SessionBurst);
            if (stay.Tokens < 1)
            {
                limited = AnalyticsDropReason.RateSession;
                return false;
            }
            // Lock order is always stay, then process; the session token is taken only when
            // the process bucket also allows the event.
            if (!TryTakeProcess(now))
            {
                limited = AnalyticsDropReason.RateProcess;
                return false;
            }
            stay.Tokens -= 1;
        }
        limited = default;
        return true;
    }

    private bool TryTakeProcess(long now)
    {
        lock (_processGate)
        {
            Refill(ref _processTokens, ref _processLast, now, ProcessRatePerSecond, ProcessBurst);
            if (_processTokens < 1) return false;
            _processTokens -= 1;
            return true;
        }
    }

    private void Refill(ref double tokens, ref long last, long now, double ratePerSecond, double burst)
    {
        long elapsed = now - last;
        if (elapsed <= 0) return;
        tokens = Math.Min(burst, tokens + elapsed * ratePerSecond / _frequency);
        last = now;
    }

    private async Task DrainAsync()
    {
        ChannelReader<Pending> reader = _queue!.Reader;
        try
        {
            while (await reader.WaitToReadAsync().ConfigureAwait(false))
            {
                while (reader.TryRead(out Pending item))
                {
                    await PublishOneAsync(item).ConfigureAwait(false);
                }
            }
        }
        catch (Exception ex)
        {
            _logger.LogError(ex, "Analytics drain stopped");
        }
    }

    private async Task PublishOneAsync(Pending item)
    {
        byte[]? payload;
        try
        {
            payload = Serialize(in item);
        }
        catch (Exception ex)
        {
            CountDrop(AnalyticsDropReason.PublishFailed);
            _logger.LogWarning("Analytics: could not serialize an event of type {Type}: {Error}",
                TypeOf(item.Kind), ex.GetType().Name);
            return;
        }
        if (payload is null)
        {
            CountDrop(AnalyticsDropReason.TooLarge);
            return;
        }

        try
        {
            await _stream!.PublishAsync(EventStreams.Analytics, new GameEvent(TypeOf(item.Kind), payload),
                CancellationToken.None).ConfigureAwait(false);
            if (_countOnHandOff) CountPublished();
        }
        catch (Exception)
        {
            CountDrop(AnalyticsDropReason.PublishFailed);
        }
    }

    private static string TypeOf(EventKind kind) => kind switch
    {
        EventKind.SessionEnd => TypeSessionEnd,
        EventKind.Level => TypeLevel,
        _ => TypeCustom,
    };

    /// <summary>
    /// Serializes one event with the reused writer (drain task only). Returns null when the
    /// bytes written for the <c>data</c> object are above
    /// <see cref="AnalyticsHookBinding.MaxDataBytes"/> or the whole event is above
    /// <see cref="AnalyticsHookBinding.MaxEventBytes"/> (counted <c>too_large</c>).
    /// </summary>
    private byte[]? Serialize(in Pending item)
    {
        _buffer.ResetWrittenCount();
        _writer.Reset(_buffer);

        Guid eventId = Guid.CreateVersion7(item.OccurredAt);
        WriteEnvelope(_writer, TypeOf(item.Kind), eventId, item.OccurredAt, GameId, item.PlayerId);
        switch (item.Kind)
        {
            case EventKind.SessionEnd:
                _writer.WriteString(PropReason, SessionEndReasons.Label(item.Reason));
                _writer.WriteNumber(PropDuration, item.DurationSeconds);
                _writer.WriteString(PropMapId, item.MapId ?? string.Empty);
                break;
            case EventKind.Level:
                _writer.WriteNumber(PropLevel, item.Level);
                if (item.HasPreviousLevel) _writer.WriteNumber(PropPreviousLevel, item.PreviousLevel);
                break;
            default:
                _writer.WriteString(PropName, item.Name ?? string.Empty);
                _writer.WritePropertyName(PropData);
                long dataStart = _writer.BytesCommitted + _writer.BytesPending;
                WriteData(_writer, in item.Data);
                long dataBytes = _writer.BytesCommitted + _writer.BytesPending - dataStart;
                if (dataBytes > AnalyticsHookBinding.MaxDataBytes) return null;
                break;
        }
        _writer.WriteEndObject();
        _writer.Flush();

        if (_buffer.WrittenCount > AnalyticsHookBinding.MaxEventBytes) return null;
        return _buffer.WrittenSpan.ToArray();
    }

    private static void WriteEnvelope(Utf8JsonWriter w, string type, Guid eventId,
        DateTimeOffset occurredAt, string gameId, string playerId)
    {
        w.WriteStartObject();
        w.WriteString(PropSchema, ValueSchema);
        w.WriteNumber(PropSchemaVersion, SchemaVersion);

        Span<char> id = stackalloc char[36];
        eventId.TryFormat(id, out int idLength, "D");
        w.WriteString(PropEventId, id[..idLength]);

        w.WriteString(PropType, type);

        Span<char> at = stackalloc char[32];
        occurredAt.UtcDateTime.TryFormat(at, out int atLength, OccurredAtFormat, CultureInfo.InvariantCulture);
        w.WriteString(PropOccurredAt, at[..atLength]);

        w.WriteString(PropGameId, gameId);
        w.WriteString(PropPlayerId, playerId);
    }

    private static void WriteData(Utf8JsonWriter w, in CustomEventData data)
    {
        w.WriteStartObject();
        int count = AnalyticsHookBinding.Count(in data);
        for (int i = 0; i < count; i++)
        {
            string key = AnalyticsHookBinding.GetKey(in data, i);
            switch (AnalyticsHookBinding.GetKind(in data, i))
            {
                case CustomEventValueKind.Integer:
                    w.WriteNumber(key, AnalyticsHookBinding.GetInteger(in data, i));
                    break;
                case CustomEventValueKind.Number:
                    w.WriteNumber(key, AnalyticsHookBinding.GetNumber(in data, i));
                    break;
                case CustomEventValueKind.Boolean:
                    w.WriteBoolean(key, AnalyticsHookBinding.GetBoolean(in data, i));
                    break;
                default:
                    w.WriteString(key, AnalyticsHookBinding.GetToken(in data, i));
                    break;
            }
        }
        w.WriteEndObject();
    }

    /// <summary>
    /// Completes the queue, waits up to <see cref="DrainTimeout"/> for the drain to hand the
    /// rest to the stream, then disposes an owned stream (which flushes its own queue within
    /// its own bound). Later offers are counted as <c>queue_full</c>. Never throws.
    /// </summary>
    public async ValueTask DisposeAsync()
    {
        if (Interlocked.Exchange(ref _disposed, 1) != 0) return;
        try
        {
            _queue?.Writer.TryComplete();
            if (_drain is not null)
            {
                await Task.WhenAny(_drain, Task.Delay(DrainTimeout)).ConfigureAwait(false);
            }
            if (_ownedStream is not null)
            {
                await _ownedStream.DisposeAsync().ConfigureAwait(false);
            }
            // The writer is used only by the drain; dispose it only once the drain is done.
            if (_drain is null || _drain.IsCompleted)
            {
                _writer.Dispose();
            }
        }
        catch (Exception ex)
        {
            _logger.LogWarning(ex, "Analytics: shutdown did not complete cleanly");
        }
    }
}
