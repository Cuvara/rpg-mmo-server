package catalog

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/econ"
)

func validCatalog() econ.Catalog {
	c := econ.DefaultCatalog()
	c.Currencies = append(c.Currencies, econ.Currency{
		ID: "experience", Name: econ.LocalizedText{"en": "Experience"},
		Holder: econ.HolderCharacter, Kind: econ.KindProgression,
	})
	c.Items = []econ.Item{{
		ID: "potion", Name: econ.LocalizedText{"en": "Potion"}, StackMax: 1,
		Description: econ.LocalizedText{"en": "Restores health"},
		SellValue:   []econ.Entry{{ResourceID: "gold", Delta: 1}},
		VisualKey:   "drop/potion", Icon: validAsset(),
		UseEffect: &econ.UseEffect{Type: econ.EffectHeal, Params: map[string]interface{}{"amount": 1}},
	}}
	c.LootTables = []econ.LootTable{{ID: "mob_default", EntityType: "mob", Entries: []econ.LootEntry{{ItemID: "potion", ChancePermille: 1, Min: 1, Max: 1}}}}
	c.Offers = []econ.Offer{{ID: "buy_potion", Name: econ.LocalizedText{"en": "Potion"}, Cost: []econ.Entry{{ResourceID: "gold", Delta: 1}}, Give: []econ.Entry{{ResourceID: "potion", Delta: 1}}}}
	c.Vendors = []econ.Vendor{{ID: "vendor", Name: econ.LocalizedText{"en": "Vendor"}, OfferIDs: []string{"buy_potion"}}}
	c.LevelCurve = &econ.LevelCurve{ResourceID: "experience", Thresholds: []int64{0, 1, 1}}
	c.Bundles = []econ.Bundle{{ID: "potion_bundle", Name: econ.LocalizedText{"en": "Bundle"}, Products: map[string]string{econ.StoreFake: "potion_bundle"}, Give: []econ.Entry{{ResourceID: "potion", Delta: 1}}}}
	return c
}

func validAsset() *econ.AssetRef {
	return &econ.AssetRef{URL: "https://cdn.example/potion.png", SHA256: strings.Repeat("a", 64), Width: 1, Height: 4096}
}

