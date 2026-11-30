package economy

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/catalog"
	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
	"github.com/heroiclabs/nakama-common/runtime"
)

func rewardCatalogFixture() econ.Catalog {
	current := econ.DefaultCatalog()
	current.Currencies = append(current.Currencies,
		econ.Currency{ID: "gem", Name: econ.LocalizedText{"en": "Gem"}, Holder: econ.HolderAccount, Kind: econ.KindPremium},
		econ.Currency{ID: "experience", Name: econ.LocalizedText{"en": "Experience"}, Holder: econ.HolderCharacter, Kind: econ.KindProgression},
	)
	current.Items = []econ.Item{{ID: "wolf_pelt", Name: econ.LocalizedText{"en": "Wolf pelt"}, StackMax: 1}}
	current.RewardTables = []econ.RewardTable{
		{ID: "default", MobTypes: []string{"*"}, Entries: []econ.Entry{{ResourceID: "gold", Delta: 10}}},
		{ID: "wolf", MobTypes: []string{"wolf"}, Entries: []econ.Entry{
			{ResourceID: "gold", Delta: 25}, {ResourceID: "gem", Delta: 3},
			{ResourceID: "experience", Delta: 7}, {ResourceID: "wolf_pelt", Delta: 1},
		}},
		{ID: "character_only", MobTypes: []string{"bat"}, Entries: []econ.Entry{
			{ResourceID: "experience", Delta: 7}, {ResourceID: "wolf_pelt", Delta: 1},
		}},
	}
	return current
}

func publishRewardCatalog(t *testing.T, ctx context.Context, nk *nkfake.Fake, game string, current econ.Catalog) {
	t.Helper()
	if _, err := catalog.Publish(ctx, nk, game, econ.CatalogPublishRequest{
		Actor: "test", Reason: "synthetic reward fixture", Catalog: current,
	}, fixedNow); err != nil {
		t.Fatal(err)
	}
}

