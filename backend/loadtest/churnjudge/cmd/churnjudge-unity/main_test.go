package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/loadtest/churnjudge"
)

var t0 = time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

const user = "u-1"

func line(m map[string]any) string {
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func event(at time.Time, kind string, extra map[string]any) string {
	m := map[string]any{"t": at.Sub(t0).Seconds(), "event": kind, "unix_ms": at.UnixMilli()}
	for k, v := range extra {
		m[k] = v
	}
	return line(m)
}

func serverLine(at time.Time, msg string) string {
	return line(map[string]any{"ts": at.UTC().Format("2006-01-02T15:04:05.000Z07:00"), "level": "INFO", "category": "GameServer", "msg": msg})
}

// writeRun writes the events file and the server log of n abrupt drops of one user.
// afterHP is the hp of the first keyframe after every rejoin.
func writeRun(t *testing.T, dir string, n, afterHP int) (events, log string) {
	t.Helper()
	ev := []string{event(t0, "in_world", map[string]any{"user_id": user})}
	var lg []string
	for i := 0; i < n; i++ {
		at := t0.Add(time.Duration(20+100*i) * time.Second)
		rec := 1000 + 10000*i
		ev = append(ev,
			event(at, "pre_drop_state", map[string]any{"entity_id": user, "tick": rec, "x": 10, "y": 5, "hp": 100}),
			event(at.Add(6*time.Second), "reconnect_attempt", map[string]any{"attempt": 1}),
			event(at.Add(15*time.Second), "reconnected", nil),
			event(at.Add(15300*time.Millisecond), "rejoin_state", map[string]any{
				"entity_id": user, "present": true, "keyframe": true, "tick": rec + 900, "x": 10, "y": 5, "hp": afterHP,
			}))
		lg = append(lg,
			serverLine(at.Add(4*time.Second), fmt.Sprintf("Player %s hold_state kind=hold tick=%d x=10 y=5 hp=100", user, rec+240)),
			serverLine(at.Add(14900*time.Millisecond), "Player "+user+" reconnected, hold cancelled"))
	}
	end := t0.Add(time.Duration(20+100*n) * time.Second)
	ev = append(ev, event(end, "quit_requested", nil), event(end.Add(time.Second), "finish", nil))
	events = filepath.Join(dir, "events.jsonl")
	log = filepath.Join(dir, "gs-log.jsonl")
	if err := os.WriteFile(events, []byte(strings.Join(ev, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, []byte("not json\n"+strings.Join(lg, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return events, log
}

func TestRun(t *testing.T) {
	t.Run("pass writes the verdict next to the first events file", func(t *testing.T) {
		dir := t.TempDir()
		events, log := writeRun(t, dir, 24, 100)
		var out, errOut bytes.Buffer
		if code := run([]string{"-cell", "u1", "-log", log, "-events", events}, &out, &errOut); code != 0 {
			t.Fatalf("exit %d, stderr %s, stdout %s", code, errOut.String(), out.String())
		}
		if !strings.Contains(out.String(), "CHURNJUDGE-UNITY PASS") {
			t.Errorf("stdout: %s", out.String())
		}
		data, err := os.ReadFile(filepath.Join(dir, "churnjudge-unity.json"))
		if err != nil {
			t.Fatal(err)
		}
		var j churnjudge.Judgement
		if err := json.Unmarshal(data, &j); err != nil {
			t.Fatal(err)
		}
		if j.Schema != churnjudge.Schema || j.Verdict != "PASS" || j.CleanPass != 24 || j.Log.File != log || j.RunID != "u1" {
			t.Errorf("verdict file: %+v", j)
		}
	})

	t.Run("an hp difference with no event source exits 3 as INCONCLUSIVE", func(t *testing.T) {
		dir := t.TempDir()
		events, log := writeRun(t, dir, 24, 99) // hp differs from the hold line, no event source
		out := filepath.Join(dir, "v.json")
		var stdout, stderr bytes.Buffer
		// No event source: every hp difference is unevaluable, so the cell is INCONCLUSIVE (3).
		if code := run([]string{"-cell", "u1", "-run-id", "g5u-u1-x", "-log", log, "-events", events, "-out", out}, &stdout, &stderr); code != 3 {
			t.Fatalf("exit %d, stderr %s, stdout %s", code, stderr.String(), stdout.String())
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		var j churnjudge.Judgement
		if err := json.Unmarshal(data, &j); err != nil {
			t.Fatal(err)
		}
		if j.Verdict != "INCONCLUSIVE" || j.Unevaluable != 24 || j.RunID != "g5u-u1-x" || j.EventSource != "none" {
			t.Errorf("verdict file: verdict %s unevaluable %d run %s source %s", j.Verdict, j.Unevaluable, j.RunID, j.EventSource)
		}
	})

	t.Run("a miss with an event source exits 3 as FAIL", func(t *testing.T) {
		dir := t.TempDir()
		events, log := writeRun(t, dir, 24, 99)
		damage := filepath.Join(dir, "damage.json")
		cov := fmt.Sprintf(`{"schema":%q,"events":[],"observer_coverage":{%q:[{"start":1,"end":99999999}]}}`, churnjudge.DamageEventsSchema, user)
		if err := os.WriteFile(damage, []byte(cov), 0o644); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		if code := run([]string{"-cell", "u1", "-log", log, "-events", events, "-damage-events", damage}, &stdout, &stderr); code != 3 {
			t.Fatalf("exit %d, stderr %s, stdout %s", code, stderr.String(), stdout.String())
		}
		if !strings.Contains(stdout.String(), "CHURNJUDGE-UNITY FAIL") || !strings.Contains(stdout.String(), "MISS 24") {
			t.Errorf("stdout: %s", stdout.String())
		}
	})

	t.Run("gzip events and log, repeated -events", func(t *testing.T) {
		dir := t.TempDir()
		events, log := writeRun(t, dir, 24, 100)
		gzipFile := func(p string) string {
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			zw := gzip.NewWriter(&buf)
			zw.Write(raw)
			zw.Close()
			gz := p + ".gz"
			if err := os.WriteFile(gz, buf.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			return gz
		}
		// A second, quiet player of another user in its own file.
		other := filepath.Join(dir, "events-b.jsonl")
		if err := os.WriteFile(other, []byte(event(t0, "in_world", map[string]any{"user_id": "u-2"})+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		code := run([]string{"-cell", "u1", "-log", gzipFile(log), "-events", gzipFile(events), "-events", other}, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit %d, stderr %s, stdout %s", code, stderr.String(), stdout.String())
		}
	})

	t.Run("fewer clean samples than the floor exits 3", func(t *testing.T) {
		dir := t.TempDir()
		events, log := writeRun(t, dir, 5, 100)
		var stdout, stderr bytes.Buffer
		if code := run([]string{"-cell", "u1", "-log", log, "-events", events}, &stdout, &stderr); code != 3 {
			t.Fatalf("exit %d: %s", code, stdout.String())
		}
		if code := run([]string{"-cell", "u1", "-min-clean", "5", "-log", log, "-events", events}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d with -min-clean 5: %s", code, stdout.String())
		}
	})

	t.Run("calibration exits 0 whatever it would be", func(t *testing.T) {
		dir := t.TempDir()
		events, log := writeRun(t, dir, 3, 100)
		var stdout, stderr bytes.Buffer
		if code := run([]string{"-cell", "cal", "-log", log, "-events", events}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stdout.String())
		}
		if !strings.Contains(stdout.String(), "NOT_COUNTED") {
			t.Errorf("stdout: %s", stdout.String())
		}
	})
}

func TestRunCannotJudge(t *testing.T) {
	dir := t.TempDir()
	events, log := writeRun(t, dir, 3, 100)
	bad := filepath.Join(dir, "bad-damage.json")
	os.WriteFile(bad, []byte(`{"schema":"other","events":[]}`), 0o644)
	tests := []struct {
		name string
		args []string
	}{
		{"no log", []string{"-cell", "u1", "-events", events}},
		{"no events", []string{"-cell", "u1", "-log", log}},
		{"no cell", []string{"-log", log, "-events", events}},
		{"unknown cell", []string{"-cell", "u9", "-log", log, "-events", events}},
		{"missing events file", []string{"-cell", "u1", "-log", log, "-events", filepath.Join(dir, "missing.jsonl")}},
		{"missing log", []string{"-cell", "u1", "-log", filepath.Join(dir, "missing.log"), "-events", events}},
		{"bad damage schema", []string{"-cell", "u1", "-log", log, "-events", events, "-damage-events", bad}},
		{"missing damage file", []string{"-cell", "u1", "-log", log, "-events", events, "-damage-events", filepath.Join(dir, "nope.json")}},
		{"bad base hz", []string{"-cell", "u1", "-log", log, "-events", events, "-base-hz", "0"}},
		{"bad flag", []string{"-nope"}},
		{"unwritable out", []string{"-cell", "u1", "-log", log, "-events", events, "-out", filepath.Join(dir, "no-such-dir", "v.json")}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tc.args, &stdout, &stderr); code != 1 {
				t.Fatalf("exit %d, want 1; stdout %s stderr %s", code, stdout.String(), stderr.String())
			}
		})
	}
}
