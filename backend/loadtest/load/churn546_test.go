package load

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/messages"
)

// Tests for the #546 churn gate fixes: (a) continuity against the server's state
// at hold start, (b) return to baseline without enemies, (c) snapshots enqueued
// to dropped sessions.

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

// ---------------------------------------------------------------- (a) peer view

func TestChurnWatch(t *testing.T) {
	w := newChurnWatch()
	stateWith := func(ents ...messages.EntitySnapshot) *messages.SnapshotState {
		s := messages.NewSnapshotState()
		if err := s.Apply(keyframeSnap(1, ents...)); err != nil {
			t.Fatal(err)
		}
		return s
	}
	t0 := time.Now()

	// Nothing watched: observe is a no-op.
	w.observe(stateWith(mkEnt("a", 1, 1, 100)), "b", 1, 1, t0)
	if _, ok := w.take("a"); ok {
		t.Fatal("an unwatched id produced an observation")
	}

	w.register("a")
	w.register("a") // idempotent
	if w.n.Load() != 1 {
		t.Fatalf("watch count = %d, want 1", w.n.Load())
	}
	// The dropped bot's own reader never feeds its own entry.
	w.observe(stateWith(mkEnt("a", 9, 9, 1)), "a", 0, 2, t0.Add(time.Millisecond))
	// A peer without the entity in its state adds nothing.
	w.observe(stateWith(mkEnt("c", 1, 1, 100)), "c", 2, 2, t0.Add(2*time.Millisecond))
	// Two peers; the newest observation wins, whatever order they report in.
	w.observe(stateWith(mkEnt("a", 3, 3, 80)), "b", 1, 3, t0.Add(30*time.Millisecond))
	w.observe(stateWith(mkEnt("a", 2, 2, 90)), "c", 2, 2, t0.Add(10*time.Millisecond))

	po, ok := w.take("a")
	if !ok || po.Obs.HP != 80 || po.Obs.X != 3 || po.Observer != 1 || !po.At.Equal(t0.Add(30*time.Millisecond)) {
		t.Fatalf("take = %+v ok=%v", po, ok)
	}
	if w.n.Load() != 0 {
		t.Errorf("take did not unregister: count %d", w.n.Load())
	}
	if _, ok := w.take("a"); ok {
		t.Error("a second take returned an observation")
	}

	// Registered but never seen by a peer: no peer view.
	w.register("d")
	if _, ok := w.take("d"); ok {
		t.Error("an unseen entry reported a peer view")
	}
}

// ---------------------------------------------------------------- (a) classification

