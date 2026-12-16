# G1 A/B dedicated-host session, 2026-12-16

Preregistered record: `backend/docs/measurements/2026-12-16-g1-ab.md`, committed at
`0bce2f32750bf570658e86ed23d98c47dc8348a9`. No section of that record was edited.

Server: EC2 `i-06c39713c4bc8202d` (`c7i-flex.large`, ap-southeast-2b), dedicated to
Docker and the server under test. Generator/build host: `i-0e0b34428ab071e3c`
(`m7i-flex.large`), the shared test VM. Both roots retain their original sizes.

Completed: 3 smoke runs, 2 idle controls, 33 cell runs; 33 valid cells, 0 INVALID timed runs.

## Run table

Times are controller start UTC; CPU is percent of one core, throttling is the fraction
of cgroup periods. Smoke samples are kept and excluded from cell analysis.

| Run id | Image | Players | Start UTC | Validity | Verdict | p99 ms | Overruns | CPU median % | Throttled share |
|---|---|---|---|---|---|---|---|---|---|
| g1ab-20261216-smoke-a | A | 5 | 2026-12-16T15:56:53Z | smoke | joined/sealed 5/5 | 0.496 | N/A | N/A | N/A |
| g1ab-20261216-smoke-c | C | 5 | 2026-12-16T15:58:21Z | smoke | joined/sealed 5/5 | 0.496 | N/A | N/A | N/A |
| g1ab-20261216-smoke-b | B | 5 | 2026-12-16T15:59:47Z | smoke | joined/sealed 5/5 | 0.495 | N/A | N/A | N/A |
| g1ab-20261216-c0-idle-r1 | B | 0 | 2026-12-16T16:01:15Z | valid | idle control | 0.495 | 0 | 0.97 | 0.00000 |
| g1ab-20261216-a-p025-r1 | A | 25 | 2026-12-16T16:03:25Z | valid | ok | 0.940 | 0 | 7.50 | 0.00000 |
| g1ab-20261216-c-p025-r1 | C | 25 | 2026-12-16T16:05:34Z | valid | ok | 0.960 | 0 | 7.37 | 0.00000 |
| g1ab-20261216-b-p025-r1 | B | 25 | 2026-12-16T16:07:43Z | valid | ok | 0.935 | 0 | 7.72 | 0.00000 |
| g1ab-20261216-a-p050-r1 | A | 50 | 2026-12-16T16:09:52Z | valid | ok | 2.200 | 0 | 13.98 | 0.00000 |
| g1ab-20261216-c-p050-r1 | C | 50 | 2026-12-16T16:12:00Z | valid | ok | 2.241 | 0 | 13.75 | 0.00000 |
| g1ab-20261216-b-p050-r1 | B | 50 | 2026-12-16T16:14:09Z | valid | ok | 2.221 | 0 | 14.12 | 0.00000 |
| g1ab-20261216-c-p050-r2 | C | 50 | 2026-12-16T16:16:19Z | valid | ok | 2.163 | 0 | 13.92 | 0.00000 |
| g1ab-20261216-b-p050-r2 | B | 50 | 2026-12-16T16:18:28Z | valid | ok | 2.190 | 0 | 14.03 | 0.00000 |
| g1ab-20261216-a-p050-r2 | A | 50 | 2026-12-16T16:20:38Z | valid | ok | 2.224 | 0 | 13.84 | 0.00000 |
| g1ab-20261216-c-p025-r2 | C | 25 | 2026-12-16T16:22:49Z | valid | ok | 0.935 | 0 | 8.05 | 0.00000 |
| g1ab-20261216-b-p025-r2 | B | 25 | 2026-12-16T16:25:20Z | valid | ok | 0.937 | 0 | 7.87 | 0.00000 |
| g1ab-20261216-a-p025-r2 | A | 25 | 2026-12-16T16:27:45Z | valid | ok | 0.921 | 0 | 7.69 | 0.00000 |
| g1ab-20261216-b-p025-r3 | B | 25 | 2026-12-16T16:30:14Z | valid | ok | 0.933 | 0 | 7.41 | 0.00000 |
| g1ab-20261216-a-p025-r3 | A | 25 | 2026-12-16T16:32:25Z | valid | ok | 0.934 | 0 | 8.64 | 0.00000 |
| g1ab-20261216-c-p025-r3 | C | 25 | 2026-12-16T16:34:38Z | valid | ok | 0.947 | 0 | 7.70 | 0.00000 |
| g1ab-20261216-b-p050-r3 | B | 50 | 2026-12-16T16:36:48Z | valid | ok | 2.269 | 0 | 16.50 | 0.00000 |
| g1ab-20261216-a-p050-r3 | A | 50 | 2026-12-16T16:38:57Z | valid | ok | 2.269 | 0 | 16.65 | 0.00000 |
| g1ab-20261216-c-p050-r3 | C | 50 | 2026-12-16T16:41:07Z | valid | ok | 2.247 | 0 | 16.05 | 0.00000 |
| g1ab-20261216-a-p100-r1 | A | 100 | 2026-12-16T16:43:25Z | valid | ok | 5.541 | 0 | 35.63 | 0.00516 |
| g1ab-20261216-c-p100-r1 | C | 100 | 2026-12-16T16:46:00Z | valid | ok | 4.835 | 0 | 34.59 | 0.00344 |
| g1ab-20261216-b-p100-r1 | B | 100 | 2026-12-16T16:48:25Z | valid | ok | 4.592 | 0 | 30.59 | 0.00000 |
| g1ab-20261216-c-p100-r2 | C | 100 | 2026-12-16T16:50:43Z | valid | ok | 4.750 | 0 | 29.42 | 0.00178 |
| g1ab-20261216-b-p100-r2 | B | 100 | 2026-12-16T16:53:01Z | valid | ok | 4.604 | 0 | 30.53 | 0.00000 |
| g1ab-20261216-a-p100-r2 | A | 100 | 2026-12-16T16:55:21Z | valid | ok | 4.728 | 0 | 29.21 | 0.00000 |
| g1ab-20261216-b-p100-r3 | B | 100 | 2026-12-16T16:57:40Z | valid | ok | 4.452 | 0 | 31.20 | 0.00000 |
| g1ab-20261216-a-p100-r3 | A | 100 | 2026-12-16T16:59:59Z | valid | ok | 4.950 | 0 | 31.54 | 0.00000 |
| g1ab-20261216-c-p100-r3 | C | 100 | 2026-12-16T17:02:26Z | valid | ok | 4.526 | 0 | 31.73 | 0.00000 |
| g1ab-20261216-b-nocap-p100-r1 | B | 100 | 2026-12-16T17:04:42Z | valid | ok | 5.861 | 0 | 37.93 | - |
| g1ab-20261216-b-p100-r4 | B | 100 | 2026-12-16T17:07:01Z | valid | ok | 4.872 | 0 | 31.11 | 0.00000 |
| g1ab-20261216-b-p100-r5 | B | 100 | 2026-12-16T17:09:19Z | valid | ok | 4.606 | 0 | 31.16 | 0.00000 |
| g1ab-20261216-b-nocap-p100-r2 | B | 100 | 2026-12-16T17:11:41Z | valid | ok | 5.135 | 0 | 37.55 | - |
| g1ab-20261216-b-nocap-p100-r3 | B | 100 | 2026-12-16T17:14:03Z | valid | ok | 6.333 | 0 | 37.89 | - |
| g1ab-20261216-b-p100-r6 | B | 100 | 2026-12-16T17:16:26Z | valid | ok | 4.396 | 0 | 30.43 | 0.00172 |
| g1ab-20261216-c0-idle-r2 | B | 0 | 2026-12-16T17:22:35Z | valid | idle control | 0.495 | 0 | 0.94 | 0.00000 |

