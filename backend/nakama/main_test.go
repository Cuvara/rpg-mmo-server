package main

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/nakama/analytics"
	"github.com/duycuong/rpg-mmo/nakama/auth"
	"github.com/duycuong/rpg-mmo/nakama/friends"
	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/nakama/guild"
	"github.com/duycuong/rpg-mmo/nakama/matchmaking"
	"github.com/duycuong/rpg-mmo/nakama/moderation"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
)

// Handler shapes of the Nakama hook registrations, so the recorder below does
// not repeat each signature in full.
type (
	beforeAPI[T any]   = func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *T) (*T, error)
	afterAPI[O, I any] = func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *O, *I) error
	rpcFn              = func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, string) (string, error)
	beforeRtFn         = func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *rtapi.Envelope) (*rtapi.Envelope, error)
)

// recorder is a runtime.Initializer that records every registration InitModule
// makes. It embeds a nil runtime.Initializer: a Register* method it does not
// override panics, which fails the test, so a new registration cannot slip in
// unrecorded.
type recorder struct {
	runtime.Initializer

	mu    sync.Mutex
	count map[string]int
	// beforeRt keeps each before-rt handler by recorded key, so a test can call it.
	beforeRt map[string]beforeRtFn
	// failRPC makes RegisterRpc return failErr for this id.
	failRPC string
	failErr error
}

func newRecorder() *recorder { return &recorder{count: make(map[string]int)} }

func (r *recorder) rec(key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.count[key]++
	return nil
}

func (r *recorder) RegisterRpc(id string, _ rpcFn) error {
	if r.failErr != nil && id == r.failRPC {
		return r.failErr
	}
	return r.rec("rpc:" + id)
}

func (r *recorder) RegisterBeforeRt(id string, fn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *rtapi.Envelope) (*rtapi.Envelope, error)) error {
	key := "before_rt:" + strings.ToLower(id)
	r.mu.Lock()
	if r.beforeRt == nil {
		r.beforeRt = make(map[string]beforeRtFn)
	}
	r.beforeRt[key] = fn
	r.mu.Unlock()
	return r.rec(key)
}

func (r *recorder) RegisterAfterRt(id string, _ func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, *rtapi.Envelope, *rtapi.Envelope) error) error {
	return r.rec("after_rt:" + strings.ToLower(id))
}

func (r *recorder) RegisterMatchmakerProcessor(_ func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, []runtime.MatchmakerEntry) [][]runtime.MatchmakerEntry) error {
	return r.rec("matchmaker_processor")
}

func (r *recorder) RegisterMatchmakerMatched(_ func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, []runtime.MatchmakerEntry) (string, error)) error {
	return r.rec("matchmaker_matched")
}

func (r *recorder) RegisterStorageIndex(name, _, _ string, _, _ []string, _ int, _ bool) error {
	return r.rec("index:" + name)
}

// Authentication hooks.

