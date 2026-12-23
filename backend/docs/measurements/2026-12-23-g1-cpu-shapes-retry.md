# G1 container CPU shapes, retry: 0.5 vCPU and 2 vCPU bracketed against a 1-vCPU anchor, with a pre-registered role-reversal fallback (2026-12-23)

**Status: RECORD WRITTEN BEFORE THE FIRST RUN.** Sections 1-3 are committed before any VM action
of this session, controls and gate checks included; the commit that adds them, together with the
helpers in [`2026-12-23-g1-cpu-shapes-retry/`](2026-12-23-g1-cpu-shapes-retry/), is the proof of
order. Sections 4 and later are added after the session and must not change sections 1-3 except
to mark which expectations were wrong.

**Status update (2026-12-23): SESSION RAN IN THE REVERSAL ARM; BOTH SHAPES INCONCLUSIVE AT BOTH
THRESHOLDS. Sections 4-11 and the filled "Gate and sizing rows" were added after the session;
sections 1-3 are unchanged since the pre-registration commit `4e32e457`.** The arm gate failed 5
of 5 checks on the shared VM, so the server ran on the separate host. 8 runs ran and all are
valid. 15 base slots are NOT RUN under the time stop rule 3.9 (a), so no level of any shape has
the three runs that the bracket rule 3.8 needs. The anchor tie is not evaluated (two anchor runs
of three). Section 7 marks the expectations that were wrong. The paragraph above is the original
status and describes the state at that commit.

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

## 4. Session facts

Raw evidence: [`backend/loadtest/results/2026-12-23-g1-cpu-shapes-retry/4e32e45/`](../../loadtest/results/2026-12-23-g1-cpu-shapes-retry/4e32e45/)
(`summary.json`, `session-state.json`, `arm-decision.json`, `separate/<run id>/` for the server
side, `shared/<run id>/` for the generator side, `shared/g1csr-20261223-gate-<n>/`,
`shared/runners/`, `ci/`, `session/`, `cleanup/`, and the notes `arm-gate-note.txt`,
`runner-worker-check.txt`, `cleanup/verify-note.txt`, `cleanup/separate-lifetime.txt`). In this
section and below, a file name without a directory is in that evidence directory.

### 4.1 Order of commits and VM actions

| Event | UTC | Source |
|---|---|---|
| Pre-registration commit `4e32e457` (sections 1-3 and helpers) | 2026-12-23T11:27:11Z | `git log` |
| Binary hash and source-identity check (local, no VM) | 11:31:40Z | `build-metadata.txt` |
| First VM action: read-only hold poll on the shared VM | 11:34:04Z | `hold-polls.ndjson` |
| Read-only pre-flight of the shared VM | 11:37:49Z | `preflight-shared.txt` |
| `prepare` | 11:39:17Z | `session-state.json` `prepare_utc` |
| Helper fixes for deviations 1 and 4 committed (`9321c266`) | after the session | `git log` |
| Session evidence committed (`ae1653d2`) | after the session | `git log` |

The pre-registration commit precedes every VM action and every reading in this record by at
least 6 min 53 s. The helper changes of deviations 1 and 4 (4.5) were applied during the session
and committed after it; they change no rule of sections 1-3.

### 4.2 The run window (UTC, 2026-12-23)

| Item | Start | End | Source |
|---|---|---|---|
| VM slot granted by the run lead | 11:30Z | 13:00Z (hard end) | 3.9 |
| Deploy hold (owner and task `g1-retry`, `expires=2026-12-23T13:00:00Z`) | set 11:39:21Z | cleared 12:34:32Z | `deploy-hold.txt`, `cleanup/hold.txt` |
| Arm gate checks `g1csr-20261223-gate-1..5` | 11:44:30Z | 11:48:49Z (last check observed) | `shared/runners/g1csr-20261223-gate-<n>.txt` |
| Arm decision: **reversal** | 11:49:14Z | | `arm-decision.json` |
| Separate host (reversal server) | started from `stopped` 11:49:52Z | stopped, verified `stopped` 12:37:30Z | `separate-start.json`, `cleanup/separate-lifetime.txt`, `cleanup/verify.txt` |
| Image transfer shared VM to separate host | 11:50:25Z | 11:53:54Z | `session/image-transfer.txt` |
| Temporary UDP 9600 rule on the separate host's group (shared VM `/32` only) | created 11:54:13Z | revoked, 0 remaining, checked 12:46:45Z | `udp-rule.json`, `cleanup/rules.json` |
| Temporary SSH `/32` rule on the separate host's group | created 11:49:36Z | revoked, 0 remaining, checked 12:47:16Z | `ssh-access-separate.json`, `cleanup/rules.json` |
| Temporary SSH `/32` rules on the shared VM's group | see 4.5 item 5 | last revoked, 0 remaining, checked 12:47:02Z | `ssh-access-shared.json`, `cleanup/rules.json`, `cleanup/verify-note.txt` |
| First run start (`g1csr-20261223-rv-c0-idle-r1`) | 11:55:24Z | | `session-state.json` |
| Series paused (false co-tenant flag, 4.5 item 4) | 11:57:34Z | resumed 12:07:26Z | `session-state.json` `notes`, `resumes` |
| Time stop rule 3.9 (a) skipped the remaining base slots | 12:26:48Z | | `session-state.json` `skipped` |
| Last run end (`g1csr-20261223-rv-c0-idle-r2`) | | 12:32:43Z | `session-state.json` |
| Post-session runner check (read-only SSH, no hold) | 12:43Z | 12:46Z | `runner-worker-check.txt` |
| Last VM or cloud action: rules read back as zero | | 12:47:16Z | `cleanup/rules.json` |

The hold was held for 55 min 11 s and the separate host ran for 47 min 38 s. Every VM and cloud
action lies inside the slot: the first at 11:34:04Z, the last at 12:47:16Z. The last run ended
2 min 17 s before the 12:35Z bound of 3.9 (a), and cleanup started at 12:34:32Z, before the
12:40Z bound.

### 4.3 Build, binary and hosts read at the session

