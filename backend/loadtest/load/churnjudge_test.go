package load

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

	"github.com/duycuong/rpg-mmo/shared/messages"
)

func TestJudgeChurnHoldBoundaryEvents(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		labelOffset           uint64
		criticalHz, worldHz   float64
		typ                   messages.GameEventType
		boundary, noReconnect bool
	}{
		{"default first boundary label", 1, 0, 0, messages.GameEventDamage, true, false},
		{"default last boundary label", 3, 0, 0, messages.GameEventDamage, true, false},
		{"boundary heal", 3, 60, 15, messages.GameEventHeal, true, false},
		{"default first in hold label", 4, 0, 0, messages.GameEventDamage, false, false},
		{"configured six tick boundary", 5, 60, 10, messages.GameEventDamage, true, false},
		{"configured six tick first in hold", 6, 60, 10, messages.GameEventDamage, false, false},
		{"configured two tick first in hold", 2, 60, 30, messages.GameEventDamage, false, false},
		{"boundary counted without reconnect", 3, 0, 0, messages.GameEventDamage, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			afterHP := 100
			wantClass := judgeCleanPass
			wantBoundary, wantHold := 1, 0
			if !tc.boundary {
				afterHP, wantClass = 99, judgeCleanFail
				wantBoundary, wantHold = 0, 1
			}
			s := sampleAt("victim", 10, 20, afterHP)
			res := judgeRun(ChurnAbrupt, s)
			res.Config.SimCriticalHz, res.Config.SimWorldHz = tc.criticalHz, tc.worldHz
			res.Churn.EventsSchema = "rpg-mmo.churn-events/v1"
			h := holdAt(s.UserID, holdKindHold, 10, 20, 100)
			res.Churn.Events = []ChurnEvent{{Tick: h.Tick + tc.labelOffset, TargetID: s.UserID, Type: tc.typ, Amount: 1}}
			log := &HoldStateLog{Lines: []HoldStateLine{h}}
			if !tc.noReconnect {
				log.Reconnects = []ReconnectLine{{LineNo: h.LineNo + 1, TS: judgeT0.Add(5 * time.Second), UserID: s.UserID}}
			}
			j, err := JudgeChurn(res, log)
			if err != nil {
				t.Fatal(err)
			}
			js := j.Judged[0]
			if j.BoundaryEvents != wantBoundary || js.BoundaryEvents != wantBoundary || j.DamageDuringHold != wantHold || js.DamageDuringHold != wantHold || js.Class != wantClass || j.Pass != tc.boundary {
				t.Fatalf("judgement=%+v sample=%+v", j, js)
			}
			if tc.boundary && (js.ObservedDamage != 0 || js.ObservedHealing != 0 || (js.ExpectedObservedHP != nil && *js.ExpectedObservedHP != 100)) {
				t.Fatalf("boundary event changed HP arithmetic: %+v", js)
			}
			if !tc.boundary && !strings.Contains(j.Reason, "during hold") {
				t.Fatalf("hold event did not fail verdict: %+v", j)
			}
		})
	}
}

func TestJudgeChurnServerEvents(t *testing.T) {
	for _, tc := range []struct {
		name            string
		afterHP         int
		typ             messages.GameEventType
		eventTick       uint64
		schema, covered bool
		wantClass       string
		holdDamage      int
	}{
		{"post resume damage", 99, messages.GameEventDamage, 1350, true, true, judgeExplainedDamage, 0},
		{"unexplained with coverage", 98, messages.GameEventDamage, 1350, true, true, judgeCleanFail, 0},
		{"unexplained without observer", 98, messages.GameEventDamage, 1350, true, false, judgeUnevaluable, 0},
		{"heal", 101, messages.GameEventHeal, 1350, true, true, judgeExplainedDamage, 0},
		{"damage during hold", 99, messages.GameEventDamage, 1200, true, true, judgeCleanFail, 1},
		{"old schema unchanged", 99, messages.GameEventDamage, 1350, false, false, judgeCleanFail, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := sampleAt("victim", 10, 20, tc.afterHP)
			res := judgeRun(ChurnAbrupt, s)
			if tc.schema {
				res.Churn.EventsSchema = "rpg-mmo.churn-events/v1"
			}
			res.Churn.Events = []ChurnEvent{{Tick: tc.eventTick, TargetID: "victim", Type: tc.typ, Amount: 1}}
			if tc.covered {
				res.Churn.ObserverCoverage = map[string][]ChurnCoverageRange{"victim": {{Start: 1300, End: 1400}}}
			}
			log, err := ParseHoldStateLog(strings.NewReader(gsLine(judgeT0.Add(3*time.Second), holdMsg("victim", "hold", 1180, "10", "20", 100)) + "\n" + gsLine(judgeT0.Add(5*time.Second), "Player victim reconnected, hold cancelled")))
			if err != nil {
				t.Fatal(err)
			}
			j, err := JudgeChurn(res, log)
			if err != nil {
				t.Fatal(err)
			}
			if j.Judged[0].Class != tc.wantClass || j.DamageDuringHold != tc.holdDamage {
				t.Fatalf("judgement=%+v sample=%+v", j, j.Judged[0])
			}
			if tc.holdDamage > 0 && (j.Pass || !strings.Contains(j.Reason, "during hold")) {
				t.Fatalf("hold damage must fail: %+v", j)
			}
			if tc.wantClass == judgeExplainedDamage && (j.CleanPass != 0 || j.CleanFail != 0 || j.DamagedNotRestored != 0 || j.ExplainedByPostResumeDamage != 1) {
				t.Fatalf("explained event counted as pass/fail: %+v", j)
			}
		})
	}
}

