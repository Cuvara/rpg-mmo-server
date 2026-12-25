# Changelog — Nakama Module

All notable changes to the Nakama module will be documented in this file.
Format based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Fixed
- **`TestLoginDoesNotWaitOnAnalytics` no longer fails on a loaded host.** The 50 ms
  per-call wall-clock bound measured scheduler and GC noise, not a wait: `Emitter.enqueue`
  is a bounded non-blocking select loop with no lock and no log on overflow. A probe of
  4146 logins with `-race` showed a max of 217 ms per call with analytics disabled, and
  3 GCs with 316-551 ms total stop-the-world pause. The test now runs each login in a
  goroutine with a 5 s hard cap (a login that waits on a blocked writer never returns),
  asserts a median of at most 20 ms, proves the writer was blocked when the logins
  returned, and checks that the overflow case dropped at least 49 events.

### Added
- **`admin_player_search` RPC for the customer admin console (F5).** Server-only
  (`runtime.http_key`; a client session gets code 7 before parsing). Payload
  `{game_id?, query}`; `query` is trimmed, 1..128 bytes, else code 3 `invalid_field: query`.
  Exact matches only (user id when the query is a UUID, exact username), deduplicated,
  id match first, at most 2 results. Response lists `user_id`, `username`, `display_name`,
  `create_time`, `online` and the roster of the resolved game. Go `admin.PlayerSearchRPC`,
  name `econ.RPCPlayerSearch`. `wire.proto` is unchanged.
- **Console coverage audit (F5).** The console actions ban, mute, kick, wallet adjust,
  delivery and report list/resolve were already served by `moderation_ban`,
  `moderation_mute`, `moderation_kick` (and `moderation_lift`/`moderation_get`),
  `admin_wallet_adjust`, `admin_deliver`, `moderation_reports_list` and
  `moderation_report_resolve`, each with tests. Search was the only missing RPC.
- **Analytics events export, Nakama side (hosting-platform ADR 0004, F3).** New package
  `analytics`: an emitter that appends the `login` and `purchase` events to the Redis
  stream `events:analytics` (`XADD ... MAXLEN ~ <maxlen> * type <type> payload <json>`).
  `login` is emitted in `afterAuthenticate` after the profile is ensured; `purchase` only
  after a new grant, never for a replay. Best effort and never fails the caller: a bounded
  queue (4096, drop-oldest), one drain goroutine (3 attempts, 500 ms dial and command
  deadlines), drops counted by reason (`no_sink`, `queue_full`, `publish_failed`,
  `encode_failed`). `player_id`, `purchase_ref` and the purchase `event_id` are keyed
  HMAC-SHA256 pseudonyms over `ANALYTICS_PLAYER_KEY`; no IP, email, device id, username,
  price, raw user id or raw transaction id is emitted. Hand-written RESP client (plugin
  ABI lock). New Nakama runtime env: `REDIS_ADDR`, `REDIS_PASSWORD`, `ANALYTICS_PLAYER_KEY`,
  `ANALYTICS_STREAM_MAXLEN`; the emitter is disabled when `REDIS_ADDR` or the key is unset.
  Contract: `docs/API.md` -> *Analytics events export (ADR 0004 F3)*; design:
  `docs/DESIGN.md` (2026-12-23); configuration: `docs/RUNBOOK.md` -> *Analytics events
  export*.
