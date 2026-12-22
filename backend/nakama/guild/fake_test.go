package guild

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
	"google.golang.org/protobuf/types/known/wrapperspb"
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

// Errors the fake returns. The texts follow Nakama's.
var (
	errFakeGroupNameTaken = errors.New("group name is in use")
	errFakeGroupFull      = errors.New("group is full")
	errFakeGroupNotFound  = errors.New("group not found")
	errFakeNotPermitted   = errors.New("user does not have permission")
	errFakeLastSuperadmin = errors.New("user is the last superadmin and cannot leave a group with other members")
	errFakeBadCursor      = errors.New("invalid cursor")
	errFakeBadLimit       = errors.New("invalid limit")
	// errFakeStorage is a canned non-conflict storage failure for failOn.
	errFakeStorage = errors.New("storage unavailable")
)

// fakeUser is one user of a fake group.
type fakeUser struct {
	id    string
	state int
}

// fakeGroup is a group with its users in join order.
type fakeGroup struct {
	group *api.Group
	users []*fakeUser
}

func (g *fakeGroup) find(userID string) *fakeUser {
	for _, u := range g.users {
		if u.id == userID {
			return u
		}
	}
	return nil
}

// memberCount counts users that are members (state 0..2), not join requests.
func (g *fakeGroup) memberCount() int {
	n := 0
	for _, u := range g.users {
		if u.state <= 2 {
			n++
		}
	}
	return n
}

func (g *fakeGroup) syncEdgeCount() { g.group.EdgeCount = int32(g.memberCount()) }

// fakeObject is one stored object.
type fakeObject struct {
	value           string
	version         string
	permissionRead  int
	permissionWrite int
}

// failure is an injected error for one method.
type failure struct {
	err   error
	times int // calls left that fail; negative means every call fails
}

// fakeNK is an in-memory runtime.NakamaModule for the guild package. It embeds
// a nil runtime.NakamaModule on purpose: a method the package is not meant to
// call panics, so a stray call fails the test loudly.
//
// It follows Nakama where the package depends on the behaviour:
//
//   - Storage objects are keyed (collection, owner, key) and carry a version.
//     Version "" writes unconditionally, "*" is create-only, any other value
//     must equal the stored version, else the call returns
//     runtime.ErrStorageRejectedVersion. StorageWrite is all or nothing.
//   - Group names are unique. The creator becomes SUPERADMIN, added users
//     become MEMBER, max_count is enforced on add. Metadata is a JSON string.
//   - Promote and demote move a user one step and only act on a user who ranks
//     below the caller (a larger state value); promoting a SUPERADMIN or
//     demoting a MEMBER is a no-op. Kick follows the same rank rule.
//   - Lists page with an opaque cursor and honour the state filter.
//
// It does NOT verify Nakama's exact permission errors or its handling of a
// last superadmin leaving: those are the fake's best reading of Nakama (ADR-37
// evidence section 9 lists the real-server check as open).
type fakeNK struct {
	runtime.NakamaModule

	mu      sync.Mutex
	storage map[string]*fakeObject
	groups  map[string]*fakeGroup
	order   []string // group ids in creation order
	seq     int
	verSeq  int

	notifications []*runtime.NotificationSend

	failures map[string]*failure
	calls    map[string]int
}

func newFakeNK() *fakeNK {
	return &fakeNK{
		storage:  make(map[string]*fakeObject),
		groups:   make(map[string]*fakeGroup),
		failures: make(map[string]*failure),
		calls:    make(map[string]int),
	}
}

// failOn makes the next times calls of method return err. A negative times
// fails every call. It replaces an earlier failOn of the same method.
func (f *fakeNK) failOn(method string, err error, times int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failures[method] = &failure{err: err, times: times}
}

// callCount returns how many times method was called, failed calls included.
func (f *fakeNK) callCount(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[method]
}

// enter counts a call and returns the injected failure, if any. The caller
// holds f.mu.
func (f *fakeNK) enter(method string) error {
	f.calls[method]++
	fl := f.failures[method]
	if fl == nil || fl.times == 0 {
		return nil
	}
	if fl.times > 0 {
		fl.times--
	}
	return fl.err
}

func storageKey(collection, userID, key string) string {
	return collection + "\x00" + userID + "\x00" + key
}

func (f *fakeNK) nextVersion() string {
	f.verSeq++
	return "v" + strconv.Itoa(f.verSeq)
}

