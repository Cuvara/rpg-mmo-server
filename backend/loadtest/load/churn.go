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
// handshake included) and judges the first keyframe against the server's state at
// hold start: same entity id, position within a derived tolerance, hp equal. With
// -churn-interval 0 (the default) none of this code runs.
//
// What "the server's state at hold start" is, and how the harness learns it
// without a server change (#546):
//
//   - Quiesce. A bot ordered to drop does not drop at once. It keeps sending
//     inputs, with no movement and no attack, until a snapshot acknowledges the
//     first of them (AckTick) and shows its own entity at rest (the same position
//     as the previous acknowledged snapshot). That observation is the record. Then
//     it drops.
//   - Peer view. The server cannot know an abrupt drop happened until its
//     dead-link check fires, a few seconds later, and until then the entity is a
//     live player that enemies can hit. So the record is not yet the hold-start
//     state. Every other bot watches the dropped bot's entity in its own snapshots
//     and keeps the observation with the highest server tick. The reference a
//     rejoin is judged against is the server's state of the entity immediately
//     before the rejoin: a held entity is Linkdead (never targeted, never moved),
//     so for a hold that is the hold-start state; if the rejoin supersedes a link
//     the server has not yet found dead, it is the live state the rejoin must keep.
//   - Proof. That reference is PROVEN only when (i) the newest peer observation
//     arrived at most churnPeerFreshness before the rejoin attempt, or (ii) when
//     the entity's removal is expected (graceful drop, or an offline period at
//     least the hold window) and a peer saw it removed after the drop, having had
//     it in its immediately preceding snapshot, with no peer seeing it at or after
//     the removal tick: then the reference is that last observation before the
//     removal (save and release). Anything else is UNEVALUABLE (no_peer_view,
//     peer_view_stale, quiesce_timeout): counted with its reason, never judged,
//     never a pass, and the verdict fails. The bot's own record is never used as a
//     reference.
//   - Classification. A rejoin whose proven reference equals the record is a clean
//     sample and is judged as before. One whose state changed between the record
//     and the reference (or that the bot itself saw change before it dropped) is
//     damaged_before_hold: never a pass, counted on its own, and a failure when the
//     rejoin does not restore the reference.
//
// Which drops exist, read off the server (GameServer.cs):
//
//   - abrupt: the harness sends nothing. The server finds out from its own liveness
//     checks and then holds the entity (ServerOptions.HoldTtl). A rejoin that lands
//     before it noticed supersedes the stale connection. Either way the entity is
//     the held one, and this is the path the gate is about.
//   - graceful: the harness sends MsgDisconnect, the one clean leave there is
//     (case MsgType.Disconnect: MarkLeft + Close). The server saves and releases at
//     once, so the rejoin restores from the saved state. The hold window is not
//     exercised; the same three fields are still compared.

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

	// positionEpsilon absorbs float32 rounding of the coordinates on the wire.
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
	// the sample is UNEVALUABLE (reason quiesce_timeout): without an acknowledged
	// rest there is no record to classify against, so it can never be a pass.
	churnQuiesceTimeout = 2 * time.Second

	// churnPeerFreshnessSlack is added to two snapshot periods to give
	// churnPeerFreshness: how old the newest peer observation may be at the rejoin
	// attempt and still count as the server's state at that instant. A peer with
	// the entity in its area of interest applies a snapshot every period, so the
	// newest observation is at most one period old plus delivery jitter; two
	// periods allow one lost or late snapshot, and 50 ms covers scheduling of the
	// reader goroutines. Anything older is peer_view_stale.
	churnPeerFreshnessSlack = 50 * time.Millisecond
)

// churnPeerFreshness is 2 x the snapshot period (SIM_WORLD_HZ, from the server's
// rates) + churnPeerFreshnessSlack.
func churnPeerFreshness(snapshotPeriod time.Duration) time.Duration {
	return 2*snapshotPeriod + churnPeerFreshnessSlack
}

