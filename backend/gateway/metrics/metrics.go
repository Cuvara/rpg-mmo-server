// Package metrics holds the gateway's Prometheus instrumentation: the metric
// definitions, nil-safe recording helpers, and the standalone HTTP listener
// that exposes /metrics and /healthz.
//
// The listener is deliberately separate from the realtime listener: the
// realtime port speaks the binary Envelope protocol (TCP/KCP) and must never
// serve HTTP, and in k8s the metrics port is the one Prometheus scrapes and
// probes hit.
//
// Every recording helper is nil-safe (`m *Metrics` may be nil), so a Gateway
// constructed without WithMetrics behaves exactly as before — tests and
// embedded uses do not have to wire a registry.
package metrics

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/duycuong/rpg-mmo/shared/transport"
)

// DefaultAddr is the metrics listener address used when neither
// --metrics-addr nor METRICS_ADDR is set.
//
// 9100 is Nakama's Prometheus port and 9101 is the C# game server's, so the
// gateway takes 9102 to keep a single-host dev stack collision-free.
const DefaultAddr = ":9102"

// GameOther groups unconfigured or unverified game IDs.
const GameOther = "other"

// Result label values for the *_total counters.
const (
	ResultOK   = "ok"
	ResultFail = "fail"
)

// Latency result labels form a closed set; never use request or error text.
const (
	LatencyOK                      = "ok"
	LatencyMalformedRequest        = "malformed_request"
	LatencyProtocolVersionMismatch = "protocol_version_mismatch"
	LatencyInvalidToken            = "invalid_token"
	LatencyGameNotConfigured       = "game_not_configured"
	LatencySessionStore            = "session_store"
	LatencyNotAuthenticated        = "not_authenticated"
	LatencyInvalidMapID            = "invalid_map_id"
	LatencyGameNotRoutable         = "game_not_routable"
	LatencyCharacterMismatch       = "character_mismatch"
	LatencyNoAssignment            = "no_assignment"
	// LatencyBanned and LatencyModerationUnavailable are MsgAuth refusals by
	// the moderation check (ADR-37 decision 3).
	LatencyBanned                = "banned"
	LatencyModerationUnavailable = "moderation_unavailable"
	// LatencySglMismatch is an EnterWorld refused by the SGL compatibility
	// check (sgl_version_mismatch or engine_contract_mismatch).
	LatencySglMismatch = "sgl_mismatch"
)

// LatencyBuckets covers fast local auth and slow game-server allocation waits.
var LatencyBuckets = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20}

