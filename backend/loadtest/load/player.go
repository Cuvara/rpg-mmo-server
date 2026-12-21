package load

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/sealed"
	"github.com/duycuong/rpg-mmo/shared/transport"
)

// maxFrame mirrors the 1MB cap in shared/messages.Decode.
const maxFrame = 1 << 20

// joinTokenTTL mirrors shared/constants.JoinTokenTTL (30s). Only used by
// JoinDirect, where this tool mints the token itself.
const joinTokenTTL = 30 * time.Second

// PlayerStats is one virtual player's client-observed measurements. Only
// observations made inside the measurement window are recorded; connection
// counters cover the whole run.
type PlayerStats struct {
	Teardown     TeardownPlayer
	SnapInterval *Samples // gap between consecutive MsgSnapshot arrivals (ms)
	AckLatency   *Samples // MsgInput send -> first snapshot whose ack_tick covers it (ms)

	BytesRx uint64
	BytesTx uint64

	Snapshots int
	// Resyncs counts keyframes this player had to request because a snapshot
	// referenced an entity handle it had no binding for.
	Resyncs int

	// Sealed reports that this player completed the sealed handshake.
	Sealed bool

	// SealedBindingVerified reports that this player checked the server's
	// handshake binding — which it can only do because the harness holds the
	// join-token secret. A shipped client cannot, and reports false.
	SealedBindingVerified bool

	Keyframes   int
	Deltas      int
	Inputs      int
	AttacksSent int // real-combat attack inputs sent inside the measurement window

	// Disconnect diagnostics cover graceful churn leaves and final teardown.
	GracefulLeaves         int
	DisconnectSendFailures int
	DisconnectAckTimeouts  int
	DisconnectAckUnknown   int

	// Heartbeats counts MsgPing frames answered on the game-server socket, and
	// GatewayHeartbeats the same on the held gateway socket. They are diagnostic
	// only: heartbeat frames are deliberately kept out of Snapshots, SnapInterval,
	// BytesRx and BytesTx, because a MsgPing is not gameplay traffic and counting
	// it would bias the very throughput and recv% numbers this harness exists to
	// make trustworthy. GatewayHeartbeats is written by the gateway hold goroutine
	// and must be touched atomically.
	Heartbeats        int
	GatewayHeartbeats uint64

	// sessions is the per-session accounting of a churn run, one entry per
	// game-server session this player held (see sessionSnapshots): its live
	// interval and what it received inside the window. Nil without churn. Closed
	// sessions are appended by the player goroutine after the session's reader
	// has stopped, and read only after the player has finished.
	sessions []sessionSnapshots

	JoinLatency time.Duration
	Joined      bool
	Err         error
	// ErrPhase names the phase that failed: auth, gateway, join or run, and under
	// churn also rejoin.
	ErrPhase         string
	initialLifecycle *lifecycleAttempt
	rejoinLifecycles []*lifecycleAttempt
}

func newPlayerStats(hint int) *PlayerStats {
	return &PlayerStats{
		SnapInterval: NewSamples(hint),
		AckLatency:   NewSamples(hint),
	}
}

// player is a single virtual client walking the full connection flow.
type player struct {
	teardownReady   chan<- struct{}
	teardownRelease <-chan struct{}
	teardownTracker *churnTracker
	cfg             Config
	idx             int
	runID           string
	auth            *authProvider

	userID    string
	gwJWT     string
	joinToken string
	srvAddr   string
	srvTrans  string

	gwConn net.Conn
	gwRead *bufio.Reader
	gsConn net.Conn
	gsRead *bufio.Reader

	// Sealed sessions for the GAME-SERVER socket only, installed by the sealed
	// handshake. Nil until then, and nil for ever on the gateway socket.
	sealedOut *sealed.Session
	sealedIn  *sealed.Session

	// sendMu serialises encode+seal+write across the goroutines that send for this
	// player. See sendCounted.
	sendMu sync.Mutex

	stats     *PlayerStats
	measuring *atomic.Bool

	// churn is non-nil only on a churn run (-churn-interval > 0); tracker is created
	// with it. With both nil, every churn hook below is a no-op.
	churn   *churnShared
	tracker *churnTracker
	// sess is the open game-server session of a churn bot (nil without churn and
	// between a drop and the next JoinTokenResp OK). Opened by gameServerJoin,
	// counted by the session's readLoop, closed by dropSession or at the end of
	// the bot (closeSession).
	sess *sessionSnapshots

	// Reader publishes immutable combat observations; the input loop owns pacing.
	combat           atomic.Pointer[combatObservation]
	combatCriticalHz float64
	lifecycle        *lifecycleAttempt
}