func TestClassifyRejoin(t *testing.T) {
	const tol = 2.0
	rec := mkObs("a", 10, 10, 100)
	tests := []struct {
		name         string
		s            churnSample
		after        entityObs
		wantDamaged  bool
		wantNoPeer   bool
		wantPass     bool
		wantRefHP    int
		wantRefX     float32
		wantRestored bool
	}{
		{name: "clean, peer agrees, restored",
			s:     churnSample{Record: rec, Peer: mkObs("a", 10, 10, 100), PeerOK: true},
			after: mkObs("a", 10, 10, 100), wantPass: true, wantRefHP: 100, wantRefX: 10},
		{name: "clean, peer within tolerance, rejoin wrong hp is a clean failure",
			s:     churnSample{Record: rec, Peer: mkObs("a", 11, 10, 100), PeerOK: true},
			after: mkObs("a", 11, 10, 99), wantPass: false, wantRefHP: 100, wantRefX: 11},
		{name: "hit after the record, held and restored",
			s:           churnSample{Record: rec, Peer: mkObs("a", 10, 10, 73), PeerOK: true},
			after:       mkObs("a", 10, 10, 73),
			wantDamaged: true, wantPass: true, wantRefHP: 73, wantRefX: 10, wantRestored: true},
		{name: "killed and respawned before the hold, restored at the spawn",
			s:           churnSample{Record: mkObs("a", 400, 400, 1), Peer: mkObs("a", 0, 0, 100), PeerOK: true},
			after:       mkObs("a", 0, 0, 100),
			wantDamaged: true, wantPass: true, wantRefHP: 100, wantRefX: 0, wantRestored: true},
		{name: "damaged and NOT restored",
			s:           churnSample{Record: rec, Peer: mkObs("a", 10, 10, 73), PeerOK: true},
			after:       mkObs("a", 10, 10, 100),
			wantDamaged: true, wantPass: false, wantRefHP: 73, wantRefX: 10},
		{name: "no peer view: judged strictly against the record",
			s:     churnSample{Record: rec},
			after: mkObs("a", 10, 10, 100), wantNoPeer: true, wantPass: true, wantRefHP: 100, wantRefX: 10},
		{name: "no peer view, rejoin differs: a clean failure, not skipped",
			s:     churnSample{Record: rec},
			after: mkObs("a", 10, 10, 60), wantNoPeer: true, wantPass: false, wantRefHP: 100, wantRefX: 10},
		{name: "self-seen damage before the drop is damaged even without a peer",
			s:           churnSample{Record: rec, SelfLast: mkObs("a", 10, 10, 90), SelfDamaged: true},
			after:       mkObs("a", 10, 10, 90),
			wantDamaged: true, wantNoPeer: true, wantPass: false, wantRefHP: 100, wantRefX: 10},
		{name: "absent after the rejoin",
			s:     churnSample{Record: rec, Peer: rec, PeerOK: true},
			after: entityObs{}, wantPass: false, wantRefHP: 100, wantRefX: 10},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := classifyRejoin(tc.s, tc.after, tol)
			if o.Damaged != tc.wantDamaged || o.NoPeerView != tc.wantNoPeer || o.Cont.Pass() != tc.wantPass {
				t.Fatalf("outcome = %+v (pass %v)", o, o.Cont.Pass())
			}
			if o.Reference.HP != tc.wantRefHP || o.Reference.X != tc.wantRefX {
				t.Errorf("reference = %+v", o.Reference)
			}
			if tc.wantDamaged && o.Restored() != tc.wantRestored {
				t.Errorf("restored = %v, want %v", o.Restored(), tc.wantRestored)
			}
		})
	}
}

func TestChurnAccountingJudged(t *testing.T) {
	const tol = 2.0
	rec := mkObs("a", 10, 10, 100)
	a := newChurnAccounting()
	judge := func(s churnSample, after entityObs) {
		a.judged(s, classifyRejoin(s, after, tol), after, 6*time.Second)
	}
	judge(churnSample{Record: rec, Peer: rec, PeerOK: true}, rec)                                       // clean pass
	judge(churnSample{Record: rec}, rec)                                                                // clean pass, no peer view
	judge(churnSample{Record: rec, Peer: rec, PeerOK: true}, mkObs("a", 10, 10, 50))                    // clean fail
	judge(churnSample{Record: rec, Peer: mkObs("a", 10, 10, 70), PeerOK: true}, mkObs("a", 10, 10, 70)) // damaged, restored
	judge(churnSample{Record: rec, Peer: mkObs("a", 10, 10, 70), PeerOK: true}, rec)                    // damaged, not restored
	a.quiesceTimedOut()

	st := a.snapshot()
	check := func(name string, got, want int) {
		t.Helper()
		if got != want {
			t.Errorf("%s = %d, want %d", name, got, want)
		}
	}
	check("continuity checked (clean only)", st.ContinuityChecked, 3)
	check("continuity pass", st.ContinuityPass, 2)
	check("hp fail", st.HPFail, 1)
	check("damaged before hold", st.DamagedBeforeHold, 2)
	check("damaged restored", st.DamagedRestored, 1)
	check("damaged not restored", st.DamagedNotRestored, 1)
	check("no peer view", st.NoPeerView, 1)
	check("quiesce timeout", st.QuiesceTimeout, 1)
	check("hold_state_not_restored failures", st.Failures[churnFailHoldNotRestored], 1)
	check("hp_changed failures", st.Failures["hp_changed"], 1)
	check("first keyframe latencies (clean + damaged)", st.FirstSnapshotLatency.Count, 5)
	check("damaged samples kept", len(st.SampleDamaged), 2)
	if !strings.Contains(st.SampleDamaged[0], "record hp 100") || !strings.Contains(st.SampleDamaged[0], "hold start hp 70") ||
		!strings.Contains(st.SampleDamaged[0], "restored true") {
		t.Errorf("damaged detail = %q", st.SampleDamaged[0])
	}

	// A damaged sample, restored or not, never counts as a pass.
	st.Drops, st.RejoinsAttempted, st.RejoinsSucceeded = 5, 5, 5
	st.ScrapeOK, st.StatusOK, st.Settled = true, true, true
	if pass, _ := churnVerdict(&st); pass {
		t.Error("verdict passed a run with a clean failure and an unrestored damaged sample")
	}
}

