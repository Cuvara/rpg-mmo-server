# Nakama Module — Runbook

> Stub. Expand as economy/leaderboard/social land.

## Deploy a new plugin build

1. Build the `.so` with the plugin builder image matching the running Nakama
   version (see `README.md` → *Building the plugin `.so`*).
2. Copy the artifact into the Nakama modules volume (`/nakama/data/modules`).
3. Restart the Nakama container. Nakama loads plugins only at start-up.
4. Check the logs for `rpg-mmo nakama module loaded in <n>ms`.

## Rollback

Restore the previous `.so` from the modules volume backup and restart Nakama.
The plugin is stateless; no migration is involved for the auth scope. Rolling
back *past* the authoritative-leaderboard change is safe: an older build will
happily use an authoritative board, it just stops enforcing the caller guard.

## Migrate a non-authoritative `kills_alltime` leaderboard

Builds before this change created `kills_alltime` with `authoritative=false`,
which lets any client post its own score through Nakama's public
`WriteLeaderboardRecord`. The board is now created authoritative, but Nakama's
`LeaderboardCreate` is idempotent and **never alters an existing board**, so an
existing deployment keeps the old flag until it is migrated. On start-up the
module looks the board up (`nk.LeaderboardsGetId`) and, if it finds it
non-authoritative, **refuses to load** with:

```
setup leaderboards: leaderboard kills_alltime exists with authoritative=false, so clients can write their own scores; fix: …
```

Pick one:

**A. Keep the records (production).** Nakama has no runtime or Console call
that flips the flag in place, so change the row directly and restart — Nakama
caches leaderboards in memory at start-up, the restart is what makes it take
effect:

```bash
docker compose exec postgres psql -U "${POSTGRES_USER:-nakama}" -d "${POSTGRES_DB:-nakama}" \
  -c "UPDATE leaderboard SET authoritative = true WHERE id = 'kills_alltime';"
docker compose restart nakama
```

Verify: `SELECT id, authoritative FROM leaderboard WHERE id = 'kills_alltime';`
shows `t`, and the Nakama log reads `Leaderboard kills_alltime ready (authoritative, …)`.

**B. Discard the records (dev / staging).** Set `LEADERBOARD_MIGRATE=recreate`
in Nakama's runtime env (`--runtime.env LEADERBOARD_MIGRATE=recreate`, or the
process env) and restart once. The module calls `nk.LeaderboardDelete` then
`nk.LeaderboardCreate(…, authoritative=true, …)`, logs a WARN, and every
existing `kills_alltime` record is gone. Remove the variable afterwards; it is
a one-shot switch, not a setting. Equivalent by hand: delete the leaderboard in
the Nakama Console (Leaderboards → `kills_alltime` → Delete) and restart.

Either way the guarded RPCs (`reward_kills` etc.) keep working unchanged: they
run inside the runtime, which is exactly the writer an authoritative board
admits.

## Live probe after deploy

`scripts/probe-economy.sh` proves the economy boundary against a **running**
Nakama, end to end, with nothing but bash, curl and python3. Run it after every
plugin deploy that touches `economy/`, `econ/`, `catalog/`, `ledger/`, `admin/`
or `purchase/`; it takes a few seconds and exits non-zero on any failure. A
`SKIP` line is a check the stack cannot run as configured (see below); it does
not fail the probe.

```bash
NAKAMA_URL=http://localhost:7350 NAKAMA_SERVER_KEY=defaultkey NAKAMA_HTTP_KEY=defaulthttpkey \
  backend/nakama/scripts/probe-economy.sh
```

| Env | Default | Meaning |
|-----|---------|---------|
| `NAKAMA_URL` | `http://localhost:7350` | Nakama HTTP API |
| `NAKAMA_SERVER_KEY` | `defaultkey` | `--socket.server_key`; used to create the throwaway device account |
| `NAKAMA_HTTP_KEY` | `defaulthttpkey` | `--runtime.http_key`; the server-to-server credential |
| `NAKAMA_CONTAINER` | unset | Optional; if set and `docker` exists, tails the leaderboard start-up log lines |
| `PROBE_GAME` | unset (`cuvara`) | Optional non-default game id (must be in `GAMES`): the account logs in with `vars.game` and every `http_key` call carries `game_id` |
| `PROBE_PUBLISH` | unset | `1` publishes the probe catalog content for real (`probe_gem` account currency, `probe_token` character currency, `probe_gems` bundle with a `fake` product). A published currency can never be removed again, so **only on a throwaway dev stack or a probe game** |

