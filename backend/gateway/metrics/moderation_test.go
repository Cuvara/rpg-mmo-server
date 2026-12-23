package metrics

import (
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
)

func TestModerationMetrics_NilSafe(t *testing.T) {
	var m *Metrics
	// Every helper must be a no-op on a nil metric set, like the others.
	m.ModerationCheck(ModerationCheckBanned)
	m.ObserveModerationCheck(time.Second)
	m.ModerationPollResult(ModerationScopeGame, true)
	m.ModerationEviction(ModerationKindBan, ModerationPathLocal)
}

func TestModerationMetrics_Registered(t *testing.T) {
	reg := prometheus.NewRegistry()
	New(reg)
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	// Zero baselines: every closed label set exists before the first event.
	want := map[string]int{
		"gateway_moderation_checks_total":           4,
		"gateway_moderation_check_duration_seconds": 1,
		"gateway_moderation_polls_total":            4,
		"gateway_moderation_evictions_total":        4,
	}
	got := map[string]int{}
	for _, family := range families {
		if _, ok := want[family.GetName()]; ok {
			got[family.GetName()] = len(family.Metric)
		}
	}
	for name, series := range want {
		if got[name] != series {
			t.Errorf("%s series = %d, want %d", name, got[name], series)
		}
	}
}

func TestModerationMetrics_Check(t *testing.T) {
	for _, result := range []string{ModerationCheckOK, ModerationCheckBanned, ModerationCheckErrorOpen, ModerationCheckErrorClosed} {
		t.Run(result, func(t *testing.T) {
			m := New(prometheus.NewRegistry())
			m.ModerationCheck(result)
			m.ModerationCheck("untrusted_error_text")
			if got := testutil.ToFloat64(m.ModerationChecksTotal.WithLabelValues(result)); got != 1 {
				t.Errorf("checks{result=%q} = %v, want 1", result, got)
			}
			if got := testutil.CollectAndCount(m.ModerationChecksTotal); got != 4 {
				t.Errorf("unknown result created a series: %d series, want 4", got)
			}
		})
	}
}

func TestModerationMetrics_CheckDuration(t *testing.T) {
	m := New(prometheus.NewRegistry())
	m.ObserveModerationCheck(250 * time.Millisecond)
	var sample dto.Metric
	if err := m.ModerationCheckDurationSeconds.Write(&sample); err != nil {
		t.Fatal(err)
	}
	if got := sample.GetHistogram().GetSampleCount(); got != 1 {
		t.Errorf("count = %d, want 1", got)
	}
	if got := sample.GetHistogram().GetSampleSum(); got != 0.25 {
		t.Errorf("sum = %v, want 0.25", got)
	}
}

func TestModerationMetrics_Poll(t *testing.T) {
	tests := []struct {
		scope string
		ok    bool
		label string
	}{
		{ModerationScopeGame, true, ResultOK},
		{ModerationScopeGame, false, "error"},
		{ModerationScopeAccount, true, ResultOK},
		{ModerationScopeAccount, false, "error"},
	}
	for _, tt := range tests {
		t.Run(tt.scope+"/"+tt.label, func(t *testing.T) {
			m := New(prometheus.NewRegistry())
			m.ModerationPollResult(tt.scope, tt.ok)
			m.ModerationPollResult("bogus", tt.ok)
			if got := testutil.ToFloat64(m.ModerationPollsTotal.WithLabelValues(tt.scope, tt.label)); got != 1 {
				t.Errorf("polls{%s,%s} = %v, want 1", tt.scope, tt.label, got)
			}
			if got := testutil.CollectAndCount(m.ModerationPollsTotal); got != 4 {
				t.Errorf("unknown scope created a series: %d series, want 4", got)
			}
		})
	}
}

func TestModerationMetrics_Eviction(t *testing.T) {
	tests := []struct{ kind, path string }{
		{ModerationKindBan, ModerationPathLocal},
		{ModerationKindBan, ModerationPathGameServer},
		{ModerationKindKick, ModerationPathLocal},
		{ModerationKindKick, ModerationPathGameServer},
	}
	for _, tt := range tests {
		t.Run(tt.kind+"/"+tt.path, func(t *testing.T) {
			m := New(prometheus.NewRegistry())
			m.ModerationEviction(tt.kind, tt.path)
			m.ModerationEviction("mute", tt.path)
			m.ModerationEviction(tt.kind, "bogus")
			if got := testutil.ToFloat64(m.ModerationEvictionsTotal.WithLabelValues(tt.kind, tt.path)); got != 1 {
				t.Errorf("evictions{%s,%s} = %v, want 1", tt.kind, tt.path, got)
			}
			if got := testutil.CollectAndCount(m.ModerationEvictionsTotal); got != 4 {
				t.Errorf("unknown label created a series: %d series, want 4", got)
			}
		})
	}
}

func TestModerationMetrics_UnregisteredSet(t *testing.T) {
	// New(nil) skips the zero baselines; recording still works.
	m := New(nil)
	m.ModerationCheck(ModerationCheckOK)
	m.ModerationPollResult(ModerationScopeAccount, true)
	m.ModerationEviction(ModerationKindKick, ModerationPathLocal)
	if got := testutil.ToFloat64(m.ModerationChecksTotal.WithLabelValues(ModerationCheckOK)); got != 1 {
		t.Errorf("checks = %v, want 1", got)
	}
	if got := testutil.ToFloat64(m.ModerationPollsTotal.WithLabelValues(ModerationScopeAccount, ResultOK)); got != 1 {
		t.Errorf("polls = %v, want 1", got)
	}
	if got := testutil.ToFloat64(m.ModerationEvictionsTotal.WithLabelValues(ModerationKindKick, ModerationPathLocal)); got != 1 {
		t.Errorf("evictions = %v, want 1", got)
	}
}
