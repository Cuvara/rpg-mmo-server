# g1-retry helpers (2026-12-23)

Session helpers of `backend/docs/measurements/2026-12-23-g1-cpu-shapes-retry.md`, the second attempt at
G1 container CPU shapes (0.5 vCPU / 256 MiB and 2 vCPU / 512 MiB beside a 1 vCPU / 256 MiB anchor).
They are copies of `backend/docs/measurements/2026-12-23-g1-cpu-shapes/` (never edited) adapted to the
retry design. The record is the authority; these files implement it.

| File | Runs on | Role |
|------|---------|------|
| `driver.py` | workstation | Hold for the whole session, runner state, free-plan check, arm gate, both arms' lifecycles, interleaved order, bracket and stop rules, per-cell gate, fetch with redaction, cleanup, audit |
| `server-arm.sh` | server host of the arm (shared VM in the arm gate and the primary arm, separate host in the reversal) | `docker run` of `g1cs-gs` from the pinned image id per shape, random env files (mode 0600), samplers, host gate, co-tenant snapshot, `demote` (reversal, shared VM), cleanup of our own container and session dir only |
| `gen-arm.sh` | generator host of the arm (separate host in the primary arm, shared VM in the reversal) | `loadtest` with the I1 flags against `<server private address>:9600`, vmstat, `/proc/stat`, and the loadtest process's own CPU from `/proc/<pid>/stat` at 1 Hz |
| `analyze.py` | workstation | Per-run validity and figures, reversal generator rule, per-level verdicts at 8.33 and 16.67 ms, brackets, anchor tie per arm, drift check, arm-gate summary, `summary.json` |

## Hosts and arms

Hosts are named, never roles: `shared` is the shared test VM (m7i-flex.large), `separate` the
separate host (c7i-flex.large). Each arm maps them:

| Arm | Server | Generator | Run ids | Generator metrics relay |
|-----|--------|-----------|---------|-------------------------|
| primary | shared | separate | `g1csr-20261223-<shape>-p<NNN>-r<k>`, `g1csr-20261223-c0-idle-r<k>` | `-R` onto separate loopback 9101 |
| reversal | separate | shared | `g1csr-20261223-rv-...` | `-R` onto shared loopback 19601 |

Only the separate host is ever started or stopped (`start_separate`, `stop_separate`, both reading only
`G1CSR_SEPARATE_INSTANCE`). No code path starts, stops or restarts the shared VM, and the driver
refuses to run when the two instance ids are equal.

Evidence is named by host: `<results>/shared/...` and `<results>/separate/...`.

## Environment

Nothing identifying is in these files. Set before any command:

```sh
export G1CSR_SHARED_INSTANCE=<shared test VM instance id>
export G1CSR_SEPARATE_INSTANCE=<separate host instance id>
export SSH_KEY=<path of the SSH private key>
export AWS_REGION=<region>            # or the AWS CLI default
export RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie
PY='C:\Users\duycu\AppData\Local\Python\pythoncore-3.14-64\python.exe'
```

The results directory is `backend/loadtest/results/2026-12-23-g1-cpu-shapes-retry/<sha>/`, where
`<sha>` is the short sha of the commit that added the record (found with `git log --diff-filter=A`);
override with `G1CSR_RESULTS`. Receipts that hold real ids (security group, rule ids) and the list of
private values to redact live outside the repository in `G1CSR_PRIVATE_DIR` (default
`$TEMP/g1csr-private-20261223`).

No local `go build` and no local Docker: the driver reuses the first session's binary and moves the
image host to host through SSH pipes.

## Command order

1. Commit the pre-registered record **before** any VM data.
2. `$PY driver.py build` - **no build**: reuse check of the first session's binary
   (`$TEMP/g1cs-20261223-loadtest`, sha256 `a901d5dc...`, built at `fb5e8011` from a clean tree).
   Refuses unless the sha256 matches and `git diff --quiet fb5e8011 HEAD -- backend/loadtest
   backend/shared ':(exclude)backend/loadtest/results'` is empty. Writes `build-metadata.txt` (hash,
   source commit, identity check, `go version -m`). Later steps refuse any other hash.
3. From 11:30:00Z: `$PY driver.py authorize-ssh shared` and `$PY driver.py authorize-ssh separate` -
   a temporary /32 SSH rule on that host's own group (description `temp g1-retry 2026-12-23`) only
   when no existing rule covers the operator; recorded in session state; refused before 11:30:00Z.
4. `$PY driver.py inspect` - read-only: shared running, separate **stopped**, no deploy hold, no
   `cd.yml` / `Nightly remote smoke` run in progress, pinned image with its revision, UDP 9600 / TCP
   9601 free, TCP 19601 noted, no `g1cs-gs`, no session dir; records `docker ps -a` and load.
5. Confirm with the run lead that no other lane runs VM work (`hold-status`, `docker ps`, load1).
6. `$PY driver.py prepare` - refuses before 11:30:00Z; records `docker ps -a` and load; runs the
   free-plan check (`free-plan.json`: only `accountPlanType`, `accountPlanStatus` and the two
   `FreeTierEligible` booleans); waits while another lane holds the VM (never removes it); checks the
   pinned image; takes the hold (`owner=task=g1-retry`, `expires=2026-12-23T13:00:00Z`) and prints
   **DEPLOY HOLD SET <utc>**; waits up to 60 s for `ci-runner-gate` and writes `runners.txt` (per
   unit is-active, `.paused` marker, `Runner.Worker` count); sets up the shared VM session dir and
   env files.
