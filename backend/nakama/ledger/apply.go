// Package ledger applies account changes atomically with their receipts and
// caller-supplied storage writes. It does not load catalogs or authenticate
// callers: those responsibilities belong to the RPC using Apply.
package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/shared/gameid"
	"github.com/heroiclabs/nakama-common/runtime"
)

// ApplyInput supplies an already resolved game and current catalog to Apply.
// CatalogVersion is the caller's version; CatalogVersionApplied is the current
// version used for validation. Now is an injected Unix timestamp in seconds.
type ApplyInput struct {
	UserID                string
	OperationID           string
	Reason                string
	CatalogVersion        int64
	CatalogVersionApplied int64
	Entries               []econ.Entry
	Source                string
	Actor                 string
	Catalog               econ.Catalog
	Now                   int64
	// ExtraWrites builds audit, purchase and delivery writes using unscoped
	// before/after balances. It may run again after a version conflict, so it
	// must have no side effects. The returned writes join the same transaction.
	// Empty Entries are allowed only here (a purchase containing only delivery
	// resources); the RPC itself always requires at least one entry.
	ExtraWrites func(before, after map[string]int64) ([]*runtime.StorageWrite, error)
	// Metadata adds caller-specific ledger fields (e.g. store/transaction_id).
	// Standard metadata keys below always take precedence.
	Metadata map[string]interface{}
}

// ApplyResult is the common account mutation response, including on replay.
type ApplyResult = econ.ApplyResponse

// Apply commits a changeset at most once per game, user and operation id. All
// validation completes before MultiUpdate; receipts, state, extra writes and
// wallet changes commit together. Callers must authenticate and resolve game
// before calling this core (purchases deliberately call it from a session).
func Apply(ctx context.Context, nk econ.NK, game string, in ApplyInput) (ApplyResult, error) {
	if err := validateInput(in); err != nil {
		return ApplyResult{}, err
	}
	if existing, err := readReceipt(ctx, nk, game, in.UserID, in.OperationID); err != nil {
		return ApplyResult{}, econ.ErrInternal
	} else if existing != nil {
		return replay(existing, in.Entries)
	}
	if err := validateResources(in.Catalog, in.Entries); err != nil {
		return ApplyResult{}, err
	}
	if in.Source == "" {
		in.Source = econ.SourceEconomyApply
	}

	for attempt := 0; attempt < econ.MaxApplyAttempts; attempt++ {
		// Read the serialisation version BEFORE the wallet. Reversing these
		// reads could pair a stale wallet with a new version and bypass caps.
		state, version, err := readState(ctx, nk, game, in.UserID)
		if err != nil {
			return ApplyResult{}, econ.ErrInternal
		}
		before, after, changeset, err := balances(ctx, nk, game, in)
		if err != nil {
			// A duplicate may have committed since our first receipt read,
			// making its own grant appear to exceed a cap on this attempt.
			if existing, rerr := readReceipt(ctx, nk, game, in.UserID, in.OperationID); rerr != nil {
				return ApplyResult{}, econ.ErrInternal
			} else if existing != nil {
				return replay(existing, in.Entries)
			}
			return ApplyResult{}, err
		}
		if state.Applies == math.MaxInt64 {
			return ApplyResult{}, econ.ErrInternal
		}
		receipt := econ.Receipt{
			OperationID: in.OperationID, UserID: in.UserID, Reason: in.Reason,
			CatalogVersion: in.CatalogVersion, CatalogVersionApplied: in.CatalogVersionApplied,
			Entries: cloneEntries(in.Entries), Applied: cloneEntries(in.Entries), BalancesAfter: copyBalances(after),
			Source: in.Source, Actor: in.Actor, CreatedAt: in.Now,
		}
		rawReceipt, err := json.Marshal(receipt)
		if err != nil {
			return ApplyResult{}, econ.ErrInternal
		}
		rawState, err := json.Marshal(econ.EconomyState{
			LastOperationID: in.OperationID, UpdatedAt: in.Now, Applies: state.Applies + 1,
		})
		if err != nil {
			return ApplyResult{}, econ.ErrInternal
		}
		writes := []*runtime.StorageWrite{
			{Collection: gamectx.Scoped(game, econ.CollectionReceipts), Key: in.OperationID,
				UserID: in.UserID, Value: string(rawReceipt), Version: "*", PermissionRead: 0, PermissionWrite: 0},
			{Collection: gamectx.Scoped(game, econ.CollectionState), Key: econ.StateKey,
				UserID: in.UserID, Value: string(rawState), Version: version, PermissionRead: 0, PermissionWrite: 0},
		}
		if in.ExtraWrites != nil {
			extra, err := in.ExtraWrites(copyBalances(before), copyBalances(after))
			if err != nil {
				return ApplyResult{}, err
			}
			writes = append(writes, extra...)
		}
		var wallet []*runtime.WalletUpdate
		if len(changeset) != 0 {
			wallet = []*runtime.WalletUpdate{{UserID: in.UserID, Changeset: changeset, Metadata: metadata(game, in)}}
		}
		_, _, err = nk.MultiUpdate(ctx, nil, writes, nil, wallet, true)
		if err == nil {
			return result(&receipt, false), nil
		}
		// Includes a lost reply after a successful commit as well as a
		// concurrent duplicate: the receipt is the authoritative outcome.
		if existing, rerr := readReceipt(ctx, nk, game, in.UserID, in.OperationID); rerr != nil {
			return ApplyResult{}, econ.ErrInternal
		} else if existing != nil {
			return replay(existing, in.Entries)
		}
		if !errors.Is(err, runtime.ErrStorageRejectedVersion) {
			return ApplyResult{}, econ.ErrInternal
		}
	}
	return ApplyResult{}, econ.ErrInternal
}

