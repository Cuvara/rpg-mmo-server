package chat

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Fixed user ids (lowercase canonical UUIDs, the shape of a Nakama user id).
const (
	userA = "11111111-1111-4111-8111-111111111111"
	userB = "22222222-2222-4222-8222-222222222222"
	userC = "33333333-3333-4333-8333-333333333333"
	// userGhost exists in no fake account list.
	userGhost = "99999999-9999-4999-8999-999999999999"

	guildID      = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	otherGuildID = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"

	partyID = "0123456789abcdef0123456789abcdef"

	// gameDefault is the default game; gameOther is a second allowed game.
	gameDefault = "cuvara"
	gameOther   = "example1"
)

// ---------------------------------------------------------------------------
// Logger
// ---------------------------------------------------------------------------

// fakeLogger records warnings and errors.
type fakeLogger struct {
	mu     sync.Mutex
	warns  []string
	errors []string
}

func (l *fakeLogger) Debug(string, ...interface{}) {}
func (l *fakeLogger) Info(string, ...interface{})  {}
func (l *fakeLogger) Warn(f string, v ...interface{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.warns = append(l.warns, fmt.Sprintf(f, v...))
}
func (l *fakeLogger) Error(f string, v ...interface{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.errors = append(l.errors, fmt.Sprintf(f, v...))
}
func (l *fakeLogger) WithField(string, interface{}) runtime.Logger { return l }
func (l *fakeLogger) WithFields(map[string]interface{}) runtime.Logger {
	return l
}
func (l *fakeLogger) Fields() map[string]interface{} { return nil }

// ---------------------------------------------------------------------------
// Initializer
// ---------------------------------------------------------------------------

// fakeInitializer records registrations. Every other method panics (nil embed).
type fakeInitializer struct {
	runtime.Initializer
	before      []string
	after       []string
	listBefore  int
	failBeforeN string // a before id whose registration returns an error
}

func (f *fakeInitializer) RegisterBeforeRt(id string, _ func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *rtapi.Envelope) (*rtapi.Envelope, error)) error {
	if id == f.failBeforeN {
		return errors.New("registration refused")
	}
	f.before = append(f.before, id)
	return nil
}

func (f *fakeInitializer) RegisterAfterRt(id string, _ func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *rtapi.Envelope, *rtapi.Envelope) error) error {
	f.after = append(f.after, id)
	return nil
}

func (f *fakeInitializer) RegisterBeforeListChannelMessages(_ func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *api.ListChannelMessagesRequest) (*api.ListChannelMessagesRequest, error)) error {
	f.listBefore++
	return nil
}

// ---------------------------------------------------------------------------
// NakamaModule
// ---------------------------------------------------------------------------

// notification is one recorded nk.NotificationSend call.
type notification struct {
	UserID     string
	Subject    string
	Content    map[string]interface{}
	Code       int
	Sender     string
	Persistent bool
}

// fakeNK implements only what the hooks call. StorageWrite has create-only
// semantics for Version "*" like Nakama's: a write over an existing record fails
// with a plain error.
type fakeNK struct {
	runtime.NakamaModule

	mu      sync.Mutex
	users   map[string]bool
	objects map[string]*api.StorageObject // collection|key|user -> object
	version int
	writes  int // successful StorageWrite objects

	notes []notification

	usersErr     error
	storageErr   error // StorageRead error
	writeErr     error // StorageWrite error, applied before any effect
	channelIDErr error
	notifyErr    error
	// beforeWrite runs inside StorageWrite before the create-only check, to
	// simulate a concurrent writer winning the race.
	beforeWrite func(n *fakeNK)
}

func newFakeNK(users ...string) *fakeNK {
	n := &fakeNK{users: map[string]bool{}, objects: map[string]*api.StorageObject{}}
	for _, u := range users {
		n.users[u] = true
	}
	return n
}

func objKey(collection, key, user string) string { return collection + "|" + key + "|" + user }

func (n *fakeNK) UsersGetId(_ context.Context, ids, _ []string) ([]*api.User, error) {
	if n.usersErr != nil {
		return nil, n.usersErr
	}
	var out []*api.User
	for _, id := range ids {
		if n.users[id] {
			out = append(out, &api.User{Id: id})
		}
	}
	return out, nil
}

// ChannelIdBuild produces the Nakama format "<mode>.<subject>.<subcontext>.<label>"
// for a room ("2...<name>"), a group ("3.<id>..") and a direct message.
func (n *fakeNK) ChannelIdBuild(_ context.Context, sender, target string, t runtime.ChannelType) (string, error) {
	if n.channelIDErr != nil {
		return "", n.channelIDErr
	}
	switch t {
	case runtime.Room:
		return "2..." + target, nil
	case runtime.Group:
		return "3." + target + "..", nil
	case runtime.DirectMessage:
		lo, hi := sender, target
		if hi < lo {
			lo, hi = hi, lo
		}
		return "4." + lo + "." + hi + ".", nil
	}
	return "", runtime.ErrInvalidChannelType
}

func (n *fakeNK) StorageRead(_ context.Context, reads []*runtime.StorageRead) ([]*api.StorageObject, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.storageErr != nil {
		return nil, n.storageErr
	}
	var out []*api.StorageObject
	for _, r := range reads {
		if o, ok := n.objects[objKey(r.Collection, r.Key, r.UserID)]; ok {
			out = append(out, o)
		}
	}
	return out, nil
}

