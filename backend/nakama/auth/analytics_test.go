package auth

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/analytics"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// analyticsTestKey is the cross-language test key 000102...1f.
func analyticsTestKey() []byte {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	return key
}

// capturedEvent is one XADD seen by captureWriter.
type capturedEvent struct {
	stream    string
	eventType string
	payload   string
}

// captureWriter is an analytics.Writer that records every XADD.
type captureWriter struct {
	mu     sync.Mutex
	events []capturedEvent
}

func (w *captureWriter) XAdd(_ context.Context, stream string, _ int64, eventType, payload string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.events = append(w.events, capturedEvent{stream: stream, eventType: eventType, payload: payload})
	return nil
}

func (w *captureWriter) snapshot() []capturedEvent {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]capturedEvent(nil), w.events...)
}

// blockingWriter never returns until release is closed.
type blockingWriter struct{ release chan struct{} }

func (w blockingWriter) XAdd(context.Context, string, int64, string, string) error {
	<-w.release
	return nil
}

// installAnalytics makes an enabled emitter with w the package default and
// restores the previous default when the test ends. The emitter is closed (and
// so flushed) before the default is restored.
func installAnalytics(t *testing.T, cfg analytics.Config, w analytics.Writer) *analytics.Emitter {
	t.Helper()
	var opts []analytics.Option
	if w != nil {
		opts = append(opts, analytics.WithWriter(w))
	}
	e := analytics.New(cfg, nil, opts...)
	previous := analytics.Default()
	analytics.SetDefault(e)
	t.Cleanup(func() {
		e.Close(time.Second)
		analytics.SetDefault(previous)
	})
	return e
}

func testAnalyticsConfig() analytics.Config {
	return analytics.Config{RedisAddr: "fake-redis:6379", PlayerKey: analyticsTestKey(), MaxLen: analytics.DefaultMaxLen}
}

func loginContext(userID, username string) context.Context {
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, userID) //nolint:staticcheck // Nakama uses string context keys
	return context.WithValue(ctx, runtime.RUNTIME_CTX_USERNAME, username)               //nolint:staticcheck
}

func runLoginHook(method string, ctx context.Context, nk *mockNakama, created bool, vars map[string]string) error {
	out := &api.Session{Created: created}
	if method == "device" {
		return AfterAuthenticateDevice(ctx, noopLogger{}, nil, nk, out, &api.AuthenticateDeviceRequest{
			Account: &api.AccountDevice{Id: "device-id-0123456789", Vars: vars}})
	}
	return AfterAuthenticateEmail(ctx, noopLogger{}, nil, nk, out, &api.AuthenticateEmailRequest{
		Account: &api.AccountEmail{Email: "thrall@example.com", Password: "pw-secret-123", Vars: vars}})
}

func TestAfterAuthenticateEmitsLogin(t *testing.T) {
	const (
		userID   = "3f2b8c1e-0a4d-4e6f-9b7a-1c2d3e4f5a6b"
		username = "Thrall-Warchief"
	)
	forbidden := []string{userID, username, "thrall@example.com", "device-id-0123456789", "pw-secret-123"}

	tests := []struct {
		name    string
		method  string
		created bool
	}{
		{"device new account", "device", true},
		{"device returning account", "device", false},
		{"email new account", "email", true},
		{"email returning account", "email", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := &captureWriter{}
			e := installAnalytics(t, testAnalyticsConfig(), w)
			nk := newMockNakama()

			if err := runLoginHook(tt.method, loginContext(userID, username), nk, tt.created, nil); err != nil {
				t.Fatalf("hook error = %v", err)
			}
			e.Close(2 * time.Second)

			events := w.snapshot()
			if len(events) != 1 {
				t.Fatalf("events = %d, want 1", len(events))
			}
			ev := events[0]
			if ev.stream != analytics.StreamKey || ev.eventType != analytics.TypeLogin {
				t.Errorf("stream/type = %q/%q, want %q/%q", ev.stream, ev.eventType, analytics.StreamKey, analytics.TypeLogin)
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(ev.payload), &got); err != nil {
				t.Fatalf("payload is not JSON: %v", err)
			}
			wantPlayer := analytics.PlayerID(analyticsTestKey(), userID)
			checks := map[string]any{
				"schema":         analytics.SchemaName,
				"schema_version": float64(analytics.SchemaVersion),
				"type":           analytics.TypeLogin,
				"game_id":        "cuvara",
				"player_id":      wantPlayer,
				"method":         tt.method,
				"created":        tt.created,
			}
			for field, want := range checks {
				if got[field] != want {
					t.Errorf("payload %s = %v, want %v", field, got[field], want)
				}
			}
			if id, _ := got["event_id"].(string); len(id) != 36 || id[14] != '7' {
				t.Errorf("event_id = %q, want a UUIDv7", id)
			}
			if at, _ := got["occurred_at"].(string); !strings.HasSuffix(at, "Z") || len(at) != len("2006-01-02T15:04:05.000Z") {
				t.Errorf("occurred_at = %q, want RFC 3339 UTC with milliseconds", at)
			}
			for _, bad := range forbidden {
				if strings.Contains(ev.payload, bad) {
					t.Errorf("payload %s contains forbidden value %q", ev.payload, bad)
				}
			}
			for _, field := range []string{"user_id", "username", "email", "ip", "device_id", "display_name"} {
				if _, ok := got[field]; ok {
					t.Errorf("payload has forbidden field %q", field)
				}
			}
		})
	}
}

