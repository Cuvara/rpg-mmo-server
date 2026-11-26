package purchase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
	"github.com/duycuong/rpg-mmo/shared/ratelimit"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

var fixtureNow = time.Unix(1795000000, 0)

type silentLogger struct{}

func (silentLogger) Debug(string, ...interface{})                       {}
func (silentLogger) Info(string, ...interface{})                        {}
func (silentLogger) Warn(string, ...interface{})                        {}
func (silentLogger) Error(string, ...interface{})                       {}
func (l silentLogger) WithField(string, interface{}) runtime.Logger     { return l }
func (l silentLogger) WithFields(map[string]interface{}) runtime.Logger { return l }
func (silentLogger) Fields() map[string]interface{}                     { return nil }

type validatorFunc func(context.Context, string, string, string) (Validated, error)

func (f validatorFunc) Validate(ctx context.Context, user, store, receipt string) (Validated, error) {
	return f(ctx, user, store, receipt)
}

func resetLimiter(t *testing.T) {
	t.Helper()
	previous := purchaseLimiter
	purchaseLimiter = ratelimit.NewLimiter(econ.PurchaseValidateRatePerSec, econ.PurchaseValidateBurst, econ.RateLimitIdleTTL)
	t.Cleanup(func() { purchaseLimiter = previous })
}

func session(userID, game string) context.Context {
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_ENV,
		map[string]string{gamectx.EnvGames: "cuvara,foo", econ.EnvFakePurchases: "true"})
	ctx = context.WithValue(ctx, runtime.RUNTIME_CTX_USER_ID, userID)
	return context.WithValue(ctx, runtime.RUNTIME_CTX_VARS, map[string]string{gamectx.VarGame: game})
}

func installCatalog(t *testing.T, nk *nkfake.Fake, game string, entries []econ.Entry) {
	t.Helper()
	c := econ.DefaultCatalog()
	c.Currencies = append(c.Currencies, econ.Currency{ID: "experience", Holder: econ.HolderCharacter, Kind: econ.KindProgression})
	c.Items = []econ.Item{{ID: "fixture_item", StackMax: 1}}
	c.Bundles = []econ.Bundle{{ID: "fixture_bundle", Products: map[string]string{
		econ.StoreFake: "fixture_product", econ.StoreApple: "synthetic.apple.bundle", econ.StoreGoogle: "synthetic.google.bundle",
		econ.StoreSteam: "synthetic.steam.bundle"}, Give: entries}}
	storeCatalog(t, nk, game, econ.CatalogDocument{Version: 1, Catalog: c})
}

func storeCatalog(t *testing.T, nk *nkfake.Fake, game string, document econ.CatalogDocument) {
	t.Helper()
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	nk.Put(gamectx.Scoped(game, econ.CollectionCatalog), econ.CatalogCurrentKey, "", string(raw))
}