7. `$PY driver.py arm-gate` - idle `cpu100` `g1cs-gs` on the shared VM; up to 5 host-gate checks 60 s
   apart (`gate-<n>`, runner state at each); prints **ARM DECISION <arm> <utc>**. Any pass: primary
   (separate started from stopped, UDP rule on the shared VM's group from the separate private /32,
   generator files). Five fails and free plan passed: reversal (separate started; docker and >= 2 GiB
   free checked, else UNKNOWN with no installs; `docker save <id>` on shared piped through the
   workstation into `docker load` on separate, tagged `g1csr/gameserver:pinned`, id verified; shared
   demoted to generator; server session on separate; UDP rule on the separate host's group from the
   shared private /32). Five fails and free plan failed: reversal UNKNOWN (free plan), go to step 9.
8. Repeat `$PY driver.py next` then `$PY driver.py run <cell>` in the **foreground** until `next` says
   the series is over. `run` refuses any cell but the next one. Per run: CI wait (stop rule c), fresh
   `g1cs-gs` on the arm's server host, ready check, per-cell host gate on the server host (3 checks over
   3 min; fail = NOT RUN host busy and the series continues, no pause), samplers, `gen-arm.sh`, stop,
   fetch, `analyze.load_run`.
9. `$PY driver.py cleanup` - by 12:40Z: fetch; on each running host kill our loadtest, remove
   `g1cs-gs`, shred env files, remove the session dir; on separate remove `g1csr/gameserver:pinned`
   and prove it absent; clear our hold (prints **DEPLOY HOLD CLEARED <utc>**); revoke the session
   rules.
10. `$PY driver.py finish-cloud` - stop the separate host and verify `stopped`; revoke rules again
    (idempotent).
11. `$PY driver.py verify-cleanup` - separate stopped, shared running, hold absent, container,
    session dir and loadtest absent on shared, separate cleanup and tag removal proven, zero session
    rules; prints the UTC window.
12. `$PY driver.py analyze` then `$PY driver.py audit` - the audit must print zero hits before a commit.

`revoke-rule`, `fetch`, `hold-status`, `wait-for-hold` and `resume --note` can be run alone. `resume`
is only for a stop-rule (b) pause (co-tenant change).

## Mechanical rules in the driver

- **Order** (design 4, interleaved): `c0-idle-r1`, anchor r1, cpu050 25-50-100, cpu200 100-150-200,
  anchor r2, cpu050 100-50-25, cpu200 200-150-100, cpu050 25-50-100, cpu200 100-150-200, bracket
  extras (cpu050 then cpu200, three consecutive runs each), anchor r3, `c0-idle-r2`. 23 runs base.
- **Bracket rule** `extras()`: unchanged from the first record.
- **Stop rule (a)**: a non-reserved cell starts only if it, anchor r3 and `c0-idle-r2` all end by
  12:35Z (cell time = max(170 s, median observed)); anchor r3 only if `c0-idle-r2` still fits after
  it. Jumped-over slots are NOT RUN in `session-state.json` (`skipped`). No extension.
- **Repeats**: an INVALID run is repeated once with the next `k`; NOT RUN (host busy) does not use the
  repeat and settles the slot.
- **(b)** co-tenant change: run INVALID, series paused. **(c)** CI in progress: wait. **(d)** OOM
  kill: higher levels of the shape dropped.
- **Reversal generator validity** (`analyze.py`): loadtest process CPU median <= 70% of the
  generator's vCPUs, shared-VM steal median <= 10%, shared-VM idle median >= 5%; shared-VM host busy
  recorded, not a rule. **Anchor tie**: primary to I1 (first record), reversal to
  `g1ab-20261216-b-p100-r1..r3` widened 25% (3.4-5.8 ms).

## Confidentiality

`redact()` runs on every evidence file before it is written locally: every known private value
(instance ids, addresses, DNS names, group/subnet/VPC/AMI ids, key name and path, host names), their
hex forms, any IPv4 except 127.0.0.1 and 0.0.0.0, `i-`, `sg-`, `subnet-`, `vpc-`, `ami-` ids,
`ip-10-…`/`ip-172-…` names, EC2 DNS names and `*_SECRET=` values. `audit` greps the results
directory, the record and these helper sources for the same patterns, the known values, price-like
text and money or credit amounts.

## Post-data tooling fixes (2026-12-23, ci-runner-gate-race)

These helper edits were made after the session data was recorded. They change no recorded data, no
record `.md` and no results file.

- `RUNNERS_SH` prints the full unit name (`unit=actions.runner.Cuvara.cuvara-vm-N.service`) instead of
  the short name; `runners_after_hold` still waits for `active=active` to disappear and now matches that
  output.
- `wait_no_worker` waits until no `Runner.Worker` runs on the shared VM (poll every 15 s, each reading
  saved as `shared/runners/worker-wait-<label>-<n>.txt`, `BLOCKED` after `WORKER_WAIT_MAX_SEC` = 1200 s).
  It runs before the arm gate and before each run whose server host is the shared VM, ahead of the first
  host-gate check.

Why: in the retry session a CI job ran from 1 s after the hold was set until after it was cleared, so the
host-gate checks were read with that job running; and the runner readings printed short names (`cuvara-vm-1`), which let the session note read them as queries of units that do not exist.
