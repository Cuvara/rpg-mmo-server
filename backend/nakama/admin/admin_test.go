package admin

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/character"
	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
	"github.com/heroiclabs/nakama-common/runtime"
)

type noopLogger struct{}

func (noopLogger) Debug(string, ...interface{})                       {}
func (noopLogger) Info(string, ...interface{})                        {}
func (noopLogger) Warn(string, ...interface{})                        {}
func (noopLogger) Error(string, ...interface{})                       {}
func (l noopLogger) WithField(string, interface{}) runtime.Logger     { return l }
func (l noopLogger) WithFields(map[string]interface{}) runtime.Logger { return l }
func (noopLogger) Fields() map[string]interface{}                     { return nil }

func fixedNow() time.Time { return time.Unix(1795000000, 0) }

func serverContext() context.Context {
	return context.WithValue(context.Background(), runtime.RUNTIME_CTX_ENV,
		map[string]string{gamectx.EnvGames: "cuvara,beta"})
}

func mustJSON(t *testing.T, value interface{}) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func readResponse[T any](t *testing.T, value string, err error) T {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	var response T
	if err := json.Unmarshal([]byte(value), &response); err != nil {
		t.Fatal(err)
	}
	return response
}

type coreHandler func(context.Context, runtime.Logger, econ.NK, string, func() time.Time) (string, error)

var handlers = []struct {
	name string
	call coreHandler
}{
	{econ.RPCWalletAdjust, walletAdjustCore},
	{econ.RPCDeliver, deliverCore},
	{econ.RPCDeliveryListPending, deliveryListPendingCore},
	{econ.RPCDeliveryAck, deliveryAckCore},
	{econ.RPCLedgerList, ledgerListCore},
	{econ.RPCPurchaseList, purchaseListCore},
}

func assertError(t *testing.T, err error, code int, reason string) {
	t.Helper()
	if err == nil || econ.CodeOf(err) != code || econ.ReasonOf(err) != reason {
		t.Fatalf("want %d %s, got %v", code, reason, err)
	}
}

func seedCatalog(t *testing.T, nk *nkfake.Fake, game string) {
	t.Helper()
	c := econ.DefaultCatalog()
	c.Currencies = append(c.Currencies, econ.Currency{ID: "experience", Holder: econ.HolderCharacter,
		Kind: econ.KindProgression, Name: econ.LocalizedText{"en": "Experience"}})
	c.Items = []econ.Item{{ID: "sword", StackMax: 1, Name: econ.LocalizedText{"en": "Sword"}}}
	nk.Put(gamectx.Scoped(game, econ.CollectionCatalog), econ.CatalogCurrentKey, "",
		mustJSON(t, econ.CatalogDocument{Version: 1, Catalog: c}))
}

func seedRoster(t *testing.T, nk *nkfake.Fake, game, userID string, ids ...string) {
	t.Helper()
	roster := character.Roster{Characters: []character.Character{}}
	for _, id := range ids {
		roster.Characters = append(roster.Characters, character.Character{ID: id})
	}
	nk.Put(gamectx.Scoped(game, character.Collection), character.RosterKey, userID, mustJSON(t, roster))
}

func adjustRequest() econ.WalletAdjustRequest {
	return econ.WalletAdjustRequest{UserID: "player", OperationID: "adjust.1", Actor: "operator",
		Reason: "support correction", Entries: []econ.Entry{{ResourceID: "gold", Delta: 10}}}
}

func deliverRequest() econ.DeliverRequest {
	return econ.DeliverRequest{UserID: "player", DeliveryID: "delivery.1", Actor: "operator",
		Reason: "support delivery", Entries: []econ.Entry{{ResourceID: "sword", Delta: 1}}}
}

func TestEveryRPCRejectsSessionsBeforeParsing(t *testing.T) {
	markers := []struct {
		name  string
		key   string
		value interface{}
	}{
		{"user", runtime.RUNTIME_CTX_USER_ID, "player"},
		{"session", runtime.RUNTIME_CTX_SESSION_ID, "session"},
		{"expiry", runtime.RUNTIME_CTX_USER_SESSION_EXP, int64(1)},
	}
	for _, handler := range handlers {
		for _, marker := range markers {
			t.Run(handler.name+"/"+marker.name, func(t *testing.T) {
				nk := nkfake.New()
				ctx := context.WithValue(serverContext(), marker.key, marker.value)
				_, err := handler.call(ctx, noopLogger{}, nk, "malformed", fixedNow)
				if !errors.Is(err, econ.ErrServerOnly) {
					t.Fatalf("want server-only, got %v", err)
				}
				for _, method := range []string{nkfake.MethodStorageRead, nkfake.MethodStorageList,
					nkfake.MethodStorageWrite, nkfake.MethodMultiUpdate, nkfake.MethodWalletLedgerList, nkfake.MethodAccountGetId} {
					if nk.Calls(method) != 0 {
						t.Fatalf("refused session called %s", method)
					}
				}
			})
		}
	}
}

