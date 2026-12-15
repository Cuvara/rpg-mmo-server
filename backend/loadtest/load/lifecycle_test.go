package load

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/transport"
)

// Real TCP and KCP listeners keep dial and protocol timings in the exercised
// path. The response delays provide lower bounds without brittle upper bounds.
func lifecycleServers(t *testing.T, enc messages.Encoding, reject string) (string, string) {
	t.Helper()
	gw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs, err := transport.Listen(transport.KindKCP, "127.0.0.1:0")
	if err != nil {
		gw.Close()
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	serve := func(ln net.Listener, gateway bool) {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(2 * time.Second))
				r := bufio.NewReader(c)
				send := func(typ messages.MsgType, payload any) bool {
					time.Sleep(8 * time.Millisecond)
					_, err := c.Write(frames(t, enc, frame{typ, payload}))
					return err == nil
				}
				if gateway {
					if _, _, err := decodeCounted(r, nil); err != nil {
						return
					}
					if !send(messages.MsgAuthResp, messages.AuthResponse{OK: reject != "auth"}) || reject == "auth" {
						return
					}
					if _, _, err := decodeCounted(r, nil); err != nil {
						return
					}
					resp := messages.EnterWorldResponse{ServerAddr: gs.Addr().String(), Transport: transport.Gameplay, JoinToken: "test-token"}
					if reject == "enter_world" {
						resp.Error = "refused"
					}
					send(messages.MsgEnterWorldResp, resp)
				} else {
					if _, _, err := decodeCounted(r, nil); err != nil {
						return
					}
					if !send(messages.MsgJoinTokenResp, messages.JoinTokenResponse{OK: reject != "join"}) {
						return
					}
					if reject != "join" && reject != "in_world" {
						send(messages.MsgSnapshot, messages.SnapshotMessage{Full: true, Tick: 1})
					}
				}
				<-stop
			}(conn)
		}
	}
	wg.Add(2)
	go serve(gw, true)
	go serve(gs, false)
	t.Cleanup(func() { close(stop); gw.Close(); gs.Close(); wg.Wait() })
	return gw.Addr().String(), gs.Addr().String()
}

func TestLifecycleGatewayTLS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	for _, tc := range []struct {
		name     string
		insecure bool
		wantErr  bool
	}{{"verified rejects private CA", false, true}, {"explicit test trust", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			p := &player{cfg: Config{GatewayTLS: true, GatewayTLSInsecure: tc.insecure, Timeout: time.Second}}
			conn, err := p.dialGateway(server.Listener.Addr().String())
			if (err != nil) != tc.wantErr {
				t.Fatalf("dial error=%v, wantErr=%v", err, tc.wantErr)
			}
			if conn != nil {
				defer conn.Close()
				if !conn.(*tls.Conn).ConnectionState().HandshakeComplete {
					t.Fatal("dial returned before TLS handshake")
				}
			}
		})
	}
}

func TestLifecycleNetworkPhases(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mode   JoinMode
		enc    messages.Encoding
		reject string
	}{
		{"gateway proto", JoinGateway, messages.EncodingProto, ""},
		{"gateway json", JoinGateway, messages.EncodingJSON, ""},
		{"direct", JoinDirect, messages.EncodingProto, ""},
		{"gateway dial failure", JoinGateway, messages.EncodingProto, "gateway_dial"},
		{"auth rejection", JoinGateway, messages.EncodingProto, "auth"},
		{"enter rejection", JoinGateway, messages.EncodingProto, "enter_world"},
		{"join rejection", JoinGateway, messages.EncodingProto, "join"},
		{"missing snapshot", JoinGateway, messages.EncodingProto, "in_world"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gw, gs := lifecycleServers(t, tc.enc, tc.reject)
			if tc.reject == "gateway_dial" {
				gw = "invalid-address"
			}
			p := &player{cfg: Config{GatewayAddr: gw, GameServerAddr: gs, ServerID: "test", JoinTokenSecret: "secret", JoinMode: tc.mode, Encoding: tc.enc, Timeout: time.Second, TickRate: 15}, stats: newPlayerStats(0), measuring: &atomic.Bool{}}
			// No identity is known to this fixture: first snapshot fallback.
			p.beginLifecycle(false)
			err := p.gatewayHandshake()
			if err == nil {
				err = p.gameServerJoin()
			}
			if err != nil {
				p.fail("join", err)
			} else {
				ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
				_ = p.loop(ctx)
				cancel()
			}
			if p.lifecycle != nil {
				p.lifecycle.fail(p.lifecycle.phase)
				p.lifecycle = nil
			}
			p.dropSession(false)
			d := aggregateLifecycle([]*PlayerStats{p.stats}).Initial
			if tc.reject != "" {
				if d.FailuresByPhase[tc.reject] != 1 {
					t.Fatalf("failures=%v, want %s=1", d.FailuresByPhase, tc.reject)
				}
				if _, err := p.rejoin(context.Background()); err != nil {
					p.fail("rejoin", err)
				} else {
					ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
					_ = p.loop(ctx)
					cancel()
				}
				p.dropSession(false)
				all := aggregateLifecycle([]*PlayerStats{p.stats})
				if all.Initial.FailuresByPhase[tc.reject] != 1 || all.Rejoin.FailuresByPhase[tc.reject] != 1 {
					t.Fatalf("failure arms: %+v", all)
				}
				return
			}
			if d.Join.Count != 1 || d.InWorld.Count != 1 || d.LoginTotal.Count != 1 {
				t.Fatalf("incomplete lifecycle: %+v", d)
			}
			if d.Join.P50 < 8 || d.InWorld.P50 < 16 || d.LoginTotal.P50 < d.InWorld.P50 {
				t.Fatalf("response delays missing: %+v", d)
			}
			if tc.mode == JoinGateway {
				if d.GatewayDial.Count != 1 || d.Auth.Count != 1 || d.EnterWorld.Count != 1 || d.Auth.P50 < 8 || d.EnterWorld.P50 < 8 {
					t.Fatalf("gateway phases: %+v", d)
				}
			} else if d.Auth.Count != 0 || d.EnterWorld.Count != 0 || d.GatewayDial.Count != 0 {
				t.Fatalf("direct recorded gateway: %+v", d)
			}
			for i := 0; i < 2; i++ {
				if _, err := p.rejoin(context.Background()); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
				_ = p.loop(ctx)
				cancel()
				p.dropSession(false)
			}
			all := aggregateLifecycle([]*PlayerStats{p.stats})
			if all.Initial.LoginTotal.Count != 1 || all.Rejoin.LoginTotal.Count != 2 || all.Rejoin.Join.Count != 2 {
				t.Fatalf("network rejoin separation: %+v", all)
			}
		})
	}
}