// Metrics is the gateway's metric set. Build one with New (which registers
// every collector) and hand it to server.WithMetrics / registry.WithMetrics.
type Metrics struct {
	gamesMu sync.RWMutex
	games   map[string]struct{}

	// AuthDurationSeconds measures MsgAuth handling through response enqueue.
	AuthDurationSeconds *prometheus.HistogramVec
	// SessionSetupDurationSeconds includes auth and the wait for the first redirect reply.
	SessionSetupDurationSeconds *prometheus.HistogramVec
	// Cached observers also constrain helpers to their pre-created label sets.
	authDurationObservers         map[string]prometheus.Observer
	sessionSetupDurationObservers map[string]prometheus.Observer

	// ConnectionsActive tracks client sockets the gateway currently holds.
	ConnectionsActive prometheus.Gauge
	// AuthTotal counts MsgAuth outcomes, labelled ok/fail.
	AuthTotal *prometheus.CounterVec
	// EnterWorldTotal counts MsgEnterWorld outcomes, labelled ok/fail.
	EnterWorldTotal *prometheus.CounterVec
	// AllocationsTotal counts allocator (Agones) requests, labelled ok/fail.
	AllocationsTotal *prometheus.CounterVec
	// Allocation coordination counters use bounded game, kind and outcome labels.
	AllocationLockContentionTotal *prometheus.CounterVec
	AllocationLeaseLostTotal      *prometheus.CounterVec
	AllocationRetriesTotal        *prometheus.CounterVec
	SlotReservationsTotal         *prometheus.CounterVec
	// RelayEventsTotal counts cross-server events delivered by the relay.
	RelayEventsTotal prometheus.Counter
	// RateLimitedTotal counts requests rejected by a rate limiter, labelled
	// with which limiter fired (see the RateLimitReason* constants).
	RateLimitedTotal *prometheus.CounterVec

	// UnversionedHandshakesTotal counts clients admitted on MsgAuth without
	// advertising a wire protocol version.
	//
	// This is the migration instrument, not a health metric. Admitting an
	// unversioned client is admission on trust: the gateway cannot tell a
	// pre-versioning build from a non-conforming one. Raising
	// --min-protocol-version to 1 refuses both, so this counter going flat at
	// zero across a deploy window is the evidence that the flip will not lock
	// out real players. An admission nobody can see is the silent fallback the
	// tick_rate rule in gameserver-dotnet/docs/API.md forbids.
	UnversionedHandshakesTotal prometheus.Counter

	// ProtocolVersionRefusedTotal counts clients refused for speaking a wire
	// protocol version this gateway cannot serve. A non-zero rate here after a
	// deploy is a rollout skew, not an attack.
	ProtocolVersionRefusedTotal prometheus.Counter

	// TransportEncrypted is 1 when packets leave this gateway as ciphertext.
	//
	// A GaugeVec labelled by transport and cipher, set once at listen time. It
	// replaces a log field that was actively wrong: the gateway used to report
	// `encrypted` as `transportKey != ""`, which reads true on TCP where the key
	// is ignored and the traffic is cleartext.
	TransportEncrypted *prometheus.GaugeVec

	// TransportAuthenticated is 1 when tampering with a packet in flight is
	// detectable. Currently 0 on every supported configuration: the KCP path is
	// AES-CFB with a CRC32, and a CRC32 is linear, not a MAC. Kept separate from
	// TransportEncrypted so that encryption cannot be read as integrity.
	TransportAuthenticated *prometheus.GaugeVec

	// RedisUp is 1 when the last dependency probe reached Redis, 0 otherwise.
	// A gauge rather than a counter because alerting wants "is it down right
	// now", and because it is the series that explains a spike in
	// SessionChecksTotal{result="store_error"}.
	RedisUp prometheus.Gauge

	// RelayUp is 1 once the event relay is subscribed. It stays 0 while the
	// gateway runs degraded after a failed relay start.
	RelayUp prometheus.Gauge

	// SessionChecksTotal splits session validation by outcome so a Redis blip
	// (store_error) is distinguishable from real expiry on a dashboard —
	// without it both looked like "session expired" and a store outage was
	// invisible until players complained.
	SessionChecksTotal *prometheus.CounterVec

	// StreamGroupLossTotal counts consumer-group disappearances the relay had
	// to recover from (NOGROUP after a Redis wipe/restore).
	StreamGroupLossTotal prometheus.Counter

	// KickPublishTotal counts session-supersede events published to the
	// events:kick stream on duplicate login, labelled ok/fail. A fail is a
	// duplicate login whose OLD game-server connection will NOT be kicked
	// (the new login proceeds regardless), so it is worth alerting on.
	KickPublishTotal         *prometheus.CounterVec
	DuplicateLoginKicksTotal *prometheus.CounterVec
	GatewayKickPublishTotal  *prometheus.CounterVec

	// ModerationChecksTotal counts MsgAuth moderation checks by result (ok,
	// banned, error_open, error_closed). error_open is a login admitted while
	// Nakama could not answer, so a rising rate is a ban that may not hold.
	ModerationChecksTotal *prometheus.CounterVec
	// ModerationCheckDurationSeconds measures the moderation_check round trip.
	ModerationCheckDurationSeconds prometheus.Histogram
	// ModerationPollsTotal counts moderation event polls by scope and result.
	ModerationPollsTotal *prometheus.CounterVec
	// ModerationEvictionsTotal counts moderation evictions by kind (ban, kick)
	// and path (local socket, game_server kick publish).
	ModerationEvictionsTotal *prometheus.CounterVec
	// SglCompatTotal counts EnterWorld SGL compatibility decisions, labelled by
	// outcome (the SglCompat* constants). It is the rollout instrument for
	// --require-sgl-id and --sgl-mismatch: not_checked going flat says legacy
	// clients are gone, mismatch_warned says what refuse mode would refuse.
	SglCompatTotal *prometheus.CounterVec
}

