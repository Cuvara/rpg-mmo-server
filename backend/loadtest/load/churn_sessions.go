package load

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"time"
)

// Snapshots the server enqueued to sessions a churn bot had already dropped.
//
// An abruptly dropped session is still a snapshot viewer on the server until its
// dead-link check fires, so the server's snapshots_sent counter keeps growing for
// a session nobody reads. Counting those in the received ratio reads as frame
// loss on a run where no live session lost a frame (#546). The harness cannot see
// the server's per-session sends, but it can see how many authenticated
// connections the server holds (/status players_online) and how many it holds
// itself; the difference over the server's own ticks bounds the snapshots sent to
// dropped sessions from below. See DroppedSessionStats for the rule and what it
// cannot see.

const (
	// churnSessionSampleInterval is how often the dropped-session sampler reads
	// /status. Short against the few seconds a dropped session lingers, long enough
	// that 120 requests a minute stay negligible next to the server's own work.
	churnSessionSampleInterval = 500 * time.Millisecond

	// churnSampleMaxFailedFrac is the largest share of failed /status samples with
	// which the dropped-session adjustment is still applied. Above it the sampler
	// saw too little of the window to bound anything, and the received ratio stays
	// the raw one.
	churnSampleMaxFailedFrac = 0.10
	// churnSampleMinCoverage is the smallest share of the sampled window that must
	// lie between two consecutive successful samples for the adjustment to apply.
	churnSampleMinCoverage = 0.90
)

// sessionUp counts one bot game-server session that reached JoinTokenResp OK.
func (c *churnShared) sessionUp() { c.live.Add(1) }

// sessionDown uncounts one, never below zero.
func (c *churnShared) sessionDown() {
	for {
		n := c.live.Load()
		if n <= 0 {
			return
		}
		if c.live.CompareAndSwap(n, n-1) {
			return
		}
	}
}

// markSessionUp records that this bot's current session is counted live.
func (p *player) markSessionUp() {
	if p.churn == nil || p.liveCounted {
		return
	}
	p.liveCounted = true
	p.churn.sessionUp()
}

// markSessionDown uncounts this bot's current session, once.
func (p *player) markSessionDown() {
	if p.churn == nil || !p.liveCounted {
		return
	}
	p.liveCounted = false
	p.churn.sessionDown()
}

// statusSample is the slice of one /status document the dropped-session bound
// reads. All four values come from the same response.
type statusSample struct {
	PlayersOnline float64
	CurrentTick   uint64
	CriticalHz    float64
	WorldHz       float64
}

// worldDivisor is how many base ticks one world tick spans (sim_critical_hz /
// sim_world_hz), ok=false when the document does not state a whole positive
// ratio. The world group runs on every base tick divisible by it (ADR-13).
func (s statusSample) worldDivisor() (uint64, bool) {
	if s.CriticalHz <= 0 || s.WorldHz <= 0 {
		return 0, false
	}
	r := s.CriticalHz / s.WorldHz
	d := math.Round(r)
	if d < 1 || math.Abs(r-d) > 1e-9 {
		return 0, false
	}
	return uint64(d), true
}

// droppedSessionBound accumulates a LOWER bound on the snapshots the server
// enqueued to dropped sessions, from the sequence of /status samples.
//
// For each interval between two CONSECUTIVE successful samples it adds
// min(excess at start, excess at end) x world ticks in the interval, where excess
// is max(0, players_online - baseline - live) and the world ticks are counted off
// the server's own current_tick in the same two /status documents: the world-group
// runs (one snapshot broadcast each) whose base tick lies in (tick_start,
// tick_end]. An interval with a failed sample on either side adds nothing.
//
// Why it is a lower bound: a session counted in the excess at both ends of an
// interval was a viewer for the whole interval unless it left and another one
// arrived in between, which needs a change faster than the sampling interval;
// taking the smaller endpoint can otherwise only under-count. Counting actual
// server ticks rather than configured rate times wall clock cannot over-count a
// server that falls behind. A coarse or failing sampler therefore only
// under-subtracts, and the adjusted ratio cannot exceed the live sessions' ratio
// for that reason.
type droppedSessionBound struct {
	baseline float64

	// The previous attempt, valid only when it succeeded.
	prevOK     bool
	prevAt     time.Duration
	prevExcess float64
	prevTick   uint64
	prevDiv    uint64

	haveAttempt     bool
	firstAt, lastAt time.Duration

	snapshots  float64 // session-world-ticks: the bound
	worldTicks uint64  // world ticks inside the covered intervals
	covered    time.Duration
	maxExcess  float64
	attempted  int
	failed     int
}

func newDroppedSessionBound(baselinePlayers float64) *droppedSessionBound {
	return &droppedSessionBound{baseline: baselinePlayers}
}

func (g *droppedSessionBound) attempt(elapsed time.Duration) {
	if !g.haveAttempt {
		g.firstAt, g.haveAttempt = elapsed, true
	}
	g.lastAt = elapsed
	g.attempted++
}

