PASS: https://github.com/Cuvara/rpg-mmo-server/pull/662, CI green (15/15 checks pass)

# Run report - s17-s13-followups / server (integration)

Candidate SHA: 6c4e0494e27efff4dc453abb19164549df2eeed7   (`git rev-parse HEAD` in the QA tree: 6c4e0494e27efff4dc453abb19164549df2eeed7 - equal)
QA agent: claude   Implementers: srv-vm-bootstrap-logcaps: claude
Tree: integration checkout of chore/mvp/s17-s13-followups (linked worktree)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| srv-vm-bootstrap-logcaps | fresh-VM bootstrap keeps log caps | PASS | `backend/deploy/tests/test_bootstrap_host_install.py`: Ran 11 tests, OK. `test_fresh_vm_keeps_the_log_caps`, `test_existing_daemon_json_is_merged_not_replaced`, `test_rerun_changes_and_restarts_nothing`, `test_running_containers_block_the_docker_restart`, `test_rejected_daemon_json_is_never_installed` drive the real block extracted from `backend/deploy/aws/bootstrap/bootstrap.sh` (`stage_host_installers`, `install_staged_host_files`, `restart_docker_if_idle`). The journald drop-in and the merged daemon.json are now copied by the `files` phase; before, only `/etc/rpg-mmo`, `/usr/local/sbin` and `/etc/systemd/system` were copied. |
| srv-vm-bootstrap-logcaps | runtime dir collision cannot refuse provisioning | PASS | `tenant_runtime_root` in `backend/deploy/tenant/secrets.sh` defaults to `<prefix>-<uid>`, mirrored in `tenant/purge-state.py` and `host/sync-tenant-tree.sh`. secrets_test.sh cases 72 to 77 PASS, including "73 PASS a legacy shared root owned by another account does not block the default; named explicitly it still refuses" and "75 PASS a per-account default root owned by another uid still refuses". secrets_test.sh: RESULT=PASS (77 cases, 0 failures). |

## Checks
`run-checks.py --repo server --paths <20 changed files> --tier fast --dry-run` printed "Checks: none registered for these paths - nothing to verify." (no registry check covers backend/deploy), so the task's named checks were run directly, in WSL Ubuntu (Python 3.12.3). They are the same commands CI runs in `.github/workflows/ci.yml`.
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | `python3 -B -m unittest discover -s backend/deploy/tests -p "test_*.py"` | PASS | Ran 657 tests in 100.555s, OK (skipped=13), exit 0 |
| fast | `bash backend/deploy/tests/tenant/tenant_test.sh` | PASS | RESULT=PASS (193 cases, 0 failures), exit 0; inner suites include secrets 77/0, deploy 80/0, rotate 31/0, backup 37/0, restore 21/0, export 31/0, purge 29/0, prune_retired 18/0, watch 25/0 |
| fast | `python3 -B -m unittest test_bootstrap_host_install test_disk_hygiene_install test_burn_in_collect_install test_disk_hygiene test_sudoers_backup` | PASS | Ran 202 tests, OK (skipped=11) |
| fast | `bash -n` on bootstrap.sh, tenant/*.sh, host/sync-tenant-tree.sh, the two changed test scripts; `shellcheck -S error` on bootstrap.sh, tenant/secrets.sh, tenant/tenant.sh, tenant/lib.sh, host/sync-tenant-tree.sh; `py_compile tenant/purge-state.py` | PASS | no syntax error, shellcheck error level clean, py_compile ok |
| external | CI green | PASS | PR #662: 15 of 15 checks pass (see CI below) |

## Regressions
- Suites outside the owned paths that ran, with counts: the whole `backend/deploy/tests` Python suite (657 tests, OK) and the whole tenant shell suite (193 cases, 0 failures).

Failing at base: none
Fixed: none

## Edge and failure cases
- Existing host daemon.json is merged, not replaced - `test_existing_daemon_json_is_merged_not_replaced` - PASS
- Rerun is idempotent and restarts nothing - `test_rerun_changes_and_restarts_nothing` - PASS
- Running containers or failing `docker ps` block the dockerd restart - `test_running_containers_block_the_docker_restart`, `test_failing_docker_ps_blocks_the_docker_restart` - PASS
- `dockerd --validate` rejection leaves the host file untouched - `test_rejected_daemon_json_is_never_installed` - PASS
- Explicit TENANT_RUNTIME_DIR owned by another uid still refuses, with a per-account hint - secrets_test.sh case 74 - PASS
- Legacy-root tenant migration: partial recreations refuse while mounted; start moves it; stop and deprovision remove the legacy copy - secrets_test.sh cases 76, 77 - PASS
- Purge covers the legacy subtree only when this account owns the legacy root - purge_test.sh 29/0 - PASS

## NOT_RUN
- Live VM bootstrap - no VM access in this plan; follow-up: re-bootstrap a VM and confirm `/etc/docker/daemon.json` log caps and the journald drop-in are present, and `docker info` shows the json-file log driver.

## Findings
- none

## Gate
Command: `factory-pipeline.py gate s17-s13-followups.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr, exit 0)
- Blockers: none (notes only: every task SAME_MODEL review, Codex off for this plan)
- Commands the gate printed: `git push -u origin chore/mvp/s17-s13-followups`; `gh pr create --base origin/develop --head chore/mvp/s17-s13-followups --title 's13 follow-ups: StudioHub installation proof check, hub docs, VM bootstrap log caps, runbooks, drill EngineContract' --body-file <report.md>`; `gh pr checks <pr> --watch`

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/662
- Title: s13 follow-ups: StudioHub installation proof check, hub docs, VM bootstrap log caps, runbooks, drill EngineContract
- Base: develop   Head: chore/mvp/s17-s13-followups

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| Publish AOT | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697002/job/159906848859 |
| Build gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697044/job/159905874465 |
| Build smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697044/job/159905874602 |
| Integration tests / backend/integration_test | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697044/job/159904051694 |
| Test nakama / backend/nakama | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697044/job/159903359293 |
| Test loadtest / backend/loadtest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697044/job/159903359243 |
| Test smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697044/job/159903359326 |
| Test gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697044/job/159903359386 |
| Test verify probe / backend/deploy/k8s/verify/probe | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697044/job/159903359217 |
| Test deploy contracts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697044/job/159902677058 |
| Test shared / backend/shared | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697044/job/159902677189 |
| Proto bindings up to date | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697044/job/159902677119 |
| Test deploy shell scripts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697044/job/159902676867 |
| Test & Build | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697002/job/159902676768 |
| PostgreSQL and Redis restore rehearsal | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51725697007/job/159902676231 |

Final state: green - 15 of 15 checks pass at e17a01ff (the report-only commit after it touches docs/ only)

## Cost
- Sessions: task leads and verify sessions per the plan state, plus this integrator session
- Models: claude-opus-5-5 for every session (Codex off for this plan)
- Tokens: not recorded

## Follow-ups
- Live VM check (no VM access in this plan): re-bootstrap a VM, then confirm `/etc/docker/daemon.json` carries the json-file log caps, `/etc/systemd/journald.conf.d/60-rpg-disk-hygiene.conf` is present, and `docker info` shows the json-file log driver.
- Live tenant host check: after the per-account runtime default lands, run `tenant.sh start <id> --apply` for each tenant still on the legacy `/dev/shm/rpg-mmo-tenants` root so it moves to the per-account root.

VERDICT: PASS
