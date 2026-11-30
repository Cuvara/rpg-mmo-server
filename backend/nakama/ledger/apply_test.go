package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

func input() ApplyInput {
	return ApplyInput{UserID: "u1", OperationID: "op.1", Reason: "test grant", Catalog: econ.DefaultCatalog(),
		Entries: []econ.Entry{{ResourceID: "gold", Delta: 10}}, Now: 1_795_000_000}
}

func economyObjectCount(fake *nkfake.Fake) int {
	count := 0
	for _, collection := range econ.SystemCollections {
		count += len(fake.Objects(collection))
	}
	return count
}

func TestApplyReplay(t *testing.T) {
	for _, tc := range []struct {
		name, game string
		entries    []econ.Entry
	}{
		{"default game", "cuvara", []econ.Entry{{ResourceID: "gold", Delta: 10}}},
		{"other game", "foo", []econ.Entry{{ResourceID: "gold", Delta: 10}}},
		{"multi currency unordered replay", "cuvara", []econ.Entry{{ResourceID: "gold", Delta: -5}, {ResourceID: "gem", Delta: 3}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := nkfake.New()
			in := input()
			in.Catalog.Currencies = append(in.Catalog.Currencies, econ.Currency{ID: "gem", Holder: econ.HolderAccount})
			in.CatalogVersion, in.CatalogVersionApplied, in.Entries = 2, 4, tc.entries
			fake.SetWallet(in.UserID, map[string]int64{gamectx.Scoped(tc.game, "gold"): 20})
			first, err := Apply(context.Background(), fake, tc.game, in)
			if err != nil || !first.Success || first.Replayed || first.CatalogVersion != 4 {
				t.Fatalf("first = %+v, %v", first, err)
			}
			// Further balance changes must not change the historical replay.
			wallet := fake.Wallet(in.UserID)
			wallet[gamectx.Scoped(tc.game, "gold")] += 100
			fake.SetWallet(in.UserID, wallet)
			for left, right := 0, len(in.Entries)-1; left < right; left, right = left+1, right-1 {
				in.Entries[left], in.Entries[right] = in.Entries[right], in.Entries[left]
			}
			again, err := Apply(context.Background(), fake, tc.game, in)
			if err != nil || !again.Replayed || !reflect.DeepEqual(first.Applied, again.Applied) || !reflect.DeepEqual(first.Balances, again.Balances) {
				t.Fatalf("replay = %+v, %v; first = %+v", again, err, first)
			}
			if fake.Calls(nkfake.MethodMultiUpdate) != 1 || fake.Calls(nkfake.MethodAccountGetId) != 1 || len(fake.Ledger(in.UserID)) != 1 {
				t.Fatal("replay performed a wallet read or a second transaction")
			}
			object, ok := fake.Get(gamectx.Scoped(tc.game, econ.CollectionReceipts), in.OperationID, in.UserID)
			var receipt econ.Receipt
			if !ok || json.Unmarshal([]byte(object.Value), &receipt) != nil || receipt.CatalogVersion != 2 || receipt.CatalogVersionApplied != 4 {
				t.Fatalf("receipt = %+v", object)
			}
			if object.PermissionRead != 0 || object.PermissionWrite != 0 {
				t.Fatal("receipt is not server-only")
			}
		})
	}
}

