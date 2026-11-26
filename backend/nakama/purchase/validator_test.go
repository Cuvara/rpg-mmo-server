package purchase

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type steamFixtureClient struct {
	txn             SteamTransaction
	err             error
	userID, receipt string
	calls           int
}

func (s *steamFixtureClient) QueryTxn(_ context.Context, userID, receipt string) (SteamTransaction, error) {
	s.calls++
	s.userID, s.receipt = userID, receipt
	return s.txn, s.err
}

func readFixture(t *testing.T, name string, into interface{}) {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}

func TestStoreFixtureMapping(t *testing.T) {
	for _, tc := range []struct{ store, product, environment string }{
		{econ.StoreApple, "synthetic.apple.bundle", econ.EnvironmentSandbox},
		{econ.StoreGoogle, "synthetic.google.bundle", econ.EnvironmentProduction},
		{econ.StoreSteam, "synthetic.steam.bundle", econ.EnvironmentProduction},
	} {
		t.Run(tc.store, func(t *testing.T) {
			nk := nkfake.New()
			steam := &steamFixtureClient{}
			if tc.store == econ.StoreSteam {
				readFixture(t, tc.store, &steam.txn)
			} else {
				var response api.ValidatePurchaseResponse
				readFixture(t, tc.store, &response)
				// The contract chooses the first transaction; additional validated
				// transactions are not silently applied as more bundles.
				response.ValidatedPurchases = append(response.ValidatedPurchases, &api.ValidatedPurchase{TransactionId: "ignored"})
				nk.SetPurchaseFixture(tc.store, "synthetic_lookup", &response, nil)
			}
			validator := StoreValidator{AppleClient: nk, GoogleClient: nk, SteamClient: steam}
			got, err := validator.Validate(context.Background(), "fixture_user", tc.store, "synthetic_lookup")
			want := Validated{Store: tc.store, TransactionID: tc.store + "_fixture_001", ProductID: tc.product,
				Environment: tc.environment, PurchaseTime: 1795000000}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("mapping = %+v, %v; want %+v", got, err, want)
			}
			if tc.store == econ.StoreSteam {
				if steam.calls != 1 || steam.userID != "fixture_user" || steam.receipt != "synthetic_lookup" {
					t.Fatal("Steam query identity or receipt was not forwarded")
				}
			} else {
				calls := nk.PurchaseCalls()
				if len(calls) != 1 || calls[0].Store != tc.store || calls[0].UserID != "fixture_user" || !calls[0].Persist || calls[0].Receipt != "synthetic_lookup" {
					t.Fatal("Nakama wrapper must forward identity and receipt with persist=true")
				}
			}
		})
	}
}

func TestNakamaWrapperRefusals(t *testing.T) {
	for _, store := range []string{econ.StoreApple, econ.StoreGoogle} {
		for _, tc := range []struct {
			name        string
			mutate      func(*api.ValidatePurchaseResponse)
			providerErr error
			reason      string
			code        int
		}{
			{"provider failure", func(*api.ValidatePurchaseResponse) {}, errors.New("synthetic sensitive provider failure"), econ.ReasonInvalidReceipt, 3},
			{"no purchases", func(r *api.ValidatePurchaseResponse) { r.ValidatedPurchases = nil }, nil, econ.ReasonInvalidReceipt, 3},
			{"nil purchase", func(r *api.ValidatePurchaseResponse) { r.ValidatedPurchases[0] = nil }, nil, econ.ReasonInvalidReceipt, 3},
			{"transaction missing", func(r *api.ValidatePurchaseResponse) { r.ValidatedPurchases[0].TransactionId = "" }, nil, econ.ReasonInvalidReceipt, 3},
			{"transaction malformed", func(r *api.ValidatePurchaseResponse) { r.ValidatedPurchases[0].TransactionId = "bad/id" }, nil, econ.ReasonInvalidReceipt, 3},
			{"transaction too long", func(r *api.ValidatePurchaseResponse) {
				r.ValidatedPurchases[0].TransactionId = strings.Repeat("x", 128)
			}, nil, econ.ReasonInvalidReceipt, 3},
			{"product missing", func(r *api.ValidatePurchaseResponse) { r.ValidatedPurchases[0].ProductId = "" }, nil, econ.ReasonInvalidReceipt, 3},
			{"wrong provider", func(r *api.ValidatePurchaseResponse) {
				r.ValidatedPurchases[0].Store = api.StoreProvider_HUAWEI_APP_GALLERY
			}, nil, econ.ReasonInvalidReceipt, 3},
			{"environment unknown", func(r *api.ValidatePurchaseResponse) {
				r.ValidatedPurchases[0].Environment = api.StoreEnvironment_UNKNOWN
			}, nil, econ.ReasonInvalidReceipt, 3},
			{"refunded", func(r *api.ValidatePurchaseResponse) {
				r.ValidatedPurchases[0].RefundTime = &timestamppb.Timestamp{Seconds: 1795000100}
			}, nil, econ.ReasonInvalidReceipt, 3},
			{"bad timestamp", func(r *api.ValidatePurchaseResponse) {
				r.ValidatedPurchases[0].PurchaseTime = &timestamppb.Timestamp{Seconds: -1}
			}, nil, econ.ReasonInvalidReceipt, 3},
			{"other owner", func(r *api.ValidatePurchaseResponse) { r.ValidatedPurchases[0].UserId = "another_user" }, nil, econ.ReasonPurchaseOwnedByOtherUser, 7},
		} {
			t.Run(store+"/"+tc.name, func(t *testing.T) {
				nk := nkfake.New()
				var response api.ValidatePurchaseResponse
				readFixture(t, store, &response)
				tc.mutate(&response)
				nk.SetPurchaseFixture(store, "synthetic_lookup", &response, tc.providerErr)
				_, err := (StoreValidator{AppleClient: nk, GoogleClient: nk}).Validate(context.Background(), "fixture_user", store, "synthetic_lookup")
				if econ.ReasonOf(err) != tc.reason || econ.CodeOf(err) != tc.code || strings.Contains(err.Error(), "sensitive") {
					t.Fatalf("refusal = %v; want %s (%d)", err, tc.reason, tc.code)
				}
			})
		}
	}
}

func TestSteamWrapperRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*steamFixtureClient)
		reason string
		code   int
	}{
		{"provider failure", func(s *steamFixtureClient) { s.err = errors.New("synthetic sensitive failure") }, econ.ReasonInvalidReceipt, 3},
		{"not approved", func(s *steamFixtureClient) { s.txn.Status = "Denied" }, econ.ReasonInvalidReceipt, 3},
		{"refunded", func(s *steamFixtureClient) { s.txn.Status = "Refunded" }, econ.ReasonInvalidReceipt, 3},
		{"no identity", func(s *steamFixtureClient) { s.txn.UserID = "" }, econ.ReasonInvalidReceipt, 3},
		{"other user", func(s *steamFixtureClient) { s.txn.UserID = "other" }, econ.ReasonPurchaseOwnedByOtherUser, 7},
		{"no transaction", func(s *steamFixtureClient) { s.txn.TransactionID = "" }, econ.ReasonInvalidReceipt, 3},
		{"fake environment", func(s *steamFixtureClient) { s.txn.Environment = econ.EnvironmentFake }, econ.ReasonInvalidReceipt, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &steamFixtureClient{}
			readFixture(t, "steam", &client.txn)
			tc.mutate(client)
			_, err := (Steam{Client: client}).Validate(context.Background(), "fixture_user", econ.StoreSteam, "synthetic_lookup")
			if econ.ReasonOf(err) != tc.reason || econ.CodeOf(err) != tc.code || strings.Contains(err.Error(), "sensitive") {
				t.Fatalf("refusal = %v", err)
			}
		})
	}
}

func TestValidatorsRejectWrongStore(t *testing.T) {
	for _, validator := range []Validator{Fake{}, Apple{}, Google{}, Steam{}} {
		if _, err := validator.Validate(context.Background(), "fixture_user", "unknown", "synthetic_lookup"); econ.ReasonOf(err) != econ.ReasonInvalidStore {
			t.Fatalf("%T: %v", validator, err)
		}
	}
}

func TestUnconfiguredStore(t *testing.T) {
	for _, store := range []string{econ.StoreApple, econ.StoreGoogle, econ.StoreSteam, "unknown"} {
		t.Run(store, func(t *testing.T) {
			_, err := (StoreValidator{}).Validate(context.Background(), "fixture_user", store, "synthetic_lookup")
			want := econ.ReasonStoreUnavailable
			if store == "unknown" {
				want = econ.ReasonInvalidStore
			}
			if econ.ReasonOf(err) != want {
				t.Fatalf("got %v, want %s", err, want)
			}
		})
	}
}

func TestFakeRuntimeGateAndReceipts(t *testing.T) {
	t.Setenv(econ.EnvFakePurchases, "true") // Process env alone must not enable it.
	for _, tc := range []struct{ name, enabled, receipt, reason string }{
		{"runtime absent", "", `{"transaction_id":"fixture_tx","product_id":"fixture_product"}`, econ.ReasonFakePurchasesDisabled},
		{"runtime false", "false", `{}`, econ.ReasonFakePurchasesDisabled},
		{"runtime exact", "TRUE", `{}`, econ.ReasonFakePurchasesDisabled},
		{"malformed", "true", `not_json`, econ.ReasonInvalidReceipt},
		{"null", "true", `null`, econ.ReasonInvalidReceipt},
		{"no transaction", "true", `{"product_id":"fixture_product"}`, econ.ReasonInvalidReceipt},
		{"no product", "true", `{"transaction_id":"fixture_tx"}`, econ.ReasonInvalidReceipt},
		{"success", "true", `{"transaction_id":"fixture_tx","product_id":"fixture_product"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.enabled != "" {
				ctx = context.WithValue(ctx, runtime.RUNTIME_CTX_ENV, map[string]string{econ.EnvFakePurchases: tc.enabled})
			}
			got, err := (Fake{}).Validate(ctx, "fixture_user", econ.StoreFake, tc.receipt)
			if econ.ReasonOf(err) != tc.reason {
				t.Fatalf("got %v, want %s", err, tc.reason)
			}
			if tc.reason == "" && (got.Environment != econ.EnvironmentFake || got.TransactionID != "fixture_tx" || got.ProductID != "fixture_product") {
				t.Fatalf("fake = %+v", got)
			}
		})
	}
}
