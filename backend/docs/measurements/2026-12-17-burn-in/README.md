# Evidence of burn-in `burnin-20261217`, phase 2 (shortened window)

These files are the evidence behind section 9 of
[`../2026-12-17-burn-in.md`](../2026-12-17-burn-in.md). They were collected on 2026-12-21 between 03:01Z
and 03:10Z. The analysis window is START `2026-12-17T02:02:40Z` to the cut `2026-12-21T03:02:40Z`
(97 h of the 168 h pre-registered; owner decision of 2026-12-21). The result is a shortened result, not
the seven-day result.

All files hold counts, names, run ids and timestamps only. They hold no IPv4 address, host name, user
name or secret. Do not add any. The commands below use placeholders: `<vm-user>` and `<vm-host>` are the
SSH login of the cloud test VM, and `<results-dir>` is a directory outside the checkout.

## Files

| File | What it is | How it was made |
|---|---|---|
| `snapshots.jsonl` | The collector log of the VM: one JSON line per hour, schema `rpg-burn-in/1`. 98 lines, 734236 bytes, first `ts` `2026-12-17T02:02:40Z`, last `ts` `2026-12-21T02:07:31Z`, no line after the cut | Copied from the VM, unchanged (command 1) |
| `spotcheck.json` | Result of the restore spot-check of section 6 (schema `rpg-burn-in-spotcheck/1`): run `20261220T061115Z-231151-30599`, set `20261220T032133Z`, result PASS, 11 of 11 checks, total 26 s | Copied from the VM, unchanged (command 2) |
| `smoke-runs.json` | The 13 scheduled runs of `nightly-remote-smoke.yml` that `gh` lists (2026-12-09 to 2026-12-21), with their jobs and steps. 5 lie inside the window. Input of R1 | `gh run list` and `gh run view` as in section 10 step 4 (command 3) |
| `deploy-runs.json` | The 200 newest runs of `cd.yml` (oldest 2026-09-13, so older than START as section 10 step 4 requires). Fields: `databaseId`, `workflowName`, `event`, `headBranch`, `headSha`, `conclusion`, `createdAt`, `updatedAt`. Input of the R2 planned windows | `gh run list` as in section 10 step 4 (command 4); the field list adds `headBranch` and `headSha` |
| `cd-runs-in-window.tsv` | The nine `cd.yml` runs inside the window with the job times and conclusions of `Deploy manual rpg-mmo-meta` and of the test-cloud deploy job. It is the job-level evidence that section 4 item 1 and section 9.4 name for every PLANNED event | Derived by the task lead from the job data of those nine runs (`gh run view <run-id> --json jobs`: job names, conclusions, start and finish times); it holds no log text. The `No space left on device` diagnostic of run `49968014786` was read from the runner log and is quoted in section 9.4, not stored here |
| `prometheus-crosscheck.tsv` | Result of the section 7.2 queries, reduced to job, alert name and value. Instance labels were dropped because they carry addresses. Also holds the extra `[4d]` query of section 9.5 | Read-only queries on the VM at 03:03Z (command 5) |
| `vm-docker-daemon.txt` | State of the Docker daemon, `docker.socket`, the boot and the deploy-hold paths read on the VM at 03:01Z to 03:03Z. Host name and addresses removed | `systemctl show`, `uptime -s`, `journalctl` (command 6) |
| `README.md` | This file | |

## How the files were fetched

Read only. Nothing on the VM was changed. Run from a workstation that has SSH access to the VM. In
this run the access was a temporary security-group rule that was revoked afterwards (record section 9.1).

```bash
# 1. Collector log, then compare the line count and the hash on both sides.
ssh <vm-user>@<vm-host> 'sudo cat /var/lib/rpg-burn-in/snapshots.jsonl' > <results-dir>/snapshots.jsonl
ssh <vm-user>@<vm-host> 'sudo wc -l /var/lib/rpg-burn-in/snapshots.jsonl; sudo sha256sum /var/lib/rpg-burn-in/snapshots.jsonl'
wc -l <results-dir>/snapshots.jsonl; sha256sum <results-dir>/snapshots.jsonl

# 2. Spot-check result (the file name carries the run id).
ssh <vm-user>@<vm-host> 'sudo ls /var/lib/rpg-burn-in/'
ssh <vm-user>@<vm-host> 'sudo cat /var/lib/rpg-burn-in/spotcheck-<runid>.json' > <results-dir>/spotcheck.json

# 3. Scheduled smoke runs (needs gh with read access and jq).
gh run list --repo Cuvara/rpg-mmo-server --workflow nightly-remote-smoke.yml \
  --event schedule --limit 100 --json databaseId --jq '.[].databaseId' \
  | while read -r id; do
      gh run view "$id" --repo Cuvara/rpg-mmo-server --json databaseId,event,conclusion,createdAt,jobs
    done | jq -s . > <results-dir>/smoke-runs.json

# 4. CD runs.
gh run list --repo Cuvara/rpg-mmo-server --workflow cd.yml --limit 200 \
  --json databaseId,workflowName,event,headBranch,headSha,conclusion,createdAt,updatedAt > <results-dir>/deploy-runs.json

# 5. Prometheus cross-check, on the VM, against its loopback endpoint (section 7.2).
curl -sS --max-time 10 <prometheus-loopback-url>/api/v1/query --data-urlencode 'query=up'
curl -sS --max-time 10 <prometheus-loopback-url>/api/v1/query --data-urlencode 'query=ALERTS{alertstate="firing"}'
curl -sS --max-time 10 <prometheus-loopback-url>/api/v1/query --data-urlencode 'query=changes(process_start_time_seconds[7d])'
curl -sS --max-time 10 <prometheus-loopback-url>/api/v1/query --data-urlencode 'query=changes(process_start_time_seconds[4d])'

# 6. Docker daemon and host state, on the VM.
systemctl show docker.service docker.socket containerd -p ActiveEnterTimestamp -p NRestarts
uptime -s
journalctl --list-boots
journalctl -u docker.socket --since 2026-12-17T02:02:40Z --until 2026-12-21T03:02:40Z
```

