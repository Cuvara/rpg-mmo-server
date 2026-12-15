package load

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"github.com/duycuong/rpg-mmo/shared/transport"
	"io"
	"math"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Runner orchestrates one load run: ramp N players in, hold them for the
// measurement window, then tear down and reconcile client observations against
// server-side counters.
type Runner struct {
	cfg Config
	out io.Writer
	hc  *http.Client
	// rates is resolved once at the top of Run, from the server's /status. See
	// ServerRates for why the acceptance criteria cannot use a constant.
	rates ServerRates
}

// NewRunner builds a Runner for cfg, writing progress to out.
func NewRunner(cfg Config, out io.Writer) *Runner {
	return &Runner{
		cfg: cfg,
		out: out,
		hc:  &http.Client{Timeout: 10 * time.Second},
	}
}

// Run executes the full run and returns its Result. An error is returned only
// when the run could not be executed at all; a run where every player failed to
// connect is a valid Result with PlayersJoined == 0.
func (r *Runner) Run(ctx context.Context) (*Result, error) {
	runID := r.cfg.RunID
	if runID == "" {
		runID = newRunID()
	}
	started := time.Now()

	// Asked once, before any load: the acceptance criteria are defined against
	// the server's rates, and a harness that assumes them judges a server it
	// never identified. A failure here is reported in the header, not fatal —
	// an unreachable /status is a reason to label the verdict, not to refuse to
	// measure bandwidth, which does not depend on either rate.
	rates, ratesErr := FetchServerRates(ctx, r.hc, r.cfg.GSMetricsURL)
	if ratesErr != nil {
		// Said out loud, every time. A run judged against assumed rates is not
		// wrong, but a reader who does not know it happened will read the tick
		// column as if the harness had checked.
		fmt.Fprintf(r.out, "loadtest: could not read server rates (%v); judging against %s\n",
			ratesErr, rates.Source)
	}
	r.rates = rates
	budgetSec := rates.TickBudget().Seconds()

	res := &Result{
		Schema:  ResultSchema,
		Label:   r.cfg.Label,
		RunID:   runID,
		Started: started,
		Config: ResultConfig{
			Players:            r.cfg.Players,
			RampRate:           r.cfg.RampRate,
			DurationSec:        r.cfg.Duration.Seconds(),
			ClientTickHz:       r.cfg.TickRate,
			AuthMode:           string(r.cfg.AuthMode),
			Movement:           r.cfg.Movement,
			Attack:             resultAttackMode(r.cfg.Attack),
			Encoding:           r.cfg.Encoding.String(),
			BaselineEntities:   r.cfg.BaselineEntities,
			MapID:              r.cfg.MapID,
			Transport:          transport.Gameplay,
			HoldGateway:        r.cfg.HoldGateway,
			JoinMode:           string(r.cfg.JoinMode),
			GatewayTLS:         r.cfg.GatewayTLS,
			GatewayTLSInsecure: r.cfg.GatewayTLSInsecure,
			TickBudgetSec:      budgetSec,
			SnapshotPeriodSec:  rates.SnapshotPeriod().Seconds(),
			SimCriticalHz:      rates.CriticalHz,
			SimWorldHz:         rates.WorldHz,
			RatesSource:        rates.Source,
		},
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var teardownReady chan struct{}
	var teardownRelease chan struct{}
	teardownReleased := false
	if r.cfg.RecordTeardown {
		teardownReady = make(chan struct{}, r.cfg.Players)
		teardownRelease = make(chan struct{})
		defer func() {
			if !teardownReleased {
				close(teardownRelease)
			}
		}()
	}

	var (
		measuring atomic.Bool
		wg        sync.WaitGroup
		mu        sync.Mutex
		stats     = make([]*PlayerStats, 0, r.cfg.Players)
	)
	auth := newAuthProvider(r.cfg)
	joined := make(chan struct{}, r.cfg.Players)
	serverWindowSec := 0.0

	r.logf("run %s: ramping %d players at %.1f/s (movement=%s auth=%s)",
		runID, r.cfg.Players, r.cfg.RampRate, r.cfg.Movement, r.cfg.AuthMode)

	// Churn only: the server's online counts before the first bot joins are the
	// baseline the run must return to. Scraped here, ahead of the ramp.
	var (
		churn                      *churnShared
		churnStartGS, churnStartGW *Scrape
		churnStartErr              error
		churnStartStatus           statusCounts
		churnStartStatusErr        error
	)
	if r.cfg.ChurnEnabled() {
		churn = newChurnShared(r.cfg, rates)
		churnStartGS, churnStartErr = fetchScrape(runCtx, r.hc, r.cfg.GSMetricsURL)
		churnStartGW, _ = fetchScrape(runCtx, r.hc, r.cfg.GWMetricsURL)
		// The return-to-baseline gate reads /status; its start values are the
		// baseline.
		churnStartStatus, churnStartStatusErr = fetchStatusCounts(runCtx, r.hc, r.cfg.GSMetricsURL)
		r.logf("churn: %s drop every %s fleet-wide, offline %s, hold window %s",
			r.cfg.ChurnMode, r.cfg.ChurnInterval, r.cfg.ChurnOffline, r.cfg.ChurnHold)
	}

	lifecycleBefore, lifecycleBeforeErr := fetchScrape(runCtx, r.hc, r.cfg.GWMetricsURL)
	rampStart := time.Now()
	gap := time.Duration(0)
	if r.cfg.RampRate > 0 {
		gap = time.Duration(float64(time.Second) / r.cfg.RampRate)
	}
	for i := 0; i < r.cfg.Players; i++ {
		if gap > 0 && i > 0 {
			select {
			case <-runCtx.Done():
				return nil, runCtx.Err()
			case <-time.After(gap):
			}
		}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			p := &player{cfg: r.cfg, idx: idx, runID: runID, auth: auth, measuring: &measuring, churn: churn, combatCriticalHz: rates.CriticalHz}
			p.teardownReady, p.teardownRelease = teardownReady, teardownRelease
			st := p.Run(runCtx, joined)
			mu.Lock()
			stats = append(stats, st)
			mu.Unlock()
		}(i)
	}
	r.logf("ramp issued in %s; settling for %s", time.Since(rampStart).Round(time.Millisecond), r.cfg.Warmup)

	// Warmup: let joins land and the delta encoders reach steady state before
	// anything is recorded. A keyframe storm during the ramp would otherwise be
	// counted as steady-state cost.
	if err := sleepCtx(runCtx, r.cfg.Warmup); err != nil {
		return nil, err
	}

	// Window ordering is deliberate: the clients start recording BEFORE the first
	// scrape and stop AFTER the last one, so the server-side counter window sits
	// strictly inside the client-side one. Any snapshot the server counts as sent
	// was therefore also inside the clients' listening window, and a
	// snapshots_received_ratio below 1 is real frame loss rather than a scrape
	// skew of a few hundred milliseconds at the edges.
	windowStart := time.Now()
	measuring.Store(true)
	kcpBefore := snapshotKCP()
	beforeGS, errGS := fetchScrape(runCtx, r.hc, r.cfg.GSMetricsURL)
	beforeGW, errGW := fetchScrape(runCtx, r.hc, r.cfg.GWMetricsURL)
	// Churn only: the base tick counter at both window edges gives the server's
	// achieved world rate over the window, reported next to the received ratio.
	var (
		tickStart, tickEnd       statusTick
		tickStartErr, tickEndErr error
	)
	if churn != nil {
		tickStart, tickStartErr = fetchStatusTick(runCtx, r.hc, r.cfg.GSMetricsURL)
	}

	r.logf("measuring for %s", r.cfg.Duration)
	// Churn drops are issued only inside the measurement window; the scheduler stops
	// with it and the cycles still in flight are let finish below.
	stopChurn := func() {}
	if churn != nil {
		var churnCtx context.Context
		churnCtx, stopChurn = context.WithCancel(runCtx)
		go churn.schedule(churnCtx)
	}
	if err := sleepCtx(runCtx, r.cfg.Duration); err != nil {
		stopChurn()
		return nil, err
	}
	stopChurn()

	if churn != nil {
		tickEnd, tickEndErr = fetchStatusTick(runCtx, r.hc, r.cfg.GSMetricsURL)
	}
	afterGS, errGS2 := fetchScrape(runCtx, r.hc, r.cfg.GSMetricsURL)
	afterGW, errGW2 := fetchScrape(runCtx, r.hc, r.cfg.GWMetricsURL)
	kcpAfter := snapshotKCP()
	measuring.Store(false)
	windowEnd := time.Now()
	windowSec := windowEnd.Sub(windowStart).Seconds()

	// Throughput and cadence are per-second rates over the CLIENT window, but the
	// server counters cover the slightly shorter scrape-to-scrape window. Use the
	// scrape interval for the server-derived rates so ticks/s is not diluted.
	if beforeGS != nil && afterGS != nil {
		if d := afterGS.At.Sub(beforeGS.At).Seconds(); d > 0 {
			serverWindowSec = d
		}
	}

	// Cycles that were mid-offline or awaiting their keyframe at the end of the
	// window finish here instead of being cut off and counted as failures. The bound
	// is the longest cycle: offline, then a join and a keyframe wait that each stop
	// at the network timeout.
	if churn != nil {
		churn.drain(runCtx, r.cfg.ChurnOffline+3*r.cfg.Timeout)
	}

	cancel()
	if teardownReady != nil {
		for i := 0; i < r.cfg.Players; i++ {
			<-teardownReady
		}
		res.Teardown = &TeardownStats{Mode: r.cfg.Teardown, Start: time.Now().UTC(), Players: make([]TeardownPlayer, 0, r.cfg.Players)}
		close(teardownRelease)
		teardownReleased = true
	}
	wg.Wait()
	if res.Teardown != nil {
		res.Teardown.End = time.Now().UTC()
		for _, st := range stats {
			res.Teardown.Players = append(res.Teardown.Players, st.Teardown)
		}
		sort.Slice(res.Teardown.Players, func(i, j int) bool { return res.Teardown.Players[i].UserID < res.Teardown.Players[j].UserID })
	}
	lifecycleAfter, lifecycleAfterErr := fetchScrape(ctx, r.hc, r.cfg.GWMetricsURL)

	if serverWindowSec <= 0 {
		serverWindowSec = windowSec
	}
	res.Client = aggregateClients(stats, windowSec)
	res.Client.KCP = kcpDelta(kcpBefore, kcpAfter)
	if churn != nil {
		// Churn only: the received ratio is counted per live session (see
		// SessionSnapshotStats). Nil without churn, so nothing below changes.
		ss := aggregateSessions(stats, rates, ratesErr, sessionWindow{Start: windowStart, End: windowEnd})
		ss.setAchievedWorldRate(tickStart, tickEnd, tickStartErr, tickEndErr, rates, ratesErr)
		res.Client.SessionSnapshots = ss
	}
	res.Server = aggregateServer(beforeGS, afterGS, beforeGW, afterGW, serverWindowSec, budgetSec,
		firstErr(errGS, errGS2), firstErr(errGW, errGW2))
	if r.cfg.GWMetricsURL != "" {
		res.Server.GatewayLifecycle = gatewayLifecycle(lifecycleBefore, lifecycleAfter, firstErr(lifecycleBeforeErr, lifecycleAfterErr))
	}
	reconcile(&res.Client, &res.Server)
	// Sampled after the window so it describes the run rather than whatever
	// preceded it.
	res.Host = ReadHostStats()
	res.Verdict = Evaluate(res)
	if churn != nil {
		res.Churn = r.finishChurn(ctx, churn, churnStartGS, churnStartGW, churnStartErr,
			churnStartStatus, churnStartStatusErr, res.Client.SessionSnapshots, res.Client.SnapshotsReceivedRatio)
	}
	return res, nil
}

