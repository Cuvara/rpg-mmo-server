package econ

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/heroiclabs/nakama-common/runtime"
)

func TestRequireServerCaller(t *testing.T) {
	bg := context.Background()
	cases := []struct {
		name string
		ctx  context.Context
		want error
	}{
		{"http_key (no markers)", bg, nil},
		{"empty user id", context.WithValue(bg, runtime.RUNTIME_CTX_USER_ID, ""), nil},
		{"user id", context.WithValue(bg, runtime.RUNTIME_CTX_USER_ID, "u1"), ErrServerOnly},
		{"session id", context.WithValue(bg, runtime.RUNTIME_CTX_SESSION_ID, "s1"), ErrServerOnly},
		{"session expiry", context.WithValue(bg, runtime.RUNTIME_CTX_USER_SESSION_EXP, int64(1)), ErrServerOnly},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := RequireServerCaller(c.ctx); !errors.Is(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
	if CodeOf(ErrServerOnly) != CodePermissionDenied {
		t.Fatal("ErrServerOnly must be code 7")
	}
}

func TestIsSystemCollection(t *testing.T) {
	cases := map[string]bool{
		"economy_catalog":     true,
		"economy_receipts":    true,
		"economy_state":       true,
		"admin_audit":         true,
		"deliveries":          true,
		"purchases":           true,
		"reward_receipts":     true,
		"foo.economy_catalog": true,
		"arena.deliveries":    true,
		"x.y.purchases":       true,
		"player":              false,
		"foo.player":          false,
		"characters":          false,
		"purchases_archive":   false,
		"":                    false,
	}
	for name, want := range cases {
		if got := IsSystemCollection(name); got != want {
			t.Errorf("IsSystemCollection(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestIDRules(t *testing.T) {
	for s, want := range map[string]bool{"gold": true, "iron_sword_2": true, "": false, "Gold": false, "a-b": false, string(make([]byte, 65)): false} {
		if ValidID(s) != want {
			t.Errorf("ValidID(%q) != %v", s, want)
		}
	}
	for s, want := range map[string]bool{"purchase.apple.1000:x-Y_z": true, "": false, "a b": false, "a/b": false} {
		if ValidOperationID(s) != want {
			t.Errorf("ValidOperationID(%q) != %v", s, want)
		}
	}
}

func TestRefuseAndReasonOf(t *testing.T) {
	err := Refuse(CodeFailedPrecondition, ReasonInsufficientBalance, "gold")
	if err.Message != "insufficient_balance: gold" || ReasonOf(err) != ReasonInsufficientBalance || CodeOf(err) != 9 {
		t.Fatalf("got %q code %d", err.Message, err.Code)
	}
	if ReasonOf(Refuse(3, ReasonInvalidPayload, "")) != ReasonInvalidPayload {
		t.Fatal("reason without detail")
	}
	if ReasonOf(errors.New("plain")) != "" || CodeOf(errors.New("plain")) != 0 {
		t.Fatal("plain errors have no reason or code")
	}
}

// The built-in catalog reproduces the pre-ADR-34 economy: gold, account,
// soft, no cap, 10 per kill for every mob type.
func TestDefaultCatalog(t *testing.T) {
	c := DefaultCatalog()
	gold, ok := c.CurrencyByID(CurrencyGold)
	if !ok || gold.Holder != HolderAccount || gold.Kind != KindSoft || gold.Cap != 0 || !c.IsAccountCurrency("gold") {
		t.Fatalf("gold = %+v", gold)
	}
	for _, mob := range []string{"*", "wolf", ""} {
		table, ok := c.RewardTableFor(mob)
		if !ok || len(table.Entries) != 1 || table.Entries[0] != (Entry{ResourceID: "gold", Delta: 10}) {
			t.Fatalf("RewardTableFor(%q) = %+v, %v", mob, table, ok)
		}
	}
	if len(c.Currencies) != 1 || len(c.RewardTables) != 1 {
		t.Fatal("default catalog must hold exactly gold and one reward table")
	}
	if _, err := json.Marshal(c); err != nil {
		t.Fatal(err)
	}
}

func TestCatalogLookups(t *testing.T) {
	c := Catalog{
		Currencies: []Currency{{ID: "experience", Holder: HolderCharacter}},
		Items:      []Item{{ID: "wolf_pelt"}},
		RewardTables: []RewardTable{
			{ID: "wolves", MobTypes: []string{"wolf"}, Entries: []Entry{{ResourceID: "gold", Delta: 3}}},
			{ID: "default", MobTypes: []string{"*"}, Entries: []Entry{{ResourceID: "gold", Delta: 1}}},
		},
		Bundles: []Bundle{{ID: "gems_small", Products: map[string]string{StoreFake: "gems_small"}}},
	}
	if c.IsAccountCurrency("experience") {
		t.Fatal("character currency reported as account")
	}
	if _, ok := c.ItemByID("wolf_pelt"); !ok {
		t.Fatal("item lookup")
	}
	if tb, _ := c.RewardTableFor("wolf"); tb.ID != "wolves" {
		t.Fatalf("wolf -> %s", tb.ID)
	}
	if tb, _ := c.RewardTableFor("bat"); tb.ID != "default" {
		t.Fatalf("bat -> %s", tb.ID)
	}
	if _, ok := (&Catalog{}).RewardTableFor("bat"); ok {
		t.Fatal("no tables must report !ok")
	}
	if b, ok := c.BundleForProduct(StoreFake, "gems_small"); !ok || b.ID != "gems_small" {
		t.Fatal("bundle lookup")
	}
	if _, ok := c.BundleForProduct(StoreApple, ""); ok {
		t.Fatal("empty product id must not match")
	}
}

func TestKeys(t *testing.T) {
	if CatalogVersionKey(12) != "v12" || PurchaseKey("apple", "1000") != "apple.1000" ||
		PurchaseOperationID("apple", "1000") != "purchase.apple.1000" {
		t.Fatal("key helpers")
	}
}
