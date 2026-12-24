package purchase

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/analytics"
	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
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
func installAnalytics(t *testing.T, w analytics.Writer) *analytics.Emitter {
	t.Helper()
	cfg := analytics.Config{RedisAddr: "fake-redis:6379", PlayerKey: analyticsTestKey(), MaxLen: analytics.DefaultMaxLen}
	e := analytics.New(cfg, nil, analytics.WithWriter(w))
	previous := analytics.Default()
	analytics.SetDefault(e)
	t.Cleanup(func() {
		e.Close(time.Second)
		analytics.SetDefault(previous)
	})
	return e
}

// flush closes the emitter (publishing what is queued) and returns the events.
func flush(e *analytics.Emitter, w *captureWriter) []capturedEvent {
	e.Close(2 * time.Second)
	return w.snapshot()
}

func decodePayload(t *testing.T, ev capturedEvent) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal([]byte(ev.payload), &got); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	return got
}

// Cross-language vectors of the plan goal: key 000102...1f, store fake,
// transaction txn-0001.
const (
	vectorTx          = "txn-0001"
	vectorPurchaseRef = "dcdc60982a4277522e8d40724518fd0b"
	vectorEventID     = "5a0433a0-6a04-808a-8440-8feb9eafdb64"
	vectorUser        = "3f2b8c1e-0a4d-4e6f-9b7a-1c2d3e4f5a6b"
	vectorPlayerID    = "a4aa5484998d8bde985479ba4b235fdc"
)

func TestNewPurchaseEmitsOneEventAndReplayEmitsNone(t *testing.T) {
	resetLimiter(t)
	w := &captureWriter{}
	e := installAnalytics(t, w)
	nk := nkfake.New()
	installCatalog(t, nk, "cuvara", []econ.Entry{{ResourceID: "gold", Delta: 10}})
	ctx := session(vectorUser, "cuvara")
	payload := fakePayload(t, vectorTx, "fixture_product")

	first, err := callPurchase(t, ctx, nk, payload, fixtureNow)
	if err != nil || !first.Success || first.Replayed {
		t.Fatalf("first = %+v, %v", first, err)
	}
	replay, err := callPurchase(t, ctx, nk, payload, fixtureNow.Add(time.Second))
	if err != nil || !replay.Replayed {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	// A different user submitting the same transaction is refused: no event.
	if _, err := callPurchase(t, session("other_user", "cuvara"), nk, payload, fixtureNow.Add(2*time.Second)); err == nil {
		t.Fatal("other user's transaction was accepted")
	}

	events := flush(e, w)
	if len(events) != 1 {
		t.Fatalf("events = %d, want exactly 1 (replays and refusals emit nothing)", len(events))
	}
	ev := events[0]
	if ev.stream != analytics.StreamKey || ev.eventType != analytics.TypePurchase {
		t.Errorf("stream/type = %q/%q, want %q/%q", ev.stream, ev.eventType, analytics.StreamKey, analytics.TypePurchase)
	}
	got := decodePayload(t, ev)
	key := analyticsTestKey()
	checks := map[string]any{
		"schema":         analytics.SchemaName,
		"schema_version": float64(analytics.SchemaVersion),
		"type":           analytics.TypePurchase,
		"game_id":        "cuvara",
		"player_id":      analytics.PlayerID(key, vectorUser),
		"store":          econ.StoreFake,
		"product_id":     "fixture_product",
		"bundle_id":      "fixture_bundle",
		"environment":    econ.EnvironmentFake,
		"purchase_ref":   analytics.PurchaseRef(key, econ.StoreFake, vectorTx),
		"event_id":       analytics.PurchaseEventID(key, econ.StoreFake, vectorTx),
	}
	for field, want := range checks {
		if got[field] != want {
			t.Errorf("payload %s = %v, want %v", field, got[field], want)
		}
	}
	// The same values as the cross-language vectors.
	if got["player_id"] != vectorPlayerID || got["purchase_ref"] != vectorPurchaseRef || got["event_id"] != vectorEventID {
		t.Errorf("vectors: player_id=%v purchase_ref=%v event_id=%v, want %s %s %s",
			got["player_id"], got["purchase_ref"], got["event_id"], vectorPlayerID, vectorPurchaseRef, vectorEventID)
	}
	if at, _ := got["occurred_at"].(string); !strings.HasSuffix(at, "Z") || len(at) != len("2006-01-02T15:04:05.000Z") {
		t.Errorf("occurred_at = %q, want RFC 3339 UTC with milliseconds", at)
	}
	// Exactly the documented fields: no price, no raw transaction id, no user id.
	wantFields := []string{"schema", "schema_version", "event_id", "type", "occurred_at", "game_id", "player_id",
		"store", "product_id", "bundle_id", "environment", "purchase_ref"}
	if len(got) != len(wantFields) {
		t.Errorf("payload has %d fields, want %d: %s", len(got), len(wantFields), ev.payload)
	}
	for _, field := range wantFields {
		if _, ok := got[field]; !ok {
			t.Errorf("payload lacks field %q", field)
		}
	}
	for _, bad := range []string{vectorTx, vectorUser, "other_user", "price", "transaction_id", "user_id"} {
		if strings.Contains(ev.payload, bad) {
			t.Errorf("payload %s contains forbidden %q", ev.payload, bad)
		}
	}
}

func TestPurchaseRefusalsEmitNothing(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		ctx     func() context.Context
		catalog bool
	}{
		{"malformed payload", `bad`, func() context.Context { return session("fixture_user", "cuvara") }, true},
		{"missing receipt", `{"store":"fake"}`, func() context.Context { return session("fixture_user", "cuvara") }, true},
		{"unknown product", "", func() context.Context { return session("fixture_user", "cuvara") }, false},
		{"fake purchases disabled", "", func() context.Context {
			return context.WithValue(session("fixture_user", "cuvara"), runtime.RUNTIME_CTX_ENV,
				map[string]string{gamectx.EnvGames: "cuvara,foo"})
		}, true},
		{"no session", "", func() context.Context { return context.Background() }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetLimiter(t)
			w := &captureWriter{}
			e := installAnalytics(t, w)
			nk := nkfake.New()
			if tt.catalog {
				installCatalog(t, nk, "cuvara", []econ.Entry{{ResourceID: "gold", Delta: 10}})
			}
			payload := tt.payload
			if payload == "" {
				payload = fakePayload(t, vectorTx, "fixture_product")
			}
			if _, err := callPurchase(t, tt.ctx(), nk, payload, fixtureNow); err == nil {
				t.Fatal("purchase was accepted, want a refusal")
			}
			if n := len(flush(e, w)); n != 0 {
				t.Errorf("events = %d, want 0", n)
			}
		})
	}
}

