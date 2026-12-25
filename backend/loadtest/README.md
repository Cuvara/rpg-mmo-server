# loadtest — realtime-path load generator

N concurrent virtual players driving the real wire protocol, with client-observed
latency/throughput and server-side Prometheus counters reconciled in one report.

`smoketest` answers *"does one player work"*. `loadtest` answers *"how many
players before it stops working"*.

Built to close [ADR-7](../docs/ARCHITECTURE-DECISIONS.md#adr-7--ccu-and-cost-figures-are-unbenchmarked-estimates).
Measured results: **[../docs/BENCHMARK.md](../docs/BENCHMARK.md)**.

## Quick start

```bash
go build -o loadtest ./cmd/loadtest

# 10 players for 60s through the full gateway path
JWT_SECRET=dev-secret-change-me ./loadtest -players 10 -duration 60s

# Sweep until something degrades, machine-readable output
JWT_SECRET=dev-secret-change-me ./loadtest -sweep 1,10,50,100 -json sweep.json
```

## What each player does

```
[presign JWT | Nakama device auth]        -auth
   -> MsgAuth / MsgEnterWorld (gateway)   -join=gateway   (skipped by -join=direct)   TCP
   -> MsgJoinToken (game server)                                                      KCP/UDP
   -> MsgInput every tick  +  consume MsgSnapshot, merging deltas
   -> answer MsgPing with MsgPong on every socket it holds open
   -> MsgDisconnect
```

The two hops use fixed transports, exactly as the real client does: the gateway
hop is always **TCP** (auth + redirect only), and the game-server hop is always
**KCP over UDP** (`transport.DialGameplay`). There is no transport flag. If the
gateway advertises anything other than `kcp` in `EnterWorldResponse.Transport`
(empty, `tcp`, unknown) the player fails at join instead of falling back to
another protocol. `-join=direct` dials the game server over KCP as well. When
the game servers run with a `TRANSPORT_KEY`, pass the same key with
`-transport-key` (or `TRANSPORT_KEY`); a mismatch shows up as datagrams dropped
as checksum errors (`client.kcp.in_csum_errors`) and players timing out at join.

### Real combat (`-attack nearest`)

Real combat is opt-in; the default (also `-attack off`) keeps the existing
movement-only inputs and result JSON unchanged. For a reward-path drill, add:

```bash
./loadtest -players 10 -duration 12m -attack nearest -run-id combat-drill -json combat.json
```

Each bot selects the nearest live `mob` in its reconstructed snapshot AOI,
steers toward it with a unit movement vector, stops within 2.5 units, and sends
its real entity ID in `MsgInput.AttackTargetID`. Equal distances use entity ID
order. Death, despawn and keyframes trigger selection again. Field-level deltas
preserve the last known position, HP and type. A missing/dead player, no visible
live mob, a resync, or a snapshot older than one second stops combat inputs;
selection resumes when usable snapshots arrive. While enabled, combat steering
replaces `-movement`, including `still`. Churn quiescing still stops all actions.

The server owns range, damage, cooldown, kills and rewards. The current basic
attack has a 3-unit range and a 500 ms simulation cooldown; bots leave a range
margin and wait 750 ms worth of **observed server ticks**, plus one tick, between
attack attempts. The rate comes from the run's server-rate discovery (60 Hz
fallback). Snapshot age and concurrent combat can still cause rejected attempts;
this mode does not claim that every sent attack lands. Active abuse players
cannot be combined with `-attack nearest`.

Combat results record `config.attack: "nearest"` and
`client.attacks_sent_total` (omitted when zero), counting successful attack-input
writes inside the measurement window. This is not an accepted-attack or kill
counter: snapshot acknowledgements do not acknowledge combat acceptance. Compare
the server's `/status` `attacks_received`, `attacks_accepted`, `attacks_rejected`,
`attacks_unresolved` and `attack_kills` before/after the run, and inspect
`inputs_rejected_by_reason` for range/cooldown failures. Use Nakama-authenticated
accounts (`-auth nakama`) when verifying actual reward recipients, and ensure the
server has enemies and its reward RPC path configured. Presigned accounts can
exercise combat but do not by themselves prove Nakama reward delivery.

### Heartbeat

Both peers run the same heartbeat: they send `MsgPing` every 10s and close any
connection that has not answered with `MsgPong` within 30s
(`gameserver-dotnet/GameServer/Net/Connection.cs`, `gateway/server/connection.go`).
Each virtual player answers on both hops — the game-server socket and, under
`-hold-gateway`, the gateway socket — echoing the probe's own timestamp
unchanged, in the connection's encoding. It never *initiates* a ping: answering
is the whole of the eviction contract, and an outbound ping would only add
generator-side traffic to a tool whose own overhead is already the constraint
(ADR-7).

The player does not answer for free measurement-wise, so it is kept out of the
measurements entirely: `MsgPing`/`MsgPong` frames count toward neither
`snapshots_total`, the snapshot-interval distribution, `recv%`, nor the byte
counters. They are reported separately as `heartbeats_total` and
`gateway_heartbeats_total`. A run longer than 10s reporting zero heartbeats
means the peer is not pinging — or the harness has regressed to the behaviour of
issue #142, where players were evicted mid-run and a *slower* ramp failed more
because it kept the run alive past the 30s timeout.

## What it measures

| Reported | Source |
|---|---|
| Snapshot interval p50/p95/p99 | client-side, gap between `MsgSnapshot` arrivals |
| Input→ack latency p50/p95/p99 | client-side, `MsgInput` send → first snapshot whose `ack_tick` covers it |
| Join latency | client-side |
| Session lifecycle (`session_lifecycle`) | client-side histograms for initial joins and churn rejoins: gateway dial, auth, enter-world, join (including KCP dial), first in-world snapshot, and total; failures are counted by phase |
| Bytes/sec per client, both directions | client-side, full wire frames incl. length prefix |
| Connection failures by phase | client-side (`auth`, `gateway`, `join`, `run`) |
| Heartbeats answered, per hop | client-side, `MsgPing` → `MsgPong`; excluded from every gameplay figure above |
| Tick duration p50/p95/p99 + exact over-budget fraction | `gameserver_tick_duration_seconds`, bucket-differenced |
| Achieved tick rate | `gameserver_tick_duration_seconds_count` / window |
| players_online, entities, snapshots_sent | game server `/metrics` |
| gateway_connections_active, auth/enter-world ok+fail, rate-limited | gateway `/metrics` |
| Snapshots received ÷ snapshots the server enqueued | cross-check for silent frame loss |
| KCP transport counters (`client.kcp`) | client-side kcp-go SNMP, differenced over the window: segments and packets in/out, UDP bytes in/out (real wire cost incl. KCP headers and retransmissions, unlike the application byte counters), retransmitted / fast / early retransmitted segments, inferred lost segments, duplicate segments, input errors (socket, crypto checksum = key mismatch, malformed KCP), `retrans_ratio` / `loss_ratio`, and end-of-window send/receive queue depths. The table shows the ratios as `kcp retx` and `kcp lost` |

Output is a compact table plus JSON (`-json`, schema `rpg-mmo.loadtest/v1`) so
runs are directly comparable.

The `client.session_lifecycle.initial` and `.rejoin` blocks keep the first login path
separate from churn reconnects. Durations are milliseconds and use the same
`count`, `p50_ms`, `p95_ms`, `p99_ms`, and `max_ms` fields as other distributions.
Each block also has `mean_ms` and `failures_by_phase`. Lifecycle samples cover
the whole run, including ramp, warmup and drained churn cycles. They do not
change `client.join_latency` or the existing churn latency definitions.

| Field | Client interval |
|---|---|
| `gateway_dial` | TCP connect plus TLS handshake when `-gateway-tls` is set |
| `auth` | `MsgAuth` request to decoded `MsgAuthResp`, including rejected responses |
| `enter_world` | `MsgEnterWorld` request to decoded `MsgEnterWorldResp`, including rejected responses |
| `join` | KCP dial start through decoded `MsgJoinTokenResp` OK (excludes sealed handshake) |
| `in_world` | `MsgJoinToken` request through the first successfully reconstructed snapshot containing the own entity; includes sealed handshake |
| `login_total` | Gateway dial start through in-world; direct mode starts at KCP dial |

The own entity ID is the authenticated user ID, matching the churn tracker. Only
when the user ID is unknown does `in_world` fall back to the first reconstructed
snapshot; a known user absent from snapshots remains incomplete and counts an
`in_world` failure. Completed phases retain their samples on later failure.
`join` samples require OK; auth and enter-world samples also count rejections.
Failed or interrupted attempts count once at their current phase (`gateway_dial`,
`auth`, `enter_world`, `join`, `in_world`); missing in-world at shutdown counts as
an incomplete attempt. Direct joins have zero gateway-phase sample counts.
JWT/Nakama token acquisition precedes `login_total`; token acquisition failures
count under `auth` without an auth round-trip sample. No gameplay defaults or
verdict thresholds change.