- **Image** (deviation 1, 4.5): `prepare` read the stack's id on the shared VM as
  `sha256:b876911483e3227fe8312407704a0717b3fd5151c1883fcf562dbde70aca92ab`, revision label
  `2a109c4ff3d0b49a24fb97da137511f661554f8f`, image created 2026-12-23T01:47:16Z
  (`session/image-check.txt`, `preflight-shared.txt`, `shared/session/image.txt`). The stack's
  `rpg-gameserver` ran this id with 1 vCPU / 256 MiB. `2a109c4f` is an ancestor of
  `origin/develop`, and `git diff fe029dd4 2a109c4f -- backend/gameserver-dotnet
  backend/deploy/docker/Dockerfile.gameserver-dotnet` is empty (checked for this write-up), so
  the server source and its Dockerfile equal those of the first session's image. The loaded id on
  the separate host equals the pinned id (`session/image-transfer.txt`,
  `separate/session/image.txt`). Every run's container was created from this id
  (`summary.json` `container.image`), not OOM-killed and not restarted.
- **Binary**: `loadtest` sha256 `a901d5dcc383751779b7461435646797a5e1419851603c3ed1b423dced78a6c2`,
  go1.27.0, `vcs.revision=fb5e8011…`, `vcs.modified=false`; `git diff --quiet fb5e8011 HEAD --
  backend/loadtest backend/shared ':(exclude)backend/loadtest/results'` was empty at the check
  (`build-metadata.txt`), and also between `fb5e8011` and `4e32e457` (checked again for this
  write-up). The shared VM's copy has the same hash (`shared/session/binary-sha256.txt`). No
  build ran.
- **`/status` read-back** before every run matched 2.1: `sim_critical_hz` 60, `sim_world_hz`
  15, `sealed_required` true, `capacity` 450, `aoi_radius` 50, `importance_profile` legacy
  (`summary.json` `status_config`, each run). Start state `ready players_online=0 connections=0`
  in every run (`ready.txt`).
- **`ProcessorCount`**: not shown by `/status` or the log (`processor_count: null`); 2.2 stays a
  stated runtime rule.
- **Separate host**: 2 vCPU (Intel Xeon Platinum 8488C, KVM), 3 812 MiB, no swap, Docker
  29.1.3 with cgroup v2, root filesystem 65% used with 2.5 GiB free, so the 2 GiB rule of 3.9 (g)
  passed; nothing but our container on it before and after every run (`separate/session/`,
  `session/separate-preflight.txt`, `separate/<run id>/cotenants-*.txt`).
- **Shared VM** (generator in this arm): `load1` 5.64 at the pre-flight 11:37:49Z, before the
  hold; 41 containers listed by `docker ps -a`, root filesystem 90% used
  (`preflight-shared.txt`).
- **Clocks**: chrony offsets on the server host at most 1.6 µs in every run (`summary.json`
  `chrony_max_offset_s`).
- **Hold file**: no other task's hold at any of three polls 11:34:04Z-11:39:15Z
  (`hold-polls.ndjson`).
- **CI**: no `cd.yml` or `Nightly remote smoke` run in progress at `inspect`, `prepare` or before
  any run (`ci/*.json`).
- **Free plan**: `accountPlanType` FREE, `accountPlanStatus` ACTIVE, `FreeTierEligible` true for
  both instance types, read at 11:39:00Z (`free-plan.json`). No instance, volume, address or
  image was created and nothing was upgraded (11).

### 4.4 Arm decision: gate readings and runner state

The arm gate ran on the shared VM with an idle `cpu100` `g1cs-gs` up and no `loadtest` process
(3.7). Each check is 20 one-second `vmstat` samples and one `load1` reading.

| Check | Runner reading (UTC) | `us + sy` median (% of 2 vCPU) | 1 s range | `load1` | Steal max | Pass |
|---|---|---|---|---|---|---|
| `g1csr-20261223-gate-1` | 11:44:30Z | 52.5 | 10-80 | 1.14 | ≤ 1% | no |
| `g1csr-20261223-gate-2` | 11:45:34Z | 54.0 | 8-82 | 1.17 | 1% | no |
| `g1csr-20261223-gate-3` | 11:46:39Z | 70.0 | 7-81 | 1.29 | ≤ 1% | no |
| `g1csr-20261223-gate-4` | 11:47:44Z | 47.0 | 10-89 | 1.16 | ≤ 1% | no |
| `g1csr-20261223-gate-5` | 11:48:49Z | 63.5 | 8-84 | 0.91 | 1% | no |

(`arm-decision.json`, `shared/g1csr-20261223-gate-<n>/gate-1-vmstat.log`, `gate-1-loadavg.txt`.)
All 5 checks failed on `us + sy`; `load1` passed in all 5. The free-plan check had passed, so the
mechanical rule of 3.7 selected the **reversal arm** at 11:49:14Z.

