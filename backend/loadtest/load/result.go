package load

import "time"

// Result is the machine-readable outcome of one load run. It is the unit of
// comparison across a sweep: two runs at different player counts differ only in
// the fields below, so a sweep is just a list of these.
type Result struct {
	Schema  string    `json:"schema"`
	Label   string    `json:"label,omitempty"`
	RunID   string    `json:"run_id"`
	Started time.Time `json:"started"`

	Config ResultConfig `json:"config"`
	Client ClientStats  `json:"client"`
	Server ServerStats  `json:"server"`
	// Host records what else the machine was doing. Evidence for a human, never
	// an input to the verdict — see HostStats for why that distinction is load
	// bearing.
	Host HostStats `json:"host"`

	// Verdict summarises the acceptance checks; see Evaluate.
	Verdict Verdict `json:"verdict"`

	// Churn is the disconnect/rejoin accounting, present only on a run that used
	// -churn-interval. Absent (omitted from the JSON) otherwise, so a run without
	// churn serialises exactly as before.
	Churn    *ChurnStats    `json:"churn,omitempty"`
	Teardown *TeardownStats `json:"teardown,omitempty"`
}

// TeardownStats records the explicitly requested final burst (UTC RFC3339Nano).
type TeardownStats struct {
	Mode    string           `json:"mode"`
	Start   time.Time        `json:"start_utc"`
	End     time.Time        `json:"end_utc"`
	Players []TeardownPlayer `json:"players"`
}

type TeardownPlayer struct {
	UserID         string               `json:"user_id"`
	LastSelf       *TeardownObservation `json:"last_self"`
	DisconnectSent bool                 `json:"msg_disconnect_sent"`
}

type TeardownObservation struct {
	X    float32 `json:"x"`
	Y    float32 `json:"y"`
	HP   int     `json:"hp"`
	Tick uint64  `json:"tick"`
}

// ResultSchema versions the JSON so a later sweep can be compared safely.
const ResultSchema = "rpg-mmo.loadtest/v1"

// ResultConfig is the subset of Config that changes a measurement.
type ResultConfig struct {
	Players      int     `json:"players"`
	RampRate     float64 `json:"ramp_players_per_sec"`
	DurationSec  float64 `json:"duration_sec"`
	ClientTickHz int     `json:"client_tick_hz"`
	AuthMode     string  `json:"auth_mode"`
	Movement     string  `json:"movement"`
	Attack       string  `json:"attack,omitempty"`
	// Encoding is the wire encoding the virtual players spoke ("json" or
	// "proto"). Recorded so a result file is self-describing: the two encodings
	// produce very different bandwidth numbers from identical load parameters.
	Encoding string `json:"encoding"`
	// BaselineEntities is the entity count the run was told to expect from an
	// empty server (-baseline-entities). Recorded because it loosens the
	// validity gate, and a loosened gate must be visible in the result.
	BaselineEntities   int    `json:"baseline_entities"`
	MapID              string `json:"map_id"`
	Transport          string `json:"transport"`
	HoldGateway        bool   `json:"hold_gateway"`
	JoinMode           string `json:"join_mode,omitempty"`
	GatewayTLS         bool   `json:"gateway_tls,omitempty"`
	GatewayTLSInsecure bool   `json:"gateway_tls_insecure,omitempty"`
	// TickBudgetSec is 1/SIM_CRITICAL_HZ: the budget for ONE BASE TICK, which is
	// what gameserver_tick_duration_seconds times.
	TickBudgetSec float64 `json:"tick_budget_sec"`
	// SnapshotPeriodSec is 1/SIM_WORLD_HZ: the expected interval between
	// snapshots, because replication is gated to the world group (ADR-13
	// decision 7) and not to the base tick.
	//
	// Recorded separately from TickBudgetSec because the two were one number
	// until the multi-rate scheduler and the harness kept treating them as one
	// afterwards. At the 60/15 default they differ by 4x.
	SnapshotPeriodSec float64 `json:"snapshot_period_sec"`
	// SimCriticalHz / SimWorldHz are the rates the two periods above were derived
	// from, and RatesSource says whether the server was asked or the harness
	// assumed. A result judged against assumed rates is still a result; one that
	// does not say which is a result nobody can check.
	SimCriticalHz float64 `json:"sim_critical_hz"`
	SimWorldHz    float64 `json:"sim_world_hz"`
	RatesSource   string  `json:"rates_source"`
}