// finishChurn waits for the server to return to the baseline taken before the
// run, then fills in the churn verdict. Every bot has already left (the player
// teardown sends the polite MsgDisconnect), so players and non-enemy entities
// should fall to the baseline at once; the wait is for a hold that was still
// running when the last bot left, bounded by the hold window plus a margin. The
// decision is on /status (see backAtBaseline); /metrics is read beside it and
// reported. sess and ratio are the per-session received-ratio accounting and the
// client ratio it produced, which the verdict also reads.
func (r *Runner) finishChurn(ctx context.Context, c *churnShared, startGS, startGW *Scrape, startErr error,
	startStatus statusCounts, startStatusErr error, sess *SessionSnapshotStats, ratio float64) *ChurnStats {
	st := c.acct.snapshot()
	tol := c.tolerance(0)
	derived := r.cfg.ChurnPosTolerance <= 0

	scrapeOK := startErr == nil && startGS != nil && r.cfg.GSMetricsURL != ""
	start := viewOf(startGS, startGW).withStatus(startStatus, startStatusErr)
	end := start
	settled := false
	began := time.Now()
	if start.StatusOK {
		deadline := began.Add(r.cfg.ChurnHold + churnSettleMargin)
		for {
			gs, err := fetchScrape(ctx, r.hc, r.cfg.GSMetricsURL)
			gw, _ := fetchScrape(ctx, r.hc, r.cfg.GWMetricsURL)
			if err != nil {
				scrapeOK = false
			}
			status, statusErr := fetchStatusCounts(ctx, r.hc, r.cfg.GSMetricsURL)
			end = viewOf(gs, gw).withStatus(status, statusErr)
			if backAtBaseline(start, end) {
				settled = true
				break
			}
			// A failed /status read is retried until the deadline; if the last one
			// failed, end.StatusOK is false and the verdict says so.
			if time.Now().After(deadline) || ctx.Err() != nil {
				break
			}
			time.Sleep(time.Second)
		}
	}
	finalizeChurn(&st, r.cfg, tol, derived, start, end, scrapeOK, time.Since(began), settled, sess, ratio)
	return &st
}