// Run executes the whole lifecycle for one virtual player and returns its
// stats. It never panics on a network failure — the failure is the measurement.
func (p *player) Run(ctx context.Context, joined chan<- struct{}) *PlayerStats {
	p.stats = newPlayerStats(int(p.cfg.Duration.Seconds()) * p.cfg.TickRate)
	defer p.closeAll()
	p.beginLifecycle(false)

	if err := p.acquireToken(ctx); err != nil {
		p.fail("auth", err)
		return p.stats
	}
	if p.cfg.RecordTeardown {
		p.teardownTracker = newChurnTracker(p.userID)
	}
	if p.churn != nil && p.churn.acct != nil {
		p.churn.acct.registerEventUser(p.userID)
	}
	if err := p.gatewayHandshake(); err != nil {
		p.fail("gateway", err)
		return p.stats
	}
	// Started before the join so that a slow join (the gateway may wait for a
	// freshly allocated game server) cannot itself exceed the gateway's 30s pong
	// timeout while nobody is answering.
	if p.gwConn != nil && p.gwRead != nil {
		go p.holdGatewayLoop(ctx, p.gwConn, p.gwRead)
	}
	start := time.Now()
	if err := p.gameServerJoin(); err != nil {
		p.fail("join", err)
		return p.stats
	}
	p.stats.JoinLatency = time.Since(start)
	p.stats.Joined = true
	select {
	case joined <- struct{}{}:
	default:
	}

	if p.churn != nil {
		p.runChurn(ctx)
		// runChurn returns only once the session's reader has stopped. A session
		// still open is live until now (the window has normally closed already,
		// and the accounting clips to it).
		p.closeSession(time.Now())
		return p.stats
	}
	if err := p.loop(ctx); err != nil {
		p.fail("run", err)
	}
	return p.stats
}

func (p *player) fail(phase string, err error) {
	p.stats.ErrPhase = phase
	p.stats.Err = err
	if p.lifecycle != nil {
		if p.lifecycle.phase == "" {
			p.lifecycle.phase = phase
		}
		p.lifecycle.fail(p.lifecycle.phase)
		p.lifecycle = nil
	}
}

func (p *player) beginLifecycle(rejoin bool) {
	a := newLifecycleAttempt()
	a.started = time.Now()
	a.phase = "auth"
	p.lifecycle = a
	if rejoin {
		p.stats.rejoinLifecycles = append(p.stats.rejoinLifecycles, a)
	} else {
		p.stats.initialLifecycle = a
	}
}

func (p *player) closeAll() {
	if p.lifecycle != nil {
		p.lifecycle.fail(p.lifecycle.phase)
		p.lifecycle = nil
	}
	if p.teardownReady != nil {
		p.teardownReady <- struct{}{}
		<-p.teardownRelease
	}
	if p.stats != nil {
		p.stats.Teardown.UserID = p.userID
		if p.teardownTracker != nil {
			if o, ok := p.teardownTracker.lastObs(); ok {
				p.stats.Teardown.LastSelf = &TeardownObservation{X: o.X, Y: o.Y, HP: o.HP, Tick: o.Tick}
			}
		}
	}
	if p.gsConn != nil {
		// Polite disconnect so the server frees the slot immediately instead of
		// holding the entity for the reconnect window. Without it, back-to-back
		// sweep levels would inherit the previous level's ghosts.
		if p.cfg.Teardown == ChurnAbrupt {
			_ = p.gsConn.Close()
		} else {
			p.stats.Teardown.DisconnectSent = p.disconnectGracefully(p.gsConn)
		}
	}
	if p.gwConn != nil {
		_ = p.gwConn.Close()
	}
}

// ---------------------------------------------------------------- auth

func (p *player) acquireToken(ctx context.Context) error {
	if p.cfg.AuthMode == AuthNakama {
		uid, tok, err := p.auth.nakamaToken(ctx)
		if err != nil {
			return err
		}
		p.userID, p.gwJWT = uid, tok
		return nil
	}
	// Pre-signed: mint exactly what Nakama's gateway_token RPC would mint. The
	// gateway verifies it locally against the shared secret, so no Nakama
	// round-trip lands in the measurement. See AuthPresigned for why.
	p.userID = fmt.Sprintf("lt-%s-%05d", p.runID, p.idx)
	tok, err := jwt.Sign(p.userID, p.cfg.JWTSecret, time.Hour)
	if err != nil {
		return fmt.Errorf("sign gateway jwt: %w", err)
	}
	p.gwJWT = tok
	return nil
}

// ---------------------------------------------------------------- gateway

