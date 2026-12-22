// Package moderation implements ADR-37 decision 3: moderation records, an
// append-only audit trail, a gateway event feed, and the lookups that auth, chat
// and the gateway use. This file describes the storage model. The RPC handlers
// and Register belong to the RPC leg of the same package and are documented there.
//
// # Two record scopes
//
// An account ban acts on every game of the stack, which a per-game record cannot
// express, so there are two scopes:
//
// Game scope. Every name goes through Collection (gamectx.Scoped): the default
// game keeps the bare name, any other game uses "<game>.<name>". There is no
// cross-game fallback, so a ban or mute in game A is invisible in game B.
//
// Account scope. The names are stack level and are NEVER passed through
// gamectx.Scoped: one record per user for the whole stack, like the account
// itself (ADR-33 D4 Option B). A scoped name of a non-default game contains a
// "." and cannot equal an account name, and no code scopes an account name for
// the default game; a test asserts both.
//
//	collection                  owner  key         read/write  write mode
//	moderation                  user   current     1 / 0       version checked ("*" on creation)
//	moderation_audit            system event id    0 / 0       create-only ("*")
//	moderation_event            system event id    0 / 0       create-only ("*")
//	moderation_report           system report id   0 / 0       create "*", resolve version checked
//	account_moderation          user   current     1 / 0       version checked
//	account_moderation_audit    system event id    0 / 0       create-only
//	account_moderation_event    system event id    0 / 0       create-only
//
// The first four are game scoped, the last three are account scope. "system"
// is the empty owner, which Nakama lists as SystemUserID.
//
// # Values
//
// Game record (GameRecord): {"mute_until","ban_until","reason","actor","updated_at"}.
// Account record (AccountRecord): {"ban_until","reason","actor","updated_at","native_ban"}.
// Zero means no restriction and PermanentUntil (9999-12-31T23:59:59Z) is the
// permanent sentinel. native_ban is true while Nakama's own ban is applied for
// the account record, including after its timer has passed and before the lazy
// lift. A timed restriction is active while until > now; so a timer at exactly
// "now" has expired.
//
// Audit (Audit): {"audit_id","action","scope","actor","reason","user_id",
// "before","after","created_at"}. before and after are the record snapshots of
// the scope, null when there was none. action is one of ban, mute, lift_ban,
// lift_mute, kick, lift_expired (and report_resolve from the report leg).
//
// Event (Event): {"seq","event_id","kind","user_id","scope","until","what"?,
// "created_at"}. kind is one of ban, kick, mute, lift only; a lift event carries
// what = "ban" or "mute". The audit and the event of one change share one id:
// "%020d-%08x" of time.Now().UnixNano() and four random bytes, so the lexical
// order of ids equals the time order.
//
// Report (Report): created by the client RPC with a random 128-bit hex id,
// resolved by a version-checked update.
//
// # Atomicity
//
// Every state change writes the record, the audit and the event in ONE
// MultiUpdate (the ADR-34 admin_audit pattern). A kick writes the audit and the
// event only. A lift of both game restrictions writes one audit and one event
// per restriction. A version conflict returns ErrAborted (Nakama code 10) after
// one read and one attempt; there is no retry loop.
//
// # Operations
//
//   - Ban(game, scope): game scope writes the game record. Account scope writes
//     the account record and calls UsersBanId before the MultiUpdate; if the
//     MultiUpdate fails it calls UsersUnbanId as best-effort compensation and
//     logs. Account bans are stack-wide: the hub must restrict them to the
//     platform operator, because a server-caller check cannot tell who that is.
//   - Mute: game scope only.
//   - Lift: game scope what = ban | mute | all; account scope what = ban | all,
//     calling UsersUnbanId when the record holds the native ban (and restoring it
//     if the MultiUpdate fails).
//   - Kick: audit and event in the chosen scope, no record.
//   - LiftIfExpired: the lazy lift. Account record only: when native_ban is set
//     and ban_until has passed, call UsersUnbanId, clear the record, write the
//     account audit (lift_expired) and a lift event, in one MultiUpdate. A game
//     ban or mute needs no lift: every check compares the timer with the clock.
//
// Native calls are outside MultiUpdate. Storage versions protect records across
// Nakama processes; a striped in-process lock serializes the native calls of one
// user within one process only. Two processes lifting the same expired ban at
// once may both call UsersUnbanId; the second MultiUpdate then fails its version
// check and returns ErrAborted, which is harmless because the first one won.
//
// # Lookups
//
// GetStatus, IsBanned and IsMuted read both scopes in one StorageRead, never
// cache, and fail closed on a read or decode error (they return Banned and
// Muted true together with the error). A user is banned when the game record for
// the given game OR the account record is active, so an account ban issued while
// the user played game X also refuses game Y, and a game ban in X does not refuse
// Y. Status carries GameBanned, AccountBanned and Muted separately; Muted covers
// the game mute only, so chat must refuse when IsBanned is true as well.
//
// Cache is the chat-path helper: bounded to 100000 entries, concurrency-safe,
// default CacheTTL of 10 seconds (ADR-37 decision 2), never caches an error, and
// re-evaluates the cached until values at every read so a ban still ends on time.
// Auth and the gateway check use the uncached lookups.
//
// # Indexes
//
// The RPC leg registers these storage indexes (names are constants here):
// "moderation_event_seq.<game>" over Collection(game, EventCollection) per
// allowed game, AccountEventIndex over AccountEventCollection (both on seq),
// and AccountBanUntilIndex over AccountRecordCollection (fields ban_until,
// native_ban) for due-ban scans. There is no game ban_until index. Index query
// syntax and paging are Nakama server behaviour that nakama-common cannot show:
// treat every query as "to verify on a running Nakama", keep each query behind
// one helper, and always re-filter and sort in Go so correctness never depends
// on index order. Whether UsersBanId ends live realtime sockets and whether
// UsersUnbanId clears the ban are likewise to verify on a running Nakama.
//
// # Test double
//
// The package depends on the narrow Store interface (a subset of
// runtime.NakamaModule, asserted at compile time) and the read-only Reader.
// fake_test.go extends internal/nkfake with StorageIndexList, UsersBanId and
// UsersUnbanId; internal/nkfake itself is unchanged.
package moderation
