PASS: https://github.com/Cuvara/rpg-mmo-server/pull/671, CI green (15/15 checks pass)

# Run report - s31-management-features / server (integration)

Candidate SHA: 3de60eca653a1dbd188865468965a98fa6de218e   (`git rev-parse HEAD` in the QA tree: 3de60eca653a1dbd188865468965a98fa6de218e - equal)
QA agent: claude   Implementers: disk-hygiene-gaps: claude (claude-sonnet-5-5)
Tree: server integration worktree (branch docs/mgmt/s31-management-features, base origin/develop @ 770e5b22)

Diff against origin/develop: 9 files under backend/deploy/ (+1797 / -46): CHANGELOG.md, docs/RUNBOOK-CLOUD-VM.md,
host/disk-hygiene-probe.sh (new), host/disk-hygiene.env.example, host/disk-hygiene.sh, host/install-disk-hygiene.sh,
systemd/rpg-disk-hygiene.service, tests/test_disk_hygiene.py, tests/test_disk_hygiene_install.py.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| disk-hygiene-gaps | tenant and control-plane images pruned with the keep rules, covered by tests | PASS | keep set from DISK_HYGIENE_TENANT_STATE_DIRS and DISK_HYGIENE_CONTROL_PLANE_REPOS in host/disk-hygiene.sh; tests such as test_without_a_running_control_plane_the_newest_image_is_kept and test_without_the_control_plane_setting_its_rollback_image_is_not_protected pass in the 184-test Linux run |
| disk-hygiene-gaps | df alert threshold reported and tested | PASS | host/disk-hygiene.sh read_df (line 297) and the disk_alert=ok/low/unknown summary against DISK_HYGIENE_ALERT_MIN_FREE / DISK_HYGIENE_ALERT_MAX_USE_PCT, exit 4 on --apply when low; covered in tests/test_disk_hygiene.py (184 passed) |
| disk-hygiene-gaps | read-only probe for timer state and the .local breakdown | PASS | new host/disk-hygiene-probe.sh: no rm/docker rmi/systemctl start-stop/redirect-to-file in the script (grep); probe tests use fake systemctl/journalctl/du (DISK_HYGIENE_PROBE_* overrides) and pass |
| disk-hygiene-gaps | dry run stays the default; runbook and CHANGELOG updated | PASS | host/disk-hygiene.sh:76 `MODE=dry-run`, only `--apply` switches; CHANGELOG.md [Unreleased] Added entry; RUNBOOK-CLOUD-VM.md "Disk hygiene (timer)" (+173 lines) |

