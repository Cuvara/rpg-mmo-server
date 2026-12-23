package metrics

import "time"

// Result label values for gateway_moderation_checks_total (ADR-37 decision 3).
const (
	// ModerationCheckOK is a login the moderation check admitted.
	ModerationCheckOK = "ok"
	// ModerationCheckBanned is a login refused because the user is banned.
	ModerationCheckBanned = "banned"
	// ModerationCheckErrorOpen is a login admitted because Nakama did not
	// answer and the fail policy is open (the default).
	ModerationCheckErrorOpen = "error_open"
	// ModerationCheckErrorClosed is a login refused because Nakama did not
	// answer and the fail policy is closed.
	ModerationCheckErrorClosed = "error_closed"
)

// Scope label values for gateway_moderation_polls_total.
const (
	ModerationScopeGame    = "game"
	ModerationScopeAccount = "account"
)

// Kind label values for gateway_moderation_evictions_total. Only the two
// moderation kinds the gateway acts on; mute and lift never evict.
const (
	ModerationKindBan  = "ban"
	ModerationKindKick = "kick"
)

// Path label values for gateway_moderation_evictions_total.
const (
	// ModerationPathLocal is a socket on this gateway closed with MsgKick.
	ModerationPathLocal = "local"
	// ModerationPathGameServer is a session_superseded event published on
	// events:kick so the game server closes the gameplay connection.
	ModerationPathGameServer = "game_server"
)

// preCreateModerationSeries creates every moderation series at zero, so a
// dashboard sees "no bans yet" instead of a missing series. Only called on a
// registered metric set, like the other zero baselines in New.
func (m *Metrics) preCreateModerationSeries() {
	for _, result := range []string{ModerationCheckOK, ModerationCheckBanned, ModerationCheckErrorOpen, ModerationCheckErrorClosed} {
		m.ModerationChecksTotal.WithLabelValues(result)
	}
	for _, scope := range []string{ModerationScopeGame, ModerationScopeAccount} {
		m.ModerationPollsTotal.WithLabelValues(scope, ResultOK)
		m.ModerationPollsTotal.WithLabelValues(scope, "error")
	}
	for _, kind := range []string{ModerationKindBan, ModerationKindKick} {
		for _, path := range []string{ModerationPathLocal, ModerationPathGameServer} {
			m.ModerationEvictionsTotal.WithLabelValues(kind, path)
		}
	}
}

// ModerationCheck records one MsgAuth moderation check outcome. result must be
// one of the ModerationCheck* constants; any other value is ignored so the
// label set stays closed.
func (m *Metrics) ModerationCheck(result string) {
	if m == nil {
		return
	}
	switch result {
	case ModerationCheckOK, ModerationCheckBanned, ModerationCheckErrorOpen, ModerationCheckErrorClosed:
	default:
		return
	}
	m.ModerationChecksTotal.WithLabelValues(result).Inc()
}

// ObserveModerationCheck records how long one moderation_check call took.
func (m *Metrics) ObserveModerationCheck(elapsed time.Duration) {
	if m == nil {
		return
	}
	m.ModerationCheckDurationSeconds.Observe(elapsed.Seconds())
}

// ModerationPollResult records one moderation event poll. scope must be
// ModerationScopeGame or ModerationScopeAccount; any other value is ignored.
// It satisfies moderation.PollMetrics.
func (m *Metrics) ModerationPollResult(scope string, ok bool) {
	if m == nil {
		return
	}
	switch scope {
	case ModerationScopeGame, ModerationScopeAccount:
	default:
		return
	}
	label := "error"
	if ok {
		label = ResultOK
	}
	m.ModerationPollsTotal.WithLabelValues(scope, label).Inc()
}

// ModerationEviction records one moderation eviction. kind must be a
// ModerationKind* constant and path a ModerationPath* constant; any other value
// is ignored.
func (m *Metrics) ModerationEviction(kind, path string) {
	if m == nil {
		return
	}
	switch kind {
	case ModerationKindBan, ModerationKindKick:
	default:
		return
	}
	switch path {
	case ModerationPathLocal, ModerationPathGameServer:
	default:
		return
	}
	m.ModerationEvictionsTotal.WithLabelValues(kind, path).Inc()
}
