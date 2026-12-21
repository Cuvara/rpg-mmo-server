package load

import (
	"context"
	"fmt"
	"io"
	"maps"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duycuong/rpg-mmo/shared/messages"
)

// Churn: disconnect/rejoin load.
//
// Readiness gate G5 says "a dropped client that rejoins inside the hold window
// resumes the same entity, position and hp". The steady-state run never drops a
// client, so it cannot say anything about that; churn mode does. Every
// -churn-interval the scheduler takes the next idle bot, drops it (abruptly or
// gracefully, -churn-mode), keeps it offline for -churn-offline, then rejoins it
// with the SAME user id through the same join path (direct or gateway, sealed
// handshake included) and records the first keyframe after the rejoin. With
// -churn-interval 0 (the default) none of this code runs.
//
// What the harness decides and what it does not (#546):
//
//   - Quiesce. A bot ordered to drop does not drop at once. It keeps sending
//     inputs, with no movement and no attack, until a snapshot acknowledges the
//     first of them (AckTick) and shows its own entity at rest (the same position
//     as the previous acknowledged snapshot). That observation is the record. Then
//     it drops.
//   - The reference is the server's. The server cannot know an abrupt drop
//     happened until its dead-link check fires, a few seconds later, and until
//     then the entity is a live player that enemies can hit. So the record is not
//     the state the hold keeps, and no client-side observation can prove what
//     that state was. The game server logs it instead: one line per drop, at the
//     moment it marks the entity Linkdead, "Player {UserId} hold_state
//     kind={hold|release} tick={Tick} x={X} y={Y} hp={Hp}". The G5 continuity
//     verdict is churnjudge's (churnjudge.go): it reads result.json's per-sample
//     records and the server log and compares each rejoin's first keyframe with
//     that line, exactly.
//   - In process. Each rejoin is still compared with the bot's own record
//     ("continuity_vs_record"), but that is informational and is NOT the G5
//     verdict: a hit between the record and the hold start makes it differ from a
//     restore that was correct. The in-process churn verdict decides only what the
//     harness can see by itself: every drop rejoined, no cycle cut off or lost, a
//     baseline for every drop, the per-session received ratio, and the return to
//     baseline. It says so: "continuity: pending hold-state judgement
//     (churnjudge)".
//
// Which drops exist, read off the server (GameServer.cs):
//
//   - abrupt: the harness sends nothing. The server finds out from its own liveness
//     checks and then holds the entity (ServerOptions.HoldTtl): hold_state
//     kind=hold. A rejoin that lands before it noticed supersedes the stale
//     connection, the server skips the hold and logs no hold_state line; churnjudge
//     then has no reference and the sample is unevaluable (no_hold_line).
//   - graceful: the harness sends MsgDisconnect, the one clean leave there is
//     (case MsgType.Disconnect: MarkLeft + Close). The server saves and releases at
//     once (hold_state kind=release), so the rejoin restores from the saved state.
//     The hold window is not exercised; the same three fields are still compared.
//     A graceful drop whose MsgDisconnect is lost (#544) logs kind=hold instead.

// Constants the position tolerance is derived from. Each one is the server's own
// number, named here with where it lives, because a tolerance nobody can trace is
// a tolerance somebody tuned until the run passed.
const (
	// defaultPlayerSpeed is ServerDefaults.DefaultPlayerSpeed (world units per
	// second). Used only when the entity's snapshot carries no speed.
	defaultPlayerSpeed = 5.0

	// serverInputCoast is how long the server keeps moving an entity along its last
	// held direction after the client's input stops arriving: the cap in
	// InputHandler (baseTick - HeldFromTick > _maxBankedTicks), which is
	// TuningHooks.MaxBankedMovementTicks(15) = 4 base ticks = 266.7ms at the 15Hz
	// critical rate. The bot goes silent at the drop, so the server's position can
	// run this far ahead of the last snapshot the bot saw.
	serverInputCoast = 267 * time.Millisecond

	// positionEpsilon absorbs float32 rounding of the coordinates on the wire and
	// in the hold_state log line.
	positionEpsilon = 0.01

	// churnSettleMargin is added to the hold window when waiting for the server's
	// online count to return to baseline after the last bot leaves.
	churnSettleMargin = 10 * time.Second

	// churnQuiesceTimeout bounds how long a bot ordered to drop waits for the
	// server to acknowledge it at rest. On a healthy link that takes one input
	// interval for the first still input to leave, one round trip, and two snapshot
	// periods (66.7 ms each at 15 Hz) for two acknowledged snapshots with the same
	// position, plus at most serverInputCoast: well under 0.5 s. 2 s is four times
	// that, and short on purpose: while it waits the entity is still a live,
	// targetable player, so a longer wait would only add exposure to enemies. A
	// timeout is counted (quiesce_timeout) and the bot still drops and rejoins, but
	// its sample is flagged quiesce_timeout and churnjudge never judges it (without
	// an acknowledged rest there is no record to classify against), so it can never
	// be a pass.
	churnQuiesceTimeout = 2 * time.Second

	// continuityPendingChurnjudge is what the in-process verdict says about G5
	// continuity: it does not decide it.
	continuityPendingChurnjudge = "pending hold-state judgement (churnjudge)"

	// vsRecordNote labels the in-process continuity counters in the result.
	vsRecordNote = "informational: each rejoin's first keyframe compared with the bot's own at-rest record " +
		"taken before the drop, NOT the G5 continuity verdict (churnjudge judges against the server's hold_state line)"
)

