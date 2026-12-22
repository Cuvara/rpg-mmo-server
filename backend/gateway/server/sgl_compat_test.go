package server

import (
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/duycuong/rpg-mmo/gateway/metrics"
	"github.com/duycuong/rpg-mmo/gateway/registry"
	"github.com/duycuong/rpg-mmo/gateway/session"
	"github.com/duycuong/rpg-mmo/shared/jwt"
	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/storage"
)

// End-to-end SGL compatibility at EnterWorld (gateway DESIGN.md "SGL
// compatibility at EnterWorld"): over a real gateway socket, the client's build
// decides which server it is sent to, a refusal carries the typed reason and
// the best candidate's values, and every decision is counted once.

const (
	sglCurrent = "sgl-current"
	sglOld     = "sgl-old"
)

type sglHarness struct {
	gw   *Gateway
	met  *metrics.Metrics
	logs *logSink
}

// startSglGateway starts a gateway whose registry holds servers, under policy.
func startSglGateway(t *testing.T, policy registry.CompatPolicy, servers ...storage.ServerInfo) sglHarness {
	t.Helper()
	store := storage.NewMemoryServerRegistry()
	for _, srv := range servers {
		if err := store.Register(nil, srv); err != nil {
			t.Fatalf("register %s: %v", srv.ServerID, err)
		}
	}
	met := metrics.New(prometheus.NewRegistry())
	sink := &logSink{}
	log := slog.New(slog.NewJSONHandler(sink, &slog.HandlerOptions{Level: slog.LevelDebug}))
	reg := registry.NewRegistryService(store, registry.WithCompatPolicy(policy))
	gw := New(session.NewSessionManager(storage.NewMemorySessionStore()), reg, testSecret, log,
		WithJoinTokenSecret(testSecret), WithMetrics(met))
	go func() { _ = gw.Run("127.0.0.1:0") }()
	t.Cleanup(gw.Shutdown)
	for i := 0; i < 50 && gw.Addr() == ""; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if gw.Addr() == "" {
		t.Fatal("gateway did not start in time")
	}
	return sglHarness{gw: gw, met: met, logs: sink}
}

func sglServer(id, addr, sglID, contract string) storage.ServerInfo {
	return storage.ServerInfo{
		Transport: "kcp", ServerID: id, MapID: "map_forest", Addr: addr,
		Capacity: 100, PlayerCount: 10, SglID: sglID, EngineContract: contract,
	}
}

// enterWorldBuild authenticates a fresh connection as user and sends an
// EnterWorld advertising the given build.
func (h sglHarness) enterWorldBuild(t *testing.T, user, sglID, contract string) messages.EnterWorldResponse {
	t.Helper()
	conn := dialGateway(t, h.gw)
	t.Cleanup(func() { _ = conn.Close() })
	if auth := authenticate(t, conn, user); !auth.OK {
		t.Fatalf("auth %s: %s", user, auth.Error)
	}
	return sendEnterWorldBuild(t, conn, sglID, contract)
}

func sendEnterWorldBuild(t *testing.T, conn net.Conn, sglID, contract string) messages.EnterWorldResponse {
	t.Helper()
	env, err := messages.NewEnvelope(messages.MsgEnterWorld, messages.EnterWorldRequest{
		MapID: "map_forest", SglID: sglID, EngineContract: contract,
	})
	if err != nil {
		t.Fatal(err)
	}
	sendEnvelope(t, conn, env)
	resp := readEnvelope(t, conn)
	if resp.Type != messages.MsgEnterWorldResp {
		t.Fatalf("response type = %v", resp.Type)
	}
	var ew messages.EnterWorldResponse
	if err := resp.UnmarshalPayload(&ew); err != nil {
		t.Fatal(err)
	}
	return ew
}