// Outcome label values for gateway_sgl_compat_total. They equal the
// registry.CompatOutcome values; metrics cannot import registry (registry
// imports metrics), so the set is repeated here and pinned by a test.
const (
	SglCompatMatch           = "match"
	SglCompatNotChecked      = "not_checked"
	SglCompatMismatchRefused = "mismatch_refused"
	SglCompatMismatchWarned  = "mismatch_warned"
)

// sglCompatOutcomes is the closed label set of gateway_sgl_compat_total.
var sglCompatOutcomes = []string{SglCompatMatch, SglCompatNotChecked, SglCompatMismatchRefused, SglCompatMismatchWarned}

// Reason label values for gateway_rate_limited_total.
const (
	// RateLimitReasonConnection is a TCP/KCP accept rejected by the per-IP
	// connection limiter.
	RateLimitReasonConnection = "connection"
	// RateLimitReasonMessage is an inbound frame rejected by the
	// per-connection message limiter.
	RateLimitReasonMessage = "message"
)

const (
	DuplicateKickLocal          = "local"
	DuplicateKickRemote         = "remote"
	DuplicateKickSelfCheck      = "self_check"
	DuplicateKickOwnershipCheck = "ownership_check"
)

// Result label values for gateway_session_checks_total.
const (
	// SessionCheckOK is a session that validated normally.
	SessionCheckOK = "ok"
	// SessionCheckExpired is a session the store confirmed is gone.
	SessionCheckExpired = "expired"
	// SessionCheckStoreError is a session that could not be validated because
	// the store itself failed. Distinct from expired on purpose: this one means
	// the infrastructure is sick, not that the player's session ended.
	SessionCheckStoreError = "store_error"
)

