package economy

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Inspect field presence separately: even kills:0 together with an empty or
// null kills_by_type is ambiguous, rather than a v1 fallback.
func parseRewardKills(payload string, req RewardKillsRequest) (map[string]int64, int64, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payload), &fields); err != nil {
		return nil, 0, runtime.NewError("invalid payload", 3)
	}
	_, v1 := fields["kills"]
	_, v2 := fields["kills_by_type"]
	if v1 && v2 {
		return nil, 0, runtime.NewError("ambiguous_kills", 3)
	}
	if req.CatalogVersion < 0 {
		return nil, 0, econ.Refuse(econ.CodeInvalidArgument, econ.ReasonInvalidField, "catalog_version")
	}
	kills := req.KillsByType
	if v1 {
		kills = map[string]int64{econ.MobTypeAny: req.Kills}
	}
	var total int64
	for _, count := range kills {
		// Subtraction keeps validation safe even for MaxInt64 payloads.
		if count < 1 || count > MaxKillsPerBatch-total {
			return nil, 0, killsOutOfRange()
		}
		total += count
	}
	if total < 1 {
		return nil, 0, killsOutOfRange()
	}
	return kills, total, nil
}

func killsOutOfRange() error {
	return runtime.NewError(fmt.Sprintf("kills must be in 1..%d", MaxKillsPerBatch), CodeKillsOutOfRange)
}

func resolveKillRewards(current econ.Catalog, kills map[string]int64) (map[string]int64, error) {
	granted := make(map[string]int64)
	for mobType, count := range kills {
		table, found := current.RewardTableFor(mobType)
		entries := table.Entries
		if !found {
			entries = []econ.Entry{{ResourceID: CurrencyGold, Delta: GoldPerKill}}
		}
		for _, entry := range entries {
			if !current.IsAccountCurrency(entry.ResourceID) {
				continue
			}
			if entry.Delta <= 0 || entry.Delta > (math.MaxInt64-granted[entry.ResourceID])/count {
				return nil, econ.ErrInternal
			}
			granted[entry.ResourceID] += entry.Delta * count
		}
	}
	return granted, nil
}

type killRewardPlan struct {
	Granted     map[string]int64
	Changeset   map[string]int64
	Capped      []string
	StateWrite  *runtime.StorageWrite
	GoldBalance int64
}

// A capped reward reads the shared state version BEFORE the wallet. All
// account mutation paths use this same object, so a conflicting transaction
// forces the caller to read fresh balances and recompute the clamp.
func planKillRewards(ctx context.Context, nk econ.NK, game, userID, operationID string, current econ.Catalog, requested map[string]int64, now int64) (killRewardPlan, error) {
	granted, changeset := make(map[string]int64), make(map[string]int64)
	capped := []string{}
	hasCap := false
	for id := range requested {
		currency, _ := current.CurrencyByID(id)
		hasCap = hasCap || currency.Cap > 0
	}
	var stateWrite *runtime.StorageWrite
	wallet := map[string]int64{}
	if hasCap {
		objects, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
			Collection: gamectx.Scoped(game, econ.CollectionState), Key: econ.StateKey, UserID: userID,
		}})
		if err != nil {
			return killRewardPlan{}, econ.ErrInternal
		}
		state, version := econ.EconomyState{}, "*"
		if len(objects) > 0 {
			if err := json.Unmarshal([]byte(objects[0].GetValue()), &state); err != nil || objects[0].GetVersion() == "" {
				return killRewardPlan{}, econ.ErrInternal
			}
			version = objects[0].GetVersion()
		}
		if state.Applies < 0 || state.Applies == math.MaxInt64 {
			return killRewardPlan{}, econ.ErrInternal
		}
		account, err := nk.AccountGetId(ctx, userID)
		if err != nil || account == nil {
			return killRewardPlan{}, econ.ErrInternal
		}
		if err := json.Unmarshal([]byte(account.GetWallet()), &wallet); err != nil || wallet == nil {
			return killRewardPlan{}, econ.ErrInternal
		}
		raw, _ := json.Marshal(econ.EconomyState{LastOperationID: operationID, UpdatedAt: now, Applies: state.Applies + 1})
		stateWrite = &runtime.StorageWrite{
			Collection: gamectx.Scoped(game, econ.CollectionState), Key: econ.StateKey, UserID: userID,
			Value: string(raw), Version: version, PermissionRead: 0, PermissionWrite: 0,
		}
	}
	for id, amount := range requested {
		currency, _ := current.CurrencyByID(id)
		key := gamectx.Scoped(game, id)
		if wallet[key] < 0 {
			return killRewardPlan{}, econ.ErrInternal
		}
		if currency.Cap > 0 {
			remaining := currency.Cap - wallet[key]
			if remaining < 0 {
				remaining = 0
			}
			if amount > remaining {
				amount = remaining
				capped = append(capped, id)
			}
		}
		if amount > math.MaxInt64-wallet[key] {
			return killRewardPlan{}, econ.ErrInternal
		}
		granted[id] = amount
		if amount > 0 {
			changeset[key] = amount
		}
	}
	sort.Strings(capped)
	return killRewardPlan{Granted: granted, Changeset: changeset, Capped: capped, StateWrite: stateWrite,
		GoldBalance: wallet[gamectx.Scoped(game, CurrencyGold)] + granted[CurrencyGold]}, nil
}

func rewardResponse(receipt *rewardReceipt) RewardKillsResponse {
	granted := receipt.Granted
	if granted == nil {
		// Receipts written before v2 still replay without loading a catalog.
		granted = map[string]int64{CurrencyGold: receipt.Gold}
	}
	capped := receipt.Capped
	if capped == nil {
		capped = []string{}
	}
	return RewardKillsResponse{Success: true, Gold: receipt.Gold, Granted: granted,
		CatalogVersion: receipt.CatalogVersionApplied, Capped: capped}
}