func callRewardV2(t *testing.T, ctx context.Context, nk econ.NK, payload string) RewardKillsResponse {
	t.Helper()
	out, err := rewardKillsCore(ctx, noopLogger{}, nk, payload, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	var result RewardKillsResponse
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestRewardKillsV2ResolutionAndReplay(t *testing.T) {
	for _, tc := range []struct {
		name      string
		published bool
		noDefault bool
		kills     string
		byType    map[string]int64
		granted   map[string]int64
		total     int64
	}{
		{"mob table", true, false, `"kills_by_type":{"wolf":2}`, map[string]int64{"wolf": 2}, map[string]int64{"gold": 50, "gem": 6}, 2},
		{"unknown uses wildcard", true, false, `"kills_by_type":{"unknown":2}`, map[string]int64{"unknown": 2}, map[string]int64{"gold": 20}, 2},
		{"unknown uses built-in", true, true, `"kills_by_type":{"unknown":2}`, map[string]int64{"unknown": 2}, map[string]int64{"gold": 20}, 2},
		{"v1 uses wildcard", true, false, `"kills":2`, map[string]int64{"*": 2}, map[string]int64{"gold": 20}, 2},
		{"unpublished v1 is ten gold", false, false, `"kills":1`, map[string]int64{"*": 1}, map[string]int64{"gold": 10}, 1},
		{"unpublished v2 is ten gold", false, false, `"kills_by_type":{"wolf":1}`, map[string]int64{"wolf": 1}, map[string]int64{"gold": 10}, 1},
		{"multiple mob types", true, false, `"kills_by_type":{"wolf":2,"unknown":1}`, map[string]int64{"wolf": 2, "unknown": 1}, map[string]int64{"gold": 60, "gem": 6}, 3},
		{"character resources ignored", true, false, `"kills_by_type":{"bat":2}`, map[string]int64{"bat": 2}, map[string]int64{}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, nk := serverCtx(), nkfake.New()
			version := int64(0)
			if tc.published {
				current := rewardCatalogFixture()
				if tc.noDefault {
					current.RewardTables = current.RewardTables[1:]
				}
				publishRewardCatalog(t, ctx, nk, "cuvara", current)
				version = 1
			}
			payload := `{"user_id":"u1","batch_id":"batch", "catalog_version":42,` + tc.kills + `}`
			first := callRewardV2(t, ctx, nk, payload)
			if !first.Success || first.Replayed || first.Status != StatusGranted || first.Score != tc.total || first.Gold != tc.granted["gold"] || first.CatalogVersion != version ||
				!reflect.DeepEqual(first.Granted, tc.granted) || !reflect.DeepEqual(first.Capped, []string{}) {
				t.Fatalf("grant = %+v, want granted=%v score=%d version=%d", first, tc.granted, tc.total, version)
			}
			if !reflect.DeepEqual(nk.Wallet("u1"), tc.granted) {
				t.Fatalf("wallet = %v, want %v", nk.Wallet("u1"), tc.granted)
			}
			object, exists := nk.Get(ReceiptCollection, "batch", "u1")
			var receipt rewardReceipt
			if !exists || json.Unmarshal([]byte(object.Value), &receipt) != nil || receipt.CatalogVersion != 42 || receipt.CatalogVersionApplied != version ||
				!reflect.DeepEqual(receipt.KillsByType, tc.byType) || !reflect.DeepEqual(receipt.Granted, tc.granted) {
				t.Fatalf("receipt = %+v, exists=%v", receipt, exists)
			}
			reads, updates := nk.Calls(nkfake.MethodStorageRead), nk.Calls(nkfake.MethodMultiUpdate)
			second := callRewardV2(t, ctx, nk, payload)
			if !second.Replayed || !reflect.DeepEqual(second.Granted, first.Granted) || second.CatalogVersion != first.CatalogVersion || second.Score != tc.total ||
				nk.Calls(nkfake.MethodMultiUpdate) != updates || nk.Calls(nkfake.MethodStorageRead) != reads+1 || nk.Calls(nkfake.MethodLeaderboardRecordWrite) != 1 {
				t.Fatalf("replay = %+v, calls: multi=%d storage=%d leaderboard=%d", second,
					nk.Calls(nkfake.MethodMultiUpdate), nk.Calls(nkfake.MethodStorageRead), nk.Calls(nkfake.MethodLeaderboardRecordWrite))
			}
			wantLedger := 0
			if len(tc.granted) > 0 {
				wantLedger = 1
			}
			if len(nk.Ledger("u1")) != wantLedger {
				t.Fatalf("ledger entries=%d, want %d", len(nk.Ledger("u1")), wantLedger)
			}
		})
	}
}

func TestRewardKillsV2RejectsInvalidCountsBeforeAccess(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		code         int
		prefix       string
	}{
		{"both", `"kills":1,"kills_by_type":{"wolf":1}`, 3, "ambiguous_kills"},
		{"both even zero and null", `"kills":0,"kills_by_type":null`, 3, "ambiguous_kills"},
		{"neither", `"map_id":"map_01"`, 11, "kills must be in 1..1000"},
		{"empty", `"kills_by_type":{}`, 11, "kills must be in 1..1000"},
		{"null", `"kills_by_type":null`, 11, "kills must be in 1..1000"},
		{"zero", `"kills_by_type":{"wolf":0}`, 11, "kills must be in 1..1000"},
		{"negative", `"kills_by_type":{"wolf":-1}`, 11, "kills must be in 1..1000"},
		{"total too high", `"kills_by_type":{"wolf":600,"bat":401}`, 11, "kills must be in 1..1000"},
		{"overflow", `"kills_by_type":{"wolf":9223372036854775807,"bat":1}`, 11, "kills must be in 1..1000"},
		{"noninteger", `"kills_by_type":{"wolf":1.5}`, 3, "invalid payload"},
		{"wrong shape", `"kills_by_type":[1]`, 3, "invalid payload"},
		{"negative version", `"kills":1,"catalog_version":-1`, 3, "invalid_field: catalog_version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nk := nkfake.New()
			_, err := rewardKillsCore(serverCtx(), noopLogger{}, nk, `{"user_id":"u1","batch_id":"batch",`+tc.fields+`}`, fixedNow)
			if err == nil || codeOf(err) != tc.code || !strings.HasPrefix(err.Error(), tc.prefix) {
				t.Fatalf("error = %v, want code %d prefix %q", err, tc.code, tc.prefix)
			}
			if nk.Calls(nkfake.MethodStorageRead)+nk.Calls(nkfake.MethodMultiUpdate)+nk.Calls(nkfake.MethodWalletUpdate)+nk.Calls(nkfake.MethodLeaderboardRecordWrite) != 0 {
				t.Fatal("invalid payload touched economy")
			}
		})
	}
}