// add folds in one successful sample taken at elapsed (monotonic, since the
// sampler began). A sample without a usable tick ratio counts as failed.
func (g *droppedSessionBound) add(elapsed time.Duration, s statusSample, live int64) {
	div, ok := s.worldDivisor()
	if !ok {
		g.fail(elapsed)
		return
	}
	g.attempt(elapsed)
	excess := math.Max(0, s.PlayersOnline-g.baseline-float64(live))
	if excess > g.maxExcess {
		g.maxExcess = excess
	}
	if g.prevOK && div == g.prevDiv && s.CurrentTick >= g.prevTick && elapsed > g.prevAt {
		wt := s.CurrentTick/div - g.prevTick/div
		g.snapshots += math.Min(g.prevExcess, excess) * float64(wt)
		g.worldTicks += wt
		g.covered += elapsed - g.prevAt
	}
	g.prevOK, g.prevAt, g.prevExcess, g.prevTick, g.prevDiv = true, elapsed, excess, s.CurrentTick, div
}

// fail counts one sample that could not be read (or carried no tick); the
// intervals on both sides of it add nothing.
func (g *droppedSessionBound) fail(elapsed time.Duration) {
	g.attempt(elapsed)
	g.failed++
	g.prevOK = false
}

// result applies the coverage gate and reports the bound. The adjustment is
// applied only when at most churnSampleMaxFailedFrac of the samples failed and
// the covered intervals span at least churnSampleMinCoverage of the window from
// the first sample to the last.
func (g *droppedSessionBound) result(interval time.Duration) *DroppedSessionStats {
	window := g.lastAt - g.firstAt
	out := &DroppedSessionStats{
		SnapshotsLowerBound: g.snapshots,
		WorldTicksCovered:   g.worldTicks,
		MaxExcess:           g.maxExcess,
		BaselinePlayers:     g.baseline,
		Samples:             g.attempted,
		SampleErrors:        g.failed,
		IntervalSec:         interval.Seconds(),
		CoveredSec:          round4(g.covered.Seconds()),
		WindowSec:           round4(window.Seconds()),
	}
	switch {
	case g.attempted < 2 || window <= 0:
		out.NotAppliedReason = fmt.Sprintf("%d sample(s), no window to cover", g.attempted)
	case float64(g.failed) > churnSampleMaxFailedFrac*float64(g.attempted):
		out.NotAppliedReason = fmt.Sprintf("%d/%d /status samples failed (more than %.0f%%)",
			g.failed, g.attempted, churnSampleMaxFailedFrac*100)
	case g.covered.Seconds() < churnSampleMinCoverage*window.Seconds():
		out.NotAppliedReason = fmt.Sprintf("samples covered %.1fs of %.1fs (less than %.0f%%)",
			g.covered.Seconds(), window.Seconds(), churnSampleMinCoverage*100)
	default:
		out.Applied = true
	}
	return out
}

// adjustment describes, for the report, whether the dropped-session bound was
// applied to the received ratio.
func (d *DroppedSessionStats) adjustment() string {
	if d.Applied {
		return fmt.Sprintf("applied (lower bound %.0f snapshots over %d world ticks, covered %.1fs of %.1fs, %d/%d samples failed)",
			d.SnapshotsLowerBound, d.WorldTicksCovered, d.CoveredSec, d.WindowSec, d.SampleErrors, d.Samples)
	}
	return "not applied (" + d.NotAppliedReason + ")"
}

// sampleDroppedSessions reads /status every churnSessionSampleInterval until ctx
// is done and returns the bound. Started when the measurement window opens and
// stopped when it closes.
func (c *churnShared) sampleDroppedSessions(ctx context.Context, hc *http.Client, metricsURL string, baselinePlayers float64) *DroppedSessionStats {
	g := newDroppedSessionBound(baselinePlayers)
	began := time.Now()
	t := time.NewTicker(churnSessionSampleInterval)
	defer t.Stop()
	for {
		st, err := fetchStatusCounts(ctx, hc, metricsURL)
		live := c.live.Load()
		elapsed := time.Since(began)
		switch {
		case err == nil && st.HasTicks:
			g.add(elapsed, statusSample{PlayersOnline: st.PlayersOnline, CurrentTick: st.CurrentTick,
				CriticalHz: st.CriticalHz, WorldHz: st.WorldHz}, live)
		case ctx.Err() == nil:
			// Unreadable, or a document without current_tick and the two rates: the
			// interval cannot be measured in the server's own ticks.
			g.fail(elapsed)
		}
		select {
		case <-ctx.Done():
			return g.result(churnSessionSampleInterval)
		case <-t.C:
		}
	}
}

// adjustedReceivedRatio is received / (sent - bound), bound clamped to [0, sent):
// the received ratio with the snapshots enqueued to dropped sessions taken out.
func adjustedReceivedRatio(received int, sent, bound float64) float64 {
	if sent <= 0 {
		return 0
	}
	if bound < 0 || math.IsNaN(bound) {
		bound = 0
	}
	if bound >= sent {
		// Never a zero or negative denominator. A bound this large is itself a sign
		// the two counts disagree, and the inflated ratio this produces trips the
		// validity check (> 1.05) instead of hiding it.
		bound = math.Max(0, sent-1)
	}
	return float64(received) / (sent - bound)
}