func (r *Runner) logf(format string, args ...any) {
	if r.out == nil {
		return
	}
	fmt.Fprintf(r.out, "[loadtest] "+format+"\n", args...)
}

// aggregateClients folds every player's observations into one ClientStats.
func aggregateClients(stats []*PlayerStats, windowSec float64) ClientStats {
	out := ClientStats{
		PlayersRequested: len(stats),
		FailuresByPhase:  map[string]int{},
	}
	snap := NewSamples(0)
	ack := NewSamples(0)
	join := NewSamples(len(stats))

	for _, s := range stats {
		out.GracefulLeaves += s.GracefulLeaves
		out.DisconnectSendFailures += s.DisconnectSendFailures
		out.DisconnectAckTimeouts += s.DisconnectAckTimeouts
		out.DisconnectAckUnknown += s.DisconnectAckUnknown
		if s.Joined {
			out.PlayersJoined++
			join.AddDuration(s.JoinLatency)
		}
		if s.Err != nil {
			out.PlayersFailed++
			out.FailuresByPhase[s.ErrPhase]++
			if len(out.SampleErrors) < 5 {
				out.SampleErrors = append(out.SampleErrors, s.ErrPhase+": "+s.Err.Error())
			}
		}
		snap.Merge(s.SnapInterval)
		ack.Merge(s.AckLatency)
		out.SnapshotsTotal += s.Snapshots
		out.Resyncs += s.Resyncs
		if s.SealedBindingVerified {
			out.SealedBindingVerified++
		}
		if s.Sealed {
			out.SealedPlayers++
		}
		out.KeyframesTotal += s.Keyframes
		out.DeltasTotal += s.Deltas
		out.InputsTotal += s.Inputs
		out.AttacksSentTotal += s.AttacksSent
		out.HeartbeatsTotal += s.Heartbeats
		out.GatewayHeartbeatsTotal += int(atomic.LoadUint64(&s.GatewayHeartbeats))
		out.RxBytesPerSecTotal += float64(atomic.LoadUint64(&s.BytesRx))
		out.TxBytesPerSecTotal += float64(atomic.LoadUint64(&s.BytesTx))
	}
	if len(out.FailuresByPhase) == 0 {
		out.FailuresByPhase = nil
	}

	out.SnapshotInterval = snap.Describe()
	out.AckLatency = ack.Describe()
	out.JoinLatency = join.Describe()
	out.SessionLifecycle = aggregateLifecycle(stats)

	if windowSec > 0 {
		out.RxBytesPerSecTotal = round2(out.RxBytesPerSecTotal / windowSec)
		out.TxBytesPerSecTotal = round2(out.TxBytesPerSecTotal / windowSec)
		if out.PlayersJoined > 0 {
			out.RxBytesPerSecPerPlayer = round2(out.RxBytesPerSecTotal / float64(out.PlayersJoined))
			out.TxBytesPerSecPerPlayer = round2(out.TxBytesPerSecTotal / float64(out.PlayersJoined))
		}
	}
	return out
}

