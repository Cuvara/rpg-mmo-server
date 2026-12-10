package main

import (
	"crypto/rand"
	"encoding/binary"
	"hash/crc32"
	"net"
	"sync"

	kcp "github.com/xtaci/kcp-go/v5"

	"github.com/duycuong/rpg-mmo/shared/transport"
)

// KCP segment layout (kcp-go IKCP_OVERHEAD, and the C# Kcp.cs it is
// wire-compatible with): conv u32, cmd u8, frg u8, wnd u16, ts u32, sn u32,
// una u32, len u32 — all little-endian — then len bytes of data.
const (
	kcpOverhead = 24
	kcpCmdPush  = 81

	// kcp-go's CFB packet crypt prefixes every datagram with a 16-byte random
	// nonce and a 4-byte CRC32 of the plaintext segment, then encrypts the whole
	// datagram in place. The game server's KcpCrypto mirrors it.
	cryptNonceSize  = 16
	cryptCRCSize    = 4
	cryptHeaderSize = cryptNonceSize + cryptCRCSize
)

// kcpSegment is one raw KCP segment. LenField is written as given rather than
// derived from Data, which is what lets a case lie about the length.
type kcpSegment struct {
	Conv     uint32
	Cmd      uint8
	Frg      uint8
	Wnd      uint16
	TS       uint32
	SN       uint32
	UNA      uint32
	LenField uint32
	Data     []byte
}

func (s kcpSegment) marshal() []byte {
	b := make([]byte, kcpOverhead+len(s.Data))
	binary.LittleEndian.PutUint32(b[0:], s.Conv)
	b[4] = s.Cmd
	b[5] = s.Frg
	binary.LittleEndian.PutUint16(b[6:], s.Wnd)
	binary.LittleEndian.PutUint32(b[8:], s.TS)
	binary.LittleEndian.PutUint32(b[12:], s.SN)
	binary.LittleEndian.PutUint32(b[16:], s.UNA)
	binary.LittleEndian.PutUint32(b[20:], s.LenField)
	copy(b[kcpOverhead:], s.Data)
	return b
}

// newBlockCrypt returns the kcp-go block cipher for a TRANSPORT_KEY, or nil for
// plaintext KCP. Same derivation as shared/transport (DeriveKey + AES-256).
func newBlockCrypt(key string) (kcp.BlockCrypt, error) {
	if key == "" {
		return nil, nil
	}
	raw, err := transport.DeriveKey(key)
	if err != nil {
		return nil, err
	}
	return kcp.NewAESBlockCrypt(raw)
}

// wrapDatagram applies the packet crypt to one plaintext KCP payload exactly as
// kcp-go does on send, so a hand-built segment reaches the server's KCP parser
// instead of being dropped as bad_crypto. With a nil block it returns payload.
//
// This matters for the truncated-segment case: without it, on a keyed server the
// case would only ever test the crypto check, never the segment parser.
func wrapDatagram(block kcp.BlockCrypt, payload []byte) []byte {
	if block == nil {
		return append([]byte(nil), payload...)
	}
	buf := make([]byte, cryptHeaderSize+len(payload))
	copy(buf[cryptHeaderSize:], payload)
	_, _ = rand.Read(buf[:cryptNonceSize])
	binary.LittleEndian.PutUint32(buf[cryptNonceSize:], crc32.ChecksumIEEE(buf[cryptHeaderSize:]))
	block.Encrypt(buf, buf)
	return buf
}

// capturePacketConn records the first outgoing datagram that matches once armed.
// It is what lets the datagram-replay case resend a datagram that a legitimate
// kcp-go session really put on the wire.
//
// It embeds only the net.PacketConn interface on purpose: kcp-go switches to its
// batch (sendmmsg) path when it sees a *net.UDPConn, which would bypass WriteTo.
type capturePacketConn struct {
	net.PacketConn

	mu       sync.Mutex
	armed    bool
	match    func([]byte) bool
	captured []byte
}

func (c *capturePacketConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	c.mu.Lock()
	if c.armed && c.match(b) {
		c.captured = append([]byte(nil), b...)
		c.armed = false
	}
	c.mu.Unlock()
	return c.PacketConn.WriteTo(b, addr)
}

// arm starts capturing the next datagram for which match returns true.
func (c *capturePacketConn) arm(match func([]byte) bool) {
	c.mu.Lock()
	c.armed, c.match, c.captured = true, match, nil
	c.mu.Unlock()
}

// take returns the captured datagram, or nil.
func (c *capturePacketConn) take() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.captured
}

// unwrapDatagram reverses wrapDatagram on a copy: it decrypts with block (when
// set) and checks the CRC. ok is false for a datagram that does not verify.
func unwrapDatagram(block kcp.BlockCrypt, datagram []byte) (payload []byte, ok bool) {
	if block == nil {
		return datagram, true
	}
	if len(datagram) < cryptHeaderSize {
		return nil, false
	}
	buf := append([]byte(nil), datagram...)
	block.Decrypt(buf, buf)
	payload = buf[cryptHeaderSize:]
	if crc32.ChecksumIEEE(payload) != binary.LittleEndian.Uint32(buf[cryptNonceSize:]) {
		return nil, false
	}
	return payload, true
}

// carriesPushData reports whether a plaintext KCP payload holds at least
// minData bytes of PUSH data. A datagram can batch several segments (the ACKs a
// client sends for a snapshot stream are batched too), so every segment is
// walked; a size threshold alone would capture an ACK-only datagram and make the
// replay case test nothing.
func carriesPushData(payload []byte, minData int) bool {
	for len(payload) >= kcpOverhead {
		cmd := payload[4]
		n := binary.LittleEndian.Uint32(payload[20:24])
		if uint64(n) > uint64(len(payload)-kcpOverhead) {
			return false
		}
		if cmd == kcpCmdPush && int(n) >= minData {
			return true
		}
		payload = payload[kcpOverhead+int(n):]
	}
	return false
}

// tuneKCP applies the game profile shared/transport uses for every gameplay
// session (transport.tuneSession is unexported; the values are its exported
// constants).
func tuneKCP(s *kcp.UDPSession) {
	s.SetStreamMode(true)
	s.SetWriteDelay(false)
	s.SetNoDelay(transport.KCPNoDelay, transport.KCPInterval, transport.KCPResend, transport.KCPNoCongestion)
	s.SetWindowSize(transport.KCPSendWindow, transport.KCPRecvWindow)
	s.SetMtu(transport.KCPMTU)
	s.SetACKNoDelay(true)
}