**Runner state.** At `prepare` (11:40:36Z), at each gate check and after the hold was cleared
(12:34:35Z), the driver read the same state: runner unit `cuvara-vm-1` `active`, `cuvara-vm-2`
`inactive`, **no `.paused` marker**, and **one `Runner.Worker` process**
(`runners.txt`, `shared/runners/*.txt`). The post-session check (`runner-worker-check.txt`)
found that this Worker held one CI job of another repository (job `sgl-scan`, workflow "API
contract") from **11:39:22Z, 1 s after the hold was set, to 12:37:12Z**, 2.6 min after the hold
was cleared; it completed with conclusion success. So **the deploy hold did not stop CI load on
the shared VM** at any point of the session: every arm-gate reading and every generator-side
reading of this record includes that job. Nothing was killed or stopped.

That note also states that the driver's runner readings queried unit names that do not exist on
the host, so its "inactive" values carry no information, and that the real runner unit was active
all session. This write-up cannot settle the unit names (no VM access after the session). The
helper source enumerates `actions.runner.Cuvara.cuvara-vm-*.service` with `systemctl
list-unit-files` and prints the short name (`driver.py` `RUNNERS_SH`), which does not by itself
match the note. The two sources agree on every reading that matters here: no pause marker, a
Worker present, a job running.

### 4.5 Departures from sections 2-3, and why

1. **Pinned image id.** 2.1 pins "the id the shared VM's stack runs, re-read at `prepare`". The
   helper had the first session's id `sha256:a73d8d98…af381` hard-coded, and that id was no
   longer on the host. The constant was set to the stack's id read at `prepare`
   (`sha256:b8769114…a92ab`, revision `2a109c4f`), which is what 2.1 requires (`driver.py`,
   commit `9321c266`). The ancestor rule held, and the game server source and Dockerfile equal
   the first image's (4.3). The image therefore differs from the first record's by id and revision
   label, not by server source.
2. **Arm gate taken while a CI job ran.** All five gate checks (11:44:30Z-11:48:49Z) were read
   with the `Runner.Worker` job of 4.4 running (`arm-gate-note.txt`). A rule from the parent
   (take the first gate check only after `Runner.Worker` exits) arrived at about 11:55Z, after
   the arm decision at 11:49:14Z. The lead then allowed a re-gate as `gate-6..10` if the Worker
   exited by 12:05:00Z. It did not: it was still present at 12:00:55Z, 12:01:34Z and 12:06:28Z,
   so `gate-6..10` were not run and the reversal decision stands. `g1csr-20261223-rv-c0-idle-r1`
   (11:55:24Z-11:57:20Z) ran before the lead's decision reached the operator. The arm decision is
   therefore "the shared VM was busy over those 5 minutes **with a CI job running**"; whether it
   would pass with no CI job is not known.
3. **Separate host stopped, not terminated.** A terminate of the separate host was requested
   during the session and then withdrawn before any action. The host was only stopped, as 3.12
   requires; its volume and key pair were kept (`cleanup/separate-lifetime.txt`).
4. **False co-tenant pause.** After `g1csr-20261223-rv-c0-idle-r1`, `server-arm.sh` flagged
   COTENANTS-CHANGED at 11:57:34Z and stop rule 3.9 (b) paused the series. The separate host has
   no co-tenant: `cotenants-before.txt` was empty (0 bytes) and `cotenants-after.txt` a single
   blank line (1 byte), in that run and in every later run. The manual look at 12:08Z confirmed
   zero other containers before and after. The co-tenant diff was changed to ignore blank lines
   (`server-arm.sh`, commit `9321c266`), re-uploaded, and the series resumed at 12:07:26Z. No
   analyzer row changed. The pause cost about 11 minutes of the slot (last control end
   11:57:20Z, next run start 12:08:18Z).
5. **Clean-up verification needed SSH again.** `cleanup` revoked every temporary rule at
   12:35:35Z and `finish-cloud` re-revoked them at 12:37:30Z. `verify-cleanup` then had no SSH
   path to the shared VM, because its shared-VM checks need SSH that the earlier steps had removed
   (a helper ordering defect, not fixed). The operator re-authorized one temporary shared-VM SSH
   `/32` rule (same description), ran `verify-cleanup` at 12:39:51Z and revoked the rule
   (`revoke-rule` reports zero session rules at 12:40:36Z). `verify.txt` therefore lists one
   error, `ssh-shared rule remains`, which is the rule re-created for that check; every shared-VM
   check in it passed (`cleanup/verify-note.txt`). A further temporary shared-VM SSH rule was
   created at 12:43:13Z for the read-only runner check of 4.4 and revoked; zero rules remained at
   12:47:02Z (`ssh-access-shared.json`, `cleanup/rules.json`). The receipts keep only the last
   shared-VM SSH rule, so **the creation time of the session's first shared-VM SSH rule is not in
   the evidence**.
6. **Anchor run id numbering** (found in this write-up). 3.7 places three anchor slots: item 2
   (`r1`), item 5 (`r2`) and item 11 (`r3`, closing). Item 5 was NOT RUN by 3.9 (a). The driver
   numbers `k` by the count of runs of a cell, so the closing anchor (item 11, slot `anchor-3` in
   `session-state.json`) carries the id `g1csr-20261223-rv-cpu100-p100-r2`. No
   `g1csr-20261223-rv-cpu100-p100-r3` exists. The anchor has two runs, the first and the last of
   the loaded series.
7. **Evidence layout.** 2.4 names `server/<run id>/` and `generator/<run id>/`; the helpers write
   by host role, `separate/<run id>/` (server in this arm) and `shared/<run id>/` (generator in
   this arm). Each arm-gate directory names its files `gate-1-*`. No content changes.
8. **No per-run co-tenant check on the shared VM.** 3.9 (b) applies to a co-tenant event on the
   shared VM in either arm. In the reversal arm the per-run co-tenant files were written on the
   server host (the separate host) only; the generator side (`shared/<run id>/`) has none. The
   shared VM's co-tenants were recorded once at the session start (`shared/session/cotenants.txt`,
   `session/prepare-shared-docker-ps.txt`). A co-tenant restart on the shared VM during a run
   would not have been detected. The generator validity rule of 3.6 passed in every run (5.2).

## 5. Results: validity before value

### 5.1 Every slot

| Run id | Role (3.7) | Validity | Reason |
|---|---|---|---|
| `g1csr-20261223-rv-c0-idle-r1` | opening control, `cpu100` | **valid** | |
| `g1csr-20261223-rv-cpu100-p100-r1` | anchor, item 2 | **valid** | |
| `g1csr-20261223-rv-cpu050-p025-r1` | `cpu050` round 1 | **valid** | |
| `g1csr-20261223-rv-cpu050-p050-r1` | `cpu050` round 1 | **valid** | |
| `g1csr-20261223-rv-cpu050-p100-r1` | `cpu050` round 1 | **valid** | |
| `g1csr-20261223-rv-cpu200-p100-r1` | `cpu200` round 1 | **valid** | |
| `cpu200` 150, 200 of round 1 | | **NOT RUN** | 3.9 (a) at 12:26:48Z |
| anchor, item 5 | | **NOT RUN** | 3.9 (a) |
| `cpu050` 100, 50, 25 and `cpu200` 200, 150, 100 (round 2) | | **NOT RUN** | 3.9 (a) |
| `cpu050` 25, 50, 100 and `cpu200` 100, 150, 200 (round 3) | | **NOT RUN** | 3.9 (a) |
| bracket extras (3.8) | | **not selected** | no level had three runs |
| `g1csr-20261223-rv-cpu100-p100-r2` | closing anchor, item 11 (4.5 item 6) | **valid** | |
| `g1csr-20261223-rv-c0-idle-r2` | closing control, `cpu100` | **valid** | |

**8 runs, all valid, none INVALID; 15 base slots NOT RUN** (`session-state.json` `skipped`). Every
run passed: start state and `/status`; the per-cell host gate on the first check (server host
`us + sy` median 0-1%, `load1` at most 0.14); server steal max 1%; 0 failed joins (25, 50, 100
of 25, 50, 100 joined, all sealed); receive ratio 0.9878-1.0083; no restart, no OOM; chrony
offset at most 1.6 µs; and the reversal generator rule (loadtest process CPU median at most 18.4%
of 2 vCPU, shared-VM steal median 0 and max 1%, shared-VM idle median 13.0-42.0%). No co-tenant
change on the server host (`summary.json` `invalid_reasons: []` per run; 4.5 items 4 and 8).