// storageValue returns the stored value for tests; ok is false when absent.
func (f *fakeNK) storageValue(collection, userID, key string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.storage[storageKey(collection, userID, key)]
	if !ok {
		return "", false
	}
	return o.value, true
}

// addRawGroup inserts a group with a raw metadata string, bypassing GroupCreate.
// Tests use it for a group with no metadata or with a foreign game.
func (f *fakeNK) addRawGroup(name, metadata string, creatorID string) *api.Group {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.insertGroupLocked(name, metadata, creatorID, DefaultMaxMembers)
}

func (f *fakeNK) insertGroupLocked(name, metadata, creatorID string, maxCount int) *api.Group {
	f.seq++
	id := fmt.Sprintf("00000000-0000-4000-8000-%012d", f.seq)
	g := &api.Group{
		Id:        id,
		CreatorId: creatorID,
		Name:      name,
		Metadata:  metadata,
		Open:      wrapperspb.Bool(false),
		MaxCount:  int32(maxCount),
	}
	fg := &fakeGroup{group: g}
	if creatorID != "" {
		fg.users = append(fg.users, &fakeUser{id: creatorID, state: int(api.GroupUserList_GroupUser_SUPERADMIN)})
	}
	fg.syncEdgeCount()
	f.groups[id] = fg
	f.order = append(f.order, id)
	return g
}

// ---- groups ----

func (f *fakeNK) GroupCreate(ctx context.Context, userID, name, creatorID, langTag, description, avatarUrl string, open bool, metadata map[string]interface{}, maxCount int) (*api.Group, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("GroupCreate"); err != nil {
		return nil, err
	}
	if name == "" {
		return nil, errors.New("group name must not be empty")
	}
	for _, g := range f.groups {
		if g.group.GetName() == name {
			return nil, errFakeGroupNameTaken
		}
	}
	meta := ""
	if metadata != nil {
		b, err := json.Marshal(metadata)
		if err != nil {
			return nil, err
		}
		meta = string(b)
	}
	if maxCount <= 0 {
		maxCount = DefaultMaxMembers
	}
	g := f.insertGroupLocked(name, meta, creatorID, maxCount)
	g.Open = wrapperspb.Bool(open)
	g.Description = description
	return g, nil
}

func (f *fakeNK) GroupDelete(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("GroupDelete"); err != nil {
		return err
	}
	if _, ok := f.groups[id]; !ok {
		return nil
	}
	delete(f.groups, id)
	for i, gid := range f.order {
		if gid == id {
			f.order = append(f.order[:i], f.order[i+1:]...)
			break
		}
	}
	return nil
}

func (f *fakeNK) GroupsGetId(ctx context.Context, groupIDs []string) ([]*api.Group, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("GroupsGetId"); err != nil {
		return nil, err
	}
	var out []*api.Group
	for _, id := range groupIDs {
		if g, ok := f.groups[id]; ok {
			out = append(out, g.group)
		}
	}
	return out, nil
}

func (f *fakeNK) GroupsList(ctx context.Context, name, langTag string, members *int, open *bool, limit int, cursor string) ([]*api.Group, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("GroupsList"); err != nil {
		return nil, "", err
	}
	// The members filter is not modelled.
	var all []*api.Group
	for _, id := range f.order {
		g := f.groups[id].group
		if name != "" && !strings.HasPrefix(g.GetName(), strings.TrimSuffix(name, "%")) {
			continue
		}
		if open != nil && g.GetOpen().GetValue() != *open {
			continue
		}
		all = append(all, g)
	}
	start, end, next, err := pageBounds(len(all), limit, cursor)
	if err != nil {
		return nil, "", err
	}
	return all[start:end], next, nil
}

func (f *fakeNK) GroupUsersAdd(ctx context.Context, callerID, groupID string, userIDs []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("GroupUsersAdd"); err != nil {
		return err
	}
	g, ok := f.groups[groupID]
	if !ok {
		return errFakeGroupNotFound
	}
	if callerID != "" {
		c := g.find(callerID)
		if c == nil || c.state > int(api.GroupUserList_GroupUser_ADMIN) {
			return errFakeNotPermitted
		}
	}
	// Validate the whole call first so a full group changes nothing.
	added := 0
	for _, uid := range userIDs {
		if u := g.find(uid); u == nil || u.state > int(api.GroupUserList_GroupUser_MEMBER) {
			added++
		}
	}
	if g.memberCount()+added > int(g.group.GetMaxCount()) {
		return errFakeGroupFull
	}
	for _, uid := range userIDs {
		u := g.find(uid)
		switch {
		case u == nil:
			g.users = append(g.users, &fakeUser{id: uid, state: int(api.GroupUserList_GroupUser_MEMBER)})
		case u.state > int(api.GroupUserList_GroupUser_MEMBER): // join request becomes member
			u.state = int(api.GroupUserList_GroupUser_MEMBER)
		}
	}
	g.syncEdgeCount()
	return nil
}

