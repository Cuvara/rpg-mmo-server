package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	kcp "github.com/xtaci/kcp-go/v5"

	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/sealed"
)

// joinTokenTTL mirrors shared/constants.JoinTokenTTL (30 s), as the load
// generator does.
const joinTokenTTL = 30 * time.Second

// gsSession is one KCP session to the game server, owned by one case.
type gsSession struct {
	p      *prober
	raddr  *net.UDPAddr
	pc     *capturePacketConn
	conn   *kcp.UDPSession
	acc    *frameAccumulator
	out    *sealed.Session
	userID string
	token  string
}

// openKCP opens one paced KCP session to -gameserver-addr. KCP has no
// handshake, so nothing is sent until the first Write.
func (p *prober) openKCP(ctx context.Context) (*gsSession, error) {
	if err := p.kcpPace.Wait(ctx); err != nil {
		return nil, err
	}
	raddr, err := net.ResolveUDPAddr("udp", p.cfg.GameServerAddr)
	if err != nil {
		return nil, fmt.Errorf("resolve game server: %w", err)
	}
	udp, err := net.ListenPacket("udp", ":0")
	if err != nil {
		return nil, fmt.Errorf("udp socket: %w", err)
	}
	pc := &capturePacketConn{PacketConn: udp}
	conn, err := kcp.NewConn2(raddr, p.block, 0, 0, pc)
	if err != nil {
		_ = udp.Close()
		return nil, fmt.Errorf("kcp session: %w", err)
	}
	tuneKCP(conn)
	return &gsSession{p: p, raddr: raddr, pc: pc, conn: conn, acc: &frameAccumulator{}}, nil
}

func (s *gsSession) close() {
	_ = s.conn.Close()
	_ = s.pc.Close()
}

// closeGracefully says goodbye first, so the server removes the player now
// instead of after its disconnect hold, then closes.
func (s *gsSession) closeGracefully() {
	_ = s.sendEnvelope(messages.MsgDisconnect, struct{}{})
	time.Sleep(50 * time.Millisecond) // let KCP flush the segment
	s.close()
}

func (s *gsSession) write(b []byte) error {
	if err := s.conn.SetWriteDeadline(time.Now().Add(s.p.cfg.Timeout)); err != nil {
		return err
	}
	_, err := s.conn.Write(b)
	return err
}

// sendEnvelope writes one legitimate envelope, sealed once the handshake ran.
func (s *gsSession) sendEnvelope(t messages.MsgType, payload any) error {
	var (
		frame []byte
		err   error
	)
	if s.out != nil {
		frame, err = sealedEnvelopeFrame(s.out, s.p.cfg.Encoding, t, payload)
	} else {
		frame, err = envelopeFrame(s.p.cfg.Encoding, t, payload)
	}
	if err != nil {
		return err
	}
	return s.write(frame)
}

func (s *gsSession) sendResync() error { return s.sendEnvelope(messages.MsgResync, struct{}{}) }

// readFor collects frames for up to window. With stopOnFirst it returns as soon
// as one frame arrives. The error is the read error that ended it early (a
// timeout is not an error here).
func (s *gsSession) readFor(window time.Duration, stopOnFirst bool) ([]frameInfo, error) {
	deadline := time.Now().Add(window)
	buf := make([]byte, 64*1024)
	var frames []frameInfo
	for time.Now().Before(deadline) {
		if err := s.conn.SetReadDeadline(deadline); err != nil {
			return frames, err
		}
		n, err := s.conn.Read(buf)
		if n > 0 {
			frames = append(frames, s.acc.feed(buf[:n])...)
			if stopOnFirst && len(frames) > 0 {
				return frames, nil
			}
		}
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return frames, nil
			}
			return frames, err
		}
	}
	return frames, nil
}

// readUntil reads until a frame of type want arrives (returned last) or the
// timeout ends.
func (s *gsSession) readUntil(want messages.MsgType, timeout time.Duration) ([]frameInfo, bool, error) {
	deadline := time.Now().Add(timeout)
	var all []frameInfo
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return all, false, nil
		}
		frames, err := s.readFor(left, true)
		all = append(all, frames...)
		for _, f := range frames {
			if f.Type == want {
				return all, true, nil
			}
		}
		if err != nil {
			return all, false, err
		}
		if len(frames) == 0 {
			return all, false, nil
		}
	}
}

