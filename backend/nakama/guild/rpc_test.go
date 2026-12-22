package guild

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/nakama/gamectx"
	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/heroiclabs/nakama-common/runtime"
)

// rpcGameB is the second game of the cross-game tests. rpcGameA is the default
// game. The allow-list of every test context holds both.
const (
	rpcGameA = constants.DefaultGameID
	rpcGameB = "foo"
)

type rpcFn func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, string) (string, error)

// rpcUser returns a user id unique to the (sub)test, so the process-wide rate
// limiters never carry state between tests.
func rpcUser(t *testing.T, name string) string { return t.Name() + "|" + name }

// rpcCtx returns the context of a client session of game for user.
func rpcCtx(user, game string) context.Context {
	ctx := userCtx(user)
	ctx = context.WithValue(ctx, runtime.RUNTIME_CTX_VARS, map[string]string{"game": game})
	return context.WithValue(ctx, runtime.RUNTIME_CTX_ENV, map[string]string{"GAMES": rpcGameA + "," + rpcGameB})
}

// rpcHTTPKeyCtx returns the context of a runtime.http_key call: no user id.
func rpcHTTPKeyCtx() context.Context {
	return context.WithValue(context.Background(), runtime.RUNTIME_CTX_ENV,
		map[string]string{"GAMES": rpcGameA + "," + rpcGameB})
}