// aggregateServer differences the two /metrics scrapes over the window.
func aggregateServer(beforeGS, afterGS, beforeGW, afterGW *Scrape, windowSec, tickBudgetSec float64, errGS, errGW error) ServerStats {
	out := ServerStats{}
	if errGS != nil {
		out.ScrapeErrGameserver = errGS.Error()
	}
	if errGW != nil {
		out.ScrapeErrGateway = errGW.Error()
	}
	if afterGS == nil && afterGW == nil {
		return out
	}
	out.Scraped = true

	if afterGS != nil {
		out.RestartedMidRun = counterWentBackwards(beforeGS, afterGS,
			"gameserver_tick_duration_seconds_count", "gameserver_snapshots_sent_total")
		buckets := BucketDelta(beforeGS, afterGS, "gameserver_tick_duration_seconds")
		out.TickP50 = round6(HistogramQuantile(buckets, 0.50))
		out.TickP95 = round6(HistogramQuantile(buckets, 0.95))
		out.TickP99 = round6(HistogramQuantile(buckets, 0.99))
		ratio, edge := TickBudgetExceededRatio(buckets, tickBudgetSec)
		out.TickOverBudgetRatio = round6(ratio)
		out.TickOverBudgetEdge = edge

		sum := delta(beforeGS, afterGS, "gameserver_tick_duration_seconds_sum")
		count := delta(beforeGS, afterGS, "gameserver_tick_duration_seconds_count")
		out.TickCount = count
		if count > 0 {
			out.TickMeanSec = round6(sum / count)
		}
		if windowSec > 0 {
			out.TicksPerSec = round2(count / windowSec)
		}

		out.PlayersOnline = afterGS.Get("gameserver_players_online")
		out.Entities = afterGS.Get("gameserver_entities")
		out.SnapshotsSent = delta(beforeGS, afterGS, "gameserver_snapshots_sent_total")
		out.ProcessedInputs = delta(beforeGS, afterGS, "gameserver_tick_processed_inputs_total")

		if windowSec > 0 {
			out.CPUCores = round4(delta(beforeGS, afterGS, "gameserver_process_cpu_seconds_total") / windowSec)
			out.AllocBytesPerSec = round2(delta(beforeGS, afterGS, "gameserver_gc_allocated_bytes_total") / windowSec)
		}
		out.WorkingSetBytes = afterGS.Get("gameserver_process_working_set_bytes")
		out.GCHeapBytes = afterGS.Get("gameserver_gc_heap_bytes")
		out.GCGen0 = delta(beforeGS, afterGS, "gameserver_gc_collections_total|generation=0")
		out.GCGen1 = delta(beforeGS, afterGS, "gameserver_gc_collections_total|generation=1")
		out.GCGen2 = delta(beforeGS, afterGS, "gameserver_gc_collections_total|generation=2")
		out.GCPauseSec = round6(delta(beforeGS, afterGS, "gameserver_gc_pause_seconds_total"))
		if windowSec > 0 {
			out.GCPauseRatio = round6(out.GCPauseSec / windowSec)
		}
		out.KCPSessionsLive = afterGS.Get("gameserver_kcp_sessions")
		out.KCPSessionsCreated = delta(beforeGS, afterGS, "gameserver_kcp_sessions_created_total")
		out.KCPSessionsRejected = delta(beforeGS, afterGS, "gameserver_kcp_sessions_rejected_total")
		out.KCPSessionsClosed = delta(beforeGS, afterGS, "gameserver_kcp_sessions_closed_total")
		out.KCPDatagramsDropped = delta(beforeGS, afterGS, "gameserver_kcp_datagrams_dropped_total")
		out.KCPRejectedPerIPCap = delta(beforeGS, afterGS, "gameserver_kcp_sessions_rejected_total|reason=per_ip_cap")
		if windowSec > 0 {
			out.KCPReceiveBusyRatio = round4(delta(beforeGS, afterGS, "gameserver_kcp_receive_busy_seconds_total") / windowSec)
			out.KCPDatagramsInPerSec = round2(delta(beforeGS, afterGS, "gameserver_kcp_datagrams_received_total") / windowSec)
		}
	}
	if afterGW != nil {
		out.GatewayConnsActive = afterGW.Get("gateway_connections_active")
		out.GatewayAuthOK = delta(beforeGW, afterGW, "gateway_auth_total|result=ok")
		out.GatewayAuthFail = delta(beforeGW, afterGW, "gateway_auth_total|result=fail")
		out.GatewayEnterOK = delta(beforeGW, afterGW, "gateway_enter_world_total|result=ok")
		out.GatewayEnterFail = delta(beforeGW, afterGW, "gateway_enter_world_total|result=fail")
		out.GatewayRateLimited = delta(beforeGW, afterGW, "gateway_rate_limited_total")
	}
	return out
}