func TestRewardKillsV2Caps(t *testing.T) {
	for _, tc := range []struct {
		name    string
		balance int64
		grant   int64
		capped  []string
	}{
		{"clamp", 95, 5, []string{"gold"}},
		{"already at cap", 100, 0, []string{"gold"}},
		{"above lowered cap", 120, 0, []string{"gold"}},
		{"exactly reaches cap", 90, 10, []string{}},
		{"below cap", 0, 10, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, nk := gameContext("cuvara,foo"), nkfake.New()
			current := econ.DefaultCatalog()
			current.Currencies[0].Cap = 100
			publishRewardCatalog(t, ctx, nk, "foo", current)
			nk.SetWallet("u1", map[string]int64{"gold": 500, "foo.gold": tc.balance})
			payload := `{"game_id":"foo","user_id":"u1","batch_id":"cap","kills_by_type":{"wolf":1}}`
			first := callRewardV2(t, ctx, nk, payload)
			second := callRewardV2(t, ctx, nk, payload)
			if first.Gold != tc.grant || first.Balance != tc.balance+tc.grant || !reflect.DeepEqual(first.Capped, tc.capped) || !reflect.DeepEqual(first.Granted, map[string]int64{"gold": tc.grant}) ||
				!second.Replayed || !reflect.DeepEqual(first.Capped, second.Capped) || !reflect.DeepEqual(first.Granted, second.Granted) {
				t.Fatalf("first=%+v second=%+v", first, second)
			}
			wallet := nk.Wallet("u1")
			if wallet["foo.gold"] != tc.balance+tc.grant || wallet["gold"] != 500 {
				t.Fatalf("wallet=%v", wallet)
			}
			object, exists := nk.Get("foo.economy_state", econ.StateKey, "u1")
			var state econ.EconomyState
			if !exists || json.Unmarshal([]byte(object.Value), &state) != nil || state.Applies != 1 || state.LastOperationID != "cap" ||
				object.PermissionRead != 0 || object.PermissionWrite != 0 {
				t.Fatalf("state=%+v object=%+v", state, object)
			}
		})
	}
}

func TestRewardKillsV2CapConflictRecomputesFromCurrentBalance(t *testing.T) {
	ctx, nk := serverCtx(), nkfake.New()
	current := econ.DefaultCatalog()
	current.Currencies[0].Cap = 100
	publishRewardCatalog(t, ctx, nk, "cuvara", current)
	nk.SetWallet("u1", map[string]int64{"gold": 95})
	var competing RewardKillsResponse
	nk.OnCall = func(method string) {
		if method != nkfake.MethodMultiUpdate {
			return
		}
		nk.OnCall = nil
		competing = callRewardV2(t, ctx, nk, `{"user_id":"u1","batch_id":"other","kills":1}`)
	}
	result := callRewardV2(t, ctx, nk, `{"user_id":"u1","batch_id":"original","kills":1}`)
	if competing.Gold != 5 || result.Gold != 0 || nk.Wallet("u1")["gold"] != 100 || len(nk.Ledger("u1")) != 1 || len(nk.Objects(ReceiptCollection)) != 2 {
		t.Fatalf("competing=%+v original=%+v wallet=%v ledger=%d", competing, result, nk.Wallet("u1"), len(nk.Ledger("u1")))
	}
	if nk.Calls(nkfake.MethodMultiUpdate) != 4 { // publish, competitor, losing attempt, retry
		t.Fatalf("MultiUpdate calls=%d", nk.Calls(nkfake.MethodMultiUpdate))
	}
}