// mintJoinToken signs what the gateway would have minted for this server.
func (p *prober) mintJoinToken(userID string) (string, error) {
	if p.cfg.GameID != "" {
		return jwt.SignWithGame(userID, p.cfg.ServerID, "", p.cfg.GameID, p.cfg.JoinTokenSecret, joinTokenTTL)
	}
	return jwt.SignWithServer(userID, p.cfg.ServerID, p.cfg.JoinTokenSecret, joinTokenTTL)
}

// joinFrame builds a legitimate MsgJoinToken frame for a fresh user.
func (s *gsSession) joinFrame() ([]byte, error) {
	s.userID = s.p.nextUserID()
	tok, err := s.p.mintJoinToken(s.userID)
	if err != nil {
		return nil, fmt.Errorf("sign join token: %w", err)
	}
	s.token = tok
	return envelopeFrame(s.p.cfg.Encoding, messages.MsgJoinToken, messages.JoinTokenRequest{
		Token: tok, ProtocolVersion: messages.WireProtocolVersion,
	})
}

// join sends a legitimate MsgJoinToken and requires join_token_resp ok.
func (s *gsSession) join() error {
	frame, err := s.joinFrame()
	if err != nil {
		return err
	}
	if err := s.write(frame); err != nil {
		return fmt.Errorf("send join: %w", err)
	}
	frames, ok, err := s.readUntil(messages.MsgJoinTokenResp, s.p.cfg.Timeout)
	if !ok {
		if err != nil {
			return fmt.Errorf("await join_token_resp: %w", err)
		}
		return errors.New("no join_token_resp within -timeout")
	}
	if resp := frames[len(frames)-1]; !resp.OKReply {
		return fmt.Errorf("join refused: %s", resp.Desc)
	}
	return nil
}

// handshake runs the client half of the sealed handshake (ADR-22/25) and
// installs the two sessions. The probe holds the join secret, so it verifies
// the server's binding, as the load generator does.
func (s *gsSession) handshake() error {
	claims, err := jwt.Verify(s.token, s.p.cfg.JoinTokenSecret)
	if err != nil {
		return fmt.Errorf("read jti: %w", err)
	}
	var hello messages.SealedServerHello
	result, err := sealed.RunClientHandshake(
		sealed.ClientHandshakeConfig{JTI: claims.Jti, JoinTokenSecret: s.p.cfg.JoinTokenSecret},
		func(pub []byte) error {
			return s.sendEnvelope(messages.MsgSealedClientHello, messages.SealedClientHello{PublicKey: pub})
		},
		func() ([]byte, []byte, []byte, string, error) {
			// The hello is read raw rather than through the accumulator's
			// description, because RunClientHandshake needs its fields.
			env, err := s.readEnvelope(messages.MsgSealedServerHello, s.p.cfg.Timeout)
			if err != nil {
				return nil, nil, nil, "", err
			}
			if err := env.UnmarshalPayload(&hello); err != nil {
				return nil, nil, nil, "", err
			}
			return hello.PublicKey, hello.Binding, hello.ServerSignature, hello.Error, nil
		},
	)
	if err != nil {
		return err
	}
	s.out = result.Outbound
	s.acc.inbound = result.Inbound
	// Frames that arrived behind the server hello are already sealed; frame them
	// now with the inbound session so the stream stays in sync (and the sealed
	// sequence advances past them).
	_ = s.acc.feed(nil)
	return nil
}

