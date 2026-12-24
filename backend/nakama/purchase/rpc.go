package purchase

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/analytics"
	"github.com/duycuong/rpg-mmo/nakama/catalog"
	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/ledger"
	"github.com/duycuong/rpg-mmo/shared/ratelimit"
	"github.com/heroiclabs/nakama-common/runtime"
)

var purchaseLimiter = ratelimit.NewLimiter(econ.PurchaseValidateRatePerSec, econ.PurchaseValidateBurst, econ.RateLimitIdleTTL)

func init() { purchaseLimiter.StartCleanup(time.Minute) }

// ValidateRPC implements purchase_validate. Register this handler directly;
// authentication, fake-store gating and the per-user limit are enforced here.
func ValidateRPC(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return purchaseValidateCore(ctx, logger, nk, payload, time.Now, StoreValidator{AppleClient: nk, GoogleClient: nk})
}

// NewValidateRPC injects a validator, for example a StoreValidator with a Steam
// client. The session, fake-store gate and rate limit still apply.
func NewValidateRPC(validator Validator) func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, string) (string, error) {
	return func(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
		return purchaseValidateCore(ctx, logger, nk, payload, time.Now, validator)
	}
}

func purchaseValidateCore(ctx context.Context, logger runtime.Logger, nk econ.NK, payload string, now func() time.Time, validator Validator) (string, error) {
	userID := econ.SessionUserID(ctx)
	if userID == "" {
		return "", econ.ErrSessionRequired
	}
	at := now()
	if !purchaseLimiter.AllowAt(userID, at) {
		return "", econ.ErrRateLimited
	}
	var req econ.PurchaseValidateRequest
	if !isObject(payload) || json.Unmarshal([]byte(payload), &req) != nil {
		return "", econ.ErrInvalidPayload
	}
	switch req.Store {
	case econ.StoreApple, econ.StoreGoogle, econ.StoreSteam, econ.StoreFake:
	default:
		return "", invalidStore()
	}
	if strings.TrimSpace(req.Receipt) == "" {
		return "", econ.Refuse(econ.CodeInvalidArgument, econ.ReasonInvalidField, "receipt")
	}
	game, err := econ.ResolveGame(ctx, logger, req.GameID)
	if err != nil {
		return "", err
	}
	// Enforce the gate even when a custom validator is injected.
	if req.Store == econ.StoreFake {
		env, _ := ctx.Value(runtime.RUNTIME_CTX_ENV).(map[string]string)
		if env[econ.EnvFakePurchases] != "true" {
			return "", econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonFakePurchasesDisabled, "")
		}
	}
	if validator == nil {
		return "", unavailable()
	}
	validated, err := validator.Validate(ctx, userID, req.Store, req.Receipt)
	if err != nil {
		// Provider errors may include a receipt. Return only our documented
		// refusals, never the original error text or a raw provider response.
		switch econ.ReasonOf(err) {
		case econ.ReasonFakePurchasesDisabled, econ.ReasonStoreUnavailable, econ.ReasonPurchaseOwnedByOtherUser:
			return "", econ.Refuse(econ.CodeOf(err), econ.ReasonOf(err), "")
		default:
			return "", invalidReceipt()
		}
	}
	validated, err = checked(validated, req.Store)
	if err != nil {
		return "", err
	}
	response, err := grant(ctx, nk, game, userID, validated, at.Unix())
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(response)
	if err != nil {
		return "", econ.ErrInternal
	}
	return string(raw), nil
}

