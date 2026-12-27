# S01 VM bootstrap: PASS

Leg (b) passed in run `20261227T140606Z-S01-ikay`: **12/12 S01 assertions
PASS**, plus provenance PASS; total 13 PASS, 0 FAIL, 0 INCONCLUSIVE, 2 INFO.
Three real Windows players joined `map_01`, shared one server, and completed
the 15-second scenario without player exceptions. This is the S01 backend leg
only; it does not decide the other MVP stability criteria.

The scratch clone and running image revision were both
`5ee299be4c2496bc8257703fd06ccfe737394555`. The clone was fast-forwarded only
to `origin/develop`, with no tracked changes. Testlab factory revision was
`5af409f27be5fe23ca7bf7167ae76110e4f516b0`, S01 version 2. The final server
image was
`sha256:615a3fdc0cfffd83a87dc55a2abe31d5d02b6ee8a9a6865b95231017df141c84`.

The parent-granted window ended at **14:08:34Z** after successful scratch
teardown, removal of scratch environment files, player shutdown, and shutdown
of all three local relays. No further VM access occurred.

## Final assertion table

All statuses and values below come from [attempt-3/results.json](attempt-3/results.json).

| Assertion | Status | Measured value | Requirement |
|---|---|---|---|
| in_world | PASS | 3/3 players | All 3 join |
| spawn_overlap | PASS | 3 spawns judged, 0 overlapping; minimum nearest distance 2.113 | At least 0.5 distance |
| identities | PASS | 3 distinct user identities | 3 distinct users |
| one_server | PASS | One shared assignment, `<stack-host>:9300` | One server |
| players_online | PASS | 3 | All 3 online |
| redis | PASS | 3 session keys, 1 map member | One session per user; one server per map |
| completed | PASS | 3/3 complete | All 3 complete |
| logs_clean | PASS | 0 exception lines | 0 |
| snapshots | PASS | Each client 15.0 Hz; max gaps 79.7 / 79.6 / 79.0 ms; p99 gaps 77.8 / 76.1 / 77.0 ms | 15 Hz +/-20%; max gap at most 250 ms |
| kcp | PASS | Deltas: 0 dropped, 0 closed, 0 rejected | Zero adverse deltas |
| tick | PASS | Minimum achieved 59.99 Hz; p99 histogram bucket upper bound 0.5 ms | At least 58.8 Hz; p99 at most 16.67 ms |
| snapshot_order | PASS | 0 backwards, 0 duplicates; 302 / 284 / 278 received rows and matching delivery rows | No backward or duplicate tick within a session |

The additional provenance assertion passed with 54 original evidence files in
the manifest and a matching server image revision. Host quiet and host guard
were INFO; no host-wide stalls and no guard trigger were recorded. These INFO
checks are not clean-host certification.

## Windows and attempts

Each attempt had a separate parent FREEZE GO, ran once within that window, and
completed teardown before its hard stop. All times are UTC on 2026-12-27.

| Attempt / run | Granted start | Hard stop | Disk checked / free | End after teardown | Result |
|---|---|---|---|---|---|
| 1 / `20261227T135215Z-S01-qbb4` | 13:51:16 | 14:21:16 | 13:52:17 / 9.020 GiB | 13:53:01 | FAIL-blocked; Redis port conflict |
| 2 / `20261227T135610Z-S01-0lb6` | 13:55:23 | 14:25:23 | 13:56:12 / 8.972 GiB | 14:01:04 | FAIL-blocked; player rejected remote HTTP |
| 3 / `20261227T140606Z-S01-ikay` | 14:04:42 | 14:34:42 | 14:06:08 / 7.587 GiB | 14:08:34 | PASS |

Attempt 1 passed 15/16 stock preflight checks and stopped before stack startup
or player launch because TCP 7379 belonged to another compose project. The
parent subsequently identified its container as `rpg-tc-nakama`; that name is
parent-supplied inventory, not a direct measurement by this worker. The
container was not touched. Teardown exited 0.