Commands 5 and 6 were reduced by hand to the committed `.tsv` and `.txt` files (job, alert name and
value only; no instance label, host name or address). The raw output was not committed.

## Integrity

The collector log was copied at `2026-12-21T03:03:14Z`, after the cut. The VM file had 98 lines and the
copy has 98 lines. sha256 of `snapshots.jsonl`, equal on both sides:

```text
75fd91c08d0ea3ae5a33fd3863c0600a1fe51b9b00477c2ab014d8736a76b1f5
```

Check it:

```bash
sha256sum backend/docs/measurements/2026-12-17-burn-in/snapshots.jsonl
```

## Reproduce the verdict

From the repository root, with Python 3 (standard library only). The command gives the shortened verdict
of section 9.2 and exits 0:

```bash
python3 backend/deploy/host/burn-in-analyze.py \
  --log backend/docs/measurements/2026-12-17-burn-in/snapshots.jsonl \
  --start 2026-12-17T02:02:40Z --end 2026-12-24T02:02:40Z --cut 2026-12-21T03:02:40Z \
  --smoke-runs backend/docs/measurements/2026-12-17-burn-in/smoke-runs.json \
  --deploy-runs backend/docs/measurements/2026-12-17-burn-in/deploy-runs.json \
  --spotcheck backend/docs/measurements/2026-12-17-burn-in/spotcheck.json \
  --projects rpg-mmo-meta
echo "exit=$?"
```

Remove `--cut 2026-12-21T03:02:40Z` to analyse the pre-registered window as it stands: exit 3
(INCOMPLETE), with R1, R3 and R4 open. That needs the analyzer fixed in commit `cccdc1f0`; the earlier
analyzer prints a false R4 FAIL for an open window (section 9.7). Add `--json` for the machine-readable
report.

## After END

The pre-registered window is analysed once with the addendum command in section 9.9 of the record, on a
fresh copy of the collector log. Do not replace the files in this directory with that fresh copy: they
are the evidence of the shortened result.

## Addendum set (168 h, `addendum/`)

The files in `addendum/` are the evidence behind section 9.10 of the record. They were collected on
2026-12-24 after END (`2026-12-24T02:02:40Z`): the GitHub runs at about 05:25Z and the VM read at 05:38Z.
The window is the full pre-registered window, START `2026-12-17T02:02:40Z` to END `2026-12-24T02:02:40Z`
(168 h), with no `--cut`. The result is **FAIL on R2**; R1, R3, R4 and R5 PASS. The phase-2 files above are
unchanged. The same rule applies: counts, names, run ids and timestamps only, no IPv4
address, host name, user name, key path or secret.

### Addendum files

| File | What it is | How it was made |
|---|---|---|
| `addendum/snapshots.jsonl` | The collector log of the VM, schema `rpg-burn-in/1`. 173 lines, first `ts` `2026-12-17T02:02:40Z`, last `ts` `2026-12-24T05:07:52Z`; 169 lines lie in the window and 4 after END. Its first 98 lines are byte-identical to `snapshots.jsonl` of phase 2 | Copied from the VM, unchanged (command 1 below) |
| `addendum/smoke-runs.json` | The 16 scheduled runs of `nightly-remote-smoke.yml` that `gh` lists, with jobs and steps. 7 lie inside the window; the run created at `2026-12-24T02:38:18Z` is after END. Input of R1 | `gh run list` and `gh run view` as in record section 10 step 4 (command 2) |
| `addendum/deploy-runs.json` | The 300 newest runs of `cd.yml` (oldest created 2026-09-07). 89 of them have a stretched `updatedAt` and are rejected by the fixed analyzer. Input of the R2 planned windows | `gh run list` (command 3); the limit is 300, not 200 |
| `addendum/cd-runs-addendum.tsv` | All 21 `cd.yml` runs created between the cut and END (2026-12-21T03:41Z to 2026-12-23T16:21Z), with the job times and conclusions of `Deploy manual rpg-mmo-meta` and of the test-cloud job. The job-level evidence that record section 4 item 1 and section 9.10.4 name for every PLANNED event | Derived from the job data of those runs (`gh run view <run-id> --json jobs`: names, conclusions, start and finish times); no log text |
| `addendum/prometheus-crosscheck.tsv` | Result of the section 7.2 queries on 2026-12-24 05:38Z, reduced to job, alert name and value, plus an extra `[3d]` range. Instance labels dropped | Read-only queries on the VM (command 4), reduced by hand |
| `addendum/vm-docker-daemon.txt` | Docker daemon, `docker.socket`, boot, deploy-hold paths, disk and collector state read on the VM at 05:38Z. Host name and addresses removed | `systemctl show`, `uptime -s`, `journalctl` (command 5), reduced by hand |
| `addendum/verdict-full.md` | The analyzer output over the 168 h window (verdict table and every event) | Reproduce command below, exit code 1 |
| `addendum/verdict-full.json` | The same as machine-readable JSON (`--json`), including `information.rejected_deploy_runs` | Reproduce command below, exit code 1 |