- **Social, moderation and matchmaking wire-up (ADR-37).** `InitModule` now registers the
  packages `moderation`, `friends`, `guild`, `matchmaking` and `chat`; every RPC, before-hook
  and realtime id is registered exactly once (`main_test.go`). Contract: `docs/API.md` →
  *Social, moderation and matchmaking (ADR-37)*; wiring choices and limitations:
  `docs/DESIGN.md` (2026-12-22); operator steps: `docs/RUNBOOK.md` → *Moderation operations*.
  - **RPCs.** Server-only (`runtime.http_key`): `moderation_ban`, `moderation_mute`,
    `moderation_lift`, `moderation_kick`, `moderation_get`, `moderation_check`,
    `moderation_events`, `moderation_audit_list`, `moderation_reports_list`,
    `moderation_report_resolve`, `moderation_lift_expired`, `match_get`. Client session:
    `report_player`, `friend_add`, `friend_accept`, `friend_remove`, `friend_block`,
    `friend_list`, `guild_create`, `guild_invite`, `guild_accept`, `guild_leave`,
    `guild_kick`, `guild_promote`, `guild_demote`, `guild_list`, `guild_get`.
  - **Moderation storage indexes** registered at start-up: `moderation_event_seq.<game>` per
    game in `GAMES`, `account_moderation_event_seq` and `account_moderation_ban_until`.
  - **Realtime and API hooks.** Chat: `ChannelJoin`, `ChannelMessageSend` (before and after),
    `ChannelMessageUpdate`, `ListChannelMessages`. Friends: seven direct friend API
    before-hooks and `StatusFollow`. Guild: thirteen direct group API before-hooks.
    Matchmaking: `MatchmakerAdd` (before and after), `MatchmakerRemove`, the matchmaker
    processor and matched callback, and disabled `PartyMatchmakerAdd`,
    `PartyMatchmakerRemove`, `MatchCreate`, `MatchJoin` and `MatchDataSend`. `main.go` also
    disables Nakama's realtime `PartyCreate` and `PartyJoin` (before-hooks returning
    `nil, nil`, ids checked against `rtapi.Envelope` at start-up; ADR-37 decision 1): the
    storage party in `social` is the only party. `registerSocial` now returns the chat
    limiter stop func, so a later `InitModule` failure (leaderboard setup) stops the cleanup
    goroutine too.
  - **Reader adapters in `main.go`.** Chat gets the default word list, a per-user send
    limiter (1 message/s, burst 5), the storage party reader, a guild reader over Nakama
    group metadata `game`, a moderation reader over one shared 10 s `moderation.Cache`, and
    `friends.Blocked` as the block reader; the map catalog is `nil` (any well-formed map id).
    The matchmaker ban check is `moderation.IsBanned`, uncached.
  - **Storage guard composed in `ledger`.** `BeforeWriteStorageObjects` and
    `BeforeDeleteStorageObjects` now refuse client writes and deletes of moderation
    collections (`moderation.IsProtectedCollection`, `system_collection: <collection>`),
    guild collections (`guild.IsGuildCollection`, `guild collections are server-owned`) and
    the other server-written social collections `friend`, `mm_ticket`, `match`,
    `whisper_room`, `party` and `party_member` (constants of `friends`, `matchmaking`,
    `chat` and `social`, `system_collection: <collection>`) next to the economy system
    collections, all code 7, in any game scope, with tests. A client can create a storage
    object it owns when none exists, so an unguarded `friend` row would forge a friend edge
    (and let `StatusFollow` follow a stranger) and an unguarded `mm_ticket` row would forge
    a ticket record. Nakama allows one hook per API, so `ledger` composes the predicates
    instead of each package registering its own. `characters` and `player` stay unguarded.
