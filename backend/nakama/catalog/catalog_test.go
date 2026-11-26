package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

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
	return context.WithValue(context.Background(), runtime.RUNTIME_CTX_ENV, map[string]string{gamectx.EnvGames: "cuvara,other"})
}

func publishRequest() econ.CatalogPublishRequest {
	return econ.CatalogPublishRequest{Actor: "operator", Reason: "catalog update", Catalog: validCatalog()}
}

func mustJSON(t *testing.T, value interface{}) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func mustPublish(t *testing.T, nk econ.NK, game string, req econ.CatalogPublishRequest) econ.CatalogPublishResponse {
	t.Helper()
	response, err := Publish(serverContext(), nk, game, req, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func TestLoadDefault(t *testing.T) {
	nk := nkfake.New()
	document, err := Load(serverContext(), nk, "cuvara")
	if err != nil || document.Version != 0 || !reflect.DeepEqual(document.Catalog, econ.DefaultCatalog()) {
		t.Fatalf("default catalog: %+v, %v", document, err)
	}
	if nk.Calls(nkfake.MethodMultiUpdate) != 0 || len(nk.Objects(econ.CollectionCatalog)) != 0 {
		t.Fatal("loading the default must write nothing")
	}
}

func TestPublishVersionsAndAtomicHistory(t *testing.T) {
	ctx, nk, req := serverContext(), nkfake.New(), publishRequest()
	first := mustPublish(t, nk, "cuvara", req)
	if !first.Success || first.Version != 1 || first.PreviousVersion != 0 || first.PublishedAt != fixedNow().Unix() {
		t.Fatalf("first response: %+v", first)
	}
	canonical := mustJSON(t, req.Catalog)
	sum := sha256.Sum256([]byte(canonical))
	if first.Hash != hex.EncodeToString(sum[:]) {
		t.Fatal("hash must use canonical catalog JSON")
	}
	original, ok := nk.Get(econ.CollectionCatalog, "v1", "")
	if !ok {
		t.Fatal("history missing")
	}
	current, ok := nk.Get(econ.CollectionCatalog, "current", "")
	if !ok || current.Value != original.Value {
		t.Fatal("current and history must match")
	}
	for _, object := range nk.Objects(econ.CollectionCatalog) {
		if object.UserID != "" || object.PermissionRead != 0 || object.PermissionWrite != 0 {
			t.Fatalf("catalog must be system-owned and private: %+v", object)
		}
	}
	req.ExpectedVersion = 1
	req.Catalog.Currencies[0].Name["en"] = "Updated gold"
	second := mustPublish(t, nk, "cuvara", req)
	if second.Version != 2 || second.PreviousVersion != 1 || second.Hash == first.Hash {
		t.Fatalf("second response: %+v", second)
	}
	unchanged, _ := nk.Get(econ.CollectionCatalog, "v1", "")
	if unchanged != original {
		t.Fatal("immutable v1 was changed")
	}
	document, err := Load(ctx, nk, "cuvara")
	if err != nil || document.Version != 2 || document.Actor != req.Actor || document.Reason != req.Reason || document.Hash != second.Hash {
		t.Fatalf("loaded catalog: %+v, %v", document, err)
	}
	if nk.Calls(nkfake.MethodMultiUpdate) != 2 || nk.Calls(nkfake.MethodStorageWrite) != 0 || len(nk.Objects(econ.CollectionCatalog)) != 3 {
		t.Fatal("each publish must use exactly one MultiUpdate for current plus history")
	}
}

func TestPublishRefusals(t *testing.T) {
	cases := []struct {
		name   string
		change func(*econ.CatalogPublishRequest)
		code   int
		reason string
	}{
		{"unresolved reference", func(r *econ.CatalogPublishRequest) { r.Catalog.Offers[0].Give[0].ResourceID = "missing" }, 3, econ.ReasonUnresolvedReference},
		{"held item removed", func(r *econ.CatalogPublishRequest) {
			r.Catalog.Items = nil
			r.Catalog.LootTables = nil
			r.Catalog.Offers = nil
			r.Catalog.Vendors = nil
			r.Catalog.Bundles = nil
		}, 9, econ.ReasonResourceRemoved},
		{"held account currency removed", func(r *econ.CatalogPublishRequest) {
			r.Catalog.Currencies = r.Catalog.Currencies[1:]
			r.Catalog.RewardTables = nil
			r.Catalog.Items[0].SellValue = nil
			r.Catalog.Offers[0].Cost = nil
		}, 9, econ.ReasonResourceRemoved},
		{"held character currency removed", func(r *econ.CatalogPublishRequest) {
			r.Catalog.Currencies = r.Catalog.Currencies[:1]
			r.Catalog.LevelCurve = nil
		}, 9, econ.ReasonResourceRemoved},
		{"account holder changed", func(r *econ.CatalogPublishRequest) { r.Catalog.Currencies[0].Holder = econ.HolderCharacter }, 9, econ.ReasonHolderChanged},
		{"character holder changed", func(r *econ.CatalogPublishRequest) {
			r.Catalog.Currencies[1].Holder = econ.HolderAccount
			r.Catalog.LevelCurve = nil
		}, 9, econ.ReasonHolderChanged},
		{"version conflict", func(r *econ.CatalogPublishRequest) { r.ExpectedVersion = 0 }, 9, econ.ReasonCatalogVersionConflict},
		{"future version conflict", func(r *econ.CatalogPublishRequest) { r.ExpectedVersion = 2 }, 9, econ.ReasonCatalogVersionConflict},
		{"validation before conflict", func(r *econ.CatalogPublishRequest) { r.ExpectedVersion = 0; r.Catalog.Schema = "bad" }, 3, econ.ReasonInvalidSchema},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nk := nkfake.New()
			mustPublish(t, nk, "cuvara", publishRequest())
			nk.SetWallet("player", map[string]int64{"gold": 1})
			before := nk.Objects(econ.CollectionCatalog)
			req := publishRequest()
			req.ExpectedVersion = 1
			tc.change(&req)
			_, err := Publish(serverContext(), nk, "cuvara", req, fixedNow)
			assertError(t, err, tc.code, tc.reason)
			if !reflect.DeepEqual(before, nk.Objects(econ.CollectionCatalog)) || nk.Calls(nkfake.MethodMultiUpdate) != 1 {
				t.Fatal("refused publish changed storage")
			}
		})
	}
}

