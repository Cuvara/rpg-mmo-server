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
}

// runChurn is the churn-mode lifecycle of one bot, entered after its first join.
// It alternates between a steady session (the same loop a normal run uses) and a
// drop cycle: drop, stay offline, rejoin with the same user id, then wait in the
// new session for the first keyframe and judge it. The bot is handed back to the
// scheduler only after that verdict, so it is never dropped again mid-cycle.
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

		dropping := false
		for !dropping {
			select {
			case err := <-loopDone:
				cancel()
				stopTimer(verifyTimer)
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
				cont := CompareContinuity(chk.Before, chk.After, c.tolerance(chk.Before.Speed))
				c.acct.checked(cont, chk.At.Sub(pend.dropAt))
				if !cont.Pass() {
					c.acct.failure(continuityReason(cont), continuityDetail(cont, chk))
				}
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
				dropping = true
			}
		}
		stopTimer(verifyTimer)
		cancel()
		<-loopDone
		if ctx.Err() != nil {
			return
		}

		var ok bool
		if pend, ok = p.churnCycle(ctx); !ok {
			return
		}
	}
}

// churnCycle drops the bot, keeps it offline, rejoins it and arms the continuity
// check. It returns the pending check (nil when there is nothing to judge) and
// false when the bot is finished, because the run ended or the rejoin failed.
func (p *player) churnCycle(ctx context.Context) (*pendingRejoin, bool) {
	c := p.churn
	before, haveBase := p.tracker.lastObs()
	dropAt := time.Now()
	c.acct.dropped()
	p.dropSession(c.cfg.ChurnMode == ChurnGraceful)

	if err := sleepCtx(ctx, c.cfg.ChurnOffline); err != nil {
		c.acct.aborted()
		return nil, false
	}

	attemptAt := time.Now()
	c.acct.rejoinAttempted()
	// Armed BEFORE the join: the first keyframe can arrive the instant the session
	// is up, and a keyframe seen while unarmed would be gone for good.
	if haveBase {
		p.tracker.arm(before)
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
	return &pendingRejoin{dropAt: dropAt}, true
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