func fakePayload(t *testing.T, tx, product string) string {
	t.Helper()
	receipt, err := json.Marshal(map[string]string{"transaction_id": tx, "product_id": product})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(econ.PurchaseValidateRequest{Store: econ.StoreFake, Receipt: string(receipt)})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func callPurchase(t *testing.T, ctx context.Context, nk *nkfake.Fake, payload string, at time.Time) (econ.PurchaseValidateResponse, error) {
	t.Helper()
	raw, err := purchaseValidateCore(ctx, silentLogger{}, nk, payload, func() time.Time { return at },
		StoreValidator{AppleClient: nk, GoogleClient: nk})
	if err != nil {
		return econ.PurchaseValidateResponse{}, err
	}
	var response econ.PurchaseValidateResponse
	if err := json.Unmarshal([]byte(raw), &response); err != nil {
		t.Fatal(err)
	}
	return response, nil
}

func TestFakePurchaseAppliesOnceAndReplaysStoredResult(t *testing.T) {
	for _, tc := range []struct {
		name, game         string
		entries            []econ.Entry
		wallet, deliveries int
	}{
		{"account", "cuvara", []econ.Entry{{ResourceID: "gold", Delta: 10}}, 1, 0},
		{"scoped account", "foo", []econ.Entry{{ResourceID: "gold", Delta: 10}}, 1, 0},
		{"mixed", "cuvara", []econ.Entry{{ResourceID: "gold", Delta: 10}, {ResourceID: "experience", Delta: 1}, {ResourceID: "fixture_item", Delta: 1}}, 1, 1},
		{"character only", "cuvara", []econ.Entry{{ResourceID: "experience", Delta: 1}}, 0, 1},
		{"item only", "foo", []econ.Entry{{ResourceID: "fixture_item", Delta: 1}}, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetLimiter(t)
			nk := nkfake.New()
			installCatalog(t, nk, tc.game, tc.entries)
			ctx := session("fixture_user", tc.game)
			payload := fakePayload(t, "fixture_tx", "fixture_product")
			first, err := callPurchase(t, ctx, nk, payload, fixtureNow)
			if err != nil || !first.Success || first.Replayed || first.BundleID != "fixture_bundle" {
				t.Fatalf("first = %+v, %v", first, err)
			}
			// Replays return historical balances and grants, independent of
			// subsequent wallet updates and changes to the product's bundle.
			wallet := nk.Wallet("fixture_user")
			wallet[gamectx.Scoped(tc.game, "gold")] += 100
			nk.SetWallet("fixture_user", wallet)
			object, _ := nk.Get(gamectx.Scoped(tc.game, econ.CollectionCatalog), econ.CatalogCurrentKey, "")
			var next econ.CatalogDocument
			if err := json.Unmarshal([]byte(object.Value), &next); err != nil {
				t.Fatal(err)
			}
			next.Version = 2
			next.Catalog.Bundles[0].ID = "changed_fixture_bundle"
			next.Catalog.Bundles[0].Give = []econ.Entry{{ResourceID: "gold", Delta: 1}}
			storeCatalog(t, nk, tc.game, next)
			second, err := callPurchase(t, ctx, nk, payload, fixtureNow.Add(time.Second))
			if err != nil || !second.Replayed {
				t.Fatalf("second = %+v, %v", second, err)
			}
			second.Replayed = false
			if !reflect.DeepEqual(first, second) {
				t.Fatalf("replay differs: %+v vs %+v", first, second)
			}
			if nk.Calls(nkfake.MethodMultiUpdate) != 1 || len(nk.Ledger("fixture_user")) != tc.wallet {
				t.Fatal("replay wrote a second transaction or ledger entry")
			}
			if len(nk.Objects(gamectx.Scoped(tc.game, econ.CollectionPurchases))) != 1 ||
				len(nk.Objects(gamectx.Scoped(tc.game, econ.CollectionReceipts))) != 1 ||
				len(nk.Objects(gamectx.Scoped(tc.game, econ.CollectionDeliveries))) != tc.deliveries {
				t.Fatal("purchase, receipt or delivery count differs")
			}
			obj, ok := nk.Get(gamectx.Scoped(tc.game, econ.CollectionPurchases), "fake.fixture_tx", "")
			var record econ.PurchaseRecord
			if !ok || json.Unmarshal([]byte(obj.Value), &record) != nil || record.Environment != econ.EnvironmentFake ||
				record.CreatedAt != fixtureNow.Unix() || record.UserID != "fixture_user" || record.CatalogVersion != 1 ||
				obj.UserID != nkfake.SystemUserID || obj.PermissionRead != 0 || obj.PermissionWrite != 0 {
				t.Fatalf("purchase storage = %+v", obj)
			}
			if strings.Contains(obj.Value, "receipt") {
				t.Fatal("purchase record stores a receipt")
			}
			if tc.deliveries == 1 {
				object, ok := nk.Get(gamectx.Scoped(tc.game, econ.CollectionDeliveries), first.DeliveryID, "fixture_user")
				var delivery econ.Delivery
				if !ok || json.Unmarshal([]byte(object.Value), &delivery) != nil || delivery.State != econ.DeliveryPending ||
					delivery.Source != econ.SourcePurchase || delivery.CharacterID != "" || delivery.CatalogVersion != 1 ||
					object.PermissionRead != 0 || object.PermissionWrite != 0 || len(delivery.Entries) != len(tc.entries)-tc.wallet {
					t.Fatalf("delivery = %+v, %+v", object, delivery)
				}
				for _, entry := range delivery.Entries {
					if entry.ResourceID == "gold" {
						t.Fatal("account grant duplicated in delivery")
					}
				}
			} else if first.DeliveryID != "" {
				t.Fatal("account-only grant produced a delivery")
			}
			if tc.wallet == 1 {
				ledger := nk.Ledger("fixture_user")
				if ledger[0].Changeset[gamectx.Scoped(tc.game, "gold")] != 10 ||
					ledger[0].Metadata[econ.MetaSource] != econ.SourcePurchase ||
					ledger[0].Metadata[econ.MetaTransactionID] != "fixture_tx" ||
					ledger[0].Metadata[econ.MetaStore] != econ.StoreFake {
					t.Fatal("missing purchase wallet metadata")
				}
			}
		})
	}
}

