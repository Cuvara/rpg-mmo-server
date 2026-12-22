// Package moderation implements ADR-37 decision 3: moderation records, an
// append-only audit trail, a gateway event feed, and the lookups that auth, chat
// and the gateway use. This file describes the storage model, every RPC with its
// request and response JSON, and the Nakama behaviours still to verify on a
// running Nakama. Register wires the RPCs and the storage indexes; main.go calls it.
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
// Register registers these storage indexes (names are constants here):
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
// # RPCs
//
// Payloads are JSON objects with snake_case fields; responses are JSON objects.
// Every server-only RPC (all but report_player) is called by the hub or the
// gateway with runtime.http_key, calls econ.RequireServerCaller FIRST (before it
// parses the payload) and so refuses any client session with econ.ErrServerOnly
// (code 7). Errors reach the caller as plain *runtime.Error values with these
// codes: 3 invalid argument or payload, 5 not found, 7 permission denied,
// 8 rate limited, 10 aborted (version conflict, or a report already resolved),
// 13 internal (detail only in the server log), 16 unauthenticated. Every
// request takes an optional game_id (empty = default game "cuvara") that must be
// in the GAMES allow-list; it selects the game scope of the data. scope is
// "game" (default) or "account". actor is 1..128 bytes, reason 1..256 bytes. A
// timed restriction takes exactly one of duration_seconds (1..10 years) and
// permanent=true.
//
//	moderation_ban {game_id,user_id,actor,reason,duration_seconds,permanent,scope}
//	  -> {"ok":true,"until":int64,"scope":string}
//	  account scope also calls UsersBanId. The hub must restrict account bans to the
//	  platform operator: a server-caller check cannot tell who that is.
//	moderation_mute {game_id,user_id,actor,reason,duration_seconds,permanent}
//	  -> {"ok":true,"until":int64}                          (game scope only)
//	moderation_lift {game_id,user_id,actor,reason,scope,what}
//	  -> {"ok":true,"lifted":bool}      what = "ban"|"mute"|"all" ("mute" not in account scope)
//	moderation_kick {game_id,user_id,actor,reason,scope}
//	  -> {"ok":true}                    audit + kick event, no record change; account scope
//	  also disconnects the user's Nakama sessions (see "Ending sessions")
//	moderation_get {game_id,user_id}
//	  -> Status plus {"game_record":GameRecord|null,"account_record":AccountRecord|null}
//	moderation_check {game_id,user_id}  (gateway, at MsgAuth)
//	  -> Status: {"banned","game_banned","account_banned","muted","ban_until",
//	     "game_ban_until","account_ban_until","mute_until"}
//	moderation_events {game_id,scope,cursor,limit}
//	  -> {"events":[Event...],"cursor":string}
//	moderation_audit_list {game_id,user_id?,scope,limit,cursor}
//	  -> {"entries":[Audit...],"cursor":string}
//	moderation_reports_list {game_id,status?("open"|"resolved"),limit,cursor}
//	  -> {"reports":[Report...],"cursor":string}
//	moderation_report_resolve {game_id,report_id,actor,resolution,note?}
//	  -> {"ok":true}                    resolution 1..64 bytes, note <= 500 bytes
//	moderation_lift_expired {game_id,limit}
//	  -> {"lifted":int,"failed":int}    sweep of due native account bans
//	report_player {target_user_id,reason,note?,channel_id?,message_id?}   (CLIENT)
//	  -> {"report_id":string}
//
// moderation_get and moderation_check lazily lift an expired account ban first
// (LiftIfExpired). A failed lift is logged at warn level and ignored, because the
// timer already says the ban is over and the sweep retries the native unban; a
// failed read is an internal error (fail closed, the gateway must refuse).
//
// moderation_events is the gateway feed. scope "account" reads the account event
// stream, otherwise the stream of game_id. An empty cursor returns no events and
// the id of the newest settled event ("" when there is none): the gateway starts
// from there. A cursor returns the events with an id greater than it, ascending,
// limit 1..500 (default 100); with no newer event the cursor comes back
// unchanged. Event ids order by creation time. Only events older than
// EventSettleWindow (2 s) are returned: an id carries the time the action
// started while the event becomes visible at commit, so without the window a
// reader that had seen a newer event could pass an older one that commits later.
// The cost is up to EventSettleWindow of extra delay on a kick or ban reaching the
// gateway; the gateway also checks moderation at MsgAuth. The worst-case delay
// from a ban or kick to the end of the user's gateway and game-server session is
// therefore the gateway poll interval plus the stream delivery plus
// EventSettleWindow (ADR-37 states the first two only).
//
// The feed trusts its rows, so moderation_events returns only genuine events: a row
// must be owned by the system user, its storage key must equal its event_id, the
// id must have the form "<20 digit seq>-<8 hex>", and seq must equal the id prefix.
// Other rows are logged at warn level and skipped; they never fail the page and
// never move the cursor. Index paging follows the index cursor (at most 10 pages
// per call) so a run of rejected rows cannot starve a page. The same owner, key
// and collection filter applies to every account record the sweep reads from the
// ban_until index, and LoadRecords requires the record owner to be the user asked
// about.
//
// IsProtectedCollection(name) reports the collections only this package may write:
// moderation, moderation_audit, moderation_event, moderation_report,
// account_moderation, account_moderation_audit and account_moderation_event, bare
// or with any "<game>." prefix (the base name after the last '.' decides, like
// econ.IsSystemCollection). Nothing in this package can stop a client from writing
// to these collections: nakama-wireup must compose the predicate into the storage
// before-hooks that refuse client writes and deletes (the ledger hooks, next to
// econ.IsSystemCollection). Until it does, a user can forge its own account record
// (which can only cost its own native ban a premature unban call) and write forged
// event rows, which the feed rejects as above.
//
// moderation_lift_expired reads at most 10 index pages of limit rows per call, so
// a due ban that keeps failing to lift does not hide the ones behind it. More than
// 10*limit permanently failing due bans would still stall the sweep; every
// failure is counted in "failed" and logged.
//
// Ending sessions (two paths). A kick, and an account-scope ban, end the user's
// sessions twice over:
//
//  1. Gateway and game server, through the event feed: the gateway evicts its own
//     sockets and game connections when it reads the kick or ban event.
//  2. Nakama realtime sockets (chat, presence), directly, after the MultiUpdate
//     committed: the package lists the presences on the user's notification stream
//     (StreamModeNotifications = 0, subject = user id, hidden and visible) with
//     StreamUserList and calls SessionDisconnect(PresenceReasonDisconnect) for
//     each distinct session id. A list or disconnect failure is logged and never
//     fails the RPC, because the record, audit and event are already written.
//
// Account scope (ban and kick) disconnects ALL the user's Nakama sessions. Game
// scope (ban, kick, mute) disconnects none: runtime.Presence (nakama-common
// v1.47.0) exposes no session variables, so the sessions that belong to one game
// cannot be told apart from the others; the gateway path still applies. Lifts and
// the expiry sweep never disconnect. Neither path has been run against a running
// Nakama here (NOT_RUN); the integration leg (it-moderation) covers it.
//
// moderation_audit_list and moderation_reports_list page a system-owned
// collection in storage key order and filter in Go (user_id, status). A filtered
// page may be shorter than limit while the cursor is non-empty: keep paging until
// the cursor is empty. One call reads at most 10 storage pages.
//
// report_player is the only client RPC. It needs a session (empty caller id =
// unauthenticated, code 16), refuses a report about oneself, takes the game from
// the session variable "game", and writes ONLY the report object (system owned,
// permissions 0/0, version "*") with a random 128-bit hex id. Rate limit: per
// user, ReportBurst 3 then ReportRatePerSec 1/60 (one a minute), idle bucket TTL
// 10 minutes, code 8 when exceeded. The limiter is in process memory, so N Nakama
// instances give one user N times the rate (accepted for the single-instance MVP,
// like the social limiter).
//
// Logging: the RPC handlers attach their runtime.Logger to the context
// (WithLogger), so a failed native ban compensation is logged through Nakama's own
// logger.
//
// # To verify on a running Nakama
//
// These server behaviours cannot be proven from nakama-common or the fake and
// must be verified by the wire-up leg before this package ships:
//
//   - Index query syntax. The queries "+value.seq:>=N +value.seq:<=M" and
//     "+value.native_ban:true +value.ban_until:<=T", the order values "seq",
//     "-seq" and "ban_until", and the empty key "" meaning every key of the
//     collection. seq is a nanosecond timestamp above 2^53, so a float-backed
//     index rounds it: the queries are widened by one microsecond and the exact
//     bounds are applied in Go on the integer seq and the string event id. A
//     descending order that is ignored would make the empty-cursor answer return an
//     old event instead of the newest.
//   - That the notification stream is mode 0 (StreamModeNotifications, Nakama server
//     code that nakama-common does not export), keyed by the user id as subject, and
//     that StreamUserList with includeHidden and includeNotHidden true lists every
//     socket of the user; and that SessionDisconnect ends a socket by session id.
//   - That a MultiUpdate storage write updates the storage indexes. Every event
//     is written through MultiUpdate and the whole feed depends on it.
//   - That an index stores booleans, so that "+value.native_ban:true" matches the
//     records written with native_ban true.
//   - Whether UsersBanId ends the user's live sockets and sessions, or only blocks
//     the next authenticate. The gateway kick path does not depend on it.
//   - Whether UsersUnbanId lifts the ban completely.
//   - That an http_key RPC context carries no user id (and no session id or
//     expiry), which is what RequireServerCaller relies on.
//   - StorageRead with the system owner id and StorageList order (key ascending)
//     for system-owned collections.
//   - Whether Nakama maps a returned *runtime.Error to its status code (the
//     handlers return plain errors for this reason).
//
// # Test double
//
// The package depends on the narrow Store interface (a subset of
// runtime.NakamaModule, asserted at compile time) and the read-only Reader.
// fake_test.go extends internal/nkfake with StorageIndexList, UsersBanId and
// UsersUnbanId; internal/nkfake itself is unchanged.
package moderation
