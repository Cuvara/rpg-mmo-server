package econ

// CatalogSchema is the exact value of Catalog.Schema for economy v1.
const CatalogSchema = "cuvara.economy-catalog/1"

// DefaultLocale is the default locale of DefaultCatalog.
const DefaultLocale = "en"

// Currency holders (ADR-34 decision 4: placement by holder).
const (
	// HolderAccount currencies live in the Nakama wallet, scoped per game.
	HolderAccount = "account"
	// HolderCharacter currencies live in game-state Postgres
	// (character_currencies), written only by the game server.
	HolderCharacter = "character"
)

// Currency kinds.
const (
	KindSoft        = "soft"
	KindPremium     = "premium"
	KindProgression = "progression"
)

// Use effect types (ADR-34 decision 1: a fixed list; a new type needs code).
const (
	EffectHeal           = "heal"
	EffectApplyStatus    = "apply_status"
	EffectGrantChangeset = "grant_changeset"
)

// UseEffectTypes lists every accepted UseEffect.Type.
var UseEffectTypes = []string{EffectHeal, EffectApplyStatus, EffectGrantChangeset}

// MobTypeAny is the wildcard reward table mob type (the default table).
const MobTypeAny = "*"

// Asset reference limits.
const (
	// MaxAssetDimension bounds AssetRef.Width and Height.
	MaxAssetDimension = 4096
	// MaxVisualKeyLen bounds a visual key (bytes).
	MaxVisualKeyLen = 256
)

// LocalizedText maps a locale (e.g. "en", "vi") to text. A catalog's
// localized maps must carry its default locale with a non-empty value; the
// client uses the device locale and falls back to the default (ADR-34
// decision 10).
type LocalizedText map[string]string

// AssetRef references an immutable 2D asset in object storage by content
// hash (ADR-34 decision 11).
type AssetRef struct {
	// URL is an http:// or https:// URL.
	URL string `json:"url"`
	// SHA256 is the asset's 64-character lowercase hex SHA-256.
	SHA256 string `json:"sha256"`
	// Width in pixels, 1..MaxAssetDimension.
	Width int `json:"width"`
	// Height in pixels, 1..MaxAssetDimension.
	Height int `json:"height"`
}

// UseEffect is an item's optional use effect.
type UseEffect struct {
	// Type is one of UseEffectTypes.
	Type string `json:"type"`
	// Params is free-form, except that a grant_changeset effect's
	// params.entries is a list of Entry whose resource ids must resolve.
	Params map[string]interface{} `json:"params,omitempty"`
}

// Currency is a currency definition.
type Currency struct {
	// ID is the resource id (ValidID), unique across currencies and items.
	ID string `json:"id"`
	// Name is required and must carry the default locale.
	Name LocalizedText `json:"name"`
	// Description is optional; when present it must carry the default locale.
	Description LocalizedText `json:"description,omitempty"`
	// Holder is HolderAccount or HolderCharacter. It never changes once
	// published.
	Holder string `json:"holder"`
	// Kind is KindSoft, KindPremium or KindProgression.
	Kind string `json:"kind"`
	// Cap is the largest balance; 0 means no cap.
	Cap int64 `json:"cap"`
	// Icon is optional.
	Icon *AssetRef `json:"icon,omitempty"`
	// HUDVisible asks the client to show the balance on the HUD.
	HUDVisible bool `json:"hud_visible"`
	// Deprecated entries stay valid references and stay in every later
	// version; tools stop offering them.
	Deprecated bool `json:"deprecated"`
}

// Item is an item definition: today's content fields (content/items.json)
// plus sell value, icon, visual key and use effect. Items are always held by
// characters (game-state Postgres).
type Item struct {
	ID               string        `json:"id"`
	Name             LocalizedText `json:"name"`
	Description      LocalizedText `json:"description,omitempty"`
	Slot             string        `json:"slot"`
	Rarity           string        `json:"rarity"`
	StackMax         int64         `json:"stack_max"`
	Attack           int64         `json:"attack"`
	Defense          int64         `json:"defense"`
	LevelRequirement int64         `json:"level_requirement"`
	// SellValue is what a vendor pays for one unit (positive deltas).
	SellValue []Entry `json:"sell_value,omitempty"`
	// Icon is optional.
	Icon *AssetRef `json:"icon,omitempty"`
	// VisualKey is an optional Addressables key of the 3D drop visual.
	VisualKey string `json:"visual_key,omitempty"`
	// UseEffect is optional.
	UseEffect  *UseEffect `json:"use_effect,omitempty"`
	Deprecated bool       `json:"deprecated"`
}

// RewardTable maps mob types to a kill reward (per kill).
type RewardTable struct {
	ID string `json:"id"`
	// MobTypes lists the mob types this table rewards; MobTypeAny marks the
	// default table. A mob type appears in at most one table.
	MobTypes []string `json:"mob_types"`
	// Entries are positive per-kill deltas.
	Entries []Entry `json:"entries"`
}

// LootEntry is one independently rolled loot line.
type LootEntry struct {
	ItemID         string `json:"item_id"`
	ChancePermille int64  `json:"chance_permille"`
	Min            int64  `json:"min"`
	Max            int64  `json:"max"`
}

// LootTable is the server-side loot roll of one entity type (rolled by the
// game server, never by Nakama).
type LootTable struct {
	ID           string      `json:"id"`
	EntityType   string      `json:"entity_type"`
	DespawnTicks int64       `json:"despawn_ticks"`
	Entries      []LootEntry `json:"entries"`
}

