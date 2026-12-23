# G1 container CPU shapes, retry: 0.5 vCPU and 2 vCPU bracketed against a 1-vCPU anchor, with a pre-registered role-reversal fallback (2026-12-23)

**Status: RECORD WRITTEN BEFORE THE FIRST RUN.** Sections 1-3 are committed before any VM action
of this session, controls and gate checks included; the commit that adds them, together with the
helpers in [`2026-12-23-g1-cpu-shapes-retry/`](2026-12-23-g1-cpu-shapes-retry/), is the proof of
order. Sections 4 and later are added after the session and must not change sections 1-3 except
to mark which expectations were wrong.

This is the **second attempt** at the question of
[`2026-12-23-g1-cpu-shapes.md`](2026-12-23-g1-cpu-shapes.md) (the "first record", run ids
`g1cs-20261223-*`). That session ended **INCONCLUSIVE, host busy**: the pre-run host gate failed
20 of 20 checks (`us + sy` medians 48.5-65.5% of 2 vCPU, `load1` 0.87-2.00) with the deploy hold
already set, and no load cell ran (first record 5.1-5.2). **The first record and its helpers are
not edited.** Everything this record does not change is inherited from the first record's
sections 1-3, cited by section number; the rules a reader needs to judge a result are restated
here.

## 1. Claim under test

Unchanged from the first record section 1: where do the G1 base-tick p99 brackets (last passing
level, first failing level, at 8.33 ms and at 16.67 ms) lie for

- `cpu050`: **0.5 vCPU / 256 MiB** (one variable against the 1-vCPU shape: the quota);
- `cpu200`: **2 vCPU / 512 MiB** (quota and memory limit both changed, first record 2.2);

with three runs per level, idle controls at the start and the end of the session, and a
**1-vCPU / 256 MiB anchor cell at 100 players** (three runs, spread over the session).

New in this record: **which host is the server depends on a pre-registered, mechanical arm
decision** (3.7):

