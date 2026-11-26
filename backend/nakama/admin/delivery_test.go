package admin

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
	"github.com/heroiclabs/nakama-common/runtime"
)

func TestDeliverReplayCreatesOneObject(t *testing.T) {
	for _, tc := range []struct {
		name, game, characterID string
		entries                 []econ.Entry
	}{
		{"item", "cuvara", "", []econ.Entry{{ResourceID: "sword", Delta: 1}}},
		{"character currency", "cuvara", "c-1", []econ.Entry{{ResourceID: "experience", Delta: 10}}},
		{"removal", "other", "c-1", []econ.Entry{{ResourceID: "sword", Delta: -1}}},
		{"multiple resources", "other", "", []econ.Entry{{ResourceID: "sword", Delta: 1}, {ResourceID: "experience", Delta: 10}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nk, req := nkfake.New(), deliverRequest()
			req.GameID, req.CharacterID, req.Entries = tc.game, tc.characterID, tc.entries
			seedCatalog(t, nk, tc.game)
			seedRoster(t, nk, tc.game, req.UserID, "c-1")
			out, err := deliverCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
			first := readResponse[econ.DeliverResponse](t, out, err)
			// Entry order has no meaning for idempotency.
			for i, j := 0, len(req.Entries)-1; i < j; i, j = i+1, j-1 {
				req.Entries[i], req.Entries[j] = req.Entries[j], req.Entries[i]
			}
			out, err = deliverCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
			second := readResponse[econ.DeliverResponse](t, out, err)
			if !first.Success || first.Replayed || !second.Replayed || !reflect.DeepEqual(first.Delivery, second.Delivery) ||
				first.Delivery.State != econ.DeliveryPending || first.Delivery.Actor != req.Actor ||
				first.Delivery.Reason != req.Reason || first.Delivery.CatalogVersion != 1 ||
				first.Delivery.Source != econ.SourceAdmin || first.Delivery.CreatedAt != fixedNow().Unix() {
				t.Fatalf("incorrect delivery replay: first=%+v second=%+v", first, second)
			}
			objects := nk.Objects(gamectx.Scoped(tc.game, econ.CollectionDeliveries))
			if len(objects) != 1 || nk.Calls(nkfake.MethodMultiUpdate) != 1 ||
				objects[0].PermissionRead != 0 || objects[0].PermissionWrite != 0 || len(nk.Wallet(req.UserID)) != 0 {
				t.Fatalf("delivery mutated more than one server-only object: %+v", objects)
			}
			req.Entries[0].Delta *= 2
			_, err = deliverCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
			assertError(t, err, 9, econ.ReasonOperationIDReused)
		})
	}
}

func TestDeliverRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, resource, characterID string
		code                        int
		reason                      string
	}{
		{"account currency", "gold", "", 9, econ.ReasonWrongHolder},
		{"unknown resource", "missing", "", 9, econ.ReasonUnknownResource},
		{"unowned character", "sword", "someone-else", 5, econ.ReasonUnknownCharacter},
		{"other game's character", "sword", "other-only", 5, econ.ReasonUnknownCharacter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nk, req := nkfake.New(), deliverRequest()
			seedCatalog(t, nk, "cuvara")
			seedRoster(t, nk, "other", req.UserID, "other-only")
			req.Entries[0].ResourceID, req.CharacterID = tc.resource, tc.characterID
			_, err := deliverCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
			assertError(t, err, tc.code, tc.reason)
			if len(nk.Objects(econ.CollectionDeliveries)) != 0 || nk.Calls(nkfake.MethodMultiUpdate) != 0 {
				t.Fatal("refused delivery wrote storage")
			}
		})
	}
}

func TestDeliveryAckIdempotent(t *testing.T) {
	for _, tc := range []struct{ name, target, game string }{
		{"targeted", "c-1", "cuvara"}, {"untargeted", "", "cuvara"}, {"other game", "c-1", "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nk, req := nkfake.New(), deliverRequest()
			req.GameID, req.CharacterID = tc.game, tc.target
			seedCatalog(t, nk, tc.game)
			seedRoster(t, nk, tc.game, req.UserID, "c-1", "c-2")
			if _, err := deliverCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow); err != nil {
				t.Fatal(err)
			}
			ack := econ.DeliveryAckRequest{GameID: tc.game, UserID: req.UserID, DeliveryID: req.DeliveryID, CharacterID: "c-1"}
			out, err := deliveryAckCore(serverContext(), noopLogger{}, nk, mustJSON(t, ack), fixedNow)
			first := readResponse[econ.DeliveryAckResponse](t, out, err)
			out, err = deliveryAckCore(serverContext(), noopLogger{}, nk, mustJSON(t, ack), func() time.Time { return fixedNow().Add(time.Hour) })
			second := readResponse[econ.DeliveryAckResponse](t, out, err)
			if first.Replayed || !second.Replayed || !reflect.DeepEqual(first.Delivery, second.Delivery) ||
				first.Delivery.State != econ.DeliveryAcked || first.Delivery.AckedAt != fixedNow().Unix() ||
				first.Delivery.AppliedCharacterID != "c-1" || nk.Calls(nkfake.MethodStorageWrite) != 1 {
				t.Fatalf("ack not idempotent: first=%+v second=%+v", first, second)
			}
			ack.CharacterID = "c-2"
			_, err = deliveryAckCore(serverContext(), noopLogger{}, nk, mustJSON(t, ack), fixedNow)
			assertError(t, err, 9, econ.ReasonCharacterMismatch)
		})
	}
}

func TestDeliveryAckRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, deliveryID, characterID string
		code                          int
		reason                        string
	}{
		{"missing delivery", "missing", "c-1", 5, econ.ReasonUnknownDelivery},
		{"unowned character", "delivery.1", "unowned", 5, econ.ReasonUnknownCharacter},
		{"wrong target", "delivery.1", "c-2", 9, econ.ReasonCharacterMismatch},
		{"missing character", "delivery.1", "", 3, econ.ReasonInvalidField},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nk, req := nkfake.New(), deliverRequest()
			seedCatalog(t, nk, "cuvara")
			seedRoster(t, nk, "cuvara", req.UserID, "c-1", "c-2")
			req.CharacterID = "c-1"
			if _, err := deliverCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow); err != nil {
				t.Fatal(err)
			}
			_, err := deliveryAckCore(serverContext(), noopLogger{}, nk, mustJSON(t, econ.DeliveryAckRequest{
				UserID: req.UserID, DeliveryID: tc.deliveryID, CharacterID: tc.characterID}), fixedNow)
			assertError(t, err, tc.code, tc.reason)
			if nk.Calls(nkfake.MethodStorageWrite) != 0 {
				t.Fatal("refused acknowledgement wrote storage")
			}
		})
	}
}

func TestConcurrentReplays(t *testing.T) {
	for _, tc := range []struct {
		name, method string
		handler      coreHandler
	}{
		{"adjust", nkfake.MethodMultiUpdate, walletAdjustCore},
		{"deliver", nkfake.MethodMultiUpdate, deliverCore},
		{"ack", nkfake.MethodStorageWrite, deliveryAckCore},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nk := nkfake.New()
			seedCatalog(t, nk, "cuvara")
			seedRoster(t, nk, "cuvara", "player", "c-1")
			payload := mustJSON(t, adjustRequest())
			if tc.name == "deliver" {
				payload = mustJSON(t, deliverRequest())
			} else if tc.name == "ack" {
				if _, err := deliverCore(serverContext(), noopLogger{}, nk, mustJSON(t, deliverRequest()), fixedNow); err != nil {
					t.Fatal(err)
				}
				payload = mustJSON(t, econ.DeliveryAckRequest{UserID: "player", DeliveryID: "delivery.1", CharacterID: "c-1"})
			}
			nk.OnCall = func(method string) {
				if method != tc.method {
					return
				}
				nk.OnCall = nil
				if _, err := tc.handler(serverContext(), noopLogger{}, nk, payload, fixedNow); err != nil {
					t.Fatalf("racing call: %v", err)
				}
			}
			out, err := tc.handler(serverContext(), noopLogger{}, nk, payload, fixedNow)
			response := readResponse[struct {
				Replayed bool `json:"replayed"`
			}](t, out, err)
			if !response.Replayed {
				t.Fatal("losing racer did not return the stored result")
			}
			if tc.name == "adjust" && (nk.Wallet("player")["gold"] != 10 || len(nk.Objects(econ.CollectionAudit)) != 1 || len(nk.Ledger("player")) != 1) {
				t.Fatal("racing adjustments applied more than once")
			}
			if tc.name != "adjust" && len(nk.Objects(econ.CollectionDeliveries)) != 1 {
				t.Fatal("racing delivery operations duplicated storage")
			}
		})
	}
}

func TestDeliveryAckRetriesVersionConflict(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failure  error
		times    int
		wantCode int
	}{
		{"transient conflict", runtime.ErrStorageRejectedVersion, 1, 0},
		{"exhausted conflicts", runtime.ErrStorageRejectedVersion, econ.MaxApplyAttempts, 13},
		{"storage failure", errors.New("injected failure"), 1, 13},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nk := nkfake.New()
			seedCatalog(t, nk, "cuvara")
			seedRoster(t, nk, "cuvara", "player", "c-1")
			if _, err := deliverCore(serverContext(), noopLogger{}, nk, mustJSON(t, deliverRequest()), fixedNow); err != nil {
				t.Fatal(err)
			}
			nk.FailOn(nkfake.MethodStorageWrite, tc.failure, tc.times)
			_, err := deliveryAckCore(serverContext(), noopLogger{}, nk,
				mustJSON(t, econ.DeliveryAckRequest{UserID: "player", DeliveryID: "delivery.1", CharacterID: "c-1"}), fixedNow)
			if tc.wantCode == 0 {
				if err != nil || nk.Calls(nkfake.MethodStorageWrite) != 2 {
					t.Fatalf("retry failed: %v", err)
				}
			} else {
				assertError(t, err, tc.wantCode, econ.ReasonInternal)
				stored, _, err := readDelivery(context.Background(), nk, "cuvara", "player", "delivery.1")
				if err != nil || stored == nil || stored.State != econ.DeliveryPending {
					t.Fatalf("failed ack changed delivery: %+v %v", stored, err)
				}
			}
		})
	}
}