// assignedServer returns the sid claim of an admitted response's join token.
func assignedServer(t *testing.T, resp messages.EnterWorldResponse) string {
	t.Helper()
	if resp.Error != "" || resp.JoinToken == "" {
		t.Fatalf("enter world refused: %q (token %t)", resp.Error, resp.JoinToken != "")
	}
	claims, err := jwt.Verify(resp.JoinToken, testSecret)
	if err != nil {
		t.Fatalf("verify join token: %v", err)
	}
	return claims.ServerID
}

func (h sglHarness) compatCount(outcome string) float64 {
	return testutil.ToFloat64(h.met.SglCompatTotal.WithLabelValues(outcome))
}

// wantCounts checks every outcome series: a decision counted under the wrong
// outcome, or twice, fails here.
func (h sglHarness) wantCounts(t *testing.T, want map[string]float64) {
	t.Helper()
	for _, outcome := range []string{metrics.SglCompatMatch, metrics.SglCompatNotChecked, metrics.SglCompatMismatchRefused, metrics.SglCompatMismatchWarned} {
		if got := h.compatCount(outcome); got != want[outcome] {
			t.Errorf("gateway_sgl_compat_total{outcome=%q} = %v, want %v", outcome, got, want[outcome])
		}
	}
}

// logLines returns the records whose msg equals msg.
func (h sglHarness) logLines(t *testing.T, msg string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, rec := range h.logs.records(t) {
		if rec["msg"] == msg {
			out = append(out, rec)
		}
	}
	return out
}

const refusedLogMsg = "enter world refused: sgl compatibility"

func TestEnterWorldSglCompat_Admitted(t *testing.T) {
	for _, tc := range []struct {
		name         string
		policy       registry.CompatPolicy
		servers      []storage.ServerInfo
		sglID        string
		contract     string
		wantServer   string
		wantSglID    string
		wantContract string
		wantOutcome  string
	}{
		{
			name:    "matching client gets server values echoed",
			servers: []storage.ServerInfo{sglServer("srv1", "10.0.0.1:9000", sglCurrent, "1.4")},
			sglID:   sglCurrent, contract: "1.2",
			wantServer: "srv1", wantSglID: sglCurrent, wantContract: "1.4", wantOutcome: metrics.SglCompatMatch,
		},
		{
			// The incompatible server has the lower ServerID and the lower load:
			// both the #203 rule and least-loaded would pick it if compat were
			// ignored.
			name: "mixed fleet assigns the compatible server",
			servers: []storage.ServerInfo{
				{Transport: "kcp", ServerID: "a-old", MapID: "map_forest", Addr: "10.0.0.1:9000", Capacity: 100, PlayerCount: 1, SglID: sglOld, EngineContract: "1.2"},
				{Transport: "kcp", ServerID: "b-new", MapID: "map_forest", Addr: "10.0.0.2:9000", Capacity: 100, PlayerCount: 90, SglID: sglCurrent, EngineContract: "1.2"},
			},
			sglID: sglCurrent, contract: "1.2",
			wantServer: "b-new", wantSglID: sglCurrent, wantContract: "1.2", wantOutcome: metrics.SglCompatMatch,
		},
		{
			name:       "legacy empty client admitted by default",
			servers:    []storage.ServerInfo{sglServer("srv1", "10.0.0.1:9000", sglCurrent, "1.2")},
			wantServer: "srv1", wantSglID: sglCurrent, wantContract: "1.2", wantOutcome: metrics.SglCompatNotChecked,
		},
		{
			name:    "legacy server publishing nothing admits a new client unchecked",
			servers: []storage.ServerInfo{sglServer("srv1", "10.0.0.1:9000", "", "")},
			sglID:   sglCurrent, contract: "1.2",
			wantServer: "srv1", wantOutcome: metrics.SglCompatNotChecked,
		},
		{
			name:    "warn mode admits a mismatching client",
			policy:  registry.CompatPolicy{Mode: registry.CompatWarn},
			servers: []storage.ServerInfo{sglServer("srv1", "10.0.0.1:9000", sglOld, "1.2")},
			sglID:   sglCurrent, contract: "1.2",
			wantServer: "srv1", wantSglID: sglOld, wantContract: "1.2", wantOutcome: metrics.SglCompatMismatchWarned,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startSglGateway(t, tc.policy, tc.servers...)
			resp := h.enterWorldBuild(t, "u1", tc.sglID, tc.contract)
			if got := assignedServer(t, resp); got != tc.wantServer {
				t.Fatalf("assigned %q, want %q", got, tc.wantServer)
			}
			if resp.ServerSglID != tc.wantSglID || resp.ServerEngineContract != tc.wantContract {
				t.Fatalf("echo = (%q, %q), want (%q, %q)", resp.ServerSglID, resp.ServerEngineContract, tc.wantSglID, tc.wantContract)
			}
			h.wantCounts(t, map[string]float64{tc.wantOutcome: 1})
			if lines := h.logLines(t, refusedLogMsg); len(lines) != 0 {
				t.Fatalf("admitted join logged %d refusal lines", len(lines))
			}
			warned := h.logLines(t, "enter world admitted despite sgl mismatch (warn mode)")
			wantWarned := 0
			if tc.wantOutcome == metrics.SglCompatMismatchWarned {
				wantWarned = 1
			}
			if len(warned) != wantWarned {
				t.Fatalf("warn-mode admission lines = %d, want %d", len(warned), wantWarned)
			}
		})
	}
}

