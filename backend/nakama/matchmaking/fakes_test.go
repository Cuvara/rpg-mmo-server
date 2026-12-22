package matchmaking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/social"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

// noopLogger implements runtime.Logger and discards everything.
type noopLogger struct{}

func (noopLogger) Debug(string, ...interface{})                       {}
func (noopLogger) Info(string, ...interface{})                        {}
func (noopLogger) Warn(string, ...interface{})                        {}
func (noopLogger) Error(string, ...interface{})                       {}
func (l noopLogger) WithField(string, interface{}) runtime.Logger     { return l }
func (l noopLogger) WithFields(map[string]interface{}) runtime.Logger { return l }
func (noopLogger) Fields() map[string]interface{}                     { return nil }

// errVersionConflict is the shape Nakama returns when a storage write's
// version check fails; the exact text is Nakama's.
var errVersionConflict = errors.New("Storage write rejected - version check failed.")

// errStorage is a canned non-conflict storage failure.
var errStorage = errors.New("storage unavailable")

// fixedNow is a deterministic clock for tests.
func fixedNow() time.Time { return time.Unix(1_700_000_000, 0).UTC() }

// record is one stored object plus its optimistic-concurrency version.
type record struct {
	value           string
	version         string
	permissionRead  int
	permissionWrite int
}

// memStore is an in-memory Nakama storage engine and notification sink. It
// implements nakamaAPI. It reproduces the behaviour the matchmaking logic
// depends on for correctness: optimistic concurrency on write and delete
// versions, checked for every object of a batch before any is applied, with
// the whole batch rejected if any check fails.
//
// Version semantics, matching Nakama:
//
//	""      unconditional upsert / delete
//	"*"     create-only: the object must NOT exist
//	"<v>"   the object must exist at exactly version <v>
//
// An object is identified by collection, key and owner user id. memStore is
// safe for concurrent use.
type memStore struct {
	mu      sync.Mutex
	objects map[string]*record
	seq     int
	sent    []*runtime.NotificationSend

	readCalls  int
	multiCalls int

	// readErr makes StorageRead fail. writeErr makes StorageWrite,
	// StorageDelete and MultiUpdate fail before any version check (an outage,
	// not a conflict). notifyErr makes NotificationsSend fail.
	readErr   error
	writeErr  error
	notifyErr error
}

var _ nakamaAPI = (*memStore)(nil)

func newMemStore() *memStore {
	return &memStore{objects: make(map[string]*record)}
}

func objKey(collection, key, userID string) string {
	return collection + "/" + key + "/" + userID
}

// put writes unconditionally, for seeding, and returns the new version.
func (m *memStore) put(collection, key, userID, value string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.putLocked(collection, key, userID, value, 0, 0)
}

func (m *memStore) putLocked(collection, key, userID, value string, permRead, permWrite int) string {
	m.seq++
	version := fmt.Sprintf("v%d", m.seq)
	m.objects[objKey(collection, key, userID)] = &record{
		value:           value,
		version:         version,
		permissionRead:  permRead,
		permissionWrite: permWrite,
	}
	return version
}

// get returns a copy of a stored object.
func (m *memStore) get(collection, key, userID string) (*record, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.objects[objKey(collection, key, userID)]
	if !ok {
		return nil, false
	}
	copied := *r
	return &copied, true
}

// count returns how many objects the store holds.
func (m *memStore) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.objects)
}

// notifications returns a copy of every notification sent so far, in order.
func (m *memStore) notifications() []*runtime.NotificationSend {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*runtime.NotificationSend(nil), m.sent...)
}

func (m *memStore) StorageRead(_ context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readErr != nil {
		return nil, m.readErr
	}
	m.readCalls++
	out := make([]*api.StorageObject, 0, len(reads))
	for _, r := range reads {
		if rec, ok := m.objects[objKey(r.Collection, r.Key, r.UserID)]; ok {
			out = append(out, &api.StorageObject{
				Collection: r.Collection,
				Key:        r.Key,
				UserId:     r.UserID,
				Value:      rec.value,
				Version:    rec.version,
			})
		}
	}
	return out, nil
}