// ChurnStats is the churn accounting of one run. Nil on a run without churn.
type ChurnStats struct {
	Mode       string  `json:"mode"`
	IntervalS  float64 `json:"interval_sec"`
	OfflineS   float64 `json:"offline_sec"`
	HoldS      float64 `json:"hold_sec"`
	PosTolUnit float64 `json:"position_tolerance_units"`
	// PosTolDerived is false when -churn-pos-tolerance fixed the tolerance.
	PosTolDerived bool `json:"position_tolerance_derived"`

	// SkippedNoIdleBot counts scheduler ticks that found every bot busy (offline,
	// awaiting its keyframe, not yet joined or gone). A bot is never dropped twice at
	// once, so a too-short interval shows up here instead of as overlapping drops.
	SkippedNoIdleBot int `json:"skipped_no_idle_bot"`

	Drops            int `json:"drops"`
	RejoinsAttempted int `json:"rejoins_attempted"`
	// RejoinsSucceeded counts rejoins whose JoinTokenResp was OK (and whose sealed
	// handshake, when asked for, completed).
	RejoinsSucceeded int `json:"rejoins_succeeded"`
	// RejoinsAfterHold counts successful rejoins that landed later than the hold
	// window after their drop, which explains (not excuses) a continuity failure.
	RejoinsAfterHold int `json:"rejoins_after_hold"`
	// Aborted counts cycles cut off by the end of the run before they finished.
	Aborted int `json:"aborted"`

	// NoBaseline counts drops where the bot had never seen its own entity in a
	// snapshot, so there was nothing to record. Not a pass: such a drop has no
	// sample and makes the verdict fail.
	NoBaseline int `json:"no_baseline"`

	// Continuity is what this verdict says about G5 continuity: always
	// continuityPendingChurnjudge. The continuity verdict is churnjudge's, against
	// the server's hold_state line for each sample.
	Continuity string `json:"continuity"`
	// VsRecord compares each rejoin with the bot's own at-rest record. Informational
	// only (see vsRecordNote): it never decides the verdict.
	VsRecord ContinuityVsRecord `json:"continuity_vs_record"`
	// QuiesceTimeout counts drops where the server did not acknowledge the bot at
	// rest within churnQuiesceTimeout; their samples carry quiesce_timeout and
	// churnjudge never judges them. SelfDamaged counts samples where the bot itself
	// saw its entity change (hp, or position beyond positionEpsilon) between the
	// record and the drop.
	QuiesceTimeout int `json:"quiesce_timeout"`
	SelfDamaged    int `json:"self_damaged"`
	// Samples is one record per drop whose rejoin got its first keyframe, in the
	// order they completed: what churnjudge needs to match each one with the
	// server's hold_state line and judge it. Absent on a run with no such drop.
	Samples          []ChurnSample                   `json:"samples,omitempty"`
	EventsSchema     string                          `json:"events_schema,omitempty"`
	Events           []ChurnEvent                    `json:"events,omitempty"`
	EventsObserved   uint64                          `json:"events_observed"`
	EventsDropped    uint64                          `json:"events_dropped,omitempty"`
	ObserverCoverage map[string][]ChurnCoverageRange `json:"observer_coverage,omitempty"`
	CoverageDropped  uint64                          `json:"coverage_dropped,omitempty"`

	// JoinLatency is drop -> JoinTokenResp OK, so it INCLUDES the offline period.
	// RejoinJoinLatency is rejoin attempt start -> JoinTokenResp OK (gateway hop,
	// token, KCP dial, sealed handshake). FirstSnapshotLatency is drop -> first
	// keyframe after the rejoin, again including the offline period.
	JoinLatency          Dist `json:"join_latency"`
	RejoinJoinLatency    Dist `json:"rejoin_join_latency"`
	FirstSnapshotLatency Dist `json:"first_snapshot_latency"`

	// Failures counts failed cycles by reason (rejoin_gateway, rejoin_join,
	// no_keyframe, session_lost); SampleFailures keeps a few with detail.
	Failures       map[string]int `json:"failures,omitempty"`
	SampleFailures []string       `json:"sample_failures,omitempty"`

	// ReceivedRatio is client.snapshots_received_ratio as the verdict read it, and
	// ReceivedRatioPerSession whether it was the per-session live-time ratio
	// (client.session_snapshots, applied: received over ceil(live seconds x
	// configured world rate) per session). The verdict needs both: a ratio that is
	// not the per-session one is unproven in churn mode (it counts snapshots the
	// server enqueued to dropped sessions), and so fails. ReceivedRatioNote says why
	// it was not applied.
	ReceivedRatio           float64 `json:"snapshots_received_ratio"`
	ReceivedRatioPerSession bool    `json:"snapshots_received_ratio_per_session"`
	ReceivedRatioNote       string  `json:"snapshots_received_ratio_note,omitempty"`

	// Server-side accounting around the run. The "start" values are read before the
	// first bot joins and are the baseline; the "end" values after every bot has left
	// and the settle wait ended.
	//
	// The return to baseline is decided on /status, read in one request per point so
	// the numbers agree with each other: non-enemy entities (entities -
	// enemies_alive) and players_online must be at or below their start values.
	// Enemies are excluded because their population grows to its budget during the
	// run and decays slowly afterwards, which says nothing about a leaked player.
	// StatusOK is false when /status could not be read at the start or at the end,
	// and then the return to baseline is unproven (a FAIL, never a silent pass).
	StatusOK               bool    `json:"status_ok"`
	StatusError            string  `json:"status_error,omitempty"`
	StatusEntitiesStart    float64 `json:"status_entities_start"`
	StatusEntitiesEnd      float64 `json:"status_entities_end"`
	EnemiesAliveStart      float64 `json:"enemies_alive_start"`
	EnemiesAliveEnd        float64 `json:"enemies_alive_end"`
	NonEnemyEntitiesStart  float64 `json:"non_enemy_entities_start"`
	NonEnemyEntitiesEnd    float64 `json:"non_enemy_entities_end"`
	StatusPlayersOnlineBeg float64 `json:"status_players_online_start"`
	StatusPlayersOnlineEnd float64 `json:"status_players_online_end"`

	// The raw /metrics readings, reported beside the /status ones. They do not
	// decide the return to baseline (raw entities include the enemies), but an
	// unscraped /metrics still fails the verdict, as before.
	ScrapeOK          bool    `json:"scrape_ok"`
	EntitiesStart     float64 `json:"entities_start"`
	EntitiesEnd       float64 `json:"entities_end"`
	PlayersOnlineBeg  float64 `json:"players_online_start"`
	PlayersOnlineEnd  float64 `json:"players_online_end"`
	KCPSessionsStart  float64 `json:"kcp_sessions_start"`
	KCPSessionsEnd    float64 `json:"kcp_sessions_end"`
	GatewayConnsStart float64 `json:"gateway_connections_start"`
	GatewayConnsEnd   float64 `json:"gateway_connections_end"`
	// SettleSec is how long the harness waited for the counts to return to the
	// baseline (at most hold + margin) and Settled whether they did.
	SettleSec float64 `json:"settle_sec"`
	Settled   bool    `json:"settled_to_baseline"`

	// Pass is the in-process churn verdict: every drop rejoined, no cycle cut off
	// or lost, a baseline for every drop, the per-session received ratio at or
	// above minReceivedRatio, and the server back at baseline. It does NOT decide
	// continuity (see Continuity). Reason names the first thing that failed.
	Pass   bool   `json:"pass"`
	Reason string `json:"reason,omitempty"`
}

