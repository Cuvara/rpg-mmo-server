package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/messages"
)

const testJWTSecret = "faultprobe-test-secret"

// fakeGateway imitates the gateway's framing behaviour on loopback: it decodes
// with shared/messages.Decode and closes on the first error, exactly as
// gateway/server.ClientConn.ReadLoop does, and answers MsgAuth. lenient makes it
// swallow everything and never close, which is the bug the probe must catch.
type fakeGateway struct {
	ln      net.Listener
	lenient bool
	wg      sync.WaitGroup
}

func startFakeGateway(t *testing.T, lenient bool, tlsConf *tls.Config) *fakeGateway {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if tlsConf != nil {
		ln = tls.NewListener(ln, tlsConf)
	}
	g := &fakeGateway{ln: ln, lenient: lenient}
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			g.wg.Add(1)
			go func() {
				defer g.wg.Done()
				g.serve(c)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		g.wg.Wait()
	})
	return g
}

func (g *fakeGateway) serve(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if g.lenient {
		_, _ = io.Copy(io.Discard, c)
		// Never closes on its own: holds until the client goes away.
		return
	}
	for {
		env, err := messages.Decode(c)
		if err != nil {
			return
		}
		switch env.Type {
		case messages.MsgAuth:
			var req messages.AuthRequest
			resp := messages.AuthResponse{OK: true}
			if err := env.UnmarshalPayload(&req); err != nil {
				resp = messages.AuthResponse{Error: "bad payload"}
			} else if _, err := jwt.Verify(req.Token, testJWTSecret); err != nil {
				resp = messages.AuthResponse{Error: "invalid token"}
			}
			out, _ := env.Reply(messages.MsgAuthResp, resp)
			frame, _ := messages.Encode(out)
			_, _ = c.Write(frame)
		case messages.MsgDisconnect:
			return
		}
	}
}

func testConfig(gwAddr string) Config {
	return Config{
		GatewayAddr: gwAddr, GameServerAddr: "127.0.0.1:1", ServerID: "gs-test", JoinMode: "direct",
		JWTSecret: testJWTSecret, Encoding: messages.EncodingProto,
		Timeout: 2 * time.Second, Observe: 500 * time.Millisecond, Settle: 50 * time.Millisecond,
		TruncatedHold: 200 * time.Millisecond, DatagramInterval: 10 * time.Millisecond,
		GatewayConnsPerMn: 60, KCPSessionsPerMin: 60, MetricsMatch: regexp.MustCompile(defaultMetricsMatch),
		RunID: "fp-test", Seed: 1, Quiet: true,
	}
}

func newTestProber(t *testing.T, cfg Config) *prober {
	t.Helper()
	p, err := newProber(cfg, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	// Loopback tests do not need pacing; the production pacer is covered by
	// TestPacerSpacesEvents.
	p.gwPace = newPacer(1e9)
	p.kcpPace = newPacer(1e9)
	return p
}

func runGatewayCases(t *testing.T, p *prober) map[string]CaseResult {
	t.Helper()
	out := map[string]CaseResult{}
	for _, d := range allCases() {
		if d.Hop != hopGateway {
			continue
		}
		out[d.Name] = p.runCase(context.Background(), d)
	}
	return out
}

func TestGatewayCasesAgainstStrictFake(t *testing.T) {
	g := startFakeGateway(t, false, nil)
	p := newTestProber(t, testConfig(g.ln.Addr().String()))
	for name, r := range runGatewayCases(t, p) {
		if r.Verdict != VerdictPass {
			t.Errorf("%s: verdict %s outcome %s: %s (%s)", name, r.Verdict, r.Outcome, r.Reason, r.Detail)
		}
		if !r.Health.Checked || !r.Health.OK {
			t.Errorf("%s: health %+v", name, r.Health)
		}
	}
}

// A gateway that never closes on malformed input must FAIL, or the matrix
// could not tell a working check from a missing one.
func TestGatewayCasesAgainstLenientFakeFail(t *testing.T) {
	g := startFakeGateway(t, true, nil)
	cfg := testConfig(g.ln.Addr().String())
	cfg.JWTSecret = "" // the lenient fake cannot authenticate; health is connect-only
	p := newTestProber(t, cfg)
	for _, name := range []string{"gw-bad-length-zero", "gw-bad-length-huge", "gw-garbage-body"} {
		var def caseDef
		for _, d := range allCases() {
			if d.Name == name {
				def = d
			}
		}
		r := p.runCase(context.Background(), def)
		if r.Outcome != OutcomeHeldOpen || r.Verdict != VerdictFail {
			t.Errorf("%s: outcome %s verdict %s, want held_open FAIL", name, r.Outcome, r.Verdict)
		}
	}
}

func TestGatewayGarbageAfterAuthSkipsWithoutSecret(t *testing.T) {
	g := startFakeGateway(t, false, nil)
	cfg := testConfig(g.ln.Addr().String())
	cfg.JWTSecret = ""
	p := newTestProber(t, cfg)
	for _, d := range allCases() {
		if d.Name != "gw-garbage-after-auth" {
			continue
		}
		if r := p.runCase(context.Background(), d); r.Verdict != VerdictSkipped {
			t.Fatalf("verdict %s, want SKIPPED", r.Verdict)
		}
	}
}

func selfSignedTLS(t *testing.T) *tls.Config {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MinVersion:   tls.VersionTLS12,
	}
}

