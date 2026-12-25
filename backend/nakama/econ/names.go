package econ

import (
	"strconv"
	"strings"
	"time"
)

// RPC names of economy v1 (ADR-34). reward_kills, reward_kill and submit_kill
// keep their names in package economy.
const (
	// RPCCatalogPublish publishes a validated catalog document. Server-only.
	RPCCatalogPublish = "admin_catalog_publish"
	// RPCCatalogGet reads the current (or a given) catalog version. Client
	// sessions (rate-limited) and server callers.
	RPCCatalogGet = "catalog_get"
	// RPCEconomyApply applies an account-side changeset. Server-only.
	RPCEconomyApply = "economy_apply"
	// RPCWalletAdjust is the operator wallet adjustment with audit. Server-only.
	RPCWalletAdjust = "admin_wallet_adjust"
	// RPCDeliver creates a delivery of character-held resources. Server-only.
	RPCDeliver = "admin_deliver"
	// RPCDeliveryListPending lists a user's pending deliveries. Server-only.
	RPCDeliveryListPending = "delivery_list_pending"
	// RPCDeliveryAck marks a delivery applied by the game server. Server-only.
	RPCDeliveryAck = "delivery_ack"
	// RPCLedgerList pages a user's wallet ledger for one game. Server-only.
	RPCLedgerList = "admin_ledger_list"
	// RPCPurchaseList pages the purchase records of one game. Server-only.
	RPCPurchaseList = "admin_purchase_list"
	// RPCPlayerSearch finds players by exact user id or username. Server-only.
	RPCPlayerSearch = "admin_player_search"
	// RPCPurchaseValidate validates a store receipt and grants its bundle.
	// Client sessions only (rate-limited); the user comes from the session.
	RPCPurchaseValidate = "purchase_validate"
)

// Storage collection names (bare; scope with gamectx.Scoped per game).
const (
	// CollectionCatalog holds the system-owned catalog: key CatalogCurrentKey
	// (latest) and CatalogVersionKey(n) (immutable history).
	CollectionCatalog = "economy_catalog"
	// CollectionReceipts holds one user-owned Receipt per applied operation id.
	CollectionReceipts = "economy_receipts"
	// CollectionState holds one user-owned EconomyState object (key
	// StateKey) whose version serialises concurrent applies for one user.
	CollectionState = "economy_state"
	// CollectionAudit holds one AuditRecord per operator wallet adjustment,
	// owned by the target user, keyed by operation id.
	CollectionAudit = "admin_audit"
	// CollectionDeliveries holds user-owned Delivery objects keyed by
	// delivery id.
	CollectionDeliveries = "deliveries"
	// CollectionPurchases holds system-owned PurchaseRecord objects keyed by
	// PurchaseKey(store, transaction id).
	CollectionPurchases = "purchases"
	// CollectionRewardReceipts is the reward_kills batch receipt collection
	// (owned by package economy, listed here for the before-hooks).
	CollectionRewardReceipts = "reward_receipts"
)

// SystemCollections lists every bare collection that only the server writes.
// The storage before-hooks refuse a client write or delete touching any of
// them, bare or game-scoped (see IsSystemCollection).
var SystemCollections = []string{
	CollectionCatalog,
	CollectionReceipts,
	CollectionState,
	CollectionAudit,
	CollectionDeliveries,
	CollectionPurchases,
	CollectionRewardReceipts,
}

// IsSystemCollection reports whether collection is a system collection in
// any game scope: the bare name, or "<prefix>.<name>" for any prefix. It
// matches on the part after the last '.', so it fails closed for game ids
// that are not (or no longer) in the GAMES allow-list.
func IsSystemCollection(collection string) bool {
	base := collection
	if i := strings.LastIndexByte(collection, '.'); i >= 0 {
		base = collection[i+1:]
	}
	for _, name := range SystemCollections {
		if base == name {
			return true
		}
	}
	return false
}

// Fixed storage keys.
const (
	// CatalogCurrentKey is the key of the latest published catalog document.
	CatalogCurrentKey = "current"
	// StateKey is the key of the per-user EconomyState object.
	StateKey = "state"
)

// CatalogVersionKey returns the immutable history key of catalog version n:
// "v<n>".
func CatalogVersionKey(version int64) string {
	return "v" + strconv.FormatInt(version, 10)
}

