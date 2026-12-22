package ledger

import (
	"context"
	"database/sql"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/guild"
	"github.com/duycuong/rpg-mmo/nakama/moderation"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Nakama allows ONE before-hook per API, so the hooks in this package guard
// every server-owned collection family (ADR-37 decision 3, guild composition
// contract in package guild):
//
//   - economy system collections (econ.IsSystemCollection);
//   - moderation collections (moderation.IsProtectedCollection): the event
//     feed, the sweep and the status lookups trust these rows;
//   - guild collections (guild.IsGuildCollection): refused with
//     guild.ErrGuildCollection.
//
// Economy and moderation refusals use econ.Refuse with code PermissionDenied
// and ReasonSystemCollection, so the error carries the collection name.

// refuseCollection returns the refusal for a collection a client must not
// touch, or nil when the collection is ordinary.
func refuseCollection(collection string) error {
	if econ.IsSystemCollection(collection) || moderation.IsProtectedCollection(collection) {
		return econ.Refuse(econ.CodePermissionDenied, econ.ReasonSystemCollection, collection)
	}
	if guild.IsGuildCollection(collection) {
		return guild.ErrGuildCollection
	}
	return nil
}

// BeforeWriteStorageObjects rejects every client attempt to create or change
// an economy system, moderation or guild collection in any game scope. Runtime
// server writes bypass hooks.
func BeforeWriteStorageObjects(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.WriteStorageObjectsRequest) (*api.WriteStorageObjectsRequest, error) {
	for _, object := range in.GetObjects() {
		if err := refuseCollection(object.GetCollection()); err != nil {
			return nil, err
		}
	}
	return in, nil
}

// BeforeDeleteStorageObjects protects the same collections against deletion.
func BeforeDeleteStorageObjects(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *api.DeleteStorageObjectsRequest) (*api.DeleteStorageObjectsRequest, error) {
	for _, object := range in.GetObjectIds() {
		if err := refuseCollection(object.GetCollection()); err != nil {
			return nil, err
		}
	}
	return in, nil
}