func TestGatewayCasesOverTLS(t *testing.T) {
	g := startFakeGateway(t, false, selfSignedTLS(t))
	cfg := testConfig(g.ln.Addr().String())
	cfg.GatewayTLS, cfg.GatewayTLSInsecure = true, true
	p := newTestProber(t, cfg)
	for name, r := range runGatewayCases(t, p) {
		if r.Verdict != VerdictPass {
			t.Errorf("%s over TLS: verdict %s outcome %s: %s (%s)", name, r.Verdict, r.Outcome, r.Reason, r.Detail)
		}
	}
}

// Without -gateway-tls-insecure a self-signed gateway must fail the TLS
// handshake rather than be trusted silently.
func TestGatewayTLSVerifiesByDefault(t *testing.T) {
	g := startFakeGateway(t, false, selfSignedTLS(t))
	cfg := testConfig(g.ln.Addr().String())
	cfg.GatewayTLS = true
	p := newTestProber(t, cfg)
	if _, err := p.dialGateway(context.Background()); err == nil || !strings.Contains(err.Error(), "TLS handshake") {
		t.Fatalf("err = %v, want a TLS handshake failure", err)
	}
}

func TestBaselineFailureStopsTheRun(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // nothing listens there now
	cfg := testConfig(addr)
	cfg.Cases = []string{"gw-garbage-body"}
	p := newTestProber(t, cfg)
	rep, err := p.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "baseline") {
		t.Fatalf("err = %v, want a baseline failure", err)
	}
	if rep == nil || len(rep.Cases) != 0 {
		t.Fatalf("cases ran after a failed baseline: %+v", rep)
	}
}

// sendDatagrams against a silent and an echoing UDP peer on loopback.
func TestSendDatagramsClassifies(t *testing.T) {
	tests := []struct {
		name string
		echo bool
		want Outcome
	}{
		{"silent server drops", false, OutcomeDropped},
		{"replying server answered", true, OutcomeAnswered},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pc, err := net.ListenPacket("udp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer pc.Close()
			go func() {
				buf := make([]byte, 2048)
				for {
					n, from, err := pc.ReadFrom(buf)
					if err != nil {
						return
					}
					if tt.echo {
						_, _ = pc.WriteTo(buf[:n], from)
					}
				}
			}()
			cfg := testConfig("127.0.0.1:1")
			cfg.GameServerAddr = pc.LocalAddr().String()
			p := newTestProber(t, cfg)
			obs := p.kcpGarbageDatagrams(context.Background())
			if obs.Outcome != tt.want {
				t.Fatalf("outcome %s (%s), want %s", obs.Outcome, obs.Detail, tt.want)
			}
		})
	}
}

func TestRandomBytesAreSeeded(t *testing.T) {
	a := newTestProber(t, testConfig("127.0.0.1:1")).randomBytes(64)
	b := newTestProber(t, testConfig("127.0.0.1:1")).randomBytes(64)
	if !bytes.Equal(a, b) {
		t.Fatal("same -seed produced different garbage")
	}
	cfg := testConfig("127.0.0.1:1")
	cfg.Seed = 2
	if bytes.Equal(a, newTestProber(t, cfg).randomBytes(64)) {
		t.Fatal("different -seed produced the same garbage")
	}
}

func TestRealMainList(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := realMain(context.Background(), []string{"-list"}, func(string) string { return "" }, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	for _, d := range allCases() {
		if !strings.Contains(out.String(), d.Name) {
			t.Errorf("-list does not mention %s", d.Name)
		}
	}
	if code := realMain(context.Background(), []string{"-cases", "nope"}, func(string) string { return "" }, &out, &errOut); code != 1 {
		t.Fatalf("bad flags exit %d, want 1", code)
	}
}