func TestApplyRefusalsAreAtomic(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ApplyInput, *nkfake.Fake)
		reason string
		code   int
	}{
		{"negative second entry", func(in *ApplyInput, f *nkfake.Fake) {
			in.Entries = append(in.Entries, econ.Entry{ResourceID: "gem", Delta: -1})
		}, econ.ReasonInsufficientBalance, 9},
		{"cap second entry", func(in *ApplyInput, f *nkfake.Fake) {
			in.Entries = append(in.Entries, econ.Entry{ResourceID: "gem", Delta: 11})
		}, econ.ReasonCapExceeded, 9},
		{"character currency", func(in *ApplyInput, f *nkfake.Fake) {
			in.Entries[0].ResourceID = "experience"
		}, econ.ReasonWrongHolder, 9},
		{"item", func(in *ApplyInput, f *nkfake.Fake) { in.Entries[0].ResourceID = "pelt" }, econ.ReasonWrongHolder, 9},
		{"unknown resource", func(in *ApplyInput, f *nkfake.Fake) { in.Entries[0].ResourceID = "missing" }, econ.ReasonUnknownResource, 9},
		{"zero delta", func(in *ApplyInput, f *nkfake.Fake) { in.Entries[0].Delta = 0 }, econ.ReasonZeroDelta, 3},
		{"duplicate", func(in *ApplyInput, f *nkfake.Fake) { in.Entries = append(in.Entries, in.Entries[0]) }, econ.ReasonDuplicateResource, 3},
		{"delta too large", func(in *ApplyInput, f *nkfake.Fake) { in.Entries[0].Delta = econ.MaxDelta + 1 }, econ.ReasonDeltaOutOfRange, 11},
		{"delta min int64", func(in *ApplyInput, f *nkfake.Fake) { in.Entries[0].Delta = math.MinInt64 }, econ.ReasonDeltaOutOfRange, 11},
		{"too many entries", func(in *ApplyInput, f *nkfake.Fake) { in.Entries = make([]econ.Entry, econ.MaxChangesetEntries+1) }, econ.ReasonTooManyEntries, 11},
		{"empty entries", func(in *ApplyInput, f *nkfake.Fake) { in.Entries = nil }, econ.ReasonInvalidField, 3},
		{"bad resource id", func(in *ApplyInput, f *nkfake.Fake) { in.Entries[0].ResourceID = "Bad" }, econ.ReasonInvalidField, 3},
		{"bad operation id", func(in *ApplyInput, f *nkfake.Fake) { in.OperationID = "bad/id" }, econ.ReasonInvalidField, 3},
		{"empty user", func(in *ApplyInput, f *nkfake.Fake) { in.UserID = " " }, econ.ReasonInvalidField, 3},
		{"empty reason", func(in *ApplyInput, f *nkfake.Fake) { in.Reason = " " }, econ.ReasonInvalidField, 3},
		{"negative version", func(in *ApplyInput, f *nkfake.Fake) { in.CatalogVersion = -1 }, econ.ReasonInvalidField, 3},
		{"wallet overflow", func(in *ApplyInput, f *nkfake.Fake) { f.SetWallet("u1", map[string]int64{"gold": math.MaxInt64}) }, econ.ReasonCapExceeded, 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake, in := nkfake.New(), input()
			in.Catalog.Currencies = append(in.Catalog.Currencies,
				econ.Currency{ID: "gem", Holder: econ.HolderAccount, Cap: 10},
				econ.Currency{ID: "experience", Holder: econ.HolderCharacter})
			in.Catalog.Items = []econ.Item{{ID: "pelt"}}
			tc.change(&in, fake)
			before := fake.Wallet("u1")
			_, err := Apply(context.Background(), fake, "cuvara", in)
			if econ.ReasonOf(err) != tc.reason || econ.CodeOf(err) != tc.code {
				t.Fatalf("got %v (code %d), want %s (%d)", err, econ.CodeOf(err), tc.reason, tc.code)
			}
			if fake.Calls(nkfake.MethodMultiUpdate) != 0 || !reflect.DeepEqual(before, fake.Wallet("u1")) || economyObjectCount(fake) != 0 {
				t.Fatal("refusal changed wallet or storage")
			}
		})
	}
}

func TestApplySpendAboveLoweredCap(t *testing.T) {
	fake, in := nkfake.New(), input()
	in.Catalog.Currencies[0].Cap = 10
	in.Entries[0].Delta = -1
	fake.SetWallet(in.UserID, map[string]int64{"gold": 20})
	result, err := Apply(context.Background(), fake, "cuvara", in)
	if err != nil || result.Balances["gold"] != 19 || fake.Wallet(in.UserID)["gold"] != 19 {
		t.Fatalf("spend above lowered cap: result=%+v err=%v", result, err)
	}
}

