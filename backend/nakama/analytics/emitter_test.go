package analytics

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/heroiclabs/nakama-common/runtime"
)

// callerBound is the longest a Login or Purchase may take on the caller's
// goroutine in these tests, whatever Redis does.
const callerBound = 10 * time.Millisecond

// testLogger records Warn lines.
type testLogger struct {
	mu    sync.Mutex
	warns []string
}

func (l *testLogger) Debug(string, ...any) {}
func (l *testLogger) Info(string, ...any)  {}
func (l *testLogger) Warn(format string, v ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.warns = append(l.warns, fmt.Sprintf(format, v...))
}
func (l *testLogger) Error(string, ...any)                     {}
func (l *testLogger) WithField(string, any) runtime.Logger     { return l }
func (l *testLogger) WithFields(map[string]any) runtime.Logger { return l }
func (l *testLogger) Fields() map[string]any                   { return nil }
func (l *testLogger) Warnings() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.warns...)
}

func enabledConfig(addr string) Config {
	return Config{RedisAddr: addr, PlayerKey: vectorKey(), MaxLen: DefaultMaxLen}
}

// waitFor polls cond until it is true or the timeout passes.
func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for %s", timeout, what)
}

// timed runs f and returns its duration.
func timed(f func()) time.Duration {
	start := time.Now()
	f()
	return time.Since(start)
}

func TestEmitterEndToEndMiniredis(t *testing.T) {
	mr := miniredis.RunT(t)
	e := New(enabledConfig(mr.Addr()), &testLogger{})
	e.Login("", testUserID, "device", true)
	e.Purchase("", testUserID, "fake", "gems_small", "bundle_1", "fake", testTxnID)
	e.Close(5 * time.Second)

	entries, err := mr.Stream(StreamKey)
	if err != nil {
		t.Fatalf("Stream(%s): %v", StreamKey, err)
	}
	if len(entries) != 2 {
		t.Fatalf("stream has %d entries, want 2", len(entries))
	}
	tests := []struct {
		idx      int
		wantType string
		raw      []string
	}{
		{0, TypeLogin, []string{testUserID}},
		{1, TypePurchase, []string{testUserID, testTxnID}},
	}
	for _, tt := range tests {
		t.Run(tt.wantType, func(t *testing.T) {
			v := entries[tt.idx].Values
			if len(v) != 4 || v[0] != "type" || v[1] != tt.wantType || v[2] != "payload" {
				t.Fatalf("entry fields = %v, want [type %s payload <json>]", v, tt.wantType)
			}
			m := decodeObject(t, v[3])
			if m["type"] != tt.wantType || m["player_id"] != "a4aa5484998d8bde985479ba4b235fdc" {
				t.Fatalf("payload = %s", v[3])
			}
			assertNoForbidden(t, v[3], tt.raw...)
		})
	}
	if got := e.Published(); got != 2 {
		t.Fatalf("Published() = %d, want 2", got)
	}
	for reason, n := range e.Dropped() {
		if n != 0 {
			t.Fatalf("Dropped()[%s] = %d, want 0", reason, n)
		}
	}
}

func TestEmitterMaxLenTrims(t *testing.T) {
	mr := miniredis.RunT(t)
	cfg := enabledConfig(mr.Addr())
	cfg.MaxLen = 3
	e := New(cfg, nil)
	for i := range 5 {
		e.Login("", fmt.Sprintf("user-%d", i), "device", false)
	}
	e.Close(5 * time.Second)

	if got := e.Published(); got != 5 {
		t.Fatalf("Published() = %d, want 5", got)
	}
	entries, err := mr.Stream(StreamKey)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("stream length = %d, want 3 after MAXLEN ~ 3", len(entries))
	}
	// The newest three are kept.
	last := decodeObject(t, entries[2].Values[3])
	if last["player_id"] != PlayerID(vectorKey(), "user-4") {
		t.Fatalf("last entry is not user-4: %v", last)
	}
}

func TestEmitterRedisAuth(t *testing.T) {
	mr := miniredis.RunT(t)
	mr.RequireAuth("pw")

	tests := []struct {
		name          string
		password      string
		wantPublished uint64
		wantFailed    uint64
	}{
		{"right password", "pw", 1, 0},
		{"wrong password", "nope", 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := enabledConfig(mr.Addr())
			cfg.RedisPassword = tt.password
			log := &testLogger{}
			e := New(cfg, log)
			e.Login("", "u", "device", false)
			e.Close(5 * time.Second)
			if e.Published() != tt.wantPublished || e.Dropped()[DropPublishFailed] != tt.wantFailed {
				t.Fatalf("published %d failed %d, want %d %d",
					e.Published(), e.Dropped()[DropPublishFailed], tt.wantPublished, tt.wantFailed)
			}
			for _, w := range log.Warnings() {
				if strings.Contains(w, tt.password) {
					t.Fatalf("warning leaks the password: %s", w)
				}
			}
		})
	}
}

