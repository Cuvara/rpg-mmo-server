using System.Diagnostics;
using System.Diagnostics.Metrics;

namespace GameServer.Observability;

/// <summary>
/// OpenTelemetry instruments for the game server, exposed through a single
/// <see cref="Meter"/> ("rpg.gameserver") and scraped by Prometheus.
///
/// Instrument names use OpenTelemetry dotted convention; the Prometheus
/// exporter maps them to the documented scrape names (see docs/METRICS.md):
///
/// <code>
/// gameserver.tick.duration            -> gameserver_tick_duration_seconds
/// gameserver.players.online           -> gameserver_players_online
/// gameserver.entities                 -> gameserver_entities
/// gameserver.schema_ahead             -> gameserver_schema_ahead
/// gameserver.snapshots.sent           -> gameserver_snapshots_sent_total
/// gameserver.snapshots.coalesced      -> gameserver_snapshots_coalesced_total
/// gameserver.snapshots.frames_written  -> gameserver_snapshots_frames_written_total
/// gameserver.snapshots.bytes          -> gameserver_snapshots_bytes_total
/// gameserver.snapshots.entities_shed  -> gameserver_snapshots_entities_shed_total
/// gameserver.snapshots.removals_deferred -> gameserver_snapshots_removals_deferred_total
/// gameserver.snapshots.max_shed_age   -> gameserver_snapshots_max_shed_age
/// gameserver.snapshots.deferred_by_interval -> gameserver_snapshots_deferred_by_interval_total
/// gameserver.snapshots.max_state_age  -> gameserver_snapshots_max_state_age
/// gameserver.transport.encrypted      -> gameserver_transport_encrypted{transport,cipher}
/// gameserver.transport.authenticated  -> gameserver_transport_authenticated{transport,cipher}
/// gameserver.kcp.sessions             -> gameserver_kcp_sessions
/// gameserver.kcp.sessions.created     -> gameserver_kcp_sessions_created_total
/// gameserver.kcp.sessions.rejected    -> gameserver_kcp_sessions_rejected_total{reason}
/// gameserver.kcp.sessions.closed      -> gameserver_kcp_sessions_closed_total{reason}
/// gameserver.kcp.datagrams.dropped    -> gameserver_kcp_datagrams_dropped_total{reason}
/// gameserver.kcp.writes.rejected      -> gameserver_kcp_writes_rejected_total
/// gameserver.kcp.datagrams.received   -> gameserver_kcp_datagrams_received_total
/// gameserver.kcp.receive.busy.seconds -> gameserver_kcp_receive_busy_seconds_total
/// gameserver.kcp.segments.retransmitted -> gameserver_kcp_segments_retransmitted_total
/// gameserver.kcp.retransmits          -> gameserver_kcp_retransmits_total{kind}
/// gameserver.kcp.snd_queue_max        -> gameserver_kcp_snd_queue_max
/// gameserver.kcp.snd_buf_max          -> gameserver_kcp_snd_buf_max
/// gameserver.kcp.unacked_max          -> gameserver_kcp_unacked_max
/// gameserver.kcp.rto_max_ms           -> gameserver_kcp_rto_max_ms
/// gameserver.kcp.srtt_max_ms          -> gameserver_kcp_srtt_max_ms
/// gameserver.kcp.srtt_avg_ms          -> gameserver_kcp_srtt_avg_ms
/// gameserver.kcp.rmt_wnd_min          -> gameserver_kcp_rmt_wnd_min
/// gameserver.gc.collections          -> gameserver_gc_collections_total{generation}
/// gameserver.gc.allocated.bytes      -> gameserver_gc_allocated_bytes_total
/// gameserver.gc.pause.seconds        -> gameserver_gc_pause_seconds_total
/// gameserver.gc.heap.bytes           -> gameserver_gc_heap_bytes
/// gameserver.process.cpu.seconds     -> gameserver_process_cpu_seconds_total
/// gameserver.process.working_set.bytes -> gameserver_process_working_set_bytes
/// gameserver.player.saves             -> gameserver_player_saves_total
/// gameserver.player.save.retries      -> gameserver_player_save_retries_total
/// gameserver.player.saves.failed      -> gameserver_player_saves_failed_total
/// gameserver.events.published         -> gameserver_events_published_total
/// gameserver.events.dropped           -> gameserver_events_dropped_total
/// gameserver.events.publish_failures  -> gameserver_events_publish_failures_total
/// gameserver.analytics.events.published -> gameserver_analytics_events_published_total
/// gameserver.analytics.events.dropped -> gameserver_analytics_events_dropped_total{reason}
/// gameserver.tick.processed_inputs    -> gameserver_tick_processed_inputs_total
/// gameserver.handshakes.pending       -> gameserver_handshakes_pending
/// gameserver.handshakes.rejected      -> gameserver_handshakes_rejected_total{reason}
/// gameserver.inputs.dropped           -> gameserver_inputs_dropped_total{reason}
/// gameserver.messages.rejected        -> gameserver_messages_rejected_total{reason}
/// gameserver.inputs.coalesced         -> gameserver_inputs_coalesced_total
/// gameserver.transfers.rejected       -> gameserver_transfers_rejected_total
/// gameserver.commands.received        -> gameserver_commands_received_total
/// gameserver.commands.accepted        -> gameserver_commands_accepted_total
/// gameserver.commands.rejected        -> gameserver_commands_rejected_total{reason}
/// gameserver.commands.customer.received -> gameserver_commands_customer_received_total
/// gameserver.commands.customer.accepted -> gameserver_commands_customer_accepted_total
/// gameserver.commands.customer.rejected -> gameserver_commands_customer_rejected_total{reason}
/// gameserver.commands.customer.duration -> gameserver_commands_customer_duration_milliseconds
/// economy.outbox.pending              -> economy_outbox_pending
/// economy.reconciler.retries          -> economy_reconciler_retries_total
/// economy.compensations               -> economy_compensations_total
/// economy.refusals                    -> economy_refusals_total{reason}
/// economy.changesets                  -> economy_changesets_total{side,result}
/// economy.deliveries.applied           -> economy_deliveries_applied_total
/// </code>
///
/// All record paths are allocation-free: tag sets are pre-built once in the
/// constructor and passed by value as <see cref="TagList"/> structs, so the
/// tick loop never allocates on the managed heap.
///
/// Every series on this meter carries <c>map_id</c> and <c>game</c> (ADR-33 D3). Both
/// come from one base tag set built once in the constructor, and every other tag set
/// is derived from it (<see cref="With"/>), so an instrument cannot forget either label
/// by re-listing literals. The labels shown in braces above are the ones added on top
/// of that base set. One process serves one game, so <c>game</c> adds no series.
/// </summary>
public sealed class GameMetrics : IDisposable
{
    /// <summary>Default meter name. Must be registered on the MeterProvider.</summary>
    public const string DefaultMeterName = "rpg.gameserver";

    /// <summary>Instrument name of the tick duration histogram (used for SDK views).</summary>
    public const string TickDurationInstrument = "gameserver.tick.duration";

    /// <summary>
    /// Instrument name for the per-group duration histogram. Public because
    /// <see cref="MetricsEndpoint"/> registers an explicit bucket view for it, and a view
    /// keyed off a string literal that drifted from the instrument would silently stop
    /// applying.
    /// </summary>
    public const string GroupDurationInstrument = "gameserver.sim.group.duration";

    private readonly Meter _meter;
    private readonly Histogram<double> _tickDuration;
    private readonly Histogram<double> _groupDuration;
    private readonly Counter<long> _groupRuns;
    private readonly Counter<long> _tickOverruns;
    private readonly Counter<long> _tickTimerFallbacks;
    private readonly Counter<long> _backlogDropped;
    private readonly Counter<long> _snapshotsSent;
    private readonly Counter<long> _snapshotsCoalesced;
    private readonly Counter<long> _snapshotFramesWritten;
    private readonly Counter<long> _snapshotBytes;
    private readonly Counter<long> _snapshotEntitiesShed;
    private readonly Counter<long> _snapshotAnchorMissing;
    private readonly Counter<long> _snapshotEntitiesGathered;
    private readonly Counter<long> _snapshotDeferredByInterval;
#pragma warning disable CS0414 // held so the gauge stays registered for the meter's lifetime
    private readonly ObservableGauge<int> _snapshotMaxStateAge;
    private readonly ObservableGauge<int> _snapshotMaxUpdateGap;
#pragma warning restore CS0414
    private readonly Counter<long> _snapshotRemovalsDeferred;
    private readonly Counter<long> _playerSaves;
    private readonly Counter<long> _playerSaveRetries;
    private readonly Counter<long> _playerSavesFailed;
    private readonly Counter<long> _eventsPublished;
    private readonly Counter<long> _eventsDropped;
    private readonly Counter<long> _eventPublishFailures;
    private readonly Counter<long> _analyticsPublished;
    private readonly Counter<long> _analyticsDropped;
    private readonly TagList[] _analyticsDropTags;
    private readonly Counter<long> _processedInputs;
    private readonly Counter<long> _resyncsRequested;
    private readonly Counter<long> _playersKicked;
    private readonly Counter<long> _handshakesRejected;
    private readonly Counter<long> _unversionedHandshakes;
    private readonly Counter<long> _sglUnidentifiedHandshakes;
    private readonly Counter<long> _sglMismatchWarnedHandshakes;
    private readonly Counter<long> _nakamaRewardOutcomes;
    private readonly Counter<long> _inputsRejected;
    private readonly Counter<long> _messagesRejected;
    private readonly Counter<long> _anomalyAlerts;
    private readonly Counter<long> _attackRateViolations;
    private readonly TagList[] _inputRejectionTags;
    private readonly Counter<long> _inputsDropped;
    private readonly Counter<long> _inputsCoalesced;
    private readonly Counter<long> _transfersRejected;
    private readonly Counter<long> _commandsReceived;
    private readonly Counter<long> _commandsAccepted;
    private readonly Counter<long> _commandsRejected;
    private readonly Counter<long> _customerCommandsReceived;
    private readonly Counter<long> _customerCommandsAccepted;
    private readonly Counter<long> _customerCommandsRejected;
    private readonly Histogram<double> _customerCommandDuration;
    private readonly TagList[] _customerRejectTags;
    private readonly long[] _customerRejectCounts = new long[CustomerRejectReasons.Length];
    private readonly Counter<long> _economyRetries;
    private readonly Counter<long> _economyCompensations;
    private readonly Counter<long> _economyRefusals;
    private readonly Counter<long> _economyChangesets;
    private readonly Counter<long> _economyDeliveries;
    private long _economyOutboxPending;
    private int _schemaAhead;
    private readonly System.Collections.Concurrent.ConcurrentDictionary<string, TagList> _commandRejectTags = new();
    private readonly System.Collections.Concurrent.ConcurrentDictionary<string, long[]> _commandRejectCounts = new();

    // Pre-built tag sets — never allocate per record call.
    private readonly TagList _mapTags;
    private readonly TagList _handshakePoolFullTags;
    private readonly TagList _handshakeTimeoutTags;
    private readonly TagList _handshakeMalformedTags;
    private readonly TagList _handshakeProtocolVersionTags;
    private readonly TagList _handshakeSglVersionTags;
    private readonly TagList _rewardGrantedTags;
    private readonly TagList _rewardPartialTags;
    private readonly TagList _rewardNotGrantedTags;
    private readonly TagList _rewardTooLargeTags;
    private readonly TagList _rewardUnknownTags;
    private readonly TagList _inputBudgetTags;
    private readonly TagList _inputQueueFullTags;
    private readonly TagList _unknownMessageTypeTags;
    private readonly TagList _saveOkTags;
    private readonly TagList _criticalTags;
    private readonly TagList _worldTags;
    private readonly TagList _backgroundTags;
    private readonly TagList _saveErrorTags;
    private readonly KeyValuePair<string, object?>[] _mapTagArray;

