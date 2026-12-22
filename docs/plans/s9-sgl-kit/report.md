PASS: https://github.com/Cuvara/rpg-mmo-server/pull/645, CI green (15 of 15 checks pass)

# Run report - s9-sgl-kit / server (integration)

Candidate SHA: 089013cd45b7650ce87925dee8712692f3053d33   (`git rev-parse HEAD` in the QA tree: 089013cd45b7650ce87925dee8712692f3053d33 - equal)
QA agent: claude (claude-opus-5-5)   Implementers: d3-release-asset: codex gpt-6.1-sol + claude-sonnet-5-5 (fix round 3b44281c: claude-sonnet-5-5); d5-golden-generator: codex gpt-6.1-sol + claude-sonnet-5-5; d10-guides: claude-sonnet-5-5; unity-verify: claude-sonnet-5-5
Tree: C:/Workspaces/UnityIndie/feat-sgl-sgl-kit (integration checkout, branch feat/sgl/sgl-kit, base 2daf9cc7)

Scope: sgl-template release archive on sgl-v* releases (D3), shipped golden-vector generator (D5), four authoring guides (D10), plus the Unity verification records. This is the second integration QA. The first one, at 716aa80a, failed on a stale `release_asset_test.sh`, which 3b44281c fixed. `git diff --stat 716aa80a HEAD` touches only that test.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| d3-release-asset | release-asset.sh produces a byte-reproducible archive plus sha256 from a ref, refusing a non-sgl-v or mismatching tag | PASS | `release_asset_test: 15 passed, 0 failed`: build-first, build-second (umask 077, TZ=Asia/Tokyo), archive-byte-identical, checksum-byte-identical, archive-allowed-files, archive-no-unsafe-paths, archive-owner-mtime-mode, sha256-checks, archive-name-contract-format, refuse-mismatch-tag, refuse-non-sgl-v-tag, refuse-branch-name, refuse-sgl-v-branch, refuse-existing-archive, negative-equality-selfcheck |
| d3-release-asset | workflow triggers on sgl-v* push and workflow_dispatch, creates the release when missing, uploads with --clobber when present | PASS (reviewed; live run HUMAN_REQUIRED) | yaml parse: `on = {push: {tags: [sgl-v*]}, workflow_dispatch: {inputs: {tag: required string}}}`, `permissions = {contents: write}`; `gh release view` then `gh release upload ... --clobber`, else `gh release create --verify-tag` |
| d3-release-asset | unity_import_test.sh exists with PASS/FAIL/NOT_RUN last line | PASS | `bash -n` OK; no editor on PATH: `unity_import_test: NOT_RUN Unity editor not found (use --unity or UNITY_EDITOR)`, exit 3 |
| d3-release-asset | RELEASE-ASSET.md, CICD.md row, deploy CHANGELOG entry | PASS | `tools/sgl-template/RELEASE-ASSET.md`, `backend/deploy/docs/CICD.md` row, `backend/deploy/CHANGELOG.md` entry |
| d3-release-asset | human gates named | PASS | RELEASE-ASSET.md "Human gates": tag push (owner), workflow_dispatch of sgl-template-release.yml (owner), first real release upload |
| d5-golden-generator | documented generator command and sources for the 7 vector files | PASS | `SglTools/sgl-golden.sh` (100755), `Shared.GameLogic.Tests/Generator/` (5 files) |
| d5-golden-generator | template generator output equals engine vectors byte for byte (drift guard) | PASS | export_test `golden-check-clean-export` (`sgl-golden: check passed (7 files identical)`), `golden-check-moved-sglpath` |
| d5-golden-generator | rule change plus regenerated vectors passes, with failing-before evidence | PASS | `golden-rule-change-replay-fails-stale counts: Passed=217 Failed=2`, `golden-rule-change-replay-passes-after-regen counts: Passed=219 Failed=0` |
| d5-golden-generator | client check PASS from unity-verify or NOT_RUN with human step | PASS | `tools/sgl-template/docs/evidence/unity-golden-replay-2026-12-22.md`: Unity 6000.3.9f1 EditMode 92/92; stale-vector negative control 2 failed |
| d5-golden-generator | no committed gameplay value and no GoldenVectors change | PASS | `git diff --stat 2daf9cc7 HEAD -- backend/gameserver-dotnet/Shared.GameLogic backend/content backend/gameserver-dotnet/GameServer` empty; `-- '**/GoldenVectors/**'` empty |
| d10-guides | four guides plus index exist under SglTools/docs/guides/ and are exported | PASS | README.md, add-a-skill.md, add-an-item.md, add-an-enemy.md, add-a-rule-hook.md; in the export_test shape and the archive file list |
| d10-guides | each guide ends with test and golden regeneration, walked with recorded results | PASS (recorded, not re-walked) | each guide ends with dotnet test, `sgl-golden.sh --check`, `sgl-identity.py --check`; walks recorded by the d10 lead (skill 223/0/1, item 225/0/1, enemy 221/0/1, rule-hook 226/0/1) |
| d10-guides | guides agree with SGL-ENGINE-CONTRACT.md and ADR-35 | PASS (from d10 review) | add-a-rule-hook.md: no new hook, no signature change, contract bump for a new hook; `CombatHooks.CalculateDamage` / `CalculateEffectDamage` exist at base (`EngineHooks/CombatHooks.cs:19,27`) |
| d10-guides | no committed rule or content value changed | PASS | same empty diff as above |
| unity-verify | D3 Unity import PASS with evidence | PASS | `unity-import-2026-12-22.md`: last line PASS, sha256 c059a194c3a65de79c6631a1471e045f119c014c4c915adea6b52a7f8d9b3947, Unity 6000.3.9f1 |
| unity-verify | D5 client check PASS with evidence | PASS | `unity-golden-replay-2026-12-22.md`: 92/92 |