func validateInput(in ApplyInput) error {
	if strings.TrimSpace(in.UserID) == "" {
		return invalidField("user_id")
	}
	if !econ.ValidOperationID(in.OperationID) {
		return invalidField("operation_id")
	}
	if strings.TrimSpace(in.Reason) == "" || len(in.Reason) > econ.MaxReasonLen {
		return invalidField("reason")
	}
	if in.CatalogVersion < 0 || in.CatalogVersionApplied < 0 {
		return invalidField("catalog_version")
	}
	if len(in.Actor) > econ.MaxActorLen {
		return invalidField("actor")
	}
	return validateEntries(in.Entries, in.ExtraWrites != nil)
}

func validateEntries(entries []econ.Entry, allowEmpty bool) error {
	if len(entries) == 0 && !allowEmpty {
		return invalidField("entries")
	}
	if len(entries) > econ.MaxChangesetEntries {
		return econ.Refuse(econ.CodeOutOfRange, econ.ReasonTooManyEntries, "")
	}
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if !econ.ValidID(entry.ResourceID) {
			return invalidField("resource_id")
		}
		if seen[entry.ResourceID] {
			return econ.Refuse(econ.CodeInvalidArgument, econ.ReasonDuplicateResource, entry.ResourceID)
		}
		seen[entry.ResourceID] = true
		if entry.Delta == 0 {
			return econ.Refuse(econ.CodeInvalidArgument, econ.ReasonZeroDelta, entry.ResourceID)
		}
		if entry.Delta > econ.MaxDelta || entry.Delta < -econ.MaxDelta {
			return econ.Refuse(econ.CodeOutOfRange, econ.ReasonDeltaOutOfRange, entry.ResourceID)
		}
	}
	return nil
}

func invalidField(field string) error {
	return econ.Refuse(econ.CodeInvalidArgument, econ.ReasonInvalidField, field)
}

func validateResources(catalog econ.Catalog, entries []econ.Entry) error {
	for _, entry := range entries {
		currency, found := catalog.CurrencyByID(entry.ResourceID)
		if !found {
			if _, item := catalog.ItemByID(entry.ResourceID); item {
				return econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonWrongHolder, entry.ResourceID)
			}
			return econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonUnknownResource, entry.ResourceID)
		}
		if currency.Holder != econ.HolderAccount {
			return econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonWrongHolder, entry.ResourceID)
		}
	}
	return nil
}

