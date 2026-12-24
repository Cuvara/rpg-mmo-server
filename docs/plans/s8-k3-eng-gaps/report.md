BLOCKED: server PR https://github.com/Cuvara/rpg-mmo-server/pull/652 conflicts with develop (backend/deploy/CHANGELOG.md), so backend CI never ran; hub PR https://github.com/Cuvara/StudioHub/pull/46 CI green 5/5; integration QA PASS at 76c7116e7a, gate READY_FOR_PR

# Run report - s8-k3-eng-gaps / server (integration)

Candidate SHA: 76c7116e7af9a66b4aa5b471228387e2aa81854f   (`git rev-parse HEAD` in the QA tree: 76c7116e7af9a66b4aa5b471228387e2aa81854f - equal)
QA agent: claude (claude-opus-5-5, integrator session; Orca unreachable since about 06:20Z 2026-12-23, Claude Code Agent-tool fallback)   Implementers: alert-coverage: claude, alert-vm: claude, backup-launch-host: claude
Tree: C:/Workspaces/UnityIndie/feat-deploy-k3-eng-gaps-server (branch feat/deploy/k3-eng-gaps, base origin/develop 358aad27, 20 commits, 104 files). Linux suites ran on a `git archive` copy of the candidate SHA in WSL Ubuntu (/tmp/qa-s8-int-76c7116).

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| alert-coverage | host-down-probe workflow and script exist, run only on schedule and workflow_dispatch, read target and webhook from secrets, never print either (tests prove redaction) | PASS | `.github/workflows/host-down-probe.yml` `on:` has `schedule` + `workflow_dispatch` only; secrets only as step env values; `monitoring/host-probe/host_probe.py`; tests `test_up_and_down_runs_leak_nothing`, `test_unresolvable_host_name_is_redacted`, `test_github_actions_masks_first_and_only_there`, `test_delivery_error_text_is_redacted`, `test_http_error_text_is_redacted`, `test_every_secret_reference_is_an_env_value` (all in the 73 passed) |
| alert-coverage | one outage = one down + one recovery message (tests); drill mode posts a labelled message through the real path | PASS | `test_one_outage_is_one_down_and_one_recovered`, `test_second_down_run_is_deduplicated`, `test_drill_sends_one_labelled_message_and_leaves_state`, `test_drill_does_not_suppress_a_real_transition` |
| alert-coverage | host with a registered tenant and no running watch is NOT READY (tests); PILOT-ONBOARDING step 3.8 requires it | PASS | `test_check_tenant_without_watch_is_not_ready`, `test_check_docker_failing_is_not_ready`; `docs/PILOT-ONBOARDING.md:428` "### 3.8 Tenant watch (required)" |
| alert-coverage | TENANTS.md and MONITORING.md state the alert path for additional tenant hosts; no 'undecided' for gap 3 | PASS | `docs/TENANTS.md:2144` "Additional tenant hosts"; `docs/MONITORING.md:1141-1150` coverage split; `grep -i undecided` on both: 0 hits |
| alert-coverage | CICD.md and ONCALL.md list the new secrets by name only; deploy CHANGELOG entry | PASS | `docs/CICD.md:1415-1417`, `docs/ONCALL.md:144-152` (names, `gh secret set ... < /dev/stdin`, no values); `backend/deploy/CHANGELOG.md` [Unreleased] entries for host-down probe, `tenant.sh check`, gap 3 decision and the drill |
| alert-vm | drill record with one delivered host-down alert and its recovery for the test VM via the alert-coverage source | PASS | `docs/drills/2026-12-23-alert-coverage.md:45-46,178-180`: HTTP 200, message ids 1584958255560531974 / 1584958528374710384 |
| alert-vm | tenant watch running on every host carrying a tenant | PASS | record :47-50: `rpg-tenant-watch` running, `tenant.sh check` exit 0, registry 1 host (`l13-test-vm`), 0 tenants |
| alert-vm | alert path for additional tenant hosts configured or recorded as no host today | PASS | record :50 "No additional registered host or tenant-bearing host to cover today" |
| alert-vm | #455 and #579 commented; closed where met, otherwise remaining owner item named | PASS | `gh issue view`: #455 OPEN, comment 2026-12-22T16:46:43Z names remaining items (three rules, post-merge scheduled run, owner display check); #579 OPEN, comment 16:46:46Z names owner display check and post-merge dispatch |
| alert-vm | post-merge scheduled-run check listed as pending | PASS | record :19, :243-245 "PENDING - after the PR merges to develop" |
| backup-launch-host | `rpg-tenant-backup.timer` enabled with verified drop-ins and one recorded scheduled run | PASS | `docs/drills/2026-12-23-tenant-backup-launch-host.md:160-174` systemctl show (both drop-ins = deploy dir) before enable at 17:21:45; section 3: timer-fired run 04:52:32Z, `Result=success`, `ExecMainStatus=0`, manifest |
| backup-launch-host | restore drill repeated at the recorded realistic size with RPO, RTO and SMOKE=PASS | PASS (deviation recorded) | `docs/drills/2026-12-24-tenant-restore-realistic.md:34-103` target reduced in writing before the full seed (1.25 GB did not fit the disk; final 14,000 accounts, 214.7 MB set); :239 `SMOKE=PASS` sealed; :273-276 RPO 11 min 50 s (outside the expected 1-4 min, explained :282, :352-359), RTO 5 min 4.7 s |
| backup-launch-host | throwaway tenants and seeded data cleaned up; timer stays enabled | PASS | restore record :403-412, `deprovision-purge.log`, `purge.log`, `s3-rm.log`; backup record timer `UnitFileState=enabled` |
| backup-launch-host | CHANGELOG entry text handed to the run lead | PASS | `backend/deploy/CHANGELOG.md` [Unreleased] Added: timer install and realistic restore drill entries |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.ci/python-compile (run-checks.py --repo server --tier fast) | PASS | exit 0, 2.8 s; evidence run server-20261223T143754-60780-76db9805 |
| fast | server.monitoring/monitoring-parse | PASS | exit 0, 1.5 s |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged |
| external | server.ci/ci-run | HUMAN_REQUIRED -> step 4 | read with `gh pr checks` after the PR opens |
| external | server.monitoring/monitoring-up | HUMAN_REQUIRED | local-stack human gate; not named by the plan's checks |
| plan | pytest test_host_down_probe + test_tenant_watch_registration + test_tenant_watch_probe + test_monitoring_config (Linux/WSL) | PASS | 73 passed, 12 subtests passed, 0 failed (123.87 s) |
| plan | `bash backend/deploy/tests/tenant/tenant_test.sh` (Linux/WSL) | PASS | exit 0, RESULT=PASS (184 cases, 0 failures) |
| plan | `bash backend/deploy/tests/tenant/backup_test.sh` (Linux/WSL) | PASS | exit 0, RESULT=PASS (21 cases, 0 failures) |
| plan | `bash backend/deploy/tests/tenant/restore_test.sh` (Linux/WSL) | PASS | exit 0, RESULT=PASS (21 cases, 0 failures) |
| plan | `shellcheck -S error` on the 12 changed shell scripts (ShellCheck 0.9.0) | PASS | files=12 failing=0 |
| plan | workflow has no pull_request/push trigger, no secret value or host name | PASS | `on:` block read; IPv4/webhook grep 0 hits |
| plan | records contain no IP, host name, webhook URL, bucket name or secret | PASS | grep IPv4 (excluding loopback), `discord(app)?.com/api/webhooks`, `ec2-`, `amazonaws`, `ip-N-`, `s3://<name>`, `AKIA`, `AGE-SECRET-KEY`, local user name over the three records and directories: 0 hits (only `s3://` regex patterns inside redaction scripts and the `s3://<bucket>` placeholder) |
| plan | deploy hold taken and released around every VM step | PASS | alert-coverage `hold-set.json` / `cleanup-hold-clear.log`; backup 17:16:06/17:22:18 and 05:48:15/05:51:29; restore 02:47:40/03:23:57 |
| plan | R8 burn-in not interrupted | PASS | alert record :195-205 (135 samples, max recent gap 3624 s); backup record :152 hourly samples, no gap |