- **Economy v1, Nakama leg (ADR-34).** Contract: `docs/API.md` → *Economy v1*; rationale:
  `docs/DESIGN.md` (2026-11-26). Nakama owns account-held currencies; character-held
  currencies and items stay with the game server and are handed over as deliveries. With no
  catalog published every path behaves as before: `gold` only, 10 gold per kill.
  - **Package `econ`** — the contract: RPC and collection names, refusal reasons and codes,
    request/response and stored-record types, catalog types and `DefaultCatalog()`,
    `RequireServerCaller`, `ResolveGame`, and the `NK` subset of `runtime.NakamaModule`.
    `internal/nkfake` is its in-memory fake for tests.
  - **Catalog** (`catalog/`): one versioned document per game in `economy_catalog`
    (`current` plus immutable `v<n>`). `admin_catalog_publish` (server-only) validates it
    (unique ids, every reference resolves, default-locale text, asset refs
    `{url, sha256, width, height}`, visual keys), requires `expected_version`, supports
    `dry_run`, and refuses removing a published currency or item (`resource_removed`) or
    changing a published currency's holder (`holder_changed`). `catalog_get` (client session,
    1/s burst 10 per user, or server) returns the current or a history version, with an
    `if_hash` not-modified poll.
  - **Ledger** (`ledger/`): `economy_apply` (server-only) applies an account-side changeset
    `{operation_id, reason, catalog_version, entries}` once: create-only receipt in
    `economy_receipts`, version-checked `economy_state`, and the wallet change with the ledger
    on, in one `MultiUpdate`; negatives and caps refused as a whole; a replay returns the
    stored result. `ledger.Apply` is reused by the operator and purchase RPCs.
  - **Operator RPCs** (`admin/`, server-only, `actor` and `reason` required):
    `admin_wallet_adjust` (wallet + receipt + `admin_audit` record with before/after in one
    `MultiUpdate`), `admin_deliver` (create-only `deliveries` object for character-held
    resources), `delivery_list_pending` and `delivery_ack` for the game server,
    `admin_ledger_list` and `admin_purchase_list` (paged).
  - **Purchases** (`purchase/`): `PurchaseValidator` with a fake store (enabled only by the
    runtime env `ECONOMY_FAKE_PURCHASES=true`), Apple and Google wrappers over Nakama's
    validators and a Steam wrapper over an injected `SteamTxnClient` (no client wired in v1:
    `store_unavailable`). `purchase_validate` (client session only, 1/s burst 5 per user)
    grants a bundle once per `<store>.<transaction_id>`: account entries through
    `ledger.Apply`, the rest as a delivery, with a system-owned `purchases` record in the same
    `MultiUpdate`; a resubmission returns the stored result; a transaction of another user is
    refused. Synthetic fixtures only.
  - **`reward_kills` v2**: `kills_by_type` resolved through the catalog reward tables (table
    for the mob type, else `*`, else the built-in 10 gold); v1 `kills` still accepted;
    account-held entries only; caps clamp and are reported in `capped`; response adds
    `granted`, `catalog_version`, `capped` and keeps `gold`.
  - **Storage before-hooks**: client writes and deletes to `economy_catalog`,
    `economy_receipts`, `economy_state`, `admin_audit`, `deliveries`, `purchases` and
    `reward_receipts`, bare or game-scoped, are refused with `7 system_collection`.
  - **Wiring** (`main.go`): every RPC above and both before-hooks are registered;
    `ledger.CatalogSource` is set to `catalog.Load` at start-up. All collections and wallet
    keys are scoped per game with `gamectx.Scoped`.
  - **Docs and probe**: `docs/RUNBOOK.md` gains *Economy v1 operations* (publish, adjust,
    deliver, inspect, fake validator, refusals); `scripts/probe-economy.sh` covers the new
    flows (E0-E7, with `PROBE_GAME` and opt-in `PROBE_PUBLISH`); it has not been run against
    a live stack yet.
  - `go.mod`: `google.golang.org/protobuf` is now a direct dependency (`internal/nkfake`).
- **Multi-game auth, ADR-33 leg 4 (D1 Option B).** One Nakama serves several games; the
  game travels as the Nakama session variable `game`. Default-game (`cuvara`) behaviour is
  unchanged.
  - **Package `gamectx`** (`gamectx/`), importable by the data packages (task l4-data).
    `VarGame` = `"game"`. `EnvGames` = `GAMES`, the allow-list read from the Nakama runtime
    env (process env fallback only when the runtime env has no `GAMES` key): absent or blank
    = `cuvara` only; set = exactly the listed games, comma-separated, trimmed, de-duplicated,
    with **no implicit `cuvara`**; any entry failing `^[a-z][a-z0-9]{1,23}$` makes
    `InitModule` fail (`configure allowed games: …`). `GameFromVars(ctx, vars)` validates a
    `vars` map (absent `game` = `cuvara`). `GameFromContext(ctx, payloadGameID)`: with a
    session, the session var wins (absent = `cuvara`) and a non-empty payload `game_id`
    that differs is refused (`ErrGameMismatch`, code 7); without a session (`http_key`
    caller) the payload selects the game and context vars are ignored; the result must be in
    `GAMES` (`ErrGameNotAllowed`, code 3). `Scoped(game, name)` returns `name` for `cuvara`
    and `<game>.<name>` otherwise.
  - **Before hooks on every auth method and on session refresh.** New
    `BeforeAuthenticateApple`, `Custom`, `Device`, `Facebook`, `FacebookInstantGame`,
    `GameCenter`, `Google`, `Steam` and `BeforeSessionRefresh` refuse a `vars.game` outside
    `GAMES` with code 3. An omitted or empty `vars` keeps the refresh token's vars
    (real Nakama cannot tell an empty map from an absent one; proven against Nakama
    3.40.0); a non-empty `vars` object is validated as a replacement like a login.
  - **`gid` in `gateway_token`.** The RPC resolves the caller's game through
    `GameFromContext`, mints it as the `gid` claim through `shared/jwt`'s `SignWithGame`
    (omitted for `cuvara`, so the default token shape is unchanged) and echoes it as the
    response's `game_id` (also omitted for `cuvara`). The request may carry an optional
    `game_id`, which must equal the session game. New `auth.IssueGatewayTokenForGame`.
  - **Per-game roster check.** `character_id` is checked by `character.Owns` against the
    session game's roster, `Scoped(game, "characters")`: `characters` for `cuvara`,
    `<game>.characters` for any other game, with no fallback to `characters`.
  - **Per-game profile** `<game>.player`/`profile`, created on the first game-scoped login,
    by the after-authenticate hooks **and** by `gateway_token`, so a player whose account
    predates the game gets one on their first token. New `auth.EnsureGameProfile`
    (idempotent read-then-write, like `EnsureProfile`).
  - **Tests.** `gamectx` (allow-list parsing, env precedence, resolution, mismatch,
    `Scoped`, runtime error codes), every before hook, `gateway_token` game paths (no `GAMES`
    = no `gid`, rejections, `<game>.characters` roster, profile created once), and
    `TestSessionRefresh_GameVarSeenByPlugin` / `TestGameFromContext_AfterSessionRefresh`
    for what the plugin sees across a refresh. `auth/refresh_localstack_test.go`
    (build tag `localstack`) proves on a real Nakama that a refresh keeps `vrs.game` and
    the refreshed session still mints `gid`; it is **HUMAN_REQUIRED** until run against a
    local stack (see `docs/RUNBOOK.md`).