// ContinuityVsRecord is the in-process continuity tally: each rejoin's first
// keyframe compared with the bot's own at-rest record on entity, position (within
// the derived tolerance) and hp. Informational only: the record is not the state
// the server holds (a hit can land between the two), so a mismatch here is not a
// G5 failure and a match is not a G5 pass. churnjudge decides G5 continuity.
type ContinuityVsRecord struct {
	Note         string `json:"note"`
	Checked      int    `json:"checked"`
	Pass         int    `json:"pass"`
	EntityPass   int    `json:"entity_pass"`
	EntityFail   int    `json:"entity_fail"`
	PositionPass int    `json:"position_pass"`
	PositionFail int    `json:"position_fail"`
	HPPass       int    `json:"hp_pass"`
	HPFail       int    `json:"hp_fail"`
	// MaxPositionDistance is the largest record-to-rejoin displacement seen, in
	// world units.
	MaxPositionDistance float64 `json:"max_position_distance_units"`
	// SampleMismatches keeps a few mismatches with detail.
	SampleMismatches []string `json:"sample_mismatches,omitempty"`
}

// ChurnSample is one drop-and-rejoin cycle as the harness saw it: everything
// churnjudge needs to find the server's hold_state line for it and judge the
// rejoin against that line. Times are the generator's wall clock, in UTC.
type ChurnSample struct {
	UserID   string `json:"user_id"`
	EntityID string `json:"entity_id"`
	Mode     string `json:"mode"`
	// DropUTC is the instant right before the bot dropped its session,
	// RejoinAttemptUTC the start of the rejoin (after the offline period) and
	// JoinOKUTC when the rejoin's JoinTokenResp OK arrived.
	DropUTC          time.Time `json:"drop_utc"`
	RejoinAttemptUTC time.Time `json:"rejoin_attempt_utc"`
	JoinOKUTC        time.Time `json:"join_ok_utc"`
	// Record is the bot's own at-rest observation, acknowledged by the server,
	// taken right before the drop (the last observation when the quiesce timed out).
	Record SampleState `json:"record"`
	// QuiesceTimeout is true when the server did not acknowledge the bot at rest
	// within churnQuiesceTimeout. SelfDamaged is true when the bot saw its entity
	// change (hp, or position beyond positionEpsilon) between Record and the drop.
	QuiesceTimeout bool `json:"quiesce_timeout"`
	SelfDamaged    bool `json:"self_damaged"`
	// After is the bot's own entity in the first keyframe after the rejoin; OK is
	// false when the keyframe did not carry it, and Tick is that keyframe's tick
	// either way.
	After SampleAfter `json:"after"`
}

// SampleState is one entity state: the server's base tick of the snapshot it was
// seen in, position and hp.
type SampleState struct {
	Tick uint64  `json:"tick"`
	X    float32 `json:"x"`
	Y    float32 `json:"y"`
	HP   int     `json:"hp"`
}

// SampleAfter is the first keyframe after a rejoin.
type SampleAfter struct {
	OK   bool    `json:"ok"`
	ID   string  `json:"id"`
	Tick uint64  `json:"tick"`
	X    float32 `json:"x"`
	Y    float32 `json:"y"`
	HP   int     `json:"hp"`
}

// ---------------------------------------------------------------- scheduling

// churnScheduler decides which bot drops next. It is deterministic: round robin
// by bot index, starting after the bot picked last, skipping bots that are not
// idle. A bot is idle only between "online and verified" and "picked", so the same
// bot can never be dropped again before its previous cycle (offline, rejoin,
// first keyframe) has finished.
type churnScheduler struct {
	mu   sync.Mutex
	busy []bool
	next int
}

// newChurnScheduler returns a scheduler for n bots, all busy until they report
// Ready: a bot that has not joined yet cannot be dropped.
func newChurnScheduler(n int) *churnScheduler {
	b := make([]bool, n)
	for i := range b {
		b[i] = true
	}
	return &churnScheduler{busy: b}
}

// Ready marks bot i online, verified and eligible for the next drop.
func (s *churnScheduler) Ready(i int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= 0 && i < len(s.busy) {
		s.busy[i] = false
	}
}

// Pick returns the next idle bot and marks it busy, or false when none is idle.
func (s *churnScheduler) Pick() (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.busy)
	for k := range n {
		i := (s.next + k) % n
		if !s.busy[i] {
			s.busy[i] = true
			s.next = (i + 1) % n
			return i, true
		}
	}
	return 0, false
}

// churnShared is what every bot of one churn run shares.
type churnShared struct {
	cfg            Config
	sched          *churnScheduler
	acct           *churnAccounting
	snapshotPeriod time.Duration
	// ticksPerSnapshot is sim_critical_hz / sim_world_hz from the server's rates
	// (0 when the ratio is not a whole number): the base ticks between two
	// consecutive snapshots of one session. Only the tick-span diagnostic of the
	// per-session accounting uses it; the received ratio does not.
	ticksPerSnapshot uint64
	// drop carries the drop order to bot i. Capacity 1: a bot is picked only when
	// idle, so a pending order is never overwritten.
	drop []chan struct{}
}