func balances(ctx context.Context, nk econ.NK, game string, in ApplyInput) (map[string]int64, map[string]int64, map[string]int64, error) {
	account, err := nk.AccountGetId(ctx, in.UserID)
	if err != nil || account == nil {
		return nil, nil, nil, econ.ErrInternal
	}
	wallet := make(map[string]int64)
	if err := json.Unmarshal([]byte(account.GetWallet()), &wallet); err != nil || wallet == nil {
		return nil, nil, nil, econ.ErrInternal
	}
	before, after, changeset := make(map[string]int64), make(map[string]int64), make(map[string]int64)
	for _, entry := range in.Entries {
		key := gamectx.Scoped(game, entry.ResourceID)
		balance := wallet[key]
		if balance < 0 {
			return nil, nil, nil, econ.ErrInternal
		}
		if entry.Delta < 0 && balance < -entry.Delta {
			return nil, nil, nil, econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonInsufficientBalance, entry.ResourceID)
		}
		// Overflow is a cap refusal even for an otherwise uncapped currency:
		// the wallet cannot represent a value greater than MaxInt64.
		if entry.Delta > 0 && balance > math.MaxInt64-entry.Delta {
			return nil, nil, nil, econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonCapExceeded, entry.ResourceID)
		}
		next := balance + entry.Delta
		currency, _ := in.Catalog.CurrencyByID(entry.ResourceID)
		if entry.Delta > 0 && currency.Cap > 0 && next > currency.Cap {
			return nil, nil, nil, econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonCapExceeded, entry.ResourceID)
		}
		before[entry.ResourceID], after[entry.ResourceID], changeset[key] = balance, next, entry.Delta
	}
	return before, after, changeset, nil
}

func readState(ctx context.Context, nk econ.NK, game, userID string) (econ.EconomyState, string, error) {
	objects, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: gamectx.Scoped(game, econ.CollectionState), Key: econ.StateKey, UserID: userID,
	}})
	if err != nil {
		return econ.EconomyState{}, "", err
	}
	if len(objects) == 0 {
		return econ.EconomyState{}, "*", nil
	}
	var state econ.EconomyState
	if err := json.Unmarshal([]byte(objects[0].GetValue()), &state); err != nil {
		return state, "", err
	}
	if state.Applies < 0 || objects[0].GetVersion() == "" {
		return state, "", econ.ErrInternal
	}
	return state, objects[0].GetVersion(), nil
}

func readReceipt(ctx context.Context, nk econ.NK, game, userID, operationID string) (*econ.Receipt, error) {
	objects, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: gamectx.Scoped(game, econ.CollectionReceipts), Key: operationID, UserID: userID,
	}})
	if err != nil || len(objects) == 0 {
		return nil, err
	}
	var receipt econ.Receipt
	if err := json.Unmarshal([]byte(objects[0].GetValue()), &receipt); err != nil {
		return nil, err
	}
	if receipt.OperationID != operationID || receipt.UserID != userID || receipt.BalancesAfter == nil {
		return nil, econ.ErrInternal
	}
	return &receipt, nil
}

func replay(receipt *econ.Receipt, entries []econ.Entry) (ApplyResult, error) {
	if !equalEntries(receipt.Entries, entries) {
		return ApplyResult{}, econ.Refuse(econ.CodeFailedPrecondition, econ.ReasonOperationIDReused, receipt.OperationID)
	}
	return result(receipt, true), nil
}

// Entries name distinct resources, so ordering does not change a changeset.
func equalEntries(a, b []econ.Entry) bool {
	if len(a) != len(b) {
		return false
	}
	deltas := make(map[string]int64, len(a))
	for _, entry := range a {
		deltas[entry.ResourceID] = entry.Delta
	}
	for _, entry := range b {
		if delta, ok := deltas[entry.ResourceID]; !ok || delta != entry.Delta {
			return false
		}
	}
	return true
}

func result(receipt *econ.Receipt, replayed bool) ApplyResult {
	return ApplyResult{Success: true, Replayed: replayed, OperationID: receipt.OperationID,
		CatalogVersion: receipt.CatalogVersionApplied, Applied: cloneEntries(receipt.Applied), Balances: copyBalances(receipt.BalancesAfter)}
}

func cloneEntries(entries []econ.Entry) []econ.Entry {
	return append([]econ.Entry{}, entries...)
}

func copyBalances(balances map[string]int64) map[string]int64 {
	copy := make(map[string]int64, len(balances))
	for id, balance := range balances {
		copy[id] = balance
	}
	return copy
}

func metadata(game string, in ApplyInput) map[string]interface{} {
	m := make(map[string]interface{}, len(in.Metadata)+6)
	for key, value := range in.Metadata {
		m[key] = value
	}
	m[econ.MetaOperationID], m[econ.MetaReason], m[econ.MetaSource] = in.OperationID, in.Reason, in.Source
	m[econ.MetaCatalogVersion] = in.CatalogVersionApplied
	delete(m, econ.MetaActor)
	if in.Actor != "" {
		m[econ.MetaActor] = in.Actor
	}
	delete(m, econ.MetaGameID)
	if !gameid.IsDefaultGame(game) {
		m[econ.MetaGameID] = game
	}
	return m
}
