# g1-r3 helpers (2026-12-25)

Session helpers of `backend/docs/measurements/2026-12-25-g1-cpu-shapes-r3.md`, the third attempt at G1
container CPU shapes (0.5 vCPU / 256 MiB and 2 vCPU / 512 MiB beside a 1 vCPU / 256 MiB anchor). They are
copies of `backend/docs/measurements/2026-12-23-g1-cpu-shapes-retry/` (never edited), reduced to the
**reversal arm only** and adapted. The record is the authority; these files implement it.

| File | Runs on | Role |
|------|---------|------|
| `driver.py` | workstation | Slot arguments, per-cell hold and runner state, free-plan check, reversal setup, interleaved order, bracket and stop rules, per-cell host gate, fetch with redaction, cleanup, audit |
| `server-arm.sh` | the separate host (c7i-flex.large, server) | `docker run` of `g1cs-gs` from the pinned image id per shape, random env files (mode 0600), samplers, host gate, co-tenant snapshot, cleanup of our own container and session dir only |
| `gen-arm.sh` | the shared test VM (m7i-flex.large, generator) | `loadtest` with the I1 flags against `<server private address>:9600`, vmstat, `/proc/stat`, the loadtest process's own CPU at 1 Hz, **co-tenant snapshot of the generator host before and after each run** |
| `analyze.py` | workstation | Per-run validity and figures, generator rule, per-level verdicts at 8.33 and 16.67 ms, brackets, anchor tie, drift check, `summary.json` |

## Roles

`shared` is the shared test VM (generator), `separate` the separate host (server). There is no arm gate and
no primary arm. Only the separate host is ever started or stopped (`start_separate`, `stop_separate`, both
reading only `G1CS3_SEPARATE_INSTANCE`); no code path starts, stops or restarts the shared VM, and the driver
refuses to run when the two instance ids are equal. Evidence is named by host: `<results>/shared/...` and
`<results>/separate/...`. Run ids: `g1cs3-20261225-<shape>-p<NNN>-r<k>`, `g1cs3-20261225-c0-idle-r<k>`.

## Environment

Nothing identifying is in these files. Set before any command:

```sh
export G1CS3_SHARED_INSTANCE=<shared test VM instance id>
export G1CS3_SEPARATE_INSTANCE=<separate host instance id>
export SSH_KEY=<path of the SSH private key>
export AWS_REGION=<region>            # or the AWS CLI default
export RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie
PY='C:\Users\duycu\AppData\Local\Python\pythoncore-3.14-64\python.exe'
```

**The VM slot is an argument, never a constant.** Pass `--slot-start 2026-12-25T<hh:mm:ss>Z --slot-end
2026-12-25T<hh:mm:ss>Z` once, on any command (for example `$PY driver.py slot --slot-start ... --slot-end ...`).
The driver writes them to `<results>/slot.json` (with a history of every change) and reads them from there
afterwards; passing different values later is recorded as a new history entry. Alternatives:
`G1CS3_SLOT_START` and `G1CS3_SLOT_END`. From them: **last cell must end by slot end - 25 min**, **cleanup
starts by slot end - 20 min**. Any command that reaches a host or starts or changes a cloud resource refuses
before the slot start. `$PY driver.py slot` prints the derived bounds.

The results directory is `backend/loadtest/results/2026-12-25-g1-cpu-shapes-r3/<sha>/`, where `<sha>` is the
short sha of the commit that added the record (found with `git log --diff-filter=A`); override with
`G1CS3_RESULTS`. Receipts that hold real ids (security group, rule ids) and the list of private values to
redact live outside the repository in `G1CS3_PRIVATE_DIR` (default `$TEMP/g1cs3-private-20261225`).

No local `go build` and no local Docker: the driver reuses the first session's binary and moves the image host
to host through SSH pipes.

## Command order

