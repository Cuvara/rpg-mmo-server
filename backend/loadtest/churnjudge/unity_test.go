package churnjudge

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/loadtest/load"
	"github.com/duycuong/rpg-mmo/shared/messages"
)

var t0 = time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

const user = "u-1"

type obj map[string]any

func mustJSON(m obj) string {
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func fnum(v float64) string { return strconv.FormatFloat(v, 'g', -1, 32) }

// dropCase is one synthetic drop: the defaults are a clean one.
type dropCase struct {
	preX, preY, holdX, holdY, afterX, afterY float64
	preHP, holdHP, afterHP                   int

	notKeyframe, noHold, noCancel, noRejoin bool
	preNoHP, noWall, reconnectFailed        bool
	noReconnected                           bool // keep the rejoin_state, drop the reconnected event
	sessionClosedBefore, attemptBefore      bool
	closeCause                              string // the cause of the sessionClosedBefore event
	holdKind                                string
	afterID                                 string
}

func defaultDrop() dropCase {
	return dropCase{preX: 10, preY: 5, holdX: 10, holdY: 5, afterX: 10, afterY: 5, preHP: 100, holdHP: 100, afterHP: 100}
}

type evb struct{ lines []string }

// add writes one event: t seconds since base, and unix_ms when wall.
func (b *evb) add(base, at time.Time, kind string, extra obj, wall bool) {
	m := obj{"t": at.Sub(base).Seconds(), "st": at.Sub(base).Seconds(), "event": kind}
	if wall {
		m["unix_ms"] = at.UnixMilli()
	}
	for k, v := range extra {
		m[k] = v
	}
	b.lines = append(b.lines, mustJSON(m))
}

func (b *evb) text() string { return strings.Join(b.lines, "\n") + "\n" }

type logb struct{ lines []string }

func (b *logb) add(at time.Time, msg string) {
	b.lines = append(b.lines, mustJSON(obj{
		"ts": at.UTC().Format("2006-01-02T15:04:05.000Z07:00"), "level": "INFO", "category": "GameServer", "msg": msg,
	}))
}

func (b *logb) hold(at time.Time, who, kind string, tick uint64, x, y float64, hp int) {
	b.add(at, fmt.Sprintf("Player %s hold_state kind=%s tick=%d x=%s y=%s hp=%d", who, kind, tick, fnum(x), fnum(y), hp))
}

func (b *logb) text() string { return strings.Join(b.lines, "\n") + "\n" }

func (d dropCase) preFields(rec uint64) obj {
	m := obj{"entity_id": user, "tick": rec, "x": d.preX, "y": d.preY, "hp": d.preHP}
	if d.preNoHP {
		delete(m, "hp")
	}
	return m
}

// abruptRun is n abrupt drops of one user, 100 s apart, then the end-of-run leave.
func abruptRun(n int, mut func(i int, d *dropCase)) (events, log string) {
	var eb evb
	var lb logb
	eb.add(t0, t0, "in_world", obj{"user_id": user}, true)
	for i := 0; i < n; i++ {
		d := defaultDrop()
		if mut != nil {
			mut(i, &d)
		}
		at := t0.Add(time.Duration(20+100*i) * time.Second)
		rec := uint64(1000 + 10000*i)
		wall := !d.noWall
		if d.sessionClosedBefore {
			closed := obj{"reason": "x"}
			if d.closeCause != "" {
				closed["cause"] = d.closeCause
			}
			eb.add(t0, at.Add(-10*time.Second), "session_closed", closed, true)
		}
		if d.attemptBefore {
			eb.add(t0, at.Add(-9*time.Second), "reconnect_attempt", obj{"attempt": 1}, true)
		}
		eb.add(t0, at, "pre_drop_state", d.preFields(rec), wall)
		eb.add(t0, at.Add(6*time.Second), "reconnect_attempt", obj{"attempt": 1}, wall)
		if d.reconnectFailed {
			eb.add(t0, at.Add(8*time.Second), "reconnect_failed", obj{"error": "x"}, wall)
		}
		if !d.noRejoin {
			if !d.noReconnected {
				eb.add(t0, at.Add(15*time.Second), "reconnected", obj{"generation": i + 2}, wall)
			}
			id := user
			if d.afterID != "" {
				id = d.afterID
			}
			eb.add(t0, at.Add(15300*time.Millisecond), "rejoin_state", obj{
				"entity_id": id, "present": true, "keyframe": !d.notKeyframe, "tick": rec + 900,
				"x": d.afterX, "y": d.afterY, "hp": d.afterHP,
			}, wall)
		}
		if !d.noHold {
			kind := d.holdKind
			if kind == "" {
				kind = "hold"
			}
			lb.hold(at.Add(4*time.Second), user, kind, rec+240, d.holdX, d.holdY, d.holdHP)
			if !d.noCancel && !d.noRejoin {
				lb.add(at.Add(14900*time.Millisecond), "Player "+user+" reconnected, hold cancelled")
			}
		}
	}
	end := t0.Add(time.Duration(20+100*n) * time.Second)
	eb.add(t0, end, "quit_requested", obj{"state": "InWorld"}, true)
	eb.add(t0, end.Add(500*time.Millisecond), "session_closed", obj{"reason": "user"}, true)
	eb.add(t0, end.Add(time.Second), "finish", obj{"outcome": "left"}, true)
	lb.hold(end.Add(200*time.Millisecond), user, "release", 9000000, 10, 5, 100)
	return eb.text(), lb.text()
}

// gracefulRun is n graceful leaves with a relaunch each: n+1 events files of one user.
func gracefulRun(n int, mut func(i int, d *dropCase)) (files []string, log string) {
	var lb logb
	cases := make([]dropCase, n)
	for i := range cases {
		cases[i] = defaultDrop()
		if mut != nil {
			mut(i, &cases[i])
		}
	}
	dropAt := func(i int) time.Time { return t0.Add(time.Duration(20+100*i) * time.Second) }
	for i := 0; i <= n; i++ {
		start := t0
		inWorld := t0.Add(time.Second)
		if i > 0 {
			start = dropAt(i - 1).Add(6 * time.Second)
			inWorld = start.Add(15 * time.Second)
		}
		var eb evb
		eb.add(start, inWorld, "in_world", obj{"user_id": user}, true)
		if i > 0 {
			d := cases[i-1]
			rec := uint64(1000 + 10000*(i-1))
			eb.add(start, inWorld.Add(300*time.Millisecond), "rejoin_state", obj{
				"entity_id": user, "present": true, "keyframe": !d.notKeyframe, "tick": rec + 900,
				"x": d.afterX, "y": d.afterY, "hp": d.afterHP,
			}, true)
		}
		if i < n {
			d := cases[i]
			rec := uint64(1000 + 10000*i)
			at := dropAt(i)
			eb.add(start, at, "pre_drop_state", d.preFields(rec), true)
			eb.add(start, at.Add(500*time.Millisecond), "quit_requested", obj{"state": "InWorld"}, true)
			eb.add(start, at.Add(time.Second), "session_closed", obj{"reason": "user"}, true)
			eb.add(start, at.Add(1500*time.Millisecond), "finish", obj{"outcome": "left"}, true)
			if !d.noHold {
				kind := d.holdKind
				if kind == "" {
					kind = "release"
				}
				lb.hold(at.Add(time.Second), user, kind, rec+60, d.holdX, d.holdY, d.holdHP)
			}
		} else {
			q := inWorld.Add(30 * time.Second)
			eb.add(start, q, "quit_requested", obj{"state": "InWorld"}, true)
			eb.add(start, q.Add(500*time.Millisecond), "session_closed", obj{"reason": "user"}, true)
			eb.add(start, q.Add(time.Second), "finish", obj{"outcome": "left"}, true)
			lb.hold(q.Add(200*time.Millisecond), user, "release", 9000000, 10, 5, 100)
		}
		files = append(files, eb.text())
	}
	return files, lb.text()
}

func parseAll(t *testing.T, texts []string) []*EventFile {
	t.Helper()
	files := make([]*EventFile, len(texts))
	for i, txt := range texts {
		f, err := ParseEvents(strings.NewReader(txt), fmt.Sprintf("p%d.jsonl", i))
		if err != nil {
			t.Fatal(err)
		}
		files[i] = f
	}
	return files
}

func judge(t *testing.T, cell string, texts []string, logText string, mut func(*Options)) *Judgement {
	t.Helper()
	log, err := load.ParseHoldStateLog(strings.NewReader(logText))
	if err != nil {
		t.Fatal(err)
	}
	opt := DefaultOptions(cell)
	if mut != nil {
		mut(&opt)
	}
	j, err := Judge(parseAll(t, texts), log, opt)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func judgeAbrupt(t *testing.T, cell string, n int, mut func(i int, d *dropCase), optMut func(*Options)) *Judgement {
	t.Helper()
	ev, lg := abruptRun(n, mut)
	return judge(t, cell, []string{ev}, lg, optMut)
}

func damage(events []load.ChurnEvent, cov map[string][]load.ChurnCoverageRange) *DamageEvents {
	return &DamageEvents{Schema: DamageEventsSchema, Events: events, ObserverCoverage: cov}
}

func hasReason(j *Judgement, sub string) bool {
	for _, r := range j.Reasons {
		if strings.Contains(r, sub) {
			return true
		}
	}
	return false
}

func expectInt(t *testing.T, name string, got, want int) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %d, want %d", name, got, want)
	}
}