// reconcile derives cross-checks that need both sides of the measurement.
//
// The raw received ratio (received / sent) is always set when the server sent
// anything. In churn mode (c.SessionSnapshots non-nil) the ratio NoFrameLoss
// reads is the per-session one when it applied: the bots' own sessions, received
// over ceil(live seconds x configured world rate), so snapshots the server
// enqueued to dropped sessions are not in it; snapshots_server_remainder is the
// server's count minus that expected total. When it did not apply, and always
// without churn, the ratio is the raw one. Validity reads the raw ratio either
// way (rawReceivedRatio).
func reconcile(c *ClientStats, s *ServerStats) {
	if s.SnapshotsSent > 0 {
		c.SnapshotsReceivedRatioRaw = round4(float64(c.SnapshotsTotal) / s.SnapshotsSent)
		c.SnapshotsReceivedRatio = c.SnapshotsReceivedRatioRaw
	}
	if ss := c.SessionSnapshots; ss != nil {
		if s.Scraped {
			rem := s.SnapshotsSent - float64(ss.Expected)
			ss.ServerRemainder = &rem
		}
		if ss.Applied {
			c.SnapshotsReceivedRatio = ss.Ratio
		}
	}
}

// minReceivedRatio is the lowest snapshots_received_ratio that is not frame loss,
// in Evaluate and in the churn verdict.
const minReceivedRatio = 0.95

