// Package matchmaking implements ADR-37 decision 5: matchmaking on Nakama's
// matchmaker, without a Nakama realtime party and without a change to
// wire.proto or the protocol version.
//
// # Flow
//
//  1. Ticket. A BeforeRt hook on MatchmakerAdd accepts a ticket only from a solo
//     player or from the leader of a storage party (package social). It
//     overwrites the client's properties with server values (game, content,
//     party id, party version, party size), refuses unknown content, a banned
//     caller and a party that already fills the content, and scopes the query to
//     the game and the content. An AfterRt hook writes a ticket record (one per
//     user and game, a requeue overwrites it) with an expiry.
//  2. Processor. A matchmaker processor receives the complete ticket pool and
//     matches on player counts, not ticket counts: a ticket stands for a whole
//     party, so it sums party sizes per game and content. It skips an expired,
//     missing or stale ticket, so a server-side timeout works through matching.
//  3. Match record. A MatchmakerMatched hook expands the tickets into members,
//     writes one system-owned match record with an expires_at 120 s after
//     created_at and tells every member about it with a notification that
//     carries the match id.
//  4. Entering. The client sends the unchanged EnterWorldRequest with party_id
//     set to "m:<match id>". The gateway sends an "m:" id to the server-only RPC
//     match_get over runtime.http_key, which answers members, content and expiry
//     and refuses an unknown, expired or cross-game match. No wire change.
//  5. Cancel. A BeforeRt hook on MatchmakerRemove checks that the ticket record
//     belongs to the caller and deletes it. The processor then skips the ticket,
//     because the record is gone.
//
// # Storage
//
//	scoped(game, "mm_ticket"), key "current", owner <user>  -> TicketRecord (perms 0/0)
//	scoped(game, "match"),     key <match id>,  owner SYSTEM -> Match        (perms 0/0)
//
// Every collection goes through gamectx.Scoped, so a game never reads another
// game's tickets or matches.
//
// # Configuration
//
// The queueable content and its player bounds come from MATCHMAKING_CONTENT. No
// content is built in: with no configuration every ticket is refused as
// unknown content. See ConfigFromEnv.
//
// This file set holds the foundation: configuration, errors, record types and
// storage helpers. The hooks, the processor and match_get are methods on
// *Hooks and an exported Register(initializer) that later subtasks add.
package matchmaking