    // The one base tag set {map_id, game}. Built once in the constructor; every TagList and
    // tag array above is derived from it, never from re-listed literals.
    private readonly KeyValuePair<string, object?>[] _baseTags;

    private int _playersOnline;
    private long _unknownMessageTypeCount;
    private Func<int>? _entityCountProvider;

    /// <summary>Meter name this instance publishes under.</summary>
    public string MeterName { get; }

    /// <summary>Current number of connected players (as reported to the gauge).</summary>
    public int PlayersOnline => Volatile.Read(ref _playersOnline);

    /// <summary>
    /// Effective game id carried as the <c>game</c> label on every series:
    /// <see cref="GameServer.Games.GameId.DefaultGameId"/> when none was configured.
    /// </summary>
    public string GameId { get; }

    /// <summary>
    /// Create the instrument set for a given map.
    /// </summary>
    /// <param name="mapId">Map identifier used as the <c>map_id</c> label.</param>
    /// <param name="meterName">
    /// Meter name override. Defaults to <see cref="DefaultMeterName"/>; tests pass
    /// a unique name to isolate collection.
    /// </param>
    /// <param name="gameId">
    /// Server game used as the <c>game</c> label (ADR-33 D3). Null or empty means the
    /// default game, <see cref="GameServer.Games.GameId.DefaultGameId"/>.
    /// </param>
    public GameMetrics(string mapId, string? meterName = null, string? gameId = null)
    {
        MeterName = meterName ?? DefaultMeterName;
        _meter = new Meter(MeterName);

        GameId = global::GameServer.Games.GameId.GameOrDefault(gameId);
        _baseTags =
        [
            new KeyValuePair<string, object?>("map_id", mapId),
            new KeyValuePair<string, object?>("game", GameId),
        ];
        _mapTagArray = [.. _baseTags];
        _mapTags = new TagList(_baseTags);
        // Before ADR-33 these two carried status only; they gain the base set like every
        // other series. The transport pair defaults to the base set until
        // SetTransportPosture adds transport and cipher, so no scrape can see it bare.
        _saveOkTags = With("status", "ok");
        _saveErrorTags = With("status", "error");
        _transportTags = _mapTags;

        _criticalTags = With("group", "critical");
        _worldTags = With("group", "world");
        _backgroundTags = With("group", "background");

        _handshakePoolFullTags = With("reason", "pool_full");
        _handshakeTimeoutTags = With("reason", "timeout");
        _handshakeMalformedTags = With("reason", "malformed");
        _handshakeProtocolVersionTags = With("reason", "protocol_version");
        _handshakeSglVersionTags = With("reason", "sgl_version");
        _rewardGrantedTags = With("outcome", "granted");
        _rewardPartialTags = With("outcome", "partial");
        _rewardNotGrantedTags = With("outcome", "not_granted");
        _rewardTooLargeTags = With("outcome", "too_large");
        _rewardUnknownTags = With("outcome", "unknown");

        _inputBudgetTags = With("reason", "connection_budget");
        _inputQueueFullTags = With("reason", "queue_full");
        _unknownMessageTypeTags = With("reason", "unknown_type");

        _tickDuration = _meter.CreateHistogram<double>(
            TickDurationInstrument,
            unit: "s",
            description: "Wall-clock duration of a single simulation tick.");

        _snapshotsSent = _meter.CreateCounter<long>(
            "gameserver.snapshots.sent",
            description: "Snapshots STAGED on player connections. A staged snapshot is not " +
                         "necessarily a frame on a socket -- see snapshots.coalesced.");

        _snapshotFramesWritten = _meter.CreateCounter<long>(
            "gameserver.snapshots.frames_written",
            description: "Snapshot frames written to client sockets. The only figure " +
                         "comparable with what a client counts arriving.");

        _snapshotBytes = _meter.CreateCounter<long>(
            "gameserver.snapshots.bytes",
            unit: "By",
            description: "Bytes of snapshot frames written to client sockets, envelope and " +
                         "length prefix included. Divide by players_online and by the scrape " +
                         "interval for per-client downlink KB/s, the figure ADR-7's < 50 KB/s " +
                         "mobile threshold is about.");

        _snapshotDeferredByInterval = _meter.CreateCounter<long>(
            "gameserver.snapshots.deferred_by_interval",
            description: "Entity updates WITHHELD because the entity's importance tier was " +
                         "not due this world tick (GAMESERVER_REPLICATION_SCHEDULE). " +
                         "Distinct from entities_shed, which is the byte budget biting: this " +
                         "is policy, that is pressure, and a deployment with the schedule off " +
                         "reports zero here for ever. Read it with max_state_age -- a high " +
                         "rate with a low age is the schedule doing exactly what it was " +
                         "configured to do.");

        _snapshotMaxStateAge = _meter.CreateObservableGauge(
            "gameserver.snapshots.max_state_age",
            ObserveMaxStateAge,
            description: "Longest gap, in BASE TICKS (SIM_CRITICAL_HZ, 60 by default -- not world " +
                         "ticks), between an entity's state going stale " +
                         "for some client and being re-sent. The cost side of the replication " +
                         "schedule. NOT the same number as max_shed_age: that counts budget " +
                         "deferrals and this counts schedule deferrals, and a schedule " +
                         "deferral never touches the budget's bookkeeping -- so reading one " +
                         "for the other reports a healthy zero while entities go seconds " +
                         "without an update.");

        _snapshotMaxUpdateGap = _meter.CreateObservableGauge(
            "gameserver.snapshots.max_update_gap_ms",
            ObserveMaxUpdateGap,
            description: "Longest wait, in MILLISECONDS, between an entity's last send and the " +
                         "send that delivered an update it was owed, WHATEVER withheld it -- " +
                         "the replication schedule, the byte budget, or both in turn. The " +
                         "server's share of the client's interpolation cover: it must stay " +
                         "under 150ms minus the link's spread. " +
                         "max_state_age and max_shed_age each see one source only and neither " +
                         "bounds this (#421).");

        _snapshotEntitiesGathered = _meter.CreateCounter<long>(
            "gameserver.snapshots.entities_gathered",
            description: "Entities found in viewers' areas of interest, summed across every " +
                         "viewer every world tick -- what the server CONSIDERED in-interest, " +
                         "before the byte budget or the replication schedule withheld " +
                         "anything. Its pair is what a client reports merging: the two " +
                         "differing localises a loss to encode/decode, and the two agreeing " +
                         "means the area of interest genuinely held that many. Without it, " +
                         "'the wire is delivering N' is an inference on both sides at once.");

        _snapshotAnchorMissing = _meter.CreateCounter<long>(
            "gameserver.snapshots.anchor_missing",
            description: "Viewer gathers SKIPPED because the viewer's own entity could not " +
                         "be resolved, so there was no position to centre its area of " +
                         "interest on. Brief non-zero around join and despawn is normal; " +
                         "sustained growth means a connection has outlived its entity. " +
                         "Before #385 this case was silent and centred the AOI on (0,0) -- " +
                         "the most populated point on the map -- so the client was sent a " +
                         "busy, plausible view of somewhere it was not.");

        _snapshotEntitiesShed = _meter.CreateCounter<long>(
            "gameserver.snapshots.entities_shed",
            description: "Entity updates DEFERRED by the per-connection downlink budget " +
                         "(GAMESERVER_MAX_SNAPSHOT_BYTES). Deferred, not dropped: the entity " +
                         "stays dirty and is re-offered on the next snapshot. A non-zero rate " +
                         "means clients are seeing stale entities, and the pair to read it " +
                         "with is max_shed_age -- a high rate with a low age is the budget " +
                         "working, a high age is a client falling behind.");

        _snapshotRemovalsDeferred = _meter.CreateCounter<long>(
            "gameserver.snapshots.removals_deferred",
            description: "Despawn notifications deferred by the downlink budget. Worse than a " +
                         "deferred update -- the client renders an entity that no longer " +
                         "exists -- so this should be flat at zero; despawns outrank every " +
                         "non-self update and only a budget too small for the despawn list " +
                         "itself can make it move.");

        _snapshotsCoalesced = _meter.CreateCounter<long>(
            "gameserver.snapshots.coalesced",
            description: "Staged snapshots replaced before the write task claimed them, so " +
                         "that tick's frame was never sent. The difference between this and " +
                         "snapshots.sent is what a client actually receives.");

        _playerSaves = _meter.CreateCounter<long>(
            "gameserver.player.saves",
            description: "Player state save attempts, labelled by outcome.");

        _playerSaveRetries = _meter.CreateCounter<long>(
            "gameserver.player.save.retries",
            description: "Removal-save retry attempts after a failed attempt.");
        _playerSavesFailed = _meter.CreateCounter<long>(
            "gameserver.player.saves.failed",
            description: "Removal saves abandoned after exhausting their attempt budget.");

        _eventsPublished = _meter.CreateCounter<long>(
            "gameserver.events.published",
            description: "Game events published to the event stream, labelled by type.");

        _eventsDropped = _meter.CreateCounter<long>(
            "gameserver.events.dropped",
            description: "Events dropped oldest-first because the publish queue was full " +
                         "(Redis down long enough to fill the bound) or already shut down.");

        _eventPublishFailures = _meter.CreateCounter<long>(
            "gameserver.events.publish_failures",
            description: "Events dropped after exhausting the XADD retry budget. Each is " +
                         "one event that never reached the gateway's relay.");

        _analyticsPublished = _meter.CreateCounter<long>(
            "gameserver.analytics.events.published",
            description: "Analytics events (ADR 0004) serialized and handed to the " +
                         "events:analytics stream.");

        _analyticsDropped = _meter.CreateCounter<long>(
            "gameserver.analytics.events.dropped",
            description: "Analytics events (ADR 0004) dropped before or at the " +
                         "events:analytics stream, labelled by reason: rate_session, " +
                         "rate_process, not_allowed, too_large, no_sink, queue_full, " +
                         "publish_failed.");

        // One pre-built TagList per reason, allocated once: the record path only indexes.
        _analyticsDropTags = new TagList[GameServer.Events.AnalyticsDropReasons.Count];
        foreach (var reason in GameServer.Events.AnalyticsDropReasons.All)
        {
            _analyticsDropTags[(int)reason] = With("reason", GameServer.Events.AnalyticsDropReasons.Label(reason));
        }

        _processedInputs = _meter.CreateCounter<long>(
            "gameserver.tick.processed_inputs",
            description: "Client inputs drained and applied by the tick loop.");

        // Counts CLIENT-INITIATED resyncs only, never the periodic keyframe. The
        // periodic one is routine (every N snapshots, by design); folding it in
        // would bury the signal under a constant background rate, and the signal
        // is the entire point of the counter. See docs/METRICS.md.
        _resyncsRequested = _meter.CreateCounter<long>(
            "gameserver.resyncs",
            description: "Keyframes requested by a client (MsgResync), i.e. a client that " +
                         "could not reconstruct state from the delta stream.");

        _playersKicked = _meter.CreateCounter<long>(
            "gameserver.players.kicked",
            description: "Connections force-closed by a session_superseded event " +
                         "(duplicate login: a newer login for the same user superseded this one). " +
                         "Entity released immediately, no reconnect hold.");

        _handshakesRejected = _meter.CreateCounter<long>(
            "gameserver.handshakes.rejected",
            description: "Accepted transports refused before authentication, labelled by " +
                         "reason: pool_full (GAMESERVER_MAX_PENDING_HANDSHAKES reached, closed " +
                         "on accept), timeout (no complete join frame within " +
                         "GAMESERVER_HANDSHAKE_TIMEOUT_MS), malformed (first frame was not a " +
                         "well-formed MsgJoinToken), protocol_version (the client advertised a " +
                         "wire protocol version this build cannot serve, or advertised none while " +
                         "GAMESERVER_MIN_PROTOCOL_VERSION required one), sgl_version (the client's " +
                         "sgl_id names other Shared.GameLogic sources under GAMESERVER_SGL_MISMATCH=refuse, " +
                         "or it sent none while GAMESERVER_REQUIRE_SGL_ID=1). Not a capacity refusal: " +
                         "those are authenticated and logged separately.");

        _unversionedHandshakes = _meter.CreateCounter<long>(
            "gameserver.handshakes.unversioned",
            description: "Clients admitted without advertising a wire protocol version. This is a " +
                         "migration instrument, not a health metric: admitting one is admission on " +
                         "trust, since a pre-versioning build is indistinguishable from a " +
                         "non-conforming one. This going flat at zero is the evidence that raising " +
                         "GAMESERVER_MIN_PROTOCOL_VERSION will not lock out real players.");

        _sglUnidentifiedHandshakes = _meter.CreateCounter<long>(
            "gameserver.handshakes.sgl_unidentified",
            description: "Clients admitted without advertising a Shared.GameLogic content id " +
                         "(JoinTokenRequest.sgl_id), i.e. builds from before the field. A migration " +
                         "instrument like gameserver.handshakes.unversioned: this going flat at zero is " +
                         "the evidence that GAMESERVER_REQUIRE_SGL_ID=1 will not lock out real players.");

        _sglMismatchWarnedHandshakes = _meter.CreateCounter<long>(
            "gameserver.handshakes.sgl_mismatch_warned",
            description: "Clients admitted although their sgl_id names other Shared.GameLogic " +
                         "sources, because GAMESERVER_SGL_MISMATCH=warn. Each one predicts with logic " +
                         "this server does not run. Always zero under the default refuse policy, where " +
                         "the same client is counted in gameserver.handshakes.rejected{reason=sgl_version}.");

        // THE COUNTER THAT CLOSES ADR-24 §8.1's OPEN ITEM, and it is on the CONSUMER
        // side on purpose. Nakama's own probes cannot see this: they answer for the
        // metrics listener, and the failure this catches is the client API being
        // unreachable or untrusted FROM HERE. Every mode that has actually happened
        // lands on a label below --
        //
        //   * a stale Allocated GameServer left on a plaintext NAKAMA_URL after the
        //     hop moved to TLS -> HTTP 400 "Client sent an HTTP request to an HTTPS
        //     server" -> not_granted. Measured on k3d-rpg-dev 2026-09-13, one pod,
        //     every reward RPC failing while the game itself played perfectly.
        //   * a self-signed Nakama with no NAKAMA_TLS_PIN -> .NET refuses the
        //     certificate -> HttpRequestException -> unknown.
        //   * a wedged client-API mux while :9100 still answers -> timeout ->
        //     unknown.
        //
        // Before this, all three were a LogWarning with nothing counting them, and
        // the first notice was a human reading pod logs.
        _nakamaRewardOutcomes = _meter.CreateCounter<long>(
            "gameserver.nakama.reward_outcomes",
            description: "Answers to reward_kills, labelled by outcome: granted (gold and " +
                         "leaderboard committed), partial (gold committed, leaderboard write " +
                         "failed), not_granted (Nakama answered an error; nothing granted), " +
                         "too_large (batch over Nakama's cap, split and resent), unknown (no " +
                         "answer -- transport failure, certificate refusal or timeout). " +
                         "Anything but granted means a player's reward did not land on this " +
                         "attempt. Sustained non-granted is the signal ADR-24 §8.1 says nothing " +
                         "else in the deployment produces.");

        _inputsDropped = _meter.CreateCounter<long>(
            "gameserver.inputs.dropped",
            description: "Client inputs discarded at ingest, labelled by reason: " +
                         "connection_budget (one connection exceeded " +
                         "GAMESERVER_MAX_INPUTS_PER_TICK between two drains) or queue_full " +
                         "(the world-wide pending queue reached GAMESERVER_MAX_PENDING_INPUTS).");

        _inputsRejected = _meter.CreateCounter<long>(
            "gameserver.inputs.rejected",
            description: "Client inputs REFUSED by validation, labelled by reason. Not the " +
                         "same as gameserver.inputs.dropped, which is ingest backpressure: " +
                         "these reached the tick and the server declined to act on them. " +
                         "Most reasons are latency-explicable and rise on an honest client " +
                         "with a bad connection; invalid_direction is the exception, being " +
                         "something the shipped client cannot emit. See docs/METRICS.md.");

        _messagesRejected = _meter.CreateCounter<long>(
            "gameserver.messages.rejected",
            description: "Client messages ignored because their message type is unsupported. " +
                         "This dispatch-level protocol observation is separate from inputs " +
                         "refused by tick validation and handshakes rejected before authentication.");

        // One pre-built TagList per reason, allocated once. The zero-priming that makes
        // these series VISIBLE at zero is not done here -- see PrimeCounters, which must
        // run after the MeterProvider exists.
        _inputRejectionTags = new TagList[GameServer.Input.InputRejection.All.Length];
        foreach (var reason in GameServer.Input.InputRejection.All)
        {
            _inputRejectionTags[(int)reason] = With("reason", GameServer.Input.InputRejection.Label(reason));
        }

        _attackRateViolations = _meter.CreateCounter<long>(
            "gameserver.combat.attack_rate.violations",
            description: "Times an ACCOUNT landed more ACCEPTED attacks inside the audit " +
                         "window than one entity's cooldown permits. Every attack counted " +
                         "here PASSED validation, so this is the one signal the rejection " +
                         "counters cannot produce: the cooldown check is exact for one " +
                         "entity and blind to anything handing an account a different one. " +
                         "No live exploit is claimed -- a reconnect reattaches the same " +
                         "entity, cooldown intact. Read a rise as a path that should not " +
                         "exist now doing so, cheat or bug. OBSERVATION ONLY: nothing is " +
                         "done to the player.");

        _anomalyAlerts = _meter.CreateCounter<long>(
            "gameserver.input.anomaly.alerts",
            description: "Times an account's decaying input-anomaly score first crossed the " +
                         "alert threshold. OBSERVATION ONLY: nothing is done to the player. " +
                         "The threshold is not yet tuned against a measured honest-player " +
                         "baseline, so treat a non-zero rate as a prompt to look, not as a " +
                         "verdict -- see docs/METRICS.md.");

        _inputsCoalesced = _meter.CreateCounter<long>(
            "gameserver.inputs.coalesced",
            description: "Movement-only inputs that replaced the sender's previous queued " +
                         "movement in place instead of growing the queue. Not a loss: the " +
                         "tick integrates one direction per player per tick regardless.");

        _transfersRejected = _meter.CreateCounter<long>(
            "gameserver.transfers.rejected",
            description: "MsgTransferMap requests refused because a transfer was already " +
                         "running on that connection.");

        _commandsReceived = _meter.CreateCounter<long>(
            "gameserver.commands.received",
            description: "CommandRequests (MsgType 32, ADR-30) received, every opcode and outcome. " +
                         "Equals accepted + rejected once in-flight commands finish.");
        _commandsAccepted = _meter.CreateCounter<long>(
            "gameserver.commands.accepted",
            description: "CommandRequests answered ok = true.");
        _commandsRejected = _meter.CreateCounter<long>(
            "gameserver.commands.rejected",
            description: "CommandRequests answered ok = false, labelled by reason (the CommandResult " +
                         "error code, or protocol_version for a peer below protocol 3).");

        _customerRejectTags = new TagList[CustomerRejectReasons.Length];
        for (int i = 0; i < CustomerRejectReasons.Length; i++)
            _customerRejectTags[i] = With("reason", CustomerRejectReasons[i]);
        _customerCommandsReceived = _meter.CreateCounter<long>(
            "gameserver.commands.customer.received",
            description: "Customer-range CommandRequests (ADR-36, opcodes 1000-1999) counted before the shared " +
                         "bucket, registered or not. No opcode label.");
        _customerCommandsAccepted = _meter.CreateCounter<long>(
            "gameserver.commands.customer.accepted",
            description: "Customer commands answered ok = true.");
        _customerCommandsRejected = _meter.CreateCounter<long>(
            "gameserver.commands.customer.rejected",
            description: "Customer commands answered ok = false, labelled by reason: unknown_opcode, " +
                         "invalid_payload, rate_limited, unavailable or customer_error (a handler Fail code " +
                         "outside the other four reasons). The customer's own code is never a label value.");
        _customerCommandDuration = _meter.CreateHistogram<double>(
            "gameserver.commands.customer.duration",
            unit: "ms",
            description: "Wall-clock duration of one customer CommandHooks.Handle call.");

        _economyRetries = _meter.CreateCounter<long>("economy.reconciler.retries", description: "Outbox recovery attempts; unfinished rows are never abandoned.");
        _economyCompensations = _meter.CreateCounter<long>("economy.compensations", description: "Confirmed cross-store refunds.");
        _economyRefusals = _meter.CreateCounter<long>("economy.refusals", description: "Economy refusals by bounded machine-readable reason.");
        _economyChangesets = _meter.CreateCounter<long>("economy.changesets", description: "Store changeset responses by side and result.");
        _economyDeliveries = _meter.CreateCounter<long>("economy.deliveries.applied", description: "Deliveries newly applied to a character, excluding replays.");
        _meter.CreateObservableGauge("economy.outbox.pending",
            () => new Measurement<long>(Interlocked.Read(ref _economyOutboxPending), _mapTags),
            description: "Pending and debited economy operations, refreshed by the reconciler.");

        _meter.CreateObservableGauge(
            "gameserver.handshakes.pending",
            ObservePendingHandshakes,
            description: "Accepted transports that have not completed the join handshake. " +
                         "Bounded by GAMESERVER_MAX_PENDING_HANDSHAKES and outside " +
                         "players_online, which counts only authenticated connections.");

        // Per-group instruments. One instrument with a `group` label rather than three
        // named instruments: the groups are configuration (SIM_*_HZ), so a metric name that
        // encoded the group would have to change if a group were ever renamed, and a
        // dashboard cannot sum across differently-named series. The TagLists are pre-built
        // per group for the same reason every other TagList here is — no allocation on the
        // tick thread.
        _groupDuration = _meter.CreateHistogram<double>(
            GroupDurationInstrument,
            unit: "s",
            description: "Wall-clock duration of one run of a simulation group, labelled by group.");

        _groupRuns = _meter.CreateCounter<long>(
            "gameserver.sim.group.runs",
            description: "Times a simulation group has run, labelled by group. The ratio " +
                         "between groups is the configured rate ratio, so a drift here is a " +
                         "scheduler bug rather than a load symptom.");

        _tickOverruns = _meter.CreateCounter<long>(
            "gameserver.tick.overruns",
            description: "Base ticks whose work exceeded the base period. A non-zero rate " +
                         "means the configured SIM_CRITICAL_HZ is not sustainable on this host.");

        _tickTimerFallbacks = _meter.CreateCounter<long>(
            "gameserver.tick.timer_fallbacks",
            description: "Times the Windows high-resolution tick timer failed and the loop " +
                         "reverted to WaitOne + SpinOnce pacing (at most once per tick loop).");

        _backlogDropped = _meter.CreateCounter<long>(
            "gameserver.tick.backlog_dropped",
            description: "Base ticks discarded because the loop fell too far behind wall " +
                         "clock to recover. Simulation time is behind real time by this much.");

        // Gauges, not counters, and that choice is the point: a counter that never
        // increments is ABSENT from /metrics, and "is this server encrypted" must never
        // answer by being missing. An observable gauge's callback runs on every scrape, so
        // these two always report — including, and especially, when they report 0.
        _meter.CreateObservableGauge(
            "gameserver.transport.encrypted",
            ObserveTransportEncrypted,
            description: "1 when packets leave this server as ciphertext, 0 when they are in " +
                         "cleartext. 0 is the DEFAULT (TRANSPORT_KEY defaults to empty, and KCP " +
                         "without a key is cleartext) -- alert on it rather than " +
                         "assuming it. Labelled with the transport and cipher in force.");

        _meter.CreateObservableGauge(
            "gameserver.transport.authenticated",
            ObserveTransportAuthenticated,
            description: "1 when tampering with a packet in flight is detectable. Currently 0 on " +
                         "every supported configuration: the KCP path is AES-CFB with a CRC32, " +
                         "and a CRC32 is linear, not a MAC. Deliberately separate from " +
                         "transport.encrypted so encryption cannot be read as integrity.");

        _meter.CreateObservableGauge(
            "gameserver.snapshots.max_shed_age",
            ObserveMaxShedAge,
            description: "Longest deferral, in snapshots, any entity on any live connection " +
                         "has reached since that connection was opened. High-water mark, so " +
                         "it never falls while a connection lives. The budget schedules " +
                         "strictly oldest-first, so this is bounded by the number of dirty " +
                         "entities in one observer's AOI, not by session length -- a value " +
                         "that keeps climbing means the budget is too small for the crowd.");

        _meter.CreateObservableGauge(
            "gameserver.schema_ahead",
            ObserveSchemaAhead,
            description: "1 when the database schema is ahead of this binary during a rollback, otherwise 0.");

        _meter.CreateObservableGauge(
            "gameserver.players.online",
            ObservePlayersOnline,
            description: "Players currently connected to this server.");

        _meter.CreateObservableGauge(
            "gameserver.connections",
            ObserveConnectionCount,
            description: "Connections registered on this server — the set the snapshot " +
                         "broadcast iterates, and therefore what snapshot bandwidth is " +
                         "paid per. Deliberately distinct from players_online, which is an " +
                         "independently balanced counter and not derived from this set: the " +
                         "two disagreeing is the signal that one of them is lying (#401).");

        _meter.CreateObservableGauge(
            "gameserver.entities",
            ObserveEntities,
            description: "Entities currently present in the world.");

        // KCP listener counters. Observable rather than pushed: the listener owns the
        // numbers (it sits below the layer that holds a GameMetrics), and every one of them
        // must be present on /metrics from the first scrape, including at zero.
        _meter.CreateObservableGauge(
            "gameserver.kcp.sessions",
            ObserveKcpSessionsLive,
            description: "KCP sessions in the listener's table, pre-authentication included. " +
                         "Bounded by GAMESERVER_KCP_MAX_SESSIONS.");
        _meter.CreateObservableCounter(
            "gameserver.kcp.sessions.created",
            ObserveKcpSessionsCreated,
            description: "KCP sessions opened (a PUSH sn=0 from a new endpoint or a new conversation).");
        _meter.CreateObservableCounter(
            "gameserver.kcp.sessions.rejected",
            ObserveKcpSessionsRejected,
            description: "New KCP sessions refused before any state was created, labelled by reason: " +
                         "global_cap, per_ip_cap, rate (new-session token bucket) or backlog (accept queue full).");
        _meter.CreateObservableCounter(
            "gameserver.kcp.sessions.closed",
            ObserveKcpSessionsClosed,
            description: "KCP sessions closed by the transport itself, labelled by reason: idle (no " +
                         "datagram within the idle timeout), dead_link (retransmission limit) or " +
                         "slow_consumer (send queue past its hard limit).");
        _meter.CreateObservableCounter(
            "gameserver.kcp.datagrams.dropped",
            ObserveKcpDatagramsDropped,
            description: "Inbound UDP datagrams dropped by the KCP listener, labelled by reason: oversize " +
                         "(over 1500 bytes), undersize, rate (per-session token bucket), bad_crypto, fec, " +
                         "no_session (not a session opener from an unknown endpoint), conv_mismatch, malformed.");
        _meter.CreateObservableCounter(
            "gameserver.kcp.writes.rejected",
            ObserveKcpWritesRejected,
            description: "Application frames KCP could not carry (larger than the maximum message size); " +
                         "each one closes its session.");
        _meter.CreateObservableCounter(
            "gameserver.kcp.datagrams.received",
            ObserveKcpDatagramsReceived,
            description: "UDP datagrams the listener's receive thread took off the socket (handled or dropped).");
        _meter.CreateObservableCounter(
            "gameserver.kcp.receive.busy.seconds",
            ObserveKcpReceiveBusySeconds,
            description: "Time the single KCP receive thread spent handling datagrams. Its rate is that " +
                         "thread's utilisation; every session shares it, and near 1.0 the kernel drops " +
                         "datagrams (UDP RcvbufErrors) on every connection at once.");
        _meter.CreateObservableCounter(
            "gameserver.kcp.segments.retransmitted",
            ObserveKcpSegmentsRetransmitted,
            description: "KCP segments sent more than once (fast, early and timeout retransmissions), " +
                         "all sessions, closed ones included. Rising while inbound drops stay flat means " +
                         "loss or ACK delay on the path, not in the process (#473).");
        _meter.CreateObservableCounter(
            "gameserver.kcp.retransmits",
            ObserveKcpRetransmits,
            description: "KCP retransmissions split by kind: fast (duplicate-ACK evidence, fast and early " +
                         "retransmits) or timeout (RTO expiry). All sessions, closed ones included. The " +
                         "sum equals gameserver_kcp_segments_retransmitted_total (#473).");

        // 1 Hz KCP session sample (#473), folded over live connections by KcpCounterSampler on
        // its own thread. These callbacks read the published sample only: a scrape never takes
        // a KCP session lock for them. Per-connection values are on /status, never labels here.
        _meter.CreateObservableGauge(
            "gameserver.kcp.snd_queue_max",
            () => new Measurement<int>(KcpSample.SndQueueMax, _mapTags),
            description: "Largest KCP snd_queue (segments accepted but outside the send window, never " +
                         "sent) over live sessions, at the latest 1 Hz sample. Above 0 means a window stall.");
        _meter.CreateObservableGauge(
            "gameserver.kcp.snd_buf_max",
            () => new Measurement<int>(KcpSample.SndBufMax, _mapTags),
            description: "Largest KCP snd_buf (segments inside the send window, not yet removed by una) " +
                         "over live sessions, at the latest 1 Hz sample.");
        _meter.CreateObservableGauge(
            "gameserver.kcp.unacked_max",
            () => new Measurement<int>(KcpSample.UnackedMax, _mapTags),
            description: "Largest count of sent KCP segments waiting for an ACK over live sessions, at the " +
                         "latest 1 Hz sample.");
        _meter.CreateObservableGauge(
            "gameserver.kcp.rto_max_ms",
            () => new Measurement<int>(KcpSample.RtoMaxMs, _mapTags),
            description: "Largest KCP retransmission timeout, in ms, over live sessions, at the latest 1 Hz sample.");
        _meter.CreateObservableGauge(
            "gameserver.kcp.srtt_max_ms",
            () => new Measurement<int>(KcpSample.SrttMaxMs, _mapTags),
            description: "Largest server-measured smoothed RTT, in ms, over live sessions, at the latest 1 Hz sample.");
        _meter.CreateObservableGauge(
            "gameserver.kcp.srtt_avg_ms",
            () => new Measurement<double>(KcpSample.SrttAvgMs, _mapTags),
            description: "Mean server-measured smoothed RTT, in ms, over live sessions that have measured " +
                         "one, at the latest 1 Hz sample; 0 when none has.");
        _meter.CreateObservableGauge(
            "gameserver.kcp.rmt_wnd_min",
            () => new Measurement<int>(KcpSample.RemoteWindowMin, _mapTags),
            description: "Smallest receive window, in segments, a peer advertises over live sessions, at the " +
                         "latest 1 Hz sample; -1 with no session. 0 means a client stopped reading.");

        _meter.CreateObservableGauge(
            "gameserver.achieved_tick_hz",
            ObserveAchievedTickHz,
            description: "Measured base-tick rate over the last window, from the MONOTONIC " +
                         "clock. Compare with the configured SIM_CRITICAL_HZ: a healthy " +
                         "server has them equal. Deliberately not derived from wall time — " +
                         "a wall-clock rate on a host with a fast CLOCK_REALTIME reports a " +
                         "healthy loop as slow, which is issue #147. 0 = not measured yet.");

        // Runtime cost, read from the GC and the process at scrape time. A load run needs
        // these beside tick duration: a tick that misses its budget because the collector
        // paused the process looks identical to one that did too much work, and only the
        // pause counter tells them apart. All NativeAOT-safe (System.GC / Environment).
        _meter.CreateObservableCounter(
            "gameserver.gc.collections",
            ObserveGcCollections,
            description: "Garbage collections since process start, labelled by generation (0, 1, 2).");
        _meter.CreateObservableCounter(
            "gameserver.gc.allocated.bytes",
            () => new Measurement<long>(GC.GetTotalAllocatedBytes(false), _mapTagArray),
            description: "Bytes allocated on the managed heap since process start. Its rate during a " +
                         "run is the allocation pressure the hot paths are meant to keep near zero.");
        _meter.CreateObservableCounter(
            "gameserver.gc.pause.seconds",
            () => new Measurement<double>(GC.GetTotalPauseDuration().TotalSeconds, _mapTagArray),
            description: "Total time the runtime paused the process for garbage collection since start. " +
                         "Every second here is a second the tick thread could not run.");
        _meter.CreateObservableGauge(
            "gameserver.gc.heap.bytes",
            () => new Measurement<long>(GC.GetGCMemoryInfo().HeapSizeBytes, _mapTagArray),
            description: "Managed heap size after the last collection.");
        _meter.CreateObservableCounter(
            "gameserver.process.cpu.seconds",
            ObserveProcessCpuSeconds,
            description: "CPU time (user + system) this process has used since start, all threads.");
        _meter.CreateObservableGauge(
            "gameserver.process.working_set.bytes",
            () => new Measurement<long>(Environment.WorkingSet, _mapTagArray),
            description: "Physical memory mapped to the process (resident set).");
    }

