// Package catalog validates and publishes each game's versioned economy catalog.
package catalog

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/heroiclabs/nakama-common/runtime"
)

var (
	assetHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	visualKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,256}$`)
)

// refusals collects a bounded, deterministic list of independent failures.
type refusals []string

func (r *refusals) add(reason, path string) {
	if len(*r) < econ.MaxValidationErrors {
		message := reason
		if path != "" {
			message += ": " + path
		}
		*r = append(*r, message)
	}
}

func (r refusals) err(code int) error {
	if len(r) == 0 {
		return nil
	}
	return runtime.NewError(strings.Join(r, "; "), code)
}

// Validate checks the whole catalog, returning at most MaxValidationErrors
// joined failures with INVALID_ARGUMENT. References may target deprecated data.
func Validate(c econ.Catalog) error {
	var failures refusals
	if c.Schema != econ.CatalogSchema {
		failures.add(econ.ReasonInvalidSchema, "schema")
	}
	if strings.TrimSpace(c.DefaultLocale) == "" {
		failures.add(econ.ReasonInvalidLocale, "default_locale")
	}
	resources := make(map[string]bool)
	items := make(map[string]bool)
	offers := make(map[string]bool)
	ids := make(map[string]map[string]bool)
	checkID := func(kind, id string) {
		path := kind + "." + id
		if !econ.ValidID(id) {
			failures.add(econ.ReasonInvalidID, path)
		}
		if ids[kind] == nil {
			ids[kind] = make(map[string]bool)
		}
		if ids[kind][id] || (kind == "currencies" || kind == "items") && resources[id] {
			failures.add(econ.ReasonDuplicateID, path)
		}
		ids[kind][id] = true
		if kind == "currencies" || kind == "items" {
			resources[id] = true
		}
	}
	localized := func(text econ.LocalizedText, required bool, path string) {
		if (required || text != nil) && strings.TrimSpace(text[c.DefaultLocale]) == "" {
			failures.add(econ.ReasonMissingDefaultLocale, path)
		}
	}
	icon := func(a *econ.AssetRef, path string) {
		if a == nil {
			return
		}
		u, err := url.Parse(a.URL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") ||
			!assetHashPattern.MatchString(a.SHA256) || a.Width < 1 || a.Width > econ.MaxAssetDimension ||
			a.Height < 1 || a.Height > econ.MaxAssetDimension {
			failures.add(econ.ReasonInvalidAssetRef, path)
		}
	}
	for _, cur := range c.Currencies {
		checkID("currencies", cur.ID)
		path := "currencies." + cur.ID
		localized(cur.Name, true, path+".name")
		localized(cur.Description, false, path+".description")
		if cur.Holder != econ.HolderAccount && cur.Holder != econ.HolderCharacter {
			failures.add(econ.ReasonInvalidHolder, path+".holder")
		}
		if cur.Kind != econ.KindSoft && cur.Kind != econ.KindPremium && cur.Kind != econ.KindProgression {
			failures.add(econ.ReasonInvalidKind, path+".kind")
		}
		if cur.Cap < 0 {
			failures.add(econ.ReasonInvalidCap, path+".cap")
		}
		icon(cur.Icon, path+".icon")
	}
	for _, item := range c.Items {
		checkID("items", item.ID)
		items[item.ID] = true
		path := "items." + item.ID
		localized(item.Name, true, path+".name")
		localized(item.Description, false, path+".description")
		icon(item.Icon, path+".icon")
		// The Go contract uses an omitempty string: its zero value means absent.
		// The RPC additionally rejects an explicitly supplied empty visual_key.
		if item.VisualKey != "" && !visualKeyPattern.MatchString(item.VisualKey) {
			failures.add(econ.ReasonInvalidVisualKey, path+".visual_key")
		}
		if item.StackMax < 1 {
			failures.add(econ.ReasonInvalidStackMax, path+".stack_max")
		}
	}
	entries := func(list []econ.Entry, positive, required bool, path string) {
		if required && len(list) == 0 || len(list) > econ.MaxChangesetEntries {
			failures.add(econ.ReasonInvalidField, path)
		}
		seen := make(map[string]bool, len(list))
		for i, entry := range list {
			p := fmt.Sprintf("%s[%d]", path, i)
			if seen[entry.ResourceID] {
				failures.add(econ.ReasonDuplicateResource, p+".resource_id")
			}
			seen[entry.ResourceID] = true
			if !resources[entry.ResourceID] {
				failures.add(econ.ReasonUnresolvedReference, p+".resource_id="+entry.ResourceID)
			}
			if entry.Delta == 0 || entry.Delta > econ.MaxDelta || entry.Delta < -econ.MaxDelta || positive && entry.Delta < 0 {
				failures.add(econ.ReasonInvalidDelta, p+".delta")
			}
		}
	}
	for i, item := range c.Items {
		path := fmt.Sprintf("items[%d]", i)
		entries(item.SellValue, true, false, path+".sell_value")
		if effect := item.UseEffect; effect != nil {
			switch effect.Type {
			case econ.EffectHeal, econ.EffectApplyStatus:
			case econ.EffectGrantChangeset:
				var list []econ.Entry
				data, err := json.Marshal(effect.Params["entries"])
				if err != nil || json.Unmarshal(data, &list) != nil || list == nil {
					failures.add(econ.ReasonInvalidUseEffect, path+".use_effect.params.entries")
				} else {
					entries(list, false, false, path+".use_effect.params.entries")
				}
			default:
				failures.add(econ.ReasonInvalidUseEffect, path+".use_effect.type")
			}
		}
	}
	mobs := make(map[string]bool)
	for i, table := range c.RewardTables {
		checkID("reward_tables", table.ID)
		path := fmt.Sprintf("reward_tables[%d]", i)
		if len(table.MobTypes) == 0 {
			failures.add(econ.ReasonInvalidMobType, path+".mob_types")
		}
		for j, mob := range table.MobTypes {
			p := fmt.Sprintf("%s.mob_types[%d]", path, j)
			if strings.TrimSpace(mob) == "" {
				failures.add(econ.ReasonInvalidMobType, p)
			}
			if mobs[mob] {
				failures.add(econ.ReasonDuplicateMobType, p+"="+mob)
			}
			mobs[mob] = true
		}
		entries(table.Entries, true, true, path+".entries")
	}
	for i, table := range c.LootTables {
		checkID("loot_tables", table.ID)
		for j, entry := range table.Entries {
			path := fmt.Sprintf("loot_tables[%d].entries[%d]", i, j)
			if !items[entry.ItemID] {
				failures.add(econ.ReasonUnresolvedReference, path+".item_id="+entry.ItemID)
			}
			if entry.ChancePermille < 1 || entry.ChancePermille > 1000 || entry.Min < 1 || entry.Max < entry.Min {
				failures.add(econ.ReasonInvalidLootEntry, path)
			}
		}
	}
	for i, offer := range c.Offers {
		checkID("offers", offer.ID)
		offers[offer.ID] = true
		localized(offer.Name, true, "offers."+offer.ID+".name")
		entries(offer.Cost, true, false, fmt.Sprintf("offers[%d].cost", i))
		entries(offer.Give, true, true, fmt.Sprintf("offers[%d].give", i))
	}
	for i, vendor := range c.Vendors {
		checkID("vendors", vendor.ID)
		localized(vendor.Name, true, "vendors."+vendor.ID+".name")
		for j, id := range vendor.OfferIDs {
			if !offers[id] {
				failures.add(econ.ReasonUnresolvedReference, fmt.Sprintf("vendors[%d].offer_ids[%d]=%s", i, j, id))
			}
		}
	}
	if curve := c.LevelCurve; curve != nil {
		cur, ok := c.CurrencyByID(curve.ResourceID)
		if !ok || cur.Holder != econ.HolderCharacter || cur.Kind != econ.KindProgression {
			failures.add(econ.ReasonInvalidLevelCurve, "level_curve.resource_id="+curve.ResourceID)
		}
		if len(curve.Thresholds) == 0 || curve.Thresholds[0] != 0 {
			failures.add(econ.ReasonInvalidLevelCurve, "level_curve.thresholds")
		}
		for i := 1; i < len(curve.Thresholds); i++ {
			if curve.Thresholds[i] < curve.Thresholds[i-1] {
				failures.add(econ.ReasonInvalidLevelCurve, fmt.Sprintf("level_curve.thresholds[%d]", i))
			}
		}
	}
	products := make(map[string]map[string]bool)
	for i, bundle := range c.Bundles {
		checkID("bundles", bundle.ID)
		path := fmt.Sprintf("bundles[%d]", i)
		localized(bundle.Name, true, "bundles."+bundle.ID+".name")
		entries(bundle.Give, true, true, path+".give")
		if len(bundle.Products) == 0 {
			failures.add(econ.ReasonInvalidProduct, path+".products")
		}
		stores := make([]string, 0, len(bundle.Products))
		for store := range bundle.Products {
			stores = append(stores, store)
		}
		sort.Strings(stores)
		for _, store := range stores {
			product := bundle.Products[store]
			if products[store] == nil {
				products[store] = make(map[string]bool)
			}
			validStore := store == econ.StoreApple || store == econ.StoreGoogle || store == econ.StoreSteam || store == econ.StoreFake
			if !validStore || strings.TrimSpace(product) == "" || products[store][product] {
				failures.add(econ.ReasonInvalidProduct, path+".products."+store)
			}
			products[store][product] = true
		}
	}
	data, err := json.Marshal(c)
	if err != nil {
		failures.add(econ.ReasonInvalidUseEffect, "catalog contains non-JSON parameters")
	} else if len(data) > econ.MaxCatalogBytes {
		failures.add(econ.ReasonCatalogTooLarge, "catalog")
	}
	return failures.err(econ.CodeInvalidArgument)
}
