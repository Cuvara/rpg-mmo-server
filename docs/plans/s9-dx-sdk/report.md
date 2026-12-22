PASS: https://github.com/Cuvara/rpg-mmo-server/pull/648, CI green (16/16 checks pass at dfff37c7)

# Run report - s9-dx-sdk / server (integration)

Candidate SHA: 2b7ed9d040cbb2c51eb627bad6592b2e0607cd0f   (`git rev-parse HEAD` in the QA tree: 2b7ed9d040cbb2c51eb627bad6592b2e0607cd0f - equal)
QA agent: claude (claude-opus-5-5; Codex disabled by the owner on 2026-12-22)   Implementers: sv-sgl-ci-template: claude, sv-throwaway-ci: claude, sv-develop-merge: claude
Tree: server integration worktree, branch `feat/sdk/s9-dx-sdk`

Scope: the customer SGL CI template (`tools/sgl-template/template/.github/workflows/sgl-ci.yml`) now runs the public
`sgl-scan` image pinned by digest (no `SGL_SCAN_TOKEN`) and compiles the Unity client with game-ci; a throwaway
customer repository generator (`tools/sgl-template/throwaway/`) and its human-gated run guide
(`tools/sgl-template/docs/THROWAWAY-RUN.md`); origin/develop merged in. No C# or Go code changes; under `backend/`
only `backend/gameserver-dotnet/CHANGELOG.md` changes.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| sv-sgl-ci-template | no SGL_SCAN_TOKEN anywhere in the template | PASS | `grep -rn SGL_SCAN_TOKEN tools/sgl-template/template` exit 1 (no match). Other hits under `tools/sgl-template` only state or assert its absence (README.md:93, tests/export_test.sh:233) |
| sv-sgl-ci-template | sgl-scan uses the image by digest and fails loudly while unset | PASS | `sgl-scan` job: default `ghcr.io/cuvara/sgl-scan@sha256:<all zeros>`; "Check image reference" rejects a non-digest reference and the all-zero placeholder with `::error::`, a step-summary line and `exit 1`; no skip path |
| sv-sgl-ci-template | unity-client job is a real compile, not an echo | PASS | `unity-client`: fails naming missing `UNITY_LICENSE`/`UNITY_EMAIL`/`UNITY_PASSWORD`; version from `ProjectSettings/ProjectVersion.txt`; `Library` cache keyed on `Packages/packages-lock.json`; `game-ci/unity-builder@0f5bb589...` (v6.0.1) StandaloneLinux64 build |
| sv-sgl-ci-template | export test passes | PASS | `bash tools/sgl-template/tests/export_test.sh` -> `export_test: 54 passed, 0 failed` (exit 0) |
| sv-throwaway-ci | script produces a pushable customer directory; local SGL tests pass with counts | PASS | `make-throwaway.sh <tmp> --netcode-tag v0.55.0 --git-init` -> `pushable=true` (netcode v0.55.0 b13f5921, server 2b7ed9d0), one local commit, no remote, secret grep no match; its SglTools `dotnet test`: `Failed: 0, Passed: 219, Skipped: 1, Total: 220` |
| sv-throwaway-ci | gate order documented; CI run result recorded or HUMAN_REQUIRED with exact commands | PASS | `tools/sgl-template/docs/THROWAWAY-RUN.md` Gates 0-3 in order; Gate 3 has the exact push and `gh run` commands; CI run HUMAN_REQUIRED until Gates 1-2. Gate 0 is now met (v0.55.0 ships Quickstart) |
| sv-develop-merge | origin/develop merged through this task (no rebase); merge-tree shows no conflict | PASS | origin/develop (20e0f824) is an ancestor of HEAD via merge commits 0d49b477 and 2b7ed9d0; `git merge-tree --write-tree origin/develop HEAD` exit 0, no conflict |
| sv-develop-merge | develop's CHANGELOG sections unchanged | PASS | `git diff origin/develop...HEAD -- backend/gameserver-dotnet/CHANGELOG.md`: one entry added under `### Changed`, one blank line removed, no develop entry edited |
| sv-develop-merge | export_test.sh, throwaway test and SglTools tests pass on the merged tree | PASS | export_test 54/0; `make-throwaway_test: 40 passed, 0 failed`; SglTools 219 passed / 0 failed |

