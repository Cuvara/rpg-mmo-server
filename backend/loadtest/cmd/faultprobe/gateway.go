package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/messages"
)

// gatewayTokenTTL bounds the pre-signed gateway JWTs the probe mints.
const gatewayTokenTTL = 5 * time.Minute

// dialGateway opens one paced TCP (+TLS) connection to -gateway-addr.
func (p *prober) dialGateway(ctx context.Context) (net.Conn, error) {
	if err := p.gwPace.Wait(ctx); err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: p.cfg.Timeout}
	conn, err := d.DialContext(ctx, "tcp", p.cfg.GatewayAddr)
	if err != nil {
		return nil, fmt.Errorf("dial gateway: %w", err)
	}
	if p.tlsConf == nil {
		return conn, nil
	}
	tc := tls.Client(conn, p.tlsConf)
	hctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()
	if err := tc.HandshakeContext(hctx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("gateway TLS handshake: %w", err)
	}
	return tc, nil
}

// tcpObservation is what came back on a TCP connection within a window.
type tcpObservation struct {
	Closed   bool
	CloseErr string
	Frames   []frameInfo
	Broken   string
}

// observeTCP reads until the server closes the connection or the window ends.
// Any read error other than a timeout counts as a close (EOF, reset, a TLS
// alert): from the client's side they are all "the server ended it".
func observeTCP(conn net.Conn, acc *frameAccumulator, window time.Duration) tcpObservation {
	var obs tcpObservation
	deadline := time.Now().Add(window)
	buf := make([]byte, 32*1024)
	for {
		if err := conn.SetReadDeadline(deadline); err != nil {
			obs.Closed, obs.CloseErr = true, "set deadline: "+err.Error()
			break
		}
		n, err := conn.Read(buf)
		if n > 0 {
			obs.Frames = append(obs.Frames, acc.feed(buf[:n])...)
		}
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				break
			}
			obs.Closed, obs.CloseErr = true, closeKind(err)
			break
		}
	}
	obs.Broken = acc.broken
	return obs
}

// closeKind names a read error without leaking addresses into the report.
func closeKind(err error) string {
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		return "timeout"
	case errors.Is(err, net.ErrClosed):
		return "closed locally"
	case errors.Is(err, io.EOF):
		return "EOF"
	default:
		var oe *net.OpError
		if errors.As(err, &oe) && oe.Err != nil {
			return oe.Op + ": " + oe.Err.Error()
		}
		return err.Error()
	}
}

// classifyTCP turns a TCP observation into an outcome. An explicit acceptance
// wins (the server treated garbage as valid), then a close, then an explicit
// refusal on a connection that stayed open, else held open.
func classifyTCP(o tcpObservation) Outcome {
	refused := false
	for _, f := range o.Frames {
		if f.OKReply {
			return OutcomeAnswered
		}
		if f.ErrorReply {
			refused = true
		}
	}
	switch {
	case o.Closed:
		return OutcomeClosed
	case refused:
		return OutcomeErrorReply
	default:
		return OutcomeHeldOpen
	}
}

func tcpDetail(o tcpObservation, prefix string) string {
	d := prefix
	if o.Closed {
		d += fmt.Sprintf("server closed (%s)", o.CloseErr)
	} else {
		d += "connection still open at end of window"
	}
	if o.Broken != "" {
		d += "; " + o.Broken
	}
	return d
}

// gwSendRaw sends raw bytes on a fresh unauthenticated connection and watches
// what the gateway does.
func (p *prober) gwSendRaw(ctx context.Context, raw []byte) observation {
	conn, err := p.dialGateway(ctx)
	if err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: err.Error()}
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(p.cfg.Timeout))
	writeNote := ""
	if _, err := conn.Write(raw); err != nil {
		writeNote = "write failed (" + closeKind(err) + "); "
	}
	o := observeTCP(conn, &frameAccumulator{}, p.cfg.Observe)
	return observation{Outcome: classifyTCP(o), Detail: tcpDetail(o, writeNote), Replies: summarizeFrames(o.Frames)}
}

// gwTruncatedFrame: partial frame, hold, then half-close.
func (p *prober) gwTruncatedFrame(ctx context.Context) observation {
	conn, err := p.dialGateway(ctx)
	if err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: err.Error()}
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(p.cfg.Timeout))
	if _, err := conn.Write(truncatedFrame(64, 8)); err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: "write: " + closeKind(err)}
	}
	acc := &frameAccumulator{}
	hold := observeTCP(conn, acc, p.cfg.TruncatedHold)
	if hold.Closed {
		o := hold
		return observation{Outcome: classifyTCP(o), Replies: summarizeFrames(o.Frames),
			Detail: tcpDetail(o, fmt.Sprintf("closed during the %s hold, before the half-close; ", p.cfg.TruncatedHold))}
	}
	note := fmt.Sprintf("held open for %s while the frame was incomplete; then half-closed; ", p.cfg.TruncatedHold)
	if err := closeWrite(conn); err != nil {
		note += "half-close unsupported (" + err.Error() + "), observing without it; "
	}
	o := observeTCP(conn, acc, p.cfg.Observe)
	o.Frames = append(hold.Frames, o.Frames...)
	return observation{Outcome: classifyTCP(o), Detail: tcpDetail(o, note), Replies: summarizeFrames(o.Frames)}
}

