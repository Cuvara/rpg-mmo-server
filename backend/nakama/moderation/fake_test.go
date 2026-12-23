package moderation

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/duycuong/rpg-mmo/nakama/internal/nkfake"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	methodStorageIndexList = "StorageIndexList"
	methodUsersBan         = "UsersBanId"
	methodUsersUnban       = "UsersUnbanId"
	methodStreamUserList   = "StreamUserList"
	methodSessionDisc      = "SessionDisconnect"
)

func isOwnMethod(method string) bool {
	switch method {
	case methodUsersBan, methodUsersUnban, methodStorageIndexList, methodStreamUserList, methodSessionDisc:
		return true
	}
	return false
}

type fakePresence struct{ user, session string }

func (p fakePresence) GetHidden() bool                   { return false }
func (p fakePresence) GetPersistence() bool              { return false }
func (p fakePresence) GetUsername() string               { return p.user }
func (p fakePresence) GetStatus() string                 { return "" }
func (p fakePresence) GetReason() runtime.PresenceReason { return runtime.PresenceReasonUnknown }
func (p fakePresence) GetUserId() string                 { return p.user }
func (p fakePresence) GetSessionId() string              { return p.session }
func (p fakePresence) GetNodeId() string                 { return "node" }

type fakeFailure struct {
	err       error
	remaining int
}

// fakeStore extends nkfake without changing the shared fake's contract.
type fakeStore struct {
	*nkfake.Fake
	mu       sync.Mutex
	banned   map[string]bool
	calls    map[string]int
	failures map[string]*fakeFailure
	// sessions maps a user id to the session ids listed on the notification
	// stream; disconnected records the SessionDisconnect calls in order.
	sessions     map[string][]string
	disconnected []string
	listArgs     []string
}

var _ Store = (*fakeStore)(nil)

func newFakeStore() *fakeStore {
	return &fakeStore{Fake: nkfake.New(), banned: make(map[string]bool), calls: make(map[string]int), failures: make(map[string]*fakeFailure), sessions: make(map[string][]string)}
}

func (f *fakeStore) FailOn(method string, err error, times int) {
	if !isOwnMethod(method) {
		f.Fake.FailOn(method, err, times)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failures[method] = &fakeFailure{err, times}
}

func (f *fakeStore) Calls(method string) int {
	if !isOwnMethod(method) {
		return f.Fake.Calls(method)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[method]
}

func (f *fakeStore) enterLocked(method string) error {
	f.calls[method]++
	if failure := f.failures[method]; failure != nil && failure.remaining != 0 {
		if failure.remaining > 0 {
			failure.remaining--
		}
		return failure.err
	}
	return nil
}

func (f *fakeStore) UsersBanId(_ context.Context, users []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enterLocked(methodUsersBan); err != nil {
		return err
	}
	for _, user := range users {
		f.banned[user] = true
	}
	return nil
}

func (f *fakeStore) UsersUnbanId(_ context.Context, users []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enterLocked(methodUsersUnban); err != nil {
		return err
	}
	for _, user := range users {
		delete(f.banned, user)
	}
	return nil
}

// StreamUserList lists the seeded sessions of the stream subject. It records
// the arguments it was called with so a test can check the stream selection.
func (f *fakeStore) StreamUserList(mode uint8, subject, subcontext, label string, includeHidden, includeNotHidden bool) ([]runtime.Presence, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enterLocked(methodStreamUserList); err != nil {
		return nil, err
	}
	f.listArgs = append(f.listArgs, fmt.Sprintf("%d|%s|%s|%s|%t|%t", mode, subject, subcontext, label, includeHidden, includeNotHidden))
	var out []runtime.Presence
	for _, session := range f.sessions[subject] {
		out = append(out, fakePresence{user: subject, session: session})
	}
	return out, nil
}

func (f *fakeStore) SessionDisconnect(_ context.Context, sessionID string, _ ...runtime.PresenceReason) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enterLocked(methodSessionDisc); err != nil {
		return err
	}
	f.disconnected = append(f.disconnected, sessionID)
	return nil
}

// seedSessions registers the sessions a user has on the notification stream.
func (f *fakeStore) seedSessions(user string, sessions ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions[user] = sessions
}

func (f *fakeStore) disconnectedSessions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.disconnected...)
}

func (f *fakeStore) isNativeBanned(user string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.banned[user]
}

