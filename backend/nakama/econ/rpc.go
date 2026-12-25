package econ

// --- admin_catalog_publish (server-only) ---

// CatalogPublishRequest is the admin_catalog_publish payload.
type CatalogPublishRequest struct {
	GameID string `json:"game_id,omitempty"`
	// ExpectedVersion must equal the current version (0 for the first
	// publish), else catalog_version_conflict.
	ExpectedVersion int64  `json:"expected_version"`
	Actor           string `json:"actor"`
	Reason          string `json:"reason"`
	// DryRun validates and checks the publish rules without writing.
	DryRun  bool    `json:"dry_run,omitempty"`
	Catalog Catalog `json:"catalog"`
}

// CatalogPublishResponse is the admin_catalog_publish response.
type CatalogPublishResponse struct {
	Success bool `json:"success"`
	DryRun  bool `json:"dry_run"`
	// Version is the published version (or, on a dry run, the version a
	// publish would create).
	Version         int64  `json:"version"`
	Hash            string `json:"hash"`
	PreviousVersion int64  `json:"previous_version"`
	// PublishedAt is unix seconds; 0 on a dry run.
	PublishedAt int64 `json:"published_at"`
}

// --- catalog_get (client session or server) ---

// CatalogGetRequest is the catalog_get payload; every field is optional.
type CatalogGetRequest struct {
	GameID string `json:"game_id,omitempty"`
	// Version selects a history version; 0 or absent = current.
	Version int64 `json:"version,omitempty"`
	// IfHash equal to the current hash answers NotModified without the
	// catalog (cheap poll). Ignored when Version is set.
	IfHash string `json:"if_hash,omitempty"`
}

// CatalogGetResponse is the catalog_get response. With nothing published it
// is {"version":0,"published":false} and no catalog.
type CatalogGetResponse struct {
	Version     int64    `json:"version"`
	Hash        string   `json:"hash,omitempty"`
	Published   bool     `json:"published"`
	NotModified bool     `json:"not_modified,omitempty"`
	PublishedAt int64    `json:"published_at,omitempty"`
	Catalog     *Catalog `json:"catalog,omitempty"`
}

// --- economy_apply (server-only) ---

// ApplyRequest is the economy_apply payload.
type ApplyRequest struct {
	GameID         string  `json:"game_id,omitempty"`
	UserID         string  `json:"user_id"`
	OperationID    string  `json:"operation_id"`
	Reason         string  `json:"reason"`
	CatalogVersion int64   `json:"catalog_version"`
	Entries        []Entry `json:"entries"`
	// Source is recorded in the receipt and ledger metadata; default
	// SourceEconomyApply.
	Source string `json:"source,omitempty"`
}

// ApplyResponse is the economy_apply response (and the base of the
// admin_wallet_adjust response).
type ApplyResponse struct {
	Success     bool   `json:"success"`
	Replayed    bool   `json:"replayed"`
	OperationID string `json:"operation_id"`
	// CatalogVersion is the version the entries were checked against.
	CatalogVersion int64   `json:"catalog_version"`
	Applied        []Entry `json:"applied"`
	// Balances maps each applied resource id (unscoped) to its balance after
	// this operation (the stored balances on a replay).
	Balances map[string]int64 `json:"balances"`
}

// --- admin_wallet_adjust (server-only) ---

// WalletAdjustRequest is the admin_wallet_adjust payload.
type WalletAdjustRequest struct {
	GameID      string  `json:"game_id,omitempty"`
	UserID      string  `json:"user_id"`
	OperationID string  `json:"operation_id"`
	Actor       string  `json:"actor"`
	Reason      string  `json:"reason"`
	Entries     []Entry `json:"entries"`
}

// WalletAdjustResponse is the admin_wallet_adjust response.
type WalletAdjustResponse struct {
	ApplyResponse
	// AuditKey is the admin_audit key (the operation id).
	AuditKey string `json:"audit_key"`
}

// --- admin_deliver (server-only) ---

// DeliverRequest is the admin_deliver payload.
type DeliverRequest struct {
	GameID      string  `json:"game_id,omitempty"`
	UserID      string  `json:"user_id"`
	CharacterID string  `json:"character_id,omitempty"`
	DeliveryID  string  `json:"delivery_id"`
	Actor       string  `json:"actor"`
	Reason      string  `json:"reason"`
	Entries     []Entry `json:"entries"`
}

// DeliverResponse is the admin_deliver response.
type DeliverResponse struct {
	Success  bool     `json:"success"`
	Replayed bool     `json:"replayed"`
	Delivery Delivery `json:"delivery"`
}

// --- delivery_list_pending (server-only) ---