// New builds the metric set and registers it with reg. Passing a fresh
// prometheus.NewRegistry() keeps tests isolated; main uses NewDefault.
func New(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		AuthDurationSeconds: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "gateway_auth_duration_seconds",
			Help:    "Time from receiving MsgAuth through handing its response to the connection, by result.",
			Buckets: LatencyBuckets,
		}, []string{"result"}),
		SessionSetupDurationSeconds: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "gateway_session_setup_duration_seconds",
			Help:    "Time from receiving a successful MsgAuth through handing the first enter-world response to the connection, by result.",
			Buckets: LatencyBuckets,
		}, []string{"result"}),
		ConnectionsActive: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "gateway_connections_active",
			Help: "Client connections currently held by the gateway.",
		}),
		AuthTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_auth_total",
			Help: "Client authentication attempts by result.",
		}, []string{"game", "result"}),
		EnterWorldTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_enter_world_total",
			Help: "EnterWorld (map assignment) attempts by result.",
		}, []string{"game", "result"}),
		AllocationsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_allocations_total",
			Help: "Game server allocation requests by result.",
		}, []string{"game", "result"}),
		AllocationLockContentionTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_allocation_lock_contention_total",
			Help: "Allocation lease acquisitions contended by another gateway, by kind.",
		}, []string{"game", "kind"}),
		AllocationLeaseLostTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_allocation_lease_lost_total",
			Help: "Allocation leases lost before fenced work or release, by kind.",
		}, []string{"game", "kind"}),
		AllocationRetriesTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_allocation_retries_total",
			Help: "Allocation retries that wait for a lease or reuse a reservation, by reason.",
		}, []string{"game", "reason"}),
		SlotReservationsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_slot_reservations_total",
			Help: "Map slot reservation attempts by result.",
		}, []string{"game", "result"}),
		RelayEventsTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "gateway_relay_events_total",
			Help: "Cross-server events delivered by the event relay.",
		}),
		RateLimitedTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_rate_limited_total",
			Help: "Requests rejected by a rate limiter, by reason.",
		}, []string{"reason"}),
		UnversionedHandshakesTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "gateway_unversioned_handshakes_total",
			Help: "Clients admitted without advertising a wire protocol version.",
		}),
		ProtocolVersionRefusedTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "gateway_protocol_version_refused_total",
			Help: "Clients refused for an unsupported wire protocol version.",
		}),
		// Gauges, not counters, and deliberately so: a counter that never
		// increments is absent from /metrics entirely, and "is this gateway
		// encrypted" must never be answered by a missing field. A gauge is
		// present the moment it is set, including when it reads 0.
		TransportEncrypted: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gateway_transport_encrypted",
			Help: "1 when packets leave this gateway as ciphertext, 0 when cleartext. 0 is the DEFAULT (transport=tcp has no packet encryption and TRANSPORT_KEY defaults to empty).",
		}, []string{"transport", "cipher"}),
		TransportAuthenticated: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gateway_transport_authenticated",
			Help: "1 when tampering with a packet in flight is detectable. Currently 0 on every supported configuration: the KCP path is AES-CFB with a CRC32, which is linear and not a MAC.",
		}, []string{"transport", "cipher"}),
		RedisUp: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "gateway_redis_up",
			Help: "1 when the last Redis dependency probe succeeded, 0 otherwise.",
		}),
		RelayUp: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "gateway_relay_up",
			Help: "1 when the event relay is subscribed, 0 while running degraded.",
		}),
		SessionChecksTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_session_checks_total",
			Help: "Session validations by outcome (ok, expired, store_error).",
		}, []string{"game", "result"}),
		StreamGroupLossTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "gateway_stream_group_loss_total",
			Help: "Event-stream consumer groups found missing and re-created.",
		}),
		KickPublishTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_kick_publish_total",
			Help: "Duplicate-login supersede events published to events:kick, by result.",
		}, []string{"result"}),
		DuplicateLoginKicksTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_duplicate_login_kicks_total",
			Help: "Duplicate-login socket evictions by path.",
		}, []string{"game", "path"}),
		GatewayKickPublishTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_gateway_kick_publish_total",
			Help: "Gateway-to-gateway supersede publishes by result.",
		}, []string{"result"}),
		ModerationChecksTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_moderation_checks_total",
			Help: "MsgAuth moderation checks by result (ok, banned, error_open, error_closed).",
		}, []string{"result"}),
		ModerationCheckDurationSeconds: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "gateway_moderation_check_duration_seconds",
			Help:    "Time spent on one moderation_check call to Nakama, including failures and timeouts.",
			Buckets: LatencyBuckets,
		}),
		ModerationPollsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_moderation_polls_total",
			Help: "Moderation event polls by scope (game, account) and result (ok, error).",
		}, []string{"scope", "result"}),
		ModerationEvictionsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_moderation_evictions_total",
			Help: "Moderation evictions by kind (ban, kick) and path (local, game_server).",
		}, []string{"kind", "path"}),
		SglCompatTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_sgl_compat_total",
			Help: "EnterWorld SGL compatibility decisions by outcome (match, not_checked, mismatch_refused, mismatch_warned).",
		}, []string{"outcome"}),
	}
	m.authDurationObservers = make(map[string]prometheus.Observer, 8)
	for _, label := range []string{LatencyOK, LatencyMalformedRequest, LatencyProtocolVersionMismatch, LatencyInvalidToken, LatencyGameNotConfigured, LatencySessionStore, LatencyBanned, LatencyModerationUnavailable} {
		m.authDurationObservers[label] = m.AuthDurationSeconds.WithLabelValues(label)
	}
	m.sessionSetupDurationObservers = make(map[string]prometheus.Observer, 8)
	for _, label := range []string{LatencyOK, LatencyNotAuthenticated, LatencyMalformedRequest, LatencyInvalidMapID, LatencyGameNotRoutable, LatencyCharacterMismatch, LatencyNoAssignment, LatencySglMismatch} {
		m.sessionSetupDurationObservers[label] = m.SessionSetupDurationSeconds.WithLabelValues(label)
	}
	if reg != nil {
		reg.MustRegister(
			m.AuthDurationSeconds,
			m.SessionSetupDurationSeconds,
			m.TransportEncrypted,
			m.TransportAuthenticated,
			m.ConnectionsActive,
			m.AuthTotal,
			m.EnterWorldTotal,
			m.AllocationsTotal,
			m.AllocationLockContentionTotal,
			m.AllocationLeaseLostTotal,
			m.AllocationRetriesTotal,
			m.SlotReservationsTotal,
			m.RelayEventsTotal,
			m.RateLimitedTotal,
			m.UnversionedHandshakesTotal,
			m.ProtocolVersionRefusedTotal,
			m.RedisUp,
			m.RelayUp,
			m.SessionChecksTotal,
			m.StreamGroupLossTotal,
			m.KickPublishTotal,
			m.DuplicateLoginKicksTotal,
			m.GatewayKickPublishTotal,
			m.ModerationChecksTotal,
			m.ModerationCheckDurationSeconds,
			m.ModerationPollsTotal,
			m.ModerationEvictionsTotal,
			m.SglCompatTotal,
		)
		// Preserve zero baselines for the non-game counters.
		m.RateLimitedTotal.WithLabelValues(RateLimitReasonConnection)
		m.RateLimitedTotal.WithLabelValues(RateLimitReasonMessage)
		m.KickPublishTotal.WithLabelValues(ResultOK)
		m.KickPublishTotal.WithLabelValues(ResultFail)
		m.GatewayKickPublishTotal.WithLabelValues(ResultOK)
		m.GatewayKickPublishTotal.WithLabelValues("error")
		m.preCreateModerationSeries()
		for _, outcome := range sglCompatOutcomes {
			m.SglCompatTotal.WithLabelValues(outcome)
		}
	}
	m.SetGames([]string{constants.DefaultGameID})
	return m
}