The time stop rule's arithmetic (3.9 (a)) at 12:26:48Z: cell time max(170 s, median observed
116.5 s) = 170 s; one more cell, the closing anchor and the closing control need 510 s, which
would end after 12:35:00Z, so the remaining base slots were skipped and the two closing runs ran.

### 5.2 Per-run readings (60 s window)

Server side on the separate host (`separate/<run id>/`), generator side on the shared VM
(`shared/<run id>/`), all from `summary.json`. Tick p99 is the bucket-differenced histogram over
the window (3.2). "Overruns" are increments of `gameserver_tick_overruns_total` in the window,
with the number of distinct 1 s intervals that saw one. CPU is the container's median over its own
quota; "throttled" is CFS periods throttled over periods in the window.

| Run id | Players | Window (UTC) | p99 (ms) | Highest bucket (ms) | Overruns (s) | CPU % of quota | Throttled | Server host busy med (% of 2 vCPU) | `loadtest` CPU med (% of 2 vCPU) | Shared VM busy / idle med | Downstream (KiB/s per client) | Receive ratio | Working set (MiB) | 8.33 / 16.67 |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| `g1csr-20261223-rv-c0-idle-r1` | 0 | 11:56:05-11:57:05 | 0.495 | 0.5 | 0 | 1.0 | 0 / 578 | 2.0 | none | 70 / 30 | — | — | 25.8 (`docker stats` max) | PASS / PASS |
| `g1csr-20261223-rv-cpu100-p100-r1` | 100 | 12:09:10-12:10:10 | **4.93** | 25 | 0 | 32.3 | 3 / 581 (0.52%) | 19.0 | 18.3 | 86 / 14 | 57.1 | 1.0082 | 100.7 | PASS / PASS |
| `g1csr-20261223-rv-cpu050-p025-r1` | 25 | 12:13:00-12:14:00 | **0.95** | 10 | 0 | 15.3 | 0 / 581 | 6.0 | 5.0 | 75 / 24.5 | 27.8 | 1.0066 | 70.0 | PASS / PASS |
| `g1csr-20261223-rv-cpu050-p050-r1` | 50 | 12:16:23-12:17:23 | **2.25** | 5 | 0 | 28.4 | 0 / 581 | 10.0 | 8.9 | 77 / 22.5 | 37.6 | 1.0066 | 80.8 | PASS / PASS |
| `g1csr-20261223-rv-cpu050-p100-r1` | 100 | 12:19:36-12:20:36 | **8.60** | 100 | **19 (8)** | 65.5 | 92 / 581 (15.8%) | 19.0 | 17.9 | 86 / 14 | 55.0 | 0.9878 | 100.8 | **FAIL / FAIL** |
| `g1csr-20261223-rv-cpu200-p100-r1` | 100 | 12:24:45-12:25:45 | **7.14** | 25 | 0 | 19.6 | 0 / 581 | 22.5 | 18.2 | 86 / 14 | 57.8 | 1.0083 | 110.9 | PASS / PASS |
| `g1csr-20261223-rv-cpu100-p100-r2` | 100 | 12:28:03-12:29:03 | **4.69** (4.685) | 25 | 0 | 32.7 | 1 / 581 (0.17%) | 19.0 | 18.4 | 87 / 13 | 57.3 | 1.0072 | 101.1 | PASS / PASS |
| `g1csr-20261223-rv-c0-idle-r2` | 0 | 12:31:30-12:32:30 | 0.495 | 0.5 | 0 | 1.0 | 0 / 580 | 2.0 | none | 58 / 42 | — | — | 21.3 (`docker stats` max) | PASS / PASS |

Achieved tick: median 59.99-60.00 Hz in every run, lowest 1 s reading 59.83 Hz in
`g1csr-20261223-rv-cpu050-p100-r1` (`summary.json` `status`). Entities: 6 in both controls,
players + 300 in every loaded run. The loadtest's own reading of the server's p99 agrees within
0.4 ms in every loaded run (`lt_tick_p99_ms`, for example 8.40 ms in
`g1csr-20261223-rv-cpu050-p100-r1`).

**Why `g1csr-20261223-rv-cpu050-p100-r1` fails each threshold.** Checked against the raw
`separate/g1csr-20261223-rv-cpu050-p100-r1/metrics-1hz.log` for this write-up:

- **8.33 ms: FAIL on the p99 itself** (8.60 ms > 8.33 ms), and also on sustained overruns.
- **16.67 ms: FAIL on sustained overruns only.** The p99 of 8.60 ms is **below** 16.67 ms. The
  overrun counter rose by **19 in 8 distinct 1 s intervals** of the window, and 3.8 counts
  increments in at least 3 distinct intervals as sustained. In the same window 24 of 3 495 ticks
  took more than 10 ms, 15 more than 50 ms, 2 more than 75 ms and none more than 100 ms. The other
  seven runs read 0 overruns in the window, and none of their ticks exceeded 25 ms.

### 5.3 Controls, drift check, anchor tie and the zero checks

- **Controls**: `g1csr-20261223-rv-c0-idle-r1` and `-r2` read every tick in the first bucket
  (`<= 0.5 ms`), 59.995 / 59.997 Hz, container CPU 1.0% of 1 vCPU, server host busy median 2.0%,
  steal 0, memory 25.8 / 21.3 MiB (`docker stats` max). The shared VM, with no `loadtest`
  process, read 70% and 58% busy medians.
- **Drift check (3.4): passes** (`summary.json` `arms.reversal.drift`): host busy difference 0.0
  points (bound ±3), container CPU 0.03 points (±1), tick p99 in the same bucket (0.5 ms), steal
  0.0 points (±1), `load1` 0.16 (±0.3). The shapes may therefore be compared across the session,
  not only with their adjacent anchor runs.
- **Anchor tie (3.4, reversal): NOT EVALUATED.** The rule takes the median p99 of **three**
  anchor runs; two ran (4.5 item 6). As a fact, not a tie: both runs,
  `g1csr-20261223-rv-cpu100-p100-r1` 4.93 ms and `g1csr-20261223-rv-cpu100-p100-r2` 4.69 ms,
  lie inside the band 3.4-5.8 ms and pass both thresholds with 0 overruns. The driver printed
  `ties: false` because its rule requires three runs (`analyze.py`, `len(anchor) == 3`); that
  `false` means "not evaluated", not "not tied". The session is neither tied to the G1 A/B nor
  shown not to tie.
