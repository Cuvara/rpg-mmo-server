# g1-cpu-shapes helpers (2026-12-23)

Session helpers of `backend/docs/measurements/2026-12-23-g1-cpu-shapes.md`: two more container
CPU shapes (0.5 vCPU / 256 MiB and 2 vCPU / 512 MiB) beside a 1 vCPU / 256 MiB anchor, same image,
same harness and workload as I1. The record is the authority; these files implement it.

| File | Runs on | Role |
|------|---------|------|
| `driver.py` | workstation | Order, bracket rule, stop rules, host gate, hold, generator, rule and cleanup lifecycle; fetch with redaction; audit |
| `server-arm.sh` | shared test VM (m7i-flex.large) | `docker run` of `g1cs-gs` from the pinned image id per shape, random env files (mode 0600), samplers, co-tenant snapshot, cleanup of our own container and session dir only |
| `gen-arm.sh` | separate-host generator (c7i-flex.large) | `loadtest` with the I1 flags against `<server private address>:9600`, vmstat, `/proc/stat` |
| `analyze.py` | workstation | Per-run validity and figures, per-level verdicts at 8.33 and 16.67 ms, brackets, anchor tie, drift check, `summary.json` |

## Environment

Nothing identifying is in these files. Set before any command:

```sh
export G1CS_SERVER_INSTANCE=<shared test VM instance id>
export G1CS_GENERATOR_INSTANCE=<generator instance id>
export SSH_KEY=<path of the SSH private key>
export AWS_REGION=<region>            # or the AWS CLI default
export RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie
PY='C:\Users\duycu\AppData\Local\Python\pythoncore-3.14-64\python.exe'
```

The results directory is `backend/loadtest/results/2026-12-23-g1-cpu-shapes-<sha>/`, where `<sha>` is
the commit that added the record (found with `git log --diff-filter=A`); override with `G1CS_RESULTS`.
Receipts that hold real ids (security group, rule ids) and the list of private values to redact live
outside the repository in `G1CS_PRIVATE_DIR` (default `$TEMP/g1cs-private-20261223`).

## Command order

1. Commit the pre-registered record **before** any VM data.
2. `$PY driver.py build` - loadtest binary from a clean tree (`CGO_ENABLED=0 GOOS=linux GOARCH=amd64
   go build -trimpath`), sha256 and `go version -m` into `build-metadata.txt`. Later steps refuse any
   other hash.
3. `$PY driver.py inspect` - read-only: server running, generator **stopped**, no deploy hold (active
   or legacy path), no `cd.yml` / `Nightly remote smoke` run in progress, pinned image present with
   its revision, UDP 9600 / TCP 9601 free, no `g1cs-gs`, no session dir.
4. `$PY driver.py authorize-ssh server` (and `generator` after prepare if needed) - adds a /32 SSH
   rule only when no existing rule covers the operator.
5. Ask the run lead for a VM slot. `$PY driver.py prepare --slot 06:30Z-08:30Z` - refuses outside the
   granted slot; waits while another lane holds the VM; takes the hold (`owner=task=g1-cpu-shapes`,
   `expires=` = min(now + 150 min, 08:30Z)) and prints **DEPLOY HOLD SET <utc>** for the run lead;
   starts the generator from `stopped` only; creates the one UDP 9600 ingress rule from the
   generator's private /32; uploads the arms and the binary; writes the env files on the VM and pipes
   `gen.env` host to host.
6. Repeat `$PY driver.py next` then `$PY driver.py run <cell>` until `next` says the series is over.
   `run` refuses any cell but the next one. Per run: CI wait (stop rule c), fresh `g1cs-gs`, ready
   (`players_online 0`, `connections 0`, advancing tick), pre-run host gate over the 20 s settle
   (median `us+sy` <= 40% and `load1` <= 3.0, re-checked every 60 s for up to 10 min, else NOT RUN
   "host busy" and the series pauses), samplers, `gen-arm.sh`, stop, fetch, `analyze.load_run`.
   A paused series continues only with `$PY driver.py resume --note '<what the manual look found>'`.
