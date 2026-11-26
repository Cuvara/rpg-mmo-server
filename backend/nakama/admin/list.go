package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/runtime"
)

// DeliveryListPendingRPC pages pending deliveries, optionally for a character.
func DeliveryListPendingRPC(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return deliveryListPendingCore(ctx, logger, nk, payload, time.Now)
}

func deliveryListPendingCore(ctx context.Context, logger runtime.Logger, nk econ.NK, payload string, now func() time.Time) (string, error) {
	if err := econ.RequireServerCaller(ctx); err != nil {
		return "", err
	}
	var req econ.DeliveryListPendingRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	if err := requireUser(req.UserID); err != nil {
		return "", err
	}
	limit, err := listLimit(req.Limit)
	if err != nil {
		return "", err
	}
	game, err := econ.ResolveGame(ctx, logger, req.GameID)
	if err != nil {
		return "", err
	}
	objects, cursor, err := nk.StorageList(ctx, "", req.UserID,
		gamectx.Scoped(game, econ.CollectionDeliveries), limit, req.Cursor)
	if err != nil {
		return "", econ.ErrInternal
	}
	response := econ.DeliveryListPendingResponse{Deliveries: []econ.Delivery{}, Cursor: cursor}
	for _, object := range objects {
		var delivery econ.Delivery
		if err := json.Unmarshal([]byte(object.GetValue()), &delivery); err != nil {
			return "", econ.ErrInternal
		}
		if delivery.State == econ.DeliveryPending &&
			(req.CharacterID == "" || delivery.CharacterID == "" || delivery.CharacterID == req.CharacterID) {
			response.Deliveries = append(response.Deliveries, delivery)
		}
	}
	return encode(response)
}

// LedgerListRPC pages the wallet ledger and exposes only this game's keys.
func LedgerListRPC(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return ledgerListCore(ctx, logger, nk, payload, time.Now)
}

func ledgerListCore(ctx context.Context, logger runtime.Logger, nk econ.NK, payload string, now func() time.Time) (string, error) {
	if err := econ.RequireServerCaller(ctx); err != nil {
		return "", err
	}
	var req econ.LedgerListRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	if err := requireUser(req.UserID); err != nil {
		return "", err
	}
	limit, err := listLimit(req.Limit)
	if err != nil {
		return "", err
	}
	game, err := econ.ResolveGame(ctx, logger, req.GameID)
	if err != nil {
		return "", err
	}
	items, cursor, err := nk.WalletLedgerList(ctx, req.UserID, limit, req.Cursor)
	if err != nil {
		return "", econ.ErrInternal
	}
	response := econ.LedgerListResponse{Items: []econ.LedgerItem{}, Cursor: cursor}
	prefix := gamectx.Scoped(game, "")
	for _, item := range items {
		changeset := make(map[string]int64)
		for key, delta := range item.GetChangeset() {
			if prefix == "" {
				if !strings.Contains(key, ".") {
					changeset[key] = delta
				}
			} else if strings.HasPrefix(key, prefix) {
				changeset[strings.TrimPrefix(key, prefix)] = delta
			}
		}
		if len(changeset) != 0 {
			response.Items = append(response.Items, econ.LedgerItem{ID: item.GetID(), Changeset: changeset,
				Metadata: item.GetMetadata(), CreateTime: item.GetCreateTime(), UpdateTime: item.GetUpdateTime()})
		}
	}
	return encode(response)
}

// PurchaseListRPC pages system-owned purchase records of the requested game.
func PurchaseListRPC(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return purchaseListCore(ctx, logger, nk, payload, time.Now)
}

func purchaseListCore(ctx context.Context, logger runtime.Logger, nk econ.NK, payload string, now func() time.Time) (string, error) {
	if err := econ.RequireServerCaller(ctx); err != nil {
		return "", err
	}
	var req econ.PurchaseListRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	limit, err := listLimit(req.Limit)
	if err != nil {
		return "", err
	}
	game, err := econ.ResolveGame(ctx, logger, req.GameID)
	if err != nil {
		return "", err
	}
	objects, cursor, err := nk.StorageList(ctx, "", systemUserID,
		gamectx.Scoped(game, econ.CollectionPurchases), limit, req.Cursor)
	if err != nil {
		return "", econ.ErrInternal
	}
	response := econ.PurchaseListResponse{Purchases: []econ.PurchaseRecord{}, Cursor: cursor}
	for _, object := range objects {
		var purchase econ.PurchaseRecord
		if err := json.Unmarshal([]byte(object.GetValue()), &purchase); err != nil {
			return "", econ.ErrInternal
		}
		if req.UserID == "" || purchase.UserID == req.UserID {
			response.Purchases = append(response.Purchases, purchase)
		}
	}
	return encode(response)
}
