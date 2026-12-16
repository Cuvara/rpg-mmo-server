package metrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestAllocationMetrics(t *testing.T) {
	for _, tc := range []struct {
		name      string
		metric    string
		label     string
		record    func(*Metrics, string, string)
		collector func(*Metrics) *prometheus.CounterVec
	}{
		{"map contention", "gateway_allocation_lock_contention_total", AllocationKindMap, (*Metrics).AllocationLockContention, func(m *Metrics) *prometheus.CounterVec { return m.AllocationLockContentionTotal }},
		{"player contention", "gateway_allocation_lock_contention_total", AllocationKindPlayer, (*Metrics).AllocationLockContention, func(m *Metrics) *prometheus.CounterVec { return m.AllocationLockContentionTotal }},
		{"map lease lost", "gateway_allocation_lease_lost_total", AllocationKindMap, (*Metrics).AllocationLeaseLost, func(m *Metrics) *prometheus.CounterVec { return m.AllocationLeaseLostTotal }},
		{"player lease lost", "gateway_allocation_lease_lost_total", AllocationKindPlayer, (*Metrics).AllocationLeaseLost, func(m *Metrics) *prometheus.CounterVec { return m.AllocationLeaseLostTotal }},
		{"reuse", "gateway_allocation_retries_total", AllocationRetryReservationReused, (*Metrics).AllocationRetry, func(m *Metrics) *prometheus.CounterVec { return m.AllocationRetriesTotal }},
		{"wait", "gateway_allocation_retries_total", AllocationRetryLockWait, (*Metrics).AllocationRetry, func(m *Metrics) *prometheus.CounterVec { return m.AllocationRetriesTotal }},
		{"slot ok", "gateway_slot_reservations_total", SlotReservationOK, (*Metrics).SlotReservationResult, func(m *Metrics) *prometheus.CounterVec { return m.SlotReservationsTotal }},
		{"slot existing", "gateway_slot_reservations_total", SlotReservationExisting, (*Metrics).SlotReservationResult, func(m *Metrics) *prometheus.CounterVec { return m.SlotReservationsTotal }},
		{"slot full", "gateway_slot_reservations_total", SlotReservationFull, (*Metrics).SlotReservationResult, func(m *Metrics) *prometheus.CounterVec { return m.SlotReservationsTotal }},
		{"slot error", "gateway_slot_reservations_total", SlotReservationError, (*Metrics).SlotReservationResult, func(m *Metrics) *prometheus.CounterVec { return m.SlotReservationsTotal }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := prometheus.NewRegistry()
			m := New(reg)
			m.SetGames([]string{"cuvara", "ember"})
			tc.record(nil, "cuvara", tc.label) // Every helper is nil-safe.
			tc.record(m, "ember", tc.label)
			tc.record(m, "unconfigured-client-game", tc.label)
			tc.record(m, "ember", "untrusted_error_text")
			vec := tc.collector(m)
			if got := testutil.ToFloat64(vec.WithLabelValues("ember", tc.label)); got != 1 {
				t.Fatalf("ember counter = %v", got)
			}
			if got := testutil.ToFloat64(vec.WithLabelValues(GameOther, tc.label)); got != 1 {
				t.Fatalf("other counter = %v", got)
			}
			families, err := reg.Gather()
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, family := range families {
				if family.GetName() != tc.metric {
					continue
				}
				found = true
				for _, metric := range family.Metric {
					if len(metric.Label) != 2 {
						t.Fatalf("labels = %v", metric.Label)
					}
					for _, label := range metric.Label {
						if label.GetValue() == "untrusted_error_text" || label.GetValue() == "unconfigured-client-game" {
							t.Fatalf("unbounded label = %v", label)
						}
					}
				}
			}
			if !found {
				t.Fatalf("%s was not registered", tc.metric)
			}
			m.SetGames([]string{"cuvara"})
			if _, err := reg.Gather(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAllocationMetricsGamesReplaceSeries(t *testing.T) {
	m := New(prometheus.NewRegistry())
	m.SetGames([]string{"cuvara", "ember"})
	m.SetGames([]string{"cuvara"})
	for _, tc := range []struct {
		name      string
		collector *prometheus.CounterVec
		want      int
	}{
		{"contention", m.AllocationLockContentionTotal, 2},
		{"lease lost", m.AllocationLeaseLostTotal, 2},
		{"retry", m.AllocationRetriesTotal, 2},
		{"slots", m.SlotReservationsTotal, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := testutil.CollectAndCount(tc.collector); got != tc.want {
				t.Fatalf("series = %d, want %d", got, tc.want)
			}
		})
	}
}
