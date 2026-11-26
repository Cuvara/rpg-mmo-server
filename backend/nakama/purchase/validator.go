// Package purchase validates store transactions and grants catalog bundles.
// Receipts and provider responses are never stored or logged by this package.
package purchase

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Validator returns only the verified facts needed to grant a bundle. A
// transaction id must identify the individual purchase, rather than its SKU.
type Validator interface {
	Validate(ctx context.Context, userID, store, receipt string) (Validated, error)
}

// PurchaseValidator is the explicit name for the purchase validation seam.
type PurchaseValidator = Validator

// Validated contains no receipt, credential or raw provider response.
type Validated struct {
	Store         string
	TransactionID string
	ProductID     string
	Environment   string
	PurchaseTime  int64
}

// Fake accepts synthetic JSON receipts only when Nakama's runtime environment
// explicitly enables it. A process environment variable alone cannot enable it.
type Fake struct{}

func (Fake) Validate(ctx context.Context, userID, store, receipt string) (Validated, error) {
	if store != econ.StoreFake {
		return Validated{}, invalidStore()
	}
	env, _ := ctx.Value(runtime.RUNTIME_CTX_ENV).(map[string]string)
	if env[econ.EnvFakePurchases] != "true" {
		return Validated{}, econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonFakePurchasesDisabled, "")
	}
	var input struct {
		TransactionID string `json:"transaction_id"`
		ProductID     string `json:"product_id"`
	}
	if !isObject(receipt) || json.Unmarshal([]byte(receipt), &input) != nil || strings.TrimSpace(userID) == "" {
		return Validated{}, invalidReceipt()
	}
	v := Validated{Store: store, TransactionID: input.TransactionID, ProductID: input.ProductID, Environment: econ.EnvironmentFake}
	return checked(v, store)
}

// AppleClient is satisfied by runtime.NakamaModule and econ.NK. Store credentials
// belong to Nakama configuration; the wrapper passes no password override.
type AppleClient interface {
	PurchaseValidateApple(context.Context, string, string, bool, ...string) (*api.ValidatePurchaseResponse, error)
}

type Apple struct{ NK AppleClient }

func (a Apple) Validate(ctx context.Context, userID, store, receipt string) (Validated, error) {
	if store != econ.StoreApple {
		return Validated{}, invalidStore()
	}
	if a.NK == nil {
		return Validated{}, unavailable()
	}
	response, err := a.NK.PurchaseValidateApple(ctx, userID, receipt, true)
	return fromNakama(response, err, userID, store, api.StoreProvider_APPLE_APP_STORE)
}

// GoogleClient uses Nakama's configured credentials without overrides.
type GoogleClient interface {
	PurchaseValidateGoogle(context.Context, string, string, bool, ...struct {
		ClientEmail string
		PrivateKey  string
	}) (*api.ValidatePurchaseResponse, error)
}

type Google struct{ NK GoogleClient }

func (g Google) Validate(ctx context.Context, userID, store, receipt string) (Validated, error) {
	if store != econ.StoreGoogle {
		return Validated{}, invalidStore()
	}
	if g.NK == nil {
		return Validated{}, unavailable()
	}
	response, err := g.NK.PurchaseValidateGoogle(ctx, userID, receipt, true)
	return fromNakama(response, err, userID, store, api.StoreProvider_GOOGLE_PLAY_STORE)
}

func fromNakama(response *api.ValidatePurchaseResponse, err error, userID, store string, provider api.StoreProvider) (Validated, error) {
	if err != nil || len(response.GetValidatedPurchases()) == 0 {
		return Validated{}, invalidReceipt()
	}
	// The public contract grants the first validated purchase in the response.
	// SeenBefore is deliberately ignored: our atomic record controls grants.
	p := response.GetValidatedPurchases()[0]
	if p == nil || p.GetStore() != provider || p.GetRefundTime().GetSeconds() > 0 {
		return Validated{}, invalidReceipt()
	}
	if p.GetUserId() != "" && p.GetUserId() != userID {
		return Validated{}, ownedByOtherUser()
	}
	var environment string
	switch p.GetEnvironment() {
	case api.StoreEnvironment_SANDBOX:
		environment = econ.EnvironmentSandbox
	case api.StoreEnvironment_PRODUCTION:
		environment = econ.EnvironmentProduction
	default:
		return Validated{}, invalidReceipt()
	}
	if p.GetPurchaseTime() != nil && p.GetPurchaseTime().CheckValid() != nil {
		return Validated{}, invalidReceipt()
	}
	return checked(Validated{Store: store, TransactionID: p.GetTransactionId(), ProductID: p.GetProductId(),
		Environment: environment, PurchaseTime: p.GetPurchaseTime().GetSeconds()}, store)
}

