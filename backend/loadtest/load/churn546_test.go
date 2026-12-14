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

// peerState is one observer's reconstructed state holding exactly ents.
func peerState(t *testing.T, tick uint64, ents ...messages.EntitySnapshot) *messages.SnapshotState {
	t.Helper()
	s := messages.NewSnapshotState()
	if err := s.Apply(keyframeSnap(tick, ents...)); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestChurnWatch(t *testing.T) {
	w := newChurnWatch()
	t0 := time.Now()

	// Nothing watched: observe is a no-op.
	w.observe(peerState(t, 1, mkEnt("a", 1, 1, 100)), "b", 1, 1, t0)
	if _, ok := w.take("a"); ok {
		t.Fatal("an unwatched id produced a view")
	}

	w.register("a")
	w.register("a") // idempotent
	if w.n.Load() != 1 {
		t.Fatalf("watch count = %d, want 1", w.n.Load())
	}
	// The dropped bot's own reader never feeds its own entry.
	w.observe(peerState(t, 2, mkEnt("a", 9, 9, 1)), "a", 0, 2, t0.Add(time.Millisecond))
	// A peer without the entity in its first snapshot since the registration adds
	// nothing, not even a removal: it had no preceding snapshot with the entity.
	w.observe(peerState(t, 2, mkEnt("c", 1, 1, 100)), "c", 2, 2, t0.Add(2*time.Millisecond))
	w.observe(peerState(t, 3, mkEnt("a", 3, 3, 80)), "b", 1, 3, t0.Add(30*time.Millisecond))

	v, ok := w.take("a")
	if !ok || !v.BestOK || v.Best.Obs.HP != 80 || v.Best.Obs.Tick != 3 || v.Best.Observer != 1 || v.Removed {
		t.Fatalf("take = %+v ok=%v", v, ok)
	}
	if w.n.Load() != 0 {
		t.Errorf("take did not unregister: count %d", w.n.Load())
	}
	if _, ok := w.take("a"); ok {
		t.Error("a second take returned a view")
	}

	// Registered but never seen by a peer: an empty view.
	w.register("d")
	if v, ok := w.take("d"); !ok || v.BestOK || v.Removed {
		t.Errorf("unseen entry = %+v ok=%v", v, ok)
	}
}

// TestChurnWatchOrdersByServerTick: two observers whose connections deliver out of
// order. A later arrival carrying an older tick must not replace the newer state.
func TestChurnWatchOrdersByServerTick(t *testing.T) {
	t0 := time.Now()
	tests := []struct {
		name    string
		feed    func(w *churnWatch)
		wantHP  int
		wantTk  uint64
		wantObs int
	}{
		{"tick 120 (hp 70) then a delayed tick 110 (hp 100) from another observer", func(w *churnWatch) {
			w.observe(peerState(t, 120, mkEnt("a", 1, 1, 70)), "b", 1, 120, t0.Add(10*time.Millisecond))
			w.observe(peerState(t, 110, mkEnt("a", 1, 1, 100)), "c", 2, 110, t0.Add(30*time.Millisecond))
		}, 70, 120, 1},
		{"arrival order matching tick order", func(w *churnWatch) {
			w.observe(peerState(t, 110, mkEnt("a", 1, 1, 100)), "c", 2, 110, t0.Add(10*time.Millisecond))
			w.observe(peerState(t, 120, mkEnt("a", 1, 1, 70)), "b", 1, 120, t0.Add(30*time.Millisecond))
		}, 70, 120, 1},
		{"equal ticks: the later arrival breaks the tie", func(w *churnWatch) {
			w.observe(peerState(t, 120, mkEnt("a", 1, 1, 70)), "b", 1, 120, t0.Add(10*time.Millisecond))
			w.observe(peerState(t, 120, mkEnt("a", 1, 1, 70)), "c", 2, 120, t0.Add(30*time.Millisecond))
		}, 70, 120, 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newChurnWatch()
			w.register("a")
			tc.feed(w)
			v, _ := w.take("a")
			if v.Best.Obs.HP != tc.wantHP || v.Best.Obs.Tick != tc.wantTk || v.Best.Observer != tc.wantObs {
				t.Fatalf("best = %+v", v.Best)
			}
		})
	}
}