func TestEveryRPCRejectsMalformedPayloads(t *testing.T) {
	for _, handler := range handlers {
		for _, payload := range []string{"", "{", "null", "[]", `{"limit":"invalid"}`} {
			// Unknown fields are allowed, so the limit-type check applies to lists.
			if strings.Contains(payload, "limit") &&
				(handler.name == econ.RPCWalletAdjust || handler.name == econ.RPCDeliver || handler.name == econ.RPCDeliveryAck) {
				continue
			}
			t.Run(handler.name+"/"+payload, func(t *testing.T) {
				_, err := handler.call(serverContext(), noopLogger{}, nkfake.New(), payload, fixedNow)
				assertError(t, err, econ.CodeInvalidArgument, econ.ReasonInvalidPayload)
			})
		}
	}
}

func TestOperatorFieldsRequired(t *testing.T) {
	cases := []struct {
		name, actor, reason, field string
	}{
		{"actor missing", "", "reason", "actor"},
		{"actor whitespace", " \t", "reason", "actor"},
		{"actor long", strings.Repeat("a", econ.MaxActorLen+1), "reason", "actor"},
		{"reason missing", "operator", "", "reason"},
		{"reason whitespace", "operator", " \t", "reason"},
		{"reason long", "operator", strings.Repeat("a", econ.MaxReasonLen+1), "reason"},
	}
	for _, handler := range handlers[:2] {
		for _, tc := range cases {
			t.Run(handler.name+"/"+tc.name, func(t *testing.T) {
				nk := nkfake.New()
				payload := mustJSON(t, map[string]interface{}{"user_id": "player", "operation_id": "op",
					"delivery_id": "del", "actor": tc.actor, "reason": tc.reason,
					"entries": []econ.Entry{{ResourceID: "gold", Delta: 10}}})
				_, err := handler.call(serverContext(), noopLogger{}, nk, payload, fixedNow)
				assertError(t, err, 3, econ.ReasonInvalidField)
				if err.Error() != "invalid_field: "+tc.field || nk.Calls(nkfake.MethodMultiUpdate) != 0 {
					t.Fatalf("unexpected refusal or mutation: %v", err)
				}
			})
		}
	}
}

func TestAdjustReplayHasOneWalletChangeAndAudit(t *testing.T) {
	for _, tc := range []struct {
		name, game string
		delta      int64
	}{
		{"grant", "cuvara", 10}, {"debit", "cuvara", -10}, {"other game", "beta", 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nk := nkfake.New()
			req := adjustRequest()
			req.GameID, req.Entries[0].Delta = tc.game, tc.delta
			key := gamectx.Scoped(tc.game, "gold")
			nk.SetWallet(req.UserID, map[string]int64{key: 20})
			payload := mustJSON(t, req)
			out, err := walletAdjustCore(serverContext(), noopLogger{}, nk, payload, fixedNow)
			first := readResponse[econ.WalletAdjustResponse](t, out, err)
			out, err = walletAdjustCore(serverContext(), noopLogger{}, nk, payload, fixedNow)
			second := readResponse[econ.WalletAdjustResponse](t, out, err)
			if !first.Success || first.Replayed || !second.Replayed || first.AuditKey != req.OperationID ||
				!reflect.DeepEqual(first.Balances, second.Balances) || first.Balances["gold"] != 20+tc.delta ||
				nk.Wallet(req.UserID)[key] != 20+tc.delta {
				t.Fatalf("unexpected replay: first=%+v second=%+v wallet=%v", first, second, nk.Wallet(req.UserID))
			}
			if nk.Calls(nkfake.MethodMultiUpdate) != 1 || nk.Calls(nkfake.MethodStorageWrite) != 0 ||
				len(nk.Ledger(req.UserID)) != 1 {
				t.Fatal("adjustment did not use exactly one atomic transaction")
			}
			objects := nk.Objects(gamectx.Scoped(tc.game, econ.CollectionAudit))
			if len(objects) != 1 || objects[0].PermissionRead != 0 || objects[0].PermissionWrite != 0 {
				t.Fatalf("unexpected audits: %+v", objects)
			}
			var audit econ.AuditRecord
			if err := json.Unmarshal([]byte(objects[0].Value), &audit); err != nil {
				t.Fatal(err)
			}
			if audit.Actor != req.Actor || audit.Reason != req.Reason || audit.Before["gold"] != 20 ||
				audit.After["gold"] != 20+tc.delta || audit.CreatedAt != fixedNow().Unix() {
				t.Fatalf("incorrect audit: %+v", audit)
			}
			out, err = ledgerListCore(serverContext(), noopLogger{}, nk,
				mustJSON(t, econ.LedgerListRequest{GameID: tc.game, UserID: req.UserID}), fixedNow)
			listed := readResponse[econ.LedgerListResponse](t, out, err)
			if len(listed.Items) != 1 || listed.Items[0].Changeset["gold"] != tc.delta ||
				listed.Items[0].Metadata[econ.MetaActor] != req.Actor ||
				listed.Items[0].Metadata[econ.MetaReason] != req.Reason {
				t.Fatalf("missing audit metadata in ledger: %+v", listed)
			}
			req.Entries[0].Delta++
			_, err = walletAdjustCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
			assertError(t, err, 9, econ.ReasonOperationIDReused)
		})
	}
}