func (r *recorder) RegisterAfterAuthenticateDevice(_ afterAPI[api.Session, api.AuthenticateDeviceRequest]) error {
	return r.rec("after:AuthenticateDevice")
}
func (r *recorder) RegisterAfterAuthenticateEmail(_ afterAPI[api.Session, api.AuthenticateEmailRequest]) error {
	return r.rec("after:AuthenticateEmail")
}
func (r *recorder) RegisterBeforeAuthenticateEmail(_ beforeAPI[api.AuthenticateEmailRequest]) error {
	return r.rec("before:AuthenticateEmail")
}
func (r *recorder) RegisterBeforeAuthenticateApple(_ beforeAPI[api.AuthenticateAppleRequest]) error {
	return r.rec("before:AuthenticateApple")
}
func (r *recorder) RegisterBeforeAuthenticateCustom(_ beforeAPI[api.AuthenticateCustomRequest]) error {
	return r.rec("before:AuthenticateCustom")
}
func (r *recorder) RegisterBeforeAuthenticateDevice(_ beforeAPI[api.AuthenticateDeviceRequest]) error {
	return r.rec("before:AuthenticateDevice")
}
func (r *recorder) RegisterBeforeAuthenticateFacebook(_ beforeAPI[api.AuthenticateFacebookRequest]) error {
	return r.rec("before:AuthenticateFacebook")
}
func (r *recorder) RegisterBeforeAuthenticateFacebookInstantGame(_ beforeAPI[api.AuthenticateFacebookInstantGameRequest]) error {
	return r.rec("before:AuthenticateFacebookInstantGame")
}
func (r *recorder) RegisterBeforeAuthenticateGameCenter(_ beforeAPI[api.AuthenticateGameCenterRequest]) error {
	return r.rec("before:AuthenticateGameCenter")
}
func (r *recorder) RegisterBeforeAuthenticateGoogle(_ beforeAPI[api.AuthenticateGoogleRequest]) error {
	return r.rec("before:AuthenticateGoogle")
}
func (r *recorder) RegisterBeforeAuthenticateSteam(_ beforeAPI[api.AuthenticateSteamRequest]) error {
	return r.rec("before:AuthenticateSteam")
}
func (r *recorder) RegisterBeforeSessionRefresh(_ beforeAPI[api.SessionRefreshRequest]) error {
	return r.rec("before:SessionRefresh")
}

// Storage hooks (registered once, by the ledger guard).

func (r *recorder) RegisterBeforeWriteStorageObjects(_ beforeAPI[api.WriteStorageObjectsRequest]) error {
	return r.rec("before:WriteStorageObjects")
}
func (r *recorder) RegisterBeforeDeleteStorageObjects(_ beforeAPI[api.DeleteStorageObjectsRequest]) error {
	return r.rec("before:DeleteStorageObjects")
}

// Chat history hook.

func (r *recorder) RegisterBeforeListChannelMessages(_ beforeAPI[api.ListChannelMessagesRequest]) error {
	return r.rec("before:ListChannelMessages")
}

// Friend API hooks.

func (r *recorder) RegisterBeforeAddFriends(_ beforeAPI[api.AddFriendsRequest]) error {
	return r.rec("before:AddFriends")
}
func (r *recorder) RegisterBeforeDeleteFriends(_ beforeAPI[api.DeleteFriendsRequest]) error {
	return r.rec("before:DeleteFriends")
}
func (r *recorder) RegisterBeforeBlockFriends(_ beforeAPI[api.BlockFriendsRequest]) error {
	return r.rec("before:BlockFriends")
}
func (r *recorder) RegisterBeforeListFriends(_ beforeAPI[api.ListFriendsRequest]) error {
	return r.rec("before:ListFriends")
}
func (r *recorder) RegisterBeforeListFriendsOfFriends(_ beforeAPI[api.ListFriendsOfFriendsRequest]) error {
	return r.rec("before:ListFriendsOfFriends")
}
func (r *recorder) RegisterBeforeImportFacebookFriends(_ beforeAPI[api.ImportFacebookFriendsRequest]) error {
	return r.rec("before:ImportFacebookFriends")
}
func (r *recorder) RegisterBeforeImportSteamFriends(_ beforeAPI[api.ImportSteamFriendsRequest]) error {
	return r.rec("before:ImportSteamFriends")
}

// Group API hooks.

