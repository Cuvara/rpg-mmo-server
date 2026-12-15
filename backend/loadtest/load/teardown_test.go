package load

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/messages"
)

func TestTeardownConfig(t *testing.T) {
	for _, tc := range []struct {
		name            string
		args            []string
		mode            string
		record, invalid bool
	}{
		{"default", nil, ChurnGraceful, false, false},
		{"graceful", []string{"-teardown", "graceful"}, ChurnGraceful, true, false},
		{"abrupt", []string{"-teardown", "abrupt"}, ChurnAbrupt, true, false},
		{"invalid", []string{"-teardown", "other"}, "other", true, true},
		{"empty", []string{"-teardown", ""}, "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := LoadConfig(func(k string) string {
				if k == "JWT_SECRET" {
					return "test"
				}
				return ""
			}, tc.args)
			if (err != nil) != tc.invalid || cfg.Teardown != tc.mode || cfg.RecordTeardown != tc.record {
				t.Fatalf("cfg=%+v err=%v", cfg, err)
			}
		})
	}
}

func TestTeardownCloseAndEvidence(t *testing.T) {
	for _, mode := range []string{ChurnGraceful, ChurnAbrupt} {
		for _, enc := range []messages.Encoding{messages.EncodingJSON, messages.EncodingProto} {
			t.Run(mode+"/"+enc.String(), func(t *testing.T) {
				conn := &disconnectObservedConn{Conn: &scriptConn{in: bytes.NewReader(nil)}}
				p := disconnectTestPlayer(conn, enc)
				p.cfg.Teardown, p.cfg.RecordTeardown = mode, true
				p.userID = "bot"
				p.teardownTracker = newChurnTracker("bot")
				st := messages.NewSnapshotState()
				st.Entities["bot"] = messages.EntitySnapshot{ID: "bot", X: 1.25, Y: 2.5, HP: 7}
				p.teardownTracker.observe(st, true, 42, 0, time.Now())
				p.closeAll()
				if !conn.closed {
					t.Fatal("socket open")
				}
				raw := conn.Conn.(*scriptConn).out.Bytes()
				if mode == ChurnAbrupt && len(raw) != 0 {
					t.Fatal("abrupt sent bytes")
				}
				if mode == ChurnGraceful {
					env, _, err := decodeCounted(bytes.NewReader(raw), nil)
					if err != nil || env.Type != messages.MsgDisconnect {
						t.Fatalf("disconnect=%v err=%v", env, err)
					}
				}
				evidence := p.stats.Teardown
				if evidence.UserID != "bot" || evidence.DisconnectSent != (mode == ChurnGraceful) || evidence.LastSelf == nil || evidence.LastSelf.Tick != 42 || evidence.LastSelf.X != 1.25 || evidence.LastSelf.Y != 2.5 || evidence.LastSelf.HP != 7 {
					t.Fatalf("%+v", evidence)
				}
				at := time.Date(2026, 12, 15, 0, 0, 0, 123, time.UTC)
				data, err := json.Marshal(Result{Teardown: &TeardownStats{Mode: mode, Start: at, End: at.Add(time.Millisecond), Players: []TeardownPlayer{evidence}}})
				if err != nil {
					t.Fatal(err)
				}
				var doc struct {
					Teardown TeardownStats `json:"teardown"`
				}
				if err := json.Unmarshal(data, &doc); err != nil {
					t.Fatal(err)
				}
				if !doc.Teardown.Start.Equal(at) || doc.Teardown.Mode != mode || len(doc.Teardown.Players) != 1 {
					t.Fatal(string(data))
				}
			})
		}
	}
	data, _ := json.Marshal(Result{})
	if bytes.Contains(data, []byte(`"teardown"`)) {
		t.Fatal("default JSON gained teardown")
	}
}

func TestTeardownBarrier(t *testing.T) {
	ready, release := make(chan struct{}, 2), make(chan struct{})
	done := make(chan struct{}, 2)
	for i := 0; i < 2; i++ {
		conn := &disconnectObservedConn{Conn: &scriptConn{in: bytes.NewReader(nil)}}
		p := disconnectTestPlayer(conn, messages.EncodingProto)
		p.cfg.Teardown = ChurnAbrupt
		p.teardownReady, p.teardownRelease = ready, release
		go func() { p.closeAll(); done <- struct{}{} }()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-ready:
		case <-time.After(time.Second):
			t.Fatal("bot missed barrier")
		}
	}
	select {
	case <-done:
		t.Fatal("closed before release")
	default:
	}
	close(release)
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("bot not released")
		}
	}
}
