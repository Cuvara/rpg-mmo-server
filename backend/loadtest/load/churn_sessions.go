package load

import (
	"fmt"
	"math"
	"time"
)

// The received ratio in churn mode, counted per live session.
//
// The server's snapshots_sent counter keeps growing for a session a churn bot has
// already dropped: an abruptly dropped session stays a snapshot viewer until the
// server's dead-link check fires, a few seconds later. Dividing what the bots
// received by that counter reads as frame loss on a run where no live session
// lost a frame (#546). The server does not report per-session sends, so in churn
// mode the harness bounds what each of its OWN sessions can have been sent, from
// the time the session was live:
//
//   - A session is live from JoinTokenResp OK (join or rejoin) to the bot's drop
//     or its teardown, on the harness's monotonic clock, and only the part of that
//     interval inside the measurement window counts.
//   - The server broadcasts at most one snapshot per world tick to each viewer,
//     and it cannot tick faster than its configured SIM_WORLD_HZ (it can only
//     slip below it under load). So a session live for t seconds of the window
//     is expected ceil(t x sim_world_hz) snapshots, from the rate /status
//     reports, never from what the session received. A session that received
//     nothing, or one frame, still counts with its full expected: a lost session
//     and frames lost at a session's start or end are loss, not exclusions.
//   - Summed over every session, received / expected is the churn-mode
//     snapshots_received_ratio. Snapshots enqueued to a session after its bot
//     dropped it are outside every live interval and never enter the
//     denominator. Because the denominator uses the configured rate, a server
//     that ticks below it lowers the ratio too: the achieved world rate over the
//     window is reported next to the ratio so that tick slip can be told apart
//     from loss.
//
// Where it is not exact: per session, the send phase can put one frame more in
// the live interval than ceil(t x hz) when t x hz is a whole number, and frames
// in flight across a window edge (or a tick catch-up burst after a server stall)
// can arrive inside the interval although they were due just before it. Each of
// these is bounded by the in-flight depth at one session edge and does not grow
// with the session's length (a few frames against 900 for a 60 s session at
// 15 Hz). Everything else (frames the server coalesced or dropped, a session the
// server stopped serving, ticks below the configured rate) can only lower the
// ratio.
//
// The server's own count minus the expected total is reported as
// snapshots_server_remainder: snapshots enqueued to dropped sessions, minus any
// shortfall from the server ticking below the configured rate, plus window-edge
// skew. It may be negative and is never in the verdict.
//
// The first and last server tick of each session's in-window snapshots are kept
// as a DIAGNOSTIC only ((last - first) / ticks_per_snapshot + 1 is what was sent
// between them). It cannot see loss before the first or after the last received
// frame, so it never decides anything.

// sessionSnapshots is one game-server session of a churn bot: its live interval
// and the snapshots it received inside the measurement window.
type sessionSnapshots struct {
	// Start is JoinTokenResp OK of the join or rejoin that opened the session,
	// End the drop or the bot's teardown (zero while the session is open). Both
	// carry Go's monotonic clock reading.
	Start, End time.Time
	// Received counts in-window snapshots whose tick was above the previous one.
	Received int
	// First and Last are the ticks of the first and last of them (diagnostic).
	First, Last uint64
	// NonIncreasing counts in-window snapshots whose tick was at or below the
	// previous one (a duplicate or a reordering KCP should make impossible). They
	// are not counted as received, so they can never make up for loss.
	NonIncreasing int
	// OffCadence counts gaps between consecutive counted snapshots that were not
	// a whole multiple of ticksPerSnapshot (diagnostic).
	OffCadence int
}

// add counts one snapshot received inside the measurement window, with its
// server base tick. tps is ticksPerSnapshot (0 when unknown: no cadence check).
func (s *sessionSnapshots) add(tick, tps uint64) {
	if s.Received == 0 {
		s.First, s.Last, s.Received = tick, tick, 1
		return
	}
	if tick <= s.Last {
		s.NonIncreasing++
		return
	}
	if tps > 0 && (tick-s.Last)%tps != 0 {
		s.OffCadence++
	}
	s.Last = tick
	s.Received++
}

// tickSpanCount is the DIAGNOSTIC count of snapshots the server sent this
// session from its first to its last received one, both included, from their
// ticks. It is blind to loss before the first and after the last received frame
// and is never in the verdict.
func (s sessionSnapshots) tickSpanCount(tps uint64) int {
	if s.Received == 0 || tps == 0 {
		return 0
	}
	return int((s.Last-s.First)/tps) + 1
}