func TestAdjustFailureLeavesNoAuditOrWalletChange(t *testing.T) {
	for _, tc := range []struct {
		name    string
		delta   int64
		failure bool
		code    int
		reason  string
	}{
		{"negative balance", -10, false, 9, econ.ReasonInsufficientBalance},
		{"transaction failure", 10, true, 13, econ.ReasonInternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nk, req := nkfake.New(), adjustRequest()
			req.Entries[0].Delta = tc.delta
			if tc.failure {
				nk.FailOn(nkfake.MethodMultiUpdate, errors.New("injected failure"), 1)
			}
			_, err := walletAdjustCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
			assertError(t, err, tc.code, tc.reason)
			if nk.Wallet(req.UserID)["gold"] != 0 || len(nk.Objects(econ.CollectionAudit)) != 0 ||
				len(nk.Objects(econ.CollectionReceipts)) != 0 || len(nk.Ledger(req.UserID)) != 0 {
				t.Fatal("failed adjustment changed wallet, audit, receipt or ledger")
			}
		})
	}
}

func TestAdjustAuditMustJoinTransaction(t *testing.T) {
	nk, req := nkfake.New(), adjustRequest()
	// A create-only audit collision must roll back receipt, state and wallet.
	nk.Put(econ.CollectionAudit, req.OperationID, req.UserID, `{"existing":true}`)
	_, err := walletAdjustCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
	assertError(t, err, 13, econ.ReasonInternal)
	if nk.Wallet(req.UserID)["gold"] != 0 || len(nk.Objects(econ.CollectionReceipts)) != 0 ||
		len(nk.Objects(econ.CollectionState)) != 0 || len(nk.Ledger(req.UserID)) != 0 || len(nk.Objects(econ.CollectionAudit)) != 1 {
		t.Fatal("audit collision did not roll back the whole adjustment")
	}
}

func TestAdjustCannotReplayWithoutAudit(t *testing.T) {
	for _, value := range []string{"", "not json", `{"operation_id":"another-operation"}`} {
		t.Run(value, func(t *testing.T) {
			nk, req := nkfake.New(), adjustRequest()
			nk.Put(econ.CollectionReceipts, req.OperationID, req.UserID, mustJSON(t, econ.Receipt{
				OperationID: req.OperationID, UserID: req.UserID, Entries: req.Entries, Applied: req.Entries,
				BalancesAfter: map[string]int64{"gold": 10}, Source: econ.SourceEconomyApply,
			}))
			if value != "" {
				nk.Put(econ.CollectionAudit, req.OperationID, req.UserID, value)
			}
			_, err := walletAdjustCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
			if value == "" {
				assertError(t, err, 9, econ.ReasonOperationIDReused)
			} else {
				assertError(t, err, 13, econ.ReasonInternal)
			}
			if nk.Calls(nkfake.MethodMultiUpdate) != 0 {
				t.Fatal("replay attempted to manufacture an audit")
			}
		})
	}
}
