PENDING: PR not yet opened, CI not yet run

# Run report - s4-d-newer-schema-warning / server (integration)

Candidate SHA: ee834983a55a8ce60f229fc81963f7dd8c640922   (`git rev-parse HEAD` in the QA tree: ee834983a55a8ce60f229fc81963f7dd8c640922 - equal)
QA agent: claude   Implementers: newer-schema-warning (code, docs)
Tree: C:/Workspaces/UnityIndie/int-schema-warning (integration checkout, branch fix/gameserver/newer-schema-warning)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| newer-schema-warning | boot on a newer schema logs the warning (test) | PASS | `MigratorTests.DatabaseAheadOfBinary_IsAllowed` (real PostgreSQL, not skipped) asserts 2 Warnings: per-version `database has migration 3 (003_latest) which this binary does not contain` and the summary `schema ahead of binary: database at migration 3, binary knows up to 2 (unknown: 3) ...`. Boot wiring: `GameServer/Program.cs:1074-1075` now passes `logger` to `MigrateAsync` and calls `SchemaCompat.Report(logger, ...)` (was the no-logger call that produced the drill's silent boot). `DatabaseMatchesBinary_ReportsVersionsWithoutWarnings` asserts zero warnings on a matching schema |
| newer-schema-warning | /status reports schema ahead (test) | PASS | `SchemaCompatTests.BootState_ReportsStatusJsonAndGauge` (3 cases) serialises `ServerStatus` through `ServerStatusContext` (AOT context) and asserts `schema_ahead`, `schema_db_version`, `schema_binary_version`, and `gameserver.schema_ahead` gauge 0/1 with exactly `map_id` + `game` labels; `NoDatabase_DefaultStatusAndStateAreZero` asserts false/0/0. Boot wiring: `Program.cs:1093` (`metrics.SetSchemaAhead`), `Program.cs:1535` (`status.ApplySchema(schemaState)`) |
| newer-schema-warning | RELEASE-RUNBOOK names the signal | PASS | `backend/docs/RELEASE-RUNBOOK.md` §3 "What the operator sees during a rollback (#605)": both warning strings, `/status` `schema_ahead`/`schema_db_version`/`schema_binary_version`, `gameserver_schema_ahead`; open-items entry struck and marked fixed by #605, drill not re-run stated. Also `gameserver-dotnet/docs/METRICS.md:128,408`, `deploy/docs/MONITORING.md:242` |

## Checks
`run-checks.py --repo server --tier fast` (branch diff paths), final run `server-20261216T070159-624-1f426e26`:
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.gameserver-dotnet/dotnet-build | PASS | exit 0 |
| fast | server.gameserver-dotnet/dotnet-test | PASS | total=3999, passed=3968, failed=0, skipped=31 |
| fast | server.gameserver-dotnet/verify-test-counters | PASS | exit 0 |
| fast | server.bench/dotnet-build, dotnet-test | PASS | shared output of the two above |
| fast | server.integration-test/go-vet-integration | PASS | exit 0 |
| fast | server.db/shell-syntax | PASS | exit 0 |
| fast | server.db/migrator-tests, server.persistence/migrator-tests | PASS | total=16, passed=16, failed=0, skipped=0 |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged |
| extended | aot-publish, integration-e2e | HUMAN_REQUIRED | not approved in this session; CI ci-dotnet runs AOT publish |
| external | ci-dotnet, ci-integration, cd-backup | HUMAN_REQUIRED | CI on the PR (step 4) |

Earlier full runs on the same SHA were not green; recorded here, not hidden:
- `server-20261216T064230-34364-05c9ef5b`: dotnet-test total=3999, passed=3966, failed=2, skipped=31 - `SealedRefusalNamesItselfTests.ProtobufClient_ThatNeverSeals_IsKickedWithAReason` ("the refusal kick was never queued") and `KcpListenerHardeningTests.PeerThatStopsAcknowledging_IsClosedAsADeadLink` ("dead link not reached within 15000ms").
- `server-20261216T065342-34452-3811f8d5`: dotnet-test total=3999, passed=3967, failed=1, skipped=31 - `RedisServerRegistryTests.GameAwareMaintenance_OnlyTouchesSameGameEntries(cuvara, cuvara, True)` (`Assert.InRange` failure).
Each failing test is a wall-clock timing test outside the changed paths (KCP net, Redis registry), failed once and passed in every other run: isolated reruns 3/3 passed for the two KCP tests, and 1/1 for the Redis test (filtered run of 29 tests, 0 failed). Machine is shared with other sessions' builds. Classified as timing flakes under load, not regressions of this change.

## Regressions
- Full GameServer.Tests suite (3999 tests) ran three times; final run 0 failed. Go integration vet passed.

Failing at base: none
Fixed: none

## Edge and failure cases
- Matching schema (db == binary) - `DatabaseMatchesBinary_ReportsVersionsWithoutWarnings`, two consecutive runs - no warning, state (false, 2, 2).
- No game database - `NoDatabase_DefaultStatusAndStateAreZero` and theory case (false, 0, 0) - status false/0/0, gauge 0.
- Gauge reset - theory sets ahead then false - gauge observations 0, 1|0, 0.
- Boot path itself (Program.cs top level) is not run by a test; verified by reading `Program.cs:1059,1074-1075,1093,1535`.

## NOT_RUN
- aot-publish - `run-checks.py --repo server --tier extended --approve aot-publish` - extended, not approved; ServerStatus new properties go through the source-generated JSON context, exercised by the unit test; CI ci-dotnet runs AOT publish.
- integration-e2e - extended, no wire/handshake change.

## Findings
- none

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s4-d-newer-schema-warning.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr)
- Blockers: none
- Note printed by the gate: server: open (report them): aot-publish STALE, ci-dotnet HUMAN_REQUIRED, integration-e2e NOT_RUN, ci-integration HUMAN_REQUIRED
- Commands the gate printed: `git push -u origin fix/gameserver/newer-schema-warning`; `gh pr create --base origin/develop --head fix/gameserver/newer-schema-warning --title 'rpg-mmo-server gameserver: log the newer-schema warning on normal boot (#605)' --body-file <report>`; `gh pr checks <pr> --watch` (run from the integration checkout; `--base develop` used, the branch name `gh` expects)

## PR
- URL: pending
- Title: rpg-mmo-server gameserver: log the newer-schema warning on normal boot (#605)
- Base: develop   Head: fix/gameserver/newer-schema-warning

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | - | - |

Final state: not run - PR not yet opened

## Cost
- Sessions: implementer (code), implementer (docs), reviewer, task QA, integrator (this session)
- Models: integrator claude-opus-5-5; others per pipeline model records
- Tokens: not recorded

VERDICT: PASS