- **Multi-game data, ADR-33 leg 4 (D4 Data under B).** Nakama data is per game; `cuvara`
  keeps its bare names, data and payloads, so no migration.
  - **Optional payload `game_id`** on `reward_kill`, `reward_kills`, `submit_kill`,
    `party_get` and `party_join`, resolved by `gamectx.GameFromContext`. It selects the game
    only when the call has no session (the game server's or the gateway's `http_key` call);
    absent = `cuvara`. With a client session (`party_get`, `party_join`) the session var
    `game` decides and a differing `game_id` is refused with code 7. A game outside `GAMES`
    is refused with code 3 before any storage, wallet or leaderboard access; an invalid
    `GAMES` at request time answers code 13.
  - **Per-game leaderboards.** `SetupLeaderboards(ctx, logger, nk, games)` (was
    `(ctx, logger, nk)`) creates `<game>.kills_alltime` (authoritative, desc, incr, no reset)
    for each non-default game in `GAMES`, with the same authoritative check and
    `LEADERBOARD_MIGRATE=recreate` rule per board. `kills_alltime` is always ensured and stays
    `cuvara`'s.
  - **Ledger metadata `game_id`** on `reward_kill` and `reward_kills` wallet updates for a
    non-default game; omitted for `cuvara`, so its ledger rows are unchanged.
  - New `economy.CurrencyGold` (`"gold"`), the unscoped wallet currency key.
  - **Tests.** `TestSubmitKill_NonDefaultGameWritesScopedLeaderboard`,
    `TestRewardKills_NonDefaultGameWritesScopedLeaderboardAndGold` (write `<game>.kills_alltime`,
    not `kills_alltime`, and credit `<game>.gold`), `TestRewardKill_NonDefaultGameCreditsScopedGold`,
    `TestMutationRPCs_DefaultGamePreservesDevelop`, `TestGetLeaderboard_GameFromSession`,
    `TestSetupLeaderboards_Games` (`economy/game_test.go`); `TestRosterGameIsolation`,
    `TestRosterDefaultGameAliases`, `TestRosterRPCGame` (`character/character_game_test.go`);
    `TestPartyRPCs_CannotCrossGames`, `TestPartyMembership_OnePartyPerGame`,
    `TestPartyGetRPC_ServerGame` (`social/party_game_test.go`).
- **Character roster RPCs (ADR-31): `character_list`, `character_create`, `character_delete`**
  (`character/`), registered in `InitModule`. One version-checked storage object per user
  (collection `characters`, key `roster`, owner-read / server-write), so concurrent creates
  cannot exceed the slot cap or share a slot. Character ids are UUID v4. Slot cap (4) and name
  rule (3..16 of `[A-Za-z0-9_]`) are **placeholders pending design**, named as such in code and
  `docs/API.md`. Rate limited per user (shared create/delete bucket 0.2/s burst 5; list 1/s
  burst 10). No outbound calls; deleting a character does not touch game-state rows.
- **`gateway_token` accepts `character_id`.** Checked against the caller's roster ("not yours"
  and "unknown" both answer code 5 `character not found`) and minted as the `cid` claim, echoed
  as `character_id` in the response. Absent = no claim = default character (unchanged
  behaviour). New `auth.IssueGatewayTokenForCharacter`.