    /// <summary>
    /// The base tag set {map_id, game} plus one more label. The only place a derived tag
    /// set is built, so no instrument can drop a base label. A <see cref="TagList"/> of up
    /// to eight tags is stored inline, so this does not touch the managed heap.
    /// </summary>
    private TagList With(string key, object? value)
    {
        var tags = new TagList(_baseTags);
        tags.Add(key, value);
        return tags;
    }

    private Measurement<double> ObserveProcessCpuSeconds()
    {
        using var self = System.Diagnostics.Process.GetCurrentProcess();
        return new Measurement<double>(self.TotalProcessorTime.TotalSeconds, _mapTagArray);
    }

    private IEnumerable<Measurement<long>> ObserveGcCollections()
    {
        for (int gen = 0; gen <= GC.MaxGeneration; gen++)
        {
            TagList tags = With("generation", gen.ToString(System.Globalization.CultureInfo.InvariantCulture));
            yield return new Measurement<long>(GC.CollectionCount(gen), in tags);
        }
    }

    /// <summary>
    /// Register the callback used by the <c>gameserver_entities</c> gauge.
    /// The callback runs on the scrape thread, never on the tick thread.
    /// </summary>
    public void SetEntityCountProvider(Func<int> provider) => _entityCountProvider = provider;

    /// <summary>
    /// Register the callback used by the <c>gameserver_achieved_tick_hz</c> gauge.
    /// Runs on the scrape thread, never on the tick thread — the tick loop only ever writes
    /// the value, it never formats or exports it.
    /// </summary>
    public void SetAchievedTickHzProvider(Func<double> provider) => _achievedTickHzProvider = provider;