func TestApplyOperationIDReused(t *testing.T) {
	for _, change := range []struct {
		name string
		edit func(*ApplyInput)
	}{
		{"different delta", func(in *ApplyInput) { in.Entries[0].Delta++ }},
		{"different resource", func(in *ApplyInput) { in.Entries[0].ResourceID = "gem" }},
	} {
		t.Run(change.name, func(t *testing.T) {
			fake, in := nkfake.New(), input()
			if _, err := Apply(context.Background(), fake, "cuvara", in); err != nil {
				t.Fatal(err)
			}
			change.edit(&in)
			_, err := Apply(context.Background(), fake, "cuvara", in)
			if econ.ReasonOf(err) != econ.ReasonOperationIDReused || fake.Calls(nkfake.MethodMultiUpdate) != 1 || fake.Wallet("u1")["gold"] != 10 {
				t.Fatalf("reused operation: %v", err)
			}
		})
	}
}

func TestApplyConcurrent(t *testing.T) {
	for _, duplicate := range []bool{true, false} {
		t.Run(fmt.Sprintf("duplicate=%v", duplicate), func(t *testing.T) {
			fake := nkfake.New()
			var entered atomic.Int32
			ready, release := make(chan struct{}, 2), make(chan struct{})
			fake.OnCall = func(method string) {
				if method == nkfake.MethodMultiUpdate && entered.Add(1) <= 2 {
					ready <- struct{}{}
					<-release
				}
			}
			type outcome struct {
				result ApplyResult
				err    error
			}
			outcomes := make(chan outcome, 2)
			for i := 0; i < 2; i++ {
				in := input()
				in.Entries[0].Delta, in.Catalog.Currencies[0].Cap = 6, 10
				if !duplicate {
					in.OperationID = fmt.Sprintf("op.%d", i)
				}
				go func(in ApplyInput) {
					r, err := Apply(context.Background(), fake, "cuvara", in)
					outcomes <- outcome{r, err}
				}(in)
			}
			<-ready
			<-ready
			close(release)
			successes, replays, caps := 0, 0, 0
			for i := 0; i < 2; i++ {
				out := <-outcomes
				if out.err == nil {
					successes++
				}
				if out.result.Replayed {
					replays++
				}
				if econ.ReasonOf(out.err) == econ.ReasonCapExceeded {
					caps++
				}
			}
			if duplicate && (successes != 2 || replays != 1) || !duplicate && (successes != 1 || caps != 1) {
				t.Fatalf("successes=%d replays=%d caps=%d", successes, replays, caps)
			}
			if fake.Wallet("u1")["gold"] != 6 || len(fake.Ledger("u1")) != 1 || len(fake.Objects(econ.CollectionReceipts)) != 1 {
				t.Fatal("racing calls bypassed receipt or state version check")
			}
		})
	}
}

func TestApplyVersionConflictRetry(t *testing.T) {
	for _, tc := range []struct {
		name               string
		failures, attempts int
		success            bool
	}{
		{"first conflict", 1, 2, true},
		{"last attempt succeeds", 2, 3, true},
		{"bounded exhaustion", 3, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := nkfake.New()
			fake.FailOn(nkfake.MethodMultiUpdate, fmt.Errorf("wrapped: %w", runtime.ErrStorageRejectedVersion), tc.failures)
			_, err := Apply(context.Background(), fake, "cuvara", input())
			if (err == nil) != tc.success || fake.Calls(nkfake.MethodMultiUpdate) != tc.attempts || fake.Calls(nkfake.MethodAccountGetId) != tc.attempts {
				t.Fatalf("err=%v attempts=%d", err, fake.Calls(nkfake.MethodMultiUpdate))
			}
			if tc.success && (fake.Wallet("u1")["gold"] != 10 || len(fake.Ledger("u1")) != 1) {
				t.Fatal("retry did not apply exactly once")
			}
			if !tc.success && (econ.CodeOf(err) != 13 || economyObjectCount(fake) != 0 || len(fake.Ledger("u1")) != 0) {
				t.Fatal("exhausted retry changed state")
			}
		})
	}
}

