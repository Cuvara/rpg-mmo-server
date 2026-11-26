// Package nkfake is an in-memory fake of econ.NK for the economy packages'
// tests. It reproduces the Nakama behaviours the economy depends on for
// correctness, and nothing more:
//
//   - Storage versions: Version "" writes unconditionally, "*" creates only,
//     any other value must equal the stored version; a failed check returns
//     runtime.ErrStorageRejectedVersion. Versions are the MD5 hex of the
//     value, like Nakama, so rewriting an identical value keeps its version.
//   - Owners: UserID "" (or SystemUserID) is the system user. StorageList
//     with userID "" lists every owner; with SystemUserID only the system
//     user's objects.
//   - StorageWrite batches and MultiUpdate are all-or-nothing: every version
//     check and every wallet result is computed before anything is applied.
//     A wallet balance that would go negative fails the whole call with
//     *runtime.WalletNegativeError.
//   - Wallet updates with updateLedger append ledger items (changeset and
//     metadata kept) listed by WalletLedgerList oldest first.
//   - Paged lists return an opaque cursor, "" on the last page.
//
// Every user implicitly exists with an empty wallet. Failure injection
// (FailOn), call counters (Calls) and a pre-call hook (OnCall) let tests
// force errors and interleave concurrent callers. A Fake is safe for
// concurrent use.
package nkfake

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/econ"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// SystemUserID is Nakama's system user id; storage owner "" means the same.
const SystemUserID = "00000000-0000-0000-0000-000000000000"

// Method names accepted by FailOn, Calls and OnCall.
const (
	MethodStorageRead            = "StorageRead"
	MethodStorageWrite           = "StorageWrite"
	MethodStorageList            = "StorageList"
	MethodMultiUpdate            = "MultiUpdate"
	MethodWalletUpdate           = "WalletUpdate"
	MethodWalletLedgerList       = "WalletLedgerList"
	MethodAccountGetId           = "AccountGetId"
	MethodLeaderboardRecordWrite = "LeaderboardRecordWrite"
	MethodPurchaseValidateApple  = "PurchaseValidateApple"
	MethodPurchaseValidateGoogle = "PurchaseValidateGoogle"
)

// ErrNoPurchaseFixture is returned by PurchaseValidateApple/Google for a
// receipt no fixture was registered for.
var ErrNoPurchaseFixture = errors.New("nkfake: no purchase fixture for receipt")

// Object is a stored storage object.
type Object struct {
	Collection      string
	Key             string
	UserID          string
	Value           string
	Version         string
	PermissionRead  int
	PermissionWrite int
	CreateTime      int64
	UpdateTime      int64
}

// LedgerItem is a wallet ledger row; it implements runtime.WalletLedgerItem.
type LedgerItem struct {
	ID         string
	UserID     string
	CreateTime int64
	UpdateTime int64
	Changeset  map[string]int64
	Metadata   map[string]interface{}
}

// GetID implements runtime.WalletLedgerItem.
func (l *LedgerItem) GetID() string { return l.ID }

// GetUserID implements runtime.WalletLedgerItem.
func (l *LedgerItem) GetUserID() string { return l.UserID }

// GetCreateTime implements runtime.WalletLedgerItem.
func (l *LedgerItem) GetCreateTime() int64 { return l.CreateTime }

// GetUpdateTime implements runtime.WalletLedgerItem.
func (l *LedgerItem) GetUpdateTime() int64 { return l.UpdateTime }

// GetChangeset implements runtime.WalletLedgerItem.
func (l *LedgerItem) GetChangeset() map[string]int64 { return l.Changeset }

// GetMetadata implements runtime.WalletLedgerItem.
func (l *LedgerItem) GetMetadata() map[string]interface{} { return l.Metadata }

// LeaderboardRecord is a stored leaderboard score.
type LeaderboardRecord struct {
	Score    int64
	Subscore int64
}