// Reference provenance and unevaluable reasons.
const (
	refFreshPeer      = "fresh_peer"
	refPeerSawRemoval = "peer_saw_removal"

	unevalNoPeerView     = "no_peer_view"
	unevalPeerViewStale  = "peer_view_stale"
	unevalQuiesceTimeout = "quiesce_timeout"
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
	// snapshot, so there was nothing to compare against. Not a pass: it is excluded
	// from the continuity counts and makes the verdict fail.
	NoBaseline int `json:"no_baseline"`

	// ContinuityChecked is the number of CLEAN first keyframes judged: rejoins with
	// a proven reference (the server's state just before the rejoin) equal to the
	// record the bot took at rest before it dropped. Each of the three fields is
	// counted on its own; ContinuityPass needs all three. Damaged and unevaluable
	// samples (below) are not in these counters.
	ContinuityChecked int `json:"continuity_checked"`
	ContinuityPass    int `json:"continuity_pass"`
	EntityPass        int `json:"entity_pass"`
	EntityFail        int `json:"entity_fail"`
	PositionPass      int `json:"position_pass"`
	PositionFail      int `json:"position_fail"`
	HPPass            int `json:"hp_pass"`
	HPFail            int `json:"hp_fail"`
	// MaxPositionDistance is the largest drop-to-rejoin displacement seen, in world
	// units, over the checked rejoins: how close to the tolerance the run came.
	MaxPositionDistance float64 `json:"max_position_distance_units"`

	// DamagedBeforeHold counts rejoins with a proven reference whose entity
	// changed (hp, or position beyond the tolerance) between the bot's at-rest
	// record and that reference, or that the bot itself saw change before it
	// dropped: typically an enemy hit or a kill and respawn landing before the
	// server noticed the drop. They are never passes and never hidden.
	// DamagedRestored counts those whose rejoin matched the reference on entity,
	// position (within the tolerance) and hp; DamagedNotRestored those that did
	// not, each of which is also a hold_state_not_restored failure.
	DamagedBeforeHold  int `json:"damaged_before_hold"`
	DamagedRestored    int `json:"damaged_restored"`
	DamagedNotRestored int `json:"damaged_not_restored"`
	// RefFreshPeer and RefPeerSawRemoval count the judged (clean or damaged)
	// rejoins by how their reference was proven: a peer observation no older than
	// churnPeerFreshness at the rejoin attempt, or a peer that saw the entity
	// removed after the drop (graceful save and release, or hold expiry).
	RefFreshPeer      int `json:"reference_fresh_peer"`
	RefPeerSawRemoval int `json:"reference_peer_saw_removal"`
	// Unevaluable counts rejoins with no proven reference, by reason in
	// UnevaluableReasons: no_peer_view (no other bot saw the entity after the
	// record), peer_view_stale (the newest peer observation was older than
	// churnPeerFreshness at the rejoin attempt and no qualifying removal was seen),
	// quiesce_timeout (no acknowledged rest, so no record). They are never judged
	// and never a pass; any of them fails the verdict.
	Unevaluable        int            `json:"unevaluable"`
	UnevaluableReasons map[string]int `json:"unevaluable_reasons,omitempty"`
	// QuiesceTimeout counts drops where the server did not acknowledge the bot at
	// rest within churnQuiesceTimeout. Each is also an unevaluable sample.
	QuiesceTimeout int `json:"quiesce_timeout"`
	// SampleDamaged keeps a few damaged samples with their record, reference and
	// rejoin states; SampleUnevaluable a few unevaluable ones with their reason.
	SampleDamaged     []string `json:"sample_damaged_before_hold,omitempty"`
	SampleUnevaluable []string `json:"sample_unevaluable,omitempty"`

	// JoinLatency is drop -> JoinTokenResp OK, so it INCLUDES the offline period.
	// RejoinJoinLatency is rejoin attempt start -> JoinTokenResp OK (gateway hop,
	// token, KCP dial, sealed handshake). FirstSnapshotLatency is drop -> first
	// keyframe after the rejoin, again including the offline period.
	JoinLatency          Dist `json:"join_latency"`
	RejoinJoinLatency    Dist `json:"rejoin_join_latency"`
	FirstSnapshotLatency Dist `json:"first_snapshot_latency"`

	// Failures counts failure reasons; SampleFailures keeps a few with detail.
	Failures       map[string]int `json:"failures,omitempty"`
	SampleFailures []string       `json:"sample_failures,omitempty"`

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

	// Pass is the churn verdict: every drop rejoined, every checked rejoin passed
	// all three fields, nothing unevaluable, no failure, and the server returned to
	// baseline. Reason names the first thing that failed.
	Pass   bool   `json:"pass"`
	Reason string `json:"reason,omitempty"`
}

