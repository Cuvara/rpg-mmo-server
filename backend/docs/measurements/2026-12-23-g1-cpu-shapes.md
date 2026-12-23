# G1 container CPU shapes: 0.5 vCPU and 2 vCPU bracketed against a 1-vCPU anchor, separate-host generator (2026-12-23)

**Status: RECORD WRITTEN BEFORE THE FIRST RUN.** Sections 1-3 are committed before any run of
this session, controls included; the commit that adds them is the proof of order. Sections 4
and later are added after the runs and must not change sections 1-3 except to mark which
expectations were wrong.

**Status update (2026-12-23): SESSION ENDED INCONCLUSIVE, host busy; no load cell ran.
Sections 4-12 were added after the session; sections 1-3 are unchanged since the pre-run commit
`95ea3b83`.** The pre-run host gate (3.6) failed 20 of 20 checks in two 10-minute windows, so
both control attempts are NOT RUN and neither shape is bracketed. The paragraph above is the
original status and describes the state at that commit.

## 1. Claim under test

On the shared cloud test VM, with the load generator on a **separate host** in the same VPC,
same harness and workload as I1 (`2026-12-10-load-i1.md`), where do the G1 base-tick p99
brackets (first failing level, last passing level, at 8.33 ms and at 16.67 ms) lie for **two
more container CPU shapes** than I1's 1 vCPU / 256 MiB:

- `cpu050`: **0.5 vCPU / 256 MiB** (one variable against I1: the CPU quota);
- `cpu200`: **2 vCPU / 512 MiB** (two variables against I1: the quota and the memory limit,
  reason in 2.2);

with three runs per level, idle controls at the start and the end of the session, and a
**1-vCPU / 256 MiB anchor cell at 100 players** (three runs, spread over the session) that
ties this session to I1 or states that it does not.

`READINESS-GATES.md` G1 lists "other container CPU shapes" under "Still needed". This record
answers that item for two shapes on this host. It is **not** a capacity ceiling (ADR-7): it
brackets container shapes on one shared burstable-family host under synthetic bots that never
attack. What it cannot conclude is fixed in advance in 3.10.

## 2. Object measured

### 2.1 Hosts, build, harness