func TestChurnWatchRemoval(t *testing.T) {
	t0 := time.Now()
	w := newChurnWatch()
	w.register("a")
	// Observer 1 has the entity at tick 100, then a snapshot of tick 104 without it.
	w.observe(peerState(t, 100, mkEnt("a", 5, 5, 60), mkEnt("b", 0, 0, 100)), "b", 1, 100, t0)
	w.observe(peerState(t, 104, mkEnt("b", 0, 0, 100)), "b", 1, 104, t0.Add(67*time.Millisecond))
	// Observer 2 never had it: its absence is no removal.
	w.observe(peerState(t, 104, mkEnt("c", 0, 0, 100)), "c", 2, 104, t0.Add(68*time.Millisecond))
	v, _ := w.take("a")
	if !v.Removed || v.Removal.Tick != 104 || v.Removal.Observer != 1 || v.Removal.Last.Obs.Tick != 100 ||
		v.Removal.Last.Obs.HP != 60 || !v.BestOK || v.Best.Obs.Tick != 100 {
		t.Fatalf("view = %+v", v)
	}

	// The entity seen again at a later tick by another observer (it only left
	// observer 1's area of interest): the best tick passes the removal tick.
	w.register("a")
	w.observe(peerState(t, 100, mkEnt("a", 5, 5, 60)), "b", 1, 100, t0)
	w.observe(peerState(t, 104), "b", 1, 104, t0.Add(67*time.Millisecond))
	w.observe(peerState(t, 108, mkEnt("a", 5, 5, 60)), "c", 2, 108, t0.Add(130*time.Millisecond))
	v, _ = w.take("a")
	if !v.Removed || v.Best.Obs.Tick != 108 {
		t.Fatalf("view = %+v", v)
	}
	if _, how, why := resolveReference(v, t0, t0.Add(5*time.Second), 183*time.Millisecond, true); how != "" || why != unevalPeerViewStale {
		t.Errorf("an area-of-interest exit proved a reference: how %q why %q", how, why)
	}
}

func TestResolveReference(t *testing.T) {
	t0 := time.Now()
	dropAt := t0
	attemptAt := t0.Add(5 * time.Second)
	fresh := churnPeerFreshness(time.Second / 15)
	if want := 2*(time.Second/15) + 50*time.Millisecond; fresh != want {
		t.Fatalf("churnPeerFreshness = %v, want %v", fresh, want)
	}
	po := func(tick uint64, hp int, at time.Time) peerObs {
		o := mkObs("a", 5, 5, hp)
		o.Tick = tick
		return peerObs{Obs: o, At: at, Observer: 1}
	}
	removedView := func(bestTick, lastTick, remTick uint64, remAt time.Time) watchView {
		return watchView{
			Best: po(bestTick, 60, t0.Add(10*time.Millisecond)), BestOK: true,
			Removal: peerRemoval{Last: po(lastTick, 60, t0.Add(10*time.Millisecond)), Tick: remTick, At: remAt, Observer: 1},
			Removed: true,
		}
	}
	after := t0.Add(80 * time.Millisecond)
	tests := []struct {
		name            string
		v               watchView
		removalExpected bool
		wantHow         string
		wantWhy         string
	}{
		{"fresh peer observation", watchView{Best: po(200, 70, attemptAt.Add(-100*time.Millisecond)), BestOK: true},
			false, refFreshPeer, ""},
		{"exactly at the freshness bound", watchView{Best: po(200, 70, attemptAt.Add(-fresh)), BestOK: true},
			false, refFreshPeer, ""},
		{"just past the freshness bound", watchView{Best: po(200, 70, attemptAt.Add(-fresh-time.Millisecond)), BestOK: true},
			false, "", unevalPeerViewStale},
		{"stale observation, no removal", watchView{Best: po(200, 70, t0), BestOK: true},
			true, "", unevalPeerViewStale},
		{"no peer saw it", watchView{}, true, "", unevalNoPeerView},
		{"graceful: peer saw it removed after the drop", removedView(100, 100, 104, after),
			true, refPeerSawRemoval, ""},
		{"removal not expected (abrupt, within hold): proves nothing", removedView(100, 100, 104, after),
			false, "", unevalPeerViewStale},
		{"removal seen before the drop", removedView(100, 100, 104, t0.Add(-time.Millisecond)),
			true, "", unevalPeerViewStale},
		{"seen at the removal tick by another peer", removedView(104, 100, 104, after),
			true, "", unevalPeerViewStale},
		{"removal's last observation older than the best", removedView(102, 100, 104, after),
			true, "", unevalPeerViewStale},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ref, how, why := resolveReference(tc.v, dropAt, attemptAt, fresh, tc.removalExpected)
			if how != tc.wantHow || why != tc.wantWhy {
				t.Fatalf("how %q why %q, want %q %q", how, why, tc.wantHow, tc.wantWhy)
			}
			switch how {
			case refFreshPeer:
				if ref != tc.v.Best {
					t.Errorf("reference = %+v, want the best observation", ref)
				}
			case refPeerSawRemoval:
				if ref != tc.v.Removal.Last {
					t.Errorf("reference = %+v, want the last observation before the removal", ref)
				}
			}
		})
	}
}