// sessionWindow is the measurement window on the harness's monotonic clock: from
// just before the clients start counting to just after they stop.
type sessionWindow struct {
	Start, End time.Time
}

// liveIn is how long the session was live inside w. A session never closed is
// taken as live to the end of the window, and one never opened as live from its
// start: both make the denominator larger, never smaller.
func (s sessionSnapshots) liveIn(w sessionWindow) time.Duration {
	from, to := s.Start, s.End
	if from.IsZero() || from.Before(w.Start) {
		from = w.Start
	}
	if to.IsZero() || to.After(w.End) {
		to = w.End
	}
	if !to.After(from) {
		return 0
	}
	return to.Sub(from)
}

// expectedSnapshots is ceil(live seconds x the configured world rate): the most
// snapshots a server ticking at that rate can send a viewer in that time, up to
// the per-edge phase described above.
func expectedSnapshots(live time.Duration, worldHz float64) int {
	if live <= 0 || worldHz <= 0 {
		return 0
	}
	return int(math.Ceil(live.Seconds() * worldHz))
}

// ticksPerSnapshot is sim_critical_hz / sim_world_hz when that is a whole positive
// number, else 0: how many base ticks one world tick (one snapshot broadcast)
// spans. Used by the tick-span diagnostic only.
func (r ServerRates) ticksPerSnapshot() uint64 {
	if r.CriticalHz <= 0 || r.WorldHz <= 0 {
		return 0
	}
	q := r.CriticalHz / r.WorldHz
	d := math.Round(q)
	if d < 1 || math.Abs(q-d) > 1e-9 {
		return 0
	}
	return uint64(d)
}

// expectedBasis is the session_snapshots.expected_basis text.
const expectedBasis = "per live session (JoinTokenResp OK to drop or teardown, monotonic clock, clipped to the measurement window): ceil(live seconds x configured sim_world_hz from /status)"

// tickSpanNote labels the diagnostic block in the result.
const tickSpanNote = "diagnostic only, never in the verdict: per session (last - first received tick) / ticks_per_snapshot + 1; blind to loss before a session's first and after its last received frame"

// aggregateSessions folds every session of every player into the churn-mode
// per-session ratio. rates are the server's rates and ratesErr the error reading
// them (nil when they came from /status): with assumed rates the configured world
// rate is unknown and nothing can be expected.
func aggregateSessions(stats []*PlayerStats, rates ServerRates, ratesErr error, w sessionWindow) *SessionSnapshotStats {
	tps := rates.ticksPerSnapshot()
	out := &SessionSnapshotStats{
		ExpectedBasis:     expectedBasis,
		ConfiguredWorldHz: rates.WorldHz,
		MinSessionRatio:   1,
		TickSpan:          SessionTickSpan{Note: tickSpanNote, TicksPerSnapshot: tps},
	}
	if w.End.After(w.Start) {
		out.WindowSec = round4(w.End.Sub(w.Start).Seconds())
	}
	worldHz := rates.WorldHz
	if ratesErr != nil {
		worldHz = 0
	}
	var live time.Duration
	for _, ps := range stats {
		if ps == nil {
			continue
		}
		for _, s := range ps.sessions {
			out.TickSpan.NonIncreasing += s.NonIncreasing
			out.TickSpan.OffCadenceGaps += s.OffCadence
			l := s.liveIn(w)
			if l <= 0 {
				// Entirely outside the window (a rejoin after it closed). Nothing it
				// received can have been counted: counting happens only inside the
				// window and inside the session.
				continue
			}
			out.Sessions++
			live += l
			out.Received += s.Received
			if s.Received < 2 {
				out.SessionsUnderTwoSnapshots++
			}
			out.TickSpan.Expected += s.tickSpanCount(tps)
			exp := expectedSnapshots(l, worldHz)
			out.Expected += exp
			if exp > 0 {
				if r := float64(s.Received) / float64(exp); r < out.MinSessionRatio {
					out.MinSessionRatio = r
				}
			}
		}
	}
	out.LiveSessionSec = round4(live.Seconds())
	out.TickSpan.Received = out.Received
	switch {
	case ratesErr != nil:
		out.NotAppliedReason = fmt.Sprintf("server rates not read from /status (%v), so the configured sim_world_hz is unknown", ratesErr)
	case rates.WorldHz <= 0:
		out.NotAppliedReason = "the server reported no sim_world_hz"
	case !w.End.After(w.Start):
		out.NotAppliedReason = "the measurement window is empty"
	case out.Sessions == 0:
		out.NotAppliedReason = "no bot session was live inside the measurement window"
	case out.Expected <= 0:
		out.NotAppliedReason = "no snapshot was expected"
	default:
		out.Applied = true
		out.Ratio = round4(float64(out.Received) / float64(out.Expected))
	}
	if !out.Applied || out.Sessions == 0 {
		out.MinSessionRatio = 0
	}
	out.MinSessionRatio = round4(out.MinSessionRatio)
	return out
}

