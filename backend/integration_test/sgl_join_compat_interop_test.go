//go:build integration

package integration

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage/redisstore"
)

// engineContractConstRe matches the `EngineContract = "MAJOR.MINOR"` constant of
// SglIdentity.cs.
var engineContractConstRe = regexp.MustCompile(`\bEngineContract\s*=\s*"(\d+)\.(\d+)"`)

// serverEngineContract reads the engine contract the C# game server under test was
// built with straight from SglIdentity.cs, like serverSglID does for the content id,
// so the test never hard-codes a value that changes with a contract bump. It returns
// the full "MAJOR.MINOR" string and both parts.
func serverEngineContract(t *testing.T) (contract string, major, minor int) {
	t.Helper()
	path := filepath.Join("..", "gameserver-dotnet", "Shared.GameLogic", "SglIdentity.cs")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	m := engineContractConstRe.FindSubmatch(src)
	if m == nil {
		t.Fatalf("no `EngineContract = \"<major>.<minor>\"` constant found in %s", path)
	}
	major, err = strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatalf("parse engine contract major %q: %v", m[1], err)
	}
	minor, err = strconv.Atoi(string(m[2]))
	if err != nil {
		t.Fatalf("parse engine contract minor %q: %v", m[2], err)
	}
	return fmt.Sprintf("%d.%d", major, minor), major, minor
}

// enterWorldAs authenticates a fresh user at the gateway and sends one
// MsgEnterWorld carrying the given SGL id and engine contract, all in enc. It
// returns the decoded EnterWorldResponse. Every call uses its own connection and
// user id, so cases never trip the duplicate-login kick or share a reservation.
func enterWorldAs(t *testing.T, gwAddr string, enc messages.Encoding, userID, sglID, engineContract string) messages.EnterWorldResponse {
	t.Helper()

	client, err := NewGatewayClient(gwAddr)
	if err != nil {
		t.Fatalf("connect to gateway: %v", err)
	}
	defer client.Close()

	token, err := jwt.Sign(userID, dotnetJWTSecret, 5*time.Minute)
	if err != nil {
		t.Fatalf("jwt.Sign: %v", err)
	}
	authEnv, err := messages.NewEnvelopeAs(enc, messages.MsgAuth, messages.AuthRequest{Token: token})
	if err != nil {
		t.Fatalf("build auth envelope: %v", err)
	}
	if err := client.Send(authEnv); err != nil {
		t.Fatalf("send auth: %v", err)
	}
	authRespEnv, err := client.Receive()
	if err != nil {
		t.Fatalf("receive auth response: %v", err)
	}
	var authResp messages.AuthResponse
	if err := authRespEnv.UnmarshalPayload(&authResp); err != nil {
		t.Fatalf("unmarshal auth response: %v", err)
	}
	if !authResp.OK {
		t.Fatalf("gateway auth failed: %s", authResp.Error)
	}

	enterEnv, err := messages.NewEnvelopeAs(enc, messages.MsgEnterWorld, messages.EnterWorldRequest{
		MapID:          dotnetMapID,
		SglID:          sglID,
		EngineContract: engineContract,
	})
	if err != nil {
		t.Fatalf("build enter world envelope: %v", err)
	}
	if err := client.Send(enterEnv); err != nil {
		t.Fatalf("send enter world: %v", err)
	}
	respEnv, err := client.Receive()
	if err != nil {
		t.Fatalf("receive enter world response: %v", err)
	}
	if respEnv.Type != messages.MsgEnterWorldResp {
		t.Fatalf("expected MsgEnterWorldResp, got type %d", respEnv.Type)
	}
	if respEnv.Enc != enc {
		t.Fatalf("enter world response encoding = %v, want %v", respEnv.Enc, enc)
	}
	var resp messages.EnterWorldResponse
	if err := respEnv.UnmarshalPayload(&resp); err != nil {
		t.Fatalf("unmarshal enter world response: %v", err)
	}
	return resp
}

// joinAdvertised dials the address an admitted EnterWorldResponse names and joins
// with the gateway-minted token, in enc, advertising sglID. It returns the game
// server's JoinTokenResponse.
func joinAdvertised(t *testing.T, resp messages.EnterWorldResponse, enc messages.Encoding, sglID string) messages.JoinTokenResponse {
	t.Helper()

	gsClient, err := NewGameClientFor(resp)
	if err != nil {
		t.Fatalf("dial the address the gateway handed back (%s): %v", resp.ServerAddr, err)
	}
	defer gsClient.Close()

	joinEnv, err := messages.NewEnvelopeAs(enc, messages.MsgJoinToken, messages.JoinTokenRequest{
		Token:           resp.JoinToken,
		ProtocolVersion: messages.WireProtocolVersion,
		SglID:           sglID,
	})
	if err != nil {
		t.Fatalf("build join envelope: %v", err)
	}
	if err := gsClient.Send(joinEnv); err != nil {
		t.Fatalf("send join token: %v", err)
	}
	joinRespEnv, err := gsClient.Receive()
	if err != nil {
		t.Fatalf("receive join response: %v", err)
	}
	if joinRespEnv.Type != messages.MsgJoinTokenResp {
		t.Fatalf("expected MsgJoinTokenResp, got type %d", joinRespEnv.Type)
	}
	if joinRespEnv.Enc != enc {
		t.Fatalf("join response encoding = %v, want %v", joinRespEnv.Enc, enc)
	}
	var joinResp messages.JoinTokenResponse
	if err := joinRespEnv.UnmarshalPayload(&joinResp); err != nil {
		t.Fatalf("unmarshal join response: %v", err)
	}
	return joinResp
}