func TestValidateRules(t *testing.T) {
	cases := []struct {
		name   string
		change func(*econ.Catalog)
		reason string
	}{
		{"schema", func(c *econ.Catalog) { c.Schema = "other" }, econ.ReasonInvalidSchema},
		{"locale missing", func(c *econ.Catalog) { c.DefaultLocale = "" }, econ.ReasonInvalidLocale},
		{"locale whitespace", func(c *econ.Catalog) { c.DefaultLocale = " " }, econ.ReasonInvalidLocale},
		{"id empty", func(c *econ.Catalog) { c.Currencies[0].ID = "" }, econ.ReasonInvalidID},
		{"id invalid", func(c *econ.Catalog) { c.Currencies[0].ID = "Gold" }, econ.ReasonInvalidID},
		{"id length", func(c *econ.Catalog) { c.Currencies[0].ID = strings.Repeat("a", 65) }, econ.ReasonInvalidID},
		{"currency duplicate", func(c *econ.Catalog) { c.Currencies = append(c.Currencies, c.Currencies[0]) }, econ.ReasonDuplicateID},
		{"item duplicate", func(c *econ.Catalog) { c.Items = append(c.Items, c.Items[0]) }, econ.ReasonDuplicateID},
		{"resource duplicate", func(c *econ.Catalog) { c.Items[0].ID = "gold" }, econ.ReasonDuplicateID},
		{"reward duplicate", func(c *econ.Catalog) { c.RewardTables = append(c.RewardTables, c.RewardTables[0]) }, econ.ReasonDuplicateID},
		{"loot duplicate", func(c *econ.Catalog) { c.LootTables = append(c.LootTables, c.LootTables[0]) }, econ.ReasonDuplicateID},
		{"offer duplicate", func(c *econ.Catalog) { c.Offers = append(c.Offers, c.Offers[0]) }, econ.ReasonDuplicateID},
		{"vendor duplicate", func(c *econ.Catalog) { c.Vendors = append(c.Vendors, c.Vendors[0]) }, econ.ReasonDuplicateID},
		{"bundle duplicate", func(c *econ.Catalog) { c.Bundles = append(c.Bundles, c.Bundles[0]) }, econ.ReasonDuplicateID},
		{"currency name absent", func(c *econ.Catalog) { c.Currencies[0].Name = nil }, econ.ReasonMissingDefaultLocale},
		{"currency name locale", func(c *econ.Catalog) { c.Currencies[0].Name = econ.LocalizedText{"vi": "Gold"} }, econ.ReasonMissingDefaultLocale},
		{"currency description locale", func(c *econ.Catalog) { c.Currencies[0].Description = econ.LocalizedText{} }, econ.ReasonMissingDefaultLocale},
		{"currency text empty", func(c *econ.Catalog) { c.Currencies[0].Name["en"] = " " }, econ.ReasonMissingDefaultLocale},
		{"item name", func(c *econ.Catalog) { c.Items[0].Name = nil }, econ.ReasonMissingDefaultLocale},
		{"item description", func(c *econ.Catalog) { c.Items[0].Description = econ.LocalizedText{} }, econ.ReasonMissingDefaultLocale},
		{"vendor name", func(c *econ.Catalog) { c.Vendors[0].Name = nil }, econ.ReasonMissingDefaultLocale},
		{"offer name", func(c *econ.Catalog) { c.Offers[0].Name = nil }, econ.ReasonMissingDefaultLocale},
		{"bundle name", func(c *econ.Catalog) { c.Bundles[0].Name = nil }, econ.ReasonMissingDefaultLocale},
		{"holder", func(c *econ.Catalog) { c.Currencies[0].Holder = "party" }, econ.ReasonInvalidHolder},
		{"kind", func(c *econ.Catalog) { c.Currencies[0].Kind = "hard" }, econ.ReasonInvalidKind},
		{"cap", func(c *econ.Catalog) { c.Currencies[0].Cap = -1 }, econ.ReasonInvalidCap},
		{"asset scheme", func(c *econ.Catalog) { c.Items[0].Icon.URL = "ftp://cdn.example/a" }, econ.ReasonInvalidAssetRef},
		{"asset host", func(c *econ.Catalog) { c.Items[0].Icon.URL = "https://" }, econ.ReasonInvalidAssetRef},
		{"asset malformed", func(c *econ.Catalog) { c.Items[0].Icon.URL = "://%" }, econ.ReasonInvalidAssetRef},
		{"asset hash length", func(c *econ.Catalog) { c.Items[0].Icon.SHA256 = "abc" }, econ.ReasonInvalidAssetRef},
		{"asset hash uppercase", func(c *econ.Catalog) { c.Items[0].Icon.SHA256 = strings.Repeat("A", 64) }, econ.ReasonInvalidAssetRef},
		{"asset hash invalid", func(c *econ.Catalog) { c.Items[0].Icon.SHA256 = strings.Repeat("g", 64) }, econ.ReasonInvalidAssetRef},
		{"asset width zero", func(c *econ.Catalog) { c.Items[0].Icon.Width = 0 }, econ.ReasonInvalidAssetRef},
		{"asset width high", func(c *econ.Catalog) { c.Items[0].Icon.Width = 4097 }, econ.ReasonInvalidAssetRef},
		{"asset height zero", func(c *econ.Catalog) { c.Items[0].Icon.Height = 0 }, econ.ReasonInvalidAssetRef},
		{"asset height high", func(c *econ.Catalog) { c.Items[0].Icon.Height = 4097 }, econ.ReasonInvalidAssetRef},
		{"currency asset", func(c *econ.Catalog) { c.Currencies[0].Icon = &econ.AssetRef{} }, econ.ReasonInvalidAssetRef},
		{"visual characters", func(c *econ.Catalog) { c.Items[0].VisualKey = "drop/potion?" }, econ.ReasonInvalidVisualKey},
		{"visual length", func(c *econ.Catalog) { c.Items[0].VisualKey = strings.Repeat("a", 257) }, econ.ReasonInvalidVisualKey},
		{"visual unicode", func(c *econ.Catalog) { c.Items[0].VisualKey = "drop/é" }, econ.ReasonInvalidVisualKey},
		{"stack zero", func(c *econ.Catalog) { c.Items[0].StackMax = 0 }, econ.ReasonInvalidStackMax},
		{"stack negative", func(c *econ.Catalog) { c.Items[0].StackMax = -1 }, econ.ReasonInvalidStackMax},
		{"effect unknown", func(c *econ.Catalog) { c.Items[0].UseEffect.Type = "script" }, econ.ReasonInvalidUseEffect},
		{"effect entries missing", func(c *econ.Catalog) { c.Items[0].UseEffect = &econ.UseEffect{Type: econ.EffectGrantChangeset} }, econ.ReasonInvalidUseEffect},
		{"effect entries object", func(c *econ.Catalog) { c.Items[0].UseEffect = grantEffect(map[string]interface{}{}) }, econ.ReasonInvalidUseEffect},
		{"effect entries string", func(c *econ.Catalog) { c.Items[0].UseEffect = grantEffect("gold") }, econ.ReasonInvalidUseEffect},
		{"effect entries fractional delta", func(c *econ.Catalog) {
			c.Items[0].UseEffect = grantEffect([]interface{}{map[string]interface{}{"resource_id": "gold", "delta": 1.5}})
		}, econ.ReasonInvalidUseEffect},
		{"sell reference", func(c *econ.Catalog) { c.Items[0].SellValue[0].ResourceID = "missing" }, econ.ReasonUnresolvedReference},
		{"reward reference", func(c *econ.Catalog) { c.RewardTables[0].Entries[0].ResourceID = "missing" }, econ.ReasonUnresolvedReference},
		{"cost reference", func(c *econ.Catalog) { c.Offers[0].Cost[0].ResourceID = "missing" }, econ.ReasonUnresolvedReference},
		{"give reference", func(c *econ.Catalog) { c.Offers[0].Give[0].ResourceID = "missing" }, econ.ReasonUnresolvedReference},
		{"bundle reference", func(c *econ.Catalog) { c.Bundles[0].Give[0].ResourceID = "missing" }, econ.ReasonUnresolvedReference},
		{"effect reference", func(c *econ.Catalog) {
			c.Items[0].UseEffect = grantEffect([]econ.Entry{{ResourceID: "missing", Delta: 1}})
		}, econ.ReasonUnresolvedReference},
		{"sell zero", func(c *econ.Catalog) { c.Items[0].SellValue[0].Delta = 0 }, econ.ReasonInvalidDelta},
		{"sell negative", func(c *econ.Catalog) { c.Items[0].SellValue[0].Delta = -1 }, econ.ReasonInvalidDelta},
		{"reward zero", func(c *econ.Catalog) { c.RewardTables[0].Entries[0].Delta = 0 }, econ.ReasonInvalidDelta},
		{"reward negative", func(c *econ.Catalog) { c.RewardTables[0].Entries[0].Delta = -1 }, econ.ReasonInvalidDelta},
		{"cost zero", func(c *econ.Catalog) { c.Offers[0].Cost[0].Delta = 0 }, econ.ReasonInvalidDelta},
		{"cost negative", func(c *econ.Catalog) { c.Offers[0].Cost[0].Delta = -1 }, econ.ReasonInvalidDelta},
		{"give zero", func(c *econ.Catalog) { c.Offers[0].Give[0].Delta = 0 }, econ.ReasonInvalidDelta},
		{"give negative", func(c *econ.Catalog) { c.Offers[0].Give[0].Delta = -1 }, econ.ReasonInvalidDelta},
		{"bundle zero", func(c *econ.Catalog) { c.Bundles[0].Give[0].Delta = 0 }, econ.ReasonInvalidDelta},
		{"bundle negative", func(c *econ.Catalog) { c.Bundles[0].Give[0].Delta = -1 }, econ.ReasonInvalidDelta},
		{"effect zero", func(c *econ.Catalog) {
			c.Items[0].UseEffect = grantEffect([]econ.Entry{{ResourceID: "gold", Delta: 0}})
		}, econ.ReasonInvalidDelta},
		{"loot reference", func(c *econ.Catalog) { c.LootTables[0].Entries[0].ItemID = "missing" }, econ.ReasonUnresolvedReference},
		{"loot currency", func(c *econ.Catalog) { c.LootTables[0].Entries[0].ItemID = "gold" }, econ.ReasonUnresolvedReference},
		{"loot chance zero", func(c *econ.Catalog) { c.LootTables[0].Entries[0].ChancePermille = 0 }, econ.ReasonInvalidLootEntry},
		{"loot chance high", func(c *econ.Catalog) { c.LootTables[0].Entries[0].ChancePermille = 1001 }, econ.ReasonInvalidLootEntry},
		{"loot minimum", func(c *econ.Catalog) { c.LootTables[0].Entries[0].Min = 0 }, econ.ReasonInvalidLootEntry},
		{"loot maximum", func(c *econ.Catalog) { c.LootTables[0].Entries[0].Max = 0 }, econ.ReasonInvalidLootEntry},
		{"vendor reference", func(c *econ.Catalog) { c.Vendors[0].OfferIDs[0] = "missing" }, econ.ReasonUnresolvedReference},
		{"curve reference", func(c *econ.Catalog) { c.LevelCurve.ResourceID = "missing" }, econ.ReasonInvalidLevelCurve},
		{"curve holder", func(c *econ.Catalog) { c.Currencies[1].Holder = econ.HolderAccount }, econ.ReasonInvalidLevelCurve},
		{"curve kind", func(c *econ.Catalog) { c.Currencies[1].Kind = econ.KindSoft }, econ.ReasonInvalidLevelCurve},
		{"curve empty", func(c *econ.Catalog) { c.LevelCurve.Thresholds = nil }, econ.ReasonInvalidLevelCurve},
		{"curve start", func(c *econ.Catalog) { c.LevelCurve.Thresholds[0] = 1 }, econ.ReasonInvalidLevelCurve},
		{"curve decreasing", func(c *econ.Catalog) { c.LevelCurve.Thresholds = []int64{0, 2, 1} }, econ.ReasonInvalidLevelCurve},
		{"mobs empty", func(c *econ.Catalog) { c.RewardTables[0].MobTypes = nil }, econ.ReasonInvalidMobType},
		{"mob empty", func(c *econ.Catalog) { c.RewardTables[0].MobTypes = []string{""} }, econ.ReasonInvalidMobType},
		{"mob whitespace", func(c *econ.Catalog) { c.RewardTables[0].MobTypes = []string{" "} }, econ.ReasonInvalidMobType},
		{"mob duplicate", func(c *econ.Catalog) {
			c.RewardTables = append(c.RewardTables, econ.RewardTable{ID: "second", MobTypes: []string{"*"}})
		}, econ.ReasonDuplicateMobType},
		{"mob duplicate within table", func(c *econ.Catalog) { c.RewardTables[0].MobTypes = []string{"wolf", "wolf"} }, econ.ReasonDuplicateMobType},
		{"products empty", func(c *econ.Catalog) { c.Bundles[0].Products = nil }, econ.ReasonInvalidProduct},
		{"product store", func(c *econ.Catalog) { c.Bundles[0].Products = map[string]string{"unknown": "potion"} }, econ.ReasonInvalidProduct},
		{"product empty", func(c *econ.Catalog) { c.Bundles[0].Products[econ.StoreFake] = "" }, econ.ReasonInvalidProduct},
		{"product duplicate", func(c *econ.Catalog) { b := c.Bundles[0]; b.ID = "other"; c.Bundles = append(c.Bundles, b) }, econ.ReasonInvalidProduct},
		{"catalog size", func(c *econ.Catalog) { c.Currencies[0].Name["en"] = strings.Repeat("x", econ.MaxCatalogBytes) }, econ.ReasonCatalogTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := validCatalog()
			tc.change(&c)
			assertError(t, Validate(c), econ.CodeInvalidArgument, tc.reason)
		})
	}
}

