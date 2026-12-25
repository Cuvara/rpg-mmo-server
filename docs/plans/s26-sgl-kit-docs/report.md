PASS: https://github.com/Cuvara/rpg-mmo-server/pull/669, CI green (19 of 19 checks pass on bbfc859f)

# Run report - s26-sgl-kit-docs / server (integration)

Candidate SHA: f6c1e97719f94c7352749121c34240ecd52766b1   (`git rev-parse HEAD` in the QA tree: f6c1e97719f94c7352749121c34240ecd52766b1 - equal)
QA agent: claude   Implementers: sgl-template-vectors: claude, pkg-compat-docs: claude
Tree: integration worktree of rpg-mmo-server, branch fix/sgl/s26-sgl-kit-docs

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| sgl-template-vectors | template exports and passes for sgl-v0.14.0 | PASS | `export_test.sh`: 54 passed, 0 failed (customer `dotnet-test` Passed=304 Failed=0). Extra run: the HEAD template with the package from tag `sgl-v0.14.0` (version 0.14.0) passed 304 tests and failed 0, with 1 skipped. Control: the export of `--ref sgl-v0.14.0` fails `VectorCoverageTests.EveryShippedVectorFileHasAReplay` (Failed 1, Passed 255) |
| sgl-template-vectors | Shared.GameLogic version bumped to 0.14.1 with CHANGELOG [0.14.1] so the merge is tag-ready | PASS | `Shared.GameLogic/package.json` `"version": "0.14.1"`; `SglIdentity.Version` `0.14.1`; `Shared.GameLogic/CHANGELOG.md` `## [0.14.1] - 2026-12-25`; `GameManifest.CompiledSharedGameLogicVersion` `0.14.1` (guard `GameManifestTests.CompiledVersionMatchesPackage` inside dotnet-test, 0 failed). Diff `sgl-v0.14.0..HEAD` in Shared.GameLogic: CHANGELOG.md, SglIdentity.cs, package.json only. `release_asset_test.sh`: 15 passed, 0 failed. No tag was created |
| pkg-compat-docs | matrix names Netcode v0.57.1 and current client pins | PASS | `backend/docs/PACKAGE-COMPATIBILITY.md` Current row: netcode `v0.57.1`, dots `v0.35.1`, uitoolkit `v0.12.0`, `sgl-v0.14.0`, client `3ea529d`. Cross-checked against the remotes: client `origin/develop` = `3ea529d` and its `Packages/manifest.json` pins exactly these four refs; Netcode `v0.57.1^{commit}` = `54a076d`, `package.json` 0.57.1; `v0.57.1..10c4407` = 6 commits; Netcode `v0.57.1` CI pins dots `v0.35.1` and `sgl-v0.12.0`; UnityDots `origin/main` = `a02b129` (`v0.35.1` + 9) and its CI pins netcode `v0.57.0`; UIToolkit `v0.14.1..fbf868c` = 9 commits |

## Checks
`run-checks.py --repo server --paths <16 changed files> --tier fast`:
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.shared-gamelogic/check-metas | PASS | exit 0 |
| fast | server.shared-gamelogic/sgl-determinism | PASS | exit 0 |
| fast | server.gameserver-dotnet/dotnet-build | PASS | exit 0 |
| fast | server.gameserver-dotnet/dotnet-test | PASS | total=4737, passed=4548, failed=0, skipped=189 |
| fast | server.gameserver-dotnet/verify-test-counters | PASS | exit 0 |
| fast | server.bench/dotnet-build | PASS | shared output with gameserver-dotnet |
| fast | server.bench/dotnet-test | PASS | shared output (4548 passed, 0 failed) |
| fast | server.integration-test/go-vet-integration | PASS | exit 0 |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged |
| extended | golden-regen, aot-publish, integration-e2e | HUMAN_REQUIRED | not approved; no vector, wire or csproj change |
| external | client-sgl-pin, ci-dotnet, ci-integration | HUMAN_REQUIRED | CI on the PR; client pin after a person tags sgl-v0.14.1 |
| plan | exported template test suite incl. vector-coverage check | PASS | `tools/sgl-template/tests/export_test.sh`: 54 passed, 0 failed, 1 NOT_RUN (golden-client-replay, Unity) |
| plan | release asset | PASS | `tools/sgl-template/tests/release_asset_test.sh`: 15 passed, 0 failed |
| plan | pkg-compat-docs markdown only | PASS | diff is `backend/docs/PACKAGE-COMPATIBILITY.md` only for that task; facts checked by hand (see above) |