## Regressions
- Suites outside the owned paths that ran, with counts: `tenant_test.sh` runs every tenant sub-suite (184 cases, includes labels, logs, rotate, tier tests): 0 failures.

Failing at base: none attributed to the branch. Native Windows (Git Bash) runs of `test_tenant_watch_registration.py` (20 failed / 53 passed) and `tenant_test.sh` fail with `Tenant secrets identity must have no group or other permissions`: NTFS cannot hold mode 0600, an environment limit of this machine, not of the candidate. The same suites are green on Linux (above) and are graded there.
Fixed: none

## Edge and failure cases
- Repeated down runs - `test_second_down_run_is_deduplicated` - pass
- Drill during a real outage - `test_drill_does_not_suppress_a_real_transition` - pass
- Missing secrets - `test_missing_target_exits_2_naming_the_secret`, `test_missing_webhook_exits_2_naming_the_secret` - pass
- Error text with secrets (delivery/HTTP errors, unresolvable host) - redaction tests - pass
- Docker failing during `tenant.sh check` - `test_check_docker_failing_is_not_ready` - pass
- Provision failure keeps exit status and skips the check - `test_provision_failure_keeps_exit_status_and_skips_the_check` - pass
- `check` rejects `--apply` and a tenant id - `test_check_rejects_apply_and_tenant_id` - pass

## NOT_RUN
- server.monitoring/monitoring-up - `cd backend/deploy && make monitoring-up && make monitoring-targets` - local-stack human gate, not in the plan's checks
- CI on the PR - `gh pr checks <pr> --watch` - runs after the PR opens (step 4)