// Evaluate applies the acceptance criteria. Order matters only for the human
// readable Reason: the first criterion that fails names the run.
func Evaluate(res *Result) Verdict {
	v := Verdict{TickBudgetOK: true, SnapshotCadenceOK: true, NoErrors: true, NoFrameLoss: true}

	// Read off the Result, not off a package constant: the budget is a property
	// of the server that was measured, and a run loaded from disk must evaluate
	// to the same verdict it had when it was taken.
	budget := res.Config.TickBudgetSec
	if budget <= 0 {
		budget = TickBudget.Seconds()
	}
	snapshotPeriod := res.Config.SnapshotPeriodSec
	if snapshotPeriod <= 0 {
		snapshotPeriod = TickBudget.Seconds()
	}

	if res.Server.Scraped && res.Server.TickCount > 0 {
		// Prefer the exact over-budget ratio: it needs no bucket interpolation.
		// Allow a 1-in-1000 tail so a single GC pause does not condemn a level.
		if !math.IsNaN(res.Server.TickOverBudgetRatio) && res.Server.TickOverBudgetRatio > 0.01 {
			v.TickBudgetOK = false
		}
		if res.Server.TickP99 > budget {
			v.TickBudgetOK = false
		}
	}
	// Snapshot cadence: p99 must stay inside 2x the SNAPSHOT period, which is
	// 1/SIM_WORLD_HZ and not the tick budget. Snapshots ship on the world group;
	// judging their interval against the base tick period would fail every level
	// on a 60/15 server for arriving every 66.7ms, which is exactly when they are
	// supposed to arrive.
	if res.Client.SnapshotInterval.Count > 0 &&
		res.Client.SnapshotInterval.P99 > 2*snapshotPeriod*1000 {
		v.SnapshotCadenceOK = false
	}
	if res.Client.PlayersFailed > 0 || res.Client.PlayersJoined < res.Client.PlayersRequested {
		v.NoErrors = false
	}
	// A ratio meaningfully below 1 means the server's bounded per-connection
	// send channel (64, DropOldest) threw snapshots away.
	// In churn mode this is the per-session ratio when it applied (reconcile);
	// the validity checks below read the raw one.
	if res.Client.SnapshotsReceivedRatio > 0 && res.Client.SnapshotsReceivedRatio < minReceivedRatio {
		v.NoFrameLoss = false
	}

	// --- Validity: did this level measure what it claims to have measured? ---
	//
	// Distinct from the criteria above, which describe a server that kept up or
	// did not. These describe a run that is not a measurement at all, so its
	// numbers must be excluded rather than reported as a worse result.
	invalidReason := validityFailure(res)

	switch {
	case invalidReason != "":
		v.Invalid = true
		v.Reason = "INVALID: " + invalidReason + " — rerun this level"
	case res.Server.RestartedMidRun:
		// A restart makes every other signal meaningless. The clients all saw
		// "server closed the connection" and the counter deltas span two process
		// lifetimes.
		v.Invalid = true
		v.Reason = "INVALID: the game server restarted mid-run (counter reset) — rerun this level"
	case !v.TickBudgetOK:
		v.Reason = fmt.Sprintf("tick p99 %.1fms over the %.1fms budget (%.2f%% of ticks above %.0fms)",
			res.Server.TickP99*1000, budget*1000,
			res.Server.TickOverBudgetRatio*100, res.Server.TickOverBudgetEdge*1000)
	case !v.SnapshotCadenceOK:
		v.Reason = fmt.Sprintf("snapshot interval p99 %.1fms over 2x snapshot period (%.1fms)",
			res.Client.SnapshotInterval.P99, 2*snapshotPeriod*1000)
	case !v.NoErrors:
		v.Reason = fmt.Sprintf("%d/%d players failed",
			res.Client.PlayersFailed, res.Client.PlayersRequested)
	case !v.NoFrameLoss:
		if ss := res.Client.SessionSnapshots; ss != nil && ss.Applied {
			v.Reason = fmt.Sprintf("clients received only %.1f%% of the snapshots expected for their live sessions (churn per-session ratio; raw %.1f%%)",
				res.Client.SnapshotsReceivedRatio*100, res.Client.SnapshotsReceivedRatioRaw*100)
			break
		}
		v.Reason = fmt.Sprintf("clients received only %.1f%% of the snapshots the server enqueued",
			res.Client.SnapshotsReceivedRatio*100)
	}
	v.Degraded = v.Reason != ""
	return v
}

