package analytics

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

const (
	testUserID = "3f2b8c1e-0a4d-4e6f-9b7a-1c2d3e4f5a6b"
	testTxnID  = "txn-0001"
)

func TestFormatOccurredAt(t *testing.T) {
	plus7 := time.FixedZone("+07", 7*3600)
	tests := []struct {
		name string
		in   time.Time
		want string
	}{
		{"utc millis", time.Date(2026, 12, 23, 1, 2, 3, 4_000_000, time.UTC), "2026-12-23T01:02:03.004Z"},
		{"zero fraction keeps three digits", time.Date(2026, 12, 23, 1, 2, 3, 0, time.UTC), "2026-12-23T01:02:03.000Z"},
		{"sub-millisecond truncated", time.Date(2026, 12, 23, 1, 2, 3, 4_999_999, time.UTC), "2026-12-23T01:02:03.004Z"},
		{"non-UTC zone converted", time.Date(2026, 12, 23, 8, 2, 3, 4_000_000, plus7), "2026-12-23T01:02:03.004Z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatOccurredAt(tt.in); got != tt.want {
				t.Fatalf("formatOccurredAt() = %s, want %s", got, tt.want)
			}
			if _, err := time.Parse(time.RFC3339Nano, tt.want); err != nil {
				t.Fatalf("not RFC 3339: %v", err)
			}
		})
	}
}

func TestUUIDv7(t *testing.T) {
	now := time.UnixMilli(1_766_451_723_004) // fixed ms
	id, err := newUUIDv7(now)
	if err != nil {
		t.Fatalf("newUUIDv7: %v", err)
	}
	if !uuidRe.MatchString(id) {
		t.Fatalf("%q is not a lowercase UUID", id)
	}
	if id[14] != '7' {
		t.Fatalf("version nibble = %c, want 7", id[14])
	}
	if v := id[19]; v != '8' && v != '9' && v != 'a' && v != 'b' {
		t.Fatalf("variant nibble = %c, want 8..b (variant 10)", v)
	}
	// The first 48 bits are the Unix milliseconds, big-endian.
	tsHex := strings.ReplaceAll(id[:13], "-", "")
	ts, err := hex.DecodeString(tsHex)
	if err != nil {
		t.Fatalf("decode timestamp: %v", err)
	}
	var ms int64
	for _, b := range ts {
		ms = ms<<8 | int64(b)
	}
	if ms != now.UnixMilli() {
		t.Fatalf("timestamp = %d, want %d", ms, now.UnixMilli())
	}

	// Two ids from the same instant differ (random part).
	id2, _ := newUUIDv7(now)
	if id == id2 {
		t.Fatal("two UUIDv7 at the same instant are equal")
	}

	// Ids from increasing milliseconds sort in time order as strings.
	var ids []string
	base := time.UnixMilli(1_766_451_723_000)
	for i := range 50 {
		s, err := newUUIDv7(base.Add(time.Duration(i) * time.Millisecond))
		if err != nil {
			t.Fatalf("newUUIDv7: %v", err)
		}
		ids = append(ids, s)
	}
	if !sort.StringsAreSorted(ids) {
		t.Fatal("UUIDv7 ids of increasing milliseconds are not sorted")
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("no entropy") }

func TestUUIDv7EntropyError(t *testing.T) {
	if _, err := uuidV7From(time.Now(), errReader{}); err == nil {
		t.Fatal("uuidV7From with a failing reader returned no error")
	}
	// Fixed entropy: the bits outside version/variant come from the reader.
	id, err := uuidV7From(time.UnixMilli(0), bytes.NewReader(bytes.Repeat([]byte{0xff}, 10)))
	if err != nil {
		t.Fatalf("uuidV7From: %v", err)
	}
	if want := "00000000-0000-7fff-bfff-ffffffffffff"; id != want {
		t.Fatalf("uuidV7From = %s, want %s", id, want)
	}
}

// decodeObject unmarshals a JSON object payload.
func decodeObject(t *testing.T, payload string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(payload), &m); err != nil {
		t.Fatalf("payload is not a JSON object: %v", err)
	}
	return m
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// jsonKeyOrder returns the top-level keys of a JSON object in document order.
func jsonKeyOrder(t *testing.T, payload string) []string {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(payload))
	if _, err := dec.Token(); err != nil {
		t.Fatalf("token: %v", err)
	}
	var keys []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			t.Fatalf("token: %v", err)
		}
		keys = append(keys, tok.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			t.Fatalf("value: %v", err)
		}
	}
	return keys
}