// PurchaseKey returns the purchases collection key "<store>.<transaction_id>".
func PurchaseKey(store, transactionID string) string {
	return store + "." + transactionID
}

// PurchaseOperationID returns the operation id (and the delivery id) used for
// a purchase: "purchase.<store>.<transaction_id>".
func PurchaseOperationID(store, transactionID string) string {
	return "purchase." + PurchaseKey(store, transactionID)
}

// Stores accepted by purchase_validate and used as Bundle.Products keys.
const (
	StoreApple  = "apple"
	StoreGoogle = "google"
	StoreSteam  = "steam"
	StoreFake   = "fake"
)

// Stores lists every store name in a stable order.
var Stores = []string{StoreApple, StoreGoogle, StoreSteam, StoreFake}

// Purchase environments recorded in PurchaseRecord.Environment.
const (
	EnvironmentSandbox    = "sandbox"
	EnvironmentProduction = "production"
	EnvironmentFake       = "fake"
)

// EnvFakePurchases is the Nakama runtime environment key that enables the
// fake purchase validator when set to "true". Never set it in production.
const EnvFakePurchases = "ECONOMY_FAKE_PURCHASES"

// Delivery states.
const (
	DeliveryPending = "pending"
	DeliveryAcked   = "acked"
)

// Sources recorded in receipts, deliveries and wallet ledger metadata.
const (
	// SourceEconomyApply is the default source of an economy_apply call that
	// sends none.
	SourceEconomyApply = "economy_apply"
	// SourceAdmin marks operator actions (admin_wallet_adjust, admin_deliver).
	SourceAdmin = "admin"
	// SourcePurchase marks purchase_validate grants and deliveries.
	SourcePurchase = "purchase"
)

// Wallet ledger metadata keys written by every economy wallet update. The
// key MetaGameID is present only for a non-default game.
const (
	MetaOperationID    = "operation_id"
	MetaReason         = "reason"
	MetaSource         = "source"
	MetaCatalogVersion = "catalog_version"
	MetaActor          = "actor"
	MetaGameID         = "game_id"
	// MetaStore and MetaTransactionID are added by purchase_validate.
	MetaStore         = "store"
	MetaTransactionID = "transaction_id"
)

// Request limits shared by the economy RPCs.
const (
	// MaxChangesetEntries bounds the entries of one changeset.
	MaxChangesetEntries = 64
	// MaxDelta bounds |delta| of one entry.
	MaxDelta = int64(1_000_000_000_000)
	// MaxReasonLen bounds a reason string (bytes).
	MaxReasonLen = 256
	// MaxActorLen bounds an actor string (bytes).
	MaxActorLen = 128
	// MaxIDLen bounds a resource, table, vendor, offer or bundle id.
	MaxIDLen = 64
	// MaxOperationIDLen bounds an operation id or a delivery id.
	MaxOperationIDLen = 128
	// DefaultListLimit is the page size of the list RPCs when none is sent.
	DefaultListLimit = 50
	// MaxListLimit is the largest page size of the list RPCs.
	MaxListLimit = 100
	// MaxValidationErrors bounds the errors a refused publish reports.
	MaxValidationErrors = 20
	// MaxApplyAttempts bounds ledger.Apply's retries on a version conflict
	// of the economy_state object (the first attempt plus retries).
	MaxApplyAttempts = 3
	// MaxCatalogBytes bounds the canonical JSON of a published catalog.
	MaxCatalogBytes = 1 << 20
)

// Rate limits of the client-facing economy RPCs, per authenticated user id
// (shared/ratelimit). Server callers (no session) are not limited.
const (
	CatalogGetRatePerSec       = 1
	CatalogGetBurst            = 10
	PurchaseValidateRatePerSec = 1
	PurchaseValidateBurst      = 5
	// RateLimitIdleTTL is how long an idle user's bucket is kept.
	RateLimitIdleTTL = 10 * time.Minute
)

// ValidID reports whether s is a valid resource, table, vendor, offer or
// bundle id: ^[a-z0-9_]{1,64}$ (the content id rule).
func ValidID(s string) bool {
	if len(s) == 0 || len(s) > MaxIDLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// ValidOperationID reports whether s is a valid operation or delivery id:
// ^[A-Za-z0-9_.:-]{1,128}$.
func ValidOperationID(s string) bool {
	if len(s) == 0 || len(s) > MaxOperationIDLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '_' || c == '.' || c == ':' || c == '-') {
			return false
		}
	}
	return true
}