func (f *fakeNK) GroupUserLeave(ctx context.Context, groupID, userID, username string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("GroupUserLeave"); err != nil {
		return err
	}
	g, ok := f.groups[groupID]
	if !ok {
		return errFakeGroupNotFound
	}
	u := g.find(userID)
	if u == nil {
		return nil
	}
	if u.state == int(api.GroupUserList_GroupUser_SUPERADMIN) {
		leaders := 0
		for _, o := range g.users {
			if o.state == int(api.GroupUserList_GroupUser_SUPERADMIN) {
				leaders++
			}
		}
		if leaders == 1 && g.memberCount() > 1 {
			return errFakeLastSuperadmin
		}
	}
	g.remove(userID)
	g.syncEdgeCount()
	return nil
}

func (g *fakeGroup) remove(userID string) {
	for i, u := range g.users {
		if u.id == userID {
			g.users = append(g.users[:i], g.users[i+1:]...)
			return
		}
	}
}

// requireRank checks callerID is a member of rank ADMIN or higher and returns
// its state. callerID "" is the system and passes with state -1 (outranks all).
func (g *fakeGroup) requireRank(callerID string) (int, error) {
	if callerID == "" {
		return -1, nil
	}
	c := g.find(callerID)
	if c == nil || c.state > int(api.GroupUserList_GroupUser_ADMIN) {
		return 0, errFakeNotPermitted
	}
	return c.state, nil
}

func (f *fakeNK) GroupUsersKick(ctx context.Context, callerID, groupID string, userIDs []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("GroupUsersKick"); err != nil {
		return err
	}
	g, ok := f.groups[groupID]
	if !ok {
		return errFakeGroupNotFound
	}
	cs, err := g.requireRank(callerID)
	if err != nil {
		return err
	}
	for _, uid := range userIDs {
		if u := g.find(uid); u != nil && u.state > cs {
			g.remove(uid)
		}
	}
	g.syncEdgeCount()
	return nil
}

func (f *fakeNK) GroupUsersPromote(ctx context.Context, callerID, groupID string, userIDs []string) error {
	return f.move("GroupUsersPromote", callerID, groupID, userIDs, -1)
}

func (f *fakeNK) GroupUsersDemote(ctx context.Context, callerID, groupID string, userIDs []string) error {
	return f.move("GroupUsersDemote", callerID, groupID, userIDs, +1)
}

// move shifts users one state step. delta -1 promotes, +1 demotes. A user is
// moved only when they rank below the caller; the result stays in 0..2.
func (f *fakeNK) move(method, callerID, groupID string, userIDs []string, delta int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter(method); err != nil {
		return err
	}
	g, ok := f.groups[groupID]
	if !ok {
		return errFakeGroupNotFound
	}
	cs, err := g.requireRank(callerID)
	if err != nil {
		return err
	}
	for _, uid := range userIDs {
		u := g.find(uid)
		if u == nil || u.state > int(api.GroupUserList_GroupUser_MEMBER) || u.state <= cs {
			continue
		}
		if next := u.state + delta; next >= 0 && next <= int(api.GroupUserList_GroupUser_MEMBER) {
			u.state = next
		}
	}
	return nil
}

// pageBounds computes the slice window of a page and the next cursor. The
// cursor is opaque: base64 of the next offset.
func pageBounds(total, limit int, cursor string) (start, end int, next string, err error) {
	if limit <= 0 || limit > 100 {
		return 0, 0, "", errFakeBadLimit
	}
	if cursor != "" {
		raw, derr := base64.StdEncoding.DecodeString(cursor)
		if derr != nil {
			return 0, 0, "", errFakeBadCursor
		}
		n, perr := strconv.Atoi(string(raw))
		if perr != nil || n < 0 || n > total {
			return 0, 0, "", errFakeBadCursor
		}
		start = n
	}
	end = start + limit
	if end >= total {
		return start, total, "", nil
	}
	return start, end, base64.StdEncoding.EncodeToString([]byte(strconv.Itoa(end))), nil
}