// validityFailure reports why a level failed to measure what it claims, or "".
//
// Every check here answers "is this a measurement?", never "is this a good
// result?". They exist because a broken run does not announce itself in the
// headline numbers, and can look BETTER than a healthy one — a level whose
// clients all died early reported a 97% bandwidth saving, because the bytes they
// never received were indistinguishable from bytes the server never sent.
//
// # A deliberate asymmetry: this gate errs pessimistic, not optimistic
//
// It catches runs where the INSTRUMENT broke — clients failed, ratios impossible,
// the server carrying load it was never given. It does NOT catch runs where the
// HOST was stolen: a sweep interrupted by a deploy comes back with
// players_failed=0, a received ratio of 1.005 and sane entity counts, and is
// recorded as "degraded" — i.e. as though the server could not keep up, when in
// truth the machine was busy elsewhere. That understates capacity.
//
// That gap is known and accepted rather than overlooked. The alternative was a
// rule keyed on achieved tick rate, which was implemented, tested against
// saturated runs already in the repo, and rejected: a genuinely overloaded server
// loses ticks exactly like a starved one (10.46 ticks/s at 300 players, 12.51 at
// 400, both real limits). Such a rule fails in the other direction, and in the
// worse way — it would mark real capacity ceilings INVALID, so those levels would
// not be reported wrongly, they would be ABSENT, and an absent level reads as a
// sweep that simply did not go that high.
//
// So the trade is: a pessimistic level a human can see and question, over an
// optimistic one that silently deletes evidence. Contention is handled where it
// can actually be observed — externally, by refusing to sweep during a deploy
// (scripts/encoding-sweep.sh) and by recording host load with every result
// (HostStats).
func validityFailure(res *Result) string {
	c, s := &res.Client, &res.Server

	// 1. Any client failure means the level did not run at the size on its label.
	//    Even one is enough: a "150-player" level where one client never joined
	//    measured 149, and reporting it as 150 misstates the x-axis of every
	//    curve drawn from it.
	if c.PlayersFailed > 0 || c.PlayersJoined < c.PlayersRequested {
		return fmt.Sprintf("%d/%d players failed, so this level did not run at %d players",
			c.PlayersFailed, c.PlayersRequested, c.PlayersRequested)
	}

	// 2. A received ratio far ABOVE 1 is as broken as one far below, and used to
	//    go unchecked: NoFrameLoss only looks downward, because it is asking a
	//    different question (did the send queue drop frames?). A ratio of 1.40
	//    means the client and server windows describe different populations —
	//    reconnects, a dirty server, or overlapping runs — and nothing derived
	//    from either side can be trusted. It reads the RAW ratio (received /
	//    server sent): the churn per-session ratio has a harness-made denominator
	//    and must never hide a window disagreement.
	if raw := rawReceivedRatio(c); raw > 1.05 {
		return fmt.Sprintf("clients recorded %.2fx the snapshots the server sent; the two measurement windows disagree",
			raw)
	}

	// 3. The server cannot hold more players or entities than were asked of it.
	//    When it reports more, the process was not clean at the start of the
	//    level and is carrying load from somewhere else. Entities get a declared
	//    allowance (-baseline-entities) for servers that populate the map
	//    themselves; players never do — nothing but a client puts a player there.
	if s.Scraped {
		if s.PlayersOnline > float64(c.PlayersRequested) {
			return fmt.Sprintf("server reported %.0f players online for a %d-player level; it was not empty when the level started",
				s.PlayersOnline, c.PlayersRequested)
		}
		allowed := c.PlayersRequested + res.Config.BaselineEntities
		if s.Entities > float64(allowed) {
			if res.Config.BaselineEntities > 0 {
				return fmt.Sprintf("server reported %.0f entities for a %d-player level with a %d-entity baseline; it was not empty when the level started",
					s.Entities, c.PlayersRequested, res.Config.BaselineEntities)
			}
			return fmt.Sprintf("server reported %.0f entities for a %d-player level; it was not empty when the level started (a server that spawns enemies by design needs -baseline-entities)",
				s.Entities, c.PlayersRequested)
		}
	}
	return ""
}