The spot-check of R5 is not re-run: the committed `spotcheck.json` of phase 2 is the R5 input.

### How the addendum files were fetched

Read only. Nothing on the VM was changed. The access was one temporary single-address security-group
rule (description `temp-r8-addendum`) opened at 05:38:24Z and revoked at 05:38:56Z; no such rule remains.
Placeholders as above.

```bash
# 1. Collector log, then compare the line count and the hash on both sides.
ssh <vm-user>@<vm-host> 'sudo cat /var/lib/rpg-burn-in/snapshots.jsonl' > <results-dir>/snapshots.jsonl
ssh <vm-user>@<vm-host> 'sudo wc -l /var/lib/rpg-burn-in/snapshots.jsonl; sudo sha256sum /var/lib/rpg-burn-in/snapshots.jsonl'
wc -l <results-dir>/snapshots.jsonl; sha256sum <results-dir>/snapshots.jsonl
head -98 <results-dir>/snapshots.jsonl | cmp - backend/docs/measurements/2026-12-17-burn-in/snapshots.jsonl

# 2. Scheduled smoke runs (needs gh with read access and jq).
gh run list --repo Cuvara/rpg-mmo-server --workflow nightly-remote-smoke.yml \
  --event schedule --limit 100 --json databaseId --jq '.[].databaseId' \
  | while read -r id; do
      gh run view "$id" --repo Cuvara/rpg-mmo-server --json databaseId,event,conclusion,createdAt,jobs
    done | jq -s . > <results-dir>/smoke-runs.json

# 3. CD runs.
gh run list --repo Cuvara/rpg-mmo-server --workflow cd.yml --limit 300 \
  --json databaseId,workflowName,event,headBranch,headSha,conclusion,createdAt,updatedAt > <results-dir>/deploy-runs.json

# 4. Prometheus cross-check, on the VM, against its loopback endpoint (section 7.2); add the [3d] range.
curl -sS --max-time 10 <prometheus-loopback-url>/api/v1/query --data-urlencode 'query=up'
curl -sS --max-time 10 <prometheus-loopback-url>/api/v1/query --data-urlencode 'query=ALERTS{alertstate="firing"}'
curl -sS --max-time 10 <prometheus-loopback-url>/api/v1/query --data-urlencode 'query=changes(process_start_time_seconds[7d])'
curl -sS --max-time 10 <prometheus-loopback-url>/api/v1/query --data-urlencode 'query=changes(process_start_time_seconds[3d])'

# 5. Docker daemon and host state, on the VM.
systemctl show docker.service docker.socket containerd -p ActiveEnterTimestamp -p NRestarts
uptime -s
journalctl --list-boots
journalctl -u docker.socket -u docker.service
```

### Addendum integrity

The collector log was copied at `2026-12-24T05:38:33Z`. The VM file had 173 lines and the copy has 173
lines. sha256 of `addendum/snapshots.jsonl`, equal on both sides:

```text
98e8d09b64bcadbf9e9695f3455794e5344cb9596030f90205a7daaa8369c9bc
```

```bash
sha256sum backend/docs/measurements/2026-12-17-burn-in/addendum/snapshots.jsonl
```

### Reproduce the 168 h verdict

From the repository root, with Python 3 (standard library only). It needs the fixed analyzer (the
commit that adds `--max-deploy-run-hours`): the earlier analyzer prints a **false R2 PASS** for this
input (record section 9.10.7). It prints the verdict of section 9.10.2 and exits 1:

```bash
A=backend/docs/measurements/2026-12-17-burn-in/addendum
python3 backend/deploy/host/burn-in-analyze.py \
  --log $A/snapshots.jsonl \
  --start 2026-12-17T02:02:40Z --end 2026-12-24T02:02:40Z \
  --smoke-runs $A/smoke-runs.json \
  --deploy-runs $A/deploy-runs.json \
  --spotcheck backend/docs/measurements/2026-12-17-burn-in/spotcheck.json \
  --projects rpg-mmo-meta > $A/verdict-full.md
echo "exit=$?"
```

Add `--json` for `verdict-full.json`. The reviewer reclassification of two events (record section 9.10.4)
is not in the analyzer output: the analyzer lists 3 UNPLANNED in-scope events, the record counts 5.
