// Package chat is the Nakama chat plugin of ADR-37 (social, moderation and
// matchmaking on Nakama): channel naming, join checks, the send pipeline and the
// whisper room. It registers hooks only; there is no chat RPC, because ADR-37
// decision 1 gives the client Nakama's realtime socket for chat.
//
// # Channel model
//
//	zone    room   "zone.<game>.<map_id>"   game = session game; map exists when MapCatalog is set
//	party   room   "party.<game>.<party id>" game = session game; caller in the storage party
//	guild   group  the Nakama group id      group metadata game = session game; caller is a member
//	whisper room   client "whisper.<user id>", rewritten by the hook to "w.<h>"
//
// A join of type DIRECT_MESSAGE is always refused: a Nakama direct-message
// channel is keyed by the user pair for the whole stack, so its history would be
// shared by every game on the stack. A raw "w." room name from a client is
// refused, because only the whisper join builds one.
//
// The whisper room name is "w." plus the first 40 hex digits of SHA-256 over
// "<game>|<lower user id>|<higher user id>" (see WhisperRoomName). The join writes
// a system-owned, create-only record in gamectx.Scoped(game, WhisperRoomCollection)
// keyed by the room's channel id. The history guard and the after-send
// notification read that record.
//
// # Send pipeline
//
// BeforeChannelMessageSend runs, in this order, on every client message:
//
//  1. mute and ban check (ModerationReader);
//  2. channel authorization, re-checked on every send (see below);
//  3. rate limit, one token bucket per user, keyed "<game>/<user id>";
//  4. content shape: a JSON object with exactly one member, "text", a string;
//  5. length: at most MaxMessageUTF16 (200) UTF-16 code units, refused, not truncated;
//  6. word filter: Filter.Mask with MaskChar '*', one per UTF-16 code unit;
//  7. rewrite: the content becomes {"text": <masked>, "game": <session game>}.
//
// # Send-time channel re-check
//
// A join check alone is not enough: a user keeps the Nakama channel presence
// after leaving the party or the guild, and after a block, so the send hook
// decodes the channel id and applies the same checks as BeforeListChannelMessages
// on every message. A zone or party room must be of the session game, a known map
// (when MapCatalog is set) or a party the user belongs to (a nil PartyReader
// refuses). A whisper room needs a whisper_room record of the session game that
// lists the user, and no block in either direction between the pair (when
// BlockReader is set). A guild channel needs a group of the session game with the
// user as member. A direct-message id, an id that does not decode and anything
// else are refused with ErrChatDenied, as is every other cause. The check runs
// before the rate limit so a refused send spends no token, like a muted one; the
// history read of a whisper room also refuses when a block exists. A send with no
// user id (server-side) skips the whole pipeline.
//
// AfterChannelMessageSend then, for a send to a whisper room only, calls
// nk.NotificationSend to the other user: non-persistent, subject
// WhisperNotificationSubject, code WhisperNotificationCode, content
// {game, kind: "whisper", from} and no message text. BeforeChannelMessageUpdate
// returns nil, so edits are off. BeforeListChannelMessages applies the join check
// to the channel id of the REST history call.
//
// # Errors
//
// Hooks return runtime.NewError values with gRPC codes: 3 InvalidArgument for a
// malformed request, 7 PermissionDenied for a refusal, 8 ResourceExhausted for the
// rate limit, 13 Internal for a reader or storage failure. The internal cause is
// logged and never sent to the client. Every "not allowed" cause (other game, not
// a member, unknown group, blocked) returns the same ErrChatDenied, so a client
// cannot probe which rooms or groups exist.
//
// # Injected dependencies
//
// Deps carries what lives in other packages: PartyReader (the storage party of
// package social; SocialPartyReader adapts it), GuildReader, ModerationReader,
// BlockReader and MapCatalog. A nil PartyReader or GuildReader refuses that
// channel kind (fail closed); a nil ModerationReader skips the mute and ban check
// and logs one warning; a nil BlockReader skips the block check; a nil MapCatalog
// accepts any well-formed map id. See Deps.
//
// The ModerationReader is called on every join and send and its 10 second cache
// (ADR-37 decision 3) is its own concern: a new mute takes effect within the
// cache lifetime.
//
// # Multi-instance caveat
//
// The rate limiter lives in Nakama process memory, like the party limiter of
// package social. With N Nakama instances a user gets N times the rate, and a
// moderation cache (inside the reader) can lag a mute by its lifetime on each
// instance.
//
// # To verify on a running Nakama
//
// nakama-common cannot show these, and the design depends on them (ADR-37
// follow-up "Verify on a running Nakama 3.x"):
//
//   - A server-side nk.ChannelMessageSend is expected not to pass the
//     BeforeRt "ChannelMessageSend" hook. If it does, BeforeChannelMessageSend
//     lets a send through when ctx has no user id, so system messages are not
//     refused or filtered; the AfterRt hook likewise does nothing without a user id.
//   - The Nakama channel id format that decodeChannelID assumes
//     ("2...<room>" for a room, "3.<group id>.." for a group, "4.<a>.<b>." for a
//     direct message). A history request with an id that does not decode is refused.
//   - That a ChannelJoin before-hook may rewrite Target, and the room-name length
//     limit (a whisper room name is 42 bytes; a zone name is at most 64 by ParseRoom).
//   - That the id strings "ChannelJoin", "ChannelMessageSend" and
//     "ChannelMessageUpdate" match what Nakama looks up (Register checks them
//     against the rtapi.Envelope message names only).
//   - That ChannelMessageRemove of a user's own message is allowed by Nakama
//     itself; this package registers no hook for it.
package chat