func TestChurnReportPrintsHoldStartLine(t *testing.T) {
	c := ChurnStats{Mode: ChurnAbrupt, Drops: 3, RejoinsAttempted: 3, RejoinsSucceeded: 3,
		ContinuityChecked: 2, ContinuityPass: 2, EntityPass: 2, PositionPass: 2, HPPass: 2,
		DamagedBeforeHold: 1, DamagedRestored: 1, NoPeerView: 1, QuiesceTimeout: 0,
		StatusOK: true, NonEnemyEntitiesStart: 0, NonEnemyEntitiesEnd: 0, StatusEntitiesStart: 6, StatusEntitiesEnd: 240,
		EnemiesAliveStart: 6, EnemiesAliveEnd: 240, Settled: true, ScrapeOK: true, Pass: true,
		SampleDamaged: []string{"a: record hp 100"}}
	r := &Result{RunID: "x", Churn: &c, Client: ClientStats{SnapshotsReceivedRatio: 0.99, SnapshotsReceivedRatioRaw: 0.94,
		DroppedSessions: &DroppedSessionStats{SnapshotsEst: 750, SessionSeconds: 50, Samples: 1200, IntervalSec: 0.5}}}
	var out bytes.Buffer
	WriteChurnReport(&out, []*Result{r})
	text := out.String()
	for _, want := range []string{
		"clean pass 2/2", "damaged_before_hold 1 (restored 1 / not restored 0)", "no_peer_view 1", "quiesce_timeout 0",
		"non-enemy entities 0 -> 0 (entities 6 -> 240, enemies alive 6 -> 240)",
		"adjusted 99.00%", "raw 94.00%", "snapshots to dropped sessions (est) 750", "1200 samples every 0.5s",
		"damaged before hold: a: record hp 100",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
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

// ---------------------------------------------------------------- (c) dropped sessions

func TestExcessIntegrator(t *testing.T) {
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }
	type sample struct {
		at      time.Duration
		players float64
		live    int64
		fail    bool
	}
	tests := []struct {
		name        string
		baseline    float64
		samples     []sample
		wantSessSec float64
		wantMax     float64
		wantSamples int
		wantErrors  int
	}{
		{"no excess", 0, []sample{{ms(0), 25, 25, false}, {ms(500), 25, 25, false}}, 0, 0, 2, 0},
		// One dropped session lingers for 3 s (samples at 0.5 s), then the server
		// notices: trapezoid area = 3.0 session-seconds (0.25 ramp up + 2.5 + 0.25 down).
		{"one abrupt drop lingering 3 s", 0, []sample{
			{ms(0), 25, 25, false},
			{ms(500), 25, 24, false},
			{ms(1000), 25, 24, false}, {ms(1500), 25, 24, false}, {ms(2000), 25, 24, false},
			{ms(2500), 25, 24, false}, {ms(3000), 25, 24, false},
			{ms(3500), 24, 24, false},
		}, 3.0, 1, 8, 0},
		{"a rejoin counted live before the server counts it is not negative", 0, []sample{
			{ms(0), 24, 25, false}, {ms(500), 24, 25, false},
		}, 0, 0, 2, 0},
		{"baseline players are not dropped sessions", 2, []sample{
			{ms(0), 27, 25, false}, {ms(500), 27, 25, false},
		}, 0, 0, 2, 0},
		{"a failed sample integrates across the gap", 0, []sample{
			{ms(0), 26, 25, false}, {ms(500), 0, 0, true}, {ms(1000), 26, 25, false},
		}, 1.0, 1, 2, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := newExcessIntegrator(tc.baseline)
			for _, s := range tc.samples {
				if s.fail {
					g.fail()
					continue
				}
				g.add(s.at, s.players, s.live)
			}
			res := g.result(time.Second/15, churnSessionSampleInterval)
			if math.Abs(res.SessionSeconds-tc.wantSessSec) > 1e-9 || res.MaxExcess != tc.wantMax ||
				res.Samples != tc.wantSamples || res.SampleErrors != tc.wantErrors {
				t.Fatalf("result = %+v", res)
			}
			if want := round2(tc.wantSessSec * 15); math.Abs(res.SnapshotsEst-want) > 1e-9 {
				t.Errorf("estimate = %v, want %v (session-seconds x SIM_WORLD_HZ)", res.SnapshotsEst, want)
			}
			if res.IntervalSec != 0.5 || res.BaselinePlayers != tc.baseline {
				t.Errorf("interval/baseline = %v/%v", res.IntervalSec, res.BaselinePlayers)
			}
		})
	}
}