// TestLostCommitReplyEmitsNothing: when the commit reply is lost, grant treats
// the stored purchase as a replay, so it emits nothing, now or on the retry.
func TestLostCommitReplyEmitsNothing(t *testing.T) {
	w := &captureWriter{}
	e := installAnalytics(t, w)
	nk := nkfake.New()
	installCatalog(t, nk, "cuvara", []econ.Entry{{ResourceID: "gold", Delta: 10}})
	wrapped := &lostReplyNK{NK: nk}
	validated := Validated{Store: econ.StoreFake, TransactionID: vectorTx, ProductID: "fixture_product", Environment: econ.EnvironmentFake}

	first, err := grant(context.Background(), wrapped, "cuvara", "owner", validated, fixtureNow.Unix())
	if err != nil || !first.Success || !first.Replayed {
		t.Fatalf("lost reply recovery = %+v, %v", first, err)
	}
	again, err := grant(context.Background(), wrapped, "cuvara", "owner", validated, fixtureNow.Unix()+1)
	if err != nil || !again.Replayed {
		t.Fatalf("retry = %+v, %v", again, err)
	}
	if n := len(flush(e, w)); n != 0 {
		t.Errorf("events = %d, want 0", n)
	}
}

// TestPurchaseDoesNotWaitOnAnalytics: a blocked sink never delays or fails a grant.
func TestPurchaseDoesNotWaitOnAnalytics(t *testing.T) {
	resetLimiter(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) }) // runs after the emitter closes
	installAnalytics(t, blockingWriter{release: release})
	nk := nkfake.New()
	installCatalog(t, nk, "cuvara", []econ.Entry{{ResourceID: "gold", Delta: 10}})

	start := time.Now()
	response, err := callPurchase(t, session("fixture_user", "cuvara"), nk, fakePayload(t, vectorTx, "fixture_product"), fixtureNow)
	if err != nil || !response.Success {
		t.Fatalf("purchase = %+v, %v", response, err)
	}
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("purchase took %v with a blocked analytics sink, want <= 50ms", elapsed)
	}
}