// ---------------------------------------------------------------- scheduling

// churnScheduler decides which bot drops next. It is deterministic: round robin
// by bot index, starting after the bot picked last, skipping bots that are not
// idle. A bot is idle only between "online and verified" and "picked", so the same
// bot can never be dropped again before its previous cycle (offline, rejoin,
// continuity verdict) has finished.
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
	// peerFresh is churnPeerFreshness(snapshotPeriod).
	peerFresh time.Duration
	// removalExpected is true when the server is expected to remove a dropped
	// entity before its rejoin: a graceful drop (save and release at once) or an
	// offline period at least the hold window (hold expiry). Only then can a peer's
	// sighting of the removal prove the reference (see resolveReference).
	removalExpected bool
	// drop carries the drop order to bot i. Capacity 1: a bot is picked only when
	// idle, so a pending order is never overwritten.
	drop []chan struct{}
	// watch is the peer view of dropped bots (see churnWatch).
	watch *churnWatch
	// live counts this harness's bot game-server sessions that reached
	// JoinTokenResp OK and have not been dropped or torn down yet (see
	// sessionUp/sessionDown and the dropped-session sampler).
	live atomic.Int64
}

func newChurnShared(cfg Config, rates ServerRates) *churnShared {
	c := &churnShared{
		cfg:            cfg,
		sched:          newChurnScheduler(cfg.Players),
		acct:           newChurnAccounting(),
		snapshotPeriod: rates.SnapshotPeriod(),
		peerFresh:      churnPeerFreshness(rates.SnapshotPeriod()),
		removalExpected: cfg.ChurnMode == ChurnGraceful ||
			(cfg.ChurnHold > 0 && cfg.ChurnOffline >= cfg.ChurnHold),
		drop:  make([]chan struct{}, cfg.Players),
		watch: newChurnWatch(),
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

// tolerance is the position tolerance for an entity moving at speed.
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

// Continuity is the verdict of one rejoin: the three fields G5 names.
type Continuity struct {
	EntityOK   bool
	PositionOK bool
	HPOK       bool
	// Distance is the displacement between the last position seen before the drop
	// and the first one after the rejoin, in world units.
	Distance  float64
	Tolerance float64
	HPBefore  int
	HPAfter   int
}

// Pass reports whether all three fields held.
func (c Continuity) Pass() bool { return c.EntityOK && c.PositionOK && c.HPOK }

// CompareContinuity judges the first keyframe after a rejoin (after) against the
// last state seen before the drop (before). An absent entity fails all three:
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
// sends no movement from the drop until its first keyframe has been judged, and a
// held entity is Linkdead (not a target, not moved). So the bound is the entity's
// speed times those three windows, plus float32 rounding. It does NOT include
// network delay: under injected latency pass -churn-pos-tolerance explicitly.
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
	At     time.Time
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

// arm starts waiting for the first keyframe after a rejoin, to be judged against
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
		// Judged on a keyframe only: a delta right after a join may not carry the
		// entity at all, and a keyframe is the authoritative set.
		if !full {
			return
		}
		t.armed.Store(false)
		select {
		case t.result <- rejoinCheck{Before: t.before, After: obs, At: at}:
		default:
		}
	}
	if ok {
		t.last = obs
	}
}

// ---------------------------------------------------------------- peer view

// peerObs is one observation of a dropped bot's entity made by another bot:
// the entity as of server tick Obs.Tick, applied by bot Observer at At.
type peerObs struct {
	Obs      entityObs
	At       time.Time
	Observer int
}