## Checks
`run-checks.py --repo server --tier fast --dry-run --paths <9 changed files>`: "Checks: none registered for these paths - nothing to verify." The plan's checks were run directly:
| Tier | Check | State | Evidence |
|---|---|---|---|
| plan | python -m pytest backend/deploy/tests/test_disk_hygiene.py (Linux, WSL Ubuntu, Python 3.12.3, pytest 9.0.3) | PASS | 184 passed, 93 subtests passed in 168.93s |
| plan | bash -n backend/deploy/host/*.sh | PASS | 7 files, 0 failed (Git Bash and WSL bash) |
| plan | python -m pytest backend/deploy/tests/test_disk_hygiene_install.py | PASS | Windows Python 3.14: 27 passed, 6 subtests passed in 46.38s; WSL: 27 passed, 6 subtests passed in 74.58s |

All runs set RPG_FACTORY_WORKSPACE to the local workspace root (Windows path, and its /mnt/ form in WSL).

## Regressions
- none run beyond the plan's suites - the change is confined to backend/deploy/host, systemd, docs and the two test files.

Failing at base: test_disk_hygiene.py on native Windows Python (FAIL_AT_BASE, environment) - the script validates DISK_HYGIENE_DOCKER_ROOT and other paths against `^/...`, and Windows temp dirs (drive-letter paths) fail it. At origin/develop 770e5b22 (exported with git archive to a temp dir): 156 failed, 20 passed, 4 skipped. At the candidate: 188 failed, 46 passed, 4 skipped (failure count includes subtests). The CHANGELOG states the suite is Linux-only and runs in WSL on Windows; the Linux run above is the graded evidence.
Fixed: none

## Edge and failure cases
- Invalid DISK_HYGIENE_DOCKER_ROOT values (relative, space, semicolon) - test_disk_hygiene.py validation tests - rejected, exit 2.
- Missing docker root on --apply - test with DISK_HYGIENE_DOCKER_ROOT=<root>/gone - covered, passes.
- Unreadable tenant state fails closed (tenant_state_failed=1) - covered in the Linux run - passes.
- Textfile metrics target (DISK_HYGIENE_TEXTFILE) good and bad paths - covered - passes.
- Probe without systemctl/journalctl/du (no-such-* overrides) - covered - passes.

## NOT_RUN
- Install or --apply on the test VM - human-gated by the plan, not run.

## Findings
- backend/deploy/tests/test_disk_hygiene.py nit: the suite does not skip on non-POSIX hosts, so a native Windows run reports ~188 failures instead of a skip; pre-existing at base, documented as Linux-only. | otherwise none

## Runs
- Run 1 (integrator, 2026-12-25): integration QA at 3de60eca - PASS, recorded with the pipeline verdict. Gate NOT READY: the hub integration tree held its uncommitted run report.
- Run 2 (integrator re-run, 2026-12-25): HEAD unchanged at 3de60eca, so QA was not re-run and the run 1 evidence above stands. This run refreshed this report, removed local paths from it and committed it under the integrate lock.

## Gate
Command: `factory-pipeline.py gate <plan>`   Result: READY (Gate: READY_FOR_PR, deliver: pr, exit 0) at a0b49ac2 (report commit)
- Blockers: none. NOTE lines: server QA at 3de60eca covers HEAD a0b49ac2 (only run lead files changed since); SAME_MODEL verify notes for mgmt-inventory, demo-stack-cleanup and disk-hygiene-gaps (codex unavailable)
- Commands the gate printed: `git push -u origin docs/mgmt/s31-management-features`, `gh pr create --base develop --head docs/mgmt/s31-management-features --title '...' --body-file <final report.md>`, `gh pr checks <pr> --watch`

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/671
- Title: Management features for operators and customers: gap inventory, tenant/stack delete, demo stack cleanup
- Base: develop   Head: docs/mgmt/s31-management-features

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| Build gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543931/job/160196371505 |
| Build smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543931/job/160196371516 |
| Integration tests / backend/integration_test | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543931/job/160194688900 |
| PostgreSQL and Redis restore rehearsal | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543868/job/160193472648 |
| Proto bindings up to date | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543931/job/160193473791 |
| Publish AOT | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543956/job/160197170034 |
| Test & Build | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543956/job/160193473091 |
| Test deploy contracts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543931/job/160193473505 |
| Test deploy shell scripts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543931/job/160193473783 |
| Test gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543931/job/160193966189 |
| Test loadtest / backend/loadtest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543931/job/160193966074 |
| Test nakama / backend/nakama | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543931/job/160193966011 |
| Test shared / backend/shared | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543931/job/160193474037 |
| Test smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543931/job/160193966107 |
| Test verify probe / backend/deploy/k8s/verify/probe | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51816543931/job/160193966170 |

Final state: green - 15 of 15 checks pass, 0 fail, 0 pending

## Cost
From `factory-pipeline.py cost <plan>` (all transcripts; no price date, so weighted tokens: in=1 cached=0.1 write=1.25 out=5):
- Sessions: run lead 1, integrators 2 (run 1 and this re-run); task leads, implementers and verify sessions are listed in the pipeline status
- Models: run lead gpt-6.1-terra, integration claude-opus-5-5
- Tokens: run lead gpt-6.1-terra in=13094 cached=0 write=0 out=5 (13119 weighted); integration claude-opus-5-5 in=340 cached=15564564 write=342194 out=57907 (2274074 weighted); total $0.00 + 2287193 weighted tokens

VERDICT: PASS
