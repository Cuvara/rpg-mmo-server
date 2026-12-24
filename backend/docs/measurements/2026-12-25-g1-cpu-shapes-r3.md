# G1 container CPU shapes, third attempt: 0.5 vCPU and 2 vCPU bracketed against a 1-vCPU anchor, dedicated server host (2026-12-25)

**Status: RECORD WRITTEN BEFORE THE FIRST RUN.** Sections 1-3 are committed before any VM action of the
session, read-only pre-flight and controls included; the commit that adds them, together with the helpers
in [`2026-12-25-g1-cpu-shapes-r3/`](2026-12-25-g1-cpu-shapes-r3/), is the proof of order. Sections 4 and later
are added after the session and must not change sections 1-3 except to mark which expectations were wrong.

This is the **third attempt** at the question of
[`2026-12-23-g1-cpu-shapes.md`](2026-12-23-g1-cpu-shapes.md) (the "first record", run ids `g1cs-20261223-*`:
INCONCLUSIVE, host busy, no cell run) and the follow-up of
[`2026-12-23-g1-cpu-shapes-retry.md`](2026-12-23-g1-cpu-shapes-retry.md) (the "retry", run ids
`g1csr-20261223-*`: reversal arm, 8 valid runs, 15 base slots NOT RUN by the time stop rule, both shapes
INCONCLUSIVE at both thresholds). **The first record, the retry and their helpers are not edited.** Everything
this record does not change is inherited from the first record's sections 2-3 and the retry's sections 2-3,
cited by number; the rules a reader needs to judge a result are restated here.

## 1. Claim under test

Where do the G1 base-tick p99 brackets (last passing level, first failing level, at `< 8.33 ms` and at
`< 16.67 ms`, zero sustained overruns) lie for

- `cpu050`: **0.5 vCPU / 256 MiB** (one variable against the 1-vCPU shape: the quota);
- `cpu200`: **2 vCPU / 512 MiB** (quota and memory limit both changed, first record 2.2);

with **three valid runs per level**, idle controls at the start and at the end of the session, and a
**1-vCPU / 256 MiB anchor cell at 100 players** (three runs, spread over the session)?

Everything about the roles is fixed in advance: **server = the separate `c7i-flex.large`** (nothing else on
it), **generator = the shared test VM** (`m7i-flex.large`). There is **no arm gate and no primary arm**: the
retry showed the shared VM failing 5 of 5 host-gate checks as a server, and the reversal arm is the only
design that has produced valid readings on this hardware. Consequences, decided here:

- The result is "this code given a whole dedicated 2-vCPU `c7i-flex.large`", not the shared VM and not a
  larger host. It answers a different question from I1's, and it **cannot tie to I1** (3.11).
- It is **not a capacity ceiling** (ADR-7). Its useful output is, per shape, a bracket or an honest
  INCONCLUSIVE with the reason, and the three-run anchor tie to the G1 A/B.
- The question this record adds to the retry's is **the per-game-server player ceiling, stated with run ids**
  (inventory row `server-capacity-ceiling`): what the bracket says is a bracket for one container shape on one
  host, never a number to quote as "players per server".

## 2. Object measured

### 2.1 Hosts, build, harness

Inherited from the retry 2.1 (and through it from the first record 2.1) unless stated:

| | |
|---|---|
| Hosts | **Server host**: the separate `c7i-flex.large` (2 vCPU), same VPC and availability zone, `stopped` before the session, started from `stopped`, stopped and verified `stopped` at the end, **never terminated**. **Generator host**: the shared test VM, `m7i-flex.large` (2 vCPU), with the live meta stack, the test-cloud stack, studio-hub, monitoring, the GitHub runners and other lanes. Hosts are named by role (`separate`, `shared`) in the helpers. |
| Server under test | One extra container `g1cs-gs` started with `docker run`, no compose project, no restart policy. The stack's `rpg-gameserver` and every other container on the shared VM is not touched. |
| Server image | **Pinned by image id, read at `prepare`, never hard-coded**: the id the shared VM's stack runs. `prepare` refuses it unless its revision label is an ancestor-or-equal of `origin/develop` (`git merge-base --is-ancestor`). The retry's helper had a hard-coded id from an earlier session and needed a mid-session fix (retry 4.5 item 1); this record's helpers have none. Section 4 records the id and revision read. The same image serves every shape, anchor and control. Nothing is built or pulled on either host. The image is copied host to host (`docker save <id>` on the shared VM piped through the workstation into `docker load` on the separate host), tagged `g1cs3/gameserver:pinned`, and the loaded id must equal the pinned id or the session stops. |
| Container flags | First record 2.1 unchanged: `--cpus/--memory` per shape, `--pids-limit 256 --read-only --tmpfs /tmp:rw,noexec,nosuid,nodev,size=16m --cap-drop ALL --security-opt no-new-privileges:true --user 65532:65532 -p 9600:9000/udp -p <loopback>:9601:9101/tcp --env-file <mode-0600 file>`. |
| Server config | First record 2.1 unchanged (in-memory store, sealed `require`, enemies on, AOI 50, legacy importance, 60/15/5 Hz, capacity 450, random per-session `JOIN_TOKEN_SECRET`). `/status` read-back before every run unchanged: `sim_critical_hz` 60, `sim_world_hz` 15, `sealed_required` true, `aoi_radius` 50, `importance_profile` legacy, `capacity` 450. |
| Fresh process per run | Container removed and recreated before every run, removed at cleanup. |
| Generator binary | **No new build** (the run lead's rule: no local builds). The binary is the first session's, built at `fb5e8011` from a clean tree (`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath`), sha256 `a901d5dcc383751779b7461435646797a5e1419851603c3ed1b423dced78a6c2`, go1.27.0. It is valid because `git diff --quiet fb5e8011 HEAD -- backend/loadtest backend/shared ':(exclude)backend/loadtest/results'` is empty (read empty at this record's base `763e2c15` while it was written, and checked again by `driver.py build` at the session, which also checks the hash and writes `build-metadata.txt`). The driver refuses another hash or a non-empty diff. It runs on the shared VM from the session directory. |
| Generator flags and mix | First record 2.1 / retry 2.1 unchanged (I1 "engaged" mix, `-join direct -sealed -encoding proto -movement cluster -baseline-entities 300 -duration 60s -warmup 5s -ramp 20`, `-players N`), with `-gameserver-metrics http://<loopback>:19601/metrics`. |
| Network paths | Gameplay: KCP/UDP direct over the VPC to the separate host's private address, UDP 9600, through **one temporary ingress rule on the separate host's security group**: UDP 9600 from the shared VM's private `/32` only, description `temp g1-r3 2026-12-25`, created at `prepare`, revoked at cleanup, revocation verified. Metrics and `/status`: SSH tunnel relay only, never a TCP rule (`-L` to the separate host's loopback 9601, `-R` onto the shared VM's loopback **19601**, checked free first). SSH `/32` rules are added only if the operator is not covered, with the same description, **kept until `verify-cleanup` has read everything back**, then revoked and read back as zero (departure 3.10 item 10). |
| Gateway / TLS | Not in the path (`-join direct`); sealing is on and in the path. |

### 2.2 Shapes

First record 2.2 unchanged: `cpu050` 0.5 / 256m, `cpu100` 1 / 256m (anchor and idle controls), `cpu200` 2 / 512m;
`ProcessorCount` and server-GC heap count are the runtime rule (1, 1, 2), not an observation;
`GAMESERVER_GATHER_WORKERS` default 1. `cpu200` changes memory and CPU together and this record cannot
separate them.

### 2.3 What `cpu200` and `cpu050` can and cannot conclude

- `cpu200` is the whole dedicated host: the quota equals the host's CPU count, so it is no limit; CFS
  throttling near 0 is not informative; it reads "this code given a whole dedicated 2-vCPU `c7i-flex.large`",
  not a 2-vCPU quota on a larger host. Its nearest earlier readings are the G1 A/B no-limit arm, 5.86
  (5.13-6.33) ms at 100 players (`g1ab-20261216-b-nocap-p100-r1..r3`), and the retry's one run, 7.14 ms
  (`g1csr-20261223-rv-cpu200-p100-r1`).
- `cpu050` is quota-bound from about 75-100 players. Above about 60% of its quota the histogram records
  descheduled wall time, the container's, not the code's (retry 8: 92 of 581 periods throttled at 100 players).
- **The generator can bind before the server does.** The shared VM idles at 25-45% with no load (retry
  controls: busy 70% and 58%) and the generator process needs about 0.18 points of 2 vCPU per player. From
  about 150 players the validity rule "generator idle at least 5%" (3.6) is expected to trip. This is a design
  property of the reversal arm, stated before the run (3.3), not a surprise to be explained afterwards.

### 2.4 Helpers and results

Helpers in [`2026-12-25-g1-cpu-shapes-r3/`](2026-12-25-g1-cpu-shapes-r3/), copied from the retry's helpers and
adapted, committed with this record. Their `--help` output and `README.md` are authoritative for flags. The
environment names hosts, never roles: `G1CS3_SHARED_INSTANCE`, `G1CS3_SEPARATE_INSTANCE`, `SSH_KEY`,
`AWS_REGION`, `G1CS3_PRIVATE_DIR`, `G1CS3_RESULTS`. **No code path starts, stops or restarts the shared VM**;
only the separate host is ever started (from `stopped`) and stopped.

| Command | Role |
|---|---|
| `driver.py slot --slot-start <UTC> --slot-end <UTC>` | Records the VM slot granted by the run lead (arguments, written to `slot.json` with a history of changes) and prints the derived bounds. Every other command that reaches a host refuses before the slot start. |
| `driver.py inspect` | Read-only pre-flight: CI runs in progress, hold state, the stack's image id and revision with the ancestor check, port use, both hosts' state, `docker ps -a`, `load1` and the runner units on the shared VM. Changes nothing. |
| `driver.py authorize-ssh <host>` | Adds a temporary SSH `/32` rule for the operator on that host's group, only if needed; one receipt per creation. |
| `driver.py build` | Does **not** build: checks the existing binary's sha256 and the source-identity diff, writes `build-metadata.txt`. |
| `driver.py prepare` | Free-plan check (`free-plan.json`, refused as UNKNOWN before anything starts), waits while another task holds the deploy hold (never removes it), pins the image, records the runner baseline, then the reversal setup (3.9 (g)). **No hold is set here.** |
| `driver.py next` / `run <cell>` | The mechanical order (3.7), bracket rule (3.8) and time stop rule (3.9); `run` refuses any cell but the next one. Per cell: per-cell hold (3.9 (j)), fresh container, per-cell host gate, samplers on both hosts, generator, evidence fetch, validity, runner state before, while held and after. |
| `driver.py fetch` | Copies evidence to the workstation and redacts it before it is written locally. |
| `driver.py cleanup` | Container, env files, session dirs, image tag, this task's hold, runner-restored check; revokes the **UDP** rule only. |
| `driver.py finish-cloud` | Stops the separate host and verifies `stopped`; revokes the UDP rule again. |
| `driver.py verify-cleanup` | Reads everything back with the SSH rules still in place, then revokes the SSH rules and reads them back as zero. |
| `driver.py audit` | Greps the results directory, this record and the helpers for IPv4 addresses (dotted and hex), instance, security-group, subnet, VPC and AMI ids, internal host names, the key path, and money or credit amounts. Zero hits before a commit. |
| `driver.py analyze` / `analyze.py` | Every figure of section 5 from the raw files: window, per-level verdicts, drift check, anchor tie, validity, bracket per shape and threshold. |

Raw evidence: `backend/loadtest/results/2026-12-25-g1-cpu-shapes-r3/<short sha of the pre-registration commit>/`
with `separate/<run id>/` (server side), `shared/<run id>/` (generator side), `shared/runners/`, `session/`,
`cleanup/`, `ci/`; append-only (INVALID and NOT RUN runs are kept).

## 3. Expected values (written before the run)

Reference points: the retry's reversal readings `g1csr-20261223-rv-*` (one run each, same host type, same
image source), the G1 A/B `g1ab-20261216-b-*` and `-b-nocap-*` (dedicated host, three runs per level), I1
`i1-20261210-p*` (shared VM as server; a different host, used only for the bandwidth and working-set shape).
Units: tick p99 in **ms**, container CPU in **% of the container's own quota**, throttled share in **% of CFS
periods in the 60 s window**, bandwidth in **KiB/s per client**, working set in **MiB**, generator CPU in
**% of the generator host's 2 vCPU**.

### 3.1 Gates and thresholds

Unchanged from the first record 3.1: G1 base-tick p99 `< 8.33 ms` (ASSUMPTION, ADR-7) and `< 16.67 ms` (the
budget), and zero **sustained** overruns at steady state (overruns in at least 3 distinct 1 s intervals of the
window are sustained; isolated ones are recorded). G2 `< 50 KB/s` per client is reported, not judged. Absolute
bounds checked beside the controls: 16.67 ms tick budget, 66.7 ms world period, 100 ms CFS period, each shape's
quota and memory limit, each host's 2 vCPU.

### 3.2 Instruments

Unchanged from the retry 3.2 (bucket-differenced tick histogram over the 60 s window, overruns from filtered
`/metrics` at 1 Hz, `/status` achieved tick, cgroup `cpu.stat` and `docker stats` of `g1cs-gs` only every 2 s,
`vmstat 1` on both hosts, the generator process's own CPU from `/proc/<pid>/stat` at 1 Hz, client-side
bandwidth and receive ratio, free-plan state), plus:

| Quantity | Instrument | Notes |
|---|---|---|
| Runner state per cell | `shared/runners/<run id>-before.txt`, `-paused.txt` (only when the per-cell hold was set), `-after.txt`: per `actions.runner.*` unit `is-active`, the `.paused` marker, `pgrep -u ghrunner -x Runner.Worker` count | **Recorded, not a validity rule.** Tells whether CI work was inside the shared VM's busy, and whether the hold paused anything. The retry's runner readings queried names the note did not recognise; these print the full unit name. |
| Co-tenants, both hosts, per run | `cotenants-before.txt` and `-after.txt` on **the separate host and on the shared VM** (`docker inspect` of every container: state, health, restart count, start time, OOM flag) | The retry took it on the server host only (retry 4.5 item 8). |
| Cell hold | `session-state.json` `runs[].runner`: workers before, hold set or the reason it was not, hold cleared time, units active while held and after | |

### 3.3 Expected values per shape and level

Reasons, once: the separate host read about 35% below I1 at 1 vCPU (G1 A/B 4.59-4.61 ms against I1's 7.36 ms at
100 players); the retry's reversal anchor read 4.93 and 4.69 ms; `cpu050` doubles the container's CPU share per
player, so its quota binds between 75 and 100 players and the overrun counter is the first thing to move;
`cpu200` is the whole host and the one retry run at 100 read **above** the anchor (7.14 against 4.8 ms, the
direction of the G1 A/B no-limit arm, +27%), so more CPU is not expected to lower p99 at 100.

**What the retry's expectations got wrong, applied here** (retry 7): at `cpu050` 100 the 16.67 ms threshold
failed on **sustained overruns** while the p99 (8.60 ms) was below it, so the expected 16.67 ms result at 100 is
FAIL via overruns, not PASS; `cpu200` 100 read above the anchor and above its point estimate (7.14 against 5.5),
so the `cpu200` points below are raised; the shared VM's idle median fell to 14% at 100 players, so the
generator rule is expected to bind sooner than the retry predicted; run time was 3.5 min per run, so the time
budget (3.9 (a)) uses the observed cadence.

| Shape | Level | base-tick p99, ms (range) | container CPU median, % of quota | CFS throttled share | G1 8.33 / 16.67 |
|---|---|---|---|---|---|
| `cpu100` anchor | 100 | **4.8 (3.8-5.8)** | 32 (26-38) | < 1% | PASS / PASS, overruns 0 (0-2) |
| `cpu050` | 25 | **1.0 (0.7-1.6)** | 15 (10-20) | 0% | PASS / PASS |
| `cpu050` | 50 | **2.3 (1.7-3.5)** | 28 (22-35) | 0-1% | PASS / PASS |
| `cpu050` | 75 | **4.8 (3.0-9)** | 47 (35-60) | 1-8% | PASS (uncertain) / PASS |
| `cpu050` | 100 | **8.6 (6.5-14)** | 65 (55-80) | 10-25% | **FAIL** (a mixed level is possible) / **FAIL** via overruns (uncertain) |
| `cpu050` | 125 | **15 (9-35), quota-bound** | 85 (70-100) | 30-60% | FAIL / FAIL |
| `cpu050` | 150 | **22 (13-50), quota-bound** | 95 (80-100) | 45-80% | FAIL / FAIL |
| `cpu200` | 100 | **7.0 (5.0-9.5)** | 20 (16-26) | ~0, not informative | PASS (uncertain) / PASS |
| `cpu200` | 125 | **8.5 (5.5-13)** | 25 (19-33) | ~0 | FAIL (uncertain) / PASS |
| `cpu200` | 150 | **10 (6.5-16)** | 30 (22-40) | ~0 | FAIL / PASS (uncertain) |
| `cpu200` | 200 | **16 (9-30)** | 42 (32-58) | ~0 (< 2%) | FAIL / at the threshold |
| `cpu200` | 250 | **26 (14-50)** | 55 (42-75) | ~0 (< 3%) | FAIL / FAIL |

Other expected quantities:

| Quantity | Expected |
|---|---|
| Overruns (sustained = in at least 3 distinct seconds) | anchor 0 (0-2); `cpu050` 25-50: 0; 75: 0 (0-6, isolated); **100: 15 (3-60), sustained in at least 2 of 3 runs** (the positive control; retry 19 in 8 s); 125-150: more than 50, sustained; `cpu200` 100-150: 0 (0-3, isolated); 200: 0-10 |
| Downstream per client, KiB/s (±10%) | 28 (25-31) at 25; 38 (34-42) at 50; 47 (42-52) at 75; 57 (51-63) at 100 (55, 49-61 at `cpu050` 100 if throttled); 67 (60-74) at 125; 76 (68-84) at 150; 91 (82-100) at 200; 105 (95-118) at 250 |
| Receive ratio | 0.99-1.01 up to 150; 0.985-1.0 at `cpu050` 100; 0.85-1.0 at `cpu050` 125-150 |
| Working set, MiB | `cpu050` 70 (60-85) at 25, 81 (70-95) at 50, 91 (78-105) at 75, 101 (88-118) at 100, 112 (95-130) at 125, 125 (105-145) at 150; anchor 101 (90-115); `cpu200` 111 (95-130) at 100, 122 (105-145) at 125, 135 (115-160) at 150, 162 (135-195) at 200, 190 (155-235) at 250. No OOM at any level (limits 256 and 512 MiB) |
| Generator process CPU, % of 2 vCPU | 5 (4-7) at 25; 9 (7-12) at 50; 14 (11-19) at 75; 18 (15-23) at 100; 22 (18-28) at 125; 27 (22-34) at 150; 36 (29-45) at 200; 45 (36-56) at 250 |
| Shared VM (generator) idle median, % | controls 35 (22-50); 14 (8-22) at 100; 5 (0-12) at 150; **0-3 at 200-250**. See the prediction below |
| Shared VM busy median in the controls | 60 (45-75)% (retry 70 and 58) |
| Server host (separate) busy median | controls 2 (1-4)%; anchor 19 (14-25)%; `cpu200` 100: 22 (17-28)% |

**Generator-bound prediction (stated before the run).** At `cpu200` 150 the generator rule "shared-VM idle at
least 5%" is a coin flip (about 50% of runs INVALID); at 200 and 250 it is expected to trip in most runs (about 85%
and 97%). A run INVALID **only** for generator reasons is generator-bound (3.9 (h)): it is not repeated, that shape's
higher levels are not run, and a level with two such runs is not run again. The expected outcome is therefore
**`cpu200` INCONCLUSIVE above 150, "generator-bound"**, and the 16.67 ms bracket of `cpu200` is expected not to be
established. The validity rule is not relaxed to rescue it (3.6).