func (p *player) gatewayHandshake() error {
	if p.lifecycle == nil {
		p.beginLifecycle(false)
	}
	if p.cfg.JoinMode == JoinDirect {
		p.lifecycle.phase = "join"
		// Mint the same join token the gateway would have minted: HS256 over the
		// user id with the target server's id in the `sid` claim, which is what
		// GameServer.cs verifies. No gateway socket is opened at all.
		tok, err := jwt.SignWithServer(p.userID, p.cfg.ServerID, p.cfg.JoinTokenSecret, joinTokenTTL)
		if err != nil {
			return fmt.Errorf("sign join token: %w", err)
		}
		p.joinToken = tok
		p.srvAddr = p.cfg.GameServerAddr
		p.srvTrans = transport.Gameplay
		return nil
	}
	p.lifecycle.started = time.Now()
	p.lifecycle.phase = "gateway_dial"
	dialStart := time.Now()
	conn, err := p.dialGateway(p.cfg.GatewayAddr)
	if err != nil {
		return fmt.Errorf("dial gateway: %w", err)
	}
	p.gwConn = conn
	r := bufio.NewReaderSize(conn, 8192)
	p.gwRead = r
	p.lifecycle.dial.AddDuration(time.Since(dialStart))

	var authResp messages.AuthResponse
	p.lifecycle.phase = "auth"
	authStart := time.Now()
	if err := p.roundTrip(conn, r, messages.MsgAuth,
		messages.AuthRequest{Token: p.gwJWT}, messages.MsgAuthResp, &authResp); err != nil {
		return fmt.Errorf("gateway auth: %w", err)
	}
	p.lifecycle.auth.AddDuration(time.Since(authStart))
	if !authResp.OK {
		return fmt.Errorf("gateway auth rejected: %s", authResp.Error)
	}

	var enterResp messages.EnterWorldResponse
	p.lifecycle.phase = "enter_world"
	enterStart := time.Now()
	if err := p.roundTrip(conn, r, messages.MsgEnterWorld,
		messages.EnterWorldRequest{MapID: p.cfg.MapID}, messages.MsgEnterWorldResp, &enterResp); err != nil {
		return fmt.Errorf("enter world: %w", err)
	}
	p.lifecycle.enter.AddDuration(time.Since(enterStart))
	if enterResp.Error != "" {
		return fmt.Errorf("enter world rejected: %s", enterResp.Error)
	}
	if enterResp.ServerAddr == "" || enterResp.JoinToken == "" {
		return fmt.Errorf("enter world: missing server_addr/join_token")
	}
	p.srvAddr = enterResp.ServerAddr
	p.joinToken = enterResp.JoinToken
	// Whatever the gateway advertised; dialGameServer refuses anything but kcp.
	p.srvTrans = enterResp.Transport

	if !p.cfg.HoldGateway {
		_ = conn.Close()
		p.gwConn = nil
		p.gwRead = nil
	}
	return nil
}

// ---------------------------------------------------------------- game server

func (p *player) gameServerJoin() error {
	if p.lifecycle == nil {
		p.beginLifecycle(false)
	}
	p.lifecycle.phase = "join"
	joinStart := time.Now()
	if p.cfg.JoinMode == JoinDirect {
		p.lifecycle.started = joinStart
	}
	conn, err := p.dialGameServer(p.srvTrans, p.srvAddr)
	if err != nil {
		return fmt.Errorf("dial gameserver: %w", err)
	}
	p.gsConn = conn
	p.gsRead = bufio.NewReaderSize(conn, 64*1024)

	var joinResp messages.JoinTokenResponse
	p.lifecycle.joinSent = time.Now()
	if err := p.roundTrip(conn, p.gsRead, messages.MsgJoinToken,
		messages.JoinTokenRequest{Token: p.joinToken}, messages.MsgJoinTokenResp, &joinResp); err != nil {
		return fmt.Errorf("join: %w", err)
	}
	if !joinResp.OK {
		return fmt.Errorf("join rejected: %s", joinResp.Error)
	}
	// The server may start serving the session from here on, so a churn
	// session's live interval starts here, before the sealed handshake.
	joinOKAt := time.Now()
	p.lifecycle.join.AddDuration(joinOKAt.Sub(joinStart))
	p.lifecycle.phase = "in_world"

	if p.cfg.Sealed {
		if err := p.sealSession(conn); err != nil {
			return fmt.Errorf("sealed handshake: %w", err)
		}
	}
	if p.churn != nil {
		p.openSession(joinOKAt)
	}
	return nil
}