func TestRewardKillsV2CapFailureRollsBack(t *testing.T) {
	for _, tc := range []struct {
		name   string
		method string
		err    error
		times  int
	}{
		{"wallet read failure", nkfake.MethodAccountGetId, errors.New("unavailable"), 1},
		{"transaction failure", nkfake.MethodMultiUpdate, errors.New("unavailable"), 1},
		{"conflicts exhausted", nkfake.MethodMultiUpdate, runtime.ErrStorageRejectedVersion, econ.MaxApplyAttempts},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, nk := serverCtx(), nkfake.New()
			current := econ.DefaultCatalog()
			current.Currencies[0].Cap = 100
			publishRewardCatalog(t, ctx, nk, "cuvara", current)
			nk.SetWallet("u1", map[string]int64{"gold": 95})
			nk.FailOn(tc.method, tc.err, tc.times)
			_, err := rewardKillsCore(ctx, noopLogger{}, nk, `{"user_id":"u1","batch_id":"cap","kills":1}`, fixedNow)
			if codeOf(err) != 13 || nk.Wallet("u1")["gold"] != 95 || len(nk.Objects(ReceiptCollection)) != 0 || len(nk.Objects(econ.CollectionState)) != 0 || len(nk.Ledger("u1")) != 0 {
				t.Fatalf("error=%v wallet=%v receipts=%v state=%v", err, nk.Wallet("u1"), nk.Objects(ReceiptCollection), nk.Objects(econ.CollectionState))
			}
		})
	}
}

func TestRewardKillsV2TwoGamesUseTheirOwnCatalogs(t *testing.T) {
	ctx, nk := gameContext("cuvara,foo"), nkfake.New()
	for _, tc := range []struct {
		game string
		gold int64
	}{
		{"cuvara", 10}, {"foo", 25},
	} {
		current := econ.DefaultCatalog()
		current.RewardTables[0].Entries[0].Delta = tc.gold
		publishRewardCatalog(t, ctx, nk, tc.game, current)
	}
	for _, game := range []string{"cuvara", "foo"} {
		t.Run(game, func(t *testing.T) {
			payload := gamePayload(t, `{"user_id":"u1","batch_id":"same","kills_by_type":{"wolf":2}}`, game)
			first := callRewardV2(t, ctx, nk, payload)
			want := int64(20)
			if game == "foo" {
				want = 50
			}
			if first.Gold != want || first.Replayed || first.CatalogVersion != 1 {
				t.Fatalf("result=%+v want gold=%d", first, want)
			}
			if !callRewardV2(t, ctx, nk, payload).Replayed {
				t.Fatal("missing game-scoped replay")
			}
			if _, exists := nk.Get(gamectx.Scoped(game, ReceiptCollection), "same", "u1"); !exists {
				t.Fatal("missing game-scoped receipt")
			}
			board, exists := nk.Leaderboard(gamectx.Scoped(game, LeaderboardKillsAllTime), "u1")
			if !exists || board.Score != 2 {
				t.Fatalf("board=%+v exists=%v", board, exists)
			}
		})
	}
	if !reflect.DeepEqual(nk.Wallet("u1"), map[string]int64{"gold": 20, "foo.gold": 50}) || len(nk.Ledger("u1")) != 2 {
		t.Fatalf("wallet=%v ledger=%v", nk.Wallet("u1"), nk.Ledger("u1"))
	}
}

func TestRewardKillsV2PartialThenReplay(t *testing.T) {
	ctx, nk := serverCtx(), nkfake.New()
	publishRewardCatalog(t, ctx, nk, "cuvara", rewardCatalogFixture())
	nk.FailOn(nkfake.MethodLeaderboardRecordWrite, errors.New("unavailable"), 1)
	payload := `{"user_id":"u1","batch_id":"partial","kills_by_type":{"wolf":2}}`
	first := callRewardV2(t, ctx, nk, payload)
	if first.Status != StatusPartial || first.Gold != 50 || first.Granted["gem"] != 6 || first.LeaderboardError == "" {
		t.Fatalf("partial=%+v", first)
	}
	updates := nk.Calls(nkfake.MethodMultiUpdate)
	second := callRewardV2(t, ctx, nk, payload)
	if second.Status != StatusGranted || !second.Replayed || second.Score != 2 || !reflect.DeepEqual(second.Granted, first.Granted) || nk.Calls(nkfake.MethodMultiUpdate) != updates || len(nk.Ledger("u1")) != 1 {
		t.Fatalf("replay=%+v ledger=%v", second, nk.Ledger("u1"))
	}
}