// readEnvelope reads cleartext frames until one of type want arrives and
// returns it decoded. Only used before the sealed handshake completes. It
// starts from whatever the accumulator already buffered and hands every byte
// after the wanted frame back to it, so no frame is lost between the two
// readers.
func (s *gsSession) readEnvelope(want messages.MsgType, timeout time.Duration) (messages.Envelope, error) {
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 64*1024)
	raw := &rawFrameReader{}
	pending := s.acc.buf
	s.acc.buf = nil
	for time.Now().Before(deadline) {
		var n int
		var err error
		if pending != nil {
			n = copy(buf, pending)
			pending = pending[n:]
			if len(pending) == 0 {
				pending = nil
			}
		} else {
			_ = s.conn.SetReadDeadline(deadline)
			n, err = s.conn.Read(buf)
		}
		bodies := raw.feed(buf[:n])
		for i, body := range bodies {
			env, derr := messages.DecodeBody(body)
			if derr == nil && env.Type == want {
				var rest []byte
				for _, b := range bodies[i+1:] {
					rest = append(rest, framed(b)...)
				}
				rest = append(rest, raw.buf...)
				s.acc.buf = append(rest, pending...)
				return env, nil
			}
		}
		if raw.broken != "" {
			return messages.Envelope{}, errors.New(raw.broken)
		}
		if err != nil {
			return messages.Envelope{}, err
		}
	}
	return messages.Envelope{}, fmt.Errorf("no frame of type %d within -timeout", want)
}

// rawFrameReader is frameAccumulator without decoding: it yields bodies.
type rawFrameReader struct {
	buf    []byte
	broken string
}

func (r *rawFrameReader) feed(b []byte) [][]byte {
	r.buf = append(r.buf, b...)
	var out [][]byte
	for len(r.buf) >= 4 && r.broken == "" {
		n := int(uint32(r.buf[0])<<24 | uint32(r.buf[1])<<16 | uint32(r.buf[2])<<8 | uint32(r.buf[3]))
		if n <= 0 || n > maxFrame {
			r.broken = fmt.Sprintf("server sent an unframeable length %d", n)
			break
		}
		if len(r.buf)-4 < n {
			break
		}
		out = append(out, append([]byte(nil), r.buf[4:4+n]...))
		r.buf = r.buf[4+n:]
	}
	return out
}

// openJoined opens a session, joins, and runs the sealed handshake with -sealed.
func (p *prober) openJoined(ctx context.Context) (*gsSession, error) {
	s, err := p.openKCP(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.join(); err != nil {
		s.close()
		return nil, err
	}
	if p.cfg.Sealed {
		if err := s.handshake(); err != nil {
			s.closeGracefully()
			return nil, fmt.Errorf("sealed handshake: %w", err)
		}
	}
	return s, nil
}

// followUpResult classifies a KCP session after a legitimate follow-up.
//
// replies are every frame seen after the malformed send (settle window
// included); answered says whether the follow-up itself got its reply.
func classifyKCP(replies []frameInfo, answered bool) Outcome {
	if answered {
		return OutcomeSessionAlive
	}
	for _, f := range replies {
		if f.ErrorReply {
			return OutcomeErrorReply
		}
	}
	return OutcomeSessionDead
}

// ---------------------------------------------------------------- raw datagrams

// sendDatagrams sends each payload from one fresh UDP socket, paced, then
// listens for anything coming back.
func (p *prober) sendDatagrams(ctx context.Context, payloads [][]byte) observation {
	if err := p.kcpPace.Wait(ctx); err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: err.Error()}
	}
	raddr, err := net.ResolveUDPAddr("udp", p.cfg.GameServerAddr)
	if err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: "resolve game server: " + err.Error()}
	}
	conn, err := net.DialUDP("udp", nil, raddr)
	if err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: "udp socket: " + err.Error()}
	}
	defer conn.Close()
	sizes := make([]int, 0, len(payloads))
	for i, b := range payloads {
		if i > 0 {
			if err := sleepCtx(ctx, p.cfg.DatagramInterval); err != nil {
				return observation{Outcome: OutcomeProbeError, Detail: err.Error()}
			}
		}
		if _, err := conn.Write(b); err != nil {
			return observation{Outcome: OutcomeProbeError, Detail: fmt.Sprintf("send %d-byte datagram: %v", len(b), err)}
		}
		sizes = append(sizes, len(b))
	}
	got, bytesBack := 0, 0
	deadline := time.Now().Add(p.cfg.Observe)
	buf := make([]byte, 2048)
	for {
		_ = conn.SetReadDeadline(deadline)
		n, err := conn.Read(buf)
		if err != nil {
			// A timeout ends the window. An ICMP port-unreachable surfaces as a
			// read error on a connected UDP socket: nobody is listening, which
			// is a probe-setup problem, not a clean reject.
			var ne net.Error
			if !(errors.As(err, &ne) && ne.Timeout()) {
				return observation{Outcome: OutcomeProbeError, Detail: "read: " + err.Error() + " (is the game server listening on -gameserver-addr?)"}
			}
			break
		}
		got++
		bytesBack += n
	}
	detail := fmt.Sprintf("sent %d datagrams of sizes %v; ", len(sizes), sizes)
	if got > 0 {
		return observation{Outcome: OutcomeAnswered, Detail: detail + fmt.Sprintf("%d datagrams (%d bytes) came back", got, bytesBack)}
	}
	return observation{Outcome: OutcomeDropped, Detail: detail + "nothing came back within -observe"}
}

