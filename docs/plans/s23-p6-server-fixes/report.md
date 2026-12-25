PASS: https://github.com/Cuvara/rpg-mmo-server/pull/668, CI green (15 of 15 checks pass)

# Run report - s23-p6-server-fixes / server (integration)

Candidate SHA: 5a16d4186020a63d433f1c9e15970f5d94637cca   (`git rev-parse HEAD` in the QA tree: 5a16d4186020a63d433f1c9e15970f5d94637cca - equal)
QA agent: claude (claude-opus-5-5)   Implementers: tenant-tree-unify: claude claude-opus-5-5, host-disk-retention: claude claude-sonnet-5-5
Tree: C:/Workspaces/UnityIndie/fix-deploy-s23-p6-server-fixes (integration checkout, branch fix/deploy/s23-p6-server-fixes)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| tenant-tree-unify | a runner-provisioned tenant gets watch targets scraped and a nightly backup | PASS | docker-compose.yml mounts `${TENANT_PLATFORM_DIR:-.}/tenant/watch:/watch-platform:ro` into tenant-watch and prometheus-tenant; prometheus-tenant.yaml file_sd reads `/watch/*.json` and `/watch-platform/*.json`; tenant-watch.sh probes both dirs. test_tenant_watch_probe `test_two_trees_are_both_probed`, `test_duplicate_id_first_dir_wins` ok; test_tenant_watch_registration `test_check_platform_tenants_with_the_mount_is_ready` and 7 more platform cases ok; backup-tenants.sh reads `$TENANT_PLATFORM_DIR/tenant/state/tenants.tsv` with that tree's identity; backup_test.sh `platform_both_trees` (log line `tenant gamma: success (offsite); tree platform`) inside backup_test.sh RESULT=PASS (47 cases, 0 failures) |
| tenant-tree-unify | operator-provisioned tenants unchanged | PASS | Without TENANT_PLATFORM_DIR both mounts resolve to the same dir (Prometheus dedupes identical targets, tenant-watch skips identical duplicates silently); backup_test.sh `platform_unset` (platform tree on disk ignored, no `tree` note in output) and `platform_same_dir` pass; test_tenant_watch_registration `test_check_platform_unset_ignores_a_platform_tree_and_inspects_once` ok; all pre-existing backup/watch cases still pass |
| host-disk-retention | prune never removes an image a running stack uses | PASS | disk-hygiene.sh `load_image_state` builds `protected` from `docker inspect .Image` of `docker ps -aq` (any state) and fails closed; step 3b keeps every protected ID (`unused_images_kept_in_use`), removes only by `<repo>:<tag>`, never forced. test_disk_hygiene `test_an_image_used_by_a_running_or_a_stopped_container_is_never_removed`, `test_in_use_stays_absolute_when_it_is_also_a_rollback_candidate`, `test_no_command_ever_uses_a_wide_prune_force_or_volume` ok |
| host-disk-retention | dry run prints what it would free | PASS | disk-hygiene.sh prints `disk-hygiene: dry run would free about ...` before the summary in dry run only; test_disk_hygiene `test_the_dry_run_prints_the_exact_would_free_line_before_the_summary`, `test_an_apply_run_has_the_same_estimates_but_no_would_free_line`, `test_the_build_cache_estimate_*` (4 cases), `test_the_journal_estimate_never_goes_below_zero_and_is_unknown_for_odd_output` ok |

## Checks
`run-checks.py --repo server --tier fast --paths <23 files of origin/develop...HEAD>` (evidence server-20261225T192256-11096-5bc9c8d3.json):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.deploy-compose shell-syntax | PASS | exit 0 |
| fast | server.deploy-compose compose-config | PASS | exit 0 |
| fast | server.monitoring monitoring-parse | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |
| extended | server.deploy-compose compose-passthrough-tests | HUMAN_REQUIRED | extended, not named by the plan (no gameserver env edits) |
| external | flow-check, publish-images, monitoring-up | HUMAN_REQUIRED | external (local stack / CD); no local docker per owner note |

