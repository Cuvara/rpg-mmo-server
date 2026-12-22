package metrics_test

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/duycuong/rpg-mmo/gateway/metrics"
	"github.com/duycuong/rpg-mmo/gateway/registry"
)

// The outcome labels are repeated in metrics because registry imports metrics.
// This pins them to the registry values so the two cannot drift.
func TestSglCompatOutcomesMatchRegistry(t *testing.T) {
	for _, tc := range []struct {
		name     string
		metric   string
		registry registry.CompatOutcome
	}{
		{"match", metrics.SglCompatMatch, registry.CompatMatch},
		{"not_checked", metrics.SglCompatNotChecked, registry.CompatNotChecked},
		{"mismatch_refused", metrics.SglCompatMismatchRefused, registry.CompatMismatchRefused},
		{"mismatch_warned", metrics.SglCompatMismatchWarned, registry.CompatMismatchWarned},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.metric != string(tc.registry) {
				t.Fatalf("metrics label %q != registry outcome %q", tc.metric, tc.registry)
			}
		})
	}
}

// New pre-creates all four outcome series at zero so rate() has a baseline,
// SglCompat increments exactly the named series, and an unknown outcome mints
// no new series.
func TestSglCompatCounter(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := metrics.New(reg)

	if got := testutil.CollectAndCount(m.SglCompatTotal); got != 4 {
		t.Fatalf("gateway_sgl_compat_total: %d series after New, want 4", got)
	}

	for _, tc := range []struct {
		name    string
		outcome string
		times   int
	}{
		{"match", metrics.SglCompatMatch, 3},
		{"not_checked", metrics.SglCompatNotChecked, 2},
		{"mismatch_refused", metrics.SglCompatMismatchRefused, 1},
		{"mismatch_warned", metrics.SglCompatMismatchWarned, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i := 0; i < tc.times; i++ {
				m.SglCompat(tc.outcome)
			}
			if got := testutil.ToFloat64(m.SglCompatTotal.WithLabelValues(tc.outcome)); got != float64(tc.times) {
				t.Fatalf("%s = %v, want %d", tc.outcome, got, tc.times)
			}
		})
	}

	m.SglCompat("bogus")
	m.SglCompat("")
	if got := testutil.CollectAndCount(m.SglCompatTotal); got != 4 {
		t.Fatalf("gateway_sgl_compat_total: %d series after unknown outcomes, want 4", got)
	}
}

func TestSglCompatNilSafe(t *testing.T) {
	var m *metrics.Metrics
	m.SglCompat(metrics.SglCompatMatch)
}

// The refusal latency label is a pre-created series of the session setup
// histogram: an observation lands instead of being dropped as unknown.
func TestSglMismatchLatencyLabel(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := metrics.New(reg)
	m.ObserveSessionSetupDuration(metrics.LatencySglMismatch, 0)

	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() != "gateway_session_setup_duration_seconds" {
			continue
		}
		for _, metric := range family.Metric {
			for _, label := range metric.Label {
				if label.GetName() == "result" && label.GetValue() == metrics.LatencySglMismatch {
					if got := metric.GetHistogram().GetSampleCount(); got != 1 {
						t.Fatalf("sgl_mismatch sample count = %d, want 1", got)
					}
					return
				}
			}
		}
	}
	t.Fatal("no gateway_session_setup_duration_seconds{result=\"sgl_mismatch\"} series")
}