// Vendor groups offers.
type Vendor struct {
	ID       string        `json:"id"`
	Name     LocalizedText `json:"name"`
	OfferIDs []string      `json:"offer_ids"`
}

// Offer is a vendor trade: take Cost, give Give.
type Offer struct {
	ID   string        `json:"id"`
	Name LocalizedText `json:"name"`
	// Cost entries are positive amounts to take.
	Cost []Entry `json:"cost"`
	// Give entries are positive amounts to give.
	Give             []Entry `json:"give"`
	LevelRequirement int64   `json:"level_requirement"`
}

// LevelCurve derives level from a character-held progression currency.
type LevelCurve struct {
	ResourceID string `json:"resource_id"`
	// Thresholds[i] is the amount needed for level i+1; non-decreasing,
	// starting at 0.
	Thresholds []int64 `json:"thresholds"`
}

// Bundle is a purchasable bundle.
type Bundle struct {
	ID   string        `json:"id"`
	Name LocalizedText `json:"name"`
	// Products maps a store (StoreApple, StoreGoogle, StoreSteam,
	// StoreFake) to that store's product id.
	Products map[string]string `json:"products"`
	// Give entries are positive amounts granted per purchase.
	Give []Entry `json:"give"`
}

// Catalog is the economy catalog document authored in the hub (ADR-34
// decisions 1, 2). Ids are unique per kind; currency and item ids are also
// unique together, since a changeset resource_id names either.
type Catalog struct {
	Schema        string        `json:"schema"`
	DefaultLocale string        `json:"default_locale"`
	Currencies    []Currency    `json:"currencies"`
	Items         []Item        `json:"items"`
	RewardTables  []RewardTable `json:"reward_tables"`
	LootTables    []LootTable   `json:"loot_tables"`
	Vendors       []Vendor      `json:"vendors"`
	Offers        []Offer       `json:"offers"`
	LevelCurve    *LevelCurve   `json:"level_curve,omitempty"`
	Bundles       []Bundle      `json:"bundles"`
}

// CatalogDocument is the stored envelope of one published catalog version.
type CatalogDocument struct {
	// Version is 1, 2, 3...; 0 means "nothing published" (DefaultCatalog).
	Version int64 `json:"version"`
	// Hash is the lowercase hex SHA-256 of the canonical catalog JSON
	// (encoding/json of Catalog).
	Hash string `json:"hash"`
	// PublishedAt is unix seconds.
	PublishedAt int64   `json:"published_at"`
	Actor       string  `json:"actor"`
	Reason      string  `json:"reason"`
	Catalog     Catalog `json:"catalog"`
}

// CurrencyGold is the id of the built-in default currency.
const CurrencyGold = "gold"

// DefaultGoldPerKill is the built-in kill reward (gold per kill) used when no
// catalog is published or no reward table matches.
const DefaultGoldPerKill = 10

// DefaultCatalog returns the built-in catalog in force before the first
// publish (version 0): currency gold, account-held, soft, no cap, and one
// default reward table ("*") of DefaultGoldPerKill gold per kill. It
// reproduces the pre-ADR-34 economy exactly.
func DefaultCatalog() Catalog {
	return Catalog{
		Schema:        CatalogSchema,
		DefaultLocale: DefaultLocale,
		Currencies: []Currency{{
			ID:     CurrencyGold,
			Name:   LocalizedText{DefaultLocale: "Gold"},
			Holder: HolderAccount,
			Kind:   KindSoft,
			Cap:    0,
		}},
		Items: []Item{},
		RewardTables: []RewardTable{{
			ID:       "default",
			MobTypes: []string{MobTypeAny},
			Entries:  []Entry{{ResourceID: CurrencyGold, Delta: DefaultGoldPerKill}},
		}},
		LootTables: []LootTable{},
		Vendors:    []Vendor{},
		Offers:     []Offer{},
		Bundles:    []Bundle{},
	}
}

// CurrencyByID returns the currency with the given id.
func (c *Catalog) CurrencyByID(id string) (Currency, bool) {
	for _, cur := range c.Currencies {
		if cur.ID == id {
			return cur, true
		}
	}
	return Currency{}, false
}

// ItemByID returns the item with the given id.
func (c *Catalog) ItemByID(id string) (Item, bool) {
	for _, it := range c.Items {
		if it.ID == id {
			return it, true
		}
	}
	return Item{}, false
}

// IsAccountCurrency reports whether id is an account-held currency.
func (c *Catalog) IsAccountCurrency(id string) bool {
	cur, ok := c.CurrencyByID(id)
	return ok && cur.Holder == HolderAccount
}

// RewardTableFor returns the reward table listing mobType, else the
// MobTypeAny table; ok is false when neither exists (the caller then uses
// DefaultGoldPerKill gold).
func (c *Catalog) RewardTableFor(mobType string) (RewardTable, bool) {
	var any RewardTable
	found := false
	for _, t := range c.RewardTables {
		for _, m := range t.MobTypes {
			if m == mobType {
				return t, true
			}
			if m == MobTypeAny && !found {
				any, found = t, true
			}
		}
	}
	return any, found
}

// BundleForProduct returns the bundle whose Products[store] equals productID.
func (c *Catalog) BundleForProduct(store, productID string) (Bundle, bool) {
	if productID == "" {
		return Bundle{}, false
	}
	for _, b := range c.Bundles {
		if b.Products[store] == productID {
			return b, true
		}
	}
	return Bundle{}, false
}
