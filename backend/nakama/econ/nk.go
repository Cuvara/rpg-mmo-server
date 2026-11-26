package econ

import (
	"context"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// NK is the subset of runtime.NakamaModule the economy packages use. Handler
// cores take an NK so tests drive them with internal/nkfake; the registered
// RPC passes Nakama's module, which satisfies it.
//
// Semantics the economy relies on (and nkfake reproduces):
//
//   - Storage versions: Version "" writes unconditionally, "*" creates only
//     (fails if the object exists), any other value must equal the stored
//     version. A failed check returns runtime.ErrStorageRejectedVersion.
//   - UserID "" in a StorageRead/StorageWrite is the system user.
//     StorageList with userID "" lists every owner of the collection.
//   - MultiUpdate is one transaction: every storage write, storage delete and
//     wallet update commits, or none does. A wallet balance that would go
//     negative fails the whole call with *runtime.WalletNegativeError.
//   - WalletUpdateResult.Updated / Previous hold the user's whole wallet
//     after / before that update.
//   - AccountGetId's Account.Wallet is the wallet as a JSON object string.
//
// It also satisfies character.Store, so ownership checks (character.Owns)
// take the same value.
type NK interface {
	StorageRead(ctx context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error)
	StorageWrite(ctx context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error)
	StorageList(ctx context.Context, callerID, userID, collection string, limit int, cursor string) ([]*api.StorageObject, string, error)
	MultiUpdate(ctx context.Context, accountUpdates []*runtime.AccountUpdate, storageWrites []*runtime.StorageWrite,
		storageDeletes []*runtime.StorageDelete, walletUpdates []*runtime.WalletUpdate, updateLedger bool,
	) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error)
	WalletUpdate(ctx context.Context, userID string, changeset map[string]int64,
		metadata map[string]interface{}, updateLedger bool) (updated map[string]int64, previous map[string]int64, err error)
	WalletLedgerList(ctx context.Context, userID string, limit int, cursor string) ([]runtime.WalletLedgerItem, string, error)
	AccountGetId(ctx context.Context, userID string) (*api.Account, error)
	LeaderboardRecordWrite(ctx context.Context, id, ownerID, username string,
		score, subscore int64, metadata map[string]interface{},
		overrideOperator *int) (*api.LeaderboardRecord, error)
	PurchaseValidateApple(ctx context.Context, userID, receipt string, persist bool,
		passwordOverride ...string) (*api.ValidatePurchaseResponse, error)
	PurchaseValidateGoogle(ctx context.Context, userID, receipt string, persist bool, overrides ...struct {
		ClientEmail string
		PrivateKey  string
	}) (*api.ValidatePurchaseResponse, error)
}

// Compile-time check: Nakama's module satisfies NK.
var _ NK = runtime.NakamaModule(nil)