- Client follow-up (`client-integration`): character-select UI over these RPCs, and the plugin
  must be rebuilt (`make plugin`) before the RPCs exist in a running Nakama.
- **Party, as four Nakama RPCs over the storage engine** (`social/`, roadmap item C2). `party_create`,
  `party_join`, `party_leave`, `party_get`, registered from `main.go`. Capped at **4 members**
  (`social.MaxPartyMembers`, the number the root `CLAUDE.md` states under Social); the 5th join is
  refused with gRPC code `9` and a typed `party is full`, not a silent no-op.
  - **Not** Nakama's realtime/socket Party API. This client talks to Nakama over HTTP for meta and
    keeps its sockets for the gateway and the game server (ADR-3), and realtime party state is not
    addressable from a `runtime.http_key` call — which it has to be, because the gateway verifies
    party membership before allocating a dungeon instance. `party_get` is the one party RPC that
    accepts **both** a client session and an `http_key` call, for exactly that; the three mutations
    act on "the caller" and reject a subject-less `http_key` call with code `16`.
  - **The member cap is held by a storage version check, not by a read.** Two players joining a
    3-member party at the same moment both read 3, both compute 4, and a read-then-write check lets
    both commit — 5 members. Every mutation is instead one `nk.MultiUpdate` carrying the party
    record at the version read this attempt **and** the per-user membership index create-only
    (`"*"`), so Nakama rejects the whole update if either check fails: one join commits, the other
    re-reads a full party and is answered `party is full`. Bounded at 5 attempts, re-validating on
    each; exhausting the budget returns code `10` (`ABORTED`), the one party error worth retrying.
    A test drives real goroutines through a version-enforcing in-memory store with a barrier
    holding every racer at the same version. Removing the cap check makes it report 6 members in a
    4-member party; removing the `Version` field makes admitted joiners vanish from the party.
  - **A user is in at most one party, and joining another one fails** (`already in a party`) rather
    than silently moving them: auto-leaving turns an additive-looking call destructive — a mistyped
    or replayed join by a party leader would transfer that leadership away, or delete the party if
    they were its last member. Re-joining the party you are already in **is** idempotent success,
    so a client retrying after a timeout is not told "already in a party" about its own party.
  - Leader leaving transfers leadership to the longest-standing remaining member; the last member
    leaving deletes the party record in the same update as their index, so a party never outlives
    its members. Two torn states that would otherwise strand a player are cleared by `party_leave`:
    an index whose party is gone, and an index pointing at a party that does not list the user.
  - Party records are **system-owned** with permissions `0/0`, so no client can read or write party
    state through Nakama's public storage API — only through these RPCs, which are what enforce the
    cap and the leadership rules.
  - The three mutations share one per-user token bucket (`PartyWriteRatePerSec` 0.5/s, burst 10),
    because the abuse shape is a create/leave loop and per-RPC buckets would let it run at the sum
    of the limits. `party_get` is **not** limited: the gateway's calls carry no user id to key on,
    and keying them to the empty string would let one player throttle the cluster's dungeon
    allocations. Same per-process caveat as `gateway_token`.
  - `docs/API.md` gains the RPC reference (payloads, the full error/code table, the storage
    records), `docs/DESIGN.md` the rationale, and `docs/README.md` no longer lists party as
    Planned. Friends, chat, guild, presence and matchmaking remain not started.

### Security

- **`NAKAMA_HTTP_KEY` must now be set and non-default for any deployed environment** (ADR-24). It
  authenticates `reward_kill`, `reward_kills` and `submit_kill` — the server-only RPCs
  `economy/caller.go:requireServerCaller` guards — and it was running at Nakama's published default
  everywhere, because CD never wrote the variable. See `backend/deploy/CHANGELOG.md` for the
  measurement and the gate.

### Documentation

- **`backend/TEAM.md`'s "Nakama <-> GameServer: Internal RPC (signed) for reward granting" was
  backwards on both counts and is corrected.** The plugin makes **no outbound network calls at
  all**; the **C# game server calls Nakama** (`GameServer/Nakama/NakamaClient.cs`). And the call is
  **not signed** — it authenticates with `runtime.http_key` in the **query string**, which is a
  static bearer secret in a URL, so it lands in access logs even once the hop is TLS.

