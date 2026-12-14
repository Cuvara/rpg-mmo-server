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
- the snapshots-received ratio is **above** 1.05 — the client and server windows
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
| `-churn-mode` | `abrupt` | `abrupt` closes the sockets and sends nothing (a link drop: the server finds out from its own heartbeat, KCP dead-link or idle checks). A rejoin that lands before the server noticed *supersedes* the stale connection. `graceful` sends `MsgDisconnect` first; the server saves and releases at once with a zero hold, so the hold window is **not** exercised. |
| `-churn-offline` | `5s` | How long a dropped bot stays away. Must be **shorter** than `-churn-hold`: a rejoin after the hold expires is an expiry test, not a continuity case. |
| `-churn-hold` | `30s` | The server's reconnect hold window (30 s on a map, 60 s in a dungeon). The harness cannot read it off the server, so it is **declared**; declare the truth. |
| `-churn-pos-tolerance` | `0` (derived) | Position continuity tolerance in world units. `0` derives it from the entity speed x (snapshot period + input interval + the server's 267 ms input coast) + 0.01, which is about 2.01 units at 5 u/s and 15 Hz. The derived value does **not** include network delay: set it explicitly under netem delay. |

How a rejoin is judged: against the **server's state of the entity immediately before the rejoin**,
proven by other bots, never against the bot's own last observation (#546). On an enemy-AI stack the
server cannot know an abrupt drop happened until its dead-link check fires (a few seconds), and until
then the entity is a live player that enemies hit and sometimes kill. The hold then restores that
damaged state exactly, so comparing with what the bot saw before it dropped reported `hp_changed` and
`position_out_of_tolerance` for restores that were correct. A held entity is Linkdead (never
targeted, never moved), so for a hold the state just before the rejoin is the hold-start state; if
the rejoin supersedes a link the server has not yet found dead, it is the live state the rejoin must
keep. The harness works it out in four steps, without a server change:

1. **Quiesce.** A bot ordered to drop first stops: it keeps sending inputs, with no movement and no
   attack (abuse modes off), until a snapshot acknowledges the first still input (`AckTick`) and
   shows its own entity at the same position as the previous acknowledged snapshot. That
   observation is the **record**; then it drops (abrupt or graceful, as before). The wait is
   bounded by 2 s (`churnQuiesceTimeout`; a healthy link needs well under 0.5 s, and a longer
   wait only adds exposure to enemies). On timeout `quiesce_timeout` is counted and the bot still
   drops and rejoins, but the sample is **unevaluable** (reason `quiesce_timeout`): with no
   acknowledged rest there is no record, so it can never be a pass.
2. **Peer view.** From the record to the rejoin attempt, every other bot reports what it sees of
   the dropped entity in its own snapshots. Per entity the harness keeps the observation with the
   **highest server snapshot tick** (local arrival only breaks a tie: two bots' connections deliver
   independently, so a later arrival can carry an older tick and never overwrites a newer one), and
   every **removal** a peer saw: the entity absent from a snapshot when it was in that same peer's
   immediately preceding applied snapshot.
3. **Proof.** The reference is **proven** only when
   - (i) `fresh_peer`: the highest-tick peer observation arrived no more than `churnPeerFreshness`
     before the rejoin attempt, which is 2 x the snapshot period (`SIM_WORLD_HZ`, read off the
     server) + 50 ms = 183 ms at 15 Hz: a peer with the entity in its area of interest applies a
     snapshot every period, two periods allow one lost or late snapshot, and 50 ms covers
     scheduling; or
   - (ii) `peer_saw_removal`: the entity's removal is expected (graceful drop, which saves and
     releases at once, or an offline period at least the hold window), a peer saw it removed after
     the drop, and no peer saw the entity at or after the removal tick (so it did not merely leave
     that peer's area of interest). The reference is that peer's last observation before the
     removal, the state the server saved. In abrupt mode within the hold window the entity is never
     removed before the rejoin, so a disappearance there is an area-of-interest exit and proves
     nothing.

   Anything else is **unevaluable**: `no_peer_view` (no other bot saw the entity after the
   record) or `peer_view_stale` (the newest observation was too old and no qualifying removal was
   seen). An unevaluable sample is counted with its reason, never judged, never a pass, and fails
   the verdict. The bot's own record is **never** used as a reference.
4. **Classification.** A rejoin with a proven reference is **damaged_before_hold** when the
   reference differs from the record (hp, or a position farther than the tolerance) or when the
   bot itself saw its entity change between the record and the drop. A clean rejoin is judged
   exactly as before: the **first keyframe** after the rejoin must show the same entity id, a
   position within the tolerance and the same hp as the reference, all three; an absent entity
   fails all three. A damaged rejoin is **never a pass** and is counted on its own:
   `damaged_restored` when the first keyframe matches the reference on all three fields,
   `damaged_not_restored` (and a `hold_state_not_restored` failure) when it does not.

What it cannot see: a rejoin with no peer near the dropped entity cannot be judged at all, so a run
whose bots spread out may end unevaluable (a FAIL that says so) rather than pass; run enough bots in
one area. A removal is recognised from the observer's reconstructed state, which cannot tell a world
removal from an area-of-interest exit; requiring it after the drop, only where a removal is
expected, and with no later sighting by any peer is what keeps an exit from proving a reference. If
a graceful `MsgDisconnect` is lost (#544) the entity stays live until the dead-link check, and a
peer that leaves its area of interest in that window could still be read as a removal. Damage in
the few milliseconds between the rejoin attempt and the server processing the rejoin reads as a
continuity failure (fail closed). The age and observer of the reference are printed with each
damaged sample.

The churn section of the summary (`--- churn ... ---`) and `result.json` `churn` report: drops,
rejoins attempted / succeeded / after-hold / aborted, continuity of the clean samples (`entity`,
`position`, `hp` counts, the tolerance used, the largest displacement seen), the hold-start line
(`clean pass x/y`, `damaged_before_hold n (restored r / not restored m)`, `unevaluable u
(no_peer_view a, peer_view_stale b, quiesce_timeout c)`, `quiesce_timeout q`, and how the judged
references were proven, `fresh_peer` / `peer_saw_removal`; in JSON `unevaluable`,
`unevaluable_reasons`, `reference_fresh_peer`, `reference_peer_saw_removal`), up to five damaged and
five unevaluable samples with record, reference and rejoin states, rejoin latencies (drop to join,
attempt to join, drop to first keyframe), and the server's counts before the first bot joined and
after the last left.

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

**Received ratio in churn mode.** An abruptly dropped session stays a snapshot viewer on the server
until the dead-link check fires, so the server counts snapshots to a session nobody reads, and a
long-offline cell read as frame loss with none on any live session. In churn mode the harness
counts its own live game-server sessions (up at `JoinTokenResp` OK, down at a drop or at teardown)
and, while the measurement window is open, reads `/status` every 500 ms. Per sample,
`excess = max(0, players_online - start players_online - live)` (`players_online` counts
authenticated connections only, so a held session is not in it). For each interval between two
**consecutive successful** samples it adds `min(excess at start, excess at end) x world ticks`,
where the world ticks are counted off the server's own `current_tick` and
`sim_critical_hz / sim_world_hz` in the same two `/status` documents (the world-group runs, one
snapshot broadcast each, whose base tick falls in the interval). An interval with a failed sample
on either side adds nothing. The sum is
`client.dropped_sessions.snapshots_to_dropped_sessions_lower_bound`.

It is a **lower bound**: a session counted at both ends of an interval was a viewer throughout
unless one left and another arrived in between, a change faster than the 500 ms sampling; taking
the smaller endpoint otherwise only under-counts, and counting the server's actual ticks rather
than the configured rate times wall clock cannot over-count a server that falls behind. A coarse or
failing sampler can therefore only under-subtract, and the adjusted ratio cannot exceed the live
sessions' own ratio for that reason. A join in flight (counted by the server before the bot reads
its `JoinTokenResp`) is excess for a few milliseconds and almost never spans two samples.

**Coverage gate.** The adjustment is applied only when at most 10% of the samples failed and the
covered intervals span at least 90% of the sampled window. Otherwise `client.snapshots_received_ratio`
stays the raw ratio and the report says `dropped_session_adjustment: not applied (<reason>)`. When
applied, `client.snapshots_received_ratio` is `received / (sent - lower bound)` (bound clamped to
`[0, sent)`) and keeps its 0.95 threshold. `client.snapshots_received_ratio_raw` is always
`received / sent`, the old definition, and is printed next to it with the bound, the sample count
and the adjustment line; `client.dropped_sessions` also carries `applied`, `not_applied_reason`,
`world_ticks_covered`, `covered_sec` and `sampled_window_sec`. Without churn nothing changes: the
ratio is the raw ratio and `dropped_sessions` is absent.

`churn.pass` is false when any drop was not rejoined, a cycle was cut off by the end of the run, a
bot had no baseline, **any rejoin was unevaluable**, there was **no clean continuity sample**, any
clean continuity field failed, any damaged sample was not restored, any other cycle failed,
`/status` was not read, the counts did not return to baseline, or `/metrics` was not scraped.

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

## Tests

```bash
go test ./...            # CI adds -race
```

Percentiles, Prometheus parsing, histogram-quantile estimation, counter
differencing, verdict logic, sweep-flag parsing and frame decoding are all
covered. The network path is exercised by running it — there is no mock server.
