package friends

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

const (
	alice = "00000000-0000-0000-0000-000000000001"
	bob   = "00000000-0000-0000-0000-000000000002"
	carol = "00000000-0000-0000-0000-000000000003"
)

type fakeKey struct{ collection, owner, key string }

// fakeStore owns its storage and exercises Nakama's atomic version semantics.
// Counters and failure controls are read/set only while no operation is running.
type fakeStore struct {
	mu                                              sync.Mutex
	objects                                         map[fakeKey]*api.StorageObject
	users                                           map[string]*api.User
	notifications                                   []*runtime.NotificationSend
	revision                                        int
	updates                                         int
	lookups                                         int
	readErr, listErr, updateErr, userErr, notifyErr error
	conflicts                                       int
}

func newFake() *fakeStore {
	return &fakeStore{objects: make(map[fakeKey]*api.StorageObject), users: map[string]*api.User{
		alice: {Id: alice, Username: "Alice"}, bob: {Id: bob, Username: "Bob"}, carol: {Id: carol, Username: "Carol"},
	}}
}
func copyObject(o *api.StorageObject) *api.StorageObject {
	return &api.StorageObject{Collection: o.Collection, UserId: o.UserId, Key: o.Key, Value: o.Value, Version: o.Version, PermissionRead: o.PermissionRead, PermissionWrite: o.PermissionWrite}
}
func (f *fakeStore) StorageRead(_ context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readErr != nil {
		return nil, f.readErr
	}
	objects := make([]*api.StorageObject, 0)
	for _, r := range reads {
		if o := f.objects[fakeKey{r.Collection, r.UserID, r.Key}]; o != nil {
			objects = append(objects, copyObject(o))
		}
	}
	return objects, nil
}
func (f *fakeStore) StorageList(_ context.Context, caller, owner, collection string, limit int, cursor string) ([]*api.StorageObject, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, "", f.listErr
	}
	if caller != "" || owner == "" {
		return nil, "", errors.New("expected server list with explicit owner")
	}
	offset := 0
	if cursor != "" {
		prefix := collection + ":" + owner + ":"
		if len(cursor) <= len(prefix) || cursor[:len(prefix)] != prefix {
			return nil, "", errors.New("invalid cursor scope")
		}
		n, err := strconv.Atoi(cursor[len(prefix):])
		if err != nil || n < 0 {
			return nil, "", errors.New("invalid cursor")
		}
		offset = n
	}
	keys := make([]string, 0)
	for k := range f.objects {
		if k.collection == collection && k.owner == owner {
			keys = append(keys, k.key)
		}
	}
	sort.Strings(keys)
	if offset > len(keys) {
		return nil, "", errors.New("invalid cursor offset")
	}
	end := offset + limit
	if end > len(keys) {
		end = len(keys)
	}
	objects := make([]*api.StorageObject, 0, end-offset)
	for _, k := range keys[offset:end] {
		objects = append(objects, copyObject(f.objects[fakeKey{collection, owner, k}]))
	}
	next := ""
	if end < len(keys) {
		next = fmt.Sprintf("%s:%s:%d", collection, owner, end)
	}
	return objects, next, nil
}
func (f *fakeStore) MultiUpdate(_ context.Context, accounts []*runtime.AccountUpdate, writes []*runtime.StorageWrite, deletes []*runtime.StorageDelete, wallets []*runtime.WalletUpdate, ledger bool) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates++
	if len(accounts)+len(wallets) != 0 || ledger {
		return nil, nil, errors.New("unexpected account or wallet update")
	}
	if f.updateErr != nil {
		return nil, nil, f.updateErr
	}
	if f.conflicts > 0 {
		f.conflicts--
		return nil, nil, runtime.ErrStorageRejectedVersion
	}
	for _, w := range writes {
		o := f.objects[fakeKey{w.Collection, w.UserID, w.Key}]
		if (w.Version == "*" && o != nil) || (w.Version != "" && w.Version != "*" && (o == nil || o.Version != w.Version)) {
			return nil, nil, runtime.ErrStorageRejectedVersion
		}
		if w.PermissionRead != 1 || w.PermissionWrite != 0 {
			return nil, nil, errors.New("unsafe friendship permissions")
		}
	}
	for _, d := range deletes {
		o := f.objects[fakeKey{d.Collection, d.UserID, d.Key}]
		if d.Version == "" || o == nil || o.Version != d.Version {
			return nil, nil, runtime.ErrStorageRejectedVersion
		}
	}
	acks := make([]*api.StorageObjectAck, 0, len(writes))
	for _, w := range writes {
		f.revision++
		version := strconv.Itoa(f.revision)
		f.objects[fakeKey{w.Collection, w.UserID, w.Key}] = &api.StorageObject{Collection: w.Collection, UserId: w.UserID, Key: w.Key, Value: w.Value, Version: version, PermissionRead: int32(w.PermissionRead), PermissionWrite: int32(w.PermissionWrite)}
		acks = append(acks, &api.StorageObjectAck{Collection: w.Collection, UserId: w.UserID, Key: w.Key, Version: version})
	}
	for _, d := range deletes {
		delete(f.objects, fakeKey{d.Collection, d.UserID, d.Key})
	}
	return acks, nil, nil
}
func (f *fakeStore) UsersGetId(_ context.Context, ids, _ []string) ([]*api.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups++
	if f.userErr != nil {
		return nil, f.userErr
	}
	result := make([]*api.User, 0, len(ids))
	for _, id := range ids {
		if u := f.users[id]; u != nil {
			result = append(result, &api.User{Id: u.Id, Username: u.Username})
		}
	}
	return result, nil
}
func (f *fakeStore) NotificationsSend(_ context.Context, notifications []*runtime.NotificationSend) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.notifyErr != nil {
		return f.notifyErr
	}
	for _, n := range notifications {
		content := make(map[string]interface{}, len(n.Content))
		for k, v := range n.Content {
			content[k] = v
		}
		f.notifications = append(f.notifications, &runtime.NotificationSend{UserID: n.UserID, Subject: n.Subject, Content: content, Code: n.Code, Sender: n.Sender, Persistent: n.Persistent})
	}
	return nil
}

// Embedding the runtime interface only adapts exported RPC signatures. Every
// Store method has an explicit implementation, so no runtime behavior is used.
type fakeModule struct {
	runtime.NakamaModule
	*fakeStore
}

func (m *fakeModule) StorageRead(ctx context.Context, r []*runtime.StorageRead) ([]*api.StorageObject, error) {
	return m.fakeStore.StorageRead(ctx, r)
}
func (m *fakeModule) StorageList(ctx context.Context, a, b, c string, n int, cur string) ([]*api.StorageObject, string, error) {
	return m.fakeStore.StorageList(ctx, a, b, c, n, cur)
}
func (m *fakeModule) MultiUpdate(ctx context.Context, a []*runtime.AccountUpdate, w []*runtime.StorageWrite, d []*runtime.StorageDelete, v []*runtime.WalletUpdate, l bool) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error) {
	return m.fakeStore.MultiUpdate(ctx, a, w, d, v, l)
}
func (m *fakeModule) UsersGetId(ctx context.Context, a, b []string) ([]*api.User, error) {
	return m.fakeStore.UsersGetId(ctx, a, b)
}
func (m *fakeModule) NotificationsSend(ctx context.Context, n []*runtime.NotificationSend) error {
	return m.fakeStore.NotificationsSend(ctx, n)
}

var _ Store = (*fakeStore)(nil)
var _ runtime.NakamaModule = (*fakeModule)(nil)
