package load

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/shared/messages"
)

func TestChurnJudgeHoldMarginRoundsAtRecordedHz(t *testing.T) {
	if got := churnJudgeHoldMarginTicks(60); got != 6 {
		t.Fatalf("60 Hz margin = %v ticks, want 6", got)
	}
	if got := churnJudgeHoldMarginTicks(50); got != 5 {
		t.Fatalf("50 Hz margin = %v ticks, want 5", got)
	}
}

func TestChurnJudgementSummaryAccountsForExplainedDamage(t *testing.T) {
	var out bytes.Buffer
	WriteChurnJudgement(&out, &ChurnJudgement{
		SampleCount: 3, Drops: 3, Evaluated: 3,
		DamagedBeforeHold: 3, DamagedRestored: 1,
		ExplainedByPostResumeDamage: 1, DamagedNotRestored: 1,
	})
	if !strings.Contains(out.String(), "damaged_before_hold 3 (restored 1 / explained 1 / not restored 1)") {
		t.Fatalf("summary does not account for explained damage:\n%s", out.String())
	}
}

func TestChurnEventRecorderDeduplicatesDifferentSourceVisibility(t *testing.T) {
	for _, hits := range []int{1, 2} {
		for _, knownFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("hits=%d/known_first=%v", hits, knownFirst), func(t *testing.T) {
				a := newChurnAccounting()
				a.registerEventUser("victim")
				known := messages.SnapshotMessage{Full: true, Tick: 42,
					Entities: []messages.EntitySnapshot{{ID: "victim", Handle: 1}, {ID: "enemy1", Handle: 2}, {ID: "enemy2", Handle: 3}}}
				unknown := messages.SnapshotMessage{Full: true, Tick: 42,
					Entities: []messages.EntitySnapshot{{ID: "victim", Handle: 1}}}
				for i := 0; i < hits; i++ {
					known.Events = append(known.Events, messages.GameEvent{Type: messages.GameEventDamage, Target: 1, Source: uint32(i + 2), Amount: 1})
					unknown.Events = append(unknown.Events, messages.GameEvent{Type: messages.GameEventDamage, Target: 1, Amount: 1})
				}
				var knownDecoder, unknownDecoder churnEventDecoder
				firstObserver := "unknown"
				if knownFirst {
					firstObserver = "known"
					knownDecoder.observe(a, "known", known)
					unknownDecoder.observe(a, "unknown", unknown)
				} else {
					unknownDecoder.observe(a, "unknown", unknown)
					knownDecoder.observe(a, "known", known)
				}
				st := a.snapshot()
				if len(st.Events) != hits || st.EventsObserved != uint64(2*hits) {
					t.Fatalf("events=%+v observed=%d, want %d unique hits and %d observations", st.Events, st.EventsObserved, hits, 2*hits)
				}
				for i, e := range st.Events {
					if e.SourceID != fmt.Sprintf("enemy%d", i+1) || e.Ordinal != i || e.ObserverID != firstObserver {
						t.Fatalf("event %d: %+v", i, e)
					}
				}
			})
		}
	}
}

func TestChurnRecordersDisabledWithoutAccounting(t *testing.T) {
	var a *churnAccounting
	var decoder churnEventDecoder
	snap := messages.SnapshotMessage{
		Full: true, Tick: 42,
		Entities: []messages.EntitySnapshot{{ID: "victim", Handle: 1}},
		Events:   []messages.GameEvent{{Type: messages.GameEventDamage, Target: 1, Amount: 1}},
	}
	allocations := testing.AllocsPerRun(100, func() {
		decoder.observe(a, "observer", snap)
		a.observeCoverage("observer", nil, snap.Tick, 4)
		a.registerEventUser("victim")
	})
	if allocations != 0 {
		t.Fatalf("disabled recorders allocate %g times per call, want 0", allocations)
	}
	if decoder.handles != nil || decoder.ordinals != nil {
		t.Fatal("disabled event recorder initialized its maps")
	}
}

func TestChurnEventRecorder(t *testing.T) {
	for _, tc := range []struct {
		name   string
		full   bool
		target string
		want   int
	}{
		{"delta bindings", false, "victim", 2},
		{"keyframe resets bindings", true, "other", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newChurnAccounting()
			a.registerEventUser("victim")
			var first, second churnEventDecoder
			intro := messages.SnapshotMessage{Full: true, Entities: []messages.EntitySnapshot{{ID: "victim", Handle: 1}, {ID: "enemy", Handle: 2}}}
			first.observe(a, "observer1", intro)
			second.observe(a, "observer2", intro)
			s := messages.SnapshotMessage{Tick: 42, Full: tc.full, Events: []messages.GameEvent{
				{Type: messages.GameEventDamage, Target: 1, Source: 2, Amount: 1},
				{Type: messages.GameEventDamage, Target: 1, Source: 2, Amount: 1},
			}}
			if tc.full {
				s.Entities = []messages.EntitySnapshot{{ID: tc.target, Handle: 1}}
			}
			first.observe(a, "observer1", s)
			second.observe(a, "observer2", s)
			st := a.snapshot()
			if len(st.Events) != tc.want || st.EventsObserved != uint64(tc.want*2) {
				t.Fatalf("events=%+v observed=%d", st.Events, st.EventsObserved)
			}
			if tc.want > 0 && (st.Events[1].Ordinal != 1 || st.Events[0].SourceID != "enemy") {
				t.Fatalf("events=%+v", st.Events)
			}
		})
	}
}

func TestChurnObserverCoverage(t *testing.T) {
	a := newChurnAccounting()
	a.registerEventUser("victim")
	s := messages.NewSnapshotState()
	s.Entities["victim"] = messages.EntitySnapshot{ID: "victim"}
	a.observeCoverage("victim", s, 10, 4)
	if len(a.snapshot().ObserverCoverage) != 0 {
		t.Fatal("victim counted as its own observer")
	}
	for _, tick := range []uint64{10, 18, 14, 30, 10} {
		a.observeCoverage("other", s, tick, 4)
	}
	r := a.snapshot().ObserverCoverage["victim"]
	if len(r) != 2 || r[0] != (ChurnCoverageRange{Start: 10, End: 18}) || r[1].Start != 30 {
		t.Fatalf("ranges=%+v", r)
	}
}
