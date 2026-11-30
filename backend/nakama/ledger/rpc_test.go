package ledger

import (
	"context"
	"encoding/json"
	"errors"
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

func fixedNow() time.Time { return time.Unix(1_795_000_000, 0) }

func serverContext() context.Context {
	return context.WithValue(context.Background(), runtime.RUNTIME_CTX_ENV, map[string]string{gamectx.EnvGames: "cuvara,foo"})
}

func requestPayload(t *testing.T, game string) string {
	t.Helper()
	value, err := json.Marshal(econ.ApplyRequest{GameID: game, UserID: "u1", OperationID: "rpc.1",
		Reason: "test grant", Entries: []econ.Entry{{ResourceID: "gold", Delta: 10}}})
	if err != nil {
		t.Fatal(err)
	}
	return string(value)
}

func TestApplyRPCServerOnlyFirst(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		value     interface{}
	}{
		{"user", runtime.RUNTIME_CTX_USER_ID, "client"},
		{"session", runtime.RUNTIME_CTX_SESSION_ID, "session"},
		{"expiry", runtime.RUNTIME_CTX_USER_SESSION_EXP, int64(1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.WithValue(serverContext(), tc.key, tc.value)
			fake := nkfake.New()
			if _, err := applyCore(ctx, noopLogger{}, fake, "malformed", fixedNow); !errors.Is(err, econ.ErrServerOnly) || fake.Calls(nkfake.MethodStorageRead) != 0 {
				t.Fatalf("client reached parsing or storage: %v", err)
			}
			if _, err := ApplyRPC(ctx, noopLogger{}, nil, nil, "malformed"); !errors.Is(err, econ.ErrServerOnly) {
				t.Fatalf("exported RPC bypassed server guard: %v", err)
			}
		})
	}
}

func TestApplyRPCDefaultAndReplay(t *testing.T) {
	for _, game := range []string{"cuvara", "foo"} {
		t.Run(game, func(t *testing.T) {
			fake := nkfake.New()
			for i := 0; i < 2; i++ {
				out, err := applyCore(serverContext(), noopLogger{}, fake, requestPayload(t, game), fixedNow)
				var result econ.ApplyResponse
				if err != nil || json.Unmarshal([]byte(out), &result) != nil || result.Replayed != (i == 1) || result.Balances["gold"] != 10 || result.CatalogVersion != 0 {
					t.Fatalf("result=%s err=%v", out, err)
				}
			}
			if fake.Calls(nkfake.MethodMultiUpdate) != 1 {
				t.Fatal("RPC replay changed wallet twice")
			}
		})
	}
}

func TestApplyRPCInvalidPayload(t *testing.T) {
	for _, tc := range []struct{ name, payload, reason string }{
		{"malformed", "{", econ.ReasonInvalidPayload},
		{"null", "null", econ.ReasonInvalidPayload},
		{"array", "[]", econ.ReasonInvalidPayload},
		{"missing version", `{"user_id":"u1","operation_id":"op","reason":"r","entries":[{"resource_id":"gold","delta":1}]}`, econ.ReasonInvalidField},
		{"null version", `{"catalog_version":null}`, econ.ReasonInvalidField},
		{"empty entries", `{"user_id":"u1","operation_id":"op","reason":"r","catalog_version":0,"entries":[]}`, econ.ReasonInvalidField},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := nkfake.New()
			_, err := applyCore(serverContext(), noopLogger{}, fake, tc.payload, fixedNow)
			if econ.ReasonOf(err) != tc.reason || econ.CodeOf(err) != 3 || fake.Calls(nkfake.MethodStorageRead) != 0 {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestApplyRPCCurrentCatalog(t *testing.T) {
	previous := CatalogSource
	t.Cleanup(func() { CatalogSource = previous })
	CatalogSource = func(ctx context.Context, nk econ.NK, game string) (econ.CatalogDocument, error) {
		return econ.CatalogDocument{Version: 7, Catalog: econ.DefaultCatalog()}, nil
	}
	fake := nkfake.New()
	out, err := applyCore(serverContext(), noopLogger{}, fake, requestPayload(t, "cuvara"), fixedNow)
	var result econ.ApplyResponse
	if err != nil || json.Unmarshal([]byte(out), &result) != nil || result.CatalogVersion != 7 {
		t.Fatalf("%s %v", out, err)
	}
	object, _ := fake.Get(econ.CollectionReceipts, "rpc.1", "u1")
	var receipt econ.Receipt
	if json.Unmarshal([]byte(object.Value), &receipt) != nil || receipt.CatalogVersion != 0 || receipt.CatalogVersionApplied != 7 {
		t.Fatalf("requested/current versions not recorded: %+v", receipt)
	}
}

func TestApplyRPCGameAndCatalogFailures(t *testing.T) {
	for _, tc := range []struct {
		name, game, games string
		catalogError      bool
		code              int
	}{
		{"game denied", "bar", "cuvara,foo", false, 3},
		{"bad games configuration", "cuvara", "Bad", false, 13},
		{"catalog unavailable", "cuvara", "cuvara", true, 13},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := CatalogSource
			t.Cleanup(func() { CatalogSource = previous })
			if tc.catalogError {
				CatalogSource = func(context.Context, econ.NK, string) (econ.CatalogDocument, error) {
					return econ.CatalogDocument{}, errors.New("synthetic catalog failure")
				}
			}
			ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_ENV, map[string]string{gamectx.EnvGames: tc.games})
			fake := nkfake.New()
			_, err := applyCore(ctx, noopLogger{}, fake, requestPayload(t, tc.game), fixedNow)
			if econ.CodeOf(err) != tc.code || fake.Calls(nkfake.MethodMultiUpdate) != 0 {
				t.Fatalf("%v", err)
			}
		})
	}
}
