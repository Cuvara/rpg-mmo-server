PASS: https://github.com/Cuvara/rpg-mmo-server/pull/679, CI green (15 of 15 checks pass on 19d349ab)

# Run report - s35-cd-disk-guard / server (integration, round 1 then round 2)

Round 1 (task cd-disk-guard, PR #677, merged to develop as 8971dbc9) is kept below unchanged. Round 2 (task host-maint-source-fix) follows at the end.

Candidate SHA: b7c676856e79f155fb29f120aec7d3c4931da66b   (`git rev-parse HEAD` in the QA tree: b7c676856e79f155fb29f120aec7d3c4931da66b - equal)
QA agent: claude   Implementers: cd-disk-guard: codex
Tree: the integration worktree fix-deploy-s35-cd-disk-guard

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
| external | server.ci ci-run | PASS | PR #677 CI green, 15 of 15 |
| plan | actionlint clean | PASS | `actionlint .github/workflows/cd.yml` exit 0, no output |
| plan | disk-hygiene and deploy test suites green | PASS | Linux (WSL Ubuntu, Python 3.12.3, HEAD archive): `python3 -B -m unittest discover -s backend/deploy/tests -p "test_*.py"` Ran 835 tests, OK (skipped=13); changed suites (test_cd_disk_guard, test_disk_hygiene, test_disk_hygiene_install, test_host_maint, test_cd_deploy) Ran 355, OK; `ci_runner_gate_test.sh` RESULT=PASS |
| plan | CI green | PASS | PR #677: 15 of 15 checks pass (see CI) |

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
- VM live check - next CD after merge - human gated window

## Findings
- backend/deploy/aws/bootstrap/bootstrap.sh install_staged_host_files - low, out of scope - omits /etc/sudoers.d, so a bootstrap run does not install the rpg-host-maint sudoers rule - backlog item (run lead note)

## Backlog
- bootstrap.sh does not install the rpg-host-maint sudoers rule: `backend/deploy/aws/bootstrap/bootstrap.sh` `install_staged_host_files` omits `/etc/sudoers.d`, so a bootstrap run leaves the CD `host-maintenance` job without its `sudo -n /usr/local/sbin/rpg-host-maint` rule. Until fixed, install the rule with `backend/deploy/host/install-disk-hygiene.sh` (manual, human gated) before setting `HOST_MAINT_ENABLED=true`. Out of scope for s35.

## Gate
Command: `factory-pipeline.py gate <plan>`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none (NOTE: ci-run HUMAN_REQUIRED, covered by the PR CI below)
- Commands the gate printed: `git push -u origin fix/deploy/s35-cd-disk-guard`; `gh pr create --base origin/develop --head fix/deploy/s35-cd-disk-guard --title 'cd.yml disk guard: build before stop, early df check, post-deploy prune, install host scripts' --body-file <report>` (run with `--base develop`, the branch name GitHub accepts); `gh pr checks <pr> --watch`

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/677
- Title: cd.yml disk guard: build before stop, early df check, post-deploy prune, install host scripts
- Base: develop   Head: fix/deploy/s35-cd-disk-guard
- Not merged: merging deploys to the test VM; the owner merges in a granted window.

## CI
Command: `gh pr checks 677 --watch`
| Check | State | Link |
|---|---|---|
| Build gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160138/job/160563014690 |
| Build smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160138/job/160563014759 |
| Integration tests / backend/integration_test | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160138/job/160561432454 |
| PostgreSQL and Redis restore rehearsal | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160080/job/160560269028 |
| Proto bindings up to date | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160138/job/160560270037 |
| Publish AOT | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160059/job/160563720484 |
| Test & Build | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160059/job/160560268970 |
| Test deploy contracts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160138/job/160560269697 |
| Test deploy shell scripts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160138/job/160560269993 |
| Test gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160138/job/160560832848 |
| Test loadtest / backend/loadtest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160138/job/160560832830 |
| Test nakama / backend/nakama | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160138/job/160560832736 |
| Test shared / backend/shared | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160138/job/160560270084 |
| Test smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160138/job/160560832863 |
| Test verify probe / backend/deploy/k8s/verify/probe | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51931160138/job/160560832822 |

Final state: green (15 of 15 pass, CI ran on ca014855)

## Cost
- Sessions: 1 task lead (cd-disk-guard, Codex implement and review), 1 integrator (this session)
- Models: implementer codex; integrator QA claude-opus-5-5
- Tokens: not recorded

VERDICT (round 1): PASS

---

# Round 2 - host-maint-source-fix

Why: after PR #677 merged, the first CD run's `Host disk maintenance` job failed at the install step with `source is writable by group or others` (the runner checkout is 775 under the Ubuntu default umask 0002), and a VM already below `CD_MIN_FREE_GB` could not recover because the prune ran only after a green deploy.

Candidate SHA: 7aca207de8c6f44c384e8a06402428fed919c4e2   (`git rev-parse HEAD` in the QA tree: 7aca207de8c6f44c384e8a06402428fed919c4e2 - equal)
QA agent: claude (claude-sonnet-5-5)   Implementers: host-maint-source-fix: claude (claude-sonnet-5-5)
Review and QA: SAME_MODEL (fallback: codex unavailable)
Tree: the integration worktree fix-deploy-s35-cd-disk-guard
PR scope: base develop already contains task cd-disk-guard (PR #677). This PR carries only 7d246304 (pre-check prune), 1b3259b5 (user-private group-writable source) and the merge 7aca207d, plus run report commits.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| host-maint-source-fix | install succeeds on a user-private group-writable source and still refuses a group or other writable source the runner can write | PASS | `backend/deploy/host/rpg-host-maint` `write_bits_safe` and `resolve_private_group`: other-write always refused; group-write accepted only on an entry the source account owns whose group is that account's primary, same-name, memberless, sole-primary group, excluding gha-runner; any failed lookup exits 2. `test_host_maint` `test_private_group_writable_checkout_is_accepted_and_installs`, `test_unsafe_group_or_other_write_is_refused` (13 subcases) OK |
| host-maint-source-fix | cd.yml prunes before the free-space check, or gap recorded as deferred | PASS | cd.yml step "Prune superseded CD images before the disk check" sits after the hold re-check and before "Check free disk space"; gated on `vars.HOST_MAINT_ENABLED == 'true'`; never fails the job. `test_prune_then_disk_check_follow_hold_recheck_for_all_modes` OK |
| host-maint-source-fix | tests cover both | PASS | `test_host_maint` Ran 23 OK; `test_cd_disk_guard.test_precheck_prune_never_fails_and_uses_the_fixed_wrapper` covers exit 0, 4, 75, 1, 2 |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.ci python-compile | PASS | run-checks.py exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |
| plan | actionlint clean | PASS | `actionlint .github/workflows/cd.yml` exit 0, no output |
| plan | host-maint, disk-hygiene and cd deploy suites green | PASS | Linux (WSL Ubuntu, HEAD archive): `test_host_maint` Ran 23 OK; `test_disk_hygiene` Ran 214 OK; `test_disk_hygiene_install` Ran 47 OK; `test_cd_disk_guard` Ran 14 OK; `test_cd_deploy` Ran 60 OK; `test_build_offline` Ran 43 OK (skipped=12) |
| plan | full `backend/deploy/tests` discover | PASS | Ran 838 tests, OK (skipped=25), four identical runs |
| external | CI green | PASS | PR #679: 15 of 15 checks pass (see CI) |

## Regressions
- Full `backend/deploy/tests` discover on Linux: 838 tests, 0 failures, 25 skipped.
- Windows Git Bash is not a valid platform for these suites (flock, systemd-run, runuser); Linux runs used.

Failing at base: none known on Linux
Fixed: none

## Edge and failure cases
- Pre-check prune exit 0, 4, 75, 1, 2: step exit 0, annotation only, no paths in output - OK
- Private-group checkout 775: accepted - OK
- Other-write beside a private-group 775, group differs from primary gid, group with members, group name differs, gid 0, runner member of the group, runner primary gid equal, failed or malformed lookups: refused with exit 2 - OK

## NOT_RUN
- VM live check - next CD after merge - human gated window

## Findings
- None blocking. Backlog items below.

## Backlog
- cd.yml pre-check prune step has no `timeout-minutes`; suggest 20.
- The pre-check prune has no ref gate: on hosts without the wrapper it warns on every run.
- (Round 1, still open) `backend/deploy/aws/bootstrap/bootstrap.sh` `install_staged_host_files` omits `/etc/sudoers.d`.

## Human gate
The wrapper `/usr/local/sbin/rpg-host-maint` does not update itself. After merge, the parent must re-run `backend/deploy/host/install-disk-hygiene.sh` on the VM (human gated) so the fixed wrapper replaces the installed one; until then the CD `Host disk maintenance` install step keeps failing with `source is writable by group or others`. Merging deploys to the test VM; the owner merges in a granted window.

## Gate
Command: `factory-pipeline.py gate <plan>`   Result: READY (Gate: READY_FOR_PR, exit 0), run after the report commit 19d349ab
- Blockers: none (first gate run flagged the committed round 1 report for machine-specific drive-path text; fixed by this report; NOTE ci-run HUMAN_REQUIRED, covered by the PR CI below)
- Commands the gate printed: `git push -u origin fix/deploy/s35-cd-disk-guard`; `gh pr create --base <sha> ...` (run with `--base develop`, the branch name GitHub accepts); `gh pr checks <pr> --watch`

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/679
- Title: fix(deploy): accept user-private group-writable source in rpg-host-maint and prune before CD disk check
- Base: develop   Head: fix/deploy/s35-cd-disk-guard
- Not merged: the owner merges in a granted window.



## Cost
- Sessions: 1 task lead (host-maint-source-fix), 2 subtask implementers (cd-precheck-prune, private-group-source), 1 integrator (this session)
- Models: claude-sonnet-5-5 implementer and QA (SAME_MODEL); lead and review claude-opus-5-5
- Tokens: not recorded

VERDICT (round 2 QA): PASS