// newerThan orders peer observations by server tick, the authoritative order;
// local arrival time only breaks a tie. Two observers' connections deliver
// independently, so a later arrival can carry an older tick and must not win.
func (o peerObs) newerThan(cur peerObs) bool {
	if !cur.Obs.OK {
		return o.Obs.OK
	}
	if o.Obs.Tick != cur.Obs.Tick {
		return o.Obs.Tick > cur.Obs.Tick
	}
	return !o.At.Before(cur.At)
}

// peerRemoval is one observer's sighting of a watched entity disappearing: the
// snapshot of tick Tick (applied at At) no longer had it, and Last is that same
// observer's observation in its immediately preceding applied snapshot.
type peerRemoval struct {
	Last     peerObs
	Tick     uint64
	At       time.Time
	Observer int
}

// watchEntry is the peer view of one dropped entity.
type watchEntry struct {
	// best is the observation with the highest server tick (ties: latest arrival).
	best peerObs
	// removal is the removal sighting with the highest tick, when removed.
	removal peerRemoval
	removed bool
	// prev is, per observer, its observation in its previous applied snapshot
	// since the registration (Obs.OK false when the entity was absent from it).
	// An observer not in the map has applied no snapshot since the registration.
	prev map[int]peerObs
}

// watchView is what take returns: everything the peers saw of one entity
// between its registration and the rejoin attempt.
type watchView struct {
	Best    peerObs
	BestOK  bool
	Removal peerRemoval
	Removed bool
}

// churnWatch is the peer view of dropped bots: a registry keyed by user id (which
// is also the entity id) that every bot's reader feeds with what it sees of the
// watched entities. It is the harness's only window on the server's state between
// a drop and the rejoin, when the dropped bot itself sees nothing.
//
// Why a fresh peer observation is the server's state before the rejoin: until the
// server notices an abrupt drop, the entity is a live player and can still be hit;
// once it is held it is Linkdead, which the server excludes from enemy targeting
// (PlayerTargetBuffer.cs) and from movement (InputHandler.cs), so its state is
// frozen from hold start to the rejoin. For a graceful drop the entity is saved
// and removed, so the last observation before the removal is the saved state.
// resolveReference decides when either is proven.
type churnWatch struct {
	// n is the number of watched ids, so a reader with nothing to watch (the usual
	// case) pays one atomic load per snapshot and never takes the lock.
	n  atomic.Int32
	mu sync.Mutex
	m  map[string]*watchEntry
}

func newChurnWatch() *churnWatch { return &churnWatch{m: map[string]*watchEntry{}} }

// register starts watching id. A second register of a watched id is a no-op.
func (w *churnWatch) register(id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.m[id]; ok {
		return
	}
	w.m[id] = &watchEntry{prev: map[int]peerObs{}}
	w.n.Add(1)
}

// observe is called by a bot's reader (observer, whose own user id is self) after
// every snapshot it applied cleanly. For every watched id other than its own it
// keeps the highest-tick observation, and records a removal when the entity is
// absent from this snapshot but was in this observer's immediately preceding one.
func (w *churnWatch) observe(state *messages.SnapshotState, self string, observer int, tick uint64, at time.Time) {
	if w.n.Load() == 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, ent := range w.m {
		if id == self {
			continue
		}
		prev, hadPrev := ent.prev[observer]
		e, present := state.Entities[id]
		if present {
			o := peerObs{Obs: obsOf(e, tick), At: at, Observer: observer}
			if o.newerThan(ent.best) {
				ent.best = o
			}
			ent.prev[observer] = o
			continue
		}
		if hadPrev && prev.Obs.OK && (!ent.removed || tick > ent.removal.Tick) {
			ent.removal = peerRemoval{Last: prev, Tick: tick, At: at, Observer: observer}
			ent.removed = true
		}
		ent.prev[observer] = peerObs{Observer: observer, At: at}
	}
}

// take stops watching id and returns what the peers saw of it, ok=false when it
// was not watched.
func (w *churnWatch) take(id string) (watchView, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	ent, ok := w.m[id]
	if !ok {
		return watchView{}, false
	}
	delete(w.m, id)
	w.n.Add(-1)
	return watchView{Best: ent.best, BestOK: ent.best.Obs.OK, Removal: ent.removal, Removed: ent.removed}, true
}