// PurchaseCall records one PurchaseValidateApple/Google call.
type PurchaseCall struct {
	Store   string
	UserID  string
	Receipt string
	Persist bool
}

type purchaseFixture struct {
	resp *api.ValidatePurchaseResponse
	err  error
}

type failure struct {
	err       error
	remaining int // < 0: forever
}

type objectID struct {
	collection, key, userID string
}

// Fake is the in-memory econ.NK.
type Fake struct {
	mu sync.Mutex

	objects     map[objectID]*Object
	wallets     map[string]map[string]int64
	ledger      []*LedgerItem
	ledgerSeq   int
	boards      map[string]map[string]*LeaderboardRecord
	purchases   map[string]purchaseFixture
	purchaseLog []PurchaseCall

	calls    map[string]int
	failures map[string]*failure

	// Now is the clock for create/update times; default time.Now.
	Now func() time.Time
	// OnCall, when set, runs before every NK method (outside the lock) with
	// the method name. Tests use it to interleave a concurrent caller between
	// a read and a write.
	OnCall func(method string)
}

var _ econ.NK = (*Fake)(nil)

// New returns an empty Fake.
func New() *Fake {
	return &Fake{
		objects:   make(map[objectID]*Object),
		wallets:   make(map[string]map[string]int64),
		boards:    make(map[string]map[string]*LeaderboardRecord),
		purchases: make(map[string]purchaseFixture),
		calls:     make(map[string]int),
		failures:  make(map[string]*failure),
		Now:       time.Now,
	}
}

// FailOn makes the next times calls of method fail with err before doing
// anything (times < 0: every call until ClearFailures). The call still
// counts in Calls.
func (f *Fake) FailOn(method string, err error, times int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failures[method] = &failure{err: err, remaining: times}
}

// ClearFailures removes every injected failure.
func (f *Fake) ClearFailures() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failures = make(map[string]*failure)
}

// Calls returns how many times method was called (failed calls included).
func (f *Fake) Calls(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[method]
}

// enter runs the OnCall hook, then takes the lock, counts the call and
// consumes an injected failure. On a nil return the caller holds f.mu.
func (f *Fake) enter(method string) error {
	if hook := f.hook(); hook != nil {
		hook(method)
	}
	f.mu.Lock()
	f.calls[method]++
	if fl, ok := f.failures[method]; ok && fl.remaining != 0 {
		if fl.remaining > 0 {
			fl.remaining--
		}
		f.mu.Unlock()
		return fl.err
	}
	return nil
}

func (f *Fake) hook() func(string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.OnCall
}

func (f *Fake) now() time.Time {
	if f.Now == nil {
		return time.Now()
	}
	return f.Now()
}

func normOwner(userID string) string {
	if userID == SystemUserID {
		return ""
	}
	return userID
}

func versionOf(value string) string {
	sum := md5.Sum([]byte(value))
	return hex.EncodeToString(sum[:])
}

func (o *Object) toAPI() *api.StorageObject {
	owner := o.UserID
	if owner == "" {
		owner = SystemUserID
	}
	return &api.StorageObject{
		Collection:      o.Collection,
		Key:             o.Key,
		UserId:          owner,
		Value:           o.Value,
		Version:         o.Version,
		PermissionRead:  int32(o.PermissionRead),
		PermissionWrite: int32(o.PermissionWrite),
		CreateTime:      timestamppb.New(time.Unix(o.CreateTime, 0)),
		UpdateTime:      timestamppb.New(time.Unix(o.UpdateTime, 0)),
	}
}

// --- seeding and inspection helpers (no hook, no counter, no failure) ---

// Put stores an object unconditionally (seeding) and returns its version.
func (f *Fake) Put(collection, key, userID, value string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	o := f.applyWriteLocked(&runtime.StorageWrite{Collection: collection, Key: key, UserID: userID, Value: value}, f.now().Unix())
	return o.Version
}

