package moderation

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testKey = "s3cret-key"

// rpcCall is one decoded request the fake Nakama received.
type rpcCall struct {
	path    string
	key     string
	payload map[string]any
}

// fakeNakama serves /v2/rpc/<id>?http_key=... with a fixed status and body.
// reply is the inner JSON document; it is wrapped in {"payload":...} on 2xx.
func fakeNakama(t *testing.T, status int, reply string, calls *[]rpcCall) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var inner string
		if err := json.Unmarshal(raw, &inner); err != nil {
			t.Errorf("request body is not a JSON string: %s", raw)
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(inner), &payload); err != nil {
			t.Errorf("inner payload is not a JSON object: %s", inner)
		}
		if calls != nil {
			*calls = append(*calls, rpcCall{path: r.URL.Path, key: r.URL.Query().Get("http_key"), payload: payload})
		}
		w.WriteHeader(status)
		if status >= 200 && status <= 299 {
			body, _ := json.Marshal(map[string]string{"payload": reply})
			_, _ = w.Write(body)
			return
		}
		_, _ = w.Write([]byte(reply))
	}))
}

func newTestClient(t *testing.T, url string) *Client {
	t.Helper()
	c, err := NewClient(url, testKey, "", time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

func TestCheckAndBanned(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		reply      string
		game       string
		wantGame   string
		wantBanned bool
		wantErr    bool
		wantRPCErr int
	}{
		{name: "banned", status: 200, reply: `{"banned":true,"game_banned":true,"ban_until":99}`, game: "g2", wantGame: "g2", wantBanned: true},
		{name: "account banned", status: 200, reply: `{"banned":true,"account_banned":true}`, game: "", wantGame: "cuvara", wantBanned: true},
		{name: "not banned, only muted", status: 200, reply: `{"banned":false,"muted":true,"mute_until":5}`, game: "cuvara", wantGame: "cuvara"},
		{name: "internal error", status: 500, reply: `{"code":13,"message":"storage"}`, wantGame: "cuvara", wantErr: true, wantRPCErr: 500},
		{name: "unauthorized", status: 401, reply: `{"code":16,"message":"bad key"}`, wantGame: "cuvara", wantErr: true, wantRPCErr: 401},
		{name: "garbage payload", status: 200, reply: `not json`, wantGame: "cuvara", wantErr: true},
		{name: "empty payload", status: 200, reply: ``, wantGame: "cuvara", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls []rpcCall
			srv := fakeNakama(t, tt.status, tt.reply, &calls)
			defer srv.Close()
			c := newTestClient(t, srv.URL+"/")

			banned, err := c.Banned(context.Background(), tt.game, "u1")
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if banned != tt.wantBanned {
				t.Fatalf("banned = %v, want %v", banned, tt.wantBanned)
			}
			if tt.wantRPCErr != 0 {
				rpcErr, ok := errors.AsType[*RPCError](err)
				if !ok || rpcErr.Status != tt.wantRPCErr {
					t.Fatalf("err = %v, want RPCError status %d", err, tt.wantRPCErr)
				}
			}
			if err != nil && strings.Contains(err.Error(), testKey) {
				t.Fatalf("error leaks the HTTP key: %v", err)
			}
			if len(calls) != 1 {
				t.Fatalf("calls = %d, want 1", len(calls))
			}
			call := calls[0]
			if call.path != "/v2/rpc/moderation_check" || call.key != testKey {
				t.Fatalf("call = %s key %q", call.path, call.key)
			}
			if call.payload["user_id"] != "u1" || call.payload["game_id"] != tt.wantGame {
				t.Fatalf("payload = %v, want user u1 game %s", call.payload, tt.wantGame)
			}
		})
	}
}

func TestCheckStatusFields(t *testing.T) {
	srv := fakeNakama(t, 200, `{"banned":true,"game_banned":false,"account_banned":true,"muted":true,`+
		`"ban_until":10,"game_ban_until":0,"account_ban_until":10,"mute_until":7}`, nil)
	defer srv.Close()
	got, err := newTestClient(t, srv.URL).Check(context.Background(), "", "u1")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	want := Status{Banned: true, AccountBanned: true, Muted: true, BanUntil: 10, AccountBanUntil: 10, MuteUntil: 7}
	if got != want {
		t.Fatalf("status = %+v, want %+v", got, want)
	}
}

func TestCheckEmptyUserRefusedLocally(t *testing.T) {
	var calls []rpcCall
	srv := fakeNakama(t, 200, `{"banned":false}`, &calls)
	defer srv.Close()
	if _, err := newTestClient(t, srv.URL).Check(context.Background(), "", ""); err == nil {
		t.Fatal("empty user id accepted")
	}
	if len(calls) != 0 {
		t.Fatalf("calls = %d, want 0", len(calls))
	}
}