- **Overrun counter: live** (`overrun_counter_demonstrated: true`). It read 19 in the window of
  `g1csr-20261223-rv-cpu050-p100-r1`, so the zeros of the other runs are results. That run is
  also the positive control 3.3 named.
- **CFS throttling counter: live.** It read 92, 3 and 1 throttled periods in
  `g1csr-20261223-rv-cpu050-p100-r1`, `rv-cpu100-p100-r1` and `rv-cpu100-p100-r2`. The 0 of
  `g1csr-20261223-rv-cpu200-p100-r1` is a reading, and per 2.3 it is not headroom.

## 6. Bracket and throttling per shape

| Shape | 8.33 ms bracket | 16.67 ms bracket | Throttled share | Outcome |
|---|---|---|---|---|
| `cpu050` (0.5 vCPU / 256 MiB) | **NOT BRACKETED** | **NOT BRACKETED** | 0 / 581 at 25 and 50; **15.8%** (92 / 581) at 100 | **INCONCLUSIVE**: NOT RUN by the stop rule 3.9 (a); one valid run per level (`g1csr-20261223-rv-cpu050-p025-r1`, `-p050-r1`, `-p100-r1`) |
| `cpu200` (2 vCPU / 512 MiB) | **NOT BRACKETED** | **NOT BRACKETED** | 0 / 581 at 100, not informative (2.3) | **INCONCLUSIVE**: NOT RUN by the stop rule 3.9 (a); one valid run at 100 (`g1csr-20261223-rv-cpu200-p100-r1`), 150 and 200 not run |
| `cpu100` anchor at 100 (1 vCPU / 256 MiB) | not a bracket | not a bracket | 0.52% and 0.17% | two of three runs, both PASS / PASS (`g1csr-20261223-rv-cpu100-p100-r1`, `-r2`) |

What the single runs do and do not establish under 3.8:

- **`cpu050` at 100 cannot pass** either threshold: its one run fails both, and a level passes only
  if all three runs pass. So **the first failing level of `cpu050` is at most 100 at both
  thresholds**. 25 and 50 each have one passing run, so **no last passing level is
  established**, and with three runs either could still have failed. The bracket is
  INCONCLUSIVE.
- **`cpu200`** has one passing run at 100 and nothing above it: no failing level is known and no
  last pass is established.
- `summary.json` gives each `cpu050` and `cpu200` outcome as INCONCLUSIVE with the reason
  "level(s) … have fewer than 3 valid runs and no failing level was found". **The outcome is
  right; the wording is not, for `cpu050`:** `analyze.py` labels every level with fewer than
  three valid runs `incomplete` before it looks at the runs, so a one-run level whose run fails
  is not reported as failing. The upper bound above (first fail at most 100) comes from this
  write-up, not from the driver.

These are the 3.8 outcome "INCONCLUSIVE with reason and run ids". They are not a PASS for any
level of any shape.

## 7. Expected versus measured

Reversal-arm expectations of 3.3, per run (one run each; "inside" means inside the stated
range). The primary-arm expectations are not tested.

| Expectation (3.3) | Expected | Measured | Mark |
|---|---|---|---|
| Anchor p99 | 4.6 (3.4-5.8) ms | 4.93, 4.69 ms (`rv-cpu100-p100-r1`, `-r2`) | inside; r1 to r2 differs by 5%, inside the ±20% spread of 3.3 |
| Anchor CPU / throttled / overruns | ~30 (24-38)% / < 1% / 0 (0-3) | 32.3, 32.7% / 0.52%, 0.17% / 0, 0 | inside |
| `cpu050` 25: p99 / CPU / throttled | 0.9 (0.6-1.5) ms / 13 (8-20)% / 0% | 0.95 ms / 15.3% / 0% (`rv-cpu050-p025-r1`) | inside |
| `cpu050` 50: p99 / CPU / throttled | 2.3 (1.6-4.5) ms / 26 (18-35)% / 0-1% | 2.25 ms / 28.4% / 0% (`rv-cpu050-p050-r1`) | inside |
| `cpu050` 100: p99 / CPU / throttled | 12 (6-25) ms / 62 (45-85)% / 5-35% | 8.60 ms / 65.5% / 15.8% (`rv-cpu050-p100-r1`) | inside, p99 below the point |
| `cpu050` 100: G1 8.33 / 16.67 | FAIL / PASS (uncertain) | FAIL / **FAIL** (sustained overruns, 5.2) | **[WRONG] at 16.67 ms**, one run |
| Overruns at `cpu050` 100 (positive control) | non-zero | 19 in 8 s | as expected |
| `cpu200` 100: p99 / CPU / throttled | 5.5 (4-8) ms / 18 (13-25)% / ~0 | 7.14 ms / 19.6% / 0 (`rv-cpu200-p100-r1`) | inside, p99 above the point |
| More CPU does not lower p99 at 100 (G1 A/B no-limit +27%) | `cpu200` not below the anchor | 7.14 against 4.69-4.93 ms, +45% to +52% | same direction, one run |
| Controls: server host busy / first bucket / Hz / memory / steal | 1-10% / all / 60.0 / 17-28 MiB / < 1% | 2.0% / all / 59.995-59.997 / 25.8, 21.3 MiB / 0 | inside |
| Downstream per client (I1 ±10%, KiB/s) | 28.4 (25.5-31.3) at 25; 38.5 (34.7-42.4) at 50; 56.9 (51.2-62.6) at 100, lower at `cpu050` 100 if throttled | 27.8; 37.6; 57.1, 57.3, 57.8, and 55.0 at `cpu050` 100 | inside; `cpu050` 100 lowest at 100, as expected |
| Receive ratio | ~1.0 up to 150 | 0.9878-1.0083 | inside |
| Working set (first record 3.3) | 76 (60-100), 84 (70-105), 105 (85-130) MiB for `cpu050` 25/50/100; 105 (85-130) anchor; 120 (90-170) `cpu200` 100 | 70.0, 80.8, 100.8; 100.7, 101.1; 110.9 | inside; no OOM |
| `loadtest` process CPU (% of 2 vCPU) | 6% at 25, 21% at 100 | 5.0% at 25, 8.9% at 50, 17.9-18.4% at 100 | slightly below, not tested as a range |
| Shared-VM idle median | above 5% up to 200 | 13.0-42.0% | inside |
| Shared-VM busy (no load, then plus the loadtest) | about 50-65% with no load | 70% and 58% in the controls; 75-87% loaded | the first control is above the stated range |
| Number of runs (3.7) | 23 base runs plus 0-12 bracket runs | 8 runs, 15 base slots NOT RUN | **[WRONG]** |
| CI runner paused by the hold (3.10 "the CI runner pause should cover every reading") | runner paused for the whole hold | no `.paused` marker, one CI job ran 11:39:22Z-12:37:12Z (4.4) | **[WRONG]** |
| Predicted reversal brackets (3.3) | `cpu050` 75/100 (8.33), 100/125 (16.67); `cpu200` 150/200, 200/250 | not bracketed (6) | not tested; `cpu050` first fail at most 100 at both thresholds is consistent with the 8.33 ms prediction and below the 16.67 ms prediction |

