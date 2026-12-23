package messages

import (
	"encoding/json"
	"reflect"
	"testing"

	wirepb "github.com/duycuong/rpg-mmo/shared/proto/gen"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const testJoinEngineContract = "4.12"

func TestSglJoinCompatRoundTripsBothEncodings(t *testing.T) {
	reqCases := []struct {
		name string
		want EnterWorldRequest
	}{
		{"set", EnterWorldRequest{
			MapID: "map-1", PartyID: "party-1", CharacterID: "char-1",
			SglID: testSglID, EngineContract: testJoinEngineContract,
		}},
		{"empty", EnterWorldRequest{MapID: "map-1"}},
	}
	respCases := []struct {
		name string
		want EnterWorldResponse
	}{
		{"success echo", EnterWorldResponse{
			ServerAddr: "127.0.0.1:9000", JoinToken: "jt", Transport: "kcp",
			ServerSglID: testSglID, ServerEngineContract: testJoinEngineContract,
		}},
		{"sgl refusal echo", EnterWorldResponse{
			Error: ReasonSglVersionMismatch, ServerSglID: testSglID,
			ServerEngineContract: testJoinEngineContract,
		}},
		{"engine refusal echo", EnterWorldResponse{
			Error: ReasonEngineContractMismatch, ServerSglID: testSglID,
			ServerEngineContract: testJoinEngineContract,
		}},
		{"empty", EnterWorldResponse{Error: ReasonSglVersionMismatch}},
	}

	for _, enc := range bothEncodings {
		t.Run(enc.String(), func(t *testing.T) {
			for _, tc := range reqCases {
				t.Run("EnterWorldRequest/"+tc.name, func(t *testing.T) {
					var got EnterWorldRequest
					roundTrip(t, enc, MsgEnterWorld, tc.want, &got)
					if !reflect.DeepEqual(got, tc.want) {
						t.Fatalf("got %+v, want %+v", got, tc.want)
					}
				})
			}
			for _, tc := range respCases {
				t.Run("EnterWorldResponse/"+tc.name, func(t *testing.T) {
					var got EnterWorldResponse
					roundTrip(t, enc, MsgEnterWorldResp, tc.want, &got)
					if !reflect.DeepEqual(got, tc.want) {
						t.Fatalf("got %+v, want %+v", got, tc.want)
					}
				})
			}
		})
	}
}

func TestSglJoinCompatLegacyJSONKeys(t *testing.T) {
	cases := []struct {
		name    string
		payload any
		keys    []string
	}{
		{"request set", EnterWorldRequest{MapID: "map-1", SglID: testSglID, EngineContract: testJoinEngineContract}, []string{"sgl_id", "engine_contract"}},
		{"request empty", EnterWorldRequest{MapID: "map-1"}, nil},
		{"response set", EnterWorldResponse{ServerSglID: testSglID, ServerEngineContract: testJoinEngineContract}, []string{"server_sgl_id", "server_engine_contract"}},
		{"response empty", EnterWorldResponse{Error: ReasonSglVersionMismatch}, nil},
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
			for _, key := range []string{"sgl_id", "engine_contract", "server_sgl_id", "server_engine_contract"} {
				_, present := fields[key]
				want := false
				for _, expected := range tc.keys {
					if key == expected {
						want = true
					}
				}
				if present != want {
					t.Fatalf("%s present = %v, want %v (json %s)", key, present, want, raw)
				}
			}
		})
	}
}

func TestSglJoinCompatFieldNumbers(t *testing.T) {
	cases := []struct {
		msg  protoreflect.MessageDescriptor
		name protoreflect.Name
		want protoreflect.FieldNumber
	}{
		{(&wirepb.EnterWorldRequest{}).ProtoReflect().Descriptor(), "sgl_id", 4},
		{(&wirepb.EnterWorldRequest{}).ProtoReflect().Descriptor(), "engine_contract", 5},
		{(&wirepb.EnterWorldResponse{}).ProtoReflect().Descriptor(), "server_sgl_id", 7},
		{(&wirepb.EnterWorldResponse{}).ProtoReflect().Descriptor(), "server_engine_contract", 8},
	}
	for _, tc := range cases {
		t.Run(string(tc.msg.Name())+"/"+string(tc.name), func(t *testing.T) {
			f := tc.msg.Fields().ByName(tc.name)
			if f == nil {
				t.Fatalf("%s missing from descriptor", tc.name)
			}
			if f.Number() != tc.want {
				t.Fatalf("%s = %d, want %d", tc.name, f.Number(), tc.want)
			}
			if f.Kind() != protoreflect.StringKind {
				t.Fatalf("%s kind = %v, want string", tc.name, f.Kind())
			}
		})
	}
}