| | |
|---|---|
| Server host | The shared cloud test VM, `m7i-flex.large` (2 vCPU, 7776 MiB), the same host as I1's server. It runs the live `rpg-mmo-meta` stack (with the burn-in `burnin-20261217`), the `rpg-tc-*` test-cloud stack, `studio-hub-*`, the monitoring stack, GitHub runners and other lanes' work. Read-only facts at about 05:21Z on the day: root filesystem 88% used (6.0 GiB free), `load1` 4.76, UDP ports 9000, 9002, 9200, 9230 in use. |
| Server under test | **One extra container `g1cs-gs`** started with `docker run`, with no compose project. The stack's `rpg-gameserver` is **not touched** (unlike I1, which recreated it): the burn-in counts any restart or recreate of an `rpg-mmo-meta` container as unplanned (`2026-12-17-burn-in.md` section 4). No other container on the host is restarted, deployed, pruned or removed. |
| Server build | The image the stack runs today, **pinned by image id, not by tag**: `sha256:a73d8d9817c5e48d3e388d17eeca2d508432fa1a53e71f4114011048947af381`, revision label `fe029dd4cba450170b63102b1afff2760839e8bb` (the `origin/develop` tip this record's branch is based on), repo digest `rpg-mmo/gameserver-dotnet@sha256:a73d8d98…af381`. The same image for every shape, anchor and control. No image is built or pulled on the VM. The driver re-reads the stack image at `prepare` and refuses if it moved to a revision that is not an ancestor-or-equal of `origin/develop`; the id, revision label and repo digest are recorded in section 4. |
| I1's build | I1 ran `develop@7f3ded9`. `fe029dd4` is a descendant. The builds differ; the anchor cell (3.5) is what ties the two sessions, not a diff argument. |
| Container flags | As the G1 A/B (`2026-12-16-g1-ab.md` 2.1): `--cpus <shape> --memory <shape> --pids-limit 256 --read-only --tmpfs /tmp:rw,noexec,nosuid,nodev,size=16m --cap-drop ALL --security-opt no-new-privileges:true --user 65532:65532 -p 9600:9000/udp -p <loopback>:9601:9101/tcp --env-file <mode-0600 file>`, **no restart policy** (an OOM kill or a crash stays visible as an exited container). Host ports UDP 9600 and loopback TCP 9601; `prepare` checks that both are free and stops if not. |
| Server config | The G1 A/B list: `GAMESERVER_MODE=map`, `GAMESERVER_MAP_ID=map_01`, `GAMESERVER_ID=gs-dotnet-map_01`, `GAMESERVER_SEALED=require`, `GAMESERVER_ENEMIES=true`, `GAMESERVER_AOI_RADIUS=50`, `GAMESERVER_IMPORTANCE=legacy`, `GAMESERVER_REPLICATION_SCHEDULE=off`, `GAMESERVER_FIELD_DELTA=on`, `SIM_CRITICAL_HZ=60`, `SIM_WORLD_HZ=15`, `SIM_BACKGROUND_HZ=5`, `GAMESERVER_KCP_MAX_SESSIONS_PER_IP=4096`, `GAMESERVER_LOG_FORMAT=json`, `GAMESERVER_LOG_LEVEL=Information`, `GAMESERVER_CAPACITY=450`, `GAMESERVER_PUBLIC_ADDR=<server private address>:9600`, plus a random per-session `JOIN_TOKEN_SECRET` generated on the VM. The stack's `.env` is never read and its secret is never used. No `REDIS_ADDR`, `GAME_DB_URL` or `NAKAMA_*`: in-memory player store, no registry, noop events, as the G1 A/B. |
| Stated difference from I1 | I1's server was the stack's container with Postgres and Redis behind it. This record's is in-memory (as the G1 A/B). The anchor cell (3.5) measures whether the session still ties to I1; it does not separate this difference from the others. |
| `/status` read-back | Before every run, and the run does not start otherwise: `sim_critical_hz` 60, `sim_world_hz` 15, `sealed_required` true, `aoi_radius` 50, `importance_profile` legacy, `capacity` 450. |
| Fresh process per run | The container is removed and recreated before every run (I1 recreated its container before every run too) and removed at cleanup. |
| Load generator | The separate-host generator, `c7i-flex.large` (2 vCPU), same VPC and availability zone, the I1 generator instance. It is `stopped` before the session, started from `stopped` only for the run window, and stopped at cleanup and **verified stopped** with `describe-instances`. |
| Generator binary | One `backend/loadtest` binary built on the workstation **at the pre-registration commit** of this record, clean tree: `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath`. Its sha256 and `go version -m` go into `build-metadata.txt` in the results directory; the driver refuses a binary with another hash. |
| Generator flags | `-join direct -sealed -encoding proto -movement cluster -baseline-entities 300 -duration 60s -warmup 5s -ramp 20 -gameserver-addr <server private address>:9600 -server-id gs-dotnet-map_01 -gateway-metrics '' -gameserver-metrics http://<loopback>:9101/metrics`, plus `-players N` per level. The mix is I1's "engaged" mix: up to `min(300, 30 + 45 × players)` enemies, 300 from 25 players up, all inside the 50-unit AOI. |
| Network paths | **Gameplay:** KCP/UDP direct over the VPC to the server's private address, port 9600. That needs **one temporary ingress rule** on the server host's security group: UDP 9600 from the generator's private `/32` only, description `temp g1-cpu-shapes 2026-12-23`, created at `prepare`, revoked at cleanup, revocation verified with `describe-security-group-rules`. **Metrics and `/status`:** never a TCP security-group rule. They reach the generator through the SSH tunnel relay of the g5 driver (`2026-12-22-g5-dc1-cells/driver.py`): `ssh -L` from the workstation to the server's loopback 9601, `ssh -R` to the generator's loopback port 9101. SSH reuses the existing rules; if the operator's address is not covered, a `/32` SSH rule is added the same way and revoked the same way. The 1 Hz server-side samplers read the server's own loopback. |
| Gateway / TLS | Not in the measured path (`-join direct`). Sealing is on and in the path. |

### 2.2 Shapes

| Shape | `--cpus` | `--memory` | .NET `ProcessorCount` (runtime rule) | GC heaps | Role |
|---|---|---|---|---|---|
| `cpu050` | 0.5 | 256m | 1 (a fractional quota is rounded up) | 1 (server GC with one heap, workstation-like) | one variable against I1: the quota |
| `cpu100` | 1 | 256m | 1 | 1 | I1's shape: the **anchor** (100 players) and the **idle controls** |
| `cpu200` | 2 | 512m | 2 | 2 server-GC heaps and GC threads | upper-side probe; quota and memory both changed |

- `ServerGarbageCollection=true` is set in `GameServer.csproj`. The `ProcessorCount` and heap
  column is **the runtime rule, not an observation**. If `/status` or the server log shows
  `Environment.ProcessorCount`, section 4 records the value read; otherwise the column stays a
  stated rule.
- `GAMESERVER_GATHER_WORKERS` is left at its default 1 (serial gather) in every shape.
- **Why `cpu200` has 512 MiB.** With two server-GC heaps and a bracket that may reach 250
  players, the 256 MiB limit (GC hard limit about 75% of it, 192 MiB) would sit inside the
  bracket: I1's working set was 162 MiB at 200 players with one heap. A failure there would be
  a memory reading, not a CPU reading. So `cpu200` changes two things. At or below 200 players
  the memory limit is not expected to bind at either size, but **this record cannot separate
  the memory change from the CPU change** in any `cpu200` figure.

### 2.3 What a 2-vCPU container on a 2-vCPU host can and cannot conclude

- **The quota equals the host's CPU count, so it is no limit.** CFS throttling is expected to
  stay near 0 and **is not informative**: a zero throttled share at `cpu200` does not mean the
  container had all the CPU it wanted.
- **The binding resource is the host, not the quota.** The container competes with the
  co-tenants (I1's control read 16-17.5% host busy; today's host is busier, `load1` 4.76 at
  05:21Z) and with this session's own samplers. What `cpu200` reads is **"this code given the
  whole shared host"**, an upper-side probe.
- **It cannot conclude** what a 2-vCPU container does on a larger host (where the quota binds
  and the cores are not shared), on a dedicated host, or with `GAMESERVER_GATHER_WORKERS` above
  1. The tick thread is one thread: extra CPU helps GC, KCP, sealing and the per-connection
  encode tasks, not the tick work itself. The `ProcessorCount` and server-GC change (2.2)
  comes with the shape and is not separated from it.
- The G1 A/B's no-CPU-limit arm on a **dedicated** `c7i-flex.large` read 5.86 (5.13-6.33) ms
  at 100 players (`g1ab-20261216-b-nocap-p100-r1..r3`), +27% against the capped 1-vCPU arm in
  the same session. That is the nearest earlier reading to `cpu200` and the reason the
  expectation in 3.3 does not assume that more CPU lowers p99 at 100 players.

### 2.4 Helpers and results

Helpers in [`2026-12-23-g1-cpu-shapes/`](2026-12-23-g1-cpu-shapes/), written in a sibling
change before any run. Their `--help` output is authoritative for flags; the roles are:

| Command | Role |
|---|---|
| `driver.py inspect` | Read-only pre-flight: hold state, CI runs in progress, image id and revision, port use, generator state, host load. Changes nothing. |
| `driver.py prepare` | After the run lead's slot only: takes the deploy hold, adds the temporary UDP rule, starts the generator from `stopped`, checks image, ports and binary hash, writes the mode-0600 env file, opens the SSH tunnel relay. |
| `driver.py run <run id>` | One cell: recreate `g1cs-gs` at the shape of the run id, readiness and `/status` checks, pre-run host gate, samplers on both hosts, loadtest on the generator (none for an idle control), co-tenant state before and after. |
| `driver.py next` | Prints the next cell from the results so far, by the order in 3.7 and the bracket rule in 3.8, so the choice is mechanical and pre-registered. |
| `driver.py fetch` | Copies a run's evidence to the workstation and **redacts it before it is written locally** (3.11). |
| `driver.py cleanup` | Removes `g1cs-gs`, shreds the env file, removes this session's directory on the VM, clears this task's deploy hold (and only this task's). |
| `driver.py finish-cloud` | Stops the generator and verifies `stopped`; revokes the temporary rule(s). |
| `driver.py revoke-rule` | Revokes one temporary rule by its description, for a partial cleanup. |
| `driver.py verify-cleanup` | Reads back: no `g1cs-gs`, no env file, no hold of this task, generator `stopped`, no temporary rule. |
| `driver.py audit` | Greps the results directory and this record for IPv4 addresses (dotted and hex), instance, security group, subnet, VPC and AMI ids, internal host names and the key path. It must print zero hits before a commit. |
| `analyze.py` | Computes every figure in section 5 from the raw files (window = `started` + ramp + 5 s warmup, 60 s long), the per-level medians and ranges, the drift check, the anchor tie and the bracket per shape and threshold. |

Raw evidence: `backend/loadtest/results/2026-12-23-g1-cpu-shapes-<short sha of the
pre-registration commit>/`, `server/<run id>/` and `generator/<run id>/`, append-only (an
INVALID or failed run is kept, not deleted).

## 3. Expected values (written before the run)

Reference points (all on this harness and mix, three runs per level):

| Source | Shape / host | 25 | 50 | 100 | 125 | 150 | 200 |
|---|---|---|---|---|---|---|---|
| I1 p99 (ms) `i1-20261210-p*` | 1 vCPU / 256 MiB, this shared VM | 0.99 | 2.42 | 7.36 (6.57-7.90) | 9.37 | 18.38 | 24.05 |
| I1 container CPU median (% of 1-vCPU quota) | same | 7.6 | 14.6 | 33.8 | 45.9 | 62.6 | 94.7 |
| I1 CFS throttled share | same | 0% | 0% | 0% (0-0.3%) | 1.5% | 6.0% | 48.3% |
| I1 downstream per client (KiB/s) | same | 28.4 | 38.5 | 56.9 | 66.8 | 75.3 | 89.2 |
| I1 working set (MiB, loadtest scrape) | same | 76 | 84 | 105 | 111 | 142 | 162 |
| G1 A/B develop capped p99 (ms) `g1ab-20261216-b-*` | 1 vCPU / 256 MiB, dedicated `c7i-flex.large` | 0.93 | 2.22 | 4.59-4.61 | - | - | - |
| G1 A/B no CPU limit p99 (ms) `g1ab-20261216-b-nocap-p100-r1..r3` | no quota, dedicated `c7i-flex.large` | - | - | 5.86 (5.13-6.33) | - | - | - |

I1's generator CPU was about 0.25 percentage points of its 2 vCPU per player (21% at 100,
36% at 150, 52.5% at 200, median).

The working hypothesis is **"the 0.5 vCPU quota binds from about 75 players and moves both
brackets down by about one level step against I1; at 2 vCPU on this host the quota does not
bind, the host does, and both brackets move up by at most one or two level steps"**.

### 3.1 Gates and thresholds

From `READINESS-GATES.md` G1, as I1 3.1:

| Gate | Threshold | Status of the threshold |
|---|---|---|
| G1 base-tick p99, proposed | `< 8.33 ms` (half of `1 / SIM_CRITICAL_HZ`) | **ASSUMPTION** (ADR-7 "half the budget for GC and spikes", A4 OE-01 proposal) |
| G1 base-tick p99, full budget | `< 16.67 ms` (`1 / SIM_CRITICAL_HZ`) | the budget itself |
| G1 overruns | zero sustained overruns at steady state | ADR-7 |
| G2 downstream | `< 50 KB/s` per client at the declared mix | reported only; G2 is not the object of this record |

Both G1 thresholds are read for every level of every shape. Units as I1: loadtest prints
KiB/s, the G2 threshold is KB/s; both are given.

**Absolute bounds** checked beside the control: the 16.67 ms base-tick budget, the 66.7 ms
world period, the 100 ms CFS period, each shape's quota (0.5 / 1 / 2 vCPU) and memory limit
(256 / 256 / 512 MiB), the host's 2 vCPU.

### 3.2 Instruments

As I1 3.2, with these differences:

| Quantity | Instrument | Notes |
|---|---|---|
| Tick p50 / p95 / p99 / mean | `gameserver_tick_duration_seconds`, bucket-differenced by loadtest over the 60 s window (`result.json` `server.tick_*`) | interpolated inside a bucket; edges 0.5, 1, 2.5, 5, 10, 25, 50, 75, 100, 250, 500, 1000 ms (I1 4.1) |
| Tick max | highest non-empty bucket (upper edge), "max ≤ N ms, bucket bound"; share of ticks above 10 / 25 / 50 ms | no tick-max gauge exists |
| Overruns | `gameserver_tick_overruns_total`, filtered `/metrics` at 1 Hz on the server host's loopback 9601; window delta and since-restart value | the series is absent (no HELP/TYPE line) until its first increment |
| Achieved tick | `/status` `achieved_tick_hz` at 1 Hz | monotonic |
| Container CPU, throttling | our container's cgroup `cpu.stat` every 2 s (`usage_usec`, `nr_periods`, `nr_throttled`, `throttled_usec`); `docker stats` **of `g1cs-gs` only** every 2 s | CPU given as % of the shape's quota **and** as % of one vCPU; throttled share = `nr_throttled / nr_periods` delta over the window |
| Memory | loadtest working-set scrape; `docker stats` max; `docker inspect` `OOMKilled`, `RestartCount` after every run | |
| Host CPU, steal, load, both hosts | `vmstat 1` per run on the server host and on the generator host; server `load1` | host busy = `us + sy` of 2 vCPU |
| Bandwidth, cadence, receive ratio | loadtest client-side `rx B/s/p`, snapshot interval p99, `snapshots_received_ratio`, KCP retransmit ratio | |
| Co-tenants | `docker ps -a` name, id, state, health, restart count of every container, before and after each run | the stop rule in 3.9 (b) |
| `ProcessorCount` | `/status` or the server's start log, if either shows it | otherwise the runtime rule in 2.2 |

Fewer samplers than I1 on purpose: I1's every-container `docker stats` loop was part of its
16-17.5% control host busy (I1 4.1). Here `docker stats` covers our container only.

### 3.3 Expected values per shape and level

Each cell is a point prediction with the range I would not be surprised by. "% of quota" is
the container's CPU over its own quota; "% of 1 vCPU" is the same quantity in cores × 100.

Reasons, once:

- **`cpu050`, 25-50 players:** the work is I1's (container CPU about 0.08-0.15 vCPU), well
  under 0.5 vCPU, so p99 near I1's, with a wider top of the range because a world-tick burst
  can exhaust a 50 ms-per-100 ms quota earlier than a 100 ms one.
- **`cpu050`, 75-150:** I1's 100-player work (0.34 vCPU median, 0.71 max) is 68% of a 0.5 vCPU
  quota at the median, and its bursts exceed the quota. So the quota binds between 50 and 75
  and is binding at 100. Above that the histogram records descheduled wall time (I1 7.1, 200
  players).
- **`cpu200`:** the quota never binds (2.3). The tick has the whole host, shared with the
  co-tenants. At 100 the G1 A/B no-limit arm read 5.86 ms on a dedicated host; this host is
  busier, but the in-memory store and the extra GC threads take work off the tick thread, so
  5.0 ms with a wide range. At 150-250 the host's two vCPU are what binds: I1's 200-player run
  needed more than one vCPU (quota-bound at 94.7%), so the container is expected at 100-130% of
  one vCPU at 200 and the host at 80-95% busy, where the tick thread waits for a CPU.
- **Bandwidth:** linear in AOI population as I1 (whole map inside the AOI at every level),
  so I1's per-level readings ±10%, interpolated for 75 and 250. A throttled container that
  sends fewer snapshots on time lowers the receive ratio and `rx B/s/p` (I1 7.2), which is
  expected at `cpu050` from 100 up.
- **Memory:** `cpu050` has one heap as I1, so I1's working set per level. `cpu200` has two
  heaps and a higher allocation rate at higher levels; it stays under 256 MiB at every level,
  so the 512 MiB limit does not bind.
- **Generator:** about 0.25 points of 2 vCPU per player (I1), so about 62% median at 250. A
  1 s maximum above 70% is expected at 200 and up (I1 had 72% at 200); the validity rule is on
  the median (3.6).

#### `cpu050` (0.5 vCPU / 256 MiB)

Base levels 25, 50, 100; bracket levels 75, 125, 150 run only when 3.8 selects them.

| | 25 | 50 | 75 | 100 | 125 | 150 |
|---|---|---|---|---|---|---|
| **base-tick p99 (ms)** | **1.0 (0.7-1.6)** | **2.6 (1.8-5.0)** | **6 (3.5-12)** | **15 (8-30)** | **> 20, quota-bound (15-45)** | **> 20, quota-bound (18-50)** |
| base-tick p50 (ms) | 0.3 (0.2-0.4) | 0.35 (0.25-0.5) | 0.35 (0.3-0.6) | 0.4 (0.3-1.0) | 0.5 (0.3-2) | 0.6 (0.4-3) |
| highest non-empty bucket | ≤ 5 ms | ≤ 10-25 ms | ≤ 50 ms | ≤ 75-100 ms | ≤ 100-250 ms | ≤ 100-250 ms |
| overruns in the window | 0 | 0 (0-2) | 2 (0-15) | 40 (10-150) | 100+ | 150+ |
| achieved tick (Hz) | 60.0 | 60.0 | 59.99 (59.9-60.0) | 59.95 (59.5-60.0) | 59.8 (58-60) | 59.5 (56-60) |
| container CPU median, % of 0.5 quota (% of 1 vCPU) | 15 (8) | 29 (15) | 47 (24) | 68 (34) | 90 (45) | 98 (49) |
| CFS throttled share of periods | 0% | 0-1% | 1-10% | 10-40% | 40-70% | 50-80% |
| server host busy above the control (points of 2 vCPU) | +5 to +7 | +9 to +11 | +12 to +17 | +18 to +22 | +20 to +27 | +20 to +28 |
| generator CPU median (% of 2 vCPU) | 6 | 10 | 16 | 21 | 27 | 36 |
| downstream per client (KiB/s) | 28.4 (25.5-31.3) | 38.5 (34.7-42.4) | 47.7 (43-52.5) | 56.9 (48-62.6), lower if throttled | 66.8 (50-73.5) | 75.3 (55-82.8) |
| receive ratio | ~1.0 | ~1.0 | 0.98-1.02 | 0.93-1.01 | 0.85-1.0 | 0.80-1.0 |
| working set (MiB) | 76 (60-100) | 84 (70-105) | 95 (75-120) | 105 (85-130) | 111 (90-140) | 142 (110-180) |
| G1 at 8.33 ms | PASS | PASS | PASS (uncertain) | **FAIL** | FAIL | FAIL |
| G1 at 16.67 ms | PASS | PASS | PASS | PASS (uncertain) | **FAIL** | FAIL |

**Predicted `cpu050` bracket:** at 8.33 ms last pass **50 or 75** / first fail **75 or 100**;
at 16.67 ms last pass **75 or 100** / first fail **100 or 125**. Predicted first CFS throttling
between 50 and 75. The overrun counter is expected to read non-zero at `cpu050` p100, which is
the positive control of 3.6.

#### `cpu200` (2 vCPU / 512 MiB)

Base levels 100, 150, 200; bracket levels 125 and 250 run only when 3.8 selects them.

| | 100 | 125 | 150 | 200 | 250 |
|---|---|---|---|---|---|
| **base-tick p99 (ms)** | **5.0 (3.5-8.0)** | **6.5 (4.5-11)** | **8 (5-14)** | **13 (7-25)** | **20 (10-40)** |
| base-tick p50 (ms) | 0.35 (0.25-0.5) | 0.35 (0.25-0.5) | 0.35 (0.3-0.6) | 0.4 (0.3-0.8) | 0.5 (0.3-1.5) |
| highest non-empty bucket | ≤ 25 ms | ≤ 25-50 ms | ≤ 50 ms | ≤ 50-75 ms | ≤ 75-250 ms |
| overruns in the window | 0 (0-3) | 1 (0-6) | 4 (0-20) | 20 (2-80) | 60 (10-200) |
| achieved tick (Hz) | 60.0 | 60.0 | 59.99 | 59.98 (59.9-60.0) | 59.95 (59.5-60.0) |
| container CPU median, % of 1 vCPU (% of 2 quota) | 38 (19) (30-50) | 52 (26) (40-65) | 68 (34) (55-85) | 115 (58) (100-130) | 150 (75) (120-180) |
| CFS throttled share of periods | ~0 (< 1%), not informative (2.3) | ~0 | ~0 | ~0 (< 2%) | ~0 (< 3%) |
| server host busy, total (% of 2 vCPU) | control + 22 to 28 | control + 28 to 35 | control + 36 to 45 | 80-95 | 90-100 |
| server host steal (%) | < 2 | < 2 | < 3 | < 5 | < 8 |
| generator CPU median (% of 2 vCPU) | 21 | 27 | 36 | 52.5 | 62 (55-75; INVALID if the median exceeds 70) |
| downstream per client (KiB/s) | 56.9 (51.2-62.6) | 66.8 (60.1-73.5) | 75.3 (67.8-82.8) | 89.2 (80.3-98.1) | 100 (85-110) |
| receive ratio | ~1.0 | ~1.0 | 0.98-1.02 | 0.95-1.01 | 0.90-1.01 |
| working set (MiB) | 120 (90-170) | 135 (100-185) | 155 (115-210) | 180 (135-240) | 205 (150-256) |
| G1 at 8.33 ms | PASS | PASS | PASS (uncertain) | **FAIL** | FAIL |
| G1 at 16.67 ms | PASS | PASS | PASS | PASS (uncertain) | **FAIL** (uncertain) |

**Predicted `cpu200` bracket:** at 8.33 ms last pass **100 or 150** / first fail **150 or 200**;
at 16.67 ms last pass **150 or 200** / first fail **200 or 250**, with a real chance that 250 is
generator-bound (3.8). Working set below 256 MiB at every level; the 512 MiB limit is not
expected to bind.

#### Anchor `cpu100` at 100 players (1 vCPU / 256 MiB)

| | expected |
|---|---|
| **base-tick p99 (ms)** | **6.0 (4.3-8.5)**: between the G1 A/B's dedicated-host 4.6 and I1's 7.36 on this host, because the store is in-memory (as the G1 A/B) but the host is shared (as I1) and busier today |
| container CPU median (% of quota) | ~34 (28-42) |
| CFS throttled share | < 1% |
| overruns in the window | 0-3 (isolated) |
| downstream per client (KiB/s) | 56.9 (51.2-62.6) |
| working set (MiB) | 105 (85-130) |
| G1 at 8.33 / 16.67 ms | PASS / PASS |

### 3.3.1 Predicted run-to-run spread

- Bandwidth: ±3% across the three runs of a level up to 150 unless the container is throttled;
  ±6% at 200 and above, and at `cpu050` from 100 up.
- Tick p99: ±20% at levels where the container is below about 60% of its quota (`cpu050` at
  25-50, `cpu200` at 100-150, the anchor); at a level where throttling starts (`cpu050` at
  75-100) or the host saturates (`cpu200` at 200-250) the spread can be a factor 1.5-2. I1's
  high levels were the most reproducible (1.02-1.13×), so that factor is the top, not the point.
- Container CPU median: ±5 percentage points of the quota.
- Anchor across r1, r2, r3 (spread over the session): ±20% on p99; a larger spread is a drift
  signal and is read with 3.4.

### 3.4 Control arm and drift check

**Same image, same session, same host, generator idle, no players.** Two runs:

| Run id | When | Content |
|---|---|---|
| `g1cs-20261223-c0-idle-r1` | first run of the session | `cpu100` container recreated, 20 s settle, 60 s of server-side sampling only (no loadtest process): `/status` 1 Hz, filtered `/metrics` 1 Hz, cgroup `cpu.stat` and `docker stats` of `g1cs-gs` every 2 s, `vmstat 1` on both hosts, co-tenant state before and after |
| `g1cs-20261223-c0-idle-r2` | last run of the session, after `cpu100-p100-r3` | the same |

Expected for both: `players_online 0`, `connections 0`, `entities` 6, every tick in the first
bucket (`<= 0.5 ms`), achieved tick 60.0 Hz, container CPU about 1% of quota, memory 17-28 MiB,
throttled periods 0, host busy **16-40%** (I1 16.0-17.5%; today's host is busier and the
co-tenant share is the real unknown; above 40% the pre-run host gate in 3.6 stops the run),
steal below 1%.

**Drift check (as I1 3.4):** r2 matches r1 within host busy ±3 percentage points, container
CPU ±1 point, tick p99 in the same bucket, steal ±1 point, `load1` ±0.3. `load1` is a damped
average that lags the previous run (I1 5.1); a `load1`-only failure is reported with that
note. **If the drift check fails**, the record says so before any cross-shape comparison, and
each shape is compared only with the anchor runs adjacent to it in the order (3.7): `cpu050`
with `cpu100-p100-r1` and `-r2`, `cpu200` with `-r2` and `-r3`.

**Anchor tie rule.** The session **ties to I1** if the median p99 of
`g1cs-20261223-cpu100-p100-r1..r3` lies inside I1's 100-player range widened by 25%,
**4.9-9.9 ms** (I1 6.57-7.90 ms, `i1-20261210-p100-r1..r3`), **and** every anchor run passes
both 8.33 ms and 16.67 ms. Otherwise the session is stated as **not tied**, with the direction
(below or above I1), and the shapes are compared only with the anchor, never with I1's
numbers. A tie does not make I1's numbers and this session's interchangeable; it states that
the anchor reproduced inside the stated band.

### 3.5 Run ids

- Cells: `g1cs-20261223-<shape>-p<NNN>-r<k>`, `<shape>` one of `cpu050`, `cpu100`, `cpu200`,
  `NNN` the three-digit level, `k` 1-3. Examples: `g1cs-20261223-cpu050-p025-r1`,
  `g1cs-20261223-cpu200-p250-r3`, the anchor `g1cs-20261223-cpu100-p100-r1..r3`.
- Controls: `g1cs-20261223-c0-idle-r1`, `g1cs-20261223-c0-idle-r2`.
- A repeat of an INVALID run takes the next `k` (`-r4` for a level, `-r4` for the anchor),
  **one repeat only** per run. The INVALID run is kept in the raw results and listed in section
  4; its numbers appear nowhere else. A second INVALID makes that run NOT RUN with both reasons.

### 3.6 Validity (read before any value)

A run is **INVALID**, excluded from every aggregate and listed with its reason, when any of
these holds:

- **Start state:** the run did not start at `players_online 0`, `connections 0` and an
  advancing `current_tick`, followed by the 20 s settle; or the `/status` read-back (2.1)
  differs.
- **Pre-run host gate:** over the 20 s settle the server host's `vmstat` median `us + sy` is
  above **40% of 2 vCPU** or `load1` is above **3.0**. The driver then waits, re-checking every
  60 s, up to 10 min. If the gate still fails, the cell is **NOT RUN "host busy"** (not
  INVALID) and the series pauses for a manual look.
- **During the window:** server host steal above 10%; generator median CPU (`us + sy`, 60 s
  window) above 70% of its 2 vCPU, or generator steal above 10%; any player failed to join or
  dropped (`players_failed` above 0, `joined` below requested); snapshots-received ratio above
  1.05; our container restarted (counter reset, `RestartCount` changed).
- **Co-tenants:** any container of another project restarts or becomes unhealthy between the
  before and after reading (then the series also pauses, 3.9 (b)).

Server host `load1` **during** the window is recorded, not a validity rule: the `cpu200`
container itself raises it.

**Results, not exclusions:**

- **DEGRADED** (loadtest README "Verdict": tick p99 above 16.67 ms, more than 1% of ticks above
  50 ms, snapshot interval p99 above 133 ms, a join failure, receive ratio below 95%) is a
  failing reading and is quoted as one.
- **An OOM kill** is the result of that level ("memory-bound at N players"), not INVALID; the
  tick figures of that run are not read, and that shape's higher levels are not run (3.9 (d)).

**Zeros must be able to move.** The overrun counter is absent until its first increment. It is
proven live in this session only by a non-zero window or since-restart reading in some run
(expected at `cpu050` p100). If no run reads non-zero, "zero overruns" is reported as **not
demonstrated** rather than passed. CFS throttling at `cpu200` reading 0 is expected and is not
evidence of headroom (2.3); its positive control is `cpu050` (expected non-zero from 75).

### 3.7 Design and order

Three runs per level. Inside each shape's base levels the direction alternates (ascending,
descending, ascending) so that a linear host drift cancels out of the per-level median; the
anchor runs and the controls bound the drift that is not linear.