No Unity test run; the `unity-test` resource was not needed.

## Regressions
- Full gameserver-dotnet solution (4548 passed, 0 failed) and go vet in integration_test ran outside the owned paths.

Failing at base: exported template suite at `sgl-v0.14.0` (VectorCoverageTests, the defect this plan fixes)
Fixed: exported template suite VectorCoverageTests

## Edge and failure cases
- HEAD template with the unchanged `sgl-v0.14.0` package. Exported HEAD, replaced the package with `git archive sgl-v0.14.0`, then ran the customer tests: 304 passed, 0 failed.
- Template at the base tag. `export.sh --ref sgl-v0.14.0` and the customer tests: 1 failed (`EveryShippedVectorFileHasAReplay`), which reproduces the original defect.
- Moved package path, drift detection, stale identity, refusal cases: export_test.sh covers these, all PASS.
- `SglIdentity.Id` is unchanged although `SglIdentity.cs` changed. This is expected: `sgl-identity.py --check` passes in export_test, and the identity hash excludes the identity file.

## NOT_RUN
- golden-client-replay - Unity EditMode replay of regenerated vectors - human step (Unity Editor); not affected by this change (no vector change)
- client-sgl-pin - client CI after `sgl-v0.14.1` is tagged - tag is a human gate

## Findings
- none

## Gate
Command: `factory-pipeline.py gate s26-sgl-kit-docs.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr)
- Blockers: none
- Notes: open checks golden-regen STALE, aot-publish STALE, integration-e2e STALE (extended, not approved), client-sgl-pin, ci-dotnet, ci-integration HUMAN_REQUIRED (external); both tasks verified SAME_MODEL (Codex unavailable)
- Commands the gate printed: `git push -u origin fix/sgl/s26-sgl-kit-docs`, `gh pr create --base develop --head fix/sgl/s26-sgl-kit-docs --title 'SGL template kit vector coverage + package compatibility docs'`, `gh pr checks <pr> --watch`

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/669
- Title: SGL template kit vector coverage + package compatibility docs
- Base: develop   Head: fix/sgl/s26-sgl-kit-docs

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| Publish AOT | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795707918/job/160131110563 |
| Build gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708043/job/160130304444 |
| Build smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708043/job/160130304482 |
| Integration tests / backend/integration_test | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708043/job/160128239422 |
| Test smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708043/job/160127685169 |
| Test verify probe / backend/deploy/k8s/verify/probe | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708043/job/160127685020 |
| Test loadtest / backend/loadtest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708043/job/160127685089 |
| Test nakama / backend/nakama | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708043/job/160127685155 |
| Test gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708043/job/160127685105 |
| Test deploy shell scripts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708043/job/160127121118 |
| Test shared / backend/shared | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708043/job/160127121123 |
| Proto bindings up to date | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708043/job/160127121140 |
| Test deploy contracts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708043/job/160127120851 |
| Shared.GameLogic changes are covered by a version bump | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708019/job/160127120466 |
| Shared.GameLogic files all have .meta | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708019/job/160127120770 |
| SglIdentity.cs is fresh | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795708018/job/160127120059 |
| Test & Build | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795707918/job/160127120070 |
| PostgreSQL and Redis restore rehearsal | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795707957/job/160127120115 |
| SglIdentity.cs is fresh | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51795697900/job/160127085349 |

Final state: green - all 19 checks pass on bbfc859f. Not merged: merging develop deploys to the shared VM, so the parent decides.

## Release
- Shared.GameLogic is tag-ready at 0.14.1 (READY_TO_TAG `sgl-v0.14.1` after merge). The tag and the client pin move stay human gates.
- Merging develop deploys to the shared VM via cd.yml: ask the parent before merging.

## Cost
- Sessions: 3+ (task leads for sgl-template-vectors and pkg-compat-docs, their verify sessions, integrator)
- Models: claude-opus-5-5 for all steps (Codex off)
- Tokens: not recorded

VERDICT: PASS
