# GameServer .NET — Runbook

Operational procedures for the C# game server. Deployment, configuration and the
metric catalogue live in `README.md` and `METRICS.md`; this file holds the
*procedures* — things an operator runs against a live server.

## Transport: KCP over UDP only

The gameplay port (default `:9000`) is **UDP**. There is no TCP gameplay listener
(ADR-32): `GAMESERVER_TRANSPORT` / `--transport` may be unset or `kcp`; any other
value stops the server at boot with

```
GAMESERVER_TRANSPORT=<value> is not supported: realtime gameplay is KCP/UDP only
```

The registry always advertises `transport=kcp`. The metrics/status HTTP port stays
TCP. Firewalls, Docker port mappings (`9000/udp`) and Agones ports (`protocol: UDP`)
must allow UDP to the game port; a TCP-only rule produces a server that is Ready,
registered and unreachable.

`TRANSPORT_KEY` (32-byte hex) turns on kcp-go-compatible AES per datagram and must
match the clients' key; with it unset the boot log and
`gameserver_transport_encrypted` say the hop is cleartext. A key mismatch shows up
as `gameserver_kcp_datagrams_dropped_total{reason="bad_crypto"}` climbing while no
session forms.

### KCP listener limits

| Variable | Default | What it bounds |
|---|---|---|
| `GAMESERVER_KCP_MAX_SESSIONS` | 4096 | Live sessions, pre-authentication included |
| `GAMESERVER_KCP_MAX_SESSIONS_PER_IP` | 16 | Live sessions per source IP (loopback exempt). Raise it behind carrier-grade NAT |
| `GAMESERVER_KCP_NEW_SESSIONS_PER_SEC` | 200 (burst 2x) | New sessions per second, listener-wide |
| `GAMESERVER_KCP_DATAGRAMS_PER_SEC` | 500 (burst 2x) | Inbound datagrams per second per session; the excess is dropped, never fatal |

A set value that is not a positive number is fatal at boot. The values in force are
logged as `KCP limits:` in the startup banner. Fixed (not configurable): 60 s idle
timeout, dead link after 20 unacknowledged transmissions (~3.5 s on a live link),
256 KiB of buffered input per session before the receive window closes, and a send
queue at which writers wait (256 segments) and past which the session is closed as
a slow consumer (1024 segments).

**Reading the counters** (`METRICS.md`, `gameserver_kcp_*`):

- `sessions_rejected_total{reason="global_cap"|"per_ip_cap"}` rising with real
  players failing to connect: the cap is below real load — raise it. Rising with
  `gameserver_kcp_sessions` pinned at the cap and `handshakes_pending` high: a
  session flood; the caps are doing their job and the source is in the
  `KCP session refused from ...` warnings (logged once per 1000 refusals).
- `sessions_rejected_total{reason="rate"}` during a mass reconnect (a restart with a
  full map) is expected and self-clearing: refused openers are retransmitted.
- `datagrams_dropped_total{reason="rate"}` from one session is a client sending far
  above any legitimate rate; KCP recovers the dropped datagrams.
- `sessions_closed_total{reason="slow_consumer"}` should stay at zero: writers wait
  at the soft limit, so only a writer that ignores it can reach the hard one.

### Shutdown

On shutdown the server sends `disconnect{reason=server_shutdown}` to every client,
waits 2 s, closes the connections and only then closes the UDP socket — every
session shares that socket, so closing it first would discard the notice.

### Snapshots arrive late or unevenly

