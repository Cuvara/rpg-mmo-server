package main

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/duycuong/rpg-mmo/shared/messages"
)

func TestFrameBuilders(t *testing.T) {
	tests := []struct {
		name       string
		got        []byte
		wantPrefix uint32
		wantLen    int
	}{
		{"zero prefix", lengthPrefix(0), 0, 4},
		{"huge prefix", truncatedFrame(0xFFFFFFFF, 8), 0xFFFFFFFF, 12},
		{"over max", truncatedFrame(maxFrame+1, 8), maxFrame + 1, 12},
		{"truncated", truncatedFrame(64, 8), 64, 12},
		{"sent clamped to claimed", truncatedFrame(4, 10), 4, 8},
		{"negative sent", truncatedFrame(4, -1), 4, 4},
		{"garbage frame", garbageFrame(64), 64, 68},
		{"framed", framed([]byte{1, 2, 3}), 3, 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if len(tt.got) != tt.wantLen {
				t.Fatalf("len = %d, want %d", len(tt.got), tt.wantLen)
			}
			if p := binary.BigEndian.Uint32(tt.got[:4]); p != tt.wantPrefix {
				t.Fatalf("prefix = %d, want %d", p, tt.wantPrefix)
			}
		})
	}
}

// The garbage body must fail decoding on BOTH servers' codecs, or the
// "garbage" cases would be sending a valid message by accident.
func TestGarbageBodyNeverDecodes(t *testing.T) {
	for _, n := range []int{1, 2, 8, 64, 1024} {
		body := bytes.Repeat([]byte{garbageByte}, n)
		if _, err := messages.DecodeBody(body); err == nil {
			t.Fatalf("%d bytes of 0x%02X decoded as a valid envelope", n, garbageByte)
		}
	}
}

func TestEnvelopeFrameRoundTrips(t *testing.T) {
	for _, enc := range []messages.Encoding{messages.EncodingProto, messages.EncodingJSON} {
		frame, err := envelopeFrame(enc, messages.MsgAuth, messages.AuthRequest{Token: "t", ProtocolVersion: messages.WireProtocolVersion})
		if err != nil {
			t.Fatal(err)
		}
		env, err := messages.Decode(bytes.NewReader(frame))
		if err != nil {
			t.Fatalf("%v: decode: %v", enc, err)
		}
		if env.Type != messages.MsgAuth {
			t.Fatalf("%v: type = %d", enc, env.Type)
		}
	}
}

func TestFlipLastByte(t *testing.T) {
	in := []byte{1, 2, 3}
	out := flipLastByte(in)
	if in[2] != 3 {
		t.Fatal("input was modified")
	}
	if out[2] != 3^0xFF || out[0] != 1 {
		t.Fatalf("out = %v", out)
	}
	if got := flipLastByte(nil); len(got) != 0 {
		t.Fatalf("nil input: %v", got)
	}
}

func mustFrame(t *testing.T, typ messages.MsgType, payload any) []byte {
	t.Helper()
	f, err := envelopeFrame(messages.EncodingProto, typ, payload)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestFrameAccumulatorSplitsArbitraryChunks(t *testing.T) {
	stream := append(mustFrame(t, messages.MsgAuthResp, messages.AuthResponse{OK: false, Error: "bad token"}),
		mustFrame(t, messages.MsgPing, messages.PingMessage{Timestamp: 1})...)
	stream = append(stream, mustFrame(t, messages.MsgJoinTokenResp, messages.JoinTokenResponse{OK: true})...)

	for _, chunk := range []int{1, 3, 7, len(stream)} {
		acc := &frameAccumulator{}
		var got []frameInfo
		for i := 0; i < len(stream); i += chunk {
			end := min(i+chunk, len(stream))
			got = append(got, acc.feed(stream[i:end])...)
		}
		if len(got) != 3 {
			t.Fatalf("chunk %d: %d frames, want 3", chunk, len(got))
		}
		if !got[0].ErrorReply || got[0].OKReply {
			t.Fatalf("chunk %d: auth_resp ok=false not flagged as refusal: %+v", chunk, got[0])
		}
		if got[1].ErrorReply || got[1].OKReply || got[1].Desc != "ping" {
			t.Fatalf("chunk %d: ping should be neutral: %+v", chunk, got[1])
		}
		if !got[2].OKReply {
			t.Fatalf("chunk %d: join_token_resp ok=true not flagged: %+v", chunk, got[2])
		}
	}
}

func TestFrameAccumulatorBreaksOnBadLength(t *testing.T) {
	for _, prefix := range []uint32{0, maxFrame + 1, 0xFFFFFFFF} {
		acc := &frameAccumulator{}
		if got := acc.feed(lengthPrefix(prefix)); len(got) != 0 {
			t.Fatalf("prefix %d produced frames", prefix)
		}
		if acc.broken == "" {
			t.Fatalf("prefix %d did not mark the stream broken", prefix)
		}
		if got := acc.feed(mustFrame(t, messages.MsgPing, messages.PingMessage{})); got != nil {
			t.Fatalf("a broken accumulator kept framing")
		}
	}
}

func TestDescribeEnvelopeFlags(t *testing.T) {
	tests := []struct {
		name          string
		typ           messages.MsgType
		payload       any
		wantOK, wantE bool
	}{
		{"auth ok", messages.MsgAuthResp, messages.AuthResponse{OK: true}, true, false},
		{"auth refused", messages.MsgAuthResp, messages.AuthResponse{Error: "x"}, false, true},
		{"join refused", messages.MsgJoinTokenResp, messages.JoinTokenResponse{Error: "Expected JoinToken message"}, false, true},
		{"kick", messages.MsgKick, messages.KickMessage{Reason: "r"}, false, true},
		{"hello ok", messages.MsgSealedServerHello, messages.SealedServerHello{PublicKey: make([]byte, 32)}, true, false},
		{"hello refused", messages.MsgSealedServerHello, messages.SealedServerHello{Error: "no"}, false, true},
		{"ping neutral", messages.MsgPing, messages.PingMessage{}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, err := messages.NewEnvelopeAs(messages.EncodingProto, tt.typ, tt.payload)
			if err != nil {
				t.Fatal(err)
			}
			fi := describeEnvelope(env)
			if fi.OKReply != tt.wantOK || fi.ErrorReply != tt.wantE {
				t.Fatalf("ok=%v err=%v, want ok=%v err=%v (%s)", fi.OKReply, fi.ErrorReply, tt.wantOK, tt.wantE, fi.Desc)
			}
		})
	}
}

func TestSummarizeFrames(t *testing.T) {
	in := []frameInfo{{Desc: "snapshot"}, {Desc: "snapshot"}, {Desc: "ping"}, {Desc: "snapshot"}}
	got := summarizeFrames(in)
	want := []string{"snapshot x2", "ping", "snapshot"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if summarizeFrames(nil) != nil {
		t.Fatal("nil input should summarize to nil")
	}
}
