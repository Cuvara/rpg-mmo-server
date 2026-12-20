# alloc-reserve-fix task lead handoff 1 (2026-12-16)

Branch fix/gateway/alloc-reserve-count-alloc-reserve-fix, task worktree
C:/Workspaces/UnityIndie/fix-gateway-alloc-reserve-count-alloc-reserve-fix.
Orca run of this task lead: run_10750933fdff. Run lead: run:run_0e6af5fc4cc9.
Handoff reason: lead context near the handoff threshold (174k / 200k).

## Design
docs/plans/alloc-reserve-fix/DESIGN.md. The game server publishes servers:admitted:{game}:{server_id}
(the users in its connection table) atomically with player_count (publish_admissions.lua, canonical
copy backend/shared/storage/redisstore/testdata/, byte-equal C# constant). The gateway reserve Lua
reads player_count from servers:id:<id> (max with the ARGV value) and counts only live
reservations whose user is not admitted. The run lead approved the key and the owned-path extension
(msg_a055ef941c0c).

## Subtasks and commits
| Subtask | Commit | Notes |
|---|---|---|
| plan | 10d30206 | design + subplan |
| go-reserve | 0f6551c9 | reserve rule + Go twin + unit tests; lead ran go vet/test -race shared+gateway: all ok |
| cs-publish | ee545eb2 | C# publisher; worker full dotnet test 3978 P / 2 F (Postgres timeout, AtomicAdmissionTests; both pass isolated) / 31 S |
| e2e | 0642bc44 | TestAllocationAdmissions_RealGameServer; worker: integration 89 PASS / 0 SKIP |
| verify 1 | 0642bc44 | review FAIL (alloc: prefix single-writer, stale docs), QA NOT_RUN; recorded |
| plan update | (commit before fix-1) | fix-1 subtask, key rename in DESIGN.md |
| fix-1 | 406b0250 | servers:admitted rename, deregister cleanup, register/publish under one lock, scan-safety tests, docs, TEAM.md, ci-dotnet filter. Worker: shared 1143 pass, gateway 805 pass / 1 skip, integration 89 PASS / 0 SKIP, dotnet 3989 P / 1 F (KCP, passes isolated) / 31 S. Report docs/plans/alloc-reserve-fix/IMPLEMENTATION-FIX-1.md |

## Open sessions
- verify 2 on 406b0250: dispatch ctx_2eedb3f8dd94 (claude opus high). Record its verdict with
  `verdict --phase verify` (fix round 1 already used; a FAIL now leads to step fix-2), then release it.

## Next steps
1. Verify 2 verdict. On PASS: `sync <plan> --task alloc-reserve-fix --send`.
2. VM rerun (acceptance 3-5; gates load-run/shared-infra are in the plan): on the cloud test VM, under
   the deploy hold (/var/lib/rpg-deploy-control/deploy-hold, task=alloc-reserve-fix, expiry <= run +
   margin, renew per cell), build/run images from this branch HEAD (gateway + gameserver-dotnet), and
   rerun the unchanged #612 method of backend/docs/measurements/2026-12-16-alloc-g6.md sections 2-3:
   100-player ramp, churn (750ms), two-gateway cell; run ids, joined counts (expect 100/100), auth
   p50/p95/p99 vs the PR #606 baseline. Plan section committed before timing. New record
   backend/docs/measurements/<date>-alloc-reserve-fix-g6.md, evidence under
   backend/loadtest/results/; update backend/docs/READINESS-GATES.md G6. Restore VM (defaults,
   compose hash, images back to develop CD images), clear the hold, stop the generator.
   Load rpg-factory:measure for this leg; dispatch it as a subtask (placement shared, paths
   backend/docs/measurements/, backend/loadtest/, backend/docs/READINESS-GATES.md).
3. Lead report (+ "Closes #612" for the PR body), then `integrate`.

## Known out-of-scope notes
- AtomicAdmissionTests / PostgresEconomyPersistence / a KCP test failed once each in full C# runs and
  passed isolated; not caused by this change as far as checked, but not root-caused.
- MemoryAllocationCoordinator keeps the old rule (no game server writes into it).
