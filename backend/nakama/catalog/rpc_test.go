package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
	"github.com/duycuong/rpg-mmo/shared/ratelimit"
	"github.com/heroiclabs/nakama-common/runtime"
)

func resetCatalogLimiter(t *testing.T) {
	t.Helper()
	previous := catalogGetLimiter
	catalogGetLimiter = ratelimit.NewLimiter(econ.CatalogGetRatePerSec, econ.CatalogGetBurst, econ.RateLimitIdleTTL)
	t.Cleanup(func() { catalogGetLimiter = previous })
}

func TestPublishRejectsSessionsBeforeParsing(t *testing.T) {
	cases := []struct {
		name  string
		key   string
		value interface{}
	}{
		{"user", runtime.RUNTIME_CTX_USER_ID, "player"},
		{"session", runtime.RUNTIME_CTX_SESSION_ID, "session"},
		{"expiry", runtime.RUNTIME_CTX_USER_SESSION_EXP, int64(1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nk := nkfake.New()
			ctx := context.WithValue(serverContext(), tc.key, tc.value)
			_, err := catalogPublishCore(ctx, noopLogger{}, nk, "malformed", fixedNow)
			if !errors.Is(err, econ.ErrServerOnly) {
				t.Fatalf("expected server-only before parsing, got %v", err)
			}
			if nk.Calls(nkfake.MethodStorageRead) != 0 || nk.Calls(nkfake.MethodMultiUpdate) != 0 {
				t.Fatal("session touched storage")
			}
		})
	}
}

func TestPublishRPCRequestValidation(t *testing.T) {
	cases := []struct {
		name    string
		payload func(*testing.T) string
		reason  string
	}{
		{"malformed", func(*testing.T) string { return "{" }, econ.ReasonInvalidPayload},
		{"null", func(*testing.T) string { return "null" }, econ.ReasonInvalidPayload},
		{"array", func(*testing.T) string { return "[]" }, econ.ReasonInvalidPayload},
		{"empty", func(*testing.T) string { return "" }, econ.ReasonInvalidPayload},
		{"actor absent", func(t *testing.T) string { r := publishRequest(); r.Actor = ""; return mustJSON(t, r) }, econ.ReasonInvalidField},
		{"actor whitespace", func(t *testing.T) string { r := publishRequest(); r.Actor = " "; return mustJSON(t, r) }, econ.ReasonInvalidField},
		{"actor long", func(t *testing.T) string {
			r := publishRequest()
			r.Actor = strings.Repeat("a", 129)
			return mustJSON(t, r)
		}, econ.ReasonInvalidField},
		{"reason absent", func(t *testing.T) string { r := publishRequest(); r.Reason = ""; return mustJSON(t, r) }, econ.ReasonInvalidField},
		{"reason whitespace", func(t *testing.T) string { r := publishRequest(); r.Reason = " "; return mustJSON(t, r) }, econ.ReasonInvalidField},
		{"reason long", func(t *testing.T) string {
			r := publishRequest()
			r.Reason = strings.Repeat("a", 257)
			return mustJSON(t, r)
		}, econ.ReasonInvalidField},
		{"expected version missing", func(t *testing.T) string {
			return strings.Replace(mustJSON(t, publishRequest()), `"expected_version":0,`, "", 1)
		}, econ.ReasonInvalidField},
		{"visual key empty", func(t *testing.T) string {
			return strings.Replace(mustJSON(t, publishRequest()), `"visual_key":"drop/potion"`, `"visual_key":""`, 1)
		}, econ.ReasonInvalidVisualKey},
		{"visual key null", func(t *testing.T) string {
			return strings.Replace(mustJSON(t, publishRequest()), `"visual_key":"drop/potion"`, `"visual_key":null`, 1)
		}, econ.ReasonInvalidVisualKey},
		{"visual key object", func(t *testing.T) string {
			return strings.Replace(mustJSON(t, publishRequest()), `"visual_key":"drop/potion"`, `"visual_key":{}`, 1)
		}, econ.ReasonInvalidPayload},
		{"visual key numeric", func(t *testing.T) string {
			return strings.Replace(mustJSON(t, publishRequest()), `"visual_key":"drop/potion"`, `"visual_key":123`, 1)
		}, econ.ReasonInvalidPayload},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nk := nkfake.New()
			_, err := catalogPublishCore(serverContext(), noopLogger{}, nk, tc.payload(t), fixedNow)
			assertError(t, err, 3, tc.reason)
			if nk.Calls(nkfake.MethodMultiUpdate) != 0 {
				t.Fatal("invalid request wrote storage")
			}
		})
	}
}

