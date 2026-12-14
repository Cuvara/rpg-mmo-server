package load

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/messages"
	"github.com/duycuong/rpg-mmo/shared/transport"
	kcp "github.com/xtaci/kcp-go/v5"
)

type disconnectObservedConn struct {
	net.Conn
	onClose func()
	closed  bool
}

func (c *disconnectObservedConn) Unwrap() net.Conn { return c.Conn }
func (c *disconnectObservedConn) Close() error {
	if c.onClose != nil {
		c.onClose()
	}
	c.closed = true
	return c.Conn.Close()
}

func disconnectTestPlayer(conn net.Conn, enc messages.Encoding) *player {
	return &player{cfg: Config{Encoding: enc, Timeout: time.Second}, gsConn: conn, stats: newPlayerStats(0)}
}

// KCP has no FIN, so observe the LOCAL close directly. The UDP relay withholds
// peer ACKs until the listener has decoded the envelope. This makes the order
// deterministic even if the peer's application reader is scheduled late.
func TestDisconnectKCPLayoutAndDelivery(t *testing.T) {
	for _, method := range []string{"closeAll", "dropSession"} {
		for _, enc := range []messages.Encoding{messages.EncodingJSON, messages.EncodingProto} {
			t.Run(fmt.Sprintf("%s/%v", method, enc), func(t *testing.T) {
				ln, err := transport.Listen(transport.KindKCP, "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer ln.Close()
				serverAddr, err := net.ResolveUDPAddr("udp", ln.Addr().String())
				if err != nil {
					t.Fatal(err)
				}
				relay, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
				if err != nil {
					t.Fatal(err)
				}
				defer relay.Close()
				decoded := make(chan struct{})
				serverEnd := make(chan struct{})
				defer close(serverEnd)
				readResult := make(chan error, 1)
				go func() {
					conn, err := ln.Accept()
					if err != nil {
						readResult <- err
						close(decoded)
						return
					}
					defer conn.Close()
					_ = conn.SetReadDeadline(time.Now().Add(time.Second))
					env, _, err := decodeCounted(conn, nil)
					if err == nil && env.Type != messages.MsgDisconnect {
						err = fmt.Errorf("received type %v", env.Type)
					}
					readResult <- err
					close(decoded)
					<-serverEnd // keep the peer alive long enough to transmit its ACK
				}()
				relayDone := make(chan struct{})
				go func() {
					defer close(relayDone)
					var clientAddr *net.UDPAddr
					buf := make([]byte, 65536)
					for {
						n, from, err := relay.ReadFromUDP(buf)
						if err != nil {
							return
						}
						if from.String() == serverAddr.String() {
							select {
							case <-decoded:
							case <-time.After(time.Second):
								return
							}
							if clientAddr != nil {
								_, _ = relay.WriteToUDP(buf[:n], clientAddr)
							}
						} else {
							clientAddr = from
							_, _ = relay.WriteToUDP(buf[:n], serverAddr)
						}
					}
				}()
				conn, err := transport.DialGameplay(transport.KindKCP, relay.LocalAddr().String(), time.Second)
				if err != nil {
					t.Fatal(err)
				}
				s := conn.(*kcp.UDPSession)
				if n, ok := kcpWaitSnd(s); !ok || n != 0 {
					t.Fatalf("pinned KCP layout unresolved or nonempty: %d, %v", n, ok)
				}
				observed := &disconnectObservedConn{Conn: conn}
				observed.onClose = func() {
					select {
					case <-decoded:
					default:
						t.Error("Close observed before listener decoded MsgDisconnect")
					}
					if n, ok := kcpWaitSnd(s); !ok || n != 0 {
						t.Errorf("Close before peer ACK: pending=%d known=%v", n, ok)
					}
				}
				p := disconnectTestPlayer(observed, enc)
				if method == "closeAll" {
					p.closeAll()
				} else {
					p.dropSession(true)
				}
				if !observed.closed || p.stats.GracefulLeaves != 1 || p.stats.DisconnectSendFailures != 0 || p.stats.DisconnectAckTimeouts != 0 || p.stats.DisconnectAckUnknown != 0 {
					t.Fatalf("close=%v stats=%+v", observed.closed, p.stats)
				}
				select {
				case err := <-readResult:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(time.Second):
					t.Fatal("listener did not decode disconnect")
				}
				_ = relay.Close()
				<-relayDone
			})
		}
	}
}

func TestDisconnectBoundedWait(t *testing.T) {
	for _, method := range []string{"closeAll", "dropSession", "abrupt"} {
		t.Run(method, func(t *testing.T) {
			// An open plain UDP socket never sends KCP ACKs (and avoids ICMP errors).
			peer, err := net.ListenPacket("udp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			conn, err := transport.DialGameplay(transport.KindKCP, peer.LocalAddr().String(), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			observed := &disconnectObservedConn{Conn: conn}
			p := disconnectTestPlayer(observed, messages.EncodingProto)
			if method != "abrupt" {
				if err := p.send(conn, mustEnvelope(p.cfg.Encoding, messages.MsgInput, messages.InputMessage{Tick: 1})); err != nil {
					t.Fatal(err)
				}
				if n, ok := kcpWaitSnd(conn.(*kcp.UDPSession)); !ok || n <= 0 {
					t.Fatalf("unacknowledged send: %d known=%v", n, ok)
				}
			}
			start := time.Now()
			switch method {
			case "closeAll":
				p.closeAll()
			case "dropSession":
				p.dropSession(true)
			default:
				p.dropSession(false)
			}
			elapsed := time.Since(start)
			if !observed.closed {
				t.Fatal("connection left open")
			}
			if method == "abrupt" {
				if elapsed >= disconnectAckTimeout || p.stats.GracefulLeaves != 0 || p.stats.DisconnectAckTimeouts != 0 {
					t.Fatalf("abrupt waited or counted a graceful leave: %s %+v", elapsed, p.stats)
				}
				return
			}
			if elapsed < disconnectAckTimeout || elapsed >= 5*disconnectAckTimeout {
				t.Errorf("wait=%s, want [%s,%s)", elapsed, disconnectAckTimeout, 5*disconnectAckTimeout)
			}
			if p.stats.GracefulLeaves != 1 || p.stats.DisconnectAckTimeouts != 1 || p.stats.DisconnectSendFailures != 0 || p.stats.DisconnectAckUnknown != 0 {
				t.Fatalf("stats=%+v", p.stats)
			}
			if _, err := conn.Write([]byte{1}); err == nil {
				t.Error("closed KCP session accepted a write")
			}
		})
	}
}

type disconnectFailedConn struct{ *scriptConn }

func (c *disconnectFailedConn) Write([]byte) (int, error) { return 0, errors.New("send failed") }

func TestDisconnectNonKCPAndSendFailure(t *testing.T) {
	for _, method := range []string{"closeAll", "dropSession", "abrupt"} {
		for _, fail := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/failure=%v", method, fail), func(t *testing.T) {
				script := &scriptConn{}
				var conn net.Conn = script
				if fail {
					conn = &disconnectFailedConn{script}
				}
				observed := &disconnectObservedConn{Conn: conn}
				p := disconnectTestPlayer(observed, messages.EncodingProto)
				start := time.Now()
				switch method {
				case "closeAll":
					p.closeAll()
				case "dropSession":
					p.dropSession(true)
				default:
					p.dropSession(false)
				}
				if !observed.closed || time.Since(start) >= disconnectAckTimeout {
					t.Fatal("non-KCP close waited or left open")
				}
				wantLeaves, wantFailures := 1, 0
				if method == "abrupt" {
					wantLeaves = 0
				} else if fail {
					wantFailures = 1
				}
				if p.stats.GracefulLeaves != wantLeaves || p.stats.DisconnectSendFailures != wantFailures || p.stats.DisconnectAckTimeouts != 0 || p.stats.DisconnectAckUnknown != 0 {
					t.Fatalf("stats=%+v", p.stats)
				}
				if method == "abrupt" || fail {
					if script.out.Len() != 0 {
						t.Fatal("unexpected frame")
					}
					return
				}
				env, _, err := decodeCounted(&script.out, nil)
				if err != nil || env.Type != messages.MsgDisconnect {
					t.Fatalf("disconnect: %v %v", env.Type, err)
				}
			})
		}
	}
}