1. Commit the pre-registered record **before** any VM data.
2. `$PY driver.py build` - **no build**: reuse check of the first session's binary (`$TEMP/g1cs-20261223-loadtest`,
   sha256 `a901d5dc...`, built at `fb5e8011` from a clean tree). Refuses unless the sha256 matches and `git diff
   --quiet fb5e8011 HEAD -- backend/loadtest backend/shared ':(exclude)backend/loadtest/results'` is empty.
3. From the slot start: `$PY driver.py authorize-ssh shared` and `authorize-ssh separate` (a temporary /32 SSH rule
   only when no existing rule covers the operator; every creation keeps its own receipt).
4. `$PY driver.py inspect` - read-only: shared running, separate **stopped**, no deploy hold, no `cd.yml` /
   `Nightly remote smoke` run in progress, the stack's image id and revision (**read, not hard-coded**; refused
   unless the revision is an ancestor-or-equal of `origin/develop`), UDP 9600 / TCP 9601 / TCP 19601 free, no
   `g1cs-gs`, no session dir; records `docker ps -a`, load and the runner units.
5. Ask the run lead that no other lane runs VM work (`hold-status`, `docker ps`, load1).
6. `$PY driver.py prepare` - refuses before the slot start; free-plan check (`free-plan.json`: plan type, plan
   status and the two `FreeTierEligible` booleans only; refused as `UNKNOWN (free plan)` before anything starts);
   waits while another lane holds the VM (never removes it); pins the stack image id and revision into the
   session state; records the runner baseline (`runners.txt`); then the reversal setup: separate host started from
   `stopped`, docker and >= 2 GiB free checked (else UNKNOWN, no installs), `docker save <id>` on the shared VM
   piped through the workstation into `docker load` on the separate host, tagged `g1cs3/gameserver:pinned`, id
   verified; server session and env files on the separate host; one UDP 9600 ingress rule on the separate host's
   group from the shared VM's private /32; generator session (binary, `gen-arm.sh`, `gen.env` piped host to host) on
   the shared VM, with a check that `docker ps` lists co-tenants there. **No deploy hold is set here.**
7. Repeat `$PY driver.py next` then `$PY driver.py run <cell>` in the **foreground** until `next` says the series
   is over. `run` refuses any cell but the next one. Per run: CI wait (stop rule c), another lane's hold wait,
   **per-cell hold** (below), fresh `g1cs-gs` on the separate host, ready check, per-cell host gate (3 checks over
   3 min; fail = NOT RUN host busy, series continues), samplers on both hosts, `gen-arm.sh`, stop, hold cleared,
   fetch, `analyze.load_run`.
8. `$PY driver.py cleanup` - by slot end - 20 min: fetch; on each running host kill our loadtest, remove `g1cs-gs`
   (separate), shred env files, remove the session dir; on separate remove `g1cs3/gameserver:pinned` and prove it
   absent; clear any hold of this task; wait up to 2 min for the runner units that were active at `prepare` to be
   active again (`cleanup/runners-restored.txt`); revoke the **UDP rule only**. **The SSH rules stay.**
9. `$PY driver.py finish-cloud` - stop the separate host and verify `stopped`; revoke the UDP rule again.
10. `$PY driver.py verify-cleanup` - reads everything back **with the SSH rules still in place** (separate stopped,
    shared running, hold absent, container, session dir and loadtest absent on shared, runner units active again,
    UDP rule gone), **then** revokes the SSH rules and reads them back as zero. A failed read-back still revokes the
    SSH rules and exits non-zero; fix the cause and re-run it only if SSH is re-authorized (record that). Prints the
    UTC window.
11. `$PY driver.py analyze` then `$PY driver.py audit` - the audit must print zero hits before a commit.

`revoke-rule [udp|ssh|all]`, `fetch`, `hold-status`, `wait-for-hold`, `slot` and `resume --note` can be run
alone. `resume` is only for a stop-rule (b) pause (co-tenant change).

## Runner rule (parent rule: no whole-window pause)