func TestChurnSharedRemovalExpected(t *testing.T) {
	rates := ServerRates{CriticalHz: 60, WorldHz: 15}
	cfg := churnBaseConfig()
	cfg.ChurnHold = 30 * time.Second
	tests := []struct {
		mode    string
		offline time.Duration
		want    bool
	}{
		{ChurnAbrupt, 5 * time.Second, false},
		{ChurnAbrupt, 25 * time.Second, false},
		{ChurnAbrupt, 30 * time.Second, true},
		{ChurnGraceful, 5 * time.Second, true},
	}
	for _, tc := range tests {
		cfg.ChurnMode, cfg.ChurnOffline = tc.mode, tc.offline
		if got := newChurnShared(cfg, rates).removalExpected; got != tc.want {
			t.Errorf("%s offline %v: removalExpected = %v, want %v", tc.mode, tc.offline, got, tc.want)
		}
	}
	if got := newChurnShared(cfg, rates).peerFresh; got != churnPeerFreshness(time.Second/15) {
		t.Errorf("peerFresh = %v", got)
	}
}

// ---------------------------------------------------------------- (a) classification

// proven is a sample whose reference the peers proved.
func proven(rec, ref entityObs) churnSample {
	return churnSample{Record: rec, Ref: ref, RefHow: refFreshPeer}
}

