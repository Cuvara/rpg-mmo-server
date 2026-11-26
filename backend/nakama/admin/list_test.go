package admin

import (
	"errors"
	"reflect"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
)

func TestTwoGamesIsolateAuditAndDeliveries(t *testing.T) {
	nk := nkfake.New()
	for _, game := range []string{"cuvara", "other"} {
		seedCatalog(t, nk, game)
		adjust := adjustRequest()
		adjust.GameID, adjust.Actor = game, game+" operator"
		if _, err := walletAdjustCore(serverContext(), noopLogger{}, nk, mustJSON(t, adjust), fixedNow); err != nil {
			t.Fatal(err)
		}
		deliver := deliverRequest()
		deliver.GameID, deliver.Actor = game, game+" operator"
		if _, err := deliverCore(serverContext(), noopLogger{}, nk, mustJSON(t, deliver), fixedNow); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(nk.Wallet("player"), map[string]int64{"gold": 10, "other.gold": 10}) {
		t.Fatalf("wallets crossed games: %v", nk.Wallet("player"))
	}
	for _, game := range []string{"cuvara", "other"} {
		if len(nk.Objects(gamectx.Scoped(game, econ.CollectionAudit))) != 1 ||
			len(nk.Objects(gamectx.Scoped(game, econ.CollectionDeliveries))) != 1 {
			t.Fatalf("missing isolated records for %s", game)
		}
		out, err := deliveryListPendingCore(serverContext(), noopLogger{}, nk,
			mustJSON(t, econ.DeliveryListPendingRequest{GameID: game, UserID: "player"}), fixedNow)
		pending := readResponse[econ.DeliveryListPendingResponse](t, out, err)
		if len(pending.Deliveries) != 1 || pending.Deliveries[0].Actor != game+" operator" {
			t.Fatalf("delivery leak into %s: %+v", game, pending)
		}
		out, err = ledgerListCore(serverContext(), noopLogger{}, nk,
			mustJSON(t, econ.LedgerListRequest{GameID: game, UserID: "player"}), fixedNow)
		listed := readResponse[econ.LedgerListResponse](t, out, err)
		if len(listed.Items) != 1 || listed.Items[0].Metadata[econ.MetaActor] != game+" operator" ||
			!reflect.DeepEqual(listed.Items[0].Changeset, map[string]int64{"gold": 10}) {
			t.Fatalf("ledger leak into %s: %+v", game, listed)
		}
	}
}

func TestDeliveryListFiltersWithinPages(t *testing.T) {
	nk := nkfake.New()
	for _, d := range []econ.Delivery{
		{DeliveryID: "a", UserID: "player", State: econ.DeliveryAcked},
		{DeliveryID: "b", UserID: "player", CharacterID: "c-2", State: econ.DeliveryPending},
		{DeliveryID: "c", UserID: "player", CharacterID: "c-1", State: econ.DeliveryPending},
		{DeliveryID: "d", UserID: "player", State: econ.DeliveryPending},
		{DeliveryID: "e", UserID: "someone-else", State: econ.DeliveryPending},
	} {
		nk.Put(econ.CollectionDeliveries, d.DeliveryID, d.UserID, mustJSON(t, d))
	}
	req := econ.DeliveryListPendingRequest{UserID: "player", CharacterID: "c-1", Limit: 2}
	out, err := deliveryListPendingCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
	first := readResponse[econ.DeliveryListPendingResponse](t, out, err)
	if first.Deliveries == nil || len(first.Deliveries) != 0 || first.Cursor == "" {
		t.Fatalf("filtered empty page lost cursor: %+v", first)
	}
	req.Cursor = first.Cursor
	out, err = deliveryListPendingCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
	second := readResponse[econ.DeliveryListPendingResponse](t, out, err)
	if len(second.Deliveries) != 2 || second.Deliveries[0].DeliveryID != "c" || second.Deliveries[1].DeliveryID != "d" || second.Cursor != "" {
		t.Fatalf("incorrect pending page: %+v", second)
	}
}

func TestLedgerListScopesKeysAndPreservesPagination(t *testing.T) {
	nk := nkfake.New()
	for _, changeset := range []map[string]int64{
		{"unrelated.gold": 10},
		{"gold": 10, "other.gold": 10, "unrelated.gold": 10},
		{"otherworld.gold": 10},
	} {
		if _, _, err := nk.WalletUpdate(serverContext(), "player", changeset, map[string]interface{}{"actor": "operator", "reason": "test"}, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, game := range []string{"cuvara", "other"} {
		t.Run(game, func(t *testing.T) {
			req := econ.LedgerListRequest{GameID: game, UserID: "player", Limit: 1}
			out, err := ledgerListCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
			first := readResponse[econ.LedgerListResponse](t, out, err)
			if first.Items == nil || len(first.Items) != 0 || first.Cursor == "" {
				t.Fatalf("filtered ledger page lost cursor: %+v", first)
			}
			req.Cursor = first.Cursor
			out, err = ledgerListCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
			second := readResponse[econ.LedgerListResponse](t, out, err)
			if len(second.Items) != 1 || !reflect.DeepEqual(second.Items[0].Changeset, map[string]int64{"gold": 10}) || second.Cursor == "" {
				t.Fatalf("mixed wallet row was not filtered: %+v", second)
			}
			req.Cursor = second.Cursor
			out, err = ledgerListCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
			third := readResponse[econ.LedgerListResponse](t, out, err)
			if len(third.Items) != 0 || third.Cursor != "" {
				t.Fatalf("prefix leaked another game: %+v", third)
			}
		})
	}
}

func TestPurchaseListSystemOwnerUserFilterAndGame(t *testing.T) {
	nk := nkfake.New()
	for _, game := range []string{"cuvara", "other"} {
		for _, p := range []econ.PurchaseRecord{
			{Store: econ.StoreFake, TransactionID: "a", UserID: "someone-else", BundleID: game},
			{Store: econ.StoreFake, TransactionID: "b", UserID: "player", BundleID: game},
		} {
			nk.Put(gamectx.Scoped(game, econ.CollectionPurchases), econ.PurchaseKey(p.Store, p.TransactionID), "", mustJSON(t, p))
		}
		// Must not appear even on a page whose requested user matches it.
		nk.Put(gamectx.Scoped(game, econ.CollectionPurchases), "fake.c", "player",
			mustJSON(t, econ.PurchaseRecord{UserID: "player", TransactionID: "c", BundleID: "wrong owner"}))
	}
	for _, game := range []string{"cuvara", "other"} {
		t.Run(game, func(t *testing.T) {
			req := econ.PurchaseListRequest{GameID: game, UserID: "player", Limit: 1}
			out, err := purchaseListCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
			first := readResponse[econ.PurchaseListResponse](t, out, err)
			if first.Purchases == nil || len(first.Purchases) != 0 || first.Cursor == "" {
				t.Fatalf("filtered purchase page lost cursor: %+v", first)
			}
			req.Cursor = first.Cursor
			out, err = purchaseListCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
			second := readResponse[econ.PurchaseListResponse](t, out, err)
			if len(second.Purchases) != 1 || second.Purchases[0].TransactionID != "b" || second.Purchases[0].BundleID != game || second.Cursor != "" {
				t.Fatalf("wrong purchase page: %+v", second)
			}
			req.UserID, req.Cursor, req.Limit = "", "", 0
			out, err = purchaseListCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
			all := readResponse[econ.PurchaseListResponse](t, out, err)
			if len(all.Purchases) != 2 {
				t.Fatalf("system owner filter failed: %+v", all)
			}
		})
	}
}

func TestListLimitsAndFailures(t *testing.T) {
	for _, handler := range []struct {
		name, method string
		call         coreHandler
	}{
		{"deliveries", nkfake.MethodStorageList, deliveryListPendingCore},
		{"ledger", nkfake.MethodWalletLedgerList, ledgerListCore},
		{"purchases", nkfake.MethodStorageList, purchaseListCore},
	} {
		for _, limit := range []int{-1, econ.MaxListLimit + 1} {
			t.Run(handler.name+"/invalid limit/"+mustJSON(t, limit), func(t *testing.T) {
				nk := nkfake.New()
				_, err := handler.call(serverContext(), noopLogger{}, nk,
					mustJSON(t, map[string]interface{}{"user_id": "player", "limit": limit}), fixedNow)
				assertError(t, err, 3, econ.ReasonInvalidField)
				if nk.Calls(handler.method) != 0 {
					t.Fatal("invalid limit reached storage")
				}
			})
		}
		t.Run(handler.name+"/storage failure", func(t *testing.T) {
			nk := nkfake.New()
			nk.FailOn(handler.method, errors.New("injected failure"), 1)
			_, err := handler.call(serverContext(), noopLogger{}, nk, `{"user_id":"player"}`, fixedNow)
			assertError(t, err, 13, econ.ReasonInternal)
		})
	}
}