func expectVerdict(t *testing.T, j *Judgement, want string) {
	t.Helper()
	if j.Verdict != want {
		t.Fatalf("verdict %s, want %s; reasons %v\nsamples %+v", j.Verdict, want, j.Reasons, j.Samples)
	}
}

// ---------------------------------------------------------------- parsing

func TestParseEvents(t *testing.T) {
	text := strings.Join([]string{
		`{"t":1,"st":0,"event":"in_world","user_id":"u-9","unix_ms":1766656800000}`,
		`not json`,
		`{"t":2,"event":"stall","ms":120}`,
		`{"t":3,"event":"stall","ms":90}`,
		`{"t":4,"event":"pre_drop_state","entity_id":"e","tick":5,"x":1,"y":2,"hp":3}`,
		`{"t":5,"event":"rejoin_state","id":"e","tick":9,"x":1,"y":2,"hp":3,"keyframe":true}`,
		`{"t":6,"event":"x","hp":"bad"}`,
		``,
	}, "\n")
	f, err := ParseEvents(strings.NewReader(text), "p.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	expectInt(t, "lines", f.Lines, 7)
	expectInt(t, "non-JSON", f.NonJSON, 2)
	expectInt(t, "events read", len(f.Events), 3)
	expectInt(t, "unknown stall", f.Unknown["stall"], 2)
	if f.User != "u-9" {
		t.Errorf("user %q", f.User)
	}
	rs := f.Events[2]
	if rs.Kind != "rejoin_state" || rs.EntityID != "e" || !rs.Keyframe || rs.Present != nil {
		t.Errorf("rejoin_state parsed as %+v", rs)
	}
	if rejoinPresent(rs) != true {
		t.Error("rejoin_state with an entity id and no present field must be present")
	}
}

func TestParseEventsWallClock(t *testing.T) {
	x := t0.UnixMilli()
	lines := []string{
		fmt.Sprintf(`{"t":10,"event":"in_world","user_id":"u-1","unix_ms":%d}`, x),
		`{"t":12.5,"event":"pre_drop_state","entity_id":"e","tick":1,"x":1,"y":2,"hp":3}`,
		fmt.Sprintf(`{"t":20,"event":"stall","unix_ms":%d}`, x+10002),
		fmt.Sprintf(`{"t":30,"event":"reconnected","utc":%q}`, time.UnixMilli(x+20010).UTC().Format(time.RFC3339Nano)),
	}
	f, err := ParseEvents(strings.NewReader(strings.Join(lines, "\n")), "p.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	expectInt(t, "anchors", f.Anchors, 3)
	// offsets: x-10000, x-9998 (unknown event counts), x-9990: median x-9998.
	if f.OffsetMs == nil || *f.OffsetMs != float64(x-9998) {
		t.Fatalf("offset %v, want %d", f.OffsetMs, x-9998)
	}
	pd := f.Events[1]
	if pd.OwnClock || pd.UTC.UnixMilli() != x+2502 {
		t.Errorf("derived UTC %v (own %t), want unix ms %d", pd.UTC, pd.OwnClock, x+2502)
	}
	if rc := f.Events[2]; !rc.OwnClock || rc.UTC.UnixMilli() != x+20010 {
		t.Errorf("utc field parsed as %v", rc.UTC)
	}
}

func TestParseEventsNoAnchor(t *testing.T) {
	f, err := ParseEvents(strings.NewReader(`{"t":1,"event":"in_world","user_id":"u"}`+"\n"), "p")
	if err != nil {
		t.Fatal(err)
	}
	if f.OffsetMs != nil || !f.Events[0].UTC.IsZero() {
		t.Errorf("an event with no anchor must have no UTC: %+v", f.Events[0])
	}
}

func TestUserOfFile(t *testing.T) {
	f, _ := ParseEvents(strings.NewReader(
		`{"t":1,"event":"stall","user_id":"early"}`+"\n"+
			`{"t":2,"event":"in_world","user_id":"u-2"}`+"\n"+
			`{"t":3,"event":"session_closed","user_id":"other"}`+"\n"), "p")
	if f.User != "u-2" || len(f.OtherUsers) != 2 {
		t.Errorf("user %q others %v", f.User, f.OtherUsers)
	}
	g, _ := ParseEvents(strings.NewReader(`{"t":1,"event":"session_closed","user_id":"any"}`+"\n"), "p")
	if g.User != "any" {
		t.Errorf("user of a file with no in_world is the first user_id: %q", g.User)
	}
}

func TestOpenEventsGzip(t *testing.T) {
	ev, _ := abruptRun(3, nil)
	dir := t.TempDir()
	plain := filepath.Join(dir, "events.jsonl")
	if err := os.WriteFile(plain, []byte(ev), 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte(ev))
	zw.Close()
	gz := filepath.Join(dir, "events.dat") // the name does not say gzip
	if err := os.WriteFile(gz, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := OpenEvents(plain)
	if err != nil {
		t.Fatal(err)
	}
	b, err := OpenEvents(gz)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Events) == 0 || len(a.Events) != len(b.Events) || a.User != b.User {
		t.Errorf("plain %d events (user %q), gzip %d events (user %q)", len(a.Events), a.User, len(b.Events), b.User)
	}
	if _, err := OpenEvents(filepath.Join(dir, "missing.jsonl")); err == nil {
		t.Error("a missing file must be an error")
	}
}

func TestLoadDamageEvents(t *testing.T) {
	d, err := LoadDamageEvents(strings.NewReader(`{"schema":"rpg-mmo.churn-events/v1","events":[{"tick":5,"target_id":"u","type":1,"amount":2}],"observer_coverage":{"u":[{"start":1,"end":9}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Events) != 1 || d.Events[0].Amount != 2 || d.ObserverCoverage["u"][0].End != 9 {
		t.Errorf("parsed %+v", d)
	}
	if _, err := LoadDamageEvents(strings.NewReader(`{"schema":"other","events":[]}`)); err == nil {
		t.Error("a foreign schema must be an error")
	}
	if _, err := LoadDamageEvents(strings.NewReader(`nope`)); err == nil {
		t.Error("bad JSON must be an error")
	}
}

// ---------------------------------------------------------------- U1

func TestU1CleanPass(t *testing.T) {
	j := judgeAbrupt(t, "u1", 24, nil, nil)
	expectVerdict(t, j, VerdictPass)
	expectInt(t, "drops attempted", j.DropsAttempted, 24)
	expectInt(t, "samples built", j.SamplesBuilt, 24)
	expectInt(t, "clean_pass", j.CleanPass, 24)
	expectInt(t, "clean", j.Clean, 24)
	expectInt(t, "miss", j.Miss, 0)
	expectInt(t, "unevaluable", j.Unevaluable, 0)
	expectInt(t, "hold lines", j.HoldLines, 24)
	expectInt(t, "release lines", j.ReleaseLines, 0)
	expectInt(t, "hold cancelled lines", j.HoldCancelledLines, 24)
	expectInt(t, "planned line", j.DropsWithPlannedLine, 24)
	expectInt(t, "rejoins landed", j.RejoinsLanded, 24)
	expectInt(t, "rejoins after hold", j.RejoinsAfterHold, 0)
	expectInt(t, "same entity", j.SameEntity, 24)
	expectInt(t, "teardown lines excluded", j.TeardownLinesExcluded, 1)
	expectInt(t, "teardown events excluded", j.TeardownEventsExcluded, 1)
	expectInt(t, "lines not matched", j.LinesNotMatched, 0)
	expectInt(t, "unplanned session_closed", j.ObserverUnplannedSessionClosed, 0)
	if j.EventSource != "none" || j.Mode != "abrupt" || j.ExpectedKind != "hold" || !j.Counted {
		t.Errorf("header %+v", j)
	}
	if j.CorePassIgnored == "" || len(j.NotJudgedHere) == 0 || j.Schema != Schema {
		t.Error("the verdict must state that the core pass is ignored and what is not judged here")
	}
	if s := j.Samples[3]; s.Class != ClassCleanPass || s.Kind != "hold" || s.HoldLine == 0 || !s.SameEntity || s.PreDropDist == nil {
		t.Errorf("sample %+v", s)
	}
	var out bytes.Buffer
	WriteSummary(&out, j)
	if !strings.Contains(out.String(), "CHURNJUDGE-UNITY PASS") {
		t.Errorf("summary: %s", out.String())
	}
}

func TestU1HPMissWithEventSource(t *testing.T) {
	cov := map[string][]load.ChurnCoverageRange{user: {{Start: 1, End: 999999}}}
	j := judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) {
		if i == 3 {
			d.afterHP = 99
		}
	}, func(o *Options) { o.Damage = damage(nil, cov) })
	expectVerdict(t, j, VerdictFail)
	expectInt(t, "miss", j.Miss, 1)
	expectInt(t, "clean_fail", j.CleanFail, 1)
	expectInt(t, "clean_pass", j.CleanPass, 23)
	if s := j.Samples[3]; s.Class != ClassCleanFail || !s.Miss || s.Reason != "hp" {
		t.Errorf("sample %+v", s)
	}
	if j.EventSource != DamageEventsSchema || !hasReason(j, "MISS 1") {
		t.Errorf("event source %q reasons %v", j.EventSource, j.Reasons)
	}
}

func TestU1HPDiffWithoutEventSource(t *testing.T) {
	j := judgeAbrupt(t, "u1", 25, func(i int, d *dropCase) {
		if i == 5 {
			d.afterHP = 99
		}
	}, nil)
	expectInt(t, "unevaluable", j.Unevaluable, 1)
	expectInt(t, "miss", j.Miss, 0)
	expectInt(t, "clean_pass", j.CleanPass, 24)
	if j.UnevaluableReasons[ReasonNoDamageEventSource] != 1 {
		t.Errorf("reasons %v", j.UnevaluableReasons)
	}
	if s := j.Samples[5]; s.Class != ClassUnevaluable || s.Reason != ReasonNoDamageEventSource || s.Miss {
		t.Errorf("sample %+v", s)
	}
	// 1 of 25 is 4%, under the 10% bound, and the planned line exists for every drop.
	expectVerdict(t, j, VerdictPass)
	if j.UnevaluableShare != 0.04 {
		t.Errorf("share %v", j.UnevaluableShare)
	}
}

func TestU1HPDiffExplainedByEvents(t *testing.T) {
	const i = 7
	hold := uint64(1000 + 10000*i + 240)
	ev := load.ChurnEvent{Tick: hold + 656, TargetID: user, Type: messages.GameEventDamage, Amount: 1, ObserverID: "obs"}
	j := judgeAbrupt(t, "u1", 24, func(n int, d *dropCase) {
		if n == i {
			d.afterHP = 99
		}
	}, func(o *Options) { o.Damage = damage([]load.ChurnEvent{ev}, nil) })
	expectVerdict(t, j, VerdictPass)
	expectInt(t, "explained", j.ExplainedPostResume, 1)
	expectInt(t, "clean_pass", j.CleanPass, 23)
	expectInt(t, "miss", j.Miss, 0)
	s := j.Samples[i]
	if s.Class != ClassExplained || s.ExpectedObservedHP == nil || *s.ExpectedObservedHP != 99 || s.EstimatedReattachTick == nil || s.ObservedDamage != 1 {
		t.Errorf("sample %+v", s)
	}
}

func TestU1HPDiffEventSourceWithoutObserver(t *testing.T) {
	// An event source with no observer range for the user cannot call the diff a miss.
	j := judgeAbrupt(t, "u1", 25, func(i int, d *dropCase) {
		if i == 2 {
			d.afterHP = 99
		}
	}, func(o *Options) { o.Damage = damage(nil, nil) })
	if s := j.Samples[2]; s.Class != ClassUnevaluable || s.Reason != "no_observer" {
		t.Errorf("sample %+v", s)
	}
	expectInt(t, "miss", j.Miss, 0)
}

func TestU1PreDropTolerance(t *testing.T) {
	t.Run("moved 1.5 within tolerance and restored is clean", func(t *testing.T) {
		j := judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) {
			if i == 2 {
				d.holdX, d.afterX = 11.5, 11.5
			}
		}, nil)
		expectVerdict(t, j, VerdictPass)
		expectInt(t, "clean_pass", j.CleanPass, 24)
		expectInt(t, "damaged_before_hold", j.DamagedBeforeHold, 0)
		s := j.Samples[2]
		if s.PreDropDist == nil || *s.PreDropDist != 1.5 || len(s.DamagedBy) != 1 || s.DamagedBy[0] != "position" || s.Class != ClassCleanPass {
			t.Errorf("sample %+v", s)
		}
	})
	t.Run("moved 4 beyond tolerance and restored is damaged_restored", func(t *testing.T) {
		j := judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) {
			if i == 4 {
				d.holdX, d.afterX = 14, 14
			}
		}, nil)
		expectVerdict(t, j, VerdictPass)
		expectInt(t, "clean_pass", j.CleanPass, 23)
		expectInt(t, "damaged_restored", j.DamagedRestored, 1)
		expectInt(t, "damaged_before_hold", j.DamagedBeforeHold, 1)
	})
	t.Run("moved 1.5 within tolerance but not restored is a clean fail", func(t *testing.T) {
		j := judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) {
			if i == 2 {
				d.holdX = 11.5 // the rejoin stays at the pre-drop position
			}
		}, nil)
		expectVerdict(t, j, VerdictFail)
		expectInt(t, "clean_fail", j.CleanFail, 1)
		expectInt(t, "miss", j.Miss, 1)
		if s := j.Samples[2]; s.Class != ClassCleanFail || s.Reason != "position" {
			t.Errorf("sample %+v", s)
		}
	})
	t.Run("restoration stays at 0.01 units", func(t *testing.T) {
		j := judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) {
			if i == 2 {
				d.afterX = 10.05
			}
		}, nil)
		expectVerdict(t, j, VerdictFail)
		expectInt(t, "miss", j.Miss, 1)
	})
	t.Run("a larger tolerance option moves the boundary", func(t *testing.T) {
		j := judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) {
			if i == 4 {
				d.holdX, d.afterX = 14, 14
			}
		}, func(o *Options) { o.PreDropTolerance = 5 })
		expectInt(t, "clean_pass", j.CleanPass, 24)
	})
}

func TestU1Unevaluable(t *testing.T) {
	tests := []struct {
		name       string
		n          int
		mut        func(i int, d *dropCase)
		reason     string
		built      int
		wantPlaned int
	}{
		{"rejoin not keyframe", 25, func(i int, d *dropCase) { d.notKeyframe = i == 4 }, ReasonRejoinNotKeyframe, 24, 25},
		{"missing hold line", 25, func(i int, d *dropCase) { d.noHold = i == 6 }, "no_hold_line", 25, 24},
		{"no rejoin state before the next drop", 25, func(i int, d *dropCase) { d.noRejoin = i == 1 }, ReasonNextDropFirst, 24, 25},
		{"no rejoin state at the end", 25, func(i int, d *dropCase) { d.noRejoin = i == 24 }, ReasonNoRejoinState, 24, 25},
		{"incomplete pre-drop state", 25, func(i int, d *dropCase) { d.preNoHP = i == 3 }, ReasonIncompletePreDrop, 24, 25},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			j := judgeAbrupt(t, "u1", tc.n, tc.mut, nil)
			expectInt(t, "unevaluable", j.Unevaluable, 1)
			if j.UnevaluableReasons[tc.reason] != 1 {
				t.Errorf("reasons %v, want %s", j.UnevaluableReasons, tc.reason)
			}
			expectInt(t, "samples built", j.SamplesBuilt, tc.built)
			expectInt(t, "planned line", j.DropsWithPlannedLine, tc.wantPlaned)
			expectInt(t, "miss", j.Miss, 0)
			expectInt(t, "drops attempted", j.DropsAttempted, tc.n)
			if tc.wantPlaned < tc.n {
				expectVerdict(t, j, VerdictInconclusive)
				if !hasReason(j, "planned hold line") {
					t.Errorf("reasons %v", j.Reasons)
				}
			}
		})
	}
}

func TestU1UnevaluableOverBound(t *testing.T) {
	j := judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) { d.notKeyframe = i < 3 }, nil)
	expectVerdict(t, j, VerdictInconclusive) // 3 of 24 = 12.5% > 10%
	if !hasReason(j, "unevaluable 3 of 24") {
		t.Errorf("reasons %v", j.Reasons)
	}
	j = judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) { d.notKeyframe = i < 3 }, func(o *Options) { o.MaxUnevaluableShare = 0.2 })
	expectVerdict(t, j, VerdictPass)
}

func TestU1RejoinAfterHold(t *testing.T) {
	j := judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) { d.noCancel = i == 9 }, nil)
	expectVerdict(t, j, VerdictFail)
	expectInt(t, "rejoins after hold", j.RejoinsAfterHold, 1)
	if !j.Samples[9].RejoinAfterHold || j.Samples[8].RejoinAfterHold {
		t.Error("only drop 9 rejoined after the hold")
	}
	if !hasReason(j, "after the hold") {
		t.Errorf("reasons %v", j.Reasons)
	}
}

func TestU1SameEntity(t *testing.T) {
	j := judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) {
		if i == 2 {
			d.afterID = "other-entity"
		}
	}, nil)
	expectVerdict(t, j, VerdictFail)
	expectInt(t, "same entity", j.SameEntity, 23)
	expectInt(t, "same entity failures", j.SameEntityFailures, 1)
	expectInt(t, "miss", j.Miss, 1)
	if s := j.Samples[2]; s.SameEntity || s.Reason != "entity, position, hp" {
		t.Errorf("sample %+v", s)
	}
}

func TestU1EntityAbsentFromKeyframe(t *testing.T) {
	ev, lg := abruptRun(24, nil)
	// Drop 0's rejoin_state says the entity was not in the first keyframe.
	lines := strings.Split(ev, "\n")
	for i, l := range lines {
		if strings.Contains(l, `"event":"rejoin_state"`) {
			lines[i] = strings.Replace(l, `"present":true`, `"present":false`, 1)
			break
		}
	}
	j := judge(t, "u1", []string{strings.Join(lines, "\n")}, lg, nil)
	expectVerdict(t, j, VerdictFail)
	if s := j.Samples[0]; s.Class != ClassCleanFail || s.Reason != "entity absent from the first keyframe" || s.SameEntity {
		t.Errorf("sample %+v", s)
	}
}

func TestU1WrongKind(t *testing.T) {
	j := judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) { d.holdKind = "release" }, nil)
	expectVerdict(t, j, VerdictFail)
	expectInt(t, "wrong kind", j.WrongKindLines, 24)
	expectInt(t, "planned line", j.DropsWithPlannedLine, 0)
	if !hasReason(j, "wrong kind") {
		t.Errorf("reasons %v", j.Reasons)
	}
}

func TestU1MinClean(t *testing.T) {
	j := judgeAbrupt(t, "u1", 5, nil, nil)
	expectVerdict(t, j, VerdictInconclusive)
	expectInt(t, "clean_pass", j.CleanPass, 5)
	if !hasReason(j, "fewer than 20") {
		t.Errorf("reasons %v", j.Reasons)
	}
	j = judgeAbrupt(t, "u1", 5, nil, func(o *Options) { o.MinClean = 5 })
	expectVerdict(t, j, VerdictPass)
	// U3 is below the floor at its planned 15 drops.
	j = judgeAbrupt(t, "u3", 15, nil, nil)
	expectVerdict(t, j, VerdictInconclusive)
}

func TestU1NoDrops(t *testing.T) {
	j := judgeAbrupt(t, "u1", 0, nil, nil)
	expectVerdict(t, j, VerdictInconclusive)
	if !hasReason(j, "no drop attempted") {
		t.Errorf("reasons %v", j.Reasons)
	}
}

func TestU1ReconnectFailedAndUnplannedEvents(t *testing.T) {
	j := judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) { d.reconnectFailed = i == 5 }, nil)
	expectVerdict(t, j, VerdictFail)
	expectInt(t, "reconnect_failed", j.ReconnectFailed, 1)
	// The same event is a finding, not a failure, in U3.
	j = judgeAbrupt(t, "u3", 15, func(i int, d *dropCase) { d.reconnectFailed = i == 5 }, func(o *Options) { o.MinClean = 1 })
	expectVerdict(t, j, VerdictPass)
	expectInt(t, "reconnect_failed", j.ReconnectFailed, 1)

}

// An unplanned reconnect_attempt outside the client's own drop intervals makes the cell
// INVALID for attribution in every cell (prereg 6.1, 8.2); an unplanned session_closed
// without a client-side cause makes it FAIL (prereg 8.2 as amended 2026-12-25).
func TestUnplannedEventsInvalidateDropCells(t *testing.T) {
	for _, tc := range []struct {
		cell string
		n    int
	}{{"u1", 24}, {"u3", 24}} {
		// The client closes on its own, then goes on to rejoin and finish normally: no
		// client-side cause, so FAIL, not INVALID.
		j := judgeAbrupt(t, tc.cell, tc.n, func(i int, d *dropCase) { d.sessionClosedBefore = i == 7; d.closeCause = "HeartbeatTimeout" }, nil)
		expectVerdict(t, j, VerdictFail)
		expectInt(t, tc.cell+" unplanned session_closed", j.ObserverUnplannedSessionClosed, 1)
		expectInt(t, tc.cell+" unplanned session_closed fail", j.ObserverUnplannedSessionClosedFail, 1)
		expectInt(t, tc.cell+" unplanned session_closed client side", j.ObserverUnplannedSessionClosedClientSide, 0)
		if !hasReason(j, "without a client-side cause") || !hasReason(j, "session_closed") || hasReason(j, "invalid for attribution") {
			t.Errorf("%s reasons %v", tc.cell, j.Reasons)
		}
		if len(j.UnplannedSessionCloses) != 1 || j.UnplannedSessionCloses[0].ClientSide || j.UnplannedSessionCloses[0].Cause != "HeartbeatTimeout" ||
			j.UnplannedSessionCloses[0].User != user || j.UnplannedSessionCloses[0].Line == 0 || j.UnplannedSessionCloses[0].ExitEvidence != "" {
			t.Errorf("%s closes %+v", tc.cell, j.UnplannedSessionCloses)
		}
		if j.ExitCode() != 3 {
			t.Errorf("%s exit code %d", tc.cell, j.ExitCode())
		}

		// A close with an absent cause counts as no server reason too.
		j = judgeAbrupt(t, tc.cell, tc.n, func(i int, d *dropCase) { d.sessionClosedBefore = i == 7 }, nil)
		expectVerdict(t, j, VerdictFail)
		expectInt(t, tc.cell+" unplanned session_closed fail (no cause)", j.ObserverUnplannedSessionClosedFail, 1)

		// The reconnect_attempt right after the close is the client's recovery from it:
		// judged with the close, no reason of its own.
		j = judgeAbrupt(t, tc.cell, tc.n, func(i int, d *dropCase) {
			d.sessionClosedBefore, d.attemptBefore, d.closeCause = i == 7, i == 7, "TransportError"
		}, nil)
		expectVerdict(t, j, VerdictFail)
		expectInt(t, tc.cell+" unplanned session_closed", j.ObserverUnplannedSessionClosed, 1)
		expectInt(t, tc.cell+" unplanned reconnect_attempt", j.ObserverUnplannedReconnectAttempt, 1)
		expectInt(t, tc.cell+" unplanned reconnect_attempt after close", j.ObserverUnplannedReconnectAttemptAfterClose, 1)
		if hasReason(j, "invalid for attribution") || hasReason(j, "unplanned reconnect_attempt") {
			t.Errorf("%s: a reconnect_attempt after a close must not add a reason: %v", tc.cell, j.Reasons)
		}

		j = judgeAbrupt(t, tc.cell, tc.n, func(i int, d *dropCase) { d.attemptBefore = i == 7 }, nil)
		expectVerdict(t, j, VerdictInvalid)
		expectInt(t, tc.cell+" unplanned reconnect_attempt", j.ObserverUnplannedReconnectAttempt, 1)
		if !hasReason(j, "invalid for attribution") || !hasReason(j, "reconnect_attempt") {
			t.Errorf("%s reasons %v", tc.cell, j.Reasons)
		}
	}

	// INVALID outranks FAIL: a MISS in a cell that cannot be attributed is not a result.
	j := judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) {
		d.attemptBefore = i == 7
		if i == 2 {
			d.afterX = 50
		}
	}, nil)
	expectVerdict(t, j, VerdictInvalid)
	expectInt(t, "miss", j.Miss, 1)
	if !hasReason(j, "MISS 1") {
		t.Errorf("the MISS must stay in the reasons: %v", j.Reasons)
	}

	// The same events in U2: a graceful cell, an extra reconnect_attempt of the user.
	files, lg := gracefulRun(22, nil)
	var extra evb
	extra.add(t0, t0.Add(10*time.Second), "reconnect_attempt", obj{"attempt": 1}, true)
	files[0] = extra.lines[0] + "\n" + files[0]
	j = judge(t, "u2", files, lg, nil)
	expectVerdict(t, j, VerdictInvalid)
	expectInt(t, "u2 unplanned reconnect_attempt", j.ObserverUnplannedReconnectAttempt, 1)

	// A reconnect_attempt of the dropped user inside its own drop interval is planned.
	j = judgeAbrupt(t, "u1", 24, nil, nil)
	expectVerdict(t, j, VerdictPass)
	expectInt(t, "planned reconnect_attempt", j.ObserverUnplannedReconnectAttempt, 0)
}

// A drop whose rejoin never landed is a failed rejoin, never a silent PASS (prereg 8.2,
// section 9 item 4), whether or not the sample could be built.
func TestDropWithoutRejoinFails(t *testing.T) {
	// Abrupt: no rejoin_state and no reconnected event at all, 1 of 24 (4.2% unevaluable).
	j := judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) { d.noRejoin = i == 23 }, nil)
	expectVerdict(t, j, VerdictFail)
	expectInt(t, "rejoins landed", j.RejoinsLanded, 23)
	expectInt(t, "unevaluable", j.Unevaluable, 1)
	if len(j.DropsWithoutRejoin) != 1 || !strings.Contains(j.DropsWithoutRejoin[0], user) {
		t.Errorf("drops without rejoin %v", j.DropsWithoutRejoin)
	}
	if !hasReason(j, "1 of 24 attempted drop(s) had no rejoin") || !hasReason(j, "no reconnected event") || !hasReason(j, user) {
		t.Errorf("reasons %v", j.Reasons)
	}
	if j.Samples[23].JoinLanded {
		t.Error("the last sample has no rejoin")
	}

	// U3 judges the same way.
	j = judgeAbrupt(t, "u3", 24, func(i int, d *dropCase) { d.noRejoin = i == 23 }, nil)
	expectVerdict(t, j, VerdictFail)

	// A rejoin_state without a reconnected event (a rejoin the harness never saw land):
	// the sample is clean, but the drop is not a landed rejoin.
	j = judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) { d.noReconnected = i == 4 }, nil)
	expectVerdict(t, j, VerdictFail)
	expectInt(t, "rejoins landed", j.RejoinsLanded, 23)
	if j.Samples[4].JoinLanded || j.Samples[4].Class != ClassCleanPass {
		t.Errorf("sample %+v", j.Samples[4])
	}
	if !hasReason(j, "1 of 24 attempted drop(s) had no rejoin") {
		t.Errorf("reasons %v", j.Reasons)
	}

	// More than five drops: the reason names five and counts the rest.
	j = judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) { d.noReconnected = i < 8 }, nil)
	expectVerdict(t, j, VerdictFail)
	expectInt(t, "drops without rejoin", len(j.DropsWithoutRejoin), 8)
	if !hasReason(j, "and 3 more") {
		t.Errorf("reasons %v", j.Reasons)
	}

	// Graceful: the last relaunch never happens.
	files, lg := gracefulRun(22, nil)
	j = judge(t, "u2", files[:22], lg, nil)
	expectVerdict(t, j, VerdictFail)
	expectInt(t, "rejoins landed", j.RejoinsLanded, 21)
	if !hasReason(j, "no in_world event of a relaunched process") {
		t.Errorf("reasons %v", j.Reasons)
	}
}

func TestU1WallClockDerivedFromAnchors(t *testing.T) {
	// Every drop-time event carries only t: the UTC comes from the in_world anchor.
	j := judgeAbrupt(t, "u1", 24, func(i int, d *dropCase) { d.noWall = true }, nil)
	expectVerdict(t, j, VerdictPass)
	expectInt(t, "clean_pass", j.CleanPass, 24)
	if !j.Samples[0].DropUTC.Equal(t0.Add(20 * time.Second)) {
		t.Errorf("derived drop UTC %v", j.Samples[0].DropUTC)
	}
	if j.EventsFiles[0].OffsetMs == nil || j.EventsFiles[0].Anchors == 0 {
		t.Errorf("file report %+v", j.EventsFiles[0])
	}
}

func TestU1NoWallClockAtAll(t *testing.T) {
	ev, lg := abruptRun(6, nil)
	var kept []string
	for _, l := range strings.Split(strings.TrimSpace(ev), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		delete(m, "unix_ms")
		b, _ := json.Marshal(m)
		kept = append(kept, string(b))
	}
	j := judge(t, "u1", []string{strings.Join(kept, "\n")}, lg, func(o *Options) { o.MinClean = 1 })
	expectInt(t, "unevaluable", j.Unevaluable, 6)
	if j.UnevaluableReasons[ReasonNoWallClock] != 6 {
		t.Errorf("reasons %v", j.UnevaluableReasons)
	}
	expectVerdict(t, j, VerdictInconclusive)
	if len(j.Warnings) == 0 {
		t.Error("a file with no anchor must be reported")
	}
}

func TestFileWithoutUser(t *testing.T) {
	ev, lg := abruptRun(24, nil)
	other := `{"t":1,"event":"stall","ms":5}` + "\n" + `{"t":2,"event":"pre_drop_state","entity_id":"e","tick":1,"x":1,"y":1,"hp":1}` + "\n"
	j := judge(t, "u1", []string{ev, other}, lg, nil)
	if len(j.FilesWithoutUser) != 1 || j.FilesWithoutUser[0] != "p1.jsonl" {
		t.Fatalf("files without user %v", j.FilesWithoutUser)
	}
	expectVerdict(t, j, VerdictInconclusive)
	if !hasReason(j, "no user id") {
		t.Errorf("reasons %v", j.Reasons)
	}
	// Its events are not merged into another user: the good file is judged alone.
	expectInt(t, "drops attempted", j.DropsAttempted, 24)
	expectInt(t, "clean_pass", j.CleanPass, 24)

	j = judge(t, "u1", []string{other}, lg, nil)
	expectVerdict(t, j, VerdictInconclusive)
	if !hasReason(j, "no events file with a user id") {
		t.Errorf("reasons %v", j.Reasons)
	}
}

func TestMalformedLogLineIsInconclusive(t *testing.T) {
	ev, lg := abruptRun(24, nil)
	lg += mustJSON(obj{"ts": "2026-12-25T10:00:01Z", "level": "INFO", "category": "x", "msg": "Player u-1 hold_state kind=hold tick=oops"}) + "\n"
	j := judge(t, "u1", []string{ev}, lg, nil)
	expectVerdict(t, j, VerdictInconclusive)
	if !hasReason(j, "do not parse") {
		t.Errorf("reasons %v", j.Reasons)
	}
}

func TestLinesOfOtherUsersAreIgnored(t *testing.T) {
	ev, lg := abruptRun(24, nil)
	var lb logb
	lb.hold(t0.Add(30*time.Second), "someone-else", "hold", 1100, 1, 1, 50)
	j := judge(t, "u1", []string{ev}, lg+lb.text(), nil)
	expectVerdict(t, j, VerdictPass)
	expectInt(t, "hold lines", j.HoldLines, 24)
}

func TestExtraLineInWindowIsReported(t *testing.T) {
	ev, lg := abruptRun(24, nil)
	var lb logb
	lb.hold(t0.Add(70*time.Second), user, "hold", 77777, 1, 1, 50)
	j := judge(t, "u1", []string{ev}, lg+lb.text(), nil)
	expectInt(t, "hold lines", j.HoldLines, 25)
	expectInt(t, "lines not matched", j.LinesNotMatched, 1)
	if len(j.Warnings) == 0 {
		t.Error("an unmatched line must be a warning")
	}
}

func TestCalibrationIsNotCounted(t *testing.T) {
	j := judgeAbrupt(t, "cal", 3, nil, nil)
	if j.Verdict != VerdictNotCounted || j.VerdictIfCounted != VerdictPass || j.Counted || j.ExitCode() != 0 {
		t.Errorf("verdict %s if counted %s counted %t", j.Verdict, j.VerdictIfCounted, j.Counted)
	}
	expectInt(t, "clean_pass", j.CleanPass, 3)
	expectInt(t, "hold lines", j.HoldLines, 3)
	j = judgeAbrupt(t, "cal", 3, func(i int, d *dropCase) { d.afterX = 50 }, nil)
	if j.Verdict != VerdictNotCounted || j.VerdictIfCounted != VerdictFail || len(j.Reasons) == 0 {
		t.Errorf("verdict %s if counted %s reasons %v", j.Verdict, j.VerdictIfCounted, j.Reasons)
	}
	var out bytes.Buffer
	WriteSummary(&out, j)
	if !strings.Contains(out.String(), "NOT_COUNTED") {
		t.Errorf("summary: %s", out.String())
	}
}

// ---------------------------------------------------------------- U2

func TestU2GracefulTwoFilesPerUser(t *testing.T) {
	files, lg := gracefulRun(22, nil)
	if len(files) != 23 {
		t.Fatalf("%d files", len(files))
	}
	j := judge(t, "u2", files, lg, nil)
	expectVerdict(t, j, VerdictPass)
	expectInt(t, "drops attempted", j.DropsAttempted, 22)
	expectInt(t, "clean_pass", j.CleanPass, 22)
	expectInt(t, "release lines", j.ReleaseLines, 22)
	expectInt(t, "hold lines", j.HoldLines, 0)
	expectInt(t, "planned line", j.DropsWithPlannedLine, 22)
	expectInt(t, "rejoins landed", j.RejoinsLanded, 22)
	expectInt(t, "rejoins after hold", j.RejoinsAfterHold, 0)
	expectInt(t, "hold cancelled lines", j.HoldCancelledLines, 0)
	expectInt(t, "teardown lines excluded", j.TeardownLinesExcluded, 1)
	expectInt(t, "unplanned session_closed", j.ObserverUnplannedSessionClosed, 0)
	expectInt(t, "teardown events excluded", j.TeardownEventsExcluded, 1)
	expectInt(t, "users", len(j.Users), 1)
	if j.Mode != "graceful" || j.ExpectedKind != "release" {
		t.Errorf("mode %s kind %s", j.Mode, j.ExpectedKind)
	}
	if s := j.Samples[4]; s.Kind != "release" || !s.JoinLanded || s.Class != ClassCleanPass {
		t.Errorf("sample %+v", s)
	}
	// The files may be given in any order: they are ordered by their first event.
	for i, k := 0, len(files)-1; i < k; i, k = i+1, k-1 {
		files[i], files[k] = files[k], files[i]
	}
	j = judge(t, "u2", files, lg, nil)
	expectVerdict(t, j, VerdictPass)
	expectInt(t, "clean_pass (files reversed)", j.CleanPass, 22)
}

func TestU2WrongKindAndMissingRelaunch(t *testing.T) {
	files, lg := gracefulRun(22, func(i int, d *dropCase) { d.holdKind = "hold" })
	j := judge(t, "u2", files, lg, nil)
	expectVerdict(t, j, VerdictFail)
	expectInt(t, "wrong kind", j.WrongKindLines, 22)
	expectInt(t, "graceful drops held", j.WrongKindLines, 22)

	// The last process never relaunched: its drop has no rejoin_state.
	files, lg = gracefulRun(22, nil)
	j = judge(t, "u2", files[:22], lg, nil)
	if j.UnevaluableReasons[ReasonNoRejoinState] != 1 {
		t.Errorf("reasons %v", j.UnevaluableReasons)
	}
	expectInt(t, "clean_pass", j.CleanPass, 21)
	expectVerdict(t, j, VerdictFail)
	expectInt(t, "drops without rejoin", len(j.DropsWithoutRejoin), 1)
}

func TestU2HPDiffOnReleaseIsAMiss(t *testing.T) {
	// A release leaves no hold during which damage could land: with no event source an
	// hp difference is still a miss, not an unevaluable sample.
	files, lg := gracefulRun(22, func(i int, d *dropCase) {
		if i == 3 {
			d.afterHP = 99
		}
	})
	j := judge(t, "u2", files, lg, nil)
	expectVerdict(t, j, VerdictFail)
	expectInt(t, "miss", j.Miss, 1)
}

// ---------------------------------------------------------------- U0

// controlRun is one player with no drop: join, rejoin_state of the first join, a quit at
// the end. mid is spliced in before the quit.
func controlRun(mid []string, lines func(lb *logb)) (events, log string) {
	var eb evb
	var lb logb
	eb.add(t0, t0, "in_world", obj{"user_id": user}, true)
	eb.add(t0, t0.Add(3*time.Second), "rejoin_state", obj{"entity_id": user, "present": true, "keyframe": true, "tick": 300, "x": 1, "y": 2, "hp": 100}, true)
	eb.lines = append(eb.lines, mid...)
	end := t0.Add(900 * time.Second)
	eb.add(t0, end, "quit_requested", obj{"state": "InWorld"}, true)
	eb.add(t0, end.Add(500*time.Millisecond), "session_closed", obj{"reason": "user"}, true)
	eb.add(t0, end.Add(time.Second), "finish", obj{"outcome": "left"}, true)
	lb.hold(end.Add(200*time.Millisecond), user, "release", 54000, 1, 2, 100)
	if lines != nil {
		lines(&lb)
	}
	return eb.text(), lb.text()
}

func TestU0Control(t *testing.T) {
	t.Run("quiet control passes and the end-of-run leave is excluded", func(t *testing.T) {
		ev, lg := controlRun(nil, nil)
		j := judge(t, "u0", []string{ev}, lg, nil)
		expectVerdict(t, j, VerdictPass)
		expectInt(t, "release lines", j.ReleaseLines, 0)
		expectInt(t, "teardown lines excluded", j.TeardownLinesExcluded, 1)
		expectInt(t, "teardown events excluded", j.TeardownEventsExcluded, 1)
		if !j.Counted || j.Mode != "" {
			t.Errorf("header %+v", j)
		}
	})
	t.Run("session_closed without a client-side cause fails it", func(t *testing.T) {
		var mid evb
		mid.add(t0, t0.Add(100*time.Second), "session_closed", obj{"reason": "net", "cause": "HeartbeatTimeout"}, true)
		ev, lg := controlRun(mid.lines, nil)
		j := judge(t, "u0", []string{ev}, lg, nil)
		expectVerdict(t, j, VerdictFail)
		expectInt(t, "unplanned session_closed", j.ObserverUnplannedSessionClosed, 1)
		expectInt(t, "unplanned session_closed fail", j.ObserverUnplannedSessionClosedFail, 1)
		expectInt(t, "unplanned session_closed client side", j.ObserverUnplannedSessionClosedClientSide, 0)
		if !hasReason(j, "without a client-side cause") || hasReason(j, "invalid for attribution") || j.ExitCode() != 3 {
			t.Errorf("reasons %v exit %d", j.Reasons, j.ExitCode())
		}
		var out bytes.Buffer
		WriteSummary(&out, j)
		if !strings.Contains(out.String(), "CHURNJUDGE-UNITY FAIL") || !strings.Contains(out.String(), "cause=HeartbeatTimeout") {
			t.Errorf("summary: %s", out.String())
		}
	})
	t.Run("a reconnect_attempt after the unplanned close is judged with it", func(t *testing.T) {
		var mid evb
		mid.add(t0, t0.Add(100*time.Second), "session_closed", obj{"cause": "TransportError"}, true)
		mid.add(t0, t0.Add(101*time.Second), "reconnect_attempt", obj{"attempt": 1}, true)
		mid.add(t0, t0.Add(102*time.Second), "reconnect_attempt", obj{"attempt": 2}, true)
		ev, lg := controlRun(mid.lines, nil)
		j := judge(t, "u0", []string{ev}, lg, nil)
		expectVerdict(t, j, VerdictFail)
		expectInt(t, "unplanned reconnect_attempt", j.ObserverUnplannedReconnectAttempt, 2)
		expectInt(t, "unplanned reconnect_attempt after close", j.ObserverUnplannedReconnectAttemptAfterClose, 2)
		if hasReason(j, "invalid for attribution") || hasReason(j, "reconnected on its own") {
			t.Errorf("reasons %v", j.Reasons)
		}
	})
	t.Run("a reconnect_attempt after a reconnected is standalone again", func(t *testing.T) {
		var mid evb
		mid.add(t0, t0.Add(100*time.Second), "session_closed", obj{"cause": "TransportError"}, true)
		mid.add(t0, t0.Add(101*time.Second), "reconnect_attempt", obj{"attempt": 1}, true)
		mid.add(t0, t0.Add(105*time.Second), "reconnected", obj{"generation": 2}, true)
		mid.add(t0, t0.Add(200*time.Second), "reconnect_attempt", obj{"attempt": 1}, true)
		ev, lg := controlRun(mid.lines, nil)
		j := judge(t, "u0", []string{ev}, lg, nil)
		expectVerdict(t, j, VerdictInvalid)
		expectInt(t, "unplanned reconnect_attempt", j.ObserverUnplannedReconnectAttempt, 2)
		expectInt(t, "unplanned reconnect_attempt after close", j.ObserverUnplannedReconnectAttemptAfterClose, 1)
		if !hasReason(j, "1 unplanned reconnect_attempt") || !hasReason(j, "without a client-side cause") {
			t.Errorf("reasons %v", j.Reasons)
		}
	})
	t.Run("a close with a client-side cause is invalid", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			cause    string // empty: no cause field
			tail     func(eb *evb)
			verdict  string
			evidence string
		}{
			{"LocalClose then finish error", "LocalClose", func(eb *evb) {
				eb.add(t0, t0.Add(101*time.Second), "finish", obj{"outcome": "error"}, true)
			}, VerdictInvalid, "finish outcome=error"},
			{"absent cause then finish aborted", "", func(eb *evb) {
				eb.add(t0, t0.Add(101*time.Second), "finish", obj{"outcome": "aborted"}, true)
			}, VerdictInvalid, "finish outcome=aborted"},
			{"HeartbeatTimeout then error event", "HeartbeatTimeout", func(eb *evb) {
				eb.add(t0, t0.Add(101*time.Second), "error", obj{"message": "boom"}, true)
				eb.add(t0, t0.Add(102*time.Second), "finish", obj{"outcome": "left"}, true)
			}, VerdictInvalid, "error event"},
			{"LocalClose then the file ends (crash)", "LocalClose", func(eb *evb) {}, VerdictInvalid, "no finish event"},
			{"LocalClose then reconnect_attempt then the file ends", "LocalClose", func(eb *evb) {
				eb.add(t0, t0.Add(101*time.Second), "reconnect_attempt", obj{"attempt": 1}, true)
			}, VerdictInvalid, "no finish event"},
			{"LocalClose then finish completed", "LocalClose", func(eb *evb) {
				eb.add(t0, t0.Add(101*time.Second), "finish", obj{"outcome": "completed"}, true)
			}, VerdictFail, ""},
			{"LocalClose then finish left", "LocalClose", func(eb *evb) {
				eb.add(t0, t0.Add(101*time.Second), "finish", obj{"outcome": "left"}, true)
			}, VerdictFail, ""},
			{"LocalClose, reconnected, then finish error", "LocalClose", func(eb *evb) {
				eb.add(t0, t0.Add(101*time.Second), "reconnected", obj{"generation": 2}, true)
				eb.add(t0, t0.Add(102*time.Second), "finish", obj{"outcome": "error"}, true)
			}, VerdictFail, ""},
			{"LocalClose, in_world, then the file ends", "LocalClose", func(eb *evb) {
				eb.add(t0, t0.Add(101*time.Second), "in_world", obj{"user_id": user}, true)
			}, VerdictFail, ""},
			// A server-initiated reason is never client-side, whatever happens to the process.
			{"Kicked then finish error", "Kicked", func(eb *evb) {
				eb.add(t0, t0.Add(101*time.Second), "finish", obj{"outcome": "error"}, true)
			}, VerdictFail, "finish outcome=error"},
			{"ServerDisconnect then the file ends", "ServerDisconnect", func(eb *evb) {}, VerdictFail, "no finish event"},
			{"PeerClosed then error event", "PeerClosed", func(eb *evb) {
				eb.add(t0, t0.Add(101*time.Second), "error", obj{"message": "boom"}, true)
			}, VerdictFail, "error event"},
		} {
			var eb evb
			eb.add(t0, t0, "in_world", obj{"user_id": user}, true)
			eb.add(t0, t0.Add(3*time.Second), "rejoin_state", obj{"entity_id": user, "present": true, "keyframe": true, "tick": 300, "x": 1, "y": 2, "hp": 100}, true)
			closed := obj{"reason": "net"}
			if tc.cause != "" {
				closed["cause"] = tc.cause
			}
			eb.add(t0, t0.Add(100*time.Second), "session_closed", closed, true)
			tc.tail(&eb)
			j := judge(t, "u0", []string{eb.text()}, "\n", nil)
			if j.Verdict != tc.verdict {
				t.Errorf("%s: verdict %s, want %s; reasons %v", tc.name, j.Verdict, tc.verdict, j.Reasons)
				continue
			}
			expectInt(t, tc.name+": unplanned session_closed", j.ObserverUnplannedSessionClosed, 1)
			if len(j.UnplannedSessionCloses) != 1 {
				t.Errorf("%s: closes %+v", tc.name, j.UnplannedSessionCloses)
				continue
			}
			c := j.UnplannedSessionCloses[0]
			wantClient := tc.verdict == VerdictInvalid
			if c.ClientSide != wantClient || c.ExitEvidence != tc.evidence || c.Cause != tc.cause || c.Reason != "net" {
				t.Errorf("%s: close %+v, want client_side %t evidence %q", tc.name, c, wantClient, tc.evidence)
			}
			if wantClient {
				expectInt(t, tc.name+": client side", j.ObserverUnplannedSessionClosedClientSide, 1)
				expectInt(t, tc.name+": fail", j.ObserverUnplannedSessionClosedFail, 0)
				if !hasReason(j, "invalid for attribution") || !hasReason(j, "with a client-side cause") {
					t.Errorf("%s: reasons %v", tc.name, j.Reasons)
				}
			} else {
				expectInt(t, tc.name+": client side", j.ObserverUnplannedSessionClosedClientSide, 0)
				expectInt(t, tc.name+": fail", j.ObserverUnplannedSessionClosedFail, 1)
				if !hasReason(j, "without a client-side cause") || hasReason(j, "invalid for attribution") {
					t.Errorf("%s: reasons %v", tc.name, j.Reasons)
				}
			}
		}
	})
	t.Run("a close with a client-side cause outranks a close without one", func(t *testing.T) {
		var eb evb
		eb.add(t0, t0, "in_world", obj{"user_id": user}, true)
		eb.add(t0, t0.Add(50*time.Second), "session_closed", obj{"cause": "Kicked"}, true)
		eb.add(t0, t0.Add(60*time.Second), "reconnected", obj{"generation": 2}, true)
		eb.add(t0, t0.Add(100*time.Second), "session_closed", obj{"cause": "LocalClose"}, true)
		j := judge(t, "u0", []string{eb.text()}, "\n", nil)
		expectVerdict(t, j, VerdictInvalid)
		expectInt(t, "unplanned session_closed", j.ObserverUnplannedSessionClosed, 2)
		expectInt(t, "client side", j.ObserverUnplannedSessionClosedClientSide, 1)
		expectInt(t, "fail", j.ObserverUnplannedSessionClosedFail, 1)
		if !hasReason(j, "without a client-side cause") || !hasReason(j, "with a client-side cause") {
			t.Errorf("both reasons must stay listed: %v", j.Reasons)
		}
	})
	t.Run("a close in a drop cell with a client-side cause is invalid", func(t *testing.T) {
		// The crash case: the file never reaches a finish after the close.
		ev, lg := abruptRun(24, nil)
		var tail evb
		tail.add(t0, t0.Add(5000*time.Second), "session_closed", obj{"cause": "LocalClose"}, true)
		lines := strings.Split(strings.TrimSpace(ev), "\n")
		// Splice the close before the end-of-run quit and cut the quit, close and finish
		// that follow, so the process ends without a finish after the unplanned close.
		kept := append(append([]string(nil), lines[:len(lines)-3]...), tail.lines[0])
		j := judge(t, "u1", []string{strings.Join(kept, "\n") + "\n"}, lg, nil)
		expectVerdict(t, j, VerdictInvalid)
		expectInt(t, "client side", j.ObserverUnplannedSessionClosedClientSide, 1)
		if len(j.UnplannedSessionCloses) != 1 || j.UnplannedSessionCloses[0].ExitEvidence != "no finish event" {
			t.Errorf("closes %+v", j.UnplannedSessionCloses)
		}
	})
	t.Run("reconnect_attempt makes it invalid", func(t *testing.T) {
		var mid evb
		mid.add(t0, t0.Add(100*time.Second), "reconnect_attempt", obj{"attempt": 1}, true)
		ev, lg := controlRun(mid.lines, nil)
		j := judge(t, "u0", []string{ev}, lg, nil)
		expectVerdict(t, j, VerdictInvalid)
		if !hasReason(j, "invalid for attribution") || !hasReason(j, "reconnected on its own") || j.ExitCode() != 3 {
			t.Errorf("reasons %v exit %d", j.Reasons, j.ExitCode())
		}
		expectInt(t, "unplanned reconnect_attempt", j.ObserverUnplannedReconnectAttempt, 1)
	})
	t.Run("a hold_state line in the run window fails it", func(t *testing.T) {
		ev, lg := controlRun(nil, func(lb *logb) { lb.hold(t0.Add(200*time.Second), user, "hold", 12000, 1, 2, 100) })
		j := judge(t, "u0", []string{ev}, lg, nil)
		expectVerdict(t, j, VerdictFail)
		expectInt(t, "hold lines", j.HoldLines, 1)
	})
	t.Run("an injected drop fails it", func(t *testing.T) {
		var mid evb
		mid.add(t0, t0.Add(100*time.Second), "pre_drop_state", obj{"entity_id": user, "tick": 1, "x": 1, "y": 1, "hp": 1}, true)
		ev, lg := controlRun(mid.lines, nil)
		j := judge(t, "u0", []string{ev}, lg, nil)
		expectVerdict(t, j, VerdictFail)
		expectInt(t, "drops attempted", j.DropsAttempted, 1)
		expectInt(t, "samples built", j.SamplesBuilt, 0)
	})
	t.Run("lines of a user with no wall clock cannot be windowed", func(t *testing.T) {
		ev, lg := controlRun(nil, nil)
		var kept []string
		for _, l := range strings.Split(strings.TrimSpace(ev), "\n") {
			var m map[string]any
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Fatal(err)
			}
			delete(m, "unix_ms")
			b, _ := json.Marshal(m)
			kept = append(kept, string(b))
		}
		j := judge(t, "u0", []string{strings.Join(kept, "\n")}, lg, nil)
		expectVerdict(t, j, VerdictInconclusive)
		expectInt(t, "unwindowed lines", j.UnwindowedLines, 1)
	})
}

// ---------------------------------------------------------------- options

func TestJudgeInputs(t *testing.T) {
	log, _ := load.ParseHoldStateLog(strings.NewReader(""))
	ev, _ := abruptRun(1, nil)
	files := parseAll(t, []string{ev})
	if _, err := Judge(files, log, DefaultOptions("u9")); err == nil {
		t.Error("an unknown cell must be an error")
	}
	if _, err := Judge(nil, log, DefaultOptions("u1")); err == nil {
		t.Error("no events files must be an error")
	}
	if _, err := Judge(files, nil, DefaultOptions("u1")); err == nil {
		t.Error("no log must be an error")
	}
	bad := []func(*Options){
		func(o *Options) { o.BaseHz = 0 },
		func(o *Options) { o.MinClean = -1 },
		func(o *Options) { o.MaxUnevaluableShare = 1.5 },
		func(o *Options) { o.PreDropTolerance = -1 },
	}
	for i, mut := range bad {
		o := DefaultOptions("u1")
		mut(&o)
		if _, err := Judge(files, log, o); err == nil {
			t.Errorf("bad option %d accepted", i)
		}
	}
	for _, cell := range []string{"u0", "u1", "u2", "u3", "cal"} {
		if _, ok := SpecFor(cell); !ok {
			t.Errorf("cell %s", cell)
		}
	}
	j, err := Judge(files, log, Options{Cell: "u1", RunID: "g5u-u1-x", BaseHz: 60, MinClean: 1, MaxUnevaluableShare: 0.1, PreDropTolerance: 3})
	if err != nil {
		t.Fatal(err)
	}
	if j.RunID != "g5u-u1-x" {
		t.Errorf("run id %q", j.RunID)
	}
}

// ParseEvents reads the cause and reason of a session_closed and the outcome of a finish,
// and the error kind is known; a field of another JSON type is ignored, not a bad line.
func TestParseEventsCloseFields(t *testing.T) {
	f, err := ParseEvents(strings.NewReader(
		`{"t":1,"event":"session_closed","user_id":"a","cause":"Kicked","reason":"kick"}`+"\n"+
			`{"t":2,"event":"session_closed","user_id":"a","cause":3,"reason":{"x":1}}`+"\n"+
			`{"t":3,"event":"error","user_id":"a","message":"boom"}`+"\n"+
			`{"t":4,"event":"finish","user_id":"a","outcome":"error"}`+"\n"), "p")
	if err != nil {
		t.Fatal(err)
	}
	if f.NonJSON != 0 || len(f.Events) != 4 || len(f.Unknown) != 0 {
		t.Fatalf("file %+v", f)
	}
	if e := f.Events[0]; e.Cause != "Kicked" || e.Reason != "kick" {
		t.Errorf("event %+v", e)
	}
	if e := f.Events[1]; e.Cause != "" || e.Reason != "" {
		t.Errorf("event %+v", e)
	}
	if f.Events[2].Kind != "error" || f.Events[3].Outcome != "error" {
		t.Errorf("events %+v %+v", f.Events[2], f.Events[3])
	}
}