func (r *recorder) RegisterBeforeCreateGroup(_ beforeAPI[api.CreateGroupRequest]) error {
	return r.rec("before:CreateGroup")
}
func (r *recorder) RegisterBeforeUpdateGroup(_ beforeAPI[api.UpdateGroupRequest]) error {
	return r.rec("before:UpdateGroup")
}
func (r *recorder) RegisterBeforeDeleteGroup(_ beforeAPI[api.DeleteGroupRequest]) error {
	return r.rec("before:DeleteGroup")
}
func (r *recorder) RegisterBeforeJoinGroup(_ beforeAPI[api.JoinGroupRequest]) error {
	return r.rec("before:JoinGroup")
}
func (r *recorder) RegisterBeforeLeaveGroup(_ beforeAPI[api.LeaveGroupRequest]) error {
	return r.rec("before:LeaveGroup")
}
func (r *recorder) RegisterBeforeAddGroupUsers(_ beforeAPI[api.AddGroupUsersRequest]) error {
	return r.rec("before:AddGroupUsers")
}
func (r *recorder) RegisterBeforeKickGroupUsers(_ beforeAPI[api.KickGroupUsersRequest]) error {
	return r.rec("before:KickGroupUsers")
}
func (r *recorder) RegisterBeforeBanGroupUsers(_ beforeAPI[api.BanGroupUsersRequest]) error {
	return r.rec("before:BanGroupUsers")
}
func (r *recorder) RegisterBeforePromoteGroupUsers(_ beforeAPI[api.PromoteGroupUsersRequest]) error {
	return r.rec("before:PromoteGroupUsers")
}
func (r *recorder) RegisterBeforeDemoteGroupUsers(_ beforeAPI[api.DemoteGroupUsersRequest]) error {
	return r.rec("before:DemoteGroupUsers")
}
func (r *recorder) RegisterBeforeListGroups(_ beforeAPI[api.ListGroupsRequest]) error {
	return r.rec("before:ListGroups")
}
func (r *recorder) RegisterBeforeListGroupUsers(_ beforeAPI[api.ListGroupUsersRequest]) error {
	return r.rec("before:ListGroupUsers")
}
func (r *recorder) RegisterBeforeListUserGroups(_ beforeAPI[api.ListUserGroupsRequest]) error {
	return r.rec("before:ListUserGroups")
}

// nopLogger discards everything.
type nopLogger struct{}

func (nopLogger) Debug(string, ...interface{})                       {}
func (nopLogger) Info(string, ...interface{})                        {}
func (nopLogger) Warn(string, ...interface{})                        {}
func (nopLogger) Error(string, ...interface{})                       {}
func (l nopLogger) WithField(string, interface{}) runtime.Logger     { return l }
func (l nopLogger) WithFields(map[string]interface{}) runtime.Logger { return l }
func (nopLogger) Fields() map[string]interface{}                     { return nil }

// fakeNK is the Nakama module InitModule touches (leaderboard setup) plus the
// calls the social adapters make. Any other method panics through the nil
// embedded interface.
type fakeNK struct {
	runtime.NakamaModule

	groups  []*api.Group
	readErr error
}

func (fakeNK) LeaderboardsGetId(context.Context, []string) ([]*api.Leaderboard, error) {
	return nil, nil
}

func (fakeNK) LeaderboardCreate(context.Context, string, bool, string, string, string, map[string]interface{}, bool) error {
	return nil
}

func (f fakeNK) GroupsGetId(context.Context, []string) ([]*api.Group, error) {
	return f.groups, nil
}

func (f fakeNK) StorageRead(context.Context, []*runtime.StorageRead) ([]*api.StorageObject, error) {
	return nil, f.readErr
}

func initCtx() context.Context {
	return context.WithValue(context.Background(), runtime.RUNTIME_CTX_ENV, map[string]string{gamectx.EnvGames: "cuvara"})
}