## Checks
`run-checks.py --repo server --tier fast` at 089013c, run 20261222T203955 (evidence `server-20261222T203955-52260-603fdf8d.json`):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.gameserver-dotnet dotnet-build | PASS | exit 0 |
| fast | server.gameserver-dotnet dotnet-test | PASS | total=4026, passed=3842, failed=0, skipped=184 |
| fast | server.gameserver-dotnet verify-test-counters | PASS | exit 0 |
| fast | server.bench dotnet-build | PASS | shared output |
| fast | server.bench dotnet-test | PASS | total=4026, passed=3842, failed=0, skipped=184 (shared output) |
| fast | server.integration-test go-vet-integration | PASS | exit 0 |
| fast | server.ci python-compile | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |
| extended | aot-publish, integration-e2e | HUMAN_REQUIRED | not approved; no csproj or wire change |
| external | ci-dotnet, ci-integration, ci-run | see CI | PR CI |
| task | release_asset_test.sh | PASS | 15 passed, 0 failed; negative self-check fails as designed |
| task | export_test.sh | PASS | `export_test: 46 passed, 0 failed`, `dotnet-test counts: Passed=219 Failed=0`; equal to the first integration run (46); inner `NOT_RUN golden-client-replay` is the Unity human step covered by unity-verify |
| task | sgl-golden.sh --check clean / hand-edited byte | PASS | golden-check-clean-export, golden-check-detects-edited-vector, golden-regen-restores-edited-vector |
| task | shellcheck -S error | NOT_AVAILABLE | not installed |
| task | actionlint | NOT_AVAILABLE | not installed; python yaml parse plus manual review |
| task | bash -n on the five scripts | PASS | all OK |
| task | guide path grep at base 2daf9cc7 | PASS | 42 cited paths. Missing at base only: `sgl-golden.sh` (added on this branch), `SglTools/engine-contract.txt` (generated by export.sh:78), and four `*Tests.cs` files the reader creates |

Unity: no Unity run in this session (the `unity-test` resource was not taken); Unity evidence comes from unity-verify.

## Regressions
Engine dotnet test runs at 089013c (no GameServer or Shared.GameLogic diff on this branch):
- run 192722: 3841 passed, 1 failed. The failure was `DungeonInstanceTests.InstanceThatIsNeverJoined_ReleasesItselfAfterTheDeadline`, a timing test, while other sessions loaded the machine. Five isolated reruns of DungeonInstanceTests passed 45/45 each.
- runs 200051, 201048, 203955: 3842 passed, 0 failed.
- run 202612: 3837 passed, 5 failed on a starved machine. All five were wall-clock adversity tests whose clean control arms also failed: EntityIntervalUnderAdversityTests x2 (thread-pool wake gaps up to 2430 ms), NetworkAdversityTests BlackoutThenResetThenReconnect, MovementDistanceSurvivesJitter (control arm 89.7%) and DownstreamBlackoutDoesNotStopTheSimulation (control arm 2716 ms gap). The run lead ordered a rerun on a quieter machine, and run 203955 was clean.