    private Func<double>? _achievedTickHzProvider;

    private Measurement<double> ObserveAchievedTickHz()
        => new(_achievedTickHzProvider?.Invoke() ?? 0d, _mapTags);

    /// <summary>Record the duration of one tick, in seconds.</summary>
    public void RecordTickDuration(double seconds) => _tickDuration.Record(seconds, _mapTags);

    /// <summary>
    /// Record the duration of one tick from a <see cref="Stopwatch.GetTimestamp"/> pair.
    /// </summary>
    public void RecordTickDuration(long startTimestamp, long endTimestamp)
        => RecordTickDuration((endTimestamp - startTimestamp) / (double)Stopwatch.Frequency);

    /// <summary>
    /// Record one run of a simulation group, from a <see cref="Stopwatch.GetTimestamp"/>
    /// pair. Increments the group's run counter as well, so the ratio between groups is
    /// observable without deriving it from the histogram count.
    /// </summary>
    public void RecordGroupRun(GameServer.Server.SimulationGroup group, long startTimestamp, long endTimestamp)
    {
        double seconds = (endTimestamp - startTimestamp) / (double)Stopwatch.Frequency;
        TagList tags = TagsFor(group);
        _groupDuration.Record(seconds, tags);
        _groupRuns.Add(1, tags);
    }

