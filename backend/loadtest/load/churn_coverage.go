package load

import "github.com/duycuong/rpg-mmo/shared/messages"

// Start/End are actual snapshot ticks at which another bot saw the target.
// Adjacent observations at the configured snapshot cadence form a range.
type ChurnCoverageRange struct {
	Start uint64 `json:"start"`
	End   uint64 `json:"end"`
}

const maxCoverageRangesPerUser = 4096

func (a *churnAccounting) observeCoverage(observer string, state *messages.SnapshotState, tick, step uint64) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.st.ObserverCoverage == nil {
		a.st.ObserverCoverage = make(map[string][]ChurnCoverageRange)
	}
	for id := range a.eventUsers {
		if id == observer {
			continue
		}
		if _, ok := state.Get(id); !ok {
			continue
		}
		ranges := a.st.ObserverCoverage[id]
		at := 0
		for at < len(ranges) && ranges[at].End < tick && tick-ranges[at].End > step {
			at++
		}
		if at < len(ranges) && (ranges[at].Start <= tick || ranges[at].Start-tick <= step) {
			if tick < ranges[at].Start {
				ranges[at].Start = tick
			}
			if tick > ranges[at].End {
				ranges[at].End = tick
			}
			for at+1 < len(ranges) && (ranges[at+1].Start <= ranges[at].End || ranges[at+1].Start-ranges[at].End <= step) {
				if ranges[at+1].End > ranges[at].End {
					ranges[at].End = ranges[at+1].End
				}
				copy(ranges[at+1:], ranges[at+2:])
				ranges = ranges[:len(ranges)-1]
			}
		} else {
			if len(ranges) >= maxCoverageRangesPerUser {
				a.st.CoverageDropped++
				continue
			}
			ranges = append(ranges, ChurnCoverageRange{})
			copy(ranges[at+1:], ranges[at:len(ranges)-1])
			ranges[at] = ChurnCoverageRange{Start: tick, End: tick}
		}
		a.st.ObserverCoverage[id] = ranges
	}
}