### Security
- **Economy mutation RPCs are server-only** (audit 2026-09-07 F01, P0). `reward_kill`,
  `reward_kills` and `submit_kill` take the beneficiary `user_id` from the payload, and
  Nakama exposes every registered RPC to authenticated clients as well as to
  `runtime.http_key` callers — so any logged-in client could grant itself (or anyone)
  gold and score. A shared guard, `economy.requireServerCaller`, now rejects any
  invocation whose context carries a client-session marker (`RUNTIME_CTX_USER_ID`,
  `RUNTIME_CTX_SESSION_ID` or `RUNTIME_CTX_USER_SESSION_EXP`) with gRPC code 7
  (`PERMISSION_DENIED`, HTTP 403, message `server-only rpc`) **before the payload is
  parsed** and before any `WalletUpdate`/`LeaderboardRecordWrite`. `runtime.http_key`
  calls carry none of those markers, so the game server's `NakamaClient`
  (`/v2/rpc/<id>?http_key=…`) is unaffected. `get_leaderboard` (read) and
  `gateway_token` (client RPC by design) are unchanged.
- **`kills_alltime` leaderboard is authoritative** (F02, P1). It was created with
  `authoritative=false`, letting clients write their own scores through Nakama's public
  `WriteLeaderboardRecord` regardless of the RPC guard. Because `LeaderboardCreate` is
  idempotent and never alters an existing board, `SetupLeaderboards` now looks the
  board up first (`LeaderboardsGetId`); an existing non-authoritative board makes
  **InitModule fail** with the fix in the error message rather than deleting data or
  silently leaving the hole open. Data-preserving migration is one SQL update plus a
  Nakama restart (`UPDATE leaderboard SET authoritative = true WHERE id =
  'kills_alltime'`, see `docs/RUNBOOK.md`); `LEADERBOARD_MIGRATE=recreate` in the
  runtime env opts into delete-and-recreate for disposable dev/staging boards. Chosen
  over auto-recreate because a start-up hook must not destroy player records on its
  own, and over log-and-continue because that keeps a P1 open unnoticed.

### Fixed
- **`reward_kills` is exactly-once per `batch_id`** (audit 2026-09-07 F06, P1). The
  batch id was only metadata; a retry under a new id after a post-commit connection
  failure granted twice, and the game server's answer to that — dropping any batch whose
  outcome was unknown — lost gold instead. A receipt (storage collection
  `reward_receipts`, key = `batch_id`, owner = user, read/write 0) is now written
  **create-only** in the same `nk.MultiUpdate` transaction as the wallet update, so gold
  and receipt commit or roll back together. A resent id is replayed from the receipt
  (`replayed: true`, no wallet change); a duplicate racing past the lookup loses the
  version check and its whole transaction rolls back. Chosen over a separately written
  dedupe marker because only the one-transaction form closes the crash window between
  marker and grant. `batch_id` is now **required** (code 3 when empty).
- **Leaderboard failure after the grant is no longer a silent success.** The response
  carries `status: "granted" | "partial"`; `partial` means gold committed, score not.
  A replay of the same batch id retries **only** the leaderboard until it lands
  (`leaderboard_done` in the receipt), so score converges without a second grant. The
  residual double fault (score written, receipt update failed, batch replayed) is a
  bounded score over-count, logged as `receipt update failed for batch …` (ADR-6).
- **Over-cap batches are rejected with a machine-readable code** (F07). `kills` outside
  1..1000 returns gRPC code 11 `OUT_OF_RANGE` (`economy.CodeKillsOutOfRange`) instead of
  the generic 3, so the game server can split rather than treat it as malformed. Nothing
  is granted, so the parts may take new ids.

### Added
- `economy.ErrServerOnly`, `economy.LeaderboardMigrateEnv`.
- `scripts/probe-economy.sh` — dependency-free (bash + curl + python3) live probe of
  F01/F02/F06/F07 against a running Nakama: session calls → 403, `http_key` grant,
  replay with unchanged wallet, code 11 over cap, missing `batch_id`, authoritative
  board refusing client writes, server-side score = 3. Documented in `docs/RUNBOOK.md`
  ("Live probe after deploy").
- `economy.ReceiptCollection`, `CodeKillsOutOfRange`, `StatusGranted`, `StatusPartial`;
  response fields `status`, `replayed`, `balance` (`gold` now means gold granted for the
  batch, on original and replay alike).
- Tests: same `batch_id` twice → one wallet update and one leaderboard write; racing
  duplicate loses the create-only version check and is answered as a replay;
  `MultiUpdate` failure leaves no receipt and the resend is granted fresh; receipt lookup
  failure grants nothing; `partial` then replay converges the score with exactly one
  grant; out-of-range kills → code 11 with zero calls; receipt write is create-only and
  server-only.