// Get returns a copy of the stored object.
func (f *Fake) Get(collection, key, userID string) (Object, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.objects[objectID{collection, key, normOwner(userID)}]
	if !ok {
		return Object{}, false
	}
	return *o, true
}

// Objects returns copies of every object in collection, sorted by key then
// owner.
func (f *Fake) Objects(collection string) []Object {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Object
	for _, o := range f.sortedLocked(collection, nil) {
		out = append(out, *o)
	}
	return out
}

// SetWallet replaces a user's wallet (seeding; no ledger item).
func (f *Fake) SetWallet(userID string, wallet map[string]int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := make(map[string]int64, len(wallet))
	for k, v := range wallet {
		w[k] = v
	}
	f.wallets[userID] = w
}

// Wallet returns a copy of a user's wallet.
func (f *Fake) Wallet(userID string) map[string]int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return copyWallet(f.wallets[userID])
}

// Ledger returns a user's ledger items, oldest first.
func (f *Fake) Ledger(userID string) []LedgerItem {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []LedgerItem
	for _, l := range f.ledger {
		if l.UserID == userID {
			out = append(out, *l)
		}
	}
	return out
}

// Leaderboard returns an owner's record on a board.
func (f *Fake) Leaderboard(id, ownerID string) (LeaderboardRecord, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.boards[id][ownerID]
	if !ok {
		return LeaderboardRecord{}, false
	}
	return *r, true
}

// SetPurchaseFixture registers the response (or error) PurchaseValidateApple
// (store econ.StoreApple) or PurchaseValidateGoogle (econ.StoreGoogle)
// returns for receipt. Fixtures must be synthetic: never a real receipt.
func (f *Fake) SetPurchaseFixture(store, receipt string, resp *api.ValidatePurchaseResponse, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.purchases[store+"\x00"+receipt] = purchaseFixture{resp: resp, err: err}
}

// PurchaseCalls returns every PurchaseValidateApple/Google call in order.
func (f *Fake) PurchaseCalls() []PurchaseCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]PurchaseCall(nil), f.purchaseLog...)
}

// --- storage ---

// StorageRead implements econ.NK.
func (f *Fake) StorageRead(_ context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error) {
	if err := f.enter(MethodStorageRead); err != nil {
		return nil, err
	}
	defer f.mu.Unlock()
	out := make([]*api.StorageObject, 0, len(reads))
	for _, r := range reads {
		if o, ok := f.objects[objectID{r.Collection, r.Key, normOwner(r.UserID)}]; ok {
			out = append(out, o.toAPI())
		}
	}
	return out, nil
}

// StorageWrite implements econ.NK: the batch is all-or-nothing.
func (f *Fake) StorageWrite(_ context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error) {
	if err := f.enter(MethodStorageWrite); err != nil {
		return nil, err
	}
	defer f.mu.Unlock()
	if err := f.checkWritesLocked(writes, nil); err != nil {
		return nil, err
	}
	return f.applyWritesLocked(writes), nil
}

// StorageList implements econ.NK. userID "" lists every owner; any other
// value (SystemUserID for the system user) lists that owner only. Objects
// are ordered by key, then owner; limit <= 0 means 100.
func (f *Fake) StorageList(_ context.Context, _, userID, collection string, limit int, cursor string) ([]*api.StorageObject, string, error) {
	if err := f.enter(MethodStorageList); err != nil {
		return nil, "", err
	}
	defer f.mu.Unlock()
	if limit <= 0 {
		limit = 100
	}
	var owner *string
	if userID != "" {
		o := normOwner(userID)
		owner = &o
	}
	after, err := decodeCursor(cursor)
	if err != nil {
		return nil, "", err
	}
	all := f.sortedLocked(collection, owner)
	var out []*api.StorageObject
	next := ""
	for _, o := range all {
		pos := o.Key + "\x00" + o.UserID
		if after != "" && pos <= after {
			continue
		}
		if len(out) == limit {
			next = encodeCursor(out[len(out)-1].Key + "\x00" + normOwner(out[len(out)-1].UserId))
			break
		}
		out = append(out, o.toAPI())
	}
	return out, next, nil
}