**Why the run count was wrong.** Run start to next run start was 3 min 11 s to 5 min 8 s,
median 3 min 30 s (`session-state.json`, start times of the runs after the pause), while the stop
rule's cell time counts only the run itself (median 116.5 s, floor 170 s). The slot also lost
about 5 min to the arm gate, 6 min to the reversal setup (11:49:14Z-11:55:24Z, of which 3 min 29 s
image transfer) and about 11 min to the false pause (4.5 item 4). From the first run (11:55:24Z)
to the 12:35Z bound there were 39.6 min, room for about 11 runs at 3.5 min with no pause; the 23
base runs of 3.7 needed about 80 min. **The design of 3.7 could not complete inside the slot in
the reversal arm, even without the pause.**

## 8. Attribution

- **`cpu050` at 100 against the anchor (+3.79 ms, 8.60 against a two-run median of 4.81 ms):
  paid by the container's CPU quota.** In its window the container was throttled in 92 of 581
  periods (15.8%, 8.15 s in total), its 2 s CPU maximum reached 49.9% of 1 vCPU (the 0.5 quota),
  and 15 ticks took more than 50 ms while no anchor tick exceeded 25 ms. A throttled container
  is descheduled for the rest of its 100 ms CFS period, and the histogram records that wall time
  (2.3): the tail and the overruns are the quota's, not the code's. It appears in the tick
  histogram tail, the overrun counter and `cpu.stat`. **Not the host**: server host busy 19.0%,
  equal to both anchor runs. **Not the generator**: `loadtest` CPU 17.9% against 18.3-18.4% at the
  anchor, shared-VM idle 14% in all three. Bandwidth: 55.0 KiB/s per client against 57.1-57.3 at
  the anchor (-4%) and receive ratio 0.9878 against 1.0072-1.0082; the throttled server delivered
  fewer snapshots on time (server egress timing, seen in the client's receive columns).
- **`cpu200` at 100 against the anchor (+2.33 ms, 7.14 against 4.81 ms): not attributed.** One
  run. More CPU and twice the memory limit gave a higher p99, the direction the G1 A/B no-limit
  arm read on the same host type (+27%, `g1ab-20261216-b-nocap-p100-r1..r3`). Container CPU was
  19.6% of 2 vCPU (39% of 1 vCPU, against 32.3-32.7% of 1 vCPU at the anchor), throttling 0,
  server host busy 22.5% against 19.0%. The candidates 2.2 and 2.3 name (two server-GC heaps
  instead of one, the 512 MiB limit, tick-thread scheduling without a quota) are not separated
  by any arm of this record.
- **The shared VM's arm-gate busy (47.0-70.0% medians): not attributed between its parts.** Our
  only container was an idle `cpu100` `g1cs-gs`. The CI job of 4.4 ran through every check, and
  the co-tenant stacks ran as listed in `preflight-shared.txt`. No sampler separated the job from
  the co-tenants. The readings fit the first record's 48.5-65.5% (`g1cs-20261223-c0-idle-r1`,
  `-r2`, first record 5.2), a session that did not record the runner state.
- **The slot**: section 7 gives where the time went.

## 9. Gate readings

| Gate | `cpu050` | `cpu200` | `cpu100` anchor (reversal) |
|---|---|---|---|
| G1 base-tick p99 `< 8.33 ms` (ASSUMPTION) | INCONCLUSIVE: one run per level; 25 PASS 0.95 ms, 50 PASS 2.25 ms, 100 **FAIL** 8.60 ms | INCONCLUSIVE: one run, 100 PASS 7.14 ms | two runs, PASS 4.93 and 4.69 ms |
| G1 base-tick p99 `< 16.67 ms` | INCONCLUSIVE: one run per level; 25 and 50 PASS, 100 **FAIL** (sustained overruns, p99 8.60 ms below the threshold) | INCONCLUSIVE: one run, 100 PASS | two runs, PASS |
| G1 zero sustained overruns | 0 at 25 and 50; **19 in 8 s, sustained**, at 100 | 0 at 100 | 0, 0 |
| G2 downstream (reported only; `< 50 KB/s` is 48.8 KiB/s) | 27.8 / 37.6 / 55.0 KiB/s at 25 / 50 / 100 | 57.8 KiB/s at 100 | 57.1, 57.3 KiB/s |

Run ids: `g1csr-20261223-rv-cpu050-p025-r1`, `-p050-r1`, `-p100-r1`;
`g1csr-20261223-rv-cpu200-p100-r1`; `g1csr-20261223-rv-cpu100-p100-r1`, `-r2`; controls
`g1csr-20261223-rv-c0-idle-r1`, `-r2`; arm gate `g1csr-20261223-gate-1..5`. No gate value or
status changes from this session; G1's "other container CPU shapes" item stays open.

## 10. What still cannot be concluded

Everything 3.11 lists for the reversal arm, and in addition:

- **No bracket for either shape**, at either threshold. For 0.5 vCPU the only bound is "first
  failing level at most 100" from one run; for 2 vCPU nothing above 100 was run.
  `TIER-SIZING.md`'s other-quota cells stay UNKNOWN.
- **No tie to the G1 A/B**: the anchor tie is not evaluated (5.3). The shapes are compared with
  this session's own anchor only, and with one run per shape level.
- **No tie to I1 and no comparison with the first record's shared-host expectations**, by design
  of the reversal arm (3.11).
- **No players-per-server figure (ADR-7)**, as before. The `loadtest` stdout line "CEILING: at
  least 100" is the tool's one-run heuristic and is not a result of this record.
- **Not whether the shared VM passes the gate without CI work.** The CI job ran through every
  gate check (4.4, 4.5 item 2).
