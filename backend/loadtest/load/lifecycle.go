package load

import (
	"time"

	"github.com/duycuong/rpg-mmo/shared/messages"
)

// A player goroutine owns handshake timing. Its reader owns snapshot timing;
// the goroutine joins that reader before ending or replacing an attempt.
type lifecycleAttempt struct {
	dial, auth, enter, join, inWorld, total *Samples
	started, joinSent                       time.Time
	phase                                   string
	failures                                map[string]int
}

func newLifecycleAttempt() *lifecycleAttempt {
	return &lifecycleAttempt{dial: NewSamples(1), auth: NewSamples(1), enter: NewSamples(1), join: NewSamples(1), inWorld: NewSamples(1), total: NewSamples(1), failures: map[string]int{}}
}
func (a *lifecycleAttempt) fail(phase string) { a.failures[phase]++ }

// The server uses the user ID as entity ID (the same identity as churnTracker).
// Only callers without a known user ID fall back to the first applied snapshot.
func (p *player) observeLifecycle(state *messages.SnapshotState, now time.Time) {
	a := p.lifecycle
	if a == nil || a.joinSent.IsZero() {
		return
	}
	if p.userID != "" {
		if _, ok := state.Get(p.userID); !ok {
			return
		}
	}
	a.inWorld.AddDuration(now.Sub(a.joinSent))
	a.total.AddDuration(now.Sub(a.started))
	p.lifecycle = nil
}

func aggregateLifecycle(stats []*PlayerStats) SessionLifecycleStats {
	var initial, rejoin []*lifecycleAttempt
	for _, s := range stats {
		if s.initialLifecycle != nil {
			initial = append(initial, s.initialLifecycle)
		}
		rejoin = append(rejoin, s.rejoinLifecycles...)
	}
	return SessionLifecycleStats{Initial: describeLifecycle(initial), Rejoin: describeLifecycle(rejoin)}
}

func describeLifecycle(attempts []*lifecycleAttempt) LifecycleAttempt {
	dial, auth, enter, join, world, total := NewSamples(0), NewSamples(0), NewSamples(0), NewSamples(0), NewSamples(0), NewSamples(0)
	failures := map[string]int{}
	for _, a := range attempts {
		dial.Merge(a.dial)
		auth.Merge(a.auth)
		enter.Merge(a.enter)
		join.Merge(a.join)
		world.Merge(a.inWorld)
		total.Merge(a.total)
		for phase, n := range a.failures {
			failures[phase] += n
		}
	}
	return LifecycleAttempt{GatewayDial: dial.Describe(), Auth: auth.Describe(), EnterWorld: enter.Describe(), Join: join.Describe(), InWorld: world.Describe(), LoginTotal: total.Describe(), FailuresByPhase: failures}
}