// ClientStats is everything the virtual clients observed themselves.
type ClientStats struct {
	// Whole-run graceful leaves (including final teardown), and disjoint failure
	// outcomes. ACK unknown means the pinned KCP layout could not be inspected.
	// Non-KCP sends do not claim a transport ACK.
	GracefulLeaves         int `json:"graceful_leaves"`
	DisconnectSendFailures int `json:"disconnect_send_failures"`
	DisconnectAckTimeouts  int `json:"disconnect_ack_timeouts"`
	DisconnectAckUnknown   int `json:"disconnect_ack_unknown"`

	PlayersRequested int `json:"players_requested"`
	PlayersJoined    int `json:"players_joined"`
	PlayersFailed    int `json:"players_failed"`
	// FailuresByPhase counts connection failures by lifecycle phase.
	FailuresByPhase map[string]int `json:"failures_by_phase,omitempty"`
	// SampleErrors keeps a few representative error strings for the write-up.
	SampleErrors []string `json:"sample_errors,omitempty"`

	SnapshotInterval Dist                  `json:"snapshot_interval"`
	AckLatency       Dist                  `json:"ack_latency"`
	JoinLatency      Dist                  `json:"join_latency"`
	SessionLifecycle SessionLifecycleStats `json:"session_lifecycle"`

	// Resyncs counts keyframes requested because a snapshot referenced an entity
	// handle the client had no binding for. Non-zero means client and server
	// disagreed about interning state; a run that resyncs constantly is
	// reconstructing far less than its snapshot count suggests.
	Resyncs int `json:"resyncs,omitempty"`

	// SealedPlayers counts players that completed the sealed handshake, and
	// SealedBindingVerified those that also checked the server's binding.
	//
	// Reported ALWAYS, not omitempty, when sealing was requested: "the field is
	// absent" is the wrong answer to "was this session encrypted", and the gap
	// between these two numbers is the difference between confidentiality and
	// authenticity. A harness holding the join-token secret should see them
	// equal; a shipped client cannot verify at all and would show the second as
	// zero.
	SealedPlayers         int `json:"sealed_players"`
	SealedBindingVerified int `json:"sealed_binding_verified"`
	SnapshotsTotal        int `json:"snapshots_total"`
	KeyframesTotal        int `json:"keyframes_total"`
	DeltasTotal           int `json:"deltas_total"`
	InputsTotal           int `json:"inputs_total"`
	AttacksSentTotal      int `json:"attacks_sent_total,omitempty"`

	// HeartbeatsTotal counts MsgPing frames the virtual players answered, on the
	// game-server socket and on the held gateway socket respectively. They are
	// reported separately and are excluded from SnapshotsTotal, SnapshotInterval
	// and the byte counters: a heartbeat is harness upkeep, not gameplay, and
	// folding it in would inflate exactly the throughput and recv% figures this
	// harness produces. Zero on a run longer than 10s means the heartbeat is not
	// being answered — the failure mode that used to evict players mid-run.
	HeartbeatsTotal        int `json:"heartbeats_total,omitempty"`
	GatewayHeartbeatsTotal int `json:"gateway_heartbeats_total,omitempty"`

	// Throughput, measured over the window and reported per connected player.
	RxBytesPerSecPerPlayer float64 `json:"rx_bytes_per_sec_per_player"`
	TxBytesPerSecPerPlayer float64 `json:"tx_bytes_per_sec_per_player"`
	RxBytesPerSecTotal     float64 `json:"rx_bytes_per_sec_total"`
	TxBytesPerSecTotal     float64 `json:"tx_bytes_per_sec_total"`

	// SnapshotsReceivedRatio is snapshots actually received divided by the
	// snapshots the server says it enqueued for this window. Below 1.0 means the
	// server dropped frames: Connection.cs uses a bounded channel of 64 with
	// DropOldest, so a client the writer cannot keep up with loses snapshots
	// silently rather than blocking the tick.
	//
	// In churn mode, when the per-session accounting applies (SessionSnapshots),
	// it is instead the snapshots the bots' own sessions received divided by
	// ceil(live seconds x configured sim_world_hz) summed over those sessions,
	// which leaves out what the server enqueued to sessions a bot had already
	// dropped. Without churn it is the raw ratio. Only NoFrameLoss (DEGRADED)
	// reads this field; every validity check reads the raw ratio.
	SnapshotsReceivedRatio float64 `json:"snapshots_received_ratio,omitempty"`
	// SnapshotsReceivedRatioRaw is always received / server sent, the definition
	// the ratio had before churn mode changed it. Equal to SnapshotsReceivedRatio
	// on a run without churn. validityFailure reads it (see rawReceivedRatio).
	SnapshotsReceivedRatioRaw float64 `json:"snapshots_received_ratio_raw,omitempty"`
	// SessionSnapshots is the churn-only per-session accounting behind the ratio.
	// Nil (omitted) on a run without churn.
	SessionSnapshots *SessionSnapshotStats `json:"session_snapshots,omitempty"`

	// KCP is the gameplay transport as the clients saw it: segments,
	// retransmissions, inferred loss and queue depth (see KCPStats).
	KCP KCPStats `json:"kcp"`
}

