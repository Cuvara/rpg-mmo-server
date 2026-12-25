PASS: <PR URL pending>, CI <pending>

# Run report - s31-management-features / server (integration)

Candidate SHA: ee4fa86ae6e0c356b85777100b94e1df5f5b468f   (`git rev-parse HEAD` in the QA tree: ee4fa86ae6e0c356b85777100b94e1df5f5b468f - equal)
QA agent: claude   Implementers: disk-hygiene-gaps: claude (claude-sonnet-5-5), disk-hygiene-install-env: claude (claude-sonnet-5-5)
Tree: server integration worktree (branch docs/mgmt/s31-management-features, base origin/develop @ 7e1ed699, the merge of PR #671)

This PR is the follow-up to the merged PR #671. It carries the disk-hygiene-install-env task and the updated run report.
Diff against origin/develop: 8 files (+1130 / -94): backend/deploy/CHANGELOG.md, backend/deploy/docs/RUNBOOK-CLOUD-VM.md,
backend/deploy/host/disk-hygiene.env.example, backend/deploy/host/disk-hygiene.sh, backend/deploy/host/install-disk-hygiene.sh,
backend/deploy/tests/test_disk_hygiene.py, backend/deploy/tests/test_disk_hygiene_install.py, docs/plans/s31-management-features/report.md.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| disk-hygiene-gaps | tenant and control-plane images pruned with the keep rules, covered by tests | PASS | shipped in PR #671; keep-rule tests still pass, e.g. test_tenant_and_control_plane_ids_stay_kept_next_to_the_rollback_rule (244 passed in the Linux run) |
| disk-hygiene-gaps | df alert threshold reported and tested | PASS | shipped in PR #671; disk_alert tests in tests/test_disk_hygiene.py pass in the same run |
| disk-hygiene-gaps | read-only probe for timer state and the .local breakdown | PASS | shipped in PR #671 (host/disk-hygiene-probe.sh); probe tests pass; bash -n clean |
| disk-hygiene-gaps | dry run stays the default; runbook and CHANGELOG updated | PASS | host/disk-hygiene.sh keeps `MODE=dry-run` and only `--apply` switches; test_a_rootless_dry_run_prunes_nothing_and_counts_the_idle_daemon and test_dry_run_prints_the_choice_and_writes_nothing pass |
| disk-hygiene-install-env | fresh install writes or detects both values, covered by tests | PASS | test_fresh_install_detects_tenant_state_in_the_private_tree, test_detects_tenant_state_from_tenant_backup_env_under_root, test_control_plane_repos_are_detected_from_docker_output, test_nothing_detected_writes_no_key_and_names_the_default |
| disk-hygiene-install-env | existing operator values are never overwritten, covered by a test | PASS | test_existing_operator_values_are_never_overwritten, test_only_the_missing_key_is_appended_to_an_existing_file, test_second_run_after_detection_changes_nothing |
| disk-hygiene-install-env | runbook, env example and CHANGELOG updated | PASS | CHANGELOG.md [Unreleased] "Disk hygiene install env and image keep rules"; RUNBOOK-CLOUD-VM.md "Disk hygiene (timer)"; host/disk-hygiene.env.example (+31) |
| disk-hygiene-install-env | rootless runner docker pruned only with no Runner.Worker running, capped, never volumes, covered by tests | PASS | host/disk-hygiene.sh `pgrep -a -x Runner.Worker` gate with per-daemon re-check; test_a_running_worker_skips_every_rootless_daemon_in_both_modes, test_a_pgrep_failure_skips_the_rootless_step_fail_closed, test_a_worker_that_starts_after_the_gate_is_caught_by_the_re_check, test_the_rootless_step_never_runs_a_volume_or_system_prune, test_an_idle_rootless_daemon_gets_the_aged_all_images_prune_and_the_capped_cache_prune |
| disk-hygiene-install-env | unused tagged images in other repositories pruned under the keep rules, covered by tests | PASS | test_the_rollback_image_of_an_in_use_id_in_another_repository_is_kept, test_without_an_in_use_id_only_the_newest_is_kept, test_a_rollback_kept_for_another_reason_is_not_counted_and_never_crosses_repositories, test_an_unused_rollback_image_is_only_counted_in_a_dry_run |

## Checks
`run-checks.py --repo server --tier fast --dry-run --paths <8 changed files>`: "Checks: none registered for these paths - nothing to verify." The plan's checks were run directly:
| Tier | Check | State | Evidence |
|---|---|---|---|
| plan | python -m pytest backend/deploy/tests/test_disk_hygiene.py backend/deploy/tests/test_disk_hygiene_install.py (WSL Ubuntu, one run) | PASS | 244 passed, 126 subtests passed in 403.02s |
| plan | bash -n backend/deploy/host/*.sh (covers install-disk-hygiene.sh and disk-hygiene.sh) | PASS | 7 files, 0 failed |

The run set RPG_FACTORY_WORKSPACE to the workspace root. The task lead counts (201 + 43 = 244) match.

## Regressions
- none run beyond the plan's suites - the change is confined to backend/deploy/host, docs, CHANGELOG and the two test files. CI runs the full repo suites below.

Failing at base: test_disk_hygiene.py on native Windows Python (FAIL_AT_BASE, environment) - the script validates paths against `^/...` and Windows temp dirs fail it. The suite is documented as Linux-only; the WSL run above is the graded evidence.
Fixed: none

## Edge and failure cases
- pgrep missing or failing - test_a_missing_pgrep_skips_the_rootless_step, test_a_pgrep_failure_skips_the_rootless_step_fail_closed - rootless step skipped (fail closed).
- Worker starting after the gate - test_a_worker_that_starts_after_the_gate_is_caught_by_the_re_check - daemon skipped.
- Invalid rootless image ages - test_invalid_rootless_image_ages_are_usage_errors - exit 2.
- Docker failing or missing during install detection - test_docker_failing_or_missing_is_not_fatal - install continues, nothing detected.
- Non-absolute tenant-backup.env values and bare image ids - test_tenant_backup_env_values_that_are_not_absolute_are_ignored, test_docker_output_with_only_bare_ids_detects_nothing - ignored.
- Bad installer option values - test_bad_option_values_exit_2_and_write_nothing - exit 2, no write.

## NOT_RUN
- Install or --apply on the test VM - human-gated by the plan, not run.

## Findings
- backend/deploy/tests/test_disk_hygiene.py nit: the suite does not skip on non-POSIX hosts, so a native Windows run reports failures instead of a skip; pre-existing, documented as Linux-only. | otherwise none

## Runs
- Earlier integrator runs delivered PR #671 (disk-hygiene-gaps), now merged into develop.
- Integrator run at ee4fa86a (2026-12-25): integration QA PASS recorded; gate NOT READY on an uncommitted hub report.
- Integrator re-dispatch (2026-12-26): HEAD unchanged at ee4fa86a; QA checks re-run (counts above), gate READY, report committed, new PR opened. The hub leg is done (its PR merged) and is not delivered here.

## Gate
Command: `factory-pipeline.py gate <plan>`   Result: READY (Gate: READY_FOR_PR, deliver: pr, exit 0) at ee4fa86a
- Blockers: none. NOTE lines: SAME_MODEL verify notes for every task (codex unavailable); hub QA covers its HEAD.
- Commands the gate printed: `git push -u origin docs/mgmt/s31-management-features`, `gh pr create --base origin/develop --head docs/mgmt/s31-management-features --title '...' --body-file <final report.md>`, `gh pr checks <pr> --watch` (hub commands skipped: hub done)

## PR
- URL: pending
- Title: Management features for operators and customers: gap inventory, tenant/stack delete, demo stack cleanup
- Base: develop   Head: docs/mgmt/s31-management-features

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | pending | - |

Final state: pending

## Cost
- Sessions: task leads, implement, review and QA sessions per task, plus integrator sessions (see the plan status)
- Models: implement claude-sonnet-5-5 high; lead claude-opus-5-5 medium; review claude-opus-5-5 high; QA claude-sonnet-5-5 high; integrator claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
