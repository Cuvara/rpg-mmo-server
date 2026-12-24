//go:build integration

package integration

import (
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/messages"
)

// Customer commands (ADR-36) over the real path: Go gateway auth and EnterWorld
// redirect, then a KCP session to the real C# game server, in both encodings.
//
// The shipped binary registers no customer handler: Shared.GameLogic's
// CommandHooks.IsRegistered returns false for every opcode. So this test shows
// only what that binary can show, and it says so here rather than pretend:
//
//   - a Cuvara command (InventoryRequest, opcode 1) answers ok;
//   - a request in the customer range (1000-1999, GameplayOpcodes.FirstCustomerRequest
//     and LastCustomerRequest) answers unknown_opcode, one CommandResult each, seq echoed;
//   - an oversize customer payload (4097 bytes, one over CommandLimits.MaxRequestPayload)
//     also answers unknown_opcode and NOT invalid_payload. CommandRouter.AdmitCustomer
//     checks registration before size, so invalid_payload, rate_limited and every
//     handler outcome are unreachable until a customer registers a handler. Those
//     paths are covered in GameServer.Tests with a test hook table, not here.
//
// The session must survive the refusals: a Cuvara command afterwards still
// answers ok. Every request takes one token of the shared per-connection bucket
// (CommandLimits.BurstCapacity = 10, refill 5/s), so the five requests below stay
// inside the burst and rate_limited never appears.

const (
	customerProtocolVersion = 3 // the command channel exists from protocol 3 (ADR-30)

	// Bounds of the ADR-36 customer request range and the request payload cap.
	// Mirrored from GameplayOpcodes and CommandLimits: the Go side only moves bytes.
	customerFirstRequest      = 1000
	customerLastRequest       = 1999
	customerMaxRequestPayload = 4096
)

// joinViaGateway authenticates against the gateway, takes the EnterWorld
// redirect, dials the advertised KCP endpoint and joins with the gateway's join
// token at protocol 3. It returns the joined game-server client.
func joinViaGateway(t *testing.T, gwAddr, userID string, enc messages.Encoding) *MockClient {
	t.Helper()

	gw, err := NewGatewayClient(gwAddr)
	if err != nil {
		t.Fatalf("connect gateway: %v", err)
	}
	defer gw.Close()

	token, err := jwt.Sign(userID, dotnetJWTSecret, 5*time.Minute)
	if err != nil {
		t.Fatalf("jwt.Sign: %v", err)
	}
	auth, _ := messages.NewEnvelopeAs(enc, messages.MsgAuth,
		messages.AuthRequest{Token: token, ProtocolVersion: customerProtocolVersion})
	if err := gw.Send(auth); err != nil {
		t.Fatalf("send auth: %v", err)
	}
	authEnv, err := gw.Receive()
	if err != nil {
		t.Fatalf("receive auth response: %v", err)
	}
	var authResp messages.AuthResponse
	if err := authEnv.UnmarshalPayload(&authResp); err != nil {
		t.Fatalf("unmarshal auth response: %v", err)
	}
	if !authResp.OK {
		t.Fatalf("auth refused: %s", authResp.Error)
	}

	enter, _ := messages.NewEnvelopeAs(enc, messages.MsgEnterWorld, messages.EnterWorldRequest{MapID: dotnetMapID})
	if err := gw.Send(enter); err != nil {
		t.Fatalf("send enter world: %v", err)
	}
	enterEnv, err := gw.Receive()
	if err != nil {
		t.Fatalf("receive enter world response: %v", err)
	}
	var enterResp messages.EnterWorldResponse
	if err := enterEnv.UnmarshalPayload(&enterResp); err != nil {
		t.Fatalf("unmarshal enter world response: %v", err)
	}
	if enterResp.Error != "" || enterResp.ServerAddr == "" || enterResp.JoinToken == "" {
		t.Fatalf("enter world failed: error=%q addr=%q token-empty=%v",
			enterResp.Error, enterResp.ServerAddr, enterResp.JoinToken == "")
	}

	gs, err := NewGameClientFor(enterResp)
	if err != nil {
		t.Fatalf("connect game server: %v", err)
	}
	join, _ := messages.NewEnvelopeAs(enc, messages.MsgJoinToken,
		messages.JoinTokenRequest{Token: enterResp.JoinToken, ProtocolVersion: customerProtocolVersion})
	if err := gs.Send(join); err != nil {
		gs.Close()
		t.Fatalf("send join: %v", err)
	}
	joinEnv, err := gs.Receive()
	if err != nil {
		gs.Close()
		t.Fatalf("receive join response: %v", err)
	}
	var joinResp messages.JoinTokenResponse
	if err := joinEnv.UnmarshalPayload(&joinResp); err != nil {
		gs.Close()
		t.Fatalf("unmarshal join response: %v", err)
	}
	if !joinResp.OK {
		gs.Close()
		t.Fatalf("join refused: %s", joinResp.Error)
	}
	if joinResp.ProtocolVersion != customerProtocolVersion {
		gs.Close()
		t.Fatalf("join protocol_version = %d, want %d: the command channel needs protocol 3",
			joinResp.ProtocolVersion, customerProtocolVersion)
	}
	return gs
}

// TestCustomerCommand_UnregisteredRange: see the file comment for what the
// shipped binary can and cannot show.
func TestCustomerCommand_UnregisteredRange(t *testing.T) {
	for _, enc := range []messages.Encoding{messages.EncodingJSON, messages.EncodingProto} {
		t.Run(enc.String(), func(t *testing.T) {
			requireDotnet(t)
			gsAddr, gsCleanup := startDotnetGameServer(t)
			defer gsCleanup()
			gwAddr, gwCleanup := startGatewayForDotnet(t, gsAddr)
			defer gwCleanup()

			c := joinViaGateway(t, gwAddr, "customer-cmd-"+enc.String(), enc)
			defer c.Close()

			const quiet = 200 * time.Millisecond // sendCommand fails on a second result for the seq
			seq := uint32(0)
			next := func() uint32 { seq++; return seq }

			// (1) A Cuvara command answers ok.
			if res := sendCommand(t, c, enc, next(), opcodeInventory, nil, quiet); !res.OK {
				t.Fatalf("InventoryRequest refused: %q", res.Error)
			}

			// (2) Customer-range requests with no registered handler: unknown_opcode.
			for _, opcode := range []uint32{customerFirstRequest, customerLastRequest} {
				res := sendCommand(t, c, enc, next(), opcode, nil, quiet)
				if res.OK || res.Error != "unknown_opcode" {
					t.Errorf("customer opcode %d: ok=%v error=%q, want unknown_opcode", opcode, res.OK, res.Error)
				}
			}

			// (3) Oversize customer payload: registration is checked before size, so
			// the shipped binary answers unknown_opcode, not invalid_payload.
			oversize := make([]byte, customerMaxRequestPayload+1)
			for i := range oversize {
				oversize[i] = byte(i)
			}
			res := sendCommand(t, c, enc, next(), customerFirstRequest, oversize, quiet)
			if res.OK || res.Error != "unknown_opcode" {
				t.Errorf("oversize customer payload (%d bytes): ok=%v error=%q, want unknown_opcode (no handler is registered, so the size check is never reached)",
					len(oversize), res.OK, res.Error)
			}

			// (4) The session survived every refusal.
			if res := sendCommand(t, c, enc, next(), opcodeInventory, nil, quiet); !res.OK {
				t.Errorf("InventoryRequest after the refusals: ok=%v error=%q, want ok", res.OK, res.Error)
			}
		})
	}
}