// openSession starts the churn accounting of a new game-server session, live
// from at (JoinTokenResp OK). Any session still open is closed first.
func (p *player) openSession(at time.Time) {
	p.closeSession(at)
	p.sess = &sessionSnapshots{Start: at}
}

// closeSession ends the open churn session at at (its drop, or the end of the
// bot) and files it in the player's stats. A no-op without an open session. Call
// it only once the session's readLoop has returned.
func (p *player) closeSession(at time.Time) {
	if p.sess == nil {
		return
	}
	if p.sess.End.IsZero() {
		p.sess.End = at
	}
	p.stats.sessions = append(p.stats.sessions, *p.sess)
	p.sess = nil
}

// sealSession runs the client half of the sealed handshake and installs the two
// one-direction sessions. Every failure returns an error and the caller drops
// the connection: there is no cleartext fallback, by design.
//
// The load generator holds the join-token secret because it mints its own
// tokens, so unlike a shipped client it CAN verify the server's binding — and it
// does. That makes this harness the only client in the system that currently
// proves the man-in-the-middle defence end to end.
func (p *player) sealSession(conn net.Conn) error {
	// Verified rather than merely parsed: the harness minted this token itself,
	// so a failure here is a configuration fault worth failing on rather than a
	// peer's problem.
	claims, err := jwt.Verify(p.joinToken, p.cfg.JoinTokenSecret)
	if err != nil {
		return fmt.Errorf("read jti: %w", err)
	}

	result, err := sealed.RunClientHandshake(
		sealed.ClientHandshakeConfig{JTI: claims.Jti, JoinTokenSecret: p.cfg.JoinTokenSecret},
		func(pub []byte) error {
			return p.send(conn, mustEnvelope(p.cfg.Encoding, messages.MsgSealedClientHello,
				messages.SealedClientHello{PublicKey: pub}))
		},
		func() ([]byte, []byte, []byte, string, error) {
			env, _, err := decodeCounted(p.gsRead, nil)
			if err != nil {
				return nil, nil, nil, "", err
			}
			if env.Type != messages.MsgSealedServerHello {
				return nil, nil, nil, "", fmt.Errorf("want server hello, got type %d", env.Type)
			}
			var hello messages.SealedServerHello
			if err := env.UnmarshalPayload(&hello); err != nil {
				return nil, nil, nil, "", err
			}
			return hello.PublicKey, hello.Binding, hello.ServerSignature, hello.Error, nil
		},
	)
	if err != nil {
		return err
	}

	p.sealedOut, p.sealedIn = result.Outbound, result.Inbound
	p.stats.Sealed = true
	p.stats.SealedBindingVerified = result.BindingVerified
	return nil
}

func mustEnvelope(enc messages.Encoding, t messages.MsgType, v any) messages.Envelope {
	env, err := messages.NewEnvelopeAs(enc, t, v)
	if err != nil {
		// Only reachable for a payload type the codec has no encoder for, which
		// is a programming error rather than a runtime condition.
		panic(err)
	}
	return env
}

// pendingInput pairs a client input tick with the instant it left the socket.
type pendingInput struct {
	tick uint64
	sent time.Time
}