**Predicted brackets.** `cpu050` 8.33 ms: last pass **75**, first fail **100** (alternatives 50/75 if 75 fails);
16.67 ms: last pass **75**, first fail **100** through sustained overruns (alternative 100/125 if the overruns are
isolated). `cpu200` 8.33 ms: last pass **100** (or 125), first fail **150** (or 125); 16.67 ms: last pass **150**,
first fail not reached, **INCONCLUSIVE generator-bound at 200**. Anchor: median p99 4.8 ms, inside the tie band.

**Predicted run-to-run spread** (first record 3.3.1 unchanged): bandwidth ±3% across the three runs of a level up
to 150 unless the container is throttled, ±6% at 200 and above and at `cpu050` from 100; tick p99 ±20% where the
container is below about 60% of its quota (`cpu050` 25-50, `cpu200` 100-150, the anchor) and up to a factor 1.5-2
where throttling starts (`cpu050` 75-100) or the host saturates (`cpu200` 200-250); container CPU median ±5
percentage points of the quota; anchor r1-r3 ±20% on p99.

**Predicted number of runs.** 23 base runs (2 controls, 3 anchors, 18 shape runs) plus 0-12 bracket runs. The
retry took 3 min 11 s to 5 min 8 s per run (median 3 min 30 s); with the slot's setup of about 15-20 min and a
last-cell bound of the slot end minus 25 min, about 25-30 runs fit a 2 h 30 min slot, so the base order is
expected to complete (about 65%) and bracket extras to run partly. Generator-bound cuts at `cpu200` free some of
that time.

### 3.4 Control arm and drift check

First record 3.4 with the new ids: `g1cs3-20261225-c0-idle-r1` is the **first** run of the session and
`g1cs3-20261225-c0-idle-r2` the **last**, after the anchor's third run; both are `cpu100` on the separate host,
no loadtest process, 20 s settle, 60 s of server-side sampling (and the shared VM's own sampling).

Expected for both: `players_online 0`, `connections 0`, 6 entities, every tick in the first bucket (`<= 0.5
ms`), achieved tick 60.0 Hz, container CPU about 1% of quota, working set 20-28 MiB, throttled periods 0, server
host busy 2 (1-4)%, steal 0.

**Drift check:** r2 matches r1 within host busy ±3 points, container CPU ±1 point, tick p99 in the same bucket,
steal ±1 point, `load1` ±0.3 (a `load1`-only failure is reported with the lag note). If the drift check fails,
each shape is compared only with its adjacent anchor runs in the order of 3.7.

**Anchor tie rule.** The median p99 of the three anchor runs `g1cs3-20261225-cpu100-p100-r1..r3` must lie in
**3.4-5.8 ms** (the G1 A/B dedicated-host capped reading `g1ab-20261216-b-p100-r1..r3`, 4.59-4.61 ms, widened
25%) **and** every anchor run must pass both thresholds. The band is **not moved to the retry's two anchor
readings** (4.93, 4.69 ms), which are consistent with it. **Never to I1.** With fewer than three valid anchor
runs the tie is **not evaluated** (`evaluated: false`), which is not "not tied"; the retry's analyzer printed
`ties: false` for that case and this one does not. Otherwise the session is stated **not tied** with the
direction, and the shapes are compared only with the anchor.

### 3.5 Run ids

- Cells: `g1cs3-20261225-<shape>-p<NNN>-r<k>` (for example `g1cs3-20261225-cpu050-p025-r1`, the anchor
  `g1cs3-20261225-cpu100-p100-r1..r3`); controls `g1cs3-20261225-c0-idle-r1` and `-r2`.
- **`k` is the slot's ordinal, not a running count** (fixes the retry's 4.5 item 6, where the closing anchor was
  numbered `r2` because the middle anchor was NOT RUN): the anchor in order item 11 is always `r3`, the closing
  control always `r2`, a level's three base slots `r1..r3` in the order they occupy. A NOT RUN slot leaves its
  number unused.
- One repeat per INVALID run, with the next free number above every planned ordinal and every number issued
  (`r4` for a level or the anchor, `r3` for a control); a second INVALID makes that slot NOT RUN with both
  reasons. A run that is INVALID only because the generator is starved is **not** repeated (3.9 (h)).

### 3.6 Validity (read before any value)