// ObserveAuthDuration records one auth attempt. Unknown labels are ignored.
func (m *Metrics) ObserveAuthDuration(result string, elapsed time.Duration) {
	if m == nil {
		return
	}
	if observer := m.authDurationObservers[result]; observer != nil {
		observer.Observe(elapsed.Seconds())
	}
}

// ObserveSessionSetupDuration records the first enter-world reply after auth.
// Unknown labels are ignored so instrumentation cannot introduce new series.
func (m *Metrics) ObserveSessionSetupDuration(result string, elapsed time.Duration) {
	if m == nil {
		return
	}
	if observer := m.sessionSetupDurationObservers[result]; observer != nil {
		observer.Observe(elapsed.Seconds())
	}
}

// NewDefault registers the metric set (plus the Go runtime and process
// collectors) on a private registry and returns both.
func NewDefault() (*Metrics, *prometheus.Registry) {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	return New(reg), reg
}

// ConnOpened records an accepted client connection.
func (m *Metrics) ConnOpened() {
	if m == nil {
		return
	}
	m.ConnectionsActive.Inc()
}

// ConnClosed records a client connection going away.
func (m *Metrics) ConnClosed() {
	if m == nil {
		return
	}
	m.ConnectionsActive.Dec()
}

// SetGames replaces the configured game set and primes its result series.
// Call it at startup before serving requests. GameOther is never primed.
func (m *Metrics) SetGames(ids []string) {
	if m == nil {
		return
	}
	m.gamesMu.Lock()
	defer m.gamesMu.Unlock()
	next := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id != "" && id != GameOther {
			next[id] = struct{}{}
		}
	}
	for id := range m.games {
		if _, ok := next[id]; !ok {
			for _, cv := range []*prometheus.CounterVec{m.AuthTotal, m.EnterWorldTotal, m.AllocationsTotal} {
				cv.DeleteLabelValues(id, ResultOK)
				cv.DeleteLabelValues(id, ResultFail)
			}
			for _, result := range []string{SessionCheckOK, SessionCheckExpired, SessionCheckStoreError} {
				m.SessionChecksTotal.DeleteLabelValues(id, result)
			}
			m.coordinationSeries(id, true)
			for _, path := range []string{DuplicateKickLocal, DuplicateKickRemote, DuplicateKickSelfCheck, DuplicateKickOwnershipCheck} {
				m.DuplicateLoginKicksTotal.DeleteLabelValues(id, path)
			}
		}
	}
	m.games = next
	for id := range next {
		m.coordinationSeries(id, false)
		for _, path := range []string{DuplicateKickLocal, DuplicateKickRemote, DuplicateKickSelfCheck, DuplicateKickOwnershipCheck} {
			m.DuplicateLoginKicksTotal.WithLabelValues(id, path)
		}
		for _, cv := range []*prometheus.CounterVec{m.AuthTotal, m.EnterWorldTotal, m.AllocationsTotal} {
			cv.WithLabelValues(id, ResultOK)
			cv.WithLabelValues(id, ResultFail)
		}
		for _, result := range []string{SessionCheckOK, SessionCheckExpired, SessionCheckStoreError} {
			m.SessionChecksTotal.WithLabelValues(id, result)
		}
	}
}