// loop runs the steady-state input/snapshot exchange until ctx is done.
//
// The reader owns all measurement: snapshot arrival intervals and ack latency
// are both observed on receipt. The writer only records send timestamps into a
// channel the reader drains. Combat observations use an atomic immutable pointer.
func (p *player) loop(ctx context.Context) error {
	p.combat.Store(nil)
	sentCh := make(chan pendingInput, 1024)
	readErr := make(chan error, 1)

	go func() { readErr <- p.readLoop(ctx, sentCh) }()

	ticker := time.NewTicker(p.cfg.InputInterval())
	defer ticker.Stop()

	moveX, moveY := p.movementVector()
	abuseStale := p.abusive() && p.cfg.Abuse == AbuseStale
	abuseAttack := p.abusive() && p.cfg.Abuse == AbuseAttack
	var tick uint64
	var nextAttackTick uint64
	for {
		select {
		case <-ctx.Done():
			// Give the reader a moment to drain in-flight snapshots, then stop.
			_ = p.gsConn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			<-readErr
			return nil
		case err := <-readErr:
			if err != nil {
				return fmt.Errorf("read: %w", err)
			}
			return nil
		case <-ticker.C:
			// Churn: after a rejoin the bot stays still until its first keyframe has
			// been judged, so the position it is compared with is the frozen one.
			if p.tracker != nil && p.tracker.isArmed() {
				continue
			}
			// Churn quiesce before a drop: still inputs (no movement, no attack, abuse
			// off) with an advancing tick, so the server acknowledges them and the
			// entity comes to rest before the bot drops (see churnTracker.startQuiesce).
			quiesce := p.tracker != nil && p.tracker.isQuiescing()
			// A stale-tick abuser never advances its counter past the first input, so
			// every later frame trips the server's monotonic check. Tick 1 is sent once
			// legitimately, which is what makes the rest STALE rather than merely odd.
			if quiesce || !abuseStale || tick == 0 {
				tick++
			}

			msg := messages.InputMessage{Tick: tick, MoveX: moveX, MoveY: moveY}
			var combatObs *combatObservation
			if quiesce {
				msg.MoveX, msg.MoveY = 0, 0
			} else if abuseAttack {
				// An id no entity will ever have. The server resolves it, fails, and
				// records attack_target_unresolved.
				msg.AttackTargetID = "no-such-entity-" + strconv.Itoa(p.idx)
			} else if p.cfg.Attack == "nearest" {
				combatObs = p.combat.Load()
				msg.MoveX, msg.MoveY, msg.AttackTargetID = combatInput(combatObs, time.Now(), nextAttackTick)
			}

			env, err := messages.NewEnvelopeAs(p.cfg.Encoding, messages.MsgInput, msg)
			if err != nil {
				return fmt.Errorf("encode input: %w", err)
			}
			now := time.Now()
			n, err := p.sendCounted(p.gsConn, env)
			if err != nil {
				return fmt.Errorf("send input %d: %w", tick, err)
			}
			if quiesce {
				p.tracker.noteQuiesceInput(tick)
			}
			if combatObs != nil && msg.AttackTargetID != "" {
				nextAttackTick = combatObs.tick + combatCooldownTicks(p.combatCriticalHz)
			}
			if p.measuring.Load() {
				atomic.AddUint64(&p.stats.BytesTx, uint64(n))
				p.stats.Inputs++
				if p.cfg.Attack == "nearest" && msg.AttackTargetID != "" {
					p.stats.AttacksSent++
				}
				select {
				case sentCh <- pendingInput{tick: tick, sent: now}:
				default: // reader is behind; drop the pairing rather than block the tick
				}
			}
		}
	}
}