Inherited from the first record 3.6 (start state and `/status`; server steal above 10%; any failed join or drop;
receive ratio above 1.05; our container restarted; co-tenant restart or unhealthy; DEGRADED is a result; OOM is a
result, "memory-bound at N"; "zeros must be able to move": overruns are live only if some run reads non-zero, CFS
at `cpu200` reading 0 is not headroom), with these rules:

- **Per-cell host gate** (on the separate host, after the container is up): over the 20 s settle the `vmstat`
  median `us + sy` is at most **40% of 2 vCPU** and `load1` at most **3.0**. If it fails, up to **3 checks, 60 s
  apart**; then the cell is **NOT RUN "host busy"** and the series **continues with the next cell** (no pause).
- **Generator validity** (the shared VM): the loadtest process's own CPU median at most **70% of 2 vCPU**,
  shared-VM steal median at most **10%**, shared-VM idle median at least **5%**. Shared-VM host busy is recorded,
  not a rule. A run INVALID only for these reasons is **generator-bound** (3.9 (h)), not repeated.
- **Co-tenants, server host (separate)**: any change between the before and after snapshot is an event (the host
  has no co-tenant; blank lines are ignored, which the retry needed a mid-session fix for).
- **Co-tenants, generator host (shared VM)**: an **event** is a container present before and after whose state,
  health, restart count or start time moved, or a container unhealthy after. A container that **appeared or
  vanished** (CI job containers) is recorded as churn and is **not** an event. A missing or empty snapshot makes
  the run INVALID. An event makes the run INVALID and pauses the series (3.9 (b)).
- **Runner state** is recorded per cell and is **not** a validity rule: a `Runner.Worker` job on the shared VM
  during a run is a fact of the record, bounded by the generator rule.

### 3.7 Order

Both ends of the session are controls; the three anchors are spread; the two shapes are interleaved per round so
a time cut hits both alike (retry 3.7, unchanged):

1. `c0-idle-r1`
2. anchor `cpu100-p100-r1`
3. `cpu050` ascending 25, 50, 100
4. `cpu200` ascending 100, 150, 200
5. anchor `cpu100-p100-r2`
6. `cpu050` descending 100, 50, 25
7. `cpu200` descending 200, 150, 100
8. `cpu050` ascending 25, 50, 100
9. `cpu200` ascending 100, 150, 200
10. bracket extras selected by 3.8: `cpu050` first, then `cpu200`, three consecutive runs each
11. anchor `cpu100-p100-r3`
12. `c0-idle-r2`

This gives **three valid runs per level** for 25, 50, 100 (`cpu050`) and 100, 150, 200 (`cpu200`) when nothing is
cut or INVALID. Every run: container recreated, readiness, `/status`, per-cell hold (3.9 (j)), 20 s settle with
the per-cell gate, `-ramp 20`, `-warmup 5s` discarded, 60 s measured.

### 3.8 Bracket rule

Unchanged from the first record 3.8 (implemented by `driver.py next`): a level passes a threshold only if **at
least three valid runs all pass it** and overruns in each window are zero or isolated; a mixed level counts as the
first failing level, labelled mixed. **Change (retry 6 defect):** a level with fewer than three valid runs where
**one valid run already fails** the threshold is `fail` (all failing) or `mixed` (some passing), because it cannot
pass any more; it is "first failing level at most this one", with the run ids. Only a level with no failing run and
fewer than three valid runs is `incomplete`. `cpu050`: 100 fails 8.33 → run 75; 100 passes 8.33 → run 150, and
125 if 150 fails; 100 fails 8.33 but passes 16.67 → run 125. `cpu200`: 200 passes 8.33 → run 250; 150 fails 8.33 →
run 125; 200 passes 16.67 → run 250; 250 is the highest level, and a pass there is "no failing level up to 250; not
bracketed (generator-bound)", INCONCLUSIVE. Outcomes per shape and threshold: a bracket with run ids,
INCONCLUSIVE with the reason (generator-bound, NOT RUN by the stop rule or host busy, second INVALID), memory-bound
at N, or INVALID.

### 3.9 Stop rules

The session runs only inside the VM slot granted by the run lead, **2 h 30 min, start and end given to the driver as
arguments** (`--slot-start`, `--slot-end`), after the G6 Nakama-login window and the s13 drills. They are recorded
in `slot.json`; a change of the slot is a recorded history entry, not an edit of this record. Nothing here
hard-codes a clock time. With S the slot start and E the slot end:

- **(a) Time.** Nothing on either host (SSH, `docker`, `aws ec2` start, security-group changes) before **S**. No new
  cell starts unless that cell, the closing anchor and `c0-idle-r2` can all end by **E - 25 min**, with cell time
  max(240 s, median observed run duration, median observed start-to-start cadence). When only that reserve remains,
  the remaining shape and bracket cells are skipped and the two closing runs are run. **Cleanup starts by E - 20 min
  and is done by E.** Unrun cells are **NOT RUN**, never extended, and the affected bracket is INCONCLUSIVE with
  the reason.
- **(b) Co-tenant event** on either host during a run: that run INVALID; the series pauses for a manual look before
  the next cell (`resume --note`).
- **(c) CI.** A `cd.yml` or `Nightly remote smoke` run in progress: wait, do not start a cell (the wait counts
  against (a)).
- **(d) OOM**: result of that level ("memory-bound at N"), higher levels of that shape not run.
- **(e) Gate.** Another task's deploy hold is never removed; the driver waits while one is active, never longer than
  the slot allows.
- **(f) Host busy.** Per cell: 3 checks, then NOT RUN, the series continues (3.6).
- **(g) Setup failure** (free-plan check not passed, the separate host not `stopped` at start, docker absent, less
  than 2 GiB free on its root filesystem, loaded image id differs, port 19601 busy on the shared VM, the shared VM's
  `docker ps` listing no co-tenants): the session is **UNKNOWN** with the reason; no install, no workaround; cleanup
  and stop. The separate host's total running time across the G6 and G1 windows must stay under the run lead's
  **4 h** limit: this session's host time is at most the slot length, and the run lead confirms the remaining
  allowance before `prepare`.
- **(h) Generator-bound.** A run INVALID only for the generator reasons of 3.6 is not repeated; that shape's higher
  levels are not run; a level with two such runs is not run again. Outcome: INCONCLUSIVE "generator-bound at N",
  never a pass and never a fail.
- **(i) Hold left behind.** If a per-cell hold cannot be cleared, the series stops and the operator clears it by
  hand, with the run lead told.