`-gateway-tls` enables TLS on the gateway hop. Use `-gateway-ca <pem>` for a
private CA or `-gateway-tls-insecure` only for a test stack. System roots are the
default. These flags are additive; TLS remains off by default.

With `-gateway-metrics`, `server.gateway_lifecycle.auth` and `.session_setup`
contain `available`, `count`, `p50_ms`, `p95_ms`, `p99_ms`, and an unavailable
`reason` when applicable. Its `start`/`end` identify a separate scrape window
from before the ramp through final teardown, including drained churn cycles.
The existing gateway counters retain their steady-state measurement window.
The histograms subtract before/after cumulative buckets for **`result="ok"`
only**, sum other labels, and use Prometheus `histogram_quantile` semantics:
linear interpolation within the containing bucket, a zero lower bound for the
first positive bucket, and the last finite edge if the rank lands in `+Inf`.
Histogram quantiles are estimates; no exact maximum is inferred. Empty/missing
scrapes or detected counter resets report unavailable rather than zero latency.
These metrics cover all traffic reaching that gateway in the scrape window,
so isolate the gateway population for G6. Client quantiles use nearest-rank
over the exact samples and need not equal the server's bucket estimates.

For G6, use `-join gateway -gateway-metrics <url> -run-id <id> -json result.json`
with the chosen ramp, then repeat with `-churn-interval <gap>` for steady churn.
Read `server.gateway_lifecycle.auth.p99_ms` against the **less than 100 ms**
gate only when `available` is true and `count` is nonzero. Record the auth,
session-setup, and both client lifecycle arms alongside the run ID. A direct-join
control reports the gameplay subset but supplies no gateway-auth evidence.

### Verdict

A level is **DEGRADED** if any of these fails:

- tick p99 > the base-tick budget (ADR-7's acceptance threshold), or more
  than 1% of ticks above the 50ms histogram edge;
- client snapshot interval p99 > 2× the **snapshot** period;
- any player failed to join or dropped mid-run;
- clients received < 95% of the snapshots the server says it enqueued
  (`Connection.cs` uses a 64-deep bounded channel with `DropOldest`, so a client
  the writer cannot keep up with loses frames silently).

> **Two rates, two bounds, read off the server.** The tick budget is
> `1/SIM_CRITICAL_HZ` and the snapshot period is `1/SIM_WORLD_HZ`. They were the
> same 66.67ms on the single-rate server and have not been equal since ADR-13 made
> 60/15 the default, so the harness fetches both from the game server's `/status`
> at the start of every run instead of assuming them.
>
> Until this was fixed the harness used one constant, `1/15s`, for both — and got
> both wrong in opposite directions. `gameserver_tick_duration_seconds` times a
> BASE tick, so at 60Hz a budget of 66.67ms is four times too generous: a server
> spending 40ms per base tick, 2.4× over, was reported as comfortably passing.
> Narrowing that one constant to 1/60 would then have failed every level on
> snapshot cadence, condemning a perfectly healthy 66.7ms interval for breaching a
> 33.3ms bound no server was ever meant to meet. The fix is two numbers, not a
> corrected one.
>
> If `/status` cannot be reached the run still proceeds against the pre-ADR-13
> assumption, the header says `rates from ASSUMED (...)`, and the result JSON
> records `rates_source`. Bandwidth figures do not depend on either rate; the tick
> and cadence verdicts do.

A level is **INVALID** — a stronger statement than DEGRADED — when it did not
measure what its label claims. DEGRADED means "the server could not keep up",
which is a result. INVALID means "this is not a result", and such a level is
**excluded from every aggregate** rather than counted as a failing one: it is not
evidence in either direction, so capping the reported ceiling with it understates
capacity exactly as accepting it would overstate it.

A level is INVALID when:

- the game server restarted mid-run (detected via counter reset) — on a shared
  dev box a concurrent redeploy otherwise looks exactly like a load-induced
  failure;
- **any** client failed, so the level did not run at the size on its label (a
  "150-player" level that ran 149 puts the wrong x on every curve drawn from it);
- the raw snapshots-received ratio (`snapshots_received_ratio_raw`, received / server
  sent; also in churn mode, where `snapshots_received_ratio` is the per-session one) is
  **above** 1.05 — the client and server windows
  describe different populations, and nothing from either side is trustworthy.
  Note this looks *upward*; the 95% check above looks downward and is asking a
  different question;
- the server reports more entities or players online than were requested, which
  means it was not empty when the level started.

**When writing a readiness wait, copy `cd.yml`.** The post-deploy healthcheck in
`.github/workflows/cd.yml` probes `/healthz` on the metrics port *and* does a raw
TCP connect on the service port, because the two answer different questions. This
tooling originally waited only on `/metrics`, and since the game server starts its
metrics endpoint well before its listener, levels could begin against a port that
was not accepting — losing a client to `connection reset by peer` on roughly one
cold start in four. The pattern already existed in this repo; it just had not
travelled here. (The game-server port is now UDP/KCP, so a raw TCP connect no
longer proves the listener is up; a readiness wait has to rely on `/healthz` or
on a KCP join.)

**Why this is a property of the tool and not of a benchmark script:** a broken
run does not announce itself in the headline numbers, and it can look *better*
than a healthy one. A sweep level whose clients all died mid-run reported a
**97% bandwidth saving**, because bytes-not-received are indistinguishable from
bytes-not-sent. The instrument reported exactly what it measured; it simply was
not measuring what the label claimed. That number was caught only because it was
implausibly good — the direction nobody checks. See
[BENCHMARK.md §16](../docs/BENCHMARK.md).

### Ceiling: a band, not a number

A capacity ceiling is a threshold crossing of tick p99, and p99 is noisy run to
run. Measured across two sweeps, the same build produced p99 **53.46ms then
72.47ms** at 200 players — straddling the 66.67ms budget — while its tick *mean*
and its p99 at other levels barely moved. One noisy number moved a reported
ceiling by 50 players, and a claim derived from it had to be withdrawn
([BENCHMARK.md](../docs/BENCHMARK.md) §16).

So `-repeat N` runs every level N times and the summary reports:

- **`CEILING: 150`** — the highest level that passed *every* run, and the number
  capacity planning should use;
- **`CEILING: 150–200`** — when levels in between have a split verdict, i.e. the
  criterion cannot decide them. The split levels are named. **Quote the band, not
  an endpoint.**

Levels are repeated in the outer loop (run k of every level before run k+1 of
any), so a level's repeats are not correlated with whatever the host happened to
be doing for that one minute — which is the variance the repeat exists to
measure.

A single run per level still works and is still the default, but the output says
in as many words that the result is **not reproducible**.

`INVALID` runs are excluded from the tally rather than counted as failures: a
level that measured nothing is not evidence that capacity is lower, any more than
it is evidence that capacity is higher.

## Key flags

| Flag | Default | Why it matters |
|---|---|---|
| `-players`, `-ramp`, `-duration`, `-warmup` | 10, 20/s, 60s, 5s | Load shape. Warmup is discarded so join keyframe storms are not counted as steady state. |
| `-sweep 1,10,50,100` | — | Run several levels in one go. `-cooldown` between them. |
| `-auth presigned\|nakama` | `presigned` | **Pre-signed is the default on purpose.** See below. |
| `-join gateway\|direct` | `gateway` | `direct` skips the gateway. See below. |
| `-transport-key` | `TRANSPORT_KEY` (empty) | The game servers' pre-shared KCP key; empty = plaintext. Must match the servers. There is no `-transport` flag: gateway hop TCP, game-server hop KCP, neither selectable. |
| `-movement cluster\|still\|spread` | `cluster` | The bottleneck experiment control. See below. |
| `-encoding proto\|json` | `proto` | **Protobuf is the default because it is the wire the client speaks (ADR-9).** `json` is the legacy arm, kept for A/B sweeps (`scripts/encoding-sweep.sh`). The two differ ~5x in bytes per client from identical load, so the summary header always names the arm it drove. Until 2026-09-07 the default was `json`, and one full sweep measured the wrong wire before the header said so. |
| `-baseline-entities N` | 0 | Entities the server holds with **no** players — its enemy spawner, 6 on a stock map server. The validity gate marks a level INVALID when the server reports more entities than players (a dirty server); this declares how many are there by design. Players never get an allowance. Recorded in the JSON as `config.baseline_entities`. Or start the bench server with `GAMESERVER_ENEMIES=false` and leave this at 0. |
| `-tick-rate` | 15 | Client input rate. Matches the server; sending faster gains nothing (the tick loop coalesces to the newest input per player per tick). |
| `-json`, `-label` | — | Machine-readable output. |
| `-fail-on-degraded` | off | Exit 1 on a degraded level, for CI. |

### Why pre-signed JWTs are the default

The mission is to benchmark the **game path**. Driving real Nakama logins folds
Nakama's HTTP stack, its Postgres round-trips and account creation into a number
that is supposed to describe the game server's tick loop — a 200-player ramp
would measure Nakama's login throughput instead. A pre-signed token is the exact
token Nakama's `gateway_token` RPC would mint (same HS256 secret, same claims),
so the gateway's verification path is unchanged.

Use `-auth=nakama` when login throughput *is* the question.

### Why `-join=direct` exists

Per [ADR-3](../docs/ARCHITECTURE-DECISIONS.md#adr-3--gateway-is-a-redirector-not-a-router)
the gateway is a redirector deliberately *not* in the gameplay data path, so a
game-server capacity number should not include it. `-join=direct` mints the same
`sid`-bound join token the gateway would and dials the game server directly; the
server-side path from join onward is byte-for-byte production.

It is also **required** above ~10 players, because two config ceilings stop the
gateway path long before any performance limit:

- `GATEWAY_CONN_RATE_PER_MIN` = 10/min per source IP — every virtual player
  shares one IP, so player 11 is rate-limited;
- the registry advertises `capacity=100` and the gateway refuses allocation past
  it (the game server independently refuses at `GAMESERVER_CAPACITY`).

### Why `-movement` is an experiment, not a knob

The tick does three O(n) things per client — AOI distance scan, delta diff, and
snapshot build + JSON — so the tick is O(n²) three times over. Only the third
depends on whether entities moved:

- `still` — zero-vector input. Ack still advances, positions do not, so deltas
  come out empty and the serialization term collapses. Scan and diff stay at full
  cost.
- `cluster` — every **player** moves every tick and stays in every other player's
  AOI. All three terms at full cost, in the players.

> **⚠ `cluster` walks the players out of any crowd that does not march with them,
> and it is the default.** Players leave the origin along +X at 5 u/s against a
> 50-unit AOI radius: clear of an origin-centred population in ~10s, ~300 units away
> by the end of a default 60s window. Against **server-side** entities —
> `LOADTEST_ENTITIES`, which orbit the origin, or a stock map's enemy spawner — the
> visible set collapses *during* the run while the report still names the population
> it started with.
>
> Measured 2026-09-09, 1 player, 300 `LOADTEST_ENTITIES`, server-side snapshot
> bytes/s sampled every 4s:
>
> | movement | bytes/s over the run |
> |---|---|
> | `still` | 117.6 kB/s, flat for the whole run |
> | `cluster` | 113 → 80 → 50 → 17 → **0.6** kB/s by t=24s |
>
> So a default-configuration run longer than ~25s against a stationary entity
> population measures a nearly empty AOI. **Use `-movement still` whenever the
> density under test comes from server-side entities rather than from the players
> themselves.** `cluster` remains correct for player-vs-player density, which is what
> it was built for. Pinned by `TestClusterLeavesAStationaryCrowd`.

The difference at equal player count is a direct measurement of serialization
cost, with no server-side change. This is how BENCHMARK.md attributes ~80% of
tick time to serialization and ~20% to the AOI scan.

`spread` gives each player a distinct heading. Note it is **not** a low-density
control: at 5 u/s with a 50-unit AOI radius, a 60s run cannot separate more than
~9 players out of AOI. Use `still` as the cheap-serialization control.

## Final teardown burst and persistence (#545)

`-teardown graceful|abrupt` controls the final leave, independently of churn drops.
The default remains graceful and uses the existing concurrent send/drain/close path.
Explicitly supplying either value enables a barrier: all bot loops stop before any
final socket close is released. `graceful` sends `MsgDisconnect` and drains KCP as
before; `abrupt` closes the game-server socket without sending `MsgDisconnect`.
The server detects that link loss later and starts its hold then. A simultaneous
client close does not itself prove simultaneous server detection or hold expiry;
check the server log ticks and times in the measurement.

Explicit use adds `teardown` to `result.json`: `mode`, `start_utc`, `end_utc`
(UTC RFC3339Nano), and `players` sorted by `user_id`, with `last_self` (`x`, `y`,
`hp`, `tick`, or null if never observed) and `msg_disconnect_sent` (a successful
write, not proof of server processing). Start is barrier release; end is all bot
teardowns completed. Omitting the flag preserves the existing JSON shape and wire
behavior. Last observations are evidence, not the hold-state reference: movement
coast or damage before link-loss detection can change what the server holds.

After holds expire and saves finish, export `player_states` using psql CSV header
(scope the query to the measurement users if desired):

```sh
psql "$GAMESTATE_DATABASE_URL" -c '\copy (select user_id,map_id,x,y,hp,max_hp,updated_at from player_states) to stdout csv header' > player-states.csv
go run ./cmd/persistcheck -log gs-log.jsonl -states player-states.csv \
  -since 2026-12-15T00:00:00Z -until 2026-12-15T00:05:00Z \
  -result result.json -out persistcheck.json
```

`persistcheck` uses only Go's standard library for log/CSV parsing (no DB driver).
It accepts production `{ts,msg}` JSONL, Docker `{time,log}` envelopes containing
JSON or plain text, and timestamped plain lines from `docker logs --timestamps`.
Plain exception continuations inherit the preceding timestamp; a relevant entry
without a timestamp is an error. The inclusive time window selects users whose
**last** hold/release observation in the entire supplied log falls inside it.
Use a complete run log, including teardown and save completion.

Each selected user is classified as `match`, `mismatch`, `missing_row`, or
`stale_row`. Coordinates must be equal after parsing both with float32 precision;
HP must be equal; `updated_at` must be at least the hold time minus one second.
Staleness takes precedence over coordinate/HP mismatch. The JSON includes expected
and actual state, class counts and in-window line counts for `Failed to save player`,
`53300`, `too many connections`, and the exact removal retry/final-failure messages
from `AsyncSaver.cs`. A line may contribute to multiple counters.

The optional `-result` attaches each bot's last observation and requires every
teardown user to have a final hold/release observation in the window. It does not
require the bot observation to equal the server's later frozen state. JSON is
written to `-out` (default `persistcheck.json`), with a short text table on stdout.
Exit codes: 0 all rows match and no save/connection failures; 3 any row failure,
save/connection error, or no selected users; 1 invalid input or missing teardown
hold evidence. Retry lines count as failed-save lines even if a later retry succeeds.

## Churn: disconnect/rejoin (readiness gate G5)

Gate G5 says a dropped client that rejoins inside the hold window resumes the same entity,
position and hp. A steady-state run never drops anyone, so it cannot test that. **Churn mode**
drops bots and rejoins them while the rest of the fleet keeps playing. It is **off by default**:
with `-churn-interval` unset nothing below is read and a run is exactly what it was before.

```bash
# 25 sealed bots, one drop every 3 s fleet-wide (a given bot every 75 s), 5 s offline, 10 minutes
./loadtest -join direct -sealed -players 25 -movement cluster -duration 600s \
  -churn-interval 3s -churn-mode abrupt -churn-offline 5s -churn-hold 30s
```

| Flag | Default | Meaning |
|---|---|---|
| `-churn-interval` | `0` (off) | Gap between two drops **across the whole fleet**, not per bot. Each tick drops the next idle bot, round robin by index. A bot is never dropped again before its previous cycle (offline, rejoin, verdict) has finished; a tick that finds no idle bot is counted in `skipped_no_idle_bot`. Drops are issued only inside the measurement window. |
| `-churn-mode` | `abrupt` | `abrupt` closes the sockets and sends nothing (a link drop: the server finds out from its own heartbeat, KCP dead-link or idle checks). A rejoin that lands before the server noticed *supersedes* the stale connection. `graceful` sends `MsgDisconnect`, then waits up to 200 ms for all KCP segments to be ACKed before closing; the server saves and releases at once with a zero hold, so the hold window is **not** exercised. |
| `-churn-offline` | `5s` | How long a dropped bot stays away. Must be **shorter** than `-churn-hold`: a rejoin after the hold expires is an expiry test, not a continuity case. |
| `-churn-hold` | `30s` | The server's reconnect hold window (30 s on a map, 60 s in a dungeon). The harness cannot read it off the server, so it is **declared**; declare the truth. |
| `-churn-pos-tolerance` | `0` (derived) | Position tolerance in world units of the **informational** comparison with the bot's own record (`continuity_vs_record`). `0` derives it from the entity speed x (snapshot period + input interval + the server's 267 ms input coast) + 0.01, which is about 2.01 units at 5 u/s and 15 Hz. The derived value does **not** include network delay: set it explicitly under netem delay. churnjudge, which gives the G5 verdict, compares with the server's `hold_state` line within 0.01 units and does not read it. |

How a rejoin is judged (#546). The G5 question is whether the server restored the state it
**held**, and on an enemy-AI stack that is not the state the bot last saw: the server cannot know
an abrupt drop happened until its dead-link check fires (about 3 s), and until then the entity is
a live player that enemies hit and sometimes kill. The hold then restores that damaged state
exactly, so comparing a rejoin with what the bot saw before it dropped reported `hp_changed` and
`position_out_of_tolerance` for restores that were correct. No client-side observation can prove
the held state either (a peer's last sighting can still be followed by a hit), so the **game
server logs it**, and the verdict is split in two:

- **`loadtest` (in process)** drops, rejoins and records every cycle, and decides only what the
  harness can see by itself: every drop rejoined, no cycle cut off or lost, a baseline for every
  drop, the per-session received ratio and the return to baseline. Its continuity line says
  `continuity: pending hold-state judgement (churnjudge)`.
- **`churnjudge`** (below) matches every recorded cycle with the server's `hold_state` line and
  gives the **G5 continuity verdict**. It requires the in-process verdict to pass as well.

**Quiesce and record.** A bot ordered to drop first stops: it keeps sending inputs, with no
movement and no attack (abuse modes off), until a snapshot acknowledges the first still input
(`AckTick`) and shows its own entity at the same position as the previous acknowledged snapshot.
That observation is the **record**; then it drops (abrupt or graceful). The wait is bounded by 2 s
(`churnQuiesceTimeout`; a healthy link needs well under 0.5 s, and a longer wait only adds
exposure to enemies). On timeout `quiesce_timeout` is counted, the bot still drops and rejoins,
and its sample carries `quiesce_timeout: true`, which churnjudge never judges. If the bot sees its
own entity change between the record and the drop the sample carries `self_damaged: true`.

**Samples.** Every cycle whose rejoin got its first keyframe is written to `result.json`
`churn.samples`: `user_id`, `entity_id`, `mode`, `drop_utc`, `rejoin_attempt_utc`, `join_ok_utc`
(RFC 3339, nanoseconds, UTC, the generator's clock), `record {tick, x, y, hp}`, `quiesce_timeout`,
`self_damaged`, and `after {ok, id, tick, x, y, hp}` (the first keyframe after the rejoin; `tick`
is set even when the entity was absent). Ticks are the server's base ticks as snapshots carry them.

**In-process comparison, informational.** Each rejoin is still compared with the bot's own record
(same entity, position within the tolerance, same hp) and counted in `churn.continuity_vs_record`
(`checked`, `pass`, per-field pass/fail, largest displacement, a few mismatches). It is labelled
and printed as `vs_record (informational, not the G5 verdict)`: a mismatch there is usually a hit
before the hold, never a failure of the run, and a match is not a G5 pass.

**The server's `hold_state` line.** At the moment it marks a dropped player's entity Linkdead the
game server logs, once per disconnect, through its ILogger:

```text
Player {UserId} hold_state kind={hold|release} tick={Tick} x={X} y={Y} hp={Hp}
```

`kind=hold` for a non-graceful disconnect (the hold window starts), `kind=release` for a graceful
leave (save and release at once). `tick` is the server's base tick at capture (the number `/status`
reports as `current_tick` and snapshots carry), `x` and `y` are float32 rendered round-trip
(`"R"`, invariant culture) and `hp` an int, all read in the same world update that sets Linkdead,
so they are the state the hold freezes and the graceful save persists. An entity the server cannot
resolve logs `x=NaN y=NaN hp=-1`; the line is never skipped. In production the console logger
writes JSON lines (`{"ts": "...", "level": "INFO", "category": "...", "msg": "<rendered>"}`).
A rejoin that supersedes a link the server has not found dead yet skips the hold and logs **no**
line.

**`churnjudge`.** Capture the game server's log for the whole run (for example
`docker logs <gameserver> > gs-log.jsonl`, plain or gzip) and run:

```bash
go run ./cmd/churnjudge -result result.json -log gs-log.jsonl [-out churnjudge.json]
```

Churn runs now include `churn.events_schema: "rpg-mmo.churn-events/v1"` and
`events_observed` (DAMAGE/HEAL observations targeting this run's players before
deduplication, including an explicit zero). Optional `churn.events` contains
`tick` (snapshot server base tick), `target_id`, `source_id` (omitted if unknown),
`type` (1 DAMAGE, 2 HEAL), `amount`, `ordinal` and `observer_id` (first observer).
Each bot records events for every visible run player, not just itself. Handles
use the current connection's table, reset on each keyframe. Events deduplicate
by target/tick/type/amount and the zero-based ordinal among events with that
target/type/amount in the snapshot. Every observer that sees the target receives
all its events in simulation order, even when the attacker is outside its AOI.
Source visibility therefore does not affect event identity; a later observer's
resolved source fills an unknown `source_id`, while `observer_id` remains the
first observer. History and deduplication are capped at 500,000 events;
`events_dropped` records overflow and fails the judge. No recorder runs without
churn. Events are edge-triggered: snapshots do not replay missed history.

`churn.observer_coverage` maps each target to compact `{start,end}` server-tick
ranges in which at least one **other** bot's reconstructed snapshot entity set
contained it. Successive observations at most one configured snapshot cadence
apart merge; gaps remain separate (a range does not prove delivery on every base
tick). There are at most 4,096 ranges per target; `coverage_dropped` fails the
judge if that cap is exceeded. `observer_covered` in each judged sample means a
range intersects the estimated reattach-to-first-observation window; it is an
availability diagnostic, not proof that no events were lost within that window.

For the new events schema, the judge parses the first matching
`Player <user> reconnected, hold cancelled` line after the hold line and estimates
reattach tick as `hold.tick + (cancel.ts - hold.ts) * base_hz`.
`-base-hz` overrides `config.sim_critical_hz` in the result, falling back to 60.
It computes `expected_observed_hp = reference.hp - DAMAGE + HEAL` for events in
`(reference.tick, after.tick]`, excluding the hold-start boundary bucket.
An event label is its snapshot tick, so its production tick lies in
`(label - worldEvery, label]`, where `worldEvery` is
`config.sim_critical_hz / config.sim_world_hz` (default 4; non-integral ratios
round up conservatively). Events labelled after `reference.tick` but before
`reference.tick + worldEvery` may already be included in the reference HP:
the judge excludes them from both HP arithmetic and hold-defect detection,
counting them as `boundary_events` per sample and in total. A differing HP
matching the adjusted value, with unchanged
entity/position and all contributing events after estimated reattach, is
`explained_by_post_resume_damage` (also used for healing), counted separately as
neither pass nor failure. The report retains reference HP and records the expected
observed HP, event totals and estimated tick. Damage before `reattach_tick - 6`
(100 ms at 60 Hz) counts as `damage_during_hold` and fails the verdict, including
when HP otherwise matches. An unexplained HP difference with observer coverage
remains `clean_fail`/`damaged_not_restored`; without coverage it is
`unevaluable`, reason `no_observer`. Missing reconnect timing cannot explain an
HP difference. Old result files without `events_schema` use the previous logic
exactly. Judge schema stays v1: these fields and the new class are additive.

It writes the verdict JSON (default `churnjudge.json` next to the result) and prints a summary;
exit 0 is PASS, 3 FAIL, 1 could not judge (bad flags, unreadable or non-churn result, unreadable
log). For every sample:

1. **Match.** The `hold_state` lines of the sample's user whose `ts` lies in
   `[drop_utc - 2 s, join_ok_utc + 2 s]` and whose `tick` lies in `[record.tick, after.tick]`.
   The 2 s slack absorbs the difference between the generator's and the server's wall clocks
   (they must agree to well under 2 s; the summary prints `hold_state ts - drop`, which is the
   server's detection delay plus that offset). The tick bound needs no clock agreement and keeps
   out the bot's own end-of-run teardown line, which can land within the slack after its last
   rejoin. Per-user drop cycles are assumed to be far apart compared with one cycle's window: at
   the documented settings (25 bots, one drop every 3 s fleet-wide) a given bot drops every 75 s.
   No line is `unevaluable: no_hold_line`; more than one is `unevaluable: ambiguous`; an
   unresolved line is `unevaluable: hold_line_unresolved`; a sample with `quiesce_timeout` is
   `unevaluable: quiesce_timeout` without looking for a line.
2. **Reference.** The line's state. The sample is **damaged_before_hold** when the reference hp
   differs from the record's, its position is farther than `positionEpsilon` (0.01 units) from the
   record's (the record is taken at rest), or the bot saw its own entity change before dropping.
3. **Exact comparison** of the first keyframe after the rejoin with the reference: same entity
   (`after.id == entity_id`), position within 0.01 units (float32 rounding only, no derived
   tolerance), same hp. An entity absent from the keyframe fails all three. A clean sample counts
   as continuity pass or fail; a damaged sample as `damaged_restored` or `damaged_not_restored`,
   **never as a pass**, and a damaged sample not restored is a continuity failure.

**PASS** only when result.json carries a loadtest verdict that is not INVALID (an INVALID run, e.g.
a raw received ratio of 1.40, or a missing verdict FAILS and the reason names it), its in-process
churn verdict passed, every drop has a sample, no
`hold_state` line in the log is malformed, every sample is evaluable, every clean sample passes,
every damaged sample is restored, and there is at least one clean sample. The verdict JSON counts
all of it (`clean_pass`, `clean_fail` and per field, `damaged_before_hold` / `damaged_restored` /
`damaged_not_restored`, `unevaluable` with reasons), splits the matched samples **by kind**
(`hold` vs `release`), counts `graceful_drops_held` (a graceful drop whose server line is
`kind=hold`: the server never saw the `MsgDisconnect`, #544) and the run's unmatched lines by kind
(the end-of-run teardown of every bot), and lists every sample with its class, reference, record
and rejoin.

Graceful churn and each bot's final teardown share the same disconnect helper. After sending
`MsgDisconnect` (sealed when configured), it polls the KCP send queue every 2 ms until empty,
with a 200 ms bound, then closes even on timeout. Abrupt churn sends nothing and never waits.
The JSON `client` object, text summary and `churnjudge` JSON/text report include whole-run
`graceful_leaves`, `disconnect_send_failures`, `disconnect_ack_timeouts` and
`disconnect_ack_unknown`, **including final teardown**, beside the judge's drop-only
`graceful_drops_held`. Send failures and ACK timeouts are separate outcomes; a transport ACK
proves receipt, while the server's `hold_state kind=release` proves application processing.
Non-KCP connections send and close without waiting or claiming a KCP ACK.

Pinned kcp-go v5.6.72 has no public session send-queue accessor. The harness validates its
private `mu sync.Mutex` / `kcp *kcp.KCP` layout once and reads `KCP.WaitSnd()` under that mutex;
`TestDisconnectKCPLayoutAndDelivery` must pass when changing that pin. Wrappers expose
`Unwrap() net.Conn` to preserve this behavior. If the layout no longer matches, the helper
waits at most `min(200 ms, KCP interval + 2 * SRTT)` and reports `disconnect_ack_unknown`;
it never treats that fallback as an acknowledged leave.

What is exact and what is not:

- **Exact:** the reference is the server's own state at hold start (or at the graceful save),
  read under the same world write as the Linkdead flag; the comparison is the three G5 fields
  within float32 rounding; matching is bounded by server ticks.
- **Not exact, and failing closed:** a rejoin that supersedes an undetected link has no line and
  is unevaluable (a FAIL that names `no_hold_line`, not a pass); an enemy hit that lands between
  the reattach and the first keyframe (one snapshot period) reads as an hp failure; a generator
  clock more than 2 s off the server's leaves samples unmatched.

The churn section of the summary (`--- churn ... ---`) and `result.json` `churn` report: drops,
rejoins attempted / succeeded / after-hold / aborted / no baseline, `continuity: pending hold-state
judgement (churnjudge)`, the sample count, `quiesce_timeout` and `self_damaged`, the informational
`vs_record` line, the received-ratio line (below), rejoin latencies (drop to join, attempt to join,
drop to first keyframe), and the server's counts before the first bot joined and after the last
left.

**`churnjudge-unity`: the same judge for the rendered Unity client (G5 prereg R3).** The Go
harness records one `load.ChurnSample` per drop in `result.json`. The Unity TestLab player records
none: it writes one `events.jsonl` per player process. `backend/loadtest/churnjudge/` (package
`churnjudge`) rebuilds the samples from those events and gives them to `load.JudgeChurn` with the
server's `hold_state` log. The core judge still does the line match and the exact comparison (same
entity, position within 0.01 units, exact hp). The adapter adds the event reader, the prereg
class mapping and the cell verdict of the pre-registration
(`backend/docs/measurements/2026-12-21-g5-unity-churn-prereg.md`, sections 6.2 and 8.2).

```bash
go run ./churnjudge/cmd/churnjudge-unity -cell u1 -log gs-log.jsonl \
  -events player-1/events.jsonl -events player-2/events.jsonl [-out churnjudge-unity.json]
```

| Flag | Default | Meaning |
|------|---------|---------|
| `-cell` | required | `u0`, `u1`, `u2`, `u3` or `cal`. `u1`, `u3`, `cal`: abrupt drops, planned line kind `hold`. `u2`: graceful drops, planned kind `release`. `u0`: control, no drop. |
| `-log` | required | Game server log, JSON lines, plain or gzip. |
| `-events` | required, repeatable | One Unity TestLab `events.jsonl` per player process, plain or gzip (sniffed). A relaunch (U2) gives more files for one user. |
| `-run-id` | the cell | Run id recorded in the verdict. |
| `-out` | `churnjudge-unity.json` next to the first `-events` file | Verdict JSON, schema `rpg-mmo.churnjudge-unity/v1`. |
| `-damage-events` | none | Rule-H event source: JSON `{"schema":"rpg-mmo.churn-events/v1","events":[...],"observer_coverage":{"<user>":[{"start":..,"end":..}]}}`, with `events` as `load.ChurnEvent`. Absent means no event source. |
| `-base-hz` | `60` | Server base tick rate, used to estimate the reattach tick for rule H. |
| `-min-clean` | `20` | Floor of `clean_pass` samples (`u1`, `u2`, `u3`). |
| `-max-unevaluable-share` | `0.10` | Largest share of attempted drops that may be unevaluable. |
| `-pre-drop-tolerance` | `3.0` | Pre-drop tolerance of a clean sample, in world units. It does not relax the 0.01 restoration check. |

Exit codes match `churnjudge`: 0 for PASS (and NOT_COUNTED), 3 for FAIL, INVALID or INCONCLUSIVE, 1
when the cell cannot be judged (bad flags, unreadable log or events).

*Unity event contract.* Each line is `{"t":<realtimeSinceStartup s>,"st":<scenario s>,"event":"<kind>",...}`.
The adapter reads these kinds and ignores (but counts) every other kind and every non-JSON line:

| Event | Fields the adapter reads |
|-------|--------------------------|
| `in_world` | `user_id` (the user of the file). Any event may also carry `user_id`. |
| `pre_drop_state` | `unix_ms`, `entity_id` (or `id`), `tick`, `x`, `y`, `hp`; one per injected drop; `user_id` optional. |
| `rejoin_state` | `unix_ms`, `entity_id` (or `id`), `present` (default true when the entity id is non-empty), `keyframe`, `tick`, `x`, `y`, `hp`; written at the first keyframe after every join or reconnect. The initial join is not a sample. |
| `session_closed` | Time, `cause` (Netcode `DisconnectCause`; absent counts as none) and `reason` (text), to judge an unplanned close. |
| `reconnect_attempt`, `reconnected`, `reconnect_failed` | Kind and time only. |
| `error`, `finish` | Read only after an unplanned `session_closed`, as exit evidence: `error`, or `finish` with `outcome` (`completed` and `left` are a normal end; `error`, `aborted`, `destroyed`, `quit` are not). A file with no `finish` event counts as a crash. |

The wall clock of an event is its `unix_ms` (integer ms) or `utc` (RFC3339). An event without one
gets UTC from a per-file offset `unix_ms - t*1000`, the median over the events of that file that
carry both. A file with no anchor has no UTC, and samples that need it are unevaluable
`no_wall_clock`. A file with no user id is an input error: it is listed in `files_without_user`,
never merged into another user, and makes the verdict INCONCLUSIVE.

*Samples.* Per user, the files are ordered by the first UTC event of each file (a file with no
wall clock comes last, in the order given) and each file keeps its events in line order; each
`pre_drop_state` opens one attempted
drop: its time is the drop time and its `tick`/`x`/`y`/`hp` are the record. `quiesce_timeout` and
`self_damaged` are false. For an abrupt drop the join time is the first `reconnected` after the
drop (fallback: the `rejoin_state` time) and the rejoin attempt is the first `reconnect_attempt`.
For a graceful drop the join time is the first `in_world` of a later file of that user (same
fallback). The sample's "after" state is the first `rejoin_state` after the join: OK needs
`present` and `keyframe`. These drops never reach `load.JudgeChurn`; the adapter calls them
unevaluable with its own reason: `no_rejoin_state`, `rejoin_not_keyframe`, `no_wall_clock`,
`incomplete_pre_drop_state`, `incomplete_rejoin_state`, and `next_drop_before_rejoin` (a second
`pre_drop_state` arrives first).

*Prereg class mapping (6.2).* The core judge's own `Pass` and `Reason` are ignored (the verdict
says so in `core_pass_ignored`): they include the loadtest run verdict and the in-process churn
verdict, which a Unity cell does not have. Only its per-sample result is used.

| Core result | Prereg class |
|-------------|--------------|
| Unevaluable (`no_hold_line`, `ambiguous`, `hold_line_unresolved`, `no_observer`, ...) | `unevaluable`, with the core reason |
| Damaged only in position, and the reference is within `-pre-drop-tolerance` of the record | `clean_pass` or `clean_fail` (restoration still checked at 0.01 units). `pre_drop_distance_units` is recorded per sample. |
| `explained_by_post_resume_damage` (needs `-damage-events`) | `explained_post_resume_damage`: neither pass nor failure |
| Entity and position restored but hp differs, no `-damage-events` | `unevaluable`, reason `no_damage_event_source`; never a pass and never silently a MISS |
| `clean_fail`, `damaged_not_restored` | also counted as `miss` |

*Verdict (8.2, continuity part).* The verdict is one of PASS, FAIL, INCONCLUSIVE, INVALID and
NOT_COUNTED. When several conditions hold, INVALID wins over FAIL and FAIL wins over INCONCLUSIVE;
every condition that holds is listed in `reasons`.

- **INVALID** (excluded for attribution, prereg 6.1 and 8.2: the cell cannot say what the drop did)
  in every cell `u0`-`u3` and `cal`, in two cases. An *unplanned* event is one outside every
  drop-to-rejoin interval of its own user (the final teardown after the user's last event is excluded).
  1. An unplanned `session_closed` with a **client-side cause** (prereg amendment, section 15,
     2026-12-25). The cause is both: (a) no server-initiated close reason, so the event `cause` is not
     `Kicked`, `ServerDisconnect` or `PeerClosed` (an absent `cause` counts as none); and (b) process
     exit or crash, so in the same events file, after the close and with no `reconnected` or `in_world`
     event between, there is an `error` event, or a `finish` event with an outcome other than
     `completed` or `left` (an absent outcome counts as exit), or the file ends with no `finish` event. Count:
     `observer_unplanned_session_closed_client_side`.
  2. An unplanned `reconnect_attempt` that does **not** follow an unplanned `session_closed` of the
     same client (no `reconnected` or `in_world` between): the control reconnected on its own. In `u0` this is the
     control reconnecting by itself. Count: `observer_unplanned_reconnect_attempt`.
  The reason reads "invalid for attribution".
- **Unplanned `session_closed` without a client-side cause is FAIL** (8.2: a non-dropped client
  disturbed), in every cell. Count: `observer_unplanned_session_closed_fail`. An unplanned
  `reconnect_attempt` that follows an unplanned `session_closed` of the same client with no
  `reconnected` between is judged with that close, because Netcode reconnects after every non-local
  close and INVALID would otherwise outrank every such FAIL; count:
  `observer_unplanned_reconnect_attempt_after_close`. `observer_unplanned_session_closed` stays the
  total of unplanned closes. `unplanned_session_closes` lists each close: `user`, events `file`,
  `line`, `cause`, `reason`, `client_side` and the exit evidence.
- **FAIL** if any of: `miss > 0`, a rejoin that did not resume the same entity, a rejoin after the
  hold (a matched `hold` line with no `reconnected, hold cancelled` line of that user between the
  hold line and join + 2 s), `reconnect_failed > 0` (`u1`), a matched line of the wrong kind
  (`wrong_kind_lines`: `hold` in `u2`, `release` in `u1`/`u3`), damage during the hold when
  `-damage-events` is given, or **a drop whose rejoin never landed**: no `reconnected` event after an
  abrupt drop (`u1`, `u3`, `cal`), no `in_world` event of a later file after a graceful drop (`u2`).
  A `rejoin_state` alone does not count as a landed rejoin, even when the sample is clean. The drops
  are named in the reason and in `drops_without_rejoin`, and each sample carries `join_landed`.
  This is the 8.2 reading ("a rejoin that fails"); the section 9 reading (an INVALID drop) gives
  the same outcome for G5, never a PASS. `u0` FAILs on any `pre_drop_state`, or any `hold`/`release`
  line of the run's users inside the run window (the final teardown after the user's last event is
  excluded).
- **INCONCLUSIVE** if: `clean_pass` is below `-min-clean` (`u1`, `u2`, `u3`), the unevaluable share
  is above `-max-unevaluable-share`, fewer drops have their planned line than were attempted, no
  drop was attempted, an events file has no user id, a `hold_state` line in the log does not parse,
  or (`u0`) a user's `hold_state` lines cannot be windowed.
- Otherwise **PASS**. `cal` produces every count but its verdict is `NOT_COUNTED` (the verdict it
  would have is `verdict_if_counted`).

*What it does not judge* (`not_judged_here` in the verdict): a snapshot gap above 250 ms, the cut
silence check, leaked entities after the cell, server base-tick p99 and overruns, and the validity
of the host and the firewall rule. The harness and the server instruments own those.

**Return to baseline.** After the last bot leaves the harness waits up to the hold window plus 10 s
for the server to be back where it started, read from **`/status`** in one request so the numbers
agree: **non-enemy entities (`entities - enemies_alive`) and `players_online` must be at or below
their start values.** Enemies are excluded because their population grows to its budget during the
run and decays slowly afterwards, so raw `entities` stays above the start for minutes with no player
entity left; a leaked player (online, or held past its window) is in the non-enemy count. The raw
`/metrics` values (`entities`, `players_online`, `kcp_sessions`, `gateway_connections_active`) are
reported beside it and do not decide (a KCP session is reaped by its own 60 s idle timer). If
`/status` cannot be read at the start or the end the return to baseline is unproven and the verdict
is FAIL, naming `/status`.

**Received ratio in churn mode: per live session.** An abruptly dropped session stays a snapshot
viewer on the server until the dead-link check fires, so the server's `snapshots_sent` counts
snapshots to sessions nobody reads, and a long-offline cell read as frame loss with none on any live
session. In churn mode the harness therefore bounds what each of its **own** sessions can have been
sent, from the time it was live, never from what it received:

- A session is **live** from `JoinTokenResp` OK (join or rejoin, before the sealed handshake) to the
  bot's drop or its teardown, on the harness's monotonic clock. Only the part inside the
  measurement window counts.
- The server sends at most one snapshot per world tick to each viewer and cannot tick faster than
  its configured `SIM_WORLD_HZ` (it can only slip below it under load). A session live for `t`
  seconds of the window is therefore **expected `ceil(t x sim_world_hz)` snapshots**, with
  `sim_world_hz` read from `/status`. A session that received nothing, or one frame, counts with its
  full expected: a lost session and frames missing at a session's start or end are loss, never an
  exclusion.
- `client.snapshots_received_ratio` = sum received inside the window / sum expected, over every
  session live in the window. Snapshots the server enqueued to a session after its bot dropped it
  lie outside every live interval and never enter the denominator.
- `client.snapshots_received_ratio_raw` is always `received / server sent`, the old definition.
- Next to the ratio, `client.session_snapshots.achieved_world_hz` is the server's achieved world
  rate over the window: the `/status` `current_tick` delta between a read at each window edge,
  divided by the interval between the two reads on the harness's monotonic clock and by
  `sim_critical_hz / sim_world_hz` (`achieved_world_hz_source` names this; if a read failed it falls
  back to `achieved_tick_hz / (sim_critical_hz / sim_world_hz)` from the end read, the server's own
  short sliding window, and says so). Because the denominator uses the configured rate, a server
  that ticks below it lowers the ratio too: `achieved_over_configured_world_hz` below 1 says how much
  of a ratio below 1 is tick slip rather than loss. It is reported, never in the verdict.
- `client.session_snapshots` also reports `applied`, `not_applied_reason`, `expected_basis`,
  `configured_world_hz`, `window_sec`, `live_session_sec`, `sessions`,
  `sessions_under_two_snapshots` (included, not excluded), `received`, `expected`, `ratio`,
  `min_session_ratio`, and **`snapshots_server_remainder`** = server sent - expected: snapshots
  enqueued to dropped sessions, minus any shortfall from the server ticking below the configured
  rate, plus window-edge skew. It may be negative (null when the server was not scraped) and is
  never in the verdict.
- `client.session_snapshots.diagnostic_tick_span` keeps, labelled **diagnostic only**, the count from
  each session's first and last received snapshot tick (`(last - first) / ticks_per_snapshot + 1`;
  a snapshot's tick is the server's base tick and consecutive snapshots are exactly
  `sim_critical_hz / sim_world_hz` base ticks apart, a capture from a real server is a unit test),
  `off_cadence_gaps` and `non_increasing_ticks`. It is blind to loss before a session's first and
  after its last received frame and to a session that received nothing, so it never decides.

What is exact and what is not: the denominator is an upper bound on what the server can have sent
each live session, up to per-edge effects that do not grow with the session's length: the send
phase can put one frame more in the interval than `ceil(t x hz)` when `t x hz` is a whole number,
and frames in flight across a window edge (or a tick catch-up burst after a server stall) can
arrive inside it although they were due just before. Everything else (a frame the server coalesced
or dropped, a session it stopped serving, ticks below the configured rate) can only lower the
ratio. A local smoke (6 sealed bots, abrupt drop every 3 s, 45 s) read 3034 / 3039 = 99.84%, worst
session 91.67% (a short session near the window end missing its first frame), achieved world rate
15.000 Hz. A tick at or below the previous one is never counted as received.

The ratio is **not applied** (the ratio stays the raw one) when the rates were not read from
`/status`, the server reported no `sim_world_hz`, the window was empty or no session was live in
it; the report says `per-session ratio: not applied (<reason>)`. `Evaluate` keeps its 0.95
threshold on `snapshots_received_ratio` (NoFrameLoss, DEGRADED). **Every validity check reads the
raw ratio**: `snapshots_received_ratio_raw` above 1.05 is INVALID however good the per-session ratio
looks (a result written before the raw field existed is read on `snapshots_received_ratio`, which
was the raw ratio then). Without churn nothing changes: the ratio is the raw ratio and
`session_snapshots` is absent.

`churn.pass` (the in-process verdict) is false when no drop was executed, any drop was not
rejoined, a cycle was cut off by the end of the run, a bot had no baseline, any other cycle failed
(`rejoin_gateway`, `rejoin_join`, `no_keyframe`, `session_lost`), the per-session received ratio
was not applied or is below 95%, `/status` was not read, the counts did not return to baseline, or
`/metrics` was not scraped. It never decides continuity; churnjudge does, and requires it.

> **Use `-join direct` for churn.** The gateway admits 10 connections per minute per source IP
> (`GATEWAY_CONN_RATE_PER_MIN`), so a gateway-path rejoin at a few per minute measures the limiter.

The rest of a churn run is an ordinary run: run it twice, once with `-churn-interval` and once
without, with the same flags and duration, to get a control (the pair differs in exactly one
thing).

## faultprobe: malformed input against a live stack

`cmd/faultprobe` sends malformed input to the gateway (TCP, optionally TLS) and the game server
(KCP/UDP) and reports, **per case**, what the server did: closed the connection, replied with an
error, dropped the datagram, or kept alive a session it should have dropped. After every case it
opens a fresh, legitimate connection on that hop to prove the server is still healthy, and it can
diff the server's own counters (`/metrics`, `/status`) across the case. It is the malformed-input
leg of the G5 fault matrix (ClickUp I4).

```bash
go build -o faultprobe ./cmd/faultprobe
./faultprobe -list                                   # every case, what it sends, what a clean reject is
export JWT_SECRET=... JOIN_TOKEN_SECRET=... TRANSPORT_KEY=...   # never as flags: argv is visible
./faultprobe -gateway-addr gateway:8000 -gateway-tls -gateway-ca tls.crt \
  -gameserver-addr gameserver:9000 -server-id gs-dotnet-map_01 -join direct -sealed \
  -gameserver-metrics http://gameserver:9101/metrics -gateway-metrics http://gateway:9102/metrics \
  -gameserver-status http://gameserver:9101/status -strict -json faultprobe.json
```

21 cases in groups: `gateway` (truncated frame, bad length prefix of 0, `0xFFFFFFFF` and
`MaxMessageSize+1`, garbage body, oversized frame, garbage after a good auth), `kcp` (garbage and
oversize datagrams, truncated KCP segment, truncated and bad-length first frames, garbage body,
oversized frame, garbage after a good join) and `sealed` (a cleartext frame where the sealed hello
is required, a replayed sealed frame, a replayed datagram, a flipped AEAD byte; these need
`-sealed`). `-cases` and `-skip` take case names or the groups `all`, `gateway`, `kcp`, `sealed`;
an unknown name is an error.

Verdicts: `PASS` (clean reject, server healthy afterwards), `FAIL` (wrong outcome, an unhealthy
server, or a tick-overrun increase above `-allow-overruns`), `INCONCLUSIVE` (a clean reject but no
health check could run), `ERROR` (the probe could not set the case up), `SKIPPED` (a secret or
`-sealed` is missing). Exit codes: `0` every selected case ran, `1` the probe could not run (bad
flags, or the **baseline** health check failed, in which case nothing malformed is sent), `3` with
`-strict` when any case is `FAIL` or `ERROR`.

Safety notes:

- It **only dials the two addresses it is given** and refuses `-join gateway`: the join token is
  minted locally, so it never follows an address the gateway hands back.
- It is not a flood tool. It paces itself below the targets' limiters so it measures the handlers
  and not the limiters: `-gateway-conns-per-min` (default 8, below `GATEWAY_CONN_RATE_PER_MIN` =
  10), `-kcp-sessions-per-min` (default 12, below the per-IP KCP session cap),
  `-datagram-interval` (default 50 ms, minimum 10 ms), `-case-interval`. The largest single send
  is one oversized frame. Timing flags are capped at 5 minutes.
- Secrets come from `JWT_SECRET`, `JOIN_TOKEN_SECRET` (defaults to the JWT secret) and
  `TRANSPORT_KEY`. The `-jwt-secret` style flags exist but leave the value in the process list.
  Secrets are never printed; the report records only whether each is set.
- A gateway with TLS needs `-gateway-tls` plus `-gateway-ca <pem>` or, for a self-signed test
  stack only, `-gateway-tls-insecure`.
- The generator shares a host with the server, so a tick overrun can be the host's. `-allow-overruns`
  names what one case may add before it fails; the default is 0. If the overrun metric is not in the
  scrape the case is `INCONCLUSIVE`, not `PASS`.

## netem-guard: packet loss, jitter and reorder with a revert that always runs

`scripts/netem-guard.sh` applies `tc netem` (loss, delay, jitter, reorder, duplicate) to **one
Docker container's own network namespace** and always reverts it. Run the load generator in a
container and shape that container; the host is never touched.

```bash
# 1 % loss on the game port, seen by the generator, held in the foreground for 10 minutes:
sudo scripts/netem-guard.sh apply --container rpg-loadgen --loss 1 --udp-port 9000 --duration 600
# 50 ms +/- 20 ms jitter, returns at once, the watchdog reverts after 5 minutes:
sudo scripts/netem-guard.sh apply --container rpg-loadgen --delay 50 --jitter 20 --udp-port 9000 --duration 300 --detach
sudo scripts/netem-guard.sh status --container rpg-loadgen
sudo scripts/netem-guard.sh clear  --container rpg-loadgen
scripts/netem-guard.sh apply --container rpg-loadgen --loss 5 --udp-port 9000 --dry-run   # prints the commands, needs no root
```

Options: `--loss PCT`, `--delay MS`, `--jitter MS` (needs `--delay`; normal distribution),
`--reorder PCT` (needs `--delay`), `--duplicate PCT`, `--udp-port PORT`, `--duration SEC`
(default 300), `--detach`, `--dry-run`. It needs `docker`, `nsenter` and `tc` on the host and root
(`sudo`).

Safety notes:

- **SSH to the VM cannot be affected.** Every `tc` command runs as `nsenter -t <container pid> -n
  tc ...` in the container's namespace, against that namespace's `eth0` only. The script refuses a
  container that uses `network_mode: host` or otherwise shares the host namespace, refuses any
  interface other than `eth0`, and refuses a container it cannot resolve to a running PID.
- **The rule cannot be left behind.** A detached watchdog (`setsid ... sleep N; tc qdisc del`) is
  started **before** the rule is installed and survives the script, the SSH session and the
  terminal; an EXIT/INT/TERM trap deletes the qdisc on any early end; removing the container takes
  its namespace and the rule with it. `--duration` is capped at 3600 s by a constant no flag or
  environment variable can raise. `status` shows the rule and the watchdog; `clear` removes both.
- **Direction.** netem shapes **egress**. In the generator container it shapes client-to-server
  traffic only; the snapshots (server to client) are not shaped. Shaping the server's downlink
  means applying it in the server's container, which is a shared stack: do that only on purpose.
- **Scope the rule with `--udp-port`.** Without it every packet leaving the container's `eth0` is
  shaped, including the TCP gateway hop and the metrics scrapes. With it only IPv4 UDP to or from the
  game port is shaped (a `prio` qdisc with one `u32`-classified band); IPv6 is not classified and
  stays unshaped.
- Jitter alone already reorders packets. Record the exact arguments with the run.
- `NETEM_GUARD_STATE_DIR` (default `/tmp/netem-guard`) holds the watchdog pid file and must be an
  absolute path of `[A-Za-z0-9_./-]`.

## Benchmarking protocol

`scripts/bench.sh` runs one level while sampling `docker stats` and the
generator's own CPU (the confound — on a dev box the generator can cost more CPU
than the server under test).