// readLoop consumes frames until the socket errors or ctx is done, recording
// snapshot intervals, ack latency and received bytes.
func (p *player) readLoop(ctx context.Context, sentCh <-chan pendingInput) error {
	var (
		lastSnap time.Time
		pending  []pendingInput
	)
	// Reconstructs authoritative state the way the Unity client will, which is
	// also what makes interned handles resolvable.
	state := messages.NewSnapshotState()
	var churnEvents churnEventDecoder
	// Churn only: one readLoop serves one game-server session (opened at
	// JoinTokenResp OK by gameServerJoin), and the snapshots it receives inside
	// the window are counted on that session. The player closes and files it
	// after this reader has returned.
	var sess *sessionSnapshots
	if p.churn != nil {
		sess = p.sess
	}
	for {
		if ctx.Err() != nil {
			return nil
		}
		// A generous deadline: it exists to unblock shutdown, not to police the
		// server. A real stall shows up as a huge snapshot interval, which is the
		// measurement we want, not as a timeout error.
		if err := p.gsConn.SetReadDeadline(time.Now().Add(p.cfg.Timeout)); err != nil {
			return err
		}
		env, n, err := decodeCounted(p.gsRead, p.sealedIn)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				return fmt.Errorf("no frame for %s (server stalled or dropped us)", p.cfg.Timeout)
			}
			if err == io.EOF {
				return fmt.Errorf("server closed the connection")
			}
			return err
		}
		// Heartbeat first, and before any byte is attributed to gameplay. The
		// game server pings every 10s and closes any connection that has not
		// answered within 30s (Connection.cs, PingInterval/PongTimeout), so a
		// reader that merely skips MsgPing evicts itself out of every run that
		// outlives the timeout — which is why a *slower* ramp used to fail more.
		if env.Type == messages.MsgPing || env.Type == messages.MsgPong {
			if env.Type == messages.MsgPing {
				if err := p.answerPing(p.gsConn, env); err != nil {
					if ctx.Err() != nil {
						return nil
					}
					return fmt.Errorf("game server heartbeat: %w", err)
				}
				p.stats.Heartbeats++
			}
			continue
		}
		now := time.Now()
		measuring := p.measuring.Load()
		if measuring {
			atomic.AddUint64(&p.stats.BytesRx, uint64(n))
		}
		if env.Type != messages.MsgSnapshot {
			continue
		}
		var snap messages.SnapshotMessage
		// Encoding-aware: the payload is whatever this connection speaks. Decoding
		// it as JSON unconditionally silently drops every snapshot under -encoding
		// proto, which reads as "server sent nothing" rather than as an error.
		if err := env.UnmarshalPayload(&snap); err != nil {
			continue
		}

		// Resolve interned entity handles the way a real client must. This is not
		// bookkeeping for its own sake: without it the generator would happily
		// consume handle-only entities with empty ids and report a smaller
		// bandwidth number for a stream it never actually reconstructed — the
		// same shape as the run that reported a 97% saving because its clients
		// had died.
		if p.cfg.Attack == "nearest" {
			expandCombatFields(state, &snap)
		}
		if err := state.Apply(snap); err != nil {
			p.combat.Store(nil)
			// Desynchronised: the only correct response is to ask for a keyframe,
			// which resets the handle space on both sides. Counted, so a run that
			// is quietly resyncing every tick is visible rather than merely slow.
			p.stats.Resyncs++
			if rq, encErr := messages.NewEnvelopeAs(p.cfg.Encoding, messages.MsgResync, struct{}{}); encErr == nil {
				_ = p.send(p.gsConn, rq)
			}
			continue
		}
		if p.churn != nil && p.churn.acct != nil {
			churnEvents.observe(p.churn.acct, p.userID, snap)
			p.churn.acct.observeCoverage(p.userID, state, snap.Tick, p.churn.ticksPerSnapshot)
		}
		if p.cfg.Attack == "nearest" {
			p.combat.Store(nearestCombatObservation(state, p.userID, now))
		}
		p.observeLifecycle(state, now)
		if p.tracker != nil {
			p.tracker.observe(state, snap.Full, snap.Tick, snap.AckTick, now)
		}
		if p.teardownTracker != nil {
			p.teardownTracker.observe(state, snap.Full, snap.Tick, snap.AckTick, now)
		}

		if !measuring {
			// Outside the window: keep the interval anchor fresh so the first
			// in-window sample is a real gap, not a gap that spans the warmup.
			lastSnap = now
			// Drain send timestamps so they do not age into the window.
			pending = drainPending(pending, sentCh)
			pending = pending[:0]
			continue
		}

		p.stats.Snapshots++
		if sess != nil {
			sess.add(snap.Tick, p.churn.ticksPerSnapshot)
		}
		if snap.Full {
			p.stats.Keyframes++
		} else {
			p.stats.Deltas++
		}
		if !lastSnap.IsZero() {
			p.stats.SnapInterval.AddDuration(now.Sub(lastSnap))
		}
		lastSnap = now

		pending = drainPending(pending, sentCh)
		if snap.AckTick > 0 {
			// Every input whose tick the server has now acknowledged gets exactly
			// one latency sample, taken against the first snapshot that covers it.
			cut := 0
			for _, pi := range pending {
				if pi.tick <= snap.AckTick {
					p.stats.AckLatency.AddDuration(now.Sub(pi.sent))
					cut++
					continue
				}
				break
			}
			pending = pending[cut:]
		}
	}
}

// ---------------------------------------------------------------- heartbeat

// answerPing replies to a heartbeat probe with a MsgPong carrying the probe's
// own timestamp, exactly as the gateway's handlePing and Connection.HandlePing
// do. The timestamp is echoed, never regenerated: the peer uses it to measure
// RTT, so inventing a value would corrupt the peer's own measurement.
//
// The reply is built with env.Reply, so it goes back in whichever encoding the
// probe arrived in and a -encoding=proto run never answers in JSON.
//
// It deliberately uses send (not sendCounted): the pong is harness overhead,
// not gameplay traffic, so its bytes must stay out of BytesTx. send still goes
// through sendCounted's per-player lock, which is what keeps a sealed pong from
// racing the input writer's sealed frames.
func (p *player) answerPing(conn net.Conn, env messages.Envelope) error {
	var ping messages.PingMessage
	if err := env.UnmarshalPayload(&ping); err != nil {
		return fmt.Errorf("decode ping: %w", err)
	}
	pong, err := env.Reply(messages.MsgPong, messages.PongMessage{
		Timestamp:  ping.Timestamp,
		ServerTime: time.Now().UnixMilli(),
	})
	if err != nil {
		return fmt.Errorf("encode pong: %w", err)
	}
	if err := p.send(conn, pong); err != nil {
		return fmt.Errorf("send pong: %w", err)
	}
	return nil
}