- **(j) Runner rule (run lead's rule for this session).** The self-hosted runner is **not paused for the window**.
  A deploy hold of **at most 15 min** is set around **one cell**, only when **no `Runner.Worker` job runs** and no
  other hold exists, and **cleared right after the cell**; the runner gate then stops the idle runner units and
  resumes them. When a Worker runs or another hold exists the cell runs with the runner as it is. The runner state
  is recorded per cell (3.2). The driver never stops a runner unit itself and never cancels a job.

The UTC window is recorded in section 4: first VM action, first run start, last run end, each cell's hold set and
cleared times, separate host started and stopped (verified), rules revoked (verified). The run lead is sent the
first and last run times and the cleanup result.

### 3.10 Departures from the 2026-12-23 retry

| # | Item | Retry | This record | Why |
|---|---|---|---|---|
| 1 | Arms | arm gate, then primary or reversal | **reversal only**, no arm gate, no primary-arm ids | the retry's gate failed 5 of 5 and the reversal is the design that produced valid runs; saves about 5 min |
| 2 | Run ids | `g1csr-20261223-rv-...` | `g1cs3-20261225-...` (no arm marker) | one arm |
| 3 | VM slot | constants in the helpers (11:30Z-13:00Z) | **arguments**, recorded in `slot.json`; last cell E - 25 min, cleanup E - 20 min | the slot follows G6 and s13 drills and is not fixed yet |
| 4 | Deploy hold and CI runner | hold for the whole session; the hold did not pause the runner (a job ran through it) | **per-cell hold, at most 15 min, only without a `Runner.Worker`**; runner state recorded per cell | the run lead's rule: no whole-window runner pause |
| 5 | Run numbering | by count of runs of the cell; closing anchor came out `r2` | **by slot ordinal**; repeats take the next free number | retry 4.5 item 6 |
| 6 | Level verdict | fewer than 3 valid runs is always `incomplete` | one failing valid run makes the level `fail` or `mixed` | retry section 6 |
| 7 | Anchor tie | `ties: false` with two of three runs | `evaluated: false` | retry 5.3 |
| 8 | Cleanup order | revoked every rule before `verify-cleanup`, which then needed SSH again | **SSH rules kept until `verify-cleanup` has read everything back**; then revoked and read back | retry 4.5 item 5 |
| 9 | Co-tenant snapshot | server host only | **both hosts, every run**; churn on the shared VM is not an event | retry 4.5 item 8 |
| 10 | SSH receipts | only the last shared-VM SSH rule kept | one receipt per creation | retry 4.5 item 5 |
| 11 | Pinned image | hard-coded id, fixed mid-session | read at `prepare`, ancestor check | retry 4.5 item 1 |
| 12 | Time stop rule | cell time max(170 s, median run duration 116.5 s) | max(240 s, median duration, **median start-to-start cadence**) | retry 7: the cadence was 3.5 min |
| 13 | Generator-starved run | INVALID, repeated once | **generator-bound, not repeated, higher levels not run** | save slot time; the starvation is expected from 150 players (3.3) |
| 14 | Runner readings | short unit names, "inactive" carried no information | full unit names | retry 4.4 |
| 15 | Anchor reference | G1 A/B 3.4-5.8 ms | unchanged | |

### 3.11 What this record cannot conclude, decided in advance

Inherited from the retry 3.11: no players-per-server ceiling (ADR-7); not real combat; not co-hosting; not other
or larger instance types; not I1's store path (in-memory); memory and CPU not separated at `cpu200`; tick above
about 60% of quota is the container's; max tick is a bucket bound; a pass at 250 is not a bracket; no G6, G2
reported not judged; it **cannot tie to I1** and cannot be compared with I1's per-level numbers, only with its own
anchor and the G1 A/B; it is one `c7i-flex.large`, a different host family from I1's server; `cpu200` is "this code
given a whole dedicated 2-vCPU host". In addition:

- **A level above about 150 players on this generator host may be unreachable** (3.3 prediction). INCONCLUSIVE
  "generator-bound" says the shared VM could not generate the load, not that the server could not carry it.
- **Whether the runner was idle during a run** is a recorded fact per cell, not a controlled variable.
- **Co-tenant churn on the shared VM** (appeared or vanished containers) is recorded, not judged.
- The quiet-window conditions of the VM slot are the run lead's; this record does not claim them.

### 3.12 Confidentiality, shared-VM conduct and the free-plan check

- No IPv4 address, host name, instance, security-group, subnet, VPC or AMI id, key path, secret or money or credit
  amount in any committed file; addresses resolved in memory; every evidence file redacted before it is written
  locally; `driver.py audit` zero hits before a commit. Hosts are named by role and type.
- Hold path from `DEPLOY_HOLD_FILE`; owner and task `g1-r3`; another task's hold is never removed; ours is cleared
  after each cell and again by `cleanup`.
- On the shared VM nothing is restarted, deployed, pruned or removed except our session directory, our env file
  and our own loadtest process; no container of ours runs there. On the separate host only our container, our image
  tag, our session directory and our env file. The shared VM is never started, stopped or restarted.
- **Free plan.** Only the two existing instances are used: no new instance, volume, address, image or upgrade.
  `prepare` reads the account plan state and both instance types' `FreeTierEligible` flag and writes
  `free-plan.json` with only the plan type, plan status and the two booleans; the session proceeds only if the plan
  is `FREE` and `ACTIVE` and both flags are true. No amount of money or credit is recorded anywhere.
- The separate host is stopped at cleanup and verified `stopped`, never terminated.

### 3.13 Amendment A1 (written during the pause at 21:15Z, after 17 runs, before any later run)

**Post hoc, and stated as such.** Sections 3.1-3.12 above are unchanged. This amendment was decided by the task
lead during a pause, **after** one run had been seen INVALID under stop rule 3.9 (h) at a level where the rule was
not meant to bind. What had happened by then: 17 runs were done (16 valid); `g1cs3-20261225-cpu050-p025-r3` was
INVALID only on the shared-VM idle rule (idle median 4.0%, below 5%) while the loadtest process used about 5% of the
generator host. The generator was therefore not the cause: co-tenants on the shared VM were. Rule (h) was
pre-registered for generator load at `cpu200` 150 and above (3.3 prediction), but as written it fired at 25 players
and stops `cpu050` above 25.

1. **Co-tenant-starved.** A run INVALID **only** on the shared-VM idle rule (no loadtest-CPU or steal reason, no
   other invalid reason) **and** with the loadtest process CPU median at most **10% of the generator host** is
   *co-tenant-starved*, not generator-bound. Under A1 it gets **one repeat** (the next free ordinal, for example
   `r4`) and does **not** stop the shape's higher levels.
2. **(h) proper is unchanged.** A run with loadtest CPU above 10%, or a steal reason, keeps 3.9 (h) exactly: not
   repeated, higher levels not run.
3. **Two readings, side by side.** `analyze.py` reports both in `summary.json` and in section 5:
   - **As registered** (3.1-3.12 read literally; every run that rule (h) would not have started is excluded and
     listed in `as_registered_excluded_runs`). **This is the primary outcome and is stated first.**
   - **A1** (all runs, co-tenant-starved runs not counted as generator-bound), under `a1`.
   Where both readings give the same bracket or verdict, the record says so; where they differ, both are stated
   and the as-registered one is the one a reader should rely on.
4. **Opt-in flag.** `driver.py a1-enable` switches the scheduling (`next`, `run`) to A1 and stores the switch and the
   backfilled flag in `session-state.json`; the analyzer always computes both readings. The scheduling change takes
   effect only from the next cell on.
5. **What A1 cannot fix.** It is chosen after one INVALID was seen, so it could favour a reading that completes
   `cpu050`. It does not remove the INVALID run or change its reasons, does not make the run valid, does not
   relax any threshold or validity rule, and does not change the expected values or the predicted brackets. It
   cannot show that a co-tenant-starved run would have read the same as a clean one, and its extra runs cost slot
   time that the as-registered order would have spent on bracket extras and the closing anchor. Runs started after
   this section are the only ones that A1 influenced.

## 4. Session facts

All times UTC, 2026-12-24 (the record's date label, 2026-12-25, is the local date of the run ids). Raw evidence:
`backend/loadtest/results/2026-12-25-g1-cpu-shapes-r3/f0c1849/` (`summary.json`, `session-state.json`,
`slot.json`, `separate/<run id>/`, `shared/<run id>/`, `shared/runners/`, `cleanup/`).

### 4.1 Order of commits and VM actions

| UTC | Event |
|---|---|
| (before the session) | Pre-registration commit `f0c18490` (sections 1-3 and the helpers). `driver.py build` reuse check passed locally at 20:14:51Z (no host reached). |
| 20:25:35 | Slot passed to the driver (the run lead moved it earlier, history entry 2). |
| 20:26:41 | First VM action: SSH `/32` rule on each host, then `inspect` (read-only). |
| 20:27:03 | `prepare` started (free plan `FREE` / `ACTIVE`, both instance types free-tier eligible); separate host started from `stopped` at 20:27:07. |
| 20:31:23 | First run start (`g1cs3-20261225-c0-idle-r1`). |
| 21:15:00 - 21:37:00 | Pause 1 (run lead, S01 slot), 22 min. The pause was used to write and commit Amendment A1 (3.13), commit `1f36dadf` at 21:19:46Z, before any later cell. |
| 21:50:31 - 22:07:00 | Pause 2, 16.5 min. |
| 22:18:30 - 22:24:00 | Pause 3, 5.5 min. Total paused 44 min. |
| 22:34:30 | Last run end (series complete, no cell left). |
| 22:35:30 | Separate host stopped and verified `stopped`; never terminated. Host running time 2 h 08 min 23 s. |
| 22:35:39 | Temporary UDP and SSH rules revoked by id, zero read back (`cleanup/verify.txt`). Shared VM `running`, untouched except our session directory, env file and loadtest process. |

Slot history (`slot.json`): 21:05-23:35 (set 20:14:50), 20:26-22:56 (20:25:35), 20:26-23:18 (21:37:06), 20:26-23:34
(22:07:01), **20:26-23:39 (22:24:00, final)**. The last-cell bound and cleanup bound followed the slot end. Every
cell ended well before them.

### 4.2 Build, image, hosts

- Binary `loadtest` sha256 `a901d5dc…8a6c2`, source `fb5e8011`, go1.27.0, **reused, not rebuilt**; the source-identity
  diff against HEAD (`dbb43d03`) was empty (`build-metadata.txt`).
- Image `sha256:eb10a707…fc7b4`, revision `763e2c15` (ancestor of `origin/develop`), read at `prepare` from the shared
  VM's stack; copied by `docker save | docker load`, id identical on both hosts, tagged `g1cs3/gameserver:pinned`,
  tag removed at cleanup (proved absent).
- Free-plan check at 20:26:50Z: `allowed: true` (no amount recorded).
- Server host: `c7i-flex.large`, nothing else running; generator: shared VM `m7i-flex.large`. No clock offset above
  1.4e-5 s on any run (`chrony_ok` true on all 30).

### 4.3 Runner and hold per cell (3.9 (j))

Of 30 runs, **21 ran with the per-cell hold set** (longest 154 s, cleared right after the cell, 0 failures to clear)
and **9 ran with the runner as it was** because a `Runner.Worker` job was running (`not set: runner-worker-running`):
`cpu050-p025-r2`, `-p025-r3`, `-p050-r2`, `-p100-r2`, `cpu100-p100-r2`, `cpu200-p100-r2`, `-p100-r3`, `-p150-r2`,
`-p200-r2`. Seven are the second-round cells (about 20:50-21:10Z), and `cpu050-p025-r3` and `cpu200-p100-r3` are the first
cells of the third round (about 21:11-21:14Z). No deploy hold of another task appeared (`hold-polls.ndjson`: 32 polls, none). The runner units active at
`prepare` were active again at cleanup. This is recorded, not a validity rule (3.2).

### 4.4 Departures from sections 2-3, and why

1. **Slot** moved earlier by the run lead and extended after three pauses (4.1); handled by `slot` history entries.
2. **Amendment A1** (3.13), written during pause 1 after 17 runs, **post hoc**. `driver.py a1-enable` ran at
   21:37:06Z, before the first later cell. From then on the scheduling is the A1 scheduling: `cpu050-p025-r4`
   was the repeat, and the `cpu050` levels 50 and 100 got their third run and the bracket extra (75) ran. Every
   result is therefore reported under **both readings** (section 5.4); the as-registered reading is primary.
3. **Several cells per call:** a small wrapper script outside the repository ran `next` then `run` for up to
   12 cells per invocation, stopping on any failure, on a pause file (used for the three PAUSE requests) or when
   `next` named no cell. The driver's own order, stop rules and `run <cell>` refusal of any cell but the next were
   not bypassed. One accidental extra invocation was cut off by a closed pipe before it acted: no run directory,
   no state change (the next cell afterwards was the one `next` had named).
4. No arm gate and no hold for the whole window (by design, 3.10). No `resume` was needed (no stop rule (b) event).

## 5. Results: validity before value

### 5.1 Every slot (30 runs, 28 valid, 2 INVALID, 0 NOT RUN)

| Run (`g1cs3-20261225-` omitted) | Valid | Why not valid |
|---|---|---|
| `cpu050-p025-r3` | **INVALID** | shared-VM idle median 4.0% (< 5%), loadtest process 5.0% of the host, a `Runner.Worker` running: **co-tenant-starved** under A1, generator-bound under 3.9 (h) |
| `cpu200-p200-r2` | **INVALID** | shared-VM idle median 1.0% (< 5%), loadtest process 45.4% of the host, a `Runner.Worker` running: generator-bound under both readings |

No co-tenant event on either host in any run (`cotenants-unchanged`; no restart or health change; the shared VM
showed no container churn). No OOM kill, no restart of `g1cs-gs`, no failed join, receive ratio 0.983-1.011 in every run
(the validity rule is a ratio above 1.05; the 0.985-1.0 prediction for throttled levels is not compared run by run). Every other run was valid. Nothing was NOT RUN: the series ended with no cell left.

### 5.2 Per-run readings (60 s window)

Columns: base-tick p99 ms, overruns in the window (seconds with an overrun; **S** = sustained, 3 or more
seconds), container CPU median % of its quota, CFS throttled share %, downstream KiB/s per client, working
set MiB, server host busy %, shared-VM idle %, loadtest process CPU % of the generator host, G1 8.33 / 16.67.

| Run | p99 | Overruns | CPU | Throttled | KiB/s | WS | Srv busy | Gen idle | LT CPU | 8.33 / 16.67 |
|---|---|---|---|---|---|---|---|---|---|---|
| `c0-idle-r1` | 0.49 | 0 | 1.0 | 0 | - | - | 2 | 87 | - | pass / pass |
| `c0-idle-r2` | 0.49 | 0 | 1.0 | 0 | - | - | 2 | 85 | - | pass / pass |
| `cpu100-p100-r1` | 4.85 | 0 | 33.3 | 0 | 57.4 | 101 | 19 | 63.5 | 17.7 | pass / pass |
| `cpu100-p100-r2` | 4.63 | 0 | 32.2 | 0 | 56.8 | 101 | 19 | 26.0 | 17.9 | pass / pass |
| `cpu100-p100-r3` | 4.87 | 0 | 31.8 | 0 | 57.5 | 101 | 19 | 64.0 | 17.8 | pass / pass |
| `cpu050-p025-r1` | 0.99 | 0 | 14.3 | 0 | 30.4 | 71 | 6 | 81.5 | 4.0 | pass / pass |
| `cpu050-p025-r2` | 0.95 | 0 | 15.5 | 0 | 29.6 | 70 | 6 | 13.5 | 5.0 | pass / pass |
| `cpu050-p025-r3` | 0.94 | 0 | 15.1 | 0 | 29.2 | 72 | 6 | 4.0 | 5.0 | INVALID |
| `cpu050-p025-r4` | 0.96 | 0 | 15.4 | 0 | 29.7 | 72 | 6 | 82.0 | 4.5 | pass / pass |
| `cpu050-p050-r1` | 2.25 | 0 | 28.4 | 0.3 | 37.3 | 80 | 10 | 74.0 | 8.5 | pass / pass |
| `cpu050-p050-r2` | 2.23 | 0 | 27.2 | 0 | 37.6 | 80 | 9 | 14.0 | 8.9 | pass / pass |
| `cpu050-p050-r3` | 2.18 | 0 | 28.5 | 0 | 37.2 | 81 | 9 | 72.0 | 8.5 | pass / pass |
| `cpu050-p075-r1` | 2.72 | 1 (1 s) | 43.3 | 4.3 | 47.2 | 89 | 14 | 73.0 | 12.5 | pass / pass |
| `cpu050-p075-r2` | 3.68 | 3 (2 s) | 44.7 | 5.3 | 48.1 | 93 | 14 | 69.5 | 12.4 | pass / pass |
| `cpu050-p075-r3` | 2.95 | 2 (2 s) | 44.0 | 5.8 | 46.6 | 93 | 14 | 73.5 | 12.4 | pass / pass |
| `cpu050-p100-r1` | 5.30 | 10 (5 s, **S**) | 64.6 | 11.5 | 54.4 | 101 | 19 | 67.0 | 17.4 | **fail / fail** |
| `cpu050-p100-r2` | 6.04 | 10 (5 s, **S**) | 65.3 | 14.5 | 54.6 | 102 | 19 | 10.0 | 17.9 | **fail / fail** |
| `cpu050-p100-r3` | 7.35 | 11 (5 s, **S**) | 64.4 | 11.5 | 54.2 | 101 | 19 | 67.0 | 17.8 | **fail / fail** |
| `cpu200-p100-r1` | 6.43 | 0 | 19.4 | 0 | 57.0 | 94 | 22 | 61.5 | 17.4 | pass / pass |
| `cpu200-p100-r2` | 7.52 | 0 | 19.6 | 0 | 57.3 | 103 | 22 | 42.5 | 18.3 | pass / pass |
| `cpu200-p100-r3` | 6.36 | 0 | 19.4 | 0 | 56.1 | 118 | 22 | 62.0 | 17.4 | pass / pass |
| `cpu200-p125-r1` | 9.09 | 1 (1 s) | 26.5 | 0 | 66.8 | 129 | 29 | 58.0 | 22.9 | **fail** / pass |
| `cpu200-p125-r2` | 9.22 | 2 (1 s) | 26.5 | 0 | 67.7 | 132 | 29 | 59.5 | 22.9 | **fail** / pass |
| `cpu200-p125-r3` | 9.08 | 4 (3 s, **S**) | 26.3 | 0 | 66.9 | 140 | 29 | 59.0 | 23.4 | **fail / fail** |
| `cpu200-p150-r1` | 9.79 | 1 (1 s) | 34.8 | 0 | 77.4 | 191 | 38 | 50.0 | 30.3 | **fail** / pass |
| `cpu200-p150-r2` | 9.91 | 3 (2 s) | 35.2 | 0 | 76.7 | 280 | 38 | 7.5 | 31.9 | **fail** / pass |
| `cpu200-p150-r3` | 9.77 | 5 (2 s) | 35.0 | 0 | 76.8 | 170 | 38 | 49.5 | 31.2 | **fail** / pass |
| `cpu200-p200-r1` | 20.53 | 15 (11 s, **S**) | 53.5 | 0 | 96.7 | 322 | 57 | 30.5 | 48.2 | **fail / fail** |
| `cpu200-p200-r2` | 20.74 | 11 (11 s, **S**) | 53.6 | 0 | 93.1 | 210 | 57 | 1.0 | 45.4 | INVALID |
| `cpu200-p200-r3` | 21.19 | 10 (9 s, **S**) | 54.6 | 0 | 96.9 | 282 | 57.5 | 34.0 | 47.8 | **fail / fail** |

The overrun counter is live (non-zero in 14 of 28 valid runs). `cpu200` is the whole host, so its CFS throttling reads
0 in every run and is not headroom (2.3). The `cpu050` 100-player runs are throttled in 11.5-14.5% of periods.

### 5.3 Controls, drift check, anchor tie

- **Controls** `c0-idle-r1` (first) and `c0-idle-r2` (last): `players_online 0`, every tick in the first bucket
  (<= 0.5 ms), container CPU 1.0% of its quota, server host busy 2.0%.
- **Drift check: passes** (host busy 0.0 points, container CPU -0.01, same tick bucket, steal 0.0, `load1` -0.18).
- **Anchor tie: evaluated and tied.** Three valid anchor runs `cpu100-p100-r1..r3`, p99 4.85, 4.63, 4.87 ms, median
  **4.85 ms**, inside 3.4-5.8 ms (expected 4.8, 3.3), all PASS / PASS with 0 overruns. The numbers on this host are
  comparable with the G1 A/B (4.59-4.61 ms) within the registered band; never with I1.

### 5.4 Brackets, per shape and threshold, both readings

**Primary: as registered (3.1-3.12 read literally, rule (h) as written).** After `cpu050-p025-r3` fired rule (h) at 25
players, `cpu050` runs that the rule would not have started (the A1 repeat `cpu050-p025-r4`, `cpu050-p050-r3`,
`-p075-r1..r3`, `-p100-r3`) and `cpu200-p200-r3` (after the generator-bound `cpu200-p200-r2`) are excluded; they are
listed in `summary.json` `as_registered_excluded_runs`.

| Shape | 8.33 ms | 16.67 ms |
|---|---|---|
| `cpu050` 0.5 vCPU / 256 MiB | **INCONCLUSIVE.** Levels 25 and 50 have 2 valid runs each, 25 generator-bound by rule (h) (`cpu050-p025-r3`); first failing level at most 100 (`cpu050-p100-r1`, `-r2`, both fail, sustained overruns) | **INCONCLUSIVE**, same reason; first failing level at most 100 |
| `cpu200` 2 vCPU / 512 MiB | **BRACKETED: last pass 100, first fail 125** (3 of 3 runs over 8.33 at 125: 9.08-9.22 ms; `cpu200-p100-r1..r3`, `-p125-r1..r3`). 150 fails (9.77-9.91 ms), 200 fails (20.5 ms, 1 valid run) | **BRACKETED: last pass 100, first fail 125, labelled mixed** (`-p125-r1`, `-r2` pass, `-r3` fails on 3 s of overruns; p99 9.08-9.22 ms is below 16.67). **Not monotone:** 150 passes (p99 9.77-9.91 ms, overruns isolated, 3 of 3), 200 fails (p99 20.5 ms, sustained overruns). The reading "p99 under 16.67 ms and overruns isolated up to 150, over at 200, 175 not run" is the same data |

**Second: Amendment A1 (post hoc, 3.13).** All 30 runs; the co-tenant-starved run is a repeat case, not a stop.

| Shape | 8.33 ms | 16.67 ms |
|---|---|---|
| `cpu050` | **BRACKETED: last pass 75, first fail 100.** 25, 50, 75 pass with 3 valid runs each (p99 0.95-0.99, 2.18-2.25, 2.72-3.68 ms), 100 fails in 3 of 3 (p99 5.30-7.35 ms, which is **below** 8.33: the fail is the sustained overruns, 5 s in each run) | **BRACKETED: last pass 75, first fail 100**, same runs; fails via overruns. The container is quota-bound there (CFS-throttled in 11.5-14.5% of periods) |
| `cpu200` | same as the primary reading (no run was affected) | same as the primary reading, except level 200 has 2 valid runs, both fail |

**What the two readings agree on:** `cpu200` is the same under both. Both readings agree that `cpu050` at 100 fails
both thresholds (through overruns, not p99) and that 25-75 passes in every valid run. They differ on `cpu050`
only on whether the bracket is *established* (A1) or *incomplete* (as registered): the as-registered reading has two
valid runs at 25 and 50 where the bracket rule asks for three.

**Not reached:** `cpu200` 250 (the rule runs it only if 200 passes 8.33; it failed), `cpu050` 125 and 150 (100 fails
8.33). The generator did not bind at 150 (0 of 3 INVALID) and bound once at 200 (1 of 3).

### 5.5 Per-game-server player ceiling, with run ids (inventory row `server-capacity-ceiling`)

This is a bracket for one container shape on one dedicated 2-vCPU `c7i-flex.large`, **not a number to quote as "players
per server"** (ADR-7, 3.11). With the generator on the shared VM:

- **0.5 vCPU / 256 MiB:** 75 players is the last level that passed both thresholds in every valid run
  (`cpu050-p075-r1..r3`, p99 2.72-3.68 ms, overruns isolated); 100 fails both thresholds in 3 of 3 runs on
  sustained overruns (`cpu050-p100-r1..r3`, p99 5.30-7.35 ms). Primary reading: INCONCLUSIVE (2 valid runs at 25
  and 50); A1 reading: bracketed 75 / 100.
- **2 vCPU / 512 MiB:** 100 players passes both (`cpu200-p100-r1..r3`, p99 6.36-7.52 ms); 125 fails 8.33 ms in 3 of 3
  (`cpu200-p125-r1..r3`, 9.08-9.22 ms); 150 passes 16.67 ms (`cpu200-p150-r1..r3`); 200 fails 16.67 ms
  (`cpu200-p200-r1`, `-r3`, 20.5 and 21.2 ms, sustained overruns).
- **1 vCPU / 256 MiB anchor:** 100 players passes both in 3 of 3 (`cpu100-p100-r1..r3`, 4.63-4.87 ms); no higher level run
  on this host. The measured range for 1 vCPU on the shared server VM is I1's (100 pass / 125 fail at 8.33 ms), a
  different host.

## 6. Expected versus measured (section 3.3, marks for what was wrong)

Sections 1-3 are not edited. Reading each pre-registered quantity against the table of 5.2:

| Quantity | Expected | Measured | Mark |
|---|---|---|---|
| Anchor p99 at 100 | 4.8 (3.8-5.8) | 4.63-4.87, median 4.85 | right |
| `cpu050` p99 25 / 50 | 1.0 (0.7-1.6) / 2.3 (1.7-3.5) | 0.94-0.99 / 2.18-2.25 | right |
| `cpu050` p99 75 | 4.8 (3.0-9) | 2.72-3.68 | **WRONG (too high)**; 2 of 3 runs below the range |
| `cpu050` p99 100 | 8.6 (6.5-14) | 5.30-7.35 | **WRONG (too high)**; the prediction of FAIL on sustained overruns was right (3 of 3, 5 s each; expected "at least 2 of 3") |
| `cpu050` 75 overruns | 0 (0-6, isolated) | 1-3, isolated | right |
| `cpu050` throttled share 75 / 100 | 1-8% / 10-25% | 4.3-5.8% / 11.5-14.5% | right |
| `cpu050` 125 / 150 | FAIL, quota-bound | not run (100 failed 8.33 and rule asks for 75) | n/a |
| `cpu200` p99 100 / 125 / 150 | 7.0 (5.0-9.5) / 8.5 (5.5-13) / 10 (6.5-16) | 6.36-7.52 / 9.08-9.22 / 9.77-9.91 | right |
| `cpu200` p99 200 | 16 (9-30), FAIL / at the threshold | 20.5-21.2, FAIL / FAIL | right (in range), 16.67 fails |
| `cpu200` 8.33 / 16.67 verdicts | 100 pass (uncertain), 125 FAIL (uncertain), 150 FAIL / PASS (uncertain) | pass, FAIL, FAIL / PASS | right |
| `cpu200` bracket | 8.33: last pass 100 or 125, first fail 150 or 125; 16.67: last pass 150, not reached | 8.33: 100 / 125; 16.67: 100 / 125 **mixed** on one run's overruns, p99 pass to 150 | 8.33 right; 16.67 first fail earlier than predicted (one overrun run at 125), 200 fails as predicted |
| `cpu200` overruns 100-150 | 0 (0-3, isolated) | 0 / 1-4 (one run sustained at 125) / 1-5 isolated | mostly right; one sustained at 125 |
| Container CPU, % of quota | `cpu050` 100: 65; `cpu200` 100: 20; 200: 42 | 64.4-65.3; 19.4-19.6; 53.5-54.6 | 53.5-54.6 at `cpu200` 200 is inside the predicted range (32-58) but well above the point estimate 42: **WRONG (point too low)**; the other points right |
| Downstream KiB/s | 57 at 100, 91 at 200 | 54-57 at 100; 93-97 at 200 | right |
| Working set, MiB | `cpu200` 100: 111; 150: 135 (115-160); 200: 162 (135-195) | 94-118; **170-280**; **210-322** | **WRONG (too low) at 150 and 200**; 125 right (129-140); never near the 512 MiB limit |
| Generator process CPU, % of host | 18 at 100, 36 at 200 | 17.4-18.3, 45.4-48.2 | 200 **WRONG (too low)** |
| Shared-VM idle median | 14 at 100, 5 at 150, 0-3 at 200 | 42.5-62 at 100, 7.5-50 at 150, 30.5-34 at 200 (two dips 1.0, 4.0 with a job) | **WRONG (too low)**: the VM was much quieter than in the retry, except while a `Runner.Worker` job ran |
| Generator-bound prediction | `cpu200` 150: ~50% INVALID; 200: ~85% | 150: 0 of 3; 200: 1 of 3 | **WRONG**: the generator bound far less often; the two INVALID runs coincide with a runner job |
| Anchor, controls, drift | tie, 2% host busy, passes | tie, 2.0%, passes | right |
| Number of runs | 23 base + 0-12 extras | 30 (23 base, 1 A1 repeat, 6 extras: `cpu050-p075-r1..r3`, `cpu200-p125-r1..r3`) | right |

## 7. Attribution

- **INVALID runs.** Both INVALID runs have a `Runner.Worker` running on the shared VM before and after the run
  (`runner.workers_before` 1, hold not set) and a shared-VM idle median of 4.0% and 1.0%. The other seven runs in
  that state read idle 7.5-62.0% (`cpu200-p100-r3` read 62.0% and its job had ended by the end of the run). The record **observes the coincidence**; it does not prove the job caused the dip
  (the VM's other stacks are not instrumented). `cpu200-p200-r2` also had the loadtest process at 45% of the host,
  so it is generator-bound by any reading; `cpu050-p025-r3` had it at 5%, so it is the A1 case.
- **`cpu200` 16.67 mixed at 125.** One run (`-r3`) had overruns in 3 distinct seconds at a p99 of 9.08 ms while the other
  two had isolated ones. Such overrun counts at 125-150 are close to the sustained rule, which is why the 16.67
  bracket sits at 125 though its p99 passes to 150. Not attributed further.
- **`cpu050` 100.** The failure is the quota: container CPU median 64-65% of 0.5 vCPU, CFS-throttled in 11.5-14.5% of
  periods, 5 s of overruns in each run, p99 below 8.33 ms in all three. It is the container's descheduled time
  (2.3), not the code's p99.
- **Working set at 150-200 `cpu200`.** Higher and noisier than predicted (170-280 at 150, one run 280 against 191 and
  170). Not attributed (no allocation profile); never near the limit; no OOM.

## 8. What this record cannot conclude

All of 3.11, plus: it is one dedicated `c7i-flex.large` and one generator host whose idle varied with a CI job; the A1
reading is post hoc; 175 players at `cpu200` and 125 at `cpu050` were not run; the generator-bound outcome at `cpu200`
200 rests on one INVALID run and is not a capacity limit of the server; G2 is reported, not judged.

Follow-up: the 0.5 vCPU / 256 MiB re-run (fresh VM slot, quiet server host, three valid runs per level, as registered) is
a follow-up outside plan `s15-mvp-gaps`; until then 0.5 vCPU stays INCONCLUSIVE as registered and A1's 75 / 100 is post hoc.

## 9. Gate and sizing rows

### `READINESS-GATES.md`, G1 (proposed text)

G1 CPU shapes, third attempt (2026-12-24 UTC, task `g1-run`, pre-registered in
`docs/measurements/2026-12-25-g1-cpu-shapes-r3.md` (commit `f0c18490`), Amendment A1 commit `1f36dadf`, raw evidence
`backend/loadtest/results/2026-12-25-g1-cpu-shapes-r3/f0c1849/`): 30 runs, 28 valid, 2 INVALID, 0 NOT RUN, run ids
`g1cs3-20261225-*`, server on the separate `c7i-flex.large`, generator on the shared test VM, controls and
1-vCPU anchor tied (median 4.85 ms, tie evaluated). **2 vCPU / 512 MiB: BRACKETED at 8.33 ms, last pass 100 / first fail
125** (`cpu200-p100-r1..r3` 6.36-7.52 ms; `cpu200-p125-r1..r3` 9.08-9.22 ms) **and at 16.67 ms, last pass 100 / first fail 125
(mixed: one run with sustained overruns)**, the p99 passing to 150 (9.77-9.91 ms) and failing at 200 (20.5-21.2 ms,
sustained overruns). **0.5 vCPU / 256 MiB: INCONCLUSIVE as registered** (2 valid runs at 25 and 50 after rule (h) fired
on a co-tenant-starved run); **bracketed 75 / 100 at both thresholds under the post-hoc A1 reading**
(`cpu050-p075-r1..r3` pass, `cpu050-p100-r1..r3` fail on sustained overruns, p99 5.30-7.35 ms, CFS-throttled 11.5-14.5%).
Not a players-per-server ceiling (ADR-7).

### `TIER-SIZING.md` (proposed text)

G1 at 0.5 and 2 vCPU on a dedicated server host: 0.5 vCPU / 256 MiB last pass 75 / first fail 100 under the A1 reading,
INCONCLUSIVE as registered; 2 vCPU / 512 MiB last pass 100 / first fail 125 at 8.33 ms (p99 passes 16.67 ms to 150,
fails at 200); 1 vCPU anchor 100 passes (4.85 ms median). Run ids and caveats as above. One dedicated host, synthetic
bots that do not attack: a bracket, not a ceiling.

## 10. Clean-up evidence

`cleanup/verify.txt`, `verify-shared.txt`, `rules.json`, `separate-stop.json`, `runners-restored.txt`: container, env
files and session directory absent on both hosts; image tag absent on the separate host; UDP rule (1 created, 0
remaining) and both SSH rules (1 created each, 0 remaining) revoked by id and read back; separate host `stopped`
(never terminated), shared VM `running`; runner units active again; no deploy hold left. `driver.py audit`: 1 685
files, 0 hits (before and after this section was written).