To tell server queueing from a KCP window stall from path loss (#473), follow
`docs/SNAPSHOT-DELIVERY-TRACE.md`: it covers the `GAMESERVER_SNAPSHOT_TRACE` files, the
`gameserver_kcp_*` metrics and `/status` `kcp_connections`, and the correlation by `world_tick`.

## Logs

The server writes **one JSON object per line on stdout** and nothing else. A log
shipper can read stdout line by line and parse every line.

```json
{"ts":"2026-11-16T08:41:53.217Z","level":"INFO","category":"Program","msg":"  MapId:     map_01","game":"cuvara","map_id":"map_01","server_id":"gs-3f9c1a7e5b2d"}
```

(The line shape is exactly what `JsonLinesConsoleFormatter` writes; the values are
illustrative.)

| Field | Meaning |
|-------|---------|
| `ts` | Event time, UTC, RFC 3339 with milliseconds and a `Z` suffix (`2026-11-16T08:41:53.217Z`) |
| `level` | `TRACE`, `DEBUG`, `INFO`, `WARN`, `ERROR` or `CRITICAL` |
| `category` | The logger category (usually the class name, e.g. `Program`, `GameServerHost`) |
| `msg` | The formatted message. Always present; an empty string when an exception was logged with no message |
| `exception` | `Exception.ToString()` (type, message, stack trace). **Only present when the event has an exception** |
| `game` | The game this server serves (`GAMESERVER_GAME_ID`, default `cuvara`) |
| `map_id` | The map this server owns (`GAMESERVER_MAP_ID`, default `map_01`) |
| `server_id` | The server id (`GAMESERVER_ID` / `POD_NAME` / generated `gs-<hex>`) |

`game`, `map_id` and `server_id` are fixed for the life of the process, so they are
on **every** line, written once at startup into the formatter rather than looked up
per call. Fields are written in the order above. A message or exception that spans
several lines is JSON-escaped (`\n`) and stays on one line.

### Level and format

| Variable | Values | Default |
|----------|--------|---------|
| `GAMESERVER_LOG_LEVEL` (`--log-level`) | `Trace`, `Debug`, `Information`, `Warning`, `Error`, `Critical` (ASCII case-insensitive) | `Information` |
| `GAMESERVER_LOG_FORMAT` (`--log-format`) | `json`, `text` (ASCII case-insensitive) | `json` |

Unset or empty selects the default. At the default level the set of events logged is
the same as before these knobs existed. The flag wins over the variable.

**Raising the level.** Set `GAMESERVER_LOG_LEVEL=Debug` (or `Trace`) on the pod or
process and restart it; the level is read once at startup and there is no runtime
switch. A lower level only writes more lines, it never changes what is logged at a
higher one.

**An invalid value exits 2 at startup**, before migrations, registration or any
connection, like every other `GAMESERVER_*` knob. `None`, numbers and typos are
refused rather than guessed. The refusal is logged as one Critical line, written with
the default level and format so a shipper still receives it:

```
invalid GAMESERVER_LOG_LEVEL='verbose': expected one of Trace, Debug, Information, Warning, Error, Critical
invalid GAMESERVER_LOG_FORMAT='yaml': expected one of json, text
```

### Reading logs locally

- `GAMESERVER_LOG_FORMAT=text` (or `--log-format text`) restores the previous console
  output (plain, multi-line). It has no `game` / `map_id` / `server_id` fields: those
  are a feature of the JSON format only.
- Or keep JSON and filter it: `dotnet run --project GameServer | jq -r '"\(.ts) \(.level) \(.category): \(.msg)"'`,
  or `... | jq 'select(.level == "WARN" or .level == "ERROR")'`. Show an exception
  with `jq -r '.exception // empty'`.

### Compared with the Go gateway's slog JSON

The gateway logs through Go's `log/slog` JSON handler (`backend/shared/logger`) to
stdout. The two are close but not identical, so a collector needs a small mapping.

| Concept | Gateway (`slog.NewJSONHandler`) | Game server (this module) | Mapping |
|---------|---------------------------------|---------------------------|---------|
| Timestamp key | `time` | `ts` | Rename one to the other |
| Timestamp format | RFC 3339 with nanoseconds, in **local time zone** (`2026-11-16T15:41:53.217123456+07:00`; `Z` only when the host is UTC) | RFC 3339, **always UTC**, milliseconds, `Z` | Parse both as RFC 3339; both are accepted by an RFC 3339 parser |
| Level key | `level` | `level` | Same key |
| Level values | `DEBUG`, `INFO`, `WARN`, `ERROR` (offsets such as `INFO+2` for custom levels; none are used here) | `TRACE`, `DEBUG`, `INFO`, `WARN`, `ERROR`, `CRITICAL` | The four shared levels are spelled identically; the game server adds `TRACE` and `CRITICAL`. Map `CRITICAL` to the collector's highest severity (fatal) |
| Message key | `msg` | `msg` | Same key |
| Logger name | none (no `category`; the gateway adds no logger name unless a call adds an attribute) | `category` | Present only on the game server |
| Error | An attribute chosen by the call site (the gateway uses `err`), as a string | `exception`, the full `Exception.ToString()` including the stack trace | Map the gateway's error attribute and `exception` to one error field if one is wanted |
| Other attributes | Each `slog` attribute is its own top-level key | **None**: structured arguments are folded into `msg` | See limits below |
| Game / map / server identity | Whatever the call site attaches | `game`, `map_id`, `server_id` on every line | Select on these three for the game server; the gateway does not stamp them |

Both default to level `info`. The gateway takes its level from its own configuration
(`debug`, `info`, `warn`, `error`; anything else is `info`), whereas
`GAMESERVER_LOG_LEVEL` refuses an unknown value instead of falling back.

### Limits

- **Structured message arguments are not separate fields.** A call such as
  `LogInformation("Player {UserId} joined", id)` produces `msg` = `"Player u1 joined"`;
  `UserId` is not a key. Search `msg` as text.
- **Logger scopes are not emitted.** Only the three process-level identity fields are
  added; any `BeginScope` content is dropped.
- `text` format has no identity fields.
- The level is fixed at startup (no runtime change).
- Lone UTF-16 surrogates in a message are replaced with U+FFFD so the line stays valid
  JSON; if a line still cannot be encoded the server writes a short fallback `ERROR`
  line (`log line could not be encoded`, without the identity fields) rather than lose
  the event or throw out of a log call.

## Economy catalog (ADR-34)

The server's economy catalog (currencies, items, reward and loot tables, vendors,
offers, level curve, bundles) comes from Nakama's `catalog_get`, read with
`NAKAMA_URL` / `NAKAMA_HTTP_KEY` for this server's game. The repository's
`backend/content/economy.json` (plus `items.json` and `loot.json`) is the seed used
when nothing is published. Design: `docs/DESIGN.md`, "Live economy catalog".