- Table-driven tests: guard accepts server (no-session) context and rejects user id /
  session id / session expiry; all three mutation RPCs reject a client session before
  parsing with zero granter calls; server caller still grants; `SetupLeaderboards`
  creates `authoritative=true`, leaves an authoritative board alone, fails on a legacy
  board by default, and deletes+recreates only on opt-in.

### Changed
- **Storage before-hooks of `ledger` now guard three collection families** (economy system,
  moderation, guild) instead of the economy ones only. A client write or delete of
  `moderation`, `moderation_audit`, `moderation_event`, `moderation_report`,
  `account_moderation`, `account_moderation_audit`, `account_moderation_event`,
  `guild_member` or `guild_invite` (bare or `<game>.<name>`) is refused with code 7. This
  closes the gap the `moderation` package documents: a client could forge its own account
  record or event rows.
- **Docs and module status** (`docs/API.md`, `docs/DESIGN.md`, `docs/RUNBOOK.md`,
  `docs/README.md`, `CLAUDE.md`): social, matchmaking and moderation are no longer listed as
  planned or not started, and the 2026-09-12 note that chat was "not built" is superseded by
  the ADR-37 chat hooks (Nakama's realtime socket for chat only; the party stays
  storage-backed).
- **`BeforeAuthenticateEmail` and the after-authenticate hooks are game-aware (ADR-33).**
  `BeforeAuthenticateEmail` refuses a disallowed `vars.game` (code 3) before validating
  credentials; `AfterAuthenticateDevice` / `AfterAuthenticateEmail` create the profile in
  `Scoped(game, "player")`. For `cuvara` that is still `player`, so default-game behaviour
  is unchanged. `docs/API.md`, `docs/DESIGN.md`, `docs/README.md` and `docs/RUNBOOK.md`
  describe `GAMES`, the client `vars` contract, the hooks, `gid` and the local-stack test.
- **Game-scoped names in `character/`, `economy/` and `social/` (ADR-33 D4).** The roster
  collection `characters`, the wallet currency key `gold`, the receipt collection
  `reward_receipts`, the party collections `party` and `party_member` and the leaderboard id
  `kills_alltime` are all resolved through `gamectx.Scoped(game, …)`: bare for `cuvara`,
  `<game>.<name>` for any other game, with no fallback across games. A party, its membership
  index and a roster belong to one game; a user can be in one party per game.
  - Client RPCs (`character_list`, `character_create`, `character_delete`, `party_create`,
    `party_join`, `party_leave`, `party_get` with a session, `get_leaderboard`) use the
    session var `game`. `get_leaderboard` reports the board it read in `leaderboard_id`; an
    `http_key` call to it reads `kills_alltime`.
  - `character.ReadRoster`, `List`, `Create`, `Delete`, `Owns` and `social.CreateParty`,
    `JoinParty`, `LeaveParty`, `GetParty` take a `game` argument.
  - `gateway_token` checks `cid` through the scoped `character.Owns` for every game,
    replacing the separate non-default-game path.
  - `docs/API.md`, `docs/DESIGN.md`, `docs/README.md` and `docs/RUNBOOK.md` describe the
    scoped names, the payload `game_id` rules and the per-game leaderboards.
- `docs/API.md`, `docs/RUNBOOK.md`, `docs/DESIGN.md`, `docs/README.md` describe the
  server-only contract, error code 7, the leaderboard migration, the exactly-once
  receipt mechanics, `status`/`replayed`, code 11, receipt retention and how to audit
  a disputed batch.

### Removed
- `auth/roster_game.go` (`ownsGameCharacter`), the non-default-game roster check added with
  the multi-game auth work. The scoped `character.Owns` covers every game (ADR-33 D4).

## [0.9.0] - 2026-09-05

