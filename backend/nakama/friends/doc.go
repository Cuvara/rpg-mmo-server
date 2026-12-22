// Package friends implements ADR-37 game-scoped friendship storage, the friend_* RPCs
// and the hooks that keep clients off Nakama's global friend graph.
//
// Nakama's own friend graph is per stack, so it cannot isolate games, and FriendsAdd
// cannot attach game metadata. ADR-37 therefore rejects it. Each directed edge is a
// storage record in gamectx.Scoped(game, "friend"), owned by one user and keyed by the
// other user's UUID. The value is {state, since}, with since in Unix seconds. Owners may
// read their edges and only the server writes them. The two directions of a pair change
// together in one version-checked MultiUpdate, retried on a version conflict.
//
// # RPCs
//
// Register exposes five RPCs. Every payload may carry game_id, which must match the
// session game when the session has one.
//
//   - friend_add (RPCFriendAdd): payload {user_id}. Sends an invitation, or accepts an
//     incoming one.
//   - friend_accept (RPCFriendAccept): payload {user_id}. Accepts an incoming invitation
//     and fails with ErrNoInvite when there is none.
//   - friend_remove (RPCFriendRemove): payload {user_id}. Cancels, declines, unfriends or
//     unblocks, depending on the current edge.
//   - friend_block (RPCFriendBlock): payload {user_id}. Blocks the user.
//   - friend_list (RPCFriendList): payload {state, limit, cursor}. Lists one storage page
//     of the caller's edges, optionally filtered by state.
//
// # Edge states and transitions
//
// A state is one of StateInviteSent, StateInviteReceived, StateFriend and StateBlocked.
// A missing record means no relation.
//
//   - add from no relation writes invite_sent for the caller and invite_received for the
//     target, then sends a friend_request notification to the target.
//   - add or accept while the caller holds invite_received and the target holds
//     invite_sent makes both edges friend and sends a friend_accepted notification. A
//     crossed pair of invitations is accepted automatically by the second add.
//   - add of an existing invitation or friend is a no-op that returns the current state.
//   - add or accept in either direction of a block fails with ErrBlocked. A blocked user
//     cannot invite the blocker, and the blocker cannot invite the blocked user.
//   - remove deletes the caller's edge and the target's edge, unless the target holds
//     blocked, which remove never clears. It therefore cancels an invitation, declines
//     one, ends a friendship, or unblocks when the caller holds blocked.
//   - block writes blocked for the caller and deletes the target's edge unless the target
//     also holds blocked. Blocking an already blocked user is a no-op.
//
// # Notifications
//
// Nakama notifications are per account, not per game. Every friend notification is
// therefore sent with Persistent false, so it is never listed in another game, and its
// content is the non-persistent shape {game, kind, ids}, where kind is friend_request or
// friend_accepted and ids holds the acting user. Delivery is best effort after the
// storage transaction commits. A client drops a notification whose game is not its own
// and reads the durable state with friend_list.
//
// # Direct API before-hooks
//
// Register refuses every direct Nakama friend API with ErrDirectFriendAPI
// (PERMISSION_DENIED): AddFriends, DeleteFriends, BlockFriends, ListFriends,
// ListFriendsOfFriends, ImportFacebookFriends and ImportSteamFriends. Server runtime
// calls do not pass these hooks.
//
// # StatusFollow filter
//
// Online status for friends uses the realtime StatusFollow message. BeforeStatusFollow,
// registered with RegisterBeforeRt, keeps only the user_ids that are friend edges of the
// caller in the session game, drops duplicates and the caller, and clears usernames, so
// a client cannot follow a stranger, a pending or blocked user, or another game's
// friend. An empty result is valid. Status itself stays per account.
package friends
