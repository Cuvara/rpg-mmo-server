package matchmaking

import (
	"context"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// nakamaAPI is the narrow slice of runtime.NakamaModule the matchmaking logic
// uses. runtime.NakamaModule satisfies it; tests implement it with a
// version-aware in-memory store (fakes_test.go).
type nakamaAPI interface {
	StorageRead(ctx context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error)
	StorageWrite(ctx context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error)
	StorageDelete(ctx context.Context, deletes []*runtime.StorageDelete) error
	MultiUpdate(ctx context.Context, accountUpdates []*runtime.AccountUpdate, storageWrites []*runtime.StorageWrite,
		storageDeletes []*runtime.StorageDelete, walletUpdates []*runtime.WalletUpdate, updateLedger bool,
	) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error)
	NotificationsSend(ctx context.Context, notifications []*runtime.NotificationSend) error
}

// The real module must keep satisfying the narrow interface.
var _ nakamaAPI = (runtime.NakamaModule)(nil)