func (f *Fake) sortedLocked(collection string, owner *string) []*Object {
	var all []*Object
	for id, o := range f.objects {
		if id.collection != collection || (owner != nil && id.userID != *owner) {
			continue
		}
		all = append(all, o)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Key != all[j].Key {
			return all[i].Key < all[j].Key
		}
		return all[i].UserID < all[j].UserID
	})
	return all
}

// checkWritesLocked runs every version check of a write/delete batch against
// the current state, without applying anything.
func (f *Fake) checkWritesLocked(writes []*runtime.StorageWrite, deletes []*runtime.StorageDelete) error {
	seen := make(map[objectID]bool, len(writes)+len(deletes))
	for _, w := range writes {
		id := objectID{w.Collection, w.Key, normOwner(w.UserID)}
		if seen[id] {
			return fmt.Errorf("nkfake: object %s/%s/%s written twice in one call", w.Collection, w.Key, w.UserID)
		}
		seen[id] = true
		existing, exists := f.objects[id]
		switch {
		case w.Version == "":
		case w.Version == "*":
			if exists {
				return runtime.ErrStorageRejectedVersion
			}
		default:
			if !exists || existing.Version != w.Version {
				return runtime.ErrStorageRejectedVersion
			}
		}
	}
	for _, d := range deletes {
		id := objectID{d.Collection, d.Key, normOwner(d.UserID)}
		if seen[id] {
			return fmt.Errorf("nkfake: object %s/%s/%s touched twice in one call", d.Collection, d.Key, d.UserID)
		}
		seen[id] = true
		if d.Version == "" {
			continue
		}
		existing, exists := f.objects[id]
		if !exists || existing.Version != d.Version {
			return runtime.ErrStorageRejectedVersion
		}
	}
	return nil
}

func (f *Fake) applyWritesLocked(writes []*runtime.StorageWrite) []*api.StorageObjectAck {
	now := f.now().Unix()
	acks := make([]*api.StorageObjectAck, 0, len(writes))
	for _, w := range writes {
		o := f.applyWriteLocked(w, now)
		owner := o.UserID
		if owner == "" {
			owner = SystemUserID
		}
		acks = append(acks, &api.StorageObjectAck{
			Collection: o.Collection, Key: o.Key, Version: o.Version, UserId: owner,
			CreateTime: timestamppb.New(time.Unix(o.CreateTime, 0)),
			UpdateTime: timestamppb.New(time.Unix(o.UpdateTime, 0)),
		})
	}
	return acks
}

func (f *Fake) applyWriteLocked(w *runtime.StorageWrite, now int64) *Object {
	id := objectID{w.Collection, w.Key, normOwner(w.UserID)}
	created := now
	if existing, ok := f.objects[id]; ok {
		created = existing.CreateTime
	}
	o := &Object{
		Collection: w.Collection, Key: w.Key, UserID: id.userID, Value: w.Value,
		Version: versionOf(w.Value), PermissionRead: w.PermissionRead, PermissionWrite: w.PermissionWrite,
		CreateTime: created, UpdateTime: now,
	}
	f.objects[id] = o
	return o
}

// --- wallet ---

func copyWallet(w map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(w))
	for k, v := range w {
		out[k] = v
	}
	return out
}