// statusTick is the base tick counter /status reported at one instant of the
// harness's monotonic clock.
type statusTick struct {
	// At is the midpoint between sending the request and decoding the answer.
	At time.Time
	// CurrentTick is /status current_tick; HasTick false when the field was absent.
	CurrentTick uint64
	HasTick     bool
	// AchievedTickHz is /status achieved_tick_hz (0 when absent or not measured
	// yet).
	AchievedTickHz float64
}

// Sources of the achieved world rate, for the report.
const (
	achievedFromTickDelta = "/status current_tick delta between the window-edge reads / their interval on the harness's monotonic clock / (sim_critical_hz / sim_world_hz)"
	achievedFromServerHz  = "/status achieved_tick_hz at the window end (the server's short sliding window, not the whole window) / (sim_critical_hz / sim_world_hz)"
)

// setAchievedWorldRate records the server's achieved world rate over the window
// next to the ratio: (current_tick at the end read - at the start read) / the
// interval between the two reads / (sim_critical_hz / sim_world_hz). When the
// tick delta cannot be formed it falls back to the server's own achieved_tick_hz
// at the end read, and says so. Reporting only: the ratio's denominator always
// uses the configured rate, so a world rate below it explains a ratio below 1 as
// tick slip rather than loss, but never changes the ratio.
func (s *SessionSnapshotStats) setAchievedWorldRate(start, end statusTick, startErr, endErr error, rates ServerRates, ratesErr error) {
	if ratesErr != nil || rates.CriticalHz <= 0 || rates.WorldHz <= 0 {
		s.AchievedWorldHzSource = "unknown: the server's rates were not read from /status"
		return
	}
	perWorld := rates.CriticalHz / rates.WorldHz
	var why string
	switch {
	case startErr != nil:
		why = "window-start /status read failed (" + startErr.Error() + ")"
	case endErr != nil:
		why = "window-end /status read failed (" + endErr.Error() + ")"
	case !start.HasTick || !end.HasTick:
		why = "/status reported no current_tick"
	case end.CurrentTick < start.CurrentTick:
		why = "current_tick went backwards (server restarted)"
	case !end.At.After(start.At):
		why = "the two /status reads have no interval between them"
	default:
		sec := end.At.Sub(start.At).Seconds()
		s.AchievedWorldHz = round4(float64(end.CurrentTick-start.CurrentTick) / sec / perWorld)
		s.AchievedWorldHzSource = achievedFromTickDelta
		s.AchievedOverConfigured = round4(s.AchievedWorldHz / rates.WorldHz)
		return
	}
	if endErr == nil && end.AchievedTickHz > 0 {
		s.AchievedWorldHz = round4(end.AchievedTickHz / perWorld)
		s.AchievedWorldHzSource = achievedFromServerHz + "; tick delta unavailable: " + why
		s.AchievedOverConfigured = round4(s.AchievedWorldHz / rates.WorldHz)
		return
	}
	s.AchievedWorldHzSource = "unknown: " + why
}

// applied describes, for the report, whether the per-session ratio decided the
// verdict ratio.
func (s *SessionSnapshotStats) applied() string {
	if s.Applied {
		return fmt.Sprintf("applied (expected = ceil(live seconds x %g Hz configured), worst session %s, %d session(s) with fewer than two snapshots included)",
			s.ConfiguredWorldHz, pct(s.MinSessionRatio), s.SessionsUnderTwoSnapshots)
	}
	return "not applied (" + s.NotAppliedReason + ")"
}

// achievedText is the achieved world rate for the report.
func (s *SessionSnapshotStats) achievedText() string {
	if s.AchievedWorldHz <= 0 {
		return s.AchievedWorldHzSource
	}
	return fmt.Sprintf("%.3f Hz (%s of the configured %g Hz; from %s)",
		s.AchievedWorldHz, pct(s.AchievedOverConfigured), s.ConfiguredWorldHz, s.AchievedWorldHzSource)
}

// remainderText is snapshots_server_remainder for the report.
func (s *SessionSnapshotStats) remainderText() string {
	if s.ServerRemainder == nil {
		return "unknown (server not scraped)"
	}
	return fmt.Sprintf("%.0f", *s.ServerRemainder)
}
