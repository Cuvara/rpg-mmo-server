PENDING: PR not opened yet, CI not run

# Run report - s6-d-retention-followups / server (integration)

Candidate SHA: a92c053524ba7d6f0b9db08c44d57ee2bcebb497   (`git rev-parse HEAD` in the QA tree: a92c053524ba7d6f0b9db08c44d57ee2bcebb497 - equal)
QA agent: claude (claude-opus-5-5)   Implementers: retention-followups: codex gpt-6-luna (lead claude-opus-5-5)
Tree: C:/Workspaces/UnityIndie/int-retention-followups (integration checkout, branch chore/deploy/retention-followups)

Change under test: `d1ca5571..a92c0535`, 12 files under `backend/deploy/` (+253/-71).

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| retention-followups | prune unit deploy-dir drop-in documented and install path consistent | PASS | `docs/TENANTS.md` install block: `cd backend/deploy`, `pwd -P`, `sudo systemctl edit rpg-tenant-retired-prune.service`, `[Service] Environment="RPG_DEPLOY_DIR=..."`, `systemctl show ... -p Environment -p DropInPaths` before `enable --now`; `DISASTER-RECOVERY.md`, `ONCALL.md` and `PILOT-ONBOARDING.md` step 5.1 all use the same drop-in, no "edit the shipped line" remains; anchor `#retired-env-retention` exists |
| retention-followups | retired TLS dirs pruned after 30 days with dry run default and tests | PASS | `tenant/prune-retired.sh` handles `state/retired/<id>.tls` (real directories only, same `DAYS`, registered / active env / `state/tls/<id>` kept, `rm -rf` only with `--apply`); `deprovision-tenant.sh` touches the retired TLS dir; tests 03-06 in `prune_retired_test.sh` (dry run keeps, apply removes, young kept, registered and active kept) PASS; `tenant_test.sh` `tls_retire_restore` asserts the touched mtime |
| retention-followups | prune_retired_test portable or skipped on non-Linux with reason, still runs on Linux CI | PASS | Git Bash (MINGW): `RESULT=PASS (13 cases, 0 failures)` with two printed `SKIP (needs Linux file modes/symlinks)` lines (mode 600, symlink); WSL Ubuntu: `RESULT=PASS (13 cases, 0 failures)`, no SKIP lines; `.github/workflows/ci.yml:64` runs `tenant_test.sh` on `ubuntu-latest`, which runs `prune_retired_test.sh` (`tenant_test.sh:1518-1524`) |
| retention-followups | STATUS-PAGE incident banner section consistent with code | PASS | `docs/STATUS-PAGE.md` and `status/README.md` match `status/run.sh` (no inventory when `--incident-post`/`--incident-clear` is given, `KUMA_USERNAME` + `KUMA_PASSWORD_FILE` or prompt, `--offline` skips credentials) and `status/provision.py:309-392` (mutually exclusive group, title+content required for post and rejected otherwise, style choices info/warning/danger/primary/light/dark default info, `--prune` refused, `--slug rpg-status`, `--url http://127.0.0.1:3005`, ValueError exits 2); the old "this repository does not wrap them. Use the UI." sentence is removed |
| retention-followups | CHANGELOG entry | PASS | `backend/deploy/CHANGELOG.md` Unreleased / Fixed: "Retention follow-ups: ..." covering all four items |

## Checks
`run-checks.py --repo server --repo-path . --paths <12 changed files> --tier fast` (evidence `server-20261217T122004-42752-27d092f8.json`):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner/canonical-checkout-guard | PASS | canonical checkout C:\Workspaces\UnityIndie\rpg-mmo-server unchanged |

The registry routes no module test for these paths, so the plan's checks ran directly on a `git archive` of `a92c053` `backend/` extracted to `/tmp/qa-retention-a92c053` in WSL Ubuntu (Linux 6.6.87.2-microsoft-standard-WSL2):
| Tier | Check | State | Evidence |
|---|---|---|---|
| plan | tenant_test.sh PASS on Linux | PASS | exit 0, `RESULT=PASS (178 cases, 0 failures)` |
| plan | prune_retired_test.sh PASS on Linux | PASS | exit 0, `RESULT=PASS (13 cases, 0 failures)`, 0 SKIP lines |
| plan | prune_retired_test.sh on Git Bash (portability) | PASS | exit 0, `RESULT=PASS (13 cases, 0 failures)`, 2 SKIP lines with reason |
| plan | CI green on the PR | NOT_RUN | external; runs after push (step 4 of the integrator) |
| extra | `bash -n` on `prune-retired.sh`, `prune_retired_test.sh` | PASS | no output |
| extra | `shellcheck -S warning` on `prune-retired.sh`, `deprovision-tenant.sh`, `prune_retired_test.sh` | PASS (exit 0) | warnings only: SC2034 on variables consumed by sourced `lib.sh` (pre-existing pattern), SC2209 false positive on `kind=env` |

A first Linux run archived only `backend/deploy` and failed `tenant_test.sh` case 158 (`deploy_test.sh`: `cd: .../backend/deploy/../smoketest: No such file or directory`); that was the QA harness, not the change. The rerun with the full `backend/` tree is the result above.

## Regressions
- `tenant_test.sh` is the full tenant suite (178 cases, including deploy, purge, export, restore, TLS, anonymous volumes and the nested `prune_retired_test.sh`): 178/178 PASS on Linux.

Failing at base: none
Fixed: none

## Edge and failure cases
- No `state/retired` directory - dry run and `--apply` against an empty state - both summary lines `0 eligible, 0 pruned, 0 kept`, exit 0.
- Symlinked `linked.tls` pointing at a directory with `tls.key`, regular file `file.tls`, invalid id `BAD_ID.tls`, all 40 days old, `--apply` - `skip (symlink)`, `skip (non-directory)`, `skip (invalid tenant id)`; symlink target and its key untouched; exit 0.
- Old mtime with a fresh ctime on a real `gone.tls` - kept as `too young` (age uses `max(mtime, ctime)`, as documented).
- `state/retired` itself a symlink - `tenant: Retired state is not a directory`, exit 1.

## NOT_RUN
- CI green on the PR - `gh pr checks <pr> --watch` - external; the PR does not exist yet.

## Findings
- `backend/deploy/CHANGELOG.md` nit: the TLS pruning is new behaviour but is filed under `### Fixed`; `### Added`/`### Changed` would fit better. Not blocking.

## Gate
Command: `factory-pipeline.py gate s6-d-retention-followups.plan.json`   Result: READY (`Gate: READY_FOR_PR  (deliver: pr)`, exit 0)
- Blockers: none
- Commands the gate printed: `git push -u origin chore/deploy/retention-followups`; `gh pr create --base origin/develop --head chore/deploy/retention-followups --title '...' --body-file <report>` (run with `--base develop`); `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: rpg-mmo-server: retention and status-page follow-ups (prune unit deploy dir, retired TLS dirs, Git Bash test portability, STATUS-PAGE contradiction)
- Base: develop   Head: chore/deploy/retention-followups

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | - | - |

Final state: pending

## Cost
- Sessions: 4 (task lead, implementer, verify session, integrator)
- Models: implementer codex gpt-6-luna high; lead claude-opus-5-5 medium; review claude-opus-5-5 high; integrator and integration QA claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