// SessionLifecycleStats separates first joins from churn rejoins. Durations are
// client-observed milliseconds; failure counts name the phase that failed.
type SessionLifecycleStats struct {
	Initial LifecycleAttempt `json:"initial"`
	Rejoin  LifecycleAttempt `json:"rejoin"`
}
type LifecycleAttempt struct {
	GatewayDial     Dist           `json:"gateway_dial"`
	Auth            Dist           `json:"auth"`
	EnterWorld      Dist           `json:"enter_world"`
	Join            Dist           `json:"join"`
	InWorld         Dist           `json:"in_world"`
	LoginTotal      Dist           `json:"login_total"`
	FailuresByPhase map[string]int `json:"failures_by_phase,omitempty"`
}

// SessionSnapshotStats is the churn-mode received ratio, counted per live
// session (see churn_sessions.go).
//
// For every game-server session a bot held, the harness takes the time it was
// live (JoinTokenResp OK to the drop or the teardown, monotonic clock) inside the
// measurement window and expects ceil(live seconds x ConfiguredWorldHz)
// snapshots: the server sends at most one per world tick and cannot tick faster
// than its configured rate, so the denominator is conservative. Ratio is the sum
// received over that sum expected, over every session live in the window,
// including sessions that received nothing or one frame. Snapshots the server
// enqueued to a session after its bot dropped it are outside every live interval
// and not in it.
//
// Applied is false, and the verdict ratio stays the raw one (which the churn
// verdict then refuses as unproven), when the rates were not read from /status,
// the window is empty or no session was live in it; NotAppliedReason says which.
type SessionSnapshotStats struct {
	Applied          bool   `json:"applied"`
	NotAppliedReason string `json:"not_applied_reason,omitempty"`
	// ExpectedBasis states how Expected was computed.
	ExpectedBasis string `json:"expected_basis"`
	// ConfiguredWorldHz is sim_world_hz from /status, the rate Expected uses.
	ConfiguredWorldHz float64 `json:"configured_world_hz"`
	// WindowSec is the client measurement window; LiveSessionSec the sum of every
	// session's live time inside it.
	WindowSec      float64 `json:"window_sec"`
	LiveSessionSec float64 `json:"live_session_sec"`
	// Sessions counts the sessions live inside the window, all in the ratio;
	// SessionsUnderTwoSnapshots those of them that received fewer than two
	// snapshots in the window (included with their full expected, not excluded).
	Sessions                  int `json:"sessions"`
	SessionsUnderTwoSnapshots int `json:"sessions_under_two_snapshots"`
	Received                  int `json:"received"`
	Expected                  int `json:"expected"`
	// Ratio is Received / Expected (0 when not applied); MinSessionRatio the worst
	// single session's.
	Ratio           float64 `json:"ratio"`
	MinSessionRatio float64 `json:"min_session_ratio,omitempty"`
	// AchievedWorldHz is the server's achieved world rate over the window and
	// AchievedWorldHzSource how it was obtained (or why it is unknown);
	// AchievedOverConfigured is AchievedWorldHz / ConfiguredWorldHz. Reported so
	// a ratio below 1 from tick slip (the server ticking below its configured
	// rate) can be told apart from loss. Never in the verdict.
	AchievedWorldHz        float64 `json:"achieved_world_hz,omitempty"`
	AchievedOverConfigured float64 `json:"achieved_over_configured_world_hz,omitempty"`
	AchievedWorldHzSource  string  `json:"achieved_world_hz_source"`
	// ServerRemainder is snapshots_server_remainder: the server's own sent count
	// minus Expected. It is snapshots enqueued to dropped sessions, minus any
	// shortfall from the server ticking below its configured rate, plus
	// window-edge skew, and may be negative. Null when the server was not
	// scraped. Never in the verdict.
	ServerRemainder *float64 `json:"snapshots_server_remainder"`
	// TickSpan is a diagnostic, never in the verdict.
	TickSpan SessionTickSpan `json:"diagnostic_tick_span"`
}