Plan-named checks, run under WSL bash:
| Check | State | Evidence |
|---|---|---|
| backend/deploy/tests/tenant/tenant_test.sh | PASS | `RESULT=PASS (195 cases, 0 failures)`, exit 0; includes backup_test.sh 47/0, watch_test.sh 25/0, entrypoint_compat (nakama TLS ON line printed once, equals Compose line), offsite 187/0 |
| python3 -m unittest discover -s backend/deploy/tests -p "test_*.py" (host unit tests, same command as ci.yml) | PASS | `Ran 703 tests`, `OK (skipped=13)`, exit 0 |
| per-module: test_disk_hygiene / test_disk_hygiene_install / test_tenant_watch_probe / test_tenant_watch_registration / test_monitoring_config | PASS | 138 / 25 / 11 / 31 / 12 tests, all OK |
| CI green (both tasks) | PASS | PR #668: 15 of 15 checks pass (see CI below) |

## Regressions
- Whole backend/deploy/tests Python suite (703 tests, 13 skipped) and the whole tenant_test.sh aggregate (195 cases) ran, covering suites outside the owned paths: 0 failures.

Failing at base: none
Fixed: none

## Edge and failure cases
- Platform registry unreadable - test_check_platform_registry_unreadable_is_not_ready_never_zero - not ready, never 0 tenants
- Platform tenants without the watch mount / watch not running - two registration tests - not ready
- Platform store opened with the wrong identity - backup_test.sh platform_wrong_identity - that tenant fails only, nothing dumped
- Same tenant id in both trees - tenant-watch first dir wins (probe test); backup refuses that id only (registry step, failed manifest row)
- Image size, runner entry size, journal output unreadable - estimate tests - estimate `?`, never fatal
- Held run - test_a_held_run_reports_every_estimate_as_unknown_and_prints_no_would_free_line - ok
- Dry run mutates nothing, takes no lock - test_dry_run_is_default_and_calls_no_mutating_command, test_a_dry_run_takes_no_lock_and_never_opens_the_lock_file - ok

## NOT_RUN
- CI - not run at QA time (branch not pushed); ran after the gate on PR #668: 15 of 15 pass
- flow-check / monitoring-up - `make flow-up && make flow-check` - external, no local docker (owner note)

## Findings
- none

## Gate
Command: `factory-pipeline.py gate s23-p6-server-fixes.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr, exit 0)
- Blockers: none
- Notes: open checks reported: compose-passthrough-tests STALE (extended, not named by the plan), flow-check, publish-images and monitoring-up HUMAN_REQUIRED (external); both tasks verified SAME_MODEL (codex unavailable)
- Commands the gate printed: `git push -u origin fix/deploy/s23-p6-server-fixes`; `gh pr create --base origin/develop --head fix/deploy/s23-p6-server-fixes --title 'P6 dry-run fixes in rpg-mmo-server deploy: watch mount, backup tree, nakama TLS log, disk hygiene' --body-file <report>` (run with `--base develop`)

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/668
- Title: P6 dry-run fixes in rpg-mmo-server deploy: watch mount, backup tree, nakama TLS log, disk hygiene
- Base: develop   Head: fix/deploy/s23-p6-server-fixes

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| Publish AOT | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269090/job/160097714360 |
| Build smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269127/job/160096761771 |
| Build gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269127/job/160096761867 |
| Integration tests / backend/integration_test | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269127/job/160095175082 |
| Test loadtest / backend/loadtest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269127/job/160094453625 |
| Test gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269127/job/160094453612 |
| Test nakama / backend/nakama | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269127/job/160094453619 |
| Test smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269127/job/160094453595 |
| Test verify probe / backend/deploy/k8s/verify/probe | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269127/job/160094453630 |
| Proto bindings up to date | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269127/job/160093880920 |
| Test & Build | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269090/job/160093880543 |
| Test deploy shell scripts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269127/job/160093881221 |
| Test deploy contracts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269127/job/160093881367 |
| Test shared / backend/shared | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269127/job/160093881352 |
| PostgreSQL and Redis restore rehearsal | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51785269067/job/160093880508 |

Final state: green - 15 of 15 checks pass (including Test deploy shell scripts offline and Test deploy contracts offline, which run tenant_test.sh and the backend/deploy/tests unittest suite)

## Cost
- Sessions: 1 integrator session (QA, gate, report, PR, CI); task lead and verify sessions not counted here
- Models: integrator claude-opus-5-5; implementers tenant-tree-unify claude-opus-5-5 high, host-disk-retention claude-sonnet-5-5 high; reviews and task QA claude (SAME_MODEL)
- Tokens: not recorded

VERDICT: PASS
