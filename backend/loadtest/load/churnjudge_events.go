package load

import (
	"math"

	"github.com/duycuong/rpg-mmo/shared/messages"
)

// churnJudgeHoldMarginSeconds is the uncertainty window around the estimated
// reattach tick. It is converted to base ticks for the recorded simulation Hz.
const churnJudgeHoldMarginSeconds = 0.1

func churnJudgeHoldMarginTicks(hz float64) float64 {
	return math.Round(churnJudgeHoldMarginSeconds * hz)
}

// explainChurnHP only refines an otherwise evaluable sample. A missing cancel
// line cannot establish the hold boundary, so it never explains an HP miss.
func explainChurnHP(js *JudgeSample, h HoldStateLine, s ChurnSample, reconnects []ReconnectLine, events []ChurnEvent, hz, worldEvery float64, coverage []ChurnCoverageRange) {
	var reattach *ReconnectLine
	for i := range reconnects {
		r := &reconnects[i]
		if r.UserID != s.UserID || r.LineNo <= h.LineNo || r.TS.Before(h.TS) || r.TS.After(s.JoinOKUTC.Add(churnJudgeSlack)) {
			continue
		}
		if reattach == nil || r.LineNo < reattach.LineNo {
			reattach = r
		}
	}
	if h.Kind != holdKindHold {
		return
	}
	tick := 0.0
	if reattach != nil {
		tick = float64(h.Tick) + reattach.TS.Sub(h.TS).Seconds()*hz
		js.EstimatedReattachTick = &tick
		for _, r := range coverage {
			if float64(r.End) >= tick && r.Start <= s.After.Tick {
				js.ObserverCovered = true
				break
			}
		}
	}
	expected := h.HP
	postResumeOnly := true
	holdMarginTicks := churnJudgeHoldMarginTicks(hz)
	for _, e := range events {
		if e.TargetID != s.UserID || e.Tick <= h.Tick || e.Tick > s.After.Tick || e.Amount < 0 {
			continue
		}
		if e.Type != messages.GameEventDamage && e.Type != messages.GameEventHeal {
			continue
		}
		// Labels are world snapshot ticks. This first bucket can contain
		// pre-Linkdead events already reflected in the hold-start HP.
		if float64(e.Tick-h.Tick) < worldEvery {
			js.BoundaryEvents++
			continue
		}
		if reattach == nil {
			continue
		}
		switch e.Type {
		case messages.GameEventDamage:
			expected -= int(e.Amount)
			js.ObservedDamage += int(e.Amount)
			if float64(e.Tick) < tick-holdMarginTicks {
				js.DamageDuringHold++
			}
		case messages.GameEventHeal:
			expected += int(e.Amount)
			js.ObservedHealing += int(e.Amount)
		default:
			continue
		}
		// The 100 ms margin limits hold accusations, not attribution: an
		// uncertain boundary event cannot prove damage AFTER resume.
		if float64(e.Tick) < tick {
			postResumeOnly = false
		}
	}
	if reattach == nil {
		if js.entityOK && js.positionOK && s.After.HP != h.HP && len(coverage) == 0 {
			js.Class, js.Reason = judgeUnevaluable, "no_observer"
		}
		return
	}
	js.ExpectedObservedHP = &expected
	if js.entityOK && js.positionOK && s.After.HP != h.HP && s.After.HP == expected && postResumeOnly && js.DamageDuringHold == 0 {
		js.Class = judgeExplainedDamage
		js.Reason = "hp difference explained by server DAMAGE/HEAL events after estimated reattach; neither pass nor failure"
	} else if js.entityOK && js.positionOK && s.After.HP != h.HP && !js.ObserverCovered && js.DamageDuringHold == 0 {
		js.Class, js.Reason = judgeUnevaluable, "no_observer"
	}
}