func TestPublishRPCSuccess(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		t.Run(map[bool]string{false: "publish", true: "dry run"}[dryRun], func(t *testing.T) {
			nk, req := nkfake.New(), publishRequest()
			req.DryRun = dryRun
			data, err := catalogPublishCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
			if err != nil {
				t.Fatal(err)
			}
			var response econ.CatalogPublishResponse
			if err := json.Unmarshal([]byte(data), &response); err != nil {
				t.Fatal(err)
			}
			if !response.Success || response.Version != 1 || response.DryRun != dryRun {
				t.Fatal(data)
			}
			if dryRun && nk.Calls(nkfake.MethodMultiUpdate) != 0 || !dryRun && nk.Calls(nkfake.MethodMultiUpdate) != 1 {
				t.Fatal("unexpected write count")
			}
		})
	}
}

func TestGetDefault(t *testing.T) {
	for _, payload := range []string{"", "{}", "  "} {
		t.Run("payload="+payload, func(t *testing.T) {
			data, err := catalogGetCore(serverContext(), noopLogger{}, nkfake.New(), payload, fixedNow)
			if err != nil || data != `{"version":0,"published":false}` {
				t.Fatalf("%s %v", data, err)
			}
		})
	}
}

func TestGetCurrentHistoryAndHash(t *testing.T) {
	nk := nkfake.New()
	first := mustPublish(t, nk, "cuvara", publishRequest())
	req := publishRequest()
	req.ExpectedVersion = 1
	req.Catalog.Currencies[0].Name["en"] = "Updated gold"
	second := mustPublish(t, nk, "cuvara", req)
	cases := []struct {
		name        string
		request     econ.CatalogGetRequest
		version     int64
		hash        string
		notModified bool
	}{
		{"current", econ.CatalogGetRequest{}, 2, second.Hash, false},
		{"history", econ.CatalogGetRequest{Version: 1}, 1, first.Hash, false},
		{"matching hash", econ.CatalogGetRequest{IfHash: second.Hash}, 2, second.Hash, true},
		{"old hash", econ.CatalogGetRequest{IfHash: first.Hash}, 2, second.Hash, false},
		{"history ignores hash", econ.CatalogGetRequest{Version: 1, IfHash: first.Hash}, 1, first.Hash, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := catalogGetCore(serverContext(), noopLogger{}, nk, mustJSON(t, tc.request), fixedNow)
			if err != nil {
				t.Fatal(err)
			}
			var response econ.CatalogGetResponse
			if err := json.Unmarshal([]byte(data), &response); err != nil {
				t.Fatal(err)
			}
			if response.Version != tc.version || response.Hash != tc.hash || !response.Published || response.NotModified != tc.notModified {
				t.Fatalf("unexpected response: %s", data)
			}
			if tc.notModified {
				if response.Catalog != nil || response.PublishedAt != 0 {
					t.Fatal("not_modified must omit catalog and publication time")
				}
			} else if response.Catalog == nil || len(response.Catalog.LootTables) != 1 || response.PublishedAt != fixedNow().Unix() {
				t.Fatal("server response must include the full catalog")
			}
		})
	}
}

func TestGetRequestErrors(t *testing.T) {
	cases := []struct {
		payload string
		code    int
		reason  string
	}{
		{"{", 3, econ.ReasonInvalidPayload},
		{"null", 3, econ.ReasonInvalidPayload},
		{"[]", 3, econ.ReasonInvalidPayload},
		{`{"version":-1}`, 3, econ.ReasonInvalidField},
		{`{"version":1}`, 5, econ.ReasonUnknownVersion},
	}
	for _, tc := range cases {
		t.Run(tc.payload, func(t *testing.T) {
			_, err := catalogGetCore(serverContext(), noopLogger{}, nkfake.New(), tc.payload, fixedNow)
			assertError(t, err, tc.code, tc.reason)
		})
	}
}