// holdGatewayLoop keeps the gateway socket alive for the whole run when
// -hold-gateway is set.
//
// The gateway runs the same heartbeat (gateway/server/connection.go,
// pingInterval 10s / pongTimeout 30s) and nothing else was ever reading this
// socket, so a "held" gateway connection was in fact dropped after 30s and the
// gateway-side load the flag exists to produce silently disappeared partway
// through every long run.
//
// Failures here never fail the player: the gateway is out of the gameplay data
// path once EnterWorld has returned (ADR-3), and the closing socket at shutdown
// is a normal error, not a measurement.
func (p *player) holdGatewayLoop(ctx context.Context, conn net.Conn, r io.Reader) {
	for {
		if ctx.Err() != nil {
			return
		}
		if err := conn.SetReadDeadline(time.Now().Add(p.cfg.Timeout)); err != nil {
			return
		}
		env, _, err := decodeCounted(r, nil)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue // idle gateway socket: nothing to answer, keep waiting
			}
			return
		}
		if env.Type != messages.MsgPing {
			continue
		}
		if err := p.answerPing(conn, env); err != nil {
			return
		}
		atomic.AddUint64(&p.stats.GatewayHeartbeats, 1)
	}
}

// drainPending moves everything currently buffered in ch onto the tail of dst.
func drainPending(dst []pendingInput, ch <-chan pendingInput) []pendingInput {
	for {
		select {
		case pi := <-ch:
			dst = append(dst, pi)
		default:
			return dst
		}
	}
}

// abusive reports whether THIS player is one of the misbehaving ones.
//
// Selected by index, the same mechanism MovementSpread uses, so a run is
// reproducible and "2 of 50 players cheat" is expressible rather than
// all-or-nothing.
func (p *player) abusive() bool {
	return p.cfg.AbusePlayers > 0 &&
		p.cfg.Abuse != "" && p.cfg.Abuse != AbuseNone &&
		p.idx < p.cfg.AbusePlayers
}

// movementVector returns the input direction this player drives every tick.
func (p *player) movementVector() (float32, float32) {
	if p.abusive() && p.cfg.Abuse == AbuseDirection {
		// Far beyond GameConstants.MaxInputMagnitude, so ResolveDirection returns
		// Rejected and the server records invalid_direction.
		//
		// A large FINITE value, not NaN or +Inf, deliberately: encoding/json cannot
		// represent those and the loadtest still supports the legacy json arm, so a
		// non-finite vector would fail to encode client-side and never reach the
		// server at all. The server refuses both identically.
		return 1e6, 1e6
	}

	switch p.cfg.Movement {
	case MovementStill:
		return 0, 0
	case MovementSpread:
		// Distinct heading per player inside the +X/+Y quadrant, so nobody is
		// clamped against the map's zero edge.
		angle := (math.Pi / 2) * float64(p.idx) / float64(maxInt(p.cfg.Players-1, 1))
		return float32(math.Cos(angle)), float32(math.Sin(angle))
	default: // MovementCluster
		return 1, 0
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// ---------------------------------------------------------------- wire utils

// dialGateway opens the client<->gateway hop, which is always TCP.
func (p *player) dialGateway(addr string) (net.Conn, error) {
	target := NormalizeDialAddr(addr)
	conn, err := transport.Dial(transport.KindTCP, target, p.cfg.Timeout)
	if err != nil {
		return nil, fmt.Errorf("dial gateway %s: %w", target, err)
	}
	if p.cfg.GatewayTLS {
		host, _, err := net.SplitHostPort(target)
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, InsecureSkipVerify: p.cfg.GatewayTLSInsecure}
		if p.cfg.GatewayCA != "" {
			pem, err := os.ReadFile(p.cfg.GatewayCA)
			if err != nil {
				_ = conn.Close()
				return nil, fmt.Errorf("gateway CA: %w", err)
			}
			cfg.RootCAs = x509.NewCertPool()
			if !cfg.RootCAs.AppendCertsFromPEM(pem) {
				_ = conn.Close()
				return nil, fmt.Errorf("gateway CA: no certificates")
			}
		}
		tc := tls.Client(conn, cfg)
		_ = tc.SetDeadline(time.Now().Add(p.cfg.Timeout))
		if err := tc.Handshake(); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("gateway TLS: %w", err)
		}
		_ = tc.SetDeadline(time.Time{})
		return tc, nil
	}
	return conn, nil
}

// dialGameServer opens the gameplay hop. advertised is what the gateway put
// in EnterWorldResponse.Transport; anything but kcp fails the player instead
// of falling back, exactly as a real client does.
func (p *player) dialGameServer(advertised, addr string) (net.Conn, error) {
	target := NormalizeDialAddr(addr)
	conn, err := transport.DialGameplay(advertised, target, p.cfg.Timeout, transport.WithKey(p.cfg.TransportKey))
	if err != nil {
		return nil, fmt.Errorf("dial game server %s: %w", target, err)
	}
	return conn, nil
}