1. `g1cs-20261223-c0-idle-r1` (`cpu100`, no players)
2. `g1cs-20261223-cpu100-p100-r1` (anchor)
3. `cpu050` base rounds: 25, 50, 100 / 100, 50, 25 / 25, 50, 100
4. `cpu050` bracket levels selected by 3.8, three runs each, consecutive
5. `g1cs-20261223-cpu100-p100-r2` (anchor)
6. `cpu200` base rounds: 100, 150, 200 / 200, 150, 100 / 100, 150, 200
7. `cpu200` bracket levels selected by 3.8, three runs each, consecutive
8. `g1cs-20261223-cpu100-p100-r3` (anchor)
9. `g1cs-20261223-c0-idle-r2`

Every run: `g1cs-gs` removed and recreated at the run's shape, readiness, `/status`
read-back, 20 s settle with the pre-run host gate, then `-ramp 20`, `-warmup 5s` discarded,
`-duration 60s` measured. Tick and bandwidth are read over the 60 s window only. About 2.5 min
per run; 26-35 runs (9 + 0-6 `cpu050` bracket runs, 9 + 0-6 `cpu200` bracket runs, 3 anchor
runs, 2 controls, at most 9 repeats) is about 65-90 min of load.

### 3.8 Bracket rule (decided before any run; implemented by `driver.py next`)