func TestPurchaseRefusalsDoNotWrite(t *testing.T) {
	for _, tc := range []struct {
		name, payload, reason string
		code                  int
		change                func(context.Context, *nkfake.Fake) context.Context
	}{
		{"malformed", `bad`, econ.ReasonInvalidPayload, 3, nil},
		{"null", `null`, econ.ReasonInvalidPayload, 3, nil},
		{"missing store", `{"receipt":"synthetic_lookup"}`, econ.ReasonInvalidStore, 3, nil},
		{"unknown store", `{"store":"unknown","receipt":"synthetic_lookup"}`, econ.ReasonInvalidStore, 3, nil},
		{"missing receipt", `{"store":"fake"}`, econ.ReasonInvalidField, 3, nil},
		{"malformed fake receipt", `{"store":"fake","receipt":"bad"}`, econ.ReasonInvalidReceipt, 3, nil},
		{"disabled fake", "", econ.ReasonFakePurchasesDisabled, 9, func(ctx context.Context, _ *nkfake.Fake) context.Context {
			return context.WithValue(ctx, runtime.RUNTIME_CTX_ENV, map[string]string{gamectx.EnvGames: "cuvara,foo"})
		}},
		{"unknown product", "", econ.ReasonUnknownProduct, 5, func(ctx context.Context, nk *nkfake.Fake) context.Context {
			storeCatalog(t, nk, "cuvara", econ.CatalogDocument{Version: 2, Catalog: econ.DefaultCatalog()})
			return ctx
		}},
		{"no published catalog", "", econ.ReasonUnknownProduct, 5, nil},
		{"unconfigured Steam", `{"store":"steam","receipt":"synthetic_lookup"}`, econ.ReasonStoreUnavailable, 9, nil},
		{"Nakama failure", `{"store":"apple","receipt":"synthetic_lookup"}`, econ.ReasonInvalidReceipt, 3, nil},
		{"cap whole bundle", "", econ.ReasonCapExceeded, 9, func(ctx context.Context, nk *nkfake.Fake) context.Context {
			var c econ.CatalogDocument
			obj, _ := nk.Get(econ.CollectionCatalog, econ.CatalogCurrentKey, "")
			if err := json.Unmarshal([]byte(obj.Value), &c); err != nil {
				t.Fatal(err)
			}
			c.Catalog.Currencies[0].Cap = 5
			storeCatalog(t, nk, "cuvara", c)
			return ctx
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetLimiter(t)
			nk := nkfake.New()
			if tc.name != "no published catalog" {
				installCatalog(t, nk, "cuvara", []econ.Entry{{ResourceID: "gold", Delta: 10}, {ResourceID: "fixture_item", Delta: 1}})
			}
			ctx := session("fixture_user", "cuvara")
			if tc.change != nil {
				ctx = tc.change(ctx, nk)
			}
			payload := tc.payload
			if payload == "" {
				payload = fakePayload(t, "fixture_tx", "fixture_product")
			}
			_, err := callPurchase(t, ctx, nk, payload, fixtureNow)
			if econ.ReasonOf(err) != tc.reason || econ.CodeOf(err) != tc.code {
				t.Fatalf("got %v, want %s (%d)", err, tc.reason, tc.code)
			}
			if nk.Calls(nkfake.MethodMultiUpdate) != 0 || len(nk.Wallet("fixture_user")) != 0 ||
				len(nk.Objects(econ.CollectionPurchases)) != 0 || len(nk.Objects(econ.CollectionDeliveries)) != 0 || len(nk.Objects(econ.CollectionReceipts)) != 0 {
				t.Fatal("refused purchase changed storage or wallet")
			}
		})
	}
}

