package load

import (
	"fmt"
	"math"
)

// The received ratio in churn mode, counted per session.
//
// The server's snapshots_sent counter keeps growing for a session a churn bot has
// already dropped: an abruptly dropped session stays a snapshot viewer until the
// server's dead-link check fires, a few seconds later. Dividing what the bots
// received by that counter reads as frame loss on a run where no live session
// lost a frame (#546). The server does not report per-session sends, so in churn
// mode the harness counts what each of its OWN sessions should have received
// instead, from the snapshots that session did receive:
//
//   - The server broadcasts one snapshot per world tick to every viewer, and a
//     snapshot carries the server's BASE tick (TickLoop passes _currentTick to the
//     gather; the world group runs on base ticks with (tick - 1) % every == 0,
//     SimulationRates.RunsOn). So two consecutive snapshots of one session are
//     exactly ticksPerSnapshot = sim_critical_hz / sim_world_hz base ticks apart,
//     and a session whose first and last in-window snapshots carry ticks f and l
//     was sent (l - f) / ticksPerSnapshot + 1 snapshots between them. Anything
//     the server coalesced or dropped in between is a gap, and counts as loss.
//   - Summed over every session with at least two snapshots inside the
//     measurement window, received / expected is the churn-mode
//     snapshots_received_ratio. Snapshots enqueued to a session after its bot
//     dropped it lie after that session's last received snapshot and never enter
//     the denominator.
//
// What it cannot see: a frame lost before a session's first received snapshot in
// the window, or after its last one, leaves no gap. The server's own count minus
// the expected total is reported as snapshots_server_remainder (snapshots
// enqueued to dropped sessions plus that blind spot plus window-edge skew; it may
// be negative, because the client window is slightly wider than the scrape
// window). If any session shows a gap that is not a whole number of world ticks
// the spacing assumption is broken and the ratio is not applied at all. A
// snapshot the bot received but could not apply (it then asks for a resync) is
// not counted, exactly as SnapshotsTotal does not count it, so it reads as a gap:
// conservative.

// sessionSnapshots is the snapshot sequence one game-server session received
// inside the measurement window.
type sessionSnapshots struct {
	// Received counts in-window snapshots whose tick was above the previous one.
	Received int
	// First and Last are the ticks of the first and last of them.
	First, Last uint64
	// NonIncreasing counts in-window snapshots whose tick was at or below the
	// previous one (a duplicate or a reordering KCP should make impossible). They
	// are not counted as received, so they can never make up for a gap.
	NonIncreasing int
	// OffCadence counts gaps between consecutive counted snapshots that were not
	// a whole multiple of ticksPerSnapshot.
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

// expected is how many snapshots the server sent this session from its first to
// its last received one, both included. Exact only when every gap was a whole
// multiple of tps.
func (s sessionSnapshots) expected(tps uint64) int {
	if s.Received == 0 || tps == 0 {
		return 0
	}
	return int((s.Last-s.First)/tps) + 1
}

// ticksPerSnapshot is sim_critical_hz / sim_world_hz when that is a whole positive
// number, else 0: how many base ticks one world tick (one snapshot broadcast)
// spans.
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

// aggregateSessions folds every session of every player into the churn-mode
// per-session ratio. tps is ticksPerSnapshot; ratesErr is the error reading the
// server's rates (nil when they came from /status), because with assumed rates
// the spacing is unknown and nothing can be expected.
func aggregateSessions(stats []*PlayerStats, tps uint64, ratesErr error) *SessionSnapshotStats {
	out := &SessionSnapshotStats{TicksPerSnapshot: tps, MinSessionRatio: 1}
	for _, ps := range stats {
		if ps == nil {
			continue
		}
		for _, s := range ps.sessions {
			out.NonIncreasing += s.NonIncreasing
			out.OffCadenceGaps += s.OffCadence
			if s.Received < 2 {
				out.SessionsExcluded++
				out.SnapshotsExcluded += s.Received
				continue
			}
			out.Sessions++
			out.Received += s.Received
			if exp := s.expected(tps); exp > 0 {
				out.Expected += exp
				if r := float64(s.Received) / float64(exp); r < out.MinSessionRatio {
					out.MinSessionRatio = r
				}
			}
		}
	}
	switch {
	case ratesErr != nil:
		out.NotAppliedReason = fmt.Sprintf("server rates not read from /status (%v), so the snapshot spacing is unknown", ratesErr)
	case tps == 0:
		out.NotAppliedReason = "sim_critical_hz / sim_world_hz is not a whole number, so the snapshot spacing is unknown"
	case out.Sessions == 0:
		out.NotAppliedReason = "no session received two or more snapshots inside the measurement window"
	case out.OffCadenceGaps > 0:
		out.NotAppliedReason = fmt.Sprintf("%d snapshot gap(s) were not a whole number of world ticks (%d base ticks each), so the expected count is not exact",
			out.OffCadenceGaps, tps)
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

// applied describes, for the report, whether the per-session ratio decided the
// verdict ratio.
func (s *SessionSnapshotStats) applied() string {
	if s.Applied {
		return fmt.Sprintf("applied (%d base ticks per snapshot, worst session %s, %d non-increasing ticks ignored)",
			s.TicksPerSnapshot, pct(s.MinSessionRatio), s.NonIncreasing)
	}
	return "not applied (" + s.NotAppliedReason + ")"
}

// remainderText is snapshots_server_remainder for the report.
func (s *SessionSnapshotStats) remainderText() string {
	if s.ServerRemainder == nil {
		return "unknown (server not scraped)"
	}
	return fmt.Sprintf("%.0f", *s.ServerRemainder)
}