    /// <summary>Record a base tick whose work exceeded the base period.</summary>
    public void RecordTickOverrun() => _tickOverruns.Add(1, _mapTags);

    /// <summary>Record the tick sleeper reverting from the high-resolution timer.</summary>
    public void RecordTickTimerFallback() => _tickTimerFallbacks.Add(1, _mapTags);

    /// <summary>Record base ticks dropped because the loop could not catch up.</summary>
    public void RecordTickBacklogDropped(long ticks)
    {
        if (ticks > 0) _backlogDropped.Add(ticks, _mapTags);
    }

    private TagList TagsFor(GameServer.Server.SimulationGroup group) => group switch
    {
        GameServer.Server.SimulationGroup.Critical => _criticalTags,
        GameServer.Server.SimulationGroup.World => _worldTags,
        _ => _backgroundTags,
    };

    /// <summary>Record how many queued inputs a tick applied.</summary>
    public void RecordProcessedInputs(int count)
    {
        if (count > 0) _processedInputs.Add(count, _mapTags);
    }

    /// <summary>
    /// Record snapshots STAGED for connections during a tick.
    /// </summary>
    /// <remarks>
    /// Staged, not written to a socket, and the difference is not academic: a gather that
    /// finds the previous one still unclaimed replaces it, and that tick's frame is never
    /// sent. Measured against a live client, the server staged 15/s while the client
    /// measured 14.2/s arriving. Pair this with
    /// <see cref="RecordSnapshotsCoalesced"/> before concluding a client is losing frames.
    /// </remarks>
    public void RecordSnapshotsSent(int count)
    {
        if (count > 0) _snapshotsSent.Add(count, _mapTags);
    }

    /// <summary>
    /// Record staged snapshots that were replaced before the write task claimed them.
    /// </summary>
    public void RecordSnapshotsCoalesced(long count)
    {
        if (count > 0) _snapshotsCoalesced.Add(count, _mapTags);
    }

    /// <summary>
    /// Record one tick's downlink-budget activity: bytes on the wire, entity updates and
    /// despawns the budget deferred, and the longest deferral seen so far.
    /// </summary>
    /// <remarks>
    /// One call, not four, because these are read together or not at all. Bytes without
    /// shedding is a link that is fine; shedding without bytes is meaningless; and the
    /// deferral age is what separates "the cap is doing its job" from "a client is falling
    /// permanently behind". The lesson this codebase keeps relearning is that a check
    /// nobody reads is not a check -- so these also surface on <c>/status</c>, not only in
    /// a Prometheus scrape.
    /// </remarks>
    /// <summary>
    /// Records this tick's gather sizes: the total across viewers, and the largest single
    /// viewer's.
    /// </summary>
    /// <remarks>
    /// The maximum is kept as well as the total because an average hides the case that
    /// matters — one client with an empty view among many full ones, which is exactly the
    /// shape an anchor or interest bug makes.
    /// </remarks>
    public void RecordSnapshotGather(long entitiesGathered, int maxGather)
    {
        if (entitiesGathered > 0)
        {
            _snapshotEntitiesGathered.Add(entitiesGathered, _mapTags);
            Interlocked.Add(ref _snapshotEntitiesGatheredTotal, entitiesGathered);
        }
        if (maxGather > Volatile.Read(ref _maxGather)) Volatile.Write(ref _maxGather, maxGather);
    }

    /// <summary>Entities gathered into viewers' areas of interest since process start.</summary>
    public long SnapshotEntitiesGathered => Interlocked.Read(ref _snapshotEntitiesGatheredTotal);

    /// <summary>Largest single-viewer gather observed on this server.</summary>
    public int MaxGather => Volatile.Read(ref _maxGather);

    /// <summary>
    /// Records viewer gathers skipped this tick for want of a resolvable anchor (#385).
    /// </summary>
    public void RecordSnapshotAnchorMissing(long count)
    {
        if (count <= 0) return;
        _snapshotAnchorMissing.Add(count, _mapTags);
        Interlocked.Add(ref _snapshotAnchorMissingTotal, count);
    }

    public void RecordSnapshotBudget(long bytes, long entitiesShed, long removalsDeferred, int maxShedAge)
    {
        if (bytes > 0)
        {
            _snapshotBytes.Add(bytes, _mapTags);
            Interlocked.Add(ref _snapshotBytesTotal, bytes);
        }
        if (entitiesShed > 0)
        {
            _snapshotEntitiesShed.Add(entitiesShed, _mapTags);
            Interlocked.Add(ref _snapshotEntitiesShedTotal, entitiesShed);
        }
        if (removalsDeferred > 0)
        {
            _snapshotRemovalsDeferred.Add(removalsDeferred, _mapTags);
            Interlocked.Add(ref _snapshotRemovalsDeferredTotal, removalsDeferred);
        }
        if (maxShedAge > Volatile.Read(ref _maxShedAge)) Volatile.Write(ref _maxShedAge, maxShedAge);
    }

    private int _maxShedAge;
    private int _maxStateAge;
    private int _maxUpdateGap;
    private long _snapshotDeferredByIntervalTotal;
    private long _snapshotBytesTotal;
    private long _snapshotEntitiesShedTotal;
    private long _snapshotAnchorMissingTotal;
    private long _snapshotEntitiesGatheredTotal;
    private int _maxGather;
    private long _snapshotRemovalsDeferredTotal;

    /// <summary>Snapshot bytes written to sockets since start. Mirrors the counter for <c>/status</c>.</summary>
    public long SnapshotBytes => Interlocked.Read(ref _snapshotBytesTotal);

    /// <summary>Entity updates deferred by the downlink budget since start.</summary>
    public long SnapshotEntitiesShed => Interlocked.Read(ref _snapshotEntitiesShedTotal);

    /// <summary>
    /// Viewer gathers skipped because the viewer's own entity could not be resolved.
    /// </summary>
    /// <remarks>
    /// Non-zero briefly around join and despawn is normal. Sustained growth means a
    /// connection has outlived its entity and is being sent nothing — which before #385
    /// instead centred its area of interest on the world origin and sent it a plausible
    /// view of somewhere else entirely.
    /// </remarks>
    public long SnapshotAnchorMissing => Interlocked.Read(ref _snapshotAnchorMissingTotal);

    /// <summary>Despawn notifications deferred by the downlink budget since start.</summary>
    public long SnapshotRemovalsDeferred => Interlocked.Read(ref _snapshotRemovalsDeferredTotal);

    /// <summary>Longest snapshot deferral observed on this server (see <see cref="RecordSnapshotBudget"/>).</summary>
    public int MaxShedAge => Volatile.Read(ref _maxShedAge);

    private Measurement<int> ObserveMaxShedAge() => new(Volatile.Read(ref _maxShedAge), _mapTags);

    /// <summary>Entity updates withheld by the replication schedule since process start.</summary>
    public long SnapshotDeferredByInterval => Interlocked.Read(ref _snapshotDeferredByIntervalTotal);

    /// <summary>Longest schedule deferral, in BASE ticks (not world ticks), observed on this server.</summary>
    public int MaxStateAge => Volatile.Read(ref _maxStateAge);

    private Measurement<int> ObserveMaxStateAge() => new(Volatile.Read(ref _maxStateAge), _mapTags);

    /// <summary>
    /// Longest owed-update wait, in milliseconds, from any deferral source combined
    /// (see <c>SnapshotDeltaState.MaxUpdateGap</c>, which counts base ticks).
    /// </summary>
    public int MaxUpdateGapMs => Volatile.Read(ref _maxUpdateGap);

    private Measurement<int> ObserveMaxUpdateGap() => new(Volatile.Read(ref _maxUpdateGap), _mapTags);

    /// <summary>Record one tick's worth of replication-schedule deferrals.</summary>
    public void RecordSnapshotSchedule(long deferredByInterval, int maxStateAge, int maxUpdateGapMs = 0)
    {
        if (maxUpdateGapMs > Volatile.Read(ref _maxUpdateGap)) Volatile.Write(ref _maxUpdateGap, maxUpdateGapMs);
        if (deferredByInterval > 0)
        {
            _snapshotDeferredByInterval.Add(deferredByInterval, _mapTags);
            Interlocked.Add(ref _snapshotDeferredByIntervalTotal, deferredByInterval);
        }
        if (maxStateAge > Volatile.Read(ref _maxStateAge)) Volatile.Write(ref _maxStateAge, maxStateAge);
    }

    private TagList _transportTags;
    private volatile bool _transportEncrypted;
    private volatile bool _transportAuthenticated;

    /// <summary>
    /// Publish the transport confidentiality posture, once, at startup.
    /// </summary>
    /// <remarks>
    /// Called from the composition root because the posture is configuration, not something
    /// the server discovers. The tag set is built here rather than in the constructor
    /// because the transport and cipher are not known until it is called; both are constant
    /// for the process lifetime, so cardinality is one series each.
    /// </remarks>
    public void SetTransportPosture(string transport, string cipher, bool encrypted, bool authenticated)
    {
        TagList tags = With("transport", transport);
        tags.Add("cipher", cipher);
        _transportTags = tags;
        _transportEncrypted = encrypted;
        _transportAuthenticated = authenticated;
    }

    private Measurement<int> ObserveTransportEncrypted()
        => new(_transportEncrypted ? 1 : 0, _transportTags);

    private Measurement<int> ObserveTransportAuthenticated()
        => new(_transportAuthenticated ? 1 : 0, _transportTags);

    // ── KCP listener ─────────────────────────────────────────────────────────

    private Func<GameServer.Net.Transport.KcpListenerStats?>? _kcpStatsProvider;

    /// <summary>
    /// Register the KCP listener whose counters the <c>gameserver_kcp_*</c> instruments
    /// report. Called once the listener is bound; until then they report zero.
    /// </summary>
    public void SetKcpStatsProvider(Func<GameServer.Net.Transport.KcpListenerStats?> provider)
        => _kcpStatsProvider = provider;

    private GameServer.Net.Transport.KcpListenerStats? KcpStats => _kcpStatsProvider?.Invoke();

    private GameServer.Diagnostics.KcpCounterSampler? _kcpSampler;

    /// <summary>
    /// Register the 1 Hz KCP sampler whose latest sample the <c>gameserver_kcp_*_max</c>,
    /// <c>_avg</c> and <c>_min</c> gauges report. Until then they report the empty sample
    /// (0, and -1 for the window minimum).
    /// </summary>
    public void SetKcpSampler(GameServer.Diagnostics.KcpCounterSampler? sampler) => _kcpSampler = sampler;