// expectedKeys lists every registration the social and moderation wire-up must
// make, built from the packages' own constants so a renamed id fails here.
func expectedKeys() []string {
	var keys []string
	add := func(prefix string, ids ...string) {
		for _, id := range ids {
			keys = append(keys, prefix+id)
		}
	}

	// Moderation: server RPCs, report_player, storage indexes.
	add("rpc:", moderation.ServerRPCs...)
	add("rpc:", moderation.RPCReportPlayer)
	add("index:", moderation.EventIndex("cuvara"), moderation.AccountEventIndex, moderation.AccountBanUntilIndex)

	// Friends.
	add("rpc:", friends.RPCFriendAdd, friends.RPCFriendAccept, friends.RPCFriendRemove, friends.RPCFriendBlock, friends.RPCFriendList)
	add("before:", "AddFriends", "DeleteFriends", "BlockFriends", "ListFriends", "ListFriendsOfFriends", "ImportFacebookFriends", "ImportSteamFriends")
	add("before_rt:", "statusfollow")

	// Guild.
	add("rpc:", guild.RPCGuildCreate, guild.RPCGuildInvite, guild.RPCGuildAccept, guild.RPCGuildLeave, guild.RPCGuildKick,
		guild.RPCGuildPromote, guild.RPCGuildDemote, guild.RPCGuildList, guild.RPCGuildGet)
	add("before:", "CreateGroup", "UpdateGroup", "DeleteGroup", "JoinGroup", "LeaveGroup", "AddGroupUsers", "KickGroupUsers",
		"BanGroupUsers", "PromoteGroupUsers", "DemoteGroupUsers", "ListGroups", "ListGroupUsers", "ListUserGroups")

	// Matchmaking.
	add("rpc:", matchmaking.RPCMatchGet)
	add("before_rt:", "matchmakeradd", "matchmakerremove", "partymatchmakeradd", "partymatchmakerremove", "matchcreate", "matchjoin", "matchdatasend")
	add("after_rt:", "matchmakeradd")
	keys = append(keys, "matchmaker_processor", "matchmaker_matched")

	// Nakama's realtime party is off (ADR-37 decision 1): registered by main.go,
	// not by package matchmaking or social.
	add("before_rt:", "partycreate", "partyjoin")

	// Chat.
	add("before_rt:", "channeljoin", "channelmessagesend", "channelmessageupdate")
	add("after_rt:", "channelmessagesend")
	add("before:", "ListChannelMessages")

	// Ledger storage guards (compose the guild and moderation guards): one
	// registration each, none from the guild package.
	add("before:", "WriteStorageObjects", "DeleteStorageObjects")

	// Registrations that predate the social wire-up must stay.
	add("rpc:", auth.RPCGatewayToken)
	add("before:", "AuthenticateDevice", "SessionRefresh")
	add("after:", "AuthenticateDevice", "AuthenticateEmail")
	return keys
}

func TestInitModuleRegistersEverythingExactlyOnce(t *testing.T) {
	r := newRecorder()
	if err := InitModule(initCtx(), nopLogger{}, nil, fakeNK{}, r); err != nil {
		t.Fatalf("InitModule: %v", err)
	}
	// The chat limiter cleanup goroutine InitModule starts is not stopped here:
	// it only waits on a one-minute ticker and takes the limiter's own lock, so
	// -race has nothing to flag, and it ends with the test process.

	var dups []string
	for key, n := range r.count {
		if n != 1 {
			dups = append(dups, key)
		}
	}
	sort.Strings(dups)
	if len(dups) > 0 {
		t.Errorf("registered more than once: %v", dups)
	}

	seen := make(map[string]bool)
	for _, key := range expectedKeys() {
		if seen[key] {
			t.Errorf("expectedKeys lists %q twice", key)
		}
		seen[key] = true
		if r.count[key] != 1 {
			t.Errorf("%s registered %d times, want 1", key, r.count[key])
		}
	}

	// A registration this test does not list is one it does not know about.
	// Economy, party and character RPCs and the authentication hooks predate the
	// wire-up and are not enumerated here.
	var extra []string
	for key := range r.count {
		if seen[key] || strings.HasPrefix(key, "rpc:") || strings.HasPrefix(key, "before:Authenticate") {
			continue
		}
		extra = append(extra, key)
	}
	sort.Strings(extra)
	for _, key := range extra {
		t.Errorf("unexpected registration %q", key)
	}
}