func TestClassifyRejoin(t *testing.T) {
	const tol = 2.0
	rec := mkObs("a", 10, 10, 100)
	tests := []struct {
		name         string
		s            churnSample
		after        entityObs
		wantUneval   string
		wantDamaged  bool
		wantPass     bool
		wantRefHP    int
		wantRefX     float32
		wantRestored bool
	}{
		{name: "clean, reference agrees, restored",
			s:     proven(rec, mkObs("a", 10, 10, 100)),
			after: mkObs("a", 10, 10, 100), wantPass: true, wantRefHP: 100, wantRefX: 10},
		{name: "clean, reference within tolerance, rejoin wrong hp is a clean failure",
			s:     proven(rec, mkObs("a", 11, 10, 100)),
			after: mkObs("a", 11, 10, 99), wantPass: false, wantRefHP: 100, wantRefX: 11},
		{name: "hit after the record, held and restored",
			s:           proven(rec, mkObs("a", 10, 10, 73)),
			after:       mkObs("a", 10, 10, 73),
			wantDamaged: true, wantPass: true, wantRefHP: 73, wantRefX: 10, wantRestored: true},
		{name: "killed and respawned before the hold, restored at the spawn",
			s:           proven(mkObs("a", 400, 400, 1), mkObs("a", 0, 0, 100)),
			after:       mkObs("a", 0, 0, 100),
			wantDamaged: true, wantPass: true, wantRefHP: 100, wantRefX: 0, wantRestored: true},
		{name: "damaged and NOT restored",
			s:           proven(rec, mkObs("a", 10, 10, 73)),
			after:       mkObs("a", 10, 10, 100),
			wantDamaged: true, wantPass: false, wantRefHP: 73, wantRefX: 10},
		{name: "graceful: proven by a peer that saw the removal",
			s:     churnSample{Record: rec, Ref: mkObs("a", 10, 10, 100), RefHow: refPeerSawRemoval},
			after: mkObs("a", 10, 10, 100), wantPass: true, wantRefHP: 100, wantRefX: 10},
		// The review counterexample: record hp 100, actual hold-start hp 70, no peer
		// in the area of interest, and a wrong restore to hp 100. It must not pass.
		{name: "no peer view, wrong restore equal to the record: unevaluable, not a pass",
			s:     churnSample{Record: rec, Unproven: unevalNoPeerView},
			after: mkObs("a", 10, 10, 100), wantUneval: unevalNoPeerView},
		{name: "stale peer view: unevaluable",
			s:     churnSample{Record: rec, Unproven: unevalPeerViewStale},
			after: mkObs("a", 10, 10, 100), wantUneval: unevalPeerViewStale},
		{name: "no proof and no reason given still defaults to unevaluable",
			s:     churnSample{Record: rec},
			after: mkObs("a", 10, 10, 100), wantUneval: unevalNoPeerView},
		{name: "a proof without an observation is no proof",
			s:     churnSample{Record: rec, RefHow: refFreshPeer},
			after: mkObs("a", 10, 10, 100), wantUneval: unevalNoPeerView},
		{name: "quiesce timeout with a matching proven reference: unevaluable",
			s:     churnSample{Record: rec, QuiesceTimedOut: true, Ref: rec, RefHow: refFreshPeer},
			after: rec, wantUneval: unevalQuiesceTimeout},
		{name: "self-seen damage before the drop is damaged even when the reference equals the record",
			s:           churnSample{Record: rec, Ref: rec, RefHow: refFreshPeer, SelfLast: mkObs("a", 10, 10, 90), SelfDamaged: true},
			after:       rec,
			wantDamaged: true, wantPass: true, wantRefHP: 100, wantRefX: 10, wantRestored: true},
		{name: "absent after the rejoin",
			s:     proven(rec, rec),
			after: entityObs{}, wantPass: false, wantRefHP: 100, wantRefX: 10},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := classifyRejoin(tc.s, tc.after, tol)
			if o.Unevaluable != tc.wantUneval {
				t.Fatalf("unevaluable = %q, want %q", o.Unevaluable, tc.wantUneval)
			}
			if tc.wantUneval != "" {
				if o.Restored() || o.Cont.Pass() || o.Reference.OK {
					t.Errorf("an unevaluable outcome carries a verdict: %+v", o)
				}
				return
			}
			if o.Damaged != tc.wantDamaged || o.Cont.Pass() != tc.wantPass {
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

// passingStats marks st as otherwise passing, so a test sees only its own cause.
func passingStats(st *ChurnStats, drops int) {
	st.Drops, st.RejoinsAttempted, st.RejoinsSucceeded = drops, drops, drops
	st.ScrapeOK, st.StatusOK, st.Settled = true, true, true
}

func TestChurnAccountingJudged(t *testing.T) {
	const tol = 2.0
	rec := mkObs("a", 10, 10, 100)
	a := newChurnAccounting()
	judge := func(s churnSample, after entityObs) {
		a.judged(s, classifyRejoin(s, after, tol), after, 6*time.Second)
	}
	judge(proven(rec, rec), rec)                                                                // clean pass
	judge(churnSample{Record: rec, Ref: rec, RefHow: refPeerSawRemoval}, rec)                   // clean pass, removal proof
	judge(proven(rec, rec), mkObs("a", 10, 10, 50))                                             // clean fail
	judge(proven(rec, mkObs("a", 10, 10, 70)), mkObs("a", 10, 10, 70))                          // damaged, restored
	judge(proven(rec, mkObs("a", 10, 10, 70)), rec)                                             // damaged, not restored
	judge(churnSample{Record: rec, Unproven: unevalNoPeerView}, rec)                            // unevaluable
	judge(churnSample{Record: rec, Unproven: unevalPeerViewStale}, rec)                         // unevaluable
	judge(churnSample{Record: rec, QuiesceTimedOut: true, Ref: rec, RefHow: refFreshPeer}, rec) // unevaluable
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
	check("proven by a fresh peer", st.RefFreshPeer, 4)
	check("proven by a removal", st.RefPeerSawRemoval, 1)
	check("unevaluable", st.Unevaluable, 3)
	check("unevaluable no_peer_view", st.UnevaluableReasons[unevalNoPeerView], 1)
	check("unevaluable peer_view_stale", st.UnevaluableReasons[unevalPeerViewStale], 1)
	check("unevaluable quiesce_timeout", st.UnevaluableReasons[unevalQuiesceTimeout], 1)
	check("quiesce timeout", st.QuiesceTimeout, 1)
	check("hold_state_not_restored failures", st.Failures[churnFailHoldNotRestored], 1)
	check("hp_changed failures", st.Failures["hp_changed"], 1)
	check("first keyframe latencies (all judged and unevaluable)", st.FirstSnapshotLatency.Count, 8)
	check("damaged samples kept", len(st.SampleDamaged), 2)
	check("unevaluable samples kept", len(st.SampleUnevaluable), 3)
	if !strings.Contains(st.SampleDamaged[0], "record hp 100") || !strings.Contains(st.SampleDamaged[0], "hold start hp 70") ||
		!strings.Contains(st.SampleDamaged[0], "restored true") {
		t.Errorf("damaged detail = %q", st.SampleDamaged[0])
	}
	if !strings.Contains(st.SampleUnevaluable[0], unevalNoPeerView) {
		t.Errorf("unevaluable detail = %q", st.SampleUnevaluable[0])
	}

	passingStats(&st, 8)
	if pass, _ := churnVerdict(&st); pass {
		t.Error("verdict passed a run with a clean failure, an unrestored damaged sample and unevaluable samples")
	}
}

func TestChurnVerdictFailsOnUnevaluable(t *testing.T) {
	tests := []struct {
		name   string
		reason string
	}{
		{"no peer view", unevalNoPeerView},
		{"stale peer view", unevalPeerViewStale},
		{"quiesce timeout", unevalQuiesceTimeout},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st := ChurnStats{ContinuityChecked: 4, ContinuityPass: 4, EntityPass: 4, PositionPass: 4, HPPass: 4,
				Unevaluable: 1, UnevaluableReasons: map[string]int{tc.reason: 1}}
			passingStats(&st, 5)
			pass, reason := churnVerdict(&st)
			if pass || !strings.Contains(reason, "unevaluable") || !strings.Contains(reason, tc.reason+"=1") {
				t.Fatalf("pass %v reason %q", pass, reason)
			}
			st.Unevaluable, st.UnevaluableReasons = 0, nil
			if pass, reason := churnVerdict(&st); !pass {
				t.Errorf("the same run without the unevaluable sample failed: %s", reason)
			}
		})
	}
}

// TestChurnQuiesceTimeoutLifecycleNeverPasses walks one drop whose quiesce timed
// out through the same steps churnCycle takes (sample opened before the drop, peers
// watching, reference resolved at the rejoin attempt, first keyframe classified and
// counted) with a peer that proves a reference equal to the rejoin. It must end
// unevaluable and fail the verdict, never as a pass.
func TestChurnQuiesceTimeoutLifecycleNeverPasses(t *testing.T) {
	cfg := churnBaseConfig()
	cfg.ChurnMode = ChurnAbrupt
	c := newChurnShared(cfg, ServerRates{CriticalHz: 60, WorldHz: 15})
	const me = "lt-q-timeout"
	p := &player{churn: c, userID: me, tracker: newChurnTracker(me)}

	// The tracker saw the entity, but the quiesce never got an acknowledged rest:
	// runChurn falls back to the last observation and flags the timeout.
	st0 := peerState(t, 10, mkEnt(me, 4, 4, 100))
	p.tracker.observe(st0, true, 10, 5, time.Now())
	last, _ := p.tracker.lastObs()

	sample := p.beginChurnSample(last, true)
	dropAt := time.Now()
	if c.watch.n.Load() != 1 {
		t.Fatal("the dropped entity is not watched")
	}
	// A peer sees the entity, unchanged, right before the rejoin attempt.
	attemptAt := dropAt.Add(5 * time.Second)
	c.watch.observe(peerState(t, 400, mkEnt(me, 4, 4, 100)), "lt-peer", 1, 400, attemptAt.Add(-30*time.Millisecond))
	p.resolveChurnSample(&sample, dropAt, attemptAt)
	if sample.RefHow != refFreshPeer {
		t.Fatalf("reference not proven: %+v", sample)
	}

	after := last
	out := classifyRejoin(sample, after, c.tolerance(last.Speed))
	c.acct.judged(sample, out, after, 5*time.Second)
	st := c.acct.snapshot()
	if st.QuiesceTimeout != 1 || st.Unevaluable != 1 || st.UnevaluableReasons[unevalQuiesceTimeout] != 1 ||
		st.ContinuityChecked != 0 || st.ContinuityPass != 0 || st.DamagedBeforeHold != 0 {
		t.Fatalf("stats = %+v", st)
	}
	passingStats(&st, 1)
	if pass, reason := churnVerdict(&st); pass || !strings.Contains(reason, unevalQuiesceTimeout) {
		t.Fatalf("a timed-out quiesce produced pass=%v (%s)", pass, reason)
	}
}

func TestChurnReportPrintsHoldStartLine(t *testing.T) {
	c := ChurnStats{Mode: ChurnAbrupt, Drops: 3, RejoinsAttempted: 3, RejoinsSucceeded: 3,
		ContinuityChecked: 2, ContinuityPass: 2, EntityPass: 2, PositionPass: 2, HPPass: 2,
		DamagedBeforeHold: 1, DamagedRestored: 1, RefFreshPeer: 2, RefPeerSawRemoval: 1,
		Unevaluable: 2, UnevaluableReasons: map[string]int{unevalNoPeerView: 1, unevalQuiesceTimeout: 1}, QuiesceTimeout: 1,
		StatusOK: true, NonEnemyEntitiesStart: 0, NonEnemyEntitiesEnd: 0, StatusEntitiesStart: 6, StatusEntitiesEnd: 240,
		EnemiesAliveStart: 6, EnemiesAliveEnd: 240, Settled: true, ScrapeOK: true, Pass: false, Reason: "2 rejoin(s) unevaluable",
		SampleDamaged: []string{"a: record hp 100"}, SampleUnevaluable: []string{"b: no_peer_view"}}
	applied := &Result{RunID: "x", Churn: &c, Client: ClientStats{SnapshotsReceivedRatio: 0.99, SnapshotsReceivedRatioRaw: 0.94,
		DroppedSessions: &DroppedSessionStats{SnapshotsLowerBound: 750, Applied: true, WorldTicksCovered: 900,
			CoveredSec: 59.5, WindowSec: 60, Samples: 121, SampleErrors: 1, IntervalSec: 0.5}}}
	var out bytes.Buffer
	WriteChurnReport(&out, []*Result{applied})
	text := out.String()
	for _, want := range []string{
		"clean pass 2/2", "damaged_before_hold 1 (restored 1 / not restored 0)",
		"unevaluable 2 (no_peer_view 1, peer_view_stale 0, quiesce_timeout 1)", "quiesce_timeout 1",
		"fresh_peer 2 / peer_saw_removal 1",
		"non-enemy entities 0 -> 0 (entities 6 -> 240, enemies alive 6 -> 240)",
		"verdict 99.00%", "raw 94.00%", "snapshots_to_dropped_sessions_lower_bound 750", "samples 121 every 0.5s (1 failed)",
		"dropped_session_adjustment: applied (lower bound 750 snapshots over 900 world ticks",
		"damaged before hold: a: record hp 100", "unevaluable: b: no_peer_view", "CHURN FAIL: 2 rejoin(s) unevaluable",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
		}
	}

	notApplied := &Result{RunID: "y", Churn: &c, Client: ClientStats{SnapshotsReceivedRatio: 0.94, SnapshotsReceivedRatioRaw: 0.94,
		DroppedSessions: &DroppedSessionStats{SnapshotsLowerBound: 750, NotAppliedReason: "20/121 /status samples failed (more than 10%)"}}}
	out.Reset()
	WriteChurnReport(&out, []*Result{notApplied})
	if want := "dropped_session_adjustment: not applied (20/121 /status samples failed (more than 10%))"; !strings.Contains(out.String(), want) {
		t.Errorf("report lacks %q:\n%s", want, out.String())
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
		{"with the tick and both rates", 200,
			`{"entities":246,"enemies_alive":240,"players_online":5,"current_tick":7200,"sim_critical_hz":60,"sim_world_hz":15}`,
			statusCounts{Entities: 246, EnemiesAlive: 240, PlayersOnline: 5, HasTicks: true, CurrentTick: 7200, CriticalHz: 60, WorldHz: 15}, ""},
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

// boundSample is one /status read for the dropped-session bound tests.
type boundSample struct {
	atMs    int
	players float64
	live    int64
	tick    uint64
	fail    bool
}

// feedBound runs samples through a bound at sim_critical_hz 60 / sim_world_hz 15
// (one world tick per 4 base ticks) and returns the result.
func feedBound(baseline float64, samples []boundSample) *DroppedSessionStats {
	g := newDroppedSessionBound(baseline)
	for _, s := range samples {
		at := time.Duration(s.atMs) * time.Millisecond
		if s.fail {
			g.fail(at)
			continue
		}
		g.add(at, statusSample{PlayersOnline: s.players, CurrentTick: s.tick, CriticalHz: 60, WorldHz: 15}, s.live)
	}
	return g.result(churnSessionSampleInterval)
}

// series is n samples every 500 ms with ticksPer500 base ticks between them;
// excessAt(i) dropped sessions above live 10 at sample i.
func series(n int, ticksPer500 uint64, excessAt func(i int) float64) []boundSample {
	out := make([]boundSample, n)
	for i := range out {
		out[i] = boundSample{atMs: 500 * i, players: 10 + excessAt(i), live: 10, tick: uint64(i) * ticksPer500}
	}
	return out
}

func TestDroppedSessionBound(t *testing.T) {
	// One dropped session counted at samples 1..6 (0.5 s .. 3.0 s).
	lingering := func(i int) float64 {
		if i >= 1 && i <= 6 {
			return 1
		}
		return 0
	}
	withFail := func(s []boundSample, idx ...int) []boundSample {
		for _, i := range idx {
			s[i].fail = true
		}
		return s
	}
	tests := []struct {
		name        string
		baseline    float64
		samples     []boundSample
		wantBound   float64
		wantTicks   uint64
		wantMax     float64
		wantApplied bool
		wantReason  string
	}{
		{name: "no excess", samples: series(3, 30, func(int) float64 { return 0 }),
			wantBound: 0, wantTicks: 15, wantApplied: true},
		// Five intervals with excess 1 at both ends, ticks 30 -> 180 at 60 Hz:
		// floor(180/4) - floor(30/4) = 45 - 7 = 38 world ticks. The ramps at either
		// end (excess 0 on one side) add nothing: min of the endpoints.
		{name: "one abrupt drop lingering", samples: series(8, 30, lingering),
			wantBound: 38, wantTicks: 52, wantMax: 1, wantApplied: true},
		// The same session on a server that only managed 30 Hz: half the ticks, so
		// fewer snapshots are taken out, not the configured rate x wall clock.
		{name: "slower achieved tick rate subtracts fewer", samples: series(8, 15, lingering),
			wantBound: 19, wantTicks: 26, wantMax: 1, wantApplied: true},
		// A failed sample voids both intervals next to it: only 2.5 s -> 3.0 s
		// (ticks 150 -> 180, floor 45 - 37 = 8) is left with excess at both ends.
		{name: "failed-scrape gaps contribute 0", samples: withFail(series(8, 30, lingering), 2, 4),
			wantBound: 8, wantTicks: 7 + 8 + 7, wantMax: 1, wantApplied: false,
			wantReason: "2/8 /status samples failed (more than 10%)"},
		{name: "baseline players are not dropped sessions", baseline: 2,
			samples: series(3, 30, func(int) float64 { return 2 }), wantBound: 0, wantTicks: 15, wantApplied: true},
		{name: "a session counted live before the server counts it is not negative",
			samples: series(3, 30, func(int) float64 { return -1 }), wantBound: 0, wantTicks: 15, wantApplied: true},
		{name: "a tick counter going backwards covers nothing",
			samples:   []boundSample{{0, 11, 10, 300, false}, {500, 11, 10, 100, false}, {1000, 11, 10, 130, false}},
			wantBound: 7, wantTicks: 7, wantMax: 1, wantApplied: false, wantReason: "samples covered 0.5s of 1.0s"},
		{name: "a single sample has no window", samples: series(1, 30, lingering),
			wantApplied: false, wantReason: "1 sample(s), no window to cover"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := feedBound(tc.baseline, tc.samples)
			if res.SnapshotsLowerBound != tc.wantBound || res.WorldTicksCovered != tc.wantTicks || res.MaxExcess != tc.wantMax {
				t.Fatalf("bound %v ticks %v max %v, want %v %v %v (%+v)",
					res.SnapshotsLowerBound, res.WorldTicksCovered, res.MaxExcess, tc.wantBound, tc.wantTicks, tc.wantMax, res)
			}
			if res.Applied != tc.wantApplied || !strings.Contains(res.NotAppliedReason, tc.wantReason) {
				t.Fatalf("applied %v reason %q, want %v %q", res.Applied, res.NotAppliedReason, tc.wantApplied, tc.wantReason)
			}
			if res.IntervalSec != 0.5 || res.BaselinePlayers != tc.baseline || res.Samples != len(tc.samples) {
				t.Errorf("interval/baseline/samples = %v/%v/%v", res.IntervalSec, res.BaselinePlayers, res.Samples)
			}
		})
	}
}

func TestDroppedSessionBoundCoverageGate(t *testing.T) {
	flat := func(int) float64 { return 1 }
	tests := []struct {
		name        string
		n           int
		failAt      []int
		wantApplied bool
		wantReason  string
	}{
		// 21 samples over 10 s, one failure (4.8%): 9.0 s of 10 s covered, exactly 90%.
		{"one failure in 21 samples covers 90%", 21, []int{10}, true, ""},
		// 11 samples over 5 s, one failure (9.1%): 4.0 s of 5 s covered.
		{"one failure in 11 samples covers 80%", 11, []int{5}, false, "samples covered 4.0s of 5.0s"},
		{"failures above 10%", 21, []int{3, 9, 15}, false, "3/21 /status samples failed"},
		{"a failure at the edge voids one interval", 21, []int{0}, true, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := series(tc.n, 30, flat)
			for _, i := range tc.failAt {
				s[i].fail = true
			}
			res := feedBound(0, s)
			if res.Applied != tc.wantApplied || !strings.Contains(res.NotAppliedReason, tc.wantReason) {
				t.Fatalf("applied %v reason %q (%+v)", res.Applied, res.NotAppliedReason, res)
			}
		})
	}
}