// SessionTickSpan is the DIAGNOSTIC tick-span count: per session, the snapshots
// sent between its first and its last received one, from their server ticks
// ((last - first) / TicksPerSnapshot + 1). It cannot see loss before a session's
// first or after its last received frame, or a session that received nothing, so
// it never decides anything; it is kept to cross-check the cadence.
type SessionTickSpan struct {
	Note             string `json:"note"`
	TicksPerSnapshot uint64 `json:"ticks_per_snapshot"`
	Received         int    `json:"received"`
	Expected         int    `json:"expected_from_received_ticks"`
	// OffCadenceGaps counts gaps between consecutive received snapshots that were
	// not a whole number of world ticks; NonIncreasing ticks at or below the
	// previous one (never counted as received, here or in the ratio).
	OffCadenceGaps int `json:"off_cadence_gaps"`
	NonIncreasing  int `json:"non_increasing_ticks"`
}

// ServerStats is what /metrics reported, differenced across the window.
type ServerStats struct {
	Scraped bool `json:"scraped"`

	// TickP50/P95/P99 are interpolated from the tick histogram delta, seconds.
	TickP50 float64 `json:"tick_p50_sec"`
	TickP95 float64 `json:"tick_p95_sec"`
	TickP99 float64 `json:"tick_p99_sec"`
	// TickMeanSec is exact: sum delta / count delta, no bucket interpolation.
	TickMeanSec float64 `json:"tick_mean_sec"`
	TickCount   float64 `json:"tick_count"`
	// TickOverBudgetRatio is the exact fraction of ticks above the largest
	// histogram edge that is still <= the budget (see TickBudgetExceededRatio).
	TickOverBudgetRatio float64 `json:"tick_over_budget_ratio"`
	TickOverBudgetEdge  float64 `json:"tick_over_budget_edge_sec"`
	// TicksPerSec is the achieved simulation rate. Below the configured tick
	// rate the server is not merely slow per tick, it is losing whole ticks.
	TicksPerSec float64 `json:"ticks_per_sec"`

	PlayersOnline       float64                `json:"players_online"`
	Entities            float64                `json:"entities"`
	SnapshotsSent       float64                `json:"snapshots_sent_window"`
	ProcessedInputs     float64                `json:"processed_inputs_window"`
	GatewayConnsActive  float64                `json:"gateway_connections_active"`
	GatewayAuthOK       float64                `json:"gateway_auth_ok_window"`
	GatewayAuthFail     float64                `json:"gateway_auth_fail_window"`
	GatewayEnterOK      float64                `json:"gateway_enter_world_ok_window"`
	GatewayEnterFail    float64                `json:"gateway_enter_world_fail_window"`
	GatewayRateLimited  float64                `json:"gateway_rate_limited_window"`
	GatewayLifecycle    *GatewayLifecycleStats `json:"gateway_lifecycle,omitempty"`
	ScrapeErrGameserver string                 `json:"scrape_error_gameserver,omitempty"`
	ScrapeErrGateway    string                 `json:"scrape_error_gateway,omitempty"`

	// RestartedMidRun is set when a monotonic counter went backwards between the
	// two scrapes, which can only mean the process restarted. On a shared dev box
	// a concurrent redeploy will otherwise masquerade as a load-induced failure:
	// every client sees "server closed the connection" and the run looks like it
	// found a breaking point when it found a deployment.
	RestartedMidRun bool `json:"restarted_mid_run,omitempty"`

	// Game-server runtime cost over the window (gameserver_gc_*, gameserver_process_*).
	// Zero on a server older than those metrics. GCPauseRatio is pause seconds per
	// second of window: the share of wall time the tick thread could not run at all.
	CPUCores         float64 `json:"cpu_cores"`
	WorkingSetBytes  float64 `json:"working_set_bytes"`
	GCHeapBytes      float64 `json:"gc_heap_bytes"`
	AllocBytesPerSec float64 `json:"alloc_bytes_per_sec"`
	GCGen0           float64 `json:"gc_gen0_window"`
	GCGen1           float64 `json:"gc_gen1_window"`
	GCGen2           float64 `json:"gc_gen2_window"`
	GCPauseSec       float64 `json:"gc_pause_sec_window"`
	GCPauseRatio     float64 `json:"gc_pause_ratio"`

	// Server-side KCP listener counters over the window (gameserver_kcp_*), summed
	// over their reasons; SessionsLive is the end-of-window gauge.
	KCPSessionsLive     float64 `json:"kcp_sessions_live"`
	KCPSessionsCreated  float64 `json:"kcp_sessions_created_window"`
	KCPSessionsRejected float64 `json:"kcp_sessions_rejected_window"`
	KCPSessionsClosed   float64 `json:"kcp_sessions_closed_window"`
	KCPDatagramsDropped float64 `json:"kcp_datagrams_dropped_window"`
	KCPRejectedPerIPCap float64 `json:"kcp_rejected_per_ip_cap_window"`
	// KCPReceiveBusyRatio is the server's single KCP receive thread utilisation over
	// the window (busy seconds per second). Near 1.0 the kernel drops datagrams for
	// every session at once. KCPDatagramsInPerSec is the inbound datagram rate it served.
	KCPReceiveBusyRatio  float64 `json:"kcp_receive_busy_ratio"`
	KCPDatagramsInPerSec float64 `json:"kcp_datagrams_in_per_sec"`
}