func (p *prober) randomBytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(p.rng.Uint32())
	}
	return b
}

func (p *prober) kcpGarbageDatagrams(ctx context.Context) observation {
	sizes := []int{1, 8, 23, 24, 64, 512, 1400}
	payloads := make([][]byte, len(sizes))
	for i, n := range sizes {
		payloads[i] = p.randomBytes(n)
	}
	return p.sendDatagrams(ctx, payloads)
}

func (p *prober) kcpOversizeDatagram(ctx context.Context) observation {
	return p.sendDatagrams(ctx, [][]byte{p.randomBytes(1600)})
}

// truncatedSegments are the hand-built segments of kcp-truncated-segment, before
// the packet crypt. Each would start a session if it were well formed (a PUSH
// with sn=0 from a new endpoint), so a server that parses leniently would show
// up as a reply or a new session.
func truncatedSegments(conv uint32) [][]byte {
	head := kcpSegment{Conv: conv, Cmd: kcpCmdPush, Wnd: 128, SN: 0, LenField: 0}.marshal()
	return [][]byte{
		head[:12], // shorter than the 24-byte segment header
		kcpSegment{Conv: conv, Cmd: kcpCmdPush, Wnd: 128, SN: 0, LenField: 200, Data: make([]byte, 16)}.marshal(),
		kcpSegment{Conv: conv, Cmd: kcpCmdPush, Wnd: 128, SN: 0, LenField: 0xFFFFFFFF, Data: make([]byte, 8)}.marshal(),
	}
}

func (p *prober) kcpTruncatedSegment(ctx context.Context) observation {
	segs := truncatedSegments(p.rng.Uint32() | 1)
	payloads := make([][]byte, len(segs))
	for i, s := range segs {
		payloads[i] = wrapDatagram(p.block, s)
	}
	obs := p.sendDatagrams(ctx, payloads)
	if p.block != nil {
		obs.Detail = "packet-crypted with TRANSPORT_KEY, so they reach the segment parser; " + obs.Detail
	} else {
		obs.Detail = "plaintext KCP (no TRANSPORT_KEY); " + obs.Detail
	}
	return obs
}

// ---------------------------------------------------------------- application frames

// kcpTruncatedFrame: a real session whose first frame never completes.
func (p *prober) kcpTruncatedFrame(ctx context.Context) observation {
	s, err := p.openKCP(ctx)
	if err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: err.Error()}
	}
	defer s.close()
	if err := s.write(truncatedFrame(256, 16)); err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: "write: " + err.Error()}
	}
	frames, _ := s.readFor(p.cfg.TruncatedHold, false)
	detail := fmt.Sprintf("held the incomplete frame for %s; ", p.cfg.TruncatedHold)
	for _, f := range frames {
		if f.ErrorReply {
			return observation{Outcome: OutcomeErrorReply, Detail: detail + "server refused it", Replies: summarizeFrames(frames)}
		}
		if f.OKReply {
			return observation{Outcome: OutcomeAnswered, Detail: detail + "server accepted something", Replies: summarizeFrames(frames)}
		}
	}
	if len(frames) > 0 {
		return observation{Outcome: OutcomeAnswered, Detail: detail + "server sent frames to an unauthenticated session", Replies: summarizeFrames(frames)}
	}
	return observation{Outcome: OutcomeNoReply, Detail: detail + "nothing came back (KCP has no FIN: a silent close is not observable from here; see gameserver_handshakes_rejected_total)"}
}