func TestEnterWorldSglCompat_Refused(t *testing.T) {
	for _, tc := range []struct {
		name         string
		policy       registry.CompatPolicy
		servers      []storage.ServerInfo
		sglID        string
		contract     string
		wantReason   string
		wantServerID string
		wantSglID    string
		wantContract string
	}{
		{
			name: "all-incompatible fleet refuses sgl_version_mismatch",
			servers: []storage.ServerInfo{
				sglServer("a-old", "10.0.0.1:9000", sglOld, "1.2"),
				sglServer("b-old", "10.0.0.2:9000", sglOld, "1.2"),
			},
			sglID: sglCurrent, contract: "1.2",
			// Best candidate by the #203 rule: lowest ServerID with room.
			wantReason: messages.ReasonSglVersionMismatch, wantServerID: "a-old", wantSglID: sglOld, wantContract: "1.2",
		},
		{
			name:    "client minor ahead refuses engine_contract_mismatch",
			servers: []storage.ServerInfo{sglServer("srv1", "10.0.0.1:9000", sglCurrent, "1.1")},
			sglID:   sglCurrent, contract: "1.2",
			wantReason: messages.ReasonEngineContractMismatch, wantServerID: "srv1", wantSglID: sglCurrent, wantContract: "1.1",
		},
		{
			name:    "major mismatch refuses engine_contract_mismatch",
			servers: []storage.ServerInfo{sglServer("srv1", "10.0.0.1:9000", sglCurrent, "2.0")},
			sglID:   sglCurrent, contract: "1.0",
			wantReason: messages.ReasonEngineContractMismatch, wantServerID: "srv1", wantSglID: sglCurrent, wantContract: "2.0",
		},
		{
			name:    "malformed client contract refuses engine_contract_mismatch",
			servers: []storage.ServerInfo{sglServer("srv1", "10.0.0.1:9000", sglCurrent, "1.2")},
			sglID:   sglCurrent, contract: "1.2.3",
			wantReason: messages.ReasonEngineContractMismatch, wantServerID: "srv1", wantSglID: sglCurrent, wantContract: "1.2",
		},
		{
			name:       "legacy empty client refused with RequireSglID",
			policy:     registry.CompatPolicy{RequireSglID: true},
			servers:    []storage.ServerInfo{sglServer("srv1", "10.0.0.1:9000", sglCurrent, "1.2")},
			wantReason: messages.ReasonSglVersionMismatch, wantServerID: "srv1", wantSglID: sglCurrent, wantContract: "1.2",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startSglGateway(t, tc.policy, tc.servers...)
			resp := h.enterWorldBuild(t, "u1", tc.sglID, tc.contract)
			if resp.Error != tc.wantReason {
				t.Fatalf("error = %q, want %q", resp.Error, tc.wantReason)
			}
			if resp.JoinToken != "" || resp.ServerAddr != "" {
				t.Fatalf("refusal carried a token or address: %+v", resp)
			}
			if resp.ServerSglID != tc.wantSglID || resp.ServerEngineContract != tc.wantContract {
				t.Fatalf("echo = (%q, %q), want (%q, %q)", resp.ServerSglID, resp.ServerEngineContract, tc.wantSglID, tc.wantContract)
			}
			h.wantCounts(t, map[string]float64{metrics.SglCompatMismatchRefused: 1})

			lines := h.logLines(t, refusedLogMsg)
			if len(lines) != 1 {
				t.Fatalf("refusal log lines = %d, want 1", len(lines))
			}
			line := lines[0]
			for key, want := range map[string]string{
				"reason":                 tc.wantReason,
				"client_sgl_id":          tc.sglID,
				"client_engine_contract": tc.contract,
				"server_id":              tc.wantServerID,
				"server_sgl_id":          tc.wantSglID,
				"server_engine_contract": tc.wantContract,
				"map":                    "map_forest",
			} {
				if got, _ := line[key].(string); got != want {
					t.Errorf("log %s = %q, want %q", key, got, want)
				}
			}
			if generic := h.logLines(t, "enter world failed"); len(generic) != 0 {
				t.Fatalf("refusal also logged %d generic failure lines", len(generic))
			}
		})
	}
}