// TestDotnetInterop_SglJoinCompat covers the gateway's SGL compatibility check at
// EnterWorld end to end, in both encodings: a Redis-backed gateway reads the
// sgl_id and engine_contract the real C# game server published into its servers:id
// registry hash, and decides per EnterWorld whether the client may be sent there.
//
// It proves what the gateway unit tests cannot: that the two fields the .NET server
// writes are the ones the Go registry reader parses, and that the values the gateway
// echoes are the server's own. Cases (fresh user each):
//
//   - match: the server's own id and contract are admitted, both are echoed, and the
//     gateway-minted join token then joins on the returned address;
//   - different sgl_id (well-formed): refused with sgl_version_mismatch, no address
//     and no token, the server's id still echoed;
//   - different engine contract MAJOR, and a client MINOR newer than the server's:
//     refused with engine_contract_mismatch, the server's contract still echoed;
//   - legacy client (both fields empty): admitted, and the join succeeds.
func TestDotnetInterop_SglJoinCompat(t *testing.T) {
	if _, err := exec.LookPath("dotnet"); err != nil {
		home, _ := os.UserHomeDir()
		if _, err := os.Stat(home + "/.dotnet/dotnet"); err != nil {
			t.Skip("dotnet not found")
		}
	}
	wantSgl := serverSglID(t)
	wantContract, contractMajor, contractMinor := serverEngineContract(t)

	otherMajor := fmt.Sprintf("%d.%d", contractMajor+1, contractMinor)
	newerMinor := fmt.Sprintf("%d.%d", contractMajor, contractMinor+1)

	cases := []struct {
		name           string
		sglID          string
		engineContract string
		wantAdmitted   bool
		wantError      string
	}{
		{"match", wantSgl, wantContract, true, ""},
		{"sgl_id_mismatch", mismatchedSglID, wantContract, false, messages.ReasonSglVersionMismatch},
		{"engine_contract_other_major", wantSgl, otherMajor, false, messages.ReasonEngineContractMismatch},
		{"engine_contract_newer_minor", wantSgl, newerMinor, false, messages.ReasonEngineContractMismatch},
		{"legacy_empty_fields", "", "", true, ""},
	}

	for _, enc := range []messages.Encoding{messages.EncodingJSON, messages.EncodingProto} {
		t.Run(enc.String(), func(t *testing.T) {
			mr := miniredis.RunT(t)

			port := reserveUDPPort(t)
			listenAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
			_, gsCleanup := startDotnetGameServerWith(t,
				[]string{"--addr", listenAddr},
				[]string{
					"REDIS_ADDR=" + mr.Addr(),
					"REDIS_PASSWORD=",
					"GAMESERVER_PUBLIC_ADDR=" + listenAddr,
				},
			)
			defer gsCleanup()

			redisClient := redisstore.NewRedisClient(mr.Addr(), "")
			defer redisClient.Close()
			reg := redisstore.NewServerRegistryWithClient(redisClient, 0)

			// The server must publish its identity itself. This is the contract under
			// test: the registry hash fields the C# side writes and the Go reader parses.
			ctx := context.Background()
			var registered bool
			deadline := time.Now().Add(30 * time.Second)
			for time.Now().Before(deadline) {
				servers, err := reg.FindByMapID(ctx, dotnetMapID)
				if err == nil && len(servers) > 0 {
					s := servers[0]
					if s.SglID != wantSgl {
						t.Fatalf("registry sgl_id = %q, want the server's %q", s.SglID, wantSgl)
					}
					if s.EngineContract != wantContract {
						t.Fatalf("registry engine_contract = %q, want the server's %q", s.EngineContract, wantContract)
					}
					registered = true
					break
				}
				time.Sleep(200 * time.Millisecond)
			}
			if !registered {
				t.Fatal("game server never registered itself in Redis")
			}

			gwAddr, gwCleanup := startRedisBackedGateway(t, redisClient)
			defer gwCleanup()

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					userID := "sgl-compat-" + tc.name + "-" + enc.String()
					resp := enterWorldAs(t, gwAddr, enc, userID, tc.sglID, tc.engineContract)

					// Admitted or refused, the gateway echoes the server's own values.
					if resp.ServerSglID != wantSgl {
						t.Errorf("server_sgl_id = %q, want the server's %q", resp.ServerSglID, wantSgl)
					}
					if resp.ServerEngineContract != wantContract {
						t.Errorf("server_engine_contract = %q, want the server's %q", resp.ServerEngineContract, wantContract)
					}

					if !tc.wantAdmitted {
						if resp.Error != tc.wantError {
							t.Fatalf("enter world error = %q, want %q", resp.Error, tc.wantError)
						}
						if resp.JoinToken != "" || resp.ServerAddr != "" {
							t.Fatalf("refused enter world still carries join_token %q / server_addr %q",
								resp.JoinToken, resp.ServerAddr)
						}
						return
					}

					if resp.Error != "" {
						t.Fatalf("enter world refused: %q, want admitted", resp.Error)
					}
					if resp.ServerAddr != listenAddr {
						t.Fatalf("enter world server addr = %q, want the self-registered %q", resp.ServerAddr, listenAddr)
					}
					if resp.JoinToken == "" {
						t.Fatal("admitted enter world returned an empty join token")
					}

					joinResp := joinAdvertised(t, resp, enc, tc.sglID)
					if !joinResp.OK {
						t.Fatalf("join refused: %q, want admitted", joinResp.Error)
					}
					if joinResp.UserID != userID {
						t.Errorf("join user = %q, want %q", joinResp.UserID, userID)
					}
					if joinResp.SglID != wantSgl {
						t.Errorf("join response sgl_id = %q, want the server's %q", joinResp.SglID, wantSgl)
					}
				})
			}
		})
	}
}