- **Primary arm** (the first record's roles): server = the shared cloud test VM
  (`m7i-flex.large`), generator = the separate host (`c7i-flex.large`). Taken if any of up to 5
  host-gate checks on the shared VM passes.
- **Reversal arm** (the roles of [`2026-12-16-g1-ab.md`](2026-12-16-g1-ab.md)): server = the
  separate `c7i-flex.large` (nothing else on it), generator = the shared VM. Taken if all 5
  checks fail **and** the AWS free-plan check (3.12) passes. Otherwise the arm is **UNKNOWN (free
  plan)** and the session stops with cleanup.

Neither arm is a capacity ceiling (ADR-7). The reversal arm answers a different question from
the primary arm ("this code given a dedicated `c7i-flex.large`" rather than "given the shared
VM"); 2.3 and 3.11 state what each can and cannot conclude.

## 2. Object measured

### 2.1 Hosts, build, harness

Inherited unchanged from the first record 2.1 unless stated:

| | |
|---|---|
| Hosts | **Shared VM**: `m7i-flex.large` (2 vCPU), the I1 server host, with the live meta stack, the test-cloud stack, studio-hub, monitoring, GitHub runners and other lanes. **Separate host**: `c7i-flex.large` (2 vCPU), same VPC and availability zone, I1's generator and the G1 A/B's dedicated server; `stopped` before the session. Hosts are named by role (`shared`, `separate`) in the helpers; each arm maps them to server and generator (2.4). |
| Server under test | One extra container `g1cs-gs` started with `docker run`, no compose project, no restart policy. On the shared VM the stack's `rpg-gameserver` and every other container is not touched. |
| Server image | **Pinned by image id**, the same rule as the first record 2.1: the id the shared VM's stack runs, re-read at `prepare`; refused if its revision label is not an ancestor-or-equal of `origin/develop`. The first session read `sha256:a73d8d98…af381`, revision `fe029dd4`; section 4 records what this session reads. Same image for every shape, anchor and control. Nothing is built or pulled on either host. In the reversal arm the image is copied host to host (`docker save <id>` on the shared VM piped through the workstation's SSH sessions into `docker load` on the separate host, as the G1 A/B `control.py` relayed data), tagged `g1csr/gameserver:pinned`, and the loaded id must equal the pinned id or the arm stops. |
| Container flags | First record 2.1 unchanged: `--cpus/--memory` per shape, `--pids-limit 256 --read-only --tmpfs /tmp:rw,noexec,nosuid,nodev,size=16m --cap-drop ALL --security-opt no-new-privileges:true --user 65532:65532 -p 9600:9000/udp -p <loopback>:9601:9101/tcp --env-file <mode-0600 file>`. |
| Server config | First record 2.1 unchanged (in-memory store, sealed `require`, enemies on, AOI 50, legacy importance, 60/15/5 Hz, capacity 450, random per-session `JOIN_TOKEN_SECRET`). `/status` read-back before every run unchanged. |
| Fresh process per run | Unchanged: container removed and recreated before every run, removed at cleanup. |
| Generator binary | **No new build** (the run lead's memory rule for this session forbids local builds). The binary is the first session's, built on the workstation at `fb5e8011` from a clean tree (`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath`), sha256 `a901d5dcc383751779b7461435646797a5e1419851603c3ed1b423dced78a6c2`, go1.27.0 (first record 4.3). It is valid for this record because the loadtest and shared **sources** are identical between `fb5e8011` and this record's pre-registration commit: `git diff --quiet fb5e8011 <pre-registration commit> -- backend/loadtest backend/shared ':(exclude)backend/loadtest/results'` must be empty, checked by `driver.py build` together with the hash, and written to `build-metadata.txt` with `go version -m`. The driver refuses another hash or a non-empty diff. In the reversal arm it runs on the shared VM from this session's own directory. |
| Generator flags and mix | First record 2.1 unchanged (I1 "engaged" mix, `-join direct -sealed -encoding proto -movement cluster -baseline-entities 300 -duration 60s -warmup 5s -ramp 20`, `-players N`), except the metrics URL in the reversal arm: `-gameserver-metrics http://<loopback>:19601/metrics` (2.4). |
| Network paths | Gameplay: KCP/UDP direct over the VPC to the server's private address, UDP 9600, through **one temporary ingress rule on the server host's security group**: UDP 9600 from the generator's private `/32` only, description `temp g1-retry 2026-12-23`, created at `prepare`, revoked at cleanup, revocation verified. In the reversal arm that rule is on the **separate host's** group, from the shared VM's private `/32`. Metrics and `/status`: SSH tunnel relay only, never a TCP rule (`-L` to the server host's loopback 9601, `-R` onto the generator's loopback: 9101 in the primary arm as the first record, **19601** in the reversal arm, checked free on the shared VM first). An SSH `/32` rule is added only if the operator is not covered, the same way, and revoked the same way. |
| Gateway / TLS | Not in the path (`-join direct`); sealing is on and in the path. |

### 2.2 Shapes

Unchanged from the first record 2.2: `cpu050` 0.5 / 256m, `cpu100` 1 / 256m (anchor and idle
controls), `cpu200` 2 / 512m; `ProcessorCount` and server-GC heap count are the runtime rule
(1, 1, 2), not an observation; `GAMESERVER_GATHER_WORKERS` default 1. `cpu200` changes memory
and CPU together and this record cannot separate them.

### 2.3 What each arm's `cpu200` can and cannot conclude

- **Primary arm**: first record 2.3 unchanged. The quota equals the host's CPU count, so it is no
  limit; CFS throttling near 0 is not informative; `cpu200` reads "this code given the whole
  shared host".
- **Reversal arm**: the same argument with **"dedicated" in place of "shared"**: `cpu200` reads
  "this code given a whole dedicated 2-vCPU `c7i-flex.large`", still not quota-bound, still not a
  2-vCPU quota on a larger host. The nearest earlier reading is the G1 A/B no-limit arm on the
  same host, 5.86 (5.13-6.33) ms at 100 players (`g1ab-20261216-b-nocap-p100-r1..r3`).
- `cpu050` is quota-bound from about 75-100 players in both arms; above about 60% of its quota
  the histogram records descheduled wall time, the container's, not the code's.

### 2.4 Helpers and results

Helpers in [`2026-12-23-g1-cpu-shapes-retry/`](2026-12-23-g1-cpu-shapes-retry/), copied from the
first record's helpers and adapted, committed with this record. Their `--help` output is
authoritative for flags. The environment names hosts, never roles:
`G1CSR_SHARED_INSTANCE`, `G1CSR_SEPARATE_INSTANCE`, `SSH_KEY`, `AWS_REGION`,
`G1CSR_PRIVATE_DIR`, `G1CSR_RESULTS`. **No code path starts, stops or restarts the shared VM**;
only the separate host is ever started (from `stopped`) and stopped.

| Command | Role |
|---|---|
| `driver.py inspect` | Read-only pre-flight: hold state, CI runs in progress, image id and revision, port use, both hosts' state, `docker ps -a` and `load1` on the shared VM. Changes nothing. |
| `driver.py hold-status` | Read-only: prints the current deploy hold (owner, task, expiry) or none. |
| `driver.py authorize-ssh <host>` | Adds a temporary SSH `/32` rule for the operator on that host's group, only if needed. |
| `driver.py build` | Does **not** build: checks the existing first-session binary's sha256 and the source identity diff (2.1), writes `build-metadata.txt`. |
| `driver.py prepare` | Refuses before 11:30:00Z or while another task holds the deploy hold (waits, never removes). Sets the hold for the whole session (`expires=2026-12-23T13:00:00Z`, owner and task `g1-retry`), prints `DEPLOY HOLD SET <utc>`, waits up to 60 s and writes `runners.txt`; runs the free-plan check (`free-plan.json`); checks image, ports and binary hash; writes the env file. |
| `driver.py arm-gate` | Up to 5 host-gate checks on the shared VM, 60 s apart, with an idle `cpu100` `g1cs-gs` up (`gate-<n>` evidence). Writes the arm decision (3.7) to the session state. For the chosen arm it completes setup: the temporary UDP rule; primary: separate host started from `stopped` as generator; reversal: separate host started from `stopped`, docker and free-disk check, image transfer and id check, `-R 19601`. |
| `driver.py run <run id>` | One cell: recreate `g1cs-gs` at the run id's shape on the arm's server host, readiness and `/status`, per-cell host gate (3.6), samplers on both hosts (incl. the generator process's own CPU at 1 Hz), loadtest on the arm's generator host (none for an idle control), co-tenant state before and after. |
| `driver.py next` | Prints the next cell by the interleaved order (3.7), the bracket rule (3.8) and the time stop rule (3.9), so the choice is mechanical. |
| `driver.py fetch` | Copies a run's evidence to the workstation and redacts it before it is written locally. |
| `driver.py cleanup` | Removes `g1cs-gs` on the server host (and `g1csr/gameserver:pinned` on the separate host), shreds env files, removes session directories on both hosts, clears this task's hold only, prints `DEPLOY HOLD CLEARED <utc>`. |
| `driver.py finish-cloud` | Stops the separate host and verifies `stopped`; revokes the temporary rule(s). |
| `driver.py revoke-rule` | Revokes one temporary rule by description, for a partial cleanup. |
| `driver.py verify-cleanup` | Reads back: no `g1cs-gs`, no image tag, no env file, no session dir, no hold of this task, separate host `stopped`, no temporary rule. |
| `driver.py audit` | Greps the results directory and this record for IPv4 addresses (dotted and hex), instance, security-group, subnet, VPC and AMI ids, internal host names, the key path, and money or credit amounts. Zero hits before a commit. |
| `driver.py analyze` / `analyze.py` | Every figure of section 5 from the raw files, per arm: window, per-level medians and ranges, drift check, anchor tie per arm, validity incl. the reversal generator rule, bracket per shape and threshold. |

Raw evidence: `backend/loadtest/results/2026-12-23-g1-cpu-shapes-retry/<short sha of the
pre-registration commit>/`, with `server/<run id>/`, `generator/<run id>/`, `gate-<n>/`,
`cleanup/`; append-only (INVALID and NOT RUN runs are kept).

## 3. Expected values (written before the run)

The reference points are the first record's section 3 table (I1 `i1-20261210-p*`, G1 A/B
`g1ab-20261216-b-*` and `-b-nocap-*`), unchanged.

### 3.1 Gates and thresholds

Unchanged from the first record 3.1: G1 base-tick p99 `< 8.33 ms` (ASSUMPTION, ADR-7) and
`< 16.67 ms` (the budget), zero sustained overruns at steady state; G2 `< 50 KB/s` per client is
reported, not judged. Absolute bounds checked beside the controls: 16.67 ms tick budget, 66.7 ms
world period, 100 ms CFS period, each shape's quota and memory limit, each host's 2 vCPU.

### 3.2 Instruments

Unchanged from the first record 3.2 (bucket-differenced tick histogram over the 60 s window,
overruns from filtered `/metrics` at 1 Hz, `/status` achieved tick, cgroup `cpu.stat` and
`docker stats` of `g1cs-gs` only every 2 s, `vmstat 1` on both hosts, loadtest client-side
bandwidth and receive ratio, co-tenant `docker ps -a` before and after), plus:

| Quantity | Instrument | Notes |
|---|---|---|
| Generator process CPU | `/proc/<loadtest pid>/stat` `utime + stime` sampled at 1 Hz on the generator host by `gen-arm.sh` | % of 2 vCPU; the reversal arm's generator validity rule (3.6) |
| Runner state | at `prepare` and at every gate check: per `actions.runner.*` unit `is-active`, the `ci-runner-gate` `.paused` marker, `pgrep -u ghrunner -x Runner.Worker` | `runners.txt`; tells whether CI work was inside the host busy |
| Free-plan state | `aws freetier get-account-plan-state` (plan type and status only) and `describe-instance-types` `FreeTierEligible` for both instance types | `free-plan.json`; no amounts |

### 3.3 Expected values per arm, shape and level

**Primary arm:** the first record's 3.3 and 3.3.1 **unchanged**, every cell (`cpu050` 25-150,
`cpu200` 100-250, anchor 6.0 (4.3-8.5) ms, spreads). They are not restated; they are binding as
written there.

**Reversal arm** (server = dedicated `c7i-flex.large`). Reasons, once:

- The dedicated host read about 35% below I1 at 1 vCPU (G1 A/B capped 4.59-4.61 ms against I1's
  7.36 ms at 100 players), so the anchor is expected at the G1 A/B's reading.
- `cpu050` halves the quota: at a level its container CPU in % of its quota is about twice the
  1-vCPU shape's, so the quota binds between 50 and 100 as in the primary arm, with lower p99 at
  25-50 than on the shared VM because no co-tenant shares the cores.
- `cpu200` is the whole dedicated host (2.3); the no-limit arm of the G1 A/B (5.86 ms at 100,
  +27% over its capped arm) is why more CPU is not expected to lower p99 at 100.
- The shared VM as generator: the loadtest's own CPU about 0.25 points of 2 vCPU per player (I1),
  shared-VM host busy as the first session (about 50-65% with no load) plus that.

| Shape | Level | base-tick p99, ms (range) | container CPU median, % of quota | CFS throttled share | G1 8.33 / 16.67 |
|---|---|---|---|---|---|
| `cpu100` anchor | 100 | **4.6 (3.4-5.8)** | ~30 (24-38) | < 1% | PASS / PASS |
| `cpu050` | 25 | **0.9 (0.6-1.5)** | 13 (8-20) | 0% | PASS / PASS |
| `cpu050` | 50 | **2.3 (1.6-4.5)** | 26 (18-35) | 0-1% | PASS / PASS |
| `cpu050` | 75 | **5 (3-10)** | 42 (30-60) | 1-10% | PASS (uncertain) / PASS |
| `cpu050` | 100 | **12 (6-25)** | 62 (45-85) | 5-35% | **FAIL** / PASS (uncertain) |
| `cpu050` | 125 | **> 16, quota-bound (12-40)** | 85 (65-100) | 30-65% | FAIL / **FAIL** |
| `cpu050` | 150 | **> 18, quota-bound (14-45)** | 95 (80-100) | 45-80% | FAIL / FAIL |
| `cpu200` | 100 | **5.5 (4-8)** | 18 (13-25) | ~0, not informative | PASS / PASS |
| `cpu200` | 125 | **6.5 (4.5-10)** | 23 (17-32) | ~0 | PASS / PASS |
| `cpu200` | 150 | **8 (5-13)** | 30 (22-42) | ~0 | PASS (uncertain) / PASS |
| `cpu200` | 200 | **12 (7-22)** | 50 (38-65) | ~0 (< 2%) | **FAIL** / PASS (uncertain) |
| `cpu200` | 250 | **18 (10-35)** | 70 (55-90) | ~0 (< 3%) | FAIL / FAIL (uncertain) |

Other reversal quantities: downstream per client as I1 per level ±10% (lower at `cpu050` from
100 if throttled); receive ratio ~1.0 up to 150, 0.85-1.0 at `cpu050` 125-150; working set as the
first record 3.3 per shape; overruns 0 (0-3) at the anchor, non-zero expected at `cpu050` 100
(the positive control); generator process CPU median 6% at 25, 21% at 100, 36% at 150, 52% at
200, 62% (55-75%) at 250 of 2 vCPU; shared-VM idle median above 5% up to 200, uncertain at 250.

**Predicted reversal brackets:** `cpu050` 8.33 ms last pass **75** / first fail **100** (or
50/75); 16.67 ms last pass **100** / first fail **125** (or 75/100). `cpu200` 8.33 ms last pass
**150** / first fail **200** (or 100/150); 16.67 ms last pass **200** / first fail **250**, or "no
failing level up to 250, generator-bound".

Spread (both arms): the first record 3.3.1 unchanged (p99 ±20% below about 60% of quota, up to a
factor 1.5-2 where throttling starts or the host saturates; anchor r1-r3 ±20%).

Controls (reversal): server host busy **1-10%** of 2 vCPU on the dedicated host (G1 A/B idle
readings), every tick in the first bucket, 60.0 Hz, memory 17-28 MiB, steal below 1%. Controls
(primary): the first record 3.4, host busy 16-40%.

### 3.4 Control arm and drift check

Unchanged from the first record 3.4 with the new ids and per arm: `c0-idle-r1` first run,
`c0-idle-r2` last run after the anchor r3, `cpu100` on the arm's server host, no loadtest
process, 20 s settle, 60 s of server-side sampling. Drift check: r2 matches r1 within host busy
±3 points, container CPU ±1 point, tick p99 in the same bucket, steal ±1 point, `load1` ±0.3
(`load1`-only failure reported with the lag note). If the drift check fails, each shape is
compared only with its adjacent anchor runs in the order of 3.7.

**Anchor tie rule, per arm** (median p99 of the three anchor runs inside the band **and** every
anchor run passing both thresholds):

- **Primary arm**: to I1, band **4.9-9.9 ms** (I1 6.57-7.90 ms, `i1-20261210-p100-r1..r3`,
  widened 25%), unchanged from the first record.
- **Reversal arm**: to the G1 A/B dedicated-host capped reading `g1ab-20261216-b-p100-r1..r3`
  (4.59-4.61 ms) widened 25%: **3.4-5.8 ms**. **Never to I1.**

Otherwise the session is stated **not tied** with the direction, and the shapes are compared
only with the anchor.

### 3.5 Run ids

- Primary arm: `g1csr-20261223-<shape>-p<NNN>-r<k>` (e.g. `g1csr-20261223-cpu050-p025-r1`, anchor
  `g1csr-20261223-cpu100-p100-r1..r3`), controls `g1csr-20261223-c0-idle-r1|r2`.
- Reversal arm: `g1csr-20261223-rv-<shape>-p<NNN>-r<k>`, controls `g1csr-20261223-rv-c0-idle-r1|r2`.
- Arm-gate checks: `g1csr-20261223-gate-<n>`, n = 1-5.
- One repeat per INVALID run, next `k` (`-r4`); a second INVALID makes it NOT RUN with both
  reasons. The opening and closing controls keep `-r1` and `-r2` whatever is repeated (fixes the
  first record's 4.4 item 3 numbering); a repeated control takes `-r3`, `-r4`.

### 3.6 Validity (read before any value)

Inherited from the first record 3.6 (start state and `/status`; server steal above 10%; any
failed join or drop; receive ratio above 1.05; our container restarted; co-tenant restart or
unhealthy; DEGRADED is a result; OOM is a result, "memory-bound at N"; "zeros must be able to
move": overruns live only if some run reads non-zero, CFS at `cpu200` reading 0 is not headroom),
with these changes:

- **Per-cell host gate** (on the arm's server host, after the arm decision): over the 20 s settle
  `vmstat` median `us + sy` at most **40% of 2 vCPU** and `load1` at most **3.0**, as the first
  record. If it fails, up to **3 checks, 60 s apart (3 min)**; then the cell is **NOT RUN "host
  busy"** and the series **continues with the next cell** (no pause; reason: the 90-min slot).
- **Generator validity, primary arm**: the first record's rule unchanged (generator host median
  `us + sy` at most 70% of 2 vCPU, generator steal at most 10%).
- **Generator validity, reversal arm** (replaces the 70% host-busy rule, which the busy shared VM
  fails with no load): the loadtest process's own CPU median at most **70% of 2 vCPU**; shared-VM
  steal median at most **10%**; shared-VM idle (`id`) median at least **5%** (generator not
  starved). Shared-VM host busy is recorded per run, not a rule.

### 3.7 Arm decision, design and order

**Arm decision (mechanical).** After `prepare` (hold set, runners recorded), with an idle
`cpu100` `g1cs-gs` container up on the shared VM and no loadtest process, run the first record's
host gate (20 s `vmstat 1`, median `us + sy` at most 40% of 2 vCPU and `load1` at most 3.0) up to
**5 times, 60 s apart**, each a `gate-<n>` check with its runner state.

- **Any pass: primary arm.**
- **5 fails and free-plan check passed: reversal arm.**
- **5 fails and free-plan check failed: reversal UNKNOWN (free plan)**; cleanup and stop.

Why 5 and not 10: the slot is 90 min, and the first session already showed 20 of 20 fails over
20 min with the hold set. Why a gate at all: the first record's host-busy rule is what made its
readings interpretable; it is kept as the validity instrument, and the reversal moves the server
off the busy host instead of relaxing the bound. The gate readings are reported per check.

**Order (both arms, same runs per level, interleaved so a time cut hits both shapes alike;** a
departure from the first record's shape-by-shape order):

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

23 runs base (2 controls, 3 anchors, 18 shape runs), plus 0-12 bracket runs and at most one
repeat per INVALID. Every run as the first record 3.7: container recreated, readiness,
`/status`, 20 s settle with the per-cell gate, `-ramp 20`, `-warmup 5s` discarded, 60 s measured.

### 3.8 Bracket rule

Unchanged from the first record 3.8 (implemented by `driver.py next`, the first record's
`extras()` logic copied): a level passes a threshold only if all three runs pass it and overruns
in each window are zero or isolated (sustained = increments in at least 3 distinct 1 s
intervals); a mixed level counts as the first failing level, labelled mixed. `cpu050`: 100 fails
8.33 → run 75; 100 passes 8.33 → run 150, and 125 if 150 fails; 100 fails 8.33 but passes 16.67
→ run 125. `cpu200`: 200 passes 8.33 → run 250; 150 fails 8.33 → run 125; 200 passes 16.67 → run
250; 250 is the highest level, and a pass there is "no failing level up to 250; not bracketed
(generator-bound)", INCONCLUSIVE. Outcomes per shape and threshold: a bracket with run ids,
INCONCLUSIVE with reason (generator-bound, NOT RUN by the stop rule or host busy, second
INVALID), memory-bound at N, or INVALID.

### 3.9 Stop rules

The session runs only inside the VM slot granted by the run lead: **11:30Z to 13:00Z on
2026-12-23, hard end**. Before `prepare`: confirm the `g6-nakama-login` hold is released
(`hold-status`), record `docker ps -a` and `load1` on the shared VM, and ask the run lead if
another lane may still run VM work.

- **(a) Time.** The deploy hold is set at the start of `prepare` with
  `expires=2026-12-23T13:00:00Z`, owner and task `g1-retry`, and kept **for the whole session in
  both arms**, cleared only by `cleanup`. No new cell starts unless that cell, anchor r3 and
  `c0-idle-r2` can all end by **12:35Z**, with cell time max(170 s, median observed cell time).
  When only that reserve remains, the remaining shape and bracket cells are skipped and the two
  closing runs are run. **Cleanup starts by 12:40Z and is done by 13:00Z.** Unrun cells are
  **NOT RUN**, never extended, and the affected bracket is INCONCLUSIVE with the reason.
- **(b) Co-tenant event** on the shared VM (either arm) during a run: that run INVALID; the
  series pauses for a manual look before the next cell (inherited).
- **(c) CI.** A `cd.yml` or `Nightly remote smoke` run in progress: wait, do not start a cell (the
  wait counts against (a)).
- **(d) OOM**: result of that level, higher levels of that shape not run.
- **(e) Gate.** Nothing on either host before 11:30:00Z; another task's hold is never removed.
- **(f) Host busy.** Arm gate: 3.7. Per cell: 3 checks, then NOT RUN, series continues (3.6).
- **(g) Reversal setup failure** (separate host not `stopped` at start, docker absent, less than
  2 GiB free on its root filesystem, loaded image id differs, port 19601 busy on the shared VM):
  the reversal arm is **UNKNOWN** with the reason; no install, no workaround; cleanup and stop.

The UTC window is recorded in section 4: hold set, arm decision, first run start, last run end,
hold cleared, separate host stopped (verified), rules revoked (verified). The run lead is sent
the hold start, the arm decision and the hold release as each happens.

### 3.10 Departures from the first record

| Item | First record | This record | Why |
|---|---|---|---|
| Host gate before the first cell | per cell, up to 10 checks, then pause | **arm gate**: up to 5 checks once, then the arm decision | 90-min slot; 20 of 20 fails in the first session |
| Per-cell gate | up to 10 min, then pause | up to 3 checks (3 min), NOT RUN, continue | slot |
| Order | shape by shape | interleaved `cpu050`/`cpu200` per round | a time cut hits both shapes alike |
| Last cell end / cleanup start | 08:05Z / 08:10Z | **12:35Z / 12:40Z**, cell time max(170 s, median) | new slot |
| Deploy hold | run window | whole session, `expires` 13:00Z, runner state recorded | the CI runner pause should cover every reading |
| Server host | shared VM | shared VM (primary) or **separate `c7i-flex.large`** (reversal) | reversal moves the server off the busy host |
| Host family | m7i | m7i (primary) or **c7i** (reversal) | consequence of the reversal |
| Generator validity | generator host busy ≤ 70% | primary unchanged; reversal: loadtest process CPU ≤ 70%, steal ≤ 10%, idle ≥ 5% | busy shared VM fails the host rule with no load |
| Anchor reference | I1, 4.9-9.9 ms | primary I1 4.9-9.9 ms; reversal G1 A/B 3.4-5.8 ms | the reversal is a dedicated host |
| Metrics `-R` port | 9101 | 9101 (primary), **19601** (reversal, on the shared VM) | avoid the shared VM's ports in use |
| Image | already on the server host | reversal: `docker save` / `docker load` host to host, id verified, tag `g1csr/gameserver:pinned` | the separate host has no image |
| Control run ids | retry renumbered the opening slot `-r2` | `-r1` opening, `-r2` closing always | first record 4.4 item 3 |
| Generator binary | built at the pre-registration commit | first session's binary, built at `fb5e8011`, reused after a hash and source-identity check | no local builds allowed this session; same source |

### 3.11 What this record cannot conclude, decided in advance

Inherited from the first record 3.10, in both arms: no players-per-server ceiling (ADR-7); not
real combat; not co-hosting; not other or larger instance types; not I1's store path (in-memory);
memory and CPU not separated at `cpu200`; tick above about 60% of quota is the container's; max
tick is a bucket bound; a pass at 250 is not a bracket; no G6, G2 reported not judged. Per arm:

- **Primary arm**: not a dedicated host (the co-tenants' share is bounded by the control only).
- **Reversal arm**: **cannot tie to I1** and cannot be compared with the first record's
  shared-host expectations or with I1's per-level numbers; only with its own anchor and the G1
  A/B. It is one `c7i-flex.large`, a different host family from I1's server. `cpu200` is "this
  code given a whole dedicated 2-vCPU host". The generator shares its host with co-tenants; its
  validity rule bounds that, it does not remove it.
- A failed arm gate says the shared VM was busy over those 5 minutes, not why.

### 3.12 Confidentiality, shared-VM conduct and the free-plan check

- Inherited from the first record 3.11: no IPv4 address, host name, instance, security-group,
  subnet, VPC or AMI id, key path, secret or price in any committed file; addresses resolved in
  memory; every evidence file redacted before it is written locally; `driver.py audit` zero hits
  before a commit (it now also flags money and credit amounts). Hosts are named by role and type.
- Hold path from `DEPLOY_HOLD_FILE`; owner and task `g1-retry`; another task's hold is never
  removed; ours is cleared by `cleanup`.
- On the shared VM nothing is restarted, deployed, pruned or removed except our container, our
  session directory and our env file. On the separate host only our container, our image tag,
  our session directory and our env file. The shared VM is never started, stopped or restarted.
- **Free plan.** The reversal uses only the two existing instances: no new instance, volume,
  address, image or upgrade. `prepare` reads the account plan state and both instance types'
  `FreeTierEligible` flag and writes `free-plan.json` with only `accountPlanType`,
  `accountPlanStatus` and the two booleans. The reversal is allowed only if the plan is `FREE`
  and `ACTIVE` and both flags are true. No amount of money or credit is recorded anywhere.
- The separate host is stopped at cleanup and verified `stopped`, in either arm.

## Gate and sizing rows

Filled after the session: the exact rows for `READINESS-GATES.md` G1 and `TIER-SIZING.md` (cell,
value or UNKNOWN / INCONCLUSIVE, run ids). This record never edits those files.