"A level **passes**" a threshold only if **all three runs** pass it (p99 below the threshold)
**and** the overruns in each window are zero or isolated, never sustained. **Sustained** means
overrun increments in at least 3 distinct one-second sampling intervals of the 60 s window
(as `driver.py` computes it from the 1 Hz `/metrics` samples); fewer is isolated. A level with runs on
both sides is **mixed**: it counts as the first failing level and is labelled mixed, never
rounded to a pass. Each threshold is bracketed separately; the next level is picked from both
readings as below.

**`cpu050`** (base 25, 50, 100):

- If 100 **fails 8.33 ms**: run **75**.
- If 100 **passes 8.33 ms**: run **150**; if 150 fails 8.33 ms, run **125**.
- Full budget: if 100 fails 8.33 ms but passes 16.67 ms, run **125** too (if not already run).
- If 75 is run and passes 16.67 ms while 100 fails 16.67 ms, the 16.67 ms bracket is **75/100**.
- If 25 or 50 fails a threshold, the bracket for it is read from the base levels (25/50, or
  "first fail at 25, no passing level") and no lower level is run.

**`cpu200`** (base 100, 150, 200):

- If 200 **passes 8.33 ms**: run **250**.
- If 200 fails 8.33 ms and 150 passes: the 8.33 ms bracket is **150/200**.
- If 150 fails 8.33 ms: run **125**.
- Full budget: if 200 passes 16.67 ms, run **250** (if not already run).
- If 100 fails a threshold, the bracket is "first fail at 100, no passing level in this record".
- **250 is the highest level.** The generator's validity bound (median 70% of 2 vCPU, about
  0.25 points per player) makes 300 INVALID by prediction. A pass at 250 is written **"no
  failing level found up to 250; not bracketed (generator-bound)"** and is an **INCONCLUSIVE**
  bracket, not a pass. If 250 is INVALID on generator CPU, the same wording applies.