The complete per-run metrics, medians, ranges, comparisons, controls and drift calculations
are in [analysis.md](analysis.md); machine-readable per-run data are in [summary.json](summary.json).

## INVALID and NOT RUN

- No INVALID timed runs.

## Interpretation and drift

Use the preregistered comparisons in `analysis.md` before assigning readiness status.
No A/B tick-p99 or tick-mean difference counts at 25, 50 or 100 players under rule 3.8.
At 100 players, B's p99 is below I1's range by more than the preregistered band; rule 5
selects the co-tenant contribution explanation. The simultaneous CPU-family, persistence,
generator and build differences prevent measuring a pure co-tenant effect.

| Capped cell | A p99 ms median (min-max) | C p99 ms median (min-max) | B p99 ms median (min-max) |
|---|---|---|---|
| 25 players | 0.934 (0.921-0.940) | 0.947 (0.935-0.960) | 0.935 (0.933-0.937) |
| 50 players | 2.224 (2.200-2.269) | 2.241 (2.163-2.247) | 2.221 (2.190-2.269) |
| 100 players | 4.950 (4.728-5.541) | 4.750 (4.526-4.835) | 4.592 (4.452-4.604) |

Headroom at 100 players: paired capped B median p99 4.606 ms (4.396-4.872), uncapped B
5.861 ms (5.135-6.333), +1.255 ms (+27.2%). Container CPU median rises about 6.8 points.
Both changes count; mean-tick, bandwidth and working-set differences do not. This misses
H-quota's expected no-change result. Removing the quota also exposes two CPUs to .NET;
the plan cannot separate burst effects, GC sizing or thread-pool sizing.