// GameLabel returns a configured game or GameOther. game must come from a
// verified claim only; pass an empty string when no claim was verified.
func (m *Metrics) GameLabel(game string) string {
	if m == nil {
		return GameOther
	}
	m.gamesMu.RLock()
	defer m.gamesMu.RUnlock()
	if _, ok := m.games[game]; ok {
		return game
	}
	return GameOther
}

// AuthResult records one authentication outcome. game must come from a verified claim only.
func (m *Metrics) AuthResult(game string, ok bool) {
	if m == nil {
		return
	}
	m.AuthTotal.WithLabelValues(m.GameLabel(game), result(ok)).Inc()
}

// KickPublishResult records one duplicate-login supersede publish outcome.
func (m *Metrics) KickPublishResult(ok bool) {
	if m == nil {
		return
	}
	m.KickPublishTotal.WithLabelValues(result(ok)).Inc()
}

func (m *Metrics) DuplicateLoginKick(game, path string) {
	if m == nil {
		return
	}
	switch path {
	case DuplicateKickLocal, DuplicateKickRemote, DuplicateKickSelfCheck, DuplicateKickOwnershipCheck:
	default:
		return
	}
	m.DuplicateLoginKicksTotal.WithLabelValues(m.GameLabel(game), path).Inc()
}

func (m *Metrics) GatewayKickPublishResult(ok bool) {
	if m == nil {
		return
	}
	label := "error"
	if ok {
		label = ResultOK
	}
	m.GatewayKickPublishTotal.WithLabelValues(label).Inc()
}

// EnterWorldResult records one map-assignment outcome. game must come from a verified claim only.
func (m *Metrics) EnterWorldResult(game string, ok bool) {
	if m == nil {
		return
	}
	m.EnterWorldTotal.WithLabelValues(m.GameLabel(game), result(ok)).Inc()
}

// AllocationResult records an allocator outcome for the default game. Registry
// call sites move to AllocationResultGame in l3-routing.
func (m *Metrics) AllocationResult(ok bool) {
	m.AllocationResultGame(constants.DefaultGameID, ok)
}

// AllocationResultGame records an allocator outcome. game must come from a verified claim only.
func (m *Metrics) AllocationResultGame(game string, ok bool) {
	if m == nil {
		return
	}
	m.AllocationsTotal.WithLabelValues(m.GameLabel(game), result(ok)).Inc()
}

// SessionCheckResult records a session validation outcome. game must come from
// a verified claim only; result must be one of the SessionCheck* constants.
func (m *Metrics) SessionCheckResult(game, result string) {
	if m == nil {
		return
	}
	m.SessionChecksTotal.WithLabelValues(m.GameLabel(game), result).Inc()
}

// SetRedisUp records the outcome of a Redis dependency probe.
func (m *Metrics) SetRedisUp(up bool) {
	if m == nil {
		return
	}
	m.RedisUp.Set(boolGauge(up))
}

