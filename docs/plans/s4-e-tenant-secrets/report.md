BLOCKED: https://github.com/Cuvara/rpg-mmo-server/pull/631 is CONFLICTING with develop (backend/deploy/CHANGELOG.md, after PR #630 merged as 83fb69bf); GitHub reports no CI checks, so CI did not run

# Run report - s4-e-tenant-secrets / server (integration)

Candidate SHA: b0f3db2a5e90d9ccf317e114359660d28e3ca04c   (`git rev-parse HEAD` in the QA tree: b0f3db2a5e90d9ccf317e114359660d28e3ca04c - equal)
QA agent: claude   Implementers: core: codex, data-verbs: codex, deploy-rotate: codex, docs: claude, drill: codex, drill-2: claude, gateway-file: codex, prune-secrets: codex, review-fixes: claude, secret-files: codex
Tree: C:/Workspaces/UnityIndie/int-tenant-secrets (branch feat/deploy/tenant-secrets, base origin/develop b53e2b53)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| tenant-secrets | no plaintext tenant secret on disk after deploy (test and live check) | PASS | Tests (WSL): secrets_test.sh 50/0, including `09 PASS provision persists ciphertext and no plaintext secret or TLS key`, `10 PASS start supplies only tmpfs secret files, uses runtime TLS, and stop cleans both`, `11 PASS failed compose start removes runtime plaintext through EXIT cleanup`, `15 PASS compose receives file paths without exporting secret values`, `30/31 PASS merged tenant config contains 0 secret values ... with/without TLS`. Live: backend/deploy/docs/drills/2026-12-20-tenant-secrets-files.md:10 "Across 11 audits, 0 files held a tenant secret", including all 7 container config.v2.json and hostconfig.json files and docker inspect output |
| tenant-secrets | rotation drilled once live for each secret class with a passing smoke | PASS | drills/2026-12-20-tenant-secrets-files.md:72-80: one rotation per class for all 7 classes in `TENANT_SECRET_CLASSES` (secrets.sh:5: database redis token nakama client unused tls); external smoke after each 7/0/3; rotate's own smoke 7/0/3 for the six restarting classes (`unused` restarts nothing by design); metadata audit 0 matches after each. Tests: rotate_test.sh 28/0 |
| tenant-secrets | export, backup and purge still work with encrypted secrets (tests) | PASS | WSL: export_test.sh 31/0, backup_test.sh 21/0, purge_test.sh 27/0, restore_test.sh 21/0, prune_retired_test.sh 18/0 |

## Checks
`run-checks.py --repo server --tier fast --paths <branch diff>` (evidence server-20261220T170612-22416-05a46f08.json):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.shared go-vet | PASS | exit 0 |
| fast | server.shared go-test | PASS | passed=1198, failed=0, skipped=0 |
| fast | server.gateway go-vet | PASS | exit 0 |
| fast | server.gateway go-test | PASS | passed=805, failed=0, skipped=1 |
| fast | server.gateway go-build | PASS | exit 0 |
| fast | server.nakama go-vet / go-test / go-build | PASS | go-test passed=1203, failed=0 |
| fast | server.smoketest go-vet / go-test / go-build | PASS | go-test passed=119, failed=0 |
| fast | server.loadtest go-vet / go-test / go-build / shell-syntax / encoding-report-smoke | PASS | go-test passed=585, failed=0 |
| fast | server.verify-probe go-vet / go-build | PASS | exit 0 |
| fast | server.integration-test go-vet-integration | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |
| extended | integration-e2e | HUMAN_REQUIRED | no wire, handshake, JoinToken or registry change in this diff; runs in CI |
| external | ci-integration, nakama-plugin-image | HUMAN_REQUIRED | CI job on the PR |
| plan | tenant tests `bash backend/deploy/tests/tenant/tenant_test.sh` | PASS | WSL Ubuntu, git archive of the candidate SHA: exit 0, `RESULT=PASS (180 cases, 0 failures)`; sub-suites deploy 80/0, secrets 50/0, rotate 28/0, backup 21/0, prune_retired 18/0, restore 21/0, export 31/0, purge 27/0, endpoint pass; 2m57s |
| plan | `shellcheck -S error backend/deploy/tenant/*.sh backend/deploy/tests/tenant/*.sh` | PASS | WSL ShellCheck 0.9.0, 27 files, exit 0, no output |
| plan | CI green on the PR | NOT_RUN | no PR yet; checked in the integrator's PR step |