// checkVersionLocked reports whether a write or delete at the given version is
// allowed against the current state.
func (m *memStore) checkVersionLocked(collection, key, userID, version string) error {
	rec, exists := m.objects[objKey(collection, key, userID)]
	switch {
	case version == "":
		return nil // unconditional
	case version == "*":
		if exists {
			return fmt.Errorf("%s/%s already exists: %w", collection, key, errVersionConflict)
		}
		return nil
	case !exists:
		return fmt.Errorf("%s/%s does not exist: %w", collection, key, errVersionConflict)
	case rec.version != version:
		return fmt.Errorf("%s/%s is at %s not %s: %w", collection, key, rec.version, version, errVersionConflict)
	}
	return nil
}

// applyLocked checks every write and delete, then applies them all, or none.
func (m *memStore) applyLocked(writes []*runtime.StorageWrite, deletes []*runtime.StorageDelete) ([]*api.StorageObjectAck, error) {
	if m.writeErr != nil {
		return nil, m.writeErr
	}
	for _, w := range writes {
		if err := m.checkVersionLocked(w.Collection, w.Key, w.UserID, w.Version); err != nil {
			return nil, err
		}
	}
	for _, d := range deletes {
		if err := m.checkVersionLocked(d.Collection, d.Key, d.UserID, d.Version); err != nil {
			return nil, err
		}
	}
	acks := make([]*api.StorageObjectAck, 0, len(writes))
	for _, w := range writes {
		version := m.putLocked(w.Collection, w.Key, w.UserID, w.Value, w.PermissionRead, w.PermissionWrite)
		acks = append(acks, &api.StorageObjectAck{
			Collection: w.Collection, Key: w.Key, UserId: w.UserID, Version: version,
		})
	}
	for _, d := range deletes {
		delete(m.objects, objKey(d.Collection, d.Key, d.UserID))
	}
	return acks, nil
}

func (m *memStore) StorageWrite(_ context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.applyLocked(writes, nil)
}

func (m *memStore) StorageDelete(_ context.Context, deletes []*runtime.StorageDelete) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := m.applyLocked(nil, deletes)
	return err
}

// MultiUpdate applies every storage write and delete atomically: all version
// checks first, then all mutations, and nothing at all on failure.
func (m *memStore) MultiUpdate(_ context.Context, _ []*runtime.AccountUpdate, writes []*runtime.StorageWrite,
	deletes []*runtime.StorageDelete, _ []*runtime.WalletUpdate, _ bool,
) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.multiCalls++
	acks, err := m.applyLocked(writes, deletes)
	if err != nil {
		return nil, nil, err
	}
	return acks, nil, nil
}

// NotificationsSend records the notifications. It stores copies, so a caller
// that reuses a slice cannot change what the test reads.
func (m *memStore) NotificationsSend(_ context.Context, notifications []*runtime.NotificationSend) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.notifyErr != nil {
		return m.notifyErr
	}
	for _, n := range notifications {
		copied := *n
		m.sent = append(m.sent, &copied)
	}
	return nil
}

// fakePresence implements runtime.Presence.
type fakePresence struct {
	userID    string
	sessionID string
	nodeID    string
	username  string
}

var _ runtime.Presence = (*fakePresence)(nil)

func (p *fakePresence) GetUserId() string                 { return p.userID }
func (p *fakePresence) GetSessionId() string              { return p.sessionID }
func (p *fakePresence) GetNodeId() string                 { return p.nodeID }
func (p *fakePresence) GetHidden() bool                   { return false }
func (p *fakePresence) GetPersistence() bool              { return false }
func (p *fakePresence) GetUsername() string               { return p.username }
func (p *fakePresence) GetStatus() string                 { return "" }
func (p *fakePresence) GetReason() runtime.PresenceReason { return runtime.PresenceReasonUnknown }

// fakeEntry implements runtime.MatchmakerEntry. Like Nakama's own entry it
// reports an empty party id, because Nakama parties are off. Numeric
// properties are float64, the type Nakama delivers.
type fakeEntry struct {
	presence   *fakePresence
	ticket     string
	properties map[string]interface{}
	createTime int64
}