// DeliveryListPendingRequest is the delivery_list_pending payload.
type DeliveryListPendingRequest struct {
	GameID      string `json:"game_id,omitempty"`
	UserID      string `json:"user_id"`
	CharacterID string `json:"character_id,omitempty"`
	// Limit is 1..MaxListLimit; 0 = DefaultListLimit.
	Limit  int    `json:"limit,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

// DeliveryListPendingResponse is the delivery_list_pending response.
type DeliveryListPendingResponse struct {
	Deliveries []Delivery `json:"deliveries"`
	// Cursor is "" on the last page.
	Cursor string `json:"cursor,omitempty"`
}

// --- delivery_ack (server-only) ---

// DeliveryAckRequest is the delivery_ack payload.
type DeliveryAckRequest struct {
	GameID      string `json:"game_id,omitempty"`
	UserID      string `json:"user_id"`
	DeliveryID  string `json:"delivery_id"`
	CharacterID string `json:"character_id"`
}

// DeliveryAckResponse is the delivery_ack response.
type DeliveryAckResponse struct {
	Success  bool     `json:"success"`
	Replayed bool     `json:"replayed"`
	Delivery Delivery `json:"delivery"`
}

// --- admin_ledger_list (server-only) ---

// LedgerListRequest is the admin_ledger_list payload.
type LedgerListRequest struct {
	GameID string `json:"game_id,omitempty"`
	UserID string `json:"user_id"`
	Limit  int    `json:"limit,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

// LedgerItem is one wallet ledger row of the requested game, with changeset
// keys unscoped.
type LedgerItem struct {
	ID        string                 `json:"id"`
	Changeset map[string]int64       `json:"changeset"`
	Metadata  map[string]interface{} `json:"metadata"`
	// CreateTime and UpdateTime are unix seconds.
	CreateTime int64 `json:"create_time"`
	UpdateTime int64 `json:"update_time"`
}

// LedgerListResponse is the admin_ledger_list response.
type LedgerListResponse struct {
	Items  []LedgerItem `json:"items"`
	Cursor string       `json:"cursor,omitempty"`
}

// --- admin_purchase_list (server-only) ---

// PurchaseListRequest is the admin_purchase_list payload.
type PurchaseListRequest struct {
	GameID string `json:"game_id,omitempty"`
	// UserID, when set, filters within each page.
	UserID string `json:"user_id,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

// PurchaseListResponse is the admin_purchase_list response.
type PurchaseListResponse struct {
	Purchases []PurchaseRecord `json:"purchases"`
	Cursor    string           `json:"cursor,omitempty"`
}

// --- admin_player_search (server-only) ---

// MaxPlayerSearchQueryLen bounds the admin_player_search query (bytes).
const MaxPlayerSearchQueryLen = 128

// PlayerSearchRequest is the admin_player_search payload. Query is matched
// exactly, as a user id (canonical UUID) and as a username.
type PlayerSearchRequest struct {
	GameID string `json:"game_id,omitempty"`
	Query  string `json:"query"`
}

// PlayerCharacter is one roster entry of a found player in the requested game.
type PlayerCharacter struct {
	CharacterID string `json:"character_id"`
	Name        string `json:"name"`
	Slot        int    `json:"slot"`
}

// PlayerSummary is one admin_player_search match.
type PlayerSummary struct {
	UserID      string `json:"user_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	// CreateTime is unix seconds.
	CreateTime int64 `json:"create_time"`
	Online     bool  `json:"online"`
	// Characters is the roster of the requested game in slot order, never
	// null.
	Characters []PlayerCharacter `json:"characters"`
}

// PlayerSearchResponse is the admin_player_search response: at most two
// players (the id match first, then the username match), never null.
type PlayerSearchResponse struct {
	Players []PlayerSummary `json:"players"`
}

// --- purchase_validate (client session only) ---

// PurchaseValidateRequest is the purchase_validate payload. The beneficiary
// is the session user, never a payload field.
type PurchaseValidateRequest struct {
	GameID string `json:"game_id,omitempty"`
	// Store is StoreApple, StoreGoogle, StoreSteam or StoreFake.
	Store string `json:"store"`
	// Receipt is the store's receipt payload as the client SDK returns it
	// (for StoreFake: JSON {"transaction_id","product_id"}).
	Receipt string `json:"receipt"`
}

// PurchaseValidateResponse is the purchase_validate response.
type PurchaseValidateResponse struct {
	Success       bool             `json:"success"`
	Replayed      bool             `json:"replayed"`
	Store         string           `json:"store"`
	TransactionID string           `json:"transaction_id"`
	BundleID      string           `json:"bundle_id"`
	Applied       []Entry          `json:"applied"`
	Balances      map[string]int64 `json:"balances"`
	DeliveryID    string           `json:"delivery_id,omitempty"`
}

// --- reward_kills v2 (server-only; handled in package economy) ---

// RewardKillsRequest is the reward_kills payload, v1 and v2. Exactly one of
// Kills (v1, meaning {"*": kills}) and KillsByType (v2) is set.
type RewardKillsRequest struct {
	GameID string `json:"game_id,omitempty"`
	UserID string `json:"user_id"`
	// Kills is the v1 total kill count.
	Kills int64 `json:"kills,omitempty"`
	// KillsByType is the v2 kill count per mob type; every count >= 1.
	KillsByType map[string]int64 `json:"kills_by_type,omitempty"`
	// CatalogVersion is the version the game server resolved with
	// (recorded; Nakama resolves against its current version).
	CatalogVersion int64  `json:"catalog_version,omitempty"`
	MapID          string `json:"map_id"`
	BatchID        string `json:"batch_id"`
}

// RewardKillsResponse is the reward_kills response, v1 fields unchanged.
type RewardKillsResponse struct {
	Success  bool   `json:"success"`
	Status   string `json:"status"`
	Replayed bool   `json:"replayed"`
	// Gold is the gold granted by this batch (v1 field).
	Gold int64 `json:"gold"`
	// Balance is the gold balance after the grant; omitted on replays.
	Balance          int64  `json:"balance,omitempty"`
	Score            int64  `json:"score"`
	Rank             int64  `json:"rank"`
	LeaderboardError string `json:"leaderboard_error,omitempty"`
	// Granted maps each account currency id to the amount granted.
	Granted        map[string]int64 `json:"granted"`
	CatalogVersion int64            `json:"catalog_version"`
	// Capped lists currencies whose grant was clamped to the cap.
	Capped []string `json:"capped,omitempty"`
}
