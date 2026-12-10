package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"
)

// Report is the JSON document the probe writes. It carries no secret: the
// settings record only whether each secret was set.
type Report struct {
	Tool       string           `json:"tool"`
	RunID      string           `json:"run_id"`
	StartedAt  time.Time        `json:"started_at"`
	FinishedAt time.Time        `json:"finished_at"`
	Settings   Settings         `json:"settings"`
	Baseline   []BaselineResult `json:"baseline"`
	Cases      []CaseResult     `json:"cases"`
	Summary    Summary          `json:"summary"`
}

// BaselineResult is the health check run before any malformed input.
type BaselineResult struct {
	Hop    string       `json:"hop"`
	Health healthResult `json:"health"`
}

// Summary counts verdicts.
type Summary struct {
	Total        int `json:"total"`
	Pass         int `json:"pass"`
	Fail         int `json:"fail"`
	Inconclusive int `json:"inconclusive"`
	Error        int `json:"error"`
	Skipped      int `json:"skipped"`
}

func summarize(cases []CaseResult) Summary {
	s := Summary{Total: len(cases)}
	for _, c := range cases {
		switch c.Verdict {
		case VerdictPass:
			s.Pass++
		case VerdictFail:
			s.Fail++
		case VerdictInconclusive:
			s.Inconclusive++
		case VerdictError:
			s.Error++
		case VerdictSkipped:
			s.Skipped++
		}
	}
	return s
}

// writeTable prints the human-readable matrix.
func writeTable(w io.Writer, rep *Report) {
	fmt.Fprintf(w, "\nfaultprobe run %s  gateway=%s tls=%v  gameserver=%s sealed=%v transport_key=%v\n",
		rep.RunID, rep.Settings.GatewayAddr, rep.Settings.GatewayTLS,
		rep.Settings.GameServerAddr, rep.Settings.Sealed, rep.Settings.TransportKeySet)
	for _, b := range rep.Baseline {
		fmt.Fprintf(w, "baseline %-8s checked=%v ok=%v  %s\n", b.Hop, b.Health.Checked, b.Health.OK, b.Health.Detail)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "\nCASE\tHOP\tOUTCOME\tEXPECTED\tHEALTH\tOVERRUNS\tVERDICT\tREASON")
	for _, c := range rep.Cases {
		health := "-"
		switch {
		case c.Health.Checked && c.Health.OK:
			health = "ok"
		case c.Health.Checked:
			health = "FAILED"
		case c.Outcome != OutcomeSkipped:
			health = "unchecked"
		}
		overruns := "-"
		if c.OverrunsDelta != nil {
			overruns = fmt.Sprintf("%+.0f", *c.OverrunsDelta)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			c.Name, c.Hop, c.Outcome, joinOutcomes(c.Expected), health, overruns, c.Verdict, c.Reason)
	}
	_ = tw.Flush()
	s := rep.Summary
	fmt.Fprintf(w, "\n%d cases: %d PASS, %d FAIL, %d INCONCLUSIVE, %d ERROR, %d SKIPPED\n",
		s.Total, s.Pass, s.Fail, s.Inconclusive, s.Error, s.Skipped)

	// Per-case detail: what the server did and which counters moved.
	for _, c := range rep.Cases {
		if c.Outcome == OutcomeSkipped {
			continue
		}
		fmt.Fprintf(w, "\n%s: %s\n", c.Name, c.Detail)
		if len(c.Replies) > 0 {
			fmt.Fprintf(w, "  replies: %s\n", strings.Join(c.Replies, ", "))
		}
		writeDelta(w, "  gameserver", c.GSMetrics)
		writeDelta(w, "  gateway", c.GWMetrics)
		writeDelta(w, "  /status", c.StatusDelta)
		for _, e := range c.ScrapeErrors {
			fmt.Fprintf(w, "  scrape error: %s\n", e)
		}
	}
}

func writeDelta(w io.Writer, label string, d map[string]float64) {
	if len(d) == 0 {
		return
	}
	parts := make([]string, 0, len(d))
	for _, k := range sortedKeys(d) {
		parts = append(parts, fmt.Sprintf("%s %+g", k, d[k]))
	}
	fmt.Fprintf(w, "%s: %s\n", label, strings.Join(parts, "; "))
}

// writeJSONFile writes the report to path, or to stdout for "-".
func writeJSONFile(path string, stdout io.Writer, rep *Report) error {
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return fmt.Errorf("encode report: %w", err)
	}
	data = append(data, '\n')
	if path == "-" {
		_, err = stdout.Write(data)
		return err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	fmt.Fprintf(stdout, "\n[faultprobe] JSON written to %s\n", path)
	return nil
}
