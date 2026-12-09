package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"sync/atomic"
	"time"

	kcp "github.com/xtaci/kcp-go/v5"
)

// prober runs the selected cases against one stack.
type prober struct {
	cfg     Config
	out     io.Writer
	tlsConf *tls.Config
	block   kcp.BlockCrypt
	rng     *rand.Rand
	scrape  *scraper

	gwPace  *pacer
	kcpPace *pacer

	userSeq atomic.Uint64
}

func newProber(cfg Config, out io.Writer) (*prober, error) {
	tc, err := cfg.tlsConfig()
	if err != nil {
		return nil, err
	}
	block, err := newBlockCrypt(cfg.TransportKey)
	if err != nil {
		// The error names the derivation step, never the key.
		return nil, fmt.Errorf("transport key: %w", err)
	}
	return &prober{
		cfg:     cfg,
		out:     out,
		tlsConf: tc,
		block:   block,
		rng:     rand.New(rand.NewPCG(cfg.Seed, cfg.Seed^0x9E3779B97F4A7C15)),
		scrape:  &scraper{hc: &http.Client{Timeout: cfg.Timeout}, re: cfg.MetricsMatch},
		gwPace:  newPacer(cfg.GatewayConnsPerMn),
		kcpPace: newPacer(cfg.KCPSessionsPerMin),
	}, nil
}

// nextUserID returns a fresh user id per legitimate connection, so no two of the
// probe's own joins collide as a duplicate login (ADR-20).
func (p *prober) nextUserID() string {
	return fmt.Sprintf("%s-%04d", p.cfg.RunID, p.userSeq.Add(1))
}

func (p *prober) logf(format string, args ...any) {
	if p.cfg.Quiet {
		return
	}
	fmt.Fprintf(p.out, "[faultprobe] "+format+"\n", args...)
}

// healthResult is the post-case check: can a fresh legitimate client still use
// the hop the case attacked?
type healthResult struct {
	Checked bool   `json:"checked"`
	OK      bool   `json:"ok"`
	Detail  string `json:"detail"`
}

// checkHealth runs the legitimate round trip for a hop.
//
// Gateway: a fresh connection, MsgAuth with a pre-signed token, auth_resp ok.
// Without JWT_SECRET only the TCP (+TLS) connect is checked, which is reported
// as not checked: a listener that accepts and then never answers would pass it.
//
// KCP: a fresh session, a direct-mode MsgJoinToken, join_token_resp ok, the
// sealed handshake when -sealed, then a reply to MsgResync. Without a join
// secret there is nothing legitimate to send, so it is not checked.
func (p *prober) checkHealth(ctx context.Context, hop string) healthResult {
	switch hop {
	case hopGateway:
		if p.cfg.JWTSecret == "" {
			conn, err := p.dialGateway(ctx)
			if err != nil {
				return healthResult{Checked: true, OK: false, Detail: "gateway connect failed: " + err.Error()}
			}
			_ = conn.Close()
			return healthResult{Checked: false, Detail: "JWT_SECRET not set: only the TCP/TLS connect was checked"}
		}
		if err := p.gwLegitAuth(ctx); err != nil {
			return healthResult{Checked: true, OK: false, Detail: err.Error()}
		}
		return healthResult{Checked: true, OK: true, Detail: "fresh MsgAuth answered ok"}
	case hopKCP:
		if p.cfg.JoinTokenSecret == "" {
			return healthResult{Checked: false, Detail: "JOIN_TOKEN_SECRET (or JWT_SECRET) not set: no legitimate join possible"}
		}
		s, err := p.openJoined(ctx)
		if err != nil {
			return healthResult{Checked: true, OK: false, Detail: err.Error()}
		}
		defer s.closeGracefully()
		if err := s.sendResync(); err != nil {
			return healthResult{Checked: true, OK: false, Detail: "resync send: " + err.Error()}
		}
		if frames, _ := s.readFor(p.cfg.Timeout, true); len(frames) == 0 {
			return healthResult{Checked: true, OK: false, Detail: "joined, but MsgResync got no frame within -timeout"}
		}
		what := "fresh join answered ok and MsgResync answered"
		if p.cfg.Sealed {
			what = "fresh join + sealed handshake ok and sealed MsgResync answered"
		}
		return healthResult{Checked: true, OK: true, Detail: what}
	}
	return healthResult{Detail: "unknown hop " + hop}
}

// CaseResult is one row of the report.
type CaseResult struct {
	Name          string             `json:"name"`
	Hop           string             `json:"hop"`
	Sends         string             `json:"sends"`
	Expected      []Outcome          `json:"expected"`
	CleanReject   string             `json:"clean_reject"`
	Outcome       Outcome            `json:"outcome"`
	Detail        string             `json:"detail,omitempty"`
	Replies       []string           `json:"replies,omitempty"`
	Health        healthResult       `json:"health"`
	Verdict       Verdict            `json:"verdict"`
	Reason        string             `json:"reason"`
	OverrunsDelta *float64           `json:"tick_overruns_delta,omitempty"`
	GSMetrics     map[string]float64 `json:"gameserver_metrics_delta,omitempty"`
	GWMetrics     map[string]float64 `json:"gateway_metrics_delta,omitempty"`
	StatusDelta   map[string]float64 `json:"gameserver_status_delta,omitempty"`
	ScrapeErrors  []string           `json:"scrape_errors,omitempty"`
	StartedAt     time.Time          `json:"started_at"`
	DurationMS    int64              `json:"duration_ms"`
}