func TestGetClientOmitsLootTables(t *testing.T) {
	resetCatalogLimiter(t)
	nk := nkfake.New()
	published := mustPublish(t, nk, "cuvara", publishRequest())
	ctx := context.WithValue(serverContext(), runtime.RUNTIME_CTX_USER_ID, "loot-client")
	for _, version := range []int64{0, 1} {
		data, err := catalogGetCore(ctx, noopLogger{}, nk, mustJSON(t, econ.CatalogGetRequest{Version: version}), fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		var raw map[string]json.RawMessage
		var catalog map[string]json.RawMessage
		if err := json.Unmarshal([]byte(data), &raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw["catalog"], &catalog); err != nil {
			t.Fatal(err)
		}
		if _, exists := catalog["loot_tables"]; exists {
			t.Fatalf("server loot disclosed: %s", data)
		}
		var hash string
		if err := json.Unmarshal(raw["hash"], &hash); err != nil || hash != published.Hash {
			t.Fatal("redaction changed version hash")
		}
	}
	document, err := Load(serverContext(), nk, "cuvara")
	if err != nil || len(document.Catalog.LootTables) != 1 {
		t.Fatal("client redaction mutated stored data")
	}
}

func TestGetRateLimitBeforeParsingAndRefill(t *testing.T) {
	resetCatalogLimiter(t)
	nk := nkfake.New()
	ctx := context.WithValue(serverContext(), runtime.RUNTIME_CTX_USER_ID, "limited-client")
	for i := 0; i < econ.CatalogGetBurst; i++ {
		if _, err := catalogGetCore(ctx, noopLogger{}, nk, "{}", fixedNow); err != nil {
			t.Fatalf("burst %d: %v", i, err)
		}
	}
	_, err := catalogGetCore(ctx, noopLogger{}, nk, "malformed", fixedNow)
	assertError(t, err, 8, econ.ReasonRateLimited)
	if nk.Calls(nkfake.MethodStorageRead) != econ.CatalogGetBurst {
		t.Fatal("limited client read storage")
	}
	refill := func() time.Time { return fixedNow().Add(time.Second) }
	if _, err := catalogGetCore(ctx, noopLogger{}, nk, "{}", refill); err != nil {
		t.Fatal("bucket did not refill", err)
	}
	other := context.WithValue(serverContext(), runtime.RUNTIME_CTX_USER_ID, "other-limited-client")
	if _, err := catalogGetCore(other, noopLogger{}, nk, "{}", fixedNow); err != nil {
		t.Fatal("buckets are not per user", err)
	}
}

func TestGetServerHasNoRateLimit(t *testing.T) {
	for i := 0; i < econ.CatalogGetBurst+1; i++ {
		if _, err := catalogGetCore(serverContext(), noopLogger{}, nkfake.New(), "{}", fixedNow); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCatalogRPCGameResolution(t *testing.T) {
	resetCatalogLimiter(t)
	cases := []struct {
		name string
		ctx  context.Context
		game string
		code int
	}{
		{"server disallowed", serverContext(), "unconfigured", 3},
		{"server config failure", context.WithValue(serverContext(), runtime.RUNTIME_CTX_ENV, map[string]string{gamectx.EnvGames: "INVALID!"}), "", 13},
		{"session game mismatch", context.WithValue(serverContext(), runtime.RUNTIME_CTX_USER_ID, "mismatch-client"), "other", 7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			nk := nkfake.New()
			_, err := catalogGetCore(tc.ctx, noopLogger{}, nk, mustJSON(t, econ.CatalogGetRequest{GameID: tc.game}), fixedNow)
			if err == nil || econ.CodeOf(err) != tc.code {
				t.Fatalf("get: %v", err)
			}
			if econ.SessionUserID(tc.ctx) == "" {
				req := publishRequest()
				req.GameID = tc.game
				_, err = catalogPublishCore(tc.ctx, noopLogger{}, nk, mustJSON(t, req), fixedNow)
				if err == nil || econ.CodeOf(err) != tc.code {
					t.Fatalf("publish: %v", err)
				}
			}
			if nk.Calls(nkfake.MethodStorageRead) != 0 {
				t.Fatal("invalid game touched storage")
			}
		})
	}
}

func TestGetUsesSessionGame(t *testing.T) {
	resetCatalogLimiter(t)
	nk := nkfake.New()
	req := publishRequest()
	req.GameID = "other"
	data, err := catalogPublishCore(serverContext(), noopLogger{}, nk, mustJSON(t, req), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	var published econ.CatalogPublishResponse
	if err := json.Unmarshal([]byte(data), &published); err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(serverContext(), runtime.RUNTIME_CTX_USER_ID, "other-game-client")
	ctx = context.WithValue(ctx, runtime.RUNTIME_CTX_VARS, map[string]string{gamectx.VarGame: "other"})
	data, err = catalogGetCore(ctx, noopLogger{}, nk, "{}", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	var response econ.CatalogGetResponse
	if err := json.Unmarshal([]byte(data), &response); err != nil {
		t.Fatal(err)
	}
	if response.Version != 1 || response.Hash != published.Hash {
		t.Fatalf("session game ignored: %s", data)
	}
}