Summary: run-checks fast PASS 20, HUMAN_REQUIRED 3.

## Regressions
- Go suites outside the deploy paths ran through run-checks: shared 1198/0, gateway 805/0 (1 skip), nakama 1203/0, smoketest 119/0, loadtest 585/0.

Failing at base: none checked
Fixed: none

## Edge and failure cases
- Host environment: tenant_test.sh run first under Git Bash on NTFS: `RESULT=FAIL (180 cases, 105 failures)`; cause is the intended permission guard `tenant: Tenant secrets identity must have no group or other permissions` (NTFS cannot hold mode 0600). Environmental, not a product defect; CI and the live host are Linux. The same SHA passes 180/0 in WSL on ext4.
- Failed compose start and failed TLS ownership remove runtime plaintext - secrets_test.sh cases 11, 12 - PASS.
- Foreign or symlinked runtime root, tenant, TLS and secrets dirs refused before mutation - secrets_test.sh cases 21-24, 35-50 - PASS.
- Rotation failure restores ciphertext, dependent services and old credentials for each class; partial ALTER ROLE failure - rotate_test.sh 04-25 - PASS.
- Runtime dir lost (simulated reboot): live drill, plain `docker start` fails closed 6/6, `start --apply` recovers with smoke 7/0/3 (drill record). A real reboot was not drilled (stated in the record).

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - PR not opened yet at QA time; integrator step 4.
- integration-e2e - `run-checks.py --approve integration-e2e` - extended, not triggered by this diff; CI ci-integration covers it.

## Findings
- backend/deploy/docs/drills/2026-12-20-tenant-secrets-files/evidence/smoketest-build-info.txt:1 nit: local build path; optional strip (carried from the task verify).
- backend/deploy/docs/drills/2026-12-20-tenant-secrets-files/run.py:363 nit: no positive control on the in-memory inspect scan; optional (carried from the task verify).

Test slot: no tests/run-all.sh started by this session; run-all-slots is empty. Temp files created by this session were removed; the worktree is clean.

## Gate
Command: `factory-pipeline.py gate s4-e-tenant-secrets.plan.json`   Result: READY (`Gate: READY_FOR_PR  (deliver: pr)`, exit 0)
- Blockers: none
- Notes: server open checks to report: nakama-plugin-image HUMAN_REQUIRED, integration-e2e STALE, ci-integration HUMAN_REQUIRED; subtasks drill-2 and review-fixes SAME_MODEL (single verify, fallback approved by the run lead because Codex OAuth was revoked)
- Commands the gate printed: `git push -u origin feat/deploy/tenant-secrets`; `gh pr create --base origin/develop --head feat/deploy/tenant-secrets --title 'rpg-mmo-server deploy: tenant secrets encrypted at rest, decrypted only at deploy, rotation drilled (Sprint 6 S1)' --body-file <report>` (run with `--base develop`); `gh pr checks <pr> --watch`

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/631
- Title: rpg-mmo-server deploy: tenant secrets encrypted at rest, decrypted only at deploy, rotation drilled (Sprint 6 S1)
- Base: develop   Head: feat/deploy/tenant-secrets

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| (none) | not run | `gh pr checks 631`: "no checks reported on the 'feat/deploy/tenant-secrets' branch" |

Final state: not run - the PR is `mergeable: CONFLICTING`, `mergeStateStatus: DIRTY`. develop moved from b53e2b53 to 83fb69bf (PR #630, feat/deploy/aws-account-portability) after QA; `git merge-tree HEAD origin/develop` reports one conflict, `CONFLICT (content): Merge conflict in backend/deploy/CHANGELOG.md`. Next step for the run lead: merge origin/develop into feat/deploy/tenant-secrets, resolve the CHANGELOG entries (keep both sides), then re-run integration QA on the new SHA and CI.

## Cost
- Sessions: 16 (task lead, 10 subtask implementer sessions, 4 verify/review sessions, integrator)
- Models: implementers codex gpt-6.1-sol (core, deploy-rotate, drill, secret-files xhigh; gateway-file, prune-secrets high; data-verbs medium), claude-sonnet-5-5 high (docs, drill-2, review-fixes); reviews claude-opus-5-5 high; integrator and integration QA claude-opus-5-5 medium
- Tokens: not recorded

VERDICT: BLOCKED