func closeWrite(conn net.Conn) error {
	switch c := conn.(type) {
	case *net.TCPConn:
		return c.CloseWrite()
	case *tls.Conn:
		return c.CloseWrite()
	}
	return errors.New("connection type has no CloseWrite")
}

// gwOversizedFrame: an over-max prefix followed by a body streamed in chunks.
func (p *prober) gwOversizedFrame(ctx context.Context) observation {
	conn, err := p.dialGateway(ctx)
	if err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: err.Error()}
	}
	defer conn.Close()
	const total, chunk = 256 * 1024, 16 * 1024
	sent := 0
	writeNote := ""
	_ = conn.SetWriteDeadline(time.Now().Add(p.cfg.Timeout))
	if _, err := conn.Write(lengthPrefix(maxFrame + 1)); err != nil {
		writeNote = "prefix write failed (" + closeKind(err) + "); "
	} else {
		body := make([]byte, chunk)
		for i := range body {
			body[i] = garbageByte
		}
		for sent < total {
			_ = conn.SetWriteDeadline(time.Now().Add(p.cfg.Timeout))
			n, err := conn.Write(body)
			sent += n
			if err != nil {
				writeNote = fmt.Sprintf("body write stopped after %d bytes (%s); ", sent, closeKind(err))
				break
			}
			// A few ms between chunks keeps this a frame, not a flood.
			if err := sleepCtx(ctx, 5*time.Millisecond); err != nil {
				break
			}
		}
		if writeNote == "" {
			writeNote = fmt.Sprintf("all %d body bytes accepted by the local socket; ", sent)
		}
	}
	o := observeTCP(conn, &frameAccumulator{}, p.cfg.Observe)
	return observation{Outcome: classifyTCP(o), Detail: tcpDetail(o, writeNote), Replies: summarizeFrames(o.Frames)}
}

// gwAuth sends a pre-signed MsgAuth and waits for the auth_resp.
func (p *prober) gwAuth(conn net.Conn, acc *frameAccumulator) (frameInfo, error) {
	tok, err := jwt.Sign(p.nextUserID(), p.cfg.JWTSecret, gatewayTokenTTL)
	if err != nil {
		return frameInfo{}, fmt.Errorf("sign gateway token: %w", err)
	}
	frame, err := envelopeFrame(p.cfg.Encoding, messages.MsgAuth, messages.AuthRequest{
		Token: tok, ProtocolVersion: messages.WireProtocolVersion,
	})
	if err != nil {
		return frameInfo{}, err
	}
	_ = conn.SetWriteDeadline(time.Now().Add(p.cfg.Timeout))
	if _, err := conn.Write(frame); err != nil {
		return frameInfo{}, fmt.Errorf("send auth: %s", closeKind(err))
	}
	deadline := time.Now().Add(p.cfg.Timeout)
	buf := make([]byte, 16*1024)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		n, err := conn.Read(buf)
		for _, f := range acc.feed(buf[:n]) {
			if f.Type == messages.MsgAuthResp {
				return f, nil
			}
		}
		if err != nil {
			return frameInfo{}, fmt.Errorf("await auth_resp: %s", closeKind(err))
		}
	}
	return frameInfo{}, errors.New("no auth_resp within -timeout")
}

// gwLegitAuth is the gateway health check.
func (p *prober) gwLegitAuth(ctx context.Context) error {
	conn, err := p.dialGateway(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	resp, err := p.gwAuth(conn, &frameAccumulator{})
	if err != nil {
		return err
	}
	if !resp.OKReply {
		return fmt.Errorf("fresh MsgAuth refused: %s", resp.Desc)
	}
	// Leave politely, so the session is destroyed now rather than on read EOF.
	if bye, err := envelopeFrame(p.cfg.Encoding, messages.MsgDisconnect, struct{}{}); err == nil {
		_ = conn.SetWriteDeadline(time.Now().Add(p.cfg.Timeout))
		_, _ = conn.Write(bye)
	}
	return nil
}

// gwGarbageAfterAuth: authenticate, then send garbage on the same connection.
func (p *prober) gwGarbageAfterAuth(ctx context.Context) observation {
	conn, err := p.dialGateway(ctx)
	if err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: err.Error()}
	}
	defer conn.Close()
	acc := &frameAccumulator{}
	resp, err := p.gwAuth(conn, acc)
	if err != nil {
		return observation{Outcome: OutcomeProbeError, Detail: "legitimate auth before the garbage failed: " + err.Error()}
	}
	if !resp.OKReply {
		return observation{Outcome: OutcomeProbeError, Detail: "legitimate auth before the garbage was refused: " + resp.Desc}
	}
	_ = conn.SetWriteDeadline(time.Now().Add(p.cfg.Timeout))
	writeNote := "authenticated (auth_resp ok), then sent garbage; "
	if _, err := conn.Write(garbageFrame(64)); err != nil {
		writeNote += "garbage write failed (" + closeKind(err) + "); "
	}
	o := observeTCP(conn, acc, p.cfg.Observe)
	return observation{Outcome: classifyTCP(o), Detail: tcpDetail(o, writeNote), Replies: summarizeFrames(o.Frames)}
}