func TestAdjustedReceivedRatio(t *testing.T) {
	tests := []struct {
		name     string
		received int
		sent     float64
		est      float64
		want     float64
	}{
		{"no estimate is the raw ratio", 940, 1000, 0, 0.94},
		{"estimate removed from the denominator", 940, 1000, 60, 1.0},
		{"negative estimate clamped to 0", 900, 1000, -5, 0.9},
		{"estimate >= sent clamped below sent", 10, 1000, 5000, 10},
		{"nothing sent", 10, 0, 0, 0},
	}
	for _, tc := range tests {
		if got := adjustedReceivedRatio(tc.received, tc.sent, tc.est); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("%s: ratio = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestReconcileChurnAdjustsOnlyWithDroppedSessions(t *testing.T) {
	// Without churn: raw and ratio are the same number, as before.
	plain := ClientStats{SnapshotsTotal: 940}
	reconcile(&plain, &ServerStats{SnapshotsSent: 1000})
	if plain.SnapshotsReceivedRatio != 0.94 || plain.SnapshotsReceivedRatioRaw != 0.94 || plain.DroppedSessions != nil {
		t.Errorf("no churn: %+v", plain)
	}
	// With churn: the verdict ratio excludes the estimate, raw keeps the old definition.
	churned := ClientStats{SnapshotsTotal: 940, DroppedSessions: &DroppedSessionStats{SnapshotsEst: 50}}
	reconcile(&churned, &ServerStats{SnapshotsSent: 1000})
	if churned.SnapshotsReceivedRatioRaw != 0.94 || churned.SnapshotsReceivedRatio != round4(940.0/950.0) {
		t.Errorf("churn: raw %v ratio %v", churned.SnapshotsReceivedRatioRaw, churned.SnapshotsReceivedRatio)
	}
	// Evaluate reads the adjusted ratio with its unchanged 0.95 threshold.
	res := &Result{Client: churned}
	res.Client.PlayersRequested, res.Client.PlayersJoined = 1, 1
	if v := Evaluate(res); !v.NoFrameLoss {
		t.Errorf("adjusted ratio %v judged as frame loss", res.Client.SnapshotsReceivedRatio)
	}
	res.Client = plain
	res.Client.PlayersRequested, res.Client.PlayersJoined = 1, 1
	if v := Evaluate(res); v.NoFrameLoss {
		t.Error("raw 0.94 without churn must still read as frame loss")
	}
}

func TestNoChurnResultSerialisesWithoutChurnFields(t *testing.T) {
	c := ClientStats{SnapshotsTotal: 900}
	reconcile(&c, &ServerStats{SnapshotsSent: 1000})
	raw, err := json.Marshal(&Result{Schema: ResultSchema, RunID: "plain", Client: c})
	if err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{`"dropped_sessions"`, `"churn"`, `snapshots_to_dropped_sessions_est`} {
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

func TestChurnLiveSessionCount(t *testing.T) {
	c := newChurnShared(churnBaseConfig(), ServerRates{CriticalHz: 60, WorldHz: 15})
	p := &player{churn: c}
	p.markSessionUp()
	p.markSessionUp() // one session counted once
	if c.live.Load() != 1 {
		t.Fatalf("live = %d, want 1", c.live.Load())
	}
	p.dropSession(false)
	p.markSessionDown() // already down
	if c.live.Load() != 0 {
		t.Fatalf("live after drop = %d, want 0", c.live.Load())
	}
	c.sessionDown() // never below zero
	if c.live.Load() != 0 {
		t.Errorf("live went below zero: %d", c.live.Load())
	}
	// A player without churn never touches the count.
	(&player{}).markSessionUp()
	(&player{}).markSessionDown()
}
