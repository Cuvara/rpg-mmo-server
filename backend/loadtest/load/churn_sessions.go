package load

import (
	"context"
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
// itself; the difference, integrated over time, is the dropped sessions' viewing
// time. See DroppedSessionStats for the rule and what it cannot see.

// churnSessionSampleInterval is how often the dropped-session sampler reads
// /status. Short against the few seconds a dropped session lingers, long enough
// that 120 requests a minute stay negligible next to the server's own work.
const churnSessionSampleInterval = 500 * time.Millisecond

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

// excessIntegrator integrates max(0, players_online - baseline - live) over
// monotonic elapsed time, trapezoid rule between consecutive successful samples.
// A failed sample adds nothing: the next good one integrates across the gap.
type excessIntegrator struct {
	baseline   float64
	have       bool
	lastAt     time.Duration
	lastExcess float64
	sessionSec float64
	maxExcess  float64
	samples    int
	errors     int
}

func newExcessIntegrator(baselinePlayers float64) *excessIntegrator {
	return &excessIntegrator{baseline: baselinePlayers}
}

// add folds in one sample taken at elapsed (monotonic, since the sampler began).
func (g *excessIntegrator) add(elapsed time.Duration, playersOnline float64, live int64) {
	excess := math.Max(0, playersOnline-g.baseline-float64(live))
	if g.have && elapsed > g.lastAt {
		g.sessionSec += (g.lastExcess + excess) / 2 * (elapsed - g.lastAt).Seconds()
	}
	g.have, g.lastAt, g.lastExcess = true, elapsed, excess
	g.samples++
	if excess > g.maxExcess {
		g.maxExcess = excess
	}
}

// fail counts one sample that could not be read.
func (g *excessIntegrator) fail() { g.errors++ }

// result turns the integral into snapshots at one snapshot per snapshotPeriod
// per session (SIM_WORLD_HZ).
func (g *excessIntegrator) result(snapshotPeriod, interval time.Duration) *DroppedSessionStats {
	est := 0.0
	if snapshotPeriod > 0 {
		est = g.sessionSec / snapshotPeriod.Seconds()
	}
	return &DroppedSessionStats{
		SnapshotsEst:    round2(est),
		SessionSeconds:  round4(g.sessionSec),
		MaxExcess:       g.maxExcess,
		BaselinePlayers: g.baseline,
		Samples:         g.samples,
		SampleErrors:    g.errors,
		IntervalSec:     interval.Seconds(),
	}
}

// sampleDroppedSessions reads /status every churnSessionSampleInterval until ctx
// is done and returns the estimate. Started when the measurement window opens and
// stopped when it closes.
func (c *churnShared) sampleDroppedSessions(ctx context.Context, hc *http.Client, metricsURL string, baselinePlayers float64) *DroppedSessionStats {
	g := newExcessIntegrator(baselinePlayers)
	began := time.Now()
	t := time.NewTicker(churnSessionSampleInterval)
	defer t.Stop()
	for {
		st, err := fetchStatusCounts(ctx, hc, metricsURL)
		live := c.live.Load()
		switch {
		case err == nil:
			g.add(time.Since(began), st.PlayersOnline, live)
		case ctx.Err() == nil:
			g.fail()
		}
		select {
		case <-ctx.Done():
			return g.result(c.snapshotPeriod, churnSessionSampleInterval)
		case <-t.C:
		}
	}
}

// adjustedReceivedRatio is received / (sent - est), est clamped to [0, sent): the
// received ratio with the snapshots enqueued to dropped sessions taken out.
func adjustedReceivedRatio(received int, sent, est float64) float64 {
	if sent <= 0 {
		return 0
	}
	if est < 0 || math.IsNaN(est) {
		est = 0
	}
	if est >= sent {
		// Never a zero or negative denominator. An estimate this large is itself a
		// sign the two counts disagree, and the inflated ratio this produces trips
		// the validity check (> 1.05) instead of hiding it.
		est = math.Max(0, sent-1)
	}
	return float64(received) / (sent - est)
}