func TestJudgeChurnDC100020Shape(t *testing.T) {
	s := sampleAt("lt-dc1-00020", 500, 1.8465755, 16)
	s.Record = SampleState{Tick: 17400, X: 500, Y: 1.8465755, HP: 23}
	s.After.Tick = 17541
	s.JoinOKUTC = judgeT0.Add(5100 * time.Millisecond)
	h := HoldStateLine{LineNo: 1, TS: judgeT0.Add(3 * time.Second), UserID: s.UserID, Kind: holdKindHold, Tick: 17421, X: 500, Y: 1.8465755, HP: 17, Resolved: true}
	log := &HoldStateLog{Lines: []HoldStateLine{h}, Reconnects: []ReconnectLine{{LineNo: 2, TS: h.TS.Add(1793 * time.Millisecond), UserID: s.UserID}}}
	res := judgeRun(ChurnAbrupt, s)
	for _, schema := range []bool{false, true} {
		if schema {
			res.Churn.EventsSchema = "rpg-mmo.churn-events/v1"
			res.Churn.Events = []ChurnEvent{{Tick: 17535, TargetID: s.UserID, Type: messages.GameEventDamage, Amount: 1}}
		}
		j, err := JudgeChurn(res, log)
		if err != nil {
			t.Fatal(err)
		}
		want := judgeDamagedNotRestored
		if schema {
			want = judgeExplainedDamage
		}
		if j.Judged[0].Class != want {
			t.Fatalf("schema=%v got=%+v", schema, j.Judged[0])
		}
	}
}

// This is the unmodified, committed DC1 evidence: no event schema was recorded
// in that run. Compare the complete public judgement, not just the miss count.
func TestJudgeChurnCommittedDC1Unchanged(t *testing.T) {
	root := filepath.Join("..", "results", "2026-12-14-docs-measure-downlink-g5-downlink-e6fbcc8-downlink-g5")
	cell := "downlink-g5-dc1-20261214T133806Z"
	f, err := os.Open(filepath.Join(root, "generator", cell, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	res, err := LoadChurnResult(f)
	if err != nil {
		t.Fatal(err)
	}
	if res.Churn.EventsSchema != "" {
		t.Fatal("historical evidence unexpectedly has events schema")
	}
	log, err := OpenHoldStateLog(filepath.Join(root, "server", cell, "gameserver.log"))
	if err != nil {
		t.Fatal(err)
	}
	j, err := JudgeChurn(res, log)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "generator", cell, "churnjudge.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want ChurnJudgement
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	j.ResultFile, j.LogFile = want.ResultFile, want.LogFile
	gotJSON, _ := json.Marshal(j)
	wantJSON, _ := json.Marshal(&want)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Fatalf("historical DC1 judgement changed: got %s; want %s", gotJSON, wantJSON)
	}
	miss := 0
	for _, s := range j.Judged {
		if strings.HasSuffix(s.UserID, "-00020") && s.Reference != nil && s.Reference.Tick == 17421 {
			if s.Class != judgeDamagedNotRestored || s.Reference.HP != 17 || s.After.HP != 16 {
				t.Fatalf("DC1 miss=%+v", s)
			}
			miss++
		}
	}
	if miss != 1 || j.CleanPass != 168 || j.DamagedRestored != 30 || j.DamagedNotRestored != 1 {
		t.Fatalf("historical counts: miss=%d clean=%d restored=%d not_restored=%d", miss, j.CleanPass, j.DamagedRestored, j.DamagedNotRestored)
	}
}

// t0 is the drop instant the churnjudge tests build their samples around.
var judgeT0 = time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)