func newChurnShared(cfg Config, rates ServerRates) *churnShared {
	c := &churnShared{
		cfg:              cfg,
		sched:            newChurnScheduler(cfg.Players),
		acct:             newChurnAccounting(),
		snapshotPeriod:   rates.SnapshotPeriod(),
		ticksPerSnapshot: rates.ticksPerSnapshot(),
		drop:             make([]chan struct{}, cfg.Players),
	}
	for i := range c.drop {
		c.drop[i] = make(chan struct{}, 1)
	}
	return c
}

// dispatch runs one scheduler tick: pick the next idle bot and order it to drop.
func (c *churnShared) dispatch() {
	idx, ok := c.sched.Pick()
	if !ok {
		c.acct.skipped()
		return
	}
	select {
	case c.drop[idx] <- struct{}{}:
	default:
	}
}

// schedule issues one drop order per -churn-interval until ctx is done.
func (c *churnShared) schedule(ctx context.Context) {
	t := time.NewTicker(c.cfg.ChurnInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.dispatch()
		}
	}
}

// drain waits until no cycle is in flight, or max passes, or ctx is done. Called
// after the last drop order so cycles that are mid-offline finish instead of being
// cut off and reported as failures.
func (c *churnShared) drain(ctx context.Context, max time.Duration) {
	deadline := time.Now().Add(max)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if c.acct.inFlight() == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// tolerance is the position tolerance for an entity moving at speed, used by the
// informational comparison with the bot's own record.
func (c *churnShared) tolerance(speed float32) float64 {
	if c.cfg.ChurnPosTolerance > 0 {
		return c.cfg.ChurnPosTolerance
	}
	return PositionTolerance(speed, c.snapshotPeriod, c.cfg.InputInterval())
}

// ---------------------------------------------------------------- continuity

// entityObs is one observation of a bot's own entity.
type entityObs struct {
	OK    bool
	ID    string
	X, Y  float32
	HP    int
	Speed float32
	Tick  uint64
}

func obsOf(e messages.EntitySnapshot, tick uint64) entityObs {
	return entityObs{OK: true, ID: e.ID, X: e.X, Y: e.Y, HP: e.HP, Speed: e.Speed, Tick: tick}
}

// Continuity is the comparison of one rejoin: the three fields G5 names.
type Continuity struct {
	EntityOK   bool
	PositionOK bool
	HPOK       bool
	// Distance is the displacement between the compared state and the first one
	// after the rejoin, in world units.
	Distance  float64
	Tolerance float64
	HPBefore  int
	HPAfter   int
}

// Pass reports whether all three fields held.
func (c Continuity) Pass() bool { return c.EntityOK && c.PositionOK && c.HPOK }

// CompareContinuity compares the first keyframe after a rejoin (after) with a
// state taken before the drop (before). An absent entity fails all three:
// position and hp cannot be confirmed for an entity that is not there.
func CompareContinuity(before, after entityObs, tol float64) Continuity {
	c := Continuity{Tolerance: tol, HPBefore: before.HP, HPAfter: after.HP}
	if !after.OK {
		c.Distance = math.NaN()
		return c
	}
	c.EntityOK = after.ID == before.ID
	c.Distance = math.Hypot(float64(after.X-before.X), float64(after.Y-before.Y))
	c.PositionOK = c.EntityOK && c.Distance <= tol
	c.HPOK = c.EntityOK && after.HP == before.HP
	return c
}

// PositionTolerance is how far the server's frozen position may sit from the last
// one the bot saw, in world units, for an entity moving at speed (units/second).
//
// The bot's last observation is stale at the drop by up to one snapshot period (the
// server only sends once per period), the last input it sent can still be in
// flight, and the server keeps moving the entity along its held direction for
// serverInputCoast after input stops. After that the position is frozen: the bot
// sends no movement from the drop until its first keyframe has been recorded, and
// a held entity is Linkdead (not a target, not moved). So the bound is the
// entity's speed times those three windows, plus float32 rounding. It does NOT
// include network delay: under injected latency pass -churn-pos-tolerance
// explicitly. Used by the informational comparison with the record only;
// churnjudge compares with the server's hold_state line within positionEpsilon.
func PositionTolerance(speed float32, snapshotPeriod, inputInterval time.Duration) float64 {
	s := float64(speed)
	if s <= 0 {
		s = defaultPlayerSpeed
	}
	window := snapshotPeriod + inputInterval + serverInputCoast
	return s*window.Seconds() + positionEpsilon
}

// rejoinCheck is what the reader goroutine reports when the first keyframe after
// a rejoin arrives.
type rejoinCheck struct {
	Before entityObs
	After  entityObs
	// Tick is the keyframe's server base tick, set even when After.OK is false.
	Tick uint64
	At   time.Time
}

// churnTracker watches one bot's own entity. The reader goroutine feeds it; the
// bot's control goroutine reads it. Both go through mu.
type churnTracker struct {
	userID string

	mu     sync.Mutex
	last   entityObs
	before entityObs
	armed  atomic.Bool
	result chan rejoinCheck

	// Quiesce before a drop (see startQuiesce). quiescing is read by the input
	// loop on every tick; quiesceFrom is the tick of the first still input that
	// left the socket (0 until one has); qprev is the previous acknowledged
	// observation and qdone is set once the record has been delivered on recorded.
	quiescing   atomic.Bool
	quiesceFrom atomic.Uint64
	qprev       entityObs
	qdone       bool
	recorded    chan entityObs
}

func newChurnTracker(userID string) *churnTracker {
	return &churnTracker{userID: userID, result: make(chan rejoinCheck, 1), recorded: make(chan entityObs, 1)}
}

// startQuiesce begins the wait for an acknowledged at-rest observation. From now
// on the input loop sends still inputs (no movement, no attack) and the reader
// delivers the record on t.recorded.
func (t *churnTracker) startQuiesce() {
	t.mu.Lock()
	t.qprev = entityObs{}
	t.qdone = false
	t.mu.Unlock()
	t.quiesceFrom.Store(0)
	select {
	case <-t.recorded:
	default:
	}
	t.quiescing.Store(true)
}

// stopQuiesce ends the quiesce. Called by the control goroutine once the session
// loop has stopped, so no input is sent between the record and the drop.
func (t *churnTracker) stopQuiesce() { t.quiescing.Store(false) }

// isQuiescing reports whether the input loop must send still inputs.
func (t *churnTracker) isQuiescing() bool { return t.quiescing.Load() }

// noteQuiesceInput records the tick of the first still input sent. Only the first
// call after startQuiesce counts.
func (t *churnTracker) noteQuiesceInput(tick uint64) {
	if tick > 0 {
		t.quiesceFrom.CompareAndSwap(0, tick)
	}
}

// quiesceStep is the record rule, kept pure for the tests: given the previous
// acknowledged observation and the current one, it reports whether the current
// one is the record and what the new "previous" is. An observation counts only
// when its snapshot acknowledges the first still input (ackTick >= from); it is
// the record when the previous counted observation shows the same entity at the
// same position (within positionEpsilon), i.e. the server has processed the stop
// and the entity has stayed put for a whole snapshot period.
func quiesceStep(prev, cur entityObs, from, ackTick uint64) (entityObs, bool) {
	if !cur.OK || from == 0 || ackTick < from {
		return prev, false
	}
	if prev.OK && prev.ID == cur.ID && obsDistance(prev, cur) <= positionEpsilon {
		return cur, true
	}
	return cur, false
}

// obsDistance is the planar distance between two observations, in world units.
func obsDistance(a, b entityObs) float64 {
	return math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y))
}