func rpcPayload(t *testing.T, req map[string]any) string {
	t.Helper()
	if req == nil {
		return ""
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return string(b)
}

// rpcRun runs handler as user in game with the request fields.
func rpcRun(t *testing.T, h rpcFn, nk *fakeNK, user, game string, req map[string]any) (string, error) {
	t.Helper()
	return h(rpcCtx(user, game), noopLogger{}, nil, nk, rpcPayload(t, req))
}

// rpcOK runs handler and fails the test on error.
func rpcOK(t *testing.T, h rpcFn, nk *fakeNK, user, game string, req map[string]any) string {
	t.Helper()
	out, err := rpcRun(t, h, nk, user, game, req)
	if err != nil {
		t.Fatalf("rpc as %s in %s: %v", user, game, err)
	}
	return out
}

func rpcDecode[T any](t *testing.T, out string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	return v
}

func rpcWantErr(t *testing.T, err, want error) {
	t.Helper()
	if want == nil {
		if err != nil {
			t.Fatalf("error = %v, want nil", err)
		}
		return
	}
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

// rpcMakeGuild creates a guild as leader and brings every member in through
// guild_invite and guild_accept. It returns the guild id.
func rpcMakeGuild(t *testing.T, nk *fakeNK, game, leader, name string, memberIDs ...string) string {
	t.Helper()
	view := rpcDecode[GuildView](t, rpcOK(t, GuildCreateRPC, nk, leader, game, map[string]any{"name": name}))
	for _, m := range memberIDs {
		rpcOK(t, GuildInviteRPC, nk, leader, game, map[string]any{"user_id": m})
		rpcOK(t, GuildAcceptRPC, nk, m, game, map[string]any{"guild_id": view.GuildID})
	}
	return view.GuildID
}

// rpcRoles returns user id -> role name of the guild as seen by viewer.
func rpcRoles(t *testing.T, nk *fakeNK, viewer, game, guildID string) map[string]string {
	t.Helper()
	resp := rpcDecode[GuildGetResponse](t, rpcOK(t, GuildGetRPC, nk, viewer, game, map[string]any{"guild_id": guildID}))
	roles := make(map[string]string)
	for _, m := range resp.Members {
		roles[m.UserID] = m.Role
	}
	return roles
}

// rpcFixture is one guild of game A with every role present: a leader, two
// officers and two members.
type rpcFixture struct {
	nk                                      *fakeNK
	guildID                                 string
	leader, officer, officer2, member, mem2 string
}

func newRPCFixture(t *testing.T) *rpcFixture {
	t.Helper()
	f := &rpcFixture{
		nk:       newFakeNK(),
		leader:   rpcUser(t, "leader"),
		officer:  rpcUser(t, "officer"),
		officer2: rpcUser(t, "officer2"),
		member:   rpcUser(t, "member"),
		mem2:     rpcUser(t, "member2"),
	}
	f.guildID = rpcMakeGuild(t, f.nk, rpcGameA, f.leader, "Dragons", f.officer, f.officer2, f.member, f.mem2)
	rpcOK(t, GuildPromoteRPC, f.nk, f.leader, rpcGameA, map[string]any{"user_id": f.officer})
	rpcOK(t, GuildPromoteRPC, f.nk, f.leader, rpcGameA, map[string]any{"user_id": f.officer2})
	return f
}

func (f *rpcFixture) user(name string) string {
	switch name {
	case "leader":
		return f.leader
	case "officer":
		return f.officer
	case "officer2":
		return f.officer2
	case "member":
		return f.member
	case "member2":
		return f.mem2
	}
	return name
}

func (f *rpcFixture) roles(t *testing.T) map[string]string {
	t.Helper()
	// Any member of the guild can read it; the leader is always there unless a
	// test removed them, in which case use the officer.
	return rpcRoles(t, f.nk, f.member, rpcGameA, f.guildID)
}

func TestRPCNamesAndRegister(t *testing.T) {
	want := []string{
		"guild_create", "guild_invite", "guild_accept", "guild_leave", "guild_kick",
		"guild_promote", "guild_demote", "guild_list", "guild_get",
	}
	gotConst := []string{
		RPCGuildCreate, RPCGuildInvite, RPCGuildAccept, RPCGuildLeave, RPCGuildKick,
		RPCGuildPromote, RPCGuildDemote, RPCGuildList, RPCGuildGet,
	}
	for i := range want {
		if gotConst[i] != want[i] {
			t.Errorf("constant %d = %q, want %q", i, gotConst[i], want[i])
		}
	}

	t.Run("registers all nine", func(t *testing.T) {
		init := &rpcInitializer{}
		if err := RegisterRPCs(init); err != nil {
			t.Fatalf("RegisterRPCs: %v", err)
		}
		got := append([]string(nil), init.names...)
		sort.Strings(got)
		sorted := append([]string(nil), want...)
		sort.Strings(sorted)
		if strings.Join(got, ",") != strings.Join(sorted, ",") {
			t.Errorf("registered %v, want %v", got, sorted)
		}
	})

	t.Run("registration error is wrapped", func(t *testing.T) {
		boom := errors.New("boom")
		init := &rpcInitializer{failAt: 3, err: boom}
		err := RegisterRPCs(init)
		if !errors.Is(err, boom) {
			t.Fatalf("RegisterRPCs error = %v, want it to wrap %v", err, boom)
		}
	})
}

// rpcInitializer records RegisterRpc calls. Every other Initializer
// method panics through the nil embedded interface.
type rpcInitializer struct {
	runtime.Initializer
	names  []string
	failAt int // 1-based call number that fails; 0 never fails
	err    error
}

func (r *rpcInitializer) RegisterRpc(id string, _ func(context.Context, runtime.Logger, *sql.DB, runtime.NakamaModule, string) (string, error)) error {
	r.names = append(r.names, id)
	if r.failAt > 0 && len(r.names) == r.failAt {
		return r.err
	}
	return nil
}

func TestEveryRPCRefusesHTTPKeyCalls(t *testing.T) {
	nk := newFakeNK()
	handlers := map[string]rpcFn{
		RPCGuildCreate: GuildCreateRPC, RPCGuildInvite: GuildInviteRPC, RPCGuildAccept: GuildAcceptRPC,
		RPCGuildLeave: GuildLeaveRPC, RPCGuildKick: GuildKickRPC, RPCGuildPromote: GuildPromoteRPC,
		RPCGuildDemote: GuildDemoteRPC, RPCGuildList: GuildListRPC, RPCGuildGet: GuildGetRPC,
	}
	for name, h := range handlers {
		t.Run(name, func(t *testing.T) {
			_, err := h(rpcHTTPKeyCtx(), noopLogger{}, nil, nk, `{"name":"x","user_id":"u","guild_id":"g"}`)
			rpcWantErr(t, err, ErrUnauthenticated)
		})
	}
	if n := len(nk.groups); n != 0 {
		t.Errorf("an http_key call created %d groups", n)
	}
}

func TestEveryRPCRefusesInvalidPayloadAndGameMismatch(t *testing.T) {
	handlers := map[string]rpcFn{
		RPCGuildCreate: GuildCreateRPC, RPCGuildInvite: GuildInviteRPC, RPCGuildAccept: GuildAcceptRPC,
		RPCGuildLeave: GuildLeaveRPC, RPCGuildKick: GuildKickRPC, RPCGuildPromote: GuildPromoteRPC,
		RPCGuildDemote: GuildDemoteRPC, RPCGuildList: GuildListRPC, RPCGuildGet: GuildGetRPC,
	}
	for name, h := range handlers {
		t.Run(name, func(t *testing.T) {
			nk := newFakeNK()
			user := rpcUser(t, "u")
			_, err := h(rpcCtx(user, rpcGameA), noopLogger{}, nil, nk, "{not json")
			rpcWantErr(t, err, ErrInvalidPayload)

			_, err = rpcRun(t, h, nk, user, rpcGameA, map[string]any{"game_id": rpcGameB})
			rpcWantErr(t, err, gamectxMismatch())
			_, err = rpcRun(t, h, nk, user, rpcGameB, map[string]any{"game_id": rpcGameA})
			rpcWantErr(t, err, gamectxMismatch())
		})
	}
}

func TestGuildCreate(t *testing.T) {
	tests := []struct {
		name    string
		req     map[string]any
		game    string
		wantErr error
	}{
		{"valid", map[string]any{"name": "Dragons", "description": "We slay"}, rpcGameA, nil},
		{"valid in other game", map[string]any{"name": "Dragons"}, rpcGameB, nil},
		{"trimmed name", map[string]any{"name": "  Dragons  "}, rpcGameA, nil},
		{"empty name", map[string]any{"name": ""}, rpcGameA, ErrInvalidName},
		{"no payload fields", map[string]any{}, rpcGameA, ErrInvalidName},
		{"dot in name", map[string]any{"name": "a.b"}, rpcGameA, ErrInvalidName},
		{"name too long", map[string]any{"name": strings.Repeat("x", MaxNameRunes+1)}, rpcGameA, ErrInvalidName},
		{"description too long", map[string]any{"name": "D", "description": strings.Repeat("x", MaxDescriptionRunes+1)}, rpcGameA, ErrInvalidPayload},
		{"description control char", map[string]any{"name": "D", "description": "a\x00b"}, rpcGameA, ErrInvalidPayload},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nk := newFakeNK()
			user := rpcUser(t, "leader")
			out, err := rpcRun(t, GuildCreateRPC, nk, user, tt.game, tt.req)
			rpcWantErr(t, err, tt.wantErr)
			if tt.wantErr != nil {
				if len(nk.groups) != 0 {
					t.Errorf("a refused create left %d groups", len(nk.groups))
				}
				if _, ok := nk.storageValue(scopedMember(tt.game), user, MemberKey); ok {
					t.Error("a refused create left a membership record")
				}
				return
			}
			view := rpcDecode[GuildView](t, out)
			wantName := strings.TrimSpace(tt.req["name"].(string))
			if view.Name != wantName || view.MemberCount != 1 || view.MaxCount != DefaultMaxMembers || view.GuildID == "" {
				t.Errorf("view = %+v, want name %q, 1 member, max %d", view, wantName, DefaultMaxMembers)
			}
			if d, _ := tt.req["description"].(string); view.Description != d {
				t.Errorf("description = %q, want %q", view.Description, d)
			}
			g := nk.groups[view.GuildID].group
			if gg, ok := GroupGame(g); !ok || gg != tt.game {
				t.Errorf("group game = %q (ok %v), want %q", gg, ok, tt.game)
			}
			if g.GetName() != GroupName(tt.game, wantName) {
				t.Errorf("group name = %q, want %q", g.GetName(), GroupName(tt.game, wantName))
			}
			if g.GetOpen().GetValue() {
				t.Error("guild group is open, want closed")
			}
			if v, ok := nk.storageValue(scopedMember(tt.game), user, MemberKey); !ok || !strings.Contains(v, view.GuildID) {
				t.Errorf("membership record = %q (ok %v), want it to name %s", v, ok, view.GuildID)
			}
			if roles := rpcRoles(t, nk, user, tt.game, view.GuildID); roles[user] != "leader" {
				t.Errorf("creator role = %q, want leader", roles[user])
			}
		})
	}
}