It creates one probe account and leaves it behind with its gold, plus (when
those round trips run) a probe character, one acked delivery, a purchase
record and one `probe_scratch` storage object. The delivery round trip needs a
character-held resource in the catalog and the fake purchase round trip needs
Nakama's `ECONOMY_FAKE_PURCHASES=true` and a bundle with a `fake` product;
otherwise each prints `SKIP`. On a dev stack, `PROBE_PUBLISH=1` plus the fake
flag runs everything. What each `PASS` line proves:

| PASS line | Proves |
|-----------|--------|
| `device auth` | Nakama is up and the server key is right |
| `reward_kills / reward_kill / submit_kill via session -> 403` | F01: a client session cannot reach any mutation RPC (`server-only rpc`, code 7) |
| `first grant status=granted replayed=false gold=30` | F06: the `http_key` path still grants, and the guard did not break the game server's call shape |
| `replay same batch_id -> replayed=true gold=30` | F06: the receipt exists and a resend is answered from it |
| `wallet unchanged by replay` | F06: the replay did not touch the wallet — exactly-once |
| `kills=1001 rejected with code 11` | F07: the over-cap refusal is machine-readable (`OUT_OF_RANGE`), nothing granted |
| `missing batch_id rejected` | F06: the idempotency key is mandatory |
| `client record write rejected` | F02: `kills_alltime` is authoritative — Nakama refuses a client's own `WriteLeaderboardRecord` |
| `server-side score for probe user = 3` | F02/F06: the server path did write the score, exactly once (3 kills, not 6 after the replay) |
| `<rpc> via session -> 403 server-only` (E0) | Every new server-only economy RPC refuses a client session before reading the payload |
| `catalog_get via session / http_key` (E1) | The catalog read works for both callers; `if_hash` answers `not_modified` |
| `publish dry run … -> unresolved_reference / catalog_version_conflict / resource_removed / holder_changed` (E1) | Validation and the ADR-34 decision 2 publish rules refuse, without writing |
| `admin_catalog_publish -> version n+1` (E1, `PROBE_PUBLISH=1`) | A real publish writes the next version |
| `economy_apply +25 gold`, `replay`, `operation_id_reused`, `insufficient_balance` (E2) | The ledger applies once per operation id, refuses a reused id with other entries, and refuses a negative result whole |
| `admin_wallet_adjust`, `replay`, `without actor`, `admin_ledger_list … once` (E3) | Operator adjust with audit is exactly-once and shows up in the ledger with its actor |
| `admin_deliver of an account currency -> wrong_holder`, deliver / list / ack / ack replay (E4) | Placement by holder, and the delivery hand-over to the game server |
| `reward_kills v2 {probe_mob:2} -> gold=…`, replay, `ambiguous_kills` (E5) | v2 kills resolve through the catalog reward tables (20 gold with no catalog) exactly once |
| `purchase_validate via http_key -> session_required`, fake grant, replay, `admin_purchase_list` (E6) | A purchase is granted once per store transaction id and recorded |
| `client write to <collection> -> 403 system_collection`, delete, `non-system collection still allowed` (E7) | The storage before-hooks refuse client writes to every economy collection (also game-scoped) and nothing else |

## Serve another game (ADR-33)

1. Add the game id to `GAMES` in Nakama's runtime env, keeping `cuvara`:
   `--runtime.env "GAMES=cuvara,foo"` (see `README.md` → *Configuration*).
2. Restart Nakama and check the log for `allowed games: [cuvara foo]`. An invalid
   entry stops start-up with `configure allowed games: …`.
   The same start-up creates the game's leaderboard; look for
   `Leaderboard foo.kills_alltime created (authoritative, …)` (or `ready` on
   later restarts). See *Per-game leaderboards* below.
3. The game's clients send `vars: {"game": "foo"}` on every authenticate call,
   and the game's servers send `game_id: "foo"` on `reward_kills` (from
   `GAMESERVER_GAME_ID`); the gateway sends it on `party_get`. Removing a game
   from `GAMES` refuses its logins, refreshes and RPCs (code 3); its stored
   `foo.*` data, its `foo.gold` balances and its `foo.kills_alltime` board are
   left untouched.

