package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const stamp = "2026-12-15T01:02:03.123456789Z"
const hold = "Player bot hold_state kind=hold tick=42 x=1.00000001 y=2.5 hp=7"

func TestLogFormats(t *testing.T) {
	production := `{"ts":"` + stamp + `","msg":"` + hold + `"}`
	docker, _ := json.Marshal(map[string]string{"time": stamp, "log": production + "\n"})
	plainDocker, _ := json.Marshal(map[string]string{"time": stamp, "log": hold + "\n"})
	at, _ := time.Parse(time.RFC3339Nano, stamp)
	for _, tc := range []struct{ name, line string }{
		{"production", production}, {"docker_json", string(docker)}, {"docker_plain", string(plainDocker)}, {"plain", stamp + " " + hold}, {"timestamped_json", stamp + " " + production},
	} {
		t.Run(tc.name, func(t *testing.T) {
			last, counts, err := readLog(strings.NewReader(tc.line), at, at)
			if err != nil || len(last) != 1 || last["bot"].X != 1 || last["bot"].HP != 7 || !last["bot"].At.Equal(at) || counts.FailedSave != 0 {
				t.Fatalf("last=%+v counts=%+v err=%v", last, counts, err)
			}
		})
	}
}

func TestJSONExceptionCounts(t *testing.T) {
	at, _ := time.Parse(time.RFC3339Nano, stamp)
	for _, tc := range []struct {
		name        string
		line        string
		wantSQL     int
		wantTooMany int
	}{
		{name: "sqlstate in exception", line: `{"ts":"` + stamp + `","msg":"ordinary log","exception":"Npgsql.PostgresException: 53300"}`, wantSQL: 1},
		{name: "too many connections in exception", line: `{"ts":"` + stamp + `","msg":"ordinary log","exception":"Npgsql.PostgresException: too many connections for role \"gamestate\""}`, wantTooMany: 1},
		{name: "control without exception markers", line: `{"ts":"` + stamp + `","msg":"ordinary log"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			last, counts, err := readLog(strings.NewReader(tc.line), at, at)
			if err != nil {
				t.Fatal(err)
			}
			if len(last) != 0 || counts.SQL53300 != tc.wantSQL || counts.TooManyConnections != tc.wantTooMany {
				t.Fatalf("last=%+v counts=%+v", last, counts)
			}
		})
	}
}

func TestClasses(t *testing.T) {
	at, _ := time.Parse(time.RFC3339Nano, stamp)
	h, err := parseState("bot", "1.00000001", "2.5", "7", at)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, x, y, hp string
		age            time.Duration
		missing        bool
		class          string
	}{
		{"float32_equal", "1", "2.5", "7", 0, false, "match"},
		{"x_mismatch", "1.000001", "2.5", "7", 0, false, "mismatch"},
		{"y_mismatch", "1", "3", "7", 0, false, "mismatch"},
		{"hp_mismatch", "1", "2.5", "8", 0, false, "mismatch"},
		{"missing", "1", "2.5", "7", 0, true, "missing_row"},
		{"stale", "1", "2.5", "7", time.Second + time.Nanosecond, false, "stale_row"},
		{"slack_boundary", "1", "2.5", "7", time.Second, false, "match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row, err := parseState("bot", tc.x, tc.y, tc.hp, at.Add(-tc.age))
			if err != nil {
				t.Fatal(err)
			}
			rows := map[string]state{}
			if !tc.missing {
				rows["bot"] = row
			}
			j := judge(map[string]state{"bot": h}, rows, at, at, counts{})
			if len(j.Players) != 1 || j.Players[0].Class != tc.class || j.Pass != (tc.class == "match") {
				t.Fatalf("%+v", j)
			}
		})
	}
}

func TestLogWindowAndFailureCounts(t *testing.T) {
	at, _ := time.Parse(time.RFC3339Nano, stamp)
	lines := []string{
		stamp + " " + hold,
		stamp + " Failed to save player bot on removal (attempt 1/5); retrying",
		"Npgsql.PostgresException: 53300: too many connections for role gamestate",
		stamp + " Failed to save player bot on removal after 5 attempts; giving up",
		at.Add(time.Second).Format(time.RFC3339Nano) + " " + hold,
	}
	last, c, err := readLog(strings.NewReader(strings.Join(lines, "\n")), at, at)
	if err != nil || c.FailedSave != 2 || c.SaveRetries != 1 || c.SaveFinalFailures != 1 || c.SQL53300 != 1 || c.TooManyConnections != 1 {
		t.Fatalf("%+v %v", c, err)
	}
	if j := judge(last, nil, at, at, c); len(j.Players) != 0 || j.Pass {
		t.Fatalf("last hold outside window: %+v", j)
	}
	for _, line := range []string{hold, stamp + " Player bot hold_state garbage", stamp + " Player bot hold_state kind=hold tick=1 x=NaN y=0 hp=-1"} {
		if _, _, err := readLog(strings.NewReader(line), at, at); err == nil {
			t.Fatalf("accepted %s", line)
		}
	}
	for _, c := range []counts{{FailedSave: 1}, {SQL53300: 1}, {TooManyConnections: 1}} {
		h := state{UserID: "bot", At: at}
		if judge(map[string]state{"bot": h}, map[string]state{"bot": h}, at, at, c).Pass {
			t.Fatalf("accepted %+v", c)
		}
	}
}

func TestCSVAndCommand(t *testing.T) {
	header := "user_id,map_id,x,y,hp,max_hp,updated_at\n"
	for _, stamp := range []string{"2026-12-15 01:02:03.123456+00", "2026-12-15 01:02:03.123456+00:00", "2026-12-15T01:02:03.123456789Z"} {
		rows, err := readRows(strings.NewReader(header + "bot,map_01,1,2.5,7,100," + stamp + "\n"))
		if err != nil || len(rows) != 1 {
			t.Fatalf("%+v %v", rows, err)
		}
	}
	for _, csv := range []string{"x,y\n1,2\n", header + "bot,map_01,wat,2,7,100," + stamp + "\n", header + strings.Repeat("bot,map_01,1,2.5,7,100,"+stamp+"\n", 2)} {
		if _, err := readRows(strings.NewReader(csv)); err == nil {
			t.Fatal("accepted invalid CSV")
		}
	}
	dir := t.TempDir()
	logPath, rowsPath, outPath := filepath.Join(dir, "log"), filepath.Join(dir, "rows.csv"), filepath.Join(dir, "check.json")
	for _, f := range []struct{ path, body string }{{logPath, stamp + " " + hold}, {rowsPath, header + "bot,map_01,1,2.5,7,100," + stamp + "\n"}} {
		if err := os.WriteFile(f.path, []byte(f.body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"-log", logPath, "-states", rowsPath, "-since", stamp, "-until", stamp, "-out", outPath}
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("code=%d %s", code, stderr.String())
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var j report
	if err := json.Unmarshal(data, &j); err != nil || !j.Pass || j.Counts["match"] != 1 {
		t.Fatalf("%s %v", data, err)
	}
	if !strings.Contains(stdout.String(), "match") {
		t.Fatal(stdout.String())
	}
	resultPath := filepath.Join(dir, "result.json")
	for _, tc := range []struct {
		name, body string
		code       int
	}{
		{"complete", `{"teardown":{"players":[{"user_id":"bot","last_self":{"x":9,"y":9,"hp":5,"tick":41}}]}}`, 0},
		{"missing_hold", `{"teardown":{"players":[{"user_id":"other"}]}}`, 1},
		{"legacy_result", `{}`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(resultPath, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			if code := run(append(append([]string{}, args...), "-result", resultPath), &stdout, &stderr); code != tc.code {
				t.Fatalf("code=%d want=%d %s", code, tc.code, stderr.String())
			}
		})
	}
	if err := os.WriteFile(rowsPath, []byte(header), 0600); err != nil {
		t.Fatal(err)
	}
	if code := run(args, &stdout, &stderr); code != 3 {
		t.Fatalf("missing row code=%d", code)
	}
	if code := run(nil, &stdout, &stderr); code != 1 {
		t.Fatalf("bad flags code=%d", code)
	}
}