Within-image chronological mean-tick slopes are reported alongside the pooled residual
slope. Movement above the noise band is a drift finding even when the p99 gate passes.
The final idle controls pass all registered drift bounds. Loaded mean-tick order movement
exceeds its band at 50 players for A/C/B and at 100 for A/C; it remains an explicit drift
finding even though the idle endpoints agree. See per-arm slopes in `analysis.md`.

These runs inform condition 13; the task lead owns its readiness-document update and status.


## Image provenance

Images A/C/B use separate git-archive contexts, the same develop Dockerfile and build flags,
and bases pulled once. Full build logs and base digests are in `session/build/`; image ids and
revisions are in `session/images.json`; cross-host config-digest verification is in
`session/image-transfers.json`. Runtime container facts accompany each server run.

Docker 29 default image ids are index digests. Actual linux/amd64 config digests are
verified separately in `session/image-config-verification.json`. B reused matching build
cache; its image creation timestamp precedes this session, while the build command and
label verification occurred during the session.

## Deviations

- Initial setup stopped before building because the dedicated 8 GiB root volume had only
  3,419 MiB free after apt cache pruning. That attempt's evidence is retained in `setup-attempt1/`.
- Coordinator message `msg_92652c311fb2` directed building on the shared VM under the task
  deploy hold, using only `rpg-mmo/gameserver-dotnet:g1ab-{a,c,b}` tags, then docker-save/load
  transfer to the dedicated host. No volume was resized. Dedicated disk must retain 1.5 GiB
  after load, replacing the dedicated build-space check. Shared apt package/list caches were
  cleared first, reclaiming 498 MiB to reach 3,055 MiB free; no stack container was touched.
- The hold starts before shared-host builds and is renewed through builds and each run.
- Driver fixes reserve future run ids during INVALID repeats; require running containers,
  exact image/revision and resource settings, and complete sampler windows; propagate
  loadtest INVALID verdicts; compute independent 1 Hz p50/p99 histogram estimates.
- Fixed a Windows closed-pipe reader-thread warning in the transfer helper; the original
  transfers completed and their digests were verified. No timed cell was affected.
- Cleanup now restores unattended-upgrades alongside both apt timers and records final
  runner busy states. The wrapper preserves partial evidence and guarantees cleanup on error.
- Shared build cache is inventoried before/after and at cleanup. No cache is pruned unless
  exclusive task ownership can be proven; retained cache is an explicit cleanup limitation.

  14 remaining cache records were absent before this session; their ids, sizes
  and metadata are listed in `cleanup/shared-build-cache-new.json` without asserting exclusive ownership.

## Lifecycle and cleanup

| Image | Revision | Docker 29 image/index id | linux/amd64 config digest |
|---|---|---|---|
| A | `ffc164c864553117c5066a5882e39e8e298e6b42` | `sha256:3c00265ee26f531067c2d3700f94e028d6f45494cb6bfcd7fcdb83c3af168792` | `sha256:09135d0c4bdf6b7cd8938fabbb66beb0e723f3935c6ecadc78fd1ab110056565` |
| C | `eea53a7bde6d8b1fbe11f740ed1de73c9c645d92` | `sha256:cf3b8bbde7701c444be9d1feefdc85676bd243f6f7ec64d378a27d2ede7011a3` | `sha256:7d6af7d3bfb517cdc03e5302508e08c5319398ea2853fcc30f3ec20ceb8d448d` |
| B | `7723aa3f02859140073b5e978e6f259ff18dabaf` | `sha256:1adf118d3a6bc9417e16e6addc5bec314916b5688f8b0cdfbf97359879b9e5ca` | `sha256:e86070f97351aa3261ed63b892f34e18a068cc1043d3fdcd88975fb32a9f0d86` |

Initial setup start/stop times are retained in `setup-attempt1/session/instance-times.json`.
The following times describe the resumed measurement attempt:

```json
{
  "start_requested": "2026-12-16T15:52:37Z",
  "running": "2026-12-16T15:52:57Z",
  "status_ok": "2026-12-16T15:54:15Z",
  "stop_requested": "2026-12-16T17:25:28Z",
  "stopped": "2026-12-16T17:25:47Z"
}
```

`session/security-rules.json`:

```text
{
 "group": "sg-0ba3b602ecdcea981",
 "rule_ids": [
  "sgr-0af4cd28139f5560e",
  "sgr-0f240d4a6c37db512"
 ],
 "description": "temp g1-ab 2026-12-16",
 "source": "172.31.45.78/32",
 "opened": "2026-12-16T15:56:42Z",
 "rules_before": 2,
 "closed": "2026-12-16T17:25:24Z",
 "rules_after": 2,
 "remaining_matching": 0
}
```

`session/hold-taken.txt`:

```text
taken 2026-12-16T15:41:16Z
PRESENT /var/lib/rpg-deploy-control/deploy-hold
owner=g1-ab-worker
task=g1-ab
expires=2026-12-16T16:06:12Z
note=g1-ab measurement
ABSENT /home/gha-runner/deploy-hold
```

`session/hold-cleared.txt`:

```text
2026-12-16T17:25:28Z
removed-ours
holds-clear
```

`cleanup/verify.txt`:

```text
dedicated host state: stopped (User initiated (2026-12-16 17:25:31 GMT))
deploy hold: absent
temporary SG rules: ['sgr-0af4cd28139f5560e', 'sgr-0f240d4a6c37db512'] remaining matching 0
paused runners: none paused, resumed n/a
generator VM left running (shared, not ours to stop): running
errors: none
```

`cleanup/runners-final.txt`:

```text
2026-12-16T17:25:28Z
cuvara-vm-1 status=offline busy=false
cuvara-vm-2 status=offline busy=false
oracle-a1-test-cloud status=online busy=false
```

`cleanup/shared-build-tags.txt`:

```text
2026-12-16T17:25:13Z
Untagged: rpg-mmo/gameserver-dotnet:g1ab-a
Deleted: sha256:3c00265ee26f531067c2d3700f94e028d6f45494cb6bfcd7fcdb83c3af168792
Untagged: rpg-mmo/gameserver-dotnet:g1ab-c
Deleted: sha256:cf3b8bbde7701c444be9d1feefdc85676bd243f6f7ec64d378a27d2ede7011a3
Untagged: rpg-mmo/gameserver-dotnet:g1ab-b
Deleted: sha256:1adf118d3a6bc9417e16e6addc5bec314916b5688f8b0cdfbf97359879b9e5ca
```

`cleanup/server-instance-final.json`:

```text
{
 "state": "stopped",
 "StateTransitionReason": "User initiated (2026-12-16 17:25:31 GMT)",
 "checked": "2026-12-16T17:25:49Z"
}
```

`cleanup/describe-instances-final.json`:

```text
{
 "InstanceId": "i-06c39713c4bc8202d",
 "State": {
  "Code": 80,
  "Name": "stopped"
 },
 "LaunchTime": "2026-12-16T15:52:40+00:00",
 "StateTransitionReason": "User initiated (2026-12-16 17:25:31 GMT)",
 "checked": "2026-12-16T17:29:43Z"
}
```

`cleanup/runners-recheck.txt`:

```text
2026-12-16T17:27:17Z
cuvara-vm-1 status=online busy=false
cuvara-vm-2 status=offline busy=false
oracle-a1-test-cloud status=online busy=false
```

`cleanup/shared-final-facts.txt`:

```text
2026-12-16T17:27:17Z
actions.runner.Cuvara.cuvara-vm-1.service          loaded active running GitHub Actions Runner (Cuvara.cuvara-vm-1)
actions.runner.Cuvara.oracle-a1-test-cloud.service loaded active running GitHub Actions Runner (Cuvara.oracle-a1-test-cloud)
USER         PID     ELAPSED %CPU COMMAND
gha-run+  922870    05:20:37  0.0 runsvc.sh
gha-run+  922882    05:20:37  0.0 MainThread
gha-run+  922893    05:20:37  0.0 Runner.Listener
ghrunner 1690300  1-03:30:39  0.0 systemd
ghrunner 1690302  1-03:30:39  0.0 (sd-pam)
ghrunner 1691125  1-03:30:23  0.2 rootlesskit
ghrunner 1691132  1-03:30:23  0.1 exe
ghrunner 1691184  1-03:30:23  0.1 dockerd
ghrunner 1691206  1-03:30:23  0.0 containerd
ghrunner 1750312  1-03:07:13  0.0 dbus-daemon
ghrunner 1761322       01:36  0.0 runsvc.sh
ghrunner 1761328       01:36  0.0 MainThread
ghrunner 1761336       01:36  1.2 Runner.Listener
Filesystem      Size  Used Avail Use% Mounted on
/dev/root        29G   27G  1.6G  95% /
rpg-gateway
rpg-gameserver
rpg-gameserver-map02
rpg-tc-gateway
rpg-tc-gameserver
rpg-lgtm
rpg-nakama
rpg-postgres-game
rpg-postgres
rpg-redis
rpg-tc-nakama
rpg-tc-postgres-game
rpg-tc-postgres
rpg-tc-redis
rpg-alertmanager
rpg-alloy
rpg-docker-proxy
rpg-postgres-exporter-meta
rpg-postgres-exporter-game
rpg-redis-exporter
rpg-node-exporter
studio-hub-proxy-1
studio-hub-console-1
studio-hub-api-1
studio-hub-db-1
```

`cleanup/shared-build-cache-policy.txt`:

```text
No shared builder cache pruned: new cache records can be reused by other builds, so exclusive ownership is not proven; full remaining cache inventory is retained.
```

Runner `cuvara-vm-2` was already offline at preflight. Runner `cuvara-vm-1` on the shared VM
was stopped during `a-p025-r3` (between 16:32:25Z and 16:34:16Z) and read offline through the end
of the timed phase (20 of 35 non-smoke runs), by an actor the record does not identify; this
session paused no runner (no `runner-paused.json`). An orphaned job shell stayed alive after the
worker and listener were gone. A new listener started at about 17:25:41Z, again by an actor not
identified, and the read-only recheck at about 17:27Z confirmed VM-1 and oracle online and not
busy, with both local runner services active. Full statement: record
`docs/measurements/2026-12-16-g1-ab.md` 4.3 and 9.

## Limits and checks

The 8.33 ms threshold remains an assumption; no capacity ceiling or combat claim is made.
Dedicated versus I1 changes CPU family, co-tenants, persistence path, generator host and
server build. Zero overruns require the record's liveness caveat unless observed non-zero here.
Preregistered stop rules govern missing cells; the lead owns readiness-doc interpretation.

Test suites NOT RUN per implementation-session spec. Syntax-check evidence is recorded in
`session/syntax-checks.txt`; evidence audit is recorded in `session/audit.txt`.

The overrun counter demonstrated liveness on this host in this session; non-zero
since-restart totals are distinct from the measured-window deltas reported above:

- `g1ab-20261216-a-p100-r1`: since restart 2, measured-window delta 0.0; raw `server/g1ab-20261216-a-p100-r1/metrics-after.txt`.
- `g1ab-20261216-a-p100-r2`: since restart 1, measured-window delta 0.0; raw `server/g1ab-20261216-a-p100-r2/metrics-after.txt`.
- `g1ab-20261216-a-p100-r3`: since restart 1, measured-window delta 0.0; raw `server/g1ab-20261216-a-p100-r3/metrics-after.txt`.
- `g1ab-20261216-b-p100-r5`: since restart 1, measured-window delta 0.0; raw `server/g1ab-20261216-b-p100-r5/metrics-after.txt`.
- `g1ab-20261216-c-p050-r2`: since restart 1, measured-window delta 0.0; raw `server/g1ab-20261216-c-p050-r2/metrics-after.txt`.

## Changed paths and remaining work

All edits are within the dispatch's two allowed directories; no commit, stage, stash,
branch change, merge or push was performed. The preregistered record remains unchanged.

- `backend/docs/measurements/2026-12-16-g1-ab/README.md` documents the approved workflow.
- `control.py`, `build.sh`, `server-arm.sh` implement shared-host builds, transfer and cleanup.
- `analyze.py` tightens validity and adds crosschecks, control p99 buckets and per-arm drift.
- Added `run-session.py`, `verify-image-configs.py`, `report-session.py` in that directory.
- Added this results directory, including raw server/generator/session/cleanup evidence.

The task lead owns sections 4 onward of the measurement record, G1/condition-13 status,
sizing and changelog updates, verification and commits. No measured cell remains to run.
Out of scope: shared VM root has about 1.6 GiB free after cleanup; retained builder cache
needs an owner-led disk decision. VM-2's pre-existing offline state is unchanged.
