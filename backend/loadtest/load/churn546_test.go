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
		{"not applied", &SessionSnapshotStats{NotAppliedReason: "no bot session was live inside the measurement window"}, 0.97, false,
			"no bot session was live inside the measurement window"},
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
		SessionSnapshots: &SessionSnapshotStats{Applied: true, ConfiguredWorldHz: 15, Sessions: 225, SessionsUnderTwoSnapshots: 1,
			LiveSessionSec: 600, Received: 8991, Expected: 9000, Ratio: 0.999, MinSessionRatio: 0.98, ServerRemainder: &rem,
			AchievedWorldHz: 14.85, AchievedOverConfigured: 0.99, AchievedWorldHzSource: achievedFromTickDelta,
			TickSpan: SessionTickSpan{Received: 8991, Expected: 8995, OffCadenceGaps: 0, NonIncreasing: 2}}}}
	var out bytes.Buffer
	WriteChurnReport(&out, []*Result{res})
	text := out.String()
	for _, want := range []string{
		"continuity: pending hold-state judgement (churnjudge)   samples 3   quiesce_timeout 1   self_damaged 2",
		"vs_record (informational, not the G5 verdict): 2/3 match", "hp 2/3",
		"verdict 99.90%   raw 94.00% (validity reads raw)   per session 99.90% (8991/9000 over 225 live sessions, 600.0 session-seconds)",
		"achieved world rate 14.850 Hz (99.00% of the configured 15 Hz; from /status current_tick delta",
		"snapshots_server_remainder 412",
		"per-session ratio: applied (expected = ceil(live seconds x 15 Hz configured), worst session 98.00%, 1 session(s) with fewer than two snapshots included)",
		"tick-span diagnostic (not in the verdict): 8991 received / 8995 between first and last received ticks   off-cadence gaps 0   non-increasing ticks 2",
		"non-enemy entities 0 -> 0 (entities 6 -> 240, enemies alive 6 -> 240)",
		"vs_record mismatch (informational): lt-1: hp_changed: x",
		"CHURN PASS (in process: rejoins, received ratio, return to baseline; continuity: pending hold-state judgement (churnjudge))",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
		}
	}
	res.Client.SessionSnapshots = &SessionSnapshotStats{NotAppliedReason: "no bot session was live inside the measurement window",
		AchievedWorldHzSource: "unknown: window-end /status read failed (x)"}
	out.Reset()
	WriteChurnReport(&out, []*Result{res})
	for _, want := range []string{"snapshots_server_remainder unknown (server not scraped)",
		"achieved world rate unknown: window-end /status read failed (x)",
		"per-session ratio: not applied (no bot session was live inside the measurement window)"} {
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
// that cadence; the first 12 are kept here. It backs the tick-span diagnostic.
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
		s.tickSpanCount(tps) != len(recordedSnapshotTicks) {
		t.Fatalf("session = %+v tick span %d", s, s.tickSpanCount(tps))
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

// TestSessionSnapshotsAdd covers the received count (what the ratio uses) and the
// tick-span diagnostic (what it does not).
func TestSessionSnapshotsAdd(t *testing.T) {
	tests := []struct {
		name                string
		ticks               []uint64
		wantReceived        int
		wantTickSpan        int
		wantOff, wantNonInc int
	}{
		{"no loss", []uint64{1, 5, 9, 13}, 4, 4, 0, 0},
		// 17 and 21 never arrived: the tick span sees two missing frames.
		{"a gap shows in the tick span", []uint64{1, 5, 9, 13, 25, 29}, 6, 8, 0, 0},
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
			if s.Received != tc.wantReceived || s.tickSpanCount(4) != tc.wantTickSpan ||
				s.OffCadence != tc.wantOff || s.NonIncreasing != tc.wantNonInc {
				t.Fatalf("session = %+v tick span %d", s, s.tickSpanCount(4))
			}
		})
	}
}

