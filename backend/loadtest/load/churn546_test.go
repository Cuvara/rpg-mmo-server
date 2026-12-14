package load

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/messages"
)

// Tests for the #546 churn gate fixes in the harness: (a) the quiesce before a
// drop and the per-sample records churnjudge judges (churnjudge_test.go judges
// them), (b) return to baseline without enemies, (c) the per-session received
// ratio.

// ---------------------------------------------------------------- (a) quiesce

func TestQuiesceStep(t *testing.T) {
	const me = "lt-q-00000"
	at := func(x, y float32) entityObs { return mkObs(me, x, y, 100) }
	type step struct {
		obs     entityObs
		ack     uint64
		wantRec bool
	}
	tests := []struct {
		name  string
		from  uint64
		steps []step
		// wantAt is the index of the step that yields the record, -1 for none.
		wantAt int
	}{
		{"no still input sent yet: nothing counts", 0, []step{
			{at(1, 1), 50, false}, {at(1, 1), 51, false},
		}, -1},
		{"at rest but not acknowledged yet", 10, []step{
			{at(1, 1), 8, false}, {at(1, 1), 9, false},
		}, -1},
		{"acknowledged but still coasting, then at rest", 10, []step{
			{at(1, 1), 9, false},  // not acked: ignored
			{at(2, 1), 10, false}, // first acked: becomes prev
			{at(2.3, 1), 11, false},
			{at(2.3, 1), 12, true},
		}, 3},
		{"one acked observation is not enough", 10, []step{
			{at(5, 5), 10, false},
		}, -1},
		{"movement within float32 rounding counts as rest", 10, []step{
			{at(5, 5), 10, false}, {at(5.005, 5), 11, true},
		}, 1},
		{"absent entity does not reset prev", 10, []step{
			{at(5, 5), 10, false}, {entityObs{}, 11, false}, {at(5, 5), 12, true},
		}, 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var prev entityObs
			got := -1
			for i, s := range tc.steps {
				var rec bool
				prev, rec = quiesceStep(prev, s.obs, tc.from, s.ack)
				if rec != s.wantRec {
					t.Fatalf("step %d: record = %v, want %v", i, rec, s.wantRec)
				}
				if rec && got < 0 {
					got = i
				}
			}
			if got != tc.wantAt {
				t.Errorf("record at step %d, want %d", got, tc.wantAt)
			}
		})
	}
}

// TestChurnTrackerQuiesceRecord drives the tracker with snapshots carrying AckTick
// the way the reader does, and checks the record it delivers.
func TestChurnTrackerQuiesceRecord(t *testing.T) {
	const me = "lt-q-00001"
	tr := newChurnTracker(me)
	state := messages.NewSnapshotState()
	apply := func(s messages.SnapshotMessage) {
		t.Helper()
		if err := state.Apply(s); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		tr.observe(state, s.Full, s.Tick, s.AckTick, time.Now())
	}
	snap := func(tick, ack uint64, full bool, x float32, hp int) messages.SnapshotMessage {
		return messages.SnapshotMessage{Tick: tick, AckTick: ack, Full: full, Entities: []messages.EntitySnapshot{mkEnt(me, x, 4, hp)}}
	}
	noRecord := func() {
		t.Helper()
		select {
		case r := <-tr.recorded:
			t.Fatalf("unexpected record %+v", r)
		default:
		}
	}

	apply(snap(1, 20, true, 1, 100))
	noRecord() // not quiescing

	tr.startQuiesce()
	if !tr.isQuiescing() {
		t.Fatal("startQuiesce did not start")
	}
	apply(snap(2, 21, false, 2, 100))
	apply(snap(3, 22, false, 2, 100))
	noRecord() // no still input has been sent: nothing is acknowledged yet

	tr.noteQuiesceInput(23)
	tr.noteQuiesceInput(24) // only the first counts
	apply(snap(4, 22, false, 2.2, 100))
	apply(snap(5, 23, false, 2.4, 95)) // acknowledged, still coasting
	noRecord()
	apply(snap(6, 24, false, 2.4, 95)) // acknowledged and at rest
	select {
	case r := <-tr.recorded:
		if r.X != 2.4 || r.HP != 95 || r.Tick != 6 || r.ID != me {
			t.Fatalf("record = %+v", r)
		}
	default:
		t.Fatal("no record after two acknowledged snapshots at rest")
	}
	apply(snap(7, 25, false, 2.4, 95))
	noRecord() // delivered once per quiesce

	tr.stopQuiesce()
	if tr.isQuiescing() {
		t.Error("stopQuiesce left the tracker quiescing")
	}
	// A new quiesce starts from scratch: the old ack threshold and prev are gone.
	tr.startQuiesce()
	apply(snap(8, 25, false, 2.4, 95))
	noRecord()
}