func TestServerWithoutSessionIsRefusedBeforeParsing(t *testing.T) {
	for _, ctx := range []context.Context{
		context.Background(),
		context.WithValue(context.Background(), runtime.RUNTIME_CTX_SESSION_ID, "only_session_marker"),
	} {
		nk := nkfake.New()
		_, err := callPurchase(t, ctx, nk, "malformed", fixtureNow)
		if !errors.Is(err, econ.ErrSessionRequired) || econ.CodeOf(err) != 3 {
			t.Fatalf("got %v", err)
		}
		if nk.Calls(nkfake.MethodStorageRead) != 0 {
			t.Fatal("server caller touched storage")
		}
	}
}

func TestRateLimitPerUserAcrossGamesBeforeParsing(t *testing.T) {
	resetLimiter(t)
	nk := nkfake.New()
	for n := 0; n < econ.PurchaseValidateBurst; n++ {
		_, err := callPurchase(t, session("rate_user", "cuvara"), nk, "malformed", fixtureNow)
		if !errors.Is(err, econ.ErrInvalidPayload) {
			t.Fatalf("burst %d: %v", n, err)
		}
	}
	if _, err := callPurchase(t, session("rate_user", "foo"), nk, "malformed", fixtureNow); !errors.Is(err, econ.ErrRateLimited) {
		t.Fatalf("sixth request = %v", err)
	}
	for _, tc := range []struct {
		user string
		at   time.Time
	}{
		{"other_rate_user", fixtureNow}, {"rate_user", fixtureNow.Add(time.Second)},
	} {
		if _, err := callPurchase(t, session(tc.user, "cuvara"), nk, "malformed", tc.at); !errors.Is(err, econ.ErrInvalidPayload) {
			t.Fatalf("refill or other user = %v", err)
		}
	}
	if nk.Calls(nkfake.MethodStorageRead) != 0 {
		t.Fatal("malformed or limited request touched storage")
	}
}

func TestPurchaseUsesSessionIdentityAndGame(t *testing.T) {
	resetLimiter(t)
	nk := nkfake.New()
	installCatalog(t, nk, "foo", []econ.Entry{{ResourceID: "gold", Delta: 10}})
	payload := fakePayload(t, "fixture_tx", "fixture_product")
	var fields map[string]interface{}
	if err := json.Unmarshal([]byte(payload), &fields); err != nil {
		t.Fatal(err)
	}
	fields["user_id"] = "victim"
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := callPurchase(t, session("real_user", "foo"), nk, string(raw), fixtureNow); err != nil {
		t.Fatal(err)
	}
	if nk.Wallet("real_user")["foo.gold"] != 10 || len(nk.Wallet("victim")) != 0 {
		t.Fatal("payload changed beneficiary")
	}
	fields["game_id"] = "cuvara"
	raw, err = json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := callPurchase(t, session("real_user", "foo"), nk, string(raw), fixtureNow.Add(time.Second)); !errors.Is(err, gamectx.ErrGameMismatch) {
		t.Fatalf("game override = %v", err)
	}
	badCtx := context.WithValue(session("config_user", "foo"), runtime.RUNTIME_CTX_ENV, map[string]string{gamectx.EnvGames: "INVALID"})
	if _, err := callPurchase(t, badCtx, nk, payload, fixtureNow); !errors.Is(err, econ.ErrInternal) {
		t.Fatalf("invalid allow-list = %v", err)
	}
}

func TestTwoGamesNeverSharePurchases(t *testing.T) {
	resetLimiter(t)
	nk := nkfake.New()
	entries := []econ.Entry{{ResourceID: "gold", Delta: 10}, {ResourceID: "fixture_item", Delta: 1}}
	for _, game := range []string{"cuvara", "foo"} {
		installCatalog(t, nk, game, entries)
		first, err := callPurchase(t, session("fixture_user", game), nk, fakePayload(t, "shared_fixture_tx", "fixture_product"), fixtureNow)
		if err != nil || first.Replayed {
			t.Fatalf("game %s: %+v %v", game, first, err)
		}
		for _, collection := range []string{econ.CollectionPurchases, econ.CollectionReceipts, econ.CollectionDeliveries} {
			if len(nk.Objects(gamectx.Scoped(game, collection))) != 1 {
				t.Fatalf("%s/%s missing scoped record", game, collection)
			}
		}
	}
	if !reflect.DeepEqual(nk.Wallet("fixture_user"), map[string]int64{"gold": 10, "foo.gold": 10}) || nk.Calls(nkfake.MethodMultiUpdate) != 2 {
		t.Fatal("games shared a wallet key or idempotency record")
	}
}