// closedAddr returns the address of a listener that is already closed.
func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

// silentAddr starts a listener that accepts connections, reads and never
// answers. It returns the address.
func silentAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var wg sync.WaitGroup
	var conns sync.Map
	t.Cleanup(func() {
		_ = ln.Close()
		conns.Range(func(k, _ any) bool { _ = k.(net.Conn).Close(); return true })
		wg.Wait()
	})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Store(c, struct{}{})
			wg.Add(1)
			go func() {
				defer wg.Done()
				buf := make([]byte, 4096)
				for {
					if _, err := c.Read(buf); err != nil {
						return
					}
				}
			}()
		}
	}()
	return ln.Addr().String()
}

func TestLoginBoundedWhenRedisUnavailable(t *testing.T) {
	tests := []struct {
		name string
		addr func(t *testing.T) string
		// minDrain is the least time the drain must have spent before it
		// counts publish_failed: proof that the network bound, not a fast path,
		// ended the attempts.
		minDrain time.Duration
	}{
		{name: "redis down", addr: closedAddr},
		{name: "redis slow", addr: silentAddr, minDrain: publishAttempts * CommandTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := &testLogger{}
			e := New(enabledConfig(tt.addr(t)), log)
			defer e.Close(time.Second)

			start := time.Now()
			if d := timed(func() { e.Login("", testUserID, "device", true) }); d > callerBound {
				t.Fatalf("Login took %s, want under %s", d, callerBound)
			}
			if d := timed(func() {
				e.Purchase("", testUserID, "fake", "p", "b", "fake", testTxnID)
			}); d > callerBound {
				t.Fatalf("Purchase took %s, want under %s", d, callerBound)
			}

			// Worst case per event: 3 x (dial 500 ms + command 500 ms) + 150 ms.
			waitFor(t, 15*time.Second, "publish_failed = 2", func() bool {
				return e.Dropped()[DropPublishFailed] == 2
			})
			if tt.minDrain > 0 {
				if d := time.Since(start); d < tt.minDrain {
					t.Fatalf("drain gave up after %s, want at least %s (deadline-bound)", d, tt.minDrain)
				}
			}
			if e.Published() != 0 {
				t.Fatalf("Published() = %d, want 0", e.Published())
			}
			w := log.Warnings()
			if len(w) != 1 {
				t.Fatalf("got %d warnings, want exactly 1 (rate limited): %v", len(w), w)
			}
			if strings.Contains(w[0], testUserID) || strings.Contains(w[0], validKeyHex) || strings.Contains(w[0], "player_id") {
				t.Fatalf("warning leaks payload or key: %s", w[0])
			}
		})
	}
}

// blockingWriter blocks every XAdd until release is closed and records what
// it was given.
type blockingWriter struct {
	started chan struct{} // receives one value per XAdd entry
	release chan struct{}
	mu      sync.Mutex
	got     []string
}

func (w *blockingWriter) XAdd(ctx context.Context, _ string, _ int64, _, payload string) error {
	w.started <- struct{}{}
	select {
	case <-w.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	w.mu.Lock()
	w.got = append(w.got, payload)
	w.mu.Unlock()
	return nil
}

func (w *blockingWriter) payloads() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.got...)
}

func TestQueueFullDropsOldest(t *testing.T) {
	const capacity = 4
	w := &blockingWriter{started: make(chan struct{}, 100), release: make(chan struct{})}
	e := New(enabledConfig("unused:0"), nil, WithWriter(w), WithQueueCapacity(capacity))

	// Event 0 is taken by the drain and blocks in XAdd.
	e.Login("", "user-0", "device", false)
	select {
	case <-w.started:
	case <-time.After(5 * time.Second):
		t.Fatal("drain did not start the first XAdd")
	}
	// Events 1..4 fill the queue; 5 and 6 each push out the oldest.
	for i := 1; i <= capacity+2; i++ {
		if d := timed(func() { e.Login("", fmt.Sprintf("user-%d", i), "device", false) }); d > callerBound {
			t.Fatalf("Login with a full queue took %s, want under %s", d, callerBound)
		}
	}
	if got := e.Dropped()[DropQueueFull]; got != 2 {
		t.Fatalf("queue_full = %d, want 2", got)
	}

	close(w.release)
	e.Close(5 * time.Second)

	wantUsers := []string{"user-0", "user-3", "user-4", "user-5", "user-6"}
	got := w.payloads()
	if len(got) != len(wantUsers) {
		t.Fatalf("writer got %d events, want %d", len(got), len(wantUsers))
	}
	for i, u := range wantUsers {
		if m := decodeObject(t, got[i]); m["player_id"] != PlayerID(vectorKey(), u) {
			t.Fatalf("event %d is not %s", i, u)
		}
	}
	if e.Published() != uint64(len(wantUsers)) {
		t.Fatalf("Published() = %d, want %d", e.Published(), len(wantUsers))
	}
}