func TestLifecycleInitialRejoinAndSelf(t *testing.T) {
	for _, user := range []string{"self", ""} {
		t.Run("identity="+user, func(t *testing.T) {
			p := &player{stats: newPlayerStats(0), userID: user}
			at := time.Now()
			state := messages.NewSnapshotState()
			for i := 0; i < 3; i++ {
				p.beginLifecycle(i > 0)
				p.lifecycle.started = at
				p.lifecycle.joinSent = at.Add(time.Millisecond)
				p.observeLifecycle(state, at.Add(3*time.Millisecond))
				if user != "" && p.lifecycle == nil {
					t.Fatal("completed without self")
				}
				if user != "" {
					state.Entities[user] = messages.EntitySnapshot{ID: user}
					p.observeLifecycle(state, at.Add(4*time.Millisecond))
					delete(state.Entities, user)
				}
				p.observeLifecycle(state, at.Add(5*time.Millisecond)) // duplicate must not count
			}
			d := aggregateLifecycle([]*PlayerStats{p.stats})
			if d.Initial.LoginTotal.Count != 1 || d.Rejoin.LoginTotal.Count != 2 {
				t.Fatalf("initial/rejoin not separated: %+v", d)
			}
		})
	}
}

func TestGatewayHistogramDeltas(t *testing.T) {
	before := scrapeText(`gateway_auth_duration_seconds_bucket{le="0.01",result="ok"} 10
gateway_auth_duration_seconds_bucket{le="0.1",result="ok"} 20
gateway_auth_duration_seconds_bucket{le="+Inf",result="ok"} 20`, time.Now())
	after := scrapeText(`gateway_auth_duration_seconds_bucket{le="0.01",result="ok"} 12
gateway_auth_duration_seconds_bucket{le="0.1",result="ok"} 30
gateway_auth_duration_seconds_bucket{le="+Inf",result="ok"} 30
gateway_auth_duration_seconds_bucket{le="0.01",result="fail"} 1000
gateway_auth_duration_seconds_bucket{le="0.1",result="fail"} 1000
gateway_auth_duration_seconds_bucket{le="+Inf",result="fail"} 1000`, time.Now())
	const family = "gateway_auth_duration_seconds|result=ok"
	// Delta [2,10,10]: p50=.01+(5-2)/8*.09=.04375s.
	for _, tc := range []struct {
		name          string
		before, after *Scrape
		available     bool
	}{{"ok only", before, after, true}, {"empty", before, before, false}, {"reset", after, before, false}, {"missing before", nil, after, false}, {"missing after", before, nil, false}} {
		t.Run(tc.name, func(t *testing.T) {
			d := gatewayHistogram(tc.before, tc.after, family, nil)
			if d.Available != tc.available {
				t.Fatalf("%+v", d)
			}
			if tc.available && (d.Count != 10 || math.Abs(d.P50-43.75) > .001 || math.Abs(d.P95-94.38) > .001 || math.Abs(d.P99-98.88) > .001) {
				t.Fatalf("wrong quantiles: %+v", d)
			}
			var buf bytes.Buffer
			if err := WriteJSON(&buf, []*Result{{Server: ServerStats{GatewayLifecycle: gatewayLifecycle(tc.before, tc.after, nil)}}}); err != nil {
				t.Fatalf("non-finite JSON: %v", err)
			}
		})
	}
}