// SteamTxnClient is the injected Steam QueryTxn boundary. An implementation must
// authenticate the transaction with Steam, bind it to userID, and resolve a
// single product purchase of quantity one. There is no HTTP implementation or
// credential handling in v1; receipt is an opaque transaction lookup payload.
type SteamTxnClient interface {
	QueryTxn(ctx context.Context, userID, receipt string) (SteamTransaction, error)
}

// SteamTransaction is the verified subset of a QueryTxn response. UserID is the
// Nakama user resolved by the client from the verified Steam account identity.
type SteamTransaction struct {
	TransactionID string `json:"transaction_id"`
	ProductID     string `json:"product_id"`
	UserID        string `json:"user_id"`
	Status        string `json:"status"`
	Environment   string `json:"environment"`
	PurchaseTime  int64  `json:"purchase_time"`
}

type Steam struct{ Client SteamTxnClient }

func (s Steam) Validate(ctx context.Context, userID, store, receipt string) (Validated, error) {
	if store != econ.StoreSteam {
		return Validated{}, invalidStore()
	}
	if s.Client == nil {
		return Validated{}, unavailable()
	}
	txn, err := s.Client.QueryTxn(ctx, userID, receipt)
	if err != nil || (txn.Status != "Approved" && txn.Status != "Succeeded") {
		return Validated{}, invalidReceipt()
	}
	if txn.UserID == "" {
		return Validated{}, invalidReceipt()
	}
	if txn.UserID != userID {
		return Validated{}, ownedByOtherUser()
	}
	if txn.Environment != econ.EnvironmentSandbox && txn.Environment != econ.EnvironmentProduction {
		return Validated{}, invalidReceipt()
	}
	return checked(Validated{Store: store, TransactionID: txn.TransactionID, ProductID: txn.ProductID,
		Environment: txn.Environment, PurchaseTime: txn.PurchaseTime}, store)
}

// StoreValidator dispatches to the configured wrappers. The default RPC leaves
// SteamClient nil; callers may inject it using NewValidateRPC.
type StoreValidator struct {
	AppleClient  AppleClient
	GoogleClient GoogleClient
	SteamClient  SteamTxnClient
}

func (s StoreValidator) Validate(ctx context.Context, userID, store, receipt string) (Validated, error) {
	switch store {
	case econ.StoreFake:
		return (Fake{}).Validate(ctx, userID, store, receipt)
	case econ.StoreApple:
		return (Apple{NK: s.AppleClient}).Validate(ctx, userID, store, receipt)
	case econ.StoreGoogle:
		return (Google{NK: s.GoogleClient}).Validate(ctx, userID, store, receipt)
	case econ.StoreSteam:
		return (Steam{Client: s.SteamClient}).Validate(ctx, userID, store, receipt)
	default:
		return Validated{}, invalidStore()
	}
}

func checked(v Validated, store string) (Validated, error) {
	if v.Store != store || !econ.ValidOperationID(econ.PurchaseOperationID(store, v.TransactionID)) ||
		v.TransactionID == "" || strings.TrimSpace(v.ProductID) == "" || v.PurchaseTime < 0 {
		return Validated{}, invalidReceipt()
	}
	if (store == econ.StoreFake && v.Environment != econ.EnvironmentFake) ||
		(store != econ.StoreFake && v.Environment != econ.EnvironmentSandbox && v.Environment != econ.EnvironmentProduction) {
		return Validated{}, invalidReceipt()
	}
	return v, nil
}

func invalidStore() error { return econ.Refuse(econ.CodeInvalidArgument, econ.ReasonInvalidStore, "") }
func invalidReceipt() error {
	return econ.Refuse(econ.CodeInvalidArgument, econ.ReasonInvalidReceipt, "")
}
func unavailable() error {
	return econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonStoreUnavailable, "")
}
func ownedByOtherUser() error {
	return econ.Refuse(econ.CodePermissionDenied, econ.ReasonPurchaseOwnedByOtherUser, "")
}

func isObject(payload string) bool {
	trimmed := strings.TrimSpace(payload)
	return len(trimmed) > 0 && trimmed[0] == '{'
}