**Restart the game server between levels and wait for `gameserver_entities` to
read 0.** Entities currently leak on disconnect, so without this each level
inherits the previous one's entities and measures the wrong entity count. See
BENCHMARK.md §7.

```bash
docker restart rpg-gameserver
until [ "$(curl -s localhost:9101/metrics | awk '/^gameserver_entities/{print $2}')" = "0" ]; do sleep 2; done
```

## idle-memory: game server memory with or without load (#557)

`scripts/idle-memory.sh` starts one game server container per map id with the compose hardening
and the I1 limits (1 vCPU, 256 MiB, read-only root, tmpfs `/tmp` 16m) and samples, every
`INTERVAL` seconds: `docker stats` memory, cgroup `memory.current` and `memory.stat`
(anon / file / shmem / kernel, so page cache is visible separately), the GC metrics of `/metrics`
and the entity and player counts of `/status`. No Redis, Postgres or Nakama: the server runs on
its in-memory defaults.

```bash
cd backend/loadtest
IMAGE=rpg-mmo/gameserver-dotnet:dev bash scripts/idle-memory.sh <run id> 45 results/<dir> map_01 map_02
```

Each container also publishes its UDP game port (`GAME_PORT_BASE`, default 19001, +1 per map), so
a loaded arm drives it with `-join direct -gameserver-addr 127.0.0.1:<port> -server-id gs-<map>
-join-token-secret idle-memory-not-a-secret`. Other knobs: `PORT_BASE` (host port of `/metrics`),
`EXTRA_ENV`, `SECRET`, `KEEP=1`, `READY_TIMEOUT` (seconds to wait for each container's `/status`, default 60).
A failed scrape while sampling is recorded as `NA` (or an empty metric column) with a note on stderr,
and the logs are written and the containers removed on any exit, including Ctrl-C.

**Read the GC columns before the `docker stats` column.** Without Redis the idle server allocates
only a few KB/s and its server GC may not collect for the whole run (one gen0 collection in
40 minutes in `m557-20261215-idle-before`), so `docker stats` grows with garbage that a later GC
would free. Retained memory needs a forced collection: `GameServer.Tests/Bench/IdleEnemyRetentionBench.cs`
(`BENCH_IDLE_RETENTION=1`) measures it in process. Record: `backend/docs/measurements/2026-12-15-map02-memory-557.md`.

## G3 Windows client host

`scripts/g3-win-instance.sh` creates, inspects and destroys the one temporary Windows instance that
runs the rendered Unity client for the G3 soak (run family R1). Run it from Git Bash on the owner's
Windows PC with AWS CLI v2 and working credentials; the region is fixed to `ap-southeast-2`.

```bash
cd backend/loadtest
bash scripts/g3-win-instance.sh plan                 # read-only: AMI, subnet, guards, cost; creates nothing
bash scripts/g3-win-instance.sh up --dry-run         # every mutating EC2 call with --dry-run (permission check)
bash scripts/g3-win-instance.sh up --wait-ssh        # create, then wait until SSH answers
bash scripts/g3-win-instance.sh status --show-ip     # state, instance-hours so far, optional public IP
ssh -i ~/.ssh/rpg-g3-win-soak.pem Administrator@<public-ip>
bash scripts/g3-win-instance.sh vm-udp-rule add --sg-id sg-<test VM> --port 7777-7787
bash scripts/g3-win-instance.sh vm-udp-rule revoke --sg-id sg-<test VM>
bash scripts/g3-win-instance.sh down                 # terminate, delete SG, key pair, pem, volume; then verify
bash scripts/g3-win-instance.sh verify-down          # PASS/FAIL table, instance-hours and cost
```

**What `up` creates, and only this:** one on-demand `m7i-flex.large` from the latest Windows Server
English Full Base AMI (public SSM parameter `/aws/service/ami-windows-latest/...`; `--os 2022` picks
2022, and 2025 falls back to 2022 if its parameter is unreadable), a gp3 root volume (default and
maximum 50 GiB, `DeleteOnTermination`), a new security group `rpg-g3-win-soak-sg`, a new key pair
`rpg-g3-win-soak`, IMDSv2 required. The instance and its volume carry `Name=rpg-g3-win-soak` and
`Purpose=R1`. It runs in the default VPC, in a default public subnet of an AZ that offers the type.
No Elastic IP, no second instance, no purchase. `up` refuses to run while any instance with that
`Name` tag is not terminated, or while the security group, key pair or pem of an earlier run still
exists (run `down` first).

**Access.** The security group allows TCP 22 (3389 only with `--rdp`, 5985 only with `--winrm`) from the caller's
current public IP `/32` and nothing else. The IP is looked up at run time (`checkip.amazonaws.com`)
and held in a shell variable: it is never printed, logged or written to the state file, and IPv4
addresses in AWS error text are masked. If you switch network (or turn a VPN or WARP on or off) after
`up`, the rule no longer matches: run `down` and `up` again, or edit the rule yourself. The private
key is written only to `~/.ssh/rpg-g3-win-soak.pem` (mode 600) and is never printed. User data
(PowerShell) installs and starts the OpenSSH Server capability, opens its firewall rule, makes
PowerShell the default shell and writes the key pair's public key to
`C:\ProgramData\ssh\administrators_authorized_keys` with the ACL OpenSSH requires. Allow 5 to 15
minutes after `up` for first boot and that install; `up --wait-ssh` polls for it (30 min limit) and
`C:\ProgramData\g3-userdata.log` on the instance holds the user-data transcript.

**State and cost.** `~/.local/state/rpg-g3-win-soak/state.json` (outside the repo; override the
directory with `G3_STATE_DIR`) records the instance, security group, key name, volume, launch time and
the down time, never an IP. `status` and `verify-down` compute instance-hours from the instance's
launch time to now, or to the termination time (the instance's state transition reason, else the
recorded down time), and price them at `0.2071` USD/h (`G3_RATE_USD_PER_H` overrides).

**Teardown.** `down` revokes the recorded VM rule, terminates the instance and waits for
`instance-terminated`, deletes the security group (retrying until the network interface is gone), the
key pair and the local pem, makes sure no volume tagged `Name=rpg-g3-win-soak` and `Purpose=R1`
remains (an `available` one is deleted), then runs `verify-down`. `verify-down` exits non-zero if
anything of the run is left. Run it again after any failure; `down` is safe to repeat.

**Reaching the test VM.** `vm-udp-rule add --sg-id <VM security group> --port N[-M]` opens one
inbound UDP range (at most 256 ports) on the VM's security group for the client instance's public IP
`/32`, with the description `temp-g3-win-soak`, so the client can reach the game server's KCP port.
`revoke` removes only inbound UDP rules whose description is exactly `temp-g3-win-soak`; the existing
rule described `temp-run-lead-2026-12-15` and every other rule are never matched. The rule is
recorded in the state file so `down` revokes it and `verify-down` checks that it is gone.

`--dry-run` adds `--dry-run` to the mutating EC2 calls of `up`, `down` and `vm-udp-rule`. A call
that needs a resource a dry run cannot create (the security group, the key pair) is reported as
"not validated"; a missing IAM permission is reported as DENIED and fails. The script is
`set -euo pipefail`; `bash -n` is clean. Git Bash path rewriting is switched off inside it
(`MSYS_NO_PATHCONV`, `MSYS2_ARG_CONV_EXCL`), so `/aws/service/...` and `/dev/sda1` reach the CLI
unchanged.

## Tests

```bash
go test ./...            # CI adds -race
```

Percentiles, Prometheus parsing, histogram-quantile estimation, counter
differencing, verdict logic, sweep-flag parsing and frame decoding are all
covered. The network path is exercised by running it — there is no mock server.
