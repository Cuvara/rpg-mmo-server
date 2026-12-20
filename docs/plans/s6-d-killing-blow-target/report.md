PENDING: PR and CI not yet recorded

# Run report - s6-d-killing-blow-target / server (integration)

Candidate SHA: e77584ee3aee6f85fd5dbbc48b4796404add2dc5   (`git rev-parse HEAD` in the QA tree: e77584ee3aee6f85fd5dbbc48b4796404add2dc5 - equal)
QA agent: claude (claude-opus-5-5)   Implementers: kb-target/fix: codex gpt-6.1-sol, kb-target/docs: claude-sonnet-5-5
Tree: C:/Workspaces/UnityIndie/int-kb-target (integration checkout, branch fix/gameserver/killing-blow-target)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| kb-target | failing test first, then fix: killing-blow events carry target and source ids on Protobuf | PASS | Base `1156784a` tree plus `GameServer.Tests/Snapshot/KillingBlowEventTests.cs` from HEAD, `dotnet test GameServer.Tests --filter FullyQualifiedName~KillingBlowEventTests`: `Failed: 3, Passed: 2, Total: 5` (failed: `KillingBlow_UnbudgetedDelta_RetainsRemovedVictimAndSourceHandles`, `KillingBlow_BudgetedDelta_RetainsRemovedVictimAndSourceHandles`, `KillingBlow_JsonDelta_RetainsRemovedParticipantIds`; the 2 passing are guard tests for hidden/cleared participants). At HEAD the same 5 pass inside the full suite (0 failed). Fix: `GameServer/Snapshot/SnapshotDeltaState.cs` records removed participants at both removal sites (unbudgeted and budgeted) and `IsKnown` falls back to them. |
| kb-target | wire format unchanged | PASS | `git diff --name-only 1156784a..HEAD` touches 4 files only (CHANGELOG.md, KillingBlowEventTests.cs, SnapshotDeltaState.cs, docs/API.md); no `wire.proto`, generated wire code or protocol version change. Only field values (`source`/`target` handle, `source_id`/`target_id`) change for removed participants. |
| kb-target | dotnet test green; no new hot-path allocations | PASS | dotnet-test: total=4026, passed=3842, failed=0, skipped=184. `SnapshotAllocationTests.DeltaEncodeAndFrameWrite_AllocateNothingAfterWarmup` passes. Code review: `_removedParticipants` is a reused `List<RemovedParticipant>` (readonly struct holding an existing id string reference), cleared per encode at `SnapshotDeltaState.cs:1182`; growth is amortized, no per-tick allocation after warmup. Note: the allocation test world has no despawns, so the removal path's zero-allocation claim rests on code review, not measurement. |

## Checks
`run-checks.py --repo server --repo-path C:/Workspaces/UnityIndie/int-kb-target --paths <4 changed files> --tier fast`
(evidence: C:\Users\duycu\.local\state\rpg-factory\evidence\ee8bb0b032b6\runs\server-20261217T100438-42104-69c80c2d.json)
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.gameserver-dotnet/dotnet-build | PASS | exit 0 (64.2 s) |
| fast | server.gameserver-dotnet/dotnet-test | PASS | total=4026, passed=3842, failed=0, skipped=184, discovered=4026 (445.5 s) |
| fast | server.gameserver-dotnet/verify-test-counters | PASS | exit 0 |
| fast | server.bench/dotnet-build | PASS | shared output with gameserver-dotnet build |
| fast | server.bench/dotnet-test | PASS | shared output with gameserver-dotnet test |
| fast | server.integration-test/go-vet-integration | PASS | exit 0 |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged |
| extended | server.gameserver-dotnet/aot-publish | HUMAN_REQUIRED | not approved; no new types needing reflection, CI runs AOT publish |
| extended | server.integration-test/integration-e2e | HUMAN_REQUIRED | not approved; wire format unchanged, CI runs integration |
| external | server.gameserver-dotnet/ci-dotnet | HUMAN_REQUIRED | runs on the PR |
| external | server.integration-test/ci-integration | HUMAN_REQUIRED | runs on the PR |

## Regressions
- Full gameserver-dotnet suite (includes bench project via shared command): 3842 passed, 0 failed, 184 skipped of 4026.
- go vet on integration_test: exit 0.

Failing at base: none
Fixed: none (no listed known_failing check)

## Edge and failure cases
- Killing blow, unbudgeted delta (Protobuf) - `KillingBlow_UnbudgetedDelta_RetainsRemovedVictimAndSourceHandles` - PASS; fails at base.
- Killing blow, budgeted delta (`MaxSnapshotBytes = 4096`, second removal site) - `KillingBlow_BudgetedDelta_RetainsRemovedVictimAndSourceHandles` - PASS; fails at base.
- Killing blow on JSON (ids, handles 0) - `KillingBlow_JsonDelta_RetainsRemovedParticipantIds` - PASS; fails at base.
- Participant never sent to this observer stays hidden (`0` / empty id) - `EventForNeverSentParticipant_RemainsHidden` - PASS.
- Removed-participant fallback does not leak into the next tick - `RemovedParticipantFallback_IsClearedBeforeNextTick` - PASS.
- Keyframe: participant reported as `0` (documented in docs/API.md) - code review only; keyframes reset the handle table and carry no removals.

## NOT_RUN
- aot-publish - `run-checks.py ... --approve aot-publish` - extended, not approved; covered by ci-dotnet on the PR.
- integration-e2e - `run-checks.py ... --approve integration-e2e` - extended, not approved; covered by ci-integration on the PR.

## Findings
- backend/gameserver-dotnet/GameServer/Snapshot/SnapshotDeltaState.cs:1114 nit `ContainsKey` then indexer is a double lookup; `TryGetValue` would do one. Not blocking.
- backend/gameserver-dotnet/GameServer.Tests/Snapshot/SnapshotAllocationTests.cs nit allocation test world never despawns, so the new removal path is not measured for allocations. Not blocking.

QA verdict recorded: `factory-pipeline.py verdict ... --task integration:server --phase qa --sha e77584ee3a --by claude --state PASS` (integration_server__qa.json).

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s6-d-killing-blow-target.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none. Notes: `aot-publish STALE`, `integration-e2e STALE`, `ci-dotnet HUMAN_REQUIRED`, `ci-integration HUMAN_REQUIRED` (graded under CI below); `kb-target: subtask docs SAME_MODEL (single verify)`.
- Commands the gate printed: `git push -u origin fix/gameserver/killing-blow-target`; `gh pr create --base origin/develop --head fix/gameserver/killing-blow-target --title 'rpg-mmo-server: killing-blow damage events carry target=0 on Protobuf (#624)' --body-file <report>`; `gh pr checks <pr> --watch`. The PR is opened with `--base develop` (the branch name; `origin/develop` is the remote-tracking ref).

## PR
- URL: PR_URL_PLACEHOLDER
- Title: rpg-mmo-server: killing-blow damage events carry target=0 on Protobuf (#624)
- Base: develop   Head: fix/gameserver/killing-blow-target

## CI
Command: `gh pr checks <pr> --watch`

CI_TABLE_PLACEHOLDER

## Cost
- Sessions: task lead kb-target, implementer fix (codex), implementer docs (claude), review and QA verify (claude), integrator (claude)
- Models: fix codex gpt-6.1-sol (medium); docs claude-sonnet-5-5 (medium); review/QA claude; integrator claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
