//go:build integration

package integration

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/messages"
)

// Customer commands (ADR-36) over the real path: Go gateway auth and EnterWorld
// redirect, then a KCP session to the real C# game server, in both encodings.
//
// The shipped binary still registers no customer handler: Shared.GameLogic's
// CommandHooks.IsRegistered returns false for every opcode. The registered path
// is covered by TestCustomerCommand_RegisteredRoundTrip below, with a test-only
// hook (opcodes 1500 and 1501) that is built only into the integration binary
// (`dotnet build -p:CustomerCommandTestHook=true`) and installed only when the
// server runs with GAMESERVER_TEST_CUSTOMER_COMMANDS=1.
//
// TestCustomerCommand_UnregisteredRange shows only what the shipped binary can
// show, and says so here rather than pretend:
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

// Test-only customer handlers. Both exist only in a game server built with
// -p:CustomerCommandTestHook=true and started with GAMESERVER_TEST_CUSTOMER_COMMANDS=1.
// Mirrored from the server's test hook: the Go side only moves bytes.
const (
	testHookEchoCounter = 1500 // ok, payload = LE int32 per-session counter + request payload; one push 2500 first
	testHookRefuse      = 1501 // ok=false error "integration_refused", no push, no state change
	testHookPushOpcode  = 2500 // ServerPush: the EchoCounter request payload, reversed
)

// sendCommandCollectPushes sends one CommandRequest, reads until its
// CommandResult and keeps reading for `quiet` after it. Unlike sendCommand it
// does not skip ServerPush envelopes: it returns every one it saw, before and
// after the result, in arrival order. Snapshots and pings are skipped. It fails
// on a second CommandResult for the same seq.
func sendCommandCollectPushes(t *testing.T, c *MockClient, enc messages.Encoding, seq, opcode uint32,
	payload []byte, quiet time.Duration) (messages.CommandResult, []messages.ServerPush) {
	t.Helper()

	env, err := messages.NewEnvelopeAs(enc, messages.MsgCommand,
		messages.CommandRequest{Seq: seq, Opcode: opcode, Payload: payload})
	if err != nil {
		t.Fatalf("build command: %v", err)
	}
	if err := c.Send(env); err != nil {
		t.Fatalf("send command: %v", err)
	}

	var pushes []messages.ServerPush
	collect := func(got messages.Envelope) {
		if got.Enc != enc {
			t.Fatalf("ServerPush encoding = %v, want %v", got.Enc, enc)
		}
		var p messages.ServerPush
		if err := got.UnmarshalPayload(&p); err != nil {
			t.Fatalf("unmarshal ServerPush: %v", err)
		}
		pushes = append(pushes, p)
	}

	var result *messages.CommandResult
	deadline := time.Now().Add(10 * time.Second)
	for result == nil && time.Now().Before(deadline) {
		got, err := c.Receive()
		if err != nil {
			t.Fatalf("waiting for CommandResult seq %d: %v", seq, err)
		}
		switch got.Type {
		case messages.MsgServerPush:
			collect(got)
		case messages.MsgCommandResult:
			if got.Enc != enc {
				t.Fatalf("CommandResult encoding = %v, want %v", got.Enc, enc)
			}
			var r messages.CommandResult
			if err := got.UnmarshalPayload(&r); err != nil {
				t.Fatalf("unmarshal CommandResult: %v", err)
			}
			if r.Seq != seq {
				t.Fatalf("CommandResult seq = %d, want %d", r.Seq, seq)
			}
			result = &r
		}
	}
	if result == nil {
		t.Fatalf("no CommandResult for seq %d within 10s", seq)
	}

	until := time.Now().Add(quiet)
	for time.Now().Before(until) {
		got, err := c.Receive()
		if err != nil {
			break
		}
		switch got.Type {
		case messages.MsgServerPush:
			collect(got)
		case messages.MsgCommandResult:
			var r messages.CommandResult
			_ = got.UnmarshalPayload(&r)
			if r.Seq == seq {
				t.Fatalf("a second CommandResult for seq %d: each request gets exactly one", seq)
			}
		}
	}
	return *result, pushes
}

