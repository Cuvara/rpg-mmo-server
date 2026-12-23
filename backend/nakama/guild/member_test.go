package guild

import (
	"context"
	"errors"
	"testing"

	"github.com/heroiclabs/nakama-common/api"
)

// newTestGuild creates a guild of game through the fake, with leader as
// SUPERADMIN, and returns its id.
func newTestGuild(t *testing.T, nk *fakeNK, game, name, leader string) string {
	t.Helper()
	g, err := nk.GroupCreate(context.Background(), "", GroupName(game, name), leader, "", "", "", false,
		map[string]interface{}{GroupMetaGame: game, GroupMetaDisplayName: name}, DefaultMaxMembers)
	if err != nil {
		t.Fatalf("GroupCreate: %v", err)
	}
	return g.GetId()
}

func TestIsGuildMember(t *testing.T) {
	ctx := context.Background()
	nk := newFakeNK()

	guildA := newTestGuild(t, nk, "cuvara", "Alpha", "leader")
	guildB := newTestGuild(t, nk, "cuvara", "Beta", "leaderB")
	foreign := newTestGuild(t, nk, "other", "Gamma", "foreignLeader")
	noMeta := nk.addRawGroup("no-meta", "", "orphan").GetId()

	// officer and member in guild A, one pending join request.
	if err := nk.GroupUsersAdd(ctx, "", guildA, []string{"officer", "member", "requester"}); err != nil {
		t.Fatal(err)
	}
	if err := nk.GroupUsersPromote(ctx, "leader", guildA, []string{"officer"}); err != nil {
		t.Fatal(err)
	}
	// A JOIN_REQUEST user: add then force the state.
	nk.mu.Lock()
	nk.groups[guildA].find("requester").state = int(api.GroupUserList_GroupUser_JOIN_REQUEST)
	nk.mu.Unlock()

	tests := []struct {
		name    string
		game    string
		userID  string
		guildID string
		want    bool
	}{
		{"leader", "cuvara", "leader", guildA, true},
		{"officer", "cuvara", "officer", guildA, true},
		{"member", "cuvara", "member", guildA, true},
		{"join request", "cuvara", "requester", guildA, false},
		{"not in guild", "cuvara", "stranger", guildA, false},
		{"member of other guild", "cuvara", "member", guildB, false},
		{"leader of other guild", "cuvara", "leaderB", guildA, false},
		{"guild of another game", "cuvara", "foreignLeader", foreign, false},
		{"same guild, wrong game", "other", "leader", guildA, false},
		{"member in own game", "other", "foreignLeader", foreign, true},
		{"unknown group", "cuvara", "leader", "00000000-0000-4000-8000-999999999999", false},
		{"group without metadata", "cuvara", "orphan", noMeta, false},
		{"empty guild id", "cuvara", "leader", "", false},
		{"empty user id", "cuvara", "", guildA, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := IsGuildMember(ctx, nk, tt.game, tt.userID, tt.guildID)
			if err != nil {
				t.Fatalf("IsGuildMember: %v", err)
			}
			if got != tt.want {
				t.Errorf("IsGuildMember = %v, want %v", got, tt.want)
			}
			viaChecker, err := MemberChecker{NK: nk}.IsGuildMember(ctx, tt.game, tt.userID, tt.guildID)
			if err != nil || viaChecker != tt.want {
				t.Errorf("MemberChecker.IsGuildMember = %v, %v, want %v, nil", viaChecker, err, tt.want)
			}
		})
	}
}

func TestIsGuildMemberErrors(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name   string
		method string
	}{
		{"group lookup fails", "GroupsGetId"},
		{"user list fails", "GroupUsersList"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nk := newFakeNK()
			guildID := newTestGuild(t, nk, "cuvara", "Alpha", "leader")
			nk.failOn(tt.method, errFakeStorage, -1)

			got, err := IsGuildMember(ctx, nk, "cuvara", "leader", guildID)
			if got {
				t.Error("IsGuildMember = true with an error")
			}
			if !errors.Is(err, errFakeStorage) {
				t.Errorf("err = %v, want it to wrap errFakeStorage", err)
			}
			if errors.Is(err, ErrGuildNotFound) {
				t.Error("a runtime error was mapped to ErrGuildNotFound")
			}

			got, err = MemberChecker{NK: nk}.IsGuildMember(ctx, "cuvara", "leader", guildID)
			if got || !errors.Is(err, errFakeStorage) {
				t.Errorf("MemberChecker = %v, %v, want false and errFakeStorage", got, err)
			}
		})
	}
}