Attempt 2 moved only scratch Redis to 7399 using testlab's supported
`stack_ports` configuration. All 12 explicit listener checks and 16/16 stock
preflight checks passed. The build step completed in 65.1 seconds; server-side
readiness reported status OK, Nakama HTTP 200, and an open gateway port. Each
player then logged one `InvalidOperationException: Insecure connection not
allowed` during Nakama authentication. All three remained `booting` through
the 120-second join timeout. Teardown exited 0. Testlab's overall outcome was
INCONCLUSIVE because of the harness error; the failed assertions below must
not be interpreted as observed gameplay defects.

| S01 assertion | Attempt 1 status / value | Attempt 2 status / value |
|---|---|---|
| in_world | FAIL / 0 of 3 | FAIL / 0 of 3 |
| spawn_overlap | INCONCLUSIVE / no entity samples | INCONCLUSIVE / no scenario entity samples |
| identities | INCONCLUSIVE / 3 unknown identities | INCONCLUSIVE / 3 unknown identities |
| one_server | INCONCLUSIVE / no assignment logs | INCONCLUSIVE / no assignment logs |
| players_online | INCONCLUSIVE / no status samples | INCONCLUSIVE / no scenario status samples |
| redis | INCONCLUSIVE / no session count | INCONCLUSIVE / no redis.json |
| completed | FAIL / 0 of 3 | FAIL / 0 of 3 |
| logs_clean | INCONCLUSIVE / no logs | FAIL / 3 exception lines |
| snapshots | FAIL / no data for all 3 clients | FAIL / no data for all 3 clients |
| kcp | INCONCLUSIVE / no metrics | INCONCLUSIVE / end metrics after client shutdown |
| tick | INCONCLUSIVE / no samples | INCONCLUSIVE / no samples |
| snapshot_order | INCONCLUSIVE / no snapshots | INCONCLUSIVE / fewer than 10 snapshots per client |

Attempt 1 scenario counts: 0 PASS, 3 FAIL, 9 INCONCLUSIVE. Attempt 2 scenario
counts: 0 PASS, 4 FAIL, 8 INCONCLUSIVE. Each also had provenance INCONCLUSIVE
and two INFO results. The missing `redis.json` after the second attempt's join
failure caused its provenance result; its server revision matched.

Attempt 3 used the supported independent Nakama host override to dial a TCP
relay bound only to this PC's loopback address. It forwarded to the unchanged
scratch Nakama port; gateway and KCP traffic stayed direct to the scratch VM.
All 12 listener checks and all 16 stock preflight checks passed. The server
build step completed in 12.7 seconds, using the Docker build cache. All three
players joined 5.515 seconds after the join wait began. The shared scenario
started at 14:07:48.451Z, ran 15 seconds, and all three completed.

## Execution and deviations

The external-stack README and isolation guide were read before execution.
Every VM command used the parent wrapper with its timeout variable, with both
output streams piped through IPv4 redaction. The first VM command of each
window was the required disk gate; attempts 2 and 3 then used read-only TCP and
UDP listener inventories before stack startup. Only the assigned scratch clone
was fast-forwarded. No shared environment file was read, copied, or changed.

Testlab has no supported SSH-command override and normally opens its own SSH
forwards. The permitted manual fallback used a temporary operator driver,
reusing stock `runner.run(cfg, "S01", build_server=True, ...)`, the unchanged
S01 scenario/assertions, player driver, and scratch isolation. In-memory
transport adapters routed shell and file-write operations through the parent
wrapper; no direct SSH/SCP or local Docker command ran. Status/metrics used
loopback HTTP relays. Attempt 3 added the loopback Nakama TCP relay. The
temporary driver was removed after exporting evidence; no product or testlab
source file was edited.

Scratch setup ran in testlab's private deploy copy, created from deploy files
while excluding shared environment files. Its environment came from the
example plus lab-generated scratch secrets. Supported configuration
`stack_ports={"REDIS_PORT":7399}` was appended last through
`STACK_SCRATCH_EXTRA_ENV`. All runs requested a source build rather than
accepting an unverified pre-existing server image. Teardown used
`stack.sh --scratch --wipe down`, exited 0 after every attempt, and removed the
private copy's scratch environment files. Other compose projects were untouched.