func grant(ctx context.Context, nk econ.NK, game, userID string, validated Validated, now int64) (econ.PurchaseValidateResponse, error) {
	document, err := catalog.Load(ctx, nk, game)
	if err != nil {
		return econ.PurchaseValidateResponse{}, econ.ErrInternal
	}
	bundle, found := document.Catalog.BundleForProduct(validated.Store, validated.ProductID)
	if !found {
		return econ.PurchaseValidateResponse{}, econ.Refuse(econ.CodeNotFound, econ.ReasonUnknownProduct, validated.ProductID)
	}
	// The contract resolves the product before checking the transaction. Once
	// found, a replay uses the original stored grant, not today's bundle entries.
	if stored, err := readPurchase(ctx, nk, game, validated.Store, validated.TransactionID); err != nil {
		return econ.PurchaseValidateResponse{}, err
	} else if stored != nil {
		return purchaseResult(stored, userID, true)
	}
	account, deferred, err := splitEntries(document.Catalog, bundle.Give)
	if err != nil {
		return econ.PurchaseValidateResponse{}, err
	}
	operationID := econ.PurchaseOperationID(validated.Store, validated.TransactionID)
	record := econ.PurchaseRecord{Store: validated.Store, TransactionID: validated.TransactionID,
		ProductID: validated.ProductID, BundleID: bundle.ID, UserID: userID, OperationID: operationID,
		AccountEntries: account, CatalogVersion: document.Version, Environment: validated.Environment,
		PurchaseTime: validated.PurchaseTime, CreatedAt: now}
	var deliveryWrite *runtime.StorageWrite
	if len(deferred) != 0 {
		record.DeliveryID = operationID
		deliveryWrite, err = ledger.NewDeliveryWrite(game, econ.Delivery{DeliveryID: operationID, UserID: userID,
			Entries: deferred, Reason: econ.SourcePurchase, Source: econ.SourcePurchase,
			CatalogVersion: document.Version, CreatedAt: now})
		if err != nil {
			return econ.PurchaseValidateResponse{}, err
		}
	}
	result, applyErr := ledger.Apply(ctx, nk, game, ledger.ApplyInput{
		UserID: userID, OperationID: operationID, Reason: econ.SourcePurchase, Source: econ.SourcePurchase,
		CatalogVersion: document.Version, CatalogVersionApplied: document.Version, Catalog: document.Catalog,
		Entries: account, Now: now,
		Metadata: map[string]interface{}{econ.MetaStore: validated.Store, econ.MetaTransactionID: validated.TransactionID},
		ExtraWrites: func(_, after map[string]int64) ([]*runtime.StorageWrite, error) {
			copy := record
			copy.BalancesAfter = after
			raw, err := json.Marshal(copy)
			if err != nil {
				return nil, econ.ErrInternal
			}
			writes := []*runtime.StorageWrite{{Collection: gamectx.Scoped(game, econ.CollectionPurchases),
				Key: econ.PurchaseKey(validated.Store, validated.TransactionID), UserID: "", Value: string(raw),
				Version: "*", PermissionRead: 0, PermissionWrite: 0}}
			if deliveryWrite != nil {
				writes = append(writes, deliveryWrite)
			}
			return writes, nil
		},
	})
	// A competing user has a different receipt owner, so ledger.Apply cannot
	// recover that race. The system-owned purchase is authoritative for both
	// same-user replays and cross-user conflicts, including lost commit replies.
	stored, err := readPurchase(ctx, nk, game, validated.Store, validated.TransactionID)
	if err != nil {
		return econ.PurchaseValidateResponse{}, err
	}
	if stored != nil {
		response, err := purchaseResult(stored, userID, applyErr != nil || result.Replayed)
		// Analytics (ADR 0004): emit only for a NEW grant, which is the one path
		// where Apply succeeded and did not report a replay. A lost commit reply
		// (applyErr != nil with the purchase stored) is treated as a replay and
		// emits nothing: the grant may have been counted by an earlier attempt, and
		// the event is best effort (a missed event is accepted, a duplicate is not).
		// The early readPurchase replay above returns before this point.
		if err == nil && applyErr == nil && !result.Replayed {
			analytics.Default().Purchase(game, userID, validated.Store, validated.ProductID,
				bundle.ID, validated.Environment, validated.TransactionID)
		}
		return response, err
	}
	if applyErr != nil {
		return econ.PurchaseValidateResponse{}, applyErr
	}
	return econ.PurchaseValidateResponse{}, econ.ErrInternal
}

func splitEntries(catalog econ.Catalog, entries []econ.Entry) ([]econ.Entry, []econ.Entry, error) {
	account, deferred := []econ.Entry{}, []econ.Entry{}
	if len(entries) == 0 || len(entries) > econ.MaxChangesetEntries {
		return nil, nil, econ.ErrInternal
	}
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if !econ.ValidID(entry.ResourceID) || seen[entry.ResourceID] || entry.Delta <= 0 || entry.Delta > econ.MaxDelta {
			return nil, nil, econ.ErrInternal
		}
		seen[entry.ResourceID] = true
		if currency, ok := catalog.CurrencyByID(entry.ResourceID); ok {
			switch currency.Holder {
			case econ.HolderAccount:
				account = append(account, entry)
			case econ.HolderCharacter:
				deferred = append(deferred, entry)
			default:
				return nil, nil, econ.ErrInternal
			}
		} else if _, ok := catalog.ItemByID(entry.ResourceID); ok {
			deferred = append(deferred, entry)
		} else {
			return nil, nil, econ.ErrInternal
		}
	}
	return account, deferred, nil
}

func readPurchase(ctx context.Context, nk econ.NK, game, store, transactionID string) (*econ.PurchaseRecord, error) {
	objects, err := nk.StorageRead(ctx, []*runtime.StorageRead{{Collection: gamectx.Scoped(game, econ.CollectionPurchases),
		Key: econ.PurchaseKey(store, transactionID), UserID: ""}})
	if err != nil {
		return nil, econ.ErrInternal
	}
	if len(objects) == 0 {
		return nil, nil
	}
	var record econ.PurchaseRecord
	if json.Unmarshal([]byte(objects[0].GetValue()), &record) != nil || record.Store != store ||
		record.TransactionID != transactionID || record.UserID == "" || record.BundleID == "" ||
		record.OperationID != econ.PurchaseOperationID(store, transactionID) ||
		(len(record.AccountEntries) != 0 && record.BalancesAfter == nil) {
		return nil, econ.ErrInternal
	}
	return &record, nil
}

func purchaseResult(record *econ.PurchaseRecord, userID string, replayed bool) (econ.PurchaseValidateResponse, error) {
	if record.UserID != userID {
		return econ.PurchaseValidateResponse{}, ownedByOtherUser()
	}
	balances := make(map[string]int64, len(record.BalancesAfter))
	for id, balance := range record.BalancesAfter {
		balances[id] = balance
	}
	return econ.PurchaseValidateResponse{Success: true, Replayed: replayed, Store: record.Store,
		TransactionID: record.TransactionID, BundleID: record.BundleID,
		Applied: append([]econ.Entry{}, record.AccountEntries...), Balances: balances, DeliveryID: record.DeliveryID}, nil
}
