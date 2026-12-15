package load

import (
	"math"
	"time"

	"github.com/duycuong/rpg-mmo/shared/messages"
)

// These are client heuristics for the current basic attack, not authority.
// SGL GameConstants owns the 3-unit range and 500ms simulation cooldown.
// Leave range and pacing margins for snapshot age and input transit.
const combatReach = 2.5

type combatObservation struct {
	target string
	dx, dy float64
	tick   uint64
	at     time.Time
}

func resultAttackMode(mode string) string {
	if mode == "nearest" {
		return mode
	}
	return ""
}

func combatCooldownTicks(criticalHz float64) uint64 {
	if criticalHz <= 0 {
		criticalHz = 60
	}
	return uint64(math.Ceil(criticalHz*0.75)) + 1
}

// SnapshotState resolves handles and entity deltas, but does not expand field
// masks. Preserve just the combat fields before Apply overwrites the old DTO.
// wire.proto: x=0x1, y=0x2, hp=0x4, type=0x10; zero means all present.
func expandCombatFields(state *messages.SnapshotState, snap *messages.SnapshotMessage) {
	if snap.Full {
		return
	}
	var handles map[uint32]string
	for i := range snap.Entities {
		e := &snap.Entities[i]
		if e.ChangedFields == 0 {
			continue
		}
		id := e.ID
		if id == "" && e.Handle != 0 {
			if handles == nil {
				handles = make(map[uint32]string, len(state.Entities))
				for id, old := range state.Entities {
					handles[old.Handle] = id
				}
			}
			id = handles[e.Handle]
		}
		old, ok := state.Get(id)
		if !ok {
			// Apply rejects an unknown handle and requests resync.
			continue
		}
		if e.ChangedFields&0x1 == 0 {
			e.X = old.X
		}
		if e.ChangedFields&0x2 == 0 {
			e.Y = old.Y
		}
		if e.ChangedFields&0x4 == 0 {
			e.HP = old.HP
		}
		if e.ChangedFields&0x10 == 0 {
			e.Type = old.Type
		}
	}
}

func nearestCombatObservation(state *messages.SnapshotState, selfID string, now time.Time) *combatObservation {
	self, ok := state.Get(selfID)
	if !ok || self.HP <= 0 {
		return nil
	}
	var bestID string
	var bestDX, bestDY float64
	bestDist := math.Inf(1)
	for id, e := range state.Entities {
		if id == "" || id == selfID || e.Type != "mob" || e.HP <= 0 {
			continue
		}
		dx, dy := float64(e.X-self.X), float64(e.Y-self.Y)
		dist := dx*dx + dy*dy
		if math.IsNaN(dist) || math.IsInf(dist, 0) {
			continue
		}
		if dist < bestDist || (dist == bestDist && id < bestID) {
			bestDist = dist
			bestID, bestDX, bestDY = id, dx, dy
		}
	}
	if bestID == "" {
		return nil
	}
	return &combatObservation{target: bestID, dx: bestDX, dy: bestDY, tick: state.Tick, at: now}
}

func combatInput(obs *combatObservation, now time.Time, nextAttackTick uint64) (float32, float32, string) {
	if obs == nil || now.Sub(obs.at) > time.Second {
		return 0, 0, ""
	}
	dist := math.Hypot(obs.dx, obs.dy)
	if dist > combatReach {
		return float32(obs.dx / dist), float32(obs.dy / dist), ""
	}
	if obs.tick >= nextAttackTick {
		return 0, 0, obs.target
	}
	return 0, 0, ""
}