func TestApplyExtraWrites(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(fmt.Sprintf("extra write conflict=%v", conflict), func(t *testing.T) {
			fake, in := nkfake.New(), input()
			fake.SetWallet(in.UserID, map[string]int64{"gold": 12})
			if conflict {
				fake.Put(econ.CollectionAudit, in.OperationID, in.UserID, `{}`)
			}
			in.Actor, in.Source = "operator", econ.SourceAdmin
			in.Metadata = map[string]interface{}{econ.MetaStore: econ.StoreFake, econ.MetaOperationID: "spoof"}
			in.ExtraWrites = func(before, after map[string]int64) ([]*runtime.StorageWrite, error) {
				if before["gold"] != 12 || after["gold"] != 22 {
					t.Errorf("before=%v after=%v", before, after)
				}
				raw, err := json.Marshal(econ.AuditRecord{OperationID: in.OperationID, Actor: in.Actor,
					Reason: in.Reason, Before: before, After: after})
				before["gold"], after["gold"] = 999, 999 // callback cannot corrupt the receipt/result
				return []*runtime.StorageWrite{{Collection: econ.CollectionAudit, Key: in.OperationID,
					UserID: in.UserID, Value: string(raw), Version: "*"}}, err
			}
			result, err := Apply(context.Background(), fake, "cuvara", in)
			if conflict {
				if econ.CodeOf(err) != 13 || fake.Wallet(in.UserID)["gold"] != 12 || len(fake.Objects(econ.CollectionReceipts)) != 0 || len(fake.Objects(econ.CollectionState)) != 0 {
					t.Fatalf("extra write conflict was not atomic: %v", err)
				}
				return
			}
			if err != nil || result.Balances["gold"] != 22 {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			audit, ok := fake.Get(econ.CollectionAudit, in.OperationID, in.UserID)
			var record econ.AuditRecord
			if !ok || json.Unmarshal([]byte(audit.Value), &record) != nil || record.Before["gold"] != 12 || record.After["gold"] != 22 || record.Actor != in.Actor {
				t.Fatalf("audit=%+v", audit)
			}
			meta := fake.Ledger(in.UserID)[0].Metadata
			if meta[econ.MetaActor] != in.Actor || meta[econ.MetaOperationID] != in.OperationID || meta[econ.MetaStore] != econ.StoreFake {
				t.Fatalf("ledger metadata=%v", meta)
			}
		})
	}
}

func TestApplyDeliveryOnly(t *testing.T) {
	fake, in := nkfake.New(), input()
	in.Entries = nil
	in.ExtraWrites = func(before, after map[string]int64) ([]*runtime.StorageWrite, error) {
		write, err := NewDeliveryWrite("foo", econ.Delivery{UserID: in.UserID, DeliveryID: in.OperationID,
			Entries: []econ.Entry{{ResourceID: "pelt", Delta: 1}}, Source: econ.SourcePurchase})
		return []*runtime.StorageWrite{write}, err
	}
	for i := 0; i < 2; i++ {
		r, err := Apply(context.Background(), fake, "foo", in)
		if err != nil || r.Replayed != (i == 1) || len(r.Applied) != 0 || len(r.Balances) != 0 {
			t.Fatalf("%+v %v", r, err)
		}
	}
	if fake.Calls(nkfake.MethodMultiUpdate) != 1 || len(fake.Ledger(in.UserID)) != 0 || len(fake.Objects("foo.deliveries")) != 1 {
		t.Fatal("delivery-only grant did not commit exactly once without wallet ledger")
	}
}