| Variable | Default | Meaning |
|----------|---------|---------|
| `GAMESERVER_CATALOG_POLL_SECONDS` | `30` | Seconds between `catalog_get` polls. `0` disables polling (the boot read still happens). A negative or non-integer value, or one over the timer range (about 49 days), logs a Critical line and **exits 1** at boot. Ignored when `NAKAMA_URL` is unset |

### At boot

The boot line `Content loaded from <dir>: catalog version N, source Seed|Nakama, ...`
says which catalog is live.

| Situation | What happens |
|-----------|--------------|
| `NAKAMA_URL` unset | Seed, version 0; no poller |
| Nothing published for this game | Seed, version 0; the poller picks up the first publish |
| Published catalog validates | That version, source `Nakama` |
| **Published catalog is invalid**, or the `catalog_get` reply is not valid JSON | **The server refuses to start**: one Critical line listing every error, exit 1. Fix or republish the catalog in Nakama; the seed is **not** used in this case |
| **Nakama unreachable**: connection failure, HTTP timeout, or any HTTP status other than 400, 401 and 403 (404, 408, 429 and 5xx included) | Warning `Nakama catalog unavailable at boot; using seed and retrying on the poll interval (<reason>)`, where `<reason>` is `HTTP <status>`, the transport error, or `timeout`; then boots on the seed, version 0. The poller replaces it once Nakama answers with a valid version |
| **HTTP 404**: the Nakama does not have `catalog_get` yet (for example during a rolling deploy of Nakama) | Same as unreachable: Warning with `(HTTP 404)`, seed, version 0. While the RPC is missing, every poll logs the HTTP 4xx Error line below; the first poll after Nakama has the RPC picks up the published version |
| **HTTP 400, 401 or 403** | **The server refuses to start** (exit 1): `catalog_get returned HTTP <status>; check Nakama configuration and NAKAMA_HTTP_KEY.` The call itself is malformed or unauthorised |

Only HTTP 400, 401 and 403 refuse boot. Check `NAKAMA_HTTP_KEY` and the Nakama configuration for those.

### While running