// Run executes the baseline health check and every selected case.
func (p *prober) Run(ctx context.Context) (*Report, error) {
	rep := &Report{
		Tool:      "faultprobe",
		RunID:     p.cfg.RunID,
		StartedAt: time.Now().UTC(),
		Settings:  p.cfg.settings(),
	}
	defs := map[string]caseDef{}
	hops := map[string]bool{}
	for _, d := range allCases() {
		defs[d.Name] = d
	}
	for _, name := range p.cfg.Cases {
		hops[defs[name].Hop] = true
	}

	// Baseline: the server must be healthy BEFORE anything malformed is sent,
	// or a later failed health check proves nothing about the probe.
	for _, hop := range []string{hopGateway, hopKCP} {
		if !hops[hop] {
			continue
		}
		h := p.checkHealth(ctx, hop)
		rep.Baseline = append(rep.Baseline, BaselineResult{Hop: hop, Health: h})
		p.logf("baseline %s: checked=%v ok=%v (%s)", hop, h.Checked, h.OK, h.Detail)
		if h.Checked && !h.OK {
			rep.FinishedAt = time.Now().UTC()
			return rep, fmt.Errorf("baseline health check on the %s hop failed, not probing: %s", hop, h.Detail)
		}
	}

	for i, name := range p.cfg.Cases {
		if ctx.Err() != nil {
			break
		}
		if i > 0 {
			if err := sleepCtx(ctx, p.cfg.CaseInterval); err != nil {
				break
			}
		}
		res := p.runCase(ctx, defs[name])
		rep.Cases = append(rep.Cases, res)
		p.logf("%-28s %-14s %-12s %s", res.Name, res.Outcome, res.Verdict, res.Reason)
	}
	rep.FinishedAt = time.Now().UTC()
	rep.Summary = summarize(rep.Cases)
	if err := ctx.Err(); err != nil && !errors.Is(err, context.Canceled) {
		return rep, err
	}
	return rep, nil
}

func (p *prober) runCase(ctx context.Context, def caseDef) CaseResult {
	res := CaseResult{
		Name: def.Name, Hop: def.Hop, Sends: def.Summary, Expected: def.Expect,
		CleanReject: def.CleanReject, StartedAt: time.Now().UTC(),
	}
	start := time.Now()

	var obs observation
	switch {
	case def.NeedsSealed && !p.cfg.Sealed:
		obs = observation{Outcome: OutcomeSkipped, Detail: "needs -sealed (a GAMESERVER_SEALED=require server)"}
	case def.NeedsJWT && p.cfg.JWTSecret == "":
		obs = observation{Outcome: OutcomeSkipped, Detail: "needs JWT_SECRET to authenticate first"}
	case def.NeedsJoin && p.cfg.JoinTokenSecret == "":
		obs = observation{Outcome: OutcomeSkipped, Detail: "needs JOIN_TOKEN_SECRET (or JWT_SECRET) for a legitimate join"}
	}
	if obs.Outcome == OutcomeSkipped {
		res.Outcome, res.Detail = obs.Outcome, obs.Detail
		res.Verdict, res.Reason = judge(def, obs, healthResult{}, 0, false, p.cfg.AllowOverruns)
		res.DurationMS = time.Since(start).Milliseconds()
		return res
	}

	before := p.scrapeAll(ctx)
	obs = def.run(p, ctx)
	health := p.checkHealth(ctx, def.Hop)
	after := p.scrapeAll(ctx)

	res.Outcome, res.Detail, res.Replies, res.Health = obs.Outcome, obs.Detail, obs.Replies, health
	res.ScrapeErrors = append(before.Errors, after.Errors...)
	var overruns float64
	overrunsKnown := false
	if before.GS != nil && after.GS != nil {
		res.GSMetrics = diffSamples(before.GS, after.GS)
		if _, ok := firstSeries(after.GS, overrunsMetric); ok {
			overruns = sumByName(res.GSMetrics, overrunsMetric)
			overrunsKnown = true
			res.OverrunsDelta = &overruns
		}
	}
	if before.GW != nil && after.GW != nil {
		res.GWMetrics = diffSamples(before.GW, after.GW)
	}
	if before.Status != nil && after.Status != nil {
		res.StatusDelta = diffSamples(before.Status, after.Status)
	}
	res.Verdict, res.Reason = judge(def, obs, health, overruns, overrunsKnown, p.cfg.AllowOverruns)
	res.DurationMS = time.Since(start).Milliseconds()
	return res
}

// firstSeries reports whether any series of the metric is present.
func firstSeries(s metricSample, name string) (float64, bool) {
	for k, v := range s {
		if metricName(k) == name {
			return v, true
		}
	}
	return 0, false
}