// resolveReference decides whether the peers proved the server's state of the
// entity immediately before the rejoin, and what it was. It returns the reference
// and how it was proven, or the unevaluable reason.
//
//   - fresh_peer: the highest-tick peer observation arrived no more than fresh
//     before the rejoin attempt (attemptAt). The entity was in the world in that
//     state a snapshot or two ago, and held (frozen) or not, that is the state
//     the rejoin must keep.
//   - peer_saw_removal: only when removalExpected. A peer saw the entity removed
//     after the drop (removal arrival not before dropAt), it had the entity in its
//     immediately preceding snapshot, and no peer saw the entity at or after the
//     removal tick (so it was not merely leaving that peer's area of interest
//     while still in the world). The reference is that last observation before
//     the removal: the state the server saved. In abrupt mode with an offline
//     period shorter than the hold the entity is never removed before the rejoin,
//     so a disappearance there is an area-of-interest exit and proves nothing.
//   - otherwise peer_view_stale when any peer saw the entity, no_peer_view when
//     none did.
func resolveReference(v watchView, dropAt, attemptAt time.Time, fresh time.Duration, removalExpected bool) (peerObs, string, string) {
	if v.BestOK && attemptAt.Sub(v.Best.At) <= fresh {
		return v.Best, refFreshPeer, ""
	}
	if removalExpected && v.Removed && !v.Removal.At.Before(dropAt) &&
		(!v.BestOK || v.Best.Obs.Tick < v.Removal.Tick) &&
		v.Removal.Last.Obs.OK && v.Removal.Last.Obs.Tick >= v.Best.Obs.Tick {
		return v.Removal.Last, refPeerSawRemoval, ""
	}
	if v.BestOK || v.Removed {
		return peerObs{}, "", unevalPeerViewStale
	}
	return peerObs{}, "", unevalNoPeerView
}

// ---------------------------------------------------------------- classification

// churnSample is everything known about one drop when its rejoin is judged.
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
	// within churnQuiesceTimeout: Record is then only the last observation, and the
	// sample is unevaluable.
	QuiesceTimedOut bool
	// Ref is the server's state of the entity immediately before the rejoin as
	// proven by the peers (see resolveReference): RefHow names the proof, empty
	// when there is none, and then Unproven names the reason. RefAge is the
	// reference observation's age at the rejoin attempt and RefObserver the bot
	// that made it.
	Ref         entityObs
	RefHow      string
	Unproven    string
	RefAge      time.Duration
	RefObserver int
}

// rejoinOutcome is the classification of one rejoin with a first keyframe.
type rejoinOutcome struct {
	// Unevaluable is the reason the sample cannot be judged (quiesce_timeout,
	// no_peer_view, peer_view_stale), empty when it was judged. An unevaluable
	// sample has no Reference, no Continuity and is never a pass.
	Unevaluable string
	// Reference is what the rejoin was compared with: the proven server state
	// before the rejoin. Never the bot's own record.
	Reference entityObs
	RefHow    string
	// Damaged is damaged_before_hold: the state changed between the record and
	// the reference. A damaged sample is never a pass.
	Damaged bool
	Cont    Continuity
}

// Restored reports, for a damaged sample, whether the rejoin matched the
// reference on all three fields.
func (o rejoinOutcome) Restored() bool { return o.Unevaluable == "" && o.Cont.Pass() }

// classifyRejoin judges the first keyframe after a rejoin (after) against the
// proven reference. Without one (or without an acknowledged rest) the sample is
// unevaluable. The rule for a clean sample is unchanged: entity, position within
// tol, hp, all three.
func classifyRejoin(s churnSample, after entityObs, tol float64) rejoinOutcome {
	switch {
	case s.QuiesceTimedOut:
		return rejoinOutcome{Unevaluable: unevalQuiesceTimeout}
	case s.RefHow == "" || !s.Ref.OK:
		reason := s.Unproven
		if reason == "" {
			reason = unevalNoPeerView
		}
		return rejoinOutcome{Unevaluable: reason}
	}
	o := rejoinOutcome{Reference: s.Ref, RefHow: s.RefHow}
	o.Damaged = s.SelfDamaged || s.Ref.ID != s.Record.ID ||
		s.Ref.HP != s.Record.HP || obsDistance(s.Ref, s.Record) > tol
	o.Cont = CompareContinuity(o.Reference, after, tol)
	return o
}