func grantEffect(entries interface{}) *econ.UseEffect {
	return &econ.UseEffect{Type: econ.EffectGrantChangeset, Params: map[string]interface{}{"entries": entries}}
}

func TestValidateChangesetRules(t *testing.T) {
	locations := []struct {
		name     string
		path     string
		required bool
		set      func(*econ.Catalog, []econ.Entry)
	}{
		{"sell value", "items[0].sell_value", false, func(c *econ.Catalog, e []econ.Entry) { c.Items[0].SellValue = e }},
		{"reward", "reward_tables[0].entries", true, func(c *econ.Catalog, e []econ.Entry) { c.RewardTables[0].Entries = e }},
		{"offer cost", "offers[0].cost", false, func(c *econ.Catalog, e []econ.Entry) { c.Offers[0].Cost = e }},
		{"offer give", "offers[0].give", true, func(c *econ.Catalog, e []econ.Entry) { c.Offers[0].Give = e }},
		{"bundle give", "bundles[0].give", true, func(c *econ.Catalog, e []econ.Entry) { c.Bundles[0].Give = e }},
		{"grant effect", "items[0].use_effect.params.entries", false, func(c *econ.Catalog, e []econ.Entry) { c.Items[0].UseEffect = grantEffect(e) }},
	}
	tooMany := make([]econ.Entry, econ.MaxChangesetEntries+1)
	for i := range tooMany {
		tooMany[i] = econ.Entry{ResourceID: "gold", Delta: 1}
	}
	cases := []struct {
		name    string
		entries []econ.Entry
		reason  string
		suffix  string
	}{
		{"too many", tooMany, econ.ReasonInvalidField, ""},
		{"zero", []econ.Entry{{ResourceID: "gold", Delta: 0}}, econ.ReasonInvalidDelta, "[0].delta"},
		{"positive out of range", []econ.Entry{{ResourceID: "gold", Delta: econ.MaxDelta + 1}}, econ.ReasonInvalidDelta, "[0].delta"},
		{"negative out of range", []econ.Entry{{ResourceID: "gold", Delta: -econ.MaxDelta - 1}}, econ.ReasonInvalidDelta, "[0].delta"},
		{"duplicate", []econ.Entry{{ResourceID: "gold", Delta: 1}, {ResourceID: "gold", Delta: 2}}, econ.ReasonDuplicateResource, "[1].resource_id"},
	}
	for _, location := range locations {
		for _, tc := range cases {
			t.Run(location.name+"/"+tc.name, func(t *testing.T) {
				c := validCatalog()
				location.set(&c, tc.entries)
				err := Validate(c)
				assertError(t, err, econ.CodeInvalidArgument, tc.reason)
				if !strings.Contains(err.Error(), tc.reason+": "+location.path+tc.suffix) {
					t.Fatalf("missing reason and path in %v", err)
				}
			})
		}
		if location.required {
			t.Run(location.name+"/empty", func(t *testing.T) {
				c := validCatalog()
				location.set(&c, nil)
				err := Validate(c)
				assertError(t, err, econ.CodeInvalidArgument, econ.ReasonInvalidField)
				if !strings.Contains(err.Error(), econ.ReasonInvalidField+": "+location.path) {
					t.Fatalf("missing reason and path in %v", err)
				}
			})
		}
	}
}