// SetRelayUp records whether the event relay is subscribed.
func (m *Metrics) SetRelayUp(up bool) {
	if m == nil {
		return
	}
	m.RelayUp.Set(boolGauge(up))
}

// StreamGroupLost records n consumer-group recoveries. n comes from a sampled
// monotonic counter, so callers pass the delta since the last sample.
func (m *Metrics) StreamGroupLost(n int64) {
	if m == nil || n <= 0 {
		return
	}
	m.StreamGroupLossTotal.Add(float64(n))
}

func boolGauge(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// UnversionedHandshake records one client admitted without advertising a wire
// protocol version.
func (m *Metrics) UnversionedHandshake() {
	if m == nil {
		return
	}
	m.UnversionedHandshakesTotal.Inc()
}

// ProtocolVersionRefused records one client refused for an unsupported wire
// protocol version.
func (m *Metrics) ProtocolVersionRefused() {
	if m == nil {
		return
	}
	m.ProtocolVersionRefusedTotal.Inc()
}

// RateLimited records one request rejected by a rate limiter. reason must be
// one of the RateLimitReason* constants — it is a metric label, so it must stay
// a small closed set and must never carry an IP or user id.
func (m *Metrics) RateLimited(reason string) {
	if m == nil {
		return
	}
	m.RateLimitedTotal.WithLabelValues(reason).Inc()
}

// SglCompat records one EnterWorld SGL compatibility decision. outcome must be
// one of the SglCompat* constants; any other value is ignored so a caller can
// never mint a new series.
func (m *Metrics) SglCompat(outcome string) {
	if m == nil {
		return
	}
	for _, known := range sglCompatOutcomes {
		if outcome == known {
			m.SglCompatTotal.WithLabelValues(outcome).Inc()
			return
		}
	}
}

// RelayEvent records one event delivered by the relay.
func (m *Metrics) RelayEvent() {
	if m == nil {
		return
	}
	m.RelayEventsTotal.Inc()
}

func result(ok bool) string {
	if ok {
		return ResultOK
	}
	return ResultFail
}

// Server is a running metrics HTTP listener.
type Server struct {
	http *http.Server
	ln   net.Listener
}

// Addr returns the resolved listen address (useful when the port was :0).
func (s *Server) Addr() string {
	if s == nil || s.ln == nil {
		return ""
	}
	return s.ln.Addr().String()
}

// Shutdown stops the listener, waiting up to 5s for in-flight scrapes.
func (s *Server) Shutdown() error {
	if s == nil || s.http == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.http.Shutdown(ctx); err != nil {
		return fmt.Errorf("metrics server shutdown: %w", err)
	}
	return nil
}

// DependencyChecker reports the health of an external dependency. It must
// honour its context and return promptly — it runs inside readiness handlers
// and periodic probes.
type DependencyChecker func(context.Context) error

// Readiness is a mutable set of dependency checks backing /readyz.
//
// It exists because the metrics listener is deliberately started before the
// storage backend is wired (so a crash-looping gateway is still scrapeable and
// probeable), which means the Redis client does not exist yet at that point.
// Registering checks afterwards from main while probe requests are already
// being served is a data race, so the set guards itself.
type Readiness struct {
	mu     sync.RWMutex
	checks map[string]DependencyChecker
}

// NewReadiness returns an empty check set. A set with no checks is always
// ready, which is the correct answer for the memory backend: it has no external
// dependency to be unready about.
func NewReadiness() *Readiness {
	return &Readiness{checks: make(map[string]DependencyChecker)}
}

// Register adds (or replaces) a named check. A nil Readiness is a no-op so
// callers never have to nil-check.
func (r *Readiness) Register(name string, check DependencyChecker) {
	if r == nil || check == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.checks[name] = check
}

// snapshot copies the checks so probes never hold the lock while running them —
// a slow dependency must not block Register or another probe.
func (r *Readiness) snapshot() map[string]DependencyChecker {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]DependencyChecker, len(r.checks))
	for k, v := range r.checks {
		out[k] = v
	}
	return out
}

