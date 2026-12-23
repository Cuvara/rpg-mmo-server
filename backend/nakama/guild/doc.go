// Package guild implements the guild RPCs for the Nakama Go runtime plugin
// (ADR-37 Decision 4).
//
// # Model
//
// A guild is a Nakama group. Nakama has no game or tenant concept, so the
// plugin adds one by convention:
//
//   - The group is created only by the server (nk.GroupCreate), with the
//     metadata {"game": <game>, "display_name": <name>} and the group name
//     gamectx.Scoped(game, name). Nakama group names are unique per stack, so
//     the scoped name stops a name taken in one game from blocking it in
//     another. A client cannot set group metadata (CreateGroupRequest and
//     UpdateGroupRequest have no metadata field), so the game id in the
//     metadata is trustworthy.
//   - Every read of a guild goes through getGuild, which compares the
//     metadata game with the caller's session game and answers
//     ErrGuildNotFound on a mismatch, on missing metadata and on unparseable
//     metadata. A guild of another game is indistinguishable from a guild that
//     does not exist.
//   - One guild per user per game is enforced by a create-only storage record
//     in collection scoped(game, "guild_member"), key "current", owner the
//     user: the same pattern as party_member.
//
// # Roles
//
// Three roles map one to one to Nakama's group user states:
//
//	leader  = SUPERADMIN (0)
//	officer = ADMIN      (1)
//	member  = MEMBER     (2)
//
// State JOIN_REQUEST (3) and anything else is not a member. Permitted holds the
// permission matrix; the RPCs ask it before they call Nakama. The RPCs are
// the only way to change a guild: before-hooks refuse every direct client call
// of the group API (ErrDirectGroupAPI), and a storage guard refuses a client
// write or delete of a guild collection (ErrGuildCollection). Server runtime
// calls do not pass those hooks.
//
// # Invites
//
// guild_invite writes a record in collection scoped(game, "guild_invite"), key
// the guild id, owner the invited user, and sends a non-persistent
// notification (NotificationCodeInvite). guild_accept consumes the record.
// The record is the durable state; the notification is only a nudge.
//
// # Testing
//
// The package uses a narrow interface (groupNK) listing only the Nakama
// runtime methods it calls. runtime.NakamaModule satisfies it, and the tests
// use an in-memory fake that follows Nakama's group and storage behaviour.
package guild
