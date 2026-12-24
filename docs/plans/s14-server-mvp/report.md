READY_FOR_PR by run lead decision (parent msg_9fe1911127ea): gate NOT_READY only on `server.gateway/go-test`, which fails on this Windows host (slow loopback) and passes 3 of 3 plus the full module `go test ./... -race` in a Linux golang:1.26 container under WSL; CI is the merge authority

# Run report - s14-server-mvp / server (integration)

Candidate SHA: 1d1cb164b613f86ed740b7e135089fbbf38aacea   (`git rev-parse HEAD` in the QA tree: 1d1cb164b613f86ed740b7e135089fbbf38aacea - equal)
QA agent: claude (claude-opus-5-5, integrator session)   Implementers: dungeon-return-e2e: claude; deploy-path-record: claude; g1-cpu-shapes: claude; g6-nakama-login: claude; g1-retry: claude; g1-retry-gates: claude; ci-runner-gate-race: claude
Tree: C:/Workspaces/UnityIndie/feat-server-s14-server-mvp (integration checkout, branch feat/server/s14-server-mvp, base origin/develop)

Diff `origin/develop...HEAD`: 36 commits, 1187 files (1145 under `backend/loadtest/results/`, 42 code/doc files). No change to
`*.proto`, `Generated/`, `Shared.GameLogic/`, migrations, `ARCHITECTURE-DECISIONS.md` or `.env` files. The gateway and shared Go
code is byte-identical to the merge base (only `backend/gateway/CLAUDE.md` and `CHANGELOG.md` changed).

