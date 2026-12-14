package load

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/duycuong/rpg-mmo/shared/messages"
)

// pendingRejoin is a rejoin whose first keyframe has not been judged yet.
type pendingRejoin struct {
	dropAt time.Time
	sample churnSample
}

// runChurn is the churn-mode lifecycle of one bot, entered after its first join.
// It alternates between a steady session (the same loop a normal run uses) and a
// drop cycle: quiesce until the server acknowledges the bot at rest, drop, stay
// offline, rejoin with the same user id, then wait in the new session for the
// first keyframe and judge it against the hold-start state. The bot is handed back
// to the scheduler only after that verdict, so it is never dropped again mid-cycle.
func (p *player) runChurn(ctx context.Context) {
	c := p.churn
	p.tracker = newChurnTracker(p.userID)
	c.sched.Ready(p.idx)

	var pend *pendingRejoin
	for {
		sessCtx, cancel := context.WithCancel(ctx)
		loopDone := make(chan error, 1)
		go func() { loopDone <- p.loop(sessCtx) }()

		var verifyTimer *time.Timer
		var verifyC <-chan time.Time
		var resultC <-chan rejoinCheck
		if pend != nil {
			verifyTimer = time.NewTimer(p.cfg.Timeout)
			verifyC = verifyTimer.C
			resultC = p.tracker.result
		}

		// Quiesce state of this session: armed by a drop order, ended by the record
		// (or by churnQuiesceTimeout, when the last observation is the record).
		var (
			quiesceC     <-chan entityObs
			quiesceTimer *time.Timer
			quiesceTO    <-chan time.Time
			record       entityObs
			timedOut     bool
		)

		dropping := false
		for !dropping {
			select {
			case err := <-loopDone:
				cancel()
				stopTimer(verifyTimer)
				stopTimer(quiesceTimer)
				p.tracker.stopQuiesce()
				if ctx.Err() != nil {
					// The run ended under us: not a failure of the session.
					if pend != nil {
						c.acct.aborted()
					}
					return
				}
				if err == nil {
					err = errors.New("session ended")
				}
				c.acct.failure(churnFailSessionLost, err.Error())
				if pend != nil {
					c.acct.finished()
				}
				p.fail("run", err)
				return

			case chk := <-resultC:
				stopTimer(verifyTimer)
				verifyTimer, verifyC, resultC = nil, nil, nil
				s := pend.sample
				out := classifyRejoin(s, chk.After, c.tolerance(s.Record.Speed))
				c.acct.judged(s, out, chk.After, chk.At.Sub(pend.dropAt))
				pend = nil
				c.acct.finished()
				c.sched.Ready(p.idx)

			case <-verifyC:
				p.tracker.disarm()
				cancel()
				<-loopDone
				c.acct.failure(churnFailNoKeyframe, "no keyframe within "+p.cfg.Timeout.String()+" of the rejoin")
				c.acct.finished()
				p.fail("run", errors.New("no keyframe after rejoin"))
				return

			case <-c.drop[p.idx]:
				// Do not drop yet: stop moving and attacking, and wait until the
				// server acknowledges the bot at rest.
				p.tracker.startQuiesce()
				quiesceC = p.tracker.recorded
				quiesceTimer = time.NewTimer(churnQuiesceTimeout)
				quiesceTO = quiesceTimer.C

			case rec := <-quiesceC:
				record = rec
				dropping = true

			case <-quiesceTO:
				timedOut = true
				record, _ = p.tracker.lastObs()
				dropping = true
			}
		}
		stopTimer(verifyTimer)
		stopTimer(quiesceTimer)
		cancel()
		<-loopDone
		// The session loop has stopped, so no input left between the record and here.
		p.tracker.stopQuiesce()
		if ctx.Err() != nil {
			return
		}

		var ok bool
		if pend, ok = p.churnCycle(ctx, record, timedOut); !ok {
			return
		}
	}
}

// churnCycle drops the bot, keeps it offline, rejoins it and arms the continuity
// check. record is the bot's at-rest observation (zero when it never saw its own
// entity); quiesceTimedOut says the server did not acknowledge the rest in time
// and record is the last observation instead, which makes the sample
// unevaluable. It returns the pending check (nil when there is nothing to judge)
// and false when the bot is finished, because the run ended or the rejoin failed.
func (p *player) churnCycle(ctx context.Context, record entityObs, quiesceTimedOut bool) (*pendingRejoin, bool) {
	c := p.churn
	haveBase := record.OK
	sample := p.beginChurnSample(record, quiesceTimedOut)
	dropAt := time.Now()
	c.acct.dropped()
	p.dropSession(c.cfg.ChurnMode == ChurnGraceful)

	if err := sleepCtx(ctx, c.cfg.ChurnOffline); err != nil {
		c.watch.take(p.userID)
		c.acct.aborted()
		return nil, false
	}

	attemptAt := time.Now()
	c.acct.rejoinAttempted()
	if haveBase {
		// Before the dial: from here on the bot's own session could show up in a
		// peer's snapshot again, and that is not the state before the rejoin.
		p.resolveChurnSample(&sample, dropAt, attemptAt)
		// Armed BEFORE the join: the first keyframe can arrive the instant the
		// session is up, and a keyframe seen while unarmed would be gone for good.
		p.tracker.arm(record)
	}
	if phase, err := p.rejoin(ctx); err != nil {
		p.tracker.disarm()
		if ctx.Err() != nil {
			c.acct.aborted()
			return nil, false
		}
		reason := churnFailJoin
		if phase == "gateway" {
			reason = churnFailGateway
		}
		c.acct.failure(reason, err.Error())
		c.acct.finished()
		p.fail("rejoin", err)
		return nil, false
	}
	now := time.Now()
	c.acct.joined(now.Sub(dropAt), now.Sub(attemptAt), c.cfg.ChurnHold)

	if !haveBase {
		// Nothing to compare against: counted, never passed.
		c.acct.noBaseline()
		c.acct.finished()
		c.sched.Ready(p.idx)
		return nil, true
	}
	return &pendingRejoin{dropAt: dropAt, sample: sample}, true
}