func TestValidateAcceptedCatalogs(t *testing.T) {
	cases := []struct {
		name string
		make func() econ.Catalog
	}{
		{"default", econ.DefaultCatalog},
		{"full", validCatalog},
		{"deprecated references", func() econ.Catalog {
			c := validCatalog()
			c.Currencies[0].Deprecated = true
			c.Items[0].Deprecated = true
			return c
		}},
		{"optional fields", func() econ.Catalog {
			c := validCatalog()
			c.Items[0].Description = nil
			c.Items[0].Icon = nil
			c.Items[0].VisualKey = ""
			c.Items[0].UseEffect = nil
			return c
		}},
		{"http asset", func() econ.Catalog { c := validCatalog(); c.Items[0].Icon.URL = "http://cdn.example/a"; return c }},
		{"visual boundary", func() econ.Catalog { c := validCatalog(); c.Items[0].VisualKey = strings.Repeat("a", 256); return c }},
		{"grant debit", func() econ.Catalog {
			c := validCatalog()
			c.Items[0].UseEffect = grantEffect([]econ.Entry{{ResourceID: "gold", Delta: -1}})
			return c
		}},
		{"grant json entries", func() econ.Catalog {
			c := validCatalog()
			c.Items[0].UseEffect = grantEffect([]interface{}{map[string]interface{}{"resource_id": "gold", "delta": float64(1)}})
			return c
		}},
		{"apply status", func() econ.Catalog { c := validCatalog(); c.Items[0].UseEffect.Type = econ.EffectApplyStatus; return c }},
		{"loot upper boundary", func() econ.Catalog { c := validCatalog(); c.LootTables[0].Entries[0].ChancePermille = 1000; return c }},
		{"stores", func() econ.Catalog {
			c := validCatalog()
			c.Bundles[0].Products = map[string]string{"apple": "a", "google": "a", "steam": "a", "fake": "a"}
			return c
		}},
		{"same id different kinds", func() econ.Catalog { c := validCatalog(); c.Vendors[0].ID = c.Offers[0].ID; return c }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := Validate(tc.make()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestValidateCollectsBoundedFailures(t *testing.T) {
	c := validCatalog()
	c.Schema = "bad"
	c.DefaultLocale = ""
	for i := 0; i < 30; i++ {
		c.Currencies = append(c.Currencies, econ.Currency{})
	}
	err := Validate(c)
	if err == nil || len(strings.Split(err.Error(), "; ")) != econ.MaxValidationErrors {
		t.Fatalf("want exactly %d failures, got %v", econ.MaxValidationErrors, err)
	}
	if !strings.Contains(err.Error(), econ.ReasonInvalidSchema) || !strings.Contains(err.Error(), econ.ReasonInvalidLocale) {
		t.Fatalf("missing independent failures: %v", err)
	}
}

func TestValidateSizeBoundary(t *testing.T) {
	c := validCatalog()
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	c.Currencies[0].Name["en"] += strings.Repeat("x", econ.MaxCatalogBytes-len(data))
	if err := Validate(c); err != nil {
		t.Fatal(err)
	}
	c.Currencies[0].Name["en"] += "x"
	assertError(t, Validate(c), econ.CodeInvalidArgument, econ.ReasonCatalogTooLarge)
}

func assertError(t *testing.T, err error, code int, reason string) {
	t.Helper()
	if err == nil || econ.CodeOf(err) != code || econ.ReasonOf(err) != reason {
		t.Fatalf("got %v (code %d, reason %q), want code %d, reason %q", err, econ.CodeOf(err), econ.ReasonOf(err), code, reason)
	}
}