## Findings
- backend/deploy/CHANGELOG.md [Unreleased] Changed (gap 3 entry) and Added (host-down probe entry) low: they still say "nothing is deployed, no secret is set and no drill has run yet" / "Not deployed or drilled live yet", superseded by the later alert-coverage drill entry in the same section. Expected fix: drop those trailing sentences in a follow-up; not a blocker.
- docs/drills/2026-12-24-tenant-restore-realistic.md:273 info: measured RPO 11 min 50 s is above the written 1-4 min expectation; the record explains it (source-check pause) and states the backup path took 59.5 s. No fix needed.

## Gate
Command: `python3 -B 'C:\Workspaces\UnityIndie\rpg-factory\scripts\factory-pipeline.py' gate 'C:\Users\duycu\.claude\plans\s8-k3-eng-gaps.plan.json'`   Result: READY (Gate: READY_FOR_PR, exit 0)
- First run: NOT_READY, blocker `hub: integration tree ... has uncommitted changes` (stale hub blocker report). The run lead moved it out of the hub tree. Second run: NOT_READY, because this report was still untracked in the server tree (which also made `python-compile` STALE). With the report held aside, the fast tier re-ran (python-compile PASS 2.6 s, monitoring-parse PASS 1.0 s, canonical-checkout-guard PASS) and the third gate run was READY. The report was then restored and committed alone.
- Blockers: none
- Notes: server `ci-run` and `monitoring-up` HUMAN_REQUIRED; every task review is SAME_MODEL (Codex disabled by owner)
- Commands the gate printed: `git push -u origin feat/deploy/k3-eng-gaps` and `gh pr create --base <base> --head feat/deploy/k3-eng-gaps --title 'Close the K3 engineering hard-criteria gaps: ...' --body-file <report>` for StudioHub (base main) and rpg-mmo-server (base develop), then `gh pr checks <pr> --watch`

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/652 (opened 2026-12-23 08:05Z from report commit 7c3fc411)
- Title: Close the K3 engineering hard-criteria gaps: alert coverage (C5), tenant backups on the launch host (C3), Standard plan gate and resource-only offer text (C11/C7)
- Base: develop   Head: feat/deploy/k3-eng-gaps
- Companion StudioHub PR: https://github.com/Cuvara/StudioHub/pull/46 (base main, head feat/deploy/k3-eng-gaps at 46e6cbb, hub integration QA PASS at 46e6cbb)

## CI
Command: `gh pr checks <pr> --watch`

Server PR #652:
| Check | State | Link |
|---|---|---|
| SglIdentity.cs is fresh (SGL identity, push event) | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51282545694/job/158413498703 |
| CI - Backend, CI - dotnet and other pull_request workflows | not run | GitHub reports the PR `mergeable=CONFLICTING`, `mergeStateStatus=DIRTY`, so no pull_request workflow was triggered |

Conflict: `origin/develop` moved after the branch was cut (now at fe029dd4, PRs #649, #650 and #651 merged). `git merge-tree HEAD origin/develop` reports one conflicted file: `backend/deploy/CHANGELOG.md` (content conflict in `[Unreleased]`); `docs/MONITORING.md`, `docs/TENANTS.md` and `tests/test_tenant_watch_registration.py` auto-merge.

StudioHub PR #46: 5/5 pass, `mergeable=MERGEABLE`
| Check | State | Link |
|---|---|---|
| Build api image | pass (1m35s) | https://github.com/Cuvara/StudioHub/actions/runs/51282787702/job/158414296304 |
| Build console image | pass (1m33s) | https://github.com/Cuvara/StudioHub/actions/runs/51282787702/job/158414296853 |
| Build site image | pass (2m15s) | https://github.com/Cuvara/StudioHub/actions/runs/51282787702/job/158414296732 |
| Typecheck and unit tests | pass (33m39s) | https://github.com/Cuvara/StudioHub/actions/runs/51282787702/job/158414296733 |
| Playwright journeys | pass (18m1s) | https://github.com/Cuvara/StudioHub/actions/runs/51282787702/job/158414296871 |

Final state: server not run - PR #652 conflicts with develop (backend/deploy/CHANGELOG.md), backend CI never triggered; hub green.

Next step (run lead): merge `origin/develop` into `feat/deploy/k3-eng-gaps` in the server integration checkout and resolve the `[Unreleased]` CHANGELOG conflict (keep both sides' entries). Then re-run QA on the new HEAD (the changed tree invalidates the PASS at 76c7116e), re-run the gate, push, and watch `gh pr checks 652`. The integrator does not merge develop: its spec allows committing only this report.

## Cost
- Sessions: integrator 1 (this session; Orca unreachable since about 06:20Z 2026-12-23, Claude Code Agent-tool fallback); task sessions as recorded per task in the pipeline state
- Models: integrator claude-opus-5-5 (default effort; the Agent tool cannot set effort)
- Tokens: not recorded

VERDICT: BLOCKED
