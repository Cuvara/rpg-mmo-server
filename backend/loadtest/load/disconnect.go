package load

import (
	"net"
	"reflect"
	"sync"
	"time"
	"unsafe"

	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/transport"
	kcp "github.com/xtaci/kcp-go/v5"
)

const disconnectAckTimeout = 200 * time.Millisecond
const disconnectAckPollInterval = 2 * time.Millisecond

var disconnectLayout struct {
	once                sync.Once
	valid               bool
	muOffset, kcpOffset uintptr
}

// kcpWaitSnd is tied to pinned kcp-go v5.6.72: UDPSession has no public
// GetWaitSnd, although KCP.WaitSnd is exported. Validate the exact field types
// once, then use the session's OWN mutex, just as its GetSRTT does. Never read
// KCP state unlocked. A dependency bump must pass TestDisconnectKCPLayoutAndDelivery.
// If the layout changes, decline access and report ACK unknown instead.
func kcpWaitSnd(s *kcp.UDPSession) (int, bool) {
	disconnectLayout.once.Do(func() {
		t := reflect.TypeOf(kcp.UDPSession{})
		mu, muOK := t.FieldByName("mu")
		core, coreOK := t.FieldByName("kcp")
		disconnectLayout.valid = muOK && coreOK && len(mu.Index) == 1 && len(core.Index) == 1 &&
			mu.Type == reflect.TypeOf(sync.Mutex{}) && core.Type == reflect.TypeOf((*kcp.KCP)(nil))
		if disconnectLayout.valid {
			disconnectLayout.muOffset, disconnectLayout.kcpOffset = mu.Offset, core.Offset
		}
	})
	if !disconnectLayout.valid {
		return 0, false
	}
	base := unsafe.Pointer(s)
	mu := (*sync.Mutex)(unsafe.Add(base, disconnectLayout.muOffset))
	mu.Lock()
	defer mu.Unlock()
	core := *(**kcp.KCP)(unsafe.Add(base, disconnectLayout.kcpOffset))
	if core == nil {
		return 0, false
	}
	return core.WaitSnd(), true
}

// Wrappers must expose Unwrap to retain KCP acknowledgement semantics.
func disconnectKCPSession(conn net.Conn) *kcp.UDPSession {
	for depth := 0; conn != nil && depth < 16; depth++ {
		if s, ok := conn.(*kcp.UDPSession); ok {
			return s
		}
		u, ok := conn.(interface{ Unwrap() net.Conn })
		if !ok {
			break
		}
		conn = u.Unwrap()
	}
	return nil
}

// disconnectGracefully is the single send/wait/close path for teardown and
// graceful churn. Counters cover the whole lifecycle, including final teardown.
// A KCP ACK proves transport receipt, not application processing or release.
func (p *player) disconnectGracefully(conn net.Conn) (sent bool) {
	defer conn.Close()
	p.stats.GracefulLeaves++
	env, err := messages.NewEnvelopeAs(p.cfg.Encoding, messages.MsgDisconnect, struct{}{})
	if err == nil {
		err = p.send(conn, env)
	}
	if err != nil {
		p.stats.DisconnectSendFailures++
		return
	}
	sent = true
	s := disconnectKCPSession(conn)
	if s == nil {
		return // TCP and test connections need no KCP drain.
	}
	deadline := time.Now().Add(disconnectAckTimeout)
	for {
		pending, known := kcpWaitSnd(s)
		if !known {
			// Best effort only: the public RTT API cannot establish an ACK.
			wait := time.Duration(transport.KCPInterval)*time.Millisecond + 2*time.Duration(max(s.GetSRTT(), 0))*time.Millisecond
			time.Sleep(min(wait, time.Until(deadline)))
			p.stats.DisconnectAckUnknown++
			return
		}
		if pending == 0 {
			return
		}
		left := time.Until(deadline)
		if left <= 0 {
			p.stats.DisconnectAckTimeouts++
			return
		}
		time.Sleep(min(disconnectAckPollInterval, left))
	}
}
