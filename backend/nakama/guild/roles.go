package guild

// Role is a member's rank in a guild. Its values equal Nakama's group user
// states, so a role is the state itself.
type Role int

// Roles, in descending authority. The numeric values are Nakama's
// api.GroupUserList_GroupUser_State values SUPERADMIN, ADMIN and MEMBER.
const (
	// Leader is Nakama state SUPERADMIN (0).
	Leader Role = 0
	// Officer is Nakama state ADMIN (1).
	Officer Role = 1
	// Member is Nakama state MEMBER (2).
	Member Role = 2
)

// RoleFromState maps a Nakama group user state to a Role. It returns false for
// JOIN_REQUEST (3), a pending request that is not a member, and for any other
// value. A guild invite never uses JOIN_REQUEST, but a user in that state must
// never pass a membership check.
func RoleFromState(state int) (Role, bool) {
	switch Role(state) {
	case Leader, Officer, Member:
		return Role(state), true
	}
	return 0, false
}

// String returns "leader", "officer" or "member", and "unknown" otherwise.
func (r Role) String() string {
	switch r {
	case Leader:
		return "leader"
	case Officer:
		return "officer"
	case Member:
		return "member"
	}
	return "unknown"
}

// Action is a guild operation that depends on the roles of its actor and
// target.
type Action int

// Actions covered by the permission matrix.
const (
	// ActionInvite invites a user into the guild.
	ActionInvite Action = iota
	// ActionKick removes a member from the guild.
	ActionKick
	// ActionPromote moves a member one step up. Promoting an officer to leader
	// is the leadership transfer.
	ActionPromote
	// ActionDemote moves a member one step down.
	ActionDemote
)

// Permitted reports whether actor may perform action on target. The matrix:
//
//	Invite:  leader and officer; member no. Target is ignored.
//	Kick:    leader kicks officer or member; officer kicks member only;
//	         nobody kicks a leader; member kicks nobody.
//	Promote: leader only, on a member (to officer) or an officer (to leader,
//	         the leadership transfer); a leader target is refused.
//	Demote:  leader only, on an officer (to member); leader and member targets
//	         are refused.
//
// Targeting oneself is refused by the callers with ErrSelfTarget, not here.
// An unknown action or a role outside the three is refused.
func Permitted(action Action, actor, target Role) bool {
	if !validRole(actor) {
		return false
	}
	switch action {
	case ActionInvite:
		return actor == Leader || actor == Officer
	case ActionKick:
		if !validRole(target) {
			return false
		}
		switch actor {
		case Leader:
			return target == Officer || target == Member
		case Officer:
			return target == Member
		}
		return false
	case ActionPromote:
		return actor == Leader && (target == Member || target == Officer)
	case ActionDemote:
		return actor == Leader && target == Officer
	}
	return false
}

func validRole(r Role) bool { return r == Leader || r == Officer || r == Member }

// Promoted returns the role one step above r, as Nakama's GroupUsersPromote
// moves it: member to officer, officer to leader. A leader stays a leader.
func Promoted(r Role) Role {
	if r > Leader && r <= Member {
		return r - 1
	}
	return r
}

// Demoted returns the role one step below r, as Nakama's GroupUsersDemote
// moves it: leader to officer, officer to member. A member stays a member.
func Demoted(r Role) Role {
	if r >= Leader && r < Member {
		return r + 1
	}
	return r
}