// planWalletsLocked computes the result of each wallet update in order
// (later updates of the same user see earlier ones), refusing a negative
// balance, without applying anything.
func (f *Fake) planWalletsLocked(updates []*runtime.WalletUpdate) ([]*runtime.WalletUpdateResult, map[string]map[string]int64, error) {
	pending := make(map[string]map[string]int64)
	results := make([]*runtime.WalletUpdateResult, 0, len(updates))
	for _, u := range updates {
		current, ok := pending[u.UserID]
		if !ok {
			current = copyWallet(f.wallets[u.UserID])
		}
		next := copyWallet(current)
		keys := make([]string, 0, len(u.Changeset))
		for k := range u.Changeset {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			delta := u.Changeset[k]
			if next[k]+delta < 0 {
				return nil, nil, &runtime.WalletNegativeError{UserID: u.UserID, Path: k, Current: next[k], Amount: delta}
			}
			next[k] += delta
		}
		pending[u.UserID] = next
		results = append(results, &runtime.WalletUpdateResult{UserID: u.UserID, Updated: copyWallet(next), Previous: current})
	}
	return results, pending, nil
}

func (f *Fake) commitWalletsLocked(updates []*runtime.WalletUpdate, pending map[string]map[string]int64, updateLedger bool) {
	for user, w := range pending {
		f.wallets[user] = w
	}
	if !updateLedger {
		return
	}
	now := f.now().Unix()
	for _, u := range updates {
		if len(u.Changeset) == 0 {
			continue
		}
		f.ledgerSeq++
		f.ledger = append(f.ledger, &LedgerItem{
			ID:         fmt.Sprintf("ledger-%06d", f.ledgerSeq),
			UserID:     u.UserID,
			CreateTime: now,
			UpdateTime: now,
			Changeset:  copyWallet(u.Changeset),
			Metadata:   copyMeta(u.Metadata),
		})
	}
}

func copyMeta(m map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// WalletUpdate implements econ.NK.
func (f *Fake) WalletUpdate(_ context.Context, userID string, changeset map[string]int64, metadata map[string]interface{}, updateLedger bool) (map[string]int64, map[string]int64, error) {
	if err := f.enter(MethodWalletUpdate); err != nil {
		return nil, nil, err
	}
	defer f.mu.Unlock()
	updates := []*runtime.WalletUpdate{{UserID: userID, Changeset: changeset, Metadata: metadata}}
	results, pending, err := f.planWalletsLocked(updates)
	if err != nil {
		return nil, nil, err
	}
	f.commitWalletsLocked(updates, pending, updateLedger)
	return results[0].Updated, results[0].Previous, nil
}

// WalletLedgerList implements econ.NK: oldest first; limit <= 0 means 100.
func (f *Fake) WalletLedgerList(_ context.Context, userID string, limit int, cursor string) ([]runtime.WalletLedgerItem, string, error) {
	if err := f.enter(MethodWalletLedgerList); err != nil {
		return nil, "", err
	}
	defer f.mu.Unlock()
	if limit <= 0 {
		limit = 100
	}
	after, err := decodeCursor(cursor)
	if err != nil {
		return nil, "", err
	}
	var out []runtime.WalletLedgerItem
	next := ""
	for _, l := range f.ledger {
		if l.UserID != userID || (after != "" && l.ID <= after) {
			continue
		}
		if len(out) == limit {
			next = encodeCursor(out[len(out)-1].GetID())
			break
		}
		copied := *l
		copied.Changeset = copyWallet(l.Changeset)
		copied.Metadata = copyMeta(l.Metadata)
		out = append(out, &copied)
	}
	return out, next, nil
}

// AccountGetId implements econ.NK: every user exists; Wallet is the wallet
// as a JSON object.
func (f *Fake) AccountGetId(_ context.Context, userID string) (*api.Account, error) {
	if err := f.enter(MethodAccountGetId); err != nil {
		return nil, err
	}
	defer f.mu.Unlock()
	raw, _ := json.Marshal(copyWallet(f.wallets[userID]))
	return &api.Account{User: &api.User{Id: userID}, Wallet: string(raw)}, nil
}

// --- multi update ---

// MultiUpdate implements econ.NK: account updates are accepted and ignored;
// storage writes, storage deletes and wallet updates commit together or not
// at all.
func (f *Fake) MultiUpdate(_ context.Context, _ []*runtime.AccountUpdate, storageWrites []*runtime.StorageWrite,
	storageDeletes []*runtime.StorageDelete, walletUpdates []*runtime.WalletUpdate, updateLedger bool,
) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error) {
	if err := f.enter(MethodMultiUpdate); err != nil {
		return nil, nil, err
	}
	defer f.mu.Unlock()
	if err := f.checkWritesLocked(storageWrites, storageDeletes); err != nil {
		return nil, nil, err
	}
	results, pending, err := f.planWalletsLocked(walletUpdates)
	if err != nil {
		return nil, nil, err
	}
	acks := f.applyWritesLocked(storageWrites)
	for _, d := range storageDeletes {
		delete(f.objects, objectID{d.Collection, d.Key, normOwner(d.UserID)})
	}
	f.commitWalletsLocked(walletUpdates, pending, updateLedger)
	return acks, results, nil
}

