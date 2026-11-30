package nkfake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

var ctx = context.Background()

func fixed() *Fake {
	f := New()
	f.Now = func() time.Time { return time.Unix(1_800_000_000, 0) }
	return f
}

func TestStorageWrite_VersionSemantics(t *testing.T) {
	cases := []struct {
		name    string
		seed    bool
		version func(seeded string) string
		wantErr bool
	}{
		{"unconditional on absent", false, func(string) string { return "" }, false},
		{"unconditional on existing", true, func(string) string { return "" }, false},
		{"create-only on absent", false, func(string) string { return "*" }, false},
		{"create-only on existing", true, func(string) string { return "*" }, true},
		{"matching version", true, func(v string) string { return v }, false},
		{"stale version", true, func(string) string { return "stale" }, true},
		{"version on absent", false, func(string) string { return "abc" }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := fixed()
			seeded := ""
			if c.seed {
				seeded = f.Put("col", "k", "u1", `{"a":1}`)
			}
			_, err := f.StorageWrite(ctx, []*runtime.StorageWrite{{
				Collection: "col", Key: "k", UserID: "u1", Value: `{"a":2}`, Version: c.version(seeded),
			}})
			if c.wantErr {
				if !errors.Is(err, runtime.ErrStorageRejectedVersion) {
					t.Fatalf("err = %v, want ErrStorageRejectedVersion", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			o, ok := f.Get("col", "k", "u1")
			if !ok || o.Value != `{"a":2}` {
				t.Fatalf("object = %+v, %v", o, ok)
			}
		})
	}
}

func TestStorageWrite_BatchIsAllOrNothing(t *testing.T) {
	f := fixed()
	f.Put("col", "exists", "u1", `{}`)
	_, err := f.StorageWrite(ctx, []*runtime.StorageWrite{
		{Collection: "col", Key: "new", UserID: "u1", Value: `{}`, Version: "*"},
		{Collection: "col", Key: "exists", UserID: "u1", Value: `{}`, Version: "*"},
	})
	if !errors.Is(err, runtime.ErrStorageRejectedVersion) {
		t.Fatalf("err = %v", err)
	}
	if _, ok := f.Get("col", "new", "u1"); ok {
		t.Fatal("first write of a refused batch was applied")
	}
}

func TestVersion_IsHashOfValue(t *testing.T) {
	f := fixed()
	v1 := f.Put("col", "a", "", `{"x":1}`)
	v2 := f.Put("col", "b", "", `{"x":1}`)
	v3 := f.Put("col", "a", "", `{"x":2}`)
	if v1 != v2 || v1 == v3 {
		t.Fatalf("versions %q %q %q: want equal for equal values, different otherwise", v1, v2, v3)
	}
}

func TestSystemOwner_EmptyAndNilUUIDAreTheSame(t *testing.T) {
	f := fixed()
	f.Put("sys", "k", "", `{"v":1}`)
	objs, err := f.StorageRead(ctx, []*runtime.StorageRead{{Collection: "sys", Key: "k", UserID: SystemUserID}})
	if err != nil || len(objs) != 1 || objs[0].GetUserId() != SystemUserID {
		t.Fatalf("read by nil uuid = %v, %v", objs, err)
	}
	if objs, _ := f.StorageRead(ctx, []*runtime.StorageRead{{Collection: "sys", Key: "k", UserID: "u1"}}); len(objs) != 0 {
		t.Fatal("a user read must not see the system object")
	}
}

func TestMultiUpdate_AllOrNothing(t *testing.T) {
	cases := []struct {
		name    string
		writes  []*runtime.StorageWrite
		wallets []*runtime.WalletUpdate
		wantErr func(error) bool
	}{
		{
			name: "create-only on existing object rolls back the wallet",
			writes: []*runtime.StorageWrite{
				{Collection: "receipts", Key: "op-1", UserID: "u1", Value: `{}`, Version: "*"},
			},
			wallets: []*runtime.WalletUpdate{{UserID: "u1", Changeset: map[string]int64{"gold": 10}}},
			wantErr: func(err error) bool { return errors.Is(err, runtime.ErrStorageRejectedVersion) },
		},
		{
			name: "negative balance rolls back the storage write",
			writes: []*runtime.StorageWrite{
				{Collection: "receipts", Key: "op-2", UserID: "u1", Value: `{}`, Version: "*"},
			},
			wallets: []*runtime.WalletUpdate{{UserID: "u1", Changeset: map[string]int64{"gold": -101}}},
			wantErr: func(err error) bool {
				var neg *runtime.WalletNegativeError
				return errors.As(err, &neg) && neg.Path == "gold"
			},
		},
		{
			name: "second wallet update of the same user sees the first",
			wallets: []*runtime.WalletUpdate{
				{UserID: "u1", Changeset: map[string]int64{"gold": -60}},
				{UserID: "u1", Changeset: map[string]int64{"gold": -60}},
			},
			wantErr: func(err error) bool {
				var neg *runtime.WalletNegativeError
				return errors.As(err, &neg)
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := fixed()
			f.SetWallet("u1", map[string]int64{"gold": 100})
			f.Put("receipts", "op-1", "u1", `{"old":true}`)
			_, _, err := f.MultiUpdate(ctx, nil, c.writes, nil, c.wallets, true)
			if !c.wantErr(err) {
				t.Fatalf("err = %v", err)
			}
			if got := f.Wallet("u1")["gold"]; got != 100 {
				t.Fatalf("gold = %d, want 100 (unchanged)", got)
			}
			if len(f.Ledger("u1")) != 0 {
				t.Fatal("a failed MultiUpdate wrote a ledger item")
			}
			if o, _ := f.Get("receipts", "op-1", "u1"); o.Value != `{"old":true}` {
				t.Fatalf("existing receipt changed: %q", o.Value)
			}
			if _, ok := f.Get("receipts", "op-2", "u1"); ok {
				t.Fatal("receipt of a failed MultiUpdate was written")
			}
		})
	}
}

func TestMultiUpdate_CommitsEverything(t *testing.T) {
	f := fixed()
	f.SetWallet("u1", map[string]int64{"gold": 5})
	meta := map[string]interface{}{econ.MetaOperationID: "op-1", econ.MetaReason: "test"}
	acks, results, err := f.MultiUpdate(ctx, nil,
		[]*runtime.StorageWrite{{Collection: "receipts", Key: "op-1", UserID: "u1", Value: `{"r":1}`, Version: "*"}},
		nil,
		[]*runtime.WalletUpdate{{UserID: "u1", Changeset: map[string]int64{"gold": 10, "gem": 3}, Metadata: meta}},
		true)
	if err != nil {
		t.Fatal(err)
	}
	if len(acks) != 1 || acks[0].GetVersion() == "" {
		t.Fatalf("acks = %v", acks)
	}
	if len(results) != 1 || results[0].Updated["gold"] != 15 || results[0].Previous["gold"] != 5 || results[0].Updated["gem"] != 3 {
		t.Fatalf("results = %+v", results[0])
	}
	ledger := f.Ledger("u1")
	if len(ledger) != 1 || ledger[0].Changeset["gold"] != 10 || ledger[0].Metadata[econ.MetaOperationID] != "op-1" {
		t.Fatalf("ledger = %+v", ledger)
	}
	if f.Calls(MethodMultiUpdate) != 1 {
		t.Fatalf("MultiUpdate calls = %d", f.Calls(MethodMultiUpdate))
	}
}

func TestMultiUpdate_NoLedgerWhenDisabled(t *testing.T) {
	f := fixed()
	if _, _, err := f.MultiUpdate(ctx, nil, nil, nil,
		[]*runtime.WalletUpdate{{UserID: "u1", Changeset: map[string]int64{"gold": 1}}}, false); err != nil {
		t.Fatal(err)
	}
	if len(f.Ledger("u1")) != 0 || f.Wallet("u1")["gold"] != 1 {
		t.Fatal("updateLedger=false must update the wallet without a ledger item")
	}
}

func TestMultiUpdate_VersionCheckedDelete(t *testing.T) {
	f := fixed()
	v := f.Put("col", "k", "u1", `{}`)
	if _, _, err := f.MultiUpdate(ctx, nil, nil,
		[]*runtime.StorageDelete{{Collection: "col", Key: "k", UserID: "u1", Version: "stale"}}, nil, false); !errors.Is(err, runtime.ErrStorageRejectedVersion) {
		t.Fatalf("stale delete err = %v", err)
	}
	if _, _, err := f.MultiUpdate(ctx, nil, nil,
		[]*runtime.StorageDelete{{Collection: "col", Key: "k", UserID: "u1", Version: v}}, nil, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Get("col", "k", "u1"); ok {
		t.Fatal("object not deleted")
	}
}

func TestWalletUpdate_RefusesNegative(t *testing.T) {
	f := fixed()
	f.SetWallet("u1", map[string]int64{"gold": 3})
	_, _, err := f.WalletUpdate(ctx, "u1", map[string]int64{"gold": -4}, nil, true)
	var neg *runtime.WalletNegativeError
	if !errors.As(err, &neg) || f.Wallet("u1")["gold"] != 3 {
		t.Fatalf("err = %v, gold = %d", err, f.Wallet("u1")["gold"])
	}
	updated, previous, err := f.WalletUpdate(ctx, "u1", map[string]int64{"gold": -3}, nil, true)
	if err != nil || updated["gold"] != 0 || previous["gold"] != 3 {
		t.Fatalf("updated %v previous %v err %v", updated, previous, err)
	}
}

func TestAccountGetId_WalletJSON(t *testing.T) {
	f := fixed()
	f.SetWallet("u1", map[string]int64{"gold": 7, "foo.gold": 2})
	acc, err := f.AccountGetId(ctx, "u1")
	if err != nil {
		t.Fatal(err)
	}
	var w map[string]int64
	if err := json.Unmarshal([]byte(acc.GetWallet()), &w); err != nil || w["gold"] != 7 || w["foo.gold"] != 2 {
		t.Fatalf("wallet %q: %v", acc.GetWallet(), err)
	}
	if acc, _ := f.AccountGetId(ctx, "nobody"); acc.GetWallet() != "{}" {
		t.Fatalf("unknown user wallet = %q, want {}", acc.GetWallet())
	}
}

func TestStorageList_PagesAndOwners(t *testing.T) {
	f := fixed()
	for i := 0; i < 5; i++ {
		f.Put("purchases", fmt.Sprintf("k%d", i), "", `{}`)
	}
	f.Put("purchases", "k9", "u1", `{}`)
	f.Put("other", "k0", "", `{}`)

	var keys []string
	cursor := ""
	pages := 0
	for {
		objs, next, err := f.StorageList(ctx, "", "", "purchases", 2, cursor)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, o := range objs {
			keys = append(keys, o.GetKey())
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if fmt.Sprint(keys) != "[k0 k1 k2 k3 k4 k9]" || pages != 3 {
		t.Fatalf("keys %v over %d pages", keys, pages)
	}

	sys, _, _ := f.StorageList(ctx, "", SystemUserID, "purchases", 100, "")
	if len(sys) != 5 {
		t.Fatalf("system-only list = %d objects, want 5", len(sys))
	}
	user, _, _ := f.StorageList(ctx, "", "u1", "purchases", 100, "")
	if len(user) != 1 || user[0].GetKey() != "k9" {
		t.Fatalf("user list = %v", user)
	}
	if _, _, err := f.StorageList(ctx, "", "", "purchases", 2, "!!not-a-cursor"); err == nil {
		t.Fatal("invalid cursor accepted")
	}
}

func TestWalletLedgerList_Pages(t *testing.T) {
	f := fixed()
	for i := 1; i <= 5; i++ {
		if _, _, err := f.WalletUpdate(ctx, "u1", map[string]int64{"gold": int64(i)}, map[string]interface{}{"n": i}, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.WalletUpdate(ctx, "u2", map[string]int64{"gold": 1}, nil, true); err != nil {
		t.Fatal(err)
	}
	var deltas []int64
	cursor := ""
	for {
		items, next, err := f.WalletLedgerList(ctx, "u1", 2, cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			deltas = append(deltas, it.GetChangeset()["gold"])
			if it.GetMetadata()["n"] == nil {
				t.Fatal("metadata lost")
			}
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if fmt.Sprint(deltas) != "[1 2 3 4 5]" {
		t.Fatalf("deltas = %v, want oldest first", deltas)
	}
}

func TestFailOn_CountsAndExpires(t *testing.T) {
	f := fixed()
	boom := errors.New("boom")
	f.FailOn(MethodStorageRead, boom, 2)
	for i := 0; i < 2; i++ {
		if _, err := f.StorageRead(ctx, nil); !errors.Is(err, boom) {
			t.Fatalf("call %d err = %v", i, err)
		}
	}
	if _, err := f.StorageRead(ctx, nil); err != nil {
		t.Fatalf("third call err = %v", err)
	}
	if f.Calls(MethodStorageRead) != 3 {
		t.Fatalf("calls = %d", f.Calls(MethodStorageRead))
	}

	f.FailOn(MethodMultiUpdate, boom, -1)
	for i := 0; i < 3; i++ {
		if _, _, err := f.MultiUpdate(ctx, nil, nil, nil,
			[]*runtime.WalletUpdate{{UserID: "u1", Changeset: map[string]int64{"gold": 1}}}, true); !errors.Is(err, boom) {
			t.Fatalf("err = %v", err)
		}
	}
	if f.Wallet("u1")["gold"] != 0 {
		t.Fatal("a failed MultiUpdate changed the wallet")
	}
	f.ClearFailures()
	if _, _, err := f.MultiUpdate(ctx, nil, nil, nil, nil, true); err != nil {
		t.Fatal(err)
	}
}

// OnCall lets a test slip a concurrent write in between a caller's read and
// its version-checked write.
func TestOnCall_InterleavesAConcurrentWriter(t *testing.T) {
	f := fixed()
	f.Put("state", "s", "u1", `{"n":0}`)
	objs, _ := f.StorageRead(ctx, []*runtime.StorageRead{{Collection: "state", Key: "s", UserID: "u1"}})
	readVersion := objs[0].GetVersion()

	fired := false
	f.OnCall = func(method string) {
		if method == MethodMultiUpdate && !fired {
			fired = true
			f.Put("state", "s", "u1", `{"n":1}`)
		}
	}
	_, _, err := f.MultiUpdate(ctx, nil,
		[]*runtime.StorageWrite{{Collection: "state", Key: "s", UserID: "u1", Value: `{"n":2}`, Version: readVersion}},
		nil, nil, false)
	if !errors.Is(err, runtime.ErrStorageRejectedVersion) {
		t.Fatalf("err = %v, want a version conflict", err)
	}
}

func TestLeaderboard_Increments(t *testing.T) {
	f := fixed()
	if _, err := f.LeaderboardRecordWrite(ctx, "kills_alltime", "u2", "", 5, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	f.LeaderboardRecordWrite(ctx, "kills_alltime", "u1", "", 3, 0, nil, nil)
	rec, _ := f.LeaderboardRecordWrite(ctx, "kills_alltime", "u1", "", 4, 0, nil, nil)
	if rec.GetScore() != 7 || rec.GetRank() != 1 {
		t.Fatalf("score %d rank %d, want 7 and 1", rec.GetScore(), rec.GetRank())
	}
}

func TestPurchaseFixtures(t *testing.T) {
	f := fixed()
	resp := &api.ValidatePurchaseResponse{ValidatedPurchases: []*api.ValidatedPurchase{{
		TransactionId: "synthetic-tx-1", ProductId: "gems_small", Environment: api.StoreEnvironment_SANDBOX,
	}}}
	f.SetPurchaseFixture(econ.StoreApple, "synthetic-receipt", resp, nil)

	got, err := f.PurchaseValidateApple(ctx, "u1", "synthetic-receipt", true)
	if err != nil || got.GetValidatedPurchases()[0].GetTransactionId() != "synthetic-tx-1" {
		t.Fatalf("apple = %v, %v", got, err)
	}
	if _, err := f.PurchaseValidateGoogle(ctx, "u1", "synthetic-receipt", true); !errors.Is(err, ErrNoPurchaseFixture) {
		t.Fatalf("google without fixture err = %v", err)
	}
	calls := f.PurchaseCalls()
	if len(calls) != 2 || !calls[0].Persist || calls[1].Store != econ.StoreGoogle {
		t.Fatalf("calls = %+v", calls)
	}
}
