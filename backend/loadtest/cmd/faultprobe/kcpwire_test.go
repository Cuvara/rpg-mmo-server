package main

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
)

func TestKCPSegmentMarshalLayout(t *testing.T) {
	seg := kcpSegment{Conv: 0x01020304, Cmd: kcpCmdPush, Frg: 2, Wnd: 128, TS: 5, SN: 6, UNA: 7, LenField: 200, Data: []byte{9, 9}}
	b := seg.marshal()
	if len(b) != kcpOverhead+2 {
		t.Fatalf("len = %d", len(b))
	}
	checks := []struct {
		name string
		got  uint32
		want uint32
	}{
		{"conv", binary.LittleEndian.Uint32(b[0:]), 0x01020304},
		{"cmd", uint32(b[4]), kcpCmdPush},
		{"frg", uint32(b[5]), 2},
		{"wnd", uint32(binary.LittleEndian.Uint16(b[6:])), 128},
		{"ts", binary.LittleEndian.Uint32(b[8:]), 5},
		{"sn", binary.LittleEndian.Uint32(b[12:]), 6},
		{"una", binary.LittleEndian.Uint32(b[16:]), 7},
		{"len field is written as given, not derived", binary.LittleEndian.Uint32(b[20:]), 200},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}

func TestTruncatedSegments(t *testing.T) {
	segs := truncatedSegments(42)
	if len(segs) != 3 {
		t.Fatalf("%d segments", len(segs))
	}
	if len(segs[0]) >= kcpOverhead {
		t.Errorf("first segment is %d bytes, must be shorter than the %d-byte header", len(segs[0]), kcpOverhead)
	}
	for i, s := range segs[1:] {
		claimed := binary.LittleEndian.Uint32(s[20:24])
		if int(claimed) <= len(s)-kcpOverhead {
			t.Errorf("segment %d: len field %d does not exceed the %d data bytes present", i+1, claimed, len(s)-kcpOverhead)
		}
		if s[4] != kcpCmdPush || binary.LittleEndian.Uint32(s[12:16]) != 0 {
			t.Errorf("segment %d is not a PUSH sn=0 session opener", i+1)
		}
		if carriesPushData(s, 1) {
			t.Errorf("segment %d: carriesPushData accepted a truncated segment", i+1)
		}
	}
}

func TestWrapUnwrapDatagram(t *testing.T) {
	block, err := newBlockCrypt("faultprobe-test-key")
	if err != nil {
		t.Fatal(err)
	}
	payload := kcpSegment{Conv: 1, Cmd: kcpCmdPush, LenField: 3, Data: []byte{1, 2, 3}}.marshal()

	wrapped := wrapDatagram(block, payload)
	if len(wrapped) != cryptHeaderSize+len(payload) {
		t.Fatalf("wrapped len = %d", len(wrapped))
	}
	if bytes.Contains(wrapped, payload) {
		t.Fatal("payload visible in the encrypted datagram")
	}
	got, ok := unwrapDatagram(block, wrapped)
	if !ok || !bytes.Equal(got, payload) {
		t.Fatalf("round trip failed: ok=%v", ok)
	}

	tampered := append([]byte(nil), wrapped...)
	tampered[len(tampered)-1] ^= 0x01
	if _, ok := unwrapDatagram(block, tampered); ok {
		t.Fatal("a tampered datagram passed the CRC check")
	}
	if _, ok := unwrapDatagram(block, wrapped[:cryptHeaderSize-1]); ok {
		t.Fatal("a datagram shorter than the crypt header was accepted")
	}

	// Plaintext mode is the identity.
	if p := wrapDatagram(nil, payload); !bytes.Equal(p, payload) {
		t.Fatal("nil block changed the payload")
	}
	if p, ok := unwrapDatagram(nil, payload); !ok || !bytes.Equal(p, payload) {
		t.Fatal("nil block unwrap changed the payload")
	}
}

func TestNewBlockCryptEmptyKeyIsPlaintext(t *testing.T) {
	b, err := newBlockCrypt("")
	if err != nil || b != nil {
		t.Fatalf("got %v, %v; want nil, nil", b, err)
	}
}

func TestCarriesPushData(t *testing.T) {
	ack := kcpSegment{Conv: 1, Cmd: 82}.marshal()
	push := func(n int) []byte {
		return kcpSegment{Conv: 1, Cmd: kcpCmdPush, LenField: uint32(n), Data: make([]byte, n)}.marshal()
	}
	cat := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	tests := []struct {
		name    string
		payload []byte
		minData int
		want    bool
	}{
		{"ack only", ack, 1, false},
		{"three batched acks (bigger than a small push)", cat(ack, ack, ack), 30, false},
		{"push big enough", push(40), 30, true},
		{"push too small", push(10), 30, false},
		{"acks then push", cat(ack, ack, push(40)), 30, true},
		{"empty", nil, 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := carriesPushData(tt.payload, tt.minData); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// recordingPacketConn is a PacketConn that only records writes.
type recordingPacketConn struct {
	net.PacketConn
	writes [][]byte
}

func (r *recordingPacketConn) WriteTo(b []byte, _ net.Addr) (int, error) {
	r.writes = append(r.writes, append([]byte(nil), b...))
	return len(b), nil
}

func TestCapturePacketConn(t *testing.T) {
	rec := &recordingPacketConn{}
	c := &capturePacketConn{PacketConn: rec}

	if _, err := c.WriteTo([]byte{1}, nil); err != nil {
		t.Fatal(err)
	}
	if c.take() != nil {
		t.Fatal("captured while disarmed")
	}
	c.arm(func(b []byte) bool { return len(b) >= 3 })
	_, _ = c.WriteTo([]byte{1, 2}, nil)
	_, _ = c.WriteTo([]byte{7, 8, 9}, nil)
	_, _ = c.WriteTo([]byte{4, 5, 6, 7}, nil)
	if got := c.take(); !bytes.Equal(got, []byte{7, 8, 9}) {
		t.Fatalf("captured %v, want the first matching datagram", got)
	}
	if len(rec.writes) != 4 {
		t.Fatalf("%d writes passed through, want 4", len(rec.writes))
	}
}