func TestSessionLiveIn(t *testing.T) {
	t0 := time.Now()
	at := func(sec float64) time.Time { return t0.Add(time.Duration(sec * float64(time.Second))) }
	w := sessionWindow{Start: at(0), End: at(60)}
	tests := []struct {
		name       string
		start, end time.Time
		want       time.Duration
	}{
		{"opened before the window", at(-10), at(30), 30 * time.Second},
		{"inside the window", at(10), at(20), 10 * time.Second},
		{"closed after the window", at(50), at(70), 10 * time.Second},
		{"entirely after the window", at(70), at(80), 0},
		{"entirely before the window", at(-20), at(-5), 0},
		{"never closed: live to the window end", at(40), time.Time{}, 20 * time.Second},
		{"never opened: live from the window start", time.Time{}, at(10), 10 * time.Second},
		{"end before start", at(30), at(20), 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := (sessionSnapshots{Start: tc.start, End: tc.end}).liveIn(w); got != tc.want {
				t.Fatalf("live %v, want %v", got, tc.want)
			}
		})
	}
}

func TestExpectedSnapshots(t *testing.T) {
	tests := []struct {
		live time.Duration
		hz   float64
		want int
	}{
		{60 * time.Second, 15, 900},
		{59990 * time.Millisecond, 15, 900}, // 899.85, rounded up
		{30 * time.Second, 15, 450},
		{50 * time.Millisecond, 15, 1}, // 0.75: a live session can always be sent one
		{time.Millisecond, 15, 1},
		{0, 15, 0},
		{time.Second, 0, 0},
		{-time.Second, 15, 0},
	}
	for _, tc := range tests {
		if got := expectedSnapshots(tc.live, tc.hz); got != tc.want {
			t.Errorf("expectedSnapshots(%v, %v) = %d, want %d", tc.live, tc.hz, got, tc.want)
		}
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
// (with a gap) and after it closes. Only the in-window ones are counted on the
// open session, which the player then closes and files.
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
	opened := time.Now()
	p := &player{
		cfg:       Config{Encoding: enc, Timeout: time.Second, Players: 1},
		stats:     newPlayerStats(8),
		measuring: measuring,
		gsConn:    conn,
		gsRead:    bufio.NewReaderSize(in, 64*1024),
		churn:     &churnShared{ticksPerSnapshot: 4},
		sess:      &sessionSnapshots{Start: opened},
	}
	err := p.readLoop(context.Background(), make(chan pendingInput))
	if err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("readLoop ended with %v", err)
	}
	if p.stats.sessions != nil {
		t.Fatalf("the reader filed the session itself: %+v", p.stats.sessions)
	}
	closed := opened.Add(time.Minute)
	p.closeSession(closed)
	if len(p.stats.sessions) != 1 || p.sess != nil {
		t.Fatalf("sessions = %+v, open %+v", p.stats.sessions, p.sess)
	}
	s := p.stats.sessions[0]
	if s.First != 13 || s.Last != 33 || s.Received != 4 || s.tickSpanCount(4) != 6 || p.stats.Snapshots != 4 ||
		!s.Start.Equal(opened) || !s.End.Equal(closed) {
		t.Fatalf("session = %+v tick span %d, snapshots %d", s, s.tickSpanCount(4), p.stats.Snapshots)
	}

	// Without churn nothing is accounted per session.
	p2 := &player{
		cfg: p.cfg, stats: newPlayerStats(8), measuring: &atomic.Bool{}, gsConn: conn,
		gsRead: bufio.NewReaderSize(bytes.NewReader(snaps(1, 5)), 64*1024),
	}
	p2.measuring.Store(true)
	_ = p2.readLoop(context.Background(), make(chan pendingInput))
	p2.closeSession(time.Now())
	if p2.stats.sessions != nil || p2.stats.Snapshots != 2 {
		t.Errorf("no churn: sessions %+v snapshots %d", p2.stats.sessions, p2.stats.Snapshots)
	}
}