7. `$PY driver.py cleanup` - by 08:10Z: fetch, remove `g1cs-gs`, shred env files, remove both session
   dirs, clear our hold (prints **DEPLOY HOLD CLEARED <utc>**), revoke the session rules.
8. `$PY driver.py finish-cloud` - stop the generator and verify `stopped`.
9. `$PY driver.py verify-cleanup` - instance states, hold absent, container and session dir absent,
   zero session rules; prints the UTC window (hold set, first run start, last run end, hold cleared,
   generator start/stop).
10. `$PY driver.py analyze` then `$PY driver.py audit` - the audit must print zero hits before a commit.

`revoke-rule`, `fetch`, `hold-status` and `wait-for-hold` can be run alone.

## Mechanical rules in the driver

- **Order** (design 5): `c0-idle-r1`, `cpu100-p100` anchor, cpu050 base rounds 25-50-100 /
  100-50-25 / 25-50-100, cpu050 bracket levels (three consecutive runs each), anchor, cpu200 base
  rounds 100-150-200 / 200-150-100 / 100-150-200, cpu200 bracket levels, anchor, `c0-idle`.
- **Bracket rule** (design 4), `extras()`: cpu050 - 100 fails 8.33: run 75, and 125 if 100 passes
  16.67; 100 passes 8.33: run 150, and 125 if 150 fails either threshold. cpu200 - 200 passes 8.33:
  run 250; 200 fails 8.33 and 150 fails 8.33: run 125; 200 passes 16.67: run 250. A mixed level counts
  as failing. 250 is the highest level; no failure up to it is INCONCLUSIVE (generator-bound).
- **Level verdict**: a level passes a threshold only if all three valid runs pass it (p99 below the
  threshold, no OOM, overruns not sustained). "Sustained" is fixed here as overrun increments in
  three or more distinct one-second intervals of the window; fewer is "isolated".
- **Repeats**: an INVALID run is repeated once, with the next `k`; a second INVALID settles the slot
  and the level is incomplete. NOT RUN (host busy) does not use the repeat.
- **Stop rule (a)**: a non-reserved cell starts only if it and the two reserved cells (anchor r3,
  `c0-idle-r2`) can end before 08:05Z (cell time = max(180 s, median observed)); the anchor r3 runs
  only if `c0-idle-r2` still fits after it. Jumped-over slots are recorded NOT RUN in
  `session-state.json` (`skipped`).
- **(b)** co-tenant restart, state or health change between before/after snapshots: run INVALID,
  series paused. **(c)** CI in progress: wait. **(d)** OOM kill: "memory-bound at N", the shape's
  higher levels are dropped. **(e)** no hold, generator or rule without `--slot`.

## Confidentiality

`redact()` runs on every evidence file before it is written locally: every known private value
(instance ids, addresses, DNS names, group/subnet/VPC/AMI ids, key name and path, host names), their
hex forms, any IPv4 except 127.0.0.1 and 0.0.0.0, `i-`, `sg-`, `subnet-`, `vpc-`, `ami-` ids,
`ip-10-…`/`ip-172-…` names, EC2 DNS names and `*_SECRET=` values. `audit` greps the results
directory, the record and these helper sources for the same patterns, the known values and
price-like text.

## Post-data tooling fixes (2026-12-23, ci-runner-gate-race)

These helper edits were made after the session data was recorded. They change no recorded data, no
record `.md` and no results file.

- `driver.py` gained a runner query (`RUNNERS_SH`, `runner_state`) that lists the real units
  (`systemctl list-unit-files 'actions.runner.Cuvara.cuvara-vm-*.service'`) and prints the full unit
  name (`unit=actions.runner.Cuvara.cuvara-vm-1.service`), never a short name. Readings are saved under
  `server/runners/` in the results root.
- `cmd_run` now waits until no `Runner.Worker` runs on the shared VM (poll every 15 s, `BLOCKED` after
  `WORKER_WAIT_MAX_SEC` = 1200 s) before the first host-gate check of a run.

Why: in the retry session a CI job ran from 1 s after the hold was set until after it was cleared, so the
host-gate checks were read with that job running; and the runner readings printed short names (`cuvara-vm-1`), which let the session note read them as queries of units that do not exist.