func TestGuildCreateRefusals(t *testing.T) {
	t.Run("already in a guild of the game", func(t *testing.T) {
		nk := newFakeNK()
		user := rpcUser(t, "u")
		rpcMakeGuild(t, nk, rpcGameA, user, "One")
		_, err := rpcRun(t, GuildCreateRPC, nk, user, rpcGameA, map[string]any{"name": "Two"})
		rpcWantErr(t, err, ErrAlreadyInGuild)
		if len(nk.groups) != 1 {
			t.Errorf("groups = %d, want 1", len(nk.groups))
		}
	})

	t.Run("one guild per game, a second guild in another game is allowed", func(t *testing.T) {
		nk := newFakeNK()
		user := rpcUser(t, "u")
		a := rpcMakeGuild(t, nk, rpcGameA, user, "One")
		b := rpcMakeGuild(t, nk, rpcGameB, user, "One")
		if a == b {
			t.Fatal("both games returned the same guild")
		}
		if got := rpcDecode[GuildGetResponse](t, rpcOK(t, GuildGetRPC, nk, user, rpcGameA, nil)); got.Guild.GuildID != a {
			t.Errorf("own guild in A = %s, want %s", got.Guild.GuildID, a)
		}
		if got := rpcDecode[GuildGetResponse](t, rpcOK(t, GuildGetRPC, nk, user, rpcGameB, nil)); got.Guild.GuildID != b {
			t.Errorf("own guild in B = %s, want %s", got.Guild.GuildID, b)
		}
	})

	t.Run("name taken in the same game", func(t *testing.T) {
		nk := newFakeNK()
		rpcMakeGuild(t, nk, rpcGameA, rpcUser(t, "u1"), "Dragons")
		_, err := rpcRun(t, GuildCreateRPC, nk, rpcUser(t, "u2"), rpcGameA, map[string]any{"name": "Dragons"})
		rpcWantErr(t, err, ErrNameTaken)
	})

	t.Run("same name in another game is not taken", func(t *testing.T) {
		nk := newFakeNK()
		rpcMakeGuild(t, nk, rpcGameA, rpcUser(t, "u1"), "Dragons")
		rpcMakeGuild(t, nk, rpcGameB, rpcUser(t, "u2"), "Dragons")
		if len(nk.groups) != 2 {
			t.Errorf("groups = %d, want 2", len(nk.groups))
		}
	})

	t.Run("name taken by Nakama's typed error", func(t *testing.T) {
		nk := newFakeNK()
		nk.failOn("GroupCreate", runtime.ErrGroupNameInUse, 1)
		_, err := rpcRun(t, GuildCreateRPC, nk, rpcUser(t, "u"), rpcGameA, map[string]any{"name": "X"})
		rpcWantErr(t, err, ErrNameTaken)
	})
}

func TestGuildCreateCompensation(t *testing.T) {
	tests := []struct {
		name     string
		injected error
		wantErr  error
	}{
		{"membership write conflict is a lost race", runtime.ErrStorageRejectedVersion, ErrAlreadyInGuild},
		{"storage failure", errFakeStorage, ErrInternal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nk := newFakeNK()
			user := rpcUser(t, "u")
			// The first StorageRead (membership check) passes; the first
			// StorageWrite (membership write) fails.
			nk.failOn("StorageWrite", tt.injected, 1)
			_, err := rpcRun(t, GuildCreateRPC, nk, user, rpcGameA, map[string]any{"name": "Dragons"})
			rpcWantErr(t, err, tt.wantErr)
			if len(nk.groups) != 0 {
				t.Errorf("group left behind after a failed membership write: %d", len(nk.groups))
			}
			if nk.callCount("GroupDelete") != 1 {
				t.Errorf("GroupDelete calls = %d, want 1", nk.callCount("GroupDelete"))
			}
			if _, ok := nk.storageValue(scopedMember(rpcGameA), user, MemberKey); ok {
				t.Error("membership record exists after compensation")
			}
		})
	}
}

func TestGuildInviteAndAccept(t *testing.T) {
	nk := newFakeNK()
	leader, invitee := rpcUser(t, "leader"), rpcUser(t, "invitee")
	guildID := rpcMakeGuild(t, nk, rpcGameA, leader, "Dragons")

	out := rpcOK(t, GuildInviteRPC, nk, leader, rpcGameA, map[string]any{"user_id": invitee})
	if resp := rpcDecode[ActionResponse](t, out); resp.GuildID != guildID || resp.UserID != invitee {
		t.Errorf("invite response = %+v", resp)
	}
	inv, err := readInvite(context.Background(), nk, rpcGameA, guildID, invitee)
	if err != nil || inv == nil || inv.InviterID != leader || inv.GuildID != guildID {
		t.Fatalf("invite record = %+v, err %v", inv, err)
	}

	notes := nk.sentNotifications()
	if len(notes) != 1 {
		t.Fatalf("notifications = %d, want 1", len(notes))
	}
	n := notes[0]
	if n.Persistent {
		t.Error("guild invite notification is persistent, want persistent=false")
	}
	if n.UserID != invitee || n.Code != NotificationCodeInvite || n.Sender != leader {
		t.Errorf("notification = %+v", n)
	}
	if n.Subject != "guild_invite" {
		t.Errorf("subject = %q, want the fixed kind code", n.Subject)
	}
	if len(n.Content) != 3 || n.Content["game"] != rpcGameA || n.Content["kind"] != "guild_invite" {
		t.Errorf("content = %v, want exactly game, kind, ids", n.Content)
	}
	ids, _ := n.Content["ids"].(map[string]interface{})
	if len(ids) != 2 || ids["guild_id"] != guildID || ids["inviter_id"] != leader {
		t.Errorf("ids = %v, want exactly guild_id and inviter_id", ids)
	}

	out = rpcOK(t, GuildAcceptRPC, nk, invitee, rpcGameA, map[string]any{"guild_id": guildID})
	if view := rpcDecode[GuildView](t, out); view.GuildID != guildID || view.MemberCount != 2 {
		t.Errorf("accept view = %+v, want guild %s with 2 members", view, guildID)
	}
	if roles := rpcRoles(t, nk, leader, rpcGameA, guildID); roles[invitee] != "member" || roles[leader] != "leader" {
		t.Errorf("roles = %v", roles)
	}
	if inv, _ := readInvite(context.Background(), nk, rpcGameA, guildID, invitee); inv != nil {
		t.Errorf("invite still stored after accept: %+v", inv)
	}
	if m, _ := readMembership(context.Background(), nk, rpcGameA, invitee); m == nil || m.GuildID != guildID {
		t.Errorf("membership after accept = %+v", m)
	}
	// An invite cannot be replayed.
	_, err = rpcRun(t, GuildAcceptRPC, nk, invitee, rpcGameA, map[string]any{"guild_id": guildID})
	rpcWantErr(t, err, ErrNoInvite)
}

func TestGuildInviteRefusals(t *testing.T) {
	f := newRPCFixture(t)
	outsider := rpcUser(t, "outsider")
	tests := []struct {
		name    string
		caller  string
		req     map[string]any
		wantErr error
	}{
		{"officer may invite", f.officer, map[string]any{"user_id": outsider}, nil},
		{"member may not invite", f.member, map[string]any{"user_id": outsider}, ErrPermissionDenied},
		{"invite self", f.leader, map[string]any{"user_id": f.leader}, ErrSelfTarget},
		{"invite a current member", f.leader, map[string]any{"user_id": f.member}, ErrAlreadyInGuild},
		{"missing user_id", f.leader, map[string]any{}, ErrUserIDRequired},
		{"caller in no guild", rpcUser(t, "nobody"), map[string]any{"user_id": outsider}, ErrNotGuildMember},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := len(f.nk.sentNotifications())
			_, err := rpcRun(t, GuildInviteRPC, f.nk, tt.caller, rpcGameA, tt.req)
			rpcWantErr(t, err, tt.wantErr)
			sent := len(f.nk.sentNotifications()) - before
			if tt.wantErr != nil && sent != 0 {
				t.Errorf("a refused invite sent %d notifications", sent)
			}
			if tt.wantErr == nil && sent != 1 {
				t.Errorf("an accepted invite sent %d notifications, want 1", sent)
			}
		})
	}
}