func TestStatusSampleWorldDivisor(t *testing.T) {
	tests := []struct {
		crit, world float64
		want        uint64
		ok          bool
	}{
		{60, 15, 4, true}, {15, 15, 1, true}, {60, 14, 0, false}, {0, 15, 0, false}, {60, 0, 0, false}, {15, 60, 0, false},
	}
	for _, tc := range tests {
		got, ok := statusSample{CriticalHz: tc.crit, WorldHz: tc.world}.worldDivisor()
		if got != tc.want || ok != tc.ok {
			t.Errorf("%v/%v: %v %v, want %v %v", tc.crit, tc.world, got, ok, tc.want, tc.ok)
		}
	}
	// A document whose rates give no whole divisor counts as a failed sample.
	g := newDroppedSessionBound(0)
	g.add(0, statusSample{PlayersOnline: 1, CurrentTick: 0, CriticalHz: 60, WorldHz: 14}, 0)
	if g.failed != 1 || g.prevOK {
		t.Errorf("unusable rates were not a failed sample: %+v", g)
	}
}

func TestAdjustedReceivedRatio(t *testing.T) {
	tests := []struct {
		name     string
		received int
		sent     float64
		bound    float64
		want     float64
	}{
		{"no bound is the raw ratio", 940, 1000, 0, 0.94},
		{"bound removed from the denominator", 940, 1000, 60, 1.0},
		{"negative bound clamped to 0", 900, 1000, -5, 0.9},
		{"bound >= sent clamped below sent", 10, 1000, 5000, 10},
		{"nothing sent", 10, 0, 0, 0},
	}
	for _, tc := range tests {
		if got := adjustedReceivedRatio(tc.received, tc.sent, tc.bound); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("%s: ratio = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestDroppedSessionBoundCannotHideLoss: 10 live sessions over a 60 s window at
// 15 Hz (9000 live sends) plus one dropped session the server kept sending to for
// 3 s (45 sends). The bound never takes out more than the dropped session got, so
// a run that lost 11% on its live sessions still reads as frame loss, and a run
// that lost nothing reads as no loss.
func TestDroppedSessionBoundCannotHideLoss(t *testing.T) {
	excess := func(i int) float64 { // samples 20..26: 10.0 s .. 13.0 s
		if i >= 20 && i <= 26 {
			return 1
		}
		return 0
	}
	d := feedBound(0, series(121, 30, excess))
	if !d.Applied || d.SnapshotsLowerBound > 45 {
		t.Fatalf("bound %+v exceeds the 45 snapshots the dropped session was sent", d)
	}
	const liveSent, droppedSent = 9000.0, 45.0
	for _, tc := range []struct {
		name     string
		received int
		wantLoss bool
	}{
		{"lossy on the live sessions", 8000, true},
		{"no loss on the live sessions", 9000, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := ClientStats{SnapshotsTotal: tc.received, DroppedSessions: d}
			reconcile(&c, &ServerStats{SnapshotsSent: liveSent + droppedSent})
			if live := float64(tc.received) / liveSent; c.SnapshotsReceivedRatio > round4(live)+1e-9 {
				t.Errorf("adjusted ratio %v above the live sessions' ratio %v", c.SnapshotsReceivedRatio, live)
			}
			res := &Result{Client: c}
			res.Client.PlayersRequested, res.Client.PlayersJoined = 1, 1
			if v := Evaluate(res); v.NoFrameLoss == tc.wantLoss {
				t.Errorf("ratio %v: NoFrameLoss = %v", c.SnapshotsReceivedRatio, v.NoFrameLoss)
			}
		})
	}
}

func TestReconcileChurnAdjustsOnlyWhenApplied(t *testing.T) {
	// Without churn: raw and ratio are the same number, as before.
	plain := ClientStats{SnapshotsTotal: 940}
	reconcile(&plain, &ServerStats{SnapshotsSent: 1000})
	if plain.SnapshotsReceivedRatio != 0.94 || plain.SnapshotsReceivedRatioRaw != 0.94 || plain.DroppedSessions != nil {
		t.Errorf("no churn: %+v", plain)
	}
	// With churn and an applied bound: the verdict ratio excludes it, raw keeps the
	// old definition.
	churned := ClientStats{SnapshotsTotal: 940, DroppedSessions: &DroppedSessionStats{SnapshotsLowerBound: 50, Applied: true}}
	reconcile(&churned, &ServerStats{SnapshotsSent: 1000})
	if churned.SnapshotsReceivedRatioRaw != 0.94 || churned.SnapshotsReceivedRatio != round4(940.0/950.0) {
		t.Errorf("churn: raw %v ratio %v", churned.SnapshotsReceivedRatioRaw, churned.SnapshotsReceivedRatio)
	}
	res := &Result{Client: churned}
	res.Client.PlayersRequested, res.Client.PlayersJoined = 1, 1
	if v := Evaluate(res); !v.NoFrameLoss {
		t.Errorf("adjusted ratio %v judged as frame loss", res.Client.SnapshotsReceivedRatio)
	}
	// With churn but the coverage gate closed: the ratio stays the raw one.
	gated := ClientStats{SnapshotsTotal: 940, DroppedSessions: &DroppedSessionStats{SnapshotsLowerBound: 50,
		NotAppliedReason: "3/21 /status samples failed (more than 10%)"}}
	reconcile(&gated, &ServerStats{SnapshotsSent: 1000})
	if gated.SnapshotsReceivedRatio != 0.94 || gated.SnapshotsReceivedRatioRaw != 0.94 {
		t.Errorf("not applied: raw %v ratio %v", gated.SnapshotsReceivedRatioRaw, gated.SnapshotsReceivedRatio)
	}
	res.Client = gated
	res.Client.PlayersRequested, res.Client.PlayersJoined = 1, 1
	if v := Evaluate(res); v.NoFrameLoss {
		t.Error("a not-applied adjustment must leave raw 0.94 reading as frame loss")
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
	for _, absent := range []string{`"dropped_sessions"`, `"churn"`, `snapshots_to_dropped_sessions_lower_bound`} {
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