// changedSince reports whether later differs from rec in hp or in position
// beyond float32 rounding: the bot's own sighting of damage between its record
// and its drop.
func changedSince(rec, later entityObs) bool {
	if !rec.OK || !later.OK {
		return false
	}
	return later.HP != rec.HP || later.ID != rec.ID || obsDistance(rec, later) > positionEpsilon
}

// isArmed reports whether a rejoin is waiting for its first keyframe. While it is,
// the bot sends no movement input (see player.loop).
func (t *churnTracker) isArmed() bool { return t.armed.Load() }

// lastObs is the newest state of the bot's own entity, ok=false when none was seen.
func (t *churnTracker) lastObs() (entityObs, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.last, t.last.OK
}

// arm starts waiting for the first keyframe after a rejoin, to be compared with
// before.
func (t *churnTracker) arm(before entityObs) {
	t.mu.Lock()
	t.before = before
	t.mu.Unlock()
	// Drop a stale result a previous, abandoned wait may have left behind.
	select {
	case <-t.result:
	default:
	}
	t.armed.Store(true)
}

// disarm abandons the wait.
func (t *churnTracker) disarm() { t.armed.Store(false) }

// observe is called by the reader after every snapshot it applied cleanly.
// ackTick is the snapshot's AckTick, used by the quiesce record rule.
func (t *churnTracker) observe(state *messages.SnapshotState, full bool, tick, ackTick uint64, at time.Time) {
	e, ok := state.Entities[t.userID]
	var obs entityObs
	if ok {
		obs = obsOf(e, tick)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.quiescing.Load() && !t.qdone {
		next, isRecord := quiesceStep(t.qprev, obs, t.quiesceFrom.Load(), ackTick)
		t.qprev = next
		if isRecord {
			t.qdone = true
			select {
			case t.recorded <- next:
			default:
			}
		}
	}
	if t.armed.Load() {
		// Recorded on a keyframe only: a delta right after a join may not carry the
		// entity at all, and a keyframe is the authoritative set.
		if !full {
			return
		}
		t.armed.Store(false)
		select {
		case t.result <- rejoinCheck{Before: t.before, After: obs, Tick: tick, At: at}:
		default:
		}
	}
	if ok {
		t.last = obs
	}
}

// ---------------------------------------------------------------- samples

// churnSample is what the bot knows about one drop before its rejoin.
type churnSample struct {
	// Record is the bot's own at-rest observation, acknowledged by the server,
	// taken just before the drop.
	Record entityObs
	// SelfLast is the bot's newest own observation right before the drop and
	// SelfDamaged whether it differed from Record (hp, or position beyond
	// positionEpsilon).
	SelfLast    entityObs
	SelfDamaged bool
	// QuiesceTimedOut is true when the server did not acknowledge the bot at rest
	// within churnQuiesceTimeout: Record is then only the last observation.
	QuiesceTimedOut bool
}

// sampleRecord builds the result's record of one cycle from what the bot saw.
func sampleRecord(userID, mode string, s churnSample, dropAt, attemptAt, joinOKAt time.Time, chk rejoinCheck) ChurnSample {
	out := ChurnSample{
		UserID:           userID,
		EntityID:         s.Record.ID,
		Mode:             mode,
		DropUTC:          dropAt.UTC(),
		RejoinAttemptUTC: attemptAt.UTC(),
		JoinOKUTC:        joinOKAt.UTC(),
		Record:           SampleState{Tick: s.Record.Tick, X: s.Record.X, Y: s.Record.Y, HP: s.Record.HP},
		QuiesceTimeout:   s.QuiesceTimedOut,
		SelfDamaged:      s.SelfDamaged,
		After:            SampleAfter{Tick: chk.Tick},
	}
	if chk.After.OK {
		out.After = SampleAfter{OK: true, ID: chk.After.ID, Tick: chk.Tick, X: chk.After.X, Y: chk.After.Y, HP: chk.After.HP}
	}
	return out
}

// ---------------------------------------------------------------- accounting

// churnAccounting is the run-wide churn tally, written by every bot.
type churnAccounting struct {
	eventUsers map[string]bool
	eventSeen  map[churnEventKey]int
	mu         sync.Mutex
	st         ChurnStats
	join       *Samples
	attempt    *Samples
	first      *Samples
	inflight   int
}

func newChurnAccounting() *churnAccounting {
	return &churnAccounting{join: NewSamples(0), attempt: NewSamples(0), first: NewSamples(0)}
}

func (a *churnAccounting) skipped() {
	a.mu.Lock()
	a.st.SkippedNoIdleBot++
	a.mu.Unlock()
}

func (a *churnAccounting) inFlight() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.inflight
}

// dropped opens a cycle.
func (a *churnAccounting) dropped() {
	a.mu.Lock()
	a.st.Drops++
	a.inflight++
	a.mu.Unlock()
}