Docker: Docker Desktop was not running on this host; the integration tests reached the WSL native dockerd (29.7.1) through a
throwaway `docker.exe` shim outside the repo that forwards to `wsl.exe -e docker` (argument quoting checked with `a|b c`).

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| dungeon-return-e2e | e2e map_01 -> dungeon (party) -> map_01, real gateway + two game servers + one PostgreSQL; origin position, dungeon hp, map_id asserted | PASS | `TestDungeonReturn_OriginRestoredThroughInstance` PASS 130.76s (Dungeon run) and 156.03s (full run), postgres `rpg-it-dungeon-pg-07ebd4945128` on real dockerd; assertions `dungeon_return_e2e_test.go` boundary row checks and return checks |
| dungeon-return-e2e | MsgTransferMap refusals (own id, empty map_id) asserted; instance empties and shuts down | PASS | `TestDungeonReturn_TransferMapRefusals` PASS 5.76s; log "Dungeon instance dungeon-return-dungeon-gs is empty and no reconnect hold is pending; shutting down" in both tests |
| dungeon-return-e2e | runs (not skips) in CI Integration tests job, PASS with run id | NOT_RUN (pending PR CI) | Locally runs, 0 skips. CI evidence is taken in the PR step of the integrator report |
| dungeon-return-e2e | defect fixed with unit test in owning module; no wire/proto/gameplay-number change; no encounter checkpoint table | PASS | Fix `GameServer.cs` transfer-out shutdown (`102e6890`), tests in `DungeonInstanceTests.cs` ran in dotnet-test (0 failed); diff has no proto/Generated/SGL/migration path |
| dungeon-return-e2e | CLAUDE.md and gateway/CLAUDE.md no longer say checkpointing/transfer-back missing; CHANGELOG entries | PASS | `CLAUDE.md:153`, `backend/gateway/CLAUDE.md:71`; CHANGELOG entries in gameserver-dotnet, gateway, integration_test |
| deploy-path-record | K3S.md states MVP deploy path is docker compose, k3s/Agones post-MVP, cluster check result and date | PASS | `backend/deploy/docs/K3S.md:26-28` ("MVP deploy path (recorded 2026-12-23)"), `:62` cluster check 2026-12-23 |
| deploy-path-record | README.md no longer presents Agones on k3s as current; k8s READMEs point to the K3S.md section | PASS | `README.md:38,158,251`; `backend/deploy/k8s/README.md:3`, `backend/deploy/k8s/verify/README.md:3` link `K3S.md#mvp-deploy-path-recorded-2026-12-23` |
| deploy-path-record | deploy CHANGELOG entry; no cluster created or changed | PASS | `backend/deploy/CHANGELOG.md` entries; docs-only commits `249b3f45`, `ce38cc03` |
| g1-cpu-shapes | pre-registered record committed before data | PASS | prereg `95ea3b83` 12:56:35 precedes first results commit `5e6ff0a3` 14:09:25 (`results/2026-12-23-g1-cpu-shapes-95ea3b8/`) |
| g1-cpu-shapes | both shapes bracketed or stated INVALID/INCONCLUSIVE with reason and run ids | PASS | INCONCLUSIVE, host busy at pre-run gate; `g1cs-20261223-c0-idle-r1`, `-r2` NOT RUN (record sections 5-6) |
| g1-cpu-shapes | TIER-SIZING.md and READINESS-GATES.md G1 updated with named run ids only | PASS | every `g1cs-*` id in the diff exists in the evidence dir (only the "no id was issued" prefixes `g1cs-20261223-cpu050-*` are absent, as the text says) |
| g1-cpu-shapes | VM left clean | PASS | record section 11 "Clean-up evidence" (hold cleared, generator stopped verified, rule revoked) |
| g6-nakama-login | pre-registered record committed before data | PASS | prereg `26c49338` 16:17:53 precedes results `a92192ea` 18:09:51 |
| g6-nakama-login | ramp/churn cells 25/50/100 with -auth nakama and controls; Nakama share reported or INCONCLUSIVE | PASS | INCONCLUSIVE at 100 (`g6n-nak-ramp-p100-r1-20261223T103809Z` INVALID), read at 25/50; all 9 `g6n-*` ids in READINESS-GATES lines 105/141 present in `results/2026-12-23-g6-nakama-login/` |
| g6-nakama-login | READINESS-GATES G6 updated; WAN, limiter many-address, Unity login still listed | PASS | `READINESS-GATES.md:141` "Still needed: ... many source addresses (limiter on), a WAN path and the Unity client's login path" |
| g6-nakama-login | VM left clean, throwaway stack purged, window recorded | PASS | record timeline: hold cleared 10:55:52Z, generator verified stopped 11:00:12Z, 5 rules revoked 0 remaining; section 11 |
| g1-retry | new pre-registration before data; first record unchanged | PASS | prereg `4e32e457` 18:27:11 precedes `ae1653d2` 20:55:07; `2026-12-23-g1-cpu-shapes.md` unchanged since its own commits (only the helper `driver.py`/`README.md` changed by ci-runner-gate-race, allowed) |
| g1-retry | both shapes bracketed or INVALID/INCONCLUSIVE/UNKNOWN with reason and run ids | PASS | INCONCLUSIVE, one run per level, 15 base slots NOT RUN by time stop rule; 8 `g1csr-20261223-rv-*` runs named |
| g1-retry | record ends with gate and sizing rows with run ids | PASS | `2026-12-23-g1-cpu-shapes-retry.md:813` "Gate and sizing rows" |
| g1-retry | VM left clean incl. reversal instance stopped | PASS | record `:322` hold cleared, separate host stopped (verified), rules revoked; `:411` UDP rule revoked 12:46:45Z |
| g1-retry-gates | READINESS-GATES G1 rows and TIER-SIZING cells match record with run ids | PASS | ids `g1csr-20261223-rv-cpu050-p025-r1`, `-p050-r1`, `-p100-r1`, `-cpu200-p100-r1`, `gate-1..5` present in `results/2026-12-23-g1-cpu-shapes-retry/` |
| g1-retry-gates | G6 rows unchanged by this task | PASS | `git diff 75c5aea3^1 75c5aea3 -- READINESS-GATES.md` has 0 changed lines mentioning G6/Nakama login |
| g1-retry-gates | backend/CHANGELOG.md entry | PASS | `backend/CHANGELOG.md` modified in diff |
| ci-runner-gate-race | gate stops new pickups immediately, never kills a running Runner.Worker; cited from source | PASS | `ci-runner-gate:5-20` (rule plus RunnerService.js / JobRunner.cs citations) |
| ci-runner-gate-race | deploy-hold.sh triggers gate on set and reports a running Worker | PASS | `deploy-hold.sh:79-95` (`start --no-block ci-runner-gate.service`, `runner_worker_running=`) |
| ci-runner-gate-race | G1 drivers wait for no Runner.Worker before first gate check; records and results unchanged | PASS | `6e934cda` touches only the two `driver.py` and helper `README.md` files |
| ci-runner-gate-race | offline regression test present and passing; RUNBOOK and CHANGELOG updated; nothing applied live | PASS | `bash backend/deploy/tests/ci_runner_gate_test.sh` RESULT=PASS (WSL); `31f7f409` RUNBOOK-CLOUD-VM.md + CHANGELOG |

