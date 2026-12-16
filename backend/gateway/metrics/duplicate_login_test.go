package metrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestDuplicateLoginMetrics(t *testing.T) {
	for _, path := range []string{DuplicateKickLocal, DuplicateKickRemote, DuplicateKickSelfCheck, DuplicateKickOwnershipCheck} {
		t.Run(path, func(t *testing.T) {
			reg := prometheus.NewRegistry()
			m := New(reg)
			m.SetGames([]string{"cuvara", "foo"})
			var absent *Metrics
			absent.DuplicateLoginKick("foo", path)
			m.DuplicateLoginKick("foo", path)
			m.DuplicateLoginKick("untrusted-game", path)
			m.DuplicateLoginKick("foo", "untrusted-path")
			for _, game := range []string{"foo", GameOther} {
				if got := testutil.ToFloat64(m.DuplicateLoginKicksTotal.WithLabelValues(game, path)); got != 1 {
					t.Fatalf("%s/%s = %v", game, path, got)
				}
			}
			families, err := reg.Gather()
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, family := range families {
				if family.GetName() != "gateway_duplicate_login_kicks_total" {
					continue
				}
				found = true
				for _, metric := range family.Metric {
					for _, label := range metric.Label {
						if label.GetValue() == "untrusted-path" || label.GetValue() == "untrusted-game" {
							t.Fatalf("unbounded label = %v", label)
						}
					}
				}
			}
			if !found {
				t.Fatal("duplicate-login metric was not registered")
			}
			m.SetGames([]string{"cuvara"})
			if got := testutil.CollectAndCount(m.DuplicateLoginKicksTotal); got != 5 {
				t.Fatalf("series after game removal = %d, want 5", got)
			}
		})
	}
}

func TestGatewayKickPublishMetrics(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := New(reg)
	var absent *Metrics
	absent.GatewayKickPublishResult(true)
	m.GatewayKickPublishResult(true)
	m.GatewayKickPublishResult(false)
	for _, label := range []string{"ok", "error"} {
		if got := testutil.ToFloat64(m.GatewayKickPublishTotal.WithLabelValues(label)); got != 1 {
			t.Fatalf("publish %s = %v", label, got)
		}
	}
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() == "gateway_gateway_kick_publish_total" && len(family.Metric) == 2 {
			return
		}
	}
	t.Fatal("gateway publish metric was not registered with two result series")
}