func TestPublishCollectsRuleFailures(t *testing.T) {
	nk := nkfake.New()
	mustPublish(t, nk, "cuvara", publishRequest())
	req := publishRequest()
	req.ExpectedVersion = 1
	req.Catalog = econ.DefaultCatalog()
	_, err := Publish(serverContext(), nk, "cuvara", req, fixedNow)
	assertError(t, err, 9, econ.ReasonResourceRemoved)
	if !strings.Contains(err.Error(), "resource_removed: experience") || !strings.Contains(err.Error(), "resource_removed: potion") {
		t.Fatalf("want all publish rule failures, got %v", err)
	}
}

func TestPublishDryRun(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "first", true: "update"}[existing], func(t *testing.T) {
			nk, req := nkfake.New(), publishRequest()
			if existing {
				mustPublish(t, nk, "cuvara", req)
				req.ExpectedVersion = 1
			}
			before, calls := nk.Objects(econ.CollectionCatalog), nk.Calls(nkfake.MethodMultiUpdate)
			req.DryRun = true
			response := mustPublish(t, nk, "cuvara", req)
			if !response.DryRun || response.Version != req.ExpectedVersion+1 || response.PublishedAt != 0 || len(response.Hash) != 64 {
				t.Fatalf("dry run: %+v", response)
			}
			if !reflect.DeepEqual(before, nk.Objects(econ.CollectionCatalog)) || calls != nk.Calls(nkfake.MethodMultiUpdate) {
				t.Fatal("dry run wrote storage")
			}
		})
	}
}

func TestDryRunChecksPublishRules(t *testing.T) {
	nk := nkfake.New()
	mustPublish(t, nk, "cuvara", publishRequest())
	req := publishRequest()
	req.ExpectedVersion, req.DryRun = 1, true
	req.Catalog.Currencies[0].Holder = econ.HolderCharacter
	_, err := Publish(serverContext(), nk, "cuvara", req, fixedNow)
	assertError(t, err, 9, econ.ReasonHolderChanged)
	if nk.Calls(nkfake.MethodMultiUpdate) != 1 {
		t.Fatal("dry run wrote storage")
	}
}

func TestPublishDeprecation(t *testing.T) {
	nk := nkfake.New()
	mustPublish(t, nk, "cuvara", publishRequest())
	req := publishRequest()
	req.ExpectedVersion = 1
	req.Catalog.Items[0].Deprecated = true
	req.Catalog.Currencies[0].Deprecated = true
	if response := mustPublish(t, nk, "cuvara", req); response.Version != 2 {
		t.Fatal(response)
	}
}