### Added
- **`reward_kills` RPC — gold and leaderboard score for a batch of kills in one call**
  (rpg-mmo-server#233). The per-kill `reward_kill` + `submit_kill` pair cost 2 HTTP
  requests and 2 separate meta-DB transactions per mob kill — ~133 commits/s at 200
  players on the grindy end, the first thing to saturate a shared small-VPS Postgres.
  Both operations are increments, so one call per killer per game-server flush is
  semantically identical. The error contract is explicit and load-bearing: an error
  means NOTHING was granted (safe to re-queue); once the wallet update succeeds the
  call always reports success, surfacing a leaderboard failure in the response body
  instead — an error there would invite a retry that grants the gold twice (ADR-6:
  bounded score loss acceptable, double gold not). `kills` capped at 1000 per batch so
  a corrupted payload cannot mint unbounded gold; `batch_id` recorded in wallet
  metadata as the audit trail and future idempotency slot. Unit tests drive the core
  through a two-method mock: single-call grant, all reject-before-grant shapes, and
  both halves of the error contract.

- **RUNBOOK: two silent leaderboard failure modes**, both found in one live
  investigation where "the leaderboard is broken" was two deploy gaps and zero code
  bugs: a stale `nakama.so` (module mtime predated the commit registering
  `get_leaderboard`/`submit_kill`, so Nakama answered `RPC function not found` /
  `Leaderboard not found` while every older RPC worked), and a game server launched
  without `NAKAMA_URL` (it logs one `Nakama: disabled` line at startup and then skips
  every kill submit with no further trace). The new troubleshooting rows carry the
  exact symptoms, the mtime-vs-`git log` check, and the rebuild-with-container-stopped
  sequence the bind-mount file lock forces on Windows/WSL hosts.

### Changed
- **`reward_kill`'s per-kill Info log demoted to Debug** — 20+ lines/s at 200 players,
  part of the same per-kill amplification `reward_kills` removes. The RPC pair stays
  registered for compatibility; `docs/API.md` documents all four economy RPCs and
  marks the pair legacy.

- **The repo-level `CLAUDE.md` listed this module as `Planned`** while `auth/` and
  `economy/` were both implemented and under test. That row is the first thing anyone
  reads when deciding where a piece of work belongs, so it was routing auth and economy
  questions away from code that already answers them. Now `Partial`, naming what exists
  (`auth/`, `economy/`) and what does not (social, matchmaking).

### Added
- Rate limiting on the `gateway_token` RPC: 0.2 calls/s sustained, burst 5, per
  authenticated user id (not per IP — callers are authenticated here, and carrier
  NAT would otherwise collapse thousands of players into one bucket). Over-limit
  calls return `ErrRateLimited` (gRPC `RESOURCE_EXHAUSTED`, code 8) before any
  work is done. Built on `shared/ratelimit` with TTL eviction
- ⚠️ **Multi-instance caveat**: the limiter is in-process. N Nakama instances
  admit N x the limit for a given user. Accepted for the MVP (single-instance
  deployment tiers); a Redis-backed counter is the production upgrade (ADR-8)

### Changed
- `IssueGatewayToken` signs with `jwt.Keyring`, so a rotating
  `JWT_SECRET="new,old"` signs with `new` only. Previously the whole
  comma-separated string would have been used as a literal secret

### Changed
- Bump Go version to 1.26 (align with CI and gameserver)

### Added
- `main.go` — `InitModule` plugin entry point registering all auth hooks and RPCs
- `auth` package:
  - `gateway_token` RPC — issues a realtime session JWT (HS256) for the authenticated
    user, signed with `shared/jwt` so the Gateway verifies it locally with the shared
    secret (claims: `sub`, optional `sid`, `iat`, `exp`; TTL = `constants.SessionTTL`)
  - `AfterAuthenticateDevice` / `AfterAuthenticateEmail` hooks — idempotent player
    profile bootstrap in Nakama storage (`player` / `profile`: level, created_at,
    display_name; public read, server-only write)
  - `BeforeAuthenticateEmail` hook — email format and password length validation with
    proper gRPC error codes (`invalid email address`, `password too short`)
  - `LoadConfig` — reads `JWT_SECRET` from `runtime.RUNTIME_CTX_ENV` with fallback to
    `shared/config`
- Unit tests (table-driven, 11 tests / 34 subtests) with a minimal `runtime.NakamaModule`
  mock: token issuance verified via the `shared/jwt` verifier, first-login vs existing-login
  profile creation, credential validation cases
- Dependencies: `github.com/heroiclabs/nakama-common`, `shared` via `replace ../shared`
- Docs: `docs/README.md` (build `.so` via `heroiclabs/nakama-pluginbuilder`, run, config),
  `docs/API.md` (RPC + hook reference), `docs/DESIGN.md` (dated decisions),
  `docs/RUNBOOK.md` (deploy/rollback/troubleshooting)
- Initial module setup with go.mod (`github.com/duycuong/rpg-mmo/nakama`)
- CLAUDE.md agent instructions for Nakama Engineer role