// TestSessionLifecycleOpenDropClose: a session is live from openSession
// (JoinTokenResp OK) to dropSession or the end of the bot, opening a session
// closes any still open, and closing twice files it once.
func TestSessionLifecycleOpenDropClose(t *testing.T) {
	p := &player{cfg: Config{Encoding: messages.EncodingJSON}, stats: newPlayerStats(1), churn: &churnShared{}}
	t0 := time.Now()
	p.openSession(t0)
	p.sess.Received = 5
	p.dropSession(false) // no sockets: only the accounting runs
	if len(p.stats.sessions) != 1 || p.sess != nil {
		t.Fatalf("after drop: sessions %+v open %+v", p.stats.sessions, p.sess)
	}
	if s := p.stats.sessions[0]; !s.Start.Equal(t0) || s.End.Before(t0) || s.Received != 5 {
		t.Fatalf("dropped session = %+v", s)
	}
	t1, t2, t3 := t0.Add(time.Second), t0.Add(2*time.Second), t0.Add(3*time.Second)
	p.openSession(t1)
	p.openSession(t2) // a session still open is closed at the new one's start
	p.closeSession(t3)
	p.closeSession(t3.Add(time.Second)) // nothing open: no-op
	if len(p.stats.sessions) != 3 {
		t.Fatalf("sessions = %+v", p.stats.sessions)
	}
	if s := p.stats.sessions[1]; !s.Start.Equal(t1) || !s.End.Equal(t2) {
		t.Errorf("superseded session = %+v", s)
	}
	if s := p.stats.sessions[2]; !s.Start.Equal(t2) || !s.End.Equal(t3) {
		t.Errorf("last session = %+v", s)
	}
}

func TestAggregateSessions(t *testing.T) {
	t0 := time.Now()
	at := func(sec float64) time.Time { return t0.Add(time.Duration(sec * float64(time.Second))) }
	w := sessionWindow{Start: at(0), End: at(60)}
	rates := ServerRates{CriticalHz: 60, WorldHz: 15}
	sess := func(start, end float64, received int) sessionSnapshots {
		return sessionSnapshots{Start: at(start), End: at(end), Received: received}
	}
	players := func(ss ...[]sessionSnapshots) []*PlayerStats {
		var out []*PlayerStats
		for _, s := range ss {
			out = append(out, &PlayerStats{sessions: s})
		}
		return out
	}
	// boundary: a full-window session whose first 10 and last 10 frames were lost.
	// Its received ticks are evenly spaced, so the tick-span diagnostic reads it
	// as complete (880/880); the ratio does not.
	boundary := sessionSnapshots{Start: at(-30), End: at(90), Received: 880, First: 41, Last: 41 + 879*4}
	tests := []struct {
		name         string
		stats        []*PlayerStats
		rates        ServerRates
		ratesErr     error
		window       sessionWindow
		wantApplied  bool
		wantReason   string
		wantRatio    float64
		wantSessions int
		wantUnderTwo int
		wantExpected int
		wantReceived int
	}{
		{name: "complete sessions, one bot dropped and rejoined",
			// bot 0 live the whole window; bot 1 dropped at 30 s and rejoined at 35 s.
			stats: players(
				[]sessionSnapshots{sess(-30, 90, 900)},
				[]sessionSnapshots{sess(-30, 30, 450), sess(35, 90, 375)}),
			rates: rates, window: w, wantApplied: true, wantRatio: 1, wantSessions: 3,
			wantExpected: 1725, wantReceived: 1725},
		{name: "a whole lost session lowers the ratio",
			// bot 1 rejoined at 30 s and received nothing: 450 expected, 0 received.
			stats: players(
				[]sessionSnapshots{sess(-30, 90, 900)},
				[]sessionSnapshots{sess(30, 90, 0)}),
			rates: rates, window: w, wantApplied: true, wantRatio: round4(900.0 / 1350.0), wantSessions: 2,
			wantUnderTwo: 1, wantExpected: 1350, wantReceived: 900},
		{name: "boundary loss lowers the ratio",
			stats: players([]sessionSnapshots{boundary}),
			rates: rates, window: w, wantApplied: true, wantRatio: round4(880.0 / 900.0), wantSessions: 1,
			wantExpected: 900, wantReceived: 880},
		{name: "a one-frame session counts with its full expected",
			stats: players([]sessionSnapshots{sess(-30, 90, 900), sess(55, 90, 1)}),
			rates: rates, window: w, wantApplied: true, wantRatio: round4(901.0 / 975.0), wantSessions: 2,
			wantUnderTwo: 1, wantExpected: 975, wantReceived: 901},
		{name: "a session after the window is not in it",
			stats: players([]sessionSnapshots{sess(-30, 61, 900), sess(62, 70, 0)}),
			rates: rates, window: w, wantApplied: true, wantRatio: 1, wantSessions: 1,
			wantExpected: 900, wantReceived: 900},
		{name: "an off-cadence gap is diagnostic only",
			stats: players([]sessionSnapshots{{Start: at(0), End: at(60), Received: 900, OffCadence: 1}}),
			rates: rates, window: w, wantApplied: true, wantRatio: 1, wantSessions: 1,
			wantExpected: 900, wantReceived: 900},
		{name: "assumed rates", stats: players([]sessionSnapshots{sess(0, 60, 900)}),
			rates: AssumedRates("(x)"), ratesErr: errors.New("status 503"), window: w,
			wantReason: "server rates not read from /status (status 503)", wantSessions: 1, wantReceived: 900},
		{name: "no world rate", stats: players([]sessionSnapshots{sess(0, 60, 900)}),
			rates: ServerRates{CriticalHz: 60}, window: w,
			wantReason: "no sim_world_hz", wantSessions: 1, wantReceived: 900},
		{name: "empty window", stats: players([]sessionSnapshots{sess(0, 60, 900)}),
			rates: rates, window: sessionWindow{Start: at(0), End: at(0)}, wantReason: "window is empty"},
		{name: "no live session", stats: players(nil, []sessionSnapshots{sess(70, 80, 0)}),
			rates: rates, window: w, wantReason: "no bot session was live"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := aggregateSessions(tc.stats, tc.rates, tc.ratesErr, tc.window)
			if got.Applied != tc.wantApplied || !strings.Contains(got.NotAppliedReason, tc.wantReason) ||
				got.Ratio != tc.wantRatio || got.Sessions != tc.wantSessions ||
				got.SessionsUnderTwoSnapshots != tc.wantUnderTwo || got.Expected != tc.wantExpected ||
				got.Received != tc.wantReceived {
				t.Fatalf("aggregate = %+v", got)
			}
			if !got.Applied && got.MinSessionRatio != 0 {
				t.Errorf("min session ratio %v on a ratio that did not apply", got.MinSessionRatio)
			}
			if got.ExpectedBasis != expectedBasis || got.TickSpan.Note != tickSpanNote {
				t.Errorf("labels: basis %q tick span note %q", got.ExpectedBasis, got.TickSpan.Note)
			}
		})
	}

	// The tick-span diagnostic reads the boundary-loss session as complete; the
	// ratio does not. It is reported, never used.
	got := aggregateSessions(players([]sessionSnapshots{boundary}), rates, nil, w)
	if got.TickSpan.Received != 880 || got.TickSpan.Expected != 880 || got.TickSpan.TicksPerSnapshot != 4 ||
		got.Ratio != round4(880.0/900.0) || got.MinSessionRatio != got.Ratio {
		t.Errorf("boundary loss: %+v", got)
	}
	if got.WindowSec != 60 || got.LiveSessionSec != 60 || got.ConfiguredWorldHz != 15 {
		t.Errorf("window %v live %v hz %v", got.WindowSec, got.LiveSessionSec, got.ConfiguredWorldHz)
	}
}