Per shape and threshold the outcome is one of: a bracket (last pass / first fail, with run
ids), INCONCLUSIVE (with reason and run ids: generator-bound, cells NOT RUN by the time stop
rule, a second INVALID), memory-bound at N, or INVALID.

### 3.9 Stop rules

The session runs only inside the VM slot the run lead granted: **06:30Z to 08:30Z on
2026-12-23, hard end**, started later if another lane still holds the deploy hold (the driver
waits for its release, never removes another task's hold). The deploy hold is taken with
`expires=` no later than **2026-12-23T08:30:00Z**, owner and task `g1-cpu-shapes`, no renewal.
(This replaces the planning figure of a 120-150 min hold from hold start; the run lead set the
fixed end.)

- **(a) Time.** No new cell starts if it cannot end before **08:05Z**. Time for
  `cpu100-p100-r3` and `c0-idle-r2` is reserved before 08:05Z: when only that reserve remains,
  remaining bracket levels are skipped and the two closing runs are run. Cleanup (container
  removal, env file shred, hold clear, rule revoke, generator stopped and verified) starts by
  **08:10Z** and finishes by **08:30Z**. Skipped cells are **NOT RUN**, never extended into
  the cleanup time, and the affected shape's bracket is INCONCLUSIVE with the reason.
- **(b) Co-tenant event.** A container of another project restarts or becomes unhealthy during
  a run: that run is INVALID and the series pauses for a manual look before the next cell.
- **(c) CI.** A `cd.yml` run or a `Nightly remote smoke` run in progress: wait, do not start a
  cell (the wait counts against rule (a)).
- **(d) OOM.** Any OOM kill is the result of that level ("memory-bound at N"), not INVALID, and
  that shape's higher levels are not run.
- **(e) Gate.** The hold is never taken, the generator never started and no rule added before
  the run lead granted the slot.
- **(f) Host busy.** A pre-run host gate that still fails after 10 min (3.6) pauses the series;
  the cell is NOT RUN "host busy".

The window is recorded in UTC in section 4: hold set, first run start, last run end, hold
cleared, generator stopped (verified), rule revoked (verified).

### 3.10 What this record cannot conclude, decided in advance

- **No players-per-server ceiling (ADR-7).** A bracket bounds a container shape on this host,
  not the server code. Do not quote any last passing level as a capacity.
- **Not real combat.** The bots walk and never attack; death, respawn, projectiles and loot are
  not in the load.
- **Not co-hosting.** One server container at a time; what two or more game-server containers
  do on one host is the `TIER-SIZING.md` 3.2 question, not this one.
- **Not a dedicated host.** The host is shared; the co-tenants' share of every tick figure is
  not measured, only bounded by the control.
- **Not other hosts or larger instance types.** In particular, 2.3: the `cpu200` shape is "this
  code given the whole shared host" and says nothing about a 2-vCPU quota on a larger host.
- **Not I1's store path.** In-memory store, no Redis, noop events (2.1); the anchor ties the
  session but does not separate this difference.
- **Memory and CPU are not separated at `cpu200`** (2.2), and the `ProcessorCount` / server-GC
  change comes with the shape.
- **Tick above about 60% of the quota is the container's, not the code's**: the histogram
  records descheduled wall time.
- **Max tick is a bucket bound.**
- **Generator-bound at high levels**: a pass at 250 is not a bracket.
- **No G6** (`-join direct`), and **G2 is reported, not judged** here.

### 3.11 Confidentiality and shared-VM conduct

- No IPv4 address, host name, instance id, security group, subnet, VPC or AMI id, key path,
  secret or price in any committed file, the helper sources included. The driver takes instance
  ids, the key path and the region from the environment (`G1CS_SERVER_INSTANCE`,
  `G1CS_GENERATOR_INSTANCE`, `SSH_KEY`), resolves addresses in memory, and redacts every
  evidence file (IPv4 in dotted and hex form, `i-` ids, `sg-`, `subnet-`, `vpc-`, `ami-` ids,
  internal `ip-<address>` host names, EC2 internal DNS names, the key path) before it
  is written locally. `driver.py audit` must print zero hits on the results directory and this
  record before a commit. Hosts are named by role and type only.
- Hold file path from the `DEPLOY_HOLD_FILE` repository variable (default
  `/home/gha-runner/deploy-hold`); the driver also refuses if the legacy path exists. Owner and
  task `g1-cpu-shapes`. Another task's hold is never removed. Our hold is cleared right after
  `c0-idle-r2`. A hold pauses the CI runners on that host, so it covers the run window only.
- Nothing on the VM is restarted, deployed, pruned or removed except our container, our session
  directory and our env file (shredded). No upgrade and no new paid resource.

## 4. Session facts

Raw evidence: [`backend/loadtest/results/2026-12-23-g1-cpu-shapes-95ea3b8/`](../../loadtest/results/2026-12-23-g1-cpu-shapes-95ea3b8/)
(`session-state.json`, `summary.json`, `server/<run id>/`, `generator/<run id>/`, `cleanup/`).
The session ran through the Claude Code Agent-tool fallback, because the Orca runtime was not
running all session; that changes no rule of sections 1-3.

### 4.1 Order of commits and VM actions

| Event | UTC | Source |
|---|---|---|
| Pre-registration commit `95ea3b83` (sections 1-3 and helpers) | 2026-12-23T05:56:35Z | `git log` |
| Commit `fb5e8011` (removes two `__pycache__` files of the helpers; no other file) | 2026-12-23T05:57:01Z | `git log`, `git show --stat fb5e8011` |
| Generator binary built at `fb5e8011`, clean tree | 2026-12-23T06:06:15Z | `build-metadata.txt` |
| First VM action (`prepare`) | 2026-12-23T06:30:50Z | `session-state.json` `prepare_utc` |

So every VM action and every reading below comes after the pre-registration commit.

### 4.2 The run window (UTC, 2026-12-23)

| Item | Start | End | Source |
|---|---|---|---|
| VM slot granted by the run lead | 06:30Z | 08:30Z (hard end) | 3.9 |
| Deploy hold (owner and task `g1-cpu-shapes`, `expires=2026-12-23T08:30:00Z`) | set 06:30:51Z | cleared 07:02:24Z | `deploy-hold.txt`, `cleanup/hold.txt` |
| Separate-host generator | started from `stopped` 06:30:58Z | stopped, verified `stopped` 07:03:35Z | `generator-start.json`, `session-state.json`, `cleanup/verify.txt` |
| Temporary UDP 9600 ingress rule (generator `/32` only) | created 06:31:06Z | revoked, 0 remaining, 07:02:34Z | `udp-rule.json`, `cleanup/rules.json` |
| Temporary SSH `/32` rule on the generator's group (4.4 item 1) | created 06:37:53Z | revoked, 0 remaining, 07:02:53Z | `ssh-access-generator.json`, `cleanup/rules.json` |
| `g1cs-20261223-c0-idle-r1` attempt (container up to removal) | 06:39:37Z | 06:49:30Z | `server/<run id>/container-*-utc.txt` |
| `g1cs-20261223-c0-idle-r2` attempt | 06:51:42Z | 07:01:35Z | same |
| Session ended (`INCONCLUSIVE: host busy`) | 07:02:01Z | | `session-state.json` `session_end` |
| Cleanup verified | 07:03:58Z | | `session-state.json`, `cleanup/verify.txt` (`errors: []`) |
| First load run start / last load run end | **none** | **none** | `cleanup/verify.txt` `first_run_start_utc` and `last_run_end_utc` are `null` |

The hold was held for 31 min 33 s and the generator ran for 32 min 37 s. No cell started a load
generator process. The hold was released about 88 minutes before the end of the slot.

### 4.3 Build, binary and host read at the session

- **Image**: `prepare` read the pinned id
  `sha256:a73d8d9817c5e48d3e388d17eeca2d508432fa1a53e71f4114011048947af381`, revision label
  `fe029dd4cba450170b63102b1afff2760839e8bb`, repo digest
  `rpg-mmo/gameserver-dotnet@sha256:a73d8d9817c5e48d3e388d17eeca2d508432fa1a53e71f4114011048947af381`,
  image created 2026-12-23T01:47:16Z. The stack's `rpg-gameserver` ran the same id and revision
  with 1 vCPU / 256 MiB (`session/image-check.txt`, `server/session/stack-gameserver.txt`). Both
  attempt containers were created from that id with 1 vCPU, 256 MiB, 256 pids, read-only, all
  capabilities dropped, user 65532 (`container-after.txt`), and were not OOM-killed or restarted.
- **Binary**: `loadtest` sha256 `a901d5dcc383751779b7461435646797a5e1419851603c3ed1b423dced78a6c2`,
  go1.27.0, `vcs.revision=fb5e8011…`, `vcs.modified=false` (`build-metadata.txt`); the
  generator's copy has the same hash (`generator/session/binary-sha256.txt`).
- **`/status` read-back** before each attempt matched 2.1: `sim_critical_hz` 60,
  `sim_world_hz` 15, `sealed_required` true, `aoi_radius` 50, `importance_profile` legacy,
  `capacity` 450, `players_online` 0, `connections` 0 (`status-before.json`). Start state:
  `ready players_online=0 connections=0 current_tick 60 -> 121` (r1) and `1 -> 61` (r2)
  (`ready.txt`).
- **`ProcessorCount`**: neither `/status` nor the server log shows it, so 2.2 stays the stated
  runtime rule, not an observation.
- **Hold file**: the path read from the repository setting was
  `/var/lib/rpg-deploy-control/deploy-hold` (`hold-path.txt`); no other task's hold was present
  at any poll (`hold-polls.ndjson`, three polls 06:07-06:30Z).
- **CI**: no `cd.yml` or `Nightly remote smoke` run was in progress at `inspect`, `prepare` or
  before either attempt (`ci/*.json`, all 80 listed runs `completed`).
- **Host**: the shared test VM read 2 vCPU, Docker 29.10.1 with cgroup v2 (`server/session/`);
  root filesystem 91% used at pre-flight 06:07Z (`preflight-server.txt`). Server and generator
  clocks NTP-synchronised (`server/session/chrony.txt`, `generator/session/time-sync.txt`).

### 4.4 Departures from sections 2-3, and why

1. **Generator SSH rule.** No existing rule covered the operator on the generator's security
   group, so `prepare` stopped at the generator SSH step (06:38:47Z). A temporary `/32` SSH rule
   was added with `driver.py authorize-ssh generator` (README step 4; 2.1 allows it) and the
   remaining `prepare` steps were re-run unchanged from a private copy of the tail of
   `_prepare_rest`. No helper file changed (`session-state.json` `deviations`). The rule was
   revoked and verified at cleanup (4.2).
2. **Binary commit.** 2.1 names the pre-registration commit (`95ea3b83`). The binary was built at
   `fb5e8011`, whose only change is the removal of two compiled helper caches; `backend/loadtest`
   and `backend/shared` are identical between the two (`git diff 95ea3b8 fb5e8011 -- backend/loadtest
   backend/shared` is empty). No load ran with it.
3. **Run id `g1cs-20261223-c0-idle-r2`.** 3.5 and 3.7 reserve `c0-idle-r2` for the closing
   control after `cpu100-p100-r3`. Here the driver numbered the one retry of the **opening**
   control slot as `k=2`, so `c0-idle-r2` names a second attempt at the first control, not an
   end-of-session control. Both ids are NOT RUN; neither is a control reading.
4. **End of the series.** 3.9 (f) pauses the series after a failed gate. After the manual look
   (06:50:39Z, 4.5) one retry of the gate was made; when it failed too, the session was ended and
   the VM released (07:02:01Z) instead of keeping the deploy hold, which pauses the CI runners on
   that host, with no cell able to start. The remaining slot time (to 08:30Z) was not used.
5. **Receipt field.** `session-state.json` reads `hold_acquired: false` after the clear; the hold
   content written at 06:30:51Z is in `deploy-hold.txt` and its clearing in `cleanup/hold.txt`.

## 5. Results: validity before value

### 5.1 Every cell

| Run id | Role (3.7) | Validity | Reason |
|---|---|---|---|
| `g1cs-20261223-c0-idle-r1` | opening control, `cpu100` | **NOT RUN** | host busy: pre-run host gate failed for 10 min (`server/…/NOT_RUN.txt`) |
| `g1cs-20261223-c0-idle-r2` | retry of the opening control slot (4.4 item 3) | **NOT RUN** | host busy: pre-run host gate failed for 10 min |
| `g1cs-20261223-cpu100-p100-r1..r3` (anchor) | | **NOT RUN** | series ended host busy before the first cell |
| `g1cs-20261223-cpu050-p025`, `p050`, `p100` (`r1..r3`) and every bracket level | | **NOT RUN** | same |
| `g1cs-20261223-cpu200-p100`, `p150`, `p200` (`r1..r3`) and every bracket level | | **NOT RUN** | same |
| closing control | | **NOT RUN** | same |

**No run is valid and no run is INVALID: no window was measured.** `summary.json` lists only
the two NOT RUN controls, with empty `levels` and `brackets`. No tick, CPU, throttling,
bandwidth or memory figure of this session exists, and none is written anywhere.

### 5.2 The pre-run host gate readings (validity instrument, not results)

The gate (3.6): over the 20 s settle the server host's `vmstat` median `us + sy` must be at most
40% of 2 vCPU and `load1` at most 3.0, re-checked every 60 s for up to 10 min. Each check is
20 one-second samples (`server/<run id>/gate-<n>-vmstat.log`, `gate-<n>-loadavg.txt`), read with
the attempt's idle `cpu100` container running and no `loadtest` process.

| Run id | Checks | `us + sy` median per check (% of 2 vCPU) | `load1` per check | Steal max | Verdict |
|---|---|---|---|---|---|
| `g1cs-20261223-c0-idle-r1` (06:39:45-06:49:28Z) | 10 | 59.0, 49.5, 57.0, 51.5, 59.5, 53.0, 58.0, 65.5, 55.0, 48.5 | 0.92-1.74 | 1% | 10 of 10 fail on `us + sy` |
| `g1cs-20261223-c0-idle-r2` (06:51:50-07:01:33Z) | 10 | 63.5, 53.5, 51.0, 55.0, 58.0, 48.5, 50.5, 56.5, 54.0, 48.5 | 0.87-2.00 | 1% | 10 of 10 fail on `us + sy` |

- **20 of 20 checks failed**, every one on `us + sy` (medians 48.5-65.5%); `load1` passed in all
  20 (0.87-2.00 against 3.0), and steal stayed at or below 1%, iowait at or below 2%.
- The 400 one-second samples are bimodal: 138 below 25%, 54 at 25-49%, 208 at 50% or above
  (range 4-98%). In the first check the host alternates between about 10% and 65-80% in runs of
  about 5 s (`gate-1-vmstat.log` of `c0-idle-r1`). That shape is periodic co-tenant work, not a
  steady background; its source is not identified (section 8).
- **Co-tenants**: every container's name, id, state, health and restart count were identical
  before and after each attempt (`cotenants-before.txt` and `cotenants-after.txt`); none
  restarted or became unhealthy, so stop rule 3.9 (b) did not apply.

### 5.3 Controls, drift check, anchor tie and the zero checks

- **Controls**: both NOT RUN. The **drift check is not evaluated** (no r1 to compare with).
- **Anchor tie (3.4)**: **not evaluated**; no anchor run. The session neither ties to I1 nor is
  shown not to tie.
- **Overrun counter**: not demonstrated live in this session (`summary.json`
  `overrun_counter_demonstrated: false`); no run could read it.
- **CFS throttling positive control** (`cpu050` from 75): not run.

## 6. Bracket and throttling per shape

| Shape | 8.33 ms bracket | 16.67 ms bracket | Throttled share | Outcome |
|---|---|---|---|---|
| `cpu050` (0.5 vCPU / 256 MiB) | **NOT BRACKETED** | **NOT BRACKETED** | not measured | **INCONCLUSIVE**: host busy at the pre-run gate, no cell run (`g1cs-20261223-c0-idle-r1`, `g1cs-20261223-c0-idle-r2` NOT RUN) |
| `cpu200` (2 vCPU / 512 MiB) | **NOT BRACKETED** | **NOT BRACKETED** | not measured | **INCONCLUSIVE**: same reason and run ids |
| `cpu100` anchor at 100 (1 vCPU / 256 MiB) | not run | not run | not measured | **INCONCLUSIVE**: same reason and run ids |

These are the 3.8 outcome "INCONCLUSIVE with reason and run ids". They are not FAIL and not
PASS for any level of any shape.

## 7. Expected versus measured

Only quantities that were read are compared. Every per-shape expectation of 3.3 and 3.3.1 is
**not tested** (no cell ran); they stay as written and are not marked right or wrong.

| Expectation (section) | Expected | Read | Mark |
|---|---|---|---|
| Control host busy (3.4) | 16-40% of 2 vCPU, "today's host is busier" | gate medians 48.5-65.5% with our idle container only (5.2) | **[WRONG]**: above the top of the range in 20 of 20 checks |
| Host `load1` (2.1 fact at 05:21Z: 4.76; gate bound 3.0) | not an expected value; the gate bound | 0.87-2.00 at every check | `load1` was **not** the binding part of the gate; `us + sy` was |
| Number of runs (3.7) | 26-35 runs, about 65-90 min of load | 0 runs, 0 min of load | **[WRONG]**: no cell started |
| Steal (3.4 control) | below 1% | at most 1% | consistent |
| Co-tenant events (3.9 b) | none implied | none (5.2) | consistent |
| Control idle entities (3.4) | 6 | not read: `status-before.json` was taken before the settle (2 at tick 123 for r1, 0 at tick 1 for r2) | not tested |

## 8. Attribution of the host busy

What paid for the 48.5-65.5% is **not attributed**. What the evidence rules out and what it
leaves:

- **Not this session's server.** The only container of ours was the idle `cpu100` `g1cs-gs`,
  0 players, 0 connections; no `loadtest` process ran on either host. 3.4 expects such a
  container at about 1% of its 1-vCPU quota, about 0.5 points of the host's 2 vCPU; its own
  share was not sampled, because no control window ran.
- **Not CI deploys.** No `cd.yml` or `Nightly remote smoke` run was in progress (4.3).
- **Not a co-tenant restart or health change** (5.2).
- **Left: co-tenant work.** The manual look at 06:50Z (`session-state.json` `resumes`) recorded
  the host at about 50% `us + sy` with our container removed, and `dockerd` alone at 0.75-1.1 of
  a core, read as Docker API activity of other lanes. That reading is the operator's note, not a
  sampled file; the `ps` snapshots in `top-before.txt` give `dockerd`'s lifetime average (34.1%),
  which says nothing about the minute. Which co-tenant drives the periodic ~5 s bursts is not
  measured.
- The same shared VM read 71.0% and 74.5% busy with no player in the Q2 controls of 2026-12-21
  (`q2co-20261221-s4-c0-r1`, `q2co-20261221-s4-c0-r2`) and about 99% before the tenant existed in
  Q2 session 5 on 2026-12-22 (`TIER-SIZING.md` 3.2). This session's readings fit that history;
  I1's 16.0-17.5% (`i1-20261210-c0-idle-r1`, `-r2`) is no longer this host's idle state.

## 9. Gate readings

| Gate | `cpu050` | `cpu200` | `cpu100` anchor |
|---|---|---|---|
| G1 base-tick p99 `< 8.33 ms` (ASSUMPTION) | NOT READ | NOT READ | NOT READ |
| G1 base-tick p99 `< 16.67 ms` | NOT READ | NOT READ | NOT READ |
| G1 zero sustained overruns | NOT READ (counter not demonstrated) | NOT READ | NOT READ |
| G2 downstream (reported only) | NOT READ | NOT READ | NOT READ |

Run ids: `g1cs-20261223-c0-idle-r1`, `g1cs-20261223-c0-idle-r2` (both NOT RUN, host busy). No
gate value or status changes from this session; G1's "other container CPU shapes" item stays
open.

## 10. What still cannot be concluded

Everything 3.10 lists, and in addition, because no cell ran:

- **Nothing about either shape.** No bracket, no throttling share, no CPU or memory reading for
  0.5 or 2 vCPU. `TIER-SIZING.md`'s other-quota cells stay UNKNOWN.
- **Nothing about the session tie to I1.** No anchor ran, so whether today's host reproduces
  I1's 100-player reading is unknown.
- **No players-per-server figure (ADR-7)**, as before.
- **Not real combat, not co-hosting, not a dedicated host**: unchanged from 3.10.
- **Not why the host was busy** (section 8).
- **Not whether a quieter window exists on this VM.** Two 10-minute windows on one morning were
  read; nothing about other times of day.

## 11. Clean-up evidence

Files under [`cleanup/`](../../loadtest/results/2026-12-23-g1-cpu-shapes-95ea3b8/cleanup/).

- **Deploy hold**: absent after the clear at 07:02:24Z (`hold.txt`: `deploy-hold-absent`). Only
  this task's hold was touched.
- **Server host**: `g1cs-gs` absent, env files shredded, session directory absent, UDP 9600 free
  (`hosts.txt`). The stack's `rpg-gameserver` and every other container were not touched.
- **Generator host**: generator env file shredded, session directory absent (`hosts.txt`).
- **Generator instance**: stop requested at cleanup (`generator-stop.json`: `running` ->
  `stopping`); read back `stopped` at 07:03:35Z (`session-state.json`
  `generator_final_state`, `verify.txt` `final_instances`). The server instance stays `running`
  (it is the shared VM).
- **Rules**: the temporary UDP rule (1 created, 0 remaining, 07:02:34Z) and the generator SSH
  rule (1 created, 0 remaining, 07:02:53Z) are revoked and verified; no server SSH rule was
  created (`rules.json`).
- **Verify**: `verify-cleanup` returned `errors: []` at 07:03:58Z (`verify.txt`).
- **Confidentiality**: `driver.py audit` over the results directory, this record and the helper
  sources printed zero hits before the evidence commit `5e6ff0a3` (153 files) and again after
  this write-up (the task lead's report holds the count).
- No image was built or pulled, nothing was pruned, deployed or restarted on the VM, and no
  paid resource was added or upgraded.

## 12. Next attempt (options, not decided)

Choosing among these is a plan decision for the run lead. None is pre-registered here, and
**any change to the 40% host gate or to the host roles is a new pre-registration, not an
amendment of sections 1-3**.

1. **A quieter window on the shared VM.** Same record, same helpers and gate, a new session with
   new run ids (a new date prefix). It needs a window in which the host reads at most 40% busy
   for 20 s with nothing of ours loaded; this morning offered none in 20 minutes, and the Q2
   controls of 2026-12-21/22 (section 8) suggest such windows are not common now. A cheap
   read-only `inspect` sampling of host busy at several times of day before asking for a slot
   would say whether one exists.
2. **The G1 A/B role reversal.** The separate `c7i-flex.large` instance as the dedicated server
   host (nothing else on it, as the G1 A/B of 2026-12-16), the generator on the shared VM. That
   removes the co-tenants from the server's CPU but changes the host family, puts the generator
   on the busy host (its 70% median validity bound would need checking per level), and makes
   `cpu200` "this code given a whole dedicated 2-vCPU host", still not a quota-bound reading
   (2.3). It cannot tie to I1 through an anchor on the same host; the G1 A/B's dedicated-host
   readings (`g1ab-20261216-b-p100-r1..r3`) would be the reference instead. This is a new
   pre-registration.