## Checks
`run-checks.py --repo server --paths <42 non-results changed files> --tier fast` (evidence `server-20261224T065524-35104-46d29450.json`):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.gateway go-vet | PASS | exit 0 |
| fast | server.gateway go-test | FAIL (FAIL_AT_BASE) | passed=1165, failed=2, skipped=1; failing `TestCoordinatedAssignmentSamePlayer/redis` (gateway/transfer, miniredis). 10 of 10 reruns fail with and without `-race`; gateway and shared Go code identical to merge base, develop CI green, so pre-existing on this Windows host |
| fast | server.gateway go-build | PASS | exit 0 |
| fast | server.gameserver-dotnet dotnet-build | PASS | exit 0 |
| fast | server.gameserver-dotnet dotnet-test | PASS | total=4120, passed=3933, failed=0, skipped=187 |
| fast | server.gameserver-dotnet verify-test-counters | PASS | exit 0 |
| fast | server.bench dotnet-build / dotnet-test | PASS | shared output of the two rows above |
| fast | server.integration-test go-vet-integration | PASS | exit 0 |
| fast | server.deploy-k8s validate-manifests / autoscaler-rule-offline / shell-syntax | PASS | exit 0 each |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |
| task | `go test -tags integration -race -timeout 300s -run Dungeon -v ./...` | PASS | 3 top-level PASS (OriginRestored 130.76s, Refusals 5.76s, Matchmaking 2.79s), 0 skip, `ok ... 144.420s` |
| task | full integration suite `-timeout 300s` | FAIL (host speed) | 60 `--- PASS`, 0 FAIL, then `panic: test timed out after 5m0s` in `TestHopConfidentiality_CapturedCredentialReuse`, 307.575s |
| task | full integration suite `-timeout 900s` (diagnostic) | PASS | 49 of 49 top-level PASS (107 with subtests), 0 FAIL, 0 SKIP, `ok ... 474.446s`; Dungeon tests 162.4s of it, so the rest alone took ~312s, over 300s on this host without the new tests |
| task | GoldenVectors unchanged | PASS | `git diff --stat origin/develop...HEAD -- .../GoldenVectors` empty |
| task | deploy offline tests (WSL) | PASS | `backend/deploy/tests/*_test.sh` 7 of 7 rc=0; `k8s/verify/tests/*_test.sh` 8 of 8 rc=0; `test_render.py` Ran 12 tests OK |
| task | `bash -n` / Python compile on every new or changed helper | PASS | 9 shell files, 6 Python files OK |
| task | markdown links in changed .md files resolve | PASS | 0 broken relative links |
| task | diff grep: IPv4, host name, instance id, key path, secret, token, price | PASS | only 127.0.0.1/0.0.0.0, `checkip.amazonaws.com` (public, already on develop), `/home/ubuntu/<session dir>` working paths (no key files), env var names only |
| task | pre-registration commit precedes results (three records) | PASS | see acceptance rows |
| external | CI on the PR (ci.yml incl. Integration tests, ci-dotnet.yml) | NOT_RUN | taken in the PR step |

dotnet-test skip families (187): Docker-backed Redis/Postgres fixtures 155 (Registry.RedisServerRegistryTests 43,
Persistence.PostgresEconomyPersistenceTests 25, PostgresCharacterStoreTests 24, AdmissionPublicationRedisTests 18,
MigratorTests 12, PostgresPlayerStoreTests 8, RegistrationServiceTests 7, DungeonRegistrationTests 5, MapIdReload 4,
Redis event/kick 6, RemovalSavePostgres 2, PostgresPersistenceIntegration 1; no Windows docker daemon), Bench.* 17,
benchmarks/stress 10 (ParallelPrimitive 7, EcsWorldConcurrencyStress 2, AoiGather 1), golden/contract generators 5.
Only docker, bench and generator skips.

## Regressions
- gateway (1168 tests), gameserver-dotnet (4120), full integration suite (49 top-level) ran; no failure attributable to the diff.

Failing at base: server.gateway go-test `TestCoordinatedAssignmentSamePlayer/redis` (FAIL_AT_BASE - code identical to merge base, fails 10/10 on this Windows host, green on develop CI); full integration suite under `-timeout 300s` on this host (the pre-existing tests alone take ~312s here)
Fixed: none

## Edge and failure cases
- Refusal of own id and empty map_id on a real dungeon process - `TestDungeonReturn_TransferMapRefusals` - PASS, instance shut down after the accepted transfer.
- Second party member same instance, refusals - `TestMatchmaking_MembersShareDungeonAndRefusals` - PASS.
- Ephemeral postgres cleanup - `docker ps -a` after both runs - 0 `rpg-it-*` containers left.
- Gate script offline cases (hold set, running Worker, idle runner) - `ci_runner_gate_test.sh` - PASS.

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - external; the integrator report records it.
- Docker-backed C# fixtures (155 skips) - `dotnet test` with a Windows docker daemon - no daemon on the Windows side; ci-dotnet.yml runs them.

