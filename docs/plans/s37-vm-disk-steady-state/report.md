PASS: PR pending, CI pending

# Run report - s37-vm-disk-steady-state / server (integration)

Candidate SHA: d033d7c05b6f59a3d84eb8573a19bb93169dc077   (`git rev-parse HEAD` in the QA tree: d033d7c05b6f59a3d84eb8573a19bb93169dc077 - equal)
QA agent: claude   Implementers: disk-steady-state (rootless-busy-prune, cd-rebuild-size)
Tree: C:/Workspaces/UnityIndie/fix-deploy-s37-vm-disk-steady-state

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| disk-steady-state | rootless prune runs while runners busy, never removes images used by containers | PASS | `backend/deploy/host/disk-hygiene.sh` rootless_step: image prune (`image prune -a --filter until=2h`, Docker never removes an image a container uses) and builder prune run even when busy; volume prune stays idle-only with a busy re-check. Tests `test_cd_scope_busy_user_gets_busy_safe_pruning_in_both_modes`, `test_busy_user_in_all_scope_still_gets_image_and_cache_pruning`, `test_rootless_cache_age_is_configurable_while_busy` pass |
| disk-steady-state | stale buildx builders pruned | PASS | `rootless_stale_builders` removes rootless `buildx_buildkit_*` moby/buildkit containers older than BUILDX_STALE_DAYS (default 2) through `buildx rm` or exact container + `<name>_state` volume; running builders need an idle user. 15 stale-builder tests pass (e.g. `test_known_stale_builder_is_removed_through_buildx_and_stays_gone_next_run`, `test_running_stale_orphan_is_kept_if_user_becomes_busy_before_removal`, `test_failed_stale_container_removal_keeps_its_state_volume`) |
| disk-steady-state | prune before the CD free-space gate | PASS | `.github/workflows/cd.yml:725` "Prune superseded CD images before the disk check" precedes `:738` "Check free disk space"; `test_disk_gate_decides_after_every_prune_outcome` (prune status 0/4/75/1/2 x 5/6 GiB) and the order test pass |
| disk-steady-state | rebuild size reduction implemented or documented with numbers | PASS | `backend/deploy/docs/CICD.md` "Realtime rebuild disk budget (2026-12-26)": ~6 GB per rebuild, 4-5 GB/h rootless refill, 6 GiB gate, drill figures (0.41 GiB free, 2.877 GB cache recovered, 0 B dangling), options table; explicitly claims no measured reduction (documented path) |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | python-compile (server.ci, run-checks.py --paths .github/workflows/cd.yml) | PASS | exit 0 |
| fast | canonical-checkout-guard | PASS | canonical checkout unchanged |
| task | actionlint .github/workflows/cd.yml | PASS | exit 0, no output |
| task | pytest test_disk_hygiene.py test_disk_hygiene_install.py test_host_maint.py test_cd_disk_guard.py test_cd_deploy.py test_bootstrap_host_install.py -q (WSL Ubuntu, Python 3.12.3, pytest 9.0.3) | PASS | 395 passed, 469 subtests passed in 45.03s |
| task | bash -n on edited shell files | PASS | disk-hygiene.sh, host/disk-hygiene.env.example, aws/bootstrap/templates/disk-hygiene.env.example: rc 0 each |
| external | CI green (ci-ok) | pending | runs after push in step 4 of the integrator spec |

## Regressions
- The six deploy suites above cover host maintenance, install, bootstrap and CD deploy beyond the owned paths: 395 passed.
- The same suites run under native Windows Python report 376 failed / 193 passed: these tests drive bash scripts with POSIX paths ("invalid value for DISK_HYGIENE_DOCKER_ROOT") and are Linux-only; test_cd_disk_guard.py alone passes natively (15 passed). Not a regression; Linux (WSL) is the authoritative run.

Failing at base: none
Fixed: none

## Edge and failure cases
- Busy user during prune: busy-safe image/cache prune, volume prune skipped - tests above - pass
- pgrep failure (fail closed) and user turning busy before stale builder removal - `test_running_stale_orphan_is_kept_if_user_becomes_busy_before_removal` - pass
- Unreadable metadata / running state / creation time keeps the builder - three tests - pass
- Ambiguous builder names keep the container - test - pass
- Invalid age values are usage errors; age 0 disables stale discovery - tests - pass
- CD gate decides on free space for every prune exit code - test - pass

## NOT_RUN
- VM measurement of cold vs warm rebuild - needs an owner-granted VM window - documented as future work in CICD.md

## Findings
- none

## Gate
Command: `factory-pipeline.py gate s37-vm-disk-steady-state.plan.json`   Result: READY (Gate: READY_FOR_PR)
- Blockers: none (first gate run reported `python-compile STALE`; re-ran python-compile on the integrated tree, PASS, then READY)
- Notes: `ci-run HUMAN_REQUIRED` (resolved by the CI section below)
- Commands the gate printed: `git push -u origin fix/deploy/s37-vm-disk-steady-state`, `gh pr create --base 0ed2d128 ...` (base SHA is the tip of `develop`; the PR uses `--base develop`), `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: VM disk steady state: rootless CI prune while busy, leaked buildx builders, smaller CD rebuilds
- Base: develop   Head: fix/deploy/s37-vm-disk-steady-state

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | pending | - |

Final state: pending

## Cost
- Sessions: task leads, implementers and reviewers per the plan state, plus this integrator session
- Models: integrator claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