// kcpPreJoin sends a malformed first frame on a fresh session, then a
// legitimate MsgJoinToken as the follow-up on the SAME session.
func (p *prober) kcpPreJoin(ctx context.Context, malformed []byte) observation {
	s, err := p.openKCP(ctx)
	if err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: err.Error()}
	}
	defer s.close()
	// A KCP write only blocks when the send window is full, i.e. when the peer
	// stopped acknowledging. For a malformed frame that is the server dropping
	// the session, so a stalled write is evidence, not a probe failure.
	note := ""
	if err := s.write(malformed); err != nil {
		note = "malformed write stalled (" + err.Error() + "); "
	}
	settled, _ := s.readFor(p.cfg.Settle, false)
	frame, err := s.joinFrame()
	if err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: err.Error()}
	}
	if err := s.write(frame); err != nil {
		return observation{Outcome: classifyKCP(settled, false), Replies: summarizeFrames(settled),
			Detail: note + "follow-up MsgJoinToken could not be written (" + err.Error() + "): the server stopped acknowledging"}
	}
	after, found, _ := s.readUntil(messages.MsgJoinTokenResp, p.cfg.Observe)
	answered := false
	if found {
		answered = after[len(after)-1].OKReply
	}
	replies := append(settled, after...)
	outcome := classifyKCP(replies, answered)
	detail := note + "follow-up MsgJoinToken on the same session: "
	switch {
	case answered:
		detail += "answered ok (the server kept the session after the malformed frame)"
	case found:
		detail += "refused"
	default:
		detail += "no reply within -observe"
	}
	return observation{Outcome: outcome, Detail: detail, Replies: summarizeFrames(replies)}
}

// postJoin runs a malformed send on a joined (and, with -sealed, sealed)
// session, then a legitimate MsgResync as the follow-up.
func (p *prober) postJoin(ctx context.Context, setup string, send func(s *gsSession) (string, error)) observation {
	s, err := p.openJoined(ctx)
	if err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: setup + " failed: " + err.Error()}
	}
	defer s.close()
	note, err := send(s)
	if err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: note + err.Error()}
	}
	return s.followUpResync(note)
}

// followUpResync drains for -settle, then sends MsgResync and waits -observe.
// A snapshot stream that was already flowing is drained by the settle window,
// so only frames sent after the server processed the malformed input count.
func (s *gsSession) followUpResync(note string) observation {
	settled, _ := s.readFor(s.p.cfg.Settle, false)
	if err := s.sendResync(); err != nil {
		return observation{Outcome: OutcomeSessionDead, Detail: note + "follow-up MsgResync could not be written: " + err.Error(), Replies: summarizeFrames(settled)}
	}
	after, _ := s.readFor(s.p.cfg.Observe, true)
	answered := len(after) > 0 && !after[0].ErrorReply
	replies := append(settled, after...)
	detail := note + "follow-up MsgResync on the same session: "
	if answered {
		detail += "answered (the session is alive)"
	} else {
		detail += "no reply within -observe"
	}
	if s.acc.broken != "" {
		detail += "; " + s.acc.broken
	}
	return observation{Outcome: classifyKCP(replies, answered), Detail: detail, Replies: summarizeFrames(replies)}
}

func (p *prober) kcpGarbageAfterJoin(ctx context.Context) observation {
	setup := "join"
	if p.cfg.Sealed {
		setup = "join + sealed handshake"
	}
	return p.postJoin(ctx, setup, func(s *gsSession) (string, error) {
		return setup + " ok, then a cleartext garbage frame; ", s.write(garbageFrame(64))
	})
}