| Log line | Meaning |
|----------|---------|
| `Catalog version N validated and staged for game G` (Information) | A new version passed validation off the tick thread; it goes live on the tick thread after tick N's critical group (input, movement and combat), before that tick's scheduled phases and snapshot broadcast. The critical group sees the old version; subsequent work sees the new one. The swap never runs concurrently with a phase, and consumers capture `LiveCatalog.Current` once per operation; `/content` serves the new hash from then on |
| `Rejected catalog version N for game G; keeping live version M: <errors>` (Error) | The published document is invalid. The old version stays live. The same hash is not re-validated or re-logged; publishing a fixed catalog (new hash) is picked up on the next poll |
| `Catalog version N ignored: not newer than live version M or an already staged version for game G` (Information) | The version was not staged |
| `Catalog poll failed for game G with HTTP S; keeping live version M and retrying next interval` (Error) | HTTP 4xx; check Nakama configuration and `NAKAMA_HTTP_KEY` |
| `Catalog poll failed for game G (<exception type>); retrying next interval` (Warning) | Transport or other HTTP failure; the old version stays live. The exception text is deliberately not logged (the URL contains `http_key`) |

There is no catalog metric yet. To see the live version, read `catalog_version` from
`/content` (`curl -s http://127.0.0.1:9100/content | jq .catalog_version`).

**A swap reaches item and loot gameplay without a restart.** Item commands, shops and
loot rolls capture `LiveCatalog.Current` once per operation, so a published version changes
their rules from the tick it goes live. Protocol-3 clients get a `CatalogVersionChanged`
push. Abilities, stats and statuses are repository content and still need a restart.

### Finding vendors

Clients find shops through `/content`: its last key, `vendor_points`, lists the loaded
map's vendor points (`map_id`, point `id`, `vendor_id`, `position` `{x, y, z}` and
`interaction_radius`, the 3D range the server checks for `ShopList`/`Buy`/`Sell`, 3.0
today). The client no longer needs the `-cuvara-vendor-point` flag. To see what a server
serves:

```bash
curl -s http://127.0.0.1:9100/content | jq .vendor_points
```

- The points come from the map file (`"vendors"`), are read once at boot and never change
  while the process runs; they survive catalog swaps. Moving, adding or removing a point
  takes a restart with the edited map file, and changes the content hash (clients that
  cache by hash re-download).