// obsText is one observation for a sample detail.
func obsText(o entityObs) string {
	if !o.OK {
		return "absent"
	}
	return fmt.Sprintf("hp %d at (%.3f, %.3f) tick %d", o.HP, o.X, o.Y, o.Tick)
}

// damagedDetail describes a damaged sample for the report.
func damagedDetail(s churnSample, o rejoinOutcome, after entityObs) string {
	return fmt.Sprintf("%s: record hp %d at (%.3f, %.3f); self-seen change before drop %t; hold start %s (%s, bot %d, %.0f ms before the rejoin); after %s; restored %t",
		s.Record.ID, s.Record.HP, s.Record.X, s.Record.Y, s.SelfDamaged,
		obsText(s.Ref), s.RefHow, s.RefObserver, float64(s.RefAge.Microseconds())/1000,
		obsText(after), o.Restored())
}

// unevaluableDetail describes an unevaluable sample for the report.
func unevaluableDetail(s churnSample, o rejoinOutcome, after entityObs) string {
	return fmt.Sprintf("%s: %s; record %s; self-seen change before drop %t; after %s",
		s.Record.ID, o.Unevaluable, obsText(s.Record), s.SelfDamaged, obsText(after))
}

// ---------------------------------------------------------------- accounting

// churnAccounting is the run-wide churn tally, written by every bot.
type churnAccounting struct {
	mu       sync.Mutex
	st       ChurnStats
	join     *Samples
	attempt  *Samples
	first    *Samples
	inflight int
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

// checked records one continuity verdict and the drop->keyframe latency.
func (a *churnAccounting) checked(c Continuity, sinceDrop time.Duration) {
	a.mu.Lock()
	a.st.ContinuityChecked++
	a.first.AddDuration(sinceDrop)
	tally := func(ok bool, pass, fail *int) {
		if ok {
			*pass++
		} else {
			*fail++
		}
	}
	tally(c.EntityOK, &a.st.EntityPass, &a.st.EntityFail)
	tally(c.PositionOK, &a.st.PositionPass, &a.st.PositionFail)
	tally(c.HPOK, &a.st.HPPass, &a.st.HPFail)
	if c.Pass() {
		a.st.ContinuityPass++
	}
	if c.Tolerance > a.st.PosTolUnit {
		a.st.PosTolUnit = c.Tolerance
	}
	if !math.IsNaN(c.Distance) && c.Distance > a.st.MaxPositionDistance {
		a.st.MaxPositionDistance = c.Distance
	}
	a.mu.Unlock()
}

func (a *churnAccounting) quiesceTimedOut() {
	a.mu.Lock()
	a.st.QuiesceTimeout++
	a.mu.Unlock()
}

// judged records one classified rejoin. An unevaluable sample goes only into the
// unevaluable counters (never judged, never a pass). A clean sample goes into the
// continuity counters exactly as before; a damaged one into its own counters, and
// a damaged one the rejoin did not restore is also a hold_state_not_restored
// failure.
func (a *churnAccounting) judged(s churnSample, o rejoinOutcome, after entityObs, sinceDrop time.Duration) {
	if o.Unevaluable != "" {
		detail := unevaluableDetail(s, o, after)
		a.mu.Lock()
		a.st.Unevaluable++
		if a.st.UnevaluableReasons == nil {
			a.st.UnevaluableReasons = map[string]int{}
		}
		a.st.UnevaluableReasons[o.Unevaluable]++
		a.first.AddDuration(sinceDrop)
		if len(a.st.SampleUnevaluable) < 5 {
			a.st.SampleUnevaluable = append(a.st.SampleUnevaluable, detail)
		}
		a.mu.Unlock()
		return
	}
	a.mu.Lock()
	switch o.RefHow {
	case refFreshPeer:
		a.st.RefFreshPeer++
	case refPeerSawRemoval:
		a.st.RefPeerSawRemoval++
	}
	a.mu.Unlock()
	if !o.Damaged {
		a.checked(o.Cont, sinceDrop)
		if !o.Cont.Pass() {
			a.failure(continuityReason(o.Cont),
				continuityDetail(o.Cont, rejoinCheck{Before: o.Reference, After: after}))
		}
		return
	}
	detail := damagedDetail(s, o, after)
	a.mu.Lock()
	a.st.DamagedBeforeHold++
	a.first.AddDuration(sinceDrop)
	if o.Restored() {
		a.st.DamagedRestored++
	} else {
		a.st.DamagedNotRestored++
	}
	if len(a.st.SampleDamaged) < 5 {
		a.st.SampleDamaged = append(a.st.SampleDamaged, detail)
	}
	a.mu.Unlock()
	if !o.Restored() {
		a.failure(churnFailHoldNotRestored, detail)
	}
}

// snapshot returns the tally with its latency distributions described.
func (a *churnAccounting) snapshot() ChurnStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.st
	out.MaxPositionDistance = round4(out.MaxPositionDistance)
	out.JoinLatency = a.join.Describe()
	out.RejoinJoinLatency = a.attempt.Describe()
	out.FirstSnapshotLatency = a.first.Describe()
	if len(a.st.Failures) > 0 {
		out.Failures = maps.Clone(a.st.Failures)
	}
	out.SampleFailures = append([]string(nil), a.st.SampleFailures...)
	out.SampleDamaged = append([]string(nil), a.st.SampleDamaged...)
	out.SampleUnevaluable = append([]string(nil), a.st.SampleUnevaluable...)
	if len(a.st.UnevaluableReasons) > 0 {
		out.UnevaluableReasons = maps.Clone(a.st.UnevaluableReasons)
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
// about /metrics; the /status state travels in start and end.
func finalizeChurn(st *ChurnStats, cfg Config, tol float64, derived bool,
	start, end churnServerView, scrapeOK bool, settle time.Duration, settled bool) {
	st.Mode = cfg.ChurnMode
	st.IntervalS = cfg.ChurnInterval.Seconds()
	st.OfflineS = cfg.ChurnOffline.Seconds()
	st.HoldS = cfg.ChurnHold.Seconds()
	// The largest tolerance actually applied; the default-speed one when no rejoin
	// was judged, so the report still states what would have been used.
	if st.PosTolUnit <= 0 {
		st.PosTolUnit = tol
	}
	st.PosTolUnit = round4(st.PosTolUnit)
	st.PosTolDerived = derived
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

// churnVerdict applies the pass rule. The reason names the first failing check.
func churnVerdict(st *ChurnStats) (bool, string) {
	failures := 0
	for _, n := range st.Failures {
		failures += n
	}
	// (Failures include continuity failures, already reported by their own case.)
	switch {
	case st.Drops == 0:
		return false, "no drops were executed (interval longer than the window, or no bot became idle)"
	case st.RejoinsSucceeded != st.RejoinsAttempted:
		return false, fmt.Sprintf("%d/%d rejoins succeeded", st.RejoinsSucceeded, st.RejoinsAttempted)
	case st.Aborted > 0:
		return false, fmt.Sprintf("%d cycle(s) cut off by the end of the run", st.Aborted)
	case st.NoBaseline > 0:
		return false, fmt.Sprintf("%d drop(s) had no baseline: the bot never saw its own entity in a snapshot", st.NoBaseline)
	case st.Unevaluable > 0:
		// No proven reference: neither a pass nor a fail of the restore, and G5 is
		// not shown while any rejoin goes unjudged.
		return false, fmt.Sprintf("%d rejoin(s) unevaluable, no proven reference (%s)",
			st.Unevaluable, failureSummary(st.UnevaluableReasons))
	case st.ContinuityChecked == 0:
		// Every judged rejoin was damaged before its hold (or none was judged): the
		// clean rule was never exercised, so G5 is not shown.
		return false, fmt.Sprintf("no clean continuity sample (damaged_before_hold %d: restored %d, not restored %d)",
			st.DamagedBeforeHold, st.DamagedRestored, st.DamagedNotRestored)
	case st.ContinuityPass != st.ContinuityChecked:
		return false, fmt.Sprintf("continuity %d/%d (entity %d/%d, position %d/%d, hp %d/%d)",
			st.ContinuityPass, st.ContinuityChecked,
			st.EntityPass, st.ContinuityChecked, st.PositionPass, st.ContinuityChecked,
			st.HPPass, st.ContinuityChecked)
	case st.DamagedNotRestored > 0:
		return false, fmt.Sprintf("%d/%d damaged_before_hold sample(s) not restored to the hold-start state",
			st.DamagedNotRestored, st.DamagedBeforeHold)
	case failures > 0:
		return false, fmt.Sprintf("%d failed cycle(s): %s", failures, failureSummary(st.Failures))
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
	// churnFailHoldNotRestored is a damaged_before_hold sample whose rejoin did not
	// match the hold-start state: a real continuity failure.
	churnFailHoldNotRestored = "hold_state_not_restored"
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
		fmt.Fprintf(w, "  drops %d   rejoins attempted %d   succeeded %d   after hold %d   aborted %d   skipped (no idle bot) %d\n",
			c.Drops, c.RejoinsAttempted, c.RejoinsSucceeded, c.RejoinsAfterHold, c.Aborted, c.SkippedNoIdleBot)
		tolHow := "derived"
		if !c.PosTolDerived {
			tolHow = "fixed by -churn-pos-tolerance"
		}
		fmt.Fprintf(w, "  continuity: %d/%d pass   entity %d/%d   position %d/%d (tolerance %.3f units %s, max seen %.3f)   hp %d/%d   no baseline %d\n",
			c.ContinuityPass, c.ContinuityChecked,
			c.EntityPass, c.ContinuityChecked,
			c.PositionPass, c.ContinuityChecked, c.PosTolUnit, tolHow, c.MaxPositionDistance,
			c.HPPass, c.ContinuityChecked, c.NoBaseline)
		fmt.Fprintf(w, "  hold-start reference: clean pass %d/%d   damaged_before_hold %d (restored %d / not restored %d)   unevaluable %d (no_peer_view %d, peer_view_stale %d, quiesce_timeout %d)   quiesce_timeout %d   proven by fresh_peer %d / peer_saw_removal %d\n",
			c.ContinuityPass, c.ContinuityChecked,
			c.DamagedBeforeHold, c.DamagedRestored, c.DamagedNotRestored,
			c.Unevaluable, c.UnevaluableReasons[unevalNoPeerView], c.UnevaluableReasons[unevalPeerViewStale],
			c.UnevaluableReasons[unevalQuiesceTimeout], c.QuiesceTimeout,
			c.RefFreshPeer, c.RefPeerSawRemoval)
		if d := r.Client.DroppedSessions; d != nil {
			fmt.Fprintf(w, "  received ratio: verdict %s   raw %s   snapshots_to_dropped_sessions_lower_bound %.0f   samples %d every %gs (%d failed)   dropped_session_adjustment: %s\n",
				pct(r.Client.SnapshotsReceivedRatio), pct(r.Client.SnapshotsReceivedRatioRaw),
				d.SnapshotsLowerBound, d.Samples, d.IntervalSec, d.SampleErrors, d.adjustment())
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
		for _, d := range c.SampleDamaged {
			fmt.Fprintf(w, "  damaged before hold: %s\n", d)
		}
		for _, d := range c.SampleUnevaluable {
			fmt.Fprintf(w, "  unevaluable: %s\n", d)
		}
		if c.Pass {
			fmt.Fprintln(w, "  CHURN PASS")
		} else {
			fmt.Fprintf(w, "  CHURN FAIL: %s\n", c.Reason)
		}
	}
}