Failing at base: none
Fixed: release_asset_test.sh archive-allowed-files and archive-owner-mtime-mode (failed at 716aa80a)

## Edge and failure cases
- Non-sgl-v tag, mismatching tag, branch name, sgl-v-named branch, existing archive - release_asset_test refuse-* - all refuse.
- Different umask and TZ on the second build - byte-identical checks - identical.
- No editor on PATH - unity_import_test.sh - NOT_RUN, exit 3.
- Flipped archive byte, hand-edited vector byte - negative self-checks - detected.
- Moved package path - golden-check-moved-sglpath, dotnet-test-moved-sglpath - PASS.

## NOT_RUN
- shellcheck - `shellcheck -S error tools/sgl-template/release-asset.sh tools/sgl-template/tests/*.sh tools/sgl-template/template/SglTools/sgl-golden.sh` - tool missing.
- actionlint - `actionlint .github/workflows/sgl-template-release.yml` - tool missing.
- Guide walks not re-run in this session (recorded by d10; guides unchanged since).
- Live release workflow run - owner tag push or workflow_dispatch of sgl-template-release.yml - HUMAN_REQUIRED, and so is the first real release upload.

## Findings
- backend/gameserver-dotnet/GameServer.Tests/Server/DungeonInstanceTests.cs:358 pre_existing: a wall-clock timing test that failed once under load. The NetworkAdversityTests and EntityIntervalUnderAdversityTests failures had the same cause. Expected fix (separate task): use an injected clock, or move these tests to a serial or quarantined collection.
- Factory tooling: `run-checks.py --status` and the gate graded this checkout against newer evidence from a different checkout of the same repo (`int-sgl-join-compat-server`, f12bd9b, run 194900) and marked its checks STALE. Expected fix (rpg-factory): key evidence by checkout path as well as by repo.

## Gate
Command: `factory-pipeline.py gate s9-sgl-kit.plan.json --allow-same-model`   Result: READY_FOR_PR
- Blockers: none. `--allow-same-model` was used because Codex is down (session note); the d3 review was Claude only.
- Notes: aot-publish and integration-e2e STALE (extended, not approved); ci-dotnet, ci-integration and ci-run HUMAN_REQUIRED (PR CI); SAME_MODEL reviews on d3, d5 docs-comments, d10 and unity-verify.
- Commands the gate printed: `git push -u origin feat/sgl/sgl-kit`; `gh pr create --base develop --head feat/sgl/sgl-kit --title ... --body-file docs/plans/s9-sgl-kit/report.md`; `gh pr checks <pr> --watch`

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/645
- Title: sgl-template: release archive on sgl-v* releases, shipped golden-vector generator, four authoring guides (Sprint 6 epic D: D3, D5, D10)
- Base: develop   Head: feat/sgl/sgl-kit

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| Build gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634379/job/157712422795 |
| Build smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634379/job/157712422985 |
| Integration tests / backend/integration_test | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634379/job/157709235858 |
| PostgreSQL and Redis restore rehearsal | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634173/job/157707219884 |
| Proto bindings up to date | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634379/job/157707221786 |
| Publish AOT | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634215/job/157714464745 |
| Test & Build | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634215/job/157707221486 |
| Test deploy contracts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634379/job/157707221312 |
| Test deploy shell scripts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634379/job/157707221748 |
| Test gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634379/job/157708230954 |
| Test loadtest / backend/loadtest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634379/job/157708230990 |
| Test nakama / backend/nakama | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634379/job/157708230922 |
| Test shared / backend/shared | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634379/job/157707221940 |
| Test smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634379/job/157708231086 |
| Test verify probe / backend/deploy/k8s/verify/probe | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51075634379/job/157708231042 |

Final state: green (head 6f2e81ff85322063eaef8eeb97f57f297ce1c355)

## Cost
- Sessions: task leads for d3-release-asset, d5-golden-generator, d10-guides and unity-verify with their implementer and verify sessions, one d3 fix round, and two integrator sessions
- Models: claude-opus-5-5 (integrator, verify), claude-sonnet-5-5 (implementers), codex gpt-6.1-sol (early d3/d5 implementation before Codex went down)
- Tokens: not recorded

VERDICT: PASS

🤖 Generated with [Claude Code](https://claude.com/claude-code)