func TestCheckHonoursContextDeadline(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	c, err := NewClient(srv.URL, testKey, "", 10*time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = c.Banned(ctx, "", "u1")
	if err == nil {
		t.Fatal("timed-out check returned no error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded in the chain", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("check took %v, the context deadline was not honoured", elapsed)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Fatalf("error leaks the HTTP key: %v", err)
	}
}

func TestClientTimeoutIsAnError(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	c, err := NewClient(srv.URL, testKey, "", 50*time.Millisecond)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if _, err := c.Events(context.Background(), ScopeGame, "", "", 0); err == nil {
		t.Fatal("client timeout returned no error")
	} else if strings.Contains(err.Error(), testKey) {
		t.Fatalf("error leaks the HTTP key: %v", err)
	}
}

func TestEvents(t *testing.T) {
	reply := `{"events":[{"seq":1000,"event_id":"00000000000000001000-0000000a","kind":"ban","user_id":"u1",` +
		`"scope":"account","until":253402300799,"created_at":1}],"cursor":"00000000000000001000-0000000a"}`
	tests := []struct {
		name      string
		scope     string
		game      string
		cursor    string
		limit     int
		reply     string
		wantGame  string
		wantCount int
		wantErr   bool
		wantCalls int
	}{
		{name: "account page", scope: ScopeAccount, game: "", cursor: zeroCursor, limit: 50, reply: reply, wantGame: "cuvara", wantCount: 1, wantCalls: 1},
		{name: "game newest", scope: ScopeGame, game: "g2", cursor: "", limit: 0, reply: `{"events":[],"cursor":""}`, wantGame: "g2", wantCalls: 1},
		{name: "null events", scope: ScopeGame, game: "g2", reply: `{"events":null,"cursor":""}`, wantGame: "g2", wantCalls: 1},
		{name: "unknown scope", scope: "guild", wantErr: true},
		{name: "limit too large", scope: ScopeGame, limit: MaxEventsLimit + 1, wantErr: true},
		{name: "negative limit", scope: ScopeGame, limit: -1, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls []rpcCall
			srv := fakeNakama(t, 200, tt.reply, &calls)
			defer srv.Close()
			page, err := newTestClient(t, srv.URL).Events(context.Background(), tt.scope, tt.game, tt.cursor, tt.limit)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if len(calls) != tt.wantCalls {
				t.Fatalf("calls = %d, want %d", len(calls), tt.wantCalls)
			}
			if tt.wantErr {
				return
			}
			if page.Events == nil || len(page.Events) != tt.wantCount {
				t.Fatalf("events = %v, want %d", page.Events, tt.wantCount)
			}
			call := calls[0]
			if call.path != "/v2/rpc/moderation_events" {
				t.Fatalf("path = %s", call.path)
			}
			if call.payload["scope"] != tt.scope || call.payload["game_id"] != tt.wantGame ||
				call.payload["cursor"] != tt.cursor || call.payload["limit"] != float64(tt.limit) {
				t.Fatalf("payload = %v", call.payload)
			}
			if tt.wantCount > 0 {
				e := page.Events[0]
				if e.Seq != 1000 || e.Kind != KindBan || e.UserID != "u1" || e.Scope != ScopeAccount || page.Cursor != e.EventID {
					t.Fatalf("page = %+v", page)
				}
			}
		})
	}
}

func TestNewClientTLSRules(t *testing.T) {
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"payload":"{\"banned\":true}"}`))
	}))
	defer tlsSrv.Close()

	dir := t.TempDir()
	pinPath := filepath.Join(dir, "nakama.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsSrv.Certificate().Raw})
	if err := os.WriteFile(pinPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	notPEM := filepath.Join(dir, "garbage.pem")
	if err := os.WriteFile(notPEM, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		url     string
		key     string
		pin     string
		wantErr bool
	}{
		{name: "https without pin refused", url: "https://nakama:7350", key: testKey, wantErr: true},
		{name: "pin on http refused", url: "http://nakama:7350", key: testKey, pin: pinPath, wantErr: true},
		{name: "missing pin file", url: "https://nakama:7350", key: testKey, pin: filepath.Join(dir, "absent.pem"), wantErr: true},
		{name: "pin not PEM", url: "https://nakama:7350", key: testKey, pin: notPEM, wantErr: true},
		{name: "empty url", url: "", key: testKey, wantErr: true},
		{name: "empty key", url: "http://nakama:7350", key: "", wantErr: true},
		{name: "plain http", url: "http://nakama:7350", key: testKey},
		{name: "https with pin", url: tlsSrv.URL, key: testKey, pin: pinPath},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := NewClient(tt.url, tt.key, tt.pin, time.Second)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && tt.key != "" && strings.Contains(err.Error(), tt.key) {
				t.Fatalf("error leaks the HTTP key: %v", err)
			}
			if tt.url == tlsSrv.URL && err == nil {
				banned, err := c.Banned(context.Background(), "", "u1")
				if err != nil || !banned {
					t.Fatalf("pinned call: banned=%v err=%v", banned, err)
				}
			}
		})
	}
}

func TestHTTPSClientPinsRootCAs(t *testing.T) {
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer tlsSrv.Close()
	pinPath := filepath.Join(t.TempDir(), "pin.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsSrv.Certificate().Raw})
	if err := os.WriteFile(pinPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient(tlsSrv.URL, testKey, pinPath, time.Second)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	transport, ok := c.client.Transport.(*http.Transport)
	if !ok || transport.TLSClientConfig == nil || transport.TLSClientConfig.RootCAs == nil {
		t.Fatal("https client does not pin RootCAs")
	}
	if transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("https client skips verification")
	}
}
