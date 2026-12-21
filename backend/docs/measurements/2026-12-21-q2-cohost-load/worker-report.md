# cohost-load run worker report

Status **BLOCKED**, condition **F4 `meta-unhealthy`**; verdict **INCONCLUSIVE** (3.9.2).
The literal F4 requires every meta-project container running. There are 16 healthy running
containers and one retained `postgres-game-roles` one-shot exited **0**, restart count 0,
OOMKilled false. This is a pre-registration condition problem, not a live-service failure.
No tenant was created, no hold taken, no generator started, no load run executed.

Changed paths (all within this worker's subtask_paths):

- `backend/docs/measurements/2026-12-21-q2-cohost-load.md`: appended sections 4.1-4.5; sections 1-3 preserved.
- `backend/docs/measurements/2026-12-21-q2-cohost-load/`: four Python helpers and this report.
- `backend/loadtest/results/2026-12-21-q2co-8ead4b8/`: 20 evidence files, including summary and audit.

Exact checks (RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie):

| Check / command | Result |
|---|---|
| `python -m py_compile` on `preflight.py`, `preflight-vm.py`, `access-preflight.py`, `finish.py` (local Python 3.14 interpreter) | **4/4** syntax compilations PASS in final invocation |
| JSON parse via `python finish.py audit` | **19/19** JSON files parsed, **0** errors (includes audit itself) |
| Identifier/secret scan via `python finish.py audit` | **20** results files, **4** Python sources and **1** appended record region; **7** patterns, **0** findings |
| `rg -n` scan of results for IPv4/account/resource/host/DNS/private-key patterns | exit **1**, **0** matches (expected no-match exit) |
| Committed pre-registration prefix comparison (`git show 8ead4b86:<record>`) | **1/1** preserved after CRLF/LF normalisation |
| `git diff --check` | exit **0**, **0** findings |
| Meta-container comparison across VM snapshots | **17/17** identities/states/images/StartedAt/restart/OOM fields unchanged |
| CD preflight | **100** latest runs checked, **0** active |
| Temporary SG ingress cleanup | **2** SSH /32 rules added, **2** revoked by ID, **0** remaining in post-revoke describe; **0** UDP rules created |
| Final tenant Docker objects by project label | **0** containers, **0** volumes, **0** networks, **3/3** commands exit 0 |
| Final tenant Docker objects by name prefix | **0** containers, **0** volumes, **0** networks, **3/3** commands exit 0 |
| Generator describe / deploy holds | **1** generator stopped; **2/2** hold paths absent |
| Registered measurement arms | **0/8** mandatory runs executed; **0/1** optional run; **0/2** smokes; **0** valid A, **0** valid B |
| `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath` in archived loadtest | **NOT_RUN**, F4 stop before generator setup |
| `tenant/tenant.sh provision q2co --tier standard` (dry/apply), `start q2co` (dry/apply) | **NOT_RUN**, F4 stop before tenant setup |
| `tenant/tenant.sh stop q2co --apply`, `deprovision q2co --apply`, `purge q2co --waiver q2-cohost-load-test-tenant --apply` | **NOT_RUN**, no tenant created; no claimed purge |
| `server-arm.sh` / `gen-arm.sh` and loadtest commands | **NOT_RUN**, F4 precondition failed; no performance numbers |
| `bash -n` | **NOT_RUN**, no shell file edited |
| `go test`, `dotnet test`, deployment test suites | **NOT_RUN**, task explicitly reserves suites for verify session |

Limitations: no control comparison, co-hosting attribution, per-container CPU/memory, tick,
snapshot or P1-P10 result exists. The two short VM snapshots are not a complete hour of
history. Registry/retired tenant state, provision plan, ports, plugin copy, full tooling,
generator binary/clock, purge plan and smoke were not reached. Initial SSH timeout and the
incomplete attempt2 assessment are retained; the final assessment captures F4 correctly.

Teardown: both optional SSH rules revoked and verified; generator stayed stopped; both hold
paths absent; no session files or tenant env created on the VM; burn-in timer active and
untouched. Burn-in tenant window **NONE** (provision/start/purge timestamps null).

Out-of-scope finding: F4 includes a successful one-shot initializer, so it cannot hold on
the observed otherwise healthy retained compose project. The task lead must resolve that
wording in a new pre-registration before a subsequent run. TIER-SIZING, READINESS documents,
changelogs and issue #566 updates remain the lead's responsibility; no gate may close from
this result. No staged files, commits, merges or pushes were made by this worker.
