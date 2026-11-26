package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Load returns the current catalog, or the built-in default at version 0.
// game must already have been resolved against the configured allow-list.
func Load(ctx context.Context, nk econ.NK, game string) (econ.CatalogDocument, error) {
	document, _, err := read(ctx, nk, game, econ.CatalogCurrentKey)
	return document, err
}

// read also returns Nakama's storage version for optimistic publish locking.
func read(ctx context.Context, nk econ.NK, game, key string) (econ.CatalogDocument, string, error) {
	collection := gamectx.Scoped(game, econ.CollectionCatalog)
	objects, err := nk.StorageRead(ctx, []*runtime.StorageRead{{Collection: collection, Key: key, UserID: ""}})
	if err != nil {
		return econ.CatalogDocument{}, "", err
	}
	for _, object := range objects {
		if object.GetCollection() != collection || object.GetKey() != key {
			continue
		}
		var document econ.CatalogDocument
		if err := json.Unmarshal([]byte(object.GetValue()), &document); err != nil {
			return econ.CatalogDocument{}, "", fmt.Errorf("decode catalog %s: %w", key, err)
		}
		if document.Version < 1 || object.GetVersion() == "" {
			return econ.CatalogDocument{}, "", fmt.Errorf("invalid catalog envelope %s", key)
		}
		return document, object.GetVersion(), nil
	}
	return econ.CatalogDocument{Catalog: econ.DefaultCatalog()}, "*", nil
}

// publishRules conservatively treats every previously published resource as
// held, since Nakama cannot inspect character inventories in game-state storage.
func publishRules(previous, next econ.Catalog) error {
	var failures refusals
	for _, currency := range previous.Currencies {
		current, exists := next.CurrencyByID(currency.ID)
		if !exists {
			failures.add(econ.ReasonResourceRemoved, currency.ID)
		} else if current.Holder != currency.Holder {
			failures.add(econ.ReasonHolderChanged, currency.ID)
		}
	}
	for _, item := range previous.Items {
		if _, exists := next.ItemByID(item.ID); !exists {
			failures.add(econ.ReasonResourceRemoved, item.ID)
		}
	}
	return failures.err(econ.CodeFailedPrecondition)
}

// Publish validates and atomically publishes current plus immutable history.
// RPC callers must have passed RequireServerCaller and game resolution first.
func Publish(ctx context.Context, nk econ.NK, game string, req econ.CatalogPublishRequest, now func() time.Time) (econ.CatalogPublishResponse, error) {
	var response econ.CatalogPublishResponse
	if err := Validate(req.Catalog); err != nil {
		return response, err
	}
	previous, storageVersion, err := read(ctx, nk, game, econ.CatalogCurrentKey)
	if err != nil {
		return response, econ.ErrInternal
	}
	if previous.Version != req.ExpectedVersion {
		return response, versionConflict(previous.Version)
	}
	if previous.Version > 0 {
		if err := publishRules(previous.Catalog, req.Catalog); err != nil {
			return response, err
		}
	}
	if previous.Version == math.MaxInt64 {
		return response, econ.ErrInternal
	}
	canonical, err := json.Marshal(req.Catalog)
	if err != nil {
		return response, econ.ErrInternal
	}
	sum := sha256.Sum256(canonical)
	document := econ.CatalogDocument{
		Version: previous.Version + 1, Hash: hex.EncodeToString(sum[:]),
		Actor: req.Actor, Reason: req.Reason, Catalog: req.Catalog,
	}
	response = econ.CatalogPublishResponse{
		Success: true, DryRun: req.DryRun, Version: document.Version,
		Hash: document.Hash, PreviousVersion: previous.Version,
	}
	if req.DryRun {
		return response, nil
	}
	document.PublishedAt = now().Unix()
	value, err := json.Marshal(document)
	if err != nil {
		return econ.CatalogPublishResponse{}, econ.ErrInternal
	}
	collection := gamectx.Scoped(game, econ.CollectionCatalog)
	_, _, err = nk.MultiUpdate(ctx, nil, []*runtime.StorageWrite{
		{Collection: collection, Key: econ.CatalogCurrentKey, UserID: "", Value: string(value), Version: storageVersion, PermissionRead: 0, PermissionWrite: 0},
		{Collection: collection, Key: econ.CatalogVersionKey(document.Version), UserID: "", Value: string(value), Version: "*", PermissionRead: 0, PermissionWrite: 0},
	}, nil, nil, false)
	if err != nil {
		if errors.Is(err, runtime.ErrStorageRejectedVersion) {
			current, _, readErr := read(ctx, nk, game, econ.CatalogCurrentKey)
			if readErr != nil {
				return econ.CatalogPublishResponse{}, econ.ErrInternal
			}
			return econ.CatalogPublishResponse{}, versionConflict(current.Version)
		}
		return econ.CatalogPublishResponse{}, econ.ErrInternal
	}
	response.PublishedAt = document.PublishedAt
	return response, nil
}

func versionConflict(current int64) error {
	return econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonCatalogVersionConflict, fmt.Sprintf("current=%d", current))
}