func (f *fakeNK) GroupUsersList(ctx context.Context, id string, limit int, state *int, cursor string) ([]*api.GroupUserList_GroupUser, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("GroupUsersList"); err != nil {
		return nil, "", err
	}
	g, ok := f.groups[id]
	if !ok {
		return nil, "", errFakeGroupNotFound
	}
	var all []*api.GroupUserList_GroupUser
	for _, u := range g.users {
		if state != nil && u.state != *state {
			continue
		}
		all = append(all, &api.GroupUserList_GroupUser{
			User:  &api.User{Id: u.id, Username: "name-" + u.id},
			State: wrapperspb.Int32(int32(u.state)),
		})
	}
	start, end, next, err := pageBounds(len(all), limit, cursor)
	if err != nil {
		return nil, "", err
	}
	return all[start:end], next, nil
}

func (f *fakeNK) UserGroupsList(ctx context.Context, userID string, limit int, state *int, cursor string) ([]*api.UserGroupList_UserGroup, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("UserGroupsList"); err != nil {
		return nil, "", err
	}
	var all []*api.UserGroupList_UserGroup
	for _, gid := range f.order {
		g := f.groups[gid]
		u := g.find(userID)
		if u == nil || (state != nil && u.state != *state) {
			continue
		}
		all = append(all, &api.UserGroupList_UserGroup{Group: g.group, State: wrapperspb.Int32(int32(u.state))})
	}
	start, end, next, err := pageBounds(len(all), limit, cursor)
	if err != nil {
		return nil, "", err
	}
	return all[start:end], next, nil
}

// ---- storage ----

func (f *fakeNK) StorageRead(ctx context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("StorageRead"); err != nil {
		return nil, err
	}
	var out []*api.StorageObject
	for _, r := range reads {
		o, ok := f.storage[storageKey(r.Collection, r.UserID, r.Key)]
		if !ok {
			continue
		}
		out = append(out, &api.StorageObject{
			Collection:      r.Collection,
			Key:             r.Key,
			UserId:          r.UserID,
			Value:           o.value,
			Version:         o.version,
			PermissionRead:  int32(o.permissionRead),
			PermissionWrite: int32(o.permissionWrite),
		})
	}
	return out, nil
}

func (f *fakeNK) StorageWrite(ctx context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("StorageWrite"); err != nil {
		return nil, err
	}
	// Check every version before applying any write: all or nothing.
	for _, w := range writes {
		o, exists := f.storage[storageKey(w.Collection, w.UserID, w.Key)]
		switch w.Version {
		case "":
		case "*":
			if exists {
				return nil, runtime.ErrStorageRejectedVersion
			}
		default:
			if !exists || o.version != w.Version {
				return nil, runtime.ErrStorageRejectedVersion
			}
		}
	}
	acks := make([]*api.StorageObjectAck, 0, len(writes))
	for _, w := range writes {
		v := f.nextVersion()
		f.storage[storageKey(w.Collection, w.UserID, w.Key)] = &fakeObject{
			value:           w.Value,
			version:         v,
			permissionRead:  w.PermissionRead,
			permissionWrite: w.PermissionWrite,
		}
		acks = append(acks, &api.StorageObjectAck{Collection: w.Collection, Key: w.Key, UserId: w.UserID, Version: v})
	}
	return acks, nil
}

func (f *fakeNK) StorageDelete(ctx context.Context, deletes []*runtime.StorageDelete) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("StorageDelete"); err != nil {
		return err
	}
	for _, d := range deletes {
		o, exists := f.storage[storageKey(d.Collection, d.UserID, d.Key)]
		if d.Version != "" && (!exists || o.version != d.Version) {
			return runtime.ErrStorageRejectedVersion
		}
	}
	for _, d := range deletes {
		delete(f.storage, storageKey(d.Collection, d.UserID, d.Key))
	}
	return nil
}

// ---- notifications ----

func (f *fakeNK) NotificationsSend(ctx context.Context, notifications []*runtime.NotificationSend) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.enter("NotificationsSend"); err != nil {
		return err
	}
	f.notifications = append(f.notifications, notifications...)
	return nil
}

// sentNotifications returns a copy of the notifications recorded so far.
func (f *fakeNK) sentNotifications() []*runtime.NotificationSend {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*runtime.NotificationSend(nil), f.notifications...)
}

// The fake must satisfy the package's narrow interface.
var _ groupNK = (*fakeNK)(nil)

// userCtx returns a context carrying a session user id.
func userCtx(userID string) context.Context {
	return context.WithValue(context.Background(), runtime.RUNTIME_CTX_USER_ID, userID)
}
