package messages

import (
	"encoding/json"
	"testing"

	wirepb "github.com/duycuong/rpg-mmo/shared/proto/gen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// A syntactically valid Shared.GameLogic content id. The value is arbitrary:
// these tests prove the field is carried, not which build produced it.
const testSglID = "sgl1-sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// sgl_id has to survive both encodings on both messages, set and empty, and
// sit next to every other field without disturbing it. Empty matters as much
// as set: an empty request id is the "not advertised" case the game server
// admits and counts, so it must decode as "" rather than vanish into an error.
func TestSglIDRoundTripsBothEncodings(t *testing.T) {
	reqCases := []struct {
		name string
		want JoinTokenRequest
	}{
		{"set", JoinTokenRequest{Token: "jt", ProtocolVersion: WireProtocolVersion, SglID: testSglID}},
		{"empty", JoinTokenRequest{Token: "jt", ProtocolVersion: WireProtocolVersion}},
	}
	respCases := []struct {
		name string
		want JoinTokenResponse
	}{
		{"success echo", JoinTokenResponse{
			OK: true, UserID: "u-42", TickRate: 15,
			ProtocolVersion: WireProtocolVersion, CharacterID: "c-1", SglID: testSglID,
		}},
		{"mismatch refusal", JoinTokenResponse{
			OK: false, Error: ReasonSglVersionMismatch,
			ProtocolVersion: WireProtocolVersion, SglID: testSglID,
		}},
		{"other refusal still echoes", JoinTokenResponse{
			OK: false, Error: ReasonProtocolVersionMismatch,
			ProtocolVersion: WireProtocolVersion, SglID: testSglID,
		}},
		{"old server, empty", JoinTokenResponse{
			OK: true, UserID: "u-42", TickRate: 15, ProtocolVersion: WireProtocolVersion,
		}},
	}

	for _, enc := range bothEncodings {
		t.Run(enc.String(), func(t *testing.T) {
			for _, tc := range reqCases {
				t.Run("JoinTokenRequest/"+tc.name, func(t *testing.T) {
					var got JoinTokenRequest
					roundTrip(t, enc, MsgJoinToken, tc.want, &got)
					if got != tc.want {
						t.Fatalf("got %+v, want %+v", got, tc.want)
					}
				})
			}
			for _, tc := range respCases {
				t.Run("JoinTokenResponse/"+tc.name, func(t *testing.T) {
					var got JoinTokenResponse
					roundTrip(t, enc, MsgJoinTokenResp, tc.want, &got)
					if got != tc.want {
						t.Fatalf("got %+v, want %+v", got, tc.want)
					}
				})
			}
		})
	}
}

// The legacy JSON key is part of the contract: the C# WireJson reader and the
// Netcode JSON codec look for exactly "sgl_id". An empty id is omitted, so a
// new client that has no id encodes the same bytes as a client predating the
// field.
func TestSglIDLegacyJSONKey(t *testing.T) {
	cases := []struct {
		name    string
		payload any
		wantKey bool
	}{
		{"request set", JoinTokenRequest{Token: "jt", SglID: testSglID}, true},
		{"request empty", JoinTokenRequest{Token: "jt"}, false},
		{"response set", JoinTokenResponse{OK: false, Error: ReasonSglVersionMismatch, SglID: testSglID}, true},
		{"response empty", JoinTokenResponse{OK: true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.payload)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			v, ok := fields["sgl_id"]
			if ok != tc.wantKey {
				t.Fatalf("sgl_id present = %v, want %v (json %s)", ok, tc.wantKey, raw)
			}
			if ok && v != testSglID {
				t.Fatalf("sgl_id = %v, want %q", v, testSglID)
			}
		})
	}
}

// A message from a peer that predates the field must decode with an empty
// SglID — "not advertised" — and the fields it did send must be untouched.
// Over Protobuf "absent" and "empty string" are the same bytes, which is why
// empty is reserved for "not advertised" and never a valid id.
func TestSglIDAbsentDecodesAsEmpty(t *testing.T) {
	for _, enc := range bothEncodings {
		t.Run(enc.String(), func(t *testing.T) {
			old := JoinTokenRequest{Token: "jt", ProtocolVersion: WireProtocolVersion}
			var got JoinTokenRequest
			roundTrip(t, enc, MsgJoinToken, old, &got)
			if got.SglID != "" {
				t.Fatalf("an old client must decode with an empty SglID, got %q", got.SglID)
			}
			if got.Token != "jt" || got.ProtocolVersion != WireProtocolVersion {
				t.Fatalf("other fields disturbed: %+v", got)
			}
		})
	}
}

// The field numbers are the wire contract; a renumber would be a silent
// breaking change that no round-trip test inside one build can catch.
func TestSglIDFieldNumbers(t *testing.T) {
	cases := []struct {
		msg  protoreflect.MessageDescriptor
		want protoreflect.FieldNumber
	}{
		{(&wirepb.JoinTokenRequest{}).ProtoReflect().Descriptor(), 3},
		{(&wirepb.JoinTokenResponse{}).ProtoReflect().Descriptor(), 7},
	}
	for _, tc := range cases {
		t.Run(string(tc.msg.Name()), func(t *testing.T) {
			f := tc.msg.Fields().ByName("sgl_id")
			if f == nil {
				t.Fatal("sgl_id missing from the descriptor")
			}
			if f.Number() != tc.want {
				t.Fatalf("sgl_id = %d, want %d", f.Number(), tc.want)
			}
			if f.Kind() != protoreflect.StringKind {
				t.Fatalf("sgl_id kind = %v, want string", f.Kind())
			}
		})
	}
}