// TestPerSessionRatioExcludesDroppedSessionSends: ten bots live over a 60 s
// window at 15 Hz; bot 9 drops at 30 s and rejoins at 35 s, and the server keeps
// sending to the dropped session for 3 s (45 snapshots nobody reads). The
// per-session ratio leaves the 45 out of the denominator, reports them in the
// server remainder, and still reads a genuinely lossy run as frame loss.
func TestPerSessionRatioExcludesDroppedSessionSends(t *testing.T) {
	t0 := time.Now()
	at := func(sec float64) time.Time { return t0.Add(time.Duration(sec * float64(time.Second))) }
	w := sessionWindow{Start: at(0), End: at(60)}
	fleet := func(frac float64) []*PlayerStats {
		recv := func(n int) int { return int(float64(n) * frac) }
		var out []*PlayerStats
		for range 9 {
			out = append(out, &PlayerStats{sessions: []sessionSnapshots{{Start: at(-30), End: at(90), Received: recv(900)}}})
		}
		out = append(out, &PlayerStats{sessions: []sessionSnapshots{
			{Start: at(-30), End: at(30), Received: recv(450)},
			{Start: at(35), End: at(90), Received: recv(375)},
		}})
		return out
	}
	const serverSent = 9*900 + 450 + 45 + 375
	for _, tc := range []struct {
		name     string
		frac     float64
		wantLoss bool
	}{
		{"no loss on the live sessions", 1, false},
		{"lossy on the live sessions", 0.9, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stats := fleet(tc.frac)
			total := 0
			for _, ps := range stats {
				for _, s := range ps.sessions {
					total += s.Received
				}
			}
			c := ClientStats{SnapshotsTotal: total, SessionSnapshots: aggregateSessions(stats, ServerRates{CriticalHz: 60, WorldHz: 15}, nil, w)}
			c.PlayersRequested, c.PlayersJoined = 10, 10
			reconcile(&c, &ServerStats{Scraped: true, SnapshotsSent: serverSent})
			if c.SessionSnapshots.Expected != 8925 {
				t.Fatalf("expected %d, want 8925 (the 45 dropped-session sends must not be in it)", c.SessionSnapshots.Expected)
			}
			if want := round4(float64(total) / 8925); c.SnapshotsReceivedRatio != want {
				t.Fatalf("ratio %v, want %v", c.SnapshotsReceivedRatio, want)
			}
			if raw := round4(float64(total) / serverSent); c.SnapshotsReceivedRatioRaw != raw {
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

// TestValidityReadsTheRawRatio: the churn per-session ratio decides only
// NoFrameLoss; every validity check reads received / server sent. A raw 1.40 is
// INVALID however good the per-session ratio looks.
func TestValidityReadsTheRawRatio(t *testing.T) {
	churn := func(ratio, raw float64) *Result {
		r := healthyResult()
		r.Client.SnapshotsReceivedRatio = ratio
		r.Client.SnapshotsReceivedRatioRaw = raw
		r.Client.SessionSnapshots = &SessionSnapshotStats{Applied: true, Ratio: ratio}
		return r
	}
	v := Evaluate(churn(1.00, 1.40))
	if !v.Invalid || !strings.Contains(v.Reason, "measurement windows disagree") || !strings.Contains(v.Reason, "1.40x") {
		t.Fatalf("raw 1.40 with a churn ratio of 1.00: %+v", v)
	}
	if v := Evaluate(churn(1.00, 0.97)); v.Invalid || v.Degraded {
		t.Errorf("churn ratio 1.00, raw 0.97 (dropped-session sends): %+v", v)
	}
	// A churn run whose server was not scraped has no raw ratio: nothing to check.
	if v := Evaluate(churn(1.00, 0)); v.Invalid {
		t.Errorf("no raw ratio: %+v", v)
	}
	// A result written before the raw field existed carries the raw ratio in
	// snapshots_received_ratio, and is still INVALID at 1.40 (no churn, no change).
	old := healthyResult()
	old.Client.SnapshotsReceivedRatio = 1.40
	if v := Evaluate(old); !v.Invalid || !strings.Contains(v.Reason, "1.40x") {
		t.Errorf("old result at 1.40: %+v", v)
	}
	if got := rawReceivedRatio(&old.Client); got != 1.40 {
		t.Errorf("rawReceivedRatio(old) = %v", got)
	}
}

func TestEvaluateChurnLossNamesThePerSessionRatio(t *testing.T) {
	r := healthyResult()
	r.Client.SnapshotsReceivedRatio = 0.90
	r.Client.SnapshotsReceivedRatioRaw = 0.85
	r.Client.SessionSnapshots = &SessionSnapshotStats{Applied: true, Ratio: 0.90}
	v := Evaluate(r)
	if v.NoFrameLoss || v.Invalid || !strings.Contains(v.Reason, "90.0% of the snapshots expected for their live sessions") ||
		!strings.Contains(v.Reason, "raw 85.0%") {
		t.Fatalf("churn loss: %+v", v)
	}
	// Without churn the message is the old one.
	r2 := healthyResult()
	r2.Client.SnapshotsReceivedRatio = 0.90
	if v := Evaluate(r2); v.NoFrameLoss || v.Reason != "clients received only 90.0% of the snapshots the server enqueued" {
		t.Errorf("no churn: %+v", v)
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

func TestSetAchievedWorldRate(t *testing.T) {
	t0 := time.Now()
	rates := ServerRates{CriticalHz: 60, WorldHz: 15}
	start := statusTick{At: t0, CurrentTick: 1000, HasTick: true, AchievedTickHz: 60}
	tests := []struct {
		name         string
		start, end   statusTick
		startErr     error
		endErr       error
		rates        ServerRates
		ratesErr     error
		wantHz       float64
		wantOver     float64
		wantSource   string
		wantSourceIn string
	}{
		{name: "on rate", start: start, end: statusTick{At: t0.Add(60 * time.Second), CurrentTick: 4600, HasTick: true},
			rates: rates, wantHz: 15, wantOver: 1, wantSource: achievedFromTickDelta},
		{name: "slipped to 54 Hz base", start: start, end: statusTick{At: t0.Add(60 * time.Second), CurrentTick: 4240, HasTick: true},
			rates: rates, wantHz: 13.5, wantOver: 0.9, wantSource: achievedFromTickDelta},
		{name: "start read failed: the server's own rate at the end", start: statusTick{}, startErr: errors.New("timeout"),
			end:   statusTick{At: t0.Add(time.Minute), CurrentTick: 4600, HasTick: true, AchievedTickHz: 58},
			rates: rates, wantHz: 14.5, wantOver: round4(14.5 / 15), wantSourceIn: "achieved_tick_hz at the window end"},
		{name: "no current_tick and no achieved rate", start: statusTick{At: t0},
			end: statusTick{At: t0.Add(time.Minute)}, rates: rates, wantSourceIn: "unknown: /status reported no current_tick"},
		{name: "counter went backwards", start: start, end: statusTick{At: t0.Add(time.Minute), CurrentTick: 10, HasTick: true},
			rates: rates, wantSourceIn: "unknown: current_tick went backwards"},
		{name: "end read failed", start: start, endErr: errors.New("refused"), rates: rates,
			wantSourceIn: "unknown: window-end /status read failed (refused)"},
		{name: "assumed rates", start: start, end: statusTick{At: t0.Add(time.Minute), CurrentTick: 4600, HasTick: true},
			rates: AssumedRates("(x)"), ratesErr: errors.New("503"), wantSourceIn: "unknown: the server's rates"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var s SessionSnapshotStats
			s.setAchievedWorldRate(tc.start, tc.end, tc.startErr, tc.endErr, tc.rates, tc.ratesErr)
			if s.AchievedWorldHz != tc.wantHz || s.AchievedOverConfigured != tc.wantOver {
				t.Fatalf("hz %v over %v (%s)", s.AchievedWorldHz, s.AchievedOverConfigured, s.AchievedWorldHzSource)
			}
			if tc.wantSource != "" && s.AchievedWorldHzSource != tc.wantSource {
				t.Errorf("source %q", s.AchievedWorldHzSource)
			}
			if tc.wantSourceIn != "" && !strings.Contains(s.AchievedWorldHzSource, tc.wantSourceIn) {
				t.Errorf("source %q lacks %q", s.AchievedWorldHzSource, tc.wantSourceIn)
			}
		})
	}
}

func TestFetchStatusTick(t *testing.T) {
	tests := []struct {
		name     string
		code     int
		body     string
		wantTick uint64
		wantHas  bool
		wantHz   float64
		wantErr  string
	}{
		{"both", 200, `{"current_tick":123456,"achieved_tick_hz":59.98,"sim_world_hz":15}`, 123456, true, 59.98, ""},
		{"tick zero is a value", 200, `{"current_tick":0}`, 0, true, 0, ""},
		{"neither", 200, `{"sim_world_hz":15}`, 0, false, 0, ""},
		{"http error", 503, `{}`, 0, false, 0, "HTTP 503"},
		{"garbage", 200, `not json`, 0, false, 0, "unparseable"},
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
			before := time.Now()
			got, err := fetchStatusTick(context.Background(), srv.Client(), srv.URL+"/metrics")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || got.CurrentTick != tc.wantTick || got.HasTick != tc.wantHas || got.AchievedTickHz != tc.wantHz {
				t.Fatalf("got %+v, %v", got, err)
			}
			if got.At.Before(before) || got.At.After(time.Now()) {
				t.Errorf("At %v outside the request", got.At)
			}
		})
	}
	if _, err := fetchStatusTick(context.Background(), http.DefaultClient, ""); err == nil {
		t.Error("no metrics URL must be an error")
	}
}

func TestNoChurnResultSerialisesWithoutChurnFields(t *testing.T) {
	c := ClientStats{SnapshotsTotal: 900}
	reconcile(&c, &ServerStats{Scraped: true, SnapshotsSent: 1000})
	raw, err := json.Marshal(&Result{Schema: ResultSchema, RunID: "plain", Client: c})
	if err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{`"session_snapshots"`, `"churn"`, `snapshots_server_remainder`, `"samples"`,
		`achieved_world_hz`, `diagnostic_tick_span`} {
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
