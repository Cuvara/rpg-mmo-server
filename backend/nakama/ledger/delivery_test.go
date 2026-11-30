package ledger

import (
	"encoding/json"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
)

func TestNewDeliveryWrite(t *testing.T) {
	for _, game := range []string{"cuvara", "foo"} {
		t.Run(game, func(t *testing.T) {
			delivery := econ.Delivery{UserID: "u1", DeliveryID: "delivery.1", CharacterID: "character.1",
				Entries: []econ.Entry{{ResourceID: "pelt", Delta: 1}}, Reason: "event", Source: econ.SourceAdmin,
				State: econ.DeliveryAcked, AckedAt: 100, AppliedCharacterID: "old", CreatedAt: 99}
			write, err := NewDeliveryWrite(game, delivery)
			if err != nil {
				t.Fatal(err)
			}
			if write.Collection != gamectx.Scoped(game, econ.CollectionDeliveries) || write.Key != delivery.DeliveryID || write.UserID != delivery.UserID || write.Version != "*" || write.PermissionRead != 0 || write.PermissionWrite != 0 {
				t.Fatalf("invalid write: %+v", write)
			}
			var record econ.Delivery
			if json.Unmarshal([]byte(write.Value), &record) != nil || record.State != econ.DeliveryPending || record.AckedAt != 0 || record.AppliedCharacterID != "" || record.CharacterID != delivery.CharacterID || record.CreatedAt != 99 {
				t.Fatalf("invalid pending delivery: %+v", record)
			}
		})
	}
}