// gsLine renders one game server console line the way the production JSON
// logger does.
func gsLine(ts time.Time, msg string) string {
	b, _ := json.Marshal(map[string]string{
		"ts": ts.UTC().Format("2006-01-02T15:04:05.000Z"), "level": "INFO",
		"category": "GameServer.Server.GameServerHost", "msg": msg,
		"game": "cuvara", "map_id": "map_01", "server_id": "gs-dotnet-map_01",
	})
	return string(b)
}

// holdMsg renders the hold_state message of the contract.
func holdMsg(user, kind string, tick uint64, x, y string, hp int) string {
	return fmt.Sprintf("Player %s hold_state kind=%s tick=%d x=%s y=%s hp=%d", user, kind, tick, x, y, hp)
}

func TestParseHoldState(t *testing.T) {
	ts := "2026-12-09T12:53:48.764Z"
	tests := []struct {
		name    string
		ts, msg string
		want    HoldStateLine
		wantErr string
	}{
		{"hold", ts, holdMsg("lt-a-00001", "hold", 46012, "412.5", "-3.0625", 87),
			HoldStateLine{TS: time.Date(2026, 12, 9, 12, 53, 48, 764e6, time.UTC), UserID: "lt-a-00001", Kind: "hold",
				Tick: 46012, Resolved: true, X: 412.5, Y: -3.0625, HP: 87}, ""},
		// "R" renders the shortest string that reads back to the same float32.
		{"float32 round trip", ts, holdMsg("u", "release", 7, "0.1", "1E-05", 100),
			HoldStateLine{TS: time.Date(2026, 12, 9, 12, 53, 48, 764e6, time.UTC), UserID: "u", Kind: "release",
				Tick: 7, Resolved: true, X: float32(0.1), Y: float32(1e-5), HP: 100}, ""},
		{"unresolved entity", ts, holdMsg("u", "hold", 9, "NaN", "NaN", -1),
			HoldStateLine{TS: time.Date(2026, 12, 9, 12, 53, 48, 764e6, time.UTC), UserID: "u", Kind: "hold",
				Tick: 9, Resolved: false, HP: -1}, ""},
		{"unknown kind", ts, holdMsg("u", "evict", 9, "1", "1", 1), HoldStateLine{}, "neither hold nor release"},
		{"bad ts", "yesterday", holdMsg("u", "hold", 9, "1", "1", 1), HoldStateLine{}, "ts"},
		{"not the contract", ts, "Player u hold_state kind=hold tick=9", HoldStateLine{}, "does not match"},
		{"bad float", ts, holdMsg("u", "hold", 9, "1,5", "1", 1), HoldStateLine{}, "does not parse"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseHoldState(tc.ts, tc.msg)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestParseHoldStateLog(t *testing.T) {
	long := strings.Repeat("x", 200*1024)
	lines := []string{
		gsLine(judgeT0, "Player lt-a-00000 joined (total: 1)"),
		"",
		"Unhandled exception. System.Exception: boom",
		"   at GameServer.Program.Main()",
		gsLine(judgeT0.Add(time.Second), holdMsg("lt-a-00000", "hold", 100, "1", "2", 90)) + "\r",
		`{"ts": "broken`,
		gsLine(judgeT0.Add(2*time.Second), "Player lt-a-00000 disconnected, holding entity for 00:00:30"),
		gsLine(judgeT0.Add(3*time.Second), "Player lt-a-00001 hold_state kind=hold tick=oops"),
		gsLine(judgeT0.Add(4*time.Second), "a very long line "+long),
		gsLine(judgeT0.Add(5*time.Second), holdMsg("lt-a-00001", "release", 200, "3", "4", 100)),
	}
	l, err := ParseHoldStateLog(strings.NewReader(strings.Join(lines, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	if l.Total != 9 || l.JSON != 6 || l.NonJSON != 3 || l.Malformed != 1 || len(l.Lines) != 2 {
		t.Fatalf("log = total %d json %d non-json %d malformed %d lines %+v", l.Total, l.JSON, l.NonJSON, l.Malformed, l.Lines)
	}
	if l.Lines[0].LineNo != 5 || l.Lines[0].Tick != 100 || l.Lines[1].LineNo != 10 || l.Lines[1].Kind != holdKindRelease {
		t.Errorf("lines = %+v", l.Lines)
	}
	if len(l.MalformedSamples) != 1 || !strings.Contains(l.MalformedSamples[0], "line 8") {
		t.Errorf("malformed samples = %q", l.MalformedSamples)
	}
}

func TestOpenHoldStateLogPlainAndGzip(t *testing.T) {
	dir := t.TempDir()
	content := gsLine(judgeT0, holdMsg("lt-g-00000", "hold", 10, "1", "1", 100)) + "\n"
	plain := filepath.Join(dir, "gs-log.jsonl")
	if err := os.WriteFile(plain, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	_, _ = w.Write([]byte(content))
	_ = w.Close()
	// Named without .gz on purpose: detected by content.
	zipped := filepath.Join(dir, "gs-log.jsonl.z")
	if err := os.WriteFile(zipped, gz.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{plain, zipped} {
		l, err := OpenHoldStateLog(p)
		if err != nil || len(l.Lines) != 1 || l.Lines[0].UserID != "lt-g-00000" {
			t.Errorf("%s: %+v, %v", p, l, err)
		}
	}
	if _, err := OpenHoldStateLog(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing log must be an error")
	}
}

// sampleAt is a clean abrupt sample of user: record at (10, 20) hp 100 at tick
// 1000, dropped at judgeT0, rejoined 5 s later, first keyframe at tick 1400 with
// the given state.
func sampleAt(user string, afterX, afterY float32, afterHP int) ChurnSample {
	return ChurnSample{
		UserID: user, EntityID: user, Mode: ChurnAbrupt,
		DropUTC: judgeT0, RejoinAttemptUTC: judgeT0.Add(5 * time.Second), JoinOKUTC: judgeT0.Add(5100 * time.Millisecond),
		Record: SampleState{Tick: 1000, X: 10, Y: 20, HP: 100},
		After:  SampleAfter{OK: true, ID: user, Tick: 1400, X: afterX, Y: afterY, HP: afterHP},
	}
}

// holdAt is a resolved hold_state line of user, 3 s after judgeT0 at tick 1180.
func holdAt(user, kind string, x, y float32, hp int) HoldStateLine {
	return HoldStateLine{LineNo: 1, TS: judgeT0.Add(3 * time.Second), UserID: user, Kind: kind, Tick: 1180,
		Resolved: true, X: x, Y: y, HP: hp}
}

func TestMatchHoldLines(t *testing.T) {
	s := sampleAt("u", 10, 20, 100)
	line := func(user string, at time.Duration, tick uint64) HoldStateLine {
		return HoldStateLine{TS: judgeT0.Add(at), UserID: user, Kind: holdKindHold, Tick: tick, Resolved: true}
	}
	tests := []struct {
		name string
		l    HoldStateLine
		want bool
	}{
		{"inside both windows", line("u", 3*time.Second, 1180), true},
		{"another user", line("v", 3*time.Second, 1180), false},
		{"server clock 1.9 s behind", line("u", -1900*time.Millisecond, 1001), true},
		{"before drop - slack", line("u", -2100*time.Millisecond, 1001), false},
		{"server clock 1.9 s ahead of join OK", line("u", 7*time.Second, 1399), true},
		{"after join OK + slack", line("u", 7200*time.Millisecond, 1399), false},
		{"tick before the record", line("u", 3*time.Second, 999), false},
		// The end-of-run teardown of the same bot lands within the slack after its
		// last join OK, but after its first keyframe: the tick keeps it out.
		{"teardown after the rejoin keyframe", line("u", 5600*time.Millisecond, 1430), false},
		{"tick equal to the keyframe", line("u", 5*time.Second, 1400), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := matchHoldLines([]HoldStateLine{tc.l}, s)
			if (len(got) == 1) != tc.want {
				t.Fatalf("matched %d, want %v", len(got), tc.want)
			}
		})
	}
}

func TestJudgeSample(t *testing.T) {
	const u = "lt-j-00000"
	other := holdAt("lt-j-00001", holdKindHold, 10, 20, 100)
	tests := []struct {
		name        string
		s           ChurnSample
		lines       []HoldStateLine
		wantClass   string
		wantReason  string
		wantDamaged string
	}{
		{"clean: hold state equals the record, rejoin restores it",
			sampleAt(u, 10, 20, 100), []HoldStateLine{holdAt(u, holdKindHold, 10, 20, 100), other}, judgeCleanPass, "", ""},
		{"clean: float32 rounding is not a move",
			sampleAt(u, 10.005, 20, 100), []HoldStateLine{holdAt(u, holdKindHold, 10, 20, 100)}, judgeCleanPass, "", ""},
		{"clean: wrong hp after the rejoin",
			sampleAt(u, 10, 20, 99), []HoldStateLine{holdAt(u, holdKindHold, 10, 20, 100)}, judgeCleanFail, "hp", ""},
		{"clean: moved past epsilon after the rejoin",
			sampleAt(u, 10.02, 20, 100), []HoldStateLine{holdAt(u, holdKindHold, 10, 20, 100)}, judgeCleanFail, "position", ""},
		{"clean: another entity after the rejoin",
			func() ChurnSample { s := sampleAt(u, 10, 20, 100); s.After.ID = "lt-j-99999"; return s }(),
			[]HoldStateLine{holdAt(u, holdKindHold, 10, 20, 100)}, judgeCleanFail, "entity", ""},
		{"clean: entity absent from the first keyframe",
			func() ChurnSample { s := sampleAt(u, 10, 20, 100); s.After = SampleAfter{Tick: 1400}; return s }(),
			[]HoldStateLine{holdAt(u, holdKindHold, 10, 20, 100)}, judgeCleanFail, "absent", ""},
		// #546: a hit between the record and the hold start. The hold keeps hp 73 and
		// the rejoin restores 73: correct, but never counted as a clean pass.
		{"damaged before hold, restored",
			sampleAt(u, 10, 20, 73), []HoldStateLine{holdAt(u, holdKindHold, 10, 20, 73)}, judgeDamagedRestored, "", "hp"},
		{"killed and respawned before the hold, restored at the spawn",
			sampleAt(u, 0, 0, 100), []HoldStateLine{holdAt(u, holdKindHold, 0, 0, 100)}, judgeDamagedRestored, "", "position"},
		// The review counterexample: the hold kept hp 70, the rejoin came back with
		// the record's hp 100. Equal to the record, still a failure.
		{"damaged before hold, NOT restored (rejoin equals the record)",
			sampleAt(u, 10, 20, 100), []HoldStateLine{holdAt(u, holdKindHold, 10, 20, 70)}, judgeDamagedNotRestored, "hp", "hp"},
		{"self-seen damage before the drop is damaged even when the line equals the record",
			func() ChurnSample { s := sampleAt(u, 10, 20, 100); s.SelfDamaged = true; return s }(),
			[]HoldStateLine{holdAt(u, holdKindHold, 10, 20, 100)}, judgeDamagedRestored, "", "self_seen"},
		{"graceful release", func() ChurnSample { s := sampleAt(u, 10, 20, 100); s.Mode = ChurnGraceful; return s }(),
			[]HoldStateLine{holdAt(u, holdKindRelease, 10, 20, 100)}, judgeCleanPass, "", ""},
		{"no line: a rejoin that superseded an undetected link",
			sampleAt(u, 10, 20, 100), []HoldStateLine{other}, judgeUnevaluable, unevalNoHoldLine, ""},
		{"two lines", sampleAt(u, 10, 20, 100),
			[]HoldStateLine{holdAt(u, holdKindHold, 10, 20, 100), holdAt(u, holdKindHold, 10, 20, 100)},
			judgeUnevaluable, unevalAmbiguous, ""},
		{"unresolved entity", sampleAt(u, 10, 20, 100),
			[]HoldStateLine{{TS: judgeT0.Add(3 * time.Second), UserID: u, Kind: holdKindHold, Tick: 1180, HP: -1}},
			judgeUnevaluable, unevalUnresolvedLine, ""},
		{"quiesce timeout with a matching line and a matching rejoin",
			func() ChurnSample { s := sampleAt(u, 10, 20, 100); s.QuiesceTimeout = true; return s }(),
			[]HoldStateLine{holdAt(u, holdKindHold, 10, 20, 100)}, judgeUnevaluable, unevalQuiesceTimeout, ""},
		{"no join OK time",
			func() ChurnSample { s := sampleAt(u, 10, 20, 100); s.JoinOKUTC = time.Time{}; return s }(),
			[]HoldStateLine{holdAt(u, holdKindHold, 10, 20, 100)}, judgeUnevaluable, unevalNoTimestamps, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			js, _ := judgeSample(tc.s, tc.lines)
			if js.Class != tc.wantClass || !strings.Contains(js.Reason, tc.wantReason) {
				t.Fatalf("class %q reason %q, want %q %q (%+v)", js.Class, js.Reason, tc.wantClass, tc.wantReason, js)
			}
			if got := strings.Join(js.DamagedBy, ","); !strings.Contains(got, tc.wantDamaged) || (tc.wantDamaged == "" && got != "") {
				t.Errorf("damaged by %q, want %q", got, tc.wantDamaged)
			}
			if js.Class == judgeUnevaluable && js.Reference != nil && tc.wantReason != unevalUnresolvedLine {
				t.Errorf("an unevaluable sample carries a reference: %+v", js)
			}
		})
	}
}

// validVerdict is the loadtest verdict of a level that met every criterion.
var validVerdict = Verdict{TickBudgetOK: true, SnapshotCadenceOK: true, NoErrors: true, NoFrameLoss: true}

// judgeRun builds a valid loadtest result with a passing in-process churn verdict
// around samples.
func judgeRun(mode string, samples ...ChurnSample) *Result {
	st := &ChurnStats{Mode: mode, Samples: samples}
	passingStats(st, len(samples))
	st.Pass = true
	return &Result{RunID: "jr", Churn: st, Verdict: validVerdict}
}

func TestJudgeChurnVerdict(t *testing.T) {
	a, b, c := "lt-jr-00000", "lt-jr-00001", "lt-jr-00002"
	logOf := func(lines ...HoldStateLine) *HoldStateLog {
		for i := range lines {
			lines[i].LineNo = i + 1
		}
		return &HoldStateLog{Lines: lines, Total: len(lines), JSON: len(lines)}
	}
	clean := func(u string) (ChurnSample, HoldStateLine) {
		return sampleAt(u, 10, 20, 100), holdAt(u, holdKindHold, 10, 20, 100)
	}
	sa, la := clean(a)
	sb, lb := clean(b)
	damagedRestored, ldr := sampleAt(c, 10, 20, 73), holdAt(c, holdKindHold, 10, 20, 73)
	teardown := HoldStateLine{TS: judgeT0.Add(5400 * time.Millisecond), UserID: a, Kind: holdKindRelease, Tick: 1450,
		Resolved: true, X: 10, Y: 20, HP: 100}

	t.Run("pass", func(t *testing.T) {
		j, err := JudgeChurn(judgeRun(ChurnAbrupt, sa, sb, damagedRestored), logOf(la, lb, ldr, teardown))
		if err != nil {
			t.Fatal(err)
		}
		if !j.Pass || j.Evaluated != 3 || j.CleanPass != 2 || j.DamagedRestored != 1 || j.Unevaluable != 0 {
			t.Fatalf("judgement = %+v", j)
		}
		if kc := j.ByKind[holdKindHold]; kc == nil || kc.Samples != 3 || kc.CleanPass != 2 || kc.DamagedRestored != 1 {
			t.Errorf("by kind = %+v", j.ByKind)
		}
		if j.Log.RunLinesUnmatched[holdKindRelease] != 1 || j.Log.ByKind[holdKindHold] != 3 {
			t.Errorf("log = %+v", j.Log)
		}
		if j.LineMinusDropMs.Count != 3 || j.LineMinusDropMs.Max != 3000 {
			t.Errorf("line - drop = %+v", j.LineMinusDropMs)
		}
	})
	t.Run("graceful drops held show #544", func(t *testing.T) {
		ga, gb := sa, sb
		ga.Mode, gb.Mode = ChurnGraceful, ChurnGraceful
		rel := holdAt(b, holdKindRelease, 10, 20, 100)
		j, _ := JudgeChurn(judgeRun(ChurnGraceful, ga, gb), logOf(la, rel))
		if !j.Pass || j.GracefulDropsHeld != 1 || j.ByKind[holdKindHold].Samples != 1 || j.ByKind[holdKindRelease].Samples != 1 {
			t.Fatalf("judgement = %+v by kind %+v", j, j.ByKind)
		}
	})
	fails := []struct {
		name    string
		res     *Result
		log     *HoldStateLog
		wantWhy string
	}{
		{"every sample damaged: no clean sample", judgeRun(ChurnAbrupt, damagedRestored), logOf(ldr),
			"no clean continuity sample (damaged_before_hold 1: restored 1, not restored 0)"},
		{"a damaged sample not restored", judgeRun(ChurnAbrupt, sa, sampleAt(c, 10, 20, 100)),
			logOf(la, holdAt(c, holdKindHold, 10, 20, 70)), "1/1 damaged_before_hold sample(s) not restored"},
		{"a clean failure", judgeRun(ChurnAbrupt, sa, sampleAt(b, 10, 20, 50)), logOf(la, lb),
			"continuity 1/2 clean samples (entity fail 0, position fail 0, hp fail 1)"},
		{"an unevaluable sample", judgeRun(ChurnAbrupt, sa, sb), logOf(la),
			"1 sample(s) unevaluable (no_hold_line=1)"},
		{"in-process verdict failed", func() *Result {
			r := judgeRun(ChurnAbrupt, sa)
			r.Churn.Pass, r.Churn.Reason = false, "per-session snapshots_received_ratio 90.00% below 95%"
			return r
		}(), logOf(la), "in-process churn verdict failed: per-session snapshots_received_ratio 90.00% below 95%"},
		{"fewer samples than drops", func() *Result {
			r := judgeRun(ChurnAbrupt, sa)
			r.Churn.Drops = 2
			return r
		}(), logOf(la), "1 sample(s) for 2 drop(s)"},
		{"a malformed hold_state line", judgeRun(ChurnAbrupt, sa), func() *HoldStateLog {
			l := logOf(la)
			l.Malformed, l.MalformedSamples = 1, []string{"line 9: ..."}
			return l
		}(), "1 hold_state line(s) in the log do not parse"},
	}
	for _, tc := range fails {
		t.Run(tc.name, func(t *testing.T) {
			j, err := JudgeChurn(tc.res, tc.log)
			if err != nil {
				t.Fatal(err)
			}
			if j.Pass || !strings.Contains(j.Reason, tc.wantWhy) {
				t.Fatalf("pass %v reason %q, want %q", j.Pass, j.Reason, tc.wantWhy)
			}
		})
	}
	if _, err := JudgeChurn(&Result{}, logOf()); err == nil {
		t.Error("a result without churn must be an error")
	}
}

// TestJudgeChurnRequiresAValidLoadtestVerdict: churnjudge cannot pass a run the
// loadtest marked INVALID (here a raw received ratio of 1.40 behind a passing
// per-session ratio, churn block and hold_state log) or a result that carries
// no verdict; the same run with a valid verdict still passes.
func TestJudgeChurnRequiresAValidLoadtestVerdict(t *testing.T) {
	u := "lt-jr-00000"
	line := holdAt(u, holdKindHold, 10, 20, 100)
	line.LineNo = 1
	log := &HoldStateLog{Lines: []HoldStateLine{line}, Total: 1, JSON: 1}
	run := func(raw float64) *Result {
		r := healthyResult()
		r.RunID, r.Churn = "jr", judgeRun(ChurnAbrupt, sampleAt(u, 10, 20, 100)).Churn
		r.Client.SnapshotsReceivedRatio, r.Client.SnapshotsReceivedRatioRaw = 1.00, raw
		r.Client.SessionSnapshots = &SessionSnapshotStats{Applied: true, Ratio: 1.00}
		r.Verdict = Evaluate(r)
		return r
	}
	// fromDisk drops the "verdict" key from a result file, the way a result
	// written without one reads.
	fromDisk := func(r *Result) *Result {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		delete(m, "verdict")
		if raw, err = json.Marshal(m); err != nil {
			t.Fatal(err)
		}
		res, err := LoadChurnResult(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	tests := []struct {
		name        string
		res         *Result
		wantPass    bool
		wantVerdict string
		wantWhy     string
	}{
		{"valid run passes", run(0.97), true, loadtestVerdictValid, ""},
		{"INVALID run (raw 1.40) fails", run(1.40), false, loadtestVerdictInvalid,
			"loadtest verdict INVALID: clients recorded 1.40x the snapshots the server sent; the two measurement windows disagree"},
		{"zero verdict fails", func() *Result { r := run(0.97); r.Verdict = Verdict{}; return r }(), false,
			loadtestVerdictMissing, "result carries no loadtest verdict"},
		{"verdict absent from result.json fails", fromDisk(run(0.97)), false,
			loadtestVerdictMissing, "result carries no loadtest verdict"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			j, err := JudgeChurn(tc.res, log)
			if err != nil {
				t.Fatal(err)
			}
			// The churn block and the log pass in every case: only the loadtest
			// verdict differs.
			if !j.InProcessPass || j.CleanPass != 1 || j.Clean != 1 || j.Unevaluable != 0 {
				t.Fatalf("churn block or log did not pass: %+v", j)
			}
			if j.Pass != tc.wantPass || j.LoadtestVerdict != tc.wantVerdict {
				t.Fatalf("pass %v verdict %q reason %q, want pass %v verdict %q",
					j.Pass, j.LoadtestVerdict, j.Reason, tc.wantPass, tc.wantVerdict)
			}
			if tc.wantPass && j.Reason != "" {
				t.Errorf("a passing judgement carries a reason: %q", j.Reason)
			}
			if !strings.Contains(j.Reason, tc.wantWhy) {
				t.Errorf("reason %q, want %q", j.Reason, tc.wantWhy)
			}
			raw, err := json.Marshal(j)
			if err != nil {
				t.Fatal(err)
			}
			if key := `"loadtest_verdict":"` + tc.wantVerdict + `"`; !bytes.Contains(raw, []byte(key)) {
				t.Errorf("judgement JSON lacks %s: %s", key, raw)
			}
			var out bytes.Buffer
			WriteChurnJudgement(&out, j)
			if want := "  loadtest verdict: " + tc.wantVerdict; !strings.Contains(out.String(), want) {
				t.Errorf("summary lacks %q:\n%s", want, out.String())
			}
			if tc.wantPass != strings.Contains(out.String(), "CHURNJUDGE PASS") {
				t.Errorf("summary verdict line:\n%s", out.String())
			}
		})
	}
}

func TestChurnJudgementJSONAndSummary(t *testing.T) {
	u := "lt-js-00000"
	s := sampleAt(u, 10, 20, 100)
	s.After = SampleAfter{Tick: 1400} // absent: no distance, nothing NaN in the JSON
	j, err := JudgeChurn(judgeRun(ChurnAbrupt, s, sampleAt("lt-js-00001", 10, 20, 100)),
		&HoldStateLog{Lines: []HoldStateLine{holdAt(u, holdKindHold, 10, 20, 100)}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatalf("judgement does not serialise: %v", err)
	}
	for _, key := range []string{`"schema":"rpg-mmo.churnjudge/v1"`, `"clean_fail":1`, `"unevaluable":1`,
		`"unevaluable_reasons":{"no_hold_line":1}`, `"position_epsilon_units":0.01`, `"judged":[`, `"class":"clean_fail"`} {
		if !bytes.Contains(raw, []byte(key)) {
			t.Errorf("judgement JSON lacks %s: %s", key, raw)
		}
	}
	var out bytes.Buffer
	WriteChurnJudgement(&out, j)
	for _, want := range []string{"--- churnjudge (run jr, mode=abrupt) ---", "clean pass 0/1", "unevaluable 1 (no_hold_line=1)",
		"clean_fail: lt-js-00000 entity absent from the first keyframe", "CHURNJUDGE FAIL"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("summary lacks %q:\n%s", want, out.String())
		}
	}
}

func TestLoadChurnResult(t *testing.T) {
	churn := `{"schema":"rpg-mmo.loadtest/v1","run_id":"a","churn":{"mode":"abrupt","drops":1,"samples":[{"user_id":"u"}]}}`
	plain := `{"schema":"rpg-mmo.loadtest/v1","run_id":"b"}`
	tests := []struct {
		name    string
		in      string
		wantRun string
		wantErr string
	}{
		{"one object", churn, "a", ""},
		{"array with one churn run", "[" + plain + "," + churn + "]", "a", ""},
		{"array without churn", "[" + plain + "]", "", "no churn run"},
		{"array with two churn runs", "[" + churn + "," + churn + "]", "", "more than one"},
		{"no churn block", plain, "", "no churn block"},
		{"garbage", "{", "", "parse result"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := LoadChurnResult(strings.NewReader(tc.in))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || res.RunID != tc.wantRun || len(res.Churn.Samples) != 1 {
				t.Fatalf("res = %+v, %v", res, err)
			}
		})
	}
}