func TestRealtimePartyMessagesAreDisabled(t *testing.T) {
	r := newRecorder()
	if err := InitModule(initCtx(), nopLogger{}, nil, fakeNK{}, r); err != nil {
		t.Fatalf("InitModule: %v", err)
	}

	envelopes := map[string]*rtapi.Envelope{
		"before_rt:partycreate": {Message: &rtapi.Envelope_PartyCreate{PartyCreate: &rtapi.PartyCreate{Open: true, MaxSize: 8}}},
		"before_rt:partyjoin":   {Message: &rtapi.Envelope_PartyJoin{PartyJoin: &rtapi.PartyJoin{PartyId: "p1"}}},
	}
	for key, in := range envelopes {
		t.Run(key, func(t *testing.T) {
			if n := r.count[key]; n != 1 {
				t.Fatalf("%s registered %d times, want 1", key, n)
			}
			fn := r.beforeRt[key]
			if fn == nil {
				t.Fatalf("no handler recorded for %s", key)
			}
			out, err := fn(context.Background(), nopLogger{}, nil, fakeNK{}, in)
			if out != nil || err != nil {
				t.Errorf("hook returned (%v, %v), want (nil, nil)", out, err)
			}
		})
	}
}

func TestRegisterDisabledPartyRejectsUnknownMessage(t *testing.T) {
	saved := disabledPartyMessages
	t.Cleanup(func() { disabledPartyMessages = saved })
	disabledPartyMessages = []string{"PartyCreat"}

	r := newRecorder()
	err := registerDisabledParty(r)
	if err == nil || !strings.Contains(err.Error(), "PartyCreat") {
		t.Fatalf("registerDisabledParty = %v, want an error naming PartyCreat", err)
	}
	if len(r.count) != 0 {
		t.Errorf("registered %v before failing, want nothing", r.count)
	}
}

func TestInitModuleWrapsRegistrationError(t *testing.T) {
	boom := errors.New("boom")
	r := newRecorder()
	r.failRPC = friends.RPCFriendAdd
	r.failErr = boom

	err := InitModule(initCtx(), nopLogger{}, nil, fakeNK{}, r)
	if err == nil {
		t.Fatal("InitModule returned nil, want an error")
	}
	if !errors.Is(err, boom) {
		t.Fatalf("InitModule error %q does not wrap the registration error", err)
	}
	if !strings.Contains(err.Error(), friends.RPCFriendAdd) {
		t.Errorf("InitModule error %q does not name %s", err, friends.RPCFriendAdd)
	}
}

func TestModerationReaderFailsClosedOnReadError(t *testing.T) {
	boom := errors.New("storage down")
	muted, banned, err := moderationReader{}.Status(context.Background(), fakeNK{readErr: boom}, "cuvara", "u1")
	if !errors.Is(err, boom) {
		t.Fatalf("Status error = %v, want %v", err, boom)
	}
	if muted || banned {
		t.Errorf("Status = (%v, %v), want (false, false) with the error", muted, banned)
	}
}

func TestBanCheckerFailsClosedOnReadError(t *testing.T) {
	boom := errors.New("storage down")
	banned, err := banChecker{nk: fakeNK{readErr: boom}}.IsBanned(context.Background(), "cuvara", "u1")
	if !errors.Is(err, boom) {
		t.Fatalf("IsBanned error = %v, want %v", err, boom)
	}
	if !banned {
		t.Error("IsBanned = false on a read error, want true (fail closed)")
	}
}

func TestGuildReaderUnknownGroup(t *testing.T) {
	ctx := context.Background()
	for name, groups := range map[string][]*api.Group{
		"no group":        nil,
		"no game in meta": {{Id: "g1", Metadata: `{}`}},
		"bad meta":        {{Id: "g1", Metadata: `not json`}},
	} {
		t.Run(name, func(t *testing.T) {
			game, err := guildReader{}.GuildGame(ctx, fakeNK{groups: groups}, "g1")
			if err != nil || game != "" {
				t.Errorf("GuildGame = (%q, %v), want (\"\", nil)", game, err)
			}
			ok, err := guildReader{}.IsGuildMember(ctx, fakeNK{groups: groups}, "g1", "u1")
			if err != nil || ok {
				t.Errorf("IsGuildMember = (%v, %v), want (false, nil)", ok, err)
			}
		})
	}

	game, err := guildReader{}.GuildGame(ctx, fakeNK{groups: []*api.Group{{Id: "g1", Metadata: `{"game":"cuvara"}`}}}, "g1")
	if err != nil || game != "cuvara" {
		t.Errorf("GuildGame = (%q, %v), want (cuvara, nil)", game, err)
	}
}

