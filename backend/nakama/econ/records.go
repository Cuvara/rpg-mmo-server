package econ

// Entry is one line of a changeset: a resource id (currency or item) and a
// signed delta. In catalog tables (reward, offer, bundle, sell value) deltas
// are positive amounts.
type Entry struct {
	ResourceID string `json:"resource_id"`
	Delta      int64  `json:"delta"`
}

// Changeset is the unit every economy change is expressed in (ADR-34
// decision 5): an operation id (the idempotency key), a reason, the catalog
// version the caller used and the entries. At most MaxChangesetEntries
// entries, each delta non-zero with |delta| <= MaxDelta, no resource id
// twice.
type Changeset struct {
	OperationID    string  `json:"operation_id"`
	Reason         string  `json:"reason"`
	CatalogVersion int64   `json:"catalog_version"`
	Entries        []Entry `json:"entries"`
}

// Receipt is the stored record of one applied account-side changeset:
// collection CollectionReceipts, key = operation id, owner = the user,
// permissions 0/0, written create-only in the same MultiUpdate as the wallet.
type Receipt struct {
	OperationID string `json:"operation_id"`
	UserID      string `json:"user_id"`
	Reason      string `json:"reason"`
	// CatalogVersion is the version the caller sent.
	CatalogVersion int64 `json:"catalog_version"`
	// CatalogVersionApplied is the current version the entries were checked
	// against (0 = DefaultCatalog).
	CatalogVersionApplied int64 `json:"catalog_version_applied"`
	// Entries are the requested entries (compared on replay).
	Entries []Entry `json:"entries"`
	// Applied are the account entries written to the wallet.
	Applied []Entry `json:"applied"`
	// BalancesAfter maps each applied resource id (unscoped) to its balance
	// after the operation.
	BalancesAfter map[string]int64 `json:"balances_after"`
	Source        string           `json:"source"`
	Actor         string           `json:"actor,omitempty"`
	CreatedAt     int64            `json:"created_at"`
}

// EconomyState is the per-user serialisation object: collection
// CollectionState, key StateKey, owner = the user, permissions 0/0. Every
// apply writes it with the version it read ("*" when absent), so two
// concurrent applies for one user cannot both commit against the same
// balances. Its value changes on every write (Nakama versions are a hash of
// the value).
type EconomyState struct {
	LastOperationID string `json:"last_operation_id"`
	UpdatedAt       int64  `json:"updated_at"`
	// Applies counts committed applies for this user in this game.
	Applies int64 `json:"applies"`
}

// AuditRecord is an operator wallet adjustment: collection CollectionAudit,
// key = operation id, owner = the target user, permissions 0/0, create-only
// in the same MultiUpdate as the wallet change and the receipt.
type AuditRecord struct {
	OperationID string  `json:"operation_id"`
	UserID      string  `json:"user_id"`
	Actor       string  `json:"actor"`
	Reason      string  `json:"reason"`
	Entries     []Entry `json:"entries"`
	// Before and After map each adjusted resource id (unscoped) to its
	// balance before and after.
	Before    map[string]int64 `json:"before"`
	After     map[string]int64 `json:"after"`
	CreatedAt int64            `json:"created_at"`
}

// Delivery is a pending grant of character-held resources (character
// currencies and items) that the game server applies as a changeset with the
// delivery id as operation id, then acks: collection CollectionDeliveries,
// key = delivery id, owner = the user, permissions 0/0, created create-only;
// the ack is a version-checked update.
type Delivery struct {
	DeliveryID string `json:"delivery_id"`
	UserID     string `json:"user_id"`
	// CharacterID targets one character; empty = any character of the user
	// (the first to enter the world).
	CharacterID string  `json:"character_id,omitempty"`
	Entries     []Entry `json:"entries"`
	Reason      string  `json:"reason"`
	Actor       string  `json:"actor,omitempty"`
	// Source is SourceAdmin or SourcePurchase.
	Source         string `json:"source"`
	CatalogVersion int64  `json:"catalog_version"`
	// State is DeliveryPending or DeliveryAcked.
	State     string `json:"state"`
	CreatedAt int64  `json:"created_at"`
	AckedAt   int64  `json:"acked_at,omitempty"`
	// AppliedCharacterID is the character the game server applied it to.
	AppliedCharacterID string `json:"applied_character_id,omitempty"`
}

// PurchaseRecord is one granted store transaction: collection
// CollectionPurchases, key PurchaseKey(store, transaction id), owner = the
// system user, permissions 0/0, create-only in the same MultiUpdate as the
// wallet change, the receipt and the delivery.
type PurchaseRecord struct {
	Store         string `json:"store"`
	TransactionID string `json:"transaction_id"`
	ProductID     string `json:"product_id"`
	BundleID      string `json:"bundle_id"`
	UserID        string `json:"user_id"`
	// OperationID is PurchaseOperationID(store, transaction id).
	OperationID string `json:"operation_id"`
	// AccountEntries are the bundle entries applied to the wallet.
	AccountEntries []Entry `json:"account_entries"`
	// BalancesAfter maps each account entry's resource id to its balance
	// after the grant.
	BalancesAfter map[string]int64 `json:"balances_after,omitempty"`
	// DeliveryID is set when the bundle had character-held entries.
	DeliveryID     string `json:"delivery_id,omitempty"`
	CatalogVersion int64  `json:"catalog_version"`
	// Environment is EnvironmentSandbox, EnvironmentProduction or
	// EnvironmentFake.
	Environment  string `json:"environment"`
	PurchaseTime int64  `json:"purchase_time,omitempty"`
	CreatedAt    int64  `json:"created_at"`
}