## Checks
`run-checks.py --repo server --tier fast --paths <7 changed files>` at 2b7ed9d0:
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.gameserver-dotnet dotnet-build | PASS | exit 0 (rerun after another worktree's run replaced the evidence) |
| fast | server.gameserver-dotnet dotnet-test | PASS | total=4050, passed=3864, failed=0, skipped=186 |
| fast | server.gameserver-dotnet verify-test-counters | PASS | exit 0 |
| fast | server.bench dotnet-build / dotnet-test | PASS | shared output, same counts |
| fast | server.integration-test go-vet-integration | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |
| extended | aot-publish, integration-e2e | STALE / not approved | no C# or Go code change; CI covers AOT and integration |
| external | ci-dotnet, ci-integration | HUMAN_REQUIRED | run on this PR (see CI) |
| - | actionlint v1.7.7 on the template `sgl-ci.yml` | PASS | exit 0, no findings (shellcheck not installed) |
| - | `tools/sgl-template/throwaway/make-throwaway_test.sh` | PASS | 40 passed, 0 failed |
| - | `tools/sgl-template/tests/export_test.sh` | PASS | 54 passed, 0 failed |

The first full fast run had 4 failed of 4050, all wall-clock network tests failing on their clean control arm under
machine contention (maxArrivalGap 2413 ms): `EntityIntervalUnderAdversityTests.PerEntityIntervalIsNotTheSnapshotCadence`,
`KcpNetworkConditionsTests.MovementIsApplied_AndSnapshotsKeepArriving("everything")`,
`NetworkAdversityTests.BlackoutThenResetThenReconnect(True)`, `NetworkAdversityTests.MovementDistanceSurvivesJitter`.
Isolated rerun: 9 passed, 0 failed. Full rerun: 0 failed.

## Regressions
- Full gameserver-dotnet suite: 3864 passed, 0 failed, 186 skipped of 4050.

Failing at base: none
Fixed: none

## Edge and failure cases
- Placeholder or unpinned sgl-scan image - workflow step read - fails with `::error::`, never skips.
- Missing Unity secrets - workflow step read - fails and names each missing secret.
- Sample ref other than the pinned tag - `info-pushable-false-for-other-sample-ref` PASS.
- Refusals - `refuse-non-empty-dir`, `refuse-leaves-dir-unchanged`, `unknown-ref-fails`, `no-quickstart-ref-fails-not-tagged-yet` PASS.

## NOT_RUN
- Template CI in the private throwaway repository `Cuvara/sgl-customer-ci-test` - Gate 3 commands in `tools/sgl-template/docs/THROWAWAY-RUN.md` - HUMAN_REQUIRED until Gate 1 (published public sgl-scan image digest) and Gate 2 (repository, `SGL_SCAN_IMAGE` variable, Unity secrets).
- `golden-client-replay` inside export_test - Unity EditMode batch - human step by design.

## Findings
- `tools/sgl-template/docs/THROWAWAY-RUN.md:147` nit: "Local check" still says no released Netcode tag ships Quickstart; v0.55.0 now does and gives `pushable=true`. Update with the Gate 3 results.
- Network adversity tests in `GameServer.Tests` are load-sensitive (failed under contention, pass isolated). Not caused by this change.

## Gate
Command: `factory-pipeline.py gate s9-dx-sdk.plan.json --allow-same-model` (Codex disabled by the owner)   Result: NOT READY (plan-wide); server: no blocker
- Blockers (not server): netcode fast checks STALE (check-metas, headless-tests) and netcode QA STALE - the netcode topic is already merged (PR #227) and tagged v0.55.0; platform run lead report has a machine-specific path - platform PR #34 is handled separately.
- Server notes: aot-publish STALE, integration-e2e STALE, ci-dotnet HUMAN_REQUIRED, ci-integration HUMAN_REQUIRED (covered by PR CI).
- Commands the gate printed: not printed - gate NOT READY because of non-server repos; the run lead authorised the server push and PR (`git push -u origin feat/sdk/s9-dx-sdk`, `gh pr create --base develop`).

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/648
- Title: feat(sdk): customer SGL CI template with public sgl-scan image, Unity compile gate and throwaway repo generator
- Base: develop   Head: feat/sdk/s9-dx-sdk

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| Build gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170761224/job/158044495836 |
| Build smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170761224/job/158044495980 |
| Integration tests / backend/integration_test | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170761224/job/158041838858 |
| PostgreSQL and Redis restore rehearsal | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170768272/job/158039714005 |
| Proto bindings up to date | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170761224/job/158039691544 |
| Publish AOT | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170769530/job/158046827989 |
| SglIdentity.cs is fresh | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170740629/job/158039620344 |
| Test & Build | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170769530/job/158039717043 |
| Test deploy contracts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170761224/job/158039690864 |
| Test deploy shell scripts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170761224/job/158039691577 |
| Test gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170761224/job/158040897343 |
| Test loadtest / backend/loadtest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170761224/job/158040897385 |
| Test nakama / backend/nakama | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170761224/job/158040897413 |
| Test shared / backend/shared | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170761224/job/158039691736 |
| Test smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170761224/job/158040897168 |
| Test verify probe / backend/deploy/k8s/verify/probe | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51170761224/job/158040897360 |

Final state: green - 16 of 16 checks pass on dfff37c7 (report commit; code identical to 2b7ed9d0)

## Cost
- Sessions: 1 integrator session (this report); task sessions recorded in the plan state
- Models: integrator claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