func TestRewardKillsV2ReplaysPreCatalogReceipt(t *testing.T) {
	nk := nkfake.New()
	nk.Put(ReceiptCollection, "old", "u1", `{"batch_id":"old","user_id":"u1","kills":2,"gold":20,"leaderboard_done":true,"score":2,"rank":1}`)
	result := callRewardV2(t, serverCtx(), nk, `{"user_id":"u1","batch_id":"old","kills_by_type":{"wolf":2}}`)
	if !result.Replayed || result.Gold != 20 || result.Granted["gold"] != 20 || result.CatalogVersion != 0 || result.Score != 2 || nk.Calls(nkfake.MethodMultiUpdate) != 0 {
		t.Fatalf("replay=%+v", result)
	}
}

func TestRewardKillLegacyUsesWildcard(t *testing.T) {
	for _, tc := range []struct {
		name string
		cap  int64
		gold int64
	}{
		{"catalog wildcard", 0, 25}, {"catalog cap", 12, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, nk := serverCtx(), nkfake.New()
			current := econ.DefaultCatalog()
			current.Currencies[0].Cap = tc.cap
			current.RewardTables[0].Entries[0].Delta = 25
			publishRewardCatalog(t, ctx, nk, "cuvara", current)
			out, err := rewardKillCore(ctx, noopLogger{}, nk, `{"user_id":"u1","victim_id":"mob"}`)
			var result RewardKillResponse
			if err != nil || json.Unmarshal([]byte(out), &result) != nil || !result.Success || result.Gold != tc.gold || nk.Wallet("u1")["gold"] != tc.gold {
				t.Fatalf("result=%s err=%v wallet=%v", out, err, nk.Wallet("u1"))
			}
		})
	}
}

func TestRewardKillsV2CappedCurrenciesAreSortedAndAtomic(t *testing.T) {
	ctx, nk := serverCtx(), nkfake.New()
	current := rewardCatalogFixture()
	current.Currencies[0].Cap = 100
	current.Currencies[1].Cap = 10
	publishRewardCatalog(t, ctx, nk, "cuvara", current)
	nk.SetWallet("u1", map[string]int64{"gold": 95, "gem": 9})
	result := callRewardV2(t, ctx, nk, `{"user_id":"u1","batch_id":"multiple_caps","kills_by_type":{"wolf":2}}`)
	if !reflect.DeepEqual(result.Granted, map[string]int64{"gold": 5, "gem": 1}) || !reflect.DeepEqual(result.Capped, []string{"gem", "gold"}) ||
		!reflect.DeepEqual(nk.Wallet("u1"), map[string]int64{"gold": 100, "gem": 10}) {
		t.Fatalf("result=%+v wallet=%v", result, nk.Wallet("u1"))
	}
	rows := nk.Ledger("u1")
	if len(rows) != 1 || !reflect.DeepEqual(rows[0].Changeset, map[string]int64{"gold": 5, "gem": 1}) {
		t.Fatalf("ledger=%+v", rows)
	}
}

func TestRewardKillsV2RejectsClientBeforeParsingOrAccess(t *testing.T) {
	for _, payload := range []string{`{`, `{"user_id":"u1","batch_id":"batch","kills_by_type":{"wolf":1}}`} {
		t.Run(payload, func(t *testing.T) {
			nk := nkfake.New()
			_, err := rewardKillsCore(clientCtx(), noopLogger{}, nk, payload, fixedNow)
			if !errors.Is(err, econ.ErrServerOnly) || nk.Calls(nkfake.MethodStorageRead) != 0 || nk.Calls(nkfake.MethodMultiUpdate) != 0 {
				t.Fatalf("error=%v reads=%d updates=%d", err, nk.Calls(nkfake.MethodStorageRead), nk.Calls(nkfake.MethodMultiUpdate))
			}
		})
	}
}