// beginChurnSample opens the sample of one drop, right before the drop: it counts
// a timed-out quiesce, starts the peers watching the entity (from the record until
// the rejoin attempt) and notes whether the bot itself saw its entity change
// between the record and now. A timed-out quiesce still drops and rejoins (the
// rejoin itself is counted and must succeed), but its sample is unevaluable:
// classifyRejoin never judges it, so it can never be a pass.
func (p *player) beginChurnSample(record entityObs, quiesceTimedOut bool) churnSample {
	c := p.churn
	if quiesceTimedOut {
		c.acct.quiesceTimedOut()
	}
	sample := churnSample{Record: record, QuiesceTimedOut: quiesceTimedOut}
	if !record.OK {
		return sample
	}
	c.watch.register(p.userID)
	if last, ok := p.tracker.lastObs(); ok {
		sample.SelfLast = last
		sample.SelfDamaged = changedSince(record, last)
	}
	return sample
}

// resolveChurnSample ends the peers' watch of the entity at the rejoin attempt
// and stores the proven reference in the sample, or the reason there is none.
func (p *player) resolveChurnSample(s *churnSample, dropAt, attemptAt time.Time) {
	c := p.churn
	view, _ := c.watch.take(p.userID)
	ref, how, why := resolveReference(view, dropAt, attemptAt, c.peerFresh, c.removalExpected)
	s.RefHow, s.Unproven = how, why
	if how != "" {
		s.Ref, s.RefObserver = ref.Obs, ref.Observer
		s.RefAge = attemptAt.Sub(ref.At)
	}
}

// dropSession ends the current session the way a churn drop does. Graceful sends
// the protocol's one clean leave first (MsgDisconnect); abrupt sends nothing and
// just closes the sockets, which is a link drop as far as the server can tell. The
// bot's identity (user id, JWT) is kept for the rejoin.
func (p *player) dropSession(graceful bool) {
	if p.gsConn != nil {
		if graceful {
			if env, err := messages.NewEnvelopeAs(p.cfg.Encoding, messages.MsgDisconnect, struct{}{}); err == nil {
				_ = p.send(p.gsConn, env)
			}
		}
		_ = p.gsConn.Close()
	}
	if p.gwConn != nil {
		_ = p.gwConn.Close()
	}
	p.markSessionDown()
	p.gsConn, p.gsRead, p.gwConn, p.gwRead = nil, nil, nil, nil
	// The sealed sessions belong to the dead connection; the rejoin runs a fresh
	// handshake and installs new ones.
	p.sealedOut, p.sealedIn = nil, nil
}

// rejoin walks the same join path the first join used: gateway auth + enter world
// (or a locally minted join token for -join=direct), then the KCP dial, the join
// token round trip and, with -sealed, the sealed handshake. It returns the phase
// that failed ("gateway" or "join").
func (p *player) rejoin(ctx context.Context) (string, error) {
	if err := p.gatewayHandshake(); err != nil {
		return "gateway", err
	}
	if p.gwConn != nil && p.gwRead != nil {
		go p.holdGatewayLoop(ctx, p.gwConn, p.gwRead)
	}
	if err := p.gameServerJoin(); err != nil {
		return "join", err
	}
	return "", nil
}

func stopTimer(t *time.Timer) {
	if t != nil {
		t.Stop()
	}
}

func continuityReason(c Continuity) string {
	switch {
	case !c.EntityOK:
		return "entity_changed"
	case !c.PositionOK:
		return "position_out_of_tolerance"
	default:
		return "hp_changed"
	}
}

func continuityDetail(c Continuity, chk rejoinCheck) string {
	if !chk.After.OK {
		return "own entity absent from the first keyframe (before: id " + chk.Before.ID + ")"
	}
	return fmt.Sprintf("entity %s -> %s, distance %.3f (tolerance %.3f), hp %d -> %d",
		chk.Before.ID, chk.After.ID, c.Distance, c.Tolerance, c.HPBefore, c.HPAfter)
}