// analyticsCtx is initCtx plus extra runtime environment entries.
func analyticsCtx(extra map[string]string) context.Context {
	env := map[string]string{gamectx.EnvGames: "cuvara"}
	for k, v := range extra {
		env[k] = v
	}
	return context.WithValue(context.Background(), runtime.RUNTIME_CTX_ENV, env)
}

// restoreAnalyticsDefault puts the analytics default back after InitModule
// replaced it.
func restoreAnalyticsDefault(t *testing.T) {
	t.Helper()
	previous := analytics.Default()
	t.Cleanup(func() { analytics.SetDefault(previous) })
}

func TestInitModuleRejectsMalformedAnalyticsKey(t *testing.T) {
	restoreAnalyticsDefault(t)
	// 64 characters, but upper case: not accepted. The error must not echo it.
	const badKey = "ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789"
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"uppercase key", map[string]string{analytics.EnvPlayerKey: badKey}, analytics.EnvPlayerKey},
		{"short key", map[string]string{analytics.EnvPlayerKey: "SECRET-SHORT-KEY"}, analytics.EnvPlayerKey},
		{"non hex key", map[string]string{analytics.EnvPlayerKey: "zz" + badKey[2:]}, analytics.EnvPlayerKey},
		{"bad maxlen", map[string]string{analytics.EnvStreamMaxLen: "12"}, analytics.EnvStreamMaxLen},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRecorder()
			err := InitModule(analyticsCtx(tt.env), nopLogger{}, nil, fakeNK{}, r)
			if err == nil {
				t.Fatal("InitModule returned nil, want an error")
			}
			if !strings.Contains(err.Error(), "configure analytics") || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("InitModule error %q does not name the analytics setting %s", err, tt.want)
			}
			if v := tt.env[analytics.EnvPlayerKey]; v != "" && strings.Contains(err.Error(), v) {
				t.Errorf("InitModule error %q contains the key value", err)
			}
			if len(r.count) != 0 {
				t.Errorf("registered %v before failing on configuration, want nothing", r.count)
			}
		})
	}
}

func TestInitModuleAnalyticsEnabledAndDisabled(t *testing.T) {
	const goodKey = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	tests := []struct {
		name        string
		env         map[string]string
		wantEnabled bool
	}{
		{"nothing configured", nil, false},
		{"address only", map[string]string{analytics.EnvRedisAddr: "redis:6379"}, false},
		{"key only", map[string]string{analytics.EnvPlayerKey: goodKey}, false},
		{"address and key", map[string]string{analytics.EnvRedisAddr: "redis:6379", analytics.EnvPlayerKey: goodKey}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			restoreAnalyticsDefault(t)
			if err := InitModule(analyticsCtx(tt.env), nopLogger{}, nil, fakeNK{}, newRecorder()); err != nil {
				t.Fatalf("InitModule: %v", err)
			}
			e := analytics.Default()
			t.Cleanup(func() { e.Close(time.Second) })
			if e.Enabled() != tt.wantEnabled {
				t.Errorf("analytics enabled = %v, want %v", e.Enabled(), tt.wantEnabled)
			}
		})
	}
}

func TestInitModuleClosesAnalyticsWhenLaterStepFails(t *testing.T) {
	restoreAnalyticsDefault(t)
	const goodKey = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	r := newRecorder()
	r.failRPC = friends.RPCFriendAdd
	r.failErr = errors.New("boom")

	env := map[string]string{analytics.EnvRedisAddr: "redis:6379", analytics.EnvPlayerKey: goodKey}
	if err := InitModule(analyticsCtx(env), nopLogger{}, nil, fakeNK{}, r); err == nil {
		t.Fatal("InitModule returned nil, want an error")
	}
	// The emitter InitModule started is closed and no longer the default.
	if analytics.Default().Enabled() {
		t.Error("analytics default is still an enabled emitter after InitModule failed")
	}
}