    private GameServer.Diagnostics.KcpSampleAggregates KcpSample =>
        _kcpSampler?.LatestAggregates ?? GameServer.Diagnostics.KcpSampleAggregates.Empty;

    private IEnumerable<Measurement<long>> ObserveKcpRetransmits()
    {
        var s = KcpStats;
        return
        [
            new(s?.FastRetransmits ?? 0, With("kind", "fast")),
            new(s?.TimeoutRetransmits ?? 0, With("kind", "timeout")),
        ];
    }

    private TagList KcpTags(string reason) => With("reason", reason);

    private Measurement<int> ObserveKcpSessionsLive() => new(KcpStats?.SessionsLive ?? 0, _mapTags);

    private Measurement<long> ObserveKcpSessionsCreated() => new(KcpStats?.SessionsCreated ?? 0, _mapTags);

    private Measurement<long> ObserveKcpWritesRejected() => new(KcpStats?.WritesRejected ?? 0, _mapTags);
    private Measurement<long> ObserveKcpDatagramsReceived() => new(KcpStats?.DatagramsReceived ?? 0, _mapTags);
    private Measurement<long> ObserveKcpSegmentsRetransmitted() => new(KcpStats?.SegmentsRetransmitted ?? 0, _mapTags);
    private Measurement<double> ObserveKcpReceiveBusySeconds() =>
        new((KcpStats?.ReceiveBusyTicks ?? 0) / (double)System.Diagnostics.Stopwatch.Frequency, _mapTags);

    // Scrape-thread callbacks: allocating the measurement array here is fine, nothing
    // on the tick path ever runs them.
    private IEnumerable<Measurement<long>> ObserveKcpSessionsRejected()
    {
        var s = KcpStats;
        return
        [
            new(s?.SessionsRejectedGlobalCap ?? 0, KcpTags("global_cap")),
            new(s?.SessionsRejectedPerIpCap ?? 0, KcpTags("per_ip_cap")),
            new(s?.SessionsRejectedRate ?? 0, KcpTags("rate")),
            new(s?.SessionsRejectedBacklog ?? 0, KcpTags("backlog")),
        ];
    }

    private IEnumerable<Measurement<long>> ObserveKcpSessionsClosed()
    {
        var s = KcpStats;
        return
        [
            new(s?.SessionsClosedIdle ?? 0, KcpTags("idle")),
            new(s?.SessionsClosedDeadLink ?? 0, KcpTags("dead_link")),
            new(s?.SessionsClosedSlowConsumer ?? 0, KcpTags("slow_consumer")),
        ];
    }

    private IEnumerable<Measurement<long>> ObserveKcpDatagramsDropped()
    {
        var s = KcpStats;
        return
        [
            new(s?.DatagramsDroppedOversize ?? 0, KcpTags("oversize")),
            new(s?.DatagramsDroppedUndersize ?? 0, KcpTags("undersize")),
            new(s?.DatagramsDroppedRate ?? 0, KcpTags("rate")),
            new(s?.DatagramsDroppedBadCrypto ?? 0, KcpTags("bad_crypto")),
            new(s?.DatagramsDroppedFec ?? 0, KcpTags("fec")),
            new(s?.DatagramsDroppedNoSession ?? 0, KcpTags("no_session")),
            new(s?.DatagramsDroppedConvMismatch ?? 0, KcpTags("conv_mismatch")),
            new(s?.DatagramsDroppedMalformed ?? 0, KcpTags("malformed")),
        ];
    }

    /// <summary>
    /// Record snapshot frames actually written to sockets.
    /// </summary>
    /// <remarks>
    /// The only server figure comparable with what a client counts arriving.
    /// </remarks>
    public void RecordSnapshotFramesWritten(long count)
    {
        if (count > 0) _snapshotFramesWritten.Add(count, _mapTags);
    }

    /// <summary>
    /// Record a client asking for a full keyframe (<c>MsgResync</c>).
    /// </summary>
    /// <remarks>
    /// A client only sends this when it cannot reconstruct state from the delta
    /// stream. Since entity-id interning shipped, the most likely cause is a
    /// snapshot referencing an entity handle the client has no binding for — the
    /// two ends disagreeing about the interning table. See docs/METRICS.md for
    /// how to read a rising rate.
    /// </remarks>
    public void RecordResyncRequested() => _resyncsRequested.Add(1, _mapTags);

    /// <summary>
    /// Record one duplicate-login kick. Also mirrored into
    /// <see cref="PlayersKicked"/> so <c>/status</c> and tests can read the count
    /// without a metrics scrape — the same dual-surface pattern as
    /// <c>RedisEventStream.Dropped</c>.
    /// </summary>
    public void RecordPlayerKicked()
    {
        Interlocked.Increment(ref _playersKickedCount);
        _playersKicked.Add(1, _mapTags);
    }

    private long _playersKickedCount;

    /// <summary>Duplicate-login kicks executed since start (see <see cref="RecordPlayerKicked"/>).</summary>
    public long PlayersKicked => Interlocked.Read(ref _playersKickedCount);

    /// <summary>
    /// Record a successful player save. Mirrored into <see cref="PlayerSavesOk"/> for the
    /// same reason as <see cref="RecordPlayerKicked"/>: a <see cref="Counter{T}"/> is
    /// write-only, so without the mirror the save outcome is readable only by scraping
    /// <c>/metrics</c>. That is precisely how a 90% failure rate stayed invisible on a dev
    /// box for 7.8 hours (#402) — nothing scrapes it there, and <c>/status</c>, which
    /// people do open, did not carry it.
    /// </summary>
    public void RecordPlayerSaveOk()
    {
        Interlocked.Increment(ref _playerSavesOkCount);
        _playerSaves.Add(1, _saveOkTags);
    }

    /// <summary>Record a failed player save. Mirrored into <see cref="PlayerSavesError"/>.</summary>
    public void RecordPlayerSaveError()
    {
        Interlocked.Increment(ref _playerSavesErrorCount);
        _playerSaves.Add(1, _saveErrorTags);
    }

    private long _playerSavesOkCount;
    private long _playerSavesErrorCount;
    private long _playerSaveRetryCount;
    private long _playerSavesFailedCount;

    /// <summary>Record an additional removal-save attempt after a failed attempt.</summary>
    public void RecordPlayerSaveRetry()
    {
        Interlocked.Increment(ref _playerSaveRetryCount);
        _playerSaveRetries.Add(1, _mapTags);
    }

    /// <summary>Record one removal save that exhausted its attempt budget.</summary>
    public void RecordPlayerSaveFailed()
    {
        Interlocked.Increment(ref _playerSavesFailedCount);
        _playerSavesFailed.Add(1, _mapTags);
    }

    /// <summary>Removal-save retry attempts since process start.</summary>
    public long PlayerSaveRetries => Interlocked.Read(ref _playerSaveRetryCount);

    /// <summary>Removal saves abandoned after the last attempt since process start.</summary>
    public long PlayerSavesFailed => Interlocked.Read(ref _playerSavesFailedCount);

    /// <summary>Player save attempts that succeeded since process start.</summary>
    public long PlayerSavesOk => Interlocked.Read(ref _playerSavesOkCount);

    /// <summary>Player save attempts that threw since process start.</summary>
    public long PlayerSavesError => Interlocked.Read(ref _playerSavesErrorCount);

    /// <summary>
    /// Failed share of all player save attempts since start, in <c>[0,1]</c>; <c>0</c>
    /// when nothing has been attempted yet.
    ///
    /// <para>Read the pair, not just this ratio, before concluding anything: the counters
    /// are cumulative over process lifetime, so a store that is down <em>right now</em>
    /// drives this towards 1 without bound while <see cref="PlayerSavesOk"/> stays frozen
    /// at whatever it reached before the outage. A high lifetime ratio therefore does not
    /// distinguish "failing steadily" from "was fine, then the database went away and
    /// never came back" — which was the actual answer in #402.</para>
    /// </summary>
    public double PlayerSaveErrorRatio
    {
        get
        {
            long ok = PlayerSavesOk;
            long err = PlayerSavesError;
            long total = ok + err;
            return total == 0 ? 0d : (double)err / total;
        }
    }

    /// <summary>
    /// Record a published game event of the given type. The tag set is the base set plus
    /// <c>type</c>, built as a <see cref="TagList"/> struct, so no heap allocation.
    /// </summary>
    public void RecordEventPublished(string type)
    {
        TagList tags = With("type", type);
        _eventsPublished.Add(1, tags);
    }

    /// <summary>Record an event dropped by the bounded publish queue (oldest-first).</summary>
    public void RecordEventDropped() => _eventsDropped.Add(1, _mapTags);

    /// <summary>Record an event dropped after exhausting the publish retry budget.</summary>
    public void RecordEventPublishFailure() => _eventPublishFailures.Add(1, _mapTags);

    /// <summary>
    /// Record one analytics event handed to the <c>events:analytics</c> stream. Allocation-free.
    /// </summary>
    public void RecordAnalyticsPublished() => _analyticsPublished.Add(1, _mapTags);

    /// <summary>
    /// Record one dropped analytics event by reason. Allocation-free: the tag set is pre-built
    /// per reason in the constructor.
    /// </summary>
    /// <param name="reason">The drop reason; an unknown value is ignored.</param>
    public void RecordAnalyticsDropped(GameServer.Events.AnalyticsDropReason reason)
    {
        int i = (int)reason;
        if ((uint)i >= (uint)_analyticsDropTags.Length) return;
        _analyticsDropped.Add(1, _analyticsDropTags[i]);
    }

    // ── Pre-join admission (workspace audit F03) ─────────────────────────────

    private Func<int>? _pendingHandshakesProvider;
    private long _handshakesRejectedPoolFull;
    private long _handshakesRejectedTimeout;
    private long _handshakesRejectedMalformed;
    private long _handshakesRejectedProtocolVersion;
    private long _unversionedHandshakeCount;
    private long _handshakesRejectedSglVersion;
    private long _sglUnidentifiedHandshakeCount;
    private long _sglMismatchWarnedCount;

    /// <summary>
    /// Register the callback used by the <c>gameserver_handshakes_pending</c> gauge:
    /// accepted transports that have not completed the join handshake. Separate from
    /// <c>players_online</c> on purpose — these are sockets outside the capacity limit,
    /// which is exactly why they need their own number.
    /// </summary>
    public void SetPendingHandshakesProvider(Func<int> provider) => _pendingHandshakesProvider = provider;

    private Measurement<int> ObservePendingHandshakes()
        => new(_pendingHandshakesProvider?.Invoke() ?? 0, _mapTags);

    private Func<int>? _connectionCountProvider;

    /// <summary>
    /// Register the callback used by the <c>gameserver_connections</c> gauge: connections
    /// registered in the ConnectionManager, which is the set the snapshot broadcast
    /// iterates. Separate from <c>players_online</c> on purpose — see the gauge's
    /// description and <see cref="ConnectionCount"/>.
    /// </summary>
    public void SetConnectionCountProvider(Func<int> provider) => _connectionCountProvider = provider;

    /// <summary>
    /// Connections registered on this server, or 0 when no provider has been registered.
    /// Read by <c>/status</c> so the number there and the number in a scrape come from the
    /// same place.
    /// </summary>
    public int ConnectionCount => _connectionCountProvider?.Invoke() ?? 0;

    private Measurement<int> ObserveConnectionCount()
        => new(_connectionCountProvider?.Invoke() ?? 0, _mapTags);