func TestApplyTwoGames(t *testing.T) {
	fake, in := nkfake.New(), input()
	for _, game := range []string{"cuvara", "foo"} {
		for i := 0; i < 2; i++ {
			result, err := Apply(context.Background(), fake, game, in)
			if err != nil || result.Replayed != (i == 1) {
				t.Fatalf("%s: %+v %v", game, result, err)
			}
		}
		if len(fake.Objects(gamectx.Scoped(game, econ.CollectionReceipts))) != 1 || len(fake.Objects(gamectx.Scoped(game, econ.CollectionState))) != 1 {
			t.Fatalf("missing scoped objects for %s", game)
		}
	}
	if !reflect.DeepEqual(fake.Wallet(in.UserID), map[string]int64{"gold": 10, "foo.gold": 10}) || len(fake.Ledger(in.UserID)) != 2 {
		t.Fatalf("games shared wallet keys: %v", fake.Wallet(in.UserID))
	}
	if fake.Ledger(in.UserID)[1].Metadata[econ.MetaGameID] != "foo" {
		t.Fatal("missing scoped ledger metadata")
	}
}

// lostReplyNK models a committed transaction whose response was lost.
type lostReplyNK struct{ *nkfake.Fake }

func (n lostReplyNK) MultiUpdate(ctx context.Context, accounts []*runtime.AccountUpdate, writes []*runtime.StorageWrite,
	deletes []*runtime.StorageDelete, wallets []*runtime.WalletUpdate, ledger bool) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error) {
	acks, results, err := n.Fake.MultiUpdate(ctx, accounts, writes, deletes, wallets, ledger)
	if err == nil {
		err = errors.New("synthetic lost reply")
	}
	return acks, results, err
}

func TestApplyLostReply(t *testing.T) {
	fake := nkfake.New()
	r, err := Apply(context.Background(), lostReplyNK{fake}, "cuvara", input())
	if err != nil || !r.Replayed || fake.Wallet("u1")["gold"] != 10 || len(fake.Ledger("u1")) != 1 {
		t.Fatalf("result=%+v err=%v", r, err)
	}
}

func TestApplyBackendFailure(t *testing.T) {
	for _, method := range []string{nkfake.MethodStorageRead, nkfake.MethodAccountGetId, nkfake.MethodMultiUpdate} {
		t.Run(method, func(t *testing.T) {
			fake := nkfake.New()
			fake.FailOn(method, errors.New("synthetic backend error"), 1)
			_, err := Apply(context.Background(), fake, "cuvara", input())
			if econ.CodeOf(err) != 13 || economyObjectCount(fake) != 0 || len(fake.Ledger("u1")) != 0 || fake.Calls(nkfake.MethodMultiUpdate) > 1 {
				t.Fatalf("backend failure changed state or retried: %v", err)
			}
		})
	}
}

func TestApplyDuplicateCommittedBeforeBalanceRead(t *testing.T) {
	fake, in := nkfake.New(), input()
	in.Catalog.Currencies[0].Cap = 10
	var nested atomic.Bool
	fake.OnCall = func(method string) {
		if method == nkfake.MethodAccountGetId && nested.CompareAndSwap(false, true) {
			if _, err := Apply(context.Background(), fake, "cuvara", in); err != nil {
				t.Errorf("concurrent apply: %v", err)
			}
		}
	}
	r, err := Apply(context.Background(), fake, "cuvara", in)
	if err != nil || !r.Replayed || fake.Wallet("u1")["gold"] != 10 || len(fake.Ledger("u1")) != 1 {
		t.Fatalf("duplicate at cap must replay: %+v %v", r, err)
	}
}

func TestApplyStateChangesAtSameTimestamp(t *testing.T) {
	fake, in := nkfake.New(), input()
	var version string
	for i := 1; i <= 2; i++ {
		in.OperationID = fmt.Sprintf("op.%d", i)
		if _, err := Apply(context.Background(), fake, "cuvara", in); err != nil {
			t.Fatal(err)
		}
		object, ok := fake.Get(econ.CollectionState, econ.StateKey, in.UserID)
		var state econ.EconomyState
		if !ok || json.Unmarshal([]byte(object.Value), &state) != nil || state.Applies != int64(i) || object.Version == version {
			t.Fatalf("state did not advance: %+v", object)
		}
		version = object.Version
	}
}