- `[]` means the map has no vendor points. A point may name a `vendor_id` the live catalog
  does not have yet: it is listed anyway, and shop commands there answer `not_found` until
  that vendor is published (`dev_arena`'s `dev_vendor` / `general_store` on the seed).
- The `Content loaded from ...` boot line is logged after the map load; its `hash` is the
  one `/content` serves, vendor points included.

## Economy outbox and reconciler (ADR-34)

Design: `docs/DESIGN.md`, "Economy core". Every balance and bag change goes through
`EconomyCore`. A changeset that touches the account (Nakama `economy_apply`) or is a
delivery gets a row in the game-state table `economy_ops` (migration 004) **before**
anything is sent; a character-only changeset (pick-up, use, character kill rewards) is one
transaction with a receipt in `character_changesets` and no outbox row. Both tables live in
the game-state database (`GAME_DB_URL`); without it they are in memory and do not survive a
restart.

When `NAKAMA_URL` is unset, new changesets with account entries are refused
`store_unavailable` before an outbox row or any mutation.

**Starting without `NAKAMA_URL` over rows from an earlier run.** Account rows left in
`economy_ops` no longer stay `pending` forever. The reconciler's first pass at boot settles
them (design: `docs/DESIGN.md`, "The outbox saga"):

| Row before | Row after | What the operator sees |
|---|---|---|
| `pending`, `first_side = 'account'` | `failed`, `last_error = 'store_unavailable'`, `compensated = false` | `economy_refusals_total{reason="store_unavailable"}` rises (no `economy_changesets_total{side="account"}` sample: nothing is sent) |
| `pending`/`debited`, `first_side = 'character'` (a sell) | `failed`, `compensated = true`, `last_error = 'compensating:store_unavailable'` | The character got its item back (`<op>:comp` receipt in `character_changesets`); `economy_compensations_total` and `economy_refusals_total{reason="store_unavailable"}` rise |
| `debited`, `first_side = 'account'` (a buy) | `done` | The character leg applied; the gold was already taken in Nakama |
| `debited`, `last_error = 'compensating:...'`, refund owed to the account | unchanged `debited` | Stays in `economy_outbox_pending` until the server runs with `NAKAMA_URL` again |

**Check every row settled this way (`last_error` ending in `store_unavailable`).** If the
earlier run sent the account leg and lost Nakama's answer, Nakama may hold the debit or
credit while the row now says it never happened: a `pending` account-first row, or a
`debited` character-first sell whose gold credit may already be in Nakama when the item
was refunded. Look up its receipt in Nakama under the operation
id (`backend/nakama/docs/API.md`, "Economy v1 (ADR-34)"); if it applied, the account
holds a change the character side never received (for a buy: gold taken, no item), and
an operator has to settle it, for example by refunding in Nakama or granting the
character side under a recorded reason. The reconciler never touches a `failed` row again. The clean way to avoid this is to start the server with
`NAKAMA_URL` until `economy_outbox_pending` reads 0, and only then without it.

A client resending an operation id whose row is `done` gets the operation reported done
(a replay) even while Nakama is unset or unreachable; the push then carries no account
balances.

A join now aborts if a new character's first save fails or, when a level curve is
published, if the currency read needed to restore its level fails. Check game-state
database availability and retry the join after recovery.

### The reconciler

`EconomyReconciler` runs one pass at boot, right after the stores are ready, then every
30 s. A pass claims at most 100 rows in state `pending` or `debited` that have not been
updated for 10 s and whose lease has expired, gives each a 60 s lease, increments
`attempts`, and re-drives it with the **same operation id** from its stored state:
`pending` re-sends the first side, `debited` the second side, and a `debited` row whose
`last_error` starts with `compensating:` only the refund (`<op>:comp`). There is no attempt
limit: a row is never abandoned, and from 10 attempts on every pass logs
`Economy operation <op> remains <state> after <n> attempts` at Error.

### Is something stuck?

| Signal | Meaning |
|---|---|
| `economy_outbox_pending` (gauge, refreshed after each reconciler pass) | `pending` + `debited` rows. Short spikes are normal; a value that stays above 0 for several passes is a stuck operation |
| `economy_reconciler_retries_total` rising | Rows being re-driven; with a flat pending gauge, the cause is still there |
| `economy_compensations_total` | Confirmed refunds after a second-side refusal |
| `economy_changesets_total{side,result="unknown"}` | A store did not answer: `side="account"` is Nakama, `side="character"` the game-state database |
| `economy_refusals_total{reason}` | Refusals by reason (insufficient balance, caps, `inventory_full`, `operation_id_reused`, ...) |

| Log line | Meaning |
|---|---|
| `Nakama <rpc> response unavailable (<type>); retry using the same operation id` (Warning) | No answer from Nakama; the operation stays `pending`/`debited` |
| `Character economy <op> unavailable (<type>)` (Warning) | The game-state database did not answer |
| `Economy operation <op> unavailable (<type>); retain its id` (Warning) | The core could not finish the call; the caller gets a pending outcome and keeps the id (a command answers `unavailable`) |
| `Economy compensation <op>:comp refused: <reason>; retained for reconciliation` (Error) | The refund itself was refused (for example the character's bag or a cap has no room for the returned value). The row stays `debited` and is retried every pass until the refund can apply |
| `Economy reconciliation <op> unavailable (<type>); lease will expire` / `Economy recovery pass unavailable (<type>)` (Error) | A pass or one row failed; it is retried after the lease or on the next pass |
| `Pick-up <op> has an unknown outcome; the world item was not restored. Reconcile against character_changesets` (Error) | A pick-up whose grant stayed unknown after 3 attempts. No outbox row exists for it: look up the receipt below |

### Inspecting a row

In the game-state database:

```sql
-- Unfinished operations, oldest first.
SELECT operation_id, state, first_side, attempts, last_error, compensated,
       lease_until, updated_at, user_id, character_id, reason, catalog_version
FROM economy_ops WHERE state IN ('pending', 'debited') ORDER BY updated_at;

-- The resolved changeset (CharacterEntries and AccountEntries, as stored at creation).
SELECT jsonb_pretty(changeset) FROM economy_ops WHERE operation_id = '<op>';

-- The character side's receipts for the operation and its refund.
SELECT operation_id, reason, created_at, jsonb_pretty(result)
FROM character_changesets WHERE operation_id IN ('<op>', '<op>:comp');
```

The account side's receipt for `<op>` (and `<op>:comp`) is in Nakama; see
`backend/nakama/docs/API.md`, "Economy v1 (ADR-34)".

How to read it:

- `lease_until` in the future: a server is working on the row now. Leave it alone.
- `state = 'pending'`: the first side (`first_side`) may or may not have applied.
- `state = 'debited'`, `last_error` empty: the first side applied, the second side has not
  answered yet.
- `state = 'debited'`, `last_error = 'compensating:<reason>[:<resource>]'`: the second side
  refused with `<reason>`; only the refund `<op>:comp` is still owed.
- `state = 'failed'`, `compensated = true`: refunded; `failed`, `compensated = false`: refused
  before anything moved. `done`: both sides applied. These three are never claimed again.

### Resolving it

Fix the cause and let the reconciler finish: Nakama or the database back, or room made for
a refused refund. The next pass re-sends the same ids, and both stores answer a repeat with
their stored receipt, so nothing applies twice. Do **not** delete a row, and never re-issue
an operation under a new id. If an operator must settle a row by hand, check both stores'
receipts first, and only then set it (with `lease_until = NULL`) to `done` (both sides
applied) or `failed` (nothing applied, or the refund applied): a `pending` or `debited` row
set to `failed` while one side holds the debit loses that value, because the reconciler
never touches `done` or `failed` rows again.

### Deliveries and kill rewards

- **Deliveries** (`DeliveryPuller`, only with `NAKAMA_URL`): pulled every 30 s and when a
  character joins, applied with the delivery id as the operation id, then acknowledged. A
  refused delivery is not acknowledged and stays pending in Nakama for the next pull. A
  failed acknowledgement logs `Delivery <id> acknowledgement unavailable (<outcome>); next
  pull replays its receipt` (Warning). `Delivery <id> contains an account resource; leaving
  it pending` and `Delivery <id> has a mismatched owner or character` (Error) are deliveries
  the server will never apply: fix them in Nakama.
- **Kill rewards** are memory-only on both sides (Nakama `reward_kills` batches and
  character rewards): a process crash loses unacknowledged kills, at most one 3 s flush
  interval in steady state. `Dropping character kill rewards for unbound user <id>`
  (Warning) is a player who left before the flush. Refused character batches back off
  per user from 3 s up to 60 s and are dropped with an Error after 6 refusals; the
  `economy_refusals_total{reason}` counter records each refusal. The refusal count belongs
  to the **user**, not the batch: new kills for a user who is backing off are held with
  the rest of that user's work and do not restart the delay at 3 s. Expect at most one
  `Character reward batch <op> refused: <reason>; retrying after <delay>` (Warning) per
  refusal with a growing delay, then `Dropping character reward batch <op> after 6
  refusals: <reason>` (Error); the count starts again from zero once one of the user's
  batches applies or the user has nothing left to retry.

## Probing admission hardening

`scripts/admission-probe.py` was removed with the TCP gameplay listener (ADR-32): it
dialled the game server over raw TCP, which the server no longer accepts, and a stdlib
Python script has no KCP. The behaviours it checked are covered as follows:

| Behaviour | Where it is exercised now |
|-----------|---------------------------|
| Idle / partial-prefix / malformed connection closed at the handshake deadline; pending pool bounded | `HandshakeHardeningTests` (in-process server, real KCP client) |
| Session flood: global / per-IP caps, new-session rate, datagram budget, oversize / undersize / bad-conv datagrams | `KcpListenerHardeningTests`, counters `gameserver_kcp_*` on `/metrics` |
| Input flood: drop and coalesce counters, an honest player's input still acknowledged | `KcpGameplayTests`, `gameserver_inputs_dropped_total` / `gameserver_inputs_coalesced_total` |
| Hostile datagrams against a **running** server, then a real join | `backend/integration_test` `TestKCP_HostileDatagramsDoNotDisturbTheListener` |
| Live join over KCP against a deployed stack | `smoketest` (`./stack.sh check`), `deploy/k8s/verify/probe enterworld` (`kcp_join=ok`) |
