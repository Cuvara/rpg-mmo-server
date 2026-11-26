package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/catalog"
	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/ledger"
	"github.com/heroiclabs/nakama-common/runtime"
)

// DeliverRPC queues character currencies and items for the game server.
func DeliverRPC(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return deliverCore(ctx, logger, nk, payload, time.Now)
}

func deliverCore(ctx context.Context, logger runtime.Logger, nk econ.NK, payload string, now func() time.Time) (string, error) {
	if err := econ.RequireServerCaller(ctx); err != nil {
		return "", err
	}
	var req econ.DeliverRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	if err := requireOperator(req.Actor, req.Reason); err != nil {
		return "", err
	}
	if err := requireUser(req.UserID); err != nil {
		return "", err
	}
	if !econ.ValidOperationID(req.DeliveryID) {
		return "", invalidField("delivery_id")
	}
	if err := validateEntries(req.Entries); err != nil {
		return "", err
	}
	game, err := econ.ResolveGame(ctx, logger, req.GameID)
	if err != nil {
		return "", err
	}
	if existing, _, err := readDelivery(ctx, nk, game, req.UserID, req.DeliveryID); err != nil {
		return "", err
	} else if existing != nil {
		return deliveryReplay(*existing, req.Entries)
	}
	if req.CharacterID != "" {
		if err := requireCharacter(ctx, nk, game, req.UserID, req.CharacterID); err != nil {
			return "", err
		}
	}
	document, err := catalog.Load(ctx, nk, game)
	if err != nil {
		logger.Error("load admin_deliver catalog: %v", err)
		return "", econ.ErrInternal
	}
	for _, entry := range req.Entries {
		if currency, ok := document.Catalog.CurrencyByID(entry.ResourceID); ok {
			if currency.Holder != econ.HolderCharacter {
				return "", econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonWrongHolder, entry.ResourceID)
			}
		} else if _, ok := document.Catalog.ItemByID(entry.ResourceID); !ok {
			return "", econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonUnknownResource, entry.ResourceID)
		}
	}
	delivery := econ.Delivery{DeliveryID: req.DeliveryID, UserID: req.UserID, CharacterID: req.CharacterID,
		Entries: req.Entries, Actor: req.Actor, Reason: req.Reason, Source: econ.SourceAdmin,
		CatalogVersion: document.Version, State: econ.DeliveryPending, CreatedAt: now().Unix()}
	write, err := ledger.NewDeliveryWrite(game, delivery)
	if err != nil {
		return "", err
	}
	if _, _, err := nk.MultiUpdate(ctx, nil, []*runtime.StorageWrite{write}, nil, nil, false); err != nil {
		// A racing duplicate or a lost successful reply is answered from storage.
		if existing, _, readErr := readDelivery(ctx, nk, game, req.UserID, req.DeliveryID); readErr != nil {
			return "", readErr
		} else if existing != nil {
			return deliveryReplay(*existing, req.Entries)
		}
		return "", econ.ErrInternal
	}
	return encode(econ.DeliverResponse{Success: true, Delivery: delivery})
}

func readDelivery(ctx context.Context, nk econ.NK, game, userID, deliveryID string) (*econ.Delivery, string, error) {
	objects, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: gamectx.Scoped(game, econ.CollectionDeliveries), Key: deliveryID, UserID: userID,
	}})
	if err != nil {
		return nil, "", econ.ErrInternal
	}
	if len(objects) == 0 {
		return nil, "", nil
	}
	var delivery econ.Delivery
	if err := json.Unmarshal([]byte(objects[0].GetValue()), &delivery); err != nil ||
		delivery.DeliveryID != deliveryID || delivery.UserID != userID || objects[0].GetVersion() == "" ||
		(delivery.State != econ.DeliveryPending && delivery.State != econ.DeliveryAcked) {
		return nil, "", econ.ErrInternal
	}
	return &delivery, objects[0].GetVersion(), nil
}

func deliveryReplay(delivery econ.Delivery, entries []econ.Entry) (string, error) {
	if !equalEntries(delivery.Entries, entries) {
		return "", econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonOperationIDReused, delivery.DeliveryID)
	}
	return encode(econ.DeliverResponse{Success: true, Replayed: true, Delivery: delivery})
}

// DeliveryAckRPC marks a delivery applied by an owned character.
func DeliveryAckRPC(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	return deliveryAckCore(ctx, logger, nk, payload, time.Now)
}

func deliveryAckCore(ctx context.Context, logger runtime.Logger, nk econ.NK, payload string, now func() time.Time) (string, error) {
	if err := econ.RequireServerCaller(ctx); err != nil {
		return "", err
	}
	var req econ.DeliveryAckRequest
	if err := decode(payload, &req); err != nil {
		return "", err
	}
	if err := requireUser(req.UserID); err != nil {
		return "", err
	}
	if !econ.ValidOperationID(req.DeliveryID) {
		return "", invalidField("delivery_id")
	}
	if strings.TrimSpace(req.CharacterID) == "" {
		return "", invalidField("character_id")
	}
	game, err := econ.ResolveGame(ctx, logger, req.GameID)
	if err != nil {
		return "", err
	}
	if err := requireCharacter(ctx, nk, game, req.UserID, req.CharacterID); err != nil {
		return "", err
	}
	for attempt := 0; attempt < econ.MaxApplyAttempts; attempt++ {
		delivery, version, err := readDelivery(ctx, nk, game, req.UserID, req.DeliveryID)
		if err != nil {
			return "", err
		}
		if delivery == nil {
			return "", econ.Refuse(econ.CodeNotFound, econ.ReasonUnknownDelivery, req.DeliveryID)
		}
		if (delivery.CharacterID != "" && delivery.CharacterID != req.CharacterID) ||
			(delivery.AppliedCharacterID != "" && delivery.AppliedCharacterID != req.CharacterID) {
			return "", econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonCharacterMismatch, "")
		}
		if delivery.State == econ.DeliveryAcked {
			return encode(econ.DeliveryAckResponse{Success: true, Replayed: true, Delivery: *delivery})
		}
		delivery.State, delivery.AckedAt, delivery.AppliedCharacterID = econ.DeliveryAcked, now().Unix(), req.CharacterID
		value, err := json.Marshal(delivery)
		if err != nil {
			return "", econ.ErrInternal
		}
		_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{{
			Collection: gamectx.Scoped(game, econ.CollectionDeliveries), Key: req.DeliveryID, UserID: req.UserID,
			Value: string(value), Version: version, PermissionRead: 0, PermissionWrite: 0,
		}})
		if err == nil {
			return encode(econ.DeliveryAckResponse{Success: true, Delivery: *delivery})
		}
		// Reconcile a lost reply as well as an optimistic version conflict.
		if stored, _, readErr := readDelivery(ctx, nk, game, req.UserID, req.DeliveryID); readErr != nil {
			return "", readErr
		} else if stored != nil && stored.State == econ.DeliveryAcked {
			if stored.AppliedCharacterID != req.CharacterID {
				return "", econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonCharacterMismatch, "")
			}
			return encode(econ.DeliveryAckResponse{Success: true, Replayed: true, Delivery: *stored})
		}
		if !errors.Is(err, runtime.ErrStorageRejectedVersion) {
			return "", econ.ErrInternal
		}
	}
	return "", econ.ErrInternal
}
