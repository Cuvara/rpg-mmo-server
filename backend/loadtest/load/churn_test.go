package load

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/messages"
)

// churnBaseConfig is a Config that passes Validate with churn off.
func churnBaseConfig() Config {
	return Config{
		JWTSecret: "secret",
		Players:   4,
		TickRate:  15,
		Duration:  time.Second,
		Timeout:   time.Second,
		AuthMode:  AuthPresigned,
		Movement:  MovementStill,
		JoinMode:  JoinGateway,
		ChurnMode: ChurnAbrupt,
	}
}

func TestChurnConfigValidation(t *testing.T) {
	on := func(mut func(*Config)) Config {
		c := churnBaseConfig()
		c.ChurnInterval = 2 * time.Second
		c.ChurnOffline = 5 * time.Second
		c.ChurnHold = 30 * time.Second
		mut(&c)
		return c
	}
	tests := []struct {
		name    string
		cfg     Config
		wantErr string // substring; "" = valid
	}{
		{"off is valid and ignores the other knobs", func() Config {
			c := churnBaseConfig()
			c.ChurnOffline, c.ChurnHold, c.ChurnMode = 0, 0, "bogus"
			return c
		}(), ""},
		{"negative interval", on(func(c *Config) { c.ChurnInterval = -time.Second }), "churn-interval"},
		{"valid abrupt", on(func(c *Config) {}), ""},
		{"valid graceful", on(func(c *Config) { c.ChurnMode = ChurnGraceful }), ""},
		{"bad mode", on(func(c *Config) { c.ChurnMode = "polite" }), "churn-mode"},
		{"zero offline", on(func(c *Config) { c.ChurnOffline = 0 }), "churn-offline"},
		{"zero hold", on(func(c *Config) { c.ChurnHold = 0 }), "churn-hold"},
		{"offline equal to hold", on(func(c *Config) { c.ChurnOffline = c.ChurnHold }), "shorter than the hold window"},
		{"offline past hold", on(func(c *Config) { c.ChurnOffline = 45 * time.Second }), "shorter than the hold window"},
		{"offline just inside hold", on(func(c *Config) { c.ChurnOffline = 29 * time.Second }), ""},
		{"dungeon hold admits a longer offline", on(func(c *Config) {
			c.ChurnHold, c.ChurnOffline = 60*time.Second, 45*time.Second
		}), ""},
		{"negative tolerance", on(func(c *Config) { c.ChurnPosTolerance = -1 }), "churn-pos-tolerance"},
		{"explicit tolerance", on(func(c *Config) { c.ChurnPosTolerance = 2.5 }), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("Validate() = %v, want nil", err)
			case tc.wantErr != "" && err == nil:
				t.Fatalf("Validate() = nil, want error containing %q", tc.wantErr)
			case tc.wantErr != "" && !strings.Contains(err.Error(), tc.wantErr):
				t.Fatalf("Validate() = %q, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

func TestChurnFlagsAndDefaults(t *testing.T) {
	getenv := func(k string) string {
		if k == "JWT_SECRET" {
			return "secret"
		}
		return ""
	}

	// No churn flag: off, and the churn defaults are the documented ones.
	cfg, err := LoadConfig(getenv, nil)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.ChurnEnabled() || cfg.ChurnInterval != 0 {
		t.Errorf("churn must default to off, got interval %s", cfg.ChurnInterval)
	}
	if cfg.ChurnOffline != 5*time.Second || cfg.ChurnMode != ChurnAbrupt || cfg.ChurnHold != 30*time.Second || cfg.ChurnPosTolerance != 0 {
		t.Errorf("churn defaults = offline %s mode %q hold %s tol %g", cfg.ChurnOffline, cfg.ChurnMode, cfg.ChurnHold, cfg.ChurnPosTolerance)
	}

	cfg, err = LoadConfig(getenv, []string{
		"-churn-interval", "3s", "-churn-offline", "7s", "-churn-mode", "graceful",
		"-churn-hold", "60s", "-churn-pos-tolerance", "1.5",
	})
	if err != nil {
		t.Fatalf("LoadConfig with churn flags: %v", err)
	}
	if !cfg.ChurnEnabled() || cfg.ChurnInterval != 3*time.Second || cfg.ChurnOffline != 7*time.Second ||
		cfg.ChurnMode != ChurnGraceful || cfg.ChurnHold != 60*time.Second || cfg.ChurnPosTolerance != 1.5 {
		t.Errorf("churn flags not applied: %+v", cfg)
	}

	// Validation runs through LoadConfig too.
	if _, err := LoadConfig(getenv, []string{"-churn-interval", "3s", "-churn-offline", "30s"}); err == nil {
		t.Error("LoadConfig accepted an offline period equal to the default hold window")
	}
}

func TestChurnSchedulerOrder(t *testing.T) {
	type step struct {
		ready   []int // bots reported Ready before the pick
		wantIdx int
		wantOK  bool
	}
	tests := []struct {
		name  string
		n     int
		steps []step
	}{
		{"nobody ready: nothing to drop", 3, []step{{nil, 0, false}}},
		{"round robin over ready bots", 3, []step{
			{[]int{0, 1, 2}, 0, true},
			{nil, 1, true},
			{nil, 2, true},
			{nil, 0, false}, // all busy: never an overlapping drop
		}},
		{"a bot released late is picked when its turn comes round", 3, []step{
			{[]int{0, 1, 2}, 0, true},
			{[]int{0}, 1, true}, // 0 is idle again, but the cursor moved on
			{nil, 2, true},
			{nil, 0, true},
			{nil, 0, false},
		}},
		{"skips busy bots", 4, []step{
			{[]int{1, 3}, 1, true},
			{nil, 3, true},
			{nil, 0, false},
		}},
		{"a bot that never joined is never picked", 3, []step{
			{[]int{0, 2}, 0, true},
			{nil, 2, true},
			{nil, 0, false},
		}},
		{"out of range ready is ignored", 2, []step{
			{[]int{-1, 5}, 0, false},
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := newChurnScheduler(tc.n)
			for i, st := range tc.steps {
				for _, r := range st.ready {
					s.Ready(r)
				}
				idx, ok := s.Pick()
				if ok != st.wantOK || (ok && idx != st.wantIdx) {
					t.Fatalf("step %d: Pick() = (%d, %v), want (%d, %v)", i, idx, ok, st.wantIdx, st.wantOK)
				}
			}
		})
	}
}

// TestChurnSchedulerNeverDropsABotTwiceAtOnce hammers Pick from many goroutines:
// each bot may be handed out once until it is Ready again.
func TestChurnSchedulerNeverDropsABotTwiceAtOnce(t *testing.T) {
	const n = 16
	s := newChurnScheduler(n)
	for i := 0; i < n; i++ {
		s.Ready(i)
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		seen = map[int]int{}
	)
	for g := 0; g < 64; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if idx, ok := s.Pick(); ok {
				mu.Lock()
				seen[idx]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(seen) != n {
		t.Errorf("%d distinct bots picked, want %d", len(seen), n)
	}
	for idx, c := range seen {
		if c != 1 {
			t.Errorf("bot %d picked %d times while busy, want 1", idx, c)
		}
	}
}

func TestChurnDispatchOrdersTheBotAndCountsSkips(t *testing.T) {
	cfg := churnBaseConfig()
	cfg.Players = 2
	cfg.ChurnInterval = time.Second
	c := newChurnShared(cfg, ServerRates{CriticalHz: 60, WorldHz: 15})

	c.dispatch() // nobody is ready yet
	if got := c.acct.snapshot().SkippedNoIdleBot; got != 1 {
		t.Fatalf("skipped = %d, want 1", got)
	}
	c.sched.Ready(1)
	c.dispatch()
	select {
	case <-c.drop[1]:
	default:
		t.Fatal("bot 1 was picked but received no drop order")
	}
	select {
	case <-c.drop[0]:
		t.Fatal("bot 0 was never ready and must not receive an order")
	default:
	}
	c.dispatch() // bot 1 is busy again
	if got := c.acct.snapshot().SkippedNoIdleBot; got != 2 {
		t.Fatalf("skipped = %d, want 2", got)
	}
}

func TestChurnScheduleStopsWithItsContext(t *testing.T) {
	cfg := churnBaseConfig()
	cfg.Players = 1
	cfg.ChurnInterval = 5 * time.Millisecond
	c := newChurnShared(cfg, ServerRates{})
	c.sched.Ready(0)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.schedule(ctx); close(done) }()
	select {
	case <-c.drop[0]:
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler issued no drop order")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler did not stop when its context was cancelled")
	}
}

func TestChurnDrain(t *testing.T) {
	c := newChurnShared(Config{Players: 1, ChurnInterval: time.Second}, ServerRates{})
	start := time.Now()
	c.drain(context.Background(), time.Second)
	if time.Since(start) > 500*time.Millisecond {
		t.Errorf("drain with nothing in flight took %s", time.Since(start))
	}

	c.acct.dropped()
	go func() { time.Sleep(120 * time.Millisecond); c.acct.finished() }()
	c.drain(context.Background(), 5*time.Second)
	if c.acct.inFlight() != 0 {
		t.Errorf("drain returned with %d cycle(s) in flight", c.acct.inFlight())
	}

	c.acct.dropped() // never finished
	start = time.Now()
	c.drain(context.Background(), 150*time.Millisecond)
	if d := time.Since(start); d < 100*time.Millisecond || d > time.Second {
		t.Errorf("drain with a stuck cycle returned after %s, want about its 150ms bound", d)
	}
}

func mkObs(id string, x, y float32, hp int) entityObs {
	return entityObs{OK: true, ID: id, X: x, Y: y, HP: hp, Speed: 5}
}

func TestCompareContinuity(t *testing.T) {
	before := mkObs("lt-1", 10, 20, 80)
	tests := []struct {
		name                 string
		after                entityObs
		tol                  float64
		entity, position, hp bool
		wantDistance         float64
		wantPass             bool
	}{
		{"identical", mkObs("lt-1", 10, 20, 80), 1, true, true, true, 0, true},
		{"moved inside tolerance", mkObs("lt-1", 10.6, 20.8, 80), 1, true, true, true, 1, true},
		{"moved exactly the tolerance", mkObs("lt-1", 13, 24, 80), 5, true, true, true, 5, true},
		{"moved past tolerance", mkObs("lt-1", 13, 24.5, 80), 5, true, false, true, math.Hypot(3, 4.5), false},
		{"hp dropped", mkObs("lt-1", 10, 20, 79), 1, true, true, false, 0, false},
		{"hp gained", mkObs("lt-1", 10, 20, 81), 1, true, true, false, 0, false},
		{"different entity id", mkObs("lt-2", 10, 20, 80), 1, false, false, false, 0, false},
		{"entity absent fails all three", entityObs{}, 1, false, false, false, math.NaN(), false},
		{"position and hp both wrong", mkObs("lt-1", 50, 50, 1), 1, true, false, false, math.Hypot(40, 30), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := CompareContinuity(before, tc.after, tc.tol)
			if got.EntityOK != tc.entity || got.PositionOK != tc.position || got.HPOK != tc.hp {
				t.Fatalf("entity/position/hp = %v/%v/%v, want %v/%v/%v",
					got.EntityOK, got.PositionOK, got.HPOK, tc.entity, tc.position, tc.hp)
			}
			if got.Pass() != tc.wantPass {
				t.Errorf("Pass() = %v, want %v", got.Pass(), tc.wantPass)
			}
			if math.IsNaN(tc.wantDistance) {
				if !math.IsNaN(got.Distance) {
					t.Errorf("Distance = %v, want NaN for an absent entity", got.Distance)
				}
			} else if math.Abs(got.Distance-tc.wantDistance) > 1e-4 {
				t.Errorf("Distance = %v, want %v", got.Distance, tc.wantDistance)
			}
			if got.HPBefore != 80 || got.HPAfter != tc.after.HP {
				t.Errorf("hp before/after = %d/%d", got.HPBefore, got.HPAfter)
			}
		})
	}
}

func TestPositionTolerance(t *testing.T) {
	snap := 66667 * time.Microsecond // 1/15 s
	in := 66667 * time.Microsecond
	want := 5*(snap+in+serverInputCoast).Seconds() + positionEpsilon

	if got := PositionTolerance(5, snap, in); math.Abs(got-want) > 1e-9 {
		t.Errorf("PositionTolerance(5) = %v, want %v", got, want)
	}
	// Speed absent from the snapshot falls back to ServerDefaults.DefaultPlayerSpeed.
	if got, def := PositionTolerance(0, snap, in), PositionTolerance(defaultPlayerSpeed, snap, in); got != def {
		t.Errorf("PositionTolerance(0) = %v, want the default-speed value %v", got, def)
	}
	// Faster entity, longer snapshot period: strictly larger.
	if !(PositionTolerance(10, snap, in) > PositionTolerance(5, snap, in)) {
		t.Error("tolerance must grow with speed")
	}
	if !(PositionTolerance(5, 4*snap, in) > PositionTolerance(5, snap, in)) {
		t.Error("tolerance must grow with the snapshot period")
	}
	// A standing entity still gets the rounding epsilon and nothing else of its own.
	if got := PositionTolerance(0.0001, 0, 0); got < positionEpsilon {
		t.Errorf("tolerance %v below epsilon", got)
	}
}

func TestChurnSharedToleranceHonoursTheOverride(t *testing.T) {
	cfg := churnBaseConfig()
	c := newChurnShared(cfg, ServerRates{CriticalHz: 60, WorldHz: 15})
	derived := c.tolerance(5)
	if want := PositionTolerance(5, time.Second/15, cfg.InputInterval()); math.Abs(derived-want) > 1e-9 {
		t.Errorf("derived tolerance %v, want %v", derived, want)
	}
	cfg.ChurnPosTolerance = 0.25
	c = newChurnShared(cfg, ServerRates{CriticalHz: 60, WorldHz: 15})
	if got := c.tolerance(5); got != 0.25 {
		t.Errorf("explicit tolerance = %v, want 0.25", got)
	}
}

func keyframeSnap(tick uint64, ents ...messages.EntitySnapshot) messages.SnapshotMessage {
	return messages.SnapshotMessage{Tick: tick, Full: true, Entities: ents}
}

func deltaSnap(tick uint64, ents ...messages.EntitySnapshot) messages.SnapshotMessage {
	return messages.SnapshotMessage{Tick: tick, Entities: ents}
}

func mkEnt(id string, x, y float32, hp int) messages.EntitySnapshot {
	return messages.EntitySnapshot{ID: id, Type: "player", X: x, Y: y, HP: hp, MaxHP: 100, Speed: 5}
}

func TestChurnTracker(t *testing.T) {
	const me = "lt-run-00001"
	tr := newChurnTracker(me)
	state := messages.NewSnapshotState()
	apply := func(s messages.SnapshotMessage) {
		t.Helper()
		if err := state.Apply(s); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		tr.observe(state, s.Full, s.Tick, 0, time.Now())
	}

	if _, ok := tr.lastObs(); ok {
		t.Fatal("lastObs before any snapshot must report none")
	}

	// A snapshot that does not carry the bot's entity leaves "none".
	apply(keyframeSnap(1, mkEnt("someone-else", 1, 1, 100)))
	if _, ok := tr.lastObs(); ok {
		t.Fatal("lastObs reported an entity that is not the bot's own")
	}

	apply(keyframeSnap(2, mkEnt(me, 3, 4, 90), mkEnt("someone-else", 1, 1, 100)))
	apply(deltaSnap(3, mkEnt(me, 3.5, 4, 90)))
	last, ok := tr.lastObs()
	if !ok || last.ID != me || last.X != 3.5 || last.Y != 4 || last.HP != 90 || last.Tick != 3 {
		t.Fatalf("lastObs = %+v ok=%v", last, ok)
	}
	select {
	case r := <-tr.result:
		t.Fatalf("unarmed tracker produced a result: %+v", r)
	default:
	}

	// Armed: deltas are ignored, the first keyframe is judged and reported once.
	before := last
	tr.arm(before)
	if !tr.isArmed() {
		t.Fatal("arm did not arm")
	}
	apply(deltaSnap(4, mkEnt(me, 9, 9, 10)))
	if !tr.isArmed() {
		t.Fatal("a delta must not satisfy the wait for a keyframe")
	}
	if l, _ := tr.lastObs(); l.X != 3.5 {
		t.Errorf("a delta seen while armed moved lastObs to %+v", l)
	}
	at := time.Now()
	state.Apply(keyframeSnap(5, mkEnt(me, 3.5, 4, 90)))
	tr.observe(state, true, 5, 0, at)
	if tr.isArmed() {
		t.Fatal("tracker still armed after the keyframe")
	}
	select {
	case r := <-tr.result:
		if r.Before != before || !r.After.OK || r.After.X != 3.5 || r.After.HP != 90 || !r.At.Equal(at) {
			t.Fatalf("result = %+v", r)
		}
	default:
		t.Fatal("no result after the first keyframe")
	}
	// ...and only once.
	apply(keyframeSnap(6, mkEnt(me, 3.5, 4, 90)))
	select {
	case r := <-tr.result:
		t.Fatalf("a second result for one arming: %+v", r)
	default:
	}

	// A keyframe without the bot's entity is a result with After.OK == false.
	tr.arm(before)
	apply(keyframeSnap(7, mkEnt("someone-else", 1, 1, 100)))
	r := <-tr.result
	if r.After.OK {
		t.Errorf("absent entity reported as present: %+v", r.After)
	}
	if got := CompareContinuity(r.Before, r.After, 10); got.Pass() {
		t.Error("absent entity passed the continuity comparison")
	}

	// Disarm abandons a wait without a result.
	tr.arm(before)
	tr.disarm()
	if tr.isArmed() {
		t.Error("disarm left the tracker armed")
	}
}

func TestChurnAccountingAndVerdict(t *testing.T) {
	good := ChurnStats{
		Drops: 4, RejoinsAttempted: 4, RejoinsSucceeded: 4,
		ContinuityChecked: 4, ContinuityPass: 4,
		EntityPass: 4, PositionPass: 4, HPPass: 4,
		ScrapeOK: true, StatusOK: true, Settled: true,
	}
	with := func(mut func(*ChurnStats)) ChurnStats { s := good; mut(&s); return s }
	tests := []struct {
		name       string
		st         ChurnStats
		wantPass   bool
		wantReason string
	}{
		{"clean run", good, true, ""},
		{"no drops", with(func(s *ChurnStats) { *s = ChurnStats{ScrapeOK: true, StatusOK: true, Settled: true} }), false, "no drops"},
		{"a rejoin failed", with(func(s *ChurnStats) {
			s.RejoinsSucceeded = 3
			s.Failures = map[string]int{churnFailJoin: 1}
		}), false, "3/4 rejoins"},
		{"cycle cut off", with(func(s *ChurnStats) { s.Aborted = 1 }), false, "cut off"},
		{"no baseline", with(func(s *ChurnStats) { s.NoBaseline = 1 }), false, "no baseline"},
		{"position out of tolerance", with(func(s *ChurnStats) {
			s.ContinuityPass, s.PositionPass = 3, 3
			s.Failures = map[string]int{"position_out_of_tolerance": 1}
		}), false, "continuity 3/4"},
		{"failure without a rejoin failure", with(func(s *ChurnStats) {
			s.Failures = map[string]int{churnFailSessionLost: 1}
		}), false, "failed cycle"},
		{"did not settle", with(func(s *ChurnStats) { s.Settled = false; s.NonEnemyEntitiesEnd = 7; s.NonEnemyEntitiesStart = 2 }), false, "non-enemy entities 7 (baseline 2)"},
		{"not scraped", with(func(s *ChurnStats) { s.ScrapeOK = false }), false, "not scraped"},
		{"/status unreadable", with(func(s *ChurnStats) {
			s.StatusOK, s.Settled, s.StatusError = false, false, "end: status HTTP 503"
		}), false, "/status was not read (end: status HTTP 503)"},
		{"every sample damaged", with(func(s *ChurnStats) {
			s.ContinuityChecked, s.ContinuityPass, s.EntityPass, s.PositionPass, s.HPPass = 0, 0, 0, 0, 0
			s.DamagedBeforeHold, s.DamagedRestored = 4, 4
		}), false, "no clean continuity sample"},
		{"damaged and restored beside clean passes", with(func(s *ChurnStats) {
			s.DamagedBeforeHold, s.DamagedRestored = 2, 2
		}), true, ""},
		{"damaged and not restored", with(func(s *ChurnStats) {
			s.DamagedBeforeHold, s.DamagedNotRestored = 1, 1
			s.Failures = map[string]int{churnFailHoldNotRestored: 1}
		}), false, "1/1 damaged_before_hold sample(s) not restored"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pass, reason := churnVerdict(&tc.st)
			if pass != tc.wantPass {
				t.Fatalf("pass = %v (%s), want %v", pass, reason, tc.wantPass)
			}
			if !strings.Contains(reason, tc.wantReason) {
				t.Errorf("reason = %q, want it to contain %q", reason, tc.wantReason)
			}
		})
	}
}

func TestChurnAccountingCounts(t *testing.T) {
	a := newChurnAccounting()
	pass := Continuity{EntityOK: true, PositionOK: true, HPOK: true, Distance: 0.4, Tolerance: 2}
	posFail := Continuity{EntityOK: true, PositionOK: false, HPOK: true, Distance: 7, Tolerance: 2}
	hpFail := Continuity{EntityOK: true, PositionOK: true, HPOK: false, Distance: 1, Tolerance: 3}
	gone := Continuity{Distance: math.NaN(), Tolerance: 2}

	for i := 0; i < 4; i++ {
		a.dropped()
		a.rejoinAttempted()
	}
	a.joined(6*time.Second, time.Second, 30*time.Second)
	a.joined(7*time.Second, 2*time.Second, 30*time.Second)
	a.joined(31*time.Second, 3*time.Second, 30*time.Second) // after the hold window
	a.joined(8*time.Second, 4*time.Second, 30*time.Second)
	a.checked(pass, 6100*time.Millisecond)
	a.checked(posFail, 7100*time.Millisecond)
	a.checked(hpFail, 31100*time.Millisecond)
	a.checked(gone, 8100*time.Millisecond)
	for i := 0; i < 4; i++ {
		a.finished()
	}
	a.finished() // extra finish never goes negative
	a.failure("position_out_of_tolerance", "x")
	for i := 0; i < 9; i++ {
		a.failure("hp_changed", "detail")
	}

	st := a.snapshot()
	check := func(name string, got, want int) {
		t.Helper()
		if got != want {
			t.Errorf("%s = %d, want %d", name, got, want)
		}
	}
	check("drops", st.Drops, 4)
	check("rejoins attempted", st.RejoinsAttempted, 4)
	check("rejoins succeeded", st.RejoinsSucceeded, 4)
	check("rejoins after hold", st.RejoinsAfterHold, 1)
	check("continuity checked", st.ContinuityChecked, 4)
	check("continuity pass", st.ContinuityPass, 1)
	check("entity pass", st.EntityPass, 3)
	check("entity fail", st.EntityFail, 1)
	check("position pass", st.PositionPass, 2)
	check("position fail", st.PositionFail, 2)
	check("hp pass", st.HPPass, 2)
	check("hp fail", st.HPFail, 2)
	check("in flight", a.inFlight(), 0)
	check("failures kept", len(st.SampleFailures), 5)
	if st.MaxPositionDistance != 7 {
		t.Errorf("max position distance = %v, want 7", st.MaxPositionDistance)
	}
	if st.PosTolUnit != 3 {
		t.Errorf("largest tolerance applied = %v, want 3", st.PosTolUnit)
	}
	if st.JoinLatency.Count != 4 || st.JoinLatency.Max != 31000 || st.FirstSnapshotLatency.Count != 4 || st.RejoinJoinLatency.Max != 4000 {
		t.Errorf("latency dists = %+v / %+v / %+v", st.JoinLatency, st.FirstSnapshotLatency, st.RejoinJoinLatency)
	}
	if st.Failures["hp_changed"] != 9 || st.Failures["position_out_of_tolerance"] != 1 {
		t.Errorf("failures = %v", st.Failures)
	}
	// The snapshot is a copy: later writes do not leak into it.
	a.failure("hp_changed", "later")
	if st.Failures["hp_changed"] != 9 {
		t.Error("snapshot shares its failures map with the live tally")
	}
}

func TestBackAtBaseline(t *testing.T) {
	// /status view: s(entities, enemies_alive, players_online).
	s := func(ents, enemies, players float64) churnServerView {
		return churnServerView{}.withStatus(statusCounts{Entities: ents, EnemiesAlive: enemies, PlayersOnline: players}, nil)
	}
	// Idle map before the ramp: 6 enemies, nothing else.
	start := s(6, 6, 0)
	unread := churnServerView{}.withStatus(statusCounts{}, errTest)
	tests := []struct {
		name  string
		start churnServerView
		now   churnServerView
		want  bool
	}{
		{"equal", start, s(6, 6, 0), true},
		// #546: the enemy population grew to its budget and is still decaying,
		// raw entities are far above the start, no player entity is left.
		{"enemies decaying above the start, no leaked player", start, s(240, 240, 0), true},
		{"a held player entity is left among the enemies", start, s(241, 240, 0), false},
		{"a player is left online", start, s(7, 6, 1), false},
		{"below", start, s(3, 3, 0), true},
		{"raw /metrics entities do not decide", start, func() churnServerView {
			v := s(6, 6, 0)
			v.Entities, v.KCPSessions = 300, 2
			return v
		}(), true},
		{"/status unread at the end", start, unread, false},
		{"/status unread at the start", unread, s(6, 6, 0), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := backAtBaseline(tc.start, tc.now); got != tc.want {
				t.Errorf("backAtBaseline = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestViewOfReadsTheNamedFamilies(t *testing.T) {
	gs := scrapeText("gameserver_entities 12\ngameserver_players_online 10\ngameserver_kcp_sessions 9\n", time.Now())
	gw := scrapeText("gateway_connections_active 4\n", time.Now())
	got := viewOf(gs, gw)
	if got != (churnServerView{Entities: 12, PlayersOnline: 10, KCPSessions: 9, GatewayConns: 4}) {
		t.Errorf("viewOf = %+v", got)
	}
	if got := viewOf(nil, nil); got != (churnServerView{}) {
		t.Errorf("viewOf(nil, nil) = %+v, want zero", got)
	}
}

func TestFinalizeChurn(t *testing.T) {
	cfg := churnBaseConfig()
	cfg.ChurnInterval, cfg.ChurnOffline, cfg.ChurnHold = 2*time.Second, 5*time.Second, 30*time.Second
	st := ChurnStats{Drops: 1, RejoinsAttempted: 1, RejoinsSucceeded: 1, ContinuityChecked: 1, ContinuityPass: 1,
		EntityPass: 1, PositionPass: 1, HPPass: 1}
	start := churnServerView{Entities: 2}.withStatus(statusCounts{Entities: 8, EnemiesAlive: 6}, nil)
	end := churnServerView{Entities: 2}.withStatus(statusCounts{Entities: 202, EnemiesAlive: 200}, nil)
	finalizeChurn(&st, cfg, 2.0116, true, start, end, true, 1500*time.Millisecond, true)
	if !st.Pass || st.Mode != ChurnAbrupt || st.IntervalS != 2 || st.OfflineS != 5 || st.HoldS != 30 {
		t.Errorf("finalizeChurn = %+v", st)
	}
	if st.PosTolUnit != 2.0116 || !st.PosTolDerived || st.SettleSec != 1.5 || st.EntitiesStart != 2 || st.EntitiesEnd != 2 {
		t.Errorf("finalizeChurn fields = %+v", st)
	}
	if !st.StatusOK || st.StatusEntitiesEnd != 202 || st.EnemiesAliveEnd != 200 ||
		st.NonEnemyEntitiesStart != 2 || st.NonEnemyEntitiesEnd != 2 {
		t.Errorf("finalizeChurn /status fields = %+v", st)
	}

	// /status unreadable at the end: FAIL naming /status, never a silent pass.
	st2 := ChurnStats{Drops: 1, RejoinsAttempted: 1, RejoinsSucceeded: 1, ContinuityChecked: 1, ContinuityPass: 1,
		EntityPass: 1, PositionPass: 1, HPPass: 1}
	bad := churnServerView{}.withStatus(statusCounts{}, errTest)
	finalizeChurn(&st2, cfg, 2.0116, true, start, bad, true, time.Second, false)
	if st2.Pass || st2.StatusOK || !strings.Contains(st2.Reason, "/status") || !strings.Contains(st2.StatusError, "end: boom") {
		t.Errorf("unreadable /status: pass=%v status_ok=%v reason=%q error=%q", st2.Pass, st2.StatusOK, st2.Reason, st2.StatusError)
	}
}

func TestChurnReportAndJSON(t *testing.T) {
	plain := &Result{Schema: ResultSchema, RunID: "plain"}
	raw, err := json.Marshal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(`"churn"`)) {
		t.Errorf("a run without churn serialised a churn field: %s", raw)
	}
	var out bytes.Buffer
	WriteChurnReport(&out, []*Result{plain, nil})
	if out.Len() != 0 {
		t.Errorf("WriteChurnReport printed for a run without churn: %q", out.String())
	}

	good := ChurnStats{Mode: ChurnAbrupt, IntervalS: 2, OfflineS: 5, HoldS: 30,
		Drops: 5, RejoinsAttempted: 5, RejoinsSucceeded: 5,
		ContinuityChecked: 5, ContinuityPass: 5, EntityPass: 5, PositionPass: 5, HPPass: 5,
		PosTolUnit: 2.01, PosTolDerived: true, ScrapeOK: true, Settled: true, Pass: true,
		EntitiesStart: 2, EntitiesEnd: 2}
	bad := good
	bad.Pass, bad.Reason = false, "continuity 4/5"
	bad.SampleFailures = []string{"position_out_of_tolerance: x"}
	r1 := &Result{RunID: "good", Churn: &good}
	r2 := &Result{RunID: "bad", Churn: &bad}

	out.Reset()
	WriteChurnReport(&out, []*Result{r1, r2})
	text := out.String()
	for _, want := range []string{
		"run good", "run bad", "drops 5", "rejoins attempted 5", "continuity: 5/5 pass",
		"CHURN PASS", "CHURN FAIL: continuity 4/5", "failure: position_out_of_tolerance: x",
		"entities 2 -> 2", "tolerance 2.010 units derived",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
		}
	}

	raw, err = json.Marshal(r1)
	if err != nil {
		t.Fatal(err)
	}
	var back struct {
		Churn map[string]any `json:"churn"`
	}
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"drops", "rejoins_attempted", "rejoins_succeeded", "continuity_pass",
		"entity_pass", "position_pass", "hp_pass", "join_latency", "first_snapshot_latency",
		"entities_start", "entities_end", "settled_to_baseline", "pass"} {
		if _, ok := back.Churn[key]; !ok {
			t.Errorf("churn JSON lacks %q: %s", key, raw)
		}
	}

	// WriteSummary carries the churn block only when a result has one.
	out.Reset()
	WriteSummary(&out, []*Result{r1})
	if !strings.Contains(out.String(), "--- churn") {
		t.Errorf("WriteSummary dropped the churn report:\n%s", out.String())
	}
	out.Reset()
	WriteSummary(&out, []*Result{plain})
	if strings.Contains(out.String(), "churn") {
		t.Errorf("WriteSummary mentions churn for a run without it:\n%s", out.String())
	}
}

// TestChurnDropSessionResetsTheConnectionState covers what a rejoin starts from:
// no sockets, no sealed sessions, identity kept.
func TestChurnDropSessionResetsTheConnectionState(t *testing.T) {
	for _, graceful := range []bool{false, true} {
		p := &player{userID: "lt-x-00000", gwJWT: "jwt", cfg: Config{Timeout: time.Second}}
		p.dropSession(graceful) // no sockets: must not panic
		if p.gsConn != nil || p.gwConn != nil || p.gsRead != nil || p.gwRead != nil ||
			p.sealedIn != nil || p.sealedOut != nil {
			t.Errorf("graceful=%v: connection state not reset: %+v", graceful, p)
		}
		if p.userID != "lt-x-00000" || p.gwJWT != "jwt" {
			t.Errorf("graceful=%v: identity lost across a drop", graceful)
		}
	}
}

func TestChurnContinuityReasons(t *testing.T) {
	tests := []struct {
		c    Continuity
		want string
	}{
		{Continuity{}, "entity_changed"},
		{Continuity{EntityOK: true}, "position_out_of_tolerance"},
		{Continuity{EntityOK: true, PositionOK: true}, "hp_changed"},
	}
	for _, tc := range tests {
		if got := continuityReason(tc.c); got != tc.want {
			t.Errorf("continuityReason(%+v) = %q, want %q", tc.c, got, tc.want)
		}
	}
	d := continuityDetail(Continuity{Distance: 3, Tolerance: 2, HPBefore: 5, HPAfter: 4, EntityOK: true},
		rejoinCheck{Before: entityObs{ID: "a"}, After: entityObs{OK: true, ID: "a"}})
	if !strings.Contains(d, "distance 3.000") || !strings.Contains(d, "hp 5 -> 4") {
		t.Errorf("continuityDetail = %q", d)
	}
	if d := continuityDetail(Continuity{}, rejoinCheck{Before: entityObs{ID: "a"}}); !strings.Contains(d, "absent") {
		t.Errorf("continuityDetail for an absent entity = %q", d)
	}
}