// finished closes a cycle.
func (a *churnAccounting) finished() {
	a.mu.Lock()
	if a.inflight > 0 {
		a.inflight--
	}
	a.mu.Unlock()
}

func (a *churnAccounting) aborted() {
	a.mu.Lock()
	a.st.Aborted++
	a.mu.Unlock()
	a.finished()
}

func (a *churnAccounting) rejoinAttempted() {
	a.mu.Lock()
	a.st.RejoinsAttempted++
	a.mu.Unlock()
}

func (a *churnAccounting) noBaseline() {
	a.mu.Lock()
	a.st.NoBaseline++
	a.mu.Unlock()
}

func (a *churnAccounting) quiesceTimedOut() {
	a.mu.Lock()
	a.st.QuiesceTimeout++
	a.mu.Unlock()
}

// joined records a successful rejoin: drop->OK (offline included) and attempt->OK.
func (a *churnAccounting) joined(sinceDrop, sinceAttempt time.Duration, hold time.Duration) {
	a.mu.Lock()
	a.st.RejoinsSucceeded++
	if sinceDrop >= hold {
		a.st.RejoinsAfterHold++
	}
	a.join.AddDuration(sinceDrop)
	a.attempt.AddDuration(sinceAttempt)
	a.mu.Unlock()
}

// failure records one failed cycle under a short reason key, keeping a few details.
func (a *churnAccounting) failure(reason, detail string) {
	a.mu.Lock()
	if a.st.Failures == nil {
		a.st.Failures = map[string]int{}
	}
	a.st.Failures[reason]++
	if len(a.st.SampleFailures) < 5 {
		a.st.SampleFailures = append(a.st.SampleFailures, reason+": "+detail)
	}
	a.mu.Unlock()
}

// checked records one informational comparison with the record (continuity_vs_record)
// and the drop->keyframe latency.
func (a *churnAccounting) checked(c Continuity, sinceDrop time.Duration) {
	a.mu.Lock()
	v := &a.st.VsRecord
	v.Checked++
	a.first.AddDuration(sinceDrop)
	tally := func(ok bool, pass, fail *int) {
		if ok {
			*pass++
		} else {
			*fail++
		}
	}
	tally(c.EntityOK, &v.EntityPass, &v.EntityFail)
	tally(c.PositionOK, &v.PositionPass, &v.PositionFail)
	tally(c.HPOK, &v.HPPass, &v.HPFail)
	if c.Pass() {
		v.Pass++
	}
	if c.Tolerance > a.st.PosTolUnit {
		a.st.PosTolUnit = c.Tolerance
	}
	if !math.IsNaN(c.Distance) && c.Distance > v.MaxPositionDistance {
		v.MaxPositionDistance = c.Distance
	}
	a.mu.Unlock()
}

// recorded records one completed cycle: its sample for churnjudge, the
// informational comparison with the record, and the drop->keyframe latency. A
// mismatch with the record is kept as a detail, never as a failure: it does not
// decide anything.
func (a *churnAccounting) recorded(s ChurnSample, c Continuity, sinceDrop time.Duration) {
	a.checked(c, sinceDrop)
	a.mu.Lock()
	a.st.Samples = append(a.st.Samples, s)
	if s.SelfDamaged {
		a.st.SelfDamaged++
	}
	if !c.Pass() && len(a.st.VsRecord.SampleMismatches) < 5 {
		a.st.VsRecord.SampleMismatches = append(a.st.VsRecord.SampleMismatches,
			s.UserID+": "+continuityReason(c)+": "+continuityDetail(c, rejoinCheck{
				Before: entityObs{OK: true, ID: s.EntityID}, After: entityObs{OK: s.After.OK, ID: s.After.ID}}))
	}
	a.mu.Unlock()
}

// snapshot returns the tally with its latency distributions described.
func (a *churnAccounting) snapshot() ChurnStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.st
	out.VsRecord.MaxPositionDistance = round4(out.VsRecord.MaxPositionDistance)
	out.JoinLatency = a.join.Describe()
	out.RejoinJoinLatency = a.attempt.Describe()
	out.FirstSnapshotLatency = a.first.Describe()
	if len(a.st.Failures) > 0 {
		out.Failures = maps.Clone(a.st.Failures)
	}
	out.SampleFailures = append([]string(nil), a.st.SampleFailures...)
	out.VsRecord.SampleMismatches = append([]string(nil), a.st.VsRecord.SampleMismatches...)
	out.Samples = append([]ChurnSample(nil), a.st.Samples...)
	out.Events = append([]ChurnEvent(nil), a.st.Events...)
	if a.st.ObserverCoverage != nil {
		out.ObserverCoverage = make(map[string][]ChurnCoverageRange, len(a.st.ObserverCoverage))
		for id, ranges := range a.st.ObserverCoverage {
			out.ObserverCoverage[id] = append([]ChurnCoverageRange(nil), ranges...)
		}
	}
	return out
}

// ---------------------------------------------------------------- verdict

// churnServerView is what churn compares at one point of the run: the slice of a
// /metrics scrape (reported) and one /status read (deciding).
type churnServerView struct {
	// From /metrics.
	Entities, PlayersOnline, KCPSessions, GatewayConns float64
	// From /status, all three from the same response. StatusOK is false when the
	// read failed, and StatusErr then says why.
	StatusOK            bool
	StatusErr           string
	StatusEntities      float64
	EnemiesAlive        float64
	StatusPlayersOnline float64
}

func viewOf(gs, gw *Scrape) churnServerView {
	return churnServerView{
		Entities:      gs.Get("gameserver_entities"),
		PlayersOnline: gs.Get("gameserver_players_online"),
		KCPSessions:   gs.Get("gameserver_kcp_sessions"),
		GatewayConns:  gw.Get("gateway_connections_active"),
	}
}

// withStatus adds one /status read to the view.
func (v churnServerView) withStatus(s statusCounts, err error) churnServerView {
	if err != nil {
		v.StatusOK, v.StatusErr = false, err.Error()
		v.StatusEntities, v.EnemiesAlive, v.StatusPlayersOnline = 0, 0, 0
		return v
	}
	v.StatusOK, v.StatusErr = true, ""
	v.StatusEntities, v.EnemiesAlive, v.StatusPlayersOnline = s.Entities, s.EnemiesAlive, s.PlayersOnline
	return v
}