func (f *fakeStore) StorageIndexList(_ context.Context, _, indexName, query string, limit int, order []string, cursor string) (*api.StorageObjects, string, error) {
	f.mu.Lock()
	err := f.enterLocked(methodStorageIndexList)
	f.mu.Unlock()
	if err != nil {
		return nil, "", err
	}
	var collection string
	switch {
	case strings.HasPrefix(indexName, eventIndexPrefix):
		collection = Collection(strings.TrimPrefix(indexName, eventIndexPrefix), EventCollection)
	case indexName == AccountEventIndex:
		collection = AccountEventCollection
	case indexName == AccountBanUntilIndex:
		collection = AccountRecordCollection
	default:
		return nil, "", fmt.Errorf("unknown test index %q", indexName)
	}
	objects := make([]*api.StorageObject, 0)
	for _, object := range f.Objects(collection) {
		var value map[string]interface{}
		if err := json.Unmarshal([]byte(object.Value), &value); err != nil {
			return nil, "", err
		}
		matches, err := matchesIndexQuery(value, query)
		if err != nil {
			return nil, "", err
		}
		if !matches {
			continue
		}
		owner := object.UserID
		if owner == "" {
			owner = SystemUserID
		}
		objects = append(objects, &api.StorageObject{
			Collection: object.Collection, Key: object.Key, UserId: owner, Value: object.Value, Version: object.Version,
			PermissionRead: int32(object.PermissionRead), PermissionWrite: int32(object.PermissionWrite),
			CreateTime: timestamppb.New(f.Now()), UpdateTime: timestamppb.New(f.Now()),
		})
	}
	if len(order) > 0 {
		field := strings.TrimPrefix(strings.TrimPrefix(order[0], "-"), "value.")
		descending := strings.HasPrefix(order[0], "-")
		sort.Slice(objects, func(i, j int) bool {
			var a, b map[string]interface{}
			_ = json.Unmarshal([]byte(objects[i].Value), &a)
			_ = json.Unmarshal([]byte(objects[j].Value), &b)
			left, right := a[field], b[field]
			less := objects[i].Key < objects[j].Key
			if l, ok := left.(float64); ok {
				if r, ok := right.(float64); ok && l != r {
					less = l < r
				}
			}
			if descending {
				return !less && objects[i].Key != objects[j].Key
			}
			return less
		})
	}
	start := 0
	if cursor != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return nil, "", err
		}
		start, err = strconv.Atoi(string(decoded))
		if err != nil || start < 0 || start > len(objects) {
			return nil, "", fmt.Errorf("invalid test cursor")
		}
	}
	if limit <= 0 {
		limit = 100
	}
	end := start + limit
	next := ""
	if end < len(objects) {
		next = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(end)))
	} else {
		end = len(objects)
	}
	return &api.StorageObjects{Objects: objects[start:end]}, next, nil
}

func matchesIndexQuery(value map[string]interface{}, query string) (bool, error) {
	for _, term := range strings.Fields(query) {
		if term == "*" {
			continue
		}
		parts := strings.SplitN(strings.TrimPrefix(term, "+"), ":", 2)
		if len(parts) != 2 {
			return false, fmt.Errorf("unsupported test query %q", query)
		}
		field, predicate := strings.TrimPrefix(parts[0], "value."), parts[1]
		actual, ok := value[field]
		if !ok {
			return false, nil
		}
		switch v := actual.(type) {
		case float64:
			op := "="
			for _, candidate := range []string{">=", "<=", ">", "<"} {
				if strings.HasPrefix(predicate, candidate) {
					op = candidate
					predicate = strings.TrimPrefix(predicate, candidate)
					break
				}
			}
			wanted, err := strconv.ParseFloat(predicate, 64)
			if err != nil {
				return false, err
			}
			matches := (op == "=" && v == wanted) || (op == ">=" && v >= wanted) || (op == "<=" && v <= wanted) || (op == ">" && v > wanted) || (op == "<" && v < wanted)
			if !matches {
				return false, nil
			}
		case bool:
			if strconv.FormatBool(v) != predicate {
				return false, nil
			}
		case string:
			if v != strings.Trim(predicate, `"`) {
				return false, nil
			}
		default:
			return false, fmt.Errorf("unsupported test index field %q", field)
		}
	}
	return true, nil
}

// markNativeBanned records a native ban without counting an API call (seeding).
func (f *fakeStore) markNativeBanned(user string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.banned[user] = true
}