| Scratch service | Host port | Protocol | Exposure from this PC |
|---|---:|---|---|
| Redis | 7399 (attempts 2-3) | TCP | No inbound rule needed |
| PostgreSQL meta / game | 6432 / 6433 | TCP | No inbound rule needed |
| Nakama gRPC / HTTP / console / metrics | 8349 / 8350 / 8351 / 9500 | TCP | Only HTTP 8350 opened |
| Gateway | 9000 | TCP | Opened |
| Game server | 9300 | UDP | Opened |
| Gateway metrics / server status | 9502 / 9501 | TCP | Parent wrapper and local HTTP relays |
| Loki, monitoring profile only | 4100 | TCP | No inbound rule needed |

SSH access for the wrapper was granted only during the windows. No host
process was killed by image name or pattern. The harness stopped only its own
recorded player PIDs. Windows players were rendered and windowed at 1280x720;
no owner clicks were requested.

## Limits and evidence handling

The existing testlab player was built on 2026-12-24 from client revision
`0213743f4aa6a138eef8fee15e058fc45a8ad80b` **with uncommitted changes**, using
Netcode `5f6033d030058ca2d78033ce27457deb4745282f`. Its executable SHA-256 was
`9806abde4a406ed68647e9505852c49f6aa72a372f4f084e2aa2821affea57a2`.
This backend bootstrap result does not establish behavior of the fresh
cloud-test Android or Windows builds used by the other MVP legs.

Attempt 2 recorded 1 entity response / 34 failed requests, 0 status responses /
35 failed requests, and 14 container samples. The wrapper exceeded the default
2-second HTTP request budget. Attempt 3 extended that operator-side budget to
8 seconds in memory, retaining fresh responses and unchanged assertion
thresholds. It recorded 9 entity and 9 status samples, zero failed requests,
and 4 container samples. There were four status samples inside the 15-second
scenario. Observed status spacing was approximately 4.0-4.4 seconds; the
configured 1 Hz status and 5 Hz entity cadence was not achieved. The tick
histogram is a bucket bound. No long-soak, frame-time, or fine-grained
server-latency conclusion follows from this short run.

Each attempt folder contains redacted `run.json`, `results.json`, `scenario.json`,
and `window.json`. [attempt-3/server-observations.json](attempt-3/server-observations.json)
contains selected fresh status observations. Raw evidence and screenshots
remain outside the repository; screenshots were omitted because identities
are visible. User IDs, infrastructure hostnames/addresses, secrets, local
paths, and unrelated desktop history were removed from these exports. Original
manifest hashes describe the private raw evidence, not these redacted copies;
the original provenance PASS is retained without claiming the exported subset
alone can reproduce the raw-file hash check.

Lab-generated local secret files were deleted after export. The scratch-host
file belongs to the parent and is shared with the other gate legs, so it was
not deleted by this worker. The parent still runs its required final
literal-value privacy scan before push.

## Checks and remaining scope

The final evidence validation parsed all 13 JSON files. The temporary Python
driver and exporter passed syntax compilation before use. No test suite ran;
the three authorized S01 attempts are the integration measurements above.
Final cleanup checks found zero Unity/testlab players and zero listeners on
the three local relay ports. `git diff --check` passed. No files were staged,
committed, merged, or pushed.

The worker privacy scan checked all 14 exported files: 0 known private literal
hits (endpoint, machine name, local username/root, and measured user IDs),
0 IPv4 literals, 0 JWT-shaped tokens, and 0 absolute local/home paths. Local
lab-secret cleanup found 0 remaining secret files for these attempts. The two
temporary Python files passed `python -B -m py_compile` before execution and
were removed from the final evidence tree. JSON parsing used
`Get-Content -Raw | ConvertFrom-Json -ErrorAction Stop` for all 13 files:
13 passed, 0 failed. Test suite `python -B testlab/tests/test_lab.py` was
NOT_RUN because this dispatched measurement task explicitly forbids running
test suites; the task's verify session owns that run.

Resolved harness blockers were the occupied default Redis port and the
rendered player's refusal of remote plain HTTP. There is no remaining blocker
for this S01 leg under the documented relay setup. Fresh-client validation and
all other MVP gate legs remain with the run lead.