// Verdict records which acceptance criteria held. A run is Degraded when any
// one of them fails; the sweep stops climbing at the first degraded level.
type Verdict struct {
	// TickBudgetOK: gameserver tick p99 <= the 15Hz period (66.67ms). ADR-7's
	// stated acceptance threshold.
	TickBudgetOK bool `json:"tick_budget_ok"`
	// SnapshotCadenceOK: client-observed snapshot interval p99 <= 2x the tick
	// period. A server that ticks on time but cannot drain its send queues shows
	// up here and nowhere else.
	SnapshotCadenceOK bool `json:"snapshot_cadence_ok"`
	// NoErrors: every requested player joined and none dropped mid-run.
	NoErrors bool `json:"no_errors"`
	// NoFrameLoss: the server did not silently drop queued snapshots.
	NoFrameLoss bool `json:"no_frame_loss"`

	// Invalid marks a level that did not actually measure what it claims, as
	// opposed to one that measured a server failing to keep up. An INVALID level
	// must be excluded from every aggregate and rerun — its numbers are not a
	// worse result, they are not a result.
	//
	// This exists because the distinction is not visible in the headline figures
	// and the failure can point in the flattering direction. A sweep level where
	// every client died mid-run reported a 97% bandwidth saving: the clients
	// received almost nothing, and bytes-not-received read as bytes-not-sent.
	// See backend/docs/BENCHMARK.md.
	Invalid bool `json:"invalid"`

	Degraded bool   `json:"degraded"`
	Reason   string `json:"reason,omitempty"`
}