func TestGuildInviteSucceedsWhenNotificationFails(t *testing.T) {
	nk := newFakeNK()
	leader, invitee := rpcUser(t, "leader"), rpcUser(t, "invitee")
	guildID := rpcMakeGuild(t, nk, rpcGameA, leader, "Dragons")
	nk.failOn("NotificationsSend", errFakeStorage, -1)
	rpcOK(t, GuildInviteRPC, nk, leader, rpcGameA, map[string]any{"user_id": invitee})
	// The record is the durable state: accept still works.
	rpcOK(t, GuildAcceptRPC, nk, invitee, rpcGameA, map[string]any{"guild_id": guildID})
}

func TestGuildAcceptRefusals(t *testing.T) {
	t.Run("without an invite", func(t *testing.T) {
		nk := newFakeNK()
		guildID := rpcMakeGuild(t, nk, rpcGameA, rpcUser(t, "leader"), "Dragons")
		user := rpcUser(t, "u")
		_, err := rpcRun(t, GuildAcceptRPC, nk, user, rpcGameA, map[string]any{"guild_id": guildID})
		rpcWantErr(t, err, ErrNoInvite)
		if got := nk.callCount("GroupUsersAdd"); got != 0 {
			t.Errorf("GroupUsersAdd calls = %d, want 0", got)
		}
		if m, _ := readMembership(context.Background(), nk, rpcGameA, user); m != nil {
			t.Errorf("membership = %+v after a refused accept", m)
		}
	})

	t.Run("missing guild_id", func(t *testing.T) {
		_, err := rpcRun(t, GuildAcceptRPC, newFakeNK(), rpcUser(t, "u"), rpcGameA, map[string]any{})
		rpcWantErr(t, err, ErrGuildIDRequired)
	})

	t.Run("another invite does not count", func(t *testing.T) {
		nk := newFakeNK()
		l1, l2, user := rpcUser(t, "l1"), rpcUser(t, "l2"), rpcUser(t, "u")
		g1 := rpcMakeGuild(t, nk, rpcGameA, l1, "One")
		g2 := rpcMakeGuild(t, nk, rpcGameA, l2, "Two")
		rpcOK(t, GuildInviteRPC, nk, l1, rpcGameA, map[string]any{"user_id": user})
		_, err := rpcRun(t, GuildAcceptRPC, nk, user, rpcGameA, map[string]any{"guild_id": g2})
		rpcWantErr(t, err, ErrNoInvite)
		rpcOK(t, GuildAcceptRPC, nk, user, rpcGameA, map[string]any{"guild_id": g1})
	})

	t.Run("already in another guild of the game", func(t *testing.T) {
		nk := newFakeNK()
		l1, l2, user := rpcUser(t, "l1"), rpcUser(t, "l2"), rpcUser(t, "u")
		g1 := rpcMakeGuild(t, nk, rpcGameA, l1, "One", user)
		g2 := rpcMakeGuild(t, nk, rpcGameA, l2, "Two")
		rpcOK(t, GuildInviteRPC, nk, l2, rpcGameA, map[string]any{"user_id": user})
		_, err := rpcRun(t, GuildAcceptRPC, nk, user, rpcGameA, map[string]any{"guild_id": g2})
		rpcWantErr(t, err, ErrAlreadyInGuild)
		if m, _ := readMembership(context.Background(), nk, rpcGameA, user); m == nil || m.GuildID != g1 {
			t.Errorf("membership = %+v, want it to stay on %s", m, g1)
		}
		if roles := rpcRoles(t, nk, l2, rpcGameA, g2); len(roles) != 1 {
			t.Errorf("guild two members = %v, want only its leader", roles)
		}
	})

	t.Run("full guild", func(t *testing.T) {
		nk := newFakeNK()
		leader, user := rpcUser(t, "leader"), rpcUser(t, "u")
		guildID := rpcMakeGuild(t, nk, rpcGameA, leader, "Dragons")
		nk.groups[guildID].group.MaxCount = 1
		rpcOK(t, GuildInviteRPC, nk, leader, rpcGameA, map[string]any{"user_id": user})
		_, err := rpcRun(t, GuildAcceptRPC, nk, user, rpcGameA, map[string]any{"guild_id": guildID})
		rpcWantErr(t, err, ErrGuildFull)
		if m, _ := readMembership(context.Background(), nk, rpcGameA, user); m != nil {
			t.Errorf("membership = %+v after a full-guild accept", m)
		}
		if inv, _ := readInvite(context.Background(), nk, rpcGameA, guildID, user); inv == nil {
			t.Error("the invite was consumed by a failed accept")
		}
	})

	t.Run("Nakama's typed full error", func(t *testing.T) {
		nk := newFakeNK()
		leader, user := rpcUser(t, "leader"), rpcUser(t, "u")
		guildID := rpcMakeGuild(t, nk, rpcGameA, leader, "Dragons")
		rpcOK(t, GuildInviteRPC, nk, leader, rpcGameA, map[string]any{"user_id": user})
		nk.failOn("GroupUsersAdd", runtime.ErrGroupFull, 1)
		_, err := rpcRun(t, GuildAcceptRPC, nk, user, rpcGameA, map[string]any{"guild_id": guildID})
		rpcWantErr(t, err, ErrGuildFull)
	})
}

func TestGuildAcceptCompensatesOnGroupAddFailure(t *testing.T) {
	nk := newFakeNK()
	leader, user := rpcUser(t, "leader"), rpcUser(t, "u")
	guildID := rpcMakeGuild(t, nk, rpcGameA, leader, "Dragons")
	rpcOK(t, GuildInviteRPC, nk, leader, rpcGameA, map[string]any{"user_id": user})

	nk.failOn("GroupUsersAdd", errFakeStorage, 1)
	_, err := rpcRun(t, GuildAcceptRPC, nk, user, rpcGameA, map[string]any{"guild_id": guildID})
	rpcWantErr(t, err, ErrInternal)
	if _, ok := nk.storageValue(scopedMember(rpcGameA), user, MemberKey); ok {
		t.Fatal("membership record left after a failed GroupUsersAdd")
	}
	if roles := rpcRoles(t, nk, leader, rpcGameA, guildID); len(roles) != 1 {
		t.Errorf("members = %v, want only the leader", roles)
	}
	// Nothing is stuck: the same invite accepts on retry.
	rpcOK(t, GuildAcceptRPC, nk, user, rpcGameA, map[string]any{"guild_id": guildID})
	if roles := rpcRoles(t, nk, leader, rpcGameA, guildID); roles[user] != "member" {
		t.Errorf("roles after retry = %v", roles)
	}
}

