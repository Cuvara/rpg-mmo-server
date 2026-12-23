package analytics

import (
	"encoding/hex"
	"testing"
)

// TestPseudonymVectors asserts the cross-language vectors of the
// s10-analytics-export plan: the C# game server (F2) must produce the same
// values for the same key and input.
func TestPseudonymVectors(t *testing.T) {
	key, err := hex.DecodeString(validKeyHex)
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}

	tests := []struct {
		name string
		got  string
		want string
	}{
		{
			name: "player_id",
			got:  PlayerID(key, "3f2b8c1e-0a4d-4e6f-9b7a-1c2d3e4f5a6b"),
			want: "a4aa5484998d8bde985479ba4b235fdc",
		},
		{
			name: "purchase_ref",
			got:  PurchaseRef(key, "fake", "txn-0001"),
			want: "dcdc60982a4277522e8d40724518fd0b",
		},
		{
			name: "purchase event_id",
			got:  PurchaseEventID(key, "fake", "txn-0001"),
			want: "5a0433a0-6a04-808a-8440-8feb9eafdb64",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Fatalf("got %s, want %s", tt.got, tt.want)
			}
		})
	}
}

func TestPseudonymsAreDistinctAndKeyed(t *testing.T) {
	key := vectorKey()
	other := make([]byte, 32)
	other[0] = 0xff

	if PlayerID(key, "u") == PlayerID(other, "u") {
		t.Fatal("PlayerID does not depend on the key")
	}
	if PurchaseRef(key, "fake", "t") == PurchaseRef(key, "apple", "t") {
		t.Fatal("PurchaseRef does not depend on the store")
	}
	// Distinct prefixes: the same input string gives unrelated values.
	ref := PurchaseRef(key, "fake", "txn-0001")
	eid := PurchaseEventID(key, "fake", "txn-0001")
	if ref == stripDashes(eid) {
		t.Fatal("purchase_ref and event_id are equal")
	}
	if got := PurchaseEventID(key, "fake", "txn-0001"); got != eid {
		t.Fatalf("PurchaseEventID not deterministic: %s then %s", eid, got)
	}
	for _, s := range []string{PlayerID(key, "u"), ref} {
		if len(s) != 32 {
			t.Fatalf("len(%q) = %d, want 32", s, len(s))
		}
	}
	// Version nibble 8 and variant 10.
	if eid[14] != '8' {
		t.Fatalf("event_id version = %c, want 8", eid[14])
	}
	if v := eid[19]; v != '8' && v != '9' && v != 'a' && v != 'b' {
		t.Fatalf("event_id variant nibble = %c, want 8..b", v)
	}
}

func stripDashes(s string) string {
	out := make([]byte, 0, len(s))
	for i := range len(s) {
		if s[i] != '-' {
			out = append(out, s[i])
		}
	}
	return string(out)
}