// NonEnemyEntities is entities - enemies_alive from the same /status read: the
// players (online or held) and anything else the server keeps that is not an
// enemy.
func (v churnServerView) NonEnemyEntities() float64 { return v.StatusEntities - v.EnemiesAlive }

// backAtBaseline reports whether the server is back where it was before the first
// bot joined: non-enemy entities (entities - enemies_alive) and players_online,
// both from one /status read, at or below their start values.
//
// Enemies are excluded on purpose. The start reading is taken before the ramp,
// when an idle map has few enemies; with players present the population grows to
// its budget and decays slowly after they leave, so raw entities stay above the
// start for minutes on an enemy-AI stack with no player entity left (#546). What
// the gate is about is a player entity (online, or held past its window) that
// does not go away, and that is in the non-enemy count. Raw /metrics entities,
// KCP sessions and gateway connections are reported next to it but do not decide:
// raw entities include the enemies, and a KCP session is reaped by its own idle
// timer. Without a /status read at both points the return is unproven: false.
func backAtBaseline(start, now churnServerView) bool {
	if !start.StatusOK || !now.StatusOK {
		return false
	}
	return now.NonEnemyEntities() <= start.NonEnemyEntities() &&
		now.StatusPlayersOnline <= start.StatusPlayersOnline
}

// finalizeChurn fills the server-side fields and the verdict of st. scrapeOK is
// about /metrics; the /status state travels in start and end. sess is the
// per-session snapshot accounting (nil when there was none) and ratio the
// client.snapshots_received_ratio it produced.
func finalizeChurn(st *ChurnStats, cfg Config, tol float64, derived bool,
	start, end churnServerView, scrapeOK bool, settle time.Duration, settled bool,
	sess *SessionSnapshotStats, ratio float64) {
	st.Mode = cfg.ChurnMode
	st.IntervalS = cfg.ChurnInterval.Seconds()
	st.OfflineS = cfg.ChurnOffline.Seconds()
	st.HoldS = cfg.ChurnHold.Seconds()
	// The largest tolerance actually applied; the default-speed one when no rejoin
	// was compared, so the report still states what would have been used.
	if st.PosTolUnit <= 0 {
		st.PosTolUnit = tol
	}
	st.PosTolUnit = round4(st.PosTolUnit)
	st.PosTolDerived = derived
	st.Continuity = continuityPendingChurnjudge
	st.VsRecord.Note = vsRecordNote
	st.ReceivedRatio = ratio
	switch {
	case sess == nil:
		st.ReceivedRatioPerSession, st.ReceivedRatioNote = false, "no per-session snapshot accounting"
	case !sess.Applied:
		st.ReceivedRatioPerSession, st.ReceivedRatioNote = false, sess.NotAppliedReason
	default:
		st.ReceivedRatioPerSession, st.ReceivedRatioNote = true, ""
	}
	st.ScrapeOK = scrapeOK
	st.EntitiesStart, st.EntitiesEnd = start.Entities, end.Entities
	st.PlayersOnlineBeg, st.PlayersOnlineEnd = start.PlayersOnline, end.PlayersOnline
	st.KCPSessionsStart, st.KCPSessionsEnd = start.KCPSessions, end.KCPSessions
	st.GatewayConnsStart, st.GatewayConnsEnd = start.GatewayConns, end.GatewayConns
	st.StatusOK = start.StatusOK && end.StatusOK
	switch {
	case !start.StatusOK:
		st.StatusError = "start: " + start.StatusErr
	case !end.StatusOK:
		st.StatusError = "end: " + end.StatusErr
	}
	st.StatusEntitiesStart, st.StatusEntitiesEnd = start.StatusEntities, end.StatusEntities
	st.EnemiesAliveStart, st.EnemiesAliveEnd = start.EnemiesAlive, end.EnemiesAlive
	st.NonEnemyEntitiesStart, st.NonEnemyEntitiesEnd = start.NonEnemyEntities(), end.NonEnemyEntities()
	st.StatusPlayersOnlineBeg, st.StatusPlayersOnlineEnd = start.StatusPlayersOnline, end.StatusPlayersOnline
	st.SettleSec = round2(settle.Seconds())
	st.Settled = settled
	st.Pass, st.Reason = churnVerdict(st)
}

// churnVerdict applies the in-process pass rule. The reason names the first
// failing check. Continuity is not in it: that is churnjudge's verdict, against
// the server's hold_state lines, and it requires this one to pass as well.
func churnVerdict(st *ChurnStats) (bool, string) {
	failures := 0
	for _, n := range st.Failures {
		failures += n
	}
	switch {
	case st.Drops == 0:
		return false, "no drops were executed (interval longer than the window, or no bot became idle)"
	case st.RejoinsSucceeded != st.RejoinsAttempted:
		return false, fmt.Sprintf("%d/%d rejoins succeeded", st.RejoinsSucceeded, st.RejoinsAttempted)
	case st.Aborted > 0:
		return false, fmt.Sprintf("%d cycle(s) cut off by the end of the run", st.Aborted)
	case st.NoBaseline > 0:
		return false, fmt.Sprintf("%d drop(s) had no baseline: the bot never saw its own entity in a snapshot", st.NoBaseline)
	case failures > 0:
		return false, fmt.Sprintf("%d failed cycle(s): %s", failures, failureSummary(st.Failures))
	case !st.ReceivedRatioPerSession:
		return false, fmt.Sprintf("snapshots_received_ratio is unproven in churn mode: the per-session ratio was not applied (%s)",
			st.ReceivedRatioNote)
	case st.ReceivedRatio < minReceivedRatio:
		return false, fmt.Sprintf("per-session snapshots_received_ratio %.2f%% below %.0f%%",
			st.ReceivedRatio*100, minReceivedRatio*100)
	case !st.StatusOK:
		return false, fmt.Sprintf("server /status was not read (%s), so the return to baseline is unproven", st.StatusError)
	case !st.Settled:
		return false, fmt.Sprintf("online count did not return to baseline: non-enemy entities %.0f (baseline %.0f), players %.0f (baseline %.0f)",
			st.NonEnemyEntitiesEnd, st.NonEnemyEntitiesStart, st.StatusPlayersOnlineEnd, st.StatusPlayersOnlineBeg)
	case !st.ScrapeOK:
		return false, "server /metrics was not scraped, so the return to baseline is unproven"
	}
	return true, ""
}