### Per-game leaderboards

- `InitModule` creates `<game>.kills_alltime` for each non-default game in
  `GAMES` at start-up; `kills_alltime` (`cuvara`) is always ensured. A Nakama
  leaderboard must exist before a record is written, so **adding a game to
  `GAMES` needs a Nakama restart** to create its board — the same restart that
  makes the new `GAMES` take effect.
- The authoritative check and `LEADERBOARD_MIGRATE=recreate` apply to **each**
  board in turn. A non-authoritative board stops start-up naming that board
  (`leaderboard foo.kills_alltime exists with authoritative=false`); fix it as in
  *Migrate a non-authoritative `kills_alltime` leaderboard*, with the board's
  own id in the `UPDATE`. `recreate` recreates every non-authoritative board and
  discards their records, so it is dev/staging only.
- Boards created by this plugin are authoritative from the start, so a new
  game's board never needs the migration.

### Where a game's data lives

`cuvara` keeps the bare names; game `foo` uses `foo.characters`,
`foo.reward_receipts`, `foo.party`, `foo.party_member`, `foo.player` (storage
collections), `foo.kills_alltime` (leaderboard) and `foo.gold` (wallet key).
The wallet is one object per user shared by every game, so the hub reads a
player's `foo` balance as the `foo.gold` key of that wallet, and `gold` is
`cuvara`'s only. Wallet ledger rows for `foo` carry `game_id: "foo"` in their
metadata; `cuvara`'s rows have no `game_id`.

## Session refresh keeps the game (local stack)

**Status: verified 2026-11-14** against real Nakama 3.40.0 with the plugin built
from this branch and `GAMES=cuvara,mgtest`; re-run it after a Nakama upgrade. Unit tests (`TestSessionRefresh_GameVarSeenByPlugin`,
`TestGameFromContext_AfterSessionRefresh`, `TestBeforeSessionRefresh_Game`) only
cover what the plugin sees; that Nakama itself copies `vars` from the refresh
token into the new session is proven only by this test.

`TestSessionRefresh_GameVarLocalStack` (`auth/refresh_localstack_test.go`, build
tag `localstack`): device login with `vars.game` → `gateway_token` carries `gid`
→ refresh with the `vars` field omitted → the new session's `vrs.game` and its `gateway_token`
`gid` are still the game → a login and a refresh with a game outside `GAMES` are
both refused (4xx, not 5xx). Omitting `vars` or sending an empty
object keeps the token's vars (verified against real Nakama 3.40.0, 2026-11-14);
a non-empty `vars` object is validated as a replacement. The test asserts that an
empty-`vars` refresh keeps the authenticated game in `vrs.game` and in the
gateway `gid`, and never switches to another game.

1. Start the local stack with a plugin built from this code (repo-root
   `./scripts/build-all.sh --skip-tests --plugin`, Nakama container stopped) and
   Nakama started with the test game in `GAMES`, for example
   `--runtime.env "GAMES=cuvara,mgtest"`.
2. Run, from `backend/nakama`:

   ```bash
   NAKAMA_URL=http://127.0.0.1:7350 \
   NAKAMA_SERVER_KEY=defaultkey \
   MULTIGAME_TEST_GAME=mgtest \
   go test -tags localstack ./auth/ -run Refresh -v
   ```

   `NAKAMA_URL` defaults to `http://127.0.0.1:7350` and `NAKAMA_SERVER_KEY` to
   `defaultkey`. `MULTIGAME_TEST_GAME` is required and must be a valid
   non-default game id that is in Nakama's `GAMES`; the test fails fast
   otherwise. It creates throwaway device accounts (`l4refresh…`).
3. Record the run (date, Nakama version, result) in the task evidence; until
   then the refresh guarantee stays HUMAN_REQUIRED.

## Economy v1 operations (ADR-34)

Every RPC here except `catalog_get` and `purchase_validate` is **server-only**:
call it with `runtime.http_key`, never with a session (a session gets `403
server-only rpc`). The payload and error contract is `API.md` → *Economy v1*;
the examples use the probe's helper shape:

```bash
N=http://localhost:7350; HKEY=$NAKAMA_HTTP_KEY
rpc(){ curl -s -H 'Content-Type: application/json' -X POST "$N/v2/rpc/$1?http_key=$HKEY&unwrap" --data-binary "$2"; }
```

Add `"game_id":"<game>"` to every payload for a non-default game. Every
mutation is idempotent by its id: on a timeout or any error, **resend the same
id**, never a new one.

### Publish a catalog

1. Read the current version: `rpc catalog_get '{}'` → `{"version": n, …}` (`0`,
   `published: false` before the first publish).
2. Edit the **whole** document (the server view, which includes
   `loot_tables`), keeping every currency and item already published — retire
   content with `"deprecated": true`, never by deleting it.
3. Dry run: `rpc admin_catalog_publish '{"expected_version": n, "actor": "<you>", "reason": "<why>", "dry_run": true, "catalog": {…}}'`.
   It validates and checks the publish rules without writing and answers the
   would-be version and hash.
4. The same call with `"dry_run": false` writes `current` and `v<n+1>` in one
   transaction. Game servers and clients pick it up on their next
   `catalog_get` poll (`if_hash`).

There is no unpublish. To undo a bad publish, publish a corrected document as
the next version (the earlier version stays readable under `v<n>`).

### Adjust a wallet (support refund, correction)

```bash
rpc admin_wallet_adjust '{"user_id":"<uid>","operation_id":"ticket-1234-1","actor":"<you>","reason":"refund ticket 1234","entries":[{"resource_id":"gem","delta":100}]}'
```

Account-held currencies only, credit or debit. The wallet change, the receipt
and an `admin_audit/<operation_id>` record (actor, reason, before, after) are
one transaction. Use a deterministic operation id per ticket action so a
double-click or a retry is a replay (`replayed: true`), not a second grant. A
debit that would go negative is refused whole (`insufficient_balance`).

### Deliver character-held resources or items

```bash
rpc admin_deliver '{"user_id":"<uid>","character_id":"<cid or omit>","delivery_id":"ticket-1234-2","actor":"<you>","reason":"event prize","entries":[{"resource_id":"iron_sword","delta":1}]}'
```

Nakama only records the delivery (`state: pending`); the game server pulls it
(`delivery_list_pending`), applies it with the delivery id as operation id,
and acks it (`delivery_ack`). Without `character_id` it goes to the user's next
character in the world. To see whether it landed:
`rpc delivery_list_pending '{"user_id":"<uid>"}'` — absent from the list
means acked (or never created; `admin_deliver` with the same id answers
`replayed: true` and shows its state).

### Inspect the ledger and purchases

```bash
rpc admin_ledger_list   '{"user_id":"<uid>","limit":100}'               # wallet changes of this game
rpc admin_purchase_list '{"user_id":"<uid>","limit":100,"cursor":""}'    # purchase records of this game
```

Each ledger item carries `metadata.operation_id`, `reason`, `source`
(`economy_apply`, `admin`, `purchase`, …), `catalog_version` and, for operator
actions, `actor`. A page can hold fewer than `limit` items and still return a
cursor: keep paging until the cursor is empty. For one operation, the receipt
is storage `economy_receipts` (`<game>.economy_receipts`), owner = the user,
key = the operation id; the operator record is `admin_audit` with the same key.

### Enable the fake purchase validator (dev only)

The `fake` store validates any receipt of the form
`{"transaction_id": "…", "product_id": "…"}`. It is refused
(`fake_purchases_disabled`) unless the Nakama runtime env has
`ECONOMY_FAKE_PURCHASES=true`:

```bash
nakama --runtime.env "ECONOMY_FAKE_PURCHASES=true" …
```

**Never set it on staging or production**: with it on, any client can grant
itself any bundle that lists a `fake` product. Check a deployed environment's
runtime env before every release. Apple and Google use Nakama's own validators
and need Nakama's `iap` configuration; Steam has no client wired in v1 and
answers `store_unavailable`. Apple and Google receipts containing several unfinished
purchases grant one purchase per submission; have the client resubmit the receipt
for each remaining purchase.

### Refusals and what they mean