The CI runner is **not** paused for the window. A deploy hold of at most **15 min** is set around **one cell**
only when no `Runner.Worker` runs and no other hold exists; the `ci-runner-gate` timer then stops the idle runner
units (the driver waits up to 60 s and records it), and the hold is cleared in a `finally` right after the cell. If a
Worker runs, or another hold exists, the cell runs with the runner as it is and the record says so. Per cell the
driver saves `shared/runners/<run id>-before.txt`, `-paused.txt` (only when the hold was set) and `-after.txt`, and
keeps the Worker counts and the hold set / cleared times in `session-state.json` (`runs[].runner`). A running job
is never cancelled and a runner unit is never stopped by the driver itself.

## Mechanical rules in the driver

- **Order** (design 4, interleaved): `c0-idle-r1`, anchor r1, cpu050 25-50-100, cpu200 100-150-200, anchor r2,
  cpu050 100-50-25, cpu200 200-150-100, cpu050 25-50-100, cpu200 100-150-200, bracket extras (cpu050 then cpu200,
  three consecutive runs each), anchor r3, `c0-idle-r2`. 23 runs base.
- **Run numbering by slot** (fixes the retry's closing anchor `r2`): the first attempt of a slot takes its ordinal
  among the planned slots of the same cell (anchor-3 is always `r3`, `c0-r2` always `r2`, a level's three slots
  `r1..r3`); a repeat takes the next free number above every planned ordinal and every number already issued
  (`r4`; a repeated control `r3`).
- **Bracket rule** `extras()`: unchanged from the first record.
- **Stop rule (a)**: a non-reserved cell starts only if it, anchor r3 and `c0-idle-r2` all end by the last-cell
  bound; anchor r3 only if `c0-idle-r2` still fits after it. Cell time = max(240 s, median run duration, median
  observed start-to-start cadence, gaps over 15 min treated as pauses). Jumped-over slots are NOT RUN in
  `session-state.json` (`skipped`). No extension.
- **Repeats**: an INVALID run is repeated once with the next number; NOT RUN (host busy) does not use the repeat
  and settles the slot. **(h)** an INVALID run caused only by the generator rule (loadtest CPU over 70%, steal over
  10%, idle under 5%) is `generator_bound`: not repeated, and that shape's higher levels are not run.
- **(b)** co-tenant restart or health change on either host: run INVALID, series paused. On the generator host an
  event is a container present before and after whose state, health, restart count or start time moved, or one
  unhealthy after; containers that appeared or vanished are churn, recorded only. **(c)** CI in progress: wait.
  **(d)** OOM kill: higher levels of the shape dropped.
- **Generator validity** (`analyze.py`): loadtest process CPU median <= 70% of the generator's vCPUs, shared-VM
  steal median <= 10%, shared-VM idle median >= 5%; shared-VM host busy recorded, not a rule. **Anchor tie**: to
  `g1ab-20261216-b-p100-r1..r3` widened 25% (3.4-5.8 ms), evaluated only with three valid anchor runs.
- **Level verdict** (`analyze.py`): one failing valid run already makes the level `fail` or `mixed`; `incomplete`
  is only a level with no failing run and fewer than three valid runs.

## Amendment A1 (record 3.13, opt-in, post hoc)

`driver.py a1-enable` switches scheduling so a co-tenant-starved run (INVALID only on the shared-VM idle rule while
the loadtest process median CPU is at most 10% of the generator host) gets one repeat and does not stop higher
levels. `analyze.py` always reports both readings: **as registered** (primary) and `a1`.

## Confidentiality

`redact()` runs on every evidence file before it is written locally: every known private value (instance ids,
addresses, DNS names, group/subnet/VPC/AMI ids, key name and path, host names), their hex forms, any IPv4 except
127.0.0.1 and 0.0.0.0, `i-`, `sg-`, `subnet-`, `vpc-`, `ami-` ids, `ip-10-...`/`ip-172-...` names, EC2 DNS names and
`*_SECRET=` values. `audit` greps the results directory, the record and these helper sources for the same patterns,
the known values, price-like text and money or credit amounts.