func TestEnvelopeFieldSets(t *testing.T) {
	key := vectorKey()
	now := time.Date(2026, 12, 23, 1, 2, 3, 4_000_000, time.UTC)

	login, err := encodeLogin(key, now, "", testUserID, "device", false)
	if err != nil {
		t.Fatalf("encodeLogin: %v", err)
	}
	purchase, err := encodePurchase(key, now, "othergame", testUserID, "fake", "gems_small", "bundle_1", "fake", testTxnID)
	if err != nil {
		t.Fatalf("encodePurchase: %v", err)
	}

	envelopeOrder := []string{"schema", "schema_version", "event_id", "type", "occurred_at", "game_id", "player_id"}
	tests := []struct {
		name      string
		payload   string
		wantOrder []string
		check     func(t *testing.T, m map[string]any)
	}{
		{
			name:      "login",
			payload:   login,
			wantOrder: append(append([]string{}, envelopeOrder...), "method", "created"),
			check: func(t *testing.T, m map[string]any) {
				if m["type"] != "login" || m["method"] != "device" || m["created"] != false {
					t.Fatalf("login fields wrong: %v", m)
				}
				if m["game_id"] != "cuvara" {
					t.Fatalf("game_id = %v, want the default game cuvara", m["game_id"])
				}
				id, _ := m["event_id"].(string)
				if !uuidRe.MatchString(id) || id[14] != '7' {
					t.Fatalf("login event_id %q is not a UUIDv7", id)
				}
			},
		},
		{
			name:      "purchase",
			payload:   purchase,
			wantOrder: append(append([]string{}, envelopeOrder...), "store", "product_id", "bundle_id", "environment", "purchase_ref"),
			check: func(t *testing.T, m map[string]any) {
				if m["type"] != "purchase" || m["store"] != "fake" || m["product_id"] != "gems_small" ||
					m["bundle_id"] != "bundle_1" || m["environment"] != "fake" {
					t.Fatalf("purchase fields wrong: %v", m)
				}
				if m["game_id"] != "othergame" {
					t.Fatalf("game_id = %v, want othergame", m["game_id"])
				}
				if m["event_id"] != "5a0433a0-6a04-808a-8440-8feb9eafdb64" {
					t.Fatalf("event_id = %v, want the plan vector", m["event_id"])
				}
				if m["purchase_ref"] != "dcdc60982a4277522e8d40724518fd0b" {
					t.Fatalf("purchase_ref = %v, want the plan vector", m["purchase_ref"])
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := decodeObject(t, tt.payload)
			want := append([]string{}, tt.wantOrder...)
			sort.Strings(want)
			if got := sortedKeys(m); strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("key set = %v, want %v", got, want)
			}
			if got := jsonKeyOrder(t, tt.payload); strings.Join(got, ",") != strings.Join(tt.wantOrder, ",") {
				t.Fatalf("key order = %v, want %v", got, tt.wantOrder)
			}
			if m["schema"] != SchemaName || m["schema_version"] != float64(1) {
				t.Fatalf("schema = %v / %v", m["schema"], m["schema_version"])
			}
			if m["occurred_at"] != "2026-12-23T01:02:03.004Z" {
				t.Fatalf("occurred_at = %v", m["occurred_at"])
			}
			if m["player_id"] != "a4aa5484998d8bde985479ba4b235fdc" {
				t.Fatalf("player_id = %v, want the plan vector", m["player_id"])
			}
			tt.check(t, m)
		})
	}
}

func TestLoginCreatedAlwaysPresent(t *testing.T) {
	for _, created := range []bool{false, true} {
		p, err := encodeLogin(vectorKey(), time.Now(), "", "u", "email", created)
		if err != nil {
			t.Fatalf("encodeLogin: %v", err)
		}
		m := decodeObject(t, p)
		if got, ok := m["created"]; !ok || got != created {
			t.Fatalf("created = %v (present %v), want %v", got, ok, created)
		}
	}
}

// forbiddenKeys must never appear in any emitted payload (ADR 0004 section 3).
var forbiddenKeys = []string{"ip", "email", "device_id", "username", "display_name", "transaction_id", "user_id", "price"}

func assertNoForbidden(t *testing.T, payload string, rawValues ...string) {
	t.Helper()
	m := decodeObject(t, payload)
	for _, k := range forbiddenKeys {
		if _, ok := m[k]; ok {
			t.Fatalf("payload has forbidden key %q: %s", k, payload)
		}
	}
	for _, v := range rawValues {
		if strings.Contains(payload, v) {
			t.Fatalf("payload contains raw value %q: %s", v, payload)
		}
	}
}

func TestNoForbiddenFields(t *testing.T) {
	key := vectorKey()
	now := time.Now()
	login, err := encodeLogin(key, now, "", testUserID, "email", true)
	if err != nil {
		t.Fatalf("encodeLogin: %v", err)
	}
	purchase, err := encodePurchase(key, now, "", testUserID, "google", "p1", "b1", "production", "GPA.1234-5678-9012-34567")
	if err != nil {
		t.Fatalf("encodePurchase: %v", err)
	}
	tests := []struct {
		name    string
		payload string
		raw     []string
	}{
		{"login", login, []string{testUserID}},
		{"purchase", purchase, []string{testUserID, "GPA.1234-5678-9012-34567"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertNoForbidden(t, tt.payload, tt.raw...)
		})
	}
}
