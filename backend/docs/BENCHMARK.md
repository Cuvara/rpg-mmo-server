# Benchmark — measured game-server capacity

> **Which number should you plan on? Bandwidth.** Measured across six repeats of
> a fixed level on this host:
>
> | statistic | spread across 6 runs | under a deploy sharing the host |
> |---|--:|--:|
> | **KB/s per client** | **0.3%** | barely moved |
> | tick p99 | 5.1% | **3.3×** |
> | tick mean | 5.9% | 1.7× |
>
> Bytes on the wire do not care how busy the machine is; tick timings do, by
> multiples. Bandwidth is also the *binding* constraint — it breaks ADR-7's
> mobile threshold at roughly a third of the tick ceiling. **Size a fleet on the
> bandwidth figure; treat every tick/CCU number here as a lower bound.**

> **⚠️ Part I below measures the pre-Protobuf server and is kept as the
> historical baseline. For current numbers see
> [Part II](#part-ii--protobuf-vs-json-2026-08-07): after the Protobuf migration
> downstream is **~55% smaller** — reproduced to within 0.4% across two sweeps on
> different builds ([§16](#16-reproduction-a-withdrawn-claim-and-a-run-that-lied-in-our-favour)) —
> and the tick ceiling roughly doubles. Treat the ceiling figures as approximate:
> §16 shows they are single threshold crossings of a noisy p99 and one of them
> was withdrawn on re-run. **The mobile bandwidth ceiling is still only ~93
> players, and that, not the tick ceiling, is what should size a fleet.**

> **⚠️ SUPERSEDED, 2026-09-24 — the two boxes above tell you to size a fleet on
> bandwidth at ~93 players. Do not.** Both were written during Part II, before id
> interning. ADR-7's `⛔ CURRENT STATE (2026-08-07, final)` block is the authority
> and says the opposite: downstream bandwidth is **solved**, its **ceiling is above
> 200 and no longer bracketed**, and **tick time is what binds now** — at a ceiling
> that is UNKNOWN and unknowable on this machine. This file's own ADR-7 threshold
> table already marks the bandwidth figure *"SUPERSEDED — now passes above 200"*;
> the summary boxes were never updated to match. Quote ADR-7's block, not them.
> See `CORE-BASELINE-V1.md` §2 and issue #205.

> **⚠️ The ~150-player figure in Part I is STALE.** It predates Protobuf, the
> entity-type enum and id interning — three changes that removed 81% of the wire
> and with it the constraint that produced 150. **The current tick ceiling is
> unknown**, and cannot be measured on this host: the load generator shares the
> machine with the server under test and uses more CPU than it. Bandwidth, by
> contrast, is solved — 45.9 KB/s per client at 200 players, inside ADR-7's
> threshold, measured to 0.3%. See [Part IV](#part-iv--entity-id-interning-2026-08-07)
> and ADR-7's CURRENT STATE block.
>
> **Update 2026-12-14 (load run I1):** a separate-host generator now exists and the
> first bracketed tick reading is in
> [`measurements/2026-12-10-load-i1.md`](measurements/2026-12-10-load-i1.md): base-tick
> p99 median 0.99 / 2.42 / 7.36 / 9.37 / 18.38 / 24.05 ms at 25 / 50 / 100 / 125 / 150
> / 200 players, three runs per level (`i1-20261210-p025` … `p200`, `r1..r3`), on **one**
> 1-vCPU / 256 MiB container; at 200 it is CPU-quota-bound. That is a bracket for that
> container shape, **not a per-server player ceiling** (ADR-7), and it does not
> re-validate any figure on this page. The 45.9 KB/s at 200 players in the box above is
> superseded on the engaged mix (300 enemies per AOI, sealed): I1 reads 91.3 KB/s per
> client at 200 and 29.0 KB/s at 25 (`i1-20261210-p200`, `p025`).

> **Headline (Part I, pre-Protobuf): one game server holds ~150 concurrent players in the worst-case
> dense-crowd shape before the 15Hz tick budget breaks. The bottleneck is
> per-client snapshot construction and JSON serialization, not the brute-force
> AOI scan.** At 160 players tick p99 crosses 66.67ms; at 150 it sits at 49.8ms.
>
> ⚠️ **These numbers were measured on a WSL2 developer workstation that was
> simultaneously running the load generator, Docker Desktop, Kubernetes, Agones
> and an AI agent. They are a LOWER BOUND, not a production capacity figure.**
> See [Confounds](#confounds-read-this-before-quoting-any-number).

Measured 2026-08-07 against `develop` @ `a19bfed`, game server image
`rpg-mmo/gameserver-dotnet:a19bfed`. Replaces the unbenchmarked estimates called
out in [ADR-7](ARCHITECTURE-DECISIONS.md#adr-7--ccu-and-cost-figures-are-unbenchmarked-estimates).

Raw results: [`backend/loadtest/results/`](../loadtest/results/) (one JSON per
level, schema `rpg-mmo.loadtest/v1`). Tool: [`backend/loadtest`](../loadtest/).

---

## 1. The number

| Question | Answer |
|---|---|
| Players per game server before tick p99 > 66.67ms | **150** (160 breaches) |
| What breaks first | `gameserver_tick_duration_seconds` p99 |
| Why | Per-client snapshot build + `JsonSerializer` inside the tick loop |
| AOI scan share of tick cost | ~20% |
| Snapshot build + JSON share | ~80% |
| Downstream bandwidth at 150 players | **184 KB/s per client** (~1.5 Mbps) |
| Bandwidth ceiling (ADR-7's own < 50 KB/s target) | **~41 players** |

The bandwidth figure fails ADR-7's own acceptance threshold (< 50 KB/s per
client) at **~41 players**, long before the tick budget does. On the stated
mobile-network assumption, bandwidth — not tick time — is the real ceiling.

---

## 2. Methodology

### What was driven

`backend/loadtest` runs N virtual players concurrently. Each one walks the real
wire protocol using the same `shared/messages` codec the Unity client will use:
join → `MsgInput` at 15Hz → consume and delta-merge `MsgSnapshot`.

- **Auth: pre-signed JWTs** (`-auth=presigned`, the default). Tokens are minted
  locally with the shared HS256 secret, exactly as Nakama's `gateway_token` RPC
  would. This is deliberate: driving real Nakama logins would fold Nakama's HTTP
  stack, its Postgres round-trips and account creation into a number that is
  supposed to describe the game server's tick loop. A 200-player ramp would have
  measured Nakama's login throughput. Use `-auth=nakama` when login throughput is
  the question.
- **Join: direct** (`-join=direct`). The join token is minted locally with the
  same `sid`-bound HS256 scheme the gateway uses, and the client dials the game
  server directly. Per [ADR-3](ARCHITECTURE-DECISIONS.md#adr-3--gateway-is-a-redirector-not-a-router)
  the gateway is a redirector that is deliberately *not* in the gameplay data
  path, so a game-server capacity number should not include it. This was also
  **forced** by two deployment ceilings — see [§6](#6-ceilings-that-are-config-not-capacity).
- **Movement: two modes**, which are the experiment control, not cosmetics:
  - `cluster` — every player moves every tick, and all spawn at the origin so
    every entity is inside every other entity's 50-unit AOI. Worst-case density.
  - `still` — zero-vector input. `LastInputTick` still advances (so `ack_tick`
    still works), but no position changes, so delta snapshots come out empty.

### Why those two modes isolate the bottleneck

The tick loop (`GameServer/Server/TickLoop.cs`) does three O(n) things per
connected client, making the whole tick O(n²) three times over:

1. **AOI scan** — `AoiLogic.GetNearbyEntities` compares squared distance against
   every entity in the world. Runs regardless of whether anything moved.
2. **Delta diff** — `SnapshotDeltaState.EncodeDelta` walks the nearby list and
   hash-compares each entity against the last view sent. Also runs regardless.
3. **Snapshot build + JSON** — `ToMsg` allocations plus
   `JsonSerializer.SerializeToUtf8Bytes`, **inside the tick**
   (`WireProtocol.NewEnvelope`). Only pays for entities that actually changed.

`still` mode keeps terms 1 and 2 at full cost and collapses term 3. The
difference between the two modes at the same player count is therefore a direct
measurement of what serialization costs. No server-side change was needed.

### Measurement mechanics

- Client-observed **snapshot interval** = **monotonic** gap between consecutive
  `MsgSnapshot` arrivals, per player, pooled across players. Monotonic, not
  wall-clock: the generator takes both endpoints from Go's `time.Now()` and
  subtracts them with `Time.Sub`, which uses the monotonic reading Go embeds in
  every `time.Time`. On this host that distinction is worth 10-17% — see
  [the host clock](#the-host-clock-and-which-figures-it-touches).
- Client-observed **ack latency** = time from an `MsgInput` leaving the socket to
  the first snapshot whose `ack_tick` covers that input's tick. Each input
  contributes exactly one sample.
- **Server counters** are scraped from `/metrics` before and after the window and
  **differenced**. The tick histogram is differenced bucket-by-bucket, so the
  reported p99 describes the measured window only — reading the histogram once
  would average in every idle tick since process start and hide the peak.
- Clients start recording *before* the first scrape and stop *after* the last, so
  the server-side window sits strictly inside the client-side one. A
  `snapshots_received_ratio` below 1 is therefore real frame loss, not scrape
  skew. (In churn mode, `-churn-interval`, the ratio is taken per live session
  and the raw ratio is reported beside it as `snapshots_received_ratio_raw`; the
  raw one reads below 1 by design because the server keeps sending to a dropped
  session until it detects the dead link. See `measurements/2026-12-14-churn-546.md`.)
- Percentiles over client samples are **exact** (sorted raw samples, nearest
  rank), not histogram estimates.

### Run protocol

- 35-second measurement window per level, after an 8-second warmup discarded so
  join keyframe storms are not counted as steady state.
- Ramp 100 players/sec.
- **The game server container is restarted before every level and the run waits
  until `gameserver_entities` reads 0.** This is not hygiene theatre — see the
  entity leak in [§7](#7-bugs-found-while-benchmarking). Early sweeps that
  skipped this were contaminated: a level nominally at 100 players was scanning
  350 entities, and its numbers were discarded.
- Break-point levels were repeated; 140/150/160 reproduced within ±0.3ms of tick
  p99 across runs.

---

## 3. Results — `cluster` (worst-case density)

All players mutually in AOI, all moving every tick. Tick budget 66.67ms @ 15Hz.

| Players | tick p50 | **tick p99** | tick mean | ticks over budget | ticks/s | snap p50 | snap p99 | ack p99 | KB/s/client | MB/s total | peak RSS | verdict |
|--------:|---------:|-------------:|----------:|------------------:|--------:|---------:|---------:|--------:|------------:|-----------:|---------:|:--------|
| 50 | 4.18ms | 19.11ms | 4.62ms | 0% | 14.57 | 68.3ms | 76.4ms | 73.5ms | 61 | 3.0 | 31 MiB | ok |
| 100 | 17.56ms | 28.62ms | 14.50ms | 0% | 14.66 | 68.1ms | 79.7ms | 81.9ms | 122 | 11.9 | 50 MiB | ok |
| 120 | 18.29ms | 47.38ms | 20.20ms | 0% | 14.69 | 67.8ms | 82.3ms | 87.4ms | 146 | 17.1 | 48 MiB | ok |
| 140 | 26.59ms | 49.53ms | 25.99ms | 0% | 14.77 | 67.7ms | 80.5ms | 90.9ms | 172 | 23.5 | 54 MiB | ok |
| **150** | 35.58ms | **49.77ms** | 29.15ms | 0.19% | 14.83 | 67.4ms | 80.6ms | 93.7ms | 184 | 27.0 | 43 MiB | **ok — highest passing** |
| **160** | 37.78ms | **67.61ms** | 35.00ms | 2.92% | 14.68 | 67.7ms | 83.0ms | 105.1ms | 195 | 30.4 | 58 MiB | **DEGRADED** |
| 200 | 50.96ms | 78.67ms | 51.59ms | 51.95% | 14.63 | 68.1ms | 87.1ms | 118.5ms | 242 | 47.3 | 82 MiB | DEGRADED |

"ticks over budget" is exact, not interpolated: it is the fraction of ticks above
the 50ms histogram edge (the largest edge at or below the budget).

## 4. Results — `still` (control: AOI scan + delta diff, no serialization)

| Players | tick p50 | tick p99 | tick mean | ticks over budget | KB/s/client | peak RSS | verdict |
|--------:|---------:|---------:|----------:|------------------:|------------:|---------:|:--------|
| 50 | 0.51ms | 4.50ms | 0.79ms | 0% | 2.7 | 25 MiB | ok |
| 100 | 3.18ms | 14.01ms | 3.42ms | 0% | 4.5 | 30 MiB | ok |
| 150 | 7.16ms | 23.85ms | 6.90ms | 0% | 6.2 | 43 MiB | ok |
| 200 | 8.67ms | 24.62ms | 9.80ms | 0% | 8.0 | 58 MiB | ok |
| 250 | 17.27ms | 45.65ms | 14.62ms | 0.39% | 9.9 | 78 MiB | ok |

---

## 5. Where it breaks, and why

### The bottleneck is serialization, not the AOI scan

Comparing mean tick time at equal player counts, `cluster` ÷ `still`:

| Players | still mean | cluster mean | ratio |
|--------:|-----------:|-------------:|------:|
| 50 | 0.79ms | 4.62ms | **5.8×** |
| 100 | 3.42ms | 14.50ms | **4.2×** |
| 200 | 9.80ms | 51.59ms | **5.3×** |

Both modes pay the identical brute-force AOI scan and delta diff. The extra
4–6× in `cluster` is snapshot construction and JSON serialization alone.
**The AOI scan accounts for roughly 20% of tick cost; building and serializing
the payload accounts for roughly 80%.**

This contradicts the expectation recorded in ADR-7, which named brute-force AOI
as "the most likely first failure". It is a real cost and it is genuinely
O(n²) — but it is the smaller of the two O(n²) terms by a factor of five.

### Second, independent confirmation — from a single run

Within `still` mode at 200 players, p50 is 8.67ms but p99 is 24.62ms. Nothing is
moving, so delta ticks do almost no serialization — but every 30th snapshot is a
**keyframe** carrying the complete AOI set, which does. The p50/p99 gap inside
one run is the same serialization cost measured without any cross-run comparison.

It also exposes a **keyframe stampede**: every client's `_sinceKeyframe` counter
starts when it joins, so a cohort that joins together keyframes together. One
tick in 30 does the full-serialization work for *every* client at once. That is
why p99 is ~3× p50 while the mean stays low, and it is a production concern
independent of load — staggering the initial counter per connection would
flatten it.

### Bandwidth is the ceiling that bites first

Downstream per client grows linearly with in-AOI entity count, and total grows
quadratically:

- 50 players → 61 KB/s per client
- 150 players → 184 KB/s per client (~1.5 Mbps), 27 MB/s off one server
- 200 players → 242 KB/s per client (~1.9 Mbps), 47 MB/s off one server

ADR-7's own acceptance threshold is **< 50 KB/s per client** on the mobile-network
assumption. Interpolating the measured curve, that is breached at **~41 players**
— less than half the tick-budget ceiling. Any capacity plan should treat 65, not
150, as the mobile-viable dense-crowd number until the encoding changes.

This is the JSON encoding, exactly as the extension-seam table predicts. An
`EntitySnapshot` on the wire is ~95 bytes of JSON (`{"id":"lt-…","type":"player",
"x":…,"y":…,"hp":100,"max_hp":100}`) for what is 6 fields, ~30 bytes packed.
(Measured before `speed` was added as field 9 in 2026-08; the entity is 7 fields now,
+5 bytes in Protobuf. The figures below are left as captured rather than rescaled —
a benchmark is a record of a run, not a live estimate.)
Protobuf/FlatBuffers is the fix and it attacks the tick-time bottleneck and the
bandwidth bottleneck at once.

### What did NOT break

- **RAM is bounded and small.** 25–82 MiB resident across every level, growing
  roughly linearly with players and flat within a run. No unbounded growth. The
  contested "30–45MB vs 50MB" claim resolves to: **~30 MiB idle, ~50 MiB at 100
  players, ~82 MiB at 200**, comfortably inside the 128Mi Agones pod limit.
- **No connection failures** at any level up to 200 (`fail=0` throughout).
- **No frame loss** — `snapshots_received_ratio` stayed at 1.00, so the bounded
  64-deep per-connection send channel (`DropOldest`) never discarded anything.
- **Client-observed snapshot cadence stayed healthy even while the tick budget
  broke.** At 200 players snapshot p99 was 87ms against a 133ms threshold. This
  is worth understanding: the tick loop serializes on-tick but *writes* off-tick,
  and it does not skip ticks — it runs them late. Clients therefore see a nearly
  regular cadence while the simulation itself drifts. **A client-side cadence
  check cannot detect this failure; only `gameserver_tick_duration_seconds` can.**

### The 15Hz that is really ~14.7Hz

At every level including a single idle player, achieved tick rate is 14.6–14.8/s,
never 15.0, and client snapshot interval p50 is ~68ms rather than 66.67ms. That is
a ~2% drift present at zero load, so it is timer granularity in the tick loop's
sleep, not a load effect. Harmless now, but it means the effective budget is
~68ms and any future "we tick at exactly 15Hz" assumption is wrong.

> **This is not the host-clock bug (#153), and the arithmetic is how you tell.**
> Both figures are measured against `Stopwatch`/Go-monotonic, so the 10-17% fast
> `CLOCK_REALTIME` never enters them; had it, 15Hz would have read as **~12.9**,
> not 14.7. A reading near 54Hz on a 60Hz loop, or near 12.9 on a 15Hz one, is
> the *instrument* — see
> [the host clock](#the-host-clock-and-which-figures-it-touches). A reading of
> 14.7 on a 15Hz loop is the *server*.

---

## 6. Ceilings that are config, not capacity

Two limits stop a load test long before the tick budget does. Neither is a
performance property and both are one env var away from moving.

| Ceiling | Value | Where | Effect |
|---|---|---|---|
| Gateway connections per source IP | **10 per minute** (burst 10) | `GATEWAY_CONN_RATE_PER_MIN`, `shared/config/config.go` | Player 11 from one IP is rate-limited. Makes the gateway path untestable at scale from a single host. |
| Game server capacity | **100** | `GAMESERVER_CAPACITY`, `GameServer.cs:372` | Player 101 is rejected with "Server is full" — cleanly, at join, with no degradation. |

The capacity default of 100 is **conservative but well-placed**: measurement puts
the tick-budget ceiling at 150, so the shipped default leaves 33% headroom.
Raising it to match the measured ceiling would remove that headroom on a box
quieter than the one measured here — leave it at 100 unless a production-hardware
benchmark says otherwise.

The benchmark used a dedicated unregistered game server with
`GAMESERVER_CAPACITY=2000` on separate ports, so the shared dev stack was never
disturbed.

---

## 7. Bugs found while benchmarking

1. **Entities leak on disconnect.** After every client disconnects,
   `gameserver_players_online` correctly returns to 0 but `gameserver_entities`
   stays at the peak value indefinitely (observed: 400 entities with 0 players,
   persisting for minutes — well past the 30s reconnect hold). Consequences:
   - The AOI scan keeps paying for ghost entities forever, so a long-lived server
     degrades with *cumulative* joins rather than *concurrent* players.
   - Any capacity measurement is silently contaminated. This is why every level
     here restarts the container first.

   This is the single most important follow-up: it converts a bounded O(n²) cost
   into an unbounded one on a server that is never restarted.

2. **Keyframe stampede.** Per-connection keyframe counters are not staggered, so a
   cohort that joins together triggers full-state serialization for every client
   on the same tick, every 30 snapshots. Visible as `still` p99 being ~3× p50.

Both are in `gameserver-dotnet`, which was out of scope for this change — they are
reported, not fixed.

---

## 8. Confounds — read this before quoting any number

> ### Audited 2026-09-10: the marching-crowd trap, and why no figure here fell into it
>
> `loadtest`'s **default** movement mode, `cluster`, drives every player +X for ever
> at 5 u/s against a 50-unit AOI radius. Its comment claims this is "the worst-case
> dense-crowd shape" — true of the players, who march together and stay mutually
> in-AOI, and **false of any population that does not march with them**. Against a
> stationary population (server-spawned enemies, `LOADTEST_ENTITIES`, a stock
> spawner) the players walk out of AOI and the run measures a nearly empty view
> while reporting the population it started with. Measured elsewhere at 1 player /
> 300 stationary entities: snapshot bytes/s fell 113 -> 0.6 kB/s by t=24s, inside
> the default 60 s window.
>
> **`spread` marches too** — its headings are all inside the +X/+Y quadrant — so
> only **`still`** holds position. The trap is not specific to `cluster`.
>
> **Every published figure in this document was checked against the raw result
> JSON, and none is affected.** The check is `entities` vs `players_online` at the
> end of each level: a stationary population shows up as entities exceeding the
> players. Every published run reads **entities == players == online** — the
> sweeps behind Parts I, II, III, IV and IX, and the six `tick-variance` runs. Two
> independent things kept it that way: the capacity runs set
> `GAMESERVER_ENEMIES=false`, and [§2](#2-methodology)'s run protocol restarts the
> container and waits for `gameserver_entities` to read **0** before every level.
>
> **What the audit did find is a live trap in the recipe, not in the results** —
> see the warning in [§10](#10-reproducing). Three contaminated runs do exist in
> the results tree (`results/2026-09-07-develop-c05f715/run-{10,50,100}-cluster.json`,
> 14/16/16 entities against 10 players online); they are the discarded
> through-the-gateway attempts of [§26](#26-the-first-pass-measured-the-wrong-wire-and-the-tool-now-says-which)
> and no figure here comes from them.
>
> **Direction, if a figure ever is affected:** a contaminated run measures a
> *shrinking* AOI, so per-client bandwidth and per-tick gather cost read **too
> low**, and the error grows through the window. A ratio between two arms measured
> the same way is largely preserved while both absolute numbers are wrong.

**The machine:**

| | |
|---|---|
| CPU | 12th Gen Intel Core i5-12400F, 12 logical cores |
| RAM | 15 GiB available to WSL2 |
| OS | WSL2, kernel 6.6.87.2-microsoft-standard-WSL2 |
| Runtime | Docker Desktop 29.1.3 |
| Network | loopback only — **no real network latency, loss or MTU** |

**This is a developer workstation, not a VPS.** Everything below inflates or
deflates the numbers in ways that are not quantified away:

1. **The load generator ran on the same box as the server under test, and cost
   more CPU than it.** Measured at 150 players: generator **123%** of one core,
   game server **108%**. Host load average during runs was **7.3 on 12 cores**,
   against a 3.5 baseline before any load. A generator on separate hardware would
   plausibly move the break point up.
2. **Docker Desktop, a Kubernetes control plane, Agones controllers and an AI
   coding agent were all running throughout.** They are the 3.5 baseline load.
3. **Loopback networking.** No RTT, no packet loss, no MTU fragmentation, and the
   242 KB/s per client at 200 players never touched a NIC. Real clients on mobile
   networks will behave worse in ways this run cannot show — especially given the
   bandwidth finding.
4. **Windows/WSL timer granularity** is the likely cause of the 14.7Hz drift; a
   Linux VPS may not show it.
5. **Postgres writes were live** (`GAME_DB_URL` set, async saver every 30s), so
   the 30-second save sweep is included — but a 35s window may catch one sweep or
   two, adding variance.
6. **Single map, single server, no Agones allocation, no gateway in the path.**
   Nothing here measures allocation latency, map transfer, or gateway login
   throughput; those are ADR-7 items 4 and 5 and remain unmeasured.
7. **`CLOCK_REALTIME` on this host runs 10-17% fast** against `CLOCK_MONOTONIC`,
   by an amount that drifts between sessions. Nothing in this document is
   computed from it — every figure here is monotonic-derived, audited
   figure-by-figure below — but any *new* measurement taken with `date`, a shell
   `$SECONDS`, or a Prometheus `rate()` over server-assigned scrape timestamps
   will be wrong by that much. See
   [the host clock](#the-host-clock-and-which-figures-it-touches). Refs #153.
8. **A measurement taken through the k3d serverlb measures the proxy.** Every
   gameplay packet to an Agones pod on k3d crosses an nginx TCP proxy that does
   not exist on a real node, and it triples snapshot jitter. Nothing in this
   document was measured that way — Part I and Part II both ran against a
   directly-dialled server — but the local Agones rig is the obvious place to
   sweep capacity next. See
   [the k3d serverlb](#the-k3d-serverlb-is-in-the-gameplay-data-path). Refs #143.

**How to read the result:** treat 150 as a *floor* for a quiet dedicated VPS core
and a *ceiling* for anything noisier. The bottleneck identification
(serialization ≫ AOI, 5:1) is far more robust than the absolute number, because
it is a ratio measured within the same run conditions and reproduced two
independent ways.

### The host clock, and which figures it touches

**Rule: never derive a rate from a wall clock on this box.** Not `date`, not
`$SECONDS`, not `time.time()`, not `DateTime.UtcNow`, not a Prometheus `rate()`
that leans on server-assigned scrape timestamps.

On this WSL2 host `CLOCK_REALTIME` runs *fast* relative to `CLOCK_MONOTONIC`, and
**the amount is not stable** — measured at **+11.1%**, **+16.7%** and **+16.65%**
in three sessions on different days. It cannot be corrected with a constant, only
avoided. `timedatectl` has reported `System clock synchronized:` both `no` and
`yes` at different moments; clocksource is `tsc` under Hyper-V. **k3d pods share
this kernel**, so a measurement taken inside a pod carries the identical artifact.

Reproduce it in twenty seconds:

```bash
python3 -c "
import time
m0=time.monotonic(); r0=time.time()
time.sleep(20)
print('monotonic', time.monotonic()-m0, 'realtime', time.time()-r0)"
# monotonic 20.00009545798821 realtime 23.331291913986206   -> +16.65%
```

**This has already cost real work.** Issue #147 reported the game server ticking
at **54 Hz** against an advertised 60, was filed, propagated into an ADR in an
open PR, and was cited as the likely root cause of a client prediction defect.
All of it was the instrument: `TickLoop` paces on `Stopwatch`
(`CLOCK_MONOTONIC`), and the observer timed it with `date` (`CLOCK_REALTIME`).
The same idle process, measured against both clocks at once, read 59.99 Hz and
54.57 Hz simultaneously. #147 is closed as not-a-defect. Refs #153.

#### Audit: every figure in this document, against its clock

Traced to source, not assumed. **No figure in this document is known to be
affected, and exactly one class could not be traced — it is named and marked in
the table rather than quietly passed.** The load generator is Go, where
`time.Now()` embeds a monotonic reading and `Time.Sub`/`time.Since` use it in
preference to the wall clock; the server is C#, where the tick histogram and the
loop pacing both come from `Stopwatch.GetTimestamp()`. Neither ever reads
`CLOCK_REALTIME` for an interval.

**The audit covers every Part, not only the loadtest sweeps.** Parts III, IV and
VI report the same statistics as Part I from the same harness, so the first six
rows below carry them. Parts covering in-process measurements (§23, Part V) do
not go through the loadtest at all and are audited separately in the last three
rows.

| Figure | Interval comes from | Affected? |
|---|---|---|
| tick p50 / p99 / mean, % ticks over budget | C# `Stopwatch.GetTimestamp()` / `Stopwatch.Frequency` (`GameMetrics.RecordTickDuration`, `TickLoop`) | **No** |
| achieved `ticks/s` | scrape-to-scrape `afterGS.At.Sub(beforeGS.At)`, both `At` set from Go `time.Now()` at scrape time, never round-tripped through a string | **No** |
| snapshot interval p50 / p99 | Go `now.Sub(lastSnap)`, both endpoints from `time.Now()` | **No** |
| ack latency p99 | Go `now.Sub(pi.sent)`, same | **No** |
| join latency | Go `time.Since(start)` | **No** |
| KB/s per client, MB/s total | byte counters ÷ `time.Since(windowStart).Seconds()` | **No** |
| peak RSS (MiB) | a byte count — no interval in it at all | **No** |
| `host.load_avg_1` / `_5` / `_15` ([§16](#16-reproduction-a-withdrawn-claim-and-a-run-that-lied-in-our-favour)) | read verbatim from `/proc/loadavg` (`loadtest/load/host.go:60`) — a kernel-computed figure, no interval taken in the harness | **No** |
| allocation B/tick ([§23](#23-snapshot-allocation-what-pooling-and-buffer-reuse-actually-removed)) | `GC.GetAllocatedBytesForCurrentThread` — a byte count over a fixed 60-tick loop, no clock read at all. §23 states outright that **no wall-clock claim is made** | **No** |
| brute-vs-indexed µs, Part V ([Part V](#part-v--the-spatial-index-that-lost-2026-08-14)) | ⚠️ **Not traceable.** The paired in-process A/B harness was never committed — `2e3e5db` carries `SpatialGrid`, `EcsWorld` and `AoiIndexDifferentialTests` and no benchmark file — so the clock behind the µs columns cannot be read back from the repo | ⚠️ **Ratios: no.** The 1.42–2.92× / 0.32–0.45× / 0.81–0.89× ratios are taken within one run, so a shared skew cancels and the *conclusion* of Part V stands. **Absolute µs: unverified** — see below |
| Protobuf-vs-JSON savings %, the 5:1 `still`-vs-`cluster` ratio, run-to-run spread % | ratios of the rows above, taken within one run | **No** — and a ratio would cancel a shared skew even if there were one |

**The one unverified figure, kept rather than deleted.** Part V's absolute
microsecond columns (77–136 µs brute, 38–84 µs indexed, and the rest) are the
only figures in this document whose clock cannot be traced to source, because the
harness that produced them was not kept. They are **not** withdrawn and **not**
removed: deleting them would destroy the record of a measurement that was
actually taken, and the skew band on this host is 10-17%, far narrower than the
2.8× effect Part V reports. Read them as **order-of-magnitude only** — they are
there to show that the distance tests cost microseconds against a 66 ms budget, a
claim three orders of magnitude clear of any clock artefact. What would replace
them: re-run the A/B with a committed harness that states its clock, the way
[§23](#23-snapshot-allocation-what-pooling-and-buffer-reuse-actually-removed)'s
`SnapshotAllocationTests.cs` does. Until then, quote Part V's **ratios**, never
its microseconds. Refs #153.

**Scope of the audit: the gateway was swept too, and no figure here depends on
it.** Nothing in this document is measured through the gateway — confound 6
records that Part I and Part II both ran with no gateway in the path — but it was
checked rather than assumed. The gateway derives **no rates at all**: every
`rate` in it is a rate *limiter* (a configured policy), and `shared/ratelimit`
refills from `now.Sub(b.last)` with both endpoints from `time.Now()`, so it is
monotonic and correct. Session `CreatedAt`/`LastActivity` are wall-clock
*stamps*, not intervals, and expiry is enforced by Redis' own TTL rather than by
arithmetic in Go.

The sweep did turn up one true wall-clock interval, which is a robustness matter
rather than a measurement one and is recorded here only so the audit is closed
rather than left open: `gateway/server/connection.go` compares
`time.Since(time.UnixMilli(last)) > pongTimeout`. `time.UnixMilli` returns a
`time.Time` with **no** monotonic reading — verified, not assumed: a
monotonic-bearing `time.Time` renders a trailing `m=+…` and the rebuilt one does
not — so `time.Since` falls back to wall-clock subtraction there. See
[the gateway heartbeat](#the-gateway-heartbeat-is-the-one-true-wall-clock-interval).

Two corollaries worth stating, because both are easy to get backwards:

- **The 14.7Hz drift ([§5](#the-15hz-that-is-really-147hz)) is real and is *not*
  this bug.** A 16.7% fast wall clock would have made 15Hz read as **~12.9**, not
  14.7. The 2% shortfall is measured against `Stopwatch` and stands; confound 4
  (Windows/WSL timer granularity) remains the live explanation.
- **The re-check #153 asked for is done and it changed no number.** The issue was
  right that the hazard is severe and right to demand the audit; the audit's
  answer happens to be that every harness still in the repo was already
  clock-correct. That is a property of the harnesses, not a reason to relax the
  rule — the rule protects the *next* measurement, which may well be taken by
  hand at a shell prompt. The audit did downgrade one figure class it could not
  trace (Part V's absolute microseconds, above) from *verified* to
  *order-of-magnitude only*, without changing its value or the conclusion it
  supports.


#### To check the tick rate, read `achieved_tick_hz`

The server publishes its **measured** rate, so an observer never has to supply a
clock:

| Surface | Field |
|---|---|
| `/status` JSON | **`achieved_tick_hz`** |
| `/metrics` | **`gameserver_achieved_tick_hz`** (gauge, labelled `map_id`) |

Both come from an `AchievedRateMeter` fed once per base tick from
`Stopwatch.GetTimestamp()` — the *same* timestamps that pace the loop, so the
measurement and the schedule it measures cannot disagree about what a second is.
It is a **2 second sliding window**, and there is deliberately no `DateTime`
overload.

Read it against the **configured** rate on the same endpoint: `sim_critical_hz`
(with `tick_rate` the same number, and `sim_world_hz` / `sim_background_hz` for
the other groups). A healthy server has `achieved_tick_hz ≈ sim_critical_hz`.
Configured and measured are now distinct fields, which is the whole point.

> **`achieved_tick_hz == 0` means "not measured yet"** — no window has completed,
> i.e. the process is younger than ~2s. It does **not** mean the loop has
> stopped; `current_tick` distinguishes those. This is the one way to misread the
> field.

**Do not compute the rate yourself from `current_tick / uptime_seconds`.** This
is the arithmetic that produced #147, and it is wrong in one of two ways
depending on which build you are on:

- **Before the #144 fix**, `uptime_seconds` came from `DateTime.UtcNow` —
  `CLOCK_REALTIME` — so on this host the quotient returned **~51 Hz on a healthy
  60 Hz loop** and **~12.9 Hz on a healthy 15 Hz loop**. Reproduced live at
  **54.10 Hz** (`38250 / 707`) on a loop genuinely running 60. That is #147 from
  inside the server's own endpoint, with no `date` involved.
- **After it**, `uptime_seconds` is `Stopwatch`-derived, so the quotient is no
  longer clock-skewed — but it is a **since-boot average**, which hides a loop
  that degraded recently. Merely worse, rather than wrong.

Either way `achieved_tick_hz` is the answer. Note the behaviour change in the
second case: `uptime_seconds` is now elapsed *process* time, so it no longer
follows a clock step (NTP correction, suspend/resume) and can legitimately
disagree with `date`-derived arithmetic on a drifting host. That disagreement is
the intended outcome.

Full treatment, including the two-clock account of the old arithmetic:
[`gameserver-dotnet/docs/METRICS.md`](../gameserver-dotnet/docs/METRICS.md#do-not-compute-a-rate--read-achieved_tick_hz).

**Scope:** the gauge measures the **base timeline only**. World and background are
exact integer divisors of the base rate, so publishing three measured rates would
be one measurement plus two pieces of arithmetic — three things that can drift
instead of one. For per-group measured rates use
`rate(gameserver_sim_group_runs_total[...])`.

#### The gateway heartbeat is the one true wall-clock interval

Found by the sweep above; **not** a figure in this document, and it changes no
number here. Recorded because the audit named the gateway as unchecked and this
is what checking it produced.

`gateway/server/connection.go` enforces the heartbeat as:

```go
if time.Since(time.UnixMilli(last)) > pongTimeout {   // wall clock, not monotonic
```

`pingInterval` is 10s and `pongTimeout` 30s, so the code documents a margin of
one full `pingInterval`: `MaxHandlerBlockingWait = pongTimeout - pingInterval` =
**20s**. The gateway refuses to start with `--allocation-wait-timeout` above that
value, precisely because the allocation wait blocks the read loop that records
`MsgPong`.

**The two sides of that margin run on different clocks.** The allocation wait is
a Go timer/context deadline, which is monotonic; the pong timeout is wall-clock.
On this host, where `CLOCK_REALTIME` runs ~16.65% fast, a nominal 30s pong budget
elapses in about **25.7s** of real time, so the enforced margin is nearer **17.1s**
than the 20s the constant asserts. The default 15s allocation wait still fits, so
nothing is broken today — but the guard compares a monotonic duration against a
wall-clock-enforced constant, and the safety margin it computes is not the one in
force.

This is not specific to this box. A wall clock can also be *stepped* by NTP, in
either direction, on any host; that is the standard reason timeouts are taken
from a monotonic source. The fix is to store the pong time as a
`Stopwatch`-equivalent monotonic stamp — in Go, keep the `time.Time` from
`time.Now()` (or `time.Since` a stored one) rather than round-tripping it through
`UnixMilli`, which is exactly what strips the monotonic reading.

**Left unfixed deliberately:** it is gateway runtime behaviour, not a document
figure, and changing a heartbeat timeout wants its own change and tests.

#### Rate skew and clock steps are different faults — check the sign

This host has two distinct clock problems, and matching a discrepancy on
*magnitude alone* attributes one to the other. Before blaming either, check which
direction the error runs:

| | Rate skew | Clock step |
|---|---|---|
| What it is | `CLOCK_REALTIME` advances ~10-17% too fast, continuously | The clock jumps, e.g. on an NTP resync (`timedatectl` here has flapped between `synchronized: no` and `yes`) |
| Effect on a measured **duration** | inflated — a real 20s reads as ~23.3s | one-off offset, either direction |
| Effect on a measured **rate** | **understated** — a real 60 Hz reads as ~51 Hz | one-off, either direction |
| Effect on a **countdown/TTL** | decays faster, so remaining time reads **lower** | remaining time can read **higher** (backward step) or lower |
| Does "never derive a rate from a wall clock" fix it? | Yes | **No** — a step corrupts a single reading, not a rate |

**Worked example, because this caught a real wrong hypothesis.** A Redis TTL
assertion failed reading **16.87s against a 15s ceiling**, and +12.5% sits neatly
inside the 10-17% skew band — so it looked like this bug. It is not. The registry
sets a **relative** expiry (`KeyExpireAsync(key, ttl)` → `PEXPIRE`), so Redis
computes the deadline on its own clock and the remainder cannot exceed 15s by
construction. And decisively, **a fast clock makes a TTL decay faster, so it
reads lower, never higher.** The observation ran the wrong way for the mechanism
it was attributed to. A backward *step* between the `PEXPIRE` and the read is the
leading explanation — same unhealthy-clock family, different fault, and untouched
by the rule above. (Leading hypothesis, not established: the flap is not
reproducible on demand.)

The general lesson is cheap to apply: **magnitude matching is not diagnosis.**
Confirm the sign before attributing a discrepancy to a known clock fault — which
is the same discipline #147 failed, in a different costume.

If you add a measurement to this document, state the clock it came from.

### The k3d serverlb is in the gameplay data path

**Do not take capacity numbers through an Agones pod on k3d.** Use the compose
path, or dial a node directly. Same binary, same load, same box — only the
network path differs:

| 50 players, 20s, proto | snapshot interval p99 | tick p99 | recv | verdict |
|---|--:|--:|--:|---|
| Agones pod via k3d serverlb (`127.0.0.1:7069`) | **211.9 ms** | — | — | DEGRADED — over 2x the 133.3ms budget |
| compose server, direct (`127.0.0.1:9200`) | **72.7 ms** | 0.58 ms | 100% | healthy |

At 80 players the compose path still reports tick p99 **3.06ms** and **0% of
ticks over budget**, so the simulation is not the constraint in either row. The
proxy is.

**Cause.** On k3d the Agones dynamic port range (7000-7100) is published by the
`k3d-<cluster>-serverlb` container, an nginx TCP proxy, so every gameplay packet
to an Agones pod traverses it. On a real node the client dials the node directly
and the hop does not exist. This is the same mechanism that makes k3d usable for
us at all — Docker Desktop never publishes Kubernetes `hostPort`, k3d does
([ADR-16](ARCHITECTURE-DECISIONS.md) decision 1) — so it is a property of the
local rig, not a regression.

**Why it is worth a section.** It runs in the opposite direction from the
distortion people expect. ADR-7's confound depresses numbers through *CPU*
contention; this one depresses them through the *network path*, and it does so
by roughly 3x. Without it written down, the first person to sweep capacity on
k3d reports a ceiling about a third of the truth and attributes it to the game
server. That makes three local-measurement traps on this box, all of which make
a healthy system look broken: the co-located load generator (ADR-7, confound 1),
the host clock ([#153](#the-host-clock-and-which-figures-it-touches)), and this
one. Refs #143.

---

---

## 9. What to do about it

Ordered by measured impact:

1. **Fix the entity leak** (`gameserver-dotnet`). Unbounded O(n²) growth beats
   every optimisation below.
2. ~~**Replace JSON with Protobuf/FlatBuffers on the snapshot path.**~~ ✅ **Done**
   — see [Part II](#part-ii--protobuf-vs-json-2026-08-07). Delivered ~55% less
   downstream and a 150 → 300 tick ceiling, but *less* than this entry assumed:
   the saving is ~55% not ~70%, because entity ID strings cost the same in both
   encodings, and bandwidth remains the binding constraint at ~93 players.
3. ~~**Move serialization off the tick.**~~ ✅ **Done** — the tick thread now only
   stages a gather and a marker (`Connection.GatherSnapshotView`); encoding and
   protobuf serialization run on each connection's own write task
   (`Connection.WriteLoopAsync`, `TickLoop`'s broadcast phase). An earlier
   revision of this line still said "still outstanding"; the 2026-08 gameplay
   perf audit found the code had done it (issue #237 notes the stale line).
   `TickBreakdownBench` measures the tick with and without the write tasks live.
4. **Stagger keyframe counters per connection** to kill the stampede.
5. **Reduce what is sent, not how it is encoded** — AOI radius, distance-tiered
   update rates, interned entity IDs. Part II shows this is now the only lever
   left on the bandwidth ceiling: at 150 players Protobuf still costs 80.7 KB/s
   per client against a 50 KB/s target, and **61%** of a packed entity is string
   data that no encoding can compress away (measured: 17.0 bytes of `id` plus 8.0
   of `type`, against 41.2 bytes marginal cost per entity).
6. ~~**Spatial-grid AOI**~~ ❌ **Measured and rejected** — see
   [Part V](#part-v--the-spatial-index-that-lost-2026-08-14). It was built,
   verified correct against the brute-force scan, and is **2.8x slower** at
   realistic density. The AOI scan's cost is not the distance tests.
7. **⛔ BLOCKER — put the generator on a separate machine.** *(Done for one container
   shape on 2026-12-14, load run I1,
   [`measurements/2026-12-10-load-i1.md`](measurements/2026-12-10-load-i1.md); still
   open: other container shapes, a server host with no co-tenant stacks, an A/B of
   builds. The text below is the 2026-08 statement, kept as written.)* Not "before
   publishing a tier table": before *any* further capacity work. Bandwidth is now
   solved to the threshold and tick binds instead, and tick is the statistic a
   co-located generator distorts — measured 3.3x on p99 with a dose-response
   against host load. Optimising against it would be tuning to an instrument
   known to be measuring the wrong thing. See
   [Part IV](#part-iv--entity-id-interning-2026-08-07) and ADR-7's CURRENT STATE
   block.

---

## 10. Reproducing

```bash
cd backend/loadtest
go build -o loadtest ./cmd/loadtest

# Secrets: read them from deploy/.env, which is what the stack was started with.
export JWT_SECRET=$(grep '^JWT_SECRET=' ../deploy/.env | cut -d= -f2-)
export JOIN_TOKEN_SECRET=$(grep '^JOIN_TOKEN_SECRET=' ../deploy/.env | cut -d= -f2-)

# Single level against the stock dev stack, full gateway path. The stock map
# server spawns 6 enemies, so declare them or every level is INVALID as
# "not empty when the level started". Stay at or below 10 players here: the
# gateway admits 10 connections/min per source IP (GATEWAY_CONN_RATE_PER_MIN),
# and a 50-player level through it joins 10 and fails 40.
#
# ⚠️ PASS -movement still WHENEVER THE POPULATION IS STATIONARY — as it is here.
# The default mode (cluster) marches every player +X for ever, so against the 6
# stationary enemies the players leave them behind and the run measures an almost
# empty AOI long before the 60s window closes, while still reporting 6 entities.
# `-baseline-entities 6` declares them so the level counts as VALID, which means
# this is the one configuration in this document that turns a contaminated run
# into a passing one instead of an INVALID one. `spread` marches too; only `still`
# holds position. See the audit note in §8.
./loadtest -players 10 -duration 60s -baseline-entities 6 -movement still

# The capacity sweep as run here: dedicated server, direct join, no spawner.
# The recorded runs also passed -e JWT_SECRET to this container. The game server
# no longer reads it (ADR-33) and must not hold the client-auth secret, so the
# command leaves it out; the measurements above are unaffected.
docker run -d --name rpg-gs-bench --network rpg-mmo-meta_default \
  -p 9300:9000 -p 9301:9101 \
  -e JOIN_TOKEN_SECRET="$JOIN_TOKEN_SECRET" \
  -e GAMESERVER_ADDR=:9000 \
  -e GAMESERVER_MAP_ID=map_bench -e GAMESERVER_ID=gs-bench \
  -e GAMESERVER_CAPACITY=2000 -e METRICS_ADDR=:9101 \
  -e GAMESERVER_ENEMIES=false \
  rpg-mmo/gameserver-dotnet:dev

./loadtest \
  -join direct -gameserver-addr 127.0.0.1:9300 -server-id gs-bench \
  -join-token-secret "$JOIN_TOKEN_SECRET" \
  -gameserver-metrics http://localhost:9301/metrics -gateway-metrics "" \
  -sweep 50,100,150,200 -repeat 3 -duration 35s -warmup 8s -movement cluster \
  -json sweep.json
```

Three things in that recipe changed after the runs in this document and bit the
2026-09-07 re-run, so they are stated rather than left to be rediscovered:

- **`JOIN_TOKEN_SECRET` is mandatory.** The server refuses to start without a
  dedicated one (`JOIN_TOKEN_SECRET is required but not set -- refusing to
  start`); the old recipe let it fall back to `JWT_SECRET`, and the generator
  still does (`-join-token-secret` defaults to the JWT secret), so pass it on
  both sides or the join tokens will not verify.
- **`GAMESERVER_ENEMIES=false`** on the bench server, or `-baseline-entities 6`
  on the generator. The spawner is on by default and its 6 entities trip the
  not-empty-at-start validity check on every level.
- **`-encoding` defaults to `proto` now**, matching the client. The 2026-09-07
  first pass ran under the old `json` default and read 274 KB/s per client at
  200 — the JSON arm's number, not a regression against the 45.9 KB/s Protobuf
  figure. The summary header now names the arm, so the mistake is visible on
  the page rather than in the flag list.

Restart the container and wait for `gameserver_entities` to read 0 between
levels, or the leak in §7 will contaminate the results.

### Part II — the encoding comparison

```bash
cd backend/loadtest
JWT_SECRET=dev-secret-change-me ./scripts/encoding-sweep.sh 50 100 150 200
python3 scripts/encoding-report.py results/encoding
```

The script builds nothing: it expects the baseline image
(`rpg-mmo/gameserver-dotnet:<develop-sha>`, override with `BASELINE_IMAGE`) and
the branch image (`rpg-mmo/gameserver-dotnet:proto`, override with `NEW_IMAGE`)
to exist already. It restarts the container and waits for `gameserver_entities`
to read 0 before every level, for the same reason as Part I.

---

# Part II — Protobuf vs JSON (2026-08-07)

> **Headline: Protobuf cuts downstream bandwidth by ~55% and doubles the
> tick-budget ceiling from 150 to 300 players. But the win is smaller than the
> naive estimate in §5 predicted, roughly half the tick improvement is not
> actually the encoding, and bandwidth remains the binding constraint.**

Measured on the same machine, same protocol and same 35s/8s windows as Part I,
against `develop` @ `f4d5561` (baseline) and `feat/shared/protobuf-wire`.
Raw results: [`backend/loadtest/results/encoding/`](../loadtest/results/encoding/).
Reproduce with [`backend/loadtest/scripts/encoding-sweep.sh`](../loadtest/scripts/encoding-sweep.sh).

## 11. Method — three arms, one load generator

| Arm | Server image | Encoding | Isolates |
|---|---|---|---|
| `baseline-json` | `develop` @ `f4d5561` | JSON | The Part I baseline |
| `new-json` | this branch | JSON | The JSON-path cleanup **only** |
| `new-proto` | this branch | Protobuf | The encoding change |

The **same** `loadtest` binary drove all three: `-encoding json` emits
byte-identical legacy frames, and the server answers in whatever encoding it is
addressed in, so `new-json` and `new-proto` are the *same running binary* under
one flag. Only the server changes between arms, and between the last two, nothing
changes at all except what the client asked for.

**The middle arm exists for honesty.** This branch also removed a
`JsonDocument.Parse` round-trip from the JSON path (the envelope used to re-parse
its own freshly serialized payload just to nest it). That is a real improvement
but it is *not* Protobuf, and folding it into the headline would overstate the
encoding's contribution. It turns out to be about half the tick win.

**Baseline reproduction.** `baseline-json` reproduced Part I closely enough to
trust the comparison: 61.1 vs 61 KB/s at 50 players, 183.8 vs 184 at 150, and
tick p99 at 150 of 49.77ms against Part I's 49.77ms.

## 12. Results

### Bandwidth — the thing this was for

| Players | KB/s/client JSON | KB/s/client Protobuf | saved |
|--:|--:|--:|--:|
| 50 | 60.3 | 27.4 | **54.6%** |
| 100 | 121.6 | 53.8 | **55.7%** |
| 150 | 183.4 | 80.7 | **56.0%** |
| 200 | 243.1 | 109.2 | **55.1%** |
| 250 | 281.3 | 131.3 | **53.3%** |

Flat at ~55% across the whole range, which is what a pure re-encoding should look
like — the saving is per byte, not per player.

### Tick time

| Players | tick mean baseline | tick mean new-json | tick mean proto | tick p99 baseline | tick p99 new-json | tick p99 proto |
|--:|--:|--:|--:|--:|--:|--:|
| 50 | 4.46ms | 3.19ms | 1.66ms | 14.05ms | 9.90ms | 7.93ms |
| 100 | 14.33ms | 10.47ms | 4.44ms | 25.00ms | 24.73ms | 17.38ms |
| 150 | 29.27ms | 20.63ms | 10.58ms | 49.77ms | 47.51ms | 24.81ms |
| 200 | 50.79ms | 34.40ms | 17.26ms | 85.32ms | 53.46ms | 40.80ms |
| 250 | — | 60.34ms | 25.80ms | — | 98.99ms | 49.58ms |
| 300 | — | 95.42ms | 34.29ms | — | 245.64ms | 49.99ms |
| 400 | — | — | 72.27ms | — | — | 239.73ms |

### The new ceilings

| Arm | Highest passing (tick p99 < 66.67ms) | First breach |
|---|--:|--:|
| `baseline-json` | **150** | 200 (p99 85.32ms) |
| `new-json` | **200** | 250 (p99 98.99ms) |
| `new-proto` | **300** | 400 (p99 239.73ms) |

**150 → 300 players, a 2× ceiling.** Attributed honestly below — but see
[§16](#16-reproduction-a-withdrawn-claim-and-a-run-that-lied-in-our-favour),
which **withdraws the middle step** (it did not reproduce) and shows that ceiling
figures generally are threshold readings on a statistic too noisy to carry them:

- `baseline` → `new-json`: **150 → 200 (+33%)** from removing the
  `JsonDocument.Parse` round-trip. Not the encoding.
- `new-json` → `new-proto`: **200 → 300 (+50%)** from Protobuf itself.

At 300 players the JSON arm is fully broken (100% of ticks over budget, p99
245.64ms) while the proto arm is still comfortably inside budget at p99 49.99ms
on the *same binary* — the single clearest side-by-side in this document.

At 400 players the proto arm collapses (p99 239.73ms, 84.7% of ticks over
budget), and its measured bandwidth *drops* from 147.2 to 140.0 KB/s — the server
is no longer keeping up, so it emits fewer snapshots. A falling bandwidth number
at a rising player count is a degradation signature, not an improvement.

## 13. Where the win is smaller than predicted — read this

**§5 estimated an `EntitySnapshot` at ~95 bytes of JSON versus "~30 bytes
packed", implying a ~70% saving. The measured saving is ~55%.** The estimate was
wrong about what dominates.

Protobuf removes field names, punctuation, and decimal float formatting. It
cannot remove *identifiers*. A realistic entity ID (`lt-000000000042`, 15 chars)
costs 15 bytes in both encodings, and is ~15 of the ~40 bytes a Protobuf entity
occupies. The floor is the string data, and **61% of a packed entity is string**
— measured marginally at 50 entities: 41.2 bytes each, of which `id` is 17.0 and
`type` is 8.0. (An earlier revision of this section said ~40%; it counted only
`id`.) This is asserted, not just described, in
`shared/messages` `TestProtoIsSmallerThanJSON` and measured on the real wire by
`TestDotnetInterop_MixedEncodingsOnOneServer`.

The lever that would move it further is interning entity IDs (and making
`entity.type` an enum). Both change what the field *means* rather than how it is
encoded, so both were deliberately left out of this change — see ADR-9.

## 14. ADR-7 thresholds, re-checked

| Threshold | Before | After | Verdict |
|---|--:|--:|:--|
| Tick p99 < 66.67ms @ 15Hz | 150 players | **300 players** | improved 2× |
| Downstream < 50 KB/s per client | ~41 players | **~93 players** | improved 2.3×, **still fails** |

**Bandwidth is still the binding constraint, and by a wider margin than before.**
The tick ceiling moved to 300 while the mobile-viable bandwidth ceiling moved
only to ~93 — the gap between "the server can simulate it" and "a phone can
receive it" widened from 3.7× to 3.2× in ratio but grew from 109 to 207 players
in absolute terms. Protobuf did not solve the bandwidth problem; it bought
roughly a 2.3× and moved the next bottleneck nowhere.

**A dense-crowd capacity plan should still use ~93, not 300**, on the mobile
assumption. If crowds of 150+ in one AOI are a real design requirement, the next
work is not another encoding — it is reducing *what* is sent (AOI radius, update
rate tiering by distance, ID interning), because at 150 players Protobuf still
costs 80.7 KB/s per client.

## 15. Additional confounds for Part II

Everything in §8 still applies. Two more:

1. **Another agent was running its own load tests against a different game
   server container on this same host during parts of this sweep.** Host load was
   therefore higher and less stable than in Part I. This inflates absolute tick
   times in an unknown and non-uniform way. The *ratios* between arms are more
   robust than the absolute numbers, and the ~55% bandwidth saving is a property
   of the encoding that host load cannot affect at all.
2. **The entity leak (§7.1) was still live when this sweep ran.** Every level
   restarted the container and waited for `gameserver_entities` to read 0, and
   clients stay connected for the whole window, so within-level contamination
   should be near zero — but "should be" is not "was measured to be". The leak
   fix changes tick cost characteristics, so **these numbers must be re-taken
   after rebasing onto it** before any of them are quoted as current.
3. ~~**A single client failed to join in three of the levels.**~~ **Explained and
   fixed** — see §16. It was not load: the sweep waited for `/metrics` before
   starting a level, but `Program.cs` starts the metrics endpoint well before the
   game listener, so a level could begin while the game port was still not
   accepting and lose a client to `connection reset by peer` during join.
   Reproduced at roughly **1 cold start in 4**, and eliminated (0 in 5) by probing
   the game port itself before the level. The readiness check was waiting on the
   wrong port.

---

## 16. Reproduction, a withdrawn claim, and a run that lied in our favour

Part II was re-run in full after the entity-leak fix, with the baseline image
rebuilt from `7c4108b` so the leak fix sits on **both** sides of the comparison.
Raw data: [`backend/loadtest/results/encoding-rerun/`](../loadtest/results/encoding-rerun/),
kept beside the first run rather than overwriting it so both are quotable.
That matters: after rebasing, the Protobuf branch carried the leak fix while the
original baseline image did not, so comparing against the old image would have
credited someone else's fix to Protobuf — the same error the middle arm exists to
prevent, one level up.

### What reproduced: the bandwidth saving

| Players | baseline | new-json | new-proto | saved |
|--:|--:|--:|--:|--:|
| 50 | 60.9 | 60.1 | 26.8 | **55.4%** |
| 100 | 121.7 | 120.1 | 54.4 | **54.8%** |
| 150 | 183.1 | 181.5 | 81.4 | **55.1%** |
| 200 | 238.9 | 242.1 | 108.8 | **55.1%** |

Within 0.4% of the first sweep at every level, on a different build. **This is
the number to quote.** It is a property of the encoding, it reproduced across two
sweeps, and host load cannot affect it — a byte is a byte on any machine.

The baseline arm is unchanged by the leak fix, as expected: the loadtest's
clients close gracefully and never trigger the RST path the leak needed.

Tick *means* also reproduced directionally — roughly 30% off from the JSON-path
cleanup, roughly another 50% from the encoding:

| Players | baseline | new-json | new-proto |
|--:|--:|--:|--:|
| 50 | 4.93ms | 3.20ms | 1.74ms |
| 100 | 14.71ms | 9.54ms | 5.42ms |
| 150 | 30.21ms | 22.34ms | 11.13ms |
| 200 | 55.53ms | 39.28ms | 17.61ms |

### ⚠️ Withdrawn: "the JSON cleanup alone moved the ceiling 150 → 200"

[§12](#12-results) reported per-arm ceilings of 150 / 200 / 300. **The middle
number did not reproduce.** On the second sweep `new-json` breaches at 200
(p99 72.47ms) and its ceiling is 150 — the same as baseline.

| Arm | ceiling, run 1 | ceiling, run 2 |
|---|--:|--:|
| `baseline-json` | 150 | 150 |
| `new-json` | 200 | **150** |
| `new-proto` | 300 | ≥ 200 (not swept higher) |

The cause is not a measurement mistake; it is the criterion. At 150 players
`new-json` measured p99 47.51ms then 49.74ms — nearly identical. At 200 it
measured 53.46ms then 72.47ms, straddling the 66.67ms budget. **The underlying
distribution barely moved; the reported ceiling moved by 50 players**, because a
ceiling is a single threshold crossing of a noisy tail statistic.

Protobuf's advantage over JSON does not depend on this: it is large and
consistent at every level in both runs (11.13ms vs 22.34ms mean at 150, 17.61ms
vs 39.28ms at 200). It is the *attribution between baseline and new-json* that
cannot be resolved at ceiling granularity.

### The tick-ceiling criterion is not decidable as ADR-7 states it

ADR-7's acceptance threshold is "tick p99 within the 66.67ms budget", evaluated
at one level, from one run. The measurement above shows that criterion cannot
reproduce a ceiling to better than ±50 players, so every capacity number derived
from it inherits that instability.

**Recommendation, in preference order:**

1. **Report a band, not a number.** A ceiling is the highest level that passes in
   *every* run of N ≥ 3; levels that pass in some runs and not others are the
   band, and should be published as "150–200", not as either endpoint.
2. **Judge on the mean, report the tail separately.** Tick *mean* reproduced
   within 10% across runs where p99 moved 35%. A criterion of "mean within half
   the budget" plus a separately reported p99 would be decidable and would still
   catch the failure mode p99 is there to catch.
3. **At minimum, never quote a ceiling from a single run.** Every ceiling in this
   document before §16 came from one sweep and should be read as approximate.

ADR-7 has been amended to record this; see
[ADR-7](ARCHITECTURE-DECISIONS.md#adr-7--ccu-and-cost-figures-are-unbenchmarked-estimates).

### A run that reported a 97% bandwidth saving, and did not measure anything

The first attempt at re-running levels 150 and 200 produced savings of **84.7%**
and **97.0%**. Both were discarded. The tells were all present in the result
files:

```
150p  joined=150  failed=150  recv_ratio=1.40  entities=200  online=200
200p  joined=200  failed=200  recv_ratio=0.20  entities=199  online=199
```

Every client had failed mid-run, so they received almost nothing — and
**bytes-not-received are indistinguishable from bytes-not-sent**. The instrument
reported exactly what it measured; it simply was not measuring what the label
claimed. The 150-player level also ran against a container that was not empty
(200 entities for 150 players), which the clean-container precondition missed
because it checked `gameserver_entities` alone and not `gameserver_players_online`.

This is recorded here, prominently, because of the direction it points:

> **A run where every client failed can look like a 97% bandwidth win.**

It was caught only because the number was implausibly *good*. Every other
instrument failure in this project was caught by someone noticing something
broken; this one had to be caught by someone distrusting something that
confirmed what they wanted to believe. A 97% saving would have passed review.

Two instrument bugs were found while producing this document, and they point
opposite ways. The first — `json.Unmarshal` hardcoded in the loadtest's snapshot
loop — silently discarded every Protobuf snapshot and *hid* the win. The second
*invented* one. **The invented one is far more dangerous, because nobody
re-checks a flattering number.**

### The join failures in §15 were the readiness check, not load

While validating the gate above, the intermittent single-client join failures
recorded as "not explained" in [§15](#15-additional-confounds-for-part-ii) were
reproduced and root-caused.

The sweep waited for `gameserver_entities == 0` on `/metrics` and treated that as
"server ready". But `GameServer/Program.cs` starts the metrics endpoint (~line
193) well before the TCP listener, so **a level could start while the game port
was not yet accepting**. The first client then hit `connection reset by peer`
during join. Measured at roughly **1 cold start in 4**; with a TCP probe of the
game port added before each level, **0 in 5**.

Worth stating as a general lesson, because the readiness check looked correct and
was checking a real signal from the right process: *a health signal on one port
says nothing about a different port in the same process.* Every level in this
document that lost exactly one client lost it this way, and the previous
write-up's guess — "join contention under a 20/s ramp on a loaded host" — was
wrong.

**This project already knew that, somewhere else.** The CD post-deploy healthcheck
in [`.github/workflows/cd.yml`](../../.github/workflows/cd.yml) probes
`/healthz` on the metrics port **and** does a raw TCP connect on the gateway and
game-server ports, with a comment explaining that the HTTP probe is a liveness
signal "unlike a bare TCP connect" — i.e. its author understood the two answer
different questions and did both.

So the failure was not missing knowledge; it was knowledge that did not travel
from the deploy pipeline to the benchmark tooling. **If you are writing a
readiness wait, copy the `probe`/`tcp` pair from `cd.yml` rather than inventing
one.** Rediscovering this cost roughly one client in four cold starts and a
paragraph of confidently wrong speculation in an earlier revision of this
document.

This also interacts with the new gate: those levels are now `INVALID` rather than
merely reporting `fail=1`, so the sweep script reruns them instead of recording a
level that ran at 149 players under a "150" label.

`backend/loadtest` now rejects such a run rather than reporting it: a level with
any client failure, a snapshots-received ratio more than 5% off 1.0, or
server-side entity/player counts above what was requested is marked `INVALID` and
excluded from every aggregate — it is not a worse result, it is not a result. See
`Verdict.Invalid` and `validityFailure` in `load/runner.go`.

### Why a ratio of 1.40 walked past an existing check on that exact ratio

`snapshots_received_ratio` was already being checked when the 97% run happened.
It still got through, and the reason is worth keeping:

| Check | Asks | Fires when |
|---|---|---|
| `NoFrameLoss` (pre-existing) | did clients receive **less** than the server sent? | ratio &lt; 0.95 |
| `validityFailure` (new) | did clients receive **more** than the server sent? | ratio &gt; 1.05 |

Two different questions on one number, in opposite directions. The first is a
performance question — the server's bounded 64-deep send channel uses
`DropOldest`, so a client the writer cannot keep up with loses frames silently,
and that is a real result about capacity. The second is a validity question: a
client cannot receive more than was sent, so a ratio above 1 means the two
measurement windows describe different populations and *nothing* on either side
can be trusted.

A check that only looks one way down a two-sided number leaves the other half
unguarded, and the unguarded half here was the one that produced a flattering
result. When adding a bound to a ratio, ask whether the opposite bound is also
meaningful — and if it is, whether it means something so different that it needs
its own verdict rather than a wider band on the existing one.

### The ceiling criterion was the problem, and p99 was not the culprit I named

§16 above concluded that tick p99 is "noisier run-to-run than the mean" and that
ceilings should therefore be quoted loosely. **The direction of that reasoning was
wrong, and the corrected version is more useful.**

Repeated at a fixed 200-player level, six runs on a quiet machine against two
disturbed by a CD deploy sharing the host:

| statistic | 6 runs, quiet | spread | disturbed runs |
|---|---|--:|---|
| tick p99 | 67.41 – 70.84ms (median 69.48) | **5.1%** | 224.7, 240.6ms — **3.3×** |
| tick mean | 36.51 – 38.68ms (median 37.81) | **5.9%** | 60.6, 65.6ms — **1.7×** |
| **KB/s per client** | 243.7 – 244.3 | **0.3%** | 205.6, 210.7 |

Three things follow, and the second corrects an earlier claim in this document.

**p99 is not intrinsically noisy — it is contention-sensitive.** Quiet, it holds
a 5.1% spread; disturbed, it moves 3.3×. The load generator shares this machine
with the self-hosted deploy runner, so "noise" here was mostly one identifiable
process.

**But p99 is not meaningfully stabler *or* less stable than the mean when the box
is quiet** — 5.1% against 5.9% is a wash. An earlier revision of this section
claimed p99 was *tighter* than the mean (0.6% vs 2.2%); that was computed from
**two** runs and did not survive six. The mean's real advantage is narrower than
stated: it shows up only under contention (1.7× versus 3.3×), not in general.

**Bandwidth is an order of magnitude more reproducible than either**, at 0.3%
across the same six runs — and it barely moved even in the disturbed runs. This
is the empirical case for judging bandwidth-motivated work on bandwidth.

Two consequences:

1. **It flips which reading was the anomaly.** 53.46ms was the outlier and
   72.47ms the reproducible value, so `new-json` at 200 players genuinely fails
   the budget. The withdrawal in §16 stands; the reasoning underneath it did not.
2. **More repeats is the wrong fix.** Under "passes only if it passed every one of
   N runs", with 2 runs in 6 disturbed, the chance all N are clean is (4/6)^N —
   **0.44 at N=2, 0.30 at N=3, 0.20 at N=4**. Unanimity at N=3 would call a
   genuinely-passing level marginal ~70% of the time, and raising N makes it
   worse. N is no defence against an outlier process.

**What was adopted** (`backend/loadtest`, and ADR-7 amended to match): don't sweep
during a deploy (the sweep script refuses); decide a level on the **median** p99
across its runs; report the min..max bracket and name any level that straddles
the budget; record host load per run as evidence.

### A quiet box was not obtainable, and that is itself the finding

The intent was to pair the contended measurements above with a clean set. It was
not achievable on this host. With 200 virtual players the **load generator alone
consumes ~261% of a core** against the game server's ~120%, and the machine also
carries the dev stack, a k3s/Agones control plane and other agents; 1-minute load
average sat at 13.9–19.5 on 12 cores throughout, and p99 at the same level read
266–410ms rather than the 72.9–74.6ms measured earlier the same day.

`host.load_avg_1` is what made that visible. Its first use in anger was to stop
its own author from publishing 410ms as a capacity figure — which is the argument
for recording environment state alongside every measurement rather than trusting
that the box was quiet.

The practical consequence: **absolute tick figures from this host are not
trustworthy at any N**, because the disturbance is not a rare outlier but the
ambient condition. The criterion changes above are still correct and still
necessary; they bound the damage rather than remove it. A capacity number anyone
plans around needs the generator on separate hardware from the server under test
— already ADR-7 item 6, and now with a measured reason rather than a suspicion.

This does not touch the bandwidth results. Those reproduced to 0.4% across sweeps
and builds precisely because bytes on the wire do not care how busy the host is.

### The validity gate errs pessimistic, and that is the decision

The gate catches runs where the *instrument* broke. It does **not** catch runs
where the *host* was stolen: a sweep interrupted by a deploy returns
`players_failed=0`, a received ratio of 1.005 and sane entity counts, and is
recorded as merely `degraded` — as though the server could not keep up, when the
machine was busy elsewhere. That **understates** capacity.

This gap is accepted, not overlooked, and the reasoning is the point:

| | fails toward | how it fails |
|---|---|---|
| Gate as built | pessimistic — a level looks worse than it is | **visibly**: the level is reported, and a human can question a number that looks wrong |
| Tick-rate rule (rejected) | optimistic — real ceilings look like environment faults | **invisibly**: the level is `INVALID` and therefore *absent*, which reads as a sweep that did not go that high |

An absent level is the same failure shape as an integration suite that compiled
zero tests, or a restore script reporting success: the output is not false, it is
*missing*, and nobody reads missing as an error. A pessimistic number a human can
argue with is strictly preferable to an optimistic one nobody can see.

Contention is therefore handled where it can actually be observed — externally,
by refusing to sweep during a deploy, and by recording host load with every
result — rather than inferred from metrics that cannot distinguish it.

> **`host.load_avg_1`'s first use in anger was stopping its own author from
> publishing 410ms as a capacity figure.** That is the case for record-don't-judge
> in one sentence: a field that only ever describes the environment, and never
> votes on the verdict, still caught the thing a verdict would have missed.

**And one check that was tried and rejected.** Achieved tick rate looked like a
clean discriminator — 14.66–14.71/s healthy, 12.87–13.48 disturbed, 3.93 when the
host was overwhelmed — so "ticks/s well below the configured rate ⇒ INVALID"
seemed principled. It is wrong: a genuinely saturated server loses ticks the same
way, measured at **10.46 ticks/s at 300 players** and **12.51 at 400**, both real
capacity limits. That rule would have classified genuine ceilings as environment
faults and made them vanish from the results — an error in the *optimistic*
direction. **The tool cannot distinguish host contention from real saturation
using its own metrics**, so it records the host state and leaves the judgement to
a human.

---

# Part III — Entity type as an enum (2026-08-07)

> **Headline: a further ~15% off downstream, consistently across every level,
> from replacing one string field with an enum. The mobile bandwidth ceiling
> moves from ~92 to ~109 players.**

Raw data: [`backend/loadtest/results/entity-type-enum/`](../loadtest/results/entity-type-enum/).

## 17. Why the type string was worth 15% of the payload

Measured marginal cost of one `EntitySnapshot` in a 50-entity protobuf snapshot
is **41.2 bytes**, of which:

| component | bytes | share |
|---|--:|--:|
| `id` string | 17.0 | 41% |
| `type` string | 8.0 | 19% |
| numeric fields + framing | 16.2 | 39% |

`"player"` costs 8 bytes on the wire — a tag, a length, and six characters — for
a value drawn from a set of two. The enum costs 2.

## 18. Measured

Same protocol as Part II, judged on bandwidth per
[ADR-7's revised guidance](ARCHITECTURE-DECISIONS.md#adr-7--ccu-and-cost-figures-are-unbenchmarked-estimates):
bandwidth is the binding constraint and reproduces to 0.3% across runs, where
tick figures from this host are a lower bound distorted by the co-located
generator.

| Players | protobuf | + type enum | saved |
|--:|--:|--:|--:|
| 50 | 26.8 | 23.0 | 14.3% |
| 100 | 54.4 | 45.6 | 16.1% |
| 150 | 81.4 | 68.9 | 15.4% |
| 200 | 108.8 | 91.8 | 15.6% |

Consistent at ~15% across a 4× range of player counts, which is what a per-byte
saving should look like. A unit test predicted 15.0% from the schema alone; the
measurement came in at 15.4%, so the model of where the bytes go is now correct —
that model was what was missing when the earlier case rested on a "~40%" figure
that turned out to be 61%.

All four levels passed the validity gate on the first attempt, with the readiness
probe from §16 in place.

## 19. Cumulative, and the ceiling that matters

At 150 players in the worst-case dense-crowd shape:

| encoding | KB/s per client | vs JSON |
|---|--:|--:|
| JSON | 181.5 | — |
| Protobuf | 81.4 | 55% |
| Protobuf + type enum | **68.9** | **62%** |

Against ADR-7's `< 50 KB/s per client` mobile threshold:

| | bandwidth ceiling |
|---|--:|
| JSON | ~41 players |
| Protobuf | ~92 players |
| Protobuf + type enum | **~109 players** |

**Bandwidth is still the binding constraint.** ~109 players is better than ~41,
but it is still well below the tick ceiling, and the gap has to close from the
bandwidth side. The remaining lever on the wire itself is the `id` string at 17.0
bytes per entity — 41% of a packed entity and now the single largest term. That
is the interning follow-up, and unlike this change it is protocol *state* rather
than a re-encoding.

Tick figures were recorded and are not quoted here as acceptance evidence: per
§16 they are a lower bound from this host, and this change is not aimed at tick
time.

---

# Part IV — Entity-id interning (2026-08-07)

> **Headline: a further ~51% off downstream, and ADR-7's mobile bandwidth
> threshold now PASSES at 200 players — the first time any configuration has met
> it above ~41.**

Raw data: [`backend/loadtest/results/entity-id-interning/`](../loadtest/results/entity-id-interning/).

## 20. Measured

Same protocol, judged on bandwidth.

| Players | JSON | Protobuf | + type enum | **+ id interning** | vs enum | vs JSON |
|--:|--:|--:|--:|--:|--:|--:|
| 50 | 60.1 | 26.8 | 23.0 | **11.3** | 50.7% | **81.1%** |
| 100 | 120.1 | 54.4 | 45.6 | **22.4** | 50.9% | **81.3%** |
| 150 | 181.5 | 81.4 | 68.9 | **33.9** | 50.8% | **81.3%** |
| 200 | 242.1 | 108.8 | 91.8 | **45.9** | 50.0% | **81.0%** |

Flat at ~51% across a 4× player range, and **81% cumulative against the JSON
baseline** this work started from.

**`resyncs = 0` and `players_failed = 0` at every level.** The recovery path
exists and is tested, but nothing triggered it in ~40 minutes of load — the
handle tables stayed in agreement, which is what the keyframe reset is for. A
non-zero resync count here would have meant the two ends were disagreeing
routinely and the bandwidth figure was measuring a stream the client never
reconstructed.

## 21. The threshold, finally

ADR-7's acceptance criterion is `< 50 KB/s per client` on the mobile assumption.

| encoding | bandwidth ceiling |
|---|--:|
| JSON | ~41 players |
| Protobuf | ~92 |
| + type enum | ~109 |
| **+ id interning** | **> 200** (highest level swept is still under) |

At 200 players the measurement is 45.9 KB/s, inside the threshold. The ceiling is
no longer bracketed by this sweep — it is somewhere above 200 and would need
higher levels to find.

**This changes which constraint binds.** Bandwidth has been the limiting factor
throughout this work, at roughly a third of the tick ceiling. It is now the
looser of the two: the tick budget breaks before the bandwidth budget does. Any
further capacity work should target tick time, and the ranked list in §9 —
serialization off the tick, keyframe staggering, spatial-grid AOI — is where to
start.

**Caveat, unchanged and now more important:** tick figures from this host are a
lower bound because the load generator shares the machine with the server under
test. Now that tick is the binding constraint, the co-located-generator problem
(ADR-7 item 6) is on the critical path rather than a footnote.

## 22. Why the saving is ~51% rather than the ~41% the byte budget implied

The `id` string is 17.0 of a 41.2-byte packed entity — 41%. The measured saving
is higher because interning removes the id from *every* mention after the first,
while the byte budget counted a single entity in isolation. In a delta stream
most mentions are repeats, so the amortised saving exceeds the per-message share.

The remaining terms are the numeric fields and framing, which are already close
to minimal: position as two floats, hp/max_hp as varints, a handle, and (since
field 9) speed as a third float. Further
wire savings would need to change *what* is sent — delta-encoding positions
against the previous tick, dropping `max_hp` from every update when it rarely
changes, or tiering update rate by distance — not how it is encoded.

## 23. Snapshot allocation: what pooling and buffer reuse actually removed

Stage 4's breakdown left two allocation sources standing in the snapshot path —
`Encode` building a fresh `EntitySnapshot` per entity per viewer (134 699 B/tick
at 200 players) and `ToByteArray` allocating a new array per snapshot (44 280
B/tick). Both are now gone. This section is the measurement.

**Method — paired A/B inside one process.** Three arms run in the same binary
over identical prebuilt inputs, 60 ticks after a warm-up, counted with
`GC.GetAllocatedBytesForCurrentThread`. One binary, one run, so build, machine
and day cannot confound the comparison; the harness's own world-building is
hoisted out of the measured region so it is not charged to the arm that
allocates least. It lives in `GameServer.Tests/Snapshot/SnapshotAllocationTests.cs`
and runs with the suite, so the numbers can be reproduced with
`dotnet test --filter PooledPath_AllocatesFarLessPerTick`.

| viewers × 40 visible | legacy shape | pooled entities only | + reused buffers |
|--:|--:|--:|--:|
| 50 | 372 933 B/tick | 181 733 B/tick | **1 600 B/tick** |
| 200 | 1 491 733 B/tick | 726 933 B/tick | **6 400 B/tick** |

Byte-identical across three repeat runs. The residual is exactly **32 B per
viewer per tick**: one `ByteString` wrapper object per snapshot, which is what
`UnsafeByteOperations.UnsafeWrap` still allocates once the payload copy is gone.
The two changes are worth roughly half each — pooling alone leaves the
serialization arrays, buffer reuse alone leaves the per-entity objects.

**Read this before quoting the absolute numbers.** The harness is a bounded
reproduction, not the live server: AOI is pinned at 40 visible entities per
viewer and every viewer sends on every tick, whereas the real server's AOI varies
with position and the coalescing policy engages under load (§ stage 4 notes: at
200 players the write tasks already could not keep up with 15 Hz). What transfers
is the **ratio** and the **per-viewer residual**, not "1.49 MB/tick", which is a
property of the harness's fixed 40-entity AOI.

**No wall-clock claim is made, deliberately.** This host's run-to-run spread on
an *unchanged* binary is wide enough to swallow an effect this size — the
withdrawal in §16 is the precedent. Allocation is the claim; latency is not.
Less garbage should mean fewer gen-0 collections and so less tick jitter, but
that is a hypothesis this measurement does not test.

---

## Part V — the spatial index that lost (2026-08-14)

**Result: a uniform spatial grid was implemented, proved correct, measured, and
not merged.** It is slower than the brute-force scan everywhere the scan is
expensive. This entry exists so nobody builds it again on the strength of the
Big-O argument.

### What was measured

Paired in-process A/B: the same process builds a world, runs every viewer's AOI
query through the brute-force scan, then through the index, back to back. The
ratio *within* a run is the number that matters, because this host's absolute
timings swing by ±50% (see §8) while the paired ratio does not. Five runs:

| entities | spread | avg matches/query | brute | indexed | ratio (5 runs) |
|---|---|---|---|---|---|
| 200 | 1000x1000 (sparse) | 2.8 | 77–136 µs | 38–84 µs | 1.42–2.92x **faster** |
| 200 | 250x250 (realistic) | 23.0 | 483–638 µs | 1380–1514 µs | **0.32–0.45x — ~2.8x slower** |
| 400 | 250x250 (dense) | 42.9 | 782–1335 µs | 924–1606 µs | 0.81–0.89x slower |

The realistic-density ratio is 0.32–0.45 across five runs. That spread is far
tighter than the host noise, so the loss is real and reproducible, not an
artefact.

> **Quote the ratios, not the microseconds.** The harness that produced this
> table was never committed (`2e3e5db` carries `SpatialGrid`, `EcsWorld` and
> `AoiIndexDifferentialTests`, no benchmark), so the clock behind the µs columns
> cannot be traced — the one figure class in this document the #153 clock audit
> could not close. The ratio columns are unaffected: both arms run back to back in
> one process, so any skew is shared and cancels. The absolute µs are kept, not
> deleted, because the record of the measurement matters and because a 10-17%
> skew cannot touch a 2.8× result — but read them as order of magnitude. See
> [the audit](#audit-every-figure-in-this-document-against-its-clock).

### Why it lost — the premise was wrong

The case for an index was "40 000 distance tests per tick at 200 players, O(n²)".
The count is right. The cost is not: those tests are sequential reads over
contiguous chunk arrays, and 40 000 of them are worth microseconds. **The scan's
real cost is composing an `EntityState` for each match**, and that is
proportional to *matches* — a property of the game (how many players are near
you) rather than of the algorithm. No index reduces it, because the matches are
the answer.

The index then made composition *worse*. The scan composes from the chunk it is
already iterating; the index has only an entity handle, so it composes through
seven random-access component lookups per match. Add the per-query sort that
restores brute-force ordering (below) and the index pays more per match while
saving only the near-free part.

It wins in the sparse case for the same reason: at 2.8 matches per query there is
almost nothing to compose, so what is left *is* the distance tests. That is also
the case where the absolute cost is negligible — 77 µs to 38 µs on a 66 ms tick
budget, order 0.1%. (An order-of-magnitude reading, per the caveat above; a
10-17% clock skew moves it nowhere near mattering.) **The index helps only where
the cost does not matter.**

### The ordering constraint, which is a real cost

The delta encoder interns entity ids in AOI arrival order, so a change in
iteration order changes the bytes on the wire for an identical set. A grid
enumerates cell-major; the scan enumerates chunk-major. The first implementation
therefore produced the correct set in the wrong order, and the differential test
caught it on the first run. Fixing it means carrying each entity's scan ordinal
through the index and re-sorting each query's matches back — correct, and a cost
the Big-O argument never accounted for. Disabling that sort as a diagnostic did
not rescue the result (realistic density still 0.53x).

### What would have to be true to revisit

- Populations where AOI sets are genuinely small while entity counts are large —
  a much bigger map, or many more entities than viewers. The sparse row is that
  regime, and it is 1.4–2.9x faster there.
- A composition path the index can use as cheaply as the scan does, i.e. matches
  grouped by chunk rather than by cell. That is a different data structure, not a
  tuned version of this one.
- A different bottleneck. If `EntityState` composition were pooled or removed
  (Part IV's direction), the distance tests would become the dominant term and the
  index's argument would come back.

The implementation and its differential test are on `feat/aoi-spatial-index` at
`2e3e5db`, reverted by the following commit. It is correct and covered; it is
simply not worth running.

> **Superseded, on this Part's own terms — see
> [Part X](#part-x--the-spatial-index-revisited-and-this-time-kept-2026-09-09).**
> The second condition listed above ("a composition path the index can use as
> cheaply as the scan does") was met by [Part VII](#part-vii--trimmed-aoi-compose-and-int-keyed-delta-state-2026-08-27-issue-237):
> the gather's product became a 7-field `EntityView`, small enough to store *in*
> the index, which moves composition from once-per-match-per-viewer to
> once-per-entity-per-tick. A rebuilt index now ships, gated on population spread.
> **Nothing in this Part is withdrawn** — it was right about the index it measured,
> and its dense row is still why the new one refuses to engage on a clustered
> population.

### What this leaves, now that §23 has landed

This section originally closed by pointing at `EntityState` composition as the
term measured dominant twice. **Half of it has since been removed**: §23's pooling
and buffer reuse took the encode path from 1 491 733 to 6 400 B/tick at 200
viewers, which is the per-viewer-per-tick object churn inside `Encode`.

What remains is the *other* half, which pooling does not touch: **the compose per
match inside the AOI scan itself**. Every entity that passes the distance test is
materialised into an `EntityState` — once per viewer, per tick — and that is the
cost this Part measured as dominant and the index failed to reduce. It is a
narrower and better-defined target than "stop materialising a struct per visible
entity": the encode side is done, the scan side is not.

On the evidence of this Part, and of §9 item 6 before it, that target should be
**measured before it is built**. Four changes in this sequence were commissioned
against a term that turned out not to be the expensive one.

---

## Part VI — multi-rate simulation: does replication follow the simulation rate? (2026-08-15)

The multi-rate scheduler (ADR-13) raises the simulation rate 4× by default, from a
single 15Hz loop to a 60Hz base tick with world systems every 4th tick. The design
claims replication does **not** follow it: snapshots still ship at the world rate, so
downstream bandwidth per client should be unchanged.

That claim is the one worth measuring here, and it is also the one this host can
measure honestly. Tick timings from this box are a lower bound of unknown tightness —
the load generator shares the CPU with the server under test (ADR-7) — but **bytes on
the wire do not care what else the host is doing**, and Part I established that
bandwidth reproduces here to 0.3%.

### Method

Two configurations, same binary, same load, two runs each. `SIM_CRITICAL_HZ` is the
only thing that changes between them:

```
A: SIM_CRITICAL_HZ=15 SIM_WORLD_HZ=15 SIM_BACKGROUND_HZ=5   (= the pre-change server)
B: SIM_CRITICAL_HZ=60 SIM_WORLD_HZ=15 SIM_BACKGROUND_HZ=5   (= the new default)

loadtest -join direct -players 50 -duration 45s -warmup 5s -encoding proto
GAMESERVER_ENEMIES=false   (so the measurement is the player path, not wave timing)
```

> **Movement mode is not recorded here, so this ran on the default, `cluster`.**
> The 2026-09-10 audit ([§8](#8-confounds--read-this-before-quoting-any-number))
> clears it anyway: `GAMESERVER_ENEMIES=false` means there is no stationary
> population for the marching players to leave behind, and the entity leak that
> could have supplied one from a previous run was fixed on 2026-08-07, eight days
> before this. The mode should have been written down regardless — every other
> loadtest Part records it, and "cleared by a second fact" is weaker than "stated".

`-join direct` bypasses the gateway: the gateway is not in the gameplay data path
(ADR-3), and including it would only add join-time noise to a steady-state measurement.

### Results

| | A: 15/15/5 | B: 60/15/5 | change |
|---|---|---|---|
| Achieved base rate (ticks/s) | 15.02, 15.02 | 60.03, 59.99 | **4×, as configured** |
| **Downstream per client (B/s)** | **8068, 8000** | **8145, 8146** | **+1.4%** |
| Upstream per client (B/s) | 126, 126 | 126, 126 | none |
| Snapshot interval p50 | 66.9ms, 67.0ms | 66.9ms, 66.9ms | none |
| Snapshot interval p99 | 73.4ms, 73.6ms | 72.5ms, 73.3ms | none |
| Input→ack p50 | 35.6ms, 35.6ms | 33.5ms, 34.8ms | −1.5ms |
| Input→ack p99 | 68.1ms, 69.0ms | 68.8ms, 69.2ms | none |
| Base tick duration p99 | 0.49ms, 0.49ms | 0.49ms, 0.50ms | none |
| Base tick duration mean | 0.06ms | 0.03ms | halved |
| Ticks over budget | 0% | 0% | none |

### What this shows

1. **Replication did not follow the simulation rate.** Simulation runs 4× more often and
   downstream bandwidth moved by **1.4%**, against a run-to-run spread of 0.85% in
   configuration A. The snapshot interval is unchanged at 66.9ms p50 — still 15 sends a
   second. Had the two been coupled, this row would read ~32 KB/s per client and would
   have blown ADR-7's `< 50 KB/s` mobile budget at a fraction of 200 players.

2. **The 1.4% is real and explainable, not noise.** Movement is now continuous: a player
   holding a direction moves on every base tick instead of only on packet arrival, so
   marginally more entities have changed state when each snapshot is built, and the delta
   encoder sends them. It is the cost of the movement model, not of the send rate.

3. **The base tick keeps its schedule.** 60.03 and 59.99 ticks/s, not 62.5 — which is what
   the previous `1000 / rate` integer-millisecond sleep would have produced at 60Hz
   (`1000/60 = 16ms`, a 4% fast clock). The deadline scheduling in ADR-13 decision 3 is
   what closes that gap, and this row is the evidence it works.

4. **Mean tick cost halved** (0.06ms → 0.03ms) because three base ticks in four skip the
   world group and the entire snapshot phase. Per *second* the server does more work, as
   it must — the point is that the extra work is only the critical group.

5. **Input acknowledgement improved slightly**, p50 35.6ms → 34.2ms averaged. Directionally
   what a 4× input rate should do, but 1.5ms is close enough to the noise floor that it is
   reported rather than claimed.

### What this does NOT show

- **No capacity claim.** 50 players on a host shared with the load generator says nothing
  about the ceiling, which remains unmeasurable here (ADR-7). Multi-rate is a scheduling
  change, not a throughput change, and no throughput improvement is asserted.
- **Both levels are marked INVALID by the harness**, because all 50 clients report
  `run: read: server closed the connection` at teardown. Joins, the 45s measurement window
  and the snapshot reconciliation (99.97–100.26% of enqueued snapshots received) are all
  clean, so the per-run numbers above stand; but the harness's own verdict is withheld and
  is reported as withheld rather than being talked past.
- **The harness's verdict thresholds are not rate-aware.** It prints `tick budget 66.67ms
  @ 15Hz` regardless of the configured rate, so at a 60Hz base it is comparing against a
  budget four times too generous. It did not affect these runs — nothing came close to
  either budget — but it must be fixed before the harness is used to qualify a 60Hz
  configuration.

---

## Part VII — trimmed AOI compose and int-keyed delta state (2026-08-27, issue #237)

**Result: both changes shipped.** The AOI gather now composes a 7-field
`EntityView` (exactly what the snapshot encoder consumes, plus a world-stable
integer key) instead of the full 11-field `EntityState`, dropping the `Combat`
and `InputCursor` span fetches per chunk; and `SnapshotDeltaState` keys
`_lastSent`/`_seen`/`_handles` on that integer key instead of hashing the
entity-id string 2–3 times per visible entity per viewer per tick. Wire output
is **byte-identical** — proved frame-for-frame by
`TrimmedGatherByteIdentityTests` (old pipeline vs new pipeline over a 120-tick
scenario with keyframes, deltas, despawns and a same-id respawn, both Protobuf
and JSON), and the pre-change pinned digests in `SnapshotByteIdentityTests`
still pass untouched.

Paired in-process A/B (`GameServer.Tests/Bench/AoiComposeBench.cs`,
`BENCH_TICK=1`): 200 entities, 200 viewers, radius 50, mean AOI occupancy 15.3,
arms interleaved within each of 600 rounds, four independent runs. Medians are
microseconds per 200-viewer pass; per Part V's discipline only the within-run
ratios are quotable:

| pair | old median | new median | ratio (4 runs) |
|---|---|---|---|
| gather: full compose → trimmed | 598–630 µs | 526–576 µs | **1.07–1.17× faster** |
| encode: string-keyed → int-keyed | 1059–1186 µs | 998–1023 µs | **1.05–1.16× faster** |

Modest but real and consistently positive in every run, on the two phases that
matter: the gather runs on the tick thread (77–83% of a 200-viewer tick), the
encode on the write pool that shares the same 2–4 vCPU budget. The string-keyed
arm is a verbatim replica of the replaced encoder kept inside the bench file,
so the A arm is the code that actually ran.

**Part V's caveat now applies**: compose got cheaper, so the spatial index's
losing margin has narrowed. Re-measure the index only against these numbers,
not the pre-#237 ones — and only if AOI cost resurfaces as a bound.

## Part VIII — allocated bytes on the tick path (2026-09-04)

**Result: the steady-state tick thread allocates zero bytes per tick, and the
harness that proves it is now committed.** One real per-tick allocation was
found and removed — 72 B per parallel-gather dispatch, in the configuration
that exists to protect the tick budget — and the write path's remaining
32 B/frame is identified, attributed, and deliberately kept. Full test suite
after the change: 892 passed / 20 skipped / 0 failed.

**Why bytes are the metric.** Every duration measured on this host is a lower
bound of unknown tightness — tick p99 swings 3.3× with co-tenant load (ADR-7,
Part VI) — so a timing benchmark cannot prove an allocation fix did anything.
Allocated bytes are deterministic: `GC.GetAllocatedBytesForCurrentThread()`
counts exactly what the measuring thread allocated, and the same code over the
same world allocates the same bytes on a quiet box and a thrashing one. This
is the same reasoning that made bandwidth the quotable number in Parts II–IV.
The module's `CLAUDE.md` has required "no allocations in hot paths" since the
beginning; this is the first committed instrument for the rule.

**The harness** (`GameServer.Tests/Bench/TickAllocationBench.cs`, gated on
`BENCH_TICK=1` like the other benches, never runs in CI):

```
BENCH_TICK=1 dotnet test -c Release --filter FullyQualifiedName~TickAllocationBench \
  --logger "console;verbosity=detailed"
```

Same rig and entry points as `TickBreakdownBench` (50/200/500 viewers on the
disc placement, 15 Hz uniform, AOI radius 50), with two differences: every
fourth viewer also sends an attack input per tick, so the combat branch — the
path #249's interned rejection constant lives on — is measured rather than
assumed; and each arm is wrapped in a per-iteration allocation delta, so the
report separates mean bytes, zero-allocation iteration count, and the largest
single iteration. `BENCH_ALLOC_WARMUP=<ticks>` overrides the warm-up, which is
the tool that separates ramp allocation from steady-state allocation.

**Steady state (warm-up 10 000 ticks, 2 000 measured iterations per arm):**

| phase | 50 viewers | 200 viewers | 500 viewers |
|---|---|---|---|
| TickOnce (whole) | 8.6 B/tick | 6.2 B/tick | 6.2 B/tick |
| AOI gather (serial) | 0 | 0 | 0 |
| Input drain | 0 | 0 | 0 |
| Input apply (movement + combat, write scope) | 0 | 0 | 0 |
| Enemy AI (RunDue) | 8.6 B/tick | 6.2 B/tick | 6.2 B/tick |
| ApplyStructuralChanges | 0 | 0 | 0 |
| ConnectionManager.CopyTo | 0 | 0 | 0 |
| Encode+frame, run inline (write-task path) | 32 B/frame | 32 B/frame | 32 B/frame |

The whole-tick residue is entirely the enemy AI's wave spawn: 96–144 B on
exactly 134 of 2 000 iterations — one per wave, every 22.5 ticks at 15 Hz —
and zero on the other 1 866. That is the two `enemy-N` id strings a spawn
mints, which is content creation, not tick overhead: a new entity needs a new
identity, and the cost is event-driven, bounded by the wave cadence, and
independent of viewer count.

**Ramp vs steady state.** With the default 600-tick warm-up the whole-tick arm
reads 1 209 B/tick at 200 viewers (max 33 048), all of it in spikes clustered
where the enemy population and player drift push AOI occupancy past each
connection's high-water mark: the per-connection `EntityView[]` regrows (with
the 25 % headroom policy from #249) and never shrinks, so the cost decays to
the zero above as high-waters are reached. That is ramp allocation — paid
during population growth, exactly when #249's headroom already bounds the
re-scans — not a steady-state leak. The two runs are distinguishable only
because the harness lets the warm-up be varied; a single-number benchmark
would have reported either figure as "the" allocation rate.

**The fix: 72 B → 0 B per parallel region.** In the parallel-gather
configuration (`--gather-workers`, engaged at 500+ viewers), every
`ReadAllParallel` — once per broadcast tick — allocated 72 B on the tick
thread, measured by the `ParallelRegionAllocationMicro` arm and bisected to
two sources:

1. **40 B** — `new Exception?[workerCount]` per region for worker-failure
   cells. Now one array per world, allocated at slot capacity and cleared over
   the slots a region uses. Safe to share for the same reason the pool's own
   `_failures` field already is: regions are dispatched by one thread at a
   time.
2. **32 B** — a closure display class allocated by `EnsureStarted`'s loop *on
   the `continue` path*. The C# compiler allocates a closure's display class
   at the entry of the scope declaring the captured variable, not at the
   lambda expression — so the `new Thread(() => WorkerLoop(captured))` that
   runs once per world charged every dispatch that merely checked the slot
   was already started. Thread creation now lives in its own method
   (`StartWorker`), entered only when a thread genuinely starts. The XML doc
   on that method says why it must stay one.

`UpdateComponentsParallel` had both allocations too and is fixed by the same
two changes. After: 0 B/region on both, 2 000 regions per arm. Wire output is
untouched by construction — nothing here is on an encode path — and the
byte-identity suites (`SnapshotByteIdentityTests`,
`TrimmedGatherByteIdentityTests`), the golden vectors, and the full suite all
pass unchanged.

**The remainder that is kept: 32 B/frame on the write path.** The
`EncodeFramePathMicro` arm attributes it exactly: `SnapshotDeltaState.Encode`
is 0 B/call in every mode (delta-unchanged, delta-all-changed, keyframe — the
pools from the stage-4 work hold), and `SnapshotFrameWriter.WriteFrame` is a
flat 32 B/call: the `ByteString` wrapper `UnsafeByteOperations.UnsafeWrap`
creates so the envelope can reference the payload buffer without copying it.
Removing it means hand-writing the envelope's tags and varints, which
`SnapshotFrameWriter`'s own doc rejects as the variant of this optimisation
that puts the wire at risk — and the stake is small: at 200 players × 15 Hz
the write pool produces ~94 KB/s of gen-0 garbage from this, against the
44 280 B/tick (~650 KB/s) the frame writer already removed. The keyframe
figures in the aggregate arm read higher (43–176 B/frame) only while world
density is still shifting — per-connection dictionary growth chasing rising
AOI occupancy — and are ramp, not floor, by the same warm-up test as above.

**Caveats.** The counter is thread-local, so work production runs on other
threads (write tasks, the death drain, Redis publish) is seen only where an
arm runs it inline deliberately — the encode arm exists for exactly that
reason. `metrics` is null, matching `TickBreakdownBench`; `GameMetrics`
records through pre-built `TagList`s and is designed alloc-free, but that is
asserted, not measured here. The JSON snapshot path is not measured — it is
not the production encoding and keeps its allocating serializer by documented
choice. And per Part V's rule: these are allocation figures, not time — they
say nothing about the tick ceiling, which remains blocked on ADR-7.

## Part IX — end-to-end re-run on `develop@c05f715` (2026-09-07)

A full re-run of the Part I/IV sweep against the current head, taken as the
baseline before the 2026-09-07 audit work starts. Same generator, same shape:
dedicated bench server (`GAMESERVER_ENEMIES=false`, capacity 2000, no registry,
TCP), direct join, `cluster` movement, 35 s measure after 8 s settle, ramp 20/s,
**three repeats per level**, levels 50/100/150/200. Host: the same WSL2 developer
workstation as every other part, with Docker Desktop, two k3d clusters, the
compose dev stack and three AI agents building C# alongside — read
[Confounds](#confounds-read-this-before-quoting-any-number) before quoting
anything from the tick columns. Raw results:
[`results/2026-09-07-develop-c05f715/`](../loadtest/results/2026-09-07-develop-c05f715/)
(`proto/` is the run that matters; the top-level files are the JSON arm, see §26).

### 24. Measured (Protobuf, the wire the client speaks)

| players | pass | tick p99 median | tick p99 min..max | tick mean | snap p99 | ack p99 | **KB/s/client** | server CPU / RSS |
|---|---|---|---|---|---|---|---|---|
| 50 | 3/3 | 0.5 ms | 0.5..0.5 ms | 0.06 ms | 69 ms | 68 ms | **15.3** | — |
| 100 | 3/3 | 0.7 ms | 0.7..0.8 ms | 0.11 ms | 71 ms | 69 ms | **30.4** | — |
| 150 | 3/3 | 2.1 ms | 1.9..2.2 ms | 0.20 ms | 72 ms | 70 ms | **45.9** | — |
| 200 | 3/3 | 3.2 ms | 2.8..3.5 ms | 0.35 ms | 76 ms | 73 ms | **61.7** | ~38 % / 48 MiB |

Every level joined all of its players, 0 % of ticks over the 66.67 ms budget,
`achieved_tick_hz` 59.99–60.03 on the 60 Hz critical loop, snapshot cadence a
clean 15 Hz (`snap p50` 66.7 ms at every level). The generator's verdict is
**"CEILING: at least 200 — no level swept failed consistently, sweep higher"**.
Tick is nowhere near binding: p99 at 200 is 5 % of the budget.

### 25. Bandwidth per client is up 34 % since Part IV, and crosses ADR-7's line earlier

Part IV measured **45.9 KB/s per client at 200** on `develop@cb31656`
(2026-08-07). This run reads **61.7 KB/s at 200**, and hits 45.9 at **150**.
Per entity per snapshot that is 21.0 bytes now against 15.7 then — about
+5 bytes per entity — from an identical generator configuration
(`config` blocks of `intern-200.json` and `proto/sweep-direct-proto.json[3]`
differ in nothing but `baseline_entities`, which is new and 0).

The suspect is on the wire schema's own log: `009c31f feat(shared)!: carry
per-entity speed on the snapshot wire` added a `float` per entity
(`wire.proto:202`) after Part IV; a 4-byte float plus its tag is the whole
gap. **This is a correlation from the commit log, not an isolated
measurement** — the honest test is a two-arm run of `cb31656` against
`c05f715` from the same generator, and it has not been run. What is measured
is the consequence: ADR-7's `< 50 KB/s` mobile threshold, which Part IV placed
"above 200 and not yet bracketed", now sits at roughly **160 players on a
worst-case cluster**. Bandwidth remains the binding constraint, and it bit
earlier than the documented number says.

Two things this does not mean. It is not the KCP encryption from ADR-8 — this
run is TCP, plaintext, and the arm is identical to Part IV's. And it is not
tick regression: mean tick at 200 is 0.35 ms against Part IV's 0.3–0.7 ms.

### 26. The first pass measured the wrong wire, and the tool now says which

The first sweep of the day was run without `-encoding` and produced
**274 KB/s per client at 200** — read for an hour as a 6x regression against
Part IV. It was the JSON arm: the generator's default was still `json`, kept
from the days when JSON was the wire. Those results are retained at the top
level of the results directory as the JSON control (compare 248 KB/s at 200 in
Part I's JSON run — consistent, given the extra float), and the generator
now defaults to `proto` and prints `encoding=<arm>` in the summary header.
That run also produced one straddling level — 200 players, 2/3 pass, the
failing run at snapshot p99 425 ms / ack p99 1.2 s with the box under a deploy
— which the median rule correctly kept at 200 and which the Protobuf run did
not reproduce (3/3, snap p99 ≤ 77 ms).

Before that, the very first attempt through the gateway against the stock dev
stack produced no valid level at all, for two reasons that are now in §10's
recipe: the stock map server's 6 spawned enemies trip the not-empty-at-start
validity gate (`-baseline-entities` now declares them), and the gateway admits
10 connections per minute per source IP, so a 50-player level joined 10 and
failed 40. Neither is a server fault; both were the harness meeting a server
that had moved on since the recipe was written.

---

## Part X — the spatial index, revisited and this time kept (2026-09-09)

**Result: a uniform spatial grid now ships, gated on population spread.** It is
**1.9–2.4x faster on the stock 1000x1000 map at 200 players**, up to **3.1x at
1600 entities**, and — the part that matters given Part V — **never slower**,
because the gather takes the plain scan whenever the population is too clustered
for the index to pay. Part V is not withdrawn: it was right about the index it
measured, and it named the conditions under which the answer would change. The one
governing the *implementation* has since been met; the one governing whether the
work was warranted has not — read the next section before quoting anything here.

> **⚠️ Superseded by [Part XI](#part-xi--the-gate-against-clustered-populations-and-the-sort-that-was-the-real-problem-2026-09-10). Do not quote this Part's ratios.**
>
> Two things below did not survive contact with clustered populations and with
> `develop`. **"Never slower" was false as merged**: the gate protected the
> low-occupancy end it was calibrated on, and nothing protected the middle, where
> the index ran 1.3-2.3x *slower* on realistic clustered layouts. And this Part's
> ratio columns **do not reproduce** on develop — `realistic, 400` was published at
> 1.07-1.22x and re-runs at 0.39-0.63x — because `EntityView` was widened after
> these figures were taken and the index was sorting arrays of it.
>
> Part XI fixes the cause (sort an index permutation, not the structs), restores and
> exceeds these margins, and confirms the 96-cell threshold needs no change. The
> method below stands; the numbers are superseded.

> **Not affected by the marching-crowd trap
> ([§8](#8-confounds--read-this-before-quoting-any-number)).** This Part and
> Part XI are in-process xUnit benches — `AoiIndexBench`, `AoiClusteredGateBench` —
> that build an `EcsWorld` in the test process and query fixed positions. They
> never start `loadtest`, never open a socket, and have no movement mode at all.
> The trap is therefore **not** an alternative explanation for this Part's ratios
> failing to reproduce; that remains attributed to `EntityView` widening, strongly
> supported and not isolated, as [Part XI](#part-xi--the-gate-against-clustered-populations-and-the-sort-that-was-the-real-problem-2026-09-10)
> records.

### Why this was rebuilt, which is not the same as why it was justified

**State this before the numbers, because the numbers are persuasive and the provenance
is not.** Part VII's caveat has two clauses: re-measure the index against post-#237
numbers, *"and only if AOI cost resurfaces as a bound."* **The first clause is satisfied
by this Part. The second is not, and has not been.** Nobody measured AOI cost resurfacing
as a bound. This index was rebuilt because the work was assigned, and it was assigned on
the strength of a Big-O argument — which is precisely the reasoning
[Part V](#part-v--the-spatial-index-that-lost-2026-08-14) exists to stop. Four changes in
this sequence have now been commissioned against a term that turned out not to be the
expensive one, and a reader arriving at the 2x figures below should not infer that a
measurement asked for this one.

What makes it safe to ship anyway is not the win, it is **the gate**: below 96 occupied
cells the gather takes the plain scan and builds nothing, so on the densities where the
index does not pay the change is inert rather than negative. An unconditional index would
not have been shippable on this evidence, and the naive version of the gate — measured at
0.82-0.91x, below — was not either.

The honest summary is that this is a scale-readiness change with a measured upside on the
stock map and a measured floor of parity everywhere else, not a response to a bottleneck
anyone observed.

### Why the answer changed

Part V found the scan's cost was not the distance tests but **composing an entity
struct per match**, and that the index made composition *worse*: it held only an
`Entity` handle, so it composed through seven random-access component lookups per
match against a scan that composed from the chunk it was already iterating. Its
closing section listed what would have to be true to revisit, and the second item
was *"a composition path the index can use as cheaply as the scan does"*.

[Part VII](#part-vii--trimmed-aoi-compose-and-int-keyed-delta-state-2026-08-27-issue-237)
(issue #237) supplied it. The gather's product is now `EntityView` — seven fields,
exactly what the snapshot encoder consumes — and that struct is **small enough to
store inside the index**. So the index no longer composes at query time at all: it
composes once per entity during its O(n) rebuild, and a query copies the finished
struct.

The consequence is the one that decides the result. Composition stops being per
match *per viewer* and becomes per entity *per tick*. At 200 viewers averaging 15
matches each that is **3 000 composes replaced by 200** — and the redundancy
across viewers is something the brute-force scan pays too and cannot stop paying.
The first index paid more per match than the scan; this one pays less.

### The measurement

`GameServer.Tests/Bench/AoiIndexBench.cs`, `BENCH_AOI=1`. Both arms run a full
gather — every viewer's AOI query for one tick, through `EcsWorld.ReadAll`, the
path the tick loop takes — back to back inside every round, 120 rounds after 20
warmup, three independent repetitions. **The indexed arm's rebuild is inside the
measured region**: an index that only looks good with its build time excluded is
not an index, it is an accounting error.

Two methodological notes, both of which changed numbers:

- **Arm order alternates per round.** With a fixed order the second arm read
  ~5% faster on rows where *both arms take the same code path* — an ordering bias
  indistinguishable from a small real win, and 5% is the size of several results
  here.
- **This harness is committed**, and states its clock (`Stopwatch`,
  `Stopwatch.Frequency` 1 000 000 000 Hz, high-resolution true). Part V's was not,
  which is what made its absolute microseconds the one figure class the #153 clock
  audit could not trace. Per that audit's standing rule the **ratios** below are
  the quotable figures.

| cell | n | spread | avg matches/query | occupied cells | brute µs | indexed µs | ratio (3 runs) |
|---|---|---|---|---|---|---|---|
| **stock map 1000x1000** | 200 | 1000 | 2.5 | 163 | 152 | 82 | **1.86–2.39x faster** |
| sparse (Part V row 1) | 200 | 1000 | 2.5 | 163 | 524 | 453 | 1.16–2.12x faster |
| realistic (Part V row 2) | 200 | 250 | 21.8 | 33 | 186 | 196 | 0.95–1.00x (gate off) |
| dense (Part V row 3) | 400 | 250 | 42.9 | 36 | 928 | 937 | 0.99–1.05x (gate off) |
| house realistic (disc 175) | 200 | — | 15.4 | 49 | 200 | 203 | 0.96–1.00x (gate off) |
| house realistic (disc 175) | 400 | — | 30.5 | 52 | 833 | 852 | 0.98–1.01x (gate off) |
| realistic, 400 | 400 | 500 | 12.9 | 99 | 727 | 598 | 1.07–1.22x faster* |
| realistic, 800 | 800 | 700 | 12.8 | 193 | 2880 | 1367 | 1.99–2.16x faster |
| realistic, 1600 | 1600 | 1000 | 12.8 | 394 | 10029 | 2705 | **3.71–4.01x faster** |

\* one repetition of this row read 0.63x while the identical configuration in the
calibration sweep below read 1.11–1.26x three times running. That is host noise,
not a property of the row — §8's ±50% swing, visible because this cell sits nearest
the gate threshold. It is left in rather than dropped.

### The gate, and why it is occupancy rather than entity count

The obvious gate — "use the index above N entities" — gets this workload
**backwards**, and Part V's own table is the proof: its dense-400 row loses while
its sparse-200 row wins. Entity count does not predict the result.

What does is how far the population is spread, because a query visits at most a 3x3
neighbourhood and therefore examines roughly `9 / OccupiedCells` of the world. The
calibration sweep varies spread at fixed n, and the crossover lands in the same
place at both entity counts — confirming the count itself does not enter:

| n | 16 cells | 36 | 59–64 | 86–99 | 123–167 | 163–250 |
|---|---|---|---|---|---|---|
| 200 | 1.01x | 1.00x | 1.03x | 1.00x | 1.38–1.50x | 1.88–2.10x |
| 400 | 0.96–1.01x | 0.97–1.00x | 0.99–1.01x | 1.11–1.26x | 1.42–1.61x | 2.13–2.45x |

`SpatialGrid.MinOccupiedCellsToQuery` is therefore **96**, the first round value
clear of the crossover, and it is checked against the statistic the rebuild has
already computed.

**The gate is a performance decision and never a correctness one.** Both paths
return the same entities in the same order — `AoiIndexDifferentialTests` asserts
exactly that, unconditionally — so a wrong answer from the gate costs microseconds
and cannot cost an entity.

One refinement was needed to make the fallback free. Gating *after* a rebuild still
paid for the rebuild, and measured **0.82–0.91x** on the rows that fall back — a
regression at precisely the density the game runs at today. The decision is
therefore carried from the last rebuild and re-probed every 64 gathers (~4 s at
15 Hz), so a falling-back world builds nothing. Those rows now read 0.95–1.06x,
i.e. parity within noise.

### What this means for the server as it runs today

It depends entirely on how far players spread, and both cases are handled:

- **The stock map is 1000x1000 with an AOI radius of 50** (`GameConstants`), so
  200 players spread over it occupy ~163 cells and the index is **on, at ~2x**.
- **The in-house "realistic" density** every other bench in that folder uses — a
  disc of radius 175, the `TickBreakdownBench` placement — occupies ~49 cells, and
  the index is **off, at parity**. Part V's "realistic" 250x250 row is the same
  regime.

So this is not a change that makes the tick unconditionally cheaper; it is one that
makes the AOI gather scale with *area covered* instead of with entity count, and
declines to engage when there is no area to exploit. What it does **not** do is
move the per-server player ceiling, which remains **UNKNOWN** and blocked on a
separate load-generator machine (ADR-7) — the gather is 77–83% of a 200-viewer
tick, but no tick figure from this host bounds anything. *(2026-12-14: a separate-host
bracket for one container shape now exists, load run I1, see the update at the top of
this file; the ceiling is still unknown and this Part's statement is as written.)*

### What was not done

- **`Shared.GameLogic` is untouched.** `AoiLogic.GetNearbyEntities` is still the
  brute-force definition of visibility, and is now also the differential test's
  oracle. That is deliberate: a client has exactly one observer and nothing to
  amortise a per-tick index build against, so an index there is cost with no
  benefit. Client and server continue to agree on visibility semantics because they
  run the same predicate — the index only chooses which entities to test.
- **No incremental maintenance.** The index is rebuilt whole each gather scope, for
  the reason Part V's version gave and which has not changed: positions are written
  from the input handler, the enemy move system and the spawn/reconnect path, and an
  incremental index must intercept all of them forever, including the next one
  someone adds. A missed write does not throw — it leaves an entity in the wrong
  bucket, and the symptom is a player who vanishes from someone else's screen.

---

## Part XI — the gate against clustered populations, and the sort that was the real problem (2026-09-10)

**Result: the gate statistic was not the defect. The index's per-match ordering
cost was.** As merged, the 96-cell occupancy gate admitted the index on realistic
clustered layouts where it ran **2.0-2.4x slower** than the scan it replaced — a
live regression on exactly the population shape an MMO produces. Sorting an index
permutation instead of an array of `EntityView` structs removes the regression:
admitted layouts move from **0.41-0.63x to 0.85-2.25x**, and every layout the gate
refuses would indeed have lost.

**One residual loss survives and is not hidden here.** `4 loose crowds` (118 cells,
19.6 matches per query) reads **0.85-0.89x across three runs** — a reproducible ~14%
loss that the gate still admits, and two neighbouring clustered layouts sit at parity
within noise. That is an order of magnitude better than the 0.41-0.45x it read before
the fix, but it is not the clean "never slower" this Part's first draft claimed, and
the claim has been corrected rather than the number buried.

### What was asked, and why both hypotheses were wrong

[Part X](#part-x--the-spatial-index-revisited-and-this-time-kept-2026-09-09) closed
with a caveat in its own words: the threshold was calibrated on **uniform random**
layouts, and real players clump onto spawns, objectives, boss doors and towns.
Occupancy is the gate's only input and clustering is what moves it, so the gate
could be systematically wrong in the one regime that occurs.

The predicted failure was specific: *k* tight crowds occupy few cells, so occupancy
should read "not worth indexing", while a viewer inside a crowd still only examines
its own crowd — so the index should have been **refused a win**. Measured, that
does not happen. **Not one gate-OFF row wins.** The failure is the opposite one and
was not predicted by anyone: the gate says **ON** for clustered layouts where the
index is far slower, because clustering drives *matches per query* up, and matches
are what the index was paying too much for.

That is worth stating plainly because it is the second time in this sequence that
an AOI change was reasoned about correctly and still aimed at the wrong term.

### Layouts

Hotspot populations on the stock 1000x1000 map, AOI radius 50: *k* gathering points
holding most of the players, Gaussian-scattered with standard deviation sigma, the
remainder roaming uniformly. Sigma is quoted against the AOI radius — sigma 25 is a
crowd tighter than one AOI (a boss door), sigma 100 a loose gathering several AOIs
across (a town square). Uniform layouts are measured **in the same harness** rather
than compared across harnesses to Part X, which turned out to matter (below).

Same discipline as Part V and Part X: full gather per arm, rebuild inside the
measured region, alternating arm order, `Stopwatch` only, 100 rounds after 20
warmup, three repetitions, ratios quotable. The indexed arm runs with the gate
**forced open**, because the question is what the gate gives up.

**The pre-fix arm is a verbatim replica living in the bench**, following Part VII's
precedent — its `LegacyStringKeyedDeltaState` is the encoder it replaced, kept in the
bench file so the A arm is the code that actually ran and production carries nothing
that exists only for a benchmark. An earlier revision of this work flipped a mutable
static inside `SpatialGrid` instead; that is gone, and the grid now has exactly one
ordering strategy. The replica copies the cell maths, the counting sort, the
neighbourhood walk, the full-sweep fallback and the inclusive predicate unchanged, and
**the bench asserts it returns what the scan returns, in the same order, on every
layout before taking a single timing** — an arm that is fast because it is wrong would
invalidate the whole comparison. It rebuilds from a pre-composed array rather than
from chunk spans, so it does slightly *less* work than the code it stands in for and
the penalty it reports is a **lower bound**.

**The two pairs are measured separately, and that is a result in itself.** Running all
three arms interleaved in one round changed both ratios materially — the
uniform-full-map row read 1.76-1.91x as a pair and **1.12x** with a third arm added,
because three working sets evict each other where two do not and the index arms carry
more state than the scan. Each pair therefore runs on its own. Anyone extending this
bench with a fourth arm should expect the same distortion and re-pair rather than
add.

### The measurement, both ordering strategies

`GameServer.Tests/Bench/AoiClusteredGateBench.cs`, `BENCH_AOI=1`.

| layout | cells | gate | match/q | cand. frac | struct sort (replica) | **permutation (shipped)** |
|---|---|---|---|---|---|---|
| 2 tight crowds (400) | 44 | OFF | 110.3 | 0.395 | 0.13-0.15x | 0.36-0.38x* |
| 2 tight crowds (800) | 61 | OFF | 229.2 | 0.402 | 0.14x | 0.40x |
| 4 tight crowds | 60 | OFF | 55.3 | 0.201 | 0.19-0.21x | 0.50-0.56x |
| 8 tight crowds | 67 | OFF | 38.6 | 0.169 | 0.25-0.26x | 0.61-0.65x |
| uniform, spread 250 | 36 | OFF | 43.7 | 0.262 | 0.23-0.24x | 0.54-0.58x |
| uniform, spread 350 | 62 | OFF | 23.7 | 0.148 | 0.35-0.38x | 0.75-0.81x |
| 16 tight crowds | 105 | ON | 18.9 | 0.078 | **0.44-0.49x** | 0.92-1.00x |
| 4 loose crowds | 118 | ON | 19.6 | 0.108 | **0.41-0.45x** | **0.85-0.89x** |
| 8 loose crowds | 133 | ON | 14.7 | 0.086 | **0.52-0.55x** | 1.01-1.15x |
| 4 crowds + 30% roaming | 157 | ON | 15.6 | 0.081 | **0.47-0.51x** | 0.92-1.01x |
| 8 crowds + 30% roaming | 169 | ON | 14.1 | 0.075 | **0.51-0.54x** | 0.99-1.07x |
| 8 crowds + 50% roaming | 196 | ON | 10.5 | 0.055 | **0.65-0.68x** | 1.13-1.25x |
| 8 very loose crowds | 209 | ON | 6.4 | 0.039 | 1.04-1.11x | 1.45-1.52x |
| uniform, spread 500 | 99 | ON | 12.6 | 0.081 | **0.60-0.63x** | 1.07-1.24x |
| uniform, spread 700 | 170 | ON | 7.1 | 0.044 | 0.96-0.99x | 1.27-1.31x |
| uniform, full map (400) | 262 | ON | 4.0 | 0.024 | 1.37-1.51x | 1.52-1.75x |
| uniform, full map (200) | 160 | ON | 2.5 | 0.026 | 1.34-1.45x | 1.74-1.98x |
| uniform, full map (800) | 340 | ON | 7.0 | 0.023 | 1.69-1.70x | 2.20-2.25x |

Bold in the struct-sort column marks the defect: **six gate-ON layouts where the
merged index was 1.5-2.4x slower than the scan it replaced**, five of them clustered
and one uniform. Bold in the shipped column marks the one that is still, mildly,
below parity.

Figures are the range over three independent runs of the whole bench, not three
repetitions inside one run, because the run-to-run spread turned out to be wider than
the within-run spread on the near-parity rows — 4 loose crowds read 0.86-0.89 in one
run and 0.85-0.86 in another, and `8 loose crowds` moved 1.01-1.15.

\* one repetition of that row read 0.84x against 0.36/0.38 in the other two. Host
noise (§8); the row is a clear loss either way and is refused by the gate.

### What the sort was costing

The index discovers matches cell-major and must emit them scan-major, so it sorts
each query's matches back into scan order. That sort was over an **array of
`EntityView`** — a wide struct carrying two object references and seven value
fields — so every swap copied the whole thing, with write barriers for the
references. It now sorts an `int` permutation and gathers once at the end: 4 bytes
per swap, each view touched exactly once.

The effect is large and it is concentrated exactly where it hurts, because sort cost
grows with matches per query and **matches per query is what clustering raises**.
Crowded layouts improve by 2.2-3.1x, sparse ones by 1.1-1.3x. This is a per-match
cost, and per-match cost is precisely what the brute-force scan does not pay — which
is why it, and not the gate, decided whether the index was worth anything on a
crowded map.

### Part X's margins do not reproduce, and this is why

Re-running Part X's own harness unchanged on `develop` gives materially worse
numbers than Part X published:

| Part X row | Part X published | re-run on develop (struct sort) |
|---|---|---|
| realistic, 400 (99 cells) | 1.07-1.22x | **0.39-0.63x** |
| realistic, 800 (193 cells) | 1.99-2.16x | 0.91-1.05x |
| realistic, 1600 (394 cells) | 3.71-4.01x | 1.64-1.76x |
| calib n=400 spread=500 | 1.11-1.26x | 0.53-0.55x |
| calib n=400 spread=700 | 1.42-1.61x | 0.86-0.93x |
| stock map, 200 | 1.86-2.39x | 1.63-1.69x |

Between the two measurements, `29aa8d9` added `FacingBrad` and `Action` to
`EntityView`, widening by 8 bytes the struct the sort was moving. That is a direct
mechanism for a sort-bound cost to grow, and the permutation sort — which makes the
sort insensitive to the struct's width — recovers and exceeds the original figures.
**The attribution is strongly supported but not isolated**: no A/B across that commit
is possible, because Part X's harness postdates it. Other develop changes could
contribute.

Two consequences, both stated rather than quietly fixed:

- **Part X's ratio columns should be read as superseded by this Part**, not as a
  second opinion. They were correct for the code and the struct that existed when
  they were taken.
- **Part X's headline claim "never slower" was false as merged.** The gate protected
  the low-occupancy end, which is what it was calibrated to do, and nothing protected
  the middle. The claim is true again with the permutation sort, and now on clustered
  layouts as well as uniform ones — but it was wrong in between, and a reader who
  deployed on that basis would have been misled.

This also settles a loose end Part X flagged as noise. Its `realistic, 400` row read
`0.63x 1.19x 1.22x` and the 0.63 was dismissed as host variance. It was not: that
configuration genuinely loses under the struct sort, and the re-run reads
0.39-0.63x consistently. The anomalous repetitions were the other two.

### The recommendation, and what stays

**Ship the permutation sort. Keep `MinOccupiedCellsToQuery = 96` — with one honest
caveat that the first draft of this Part did not have.**

The refusals are right: 62 cells reads 0.75-0.81x and is refused, 99 cells reads
1.07-1.24x and is admitted, so the crossover does sit near the threshold. But the gate
still admits **one reproducible small loss** — `4 loose crowds`, 118 cells, at
0.85-0.89x — and two more layouts at parity within noise (`16 tight crowds` 105 cells,
`4 crowds + 30% roaming` 157 cells). The claim "every admitted layout wins" was made
before the run-to-run spread was characterised and **is not supported**.

Two things follow, and both are the owner's call rather than settled here:

- **Occupancy cannot fix this by moving the threshold**, because it orders these rows
  wrongly. 105 cells reads 0.92-1.00x while 118 cells reads 0.85-0.89x — the *lower*
  occupancy is the *better* layout, so no threshold separates them. Excluding the loss
  means raising the gate to ~128, which also excludes two layouts that are fine.
- **`EstimateCandidateFraction` does separate them**: the loss sits at 0.108, the
  highest of any admitted layout, while everything that wins is at 0.086 or below. A
  threshold of ~0.09 would admit exactly the winners.

The residual is ~14% on one modelled layout, against the 2.0-2.4x regression this Part
removes, so it does not block the fix. It is recorded rather than tuned away because
tuning a threshold against three modelled layouts is how a gate ends up calibrated on
the wrong distribution — which is the mistake this Part exists to correct.

**Occupancy stays the gate statistic.** A replacement was implemented and measured —
`SpatialGrid.EstimateCandidateFraction`, the mean fraction of the population a query
must examine, from the cell histogram — and it is the better predictor on paper:
monotone across both layout families, where occupancy is not (160 cells wins at
2.04-2.31x while 157 cells wins at only 1.10-1.14x, and under the struct sort
occupancy could not separate the families at all). It is **not adopted here**, on cost:
computing it takes nine dictionary probes per occupied cell per rebuild, which is real
work on the tick thread, and the decision it would improve is worth ~14% on one
modelled layout. That trade could reasonably go the other way once there is telemetry
to calibrate against — it is the one statistic measured that gets every row in this
Part right. It stays in the code as a benchmark diagnostic so the next person to
suspect the gate can measure instead of arguing.

### What was not done

- **The probe interval is still reasoned rather than measured.** 64 gathers (~4 s at
  15 Hz) is chosen so a falling-back world wastes under 2% of the gather on
  re-probing. Both directions of being wrong cost microseconds, so this remains a low
  priority, but it is not a measurement.
- **No layout was taken from a real session.** These are hotspot models chosen to
  resemble play — a handful of gathering points, most players at one of them, a
  roaming tail. They are not telemetry, and the day this game has real position
  telemetry, the crossover should be re-measured against it rather than against this.
- **Nothing about the per-server player ceiling changes.** It remains **UNKNOWN**
  and blocked on a separate load-generator machine (ADR-7). *(2026-12-14: a
  separate-host bracket for one container shape now exists, load run I1, see the update
  at the top of this file; the ceiling is still unknown.)*

## Part XII — can a frame reach the decode step out of order? (2026-09-10, ADR-22)

**Question.** ADR-22's transport-crypto model uses the AEAD nonce as a monotonic sequence
number and rejects any nonce at or below the highest seen. That is replay protection and
nonce-reuse prevention in one mechanism — but it is only safe if frames cannot legitimately
arrive out of order. If they can, it needs a sliding window, and a window has its own bugs,
every one of which is a security bug. The ADR left this open **to be measured rather than
assumed**. This is the measurement.

### Method

A probe (`GameServer/Observability/FrameOrderProbe.cs`) records, per connection, whether
each input frame's tick is greater than the highest already seen. It is driven from the
input dispatch inside `Connection.ReadLoopAsync`'s handler, which is awaited inline — one
frame is decoded, dispatched and completed before the next is read — so **the order it sees
is the order bytes arrived on that connection's stream**, which is the order a decrypt step
would see. Client input ticks are strictly increasing by construction, so any frame not
greater than the highest seen arrived out of order, duplicated, or replayed.

Impairment is real, not simulated: `tc netem` on loopback, **filtered to the game port
only** (`prio` qdisc + a `u32 dport` filter) so the metrics endpoint stays clean — a
whole-interface qdisc also delays `/status` and makes the harness unusable.

> **It deliberately does not read the existing `stale_tick` counter.** That check
> (`input.Tick <= cursor.LastInputTick`) runs in the tick loop, two queues downstream of the
> socket: the per-connection ingest coalescer and the world-wide pending list. Worse, the
> coalescer **silently absorbs** an out-of-order movement input (`EcsWorld.PushInput`
> returns `Coalesced`) so it never reaches that check at all. `stale_tick` reports
> post-queue order and cannot answer this question.

### Results — 22,374 input frames, zero reordering

| Condition | Transport | Impairment | Frames | Inversions | Duplicates | Fwd gaps |
|---|---|---|---:|---:|---:|---:|
| clean | TCP | none | 2032 | **0** | 0 | 0 |
| clean | KCP | none | 1248 | **0** | 0 | 0 |
| reorder | TCP | `delay 10ms reorder 30% 50%` | 1248 | **0** | 0 | 0 |
| reorder | KCP | `delay 10ms reorder 30% 50%` | 1254 | **0** | 0 | 0 |
| loss | TCP | `loss 10%` | 1254 | **0** | 0 | 0 |
| loss | KCP | `loss 10%` | 1254 | **0** | 0 | 0 |
| hostile | TCP | `delay 15ms reorder 25% 50% loss 8% duplicate 5%` | 1524 | **0** | 0 | 0 |
| hostile | KCP | same | 1518 | **0** | 0 | 0 |
| hostile, 20 players | KCP | same | 9850 | **0** | 0 | 0 |
| reconnect | TCP | none | 1192 | **0** | 0 | 0 |

**Zero inversions and zero duplicates in every condition, on both transports.** Note the
`duplicate 5%` rows in particular: duplicated datagrams did not become duplicated frames,
because both stacks discard them below the decode.

Why, structurally: TCP is a bare `NetworkStream`, in-order by construction. KCP runs in
**stream mode** on both sides (`tuneSession` in Go, `KcpTuning.Apply` in C#), and the C#
side is a vendored port of kcp-go whose `Kcp.MoveRcvBufToQueue` releases a segment only when
`seg.Sn == _rcvNxt`, with `ParseData` dropping duplicates and out-of-window segments. Above
that, exactly one read loop owns each connection.

### Reconnect: the crypto layer is unaffected, the simulation layer is not

Same accounts reconnecting inside the 30s entity hold (`loadtest -run-id` fixes the ids so
the same accounts come back):

```
after 1st session:  frames=596   inversions=0  |  stale_tick=0
after RECONNECT  :  frames=1192  inversions=0  |  stale_tick=596
```

**Every one of the second session's 596 input frames was rejected as `stale_tick`**, while
the frame-order probe stayed at zero. The two layers behave differently on purpose:

- The **crypto counter would be per session**, and a reconnect is a brand-new `Connection`
  with fresh read state — the counter resets together with the session key it belongs to.
  A strict monotonic rule is therefore safe across reconnect.
- The **simulation counter is per entity**, and the entity survives the hold with its
  `LastInputTick` intact. A client that restarts its own input tick has *all* of its input
  refused until it climbs past the pre-disconnect value.

> ⚠️ **That second bullet was a live bug, and it is fixed in this change.** It is not a
> crypto issue; the measurement merely walked into it.

#### The reconnect bug this measurement found, and its fix

The shipped client **is** affected, on one path. `NetworkBootstrap._inputTick` is only ever
incremented and never reset, so an in-process reconnect (the `ReconnectPolicy` path, e.g. a
dropped connection) keeps climbing and is fine. But a **process restart or scene reload**
builds a new bootstrap with `_inputTick = 0` — i.e. exactly the "crashed and came straight
back" case — and nothing on the server cleared the entity's cursor on reattach.

Cost, measured: a 5s session reached tick 88, and the reconnecting session had its **first
88 frames refused** before anything moved. **The freeze lasts as long as the previous
session did**, so ten minutes of play meant ten minutes of a player who could not move —
capped only by the 30s hold, since after that the entity is gone and the cursor with it.

**Fix:** clear the whole `InputCursor` when reattaching an entity to a new connection. Every
field in it is per-session client bookkeeping — the tick, the held direction, and
`LastMoveTick`, whose staleness would otherwise size the first step of the new session by
how long the player was away. The rule is the same one this ADR settles for the crypto
counter: **the counter's scope must follow the session, not the entity.**

It opens no replay hole. The monotonic check exists to reject stale input *within* a
session; a new session needs a fresh single-use join token, input stays monotonic inside it,
and replaying one's own old movement gains nothing because the server integrates position
from its own speed stat rather than trusting the client.

Same harness, before and after:

| | `stale_tick` before | after |
|---|---:|---:|
| 1 player, 5s session then reconnect | 88 of 88 | **0** |
| 4 players, 8s session then reconnect | 596 of 596 | **0** |

> **One residual, recorded rather than hidden.** Inputs from the old session that are still
> queued when the socket closes drain *after* the reattach reset and re-advance the cursor,
> so a very fast reconnect can still refuse a short burst — 2 frames in a test that
> disconnected mid-send. It is bounded by one drain window, self-corrects within a tick or
> two, and is a different mechanism (queued-input lifetime, not cursor scope). Fixing it
> means purging a user's pending inputs on reattach, which touches the ingest hot path;
> that is a separate decision and has not been made here.

##### What the reset does to the client's reconciliation anchor

`LastInputTick` is what the server puts on the wire as `ack_tick`, so clearing it means the
first snapshot after a reattach acks **0** — until the new session's first input is accepted,
one round trip later. That is the half of this fix that lives in the client, and it was
checked in `com.cuvara.netcode` rather than assumed. Four independent reasons it is safe,
all of them already in the shipped client:

1. **The client zeroes its own anchor on every join.** `GameSessionClient.JoinAsync` sets
   `AckTick = 0L` (and `ServerTick = 0L`, `_resolver.Reset()`) as part of joining. A server
   that acks 0 at that moment is agreeing with the client, not contradicting it.
2. **The client's anchor is monotonic, with a comment naming this exact hazard.**
   `if (resolved.AckTick > AckTick)` — *"a snapshot that omits ack_tick carries zero and must
   never lower it."* So even where the client's own counter kept climbing (an in-process
   reconnect), an ack of 0 cannot drag the anchor backwards.
3. **`ack_tick` does not move the player.** In `LocalMovePredictor.Reconcile` it is used only
   by `DropAcknowledged`, which retires pending inputs with `Tick <= ackTick`; the positional
   correction comes from the snapshot's own tick via the history buffer, not from `ack_tick`.
   `DropAcknowledged(0)` therefore retires nothing and moves nothing — no snap, no
   rubber-band. The cost is that up to one round trip of pending inputs is held one snapshot
   longer than necessary, and the next ack retires all of them at once.
4. **Holding them cannot overflow.** The pending ring is `Capacity = 128` — about 8.5s at
   15Hz — and overflow is counted in `DroppedInputs` rather than absorbed. One extra round
   trip is two orders of magnitude clear of it.

Which path the predictor takes depends on the reconnect kind, and both are benign. A fresh
process has an unseeded predictor, so its first `Reconcile` takes the `!_seeded` branch and
adopts the authoritative position outright — the ordinary join path, unchanged by this fix.
An in-process reconnect keeps a seeded predictor and its pending inputs; those survive the
zero ack by (3) and are retired by the first real ack. `AckLatencyEstimator.RecordAck` early-
returns on `ackTick <= 0`, so the latency estimate is not poisoned by the gap either.

### Conclusion for ADR-22 — quotable

> **A sliding window is not required. Use the strict counter — and make the assumption it
> rests on explicit and observable.**
>
> Measured across 22,374 input frames on both transports, including 30% packet reordering,
> 10% loss and 5% duplication injected with `tc netem`: **zero out-of-order frames, zero
> duplicates.** Neither transport can present a reordered frame to the decode step —
> TCP by construction, KCP because both implementations run in stream mode and gate
> delivery on the next expected sequence number — and exactly one read loop owns each
> connection, so there is no concurrency at the decode layer to reintroduce it.
>
> The strict counter is also the **safer failure mode**, which is the argument that
> survives even if the measurement is someday wrong. If a strict counter is wrong, the
> session breaks loudly: a legitimate frame is refused and the client notices immediately.
> If a window is wrong, it accepts a frame it should have refused, and that is a silent
> replay. Given a choice between a mechanism that fails loudly and one that fails silently,
> in a layer whose entire job is to refuse things, take the loud one.
>
> **Three conditions attach**, because the guarantee is inherited rather than owned:
>
> 1. **The ordering assumption must be asserted, not assumed.** `ITransportConnection`
>    already documents "reliable, ordered byte stream"; the crypto layer must refuse to
>    operate on a transport that does not declare it, so adding an unordered transport
>    (QUIC datagrams, a raw-UDP fast path) fails closed instead of silently reusing nonces.
> 2. **Rejections must be counted, not merely performed.** A counter that silently drops
>    out-of-order frames turns a transport regression into an unexplained disconnect. The
>    `frame_order_*` fields on `/status` exist for this and read zero today.
> 3. **The stated rule is incomplete on the forward side.** "Reject nonce ≤ highest seen"
>    says nothing about a *large forward jump*, which burns nonce space and forces an early
>    rekey. The exposure is limited — a forged frame cannot advance the counter because it
>    will not authenticate, so only the genuine peer can do this, and only to itself — but
>    the rule should still bound the forward gap it accepts rather than leave it unstated.
>
> The KCP ordering guarantee this rests on is, on the C# side, **a hand-port rather than a
> library**: roughly ten lines in `Kcp.MoveRcvBufToQueue`. That is correct today and is
> covered by the measurement above, but it is a local invariant, not a third-party one,
> which is precisely why conditions 1 and 2 are not optional.

---

## Part XIII — the pre-importance baseline, and a harness that had been grading against the wrong number (2026-09-18)

Taken on `develop@3378bc9` as the control for importance-driven replication work.
Raw results: [`loadtest/results/2026-09-18-develop-3378bc9/`](../loadtest/results/2026-09-18-develop-3378bc9/).

Dedicated bench server, Release build run directly rather than through a container:
`GAMESERVER_ENEMIES=false`, capacity 2000, no registry, TCP, sealed off, `SIM 60/15/5`.
`-join direct`, `-encoding proto`, 4 levels x 3 repeats per movement mode, 35 s measure
after 8 s settle, ramp 20/s, `-cooldown 40s` between levels (it has to exceed the 30 s
entity hold, or the next level starts against a world still holding the previous level's
disconnected players and the validity gate trips).

### 30. The harness was grading against a budget four times too generous

Before any number below can be read, the instrument had to be fixed. One package constant,
`TickBudget = 1/15s = 66.67ms`, served two independent rates:

- `gameserver_tick_duration_seconds` times a **base** tick, which runs at
  `SIM_CRITICAL_HZ`. At the 60 Hz default the budget is **16.67 ms**. A server spending
  40 ms per base tick — 2.4x over — was reported as comfortably passing, and the header
  printed `tick budget 66.67ms @ 15Hz` for a server that had not run at 15 Hz since the
  default changed. Part VI recorded this on 2026-08-15 and nothing acted on it.
- Narrowing that constant to 1/60 would have introduced a louder defect, because the same
  number also bounded **snapshot cadence**, which is governed by `SIM_WORLD_HZ` —
  replication is gated to the world group (ADR-13 decision 7). Every level in every sweep
  would then have failed for delivering snapshots every 66.7 ms, which is exactly when they
  are supposed to arrive. **The fix is two numbers, not a corrected one.**

Both are now read off the game server's own `/status` at the start of each run and recorded
in the result (`tick_budget_sec`, `snapshot_period_sec`, `sim_critical_hz`, `sim_world_hz`,
`rates_source`). `Evaluate` reads them off the Result rather than a constant, so a sweep
loaded from disk evaluates to the verdict it had when it was taken, and the 12 archived
result files that predate the fields still evaluate exactly as they always did. A run that
could not reach `/status` says `rates from ASSUMED (...)` in its header.

**Every tick verdict in Parts I–XII was taken against the old constant.** Their bandwidth
figures stand; their tick verdicts at any configuration other than single-rate do not.

### 31. Measured — `cluster` (worst case: every entity in every other entity's AOI)

| players | pass | tick p99 median | tick p99 min..max | **KB/s/client** | B/entity/snapshot |
|---|---|---|---|---|---|
| 50 | 3/3 | 0.5 ms | 0.5..0.5 | **18.7** | 24.92 |
| 100 | 3/3 | 0.9 ms | 0.9..1.7 | **37.1** | 24.77 |
| 150 | 3/3 | 2.4 ms | 2.4..2.5 | **56.0** | 24.87 |
| 200 | 3/3 | 4.5 ms | 3.3..5.8 | **75.0** | 25.00 |

### 32. Measured — `spread` (players dispersed over the map)

| players | pass | tick p99 median | tick p99 min..max | **KB/s/client** |
|---|---|---|---|---|
| 50 | 3/3 | 0.5 ms | 0.5..0.5 | **10.7** |
| 100 | 3/3 | 0.7 ms | 0.6..1.5 | **20.2** |
| 150 | 3/3 | 2.1 ms | 2.0..2.5 | **28.6** |
| 200 | 3/3 | 4.0 ms | 2.5..4.7 | **36.3** |

24 of 24 runs valid, 24 of 24 passing. Ceiling: **at least 200** in both modes, unchanged
from Part IX — but now measured against the real 16.67 ms base-tick budget, at which
200 players in the worst case consumes **27 %** of it rather than the 5 % the old constant
implied.

### 33. Bytes per entity are flat, so downlink is exactly linear in AOI population

24.77–25.00 B/entity/snapshot across a 4x population range in `cluster`, where every entity
is in every AOI so the world population *is* the AOI population. That gives a model with no
fitted terms:

```
KB/s per client  =  AOI population  x  24.9 B  x  SIM_WORLD_HZ / 1000
```

At 200 players: `200 x 24.9 x 15 = 74.7`, measured **75.0** — 0.4 % out.

Three factors, and every possible saving has to come out of one of them. Nothing else on the
server moves this number.

The `spread` column is **half** the `cluster` column at 200 players (36.3 against 75.0),
which is the same model with a smaller first term rather than a different effect.

### 34. Bandwidth is up 19 % since Part IX, and the wire schema explains it

| | Part IV (2026-08-07) | Part IX (2026-09-07) | this run |
|---|---|---|---|
| B/entity/snapshot | 15.7 | 21.0 | **24.9** |

`29aa8d9 feat(wire): per-entity facing and action state` is reachable from `3378bc9` and not
from Part IX's `c05f715`, and `SnapshotByteIdentityTests` records its digests being
rebaselined for `facing_brad` and `action` on 2026-09-09 — two days after Part IX was
measured. A `facing_brad` varint (tag + 1–3 bytes) plus an `action` varint (tag + 1) is the
whole +3.9 B gap.

**This is a correlation from the commit log with a mechanism that fits, not an isolated
measurement** — the same standing Part IX gave its own +34 %. The honest test is a two-arm
run of `c05f715` against `3378bc9` from one generator, and it has not been done.

What is measured is the consequence. ADR-7's `< 50 KB/s` mobile threshold now sits at
roughly **134 players** on a worst-case cluster (`50000 / (24.9 x 15)`), against the ~160
Part IX reported. On `spread` it sits above 270 and the server is inside budget at 200.

### 35. What importance-driven replication intervals would save, measured before building them

`GameServer.Tests/Bench/ImportanceIntervalBench.cs` runs the **real** `SnapshotDeltaState`
twice over one synthetic population — once as today, once with the candidate set filtered by
a distance- and type-tiered interval policy. No production code changes; the policy lives in
the bench. A deferred entity is **substituted with its last-sent values, never removed** from
the gathered span: removing it would make the encoder conclude it left the AOI and emit a
despawn, which is both wrong and more expensive than the update it was skipping.

| shape | population | B/ent/snap today | tiered | **saving** | staleness max | tier mix 1/2/4 |
|---|---|---|---|---|---|---|
| cluster | 200 | 31.32 | 31.32 | **0.0 %** | 0 | 100/0/0 |
| spread | 200 | 31.23 | 21.77 | **30.3 %** | 1 tick | 36/64/0 |
| realistic | 360 | 14.56 | 8.10 | **44.4 %** | 3 ticks | 13/30/57 |
| realistic | 720 | 14.65 | 7.86 | **46.3 %** | 3 ticks | 12/32/56 |

Only within-bench ratios are quotable: the bench divides message bytes by AOI observations
and §31 divides client receive bytes by world entities, so the absolute columns are not the
same statistic.

**`cluster` is 0.0 %, and that is the headline.** 200 players standing on each other are all
near players, all tier 1; no weighting demotes any of them. **The shape that defines the
published ceiling is the one shape an interval policy cannot improve.**

**`realistic` is 44–46 %** at a bounded cost of 3 world ticks (200 ms) of staleness. Note its
arm-A column is 14.6 B/entity against cluster's 31.3: two mobs in three stand still, and an
idle entity is **already free** because the delta encoder omits anything unchanged. Roughly
half of what looks like an importance win is delta suppression that already ships; the
tiering halves what is left.

`realistic` is a guess. This server's enemy AI is `Scaffolding/` — 30 mobs walking to the
origin — so no measurement of this game's real population exists or can exist yet. The
tier thresholds are one proposal.

### 36. The conclusion the numbers force

- **Where bandwidth binds, tiering does nothing.** Worst-case density is 75.0 KB/s and 0.0 %.
- **Where tiering works, bandwidth does not bind.** `spread` is 36.3 KB/s at 200 players,
  already inside ADR-7's budget before any change.
- **The competing lever is bigger, already shipped, and free of staleness.**
  `GAMESERVER_AOI_RADIUS` (Part XII's companion change) is a square law: 50 to 35 cuts the
  population term by 51 %, with no scheduler, no per-connection state and no deferral.
- **The untested lever is bigger still.** Of 24.9 B/entity, `hp`, `max_hp`, `speed` and
  `type` are re-sent on every emission and change on none of them — roughly 11 B, or **44 %**,
  on every entity in every population shape. That is an estimate from the schema, not a
  measurement, and it is cheap to measure: count the bytes of unchanged fields in the
  encoder without touching the wire.

None of this says importance-driven replication is wrong. It says the case for it cannot be
made from the bandwidth figure this document publishes, and that the work it justifies
should be sequenced behind the two cheaper levers.

---

## Part XIV — what importance-driven replication actually costs and saves (2026-09-18)

The A/B the previous part was taken as a control for. Same bench server, same generator,
same protocol: 200 players, 3 repeats per arm, `-join direct -encoding proto`, TCP, 35 s
measure after 8 s settle, `cooldown 40s`. Raw results:
[`loadtest/results/2026-09-18-importance/`](../loadtest/results/2026-09-18-importance/).

Two arms, one binary, one env var pair apart:

```
control:  GAMESERVER_IMPORTANCE=legacy    GAMESERVER_REPLICATION_SCHEDULE=off
tiered:   GAMESERVER_IMPORTANCE=balanced  GAMESERVER_REPLICATION_SCHEDULE=tiered
```

### 37. The instrument was inert on the first attempt, and every test said it was fine

The first run of this sweep reported `snapshot_deferred_by_interval = 0` on the tiered arm,
with the banner and `/status` both printing the right bands. The schedule was converting
configured milliseconds into **world** ticks and comparing them against
`TickLoop.CurrentTick`, which advances at the **critical** rate — four times faster at
60/15. `tick - lastSent >= 2` was true every time, so every entity was due on every
snapshot and the feature did nothing.

**All fourteen unit tests passed**, because every one of them fed the encoder a counter that
advanced by 1 per snapshot: the exact assumption the production path breaks. So did an
in-process probe, which deferred nearly twenty thousand entities from the same population
shape. Two probes of one mechanism disagreeing is what exposed it; the number that was
right was the one read off a running server.

This is recorded here rather than only in the changelog because the failure shape is the
point: **a rate conversion is only checkable against the clock the consumer actually
reads**, and no amount of unit testing a converter finds a consumer reading a different
clock.

### 38. Measured

| arm | KB/s/client | tick p99 | snapshot interval p99 | ack p99 | snapshots received |
|---|---|---|---|---|---|
| control · cluster | **80.9** | 7.38 ms | 79.1 ms | 73.2 ms | 100.1 % |
| tiered · cluster | **42.6** | 4.56 ms | 76.1 ms | 71.0 ms | 100.0 % |
| control · spread | **39.4** | 5.27 ms | 74.0 ms | 69.8 ms | 100.1 % |
| tiered · spread | **20.8** | 3.96 ms | 73.7 ms | 68.8 ms | 100.0 % |

```
cluster   80.9 -> 42.6 KB/s   -47.3 %
spread    39.4 -> 20.8 KB/s   -47.2 %
```

12 of 12 runs valid and passing in both arms.

### 39. The cost is per-entity staleness, and it is NOT snapshot cadence

Snapshot interval p99 is **unchanged** — 76.1 ms against 79.1 on cluster, 73.7 against 74.0
on spread, all within run-to-run noise and all a clean 15 Hz. Ack latency likewise. The
schedule does not skip snapshots; it omits entities from snapshots that ship anyway, so a
client's clock, its interpolation buffer and its reconciliation anchor see exactly what they
saw before.

What does change is how stale one entity may be, and the server reports it:
`snapshot_max_state_age` read **4 base ticks** — one snapshot period, 66.7 ms — on both
tiered arms. Not four snapshot periods: an entity in the 133 ms band is deferred once, at
age 4, and is due at 8.

### 40. Read this before quoting the 47 %

**The shipped `balanced` profile puts a merely-moving player in the 133 ms band.** Its score
is distance 2 + type 3 = 5, under the 8 threshold that buys every-tick treatment, so
**player positions replicate at 7.5 Hz rather than 15 Hz** unless the player's health or
action changed — and those are edges, which are never deferred.

That is where most of the 47 % comes from, and it is a **visual-quality decision**, not a
technical detail. The client's interpolation buffer is 100 ms with 50 ms of extrapolation,
so a 133 ms gap sits at its edge; the netcode `ImportanceIntervalProbe` shows the result is
stair-stepping rather than freezing, but it shows it for distant mobs, not for the player
two metres away.

Putting players back on every tick costs **the entire saving** on both measured shapes —
see §44, which sweeps it. The correct value is `GAMESERVER_IMPORTANCE_W_TYPE=7`, not the 6
this section first named: at 6 a player still scores under 8 at every distance and nothing
changes.

### 41. Bandwidth is 8 % higher than Part XIII measured, and `action_seq` is why

Part XIII's control read 75.0 KB/s on cluster and 36.3 on spread, against 80.9 and 39.4
here. It was taken on `develop@3378bc9`, before `action_seq` (#365) merged; a `uint32`
varint plus its tag on every entity of every snapshot is the whole gap. Consistent with
Part XIII §34's own finding that `facing_brad` and `action` cost ~3.9 B/entity: this is the
third such field and costs about 2.

### 42. The in-process bench agrees, and did not until it was made to run the shipped policy

`ImportanceIntervalBench` carried a **hand-written** interval policy, which gave a near
player interval 1 — so on `cluster`, where every entity is a near player, it demoted nothing
and reported **0.0 %**. The live sweep measured **−47.3 %** on the same server.

Two measurements of one mechanism disagreeing by 47 points means at least one is measuring
something else, and it was the bench: a policy nobody runs answers a question nobody asked.
It now calls `ReplicationImportance.Score` and `ReplicationSchedule.Tiered` — the same two
production types the encoder calls — and the two agree:

| shape | bench | live sweep |
|---|---|---|
| cluster | 47.9 % | 47.3 % |
| spread | 45.3 % | 47.2 % |
| realistic (360) | 55.6 % | not measurable — this game has no such population |
| realistic (720) | 57.8 % | — |

The bench's tier histogram is the honest summary of what the profile does on a crowd:
`cluster` is **0 / 100 / 0**. Every entity is in the middle band. Nothing is top tier,
because nothing is changing health or swinging.

### 43. Both still ship OFF

Nothing here changes that. A 47 % bandwidth saving is worth having and the cost is bounded
and measured — but the cost is player smoothness on a client whose interpolation this
project has not re-measured since, and the two cheaper levers from Part XIII are untouched:
the AOI radius is a square law that costs no staleness at all, and roughly 11 of every 24.9
bytes is still `hp`, `max_hp`, `speed` and `type` re-sent unchanged on every emission.

Turning it on is a one-line manifest edit, and it should follow a look at the game, not a
table.

### 44. Who actually pays for the 47 %

§40 said player demotion was "where most of the saving comes from". Swept, it is where
**all** of it comes from on both shapes this project can measure.

Two ways to protect players, both measured on the probe that reproduces the encoder:

| | cluster | spread | realistic (360) | cluster tier 1/2/4 |
|---|---|---|---|---|
| shipped (`W_TYPE=3`, top band ≥ 8) | **47.8 %** | 45.4 % | 55.9 % | 0/100/0 |
| `W_TYPE=7` — players always top band | **0.0 %** | **0.0 %** | 40.0 % | 100/0/0 |
| top band ≥ 4.5 | 0.0 % | 29.1 % | 49.4 % | 100/0/0 |

- **`W_TYPE=6` does nothing.** A merely-moving player scores `type + distance`, and the
  distance term is at most 2 and strictly under it at any real separation — so at 6 the
  score stays under 8 everywhere. 7 is the first value that clears the band at every
  distance. An earlier revision of §40 named 6; it was never swept.
- **On `cluster` and `spread`, protecting players zeroes the saving.** Not reduces —
  zeroes. Every entity in both populations is a player, so once players are top-band there
  is nothing left to demote.
- **Only `realistic` keeps anything: 40 of its 55.9 points survive.** That is the
  mob-driven saving the original proposal was actually about, and it is the one number here
  that describes a population this game does not have.

So the honest statement of the result is narrower than §38's headline:

> **Importance tiering halves the wire by replicating players at 7.5 Hz.** The part that
> comes from demoting distant, idle mobs is worth about 40 % — and is unmeasurable on this
> server until there are distant, idle mobs.

That reframes the decision. It is not "47 % for 66.7 ms of staleness"; it is "**47 % for
halving every player's position update rate**", with the mob half of the idea still
untested because the content for it does not exist.

---

## Part XV — 43 % of every entity on the wire is fields that did not change (2026-09-18)

Measured, not estimated: `GameServer.Tests/Bench/UnchangedFieldBytesBench.cs`, 120 players
walking a random walk for 300 snapshots through the real encoder.

### 45. What each field costs

Per entity, on a handle-only mention, at the values this game produces:

| group | fields | bytes |
|---|---|---|
| identity | `handle` | 3 |
| **moves** | `x` 5, `y` 5, `facing_brad` 4 | **14** |
| **event** | `hp` 2, `action` 2, `action_seq` 2 | **6** |
| **constant** | `max_hp` 2, `speed` **5**, `type` 2 | **9** |

### 46. Measured over a real stream

```
35,462 entity emissions, 895,298 bytes of snapshot payload
  bytes per emission                     25.25
  unchanged since this client was last told:
    hp       99.7 % of emissions x 2 B
    max_hp   99.7 %              x 2 B
    speed    99.7 %              x 5 B
    type     99.7 %              x 2 B
  recoverable per emission               10.96   (43.4 % of the payload)
```

25.25 B/emission independently reproduces Part XIII's 24.9 B/entity/snapshot from a
different instrument, which is the cross-check that makes the rest of the number worth
reading.

**The delta encoder is entity-granular.** It suppresses an entity only when *every* visible
field matches what this connection was last told, so a player who merely moved re-sends its
health, its maximum health, its speed and its type — none of which have changed since it
spawned. `speed` alone is **5 bytes, 20 % of the payload**, a float that is written once and
never again.

### 47. Against the lever that shipped

| | saving | cost | applies to |
|---|---|---|---|
| field-level delta | **43.4 %** | **none** — nothing is deferred | every population |
| importance tiering (Part XIV) | 47.3 % | players at **7.5 Hz** | populations made of players |

The two are **independent and compose**: one sends each entity less often, the other sends
fewer bytes each time. Nothing here argues against the feature Part XIV measured; it argues
that the cheaper lever was never priced, and now it is.

### 48. What it would cost to build, honestly

It is **not free**, and it needs a wire change, which is why this part stops at the number.

- **proto3 cannot express "unchanged".** An omitted field and a zero-valued one are the same
  bytes, which is the rule `speed` and `facing_brad` already document their way around. So
  field-level delta needs explicit presence — proto3 `optional` on the constant fields, or a
  per-entity presence mask — and a receiver rule that absent means *keep what you have*
  rather than *this is zero*.
- **It moves state into the receiver.** Today a resolved handle carries complete state and a
  client that has lost track asks for a keyframe. Under field-level delta a client's view of
  `speed` is only as good as the last snapshot that carried it, so the keyframe contract has
  to say which fields a keyframe guarantees — and it already does say "complete", so the
  work is in the deltas, not in the keyframes.
- **It interacts with the budget, not with the schedule.** Shedding an entity already defers
  all of its fields; making entities cheaper makes the budget bite later, which is strictly
  good and needs no coordination with Part XIV's work.

### 49. Where this leaves the three levers

| lever | measured | staleness | population it needs | status |
|---|---|---|---|---|
| AOI radius | square law; 50 → 35 is −51 % | none | any | **shipped**, config |
| field-level delta | **−43.4 %** | none | any | measured, not built |
| importance tiering | −47.3 % (all of it player demotion, §44) | players at 7.5 Hz | players | shipped, off |

Two of the three cost nothing in smoothness. The one that ships costs the most and needs a
population this game does not have to earn the part of its case that was originally made
for it.


---

## Part XVI — three real clients, and the one entity the schedule must not defer (2026-09-18)

Everything above is synthetic: a bench that drives the encoder, or a load generator that
speaks the wire without rendering anything. This is the first time the feature was **played**
— three Windows players built from the netcode DOTS sample, on one map, against the compose
stack at `develop@0008cc7`. It took under a minute to find something no bench had.

### §46 — tiering on, and the game visibly stutters

| arm | KB/s total | KB/s per client | client `lastCorrection` |
|---|---|---|---|
| `legacy` / `off` (control) | 11.14 | 3.71 | 0.000–0.004 |
| `balanced` / `tiered` | **4.76** | **1.59** | **0.333** |
| `tiered` + `W_TYPE=7` | 6.93 | 2.31 | 0.000–0.012 |
| `balanced` / `tiered`, **with the decision-9 fix** | **5.54** | **1.85** | **0.000–0.008** |

Three players, five mobs, 60s per arm, bytes read as a delta of `snapshot_bytes` off
`/status` and normalised by the tick delta from the same document.

`lastCorrection` is the client's own reported reconciliation step. An **80× jump** in it, at
fps 170–280 with `clamped=0`, `discarded=0` and `resyncs=0`, is not framerate and not loss:
the server was telling each client where it was at 7.5Hz while the client predicted at 60Hz.
Self scores 5 under `balanced` — distance 2 plus type 3, with no HP or action edge to add —
and 5 lands in the 133ms band. **The observer's own entity was being deferred.** ADR-27
decision 9 now exempts it; see the gameserver changelog for why the rule existed in prose in
two places before the code had it.

### §47 — why `W_TYPE=7` is a worse answer than it looks

§44 found `W_TYPE=7` is the first value that lifts a player clear of the top band, and it
does stop the stutter — third row above. It is still the wrong fix, for a reason the
synthetic sweep could not show: it protects **every** player, so the one being predicted and
one at 49 units get identical treatment, and 38% is all that is left of the 57%.

The fourth row is the same three clients against the fixed server, `balanced`/`tiered` with
no weight override at all: `lastCorrection` back at control levels (0.000–0.008 against the
control's 0.000–0.004) and **50% cheaper** than the control, with `deferred=13135` in the
window proving the schedule is still doing its work. Exempting one entity per connection
costs 3 points of the 57; exempting every player costs 19.

### §48 — the mobs stuttered too, and that one was arithmetic

With self exempt the players were smooth and the **mobs** were not. A mob scores under 3
(distance at most 2, no type bonus, and `change` only fires on an HP or action edge), so it
landed in the slowest band — which was **266ms**, against a client that holds
`TargetDelay` 100ms + `MaxExtrapolation` 50ms = **150ms**. Past that the client is not
looking at old state, it has none: the entity holds and then jumps.

The ceiling above that band was `MaxIntervalMs = 500`, and the remark justifying it read
*"500ms is also the point past which the client's 100ms interpolation buffer plus 50ms
extrapolation stops covering the gap at all"* — 100 + 50 is 150. **The constant was 3.3x the
number its own sentence derived**, and 266 sat between the two. The ceiling is now
`ClientInterpolationBudgetMs = 150` and the 266ms band is gone: at a 15Hz world rate and a
150ms budget, the only intervals that fit are one tick and two.

| arm | KB/s total | KB/s per client | max deferral | clients |
|---|---|---|---|---|
| `off` (control) | 11.14 | 3.71 | 0 | smooth |

> **These rows are the OLD wire.** They predate protocol 2 and field-level delta, and the
> client that produced them announced protocol 1 — which the current server refuses
> outright. Do not compare them against Part XVIII's 3.188 baseline as if the difference
> were one feature: two builds separated them. Part XVIII is the controlled measurement.
| three bands, self exempt | 5.54 | 1.85 | 12 base ticks = **200ms** | players smooth, **mobs step** |
| two bands, ≤ budget | **7.03** | **2.34** | 4 base ticks = **66ms** | smooth |

**`snapshot_max_state_age` counts BASE ticks, not world ticks** — the encoder is handed
`TickLoop`'s tick, which advances at 60Hz. Reading it as world ticks overstates every
staleness figure by 4x, which is how the three-band arm first got written up as 800ms of
deferral rather than 200ms. The argument was unchanged; the number was wrong by the ratio
between two rates that ADR-13 exists to keep apart.

Dropping the band costs **13 points**: 50% saving becomes 37%. That is the honest price of
the slowest band having been outside what the shipped client can absorb.

### §49 — do not read these as capacity numbers

Three players and five mobs is not a population. The absolute KB/s here are an order of
magnitude below Part XIII's, and nothing in this Part revises a ceiling, a per-client budget
or a saving percentage — Part XIV's −47.3% is still the measurement of record. What this
Part is for is the class of defect it caught: a policy that every unit test, both benches and
a 200-client load run had agreed was correct, and that one person moving a character noticed
in seconds. The instrument that found it was a human eye; the instrument that *confirmed* it
was a counter the client had been printing all along and nobody had read.

---

## Part XVII — the enemy frozen-frame baseline is spawn churn, not the instrument (2026-09-19)

Part XVI §48–49 left an enemy figure unexplained, and #372's ship/no-ship decision waited on
it. `RenderMotionProbe` (Cuvara/Netcode#154) rendered ~360–390k frames per arm across three
clients against `develop@0cc3b16` and counted **frozen frames** — a frame where an entity
that moved during the window rendered zero displacement:

| class | schedule `off` | schedule `tiered` |
|---|---|---|
| local player | 0.0–0.2 % | 0.0–0.1 % |
| remote player | **0.0 %** (p90 0.0 %) | 0.0 % (p90 2.1 %) |
| enemy | **3.9 %** (p90 6.3 %, worst/median 4.64) | 5.9 % (p90 11.1 %, worst/median 7.74) |

The `tiered` column is expected: mobs demote to the 133ms band and a coarser send renders
coarser. The puzzle was the `off` column. With the schedule off, every dirty entity is sent
every world tick, so an enemy and a remote player are replicated **identically** — yet
enemies froze 3.9 % against remote players' 0.0 %.

### 50. It is churn — the population arithmetic closes, the frozen-frame arithmetic does not

The gap is the enemy respawn rate, not the send rate. Verified against `EnemyAiTuning.cs`:

- Enemy lifetime = `(SpawnRadius 13 − DespawnRadius 2.5) / EnemySpeed 2.5` = **4.2 s**.
- Spawn rate = `EnemiesPerWave 2 / WaveIntervalSec 1.5` = **1.33/s** → steady-state alive
  ≈ `1.33 × 4.2` ≈ **5.6**, matching the `/status` 4↔6 oscillation (`MaxEnemies 30` never
  binds, `attack_kills = 0`).

Every fresh entity id starts with **one** interpolation sample, and one sample cannot be
interpolated — the view holds it still until the buffer has something to interpolate
between. A persistent remote player pays that hold **once** and amortises it to ~0 over a
6-min window; an enemy pays it every ~4.2 s. "Replicated identically per tick" is true; the
churn rate is not, and that asymmetry is the mechanism the `off` column was missing.

**How much of the 3.9 % it accounts for depends on the hold length, and this measurement
does not pin the hold length down.** The frozen share a per-spawn hold predicts is
`hold / lifetime` = `hold / 4.2 s`. At schedule `off` one send interval is 66.7ms (15Hz
world tick), so:

| assumed hold | predicted frozen share | vs measured 3.9 % |
|---|---|---|
| 1 send interval (66.7ms) | 1.6 % | accounts for ~40 % of it |
| 2 intervals (133ms) | 3.2 % | close |
| 3 intervals (200ms) | 4.8 % | overshoots |

Inverting it, 3.9 % of a 4.2 s life is a **~164ms** hold — about 2.5 send intervals, which
is what a 2–3 sample interpolation buffer would cost, and *not* what the
one-sample-to-two-samples reading alone would cost. So churn is the mechanism and is
consistent with the magnitude **on the buffer-fill reading**; it is not consistent on the
single-interval reading. Which of the two the client actually does was not measured here.
Read this Part as: churn is established as the driver, the residual is not partitioned.

The instrument-artefact hypothesis (a decelerating enemy miscounted as frozen while it parks)
is **dead code under this tuning, not a live risk**. `EnemyReapSystem` despawns at radius 2.5
while `EnemyMoveSystem` stops at radius 0.1 (`distSq <= 0.01f`), and reap runs the same tick
after move. `EnemyMoveSystem` also applies a constant `EnemySpeed` with no deceleration term,
so an enemy is destroyed at full speed and never reaches the stop branch — the "decelerating
into the centre" premise the hypothesis rests on does not exist in this code. There are no
legitimately-still enemy frames to miscount. `EnemyMoveSystem.cs:174` is unreachable
under `EnemyAiTuning` as shipped. Speed (enemy median frame step 0.0063 vs a player's 0.0112)
is a minor amplifier — a hold is a larger share of a smaller step — not the driver.

### 51. Consequence for #372

The 3.9 % baseline is **real frozen frames** — churn-induced interpolation holds — not a
measurement artefact. That much is settled, and settled by the code rather than by a
preference between hypotheses. So tiering's 3.9 % → 5.9 % is genuine coarser-render cost
stacked on genuine churn cost, and neither is discountable. This does not move #372's recommendation
(`tiered` stays `off` by default; the two cheaper, staleness-free levers still dominate), but
it removes the "cost is untrustworthy" caveat that decision was carrying: the cost is
trustworthy, and it is a cost. A quantitative confirmation splitting each class's frozen
frames by entity lifetime — `fresh` (first 0.25 s) vs `steady` — is Cuvara/Netcode#157;
the prediction is that enemy chop concentrates in `fresh` and `steady` sits near the remote
player's ~0 %.

---

## Part XVIII — field-level delta, measured against a control at last (2026-09-20)

Part XVI measured with the client on protocol 1 and Part XVII's numbers were taken the same
way. Both predate `GAMESERVER_FIELD_DELTA`, and neither could isolate the feature: it
activates on protocol version match alone, and the server refuses a peer whose version is
not an exact match, so the control arm required a client that cannot connect.

The switch exists now (#382). This Part is the first measurement of the feature against
itself.

### §52 — the three-arm sweep

`develop@4866a89`, three clients, 9 entities (3 players, 6 mobs), ~116s per arm, only the
named setting moved:

| arm | KB/s total | KB/s per client | vs baseline |
|---|---|---|---|
| field-delta **off**, schedule off | 3.188 | 1.063 | baseline |
| field-delta **on**, schedule off | **2.160** | **0.720** | **−32.2%** |
| field-delta on + **tiered** | **1.889** | **0.630** | **−40.7%** |

Two figures fall out, and the second is the one that decides anything:

- **Field-level delta saves 32.2%.** Under the 43.4% ceiling `UnchangedFieldBytesBench`
  establishes in Part XV, which is what a believable number looks like.
- **Tiering's marginal contribution is 12.5%** — `1 − 1.889/2.160`, 0.271 KB/s across three
  clients — against a cost of every mob replicating at 7.5Hz.

### §53 — the −73% that never reached this document was an artefact

A figure of 11.14 → 3.02 KB/s, reported as −73%, circulated in #372 and #381 on 2026-09-20.
It was **never written into this file**, and that was deliberate: it is thirty points above
the ceiling the feature's own bench establishes in Part XV, and a number nobody can explain
does not belong in the record of what this project has measured. It was flagged in the
issues rather than resolved, because there was no way to resolve it without a control.

With a control the figure is 32.2%. So roughly 40 of those 73 points came from something
else that moved between the 2026-09-18 and 2026-09-20 builds. **This Part does not identify
what.** It establishes only that it was not field-level delta — which was the actual risk,
since the number was about to be quoted as the feature's.

Every tiering figure published before this one was measured against a baseline that
field-delta has since moved: 37% on the old wire, then 23% against the cross-build 3.02.
Both are superseded by the 12.5% above. A saving quoted against a baseline that is itself
moving is not a saving, and three of them were published here before anyone could tell.

### §54 — the first use of the switch produced a silent false control

The first attempt at the off-arm reported bytes **identical** to the on-arm — a control that
was a second copy of the treatment. `/status` said `field_delta = True` while `.env` said
`off`.

Cause: the deploy directory in use was an older worktree whose `docker-compose.yml`
predated the variable, and **compose passes only what it lists**. Exactly the shape of the
`GAMESERVER_IMPORTANCE_W_*` gap recorded in Part XVI.

It was caught by reading `field_delta` back off `/status` instead of trusting the `.env`
that was edited. For a measurement whose entire value is the difference between two arms,
reading the flag back off the running server is not a nicety — it is the only thing standing
between a real control and two copies of one number.

---

## Part XIX — the enemy frozen-frame baseline, partitioned (2026-09-21)

Part XVII established spawn churn as the mechanism behind the 3.9% enemy frozen-frame
figure and said plainly that the magnitude did not close: a one-interval hold predicted
1.6%, and the measurement implied ~164ms. §51 deferred the quantitative test.

This is that test. It also required fixing the measurement protocol first, for a reason
Part XVII could not have known.

### §55 — the protocol, and why the old runs could not have answered this

Enemies spawn on a ring of radius 13 about the **world origin** and despawn at 2.5, while
the area of interest is radius 50 about the **player**. An observer beyond ~63 units
therefore sees **zero enemies, permanently and correctly**, with every counter on both
sides clean — and the probe prints no enemy rows at all, which reads as an instrument
fault rather than an empty AOI.

Player position is persisted, so a device id replayed across sessions drifts out of the only
populated region of the map and never returns. Three long-running test clients measured
**215 units** out. A fresh device id measured **5.9** and saw all six mobs on the first
frame.

So every enemy figure published before this Part was conditional on a variable nobody was
recording. The protocol now is: **a fresh device id per run**, and the observer's distance
from origin logged on every line (Cuvara/Netcode#162).

### §56 — fresh versus steady

Fresh device ids, observer median distance **10.8**, field-delta on, schedule `off`. 119
enemy report windows across three clients, **333,587 enemy frames**.

| class | frozen, FRESH (first 0.25s) | frozen, STEADY | n steady |
|---|---|---|---|
| local player | 0.00% (n=9) | **0.02%** | 97,925 |
| remote player | 16.67% (n=18) | **0.56%** | 132,346 |
| **enemy** | **38.16%** (n=21,624) | **0.42%** | 311,963 |

**Enemy steady-state is 0.42% against the remote player's 0.56%** — indistinguishable, and
if anything lower. All of the enemy chop lives in the first quarter-second of each mob's
life.

The outcome that would have been interesting did not happen. Had `steady` come out near
2.3% there would have been a second, steady-state source that none of the hypotheses in
#371 covered. There is not one. Established entities are as smooth as any other remote
entity.

### §57 — the magnitude closes, three ways

| check | predicted | observed |
|---|---|---|
| fresh share of a 4.2s life | `0.25 / 4.2` = 5.95% | `21,624 / 333,587` = **6.48%** |
| overall frozen share | `0.0648 × 38.16% + 0.9352 × 0.42%` = 2.86% | median **2.40%** |
| implied hold | — | `0.3816 × 0.25s` = **95ms**, or `0.0286 × 4.2s` = **120ms** |

**The hold is 1.4–1.8 send intervals** (66.7ms at 15Hz), not the ~164ms Part XVII inferred.
That inference attributed the whole 3.9% to one hold spread across the lifetime, with no
fresh/steady split to constrain it, and landed in the 2–3 sample buffer range by coincidence
of that assumption. Measured directly, the hold is one interval plus part of a second —
which is what "wait for a second sample before you can interpolate" predicts without a full
buffer fill.

Part XVII's 3.9% is superseded rather than contradicted: it came from a build and a
population whose observer position was not recorded. The controlled figure is **2.40%
median**.

### §58 — what is not claimed

That 38% fresh-frame chop is acceptable. It is **not a defect** — a freshly spawned entity
has exactly one sample and cannot be interpolated — but with mobs churning every 4.2s it is
visible, and reducing it is a design question (introduce entities carrying two samples, or
hold them unrendered for one interval) rather than a bug fix.

Nor does this Part say anything about a population where mobs outnumber players. Three
players and six mobs is the shape available; the churn rate that drives the whole result is
`EnemiesPerWave 2 / WaveIntervalSec 1.5` on a scaffolding spawner.

## Part XX — tiering at a world rate that separates its bands, and the byte budget on top of it (2026-09-24)

Closes the measurement half of #420 and #421. Bench:
`GameServer.Tests/Bench/TieringRateMeasurement.cs` (`MEASURE_TIERING=1`, ~6 min), develop @
`79f44ee` plus the `max_update_gap_ms` gauge from this change. In-process server, 10 walking
players and one idle one; only the observer's **downlink** runs through `AdversityProxy`
(80ms base + seeded one-way jitter, TCP, loopback). The observer is Protobuf because the byte
budget only runs on interned connections.

### §59 — the instrument

The number is the **per-entity arrival gap**: time between two snapshots carrying the same
mover, `Stopwatch`-timed where the bytes arrive. Not snapshot cadence, and not the client's
staleness estimator (known-bad regime on this box, `MEASUREMENT.md`). Every arm carries the
idle-entity guard — the idler's longest gap must exceed three cadence p99s, or the run is
reported as `GUARD FAIL` instead of producing a number. All 30 arms passed it, with idle gaps
of 1034–2096ms against cadence p99s of 39–164ms. Downlink is counted under the decoder, so it
is every byte of every frame, length prefix included.

### §60 — the matrix (third run; the first two agree to within noise on every column but the gauge)

`p99`/`max`/`>150` are per-entity arrival gaps in ms; `>150` is the share of gaps past the
client's cover. `updGap` is the new server gauge (ms, high-water since process start).

| world Hz | profile | budget B | jitter | med | p99 | max | >150 | KB/s | updGap |
|---|---|---|---|---|---|---|---|---|---|
| 15 | off | 8192 | 0 | 66.7 | 76.5 | 84.6 | 0.00% | 5.08 | 0 |
| 15 | off | 8192 | ±25 | 67.4 | 108.0 | 116.4 | 0.00% | 5.01 | 0 |
| 15 | off | 8192 | ±60 | 62.9 | 163.6 | 163.9 | **5.88%** | 5.06 | 0 |
| 20 | off | 8192 | 0 | 49.8 | 59.4 | 60.7 | 0.00% | 6.77 | 0 |
| 20 | off | 8192 | ±25 | 49.0 | 100.2 | 102.5 | 0.00% | 6.76 | 0 |
| 20 | off | 8192 | ±60 | 45.5 | 140.4 | 144.2 | 0.00% | 6.75 | 0 |
| 20 | tiered | 8192 | 0 | 99.8 | 107.8 | 107.8 | 0.00% | **3.65** | 100 |
| 20 | tiered | 8192 | ±25 | 99.9 | **136.5** | 136.5 | 0.00% | 3.65 | 100 |
| 20 | tiered | 8192 | ±60 | 89.4 | 204.7 | 204.7 | **12.35%** | 3.64 | 100 |
| 30 | off | 8192 | 0 | 33.5 | 41.8 | 43.6 | 0.00% | 10.16 | 0 |
| 30 | off | 8192 | ±25 | 33.8 | 78.3 | 83.7 | 0.00% | 10.15 | 0 |
| 30 | off | 8192 | ±60 | 23.2 | 126.8 | 134.3 | 0.00% | 10.22 | 0 |
| 30 | tiered | 8192 | 0 | 99.9 | 114.2 | 114.2 | 0.00% | **3.93** | 100 |
| 30 | tiered | 8192 | ±25 | 98.3 | **141.1** | 141.1 | 0.00% | 3.96 | 100 |
| 30 | tiered | 8192 | ±60 | 98.2 | 190.0 | 190.0 | **11.76%** | 3.99 | 100 |
| 15 | off | 120 | 0 | 208.8 | 399.9 | 400.3 | 100% | 1.58 | 416 |
| 20 | off | 120 | 0 | 152.6 | 300.7 | 305.3 | 70.0% | 2.11 | 316 |
| 20 | tiered | 120 | 0 | 153.0 | 348.5 | 356.2 | 75.7% | 2.10 | 366 |
| 30 | off | 120 | 0 | 105.0 | 201.2 | 205.5 | 14.9% | 3.16 | 250 |
| 30 | tiered | 120 | 0 | 102.6 | 233.9 | 264.7 | 8.7% | 3.23 | 266 |

(The ±25/±60 rows of the 120-byte arms are in the bench output; they add the link's spread to
gaps that are already past the cover and change no conclusion.)

### §61 — #420: tiering works at 20Hz and 30Hz on the link it promises to serve, and costs less than today

- **The bands separate and hold the cover at ±25ms.** Both rates defer the walking population
  to exactly 100ms (2 world ticks at 20Hz, 3 at 30Hz — the 105ms ceiling quantised down) and
  the p99 lands at 136.5ms and 141.1ms, inside 150. That is the `LinkSpreadAllowanceMs = 45`
  arithmetic doing what ADR-27 decision 11 said it would, now seen at a rate where it has
  something to do.
- **At ±60ms tiering fails, as documented.** 12% of gaps are past the cover at both rates.
  The allowance was never claimed to cover ±60; what is new is that **`off` at 15Hz fails at
  ±60 too** (5.9%), while `off` at 20Hz and 30Hz does not (p99 140 and 127ms). A faster world
  rate is by itself the remedy for a bad link; tiering spends exactly the slack that remedy
  creates.
- **The bandwidth trade is priced, and it goes the other way from the one #420 feared.**
  Raising the world rate raises `off` linearly (5.08 → 6.77 → 10.16 KB/s), but `tiered` at
  20Hz is **3.65 KB/s — 28% below the shipped 15Hz `off`** — and 3.93 KB/s at 30Hz (−23%).
  Reason: a walking player in the bottom band is sent every 100ms, i.e. at 10Hz, against 15Hz
  today; the faster rate is spent only on what scores ≥ 8.
- **What that costs.** The median per-entity gap rises from 66.7ms to 100ms for the deferred
  class. The cover absorbs it arithmetically; whether the client *renders* it smoothly is
  #423's question and is not answered here. Tick CPU at 20/30Hz is not measured here either,
  and cannot be on this host (ADR-7).
- **What the population does not cover.** Ten walking players, no combat. Anything scoring
  ≥ 8 (an HP or action change, an attacking player) goes every world tick, so a combat-heavy
  population pays the faster rate's full cost for those entities. The −28% is the walking
  case, not a capacity figure.

### §62 — #421: under byte pressure no schedule holds the cover, and neither old gauge could say by how much

- **When the budget bites, the budget sets the gap.** At 120 bytes (about three entities per
  snapshot) every arm is far past 150ms, schedule or not: 400ms at 15Hz, 300ms at 20Hz, 200ms
  at 30Hz with `off`. Reserving part of `MaxIntervalMs` for shedding cannot fix that — a
  single shed of five snapshots is 167–333ms on its own — so **`MaxIntervalMs` does not
  reserve for shedding.** The protection is that the budget is a tail cap sized not to bite at
  known loads (8192 bytes, 0 shed at ~316 entities in one AOI, #403), and the new gauge is the
  alarm for when it does.
- **The two sources add on the same entity.** With the schedule on, the worst gap at 20Hz rises by
  about one world period: 300 → 356ms. At 30Hz, the schedule also **reduces** contention for
  the budget (1769 → 456 sheds over the window), because fewer entities are due each tick. So
  the p99 barely moves (201 → 234ms) and the share past the cover falls (14.9% → 8.7%).
- **Neither old gauge measures the gap, and neither does their sum.** `max_shed_age` counts
  snapshots and `max_state_age` counts **base** ticks (not world ticks — the metric description
  and `METRICS.md` said world ticks, which BENCHMARK §48 had already caught once). Converted
  to ms, the 20Hz `tiered` 120-byte arm read shed age 250ms and state age 50ms, which sum to
  300ms, against an observed worst gap of 356ms. Each gauge stops counting where the other
  starts, and each is an age rather than a gap — it leaves off the final interval.
- **`gameserver_snapshots_max_update_gap_ms` / `snapshot_max_update_gap_ms`** measures the
  thing itself: the wait between an entity's last send and the send that delivered an update it
  was owed, from whatever source, in milliseconds. It read 100 on every unpressured `tiered`
  arm, against an observed clean maximum of 107.8–114.2ms (loopback timing adds the rest). On
  pressured arms it reads 316–416 against observed maxima of 305–400; it is a high-water mark
  since process start, so join-time keyframe truncation sits in it too. It never read below
  the observed gap. `UpdateGapTests` pins it to the gap read off the encoded messages,
  exactly, at encode strides of 1, 2, 3 and 4 base ticks.
- **A defect the first live run found.** The first version started an entity's wait at
  `tick − 1`, assuming an encode every tick. The encoder is handed the **base** tick and runs
  on **world** ticks, so at 60/20 the previous snapshot is `tick − 3`. The gauge under-read every
  gap by two base ticks (66 for a true 100), and the unit tests passed, because they encoded
  every tick. They now sweep the stride.

### §63 — what this Part does not settle

- **#422** (per-connection link allowance). The rows above say what an adaptive version would
  have to do on a ±60ms link: fall back to every-tick for that connection, which at 20Hz is
  inside the cover (p99 140ms). They do not supply the estimate it would need, and ADR-27
  decision 11's reasoning — no per-connection spread estimate exists, and one must not be
  invented from the 10s liveness ping — is unchanged.
- **#423** (does the client render a 100ms gap smoothly). Every figure here is on the wire.

## Part XXI — a real client renders a 100ms deferral as smoothly as none (2026-09-24)

Closes #423. Part XX measured the wire. This Part measures the screen: whether a real Unity
client renders an entity deferred at the schedule's ceiling any differently from one sent
every world tick.

**Setup.** Compose stack from develop @ `4647b44`, game server image built from that commit
with `snapshot_max_update_gap_ms`. One `PlayClient` (IndieRPGMMOAdventure `50235a1`, merged as `17b7737`; netcode
v0.45.0 DOTS Sample) launched with `-cuvara-motion-probe` and a **fresh device id per arm**,
so the observer spawns in the enemy disc every time (median `observerDist` 11.8–12.4 in every
arm, no window dropped). With one player the spawner holds **75 enemies** — its cap of 30 + 45
per player — in the observer's AOI for the whole run, so every arm renders the same
population. 150s of measurement per arm after join, loopback link (rtt 3ms), uncapped frame
rate (median 450–510 fps). One variable moves between arms; the build, the map, the
population and the observer distance do not.

**The instrument check came first.** An instrument that reads the same on both sides of the
150ms cover cannot certify anything inside it, so the positive controls ran before the
comparison. The deferral in them comes from the byte budget, the only knob that pushes a
per-entity gap past the cover without changing the snapshot rate for everything else.

### §64 — the result

`RenderMotionProbe` frozen frames are frames on which a moving entity's rendered transform did
not move, split into **fresh** (the first 0.25s of an entity's life) and **steady**; aggregated
by frame count across report windows, the first two windows (join) excluded.

| arm | world Hz | schedule | budget B | server gap (`max_update_gap_ms`) | enemy frames (steady) | **enemy steady frozen** | p99/median step | worst/median step |
|---|---|---|---|---|---|---|---|---|
| A1 control | 20 | off | 8192 | 0 (nothing withheld) | 3,504,862 | **0.00%** | 2.18 | 20.2 |
| A2 control | 20 | off | 8192 | 0 | 2,227,002 | **0.00%** | 2.20 | 19.9 |
| B1 | 20 | **tiered** | 8192 | **100** (108,391 deferrals) | 3,933,770 | **0.00%** | 2.15 | 20.7 |
| B2 | 20 | **tiered** | 8192 | **100** (108,383 deferrals) | 3,000,580 | **0.00%** | 2.21 | 18.4 |
| C400 positive | 20 | off | **400** | 450 max; 73% of updates shed | 3,231,578 | **9.02%** | 2.70 | **130.5** |
| C60 positive | 20 | off | **60** | 27,016 — starved | 2,168 | **97.80%** | — | — |

- **Inside the cover it is invisible.** B defers every walking enemy to exactly the 105ms
  ceiling quantised to 100ms. That is 2 world ticks: the gauge reads 100, and ~720 deferrals
  a second is 75 enemies at 20Hz with every other tick withheld. The client renders it with 0
  frozen steady frames in 6.9M, the same as the control's 0 in 5.7M. The step distribution
  does not move either: p99/median is 2.15–2.21 against 2.18–2.20.
- **Past the cover the same probe sees it at once.** In C400 the mean gap is about 185ms
  (50ms ÷ 0.27 delivered) with a tail to 450ms. Steady frozen frames rise from 0.00% to 9.02%,
  and worst/median from ~20 to 130 — the stall-then-jump shape. C60 starves the view outright.
  So the probe can fail, and the zero in B is a measurement, not an instrument that cannot see.
- **The server gap is verified, not assumed from configuration.** B's 100ms is read off
  `snapshot_max_update_gap_ms`, the combined gauge from Part XX, not inferred from
  `GAMESERVER_REPLICATION_SCHEDULE`. On a 3ms loopback link the client's arrival gap is that
  plus nothing measurable.

### §65 — what is not claimed

- **Not a jittered link.** The link here is loopback, and the compose stack has no relay to
  add spread in front of a real client. Part XX puts a ±25ms link at a 136.5ms p99 gap for
  20Hz `tiered`, still inside the cover. The rendered effect of those last 36ms is inferred
  from this Part, not observed. At ±60ms Part XX already shows tiering past the cover.
- **Not fewer frames.** The client ran at ~450–510 fps. At 60 fps each frame covers ~8× more
  time, so a hold of a given length is fewer frames but the same share; the ratio columns
  are scale-free for that reason.
- **Not a recommendation to turn it on.** ADR-27 decision 8 keeps the schedule `off` and
  `SIM_WORLD_HZ` at 15. What this removes is the last unmeasured assumption under the
  arithmetic in decisions 10–12, namely that "inside the budget" really means invisible.
  Turning it on is now a bandwidth-versus-CPU decision (Part XX §61) and an operator's call.

## Part XXII — snapshot delta and frame allocation attribution (2026-10-24)

Run `20261024-F4-SRV-ALLOC-before-cc7884f` is the same-host control at `cc7884f`; log:
`C:\Users\duycu\orca\workspaces\rpg-mmo-server\f4-before-tick-bench.log`. Run
`20261024-F4-SRV-ALLOC-after-cc7884f-working-tree` is the post-fix run; its stage-attributed
log is `C:\Users\duycu\orca\workspaces\rpg-mmo-server\f4-after-tick-bench-attributed.log`.
Both use BENCH_TICK=1, the same JIT runtime, 600 warm-up ticks and 2,000 measured iterations
per arm at 50 / 200 / 500 viewers. This local tick bench is an allocation probe, not a
player-capacity claim.

The direct 16-entity micro arm isolates the fixed writer cost: before, changed-delta encode
was 0 B/call and WriteFrame was 32 B/call (2,000 calls); after, both were 0 B/call. The
always-on `SnapshotAllocationTests.DeltaEncodeAndFrameWrite_AllocateNothingAfterWarmup`
control warms a full snapshot and checks 60 changed deltas for each viewer at 50, 200 and
500 viewers for peer protocol versions 0 and 3. Before the product fix it measured encode
0 B and frame 32 B/call; after the fix both stages measured 0 B. `SnapshotByteIdentityTests`
and `WriteFrame_IsByteIdenticalToTheAllocatingPath` passed, pinning the encoded bytes.

| viewers | combined delta B/frame before | after | after encode stage | after frame stage | encode max / frame max |
|---:|---:|---:|---:|---:|---:|
| 50 | 54.0 | 21.6 | 20.5 | 1.2 | 43,152 / 7,352 |
| 200 | 63.3 | 29.8 | 28.9 | 0.9 | 67,448 / 6,224 |
| 500 | 69.8 | 37.0 | 36.1 | 0.8 | 67,448 / 4,200 |

The 32 B/call frame cost came from creating a ByteString wrapper with `UnsafeWrap`; direct
stage counters confirmed that Encode itself was 0 B in the stable micro arm. After the fix,
the combined production-shaped breakdown still contains transient allocations in the
Encode and frame stages, with large maxima, while the fixed-shape guard reports zero for both
stages. Those maxima occur while the simulated AOI changes. The counters localize them to
Encode and frame writing but do not identify individual object types; entity-pool growth and
the reusable frame buffer are possible sources in those paths. The fixed-shape guard reports
zero for both stages after warm-up for protocol versions 0 and 3, and the micro arm reports
zero for 2,000 changed deltas. The benchmark now reports encode and frame stages separately
so high-water growth events cannot be read as a fixed per-frame allocation.