func TestAfterAuthenticateEmitsNothingWithoutProfile(t *testing.T) {
	const userID = "3f2b8c1e-0a4d-4e6f-9b7a-1c2d3e4f5a6b"
	tests := []struct {
		name    string
		userID  string
		prepare func(*mockNakama)
		wantErr bool
	}{
		{"profile read failure", userID, func(nk *mockNakama) { nk.readErr = errStorage }, true},
		{"profile write failure", userID, func(nk *mockNakama) { nk.writeErr = errStorage }, true},
		{"missing user id", "", func(*mockNakama) {}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := &captureWriter{}
			e := installAnalytics(t, testAnalyticsConfig(), w)
			nk := newMockNakama()
			tt.prepare(nk)
			ctx := context.Background()
			if tt.userID != "" {
				ctx = loginContext(tt.userID, "Thrall")
			}

			err := runLoginHook("device", ctx, nk, true, nil)
			if tt.wantErr != (err != nil) {
				t.Fatalf("hook error = %v, wantErr %v", err, tt.wantErr)
			}
			e.Close(2 * time.Second)
			if n := len(w.snapshot()); n != 0 {
				t.Errorf("events = %d, want 0", n)
			}
			if d := e.Dropped(); d[analytics.DropNoSink] != 0 || d[analytics.DropQueueFull] != 0 {
				t.Errorf("dropped = %v, want nothing queued or dropped", d)
			}
		})
	}
}

func TestAfterAuthenticateInvalidGameEmitsNothing(t *testing.T) {
	w := &captureWriter{}
	e := installAnalytics(t, testAnalyticsConfig(), w)
	ctx := context.WithValue(hooksGameContext("cuvara,foo"), runtime.RUNTIME_CTX_USER_ID, "3f2b8c1e-0a4d-4e6f-9b7a-1c2d3e4f5a6b") //nolint:staticcheck

	err := runLoginHook("device", ctx, newMockNakama(), true, map[string]string{"game": "bar"})
	if err == nil {
		t.Fatal("hook error = nil, want a game not allowed error")
	}
	e.Close(2 * time.Second)
	if n := len(w.snapshot()); n != 0 {
		t.Errorf("events = %d, want 0", n)
	}
}

// closedTCPAddr returns a loopback address nothing listens on.
func closedTCPAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	return addr
}

// TestLoginDoesNotWaitOnAnalytics: the login hook succeeds and returns within
// 50 ms whatever the sink does (blocked writer, unreachable Redis, full queue).
func TestLoginDoesNotWaitOnAnalytics(t *testing.T) {
	const bound = 50 * time.Millisecond
	const userID = "3f2b8c1e-0a4d-4e6f-9b7a-1c2d3e4f5a6b"

	tests := []struct {
		name  string
		setup func(t *testing.T) (analytics.Config, analytics.Writer)
		n     int
	}{
		{"writer blocks forever", func(t *testing.T) (analytics.Config, analytics.Writer) {
			release := make(chan struct{})
			// Registered before installAnalytics, so it runs after the emitter
			// closes; Close does not need the writer to return.
			t.Cleanup(func() { close(release) })
			return testAnalyticsConfig(), blockingWriter{release: release}
		}, 1},
		{"redis unreachable", func(t *testing.T) (analytics.Config, analytics.Writer) {
			cfg := testAnalyticsConfig()
			cfg.RedisAddr = closedTCPAddr(t)
			return cfg, nil
		}, 1},
		{"writer blocks and queue overflows", func(t *testing.T) (analytics.Config, analytics.Writer) {
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			return testAnalyticsConfig(), blockingWriter{release: release}
		}, analytics.QueueCapacity + 50},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, w := tt.setup(t)
			installAnalytics(t, cfg, w)
			nk := newMockNakama()
			ctx := loginContext(userID, "Thrall")

			for i := 0; i < tt.n; i++ {
				start := time.Now()
				err := runLoginHook("device", ctx, nk, i == 0, nil)
				elapsed := time.Since(start)
				if err != nil {
					t.Fatalf("login %d failed: %v", i, err)
				}
				if elapsed > bound {
					t.Fatalf("login %d took %v, want <= %v", i, elapsed, bound)
				}
			}
		})
	}
}

func TestLoginWithDisabledAnalyticsSucceeds(t *testing.T) {
	e := installAnalytics(t, analytics.Config{}, nil)
	err := runLoginHook("email", loginContext("3f2b8c1e-0a4d-4e6f-9b7a-1c2d3e4f5a6b", "Thrall"), newMockNakama(), true, nil)
	if err != nil {
		t.Fatalf("hook error = %v", err)
	}
	if e.Enabled() {
		t.Fatal("emitter enabled without a Redis address or key")
	}
	if got := e.Dropped()[analytics.DropNoSink]; got != 1 {
		t.Errorf("no_sink = %d, want 1", got)
	}
}

func TestAnalyticsTestKeyIsCrossLanguageKey(t *testing.T) {
	want := "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	if got := hex.EncodeToString(analyticsTestKey()); got != want {
		t.Fatalf("test key = %s, want %s", got, want)
	}
}