func TestGuildLeave(t *testing.T) {
	t.Run("member leaves", func(t *testing.T) {
		nk := newFakeNK()
		leader, member := rpcUser(t, "leader"), rpcUser(t, "member")
		guildID := rpcMakeGuild(t, nk, rpcGameA, leader, "Dragons", member)
		resp := rpcDecode[ActionResponse](t, rpcOK(t, GuildLeaveRPC, nk, member, rpcGameA, nil))
		if resp.GuildID != guildID || resp.UserID != member {
			t.Errorf("leave response = %+v", resp)
		}
		if roles := rpcRoles(t, nk, leader, rpcGameA, guildID); len(roles) != 1 {
			t.Errorf("members = %v, want only the leader", roles)
		}
		if _, ok := nk.storageValue(scopedMember(rpcGameA), member, MemberKey); ok {
			t.Error("membership record left after leave")
		}
		// The leaver can join another guild now.
		rpcMakeGuild(t, nk, rpcGameA, member, "Phoenix")
	})

	t.Run("not in a guild", func(t *testing.T) {
		_, err := rpcRun(t, GuildLeaveRPC, newFakeNK(), rpcUser(t, "u"), rpcGameA, nil)
		rpcWantErr(t, err, ErrNotGuildMember)
	})

	t.Run("sole member leaving deletes the guild", func(t *testing.T) {
		nk := newFakeNK()
		leader := rpcUser(t, "leader")
		rpcMakeGuild(t, nk, rpcGameA, leader, "Dragons")
		rpcOK(t, GuildLeaveRPC, nk, leader, rpcGameA, nil)
		if len(nk.groups) != 0 {
			t.Errorf("groups = %d after the sole member left, want 0", len(nk.groups))
		}
		if _, ok := nk.storageValue(scopedMember(rpcGameA), leader, MemberKey); ok {
			t.Error("membership record left after the guild was deleted")
		}
		// The name is free again.
		rpcMakeGuild(t, nk, rpcGameA, rpcUser(t, "other"), "Dragons")
	})

	t.Run("last leader cannot leave while others remain", func(t *testing.T) {
		nk := newFakeNK()
		leader, member := rpcUser(t, "leader"), rpcUser(t, "member")
		guildID := rpcMakeGuild(t, nk, rpcGameA, leader, "Dragons", member)
		_, err := rpcRun(t, GuildLeaveRPC, nk, leader, rpcGameA, nil)
		rpcWantErr(t, err, ErrLastLeader)
		if roles := rpcRoles(t, nk, leader, rpcGameA, guildID); roles[leader] != "leader" || len(roles) != 2 {
			t.Errorf("roles = %v, want the leader still in place", roles)
		}
		if m, _ := readMembership(context.Background(), nk, rpcGameA, leader); m == nil {
			t.Error("the refused leave removed the membership record")
		}
		if nk.callCount("GroupUserLeave") != 0 || nk.callCount("GroupDelete") != 0 {
			t.Error("a refused leave reached Nakama")
		}
	})

	t.Run("a member cannot take over by promoting past an officer", func(t *testing.T) {
		nk := newFakeNK()
		leader, member := rpcUser(t, "leader"), rpcUser(t, "member")
		rpcMakeGuild(t, nk, rpcGameA, leader, "Dragons", member)
		// Promote a plain member to officer: still no leader transfer, so the
		// leader still cannot leave.
		rpcOK(t, GuildPromoteRPC, nk, leader, rpcGameA, map[string]any{"user_id": member})
		_, err := rpcRun(t, GuildLeaveRPC, nk, leader, rpcGameA, nil)
		rpcWantErr(t, err, ErrLastLeader)
	})

	t.Run("leader leaves after transferring leadership", func(t *testing.T) {
		nk := newFakeNK()
		leader, officer, member := rpcUser(t, "leader"), rpcUser(t, "officer"), rpcUser(t, "member")
		guildID := rpcMakeGuild(t, nk, rpcGameA, leader, "Dragons", officer, member)
		rpcOK(t, GuildPromoteRPC, nk, leader, rpcGameA, map[string]any{"user_id": officer}) // member -> officer
		resp := rpcDecode[ActionResponse](t, rpcOK(t, GuildPromoteRPC, nk, leader, rpcGameA, map[string]any{"user_id": officer}))
		if resp.Role != "leader" {
			t.Errorf("transfer response role = %q, want leader", resp.Role)
		}
		rpcOK(t, GuildLeaveRPC, nk, leader, rpcGameA, nil)
		roles := rpcRoles(t, nk, officer, rpcGameA, guildID)
		if len(roles) != 2 || roles[officer] != "leader" || roles[member] != "member" {
			t.Errorf("roles after transfer and leave = %v", roles)
		}
		// The new leader is now the last one and is bound by the same rule.
		_, err := rpcRun(t, GuildLeaveRPC, nk, officer, rpcGameA, nil)
		rpcWantErr(t, err, ErrLastLeader)
	})

	t.Run("a stale membership of a deleted guild is cleaned up", func(t *testing.T) {
		nk := newFakeNK()
		user := rpcUser(t, "u")
		guildID := rpcMakeGuild(t, nk, rpcGameA, user, "Dragons")
		if err := nk.GroupDelete(context.Background(), guildID); err != nil {
			t.Fatal(err)
		}
		rpcOK(t, GuildLeaveRPC, nk, user, rpcGameA, nil)
		if _, ok := nk.storageValue(scopedMember(rpcGameA), user, MemberKey); ok {
			t.Error("stale membership record not removed")
		}
	})

	t.Run("a membership record the group no longer backs is cleaned up", func(t *testing.T) {
		f := newRPCFixture(t)
		// Remove the member from the group behind the RPCs' back.
		if err := f.nk.GroupUsersKick(context.Background(), "", f.guildID, []string{f.member}); err != nil {
			t.Fatal(err)
		}
		rpcOK(t, GuildLeaveRPC, f.nk, f.member, rpcGameA, nil)
		if _, ok := f.nk.storageValue(scopedMember(rpcGameA), f.member, MemberKey); ok {
			t.Error("membership record not removed")
		}
		if got := f.nk.callCount("GroupUserLeave"); got != 0 {
			t.Errorf("GroupUserLeave calls = %d, want 0 for a user the group does not list", got)
		}
	})
}