// --- leaderboard ---

// LeaderboardRecordWrite implements econ.NK with Nakama's "incr" operator
// (the kills board's); rank is 1 + the number of owners with a higher score.
func (f *Fake) LeaderboardRecordWrite(_ context.Context, id, ownerID, username string, score, subscore int64, _ map[string]interface{}, _ *int) (*api.LeaderboardRecord, error) {
	if err := f.enter(MethodLeaderboardRecordWrite); err != nil {
		return nil, err
	}
	defer f.mu.Unlock()
	board, ok := f.boards[id]
	if !ok {
		board = make(map[string]*LeaderboardRecord)
		f.boards[id] = board
	}
	rec, ok := board[ownerID]
	if !ok {
		rec = &LeaderboardRecord{}
		board[ownerID] = rec
	}
	rec.Score += score
	rec.Subscore += subscore
	rank := int64(1)
	for other, r := range board {
		if other != ownerID && r.Score > rec.Score {
			rank++
		}
	}
	return &api.LeaderboardRecord{
		LeaderboardId: id, OwnerId: ownerID, Username: nil, Score: rec.Score, Subscore: rec.Subscore, Rank: rank,
	}, nil
}

// --- purchases ---

func (f *Fake) validate(method, store, userID, receipt string, persist bool) (*api.ValidatePurchaseResponse, error) {
	if err := f.enter(method); err != nil {
		return nil, err
	}
	defer f.mu.Unlock()
	f.purchaseLog = append(f.purchaseLog, PurchaseCall{Store: store, UserID: userID, Receipt: receipt, Persist: persist})
	fx, ok := f.purchases[store+"\x00"+receipt]
	if !ok {
		return nil, ErrNoPurchaseFixture
	}
	return fx.resp, fx.err
}

// PurchaseValidateApple implements econ.NK from fixtures registered with
// SetPurchaseFixture(econ.StoreApple, ...).
func (f *Fake) PurchaseValidateApple(_ context.Context, userID, receipt string, persist bool, _ ...string) (*api.ValidatePurchaseResponse, error) {
	return f.validate(MethodPurchaseValidateApple, econ.StoreApple, userID, receipt, persist)
}

// PurchaseValidateGoogle implements econ.NK from fixtures registered with
// SetPurchaseFixture(econ.StoreGoogle, ...).
func (f *Fake) PurchaseValidateGoogle(_ context.Context, userID, receipt string, persist bool, _ ...struct {
	ClientEmail string
	PrivateKey  string
}) (*api.ValidatePurchaseResponse, error) {
	return f.validate(MethodPurchaseValidateGoogle, econ.StoreGoogle, userID, receipt, persist)
}

// --- cursors ---

func encodeCursor(pos string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(pos))
}

func decodeCursor(cursor string) (string, error) {
	if cursor == "" {
		return "", nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || strings.TrimSpace(string(raw)) == "" {
		return "", fmt.Errorf("nkfake: invalid cursor %q", cursor)
	}
	return string(raw), nil
}