// rawReceivedRatio is received / server sent, the ratio every validity check
// reads. It is snapshots_received_ratio_raw when set; a result written before
// that field existed carries only snapshots_received_ratio, which was the raw
// ratio then (it never had per-session accounting), so it is read instead. A
// churn result without a raw ratio (server not scraped) has none: 0.
func rawReceivedRatio(c *ClientStats) float64 {
	if c.SnapshotsReceivedRatioRaw != 0 {
		return c.SnapshotsReceivedRatioRaw
	}
	if c.SessionSnapshots == nil {
		return c.SnapshotsReceivedRatio
	}
	return 0
}

// ---------------------------------------------------------------- helpers

// counterWentBackwards reports whether any named monotonic counter decreased
// between the two scrapes. A counter can only go down by being reset, and a
// Prometheus counter is only reset by the process restarting.
func counterWentBackwards(before, after *Scrape, names ...string) bool {
	if before == nil || after == nil {
		return false
	}
	for _, n := range names {
		if after.Get(n) < before.Get(n) {
			return true
		}
	}
	return false
}

func delta(before, after *Scrape, name string) float64 {
	if after == nil {
		return 0
	}
	prev := 0.0
	if before != nil {
		prev = before.Get(name)
	}
	d := after.Get(name) - prev
	if d < 0 {
		return 0 // process restarted mid-window; the counter reset
	}
	return d
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func newRunID() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "00000000"
	}
	return hex.EncodeToString(b)
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
func round6(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*1e6) / 1e6
}
