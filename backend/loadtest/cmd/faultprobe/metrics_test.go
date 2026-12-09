package main

import (
	"regexp"
	"strings"
	"testing"
)

const promSample = `# HELP gameserver_tick_overruns_total Base ticks over budget.
# TYPE gameserver_tick_overruns_total counter
gameserver_tick_overruns_total{map_id="map_01",game="cuvara"} 3
gameserver_kcp_datagrams_dropped_total{map_id="map_01",game="cuvara",reason="bad_crypto"} 10
gameserver_kcp_datagrams_dropped_total{map_id="map_01",game="cuvara",reason="oversize"} 1
gameserver_kcp_sessions{map_id="map_01",game="cuvara"} 2
gameserver_tick_duration_seconds_bucket{le="0.005"} 100
gameserver_players_online 4
gateway_connections_active 1
weird line without value
gameserver_handshakes_rejected_total{reason="label with spaces } inside"} 5
`

func TestParsePromText(t *testing.T) {
	re := regexp.MustCompile(defaultMetricsMatch)
	got, err := parsePromText(strings.NewReader(promSample), re)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{
		`gameserver_tick_overruns_total{map_id="map_01",game="cuvara"}`:                             3,
		`gameserver_kcp_datagrams_dropped_total{map_id="map_01",game="cuvara",reason="bad_crypto"}`: 10,
		`gameserver_kcp_datagrams_dropped_total{map_id="map_01",game="cuvara",reason="oversize"}`:   1,
		`gameserver_kcp_sessions{map_id="map_01",game="cuvara"}`:                                    2,
		`gameserver_players_online`:  4,
		`gateway_connections_active`: 1,
		`gameserver_handshakes_rejected_total{reason="label with spaces } inside"}`: 5,
	}
	if len(got) != len(want) {
		t.Fatalf("got %d series %v, want %d", len(got), got, len(want))
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	if _, ok := got[`gameserver_tick_duration_seconds_bucket{le="0.005"}`]; ok {
		t.Error("histogram bucket should not match the default filter")
	}
}

func TestDiffAndSum(t *testing.T) {
	before := metricSample{`a_total{r="x"}`: 1, `a_total{r="y"}`: 5, "gone": 2, "same": 7}
	after := metricSample{`a_total{r="x"}`: 4, `a_total{r="y"}`: 5, "new": 3, "same": 7}
	d := diffSamples(before, after)
	if len(d) != 3 || d[`a_total{r="x"}`] != 3 || d["new"] != 3 || d["gone"] != -2 {
		t.Fatalf("diff = %v", d)
	}
	if s := sumByName(d, "a_total"); s != 3 {
		t.Fatalf("sum = %v", s)
	}
	if metricName(`a_total{r="x"}`) != "a_total" || metricName("plain") != "plain" {
		t.Fatal("metricName")
	}
}

func TestNumericFields(t *testing.T) {
	got, err := numericFields(strings.NewReader(`{"players_online": 3, "handshakes_rejected": 7, "map_id": "map_01", "kcp_connections": []}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["players_online"] != 3 || got["handshakes_rejected"] != 7 {
		t.Fatalf("got %v", got)
	}
	if _, err := numericFields(strings.NewReader("not json")); err == nil {
		t.Fatal("bad JSON accepted")
	}
}