    /// <summary>
    /// Record a handshake refused before authentication. Mirrored into the
    /// <c>HandshakesRejected*</c> properties so <c>/status</c> and tests can read the
    /// counts without a metrics scrape.
    /// </summary>
    public void RecordHandshakeRejected(HandshakeRejectReason reason)
    {
        switch (reason)
        {
            case HandshakeRejectReason.PoolFull:
                Interlocked.Increment(ref _handshakesRejectedPoolFull);
                _handshakesRejected.Add(1, _handshakePoolFullTags);
                break;
            case HandshakeRejectReason.Timeout:
                Interlocked.Increment(ref _handshakesRejectedTimeout);
                _handshakesRejected.Add(1, _handshakeTimeoutTags);
                break;
            case HandshakeRejectReason.ProtocolVersion:
                Interlocked.Increment(ref _handshakesRejectedProtocolVersion);
                _handshakesRejected.Add(1, _handshakeProtocolVersionTags);
                break;
            case HandshakeRejectReason.SglVersion:
                Interlocked.Increment(ref _handshakesRejectedSglVersion);
                _handshakesRejected.Add(1, _handshakeSglVersionTags);
                break;
            default:
                Interlocked.Increment(ref _handshakesRejectedMalformed);
                _handshakesRejected.Add(1, _handshakeMalformedTags);
                break;
        }
    }

    /// <summary>Accepted transports closed because the pending-handshake pool was full.</summary>
    public long HandshakesRejectedPoolFull => Interlocked.Read(ref _handshakesRejectedPoolFull);

    /// <summary>Handshakes that did not deliver a complete join frame before the deadline.</summary>
    public long HandshakesRejectedTimeout => Interlocked.Read(ref _handshakesRejectedTimeout);

    /// <summary>Handshakes whose first frame was not a well-formed <c>MsgJoinToken</c>.</summary>
    public long HandshakesRejectedMalformed => Interlocked.Read(ref _handshakesRejectedMalformed);

    /// <summary>Handshakes refused for an unsupported wire protocol version.</summary>
    public long HandshakesRejectedProtocolVersion => Interlocked.Read(ref _handshakesRejectedProtocolVersion);

    /// <summary>Clients admitted without advertising a wire protocol version.</summary>
    public long UnversionedHandshakes => Interlocked.Read(ref _unversionedHandshakeCount);

    /// <summary>
    /// Handshakes refused with <c>sgl_version_mismatch</c>: a different SGL id under the
    /// refuse policy, or none while <c>GAMESERVER_REQUIRE_SGL_ID=1</c>.
    /// </summary>
    public long HandshakesRejectedSglVersion => Interlocked.Read(ref _handshakesRejectedSglVersion);

    /// <summary>Clients admitted without advertising an SGL content id.</summary>
    public long SglUnidentifiedHandshakes => Interlocked.Read(ref _sglUnidentifiedHandshakeCount);

    /// <summary>Clients admitted with a different SGL id because <c>GAMESERVER_SGL_MISMATCH=warn</c>.</summary>
    public long SglMismatchWarnedHandshakes => Interlocked.Read(ref _sglMismatchWarnedCount);

    /// <summary>Record one client admitted without advertising an SGL content id.</summary>
    public void RecordSglUnidentifiedHandshake()
    {
        Interlocked.Increment(ref _sglUnidentifiedHandshakeCount);
        _sglUnidentifiedHandshakes.Add(1, _mapTags);
    }

    /// <summary>Record one client admitted with a mismatched SGL id under the warn policy.</summary>
    public void RecordSglMismatchWarned()
    {
        Interlocked.Increment(ref _sglMismatchWarnedCount);
        _sglMismatchWarnedHandshakes.Add(1, _mapTags);
    }

    // ── The Nakama reward path (ADR-24 §8.1) ─────────────────────────────────

    private long _rewardsGranted;
    private long _rewardsNotGranted;

    /// <summary>
    /// Record Nakama's answer to one <c>reward_kills</c> batch.
    /// </summary>
    /// <remarks>
    /// <para>
    /// Recorded on <b>every</b> answer including the successful one, because a failure
    /// counter with no denominator cannot distinguish "the hop is broken" from "nobody
    /// killed anything". A rate of non-granted answers is only meaningful against the
    /// rate of granted ones.
    /// </para>
    /// <para>
    /// <c>Partial</c>, <c>NotGranted</c> and <c>Unknown</c> are all counted as not
    /// granted for the summary property, and <c>TooLarge</c> is <b>not</b> — that one
    /// is the batcher's own splitting working as designed, and folding it in would give
    /// the alert a routine background rate to hide in.
    /// </para>
    /// </remarks>
    public void RecordNakamaRewardOutcome(Nakama.KillRewardOutcome outcome)
    {
        switch (outcome)
        {
            case Nakama.KillRewardOutcome.Granted:
                Interlocked.Increment(ref _rewardsGranted);
                _nakamaRewardOutcomes.Add(1, _rewardGrantedTags);
                break;
            case Nakama.KillRewardOutcome.Partial:
                Interlocked.Increment(ref _rewardsNotGranted);
                _nakamaRewardOutcomes.Add(1, _rewardPartialTags);
                break;
            case Nakama.KillRewardOutcome.TooLarge:
                _nakamaRewardOutcomes.Add(1, _rewardTooLargeTags);
                break;
            case Nakama.KillRewardOutcome.Unknown:
                Interlocked.Increment(ref _rewardsNotGranted);
                _nakamaRewardOutcomes.Add(1, _rewardUnknownTags);
                break;
            default:
                Interlocked.Increment(ref _rewardsNotGranted);
                _nakamaRewardOutcomes.Add(1, _rewardNotGrantedTags);
                break;
        }
    }

    /// <summary>reward_kills batches Nakama confirmed. The denominator.</summary>
    public long NakamaRewardsGranted => Interlocked.Read(ref _rewardsGranted);

    /// <summary>
    /// reward_kills batches that did not land on this attempt — partial, not_granted or
    /// unknown. Excludes too_large, which is the batcher splitting as designed.
    /// </summary>
    public long NakamaRewardsNotGranted => Interlocked.Read(ref _rewardsNotGranted);

    /// <summary>
    /// Record one client admitted without advertising a wire protocol version.
    /// </summary>
    public void RecordUnversionedHandshake()
    {
        Interlocked.Increment(ref _unversionedHandshakeCount);
        _unversionedHandshakes.Add(1, _mapTags);
    }

    /// <summary>All pre-authentication handshake rejections, every reason.</summary>
    public long HandshakesRejected
        => HandshakesRejectedPoolFull + HandshakesRejectedTimeout + HandshakesRejectedMalformed
           + HandshakesRejectedProtocolVersion + HandshakesRejectedSglVersion;

    // ── Bounded ingestion (workspace audit F04) ──────────────────────────────

    private long _inputsDroppedConnectionBudget;
    private long _inputsDroppedQueueFull;
    private long _inputsCoalescedCount;
    private long _anomalyAlertCount;
    private long _attackRateViolationCount;
    private readonly long[] _inputsRejectedByReason =
        new long[GameServer.Input.InputRejection.All.Length];
    private long _transfersRejectedCount;

    /// <summary>Record one input dropped at ingest for <paramref name="reason"/>.</summary>
    public void RecordInputDropped(GameServer.World.InputIngestResult reason)
    {
        if (reason == GameServer.World.InputIngestResult.DroppedQueueFull)
        {
            Interlocked.Increment(ref _inputsDroppedQueueFull);
            _inputsDropped.Add(1, _inputQueueFullTags);
        }
        else
        {
            Interlocked.Increment(ref _inputsDroppedConnectionBudget);
            _inputsDropped.Add(1, _inputBudgetTags);
        }
    }

    /// <summary>Record one movement input coalesced in place at ingest (queue did not grow).</summary>
    public void RecordInputCoalesced()
    {
        Interlocked.Increment(ref _inputsCoalescedCount);
        _inputsCoalesced.Add(1, _mapTags);
    }

    /// <summary>Inputs dropped because one connection exhausted its per-tick budget.</summary>
    public long InputsDroppedConnectionBudget => Interlocked.Read(ref _inputsDroppedConnectionBudget);

    /// <summary>Inputs dropped because the world-wide pending queue was full.</summary>
    public long InputsDroppedQueueFull => Interlocked.Read(ref _inputsDroppedQueueFull);

    /// <summary>
    /// Emit an explicit zero for every alarm counter, so each series exists on the scrape
    /// before anything has gone wrong.
    /// </summary>
    /// <remarks>
    /// <para>
    /// <b>Must be called AFTER the MeterProvider is built, and that is the whole point of
    /// this being a separate method.</b> The OTel Prometheus exporter emits an instrument
    /// only once it has recorded a value, so a counter that has never fired is ABSENT
    /// rather than zero — indistinguishable from a broken scrape or a build without the
    /// feature (docs/METRICS.md). These are exactly that kind of counter: absence is the
    /// healthy reading.
    /// </para>
    /// <para>
    /// The first version primed inside the constructor and <b>silently did nothing</b>.
    /// <c>GameMetrics</c> is constructed one line before <c>MetricsEndpoint.TryStart</c>
    /// builds the provider, so those measurements were recorded with nothing subscribed to
    /// the meter and were dropped. It looked correct, it passed its unit tests — which read
    /// the mirrored <c>long</c> fields, not the scrape — and a live <c>/metrics</c> showed
    /// no series at all. Ordering is the entire mechanism here.
    /// </para>
    /// <para>
    /// Only possible because the reason set is a BOUNDED enum: the concrete payoff of not
    /// labelling with the validator's free-form strings.
    /// </para>
    /// </remarks>
    public void PrimeCounters()
    {
        _playerSaveRetries.Add(0, _mapTags);
        _playerSavesFailed.Add(0, _mapTags);
        _economyRetries.Add(0, _mapTags);
        _economyCompensations.Add(0, _mapTags);
        _economyDeliveries.Add(0, _mapTags);
        foreach (string reason in EconomyRefusalReasons) _economyRefusals.Add(0, With("reason", reason));
        foreach (string side in new[] { "account", "character" })
        foreach (string result in new[] { "applied", "replayed", "refused", "unknown" })
            _economyChangesets.Add(0, EconomyChangesetTags(side, result));
        foreach (var reason in GameServer.Input.InputRejection.All)
            _inputsRejected.Add(0, _inputRejectionTags[(int)reason]);
        _messagesRejected.Add(0, _unknownMessageTypeTags);
        _analyticsPublished.Add(0, _mapTags);
        foreach (var reason in GameServer.Events.AnalyticsDropReasons.All)
            _analyticsDropped.Add(0, _analyticsDropTags[(int)reason]);

        _anomalyAlerts.Add(0, _mapTags);
        _attackRateViolations.Add(0, _mapTags);
    }

    /// <summary>Set the schema-ahead rollback gauge (0 or 1).</summary>
    public void SetSchemaAhead(bool ahead) => Volatile.Write(ref _schemaAhead, ahead ? 1 : 0);

    private Measurement<int> ObserveSchemaAhead() => new(Volatile.Read(ref _schemaAhead), _mapTagArray);

    /// <summary>
    /// Record one client input refused by validation.
    /// </summary>
    /// <remarks>
    /// Mirrored into a plain array read by <c>/status</c>, the same dual-surface pattern as
    /// the handshake reject counters -- and for a sharper reason here: these are alarm
    /// counters whose healthy value is zero, and a Prometheus counter at zero is only
    /// visible because of the priming in the constructor. <c>/status</c> publishes them as
    /// plain zeros regardless.
    /// </remarks>
    public void RecordInputRejected(GameServer.Input.InputRejectionReason reason)
    {
        int i = (int)reason;
        if ((uint)i >= (uint)_inputsRejectedByReason.Length) return;

        Interlocked.Increment(ref _inputsRejectedByReason[i]);
        _inputsRejected.Add(1, _inputRejectionTags[i]);
    }