// TestCustomerCommand_RegisteredRoundTrip proves the registered-handler path of
// ADR-36 through the real gateway and the real C# game server, in both encodings:
// the request reaches a registered customer handler, the handler's side effect
// (a per-session counter) is committed, the typed reply comes back, and the
// handler's ServerPush arrives before the result.
//
// It needs the test-only hook, which `dotnet build -p:CustomerCommandTestHook=true`
// compiles in (buildDotnetGameServer) and GAMESERVER_TEST_CUSTOMER_COMMANDS=1
// installs. A published GAMESERVER_NATIVE_BIN binary cannot contain it.
func TestCustomerCommand_RegisteredRoundTrip(t *testing.T) {
	for _, enc := range []messages.Encoding{messages.EncodingJSON, messages.EncodingProto} {
		t.Run(enc.String(), func(t *testing.T) {
			requireDotnet(t)
			if gameServerNativeBin != "" {
				t.Skip("GAMESERVER_NATIVE_BIN is a published binary and cannot contain the test-only customer command hook (publish refuses -p:CustomerCommandTestHook)")
			}
			gsAddr, gsCleanup := startDotnetGameServerWith(t, nil, []string{"GAMESERVER_TEST_CUSTOMER_COMMANDS=1"})
			defer gsCleanup()
			gwAddr, gwCleanup := startGatewayForDotnet(t, gsAddr)
			defer gwCleanup()

			c := joinViaGateway(t, gwAddr, "customer-cmd-reg-"+enc.String(), enc)
			defer c.Close()

			const quiet = 200 * time.Millisecond
			seq := uint32(0)
			next := func() uint32 { seq++; return seq }

			counterPrefix := func(n int32) []byte {
				b := make([]byte, 4)
				binary.LittleEndian.PutUint32(b, uint32(n))
				return b
			}
			echo := func(counter int32, payload []byte) {
				t.Helper()
				res, pushes := sendCommandCollectPushes(t, c, enc, next(), testHookEchoCounter, payload, quiet)
				if !res.OK {
					t.Fatalf("EchoCounter (call %d) refused: %q", counter, res.Error)
				}
				want := append(counterPrefix(counter), payload...)
				if !bytes.Equal(res.Payload, want) {
					t.Errorf("EchoCounter (call %d) payload = %v, want %v (LE counter + request payload)",
						counter, res.Payload, want)
				}
				if len(pushes) != 1 {
					t.Fatalf("EchoCounter (call %d) produced %d pushes, want exactly 1", counter, len(pushes))
				}
				reversed := make([]byte, len(payload))
				for i, b := range payload {
					reversed[len(payload)-1-i] = b
				}
				if pushes[0].Opcode != testHookPushOpcode || !bytes.Equal(pushes[0].Payload, reversed) {
					t.Errorf("EchoCounter (call %d) push = opcode %d payload %v, want opcode %d payload %v",
						counter, pushes[0].Opcode, pushes[0].Payload, testHookPushOpcode, reversed)
				}
			}

			// (1) Registered handler: typed reply plus one push, counter 1.
			echo(1, []byte{1, 2, 3, 4, 5})

			// (2) The side effect was committed: the next call sees counter 2.
			echo(2, []byte{9, 8, 7})

			// (3) A registered handler may refuse by name: no push, no state change.
			res, pushes := sendCommandCollectPushes(t, c, enc, next(), testHookRefuse, []byte{1}, quiet)
			if res.OK || res.Error != "integration_refused" {
				t.Errorf("Refuse: ok=%v error=%q, want ok=false integration_refused", res.OK, res.Error)
			}
			if len(pushes) != 0 {
				t.Errorf("Refuse produced %d pushes, want none", len(pushes))
			}

			// (4) The refusal changed no state: counter continues at 3.
			echo(3, []byte{42})

			// (5) Only 1500 and 1501 are registered: the rest of the range is still unknown.
			res, pushes = sendCommandCollectPushes(t, c, enc, next(), customerFirstRequest, nil, quiet)
			if res.OK || res.Error != "unknown_opcode" {
				t.Errorf("customer opcode %d: ok=%v error=%q, want unknown_opcode", customerFirstRequest, res.OK, res.Error)
			}
			if len(pushes) != 0 {
				t.Errorf("unregistered opcode %d produced %d pushes, want none", customerFirstRequest, len(pushes))
			}

			// (6) A Cuvara command still answers ok. That is 7 requests in all, inside
			// the shared per-connection burst of 10 (CommandLimits.BurstCapacity).
			if res := sendCommand(t, c, enc, next(), opcodeInventory, nil, quiet); !res.OK {
				t.Errorf("InventoryRequest after the registered round trip: ok=%v error=%q, want ok", res.OK, res.Error)
			}
		})
	}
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