var _ runtime.MatchmakerEntry = (*fakeEntry)(nil)

// newFakeEntry builds a matchmaker entry for userID. props is copied.
func newFakeEntry(userID, ticket string, createTime int64, props map[string]interface{}) *fakeEntry {
	copied := make(map[string]interface{}, len(props))
	for k, v := range props {
		copied[k] = v
	}
	return &fakeEntry{
		presence:   &fakePresence{userID: userID, sessionID: "s-" + userID, nodeID: "node", username: userID},
		ticket:     ticket,
		properties: copied,
		createTime: createTime,
	}
}

func (e *fakeEntry) GetPresence() runtime.Presence         { return e.presence }
func (e *fakeEntry) GetTicket() string                     { return e.ticket }
func (e *fakeEntry) GetProperties() map[string]interface{} { return e.properties }
func (e *fakeEntry) GetPartyId() string                    { return "" }
func (e *fakeEntry) GetCreateTime() int64                  { return e.createTime }

// testEnv is the runtime environment of the tests: GAMES allows the default
// game and "zeta".
func testEnv() map[string]string {
	return map[string]string{gamectx.EnvGames: "cuvara,zeta"}
}

// sessionCtx mimics an authenticated client-session invocation in game.
func sessionCtx(userID, game string) context.Context {
	ctx := context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, userID)
	ctx = context.WithValue(ctx, runtime.RUNTIME_CTX_SESSION_ID, "s-"+userID)
	ctx = context.WithValue(ctx, runtime.RUNTIME_CTX_VARS, map[string]string{gamectx.VarGame: game})
	return context.WithValue(ctx, runtime.RUNTIME_CTX_ENV, testEnv())
}

// serverCtx mimics a runtime.http_key (gateway) invocation: no session markers.
// A nil env selects testEnv.
func serverCtx(env map[string]string) context.Context {
	if env == nil {
		env = testEnv()
	}
	return context.WithValue(context.Background(), runtime.RUNTIME_CTX_ENV, env)
}

// seedParty writes a system-owned party record under game's party collection
// and returns its storage version.
func seedParty(t *testing.T, store *memStore, game string, party *social.Party) string {
	t.Helper()
	value, err := json.Marshal(party)
	if err != nil {
		t.Fatalf("marshal party: %v", err)
	}
	return store.put(gamectx.Scoped(game, social.PartyCollection), party.ID, "", string(value))
}

// fakeNK adapts memStore to runtime.NakamaModule so the hook and RPC methods,
// which take the full module, can run in tests. Only the nakamaAPI methods are
// forwarded; any other method hits the nil embedded module and panics, which
// means the code under test called a method this package does not expect.
type fakeNK struct {
	runtime.NakamaModule
	store *memStore
}

func newFakeNK(store *memStore) *fakeNK { return &fakeNK{store: store} }

func (f *fakeNK) StorageRead(ctx context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error) {
	return f.store.StorageRead(ctx, reads)
}

func (f *fakeNK) StorageWrite(ctx context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error) {
	return f.store.StorageWrite(ctx, writes)
}

func (f *fakeNK) StorageDelete(ctx context.Context, deletes []*runtime.StorageDelete) error {
	return f.store.StorageDelete(ctx, deletes)
}

func (f *fakeNK) MultiUpdate(ctx context.Context, accountUpdates []*runtime.AccountUpdate, storageWrites []*runtime.StorageWrite,
	storageDeletes []*runtime.StorageDelete, walletUpdates []*runtime.WalletUpdate, updateLedger bool,
) ([]*api.StorageObjectAck, []*runtime.WalletUpdateResult, error) {
	return f.store.MultiUpdate(ctx, accountUpdates, storageWrites, storageDeletes, walletUpdates, updateLedger)
}

func (f *fakeNK) NotificationsSend(ctx context.Context, notifications []*runtime.NotificationSend) error {
	return f.store.NotificationsSend(ctx, notifications)
}