func failureSummary(m map[string]int) string {
	parts := make([]string, 0, len(m))
	for k, v := range m {
		parts = append(parts, fmt.Sprintf("%s=%d", k, v))
	}
	sortStrings(parts)
	return strings.Join(parts, ", ")
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// Failure reason keys.
const (
	churnFailGateway     = "rejoin_gateway"
	churnFailJoin        = "rejoin_join"
	churnFailNoKeyframe  = "no_keyframe"
	churnFailSessionLost = "session_lost"
)

// ---------------------------------------------------------------- report

// WriteChurnReport prints the churn accounting of every result that has one. It
// prints nothing for a run without churn.
func WriteChurnReport(w io.Writer, results []*Result) {
	for _, r := range results {
		if r == nil || r.Churn == nil {
			continue
		}
		c := r.Churn
		fmt.Fprintf(w, "\n--- churn (run %s, mode=%s, drop every %gs fleet-wide, offline %gs, hold window %gs) ---\n",
			r.RunID, c.Mode, c.IntervalS, c.OfflineS, c.HoldS)
		fmt.Fprintf(w, "  drops %d   rejoins attempted %d   succeeded %d   after hold %d   aborted %d   skipped (no idle bot) %d   no baseline %d\n",
			c.Drops, c.RejoinsAttempted, c.RejoinsSucceeded, c.RejoinsAfterHold, c.Aborted, c.SkippedNoIdleBot, c.NoBaseline)
		fmt.Fprintf(w, "  continuity: %s   samples %d   quiesce_timeout %d   self_damaged %d\n",
			continuityPendingChurnjudge, len(c.Samples), c.QuiesceTimeout, c.SelfDamaged)
		tolHow := "derived"
		if !c.PosTolDerived {
			tolHow = "fixed by -churn-pos-tolerance"
		}
		v := c.VsRecord
		fmt.Fprintf(w, "  vs_record (informational, not the G5 verdict): %d/%d match   entity %d/%d   position %d/%d (tolerance %.3f units %s, max seen %.3f)   hp %d/%d\n",
			v.Pass, v.Checked, v.EntityPass, v.Checked, v.PositionPass, v.Checked, c.PosTolUnit, tolHow,
			v.MaxPositionDistance, v.HPPass, v.Checked)
		if s := r.Client.SessionSnapshots; s != nil {
			fmt.Fprintf(w, "  received ratio: verdict %s   raw %s (validity reads raw)   per session %s (%d/%d over %d live sessions, %.1f session-seconds)   achieved world rate %s   snapshots_server_remainder %s   per-session ratio: %s\n",
				pct(r.Client.SnapshotsReceivedRatio), pct(r.Client.SnapshotsReceivedRatioRaw), pct(s.Ratio),
				s.Received, s.Expected, s.Sessions, s.LiveSessionSec,
				s.achievedText(), s.remainderText(), s.applied())
			fmt.Fprintf(w, "  tick-span diagnostic (not in the verdict): %d received / %d between first and last received ticks   off-cadence gaps %d   non-increasing ticks %d\n",
				s.TickSpan.Received, s.TickSpan.Expected, s.TickSpan.OffCadenceGaps, s.TickSpan.NonIncreasing)
		}
		fmt.Fprintf(w, "  rejoin latency (ms, p50/p99/max)   drop->join OK %.1f/%.1f/%.1f   attempt->join OK %.1f/%.1f/%.1f   drop->first keyframe %.1f/%.1f/%.1f\n",
			c.JoinLatency.P50, c.JoinLatency.P99, c.JoinLatency.Max,
			c.RejoinJoinLatency.P50, c.RejoinJoinLatency.P99, c.RejoinJoinLatency.Max,
			c.FirstSnapshotLatency.P50, c.FirstSnapshotLatency.P99, c.FirstSnapshotLatency.Max)
		if c.StatusOK {
			fmt.Fprintf(w, "  server /status   non-enemy entities %.0f -> %.0f (entities %.0f -> %.0f, enemies alive %.0f -> %.0f)   players %.0f -> %.0f   settle %.1fs (returned to baseline: %t)\n",
				c.NonEnemyEntitiesStart, c.NonEnemyEntitiesEnd, c.StatusEntitiesStart, c.StatusEntitiesEnd,
				c.EnemiesAliveStart, c.EnemiesAliveEnd, c.StatusPlayersOnlineBeg, c.StatusPlayersOnlineEnd,
				c.SettleSec, c.Settled)
		} else {
			fmt.Fprintf(w, "  server /status   not read (%s)\n", c.StatusError)
		}
		if c.ScrapeOK {
			fmt.Fprintf(w, "  server /metrics   entities %.0f -> %.0f   players %.0f -> %.0f   kcp sessions %.0f -> %.0f   gateway conns %.0f -> %.0f\n",
				c.EntitiesStart, c.EntitiesEnd, c.PlayersOnlineBeg, c.PlayersOnlineEnd,
				c.KCPSessionsStart, c.KCPSessionsEnd, c.GatewayConnsStart, c.GatewayConnsEnd)
		} else {
			fmt.Fprintln(w, "  server /metrics   not scraped")
		}
		for _, f := range c.SampleFailures {
			fmt.Fprintf(w, "  failure: %s\n", f)
		}
		for _, m := range v.SampleMismatches {
			fmt.Fprintf(w, "  vs_record mismatch (informational): %s\n", m)
		}
		if c.Pass {
			fmt.Fprintf(w, "  CHURN PASS (in process: rejoins, received ratio, return to baseline; continuity: %s)\n",
				continuityPendingChurnjudge)
		} else {
			fmt.Fprintf(w, "  CHURN FAIL: %s\n", c.Reason)
		}
	}
}