func (n *fakeNK) StorageWrite(_ context.Context, writes []*runtime.StorageWrite) ([]*api.StorageObjectAck, error) {
	if n.beforeWrite != nil {
		n.beforeWrite(n)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.writeErr != nil {
		return nil, n.writeErr
	}
	for _, w := range writes {
		k := objKey(w.Collection, w.Key, w.UserID)
		if _, exists := n.objects[k]; exists && w.Version == "*" {
			return nil, errors.New("storage write rejected: version check failed")
		}
	}
	acks := make([]*api.StorageObjectAck, 0, len(writes))
	for _, w := range writes {
		n.version++
		n.objects[objKey(w.Collection, w.Key, w.UserID)] = &api.StorageObject{
			Collection:      w.Collection,
			Key:             w.Key,
			UserId:          w.UserID,
			Value:           w.Value,
			Version:         strconv.Itoa(n.version),
			PermissionRead:  int32(w.PermissionRead),
			PermissionWrite: int32(w.PermissionWrite),
		}
		n.writes++
		acks = append(acks, &api.StorageObjectAck{Collection: w.Collection, Key: w.Key})
	}
	return acks, nil
}

func (n *fakeNK) NotificationSend(_ context.Context, userID, subject string, content map[string]interface{}, code int, sender string, persistent bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.notifyErr != nil {
		return n.notifyErr
	}
	n.notes = append(n.notes, notification{userID, subject, content, code, sender, persistent})
	return nil
}

// object returns a stored object or nil.
func (n *fakeNK) object(collection, key, user string) *api.StorageObject {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.objects[objKey(collection, key, user)]
}

// ---------------------------------------------------------------------------
// Readers
// ---------------------------------------------------------------------------

// fakeParties maps "<game>/<party id>" to the member ids.
type fakeParties struct {
	members map[string][]string
	err     error
}

func (f *fakeParties) IsPartyMember(_ context.Context, _ runtime.NakamaModule, game, id, userID string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	for _, m := range f.members[game+"/"+id] {
		if m == userID {
			return true, nil
		}
	}
	return false, nil
}

// fakeGuilds maps a group id to its game and members.
type fakeGuilds struct {
	games   map[string]string
	members map[string][]string
	err     error
}

func (f *fakeGuilds) GuildGame(_ context.Context, _ runtime.NakamaModule, groupID string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.games[groupID], nil
}

func (f *fakeGuilds) IsGuildMember(_ context.Context, _ runtime.NakamaModule, groupID, userID string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	for _, m := range f.members[groupID] {
		if m == userID {
			return true, nil
		}
	}
	return false, nil
}

// fakeModeration maps "<game>/<user>" to a state.
type fakeModeration struct {
	muted  map[string]bool
	banned map[string]bool
	err    error
	calls  int
}

func (f *fakeModeration) Status(_ context.Context, _ runtime.NakamaModule, game, userID string) (bool, bool, error) {
	f.calls++
	if f.err != nil {
		return false, false, f.err
	}
	k := game + "/" + userID
	return f.muted[k], f.banned[k], nil
}

// fakeBlocks maps "<game>/<a>><b>" (a blocked b) to true.
type fakeBlocks struct {
	blocked map[string]bool
	err     error
}

func (f *fakeBlocks) Blocked(_ context.Context, _ runtime.NakamaModule, game, a, b string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	return f.blocked[game+"/"+a+">"+b], nil
}

// fakeMaps is a MapCatalog over a set of "<game>/<map id>".
type fakeMaps map[string]bool

func (f fakeMaps) HasMap(_ context.Context, game, mapID string) bool { return f[game+"/"+mapID] }

// ---------------------------------------------------------------------------
// Clock and context
// ---------------------------------------------------------------------------

// fakeClock is a settable clock.
type fakeClock struct{ t time.Time }

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
}
func (c *fakeClock) Now() time.Time          { return c.t }
func (c *fakeClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

// ctxFor builds the context Nakama gives a realtime hook: the user id, the
// session variables with the game, and the GAMES allow-list of the runtime env.
// An empty user models a server-side call; an empty game models a session with no
// game variable (the default game).
func ctxFor(user, game string) context.Context {
	ctx := context.Background()
	ctx = context.WithValue(ctx, runtime.RUNTIME_CTX_ENV, map[string]string{"GAMES": gameDefault + "," + gameOther}) //nolint:staticcheck
	if user != "" {
		ctx = context.WithValue(ctx, runtime.RUNTIME_CTX_USER_ID, user) //nolint:staticcheck
	}
	vars := map[string]string{}
	if game != "" {
		vars["game"] = game
	}
	return context.WithValue(ctx, runtime.RUNTIME_CTX_VARS, vars) //nolint:staticcheck
}

// ---------------------------------------------------------------------------
// Envelopes
// ---------------------------------------------------------------------------

func joinEnv(t rtapi.ChannelJoin_Type, target string) *rtapi.Envelope {
	return &rtapi.Envelope{Cid: "7", Message: &rtapi.Envelope_ChannelJoin{ChannelJoin: &rtapi.ChannelJoin{Target: target, Type: int32(t)}}}
}

func sendEnv(channelID, content string) *rtapi.Envelope {
	return &rtapi.Envelope{Cid: "8", Message: &rtapi.Envelope_ChannelMessageSend{ChannelMessageSend: &rtapi.ChannelMessageSend{ChannelId: channelID, Content: content}}}
}

// codeOf returns the gRPC code of a runtime error, or -1.
func codeOf(err error) int {
	var re *runtime.Error
	if errors.As(err, &re) {
		return re.Code
	}
	return -1
}