func TestDisconnectDiagnosticsReporting(t *testing.T) {
	a, b := newPlayerStats(0), newPlayerStats(0)
	a.GracefulLeaves, a.DisconnectSendFailures = 3, 1
	b.GracefulLeaves, b.DisconnectAckTimeouts, b.DisconnectAckUnknown = 4, 2, 1
	client := aggregateClients([]*PlayerStats{a, b}, 1)
	if client.GracefulLeaves != 7 || client.DisconnectSendFailures != 1 || client.DisconnectAckTimeouts != 2 || client.DisconnectAckUnknown != 1 {
		t.Fatalf("aggregate=%+v", client)
	}
	res := judgeRun(ChurnGraceful)
	res.Client = client
	j, err := JudgeChurn(res, &HoldStateLog{})
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{res, j} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{`"graceful_leaves":7`, `"disconnect_send_failures":1`, `"disconnect_ack_timeouts":2`, `"disconnect_ack_unknown":1`} {
			if !bytes.Contains(raw, []byte(field)) {
				t.Errorf("missing %s in %s", field, raw)
			}
		}
	}
	var summary, judge bytes.Buffer
	WriteSummary(&summary, []*Result{res})
	WriteChurnJudgement(&judge, j)
	for _, report := range []string{summary.String(), judge.String()} {
		for _, field := range []string{"including teardown) 7", "send failures 1", "ACK timeouts 2", "ACK unknown 1"} {
			if !strings.Contains(report, field) {
				t.Errorf("missing %q in %s", field, report)
			}
		}
	}
}