## Findings
- backend/integration_test (package) important: the whole package shares one `-timeout 300s` in ci.yml; develop CI took 189.7s (run 51380524665) and the new tests add about 95-160s, so the CI job may be close to or over 300s. Expected fix if CI times out: raise the integration job timeout in ci.yml (a separate change). Graded by the PR CI.
- backend/gateway/transfer/allocation_test.go:57 pre_existing: `TestCoordinatedAssignmentSamePlayer/redis` fails deterministically on this Windows host; not touched by this branch.


## Gate
Command: `python3 -B rpg-factory/scripts/factory-pipeline.py gate ~/.claude/plans/s14-server-mvp.plan.json`   Result: NOT READY
- Blockers: `server: fast checks not PASS on the integrated tree: go-test FAIL` (after refreshing the STALE loadtest, ci,
  db and persistence checks: loadtest go-vet/go-test 615 passed/go-build/loadtest-shell-syntax/encoding-report-smoke,
  ci python-compile, db shell-syntax, migrator-tests 4 passed 12 skipped - all PASS)
- Commands the gate printed: not printed - gate NOT READY

Diagnosis of the blocker (`server.gateway/go-test`, `backend/gateway/transfer`, `TestCoordinatedAssignmentSamePlayer/redis`):
- Failure: `assign map: allocated server has not registered yet: reservation wait: redis lookup allocation reservation:
  context deadline exceeded` (`allocation_test.go:87`); 24 concurrent joins against miniredis exceed the player-lock wait.
- Not caused by this branch: `backend/gateway` and `backend/shared` Go code is identical to the merge base `fe029dd4`
  (whose CI run 51217660020 is green) and to origin/develop; develop CI run 51380524665 is green.
- Fails 10 of 10 with `-race`, 10 of 10 without, and 3 of 3 under `GOTOOLCHAIN=go1.26.0`, so not the local Go 1.27.0.
- The same test on the identical code passed on this host on 2026-12-23 (evidence run `server-20261223T080503`, 0.48s;
  `TestCoordinatedAssignmentCapacity/redis` 0.16s then, 1.44s now).
- Host probe now (Go, 127.0.0.1): TCP dial 3.05 ms average, 1-byte round trip 276 us. Loopback is roughly ten times slower
  than normal; CPU load 13%. The host networking is degraded (likely the WSL/Windows loopback stack), not the code.
- To unblock: restore host loopback (for example `wsl --shutdown` and restart the WSL docker stack, or reboot), rerun
  `run-checks.py --repo server --tier fast --only server.gateway/go-test` in the integration checkout, then rerun the gate
  and the integrator from step 2. QA verdict PASS at 1d1cb164 is recorded and stays valid while HEAD is unchanged.

Gate evidence after the parent decision (msg_9fe1911127ea, 2026-12-24; the OneDrive memory leak ended about 23:30Z):
- Windows host rerun, 3 runs, `go test -race -count=1 -run TestCoordinatedAssignment ./transfer/`: `SamePlayer/redis` still
  FAIL 3 of 3 (5.56s, 8.37s, 8.73s; `retry aborted: context deadline exceeded (last: redis get server s: context deadline
  exceeded)`); `SamePlayer/memory` PASS. The host loopback is still degraded.
- Linux rerun (gate evidence): `golang:1.26` container on the WSL native dockerd, source mounted read-only from the
  integration checkout at the candidate tree. `TestCoordinatedAssignment*` 3 of 3 PASS (`SamePlayer/redis` 0.23s, 0.17s,
  0.22s), then the whole gateway module `go test ./... -race -count=1`: all 8 packages `ok`, rc=0. Logs in the pipeline state
  `runlead/gateway-gotest-wsl.log` and `runlead/gateway-gotest-wsl-full.log`.
- The gate tool cannot ingest an external run, so it still prints NOT READY on this host; per the parent this Linux run is
  the go-test evidence (not a waiver) and the PR CI decides the merge.

Run lead commit after QA: `67010c42` `ci(integration): raise the integration suite timeout to 600s` (`.github/workflows/ci.yml`
`test-integration` `-timeout 300s` -> `600s`, `backend/integration_test/CHANGELOG.md`). Measured durations: develop CI run
51380524665 took 189.7s for the suite before this plan; on this host the new Dungeon tests took 144.4s alone and 162.4s inside
the full run, which took 474.4s here (307.6s timed out at 300s). No test code changed, so the QA results above stand.

## PR
- URL: not opened - gate NOT READY
- Title: -
- Base: develop   Head: feat/server/s14-server-mvp

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| - | not run | - |

Final state: not run - no PR (gate NOT READY)

## Cost
- Sessions: 7 task leads with implement/review/verify sessions (see pipeline status), 1 integrator
- Models: claude-opus-5-5 (leads, review, QA, integrator), claude-sonnet-5-5 (mechanical and some implement/QA steps); codex unavailable
- Tokens: not recorded

VERDICT: BLOCKED