func (p *player) send(conn net.Conn, env messages.Envelope) error {
	_, err := p.sendCounted(conn, env)
	return err
}

// encodeFrame seals only on the GAME-SERVER socket. The gateway hop has its own
// (still-unencrypted) trust model, and sealing it with these keys would be
// meaningless — the keys are derived from a join token the gateway issues.
func (p *player) encodeFrame(conn net.Conn, env messages.Envelope) ([]byte, error) {
	body, err := messages.Encode(env)
	if err != nil || p.sealedOut == nil || conn != p.gsConn {
		return body, err
	}
	inner, err := messages.EncodeBody(env)
	if err != nil {
		return nil, err
	}
	frame, err := p.sealedOut.Seal(inner)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 4+len(frame))
	binary.BigEndian.PutUint32(out[:4], uint32(len(frame)))
	copy(out[4:], frame)
	return out, nil
}

// sendCounted encodes, seals and writes one frame.
//
// It is called from several goroutines per player (the input writer, the reader's
// pong reply and its resync request), so the whole encode+seal+write sequence runs
// under sendMu. sealed.Session.Seal is not safe for concurrent use (a plain
// sendSeq++ and one shared seal buffer), and the sealed counter must reach the wire
// in seal order or the server's strict replay window rejects the frame and closes
// the session. The lock is held across Write on purpose: sealing n and then writing
// n+1 first is exactly the reordering it prevents. Write is bounded by the write
// deadline, so a stuck socket cannot hold the lock for ever.
func (p *player) sendCounted(conn net.Conn, env messages.Envelope) (int, error) {
	p.sendMu.Lock()
	defer p.sendMu.Unlock()

	data, err := p.encodeFrame(conn, env)
	if err != nil {
		return 0, err
	}
	if err := conn.SetWriteDeadline(time.Now().Add(p.cfg.Timeout)); err != nil {
		return 0, err
	}
	return conn.Write(data)
}

// decodeCounted reads one length-prefixed Envelope and reports the total wire
// bytes consumed (4-byte prefix + payload). shared/messages.Decode does the same
// framing but discards the size, which is exactly what a throughput measurement
// needs.
func decodeCounted(r io.Reader, inbound *sealed.Session) (messages.Envelope, int, error) {
	var env messages.Envelope
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return env, 0, err
	}
	length := binary.BigEndian.Uint32(lenBuf[:])
	if length > maxFrame {
		return env, 4, fmt.Errorf("message too large: %d bytes", length)
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(r, data); err != nil {
		return env, 4, err
	}
	if inbound != nil {
		plain, err := inbound.Open(data)
		if err != nil {
			// One error for every failure — cleartext where a sealed frame is
			// required, a forged tag, a replay. The caller kills the session for
			// all of them, and distinguishing them here would only help an
			// attacker locate the edge it hit.
			return env, 4 + int(length), fmt.Errorf("sealed frame rejected: %w", err)
		}
		data = plain
	}
	env, err := messages.DecodeBody(data)
	if err != nil {
		return env, 4 + int(length), err
	}
	return env, 4 + int(length), nil
}

// roundTrip sends one request and waits for a response of wantType, skipping
// interleaved frames (an early snapshot, for instance).
func (p *player) roundTrip(conn net.Conn, r io.Reader, reqType messages.MsgType,
	reqPayload any, wantType messages.MsgType, out any) error {
	env, err := messages.NewEnvelopeAs(p.cfg.Encoding, reqType, reqPayload)
	if err != nil {
		return fmt.Errorf("encode: %w", err)
	}
	if err := p.send(conn, env); err != nil {
		return fmt.Errorf("send: %w", err)
	}
	for i := 0; i < 32; i++ {
		if err := conn.SetReadDeadline(time.Now().Add(p.cfg.Timeout)); err != nil {
			return err
		}
		resp, _, err := decodeCounted(r, nil)
		if err != nil {
			return fmt.Errorf("recv: %w", err)
		}
		// A heartbeat can land mid-handshake — the peer's ping timer does not
		// wait for EnterWorld to return. Skipping it here would start the
		// pong-timeout clock before the run has even begun.
		if resp.Type == messages.MsgPing {
			if err := p.answerPing(conn, resp); err != nil {
				return fmt.Errorf("handshake heartbeat: %w", err)
			}
			continue
		}
		if resp.Type != wantType {
			continue
		}
		return resp.UnmarshalPayload(out)
	}
	return fmt.Errorf("no frame of type %d received", wantType)
}