func TestOtherUsersTransactionIsRefused(t *testing.T) {
	resetLimiter(t)
	nk := nkfake.New()
	installCatalog(t, nk, "cuvara", []econ.Entry{{ResourceID: "gold", Delta: 10}})
	payload := fakePayload(t, "fixture_tx", "fixture_product")
	if _, err := callPurchase(t, session("owner", "cuvara"), nk, payload, fixtureNow); err != nil {
		t.Fatal(err)
	}
	if _, err := callPurchase(t, session("other", "cuvara"), nk, payload, fixtureNow); econ.ReasonOf(err) != econ.ReasonPurchaseOwnedByOtherUser || econ.CodeOf(err) != 7 {
		t.Fatalf("other user's transaction = %v", err)
	}
	if nk.Calls(nkfake.MethodMultiUpdate) != 1 || len(nk.Wallet("other")) != 0 {
		t.Fatal("other user received a grant")
	}
}

func TestAtomicPurchaseFailureCanRetry(t *testing.T) {
	for _, entries := range [][]econ.Entry{
		{{ResourceID: "gold", Delta: 10}, {ResourceID: "fixture_item", Delta: 1}},
		{{ResourceID: "fixture_item", Delta: 1}},
	} {
		t.Run(fmt.Sprintf("entries_%d", len(entries)), func(t *testing.T) {
			resetLimiter(t)
			nk := nkfake.New()
			installCatalog(t, nk, "cuvara", entries)
			nk.FailOn(nkfake.MethodMultiUpdate, errors.New("synthetic transaction failure"), 1)
			payload := fakePayload(t, "fixture_tx", "fixture_product")
			if _, err := callPurchase(t, session("fixture_user", "cuvara"), nk, payload, fixtureNow); !errors.Is(err, econ.ErrInternal) {
				t.Fatalf("failure = %v", err)
			}
			for _, collection := range []string{econ.CollectionPurchases, econ.CollectionReceipts, econ.CollectionDeliveries, econ.CollectionState} {
				if len(nk.Objects(collection)) != 0 {
					t.Fatalf("partial write to %s", collection)
				}
			}
			if len(nk.Wallet("fixture_user")) != 0 || len(nk.Ledger("fixture_user")) != 0 {
				t.Fatal("partial wallet commit")
			}
			if result, err := callPurchase(t, session("fixture_user", "cuvara"), nk, payload, fixtureNow.Add(time.Second)); err != nil || result.Replayed || !result.Success {
				t.Fatalf("retry = %+v %v", result, err)
			}
		})
	}
}

// lostReplyNK commits the first MultiUpdate but hides its successful reply.
// The receipt and purchase record must recover the committed grant.
type lostReplyNK struct {
	econ.NK
	lost bool
}

func (n *lostReplyNK) MultiUpdate(ctx context.Context, accounts []*runtime.AccountUpdate, writes []*runtime.StorageWrite,
	deletes []*runtime.StorageDelete, wallet []*runtime.WalletUpdate, updateLedger bool,
) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error) {
	acks, results, err := n.NK.MultiUpdate(ctx, accounts, writes, deletes, wallet, updateLedger)
	if err == nil && !n.lost {
		n.lost = true
		return nil, nil, errors.New("synthetic lost commit reply")
	}
	return acks, results, err
}

func TestPurchaseLostCommitReplyReplays(t *testing.T) {
	for _, game := range []string{"cuvara", "foo"} {
		t.Run(game, func(t *testing.T) {
			nk := nkfake.New()
			installCatalog(t, nk, game, []econ.Entry{{ResourceID: "gold", Delta: 10}, {ResourceID: "fixture_item", Delta: 1}})
			wrapped := &lostReplyNK{NK: nk}
			validated := Validated{Store: econ.StoreFake, TransactionID: "fixture_tx", ProductID: "fixture_product", Environment: econ.EnvironmentFake}
			first, err := grant(context.Background(), wrapped, game, "owner", validated, fixtureNow.Unix())
			if err != nil || !first.Success || !first.Replayed || first.Balances["gold"] != 10 {
				t.Fatalf("lost reply recovery = %+v, %v", first, err)
			}
			again, err := grant(context.Background(), wrapped, game, "owner", validated, fixtureNow.Unix()+1)
			if err != nil || !reflect.DeepEqual(first, again) || nk.Calls(nkfake.MethodMultiUpdate) != 1 || len(nk.Ledger("owner")) != 1 {
				t.Fatalf("replay = %+v, %v", again, err)
			}
		})
	}
}