- **Not whether the shared VM's co-tenants changed during a run** (4.5 item 8); the generator
  validity rule held in every run.
- **Not the cause of the `cpu200` p99 increase** (8).
- **Not whether the runner gate pauses the runner when a hold is set**: in this session it did
  not, and why (a job taken 1 s after the hold, or the gate not acting at all) is not measured.

What would close the shapes: the same reversal design with fewer cells per slot or a longer
slot (section 7: about 3.5 min per run), three runs per level, or a slot in which the runner
is proven paused for a primary-arm attempt. Choosing among these is a plan decision and a new
pre-registration, not an amendment of sections 1-3.

## 11. Clean-up evidence

Files under [`cleanup/`](../../loadtest/results/2026-12-23-g1-cpu-shapes-retry/4e32e45/cleanup/).

- **Deploy hold**: absent after the clear at 12:34:32Z (`hold.txt`: `deploy-hold-absent`). Only
  this task's hold was touched.
- **Shared VM**: `g1cs-gs` absent, env files shredded, session directory absent, UDP 9600 free
  (`hosts.txt`); at `verify-cleanup` 12:39:51Z also no `loadtest` process and no `g1-retry` hold
  owner (`verify-note.txt`). The stack's `rpg-gameserver` and every other container were not
  touched, and the CI job of 4.4 was not stopped. The shared VM was not started, stopped or
  restarted (`verify.txt` `final_instances.shared: running`).
- **Separate host**: `g1cs-gs` absent, env files shredded, session directory absent, UDP 9600 free,
  image tag `g1csr/gameserver:pinned` absent (`hosts.txt`). Stop requested (`separate-stop.json`:
  `running` -> `stopping`), read back `stopped` at 12:37:30Z (`verify.txt`
  `window.separate_stopped_utc`) and again at 12:42:15Z (`separate-lifetime.txt`). Not
  terminated; volume and key pair kept (4.5 item 3).
- **Rules**: the temporary UDP rule (1 created, 0 remaining, 12:46:45Z), the separate-host SSH
  rule (1 created, 0 remaining, 12:47:16Z) and the shared-VM SSH rules (0 remaining, 12:47:02Z)
  are revoked and verified (`rules.json`; 4.5 item 5).
- **Verify**: `verify-cleanup` at 12:39:51Z returned one error, `ssh-shared rule remains`, which is
  the rule re-created for that check (4.5 item 5); `session-state.json` therefore reads
  `cleanup_verified: false`. The later `revoke-rule` read-backs (12:40:36Z, and 12:46:45Z-12:47:16Z)
  show zero session rules.
- **Account, read-only, at 12:42:15Z**: 2 non-terminated instances (1 running, the shared VM) and
  0 unattached volumes in the session's region (`separate-lifetime.txt`). No paid resource was
  added and nothing was upgraded; no amount is recorded.
- **Confidentiality**: `driver.py audit` over the evidence directory, this record and the helper
  sources printed zero hits for the evidence commit `ae1653d2` (497 files, as reported by the
  session) and again after this write-up (the task lead's report holds the count).
- No image was built or pulled from a registry, and nothing was pruned, deployed or restarted on
  either host.

## Gate and sizing rows

The rows below are for the follow-up task `g1-retry-gates` to write. This record does not edit
`READINESS-GATES.md` or `TIER-SIZING.md`. Every figure is from `summary.json` of
`backend/loadtest/results/2026-12-23-g1-cpu-shapes-retry/4e32e45/`.

### `READINESS-GATES.md`, G1

**(a) New evidence row**, inserted after the row "CPU-shapes attempt (2026-12-23)":

```markdown
| CPU-shapes retry (2026-12-23) | Task `g1-retry`, pre-registered in `docs/measurements/2026-12-23-g1-cpu-shapes-retry.md` (commit `4e32e457`), raw evidence `backend/loadtest/results/2026-12-23-g1-cpu-shapes-retry/4e32e45/`. Same harness and mix as the first attempt (sealed, Protobuf, `cluster`, 300 enemies, `-join direct`), image `sha256:b8769114…a92ab` (revision `2a109c4f`, game server source equal to `fe029dd4`), shapes 0.5 vCPU / 256 MiB and 2 vCPU / 512 MiB, 1-vCPU anchor at 100. The pre-registered arm gate on the shared VM failed 5 of 5 checks (`g1csr-20261223-gate-1..5`, `us + sy` medians 47.0-70.0% of 2 vCPU with one idle server container, a CI job running through all five), so the **reversal arm** ran: server on the separate `c7i-flex.large` with nothing else on it, generator on the shared VM, inside the AWS free plan. **8 runs, all valid; 15 base slots NOT RUN by the time stop rule; outcome INCONCLUSIVE for both shapes at both thresholds** (one run per level, three needed). Single runs, not brackets: 0.5 vCPU 25 players 0.95 ms PASS / PASS (`g1csr-20261223-rv-cpu050-p025-r1`), 50 2.25 ms PASS / PASS (`-p050-r1`), 100 8.60 ms **FAIL / FAIL** (`-p100-r1`: 19 sustained overruns in 8 s, so the 16.67 ms fail is on overruns, the p99 being below it; CFS-throttled in 15.8% of periods, quota-bound), so its first failing level is at most 100 at both thresholds and no last pass is established; 2 vCPU 100 players 7.14 ms PASS / PASS (`g1csr-20261223-rv-cpu200-p100-r1`, 150 and 200 not run). Anchor 4.93 and 4.69 ms PASS / PASS (`g1csr-20261223-rv-cpu100-p100-r1`, `-r2`), tie to the G1 A/B not evaluated (two of three runs). Controls `g1csr-20261223-rv-c0-idle-r1`, `-r2`: every tick in the first bucket, server host 2.0% busy, drift check passes. The deploy hold did not pause the CI runner (record §4.4). Window: hold 11:39:21Z-12:34:32Z, runs 11:55:24Z-12:32:43Z, separate host stopped and verified 12:37:30Z, temporary rules zero at 12:47:16Z (record §4.2, §11). No gate value changes. |
```

**(b) Status row**: in the clause "more than one container shape or CPU quota (other CPU shapes
are still needed: the attempt of 2026-12-23 at 0.5 and 2 vCPU ended INCONCLUSIVE, host busy,
with no cell run, `g1cs-20261223-c0-idle-r1`, `-r2` NOT RUN; …", after "NOT RUN" insert:

> ; the retry of 2026-12-23 on a dedicated server host ended INCONCLUSIVE with one run per level (8 valid runs, 15 slots NOT RUN by the time stop rule; 0.5 vCPU fails both thresholds at 100 in its one run, `g1csr-20261223-rv-cpu050-p100-r1`; 2 vCPU passes at 100 in its one run, `g1csr-20261223-rv-cpu200-p100-r1`), `docs/measurements/2026-12-23-g1-cpu-shapes-retry.md`

**(c) "Still needed" table, G1 row**: replace "(**attempted 2026-12-23, INCONCLUSIVE:** host busy
at the pre-run gate, no cell run, `g1cs-20261223-c0-idle-r1`, `-r2` NOT RUN,
`docs/measurements/2026-12-23-g1-cpu-shapes.md`)" with:

> (**attempted twice on 2026-12-23, both INCONCLUSIVE:** first host busy at the pre-run gate, no cell run, `g1cs-20261223-c0-idle-r1`, `-r2` NOT RUN, `docs/measurements/2026-12-23-g1-cpu-shapes.md`; then on a dedicated server host, one run per level, 15 slots NOT RUN by the time stop rule, `g1csr-20261223-rv-*`, `docs/measurements/2026-12-23-g1-cpu-shapes-retry.md`)

### `TIER-SIZING.md`

**(a) Status line**: after "the other-CPU-quota attempt of 2026-12-23 ended INCONCLUSIVE, host
busy, no cell run, so those cells stay UNKNOWN" insert "; its retry on a dedicated server host
the same day ended INCONCLUSIVE with one run per level, so they stay UNKNOWN".

**(b) Sources table**, new row after "G1 CPU shapes":

```markdown
| G1 CPU shapes retry | `backend/docs/measurements/2026-12-23-g1-cpu-shapes-retry.md` (raw: `backend/loadtest/results/2026-12-23-g1-cpu-shapes-retry/4e32e45/`): 0.5 and 2 vCPU container shapes, server on the dedicated `c7i-flex.large` (reversal arm), generator on the shared test VM, 2026-12-23. **INCONCLUSIVE: one run per level, 15 base slots NOT RUN by the time stop rule** (sections 5-6) |
```

**(c) Section 2.1 table**, new row after "**G1** on a dedicated server host (G1 A/B)":

```markdown
| **G1** at 0.5 and 2 vCPU on a dedicated server host (G1 CPU shapes retry) | `< 8.33 ms` and `< 16.67 ms`, zero sustained overruns | **UNKNOWN**: no level has three runs. Single runs: 0.5 vCPU / 256 MiB 25 players 0.95 ms and 50 players 2.25 ms, PASS / PASS (`g1csr-20261223-rv-cpu050-p025-r1`, `-p050-r1`); 2 vCPU / 512 MiB 100 players 7.14 ms, PASS / PASS (`g1csr-20261223-rv-cpu200-p100-r1`) | **UNKNOWN as a bracket.** 0.5 vCPU at 100 players fails both in its one run: 8.60 ms, 19 sustained overruns in 8 s, CFS-throttled in 15.8% of periods, quota-bound (`g1csr-20261223-rv-cpu050-p100-r1`); so the 0.5 vCPU first fail is at most 100 | Retry record §5.2, §6. Anchor 1 vCPU at 100: 4.93, 4.69 ms (`g1csr-20261223-rv-cpu100-p100-r1`, `-r2`), tie to the G1 A/B not evaluated | cluster, 300 enemies, in-memory store, server host `c7i-flex.large` with nothing else running, generator on the shared test VM. Not a bracket and not a ceiling (ADR-7) |
```

**(d) Section 3.1, row "Idle host busy (control)"**: append "; in the retry the arm gate read
medians of 47.0-70.0% over 5 checks with one idle server container and a CI job running
(`g1csr-20261223-gate-1..5`, not a control)", and add "G1 CPU shapes retry record §4.4" to its
source cell.

**(e) Section 3.2, row "A dedicated host with no co-tenant stack (`c7i-flex.large` …)"**: append
to the evidence cell "; G1 CPU shapes retry, 2026-12-23: idle controls 2.0% busy
(`g1csr-20261223-rv-c0-idle-r1`, `-r2`), 1-vCPU anchor at 100 players 4.93 and 4.69 ms
(`g1csr-20261223-rv-cpu100-p100-r1`, `-r2`), one run each at 0.5 and 2 vCPU (`g1csr-20261223-rv-cpu050-p{025,050,100}-r1`, `g1csr-20261223-rv-cpu200-p100-r1`)".

**(f) Section 5.4, bullet "One container shape"**: append:

> **Retry 2026-12-23 (G1 CPU shapes retry record, sections 5-6): INCONCLUSIVE, one run per level.** The arm gate failed on the shared VM (5 of 5 checks, `g1csr-20261223-gate-1..5`), so the server ran on the dedicated `c7i-flex.large` with the generator on the shared VM. 8 runs, all valid; 15 base slots NOT RUN by the time stop rule. 0.5 vCPU / 256 MiB: 25 and 50 players pass in one run each, 100 players fails both thresholds in one run (`g1csr-20261223-rv-cpu050-p100-r1`, quota-bound). 2 vCPU / 512 MiB: 100 players passes in one run (`g1csr-20261223-rv-cpu200-p100-r1`). 0.5 and 2 vCPU stay **UNKNOWN** as brackets; the closing run is the same design with three runs per level in a slot long enough for it (record section 10).

**(g) Section 6, run id index**, new row:

```markdown
| G1 CPU shapes retry (pre-registration `4e32e457`; `2026-12-23-g1-cpu-shapes-retry.md`, sections 5-6; raw `backend/loadtest/results/2026-12-23-g1-cpu-shapes-retry/4e32e45/`) | `g1csr-20261223-rv-c0-idle-r1`, `g1csr-20261223-rv-cpu100-p100-r1`, `g1csr-20261223-rv-cpu050-p025-r1`, `-p050-r1`, `-p100-r1`, `g1csr-20261223-rv-cpu200-p100-r1`, `g1csr-20261223-rv-cpu100-p100-r2` (closing anchor), `g1csr-20261223-rv-c0-idle-r2` (8 timed runs, all valid); arm-gate checks `g1csr-20261223-gate-1..5` (not runs). No primary-arm id (`g1csr-20261223-cpu*`, `g1csr-20261223-c0-*`) was issued a window |
```
