package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/loadtest/load"
)

// writeRun writes a one-sample churn result and a server log holding its
// hold_state line (hp holdHP) into dir.
func writeRun(t *testing.T, dir string, holdHP int) (string, string) {
	t.Helper()
	drop := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	const user = "lt-cmd-00000"
	res := load.Result{Schema: load.ResultSchema, RunID: "cmd", Verdict: load.Verdict{TickBudgetOK: true, SnapshotCadenceOK: true, NoErrors: true, NoFrameLoss: true}, Churn: &load.ChurnStats{
		Mode: "abrupt", Drops: 1, RejoinsAttempted: 1, RejoinsSucceeded: 1, Pass: true,
		Samples: []load.ChurnSample{{
			UserID: user, EntityID: user, Mode: "abrupt",
			DropUTC: drop, RejoinAttemptUTC: drop.Add(5 * time.Second), JoinOKUTC: drop.Add(5100 * time.Millisecond),
			Record: load.SampleState{Tick: 1000, X: 10, Y: 20, HP: 100},
			After:  load.SampleAfter{OK: true, ID: user, Tick: 1400, X: 10, Y: 20, HP: 100},
		}},
	}}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	resultPath := filepath.Join(dir, "result.json")
	if err := os.WriteFile(resultPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(map[string]string{
		"ts": "2026-12-14T06:00:03.000Z", "level": "INFO", "category": "GameServer.Server.GameServerHost",
		"msg": "Player " + user + " hold_state kind=hold tick=1180 x=10 y=20 hp=" + itoa(holdHP),
	})
	logPath := filepath.Join(dir, "gs-log.jsonl")
	if err := os.WriteFile(logPath, append([]byte("not json\n"), append(line, '\n')...), 0o644); err != nil {
		t.Fatal(err)
	}
	return resultPath, logPath
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestRun(t *testing.T) {
	t.Run("pass writes the verdict next to the result", func(t *testing.T) {
		dir := t.TempDir()
		resultPath, logPath := writeRun(t, dir, 100)
		var out, errOut bytes.Buffer
		if code := run([]string{"-result", resultPath, "-log", logPath}, &out, &errOut); code != 0 {
			t.Fatalf("exit %d, stderr %s, stdout %s", code, errOut.String(), out.String())
		}
		if !strings.Contains(out.String(), "CHURNJUDGE PASS") {
			t.Errorf("stdout = %s", out.String())
		}
		raw, err := os.ReadFile(filepath.Join(dir, "churnjudge.json"))
		if err != nil {
			t.Fatal(err)
		}
		var j load.ChurnJudgement
		if err := json.Unmarshal(raw, &j); err != nil || !j.Pass || j.CleanPass != 1 || j.LogFile != logPath {
			t.Fatalf("verdict = %+v, %v", j, err)
		}
	})
	t.Run("fail exits 3", func(t *testing.T) {
		dir := t.TempDir()
		resultPath, logPath := writeRun(t, dir, 70) // the hold kept hp 70, the rejoin came back at 100
		out := filepath.Join(dir, "v.json")
		var stdout, stderr bytes.Buffer
		if code := run([]string{"-result", resultPath, "-log", logPath, "-out", out}, &stdout, &stderr); code != 3 {
			t.Fatalf("exit %d, stdout %s", code, stdout.String())
		}
		if !strings.Contains(stdout.String(), "not restored") {
			t.Errorf("stdout = %s", stdout.String())
		}
		if _, err := os.Stat(out); err != nil {
			t.Errorf("verdict not written to -out: %v", err)
		}
	})
	t.Run("cannot judge exits 1", func(t *testing.T) {
		dir := t.TempDir()
		resultPath, _ := writeRun(t, dir, 100)
		for _, args := range [][]string{
			{},
			{"-result", resultPath},
			{"-result", filepath.Join(dir, "missing.json"), "-log", resultPath},
			{"-result", resultPath, "-log", filepath.Join(dir, "missing.log")},
		} {
			var stdout, stderr bytes.Buffer
			if code := run(args, &stdout, &stderr); code != 1 {
				t.Errorf("args %q: exit %d", args, code)
			}
		}
	})
}
