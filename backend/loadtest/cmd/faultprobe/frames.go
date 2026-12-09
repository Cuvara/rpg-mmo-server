package main

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/sealed"
)

// maxFrame is the largest frame body either hop accepts: shared/messages
// MaxMessageSize on the Go gateway, and WireProtocol.MaxMessageSize on the C#
// game server (both 1 MiB). A prefix above it is refused before any body byte
// is read.
const maxFrame = messages.MaxMessageSize

// garbageByte fills every "garbage" frame body. 0xFF fails BOTH decoders the
// servers try, deterministically: it is not '{' so the body is sniffed as
// Protobuf, and as a Protobuf tag 0xFF 0xFF ... is a varint that never
// terminates, so proto.Unmarshal errors. A random body could happen to parse as
// a well-formed Envelope; this one cannot (frames_test.go pins that).
const garbageByte = 0xFF

// lengthPrefix returns a bare 4-byte big-endian length prefix.
func lengthPrefix(n uint32) []byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], n)
	return b[:]
}

// framed returns body behind its own correct length prefix.
func framed(body []byte) []byte {
	out := make([]byte, 0, 4+len(body))
	out = append(out, lengthPrefix(uint32(len(body)))...)
	return append(out, body...)
}

// truncatedFrame returns a prefix that claims `claimed` body bytes followed by
// only `sent` of them.
func truncatedFrame(claimed uint32, sent int) []byte {
	if sent < 0 {
		sent = 0
	}
	if uint32(sent) > claimed {
		sent = int(claimed)
	}
	out := append([]byte(nil), lengthPrefix(claimed)...)
	return append(out, bytes.Repeat([]byte{garbageByte}, sent)...)
}

// garbageFrame returns a correctly prefixed body of n garbage bytes.
func garbageFrame(n int) []byte {
	return framed(bytes.Repeat([]byte{garbageByte}, n))
}

// envelopeFrame encodes one legitimate envelope as a cleartext frame.
func envelopeFrame(enc messages.Encoding, t messages.MsgType, payload any) ([]byte, error) {
	env, err := messages.NewEnvelopeAs(enc, t, payload)
	if err != nil {
		return nil, err
	}
	return messages.Encode(env)
}

// sealedEnvelopeFrame seals one legitimate envelope with out and returns the
// prefixed frame. The returned slice is a copy: sealed.Session.Seal reuses its
// buffer, and the replay case must keep the bytes after the next Seal.
func sealedEnvelopeFrame(out *sealed.Session, enc messages.Encoding, t messages.MsgType, payload any) ([]byte, error) {
	env, err := messages.NewEnvelopeAs(enc, t, payload)
	if err != nil {
		return nil, err
	}
	inner, err := messages.EncodeBody(env)
	if err != nil {
		return nil, err
	}
	body, err := out.Seal(inner)
	if err != nil {
		return nil, err
	}
	return framed(body), nil
}

// flipLastByte returns a copy of frame with its final byte inverted. On a sealed
// frame that byte is inside the AEAD tag, so the copy cannot authenticate.
func flipLastByte(frame []byte) []byte {
	out := append([]byte(nil), frame...)
	if len(out) > 0 {
		out[len(out)-1] ^= 0xFF
	}
	return out
}

// frameInfo is one frame the server sent back, decoded as far as possible.
type frameInfo struct {
	Type       messages.MsgType
	Desc       string
	ErrorReply bool // an explicit refusal: auth_resp/join_token_resp ok=false, kick, a server hello carrying an error
	OKReply    bool // an explicit acceptance: auth_resp/join_token_resp ok=true, a server hello without error
}

// frameAccumulator turns a byte stream that arrives in arbitrary chunks (reads
// bounded by deadlines) into whole frames. Reading frame-by-frame with
// io.ReadFull would lose stream sync the first time a deadline expires mid-frame.
type frameAccumulator struct {
	buf     []byte
	inbound *sealed.Session // non-nil once the sealed handshake has completed
	broken  string          // set when the stream can no longer be framed
}

// feed appends b and returns every frame it completed.
func (a *frameAccumulator) feed(b []byte) []frameInfo {
	if a.broken != "" {
		return nil
	}
	a.buf = append(a.buf, b...)
	var out []frameInfo
	for len(a.buf) >= 4 {
		n := binary.BigEndian.Uint32(a.buf[:4])
		if n == 0 || n > maxFrame {
			a.broken = fmt.Sprintf("server sent an unframeable length %d", n)
			return out
		}
		if uint32(len(a.buf)-4) < n {
			break
		}
		body := append([]byte(nil), a.buf[4:4+n]...)
		a.buf = a.buf[4+n:]
		out = append(out, a.decode(body))
	}
	return out
}

func (a *frameAccumulator) decode(body []byte) frameInfo {
	if a.inbound != nil && len(body) > 0 && body[0] == sealed.Marker {
		plain, err := a.inbound.Open(body)
		if err != nil {
			return frameInfo{Desc: "sealed frame the probe could not open"}
		}
		body = plain
	}
	env, err := messages.DecodeBody(body)
	if err != nil {
		return frameInfo{Desc: "undecodable frame"}
	}
	return describeEnvelope(env)
}

// describeEnvelope names a server frame and flags explicit accept/refuse replies.
func describeEnvelope(env messages.Envelope) frameInfo {
	fi := frameInfo{Type: env.Type}
	switch env.Type {
	case messages.MsgAuthResp:
		var r messages.AuthResponse
		if err := env.UnmarshalPayload(&r); err != nil {
			fi.Desc = "auth_resp (undecodable)"
			return fi
		}
		fi.Desc = fmt.Sprintf("auth_resp ok=%v error=%q", r.OK, r.Error)
		fi.OKReply, fi.ErrorReply = r.OK, !r.OK
	case messages.MsgJoinTokenResp:
		var r messages.JoinTokenResponse
		if err := env.UnmarshalPayload(&r); err != nil {
			fi.Desc = "join_token_resp (undecodable)"
			return fi
		}
		fi.Desc = fmt.Sprintf("join_token_resp ok=%v error=%q", r.OK, r.Error)
		fi.OKReply, fi.ErrorReply = r.OK, !r.OK
	case messages.MsgKick:
		var r messages.KickMessage
		_ = env.UnmarshalPayload(&r)
		fi.Desc = fmt.Sprintf("kick reason=%q", r.Reason)
		fi.ErrorReply = true
	case messages.MsgSealedServerHello:
		var r messages.SealedServerHello
		_ = env.UnmarshalPayload(&r)
		fi.Desc = fmt.Sprintf("sealed_server_hello error=%q", r.Error)
		fi.OKReply, fi.ErrorReply = r.Error == "", r.Error != ""
	case messages.MsgDisconnect:
		fi.Desc = "disconnect"
		fi.ErrorReply = true
	case messages.MsgPing:
		fi.Desc = "ping"
	case messages.MsgSnapshot:
		fi.Desc = "snapshot"
	default:
		fi.Desc = fmt.Sprintf("type=%d", env.Type)
	}
	return fi
}

// summarizeFrames compresses a reply list for the report: consecutive equal
// descriptions become "desc x N", so a stream of snapshots is one entry.
func summarizeFrames(frames []frameInfo) []string {
	var out []string
	count := 0
	for i, f := range frames {
		count++
		if i+1 < len(frames) && frames[i+1].Desc == f.Desc {
			continue
		}
		if count > 1 {
			out = append(out, fmt.Sprintf("%s x%d", f.Desc, count))
		} else {
			out = append(out, f.Desc)
		}
		count = 0
	}
	return out
}