func TestCloseTimeoutCountsQueued(t *testing.T) {
	w := &blockingWriter{started: make(chan struct{}, 100), release: make(chan struct{})}
	e := New(enabledConfig("unused:0"), nil, WithWriter(w))
	e.Login("", "a", "device", false)
	<-w.started
	e.Login("", "b", "device", false)
	e.Login("", "c", "device", false)

	if d := timed(func() { e.Close(50 * time.Millisecond) }); d > time.Second {
		t.Fatalf("Close took %s with a stuck writer, want about 50ms", d)
	}
	// The in-flight event is cancelled and both queued events are counted.
	waitFor(t, 5*time.Second, "publish_failed = 3", func() bool {
		return e.Dropped()[DropPublishFailed] == 3
	})
	// After Close every event is no_sink.
	e.Login("", "d", "device", false)
	if got := e.Dropped()[DropNoSink]; got != 1 {
		t.Fatalf("no_sink after Close = %d, want 1", got)
	}
}

func TestDisabledEmitter(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
	}{
		{"no address", Config{PlayerKey: vectorKey()}},
		{"no key", Config{RedisAddr: "127.0.0.1:1"}},
		{"empty", Config{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := New(tt.cfg, nil)
			if e.Enabled() {
				t.Fatal("Enabled() = true, want false")
			}
			if e.queue != nil || e.done != nil || e.writer != nil {
				t.Fatal("disabled emitter created a queue, a drain goroutine or a writer")
			}
			e.Login("", "u", "device", false)
			e.Purchase("", "u", "fake", "p", "b", "fake", "t")
			if got := e.Dropped()[DropNoSink]; got != 2 {
				t.Fatalf("no_sink = %d, want 2", got)
			}
			if e.Published() != 0 {
				t.Fatalf("Published() = %d, want 0", e.Published())
			}
			e.Close(time.Second) // must not panic or block
		})
	}
}

func TestDroppedHasAllReasons(t *testing.T) {
	d := New(Config{}, nil).Dropped()
	for _, k := range []string{DropNoSink, DropQueueFull, DropPublishFailed, DropEncodeFailed} {
		if _, ok := d[k]; !ok {
			t.Fatalf("Dropped() lacks %q", k)
		}
	}
	if len(d) != 4 {
		t.Fatalf("Dropped() has %d keys, want 4", len(d))
	}
}

func TestDefaultEmitter(t *testing.T) {
	t.Cleanup(func() { SetDefault(nil) })

	SetDefault(nil)
	noop := Default()
	if noop == nil || noop.Enabled() {
		t.Fatal("Default() without SetDefault must be a disabled emitter")
	}
	before := noop.Dropped()[DropNoSink]
	noop.Login("", "u", "device", false)
	if got := noop.Dropped()[DropNoSink]; got != before+1 {
		t.Fatalf("no-op default no_sink = %d, want %d", got, before+1)
	}

	mine := New(Config{}, nil)
	SetDefault(mine)
	if Default() != mine {
		t.Fatal("Default() did not return the emitter set by SetDefault")
	}

	// Concurrent use under -race.
	var wg sync.WaitGroup
	var calls atomic.Int64
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 100 {
				Default().Login("", "u", "device", false)
				calls.Add(1)
				if j%25 == 0 {
					SetDefault(mine)
				}
			}
		}()
	}
	wg.Wait()
	if got := mine.Dropped()[DropNoSink]; got != uint64(calls.Load()) {
		t.Fatalf("no_sink = %d, want %d", got, calls.Load())
	}
}

func TestPurchaseEventIDStableAcrossEmits(t *testing.T) {
	mr := miniredis.RunT(t)
	e := New(enabledConfig(mr.Addr()), nil)
	e.Purchase("", testUserID, "fake", "p", "b", "fake", testTxnID)
	e.Purchase("", testUserID, "fake", "p", "b", "fake", testTxnID)
	e.Close(5 * time.Second)
	entries, err := mr.Stream(StreamKey)
	if err != nil || len(entries) != 2 {
		t.Fatalf("Stream: %d entries, err %v", len(entries), err)
	}
	a, b := decodeObject(t, entries[0].Values[3]), decodeObject(t, entries[1].Values[3])
	if a["event_id"] != b["event_id"] || a["event_id"] != "5a0433a0-6a04-808a-8440-8feb9eafdb64" {
		t.Fatalf("event ids %v / %v, want both the plan vector", a["event_id"], b["event_id"])
	}
}
