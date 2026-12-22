package guild

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/duycuong/rpg-mmo/shared/constants"
	"github.com/heroiclabs/nakama-common/api"
	"github.com/heroiclabs/nakama-common/runtime"
)

const otherGame = "alpha"

func TestValidateName(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr error
	}{
		{"empty", "", "", ErrInvalidName},
		{"whitespace only", "  \t ", "", ErrInvalidName},
		{"plain", "Dragons", "Dragons", nil},
		{"trimmed", "  Dragons  ", "Dragons", nil},
		{"inner space kept", "Night Watch", "Night Watch", nil},
		{"max length", strings.Repeat("a", MaxNameRunes), strings.Repeat("a", MaxNameRunes), nil},
		{"too long", strings.Repeat("a", MaxNameRunes+1), "", ErrInvalidName},
		{"max runes multibyte", strings.Repeat("é", MaxNameRunes), strings.Repeat("é", MaxNameRunes), nil},
		{"too long multibyte", strings.Repeat("é", MaxNameRunes+1), "", ErrInvalidName},
		{"dot", "x.y", "", ErrInvalidName},
		{"leading dot", ".hidden", "", ErrInvalidName},
		{"control NUL", "ab\x00cd", "", ErrInvalidName},
		{"control tab inside", "ab\tcd", "", ErrInvalidName},
		{"control newline inside", "ab\ncd", "", ErrInvalidName},
		{"control DEL", "ab\x7fcd", "", ErrInvalidName},
		{"invalid utf8", "ab\xffcd", "", ErrInvalidName},
		{"unicode", "Cu\u1ed9c Chi\u1ebfn", "Cu\u1ed9c Chi\u1ebfn", nil},
		{"cjk", "\u9f8d\u306e\u9a0e\u58eb", "\u9f8d\u306e\u9a0e\u58eb", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateName(tt.in)
			if err != tt.wantErr {
				t.Fatalf("ValidateName(%q) error = %v, want %v", tt.in, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("ValidateName(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestGroupName(t *testing.T) {
	if got := GroupName(constants.DefaultGameID, "Dragons"); got != "Dragons" {
		t.Errorf("default game GroupName = %q, want bare name", got)
	}
	if got := GroupName(otherGame, "Dragons"); got != otherGame+".Dragons" {
		t.Errorf("other game GroupName = %q, want %q", got, otherGame+".Dragons")
	}
}

func TestGroupGame(t *testing.T) {
	tests := []struct {
		name     string
		metadata string
		want     string
		wantOK   bool
	}{
		{"game present", `{"game":"alpha","display_name":"x"}`, "alpha", true},
		{"empty metadata", "", "", false},
		{"empty object", "{}", "", false},
		{"not json", "not json", "", false},
		{"array", `["alpha"]`, "", false},
		{"game not a string", `{"game":7}`, "", false},
		{"empty game", `{"game":""}`, "", false},
	}
	for _, tt := range tests {
		got, ok := GroupGame(&api.Group{Metadata: tt.metadata})
		if ok != tt.wantOK || got != tt.want {
			t.Errorf("%s: GroupGame = (%q, %v), want (%q, %v)", tt.name, got, ok, tt.want, tt.wantOK)
		}
	}
	if _, ok := GroupGame(nil); ok {
		t.Error("GroupGame(nil) ok = true, want false")
	}
}

func createGuild(t *testing.T, nk *fakeNK, game, name, leader string) *api.Group {
	t.Helper()
	g, err := nk.GroupCreate(context.Background(), leader, GroupName(game, name), leader, "", "", "", false,
		map[string]interface{}{GroupMetaGame: game, GroupMetaDisplayName: name}, DefaultMaxMembers)
	if err != nil {
		t.Fatalf("GroupCreate: %v", err)
	}
	return g
}

func TestGetGuild(t *testing.T) {
	ctx := context.Background()
	nk := newFakeNK()
	own := createGuild(t, nk, constants.DefaultGameID, "Dragons", "u1")
	foreign := createGuild(t, nk, otherGame, "Dragons", "u2")
	noMeta := nk.addRawGroup("legacy", "", "u3")
	badMeta := nk.addRawGroup("broken", "{not json", "u4")
	noGame := nk.addRawGroup("nogame", `{"display_name":"x"}`, "u5")

	tests := []struct {
		name    string
		game    string
		id      string
		wantErr error
	}{
		{"own game", constants.DefaultGameID, own.GetId(), nil},
		{"foreign guild from default game", constants.DefaultGameID, foreign.GetId(), ErrGuildNotFound},
		{"own guild from foreign game", otherGame, own.GetId(), ErrGuildNotFound},
		{"foreign guild from its game", otherGame, foreign.GetId(), nil},
		{"no metadata fails closed", constants.DefaultGameID, noMeta.GetId(), ErrGuildNotFound},
		{"bad metadata fails closed", constants.DefaultGameID, badMeta.GetId(), ErrGuildNotFound},
		{"metadata without game fails closed", constants.DefaultGameID, noGame.GetId(), ErrGuildNotFound},
		{"no metadata fails closed in other game", otherGame, noMeta.GetId(), ErrGuildNotFound},
		{"unknown id", constants.DefaultGameID, "does-not-exist", ErrGuildNotFound},
		{"empty id", constants.DefaultGameID, "", ErrGuildIDRequired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g, err := getGuild(ctx, nk, tt.game, tt.id)
			if err != tt.wantErr {
				t.Fatalf("getGuild error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && g.GetId() != tt.id {
				t.Errorf("getGuild id = %q, want %q", g.GetId(), tt.id)
			}
			if tt.wantErr != nil && g != nil {
				t.Errorf("getGuild returned a group with error %v", err)
			}
		})
	}
}

func TestGetGuildNakamaFailureIsNotNotFound(t *testing.T) {
	nk := newFakeNK()
	g := createGuild(t, nk, constants.DefaultGameID, "Dragons", "u1")
	nk.failOn("GroupsGetId", errFakeStorage, 1)
	_, err := getGuild(context.Background(), nk, constants.DefaultGameID, g.GetId())
	if !errors.Is(err, errFakeStorage) {
		t.Fatalf("getGuild error = %v, want it to wrap the Nakama error", err)
	}
	if err == ErrGuildNotFound {
		t.Fatal("a Nakama failure must not read as guild-not-found")
	}
}

func TestCallerID(t *testing.T) {
	if _, err := callerID(context.Background()); err != ErrUnauthenticated {
		t.Errorf("no user: error = %v, want ErrUnauthenticated", err)
	}
	if _, err := callerID(userCtx("")); err != ErrUnauthenticated {
		t.Errorf("empty user: error = %v, want ErrUnauthenticated", err)
	}
	if got, err := callerID(userCtx("u1")); err != nil || got != "u1" {
		t.Errorf("callerID = (%q, %v), want (u1, nil)", got, err)
	}
}

func TestMembershipCreateOnlyOneGuildPerGame(t *testing.T) {
	ctx := context.Background()
	nk := newFakeNK()
	def := constants.DefaultGameID

	if err := writeMembership(ctx, nk, def, "u1", "g1"); err != nil {
		t.Fatalf("first membership: %v", err)
	}
	if err := writeMembership(ctx, nk, def, "u1", "g2"); err != ErrAlreadyInGuild {
		t.Fatalf("second guild in the same game: error = %v, want ErrAlreadyInGuild", err)
	}
	if err := writeMembership(ctx, nk, def, "u1", "g1"); err != ErrAlreadyInGuild {
		t.Fatalf("same guild twice: error = %v, want ErrAlreadyInGuild", err)
	}
	// Another game is another collection: allowed.
	if err := writeMembership(ctx, nk, otherGame, "u1", "g3"); err != nil {
		t.Fatalf("membership in another game: %v", err)
	}

	m, err := readMembership(ctx, nk, def, "u1")
	if err != nil || m == nil || m.GuildID != "g1" || m.Version == "" {
		t.Fatalf("readMembership default = (%+v, %v), want g1 with a version", m, err)
	}
	m2, err := readMembership(ctx, nk, otherGame, "u1")
	if err != nil || m2 == nil || m2.GuildID != "g3" {
		t.Fatalf("readMembership other game = (%+v, %v), want g3", m2, err)
	}
	if none, err := readMembership(ctx, nk, def, "nobody"); err != nil || none != nil {
		t.Fatalf("readMembership of a user in no guild = (%+v, %v), want (nil, nil)", none, err)
	}

	// The records live in the scoped collections with read-only owner access.
	if _, ok := nk.storageValue(MemberCollection, "u1", MemberKey); !ok {
		t.Error("default game membership is not in the bare guild_member collection")
	}
	if _, ok := nk.storageValue(otherGame+"."+MemberCollection, "u1", MemberKey); !ok {
		t.Error("other game membership is not in alpha.guild_member")
	}
	obj := nk.storage[storageKey(MemberCollection, "u1", MemberKey)]
	if obj.permissionRead != 1 || obj.permissionWrite != 0 {
		t.Errorf("membership permissions = %d/%d, want 1/0", obj.permissionRead, obj.permissionWrite)
	}
}

func TestWriteMembershipStorageFailureIsWrapped(t *testing.T) {
	nk := newFakeNK()
	nk.failOn("StorageWrite", errFakeStorage, 1)
	err := writeMembership(context.Background(), nk, constants.DefaultGameID, "u1", "g1")
	if !errors.Is(err, errFakeStorage) {
		t.Fatalf("error = %v, want it to wrap the storage error", err)
	}
	if err == ErrAlreadyInGuild {
		t.Fatal("a storage failure must not read as already-in-guild")
	}
}

func TestDeleteMembershipVersionChecked(t *testing.T) {
	ctx := context.Background()
	nk := newFakeNK()
	def := constants.DefaultGameID
	if err := writeMembership(ctx, nk, def, "u1", "g1"); err != nil {
		t.Fatal(err)
	}
	m, _ := readMembership(ctx, nk, def, "u1")

	if err := deleteMembership(ctx, nk, def, "u1", "stale"); err != ErrBusy {
		t.Fatalf("stale version: error = %v, want ErrBusy", err)
	}
	if got, _ := readMembership(ctx, nk, def, "u1"); got == nil {
		t.Fatal("a refused delete removed the record")
	}
	if err := deleteMembership(ctx, nk, def, "u1", m.Version); err != nil {
		t.Fatalf("matching version: %v", err)
	}
	if got, _ := readMembership(ctx, nk, def, "u1"); got != nil {
		t.Fatal("record still present after delete")
	}
	// After the delete the user can join another guild.
	if err := writeMembership(ctx, nk, def, "u1", "g2"); err != nil {
		t.Fatalf("re-join after delete: %v", err)
	}
}

func TestReadMembershipCorruptRecord(t *testing.T) {
	ctx := context.Background()
	nk := newFakeNK()
	def := constants.DefaultGameID
	for _, value := range []string{"not json", `{}`} {
		if _, err := nk.StorageWrite(ctx, []*runtime.StorageWrite{{Collection: MemberCollection, Key: MemberKey, UserID: "u1", Value: value}}); err != nil {
			t.Fatal(err)
		}
		if m, err := readMembership(ctx, nk, def, "u1"); err == nil || m != nil {
			t.Errorf("value %q: readMembership = (%+v, %v), want an error", value, m, err)
		}
	}
}

func TestInviteRoundTrip(t *testing.T) {
	ctx := context.Background()
	nk := newFakeNK()
	def := constants.DefaultGameID

	if got, err := readInvite(ctx, nk, def, "g1", "u2"); err != nil || got != nil {
		t.Fatalf("absent invite = (%+v, %v), want (nil, nil)", got, err)
	}
	inv := Invite{GuildID: "g1", InviterID: "u1", CreatedAt: 1_700_000_000}
	if err := writeInvite(ctx, nk, def, "u2", inv); err != nil {
		t.Fatal(err)
	}
	got, err := readInvite(ctx, nk, def, "g1", "u2")
	if err != nil || got == nil || *got != inv {
		t.Fatalf("readInvite = (%+v, %v), want %+v", got, err, inv)
	}
	// Scoped per game: invisible from another game.
	if other, _ := readInvite(ctx, nk, otherGame, "g1", "u2"); other != nil {
		t.Error("invite is visible in another game")
	}
	obj := nk.storage[storageKey(InviteCollection, "u2", "g1")]
	if obj == nil || obj.permissionRead != 1 || obj.permissionWrite != 0 {
		t.Errorf("invite record = %+v, want permissions 1/0", obj)
	}
	// A second invite overwrites.
	inv.InviterID = "u9"
	if err := writeInvite(ctx, nk, def, "u2", inv); err != nil {
		t.Fatal(err)
	}
	if got, _ := readInvite(ctx, nk, def, "g1", "u2"); got == nil || got.InviterID != "u9" {
		t.Errorf("overwritten invite = %+v, want inviter u9", got)
	}
	if err := deleteInvite(ctx, nk, def, "g1", "u2"); err != nil {
		t.Fatal(err)
	}
	if got, _ := readInvite(ctx, nk, def, "g1", "u2"); got != nil {
		t.Error("invite still present after delete")
	}
	if err := deleteInvite(ctx, nk, def, "g1", "u2"); err != nil {
		t.Errorf("deleting an absent invite: %v", err)
	}
}

func addUsers(t *testing.T, nk *fakeNK, guildID, leader string, ids ...string) {
	t.Helper()
	if err := nk.GroupUsersAdd(context.Background(), leader, guildID, ids); err != nil {
		t.Fatalf("GroupUsersAdd: %v", err)
	}
}

func TestMemberRoleAndMembers(t *testing.T) {
	ctx := context.Background()
	nk := newFakeNK()
	g := createGuild(t, nk, constants.DefaultGameID, "Dragons", "lead")
	addUsers(t, nk, g.GetId(), "lead", "off", "mem")
	if err := nk.GroupUsersPromote(ctx, "lead", g.GetId(), []string{"off"}); err != nil {
		t.Fatal(err)
	}

	for user, want := range map[string]Role{"lead": Leader, "off": Officer, "mem": Member} {
		role, ok, err := memberRole(ctx, nk, g.GetId(), user)
		if err != nil || !ok || role != want {
			t.Errorf("memberRole(%s) = (%v, %v, %v), want (%v, true, nil)", user, role, ok, err, want)
		}
	}
	if _, ok, err := memberRole(ctx, nk, g.GetId(), "stranger"); err != nil || ok {
		t.Errorf("memberRole(stranger) = (_, %v, %v), want (false, nil)", ok, err)
	}
	// A user of another guild is not a member here (cross-guild).
	other := createGuild(t, nk, constants.DefaultGameID, "Wolves", "wlead")
	if _, ok, _ := memberRole(ctx, nk, other.GetId(), "mem"); ok {
		t.Error("a member of Dragons reads as a member of Wolves")
	}

	list, err := members(ctx, nk, g.GetId())
	if err != nil || len(list) != 3 {
		t.Fatalf("members = (%v, %v), want 3 members", list, err)
	}
	got := map[string]Role{}
	for _, m := range list {
		got[m.UserID] = m.Role
		if m.Username == "" {
			t.Errorf("member %s has no username", m.UserID)
		}
	}
	if got["lead"] != Leader || got["off"] != Officer || got["mem"] != Member {
		t.Errorf("member roles = %v", got)
	}
}

func TestMembersSkipsJoinRequests(t *testing.T) {
	ctx := context.Background()
	nk := newFakeNK()
	g := createGuild(t, nk, constants.DefaultGameID, "Dragons", "lead")
	// A join request (state 3) must never read as a member.
	nk.groups[g.GetId()].users = append(nk.groups[g.GetId()].users, &fakeUser{id: "pending", state: 3})

	if _, ok, err := memberRole(ctx, nk, g.GetId(), "pending"); err != nil || ok {
		t.Errorf("join request memberRole ok = %v err = %v, want false", ok, err)
	}
	list, err := members(ctx, nk, g.GetId())
	if err != nil || len(list) != 1 || list[0].UserID != "lead" {
		t.Errorf("members = (%v, %v), want only the leader", list, err)
	}
}

func TestMembersPagesAllUsers(t *testing.T) {
	ctx := context.Background()
	nk := newFakeNK()
	g, err := nk.GroupCreate(ctx, "lead", "Big", "lead", "", "", "", false,
		map[string]interface{}{GroupMetaGame: constants.DefaultGameID}, 400)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := 0; i < 250; i++ {
		ids = append(ids, fmt.Sprintf("m%03d", i))
	}
	addUsers(t, nk, g.GetId(), "lead", ids...)

	list, err := members(ctx, nk, g.GetId())
	if err != nil || len(list) != 251 {
		t.Fatalf("members = %d (err %v), want 251", len(list), err)
	}
	if got := nk.callCount("GroupUsersList"); got != 3 {
		t.Errorf("GroupUsersList calls = %d, want 3 pages of up to %d", got, listPageSize)
	}
	role, ok, err := memberRole(ctx, nk, g.GetId(), "m249")
	if err != nil || !ok || role != Member {
		t.Errorf("memberRole of the last member = (%v, %v, %v)", role, ok, err)
	}
}

func TestMembersPageLoopIsBounded(t *testing.T) {
	ctx := context.Background()
	nk := newFakeNK()
	total := maxListPages*listPageSize + 1
	g, err := nk.GroupCreate(ctx, "lead", "Huge", "lead", "", "", "", false,
		map[string]interface{}{GroupMetaGame: constants.DefaultGameID}, total+10)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, total)
	for i := range ids {
		ids[i] = fmt.Sprintf("m%05d", i)
	}
	addUsers(t, nk, g.GetId(), "lead", ids...)

	if _, err := members(ctx, nk, g.GetId()); err == nil || !strings.Contains(err.Error(), "pages") {
		t.Fatalf("members over the page bound: error = %v, want a page-bound error", err)
	}
	if got := nk.callCount("GroupUsersList"); got != maxListPages {
		t.Errorf("GroupUsersList calls = %d, want exactly %d", got, maxListPages)
	}
}

func TestMemberRoleListFailure(t *testing.T) {
	nk := newFakeNK()
	g := createGuild(t, nk, constants.DefaultGameID, "Dragons", "lead")
	nk.failOn("GroupUsersList", errFakeStorage, -1)
	if _, _, err := memberRole(context.Background(), nk, g.GetId(), "lead"); !errors.Is(err, errFakeStorage) {
		t.Fatalf("memberRole error = %v, want it to wrap the Nakama error", err)
	}
	if _, err := members(context.Background(), nk, g.GetId()); !errors.Is(err, errFakeStorage) {
		t.Fatalf("members error = %v, want it to wrap the Nakama error", err)
	}
}

// ---- fake self-tests ----

func stateOf(t *testing.T, nk *fakeNK, guildID, userID string) int {
	t.Helper()
	users, _, err := nk.GroupUsersList(context.Background(), guildID, 100, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if u.GetUser().GetId() == userID {
			return int(u.GetState().GetValue())
		}
	}
	return -1
}

func TestFakePromoteDemoteKickMaxCount(t *testing.T) {
	ctx := context.Background()
	nk := newFakeNK()
	g, err := nk.GroupCreate(ctx, "lead", "Tiny", "lead", "", "", "", false,
		map[string]interface{}{GroupMetaGame: constants.DefaultGameID}, 3)
	if err != nil {
		t.Fatal(err)
	}
	id := g.GetId()
	if got := stateOf(t, nk, id, "lead"); got != 0 {
		t.Fatalf("creator state = %d, want SUPERADMIN 0", got)
	}

	// Added users are members; max_count is enforced and a full add changes nothing.
	addUsers(t, nk, id, "lead", "a", "b")
	if got := stateOf(t, nk, id, "a"); got != 2 {
		t.Fatalf("added user state = %d, want MEMBER 2", got)
	}
	if err := nk.GroupUsersAdd(ctx, "lead", id, []string{"c"}); err != errFakeGroupFull {
		t.Fatalf("add to full group: error = %v, want full", err)
	}
	if got := stateOf(t, nk, id, "c"); got != -1 {
		t.Fatal("a refused add still added the user")
	}
	if groups, _ := nk.GroupsGetId(ctx, []string{id}); groups[0].GetEdgeCount() != 3 {
		t.Fatalf("edge_count = %d, want 3", groups[0].GetEdgeCount())
	}

	// Promote moves one step; promoting a SUPERADMIN and demoting a MEMBER are no-ops.
	if err := nk.GroupUsersPromote(ctx, "lead", id, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(t, nk, id, "a"); got != 1 {
		t.Fatalf("after one promote state = %d, want ADMIN 1", got)
	}
	_ = nk.GroupUsersPromote(ctx, "lead", id, []string{"lead"})
	if got := stateOf(t, nk, id, "lead"); got != 0 {
		t.Fatalf("promote of a superadmin changed state to %d", got)
	}
	_ = nk.GroupUsersDemote(ctx, "lead", id, []string{"b"})
	if got := stateOf(t, nk, id, "b"); got != 2 {
		t.Fatalf("demote of a member changed state to %d", got)
	}
	if err := nk.GroupUsersDemote(ctx, "lead", id, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(t, nk, id, "a"); got != 2 {
		t.Fatalf("after demote state = %d, want MEMBER 2", got)
	}

	// An officer cannot kick the leader; a member caller is refused.
	_ = nk.GroupUsersPromote(ctx, "lead", id, []string{"a"})
	_ = nk.GroupUsersKick(ctx, "a", id, []string{"lead"})
	if got := stateOf(t, nk, id, "lead"); got != 0 {
		t.Fatal("an officer kicked the leader")
	}
	if err := nk.GroupUsersKick(ctx, "b", id, []string{"a"}); err != errFakeNotPermitted {
		t.Fatalf("member caller kick: error = %v, want not permitted", err)
	}
	// An officer kicks a member; the leader cannot leave while members remain.
	if err := nk.GroupUsersKick(ctx, "a", id, []string{"b"}); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(t, nk, id, "b"); got != -1 {
		t.Fatal("kicked user is still in the group")
	}
	if err := nk.GroupUserLeave(ctx, id, "lead", ""); err != errFakeLastSuperadmin {
		t.Fatalf("last leader leave: error = %v, want last-superadmin", err)
	}
	// Transfer leadership, then the old leader may leave.
	if err := nk.GroupUsersPromote(ctx, "lead", id, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if got := stateOf(t, nk, id, "a"); got != 0 {
		t.Fatalf("transfer: new leader state = %d, want 0", got)
	}
	if err := nk.GroupUserLeave(ctx, id, "lead", ""); err != nil {
		t.Fatalf("old leader leave after transfer: %v", err)
	}
	if groups, _ := nk.GroupsGetId(ctx, []string{id}); groups[0].GetEdgeCount() != 1 {
		t.Fatalf("edge_count after leave = %d, want 1", groups[0].GetEdgeCount())
	}
	// The sole remaining leader may leave an otherwise empty group.
	if err := nk.GroupUserLeave(ctx, id, "a", ""); err != nil {
		t.Fatalf("sole leader leave: %v", err)
	}

	// GroupDelete removes the group.
	if err := nk.GroupDelete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if groups, _ := nk.GroupsGetId(ctx, []string{id}); len(groups) != 0 {
		t.Fatal("group still present after delete")
	}
}

func TestFakeGroupNamesUnique(t *testing.T) {
	nk := newFakeNK()
	createGuild(t, nk, constants.DefaultGameID, "Dragons", "u1")
	if _, err := nk.GroupCreate(context.Background(), "u2", "Dragons", "u2", "", "", "", false, nil, 10); err != errFakeGroupNameTaken {
		t.Fatalf("duplicate name: error = %v, want name taken", err)
	}
	// The same display name in another game has a different group name.
	createGuild(t, nk, otherGame, "Dragons", "u3")
}

func TestFakeListsPageWithCursorAndStateFilter(t *testing.T) {
	ctx := context.Background()
	nk := newFakeNK()
	for i := 0; i < 5; i++ {
		createGuild(t, nk, constants.DefaultGameID, fmt.Sprintf("G%d", i), "lead")
	}
	var names []string
	cursor := ""
	for {
		groups, next, err := nk.GroupsList(ctx, "G", "", nil, nil, 2, cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range groups {
			names = append(names, g.GetName())
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if len(names) != 5 {
		t.Fatalf("paged GroupsList returned %v, want 5 groups", names)
	}
	if _, _, err := nk.GroupsList(ctx, "", "", nil, nil, 2, "!!not-base64"); err == nil {
		t.Error("an invalid cursor was accepted")
	}

	// UserGroupsList and the state filter.
	member := 2
	if got, _, err := nk.UserGroupsList(ctx, "lead", 100, &member, ""); err != nil || len(got) != 0 {
		t.Errorf("UserGroupsList state=MEMBER = (%d, %v), want 0 (lead is SUPERADMIN everywhere)", len(got), err)
	}
	superadmin := 0
	if got, _, err := nk.UserGroupsList(ctx, "lead", 100, &superadmin, ""); err != nil || len(got) != 5 {
		t.Errorf("UserGroupsList state=SUPERADMIN = (%d, %v), want 5", len(got), err)
	}
	gs, _, _ := nk.GroupsList(ctx, "G0", "", nil, nil, 10, "")
	addUsers(t, nk, gs[0].GetId(), "lead", "m1")
	users, _, err := nk.GroupUsersList(ctx, gs[0].GetId(), 100, &member, "")
	if err != nil || len(users) != 1 || users[0].GetUser().GetId() != "m1" {
		t.Errorf("GroupUsersList state=MEMBER = (%v, %v), want only m1", users, err)
	}
}

func TestFakeStorageVersionsAndAtomicWrite(t *testing.T) {
	ctx := context.Background()
	nk := newFakeNK()
	w := func(key, value, version string) *runtime.StorageWrite {
		return &runtime.StorageWrite{Collection: "c", Key: key, UserID: "u", Value: value, Version: version}
	}

	if _, err := nk.StorageWrite(ctx, []*runtime.StorageWrite{w("k", "1", "*")}); err != nil {
		t.Fatalf("create-only on absent: %v", err)
	}
	if _, err := nk.StorageWrite(ctx, []*runtime.StorageWrite{w("k", "2", "*")}); err != runtime.ErrStorageRejectedVersion {
		t.Fatalf("create-only on present: error = %v, want version rejection", err)
	}
	objs, _ := nk.StorageRead(ctx, []*runtime.StorageRead{{Collection: "c", Key: "k", UserID: "u"}})
	version := objs[0].GetVersion()
	if _, err := nk.StorageWrite(ctx, []*runtime.StorageWrite{w("k", "3", "stale")}); err != runtime.ErrStorageRejectedVersion {
		t.Fatalf("stale version: error = %v, want version rejection", err)
	}
	if _, err := nk.StorageWrite(ctx, []*runtime.StorageWrite{w("k", "4", version)}); err != nil {
		t.Fatalf("matching version: %v", err)
	}
	if _, err := nk.StorageWrite(ctx, []*runtime.StorageWrite{w("k", "5", "")}); err != nil {
		t.Fatalf("unconditional write: %v", err)
	}

	// All or nothing: one conflicting write rejects the whole batch.
	_, err := nk.StorageWrite(ctx, []*runtime.StorageWrite{w("fresh", "x", "*"), w("k", "6", "*")})
	if err != runtime.ErrStorageRejectedVersion {
		t.Fatalf("batch with a conflict: error = %v, want version rejection", err)
	}
	if _, ok := nk.storageValue("c", "u", "fresh"); ok {
		t.Fatal("a rejected batch still wrote its other object")
	}
	if v, _ := nk.storageValue("c", "u", "k"); v != "5" {
		t.Fatalf("value after rejected batch = %q, want 5", v)
	}

	// Delete versions.
	if err := nk.StorageDelete(ctx, []*runtime.StorageDelete{{Collection: "c", Key: "k", UserID: "u", Version: "stale"}}); err != runtime.ErrStorageRejectedVersion {
		t.Fatalf("stale delete: error = %v, want version rejection", err)
	}
	if err := nk.StorageDelete(ctx, []*runtime.StorageDelete{{Collection: "c", Key: "k", UserID: "u"}}); err != nil {
		t.Fatalf("unconditional delete: %v", err)
	}
	if _, ok := nk.storageValue("c", "u", "k"); ok {
		t.Fatal("object still present after delete")
	}
}

func TestFakeFailureInjectionAndCounters(t *testing.T) {
	ctx := context.Background()
	nk := newFakeNK()
	nk.failOn("StorageRead", errFakeStorage, 2)
	read := []*runtime.StorageRead{{Collection: "c", Key: "k", UserID: "u"}}
	for i := 0; i < 2; i++ {
		if _, err := nk.StorageRead(ctx, read); err != errFakeStorage {
			t.Fatalf("call %d: error = %v, want the injected error", i, err)
		}
	}
	if _, err := nk.StorageRead(ctx, read); err != nil {
		t.Fatalf("call after the injected failures: %v", err)
	}
	if got := nk.callCount("StorageRead"); got != 3 {
		t.Errorf("callCount = %d, want 3 (failed calls included)", got)
	}
	if got := nk.callCount("StorageWrite"); got != 0 {
		t.Errorf("callCount of an unused method = %d, want 0", got)
	}
}

func TestFakeNotificationsRecorded(t *testing.T) {
	nk := newFakeNK()
	n := &runtime.NotificationSend{UserID: "u2", Subject: "guild_invite", Code: NotificationCodeInvite, Persistent: false}
	if err := nk.NotificationsSend(context.Background(), []*runtime.NotificationSend{n}); err != nil {
		t.Fatal(err)
	}
	if got := nk.sentNotifications(); len(got) != 1 || got[0] != n {
		t.Fatalf("sentNotifications = %v, want the one sent", got)
	}
}

// TestFakePanicsOnUnimplementedMethod pins the design: a method outside the
// narrow groupNK set panics, so a stray call fails a test loudly.
func TestFakePanicsOnUnimplementedMethod(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("calling an unimplemented NakamaModule method did not panic")
		}
	}()
	var nk runtime.NakamaModule = newFakeNK()
	_ = nk.GroupUserJoin(context.Background(), "g", "u", "name")
}

func TestNoopLoggerSatisfiesRuntimeLogger(t *testing.T) {
	var l runtime.Logger = noopLogger{}
	l.Info("x")
	if l.WithField("k", 1).Fields() != nil {
		t.Error("noopLogger carries fields")
	}
}