| Refusal | Meaning | Action |
|---------|---------|--------|
| `403 server-only rpc` | The call carried a client session | Call with `?http_key=`; nothing changed |
| `catalog_version_conflict: current=<n>` | Someone published since you read the catalog | Re-read with `catalog_get`, re-apply your edit, publish with `expected_version` = n |
| `resource_removed: <id>` | The document drops a published currency or item | Put it back with `"deprecated": true` |
| `holder_changed: <id>` | The document moves a published currency between account and character | Not allowed (ADR-34 decision 2); add a new currency instead |
| `unresolved_reference`, `duplicate_id`, `missing_default_locale`, `invalid_asset_ref`, … | Document invalid (all errors listed, at most 20) | Fix the document; nothing was written |
| `insufficient_balance: <id>` / `cap_exceeded: <id>` | The changeset would go negative / over a cap | Refused whole; nothing changed |
| `wrong_holder: <id>` | Account RPC given a character resource, or `admin_deliver` given an account currency | Use `admin_deliver` for character resources and items, `admin_wallet_adjust` for account currencies |
| `unknown_resource: <id>` | Not in the current catalog (`gold` only before the first publish) | Publish it first, or fix the id |
| `operation_id_reused: <id>` | Same id, different entries | A different action needs a new id; a retry must resend the identical payload |
| `unknown_character` / `unknown_delivery` | Not in the user's roster / no such delivery for the user | Check the ids and the game |
| `fake_purchases_disabled` | Fake store off | Expected outside dev |
| `unknown_product: <product>` | No bundle of the current catalog sells that store product | Add the product to a bundle and publish; the client may resubmit the same receipt |
| `purchase_owned_by_other_user` | The store transaction was already granted to another account | Possible receipt sharing; investigate, do not grant manually |
| `cap_exceeded` on `purchase_validate` | The paid bundle would pass a cap; nothing granted | Raise or remove the cap in the catalog, or grant manually with `admin_wallet_adjust` and record the ticket; the client can resubmit the same receipt after a cap change |
| `system_collection: <collection>` | A client tried to write or delete an economy collection | Working as intended (before-hooks) |

## Troubleshooting

