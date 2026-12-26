PASS: PR pending, CI pending

# Run report - s35-cd-disk-guard / server (integration)

Candidate SHA: b7c676856e79f155fb29f120aec7d3c4931da66b   (`git rev-parse HEAD` in the QA tree: b7c676856e79f155fb29f120aec7d3c4931da66b - equal)
QA agent: claude   Implementers: cd-disk-guard: codex
Tree: C:/Workspaces/UnityIndie/fix-deploy-s35-cd-disk-guard

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| cd-disk-guard | images build before services stop | PASS | `.github/workflows/cd.yml`: "Build realtime images on the runner" (line 1414) now precedes "Stop host-mode realtime services" (line 1451); `test_cd_disk_guard.test_build_precedes_service_changes` OK |
| cd-disk-guard | early df check | PASS | "Check free disk space" step (cd.yml:719) runs right after the hold re-check and before the isolation preflight and bundle sync; `CD_MIN_FREE_GB` var, default 6, 0 disables; checks deploy dir and Docker root; 11 `test_cd_disk_guard` cases cover pass, exact threshold, low space, invalid values, df and docker failures, missing deploy dir |
| cd-disk-guard | post-deploy prune | PASS | `host-maintenance` job (cd.yml, after `deploy`, gated on `HOST_MAINT_ENABLED`) runs `rpg-host-maint prune`, which runs `rpg-disk-hygiene --apply --scope cd` under `systemd-run` with the hygiene EnvironmentFile; superseded-image rule keeps in-use, rollback, tenant and control-plane images; `test_disk_hygiene` and `test_host_maint.test_prune_*` OK |
| cd-disk-guard | host scripts installed by CD | PASS | `rpg-host-maint install $GITHUB_SHA` installs disk-hygiene files and ci-runner-gate from a verified origin/develop commit archive, idempotent (`test_existing_files_are_not_rewritten`), never activates services or restarts a runner (`test_no_service_activation_and_only_one_reload_call`), keeps the existing env file (`test_operator_configuration_and_wrapper_are_never_replaced`) |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.ci python-compile | PASS | run-checks.py, exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |
| external | server.ci ci-run | HUMAN_REQUIRED | covered by the PR CI run (integrator step 4) |
| plan | actionlint clean | PASS | `actionlint .github/workflows/cd.yml` exit 0, no output |
| plan | disk-hygiene and deploy test suites green | PASS | Linux (WSL Ubuntu, Python 3.12.3, HEAD archive): `python3 -B -m unittest discover -s backend/deploy/tests -p "test_*.py"` Ran 835 tests, OK (skipped=13); changed suites (test_cd_disk_guard, test_disk_hygiene, test_disk_hygiene_install, test_host_maint, test_cd_deploy) Ran 355, OK; `ci_runner_gate_test.sh` RESULT=PASS |
| plan | CI green | NOT_RUN at QA | runs on the PR |

## Regressions
- Full `backend/deploy/tests` unittest discover (the CI step "Test compose log shipping config"): 835 tests, 0 failures, 13 skipped on Linux.
- On Windows Git Bash the same suites fail broadly (e.g. `test_host_maint`: "rpg-host-maint: fetch failed"; `test_bootstrap_host_install`, `test_burn_in_collect_install` also fail, which this change does not touch). Environment-only: the scripts target Linux (`env -i` PATH, flock, systemd-run, runuser); Linux runs are green.

Failing at base: none known on Linux
Fixed: none

## Edge and failure cases
- Threshold 0, invalid, unset, exact, below - test_cd_disk_guard - OK
- df / docker info failure, malformed free space - test_cd_disk_guard - fail closed, OK
- First deploy with no deploy dir - checked via existing ancestor, nothing created - OK
- Host-maint lock contention (exit 75) and still-low disk (exit 4) - warnings, job does not fail - OK
- Non-ancestor commit, unsafe ownership, writable source, symlink in archive, strict config parsing - test_host_maint - OK

## NOT_RUN
- CI run - `gh pr checks <pr> --watch` - external, runs after PR opens
- VM live check - next CD after merge - human gated window

## Findings
- backend/deploy/aws/bootstrap/bootstrap.sh install_staged_host_files - low, out of scope - omits /etc/sudoers.d, so a bootstrap run does not install the rpg-host-maint sudoers rule - backlog item (run lead note)

## Backlog
- bootstrap.sh does not install the rpg-host-maint sudoers rule: `backend/deploy/aws/bootstrap/bootstrap.sh` `install_staged_host_files` omits `/etc/sudoers.d`, so a bootstrap run leaves the CD `host-maintenance` job without its `sudo -n /usr/local/sbin/rpg-host-maint` rule. Until fixed, install the rule with `backend/deploy/host/install-disk-hygiene.sh` (manual, human gated) before setting `HOST_MAINT_ENABLED=true`. Out of scope for s35.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s35-cd-disk-guard.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none (NOTE: ci-run HUMAN_REQUIRED, covered by the PR CI below)
- Commands the gate printed: `git push -u origin fix/deploy/s35-cd-disk-guard`; `gh pr create --base origin/develop --head fix/deploy/s35-cd-disk-guard --title 'cd.yml disk guard: build before stop, early df check, post-deploy prune, install host scripts' --body-file <report>` (run with `--base develop`, the branch name GitHub accepts); `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: cd.yml disk guard: build before stop, early df check, post-deploy prune, install host scripts
- Base: develop   Head: fix/deploy/s35-cd-disk-guard
- Not merged: merging deploys to the test VM; the owner merges in a granted window.

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | pending | - |

Final state: pending

## Cost
- Sessions: 1 task lead (cd-disk-guard, Codex implement and review), 1 integrator (this session)
- Models: implementer codex; integrator QA claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
