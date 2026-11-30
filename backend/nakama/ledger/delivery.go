package ledger

import (
	"encoding/json"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/runtime"
)

// NewDeliveryWrite builds the create-only, user-owned, server-only write that
// joins a purchase transaction or an admin delivery. The caller validates
// entries against the catalog and checks any character ownership first.
func NewDeliveryWrite(game string, delivery econ.Delivery) (*runtime.StorageWrite, error) {
	if !econ.ValidOperationID(delivery.DeliveryID) {
		return nil, invalidField("delivery_id")
	}
	if delivery.UserID == "" {
		return nil, invalidField("user_id")
	}
	if err := validateEntries(delivery.Entries, false); err != nil {
		return nil, err
	}
	delivery.State = econ.DeliveryPending
	delivery.AckedAt, delivery.AppliedCharacterID = 0, ""
	value, err := json.Marshal(delivery)
	if err != nil {
		return nil, econ.ErrInternal
	}
	return &runtime.StorageWrite{Collection: gamectx.Scoped(game, econ.CollectionDeliveries),
		Key: delivery.DeliveryID, UserID: delivery.UserID, Value: string(value), Version: "*",
		PermissionRead: 0, PermissionWrite: 0}, nil
}