// TestRolePermissionMatrixThroughRPCs drives every actor/target pair of the
// matrix through the RPCs against a fresh guild each time.
func TestRolePermissionMatrixThroughRPCs(t *testing.T) {
	tests := []struct {
		name     string
		rpc      rpcFn
		actor    string
		target   string
		wantErr  error
		wantRole string // role of the target afterwards; "" means removed
	}{
		// kick
		{"leader kicks officer", GuildKickRPC, "leader", "officer", nil, ""},
		{"leader kicks member", GuildKickRPC, "leader", "member", nil, ""},
		{"officer kicks member", GuildKickRPC, "officer", "member", nil, ""},
		{"officer cannot kick leader", GuildKickRPC, "officer", "leader", ErrPermissionDenied, "leader"},
		{"officer cannot kick officer", GuildKickRPC, "officer", "officer2", ErrPermissionDenied, "officer"},
		{"member cannot kick member", GuildKickRPC, "member", "member2", ErrPermissionDenied, "member"},
		{"member cannot kick officer", GuildKickRPC, "member", "officer", ErrPermissionDenied, "officer"},
		{"member cannot kick leader", GuildKickRPC, "member", "leader", ErrPermissionDenied, "leader"},
		// promote
		{"leader promotes member", GuildPromoteRPC, "leader", "member", nil, "officer"},
		{"leader promotes officer to leader", GuildPromoteRPC, "leader", "officer", nil, "leader"},
		{"officer cannot promote member", GuildPromoteRPC, "officer", "member", ErrPermissionDenied, "member"},
		{"officer cannot promote officer", GuildPromoteRPC, "officer", "officer2", ErrPermissionDenied, "officer"},
		{"member cannot promote member", GuildPromoteRPC, "member", "member2", ErrPermissionDenied, "member"},
		// demote
		{"leader demotes officer", GuildDemoteRPC, "leader", "officer", nil, "member"},
		{"leader cannot demote member", GuildDemoteRPC, "leader", "member", ErrPermissionDenied, "member"},
		{"officer cannot demote officer", GuildDemoteRPC, "officer", "officer2", ErrPermissionDenied, "officer"},
		{"officer cannot demote leader", GuildDemoteRPC, "officer", "leader", ErrPermissionDenied, "leader"},
		{"member cannot demote officer", GuildDemoteRPC, "member", "officer", ErrPermissionDenied, "officer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRPCFixture(t)
			target := f.user(tt.target)
			_, err := rpcRun(t, tt.rpc, f.nk, f.user(tt.actor), rpcGameA, map[string]any{"user_id": target})
			rpcWantErr(t, err, tt.wantErr)
			if got := f.roles(t)[target]; got != tt.wantRole {
				t.Errorf("target role afterwards = %q, want %q", got, tt.wantRole)
			}
			m, merr := readMembership(context.Background(), f.nk, rpcGameA, target)
			if merr != nil {
				t.Fatal(merr)
			}
			if tt.wantRole == "" && m != nil {
				t.Errorf("a kicked user kept their membership record: %+v", m)
			}
			if tt.wantRole != "" && (m == nil || m.GuildID != f.guildID) {
				t.Errorf("a user still in the guild lost their membership record: %+v", m)
			}
		})
	}
}

func TestTargetedRPCArgumentChecks(t *testing.T) {
	for name, h := range map[string]rpcFn{"kick": GuildKickRPC, "promote": GuildPromoteRPC, "demote": GuildDemoteRPC} {
		t.Run(name, func(t *testing.T) {
			f := newRPCFixture(t)
			_, err := rpcRun(t, h, f.nk, f.leader, rpcGameA, map[string]any{})
			rpcWantErr(t, err, ErrUserIDRequired)
			_, err = rpcRun(t, h, f.nk, f.leader, rpcGameA, map[string]any{"user_id": f.leader})
			rpcWantErr(t, err, ErrSelfTarget)
			_, err = rpcRun(t, h, f.nk, f.leader, rpcGameA, map[string]any{"user_id": rpcUser(t, "stranger")})
			rpcWantErr(t, err, ErrNotGuildMember)
			_, err = rpcRun(t, h, f.nk, rpcUser(t, "stranger"), rpcGameA, map[string]any{"user_id": f.member})
			rpcWantErr(t, err, ErrNotGuildMember)
			if got := len(f.roles(t)); got != 5 {
				t.Errorf("members = %d after refused calls, want 5", got)
			}
		})
	}
}

func TestLeadershipTransferLeavesTwoLeadersWithoutPrivilegeAbuse(t *testing.T) {
	f := newRPCFixture(t)
	rpcOK(t, GuildPromoteRPC, f.nk, f.leader, rpcGameA, map[string]any{"user_id": f.officer}) // officer -> leader
	roles := f.roles(t)
	if roles[f.leader] != "leader" || roles[f.officer] != "leader" {
		t.Fatalf("roles = %v, want two leaders", roles)
	}
	// Leaders cannot act on each other: the matrix refuses a leader target.
	for name, h := range map[string]rpcFn{"kick": GuildKickRPC, "promote": GuildPromoteRPC, "demote": GuildDemoteRPC} {
		_, err := rpcRun(t, h, f.nk, f.officer, rpcGameA, map[string]any{"user_id": f.leader})
		if !errors.Is(err, ErrPermissionDenied) {
			t.Errorf("%s of a leader by a leader: error = %v, want ErrPermissionDenied", name, err)
		}
	}
	// With two leaders, either may leave.
	rpcOK(t, GuildLeaveRPC, f.nk, f.leader, rpcGameA, nil)
	if got := rpcRoles(t, f.nk, f.officer, rpcGameA, f.guildID)[f.officer]; got != "leader" {
		t.Errorf("remaining leader role = %q", got)
	}
}

func TestCrossGuildWritesRefused(t *testing.T) {
	nk := newFakeNK()
	a1, a2 := rpcUser(t, "a1"), rpcUser(t, "a2")
	b1, b2 := rpcUser(t, "b1"), rpcUser(t, "b2")
	g1 := rpcMakeGuild(t, nk, rpcGameA, a1, "One", a2)
	g2 := rpcMakeGuild(t, nk, rpcGameA, b1, "Two", b2)

	for name, h := range map[string]rpcFn{"kick": GuildKickRPC, "promote": GuildPromoteRPC, "demote": GuildDemoteRPC} {
		t.Run(name, func(t *testing.T) {
			// a1 leads guild one; b2 belongs to guild two.
			_, err := rpcRun(t, h, nk, a1, rpcGameA, map[string]any{"user_id": b2})
			rpcWantErr(t, err, ErrNotGuildMember)
			_, err = rpcRun(t, h, nk, a1, rpcGameA, map[string]any{"user_id": b1})
			rpcWantErr(t, err, ErrNotGuildMember)
		})
	}

	r1, r2 := rpcRoles(t, nk, a1, rpcGameA, g1), rpcRoles(t, nk, b1, rpcGameA, g2)
	if len(r1) != 2 || len(r2) != 2 || r2[b2] != "member" || r2[b1] != "leader" {
		t.Errorf("guild one = %v, guild two = %v: a refused call changed something", r1, r2)
	}
	for _, calls := range []string{"GroupUsersKick", "GroupUsersPromote", "GroupUsersDemote"} {
		if got := nk.callCount(calls); got != 0 {
			t.Errorf("%s reached Nakama %d times for a cross-guild target", calls, got)
		}
	}

	t.Run("accepting into a second guild is refused", func(t *testing.T) {
		rpcOK(t, GuildInviteRPC, nk, a1, rpcGameA, map[string]any{"user_id": b2})
		_, err := rpcRun(t, GuildAcceptRPC, nk, b2, rpcGameA, map[string]any{"guild_id": g1})
		rpcWantErr(t, err, ErrAlreadyInGuild)
		if m, _ := readMembership(context.Background(), nk, rpcGameA, b2); m == nil || m.GuildID != g2 {
			t.Errorf("b2 membership = %+v, want guild two", m)
		}
	})
}