func TestConcurrentTransactionSubmissions(t *testing.T) {
	for _, sameUser := range []bool{true, false} {
		t.Run(fmt.Sprintf("same_user_%t", sameUser), func(t *testing.T) {
			nk := nkfake.New()
			installCatalog(t, nk, "cuvara", []econ.Entry{{ResourceID: "gold", Delta: 10}, {ResourceID: "fixture_item", Delta: 1}})
			// Force both requests past the initial purchase read before either
			// MultiUpdate, exercising recovery of the create-only write race.
			var arrived atomic.Int32
			barrier := make(chan struct{})
			nk.OnCall = func(method string) {
				if method != nkfake.MethodMultiUpdate {
					return
				}
				n := arrived.Add(1)
				if n == 2 {
					close(barrier)
				}
				if n <= 2 {
					<-barrier
				}
			}
			var wg sync.WaitGroup
			type outcome struct {
				response econ.PurchaseValidateResponse
				err      error
			}
			outcomes := make(chan outcome, 2)
			for i := 0; i < 2; i++ {
				user := "owner"
				if !sameUser {
					user = fmt.Sprintf("user_%d", i)
				}
				wg.Add(1)
				go func(user string) {
					defer wg.Done()
					response, err := grant(context.Background(), nk, "cuvara", user,
						Validated{Store: econ.StoreFake, TransactionID: "fixture_tx", ProductID: "fixture_product", Environment: econ.EnvironmentFake}, fixtureNow.Unix())
					outcomes <- outcome{response, err}
				}(user)
			}
			wg.Wait()
			close(outcomes)
			successes, replays, refusals := 0, 0, 0
			for outcome := range outcomes {
				if outcome.err != nil {
					if econ.ReasonOf(outcome.err) != econ.ReasonPurchaseOwnedByOtherUser {
						t.Fatal(outcome.err)
					}
					refusals++
				} else {
					successes++
					if outcome.response.Replayed {
						replays++
					}
				}
			}
			if sameUser && (successes != 2 || replays != 1 || refusals != 0) {
				t.Fatalf("same-user counts = %d %d %d", successes, replays, refusals)
			}
			if !sameUser && (successes != 1 || replays != 0 || refusals != 1) {
				t.Fatalf("cross-user counts = %d %d %d", successes, replays, refusals)
			}
			for _, collection := range []string{econ.CollectionPurchases, econ.CollectionReceipts, econ.CollectionDeliveries} {
				if len(nk.Objects(collection)) != 1 {
					t.Fatalf("%s committed more than once", collection)
				}
			}
			if sameUser {
				if nk.Wallet("owner")["gold"] != 10 || len(nk.Ledger("owner")) != 1 {
					t.Fatal("same user granted twice")
				}
			} else if nk.Wallet("user_0")["gold"]+nk.Wallet("user_1")["gold"] != 10 || len(nk.Ledger("user_0"))+len(nk.Ledger("user_1")) != 1 {
				t.Fatal("cross-user race granted twice")
			}
		})
	}
}

func TestCustomValidatorCannotBypassGateOrLeakErrors(t *testing.T) {
	resetLimiter(t)
	nk := nkfake.New()
	var calls int
	validator := validatorFunc(func(context.Context, string, string, string) (Validated, error) {
		calls++
		return Validated{}, errors.New("synthetic sensitive provider error")
	})
	ctx := context.WithValue(session("fixture_user", "cuvara"), runtime.RUNTIME_CTX_ENV, map[string]string{gamectx.EnvGames: "cuvara"})
	_, err := purchaseValidateCore(ctx, silentLogger{}, nk, fakePayload(t, "fixture_tx", "fixture_product"), func() time.Time { return fixtureNow }, validator)
	if econ.ReasonOf(err) != econ.ReasonFakePurchasesDisabled || calls != 0 {
		t.Fatal("custom validator bypassed fake gate")
	}
	_, err = purchaseValidateCore(session("fixture_user", "cuvara"), silentLogger{}, nk,
		`{"store":"apple","receipt":"synthetic_lookup"}`, func() time.Time { return fixtureNow }, validator)
	if err == nil || err.Error() != econ.ReasonInvalidReceipt || calls != 1 {
		t.Fatalf("provider error exposed: %v", err)
	}
}
