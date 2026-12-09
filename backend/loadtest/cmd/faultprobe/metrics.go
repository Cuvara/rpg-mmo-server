package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// overrunsMetric is the counter a malformed-input case must not move
// (gameserver-dotnet/docs/METRICS.md: base ticks whose work exceeded the period).
const overrunsMetric = "gameserver_tick_overruns_total"

// metricSample is one scrape: full series key ("name{labels}") to value.
type metricSample map[string]float64

// parsePromText reads Prometheus text exposition and keeps the series whose key
// matches re. Comments, histograms' _bucket series that do not match, and
// unparsable lines are skipped.
func parsePromText(r io.Reader, re *regexp.Regexp) (metricSample, error) {
	out := metricSample{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// The value is the first field after the series key; the key may
		// contain spaces only inside quoted label values, so split on the last
		// '}' when there is one.
		var key, rest string
		if i := strings.LastIndexByte(line, '}'); i >= 0 {
			key, rest = line[:i+1], strings.TrimSpace(line[i+1:])
		} else {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			key, rest = f[0], strings.Join(f[1:], " ")
		}
		if re != nil && !re.MatchString(key) {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		v, err := strconv.ParseFloat(fields[0], 64)
		if err != nil || math.IsNaN(v) {
			continue
		}
		out[key] = v
	}
	return out, sc.Err()
}

// metricName strips the label set from a series key.
func metricName(key string) string {
	if i := strings.IndexByte(key, '{'); i >= 0 {
		return key[:i]
	}
	return key
}

// diffSamples returns after-before for every series present in either sample
// whose value changed. A series that appeared counts from 0.
func diffSamples(before, after metricSample) map[string]float64 {
	out := map[string]float64{}
	for k, a := range after {
		if d := a - before[k]; d != 0 {
			out[k] = d
		}
	}
	for k, b := range before {
		if _, ok := after[k]; !ok && b != 0 {
			out[k] = -b
		}
	}
	return out
}

// sumByName adds every series of one metric in a delta map.
func sumByName(delta map[string]float64, name string) float64 {
	var s float64
	for k, v := range delta {
		if metricName(k) == name {
			s += v
		}
	}
	return s
}

// numericFields keeps the top-level numeric fields of a /status JSON document.
func numericFields(r io.Reader) (metricSample, error) {
	var doc map[string]any
	if err := json.NewDecoder(io.LimitReader(r, 8<<20)).Decode(&doc); err != nil {
		return nil, err
	}
	out := metricSample{}
	for k, v := range doc {
		if f, ok := v.(float64); ok {
			out[k] = f
		}
	}
	return out, nil
}

// scraper fetches /metrics and /status documents. A failed scrape is recorded
// on the case, never fatal: the counters are corroboration, the health check is
// the verdict.
type scraper struct {
	hc *http.Client
	re *regexp.Regexp
}

func (s *scraper) get(ctx context.Context, url string, parse func(io.Reader) (metricSample, error)) (metricSample, error) {
	if url == "" {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: status %d", url, resp.StatusCode)
	}
	return parse(resp.Body)
}

func (s *scraper) metrics(ctx context.Context, url string) (metricSample, error) {
	return s.get(ctx, url, func(r io.Reader) (metricSample, error) { return parsePromText(r, s.re) })
}

func (s *scraper) status(ctx context.Context, url string) (metricSample, error) {
	return s.get(ctx, url, numericFields)
}

// scrapeSet is one before-or-after reading of every configured source.
type scrapeSet struct {
	GS, GW, Status metricSample
	Errors         []string
}

func (p *prober) scrapeAll(ctx context.Context) scrapeSet {
	var set scrapeSet
	var err error
	if set.GS, err = p.scrape.metrics(ctx, p.cfg.GSMetricsURL); err != nil {
		set.Errors = append(set.Errors, "gameserver metrics: "+err.Error())
	}
	if set.GW, err = p.scrape.metrics(ctx, p.cfg.GWMetricsURL); err != nil {
		set.Errors = append(set.Errors, "gateway metrics: "+err.Error())
	}
	if set.Status, err = p.scrape.status(ctx, p.cfg.GSStatusURL); err != nil {
		set.Errors = append(set.Errors, "gameserver status: "+err.Error())
	}
	return set
}

// sortedKeys returns the map's keys in order, for stable text output.
func sortedKeys(m map[string]float64) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