func TestCrossGameRefused(t *testing.T) {
	nk := newFakeNK()
	leader, member := rpcUser(t, "leader"), rpcUser(t, "member")
	guildA := rpcMakeGuild(t, nk, rpcGameA, leader, "Dragons", member)
	rogue := rpcUser(t, "rogue")

	t.Run("guild_get of another game's guild is not found", func(t *testing.T) {
		_, err := rpcRun(t, GuildGetRPC, nk, rogue, rpcGameB, map[string]any{"guild_id": guildA})
		rpcWantErr(t, err, ErrGuildNotFound)
	})

	t.Run("an invite of game A cannot be accepted from game B", func(t *testing.T) {
		invitee := rpcUser(t, "invitee")
		rpcOK(t, GuildInviteRPC, nk, leader, rpcGameA, map[string]any{"user_id": invitee})
		_, err := rpcRun(t, GuildAcceptRPC, nk, invitee, rpcGameB, map[string]any{"guild_id": guildA})
		rpcWantErr(t, err, ErrNoInvite)
		if m, _ := readMembership(context.Background(), nk, rpcGameB, invitee); m != nil {
			t.Errorf("game B membership = %+v", m)
		}
	})

	t.Run("a forged invite in game B for a game A guild is not joinable", func(t *testing.T) {
		forger := rpcUser(t, "forger")
		if err := writeInvite(context.Background(), nk, rpcGameB, forger, Invite{GuildID: guildA, InviterID: leader}); err != nil {
			t.Fatal(err)
		}
		_, err := rpcRun(t, GuildAcceptRPC, nk, forger, rpcGameB, map[string]any{"guild_id": guildA})
		rpcWantErr(t, err, ErrGuildNotFound)
		if m, _ := readMembership(context.Background(), nk, rpcGameB, forger); m != nil {
			t.Errorf("a refused accept left membership %+v", m)
		}
		if roles := rpcRoles(t, nk, leader, rpcGameA, guildA); roles[forger] != "" {
			t.Errorf("forger entered guild A: %v", roles)
		}
	})

	t.Run("a forged membership in game B cannot act on a game A guild", func(t *testing.T) {
		forged := rpcUser(t, "forged")
		if err := writeMembership(context.Background(), nk, rpcGameB, forged, guildA); err != nil {
			t.Fatal(err)
		}
		for name, h := range map[string]rpcFn{"kick": GuildKickRPC, "promote": GuildPromoteRPC, "demote": GuildDemoteRPC, "invite": GuildInviteRPC} {
			_, err := rpcRun(t, h, nk, forged, rpcGameB, map[string]any{"user_id": member})
			if !errors.Is(err, ErrGuildNotFound) {
				t.Errorf("%s: error = %v, want ErrGuildNotFound", name, err)
			}
		}
		_, err := rpcRun(t, GuildGetRPC, nk, forged, rpcGameB, nil)
		rpcWantErr(t, err, ErrGuildNotFound)
		if roles := rpcRoles(t, nk, leader, rpcGameA, guildA); len(roles) != 2 || roles[member] != "member" {
			t.Errorf("guild A changed: %v", roles)
		}
		// leave only cleans up the forged index record.
		rpcOK(t, GuildLeaveRPC, nk, forged, rpcGameB, nil)
		if m, _ := readMembership(context.Background(), nk, rpcGameB, forged); m != nil {
			t.Errorf("forged membership still stored: %+v", m)
		}
		if roles := rpcRoles(t, nk, leader, rpcGameA, guildA); len(roles) != 2 {
			t.Errorf("a game B leave changed guild A: %v", roles)
		}
	})

	t.Run("a user of game B has no say in a game A guild", func(t *testing.T) {
		_, err := rpcRun(t, GuildKickRPC, nk, rogue, rpcGameB, map[string]any{"user_id": member})
		rpcWantErr(t, err, ErrNotGuildMember)
		_, err = rpcRun(t, GuildLeaveRPC, nk, member, rpcGameB, nil)
		rpcWantErr(t, err, ErrNotGuildMember)
		if roles := rpcRoles(t, nk, leader, rpcGameA, guildA); len(roles) != 2 {
			t.Errorf("guild A changed: %v", roles)
		}
	})

	t.Run("a group without a game is not a guild", func(t *testing.T) {
		raw := nk.addRawGroup("legacy-group", "", rpcUser(t, "legacy"))
		_, err := rpcRun(t, GuildGetRPC, nk, rogue, rpcGameA, map[string]any{"guild_id": raw.GetId()})
		rpcWantErr(t, err, ErrGuildNotFound)
	})
}

func TestGuildList(t *testing.T) {
	nk := newFakeNK()
	rpcMakeGuild(t, nk, rpcGameA, rpcUser(t, "a1"), "Alpha")
	rpcMakeGuild(t, nk, rpcGameA, rpcUser(t, "a2"), "Alpine")
	rpcMakeGuild(t, nk, rpcGameA, rpcUser(t, "a3"), "Beta")
	rpcMakeGuild(t, nk, rpcGameB, rpcUser(t, "b1"), "Alpha")
	rpcMakeGuild(t, nk, rpcGameB, rpcUser(t, "b2"), "Zeta")
	nk.addRawGroup("legacy", "", rpcUser(t, "legacy"))
	nk.addRawGroup("alien", `{"game":"unlisted","display_name":"Alien"}`, rpcUser(t, "alien"))
	viewer := rpcUser(t, "viewer")

	names := func(resp GuildListResponse) []string {
		var out []string
		for _, g := range resp.Guilds {
			out = append(out, g.Name)
		}
		sort.Strings(out)
		return out
	}
	tests := []struct {
		name string
		game string
		req  map[string]any
		want []string
	}{
		{"game A, no prefix, other games dropped", rpcGameA, nil, []string{"Alpha", "Alpine", "Beta"}},
		{"game B, no prefix", rpcGameB, nil, []string{"Alpha", "Zeta"}},
		{"game A prefix", rpcGameA, map[string]any{"name_prefix": "Alp"}, []string{"Alpha", "Alpine"}},
		{"game B prefix", rpcGameB, map[string]any{"name_prefix": "Al"}, []string{"Alpha"}},
		{"prefix without match", rpcGameA, map[string]any{"name_prefix": "Zeta"}, nil},
		{"limit above the maximum is clamped", rpcGameA, map[string]any{"limit": 100000}, []string{"Alpha", "Alpine", "Beta"}},
		{"negative limit uses the default", rpcGameA, map[string]any{"limit": -5}, []string{"Alpha", "Alpine", "Beta"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := rpcDecode[GuildListResponse](t, rpcOK(t, GuildListRPC, nk, viewer, tt.game, tt.req))
			got := names(resp)
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("guilds = %v, want %v", got, tt.want)
			}
			for _, g := range resp.Guilds {
				if g.GuildID == "" || g.MaxCount != DefaultMaxMembers || g.MemberCount != 1 {
					t.Errorf("view = %+v", g)
				}
			}
		})
	}

	t.Run("paging collects every guild of the game once", func(t *testing.T) {
		seen := map[string]bool{}
		cursor := ""
		for page := 0; page < 20; page++ {
			resp := rpcDecode[GuildListResponse](t, rpcOK(t, GuildListRPC, nk, viewer, rpcGameA,
				map[string]any{"limit": 2, "cursor": cursor}))
			if len(resp.Guilds) > 2 {
				t.Fatalf("page of %d guilds with limit 2", len(resp.Guilds))
			}
			for _, g := range resp.Guilds {
				if seen[g.GuildID] {
					t.Errorf("guild %s listed twice", g.Name)
				}
				seen[g.GuildID] = true
			}
			if resp.Cursor == "" {
				break
			}
			cursor = resp.Cursor
		}
		if len(seen) != 3 {
			t.Errorf("paging found %d guilds, want 3", len(seen))
		}
	})

	t.Run("wildcard and control characters in the prefix are refused", func(t *testing.T) {
		for _, p := range []string{"%", "a%", "a_b", "a\x00", strings.Repeat("x", MaxNameRunes+1)} {
			_, err := rpcRun(t, GuildListRPC, nk, viewer, rpcGameA, map[string]any{"name_prefix": p})
			if !errors.Is(err, ErrInvalidName) {
				t.Errorf("prefix %q: error = %v, want ErrInvalidName", p, err)
			}
		}
	})
}

