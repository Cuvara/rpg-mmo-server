package guild

import "testing"

func TestRoleFromState(t *testing.T) {
	tests := []struct {
		state  int
		want   Role
		wantOK bool
	}{
		{0, Leader, true},   // SUPERADMIN
		{1, Officer, true},  // ADMIN
		{2, Member, true},   // MEMBER
		{3, 0, false},       // JOIN_REQUEST is not a member
		{4, 0, false},       // out of range
		{-1, 0, false},      // out of range
		{1 << 20, 0, false}, // out of range
	}
	for _, tt := range tests {
		got, ok := RoleFromState(tt.state)
		if ok != tt.wantOK || (ok && got != tt.want) {
			t.Errorf("RoleFromState(%d) = (%v, %v), want (%v, %v)", tt.state, got, ok, tt.want, tt.wantOK)
		}
	}
}

func TestRoleString(t *testing.T) {
	for r, want := range map[Role]string{Leader: "leader", Officer: "officer", Member: "member", Role(7): "unknown"} {
		if got := r.String(); got != want {
			t.Errorf("Role(%d).String() = %q, want %q", int(r), got, want)
		}
	}
}

// TestRoleValuesMatchNakamaStates pins the mapping to Nakama's group user
// states, which the RPCs rely on when they pass a role to and from Nakama.
func TestRoleValuesMatchNakamaStates(t *testing.T) {
	if int(Leader) != 0 || int(Officer) != 1 || int(Member) != 2 {
		t.Fatalf("roles = %d/%d/%d, want 0/1/2 (SUPERADMIN/ADMIN/MEMBER)", Leader, Officer, Member)
	}
}

// TestPermittedMatrix lists every (action, actor, target) cell: 4 x 3 x 3 = 36.
func TestPermittedMatrix(t *testing.T) {
	const (
		L = Leader
		O = Officer
		M = Member
	)
	tests := []struct {
		action Action
		actor  Role
		target Role
		want   bool
		note   string
	}{
		// Invite: leader and officer yes, member no; target ignored.
		{ActionInvite, L, L, true, ""},
		{ActionInvite, L, O, true, ""},
		{ActionInvite, L, M, true, ""},
		{ActionInvite, O, L, true, ""},
		{ActionInvite, O, O, true, ""},
		{ActionInvite, O, M, true, ""},
		{ActionInvite, M, L, false, "member cannot invite"},
		{ActionInvite, M, O, false, "member cannot invite"},
		{ActionInvite, M, M, false, "member cannot invite"},

		// Kick: leader kicks officer or member; officer kicks member only;
		// nobody kicks a leader; member kicks nobody.
		{ActionKick, L, L, false, "nobody kicks a leader"},
		{ActionKick, L, O, true, ""},
		{ActionKick, L, M, true, ""},
		{ActionKick, O, L, false, "officer cannot kick leader"},
		{ActionKick, O, O, false, "officer cannot kick officer"},
		{ActionKick, O, M, true, ""},
		{ActionKick, M, L, false, "member kicks nobody"},
		{ActionKick, M, O, false, "member kicks nobody"},
		{ActionKick, M, M, false, "member kicks nobody"},

		// Promote: leader only; member to officer, officer to leader (the
		// leadership transfer); a leader target is already at the top.
		{ActionPromote, L, L, false, "leader is already max"},
		{ActionPromote, L, O, true, "leadership transfer"},
		{ActionPromote, L, M, true, ""},
		{ActionPromote, O, L, false, "officer cannot promote"},
		{ActionPromote, O, O, false, "officer cannot promote"},
		{ActionPromote, O, M, false, "officer cannot promote"},
		{ActionPromote, M, L, false, "member cannot promote"},
		{ActionPromote, M, O, false, "member cannot promote"},
		{ActionPromote, M, M, false, "member cannot promote"},

		// Demote: leader only; officer to member; leader and member targets
		// are refused.
		{ActionDemote, L, L, false, "leader target refused"},
		{ActionDemote, L, O, true, ""},
		{ActionDemote, L, M, false, "member is already min"},
		{ActionDemote, O, L, false, "officer cannot demote"},
		{ActionDemote, O, O, false, "officer cannot demote"},
		{ActionDemote, O, M, false, "officer cannot demote"},
		{ActionDemote, M, L, false, "member cannot demote"},
		{ActionDemote, M, O, false, "member cannot demote"},
		{ActionDemote, M, M, false, "member cannot demote"},
	}
	if len(tests) != 36 {
		t.Fatalf("matrix has %d rows, want 36 (4 actions x 3 actors x 3 targets)", len(tests))
	}
	seen := make(map[[3]int]bool)
	for _, tt := range tests {
		cell := [3]int{int(tt.action), int(tt.actor), int(tt.target)}
		if seen[cell] {
			t.Fatalf("duplicate matrix cell %v", cell)
		}
		seen[cell] = true
		if got := Permitted(tt.action, tt.actor, tt.target); got != tt.want {
			t.Errorf("Permitted(action=%d, actor=%v, target=%v) = %v, want %v (%s)",
				tt.action, tt.actor, tt.target, got, tt.want, tt.note)
		}
	}
}

func TestPermittedRefusesOutOfRange(t *testing.T) {
	tests := []struct {
		name   string
		action Action
		actor  Role
		target Role
	}{
		{"unknown action", Action(99), Leader, Member},
		{"negative action", Action(-1), Leader, Member},
		{"unknown actor invite", ActionInvite, Role(5), Member},
		{"unknown actor kick", ActionKick, Role(-1), Member},
		{"unknown kick target", ActionKick, Leader, Role(9)},
	}
	for _, tt := range tests {
		if Permitted(tt.action, tt.actor, tt.target) {
			t.Errorf("%s: Permitted = true, want false", tt.name)
		}
	}
}

func TestPromotedDemoted(t *testing.T) {
	tests := []struct {
		in       Role
		promoted Role
		demoted  Role
	}{
		{Leader, Leader, Officer},
		{Officer, Leader, Member},
		{Member, Officer, Member},
	}
	for _, tt := range tests {
		if got := Promoted(tt.in); got != tt.promoted {
			t.Errorf("Promoted(%v) = %v, want %v", tt.in, got, tt.promoted)
		}
		if got := Demoted(tt.in); got != tt.demoted {
			t.Errorf("Demoted(%v) = %v, want %v", tt.in, got, tt.demoted)
		}
	}
}