// kcpSealedPlaintext joins WITHOUT the sealed handshake and sends cleartext
// where the client hello is required. The follow-up is the client hello itself.
func (p *prober) kcpSealedPlaintext(ctx context.Context) observation {
	s, err := p.openKCP(ctx)
	if err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: err.Error()}
	}
	defer s.close()
	if err := s.join(); err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: "join failed: " + err.Error()}
	}
	if err := s.sendResync(); err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: "cleartext resync write: " + err.Error()}
	}
	settled, _ := s.readFor(p.cfg.Settle, false)
	kp, err := sealed.GenerateKeyPair()
	if err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: err.Error()}
	}
	if err := s.sendEnvelope(messages.MsgSealedClientHello, messages.SealedClientHello{PublicKey: kp.Public[:]}); err != nil {
		return observation{Outcome: OutcomeSessionDead, Detail: "follow-up client hello could not be written: " + err.Error()}
	}
	after, found, _ := s.readUntil(messages.MsgSealedServerHello, p.cfg.Observe)
	answered := found && after[len(after)-1].OKReply
	replies := append(settled, after...)
	detail := "joined, sent a cleartext MsgResync instead of the sealed client hello; follow-up client hello: "
	switch {
	case answered:
		detail += "the server answered with a hello (it ignored the cleartext frame)"
	case found:
		detail += "the server refused it"
	default:
		detail += "no server hello within -observe"
	}
	return observation{Outcome: classifyKCP(replies, answered), Detail: detail, Replies: summarizeFrames(replies)}
}

// kcpSealedReplayFrame sends one sealed MsgResync, confirms it was answered,
// then writes the identical sealed bytes again.
func (p *prober) kcpSealedReplayFrame(ctx context.Context) observation {
	return p.postJoin(ctx, "join + sealed handshake", func(s *gsSession) (string, error) {
		frame, err := sealedEnvelopeFrame(s.out, p.cfg.Encoding, messages.MsgResync, struct{}{})
		if err != nil {
			return "seal: ", err
		}
		if err := s.write(frame); err != nil {
			return "first (legitimate) send: ", err
		}
		if got, _ := s.readFor(p.cfg.Timeout, true); len(got) == 0 {
			return "", errors.New("the legitimate sealed MsgResync got no reply, so a replay verdict would mean nothing")
		}
		return "sealed MsgResync answered, then the identical frame (same sequence number) replayed; ", s.write(frame)
	})
}

// kcpSealedReplayDatagram captures the datagram that carried one sealed frame
// and resends it raw, below KCP, once the original is acknowledged.
func (p *prober) kcpSealedReplayDatagram(ctx context.Context) observation {
	return p.postJoin(ctx, "join + sealed handshake", func(s *gsSession) (string, error) {
		// Capture the first datagram whose PUSH data is big enough to hold a
		// whole sealed frame: length prefix, sealed header and AEAD tag.
		minData := 4 + sealed.HeaderSize + sealed.TagSize
		block := p.block
		s.pc.arm(func(d []byte) bool {
			payload, ok := unwrapDatagram(block, d)
			return ok && carriesPushData(payload, minData)
		})
		if err := s.sendResync(); err != nil {
			return "legitimate sealed send: ", err
		}
		if got, _ := s.readFor(p.cfg.Timeout, true); len(got) == 0 {
			return "", errors.New("the legitimate sealed MsgResync got no reply")
		}
		captured := s.pc.take()
		if captured == nil {
			return "", errors.New("no outgoing datagram was captured")
		}
		// Let the original be acknowledged before the copy arrives.
		time.Sleep(200 * time.Millisecond)
		if _, err := s.pc.PacketConn.WriteTo(captured, s.raddr); err != nil {
			return "raw resend: ", err
		}
		return fmt.Sprintf("captured the %d-byte datagram that carried a sealed MsgResync and resent it raw after it was acknowledged; ", len(captured)), nil
	})
}

func (p *prober) kcpSealedFlippedByte(ctx context.Context) observation {
	return p.postJoin(ctx, "join + sealed handshake", func(s *gsSession) (string, error) {
		frame, err := sealedEnvelopeFrame(s.out, p.cfg.Encoding, messages.MsgResync, struct{}{})
		if err != nil {
			return "seal: ", err
		}
		return "sealed MsgResync with its last tag byte inverted; ", s.write(flipLastByte(frame))
	})
}