func TestGuildGet(t *testing.T) {
	nk := newFakeNK()
	leader, officer, member := rpcUser(t, "leader"), rpcUser(t, "officer"), rpcUser(t, "member")
	guildID := rpcMakeGuild(t, nk, rpcGameA, leader, "Dragons", officer, member)
	rpcOK(t, GuildPromoteRPC, nk, leader, rpcGameA, map[string]any{"user_id": officer})
	outsider := rpcUser(t, "outsider")

	check := func(t *testing.T, resp GuildGetResponse) {
		t.Helper()
		if resp.Guild.GuildID != guildID || resp.Guild.Name != "Dragons" || resp.Guild.MemberCount != 3 || resp.Guild.MaxCount != DefaultMaxMembers {
			t.Errorf("guild = %+v", resp.Guild)
		}
		roles := map[string]string{}
		for _, m := range resp.Members {
			roles[m.UserID] = m.Role
			if m.Username == "" {
				t.Errorf("member %s has no username", m.UserID)
			}
		}
		if len(roles) != 3 || roles[leader] != "leader" || roles[officer] != "officer" || roles[member] != "member" {
			t.Errorf("members = %v", roles)
		}
	}

	t.Run("own guild without an id", func(t *testing.T) {
		check(t, rpcDecode[GuildGetResponse](t, rpcOK(t, GuildGetRPC, nk, member, rpcGameA, nil)))
	})
	t.Run("by id", func(t *testing.T) {
		check(t, rpcDecode[GuildGetResponse](t, rpcOK(t, GuildGetRPC, nk, outsider, rpcGameA, map[string]any{"guild_id": guildID})))
	})
	t.Run("no id and no guild", func(t *testing.T) {
		_, err := rpcRun(t, GuildGetRPC, nk, outsider, rpcGameA, nil)
		rpcWantErr(t, err, ErrGuildNotFound)
	})
	t.Run("unknown id", func(t *testing.T) {
		_, err := rpcRun(t, GuildGetRPC, nk, outsider, rpcGameA, map[string]any{"guild_id": "nope"})
		rpcWantErr(t, err, ErrGuildNotFound)
	})
}

func TestRPCErrorsDoNotLeakNakamaDetail(t *testing.T) {
	nk := newFakeNK()
	user := rpcUser(t, "u")
	rpcMakeGuild(t, nk, rpcGameA, user, "Dragons")
	nk.failOn("GroupsGetId", errors.New("pq: relation \"groups\" does not exist"), -1)
	_, err := rpcRun(t, GuildGetRPC, nk, user, rpcGameA, nil)
	rpcWantErr(t, err, ErrInternal)
	if strings.Contains(err.Error(), "pq") {
		t.Errorf("client error leaks detail: %v", err)
	}
}

func TestRPCRateLimit(t *testing.T) {
	t.Run("writes", func(t *testing.T) {
		nk := newFakeNK()
		user := rpcUser(t, "u")
		limited := 0
		for i := 0; i < WriteBurst+5; i++ {
			_, err := rpcRun(t, GuildLeaveRPC, nk, user, rpcGameA, nil)
			switch {
			case errors.Is(err, ErrRateLimited):
				limited++
			case errors.Is(err, ErrNotGuildMember):
			default:
				t.Fatalf("call %d: error = %v", i, err)
			}
		}
		if limited < 4 || limited > 5 {
			t.Errorf("rate limited %d of %d calls, want 4 or 5 beyond the burst of %d", limited, WriteBurst+5, WriteBurst)
		}
	})

	t.Run("reads", func(t *testing.T) {
		nk := newFakeNK()
		user := rpcUser(t, "u")
		limited := 0
		for i := 0; i < ReadBurst+5; i++ {
			_, err := rpcRun(t, GuildListRPC, nk, user, rpcGameA, nil)
			switch {
			case errors.Is(err, ErrRateLimited):
				limited++
			case err == nil:
			default:
				t.Fatalf("call %d: error = %v", i, err)
			}
		}
		if limited < 4 || limited > 5 {
			t.Errorf("rate limited %d of %d calls, want 4 or 5 beyond the burst of %d", limited, ReadBurst+5, ReadBurst)
		}
	})

	t.Run("buckets are per user and read and write are separate", func(t *testing.T) {
		nk := newFakeNK()
		a, b := rpcUser(t, "a"), rpcUser(t, "b")
		for i := 0; i < WriteBurst+5; i++ {
			_, _ = rpcRun(t, GuildLeaveRPC, nk, a, rpcGameA, nil)
		}
		if _, err := rpcRun(t, GuildLeaveRPC, nk, a, rpcGameA, nil); !errors.Is(err, ErrRateLimited) {
			t.Fatalf("exhausted writer: error = %v, want ErrRateLimited", err)
		}
		if _, err := rpcRun(t, GuildLeaveRPC, nk, b, rpcGameA, nil); !errors.Is(err, ErrNotGuildMember) {
			t.Errorf("other user: error = %v, want ErrNotGuildMember", err)
		}
		if _, err := rpcRun(t, GuildListRPC, nk, a, rpcGameA, nil); err != nil {
			t.Errorf("exhausted writer reading: error = %v, want nil", err)
		}
	})
}

// scopedMember returns the membership collection name of a game.
func scopedMember(game string) string {
	if game == constants.DefaultGameID {
		return MemberCollection
	}
	return game + "." + MemberCollection
}

// gamectxMismatch returns gamectx's game mismatch error without importing the
// package into every call site.
func gamectxMismatch() error { return gamectx.ErrGameMismatch }