// SetTransportPosture publishes the listener's confidentiality posture.
//
// Called once, at listen time, from the composition root: the posture is
// configuration, not something the gateway discovers. Both gauges are set even
// when they are 0 — that is the entire reason they are gauges rather than
// counters, since a counter that never increments is absent from /metrics and a
// security question must never be answered by a missing field.
func (m *Metrics) SetTransportPosture(p transport.TransportPosture) {
	if m == nil {
		return
	}
	encrypted, authenticated := 0.0, 0.0
	if p.Encrypted {
		encrypted = 1
	}
	if p.Authenticated {
		authenticated = 1
	}
	m.TransportEncrypted.WithLabelValues(p.Transport, p.Cipher).Set(encrypted)
	m.TransportAuthenticated.WithLabelValues(p.Transport, p.Cipher).Set(authenticated)
}

// Handler builds the metrics mux with no dependency checks: /readyz then
// degrades to a pure process check.
func Handler(g prometheus.Gatherer) http.Handler {
	return HandlerWithChecks(g, nil)
}

// HandlerWithChecks builds the metrics mux:
//
//   - /metrics  promhttp over g.
//   - /healthz  liveness. Always 200 while the process is alive, *even when a
//     dependency is down*.
//   - /readyz   readiness. 200 only when every check passes; 503 with the
//     failing check names otherwise.
//
// Why the split matters: Kubernetes restarts a container that fails liveness
// but only removes it from service on a readiness failure. Wiring Redis into
// /healthz would mean a Redis outage triggers a rolling restart of every
// gateway pod simultaneously — killing the connections of players whose
// gameplay does not touch Redis at all (the gateway is not in the gameplay data
// path, ADR-3), and hammering Redis with reconnect storms exactly when it is
// least able to cope. A restart cannot fix a sick dependency, so liveness must
// not depend on one. Readiness is the correct signal: stop sending *new* logins
// to a gateway that cannot reach Redis, keep the process and its existing
// connections alive.
func HandlerWithChecks(g prometheus.Gatherer, ready *Readiness) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(g, promhttp.HandlerOpts{}))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readyzTimeout)
		defer cancel()

		var failed []string
		for name, check := range ready.snapshot() {
			if err := check(ctx); err != nil {
				failed = append(failed, name)
			}
		}
		sort.Strings(failed)

		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if len(failed) > 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			// Names only, never the error text: this endpoint is often exposed
			// more widely than intended and the errors carry internal addresses.
			_, _ = fmt.Fprintf(w, "not ready: %s\n", strings.Join(failed, ","))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ready\n"))
	})
	return mux
}

// readyzTimeout bounds the whole readiness probe so a hung dependency cannot
// pile up probe handlers.
const readyzTimeout = 2 * time.Second

// Serve binds addr and serves the metrics handler in a background goroutine.
// An empty addr disables metrics entirely and returns (nil, nil).
func Serve(addr string, g prometheus.Gatherer, log *slog.Logger) (*Server, error) {
	return ServeWithChecks(addr, g, nil, log)
}

// ServeWithChecks is Serve with a readiness set wired into /readyz. Checks may
// be registered on ready after this returns.
func ServeWithChecks(addr string, g prometheus.Gatherer, ready *Readiness, log *slog.Logger) (*Server, error) {
	if addr == "" {
		return nil, nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("metrics listen %s: %w", addr, err)
	}
	srv := &Server{
		http: &http.Server{
			Handler:           HandlerWithChecks(g, ready),
			ReadHeaderTimeout: 5 * time.Second,
		},
		ln: ln,
	}
	go func() {
		if serr := srv.http.Serve(ln); serr != nil && !errors.Is(serr, http.ErrServerClosed) && log != nil {
			log.Error("metrics server exited", "err", serr)
		}
	}()
	if log != nil {
		log.Info("metrics listening", "addr", ln.Addr().String(), "paths", "/metrics,/healthz,/readyz")
	}
	return srv, nil
}
