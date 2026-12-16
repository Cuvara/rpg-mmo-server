package metrics

// Coordination labels are a closed set; never label by a map, player or error.
const (
	AllocationKindMap                = "map"
	AllocationKindPlayer             = "player"
	AllocationRetryReservationReused = "reservation_reused"
	AllocationRetryLockWait          = "lock_wait"
	SlotReservationOK                = "ok"
	SlotReservationExisting          = "existing"
	SlotReservationFull              = "full"
	SlotReservationError             = "error"
)

func (m *Metrics) coordinationSeries(game string, remove bool) {
	for _, kind := range []string{AllocationKindMap, AllocationKindPlayer} {
		if remove {
			m.AllocationLockContentionTotal.DeleteLabelValues(game, kind)
			m.AllocationLeaseLostTotal.DeleteLabelValues(game, kind)
		} else {
			m.AllocationLockContentionTotal.WithLabelValues(game, kind)
			m.AllocationLeaseLostTotal.WithLabelValues(game, kind)
		}
	}
	for _, reason := range []string{AllocationRetryReservationReused, AllocationRetryLockWait} {
		if remove {
			m.AllocationRetriesTotal.DeleteLabelValues(game, reason)
		} else {
			m.AllocationRetriesTotal.WithLabelValues(game, reason)
		}
	}
	for _, result := range []string{SlotReservationOK, SlotReservationExisting, SlotReservationFull, SlotReservationError} {
		if remove {
			m.SlotReservationsTotal.DeleteLabelValues(game, result)
		} else {
			m.SlotReservationsTotal.WithLabelValues(game, result)
		}
	}
}

// AllocationLockContention records a held map or player lease.
func (m *Metrics) AllocationLockContention(game, kind string) {
	if m != nil && (kind == AllocationKindMap || kind == AllocationKindPlayer) {
		m.AllocationLockContentionTotal.WithLabelValues(m.GameLabel(game), kind).Inc()
	}
}

// AllocationLeaseLost records a fenced operation or release that lost ownership.
func (m *Metrics) AllocationLeaseLost(game, kind string) {
	if m != nil && (kind == AllocationKindMap || kind == AllocationKindPlayer) {
		m.AllocationLeaseLostTotal.WithLabelValues(m.GameLabel(game), kind).Inc()
	}
}

// AllocationRetry records a bounded wait or idempotent reservation reuse.
func (m *Metrics) AllocationRetry(game, reason string) {
	if m != nil && (reason == AllocationRetryReservationReused || reason == AllocationRetryLockWait) {
		m.AllocationRetriesTotal.WithLabelValues(m.GameLabel(game), reason).Inc()
	}
}

// SlotReservationResult records a slot attempt's closed-set result.
func (m *Metrics) SlotReservationResult(game, result string) {
	if m != nil && (result == SlotReservationOK || result == SlotReservationExisting || result == SlotReservationFull || result == SlotReservationError) {
		m.SlotReservationsTotal.WithLabelValues(m.GameLabel(game), result).Inc()
	}
}