    /// <summary>Record one unsupported client message type. The message remains ignored and the session stays open.</summary>
    public void RecordUnknownMessageType()
    {
        Interlocked.Increment(ref _unknownMessageTypeCount);
        _messagesRejected.Add(1, _unknownMessageTypeTags);
    }

    /// <summary>Unsupported client message types observed since start.</summary>
    public long UnknownMessageTypesRejected => Interlocked.Read(ref _unknownMessageTypeCount);

    /// <summary>
    /// Record one account crossing the input-anomaly alert threshold. Observation only.
    /// </summary>
    public void RecordAnomalyAlert()
    {
        Interlocked.Increment(ref _anomalyAlertCount);
        _anomalyAlerts.Add(1, _mapTags);
    }

    /// <summary>Accounts that have crossed the anomaly alert threshold since start.</summary>
    public long AnomalyAlerts => Interlocked.Read(ref _anomalyAlertCount);

    /// <summary>
    /// Record one account exceeding the accepted-attack rate its cooldown permits.
    /// Observation only -- see <c>Input/AttackRateAudit.cs</c>.
    /// </summary>
    public void RecordAttackRateViolation()
    {
        Interlocked.Increment(ref _attackRateViolationCount);
        _attackRateViolations.Add(1, _mapTags);
    }

    /// <summary>Accounts flagged for exceeding the permitted attack rate since start.</summary>
    public long AttackRateViolations => Interlocked.Read(ref _attackRateViolationCount);

    /// <summary>Inputs refused by validation for one reason.</summary>
    public long InputsRejected(GameServer.Input.InputRejectionReason reason)
    {
        int i = (int)reason;
        return (uint)i < (uint)_inputsRejectedByReason.Length
            ? Interlocked.Read(ref _inputsRejectedByReason[i])
            : 0;
    }

    /// <summary>Inputs refused by validation, every reason.</summary>
    public long InputsRejectedTotal
    {
        get
        {
            long total = 0;
            for (int i = 0; i < _inputsRejectedByReason.Length; i++)
                total += Interlocked.Read(ref _inputsRejectedByReason[i]);
            return total;
        }
    }

    /// <summary>All inputs dropped at ingest, every reason.</summary>
    public long InputsDropped => InputsDroppedConnectionBudget + InputsDroppedQueueFull;

    /// <summary>Movement inputs coalesced at ingest, since start.</summary>
    public long InputsCoalesced => Interlocked.Read(ref _inputsCoalescedCount);

    /// <summary>Record a <c>MsgTransferMap</c> refused because one was already running on that connection.</summary>
    public void RecordTransferRejected()
    {
        Interlocked.Increment(ref _transfersRejectedCount);
        _transfersRejected.Add(1, _mapTags);
    }

    /// <summary>Transfer requests refused as concurrent, since start.</summary>
    public long TransfersRejected => Interlocked.Read(ref _transfersRejectedCount);

    private long _commandsReceivedCount;
    private long _commandsAcceptedCount;
    private long _commandsRejectedCount;

    /// <summary>Record a received <c>CommandRequest</c>.</summary>
    public void RecordCommandReceived()
    {
        Interlocked.Increment(ref _commandsReceivedCount);
        _commandsReceived.Add(1, _mapTags);
    }

    /// <summary>Record a command answered <c>ok = true</c>.</summary>
    public void RecordCommandAccepted()
    {
        Interlocked.Increment(ref _commandsAcceptedCount);
        _commandsAccepted.Add(1, _mapTags);
    }

    /// <summary>
    /// Record a command answered <c>ok = false</c>. <paramref name="reason"/> is a small fixed
    /// vocabulary (the GameplayErrors codes plus <c>protocol_version</c>), so the per-reason tag
    /// sets are built once each and reused.
    /// </summary>
    public void RecordCommandRejected(string reason)
    {
        Interlocked.Increment(ref _commandsRejectedCount);
        Interlocked.Increment(ref _commandRejectCounts.GetOrAdd(reason, static _ => new long[1])[0]);
        TagList tags = _commandRejectTags.GetOrAdd(reason,
            static (r, self) => self.With("reason", r), this);
        _commandsRejected.Add(1, tags);
    }

    /// <summary>Commands received since start.</summary>
    public long CommandsReceived => Interlocked.Read(ref _commandsReceivedCount);

    /// <summary>Commands answered ok since start.</summary>
    public long CommandsAccepted => Interlocked.Read(ref _commandsAcceptedCount);

    /// <summary>Commands refused since start, every reason.</summary>
    public long CommandsRejected => Interlocked.Read(ref _commandsRejectedCount);

    /// <summary>Commands refused for one reason since start.</summary>
    public long CommandsRejectedFor(string reason) =>
        _commandRejectCounts.TryGetValue(reason, out long[]? c) ? Interlocked.Read(ref c[0]) : 0;

    /// <summary>
    /// The fixed reason vocabulary of <c>gameserver.commands.customer.rejected</c> (ADR-36
    /// decision 3). A customer's own error code is never a value; it is counted as
    /// <see cref="CustomerReasonCustomerError"/>.
    /// </summary>
    public static readonly string[] CustomerRejectReasons =
    [
        "unknown_opcode", "invalid_payload", "rate_limited", "unavailable", "customer_error"
    ];

    /// <summary>Reason for a <c>Fail</c> whose code is not a <c>GameplayErrors</c> code.</summary>
    public const string CustomerReasonCustomerError = "customer_error";

    private long _customerReceivedCount;
    private long _customerAcceptedCount;
    private long _customerRejectedCount;
    private long _customerDurationCount;

    /// <summary>Record a customer-range request, counted before the shared bucket.</summary>
    public void RecordCustomerCommandReceived()
    {
        Interlocked.Increment(ref _customerReceivedCount);
        _customerCommandsReceived.Add(1, _mapTags);
    }

    /// <summary>Record a customer command answered <c>ok = true</c>.</summary>
    public void RecordCustomerCommandAccepted()
    {
        Interlocked.Increment(ref _customerAcceptedCount);
        _customerCommandsAccepted.Add(1, _mapTags);
    }

    /// <summary>
    /// Record a customer command answered <c>ok = false</c>. <paramref name="reason"/> outside
    /// <see cref="CustomerRejectReasons"/> is counted as <c>customer_error</c>, so the series
    /// count stays fixed. Allocation-free.
    /// </summary>
    public void RecordCustomerCommandRejected(string reason)
    {
        int index = CustomerRejectReasons.Length - 1;
        for (int i = 0; i < CustomerRejectReasons.Length; i++)
        {
            if (string.Equals(CustomerRejectReasons[i], reason, StringComparison.Ordinal))
            {
                index = i;
                break;
            }
        }

        Interlocked.Increment(ref _customerRejectedCount);
        Interlocked.Increment(ref _customerRejectCounts[index]);
        _customerCommandsRejected.Add(1, _customerRejectTags[index]);
    }

    /// <summary>Record the duration of one <c>CommandHooks.Handle</c> call.</summary>
    public void RecordCustomerCommandDuration(double milliseconds)
    {
        Interlocked.Increment(ref _customerDurationCount);
        _customerCommandDuration.Record(milliseconds, _mapTags);
    }

    /// <summary>Customer-range commands received since start.</summary>
    public long CustomerCommandsReceived => Interlocked.Read(ref _customerReceivedCount);

    /// <summary>Customer commands answered ok since start.</summary>
    public long CustomerCommandsAccepted => Interlocked.Read(ref _customerAcceptedCount);

    /// <summary>Customer commands refused since start, every reason.</summary>
    public long CustomerCommandsRejected => Interlocked.Read(ref _customerRejectedCount);

    /// <summary>Customer commands refused for one reason since start (0 for a reason outside the vocabulary).</summary>
    public long CustomerCommandsRejectedFor(string reason)
    {
        for (int i = 0; i < CustomerRejectReasons.Length; i++)
        {
            if (string.Equals(CustomerRejectReasons[i], reason, StringComparison.Ordinal))
                return Interlocked.Read(ref _customerRejectCounts[i]);
        }
        return 0;
    }

    /// <summary>Handler duration samples recorded since start.</summary>
    public long CustomerCommandDurationCount => Interlocked.Read(ref _customerDurationCount);

    private static readonly string[] EconomyRefusalReasons =
    [
        "insufficient_balance", "cap_exceeded", "inventory_full", "unknown_resource", "wrong_holder",
        "not_for_sale", "level_too_low", "out_of_range", "operation_id_reused", "store_unavailable",
        "invalid_field", "too_many_entries", "duplicate_resource", "zero_delta", "delta_out_of_range",
        "invalid_payload", "catalog_version_conflict"
    ];

    public void SetEconomyOutboxPending(long value) => Interlocked.Exchange(ref _economyOutboxPending, value);
    public long EconomyOutboxPending => Interlocked.Read(ref _economyOutboxPending);
    public void RecordEconomyReconcilerRetry() => _economyRetries.Add(1, _mapTags);
    public void RecordEconomyCompensation() => _economyCompensations.Add(1, _mapTags);
    public void RecordEconomyDeliveryApplied() => _economyDeliveries.Add(1, _mapTags);
    public void RecordEconomyRefusal(string reason) => _economyRefusals.Add(1,
        With("reason", Array.IndexOf(EconomyRefusalReasons, reason) >= 0 ? reason : "store_unavailable"));
    public void RecordEconomyChangeset(string side, string result) => _economyChangesets.Add(1, EconomyChangesetTags(side, result));
    private TagList EconomyChangesetTags(string side, string result)
    {
        var tags = With("side", side);
        tags.Add("result", result);
        return tags;
    }

    /// <summary>Increment the connected-player gauge.</summary>
    public void PlayerJoined() => Interlocked.Increment(ref _playersOnline);

    /// <summary>Decrement the connected-player gauge (never below zero).</summary>
    public void PlayerLeft()
    {
        if (Interlocked.Decrement(ref _playersOnline) < 0)
        {
            Interlocked.Exchange(ref _playersOnline, 0);
        }
    }

    private Measurement<int> ObservePlayersOnline() => new(PlayersOnline, _mapTagArray);

    private Measurement<int> ObserveEntities()
    {
        var provider = _entityCountProvider;
        return new Measurement<int>(provider?.Invoke() ?? 0, _mapTags);
    }

    public void Dispose() => _meter.Dispose();
}

/// <summary>Why a handshake was refused before authentication — the <c>reason</c> label of <c>gameserver_handshakes_rejected_total</c>.</summary>
public enum HandshakeRejectReason
{
    /// <summary>The pending-handshake pool (<c>GAMESERVER_MAX_PENDING_HANDSHAKES</c>) was full at accept.</summary>
    PoolFull,

    /// <summary>No complete join frame arrived within <c>GAMESERVER_HANDSHAKE_TIMEOUT_MS</c>.</summary>
    Timeout,

    /// <summary>The first frame was not a well-formed <c>MsgJoinToken</c> (wrong type, bad length prefix, undecodable body, or EOF mid-frame).</summary>
    Malformed,

    /// <summary>
    /// The client advertised a wire protocol version this build cannot serve, or
    /// advertised none while <c>GAMESERVER_MIN_PROTOCOL_VERSION</c> required one.
    /// Distinct from <see cref="Malformed"/> on purpose: the frame parsed perfectly,
    /// and telling the two apart is the difference between "a client is broken" and
    /// "a rollout is skewed".
    /// </summary>
    ProtocolVersion,

    /// <summary>
    /// The client's <c>sgl_id</c> names other <c>Shared.GameLogic</c> sources under
    /// <c>GAMESERVER_SGL_MISMATCH=refuse</c>, or it advertised none while
    /// <c>GAMESERVER_REQUIRE_SGL_ID=1</c>. Refused with <c>sgl_version_mismatch</c>.
    /// Distinct from <see cref="ProtocolVersion"/>: the wire agrees, the predicted logic does not.
    /// </summary>
    SglVersion,
}
