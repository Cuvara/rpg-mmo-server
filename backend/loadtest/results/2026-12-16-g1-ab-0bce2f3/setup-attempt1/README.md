# G1 A/B session evidence, 2026-12-16

Status: setup attempted; builds blocked by insufficient root-volume space. No load has run.
The preregistered record is `backend/docs/measurements/2026-12-16-g1-ab.md`, committed at
`0bce2f32750bf570658e86ed23d98c47dc8348a9`; its sections were not edited.

## Run table

| Run id | Image | Players | Start UTC | Validity | Verdict | p99 ms | Overruns | Container CPU | Throttled share |
|---|---|---|---|---|---|---|---|---|---|
| All planned smoke, controls and cells | A/C/B | 0/5/25/50/100 | NOT RUN | No samples | NOT RUN: disk prerequisite | N/A | N/A | N/A | N/A |

No INVALID runs exist: zero runs were started. No A/B, dedicated-host tick or headroom
conclusion can be drawn from setup evidence.

## Setup and blocker

- Preflight verified all three commits, A as C's first parent, ancestry, and the pinned
  Dockerfile diff SHA-256 `684cf6f88e6571e7139321b1bc99b4a7a602a0182a4876ebef0b35fd6575e72a`.
- Dedicated instance: `i-06c39713c4bc8202d`, `c7i-flex.large`, ap-southeast-2b.
  Start requested `2026-12-16T15:32:19Z`; AWS LaunchTime `2026-12-16T15:32:26+00:00`;
  running observed `15:32:32Z`; status checks passed `15:34:09Z`.
- Docker and buildx were installed from apt; package, host and NTP facts are in
  `session/server-facts/`. The dedicated host had no containers.
- Root EBS volume `vol-050bd4147c91ad4dc` is 8 GiB gp3. Before setup it had 2,991 MiB free.
  After setup, apt package and list caches were pruned; only 3,419 MiB remained free
  (`session/apt-cache-prune.txt`), below the 4 GiB build prerequisite. No resize was performed.
- The generator was built from `7723aa3f02859140073b5e978e6f259ff18dabaf` and its upload hash
  verified: `961274fe1f1fd8fab7b78401fe9d912571431a18818943d4ef590c15da0d033c`.
  Build flags and Go metadata are in `session/generator-build.txt`.
- No image build started, so image and base digests are unavailable. No session secret files,
  temporary security-group rules or deploy hold were created. No runners were paused.

## Script deviations

Changes are confined to `backend/docs/measurements/2026-12-16-g1-ab/`:

1. `control.py build_images` now prunes apt package and list caches before refusing low disk
   space, as the dispatch explicitly requested; its threshold is 4,096 MiB (4 GiB).
2. `server-arm.sh cleanup` restarts `unattended-upgrades`, which setup had stopped, alongside
   both apt timers.
3. `control.py cleanup` saves the GitHub runner status and busy states even when no runner
   was paused by this task.

## Validation

- Python syntax: `ast.parse` of edited `control.py`, 1 file, 0 errors.
- Bash syntax: `bash -n backend/docs/measurements/2026-12-16-g1-ab/server-arm.sh`, 1 file,
  exit 0, 0 errors.
- Test suites NOT RUN, per implementation-session spec; verification owns them.
- Measurement commands from `build_images` onward NOT RUN after the disk refusal, except
  mandatory cleanup and evidence audit.

Cleanup evidence, final instance state and runner states are recorded under `cleanup/`;
instance controller timestamps are in `session/instance-times.json`.

- Stop requested `2026-12-16T15:36:58Z`; AWS transition reason records the user-initiated stop
  at `15:37:00 GMT`; stopped state confirmed `15:37:17Z`. Cleanup reported zero errors.
- Both apt timers and `unattended-upgrades` were active before the instance stopped.
- Both deploy-hold paths were absent at cleanup. No SG additions/revocations or hold take/clear
  intervals exist because the session stopped before those phases.
- Final runners at `15:36:58Z`: `cuvara-vm-1` online/busy, `cuvara-vm-2` offline/not busy,
  `oracle-a1-test-cloud` online/not busy. These match preflight; the second runner's offline
  state predates this task. No runner was paused or restarted.
- Evidence audit: clean, zero public-looking address or secret-assignment findings.

Pending task-lead decision: approve root volume growth from 8 to 16 GiB (same gp3 type), or
provide an alternative that meets the build prerequisite. The dedicated instance is stopped
while that decision is pending. Resuming requires a new start and generator upload; no timed
phase or measured cell has begun.
