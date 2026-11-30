package ledger

import (
	"context"
	"database/sql"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// BeforeWriteStorageObjects rejects every client attempt to create or change
// a system collection in any game scope. Runtime server writes bypass hooks.
func BeforeWriteStorageObjects(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.WriteStorageObjectsRequest) (*api.WriteStorageObjectsRequest, error) {
	for _, object := range in.GetObjects() {
		if econ.IsSystemCollection(object.GetCollection()) {
			return nil, econ.Refuse(econ.CodePermissionDenied, econ.ReasonSystemCollection, object.GetCollection())
		}
	}
	return in, nil
}

// BeforeDeleteStorageObjects protects the same collections against deletion.
func BeforeDeleteStorageObjects(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.DeleteStorageObjectsRequest) (*api.DeleteStorageObjectsRequest, error) {
	for _, object := range in.GetObjectIds() {
		if econ.IsSystemCollection(object.GetCollection()) {
			return nil, econ.Refuse(econ.CodePermissionDenied, econ.ReasonSystemCollection, object.GetCollection())
		}
	}
	return in, nil
}
