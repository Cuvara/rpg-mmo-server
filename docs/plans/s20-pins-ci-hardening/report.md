PASS: PR_URL_PENDING, CI CI_STATE_PENDING

# Run report - s20-pins-ci-hardening / server (integration)

Candidate SHA: 70fdb2ce18f755626dff92955ea59357ff17bbc5   (`git rev-parse HEAD` in the QA tree: 70fdb2ce18f755626dff92955ea59357ff17bbc5 - equal)
QA agent: claude   Implementers: srv-tenant-recreate: claude (entrypoint-compat, sync-recreate)
Tree: srv-s20-pins-ci-hardening worktree (integration checkout, branch chore/mvp/s20-pins-ci-hardening)

Scope: e4f90beb..70fdb2ce, 7 files under backend/deploy (host/sync-tenant-tree.sh, tenant/tenant-secret-entrypoint.sh,
tests/tenant/{entrypoint_compat_test.sh, sync_tree_test.sh, tenant_test.sh}, CHANGELOG.md, docs/RUNBOOK-CLOUD-VM.md).

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| srv-tenant-recreate | a deploy that changes overlays recreates running tenants or the entrypoint tolerates old mounts | PASS | Both paths implemented. `host/sync-tenant-tree.sh` hashes docker-compose.yml, docker-compose.tls.yml, tenant/compose.*.yml and the entrypoint before/after `--apply` and runs `tenant.sh start <id> --apply` per running tenant (exit 5 on any failure, `--no-recreate` prints commands). `tenant/tenant-secret-entrypoint.sh` `secret_absent` + `warn_old_mount` start nakama/gameserver-dotnet with analytics disabled when REDIS_PASSWORD / ANALYTICS_PLAYER_KEY are not mounted; other secrets, symlinked or unreadable files still fail closed. |
| srv-tenant-recreate | test covers it | PASS | Linux (WSL2 Ubuntu, kernel 6.6.87.2): `entrypoint_compat_test.sh` 48 passed, 0 failed, 0 skipped; `sync_tree_test.sh` 139 passed, 0 failed (includes recreate, entrypoint-only, tls compose, new tls file, no change, --no-recreate, failed recreate exit 5, list/inspect failure, no running tenant, missing prerequisite, lock/hold refusal). Both wired into `tenant_test.sh` cases 168/169, which CI runs (ci.yml:64). |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner/canonical-checkout-guard (`run-checks.py --repo server --paths <7 changed files> --tier fast`) | PASS | Summary: PASS 1. The registry routes no other fast check for these paths. |
| task | backend/deploy tenant script tests: `bash backend/deploy/tests/tenant/tenant_test.sh` on Linux (WSL2, copy of HEAD via `git archive`) | PASS | `RESULT=PASS (195 cases, 0 failures)`, exit 0 |
| task | `entrypoint_compat_test.sh` on Linux | PASS | 48 passed, 0 failed, 0 skipped |
| task | `sync_tree_test.sh` on Linux | PASS | 139 passed, 0 failed |
| task | shellcheck -S warning on the 4 changed scripts (WSL2) | PASS | exit 0, no findings |
| task | CI green | NOT_RUN at QA time | Branch not yet pushed; CI runs on the PR (step 4 of the integrator spec). |

Windows host (Git Bash, NTFS) runs for reference only: `entrypoint_compat_test.sh` 42 passed, 0 failed, 2 skipped (symlink
privilege, POSIX permission bits); `sync_tree_test.sh` 110 passed, 26 failed; `tenant_test.sh` 195 cases, 118 failures
(10m59s). Root cause of the sync_tree failures, from the captured output: `prereq age-identity: missing (... identity has
group or other permissions ...)` - NTFS has no POSIX mode bits, so every `--create-identity --apply` case exits 4. The same
8 non-recreate cases fail at base e4f90beb on this host (67 passed, 8 failed); the 18 new recreate cases all go through
`--create-identity`. Host-environment, not a regression; the Linux run above is authoritative and matches CI's runner.

## Regressions
- Full `tenant_test.sh` on Linux: 195 cases, 0 failures (covers provision, deploy, secrets, rotate, backup, watch and every other tenant suite).

Failing at base: none on Linux. On the Windows host, sync_tree_test 8 cases fail at base (FAIL_AT_BASE, NTFS permission bits / symlinks).
Fixed: none

## Edge and failure cases
- Old container without analytics mounts - entrypoint_compat cases (nakama and gameserver) - warns naming the key, starts with analytics disabled, PASS.
- Symlinked / unreadable analytics secret - entrypoint_compat (Linux, not skipped there) - fails closed, PASS.
- Missing core secret (POSTGRES_PASSWORD, TRANSPORT_KEY, GAME_DB_URL ...) - entrypoint_compat - exits 1, no secret value in stderr, PASS.
- Entrypoint-only change, TLS compose change, newly added TLS compose file - sync_tree recreate cases - recreate triggered, PASS.
- Failed recreate of one tenant - sync_tree - exit 5, other tenant still tried, PASS.
- tenant.sh list failure / docker inspect failure - sync_tree - exit 5, failing tenant untouched, PASS.
- Missing prerequisite after apply - sync_tree - recreate skipped, command printed, exit 4 wins, PASS.
- State lock / deploy hold refusal - sync_tree - exit 3 before any recreate, PASS.
- Dry run with overlay change - sync_tree - prints `plan: would start <id> --apply`, recreates nothing, PASS.

## NOT_RUN
- CI - `gh pr checks <pr> --watch` - runs after push/PR (integrator step 4).

## Findings
- none

No tests/run-all.sh run was started by this session; no run-all slot held for this checkout. Temporary files created by QA were removed.

## Gate
Command: `factory-pipeline.py gate s20-pins-ci-hardening.plan.json`   Result: NOT READY (plan-wide)
- Blockers: none for this repo. All blockers name other repos (other repos, own PRs):
  - client: integration branch chore/mvp/s20-pins-ci-hardening does not exist
  - netcode: integration tree has uncommitted changes
  - netcode: fast checks not PASS on the integrated tree: check-metas STALE
  - integration:ubw: no qa verdict
- Per the run lead's per-repo PR decision, blockers that name another repo do not block this repo's PR.
- Commands the gate printed: not printed - gate is NOT READY plan-wide; push and PR use the spec's commands
  (`git push -u origin chore/mvp/s20-pins-ci-hardening`, `gh pr create --base develop ... --body-file docs/plans/s20-pins-ci-hardening/report.md`).

## PR
- URL: PR_URL_PENDING
- Title: fix(deploy): recreate running tenants after an overlay change; tolerate pre-analytics mounts
- Base: develop   Head: chore/mvp/s20-pins-ci-hardening
- Not to be merged by the integrator; the run lead merges on green CI.

## CI
Command: `gh pr checks <pr> --watch`
CI_TABLE_PENDING

Final state: CI_STATE_PENDING

## Cost
- Sessions: srv-tenant-recreate task lead, 2 implementer sessions (sync-recreate, entrypoint-compat), 3 review sessions, 2 QA sessions, integrator (this session)
- Models: implementers claude-sonnet-5-5 high; reviews and QA claude (codex unavailable, SAME_MODEL fallback); integrator claude-opus-5-5 medium
- Tokens: not recorded

VERDICT: PASS