func TestChangedSince(t *testing.T) {
	rec := mkObs("a", 1, 1, 100)
	tests := []struct {
		name  string
		later entityObs
		want  bool
	}{
		{"same", mkObs("a", 1, 1, 100), false},
		{"rounding", mkObs("a", 1.005, 1, 100), false},
		{"hp", mkObs("a", 1, 1, 90), true},
		{"moved", mkObs("a", 1.5, 1, 100), true},
		{"nothing seen", entityObs{}, false},
	}
	for _, tc := range tests {
		if got := changedSince(rec, tc.later); got != tc.want {
			t.Errorf("%s: changedSince = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// ---------------------------------------------------------------- (a) samples

// TestChurnTrackerResultCarriesTheKeyframeTick: the first keyframe after a rejoin
// reports its tick even when it does not carry the bot's entity, because
// churnjudge bounds the hold_state line by it.
func TestChurnTrackerResultCarriesTheKeyframeTick(t *testing.T) {
	const me = "lt-k-00000"
	tr := newChurnTracker(me)
	state := messages.NewSnapshotState()
	tr.arm(mkObs(me, 1, 1, 100))
	if err := state.Apply(keyframeSnap(41, mkEnt("someone-else", 1, 1, 100))); err != nil {
		t.Fatal(err)
	}
	tr.observe(state, true, 41, 0, time.Now())
	r := <-tr.result
	if r.After.OK || r.Tick != 41 {
		t.Fatalf("result = %+v", r)
	}
	tr.arm(mkObs(me, 1, 1, 100))
	if err := state.Apply(keyframeSnap(45, mkEnt(me, 2, 3, 90))); err != nil {
		t.Fatal(err)
	}
	tr.observe(state, true, 45, 0, time.Now())
	if r = <-tr.result; !r.After.OK || r.Tick != 45 || r.After.Tick != 45 {
		t.Fatalf("result = %+v", r)
	}
}

func TestSampleRecord(t *testing.T) {
	loc := time.FixedZone("UTC+7", 7*3600)
	drop := time.Date(2026, 12, 14, 12, 0, 0, 123456789, loc)
	attempt, joinOK := drop.Add(5*time.Second), drop.Add(5*time.Second+80*time.Millisecond)
	rec := mkObs("lt-r-00003", 10.5, 20.25, 87)
	rec.Tick = 4021
	s := churnSample{Record: rec, SelfDamaged: true, QuiesceTimedOut: true}

	after := mkObs("lt-r-00003", 10.5, 20.25, 87)
	got := sampleRecord("lt-r-00003", ChurnAbrupt, s, drop, attempt, joinOK, rejoinCheck{After: after, Tick: 4121})
	want := ChurnSample{
		UserID: "lt-r-00003", EntityID: "lt-r-00003", Mode: ChurnAbrupt,
		DropUTC: drop.UTC(), RejoinAttemptUTC: attempt.UTC(), JoinOKUTC: joinOK.UTC(),
		Record:         SampleState{Tick: 4021, X: 10.5, Y: 20.25, HP: 87},
		QuiesceTimeout: true, SelfDamaged: true,
		After: SampleAfter{OK: true, ID: "lt-r-00003", Tick: 4121, X: 10.5, Y: 20.25, HP: 87},
	}
	if got != want {
		t.Fatalf("sampleRecord =\n%+v\nwant\n%+v", got, want)
	}
	if got.DropUTC.Location() != time.UTC {
		t.Errorf("drop time not in UTC: %v", got.DropUTC)
	}

	// An absent entity keeps the keyframe tick and nothing else.
	absent := sampleRecord("lt-r-00003", ChurnGraceful, s, drop, attempt, joinOK, rejoinCheck{Tick: 4125})
	if absent.After != (SampleAfter{Tick: 4125}) || absent.Mode != ChurnGraceful {
		t.Errorf("absent after = %+v", absent.After)
	}

	// JSON: times as RFC 3339 with nanoseconds in UTC, float32 coordinates that
	// read back to the same float32.
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"drop_utc":"2026-12-14T05:00:00.123456789Z"`, `"user_id":"lt-r-00003"`,
		`"entity_id":"lt-r-00003"`, `"record":{"tick":4021,"x":10.5,"y":20.25,"hp":87}`, `"quiesce_timeout":true`,
		`"self_damaged":true`, `"after":{"ok":true,"id":"lt-r-00003","tick":4121,"x":10.5,"y":20.25,"hp":87}`} {
		if !bytes.Contains(raw, []byte(key)) {
			t.Errorf("sample JSON lacks %s: %s", key, raw)
		}
	}
	var back ChurnSample
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !back.DropUTC.Equal(got.DropUTC) || !back.RejoinAttemptUTC.Equal(got.RejoinAttemptUTC) || !back.JoinOKUTC.Equal(got.JoinOKUTC) {
		t.Fatalf("times did not round trip: %+v", back)
	}
	back.DropUTC, back.RejoinAttemptUTC, back.JoinOKUTC = got.DropUTC, got.RejoinAttemptUTC, got.JoinOKUTC
	if back != got {
		t.Fatalf("round trip = %+v, want %+v", back, got)
	}
}

func TestChurnAccountingRecorded(t *testing.T) {
	const tol = 2.0
	a := newChurnAccounting()
	mk := func(user string, hp int, selfDamaged bool) ChurnSample {
		return ChurnSample{UserID: user, EntityID: user, Mode: ChurnAbrupt, SelfDamaged: selfDamaged,
			Record: SampleState{Tick: 10, X: 1, Y: 1, HP: 100}, After: SampleAfter{OK: true, ID: user, Tick: 90, X: 1, Y: 1, HP: hp}}
	}
	rec := mkObs("a", 1, 1, 100)
	a.recorded(mk("a", 100, false), CompareContinuity(rec, mkObs("a", 1, 1, 100), tol), 6*time.Second)
	// A hit before the hold: the rejoin differs from the record. Informational only.
	a.recorded(mk("b", 70, true), CompareContinuity(mkObs("b", 1, 1, 100), mkObs("b", 1, 1, 70), tol), 6*time.Second)
	a.quiesceTimedOut()

	st := a.snapshot()
	v := st.VsRecord
	if v.Checked != 2 || v.Pass != 1 || v.HPFail != 1 || v.HPPass != 1 || v.EntityPass != 2 || v.PositionPass != 2 {
		t.Fatalf("vs_record = %+v", v)
	}
	if len(st.Samples) != 2 || st.Samples[0].UserID != "a" || st.Samples[1].UserID != "b" {
		t.Fatalf("samples = %+v", st.Samples)
	}
	if st.SelfDamaged != 1 || st.QuiesceTimeout != 1 || st.FirstSnapshotLatency.Count != 2 {
		t.Errorf("self_damaged %d quiesce_timeout %d first latencies %d", st.SelfDamaged, st.QuiesceTimeout, st.FirstSnapshotLatency.Count)
	}
	if len(v.SampleMismatches) != 1 || !strings.Contains(v.SampleMismatches[0], "b: hp_changed") {
		t.Errorf("mismatch details = %q", v.SampleMismatches)
	}
	// A mismatch with the record is never a failure: it does not decide anything.
	if len(st.Failures) != 0 {
		t.Errorf("a vs_record mismatch was counted as a failure: %v", st.Failures)
	}
	// The snapshot is a copy.
	a.recorded(mk("c", 100, false), Continuity{EntityOK: true, PositionOK: true, HPOK: true}, time.Second)
	if len(st.Samples) != 2 {
		t.Error("snapshot shares its samples with the live tally")
	}
}

// passingStats marks st as passing the in-process verdict, so a test sees only
// its own cause.
func passingStats(st *ChurnStats, drops int) {
	st.Drops, st.RejoinsAttempted, st.RejoinsSucceeded = drops, drops, drops
	st.ScrapeOK, st.StatusOK, st.Settled = true, true, true
	st.ReceivedRatio, st.ReceivedRatioPerSession = 0.999, true
}

// TestChurnVerdictDoesNotDecideContinuity: a run whose every rejoin differs from
// the bot's own record still passes the in-process verdict (the record is not the
// hold-start state); what that verdict does decide still fails it.
func TestChurnVerdictDoesNotDecideContinuity(t *testing.T) {
	st := ChurnStats{VsRecord: ContinuityVsRecord{Checked: 5, Pass: 0, HPFail: 5}, SelfDamaged: 3, QuiesceTimeout: 1}
	passingStats(&st, 5)
	if pass, reason := churnVerdict(&st); !pass {
		t.Fatalf("vs_record mismatches decided the verdict: %s", reason)
	}
	tests := []struct {
		name string
		mut  func(*ChurnStats)
		want string
	}{
		{"per-session ratio not applied", func(s *ChurnStats) {
			s.ReceivedRatioPerSession, s.ReceivedRatioNote = false, "3 snapshot gap(s) were not a whole number of world ticks"
		}, "unproven in churn mode: the per-session ratio was not applied (3 snapshot gap(s)"},
		{"per-session ratio below 95%", func(s *ChurnStats) { s.ReceivedRatio = 0.9 }, "per-session snapshots_received_ratio 90.00% below 95%"},
		{"exactly 95% passes", func(s *ChurnStats) { s.ReceivedRatio = 0.95 }, ""},
		{"a rejoin failed", func(s *ChurnStats) {
			s.RejoinsSucceeded = 4
			s.Failures = map[string]int{churnFailJoin: 1}
		}, "4/5 rejoins"},
		{"no keyframe", func(s *ChurnStats) { s.Failures = map[string]int{churnFailNoKeyframe: 1} }, "no_keyframe=1"},
		{"no baseline", func(s *ChurnStats) { s.NoBaseline = 1 }, "no baseline"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := st
			tc.mut(&s)
			pass, reason := churnVerdict(&s)
			if pass != (tc.want == "") || !strings.Contains(reason, tc.want) {
				t.Fatalf("pass %v reason %q, want %q", pass, reason, tc.want)
			}
		})
	}
}

func TestFinalizeChurnRatioAndContinuityLabel(t *testing.T) {
	cfg := churnBaseConfig()
	start := churnServerView{}.withStatus(statusCounts{Entities: 6, EnemiesAlive: 6}, nil)
	base := ChurnStats{Drops: 2, RejoinsAttempted: 2, RejoinsSucceeded: 2}
	tests := []struct {
		name     string
		sess     *SessionSnapshotStats
		ratio    float64
		wantPass bool
		wantNote string
	}{
		{"applied", &SessionSnapshotStats{Applied: true, Ratio: 0.998}, 0.998, true, ""},
		{"not applied", &SessionSnapshotStats{NotAppliedReason: "no session received two or more snapshots"}, 0.97, false,
			"no session received two or more snapshots"},
		{"no accounting", nil, 0.97, false, "no per-session snapshot accounting"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st := base
			finalizeChurn(&st, cfg, 2, true, start, start, true, time.Second, true, tc.sess, tc.ratio)
			if st.Pass != tc.wantPass || st.ReceivedRatioNote != tc.wantNote || st.ReceivedRatio != tc.ratio {
				t.Fatalf("pass %v note %q ratio %v (reason %q)", st.Pass, st.ReceivedRatioNote, st.ReceivedRatio, st.Reason)
			}
			if st.Continuity != continuityPendingChurnjudge || st.VsRecord.Note != vsRecordNote {
				t.Errorf("continuity %q note %q", st.Continuity, st.VsRecord.Note)
			}
		})
	}
}

// TestChurnQuiesceTimeoutLifecycleNeverPasses walks one drop whose quiesce timed
// out through the same steps churnCycle and runChurn take (sample opened before
// the drop, first keyframe recorded) and has churnjudge judge it against a
// hold_state line equal to both the record and the rejoin. It must end
// unevaluable and fail the judgement, never as a pass.
func TestChurnQuiesceTimeoutLifecycleNeverPasses(t *testing.T) {
	cfg := churnBaseConfig()
	cfg.ChurnMode = ChurnAbrupt
	c := newChurnShared(cfg, ServerRates{CriticalHz: 60, WorldHz: 15})
	const me = "lt-qt-00000"
	p := &player{churn: c, userID: me, tracker: newChurnTracker(me)}

	// The tracker saw the entity, but the quiesce never got an acknowledged rest:
	// runChurn falls back to the last observation and flags the timeout.
	st0 := messages.NewSnapshotState()
	if err := st0.Apply(keyframeSnap(401, mkEnt(me, 4, 4, 100))); err != nil {
		t.Fatal(err)
	}
	p.tracker.observe(st0, true, 401, 5, time.Now())
	last, _ := p.tracker.lastObs()

	sample := p.beginChurnSample(last, true)
	drop := time.Now()
	attempt, joinOK := drop.Add(5*time.Second), drop.Add(5100*time.Millisecond)
	chk := rejoinCheck{After: last, Tick: 501, At: joinOK.Add(70 * time.Millisecond)}
	rec := sampleRecord(me, ChurnAbrupt, sample, drop, attempt, joinOK, chk)
	c.acct.recorded(rec, CompareContinuity(sample.Record, chk.After, c.tolerance(last.Speed)), chk.At.Sub(drop))
	st := c.acct.snapshot()
	if st.QuiesceTimeout != 1 || len(st.Samples) != 1 || !st.Samples[0].QuiesceTimeout || st.VsRecord.Pass != 1 {
		t.Fatalf("stats = %+v", st)
	}
	passingStats(&st, 1)
	st.Pass = true

	line := HoldStateLine{LineNo: 7, TS: drop.Add(3 * time.Second).UTC(), UserID: me, Kind: holdKindHold, Tick: 450,
		Resolved: true, X: 4, Y: 4, HP: 100}
	j, err := JudgeChurn(&Result{RunID: "qt", Churn: &st}, &HoldStateLog{Lines: []HoldStateLine{line}})
	if err != nil {
		t.Fatal(err)
	}
	if j.Pass || j.Unevaluable != 1 || j.UnevaluableReasons[unevalQuiesceTimeout] != 1 || j.CleanPass != 0 || j.Evaluated != 0 {
		t.Fatalf("a timed-out quiesce was judged: %+v", j)
	}
	if !strings.Contains(j.Reason, "quiesce_timeout=1") {
		t.Errorf("reason = %q", j.Reason)
	}
}

func TestChurnReportPrintsPendingAndVsRecord(t *testing.T) {
	c := ChurnStats{Mode: ChurnAbrupt, Drops: 3, RejoinsAttempted: 3, RejoinsSucceeded: 3,
		Continuity: continuityPendingChurnjudge, QuiesceTimeout: 1, SelfDamaged: 2,
		VsRecord: ContinuityVsRecord{Checked: 3, Pass: 2, EntityPass: 3, PositionPass: 3, HPPass: 2, HPFail: 1,
			SampleMismatches: []string{"lt-1: hp_changed: x"}},
		Samples:  make([]ChurnSample, 3),
		StatusOK: true, StatusEntitiesStart: 6, StatusEntitiesEnd: 240, EnemiesAliveStart: 6, EnemiesAliveEnd: 240,
		Settled: true, ScrapeOK: true, Pass: true, ReceivedRatio: 0.999, ReceivedRatioPerSession: true}
	rem := 412.0
	res := &Result{RunID: "x", Churn: &c, Client: ClientStats{SnapshotsReceivedRatio: 0.999, SnapshotsReceivedRatioRaw: 0.94,
		SessionSnapshots: &SessionSnapshotStats{Applied: true, TicksPerSnapshot: 4, Sessions: 225, SessionsExcluded: 1,
			SnapshotsExcluded: 1, Received: 8991, Expected: 9000, Ratio: 0.999, MinSessionRatio: 0.98, ServerRemainder: &rem}}}
	var out bytes.Buffer
	WriteChurnReport(&out, []*Result{res})
	text := out.String()
	for _, want := range []string{
		"continuity: pending hold-state judgement (churnjudge)   samples 3   quiesce_timeout 1   self_damaged 2",
		"vs_record (informational, not the G5 verdict): 2/3 match", "hp 2/3",
		"verdict 99.90%   raw 94.00%   per session 99.90% (8991/9000 over 225 sessions, 1 excluded with 1 snapshots)",
		"snapshots_server_remainder 412", "per-session ratio: applied (4 base ticks per snapshot, worst session 98.00%",
		"non-enemy entities 0 -> 0 (entities 6 -> 240, enemies alive 6 -> 240)",
		"vs_record mismatch (informational): lt-1: hp_changed: x",
		"CHURN PASS (in process: rejoins, received ratio, return to baseline; continuity: pending hold-state judgement (churnjudge))",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
		}
	}
	res.Client.SessionSnapshots = &SessionSnapshotStats{NotAppliedReason: "no session received two or more snapshots inside the measurement window"}
	out.Reset()
	WriteChurnReport(&out, []*Result{res})
	for _, want := range []string{"snapshots_server_remainder unknown (server not scraped)",
		"per-session ratio: not applied (no session received two or more snapshots"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, out.String())
		}
	}
}

// ---------------------------------------------------------------- (b) /status

func TestFetchStatusCounts(t *testing.T) {
	tests := []struct {
		name    string
		code    int
		body    string
		want    statusCounts
		wantErr string
	}{
		{"all three", 200, `{"entities":246,"enemies_alive":240,"players_online":5,"sim_world_hz":15}`,
			statusCounts{Entities: 246, EnemiesAlive: 240, PlayersOnline: 5}, ""},
		{"zeros are values", 200, `{"entities":0,"enemies_alive":0,"players_online":0}`, statusCounts{}, ""},
		{"missing enemies_alive", 200, `{"entities":6,"players_online":0}`, statusCounts{}, "lacks"},
		{"http error", 503, `{}`, statusCounts{}, "HTTP 503"},
		{"garbage", 200, `not json`, statusCounts{}, "unparseable"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/status" {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			got, err := fetchStatusCounts(context.Background(), srv.Client(), srv.URL+"/metrics")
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
	if _, err := fetchStatusCounts(context.Background(), http.DefaultClient, ""); err == nil {
		t.Error("no metrics URL must be an error")
	}
}

// ---------------------------------------------------------------- (c) per-session ratio

// recordedSnapshotTicks is the Tick of the first consecutive snapshots one bot
// received from a real game server: this branch's GameServer build (4c3e66fa,
// Debug) run locally on 2026-12-14 with its defaults (SIM_CRITICAL_HZ 60 /
// SIM_WORLD_HZ 15, enemies on, sealed), one presigned -join direct bot speaking
// proto. The snapshot tick is the server's base tick, and the world group (one
// broadcast per world tick) runs on base ticks with (tick - 1) % 4 == 0:
// consecutive snapshots are exactly 4 base ticks apart. 30 were captured, all on
// that cadence; the first 12 are kept here.
var recordedSnapshotTicks = []uint64{
	1181, 1185, 1189, 1193, 1197, 1201, 1205, 1209, 1213, 1217, 1221, 1225,
}

func TestRecordedSnapshotTicksAreOneWorldTickApart(t *testing.T) {
	tps := ServerRates{CriticalHz: 60, WorldHz: 15}.ticksPerSnapshot()
	if tps != 4 {
		t.Fatalf("ticksPerSnapshot = %d, want 4", tps)
	}
	var s sessionSnapshots
	for _, tick := range recordedSnapshotTicks {
		if (tick-1)%tps != 0 {
			t.Errorf("tick %d is not on the world cadence (tick - 1) %% %d == 0", tick, tps)
		}
		s.add(tick, tps)
	}
	if s.OffCadence != 0 || s.NonIncreasing != 0 || s.Received != len(recordedSnapshotTicks) ||
		s.expected(tps) != len(recordedSnapshotTicks) {
		t.Fatalf("session = %+v expected %d", s, s.expected(tps))
	}
}

func TestServerRatesTicksPerSnapshot(t *testing.T) {
	tests := []struct {
		crit, world float64
		want        uint64
	}{
		{60, 15, 4}, {15, 15, 1}, {30, 15, 2}, {60, 14, 0}, {0, 15, 0}, {60, 0, 0}, {15, 60, 0},
	}
	for _, tc := range tests {
		if got := (ServerRates{CriticalHz: tc.crit, WorldHz: tc.world}).ticksPerSnapshot(); got != tc.want {
			t.Errorf("%v/%v: %d, want %d", tc.crit, tc.world, got, tc.want)
		}
	}
}

func TestSessionSnapshotsAdd(t *testing.T) {
	tests := []struct {
		name                string
		ticks               []uint64
		wantReceived        int
		wantExpected        int
		wantOff, wantNonInc int
	}{
		{"no loss", []uint64{1, 5, 9, 13}, 4, 4, 0, 0},
		// 17 and 21 never arrived (coalesced or dropped by the server): a gap of
		// three world ticks is two lost snapshots.
		{"a gap counts as loss", []uint64{1, 5, 9, 13, 25, 29}, 6, 8, 0, 0},
		{"a duplicate tick is not received twice", []uint64{1, 5, 5, 9}, 3, 3, 0, 1},
		{"a tick going backwards is not received", []uint64{1, 5, 9, 3, 13}, 4, 4, 0, 1},
		{"an off-cadence gap is counted", []uint64{1, 5, 8, 12}, 4, 3, 1, 0},
		{"one snapshot", []uint64{41}, 1, 1, 0, 0},
		{"none", nil, 0, 0, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var s sessionSnapshots
			for _, tick := range tc.ticks {
				s.add(tick, 4)
			}
			if s.Received != tc.wantReceived || s.expected(4) != tc.wantExpected ||
				s.OffCadence != tc.wantOff || s.NonIncreasing != tc.wantNonInc {
				t.Fatalf("session = %+v expected %d", s, s.expected(4))
			}
		})
	}
}

// hookReader runs fn once when the reader before it in an io.MultiReader is
// exhausted, i.e. after the reader goroutine has decoded and handled every frame
// before it.
type hookReader struct{ fn func() }

func (h *hookReader) Read([]byte) (int, error) {
	if h.fn != nil {
		h.fn()
		h.fn = nil
	}
	return 0, io.EOF
}

// TestReadLoopCountsOnlyInWindowSnapshotsPerSession drives the real readLoop over
// a scripted session: snapshots before the measurement window opens, inside it
// (with a gap) and after it closes. Only the in-window ones are counted, and the
// gap is loss.
func TestReadLoopCountsOnlyInWindowSnapshotsPerSession(t *testing.T) {
	enc := messages.EncodingJSON
	snaps := func(ticks ...uint64) []byte {
		var fs []frame
		for i, tick := range ticks {
			fs = append(fs, frame{messages.MsgSnapshot, messages.SnapshotMessage{Tick: tick, Full: i == 0}})
		}
		return frames(t, enc, fs...)
	}
	measuring := &atomic.Bool{}
	conn := &scriptConn{in: bytes.NewReader(nil)}
	in := io.MultiReader(
		bytes.NewReader(snaps(1, 5, 9)), // warmup: not measured
		&hookReader{fn: func() { measuring.Store(true) }},
		bytes.NewReader(snaps(13, 17, 29, 33)), // 21 and 25 lost
		&hookReader{fn: func() { measuring.Store(false) }},
		bytes.NewReader(snaps(37, 41)), // after the window
	)
	p := &player{
		cfg:       Config{Encoding: enc, Timeout: time.Second, Players: 1},
		stats:     newPlayerStats(8),
		measuring: measuring,
		gsConn:    conn,
		gsRead:    bufio.NewReaderSize(in, 64*1024),
		churn:     &churnShared{ticksPerSnapshot: 4},
	}
	err := p.readLoop(context.Background(), make(chan pendingInput))
	if err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("readLoop ended with %v", err)
	}
	if len(p.stats.sessions) != 1 {
		t.Fatalf("sessions = %+v", p.stats.sessions)
	}
	s := p.stats.sessions[0]
	if s.First != 13 || s.Last != 33 || s.Received != 4 || s.expected(4) != 6 || p.stats.Snapshots != 4 {
		t.Fatalf("session = %+v expected %d, snapshots %d", s, s.expected(4), p.stats.Snapshots)
	}

	// Without churn nothing is accounted per session.
	p2 := &player{
		cfg: p.cfg, stats: newPlayerStats(8), measuring: &atomic.Bool{}, gsConn: conn,
		gsRead: bufio.NewReaderSize(bytes.NewReader(snaps(1, 5)), 64*1024),
	}
	p2.measuring.Store(true)
	_ = p2.readLoop(context.Background(), make(chan pendingInput))
	if p2.stats.sessions != nil || p2.stats.Snapshots != 2 {
		t.Errorf("no churn: sessions %+v snapshots %d", p2.stats.sessions, p2.stats.Snapshots)
	}
}

func TestAggregateSessions(t *testing.T) {
	sess := func(first, last uint64, received int) sessionSnapshots {
		return sessionSnapshots{First: first, Last: last, Received: received}
	}
	players := func(ss ...[]sessionSnapshots) []*PlayerStats {
		var out []*PlayerStats
		for _, s := range ss {
			out = append(out, &PlayerStats{sessions: s})
		}
		return out
	}
	tests := []struct {
		name         string
		stats        []*PlayerStats
		tps          uint64
		ratesErr     error
		wantApplied  bool
		wantReason   string
		wantRatio    float64
		wantSessions int
		wantExcluded int
		wantExpected int
	}{
		{name: "two players, one with a dropped and rejoined session",
			// bot 0: one session, 0..400 = 101 expected, all received. bot 1: dropped
			// at tick 200 and rejoined at 300; the snapshots the server enqueued to the
			// dropped session after 200 are in neither session's range.
			stats: players(
				[]sessionSnapshots{sess(0, 400, 101)},
				[]sessionSnapshots{sess(0, 200, 51), sess(300, 400, 24)}),
			tps: 4, wantApplied: true, wantRatio: round4(176.0 / 178.0), wantSessions: 3, wantExpected: 178},
		{name: "sessions with fewer than two snapshots are excluded",
			stats: players([]sessionSnapshots{sess(0, 40, 11), sess(80, 80, 1), {}}),
			tps:   4, wantApplied: true, wantRatio: 1, wantSessions: 1, wantExcluded: 2, wantExpected: 11},
		{name: "assumed rates", stats: players([]sessionSnapshots{sess(0, 40, 11)}), tps: 1,
			ratesErr: errors.New("status 503"), wantReason: "server rates not read from /status (status 503)",
			wantSessions: 1, wantExpected: 41},
		{name: "rates without a whole ratio", stats: players([]sessionSnapshots{sess(0, 40, 11)}), tps: 0,
			wantReason: "not a whole number", wantSessions: 1},
		{name: "no qualifying session", stats: players([]sessionSnapshots{sess(4, 4, 1)}), tps: 4,
			wantReason: "no session received two or more snapshots", wantExcluded: 1},
		{name: "an off-cadence gap refuses the ratio",
			stats: players([]sessionSnapshots{{First: 0, Last: 40, Received: 11, OffCadence: 1}}), tps: 4,
			wantReason: "1 snapshot gap(s) were not a whole number of world ticks", wantSessions: 1, wantExpected: 11},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := aggregateSessions(tc.stats, tc.tps, tc.ratesErr)
			if got.Applied != tc.wantApplied || !strings.Contains(got.NotAppliedReason, tc.wantReason) ||
				got.Ratio != tc.wantRatio || got.Sessions != tc.wantSessions || got.SessionsExcluded != tc.wantExcluded ||
				got.Expected != tc.wantExpected {
				t.Fatalf("aggregate = %+v", got)
			}
			if !got.Applied && got.MinSessionRatio != 0 {
				t.Errorf("min session ratio %v on a ratio that did not apply", got.MinSessionRatio)
			}
		})
	}
}

// TestPerSessionRatioExcludesDroppedSessionSends: 10 live sessions over a 60 s
// window at 15 Hz (900 snapshots each) plus one dropped session the server kept
// sending to for 3 s (45 snapshots the bot never read). The per-session ratio
// leaves the 45 out of the denominator, reports them in the server remainder,
// and still reads a genuinely lossy run as frame loss.
func TestPerSessionRatioExcludesDroppedSessionSends(t *testing.T) {
	const tps = 4
	live := func(received int) []*PlayerStats {
		var out []*PlayerStats
		for range 10 {
			// first tick 1, last tick 1 + 899*4: 900 expected.
			out = append(out, &PlayerStats{sessions: []sessionSnapshots{{First: 1, Last: 1 + 899*tps, Received: received}}})
		}
		return out
	}
	const serverSent = 10*900 + 45
	for _, tc := range []struct {
		name     string
		received int
		wantLoss bool
	}{
		{"no loss on the live sessions", 900, false},
		{"lossy on the live sessions", 800, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := ClientStats{SnapshotsTotal: 10 * tc.received, SessionSnapshots: aggregateSessions(live(tc.received), tps, nil)}
			c.PlayersRequested, c.PlayersJoined = 10, 10
			reconcile(&c, &ServerStats{Scraped: true, SnapshotsSent: serverSent})
			if want := round4(float64(tc.received) / 900); c.SnapshotsReceivedRatio != want {
				t.Fatalf("ratio %v, want %v", c.SnapshotsReceivedRatio, want)
			}
			if raw := round4(float64(10*tc.received) / serverSent); c.SnapshotsReceivedRatioRaw != raw {
				t.Errorf("raw %v, want %v", c.SnapshotsReceivedRatioRaw, raw)
			}
			if r := c.SessionSnapshots.ServerRemainder; r == nil || *r != 45 {
				t.Errorf("server remainder = %v, want 45", r)
			}
			if v := Evaluate(&Result{Client: c}); v.NoFrameLoss == tc.wantLoss {
				t.Errorf("ratio %v: NoFrameLoss = %v", c.SnapshotsReceivedRatio, v.NoFrameLoss)
			}
		})
	}
}

func TestReconcilePerSessionOnlyWhenApplied(t *testing.T) {
	// Without churn: raw and ratio are the same number, as before.
	plain := ClientStats{SnapshotsTotal: 940}
	reconcile(&plain, &ServerStats{Scraped: true, SnapshotsSent: 1000})
	if plain.SnapshotsReceivedRatio != 0.94 || plain.SnapshotsReceivedRatioRaw != 0.94 || plain.SessionSnapshots != nil {
		t.Errorf("no churn: %+v", plain)
	}
	res := &Result{Client: plain}
	res.Client.PlayersRequested, res.Client.PlayersJoined = 1, 1
	if v := Evaluate(res); v.NoFrameLoss {
		t.Error("raw 0.94 without churn must still read as frame loss")
	}
	// With churn but the per-session ratio not applied: the ratio stays raw.
	gated := ClientStats{SnapshotsTotal: 940, SessionSnapshots: &SessionSnapshotStats{Expected: 950,
		NotAppliedReason: "server rates not read from /status"}}
	reconcile(&gated, &ServerStats{Scraped: true, SnapshotsSent: 1000})
	if gated.SnapshotsReceivedRatio != 0.94 || gated.SnapshotsReceivedRatioRaw != 0.94 {
		t.Errorf("not applied: raw %v ratio %v", gated.SnapshotsReceivedRatioRaw, gated.SnapshotsReceivedRatio)
	}
	// Server not scraped: the remainder is unknown, the per-session ratio still applies.
	unscraped := ClientStats{SnapshotsTotal: 940, SessionSnapshots: &SessionSnapshotStats{Applied: true, Ratio: 0.99, Expected: 950}}
	reconcile(&unscraped, &ServerStats{})
	if unscraped.SnapshotsReceivedRatio != 0.99 || unscraped.SnapshotsReceivedRatioRaw != 0 || unscraped.SessionSnapshots.ServerRemainder != nil {
		t.Errorf("unscraped: %+v remainder %v", unscraped, unscraped.SessionSnapshots.ServerRemainder)
	}
}

func TestNoChurnResultSerialisesWithoutChurnFields(t *testing.T) {
	c := ClientStats{SnapshotsTotal: 900}
	reconcile(&c, &ServerStats{Scraped: true, SnapshotsSent: 1000})
	raw, err := json.Marshal(&Result{Schema: ResultSchema, RunID: "plain", Client: c})
	if err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{`"session_snapshots"`, `"churn"`, `snapshots_server_remainder`, `"samples"`} {
		if bytes.Contains(raw, []byte(absent)) {
			t.Errorf("a run without churn serialised %s: %s", absent, raw)
		}
	}
	for _, present := range []string{`"snapshots_received_ratio":0.9`, `"snapshots_received_ratio_raw":0.9`} {
		if !bytes.Contains(raw, []byte(present)) {
			t.Errorf("result lacks %s: %s", present, raw)
		}
	}
}
