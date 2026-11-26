package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/catalog"
	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/ledger"
	"github.com/heroiclabs/nakama-common/runtime"
)

// WalletAdjustRPC adjusts account currencies and records the operator audit
// atomically with the wallet, receipt and wallet ledger entry.
func WalletAdjustRPC(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return walletAdjustCore(ctx, logger, nk, payload, time.Now)
}

func walletAdjustCore(ctx context.Context, logger runtime.Logger, nk econ.NK, payload string, now func() time.Time) (string, error) {
	if err := econ.RequireServerCaller(ctx); err != nil {
		return "", err
	}
	var req econ.WalletAdjustRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	if err := requireOperator(req.Actor, req.Reason); err != nil {
		return "", err
	}
	if err := requireUser(req.UserID); err != nil {
		return "", err
	}
	if !econ.ValidOperationID(req.OperationID) {
		return "", invalidField("operation_id")
	}
	if err := validateEntries(req.Entries); err != nil {
		return "", err
	}
	game, err := econ.ResolveGame(ctx, logger, req.GameID)
	if err != nil {
		return "", err
	}
	document, err := catalog.Load(ctx, nk, game)
	if err != nil {
		logger.Error("load admin_wallet_adjust catalog: %v", err)
		return "", econ.ErrInternal
	}
	timestamp := now().Unix()
	result, err := ledger.Apply(ctx, nk, game, ledger.ApplyInput{
		UserID: req.UserID, OperationID: req.OperationID, Actor: req.Actor, Reason: req.Reason,
		Entries: req.Entries, Source: econ.SourceAdmin, Catalog: document.Catalog,
		CatalogVersion: document.Version, CatalogVersionApplied: document.Version, Now: timestamp,
		ExtraWrites: func(before, after map[string]int64) ([]*runtime.StorageWrite, error) {
			audit := econ.AuditRecord{OperationID: req.OperationID, UserID: req.UserID,
				Actor: req.Actor, Reason: req.Reason, Entries: req.Entries,
				Before: before, After: after, CreatedAt: timestamp}
			value, err := json.Marshal(audit)
			if err != nil {
				return nil, econ.ErrInternal
			}
			return []*runtime.StorageWrite{{Collection: gamectx.Scoped(game, econ.CollectionAudit),
				Key: req.OperationID, UserID: req.UserID, Value: string(value), Version: "*",
				PermissionRead: 0, PermissionWrite: 0}}, nil
		},
	})
	if err != nil {
		return "", err
	}
	if result.Replayed {
		// Receipts are shared with economy_apply and purchases. A receipt from
		// another path must never look like a successful audited adjustment.
		objects, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
			Collection: gamectx.Scoped(game, econ.CollectionAudit), Key: req.OperationID, UserID: req.UserID,
		}})
		if err != nil {
			return "", econ.ErrInternal
		}
		if len(objects) == 0 {
			return "", econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonOperationIDReused, req.OperationID)
		}
		if len(objects) != 1 {
			return "", econ.ErrInternal
		}
		var audit econ.AuditRecord
		if err := json.Unmarshal([]byte(objects[0].GetValue()), &audit); err != nil ||
			audit.OperationID != req.OperationID || audit.UserID != req.UserID || !equalEntries(audit.Entries, req.Entries) {
			return "", econ.ErrInternal
		}
	}
	return encode(econ.WalletAdjustResponse{ApplyResponse: result, AuditKey: req.OperationID})
}