| Symptom | Likely cause | Action |
|---------|--------------|--------|
| Nakama fails to start: `plugin was built with a different version of package …` | Plugin built with a toolchain/dep set different from the server binary | Rebuild with the `nakama-pluginbuilder` tag matching the server version |
| Nakama starts but no hooks fire | `.so` not in the modules path, or `InitModule` symbol missing | Verify the volume mount and that the plugin is `package main` |
| An RPC returns `RPC function not found`, or a leaderboard returns `Leaderboard not found`, while older RPCs work | The mounted `nakama.so` predates the code that registers it — nothing rebuilds the module automatically | Compare the `.so` mtime against `git log -- backend/nakama/`; rebuild with `./scripts/build-all.sh --skip-tests --plugin` **with the Nakama container stopped** (the bind mount holds a file lock and the build fails with `rename … Access is denied`), then restart and look for `rpg-mmo nakama module loaded` in the log |
| Nakama fails to start: `setup leaderboards: leaderboard kills_alltime exists with authoritative=false` | Board created by a pre-authoritative build | Follow *Migrate a non-authoritative `kills_alltime` leaderboard* above |
| Game server logs `Nakama reward_kills failed … 403 … server-only rpc` | The game server reached Nakama with a client session token instead of `?http_key=` — misconfigured `NakamaClient` or a proxy rewriting the request | Verify `NAKAMA_HTTP_KEY` matches Nakama's `--runtime.http_key` and that the call goes to `/v2/rpc/reward_kills?http_key=…`; the guard rejects before anything is granted, so nothing to roll back |
| A client gets `403 server-only rpc` from `reward_kill`/`reward_kills`/`submit_kill` | Working as intended — these RPCs are server-only | Clients never call them; rewards are granted by the game server |
| Kills never reach the leaderboard, no errors anywhere | The game server logs `Nakama: disabled (NAKAMA_URL unset)` at startup and silently skips the kill-reward flush (`reward_kills`) | Set `NAKAMA_URL` in the game server's environment (compose files already set it; hand-rolled launch scripts are where it goes missing) |
| Game server logs `Nakama reward_kills timed out … will resend the same batch id` repeatedly, `gameserver` `PendingKills` climbing | Nakama slow or down; the game server holds the batches and resends them with backoff (3s doubling to 60s) under the same ids | Investigate Nakama latency/health. Nothing is lost while the game server stays up; the receipts make every resend exactly-once |
| A player disputes a grant ("got gold twice" / "never got gold") | Every granted batch has a receipt | Look up storage collection `reward_receipts` (`<game>.reward_receipts` for a non-default game), owner = the user, key = the `batch_id` from the game-server log line: present ⇒ granted exactly once (its `gold`, `kills`, `granted_at`, `leaderboard_done`); absent ⇒ never granted, the game server should still be resending it |
| Nakama logs `receipt update failed for batch …: a replay may double-count the score` | Score committed but the receipt could not be flipped to `leaderboard_done` | Bounded score drift, accepted (ADR-6). If it recurs, check storage/DB health; gold is never affected |
| Gateway rejects every realtime token (`invalid signature`) | `JWT_SECRET` mismatch between Nakama and Gateway | Align the env var in both deployments and restart |
| Gateway rejects tokens with `token expired` | Client cached a token past `expires_in` (3600s), or clock skew | Have the client re-call `gateway_token`; check NTP on both hosts |
| `gateway_token` returns code 16 | Client called the RPC without a Nakama session | Authenticate first (device/email) and send the session token |
| Nakama fails to start: `configure allowed games: …invalid GAMES entry` | A `GAMES` entry is not `^[a-z][a-z0-9]{1,23}$` (or the list has an empty entry, e.g. a trailing comma) | Fix the runtime env value and restart |
| Every `cuvara` login refused with `game not allowed` after setting `GAMES` | `GAMES` is set but does not list `cuvara`; a set list is exact | Add `cuvara` to `GAMES` and restart |
| A game's logins or `gateway_token` refused with `game not allowed` (code 3) | The client's `vars.game` is not in `GAMES` | Add the game to `GAMES`, or fix the client's `vars` |
| `gateway_token` returns code 7 `game_id does not match the session game` | Client sent a `game_id` other than its session's `vars.game` | Drop `game_id` from the request, or log in again with the right `vars.game` |
| `gateway_token` for a non-default game returns `character not found` for a character listed under `characters` | Non-default games check `<game>.characters` only, with no fallback; a character belongs to one game | Expected. Create the character with `character_create` from a session of that game |
| `reward_kills` / `submit_kill` / `party_get` refused with `game not allowed` (code 3) | The payload `game_id` (the game server's `GAMESERVER_GAME_ID`, or the gateway's session `gid`) is not in Nakama's `GAMES` | Add the game to `GAMES` and restart. Nothing was granted by the refused calls |
| A non-default game's kills reach the wallet but `reward_kills` answers `status: partial`, its `leaderboard_error` naming a missing leaderboard | `<game>.kills_alltime` does not exist: the game was added to `GAMES` without a restart, or a pre-ADR-33 plugin is loaded | Restart Nakama with the current plugin; resending the same batch id retries only the leaderboard |
| A party lookup from the gateway returns `party not found` for a non-default game's party | `party_get` was sent without `game_id`, so it read `cuvara`'s `party` collection | Check the gateway sends the session's `gid` as `game_id` |
| `party_join` / `party_get` from a client returns code 7 | Client sent a `game_id` other than its session's `vars.game` | Drop `game_id` from client calls; the session decides |
| An economy RPC answers `RPC function not found` (`economy_apply`, `catalog_get`, `admin_*`, `delivery_*`, `purchase_validate`) | The loaded `.so` predates economy v1 | Rebuild and redeploy the plugin (see the `RPC function not found` row above) |
| `economy_apply` / `admin_wallet_adjust` answer `unknown_resource` for a currency the designers say exists | The catalog containing it is not published for that game (before the first publish only `gold` exists) | `rpc catalog_get '{"game_id":"<game>"}'`; publish (*Economy v1 operations*) |
| A purchase "did not arrive" | Look for `purchases/<store>.<transaction_id>` (system-owned, `<game>.purchases` for a non-default game) | Present: granted (account part in the wallet, rest as `deliveries/purchase.<store>.<transaction_id>`). Absent: never granted — the client may resubmit the same receipt safely |
| Client storage write refused with `system_collection: …` | The client wrote to an economy collection | Working as intended; clients never write economy state |
| Players log in with no profile | `StorageWrite` failing (DB pressure / permissions) | Check Nakama logs for `after authenticate …: ensure profile:` errors and PostgreSQL health |
