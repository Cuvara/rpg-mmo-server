//go:build integration

package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/messages"
)

// sglIdentityConstRe matches the `Id = "..."` constant of SglIdentity.cs.
var sglIdentityConstRe = regexp.MustCompile(`\bId\s*=\s*"(sgl1-sha256:[0-9a-f]{64})"`)

// serverSglID reads the Shared.GameLogic content id the C# game server under test
// was built with straight from SglIdentity.cs, so the test never hard-codes a value
// that changes with every Shared.GameLogic edit. The path is relative to this
// package directory, like the game-server build path in buildDotnetGameServer.
func serverSglID(t *testing.T) string {
	t.Helper()
	path := filepath.Join("..", "gameserver-dotnet", "Shared.GameLogic", "SglIdentity.cs")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	m := sglIdentityConstRe.FindSubmatch(src)
	if m == nil {
		t.Fatalf("no `Id = \"sgl1-sha256:<64 hex>\"` constant found in %s", path)
	}
	return string(m[1])
}

// mismatchedSglID is a well-formed id that is not any real Shared.GameLogic content id.
var mismatchedSglID = "sgl1-sha256:" + strings.Repeat("0", 64)

// TestDotnetInterop_SglIdentity covers the ADR sgl-identity handshake over the real
// C# game server, in both encodings: a join that carries the server's own SGL id is
// admitted and the response echoes it; a join that carries a different id is refused
// with the named error sgl_version_mismatch and the response still carries the
// server's id, so the client can show both ids.
func TestDotnetInterop_SglIdentity(t *testing.T) {
	if _, err := exec.LookPath("dotnet"); err != nil {
		home, _ := os.UserHomeDir()
		if _, err := os.Stat(home + "/.dotnet/dotnet"); err != nil {
			t.Skip("dotnet not found")
		}
	}
	want := serverSglID(t)

	cases := []struct {
		name      string
		clientID  string
		wantOK    bool
		wantError string
	}{
		{"match", want, true, ""},
		{"mismatch", mismatchedSglID, false, messages.ReasonSglVersionMismatch},
	}

	for _, enc := range []messages.Encoding{messages.EncodingJSON, messages.EncodingProto} {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%s/%s", enc, tc.name), func(t *testing.T) {
				gsAddr, cleanup := startDotnetGameServer(t)
				defer cleanup()

				client, err := NewGameClient(gsAddr)
				if err != nil {
					t.Fatalf("connect to C# game server: %v", err)
				}
				defer client.Close()

				userID := "sgl-" + tc.name + "-" + enc.String()
				token, err := jwt.SignWithServer(userID, dotnetServerID, dotnetJoinTokenSecret, 5*time.Minute)
				if err != nil {
					t.Fatalf("jwt.SignWithServer: %v", err)
				}

				joinEnv, err := messages.NewEnvelopeAs(enc, messages.MsgJoinToken, messages.JoinTokenRequest{
					Token:           token,
					ProtocolVersion: messages.WireProtocolVersion,
					SglID:           tc.clientID,
				})
				if err != nil {
					t.Fatalf("build join envelope: %v", err)
				}
				if err := client.Send(joinEnv); err != nil {
					t.Fatalf("send join token: %v", err)
				}

				respEnv, err := client.Receive()
				if err != nil {
					t.Fatalf("receive join response: %v", err)
				}
				if respEnv.Type != messages.MsgJoinTokenResp {
					t.Fatalf("expected MsgJoinTokenResp, got type %d", respEnv.Type)
				}
				if respEnv.Enc != enc {
					t.Fatalf("join response encoding = %v, want %v", respEnv.Enc, enc)
				}
				var resp messages.JoinTokenResponse
				if err := respEnv.UnmarshalPayload(&resp); err != nil {
					t.Fatalf("unmarshal join response: %v", err)
				}

				if resp.OK != tc.wantOK {
					t.Fatalf("join ok = %v (error %q), want %v", resp.OK, resp.Error, tc.wantOK)
				}
				if resp.Error != tc.wantError {
					t.Fatalf("join error = %q, want %q", resp.Error, tc.wantError)
				}
				// Both outcomes carry the server's own id: the echo on success, the
				// evidence next to the refusal. Never the id the client sent.
				if resp.SglID != want {
					t.Fatalf("response sgl_id = %q, want the server's id %q (client sent %q)", resp.SglID, want, tc.clientID)
				}
			})
		}
	}
}