func TestPublishRace(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "create", true: "update"}[existing], func(t *testing.T) {
			nk, loser := nkfake.New(), publishRequest()
			if existing {
				mustPublish(t, nk, "cuvara", loser)
				loser.ExpectedVersion = 1
			}
			winner := publishRequest()
			winner.ExpectedVersion = loser.ExpectedVersion
			winner.Catalog.Currencies[0].Name["en"] = "Winner gold"
			nk.OnCall = func(method string) {
				if method != nkfake.MethodMultiUpdate {
					return
				}
				nk.OnCall = nil
				mustPublish(t, nk, "cuvara", winner)
			}
			_, err := Publish(serverContext(), nk, "cuvara", loser, fixedNow)
			assertError(t, err, 9, econ.ReasonCatalogVersionConflict)
			document, err := Load(serverContext(), nk, "cuvara")
			if err != nil || document.Catalog.Currencies[0].Name["en"] != "Winner gold" || document.Version != winner.ExpectedVersion+1 {
				t.Fatalf("racing loser changed winner: %+v %v", document, err)
			}
			if len(nk.Objects(econ.CollectionCatalog)) != int(document.Version)+1 {
				t.Fatal("losing publish created history")
			}
		})
	}
}

func TestPublishHistoryCreateOnly(t *testing.T) {
	nk := nkfake.New()
	mustPublish(t, nk, "cuvara", publishRequest())
	nk.Put(econ.CollectionCatalog, "v2", "", `{"existing":"immutable"}`)
	before := nk.Objects(econ.CollectionCatalog)
	req := publishRequest()
	req.ExpectedVersion = 1
	_, err := Publish(serverContext(), nk, "cuvara", req, fixedNow)
	assertError(t, err, 9, econ.ReasonCatalogVersionConflict)
	if !reflect.DeepEqual(before, nk.Objects(econ.CollectionCatalog)) {
		t.Fatal("failed history create changed current")
	}
}

func TestCatalogGameIsolation(t *testing.T) {
	nk, ctx := nkfake.New(), serverContext()
	first := mustPublish(t, nk, "cuvara", publishRequest())
	other, err := Load(ctx, nk, "other")
	if err != nil || other.Version != 0 {
		t.Fatalf("default game leaked into other: %+v %v", other, err)
	}
	req := publishRequest()
	req.Catalog.Currencies[0].Name["en"] = "Other gold"
	second := mustPublish(t, nk, "other", req)
	if first.Version != 1 || second.Version != 1 || first.Hash == second.Hash {
		t.Fatal("game versions or content shared")
	}
	for _, game := range []string{"cuvara", "other"} {
		collection := gamectx.Scoped(game, econ.CollectionCatalog)
		if len(nk.Objects(collection)) != 2 {
			t.Fatalf("missing scoped catalog: %s", collection)
		}
		document, err := Load(ctx, nk, game)
		if err != nil || document.Version != 1 {
			t.Fatalf("load %s: %+v %v", game, document, err)
		}
		if game == "cuvara" && document.Hash != first.Hash || game == "other" && document.Hash != second.Hash {
			t.Fatal("cross-game read")
		}
		responseJSON, err := catalogGetCore(ctx, noopLogger{}, nk, mustJSON(t, econ.CatalogGetRequest{GameID: game}), fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		var response econ.CatalogGetResponse
		if err := json.Unmarshal([]byte(responseJSON), &response); err != nil {
			t.Fatal(err)
		}
		if response.Hash != document.Hash {
			t.Fatal("RPC returned another game's catalog")
		}
	}
}

func TestCatalogStorageFailures(t *testing.T) {
	for _, method := range []string{nkfake.MethodStorageRead, nkfake.MethodMultiUpdate} {
		t.Run(method, func(t *testing.T) {
			nk := nkfake.New()
			nk.FailOn(method, errors.New("synthetic failure"), 1)
			_, err := Publish(serverContext(), nk, "cuvara", publishRequest(), fixedNow)
			assertError(t, err, 13, econ.ReasonInternal)
			if len(nk.Objects(econ.CollectionCatalog)) != 0 {
				t.Fatal("failure left a partial catalog")
			}
		})
	}
}

func TestLoadCorruptStorage(t *testing.T) {
	for _, value := range []string{"{", "null", `{ "version": 0 }`} {
		t.Run(value, func(t *testing.T) {
			nk := nkfake.New()
			nk.Put(econ.CollectionCatalog, "current", "", value)
			if _, err := Load(serverContext(), nk, "cuvara"); err == nil {
				t.Fatal("corrupt storage silently became default")
			}
			_, err := catalogGetCore(serverContext(), noopLogger{}, nk, "{}", fixedNow)
			assertError(t, err, 13, econ.ReasonInternal)
		})
	}
}