// A refusal leaves the connection authenticated: a client that updates its
// advertised build (or a second attempt with a compatible one) on the same
// socket is admitted, and each attempt is counted once.
func TestEnterWorldSglCompat_RefusalThenCompatibleRetry(t *testing.T) {
	h := startSglGateway(t, registry.CompatPolicy{}, sglServer("srv1", "10.0.0.1:9000", sglCurrent, "1.2"))
	conn := dialGateway(t, h.gw)
	t.Cleanup(func() { _ = conn.Close() })
	if auth := authenticate(t, conn, "u1"); !auth.OK {
		t.Fatalf("auth: %s", auth.Error)
	}
	if resp := sendEnterWorldBuild(t, conn, sglOld, "1.2"); resp.Error != messages.ReasonSglVersionMismatch {
		t.Fatalf("first attempt error = %q, want %q", resp.Error, messages.ReasonSglVersionMismatch)
	}
	if got := assignedServer(t, sendEnterWorldBuild(t, conn, sglCurrent, "1.2")); got != "srv1" {
		t.Fatalf("retry assigned %q, want srv1", got)
	}
	h.wantCounts(t, map[string]float64{metrics.SglCompatMismatchRefused: 1, metrics.SglCompatMatch: 1})
}

// A client value longer than the log cap is truncated in the refusal line: the
// value is untrusted and must not let a client write arbitrary volume to logs.
func TestEnterWorldSglCompat_LogTruncatesClientValue(t *testing.T) {
	h := startSglGateway(t, registry.CompatPolicy{}, sglServer("srv1", "10.0.0.1:9000", sglCurrent, "1.2"))
	long := make([]byte, 600)
	for i := range long {
		long[i] = 'x'
	}
	if resp := h.enterWorldBuild(t, "u1", string(long), "1.2"); resp.Error != messages.ReasonSglVersionMismatch {
		t.Fatalf("error = %q, want %q", resp.Error, messages.ReasonSglVersionMismatch)
	}
	lines := h.logLines(t, refusedLogMsg)
	if len(lines) != 1 {
		t.Fatalf("refusal log lines = %d, want 1", len(lines))
	}
	got, _ := lines[0]["client_sgl_id"].(string)
	if got != registry.LogValue(string(long)) || len(got) >= len(long) {
		t.Fatalf("client_sgl_id logged %d bytes, want the %d-byte LogValue cut", len(got), len(registry.LogValue(string(long))))
	}
}
