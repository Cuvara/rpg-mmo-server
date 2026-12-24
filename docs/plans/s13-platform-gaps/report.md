PASS: https://github.com/Cuvara/rpg-mmo-server/pull/660, CI pending (gate NOT_READY on other repos at QA time)

# Run report - s13-platform-gaps / server (integration, after srv-develop-merge)

Candidate SHA: a7570d09812998bce837e820160af1495e3d0466   (`git rev-parse HEAD` in the QA tree: a7570d09812998bce837e820160af1495e3d0466 - equal)
QA agent: claude (claude-opus-5-5)   Implementers: srv-tenant-preflight, srv-backup-sudo, srv-lgtm-healthcheck, srv-secrets-test-uid, srv-tenant-watch-restart, srv-node-exporter-textfile, srv-vm-disk-retention, srv-watch-reg-test-sudo, srv-develop-merge: claude (per task lead reports)
Tree: the integration worktree of feat/platform/s13-platform-gaps. WSL suites ran on a `git archive` copy of the candidate (`backend/` and `.github/`) under /tmp. Base comparison (shellcheck counts): the same archive of origin/develop (763e2c15).
Local Docker: off by owner decision (WSL dockerd not running). Container-based checks are NOT_RUN locally and left to PR CI.
Delta since the previous integration QA PASS (29aa5272): the srv-develop-merge task (merge commit f962a92a of origin/develop 763e2c15, integrated as a7570d09). `git merge-tree --write-tree` of the merge parents conflicts only in `backend/deploy/CHANGELOG.md` and `backend/deploy/tests/tenant/secrets_test.sh`; the merge commit differs from that auto-merge tree only in those two paths (12 lines: the conflict markers and their duplicate sides); a7570d09 and f962a92a have identical trees.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| srv-tenant-preflight | root cause named with evidence | PASS | `backend/deploy/docs/drills/2026-12-23-tenant-preflight.md` (preflight check 3 refused ports held live by the other tenant tree; second cause the `sudo -n true` precheck) |
| srv-tenant-preflight | fix committed with a regression test, or host step scripted and documented; no isolation check weakened | PASS | fea2abc7 (allocator), ddddf597 (chown-only sudo precheck), 1043dd5c (`host/sync-tenant-tree.sh`, RUNBOOK section); tenant_test 193/0; sync_tree_test 78/0; `preflight-isolation.sh` not in the diff |
| srv-tenant-preflight | create, status, logs, metrics, release, rollback succeed live; each recorded | PASS (re-scoped) | drill doc "Live window 2": create/status/logs/metrics live. Release and rollback re-scoped to an owner follow-up (approved re-scope: drill repository missing), listed in the PR body |
| srv-tenant-preflight | every hold window recorded; no host names, IPs or secrets | PASS | drill doc "Windows" table; added lines of `git diff origin/develop...HEAD` grepped for IPv4, sslip, amazonaws, ec2-, .pem, ghp_, github_pat, Bearer, PRIVATE KEY, AKIA: one hit, the `1.1.1.1` DNS fixture in a test (plus 127.0.0.1 / 0.0.0.0 excluded) |
| srv-backup-sudo | deploy account can run only that backup command as root (template test + live check) | PASS | `templates/sudoers-tenant-backup` single rule; test_sudoers_backup.py WSL pass, 11 skipped (Docker; in the 195-pass run below); attempt 1 at 3320efea ran it with real sudo: 41 passed; no change to the template or wrapper since; live refusal list in `docs/drills/2026-12-23-backup-sudo.md` |
| srv-backup-sudo | backup root root 700; offsite config root-only 600; nothing secret | PASS | drill doc; secret grep above |
| srv-backup-sudo | applied live on the test VM with windows recorded | PASS | drill doc live apply window, deploy hold recorded |
| srv-lgtm-healthcheck | healthcheck fails when Prometheus not ready and when Grafana not ready (test pins both) | PASS | `backend/deploy/docker-compose.yml` healthcheck curls `:3000/api/health` and `:9090/-/ready`; test_monitoring_config.py pass (in the 195-pass run below) |
| srv-lgtm-healthcheck | runbook names the unhealthy-lgtm restart step | PASS | `backend/deploy/docs/RUNBOOK-CLOUD-VM.md` (`docker restart rpg-lgtm`) |
| srv-lgtm-healthcheck | no live VM change in this task | PASS | lead report; diff touches compose, test and runbook only |
| srv-secrets-test-uid | tenant_test.sh case 167 passes; no other case regresses | PASS | `167 PASS encrypted tenant storage and runtime contracts: secrets_test.sh passes`; `RESULT=PASS (193 cases, 0 failures)` |
| srv-secrets-test-uid | secrets_test still pins non-root and root identity rules | PASS | secrets_test.sh standalone `RESULT=PASS (71 cases, 0 failures)` |
| srv-secrets-test-uid | no product code change | PASS | task commits touch `tests/tenant/secrets_test.sh` and `tests/tenant/tenant_test.sh` only |
| srv-tenant-watch-restart | exit cause stated from the container log | PASS | `docs/drills/2026-12-24-tenant-watch-restart.md` "Exit cause" (no space left on device; `set -eu` exit) |
| srv-tenant-watch-restart | running and doing its job; VM window, SG and hold times recorded | PASS | drill doc "Restart" and "Windows" |
| srv-tenant-watch-restart | repo fix pinned by a test | PASS | a1ff2c5d (`monitoring/tenant-watch.sh` retry loop); watch_test.sh `RESULT=PASS (25 cases, 0 failures)` incl. `ok 25 - loop retries when the out dir cannot be created` |
| srv-tenant-watch-restart | no tenant left, SG revoked, free disk reported | PASS | drill doc "Windows" paragraph |
| srv-node-exporter-textfile | recreated from the current compose; textfile mount present | PASS | `docs/drills/2026-12-24-node-exporter-textfile.md` before/after table (`--collector.textfile.directory=/textfile`, volume to `/textfile`, `rw=false`, config hash matches compose) |
| srv-node-exporter-textfile | rpg_tenant_probe_up scraped by Prometheus | PASS | same doc: 3 series, job `node`, value 1 after the recreate |
| srv-node-exporter-textfile | window, SG and hold times recorded; SG revoked; free disk reported | PASS | same doc "Windows" table; rule revoked, describe shows 0 rules; free disk 13G of 48G before and after |
| srv-vm-disk-retention | disk use measured and recorded by category | PASS | `docs/drills/2026-12-24-vm-disk-retention.md` "Measurement" table |
| srv-vm-disk-retention | keep-last-N prune keeping running + rollback tags, build-cache prune, log and journal caps, pinned by tests | PASS | 2705d043, 93fb29e9; test_disk_hygiene.py + test_disk_hygiene_install.py pass (WSL, in the 195-pass run below) |
| srv-vm-disk-retention | applied under a short hold; free disk before/after; no tenant data, backup or in-use volume removed | PASS | same doc "Apply on the VM": free 5.85 GB to 11.05 GB and 11.83 GB to 13.18 GB; holds 10:06:53Z-10:08:22Z and 11:31:11Z-11:35:49Z; running and rollback tags kept; volumes "not touched" |
| srv-watch-reg-test-sudo | test_tenant_watch_registration.py 7/7 pass | PASS | WSL pytest -v: 8 passed (the 7 original tests plus the new precheck test), 0 failed |
| srv-watch-reg-test-sudo | the precheck refusal path is pinned by a test | PASS | `test_provision_refused_when_sudo_listing_refused PASSED` |
| srv-watch-reg-test-sudo | no product code change | PASS | b9e70b34 touches `backend/deploy/tests/test_tenant_watch_registration.py` only |

| srv-develop-merge | git merge-base --is-ancestor origin/develop HEAD | PASS | exit 0 (origin/develop 763e2c15, fetched in this session) |
| srv-develop-merge | secrets_test.sh passes with both sides' cases present | PASS | `RESULT=PASS (71 cases, 0 failures)` (66 s13 cases + develop's 5 ANALYTICS_PLAYER_KEY cases) |
| srv-develop-merge | CHANGELOG.md keeps all entries of both sides | PASS | every line of origin/develop's `backend/deploy/CHANGELOG.md` is present in HEAD's (sorted line diff: 0 missing) |
| srv-develop-merge | no other conflict resolution | PASS | merge-tree comparison above: only the two conflicted paths differ |

## Checks
`run-checks.py --repo server --tier fast` (run server-20261225T022659-32276-b1cf1ef8):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.deploy-compose shell-syntax | PASS | exit 0 |
| fast | server.deploy-compose compose-config | PASS | exit 0 |
| fast | server.monitoring monitoring-parse | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |
| extended | compose-passthrough-tests | HUMAN_REQUIRED | not approved; not a plan check |
| external | flow-check, publish-images, monitoring-up | HUMAN_REQUIRED | external |

Plan checks (WSL, /tmp copy, RPG_FACTORY_WORKSPACE set):
| Tier | Check | State | Evidence |
|---|---|---|---|
| plan | tests/tenant/tenant_test.sh | PASS | `RESULT=PASS (193 cases, 0 failures)`, rc=0, 288 s; case 167 PASS, case 189 PASS; no docker-only case skipped |
| plan | tests/tenant/secrets_test.sh | PASS | 71 cases, 0 failures |
| plan | tests/tenant/backup_test.sh | PASS | 37 cases, 0 failures |
| plan | tests/tenant/watch_test.sh | PASS | 25 cases, 0 failures |
| plan | tests/tenant/sync_tree_test.sh, rotate_test, deploy_test, labels_test, tier_provision_test | PASS | 78/0, 31/0, 80/0, 6/0, 19/0 |
| plan | python -m pytest backend/deploy/tests | PASS | 622 passed, 24 skipped, 850 subtests passed; skips: 11 test_sudoers_backup Docker (local docker off by owner decision), 12 test_build_offline (archive is not a git work tree / in-tree SGL), 1 promtool missing |
| plan | python -m unittest discover -s backend/deploy/tests (as CI) | PASS | `Ran 646 tests`, `OK (skipped=24)` |
| plan | pytest test_tenant_watch_registration, test_disk_hygiene, test_disk_hygiene_install, test_monitoring_config, test_sudoers_backup | PASS | 195 passed, 11 skipped (Docker), 70 subtests passed |
| plan | bash -n on 23 changed shell scripts | PASS | 0 failures |
| plan | shellcheck -S warning on changed scripts | PASS | every file at or below its origin/develop count except watch_test.sh 5 vs 2 (nit, test file); secrets_test.sh 0, tenant_test.sh 0 (base 4), disk-hygiene.sh 0; new files rpg-tenant-backup, sync-tenant-tree.sh, sync_tree_test.sh 0 |
| plan | docker compose -f backend/deploy/docker-compose.yml config --quiet | PASS | run-checks compose-config exit 0 |
| plan | aws/bootstrap/test/run-dry-run.sh | NOT_RUN | local docker off by owner decision; PASS at attempt 1 (3320efea) |
| plan | tests/isolation/isolation_test.sh | NOT_RUN | local docker off by owner decision; attempt 1: identical failures at base (FAIL_AT_BASE) |
| plan | live checks (preflight, stack ops, sudo -n, tenant-watch, node-exporter, disk apply) | PASS (recorded) | task drill docs; not re-run by integration QA (no VM window) |

## Regressions
- All tenant suites wrapped by tenant_test.sh pass (193/0). The develop side's new cases (5 ANALYTICS_PLAYER_KEY secrets cases, analytics/burn-in deploy tests in the 646 unittest run) pass in the merged tree.

Failing at base: isolation_test.sh (FAIL_AT_BASE per attempt 1; not re-run, Docker off)
Fixed: none new in this attempt (tenant_test case 167 and test_tenant_watch_registration stay fixed)

## Edge and failure cases
- `sudo -n -l` precheck refused - `test_provision_refused_when_sudo_listing_refused` - PASS
- Root acceptance of a foreign-owned identity under the fake-root shim - tenant_test case 167 - PASS
- tenant-watch out dir cannot be created - watch_test case 25 - PASS
- Prometheus-not-ready / Grafana-not-ready healthcheck - test_monitoring_config.py - PASS
- Merge-resolved secrets_test: develop's analytics key cases and s13's identity cases both run - secrets_test 71/0 - PASS

## NOT_RUN
- `bash backend/deploy/aws/bootstrap/test/run-dry-run.sh`, `bash backend/deploy/tests/isolation/isolation_test.sh`, Docker cases of test_sudoers_backup.py - local docker off by owner decision; PR CI on the VM runner covers the CI-listed suites
- compose-passthrough-tests, flow-check, publish-images, monitoring-up - HUMAN_REQUIRED
- live VM re-runs - recorded in task drill docs; no VM window in this session

## Findings
- backend/deploy/tests/tenant/watch_test.sh nit: shellcheck -S warning 5 against 2 at base (SC2034, SC2010). Test file only.
- docs/plans/s13-platform-gaps/report.md nit: the committed report (19972be7) carries a local absolute path; replaced in this run's report commit.

## Gate
Command: `factory-pipeline.py gate <plan>`   Result: NOT READY (at QA time)
- Blockers: integration:hub and integration:platform qa verdicts STALE (plan changed); hp-repo-setup-state, hp-runbooks-check, hp-failed-stack-retry, hp-stack-health reviews STALE; hub-main-merge no review verdict; server: committed report.md carries a local absolute path (fixed by this report)
- Commands the gate printed: not printed - gate NOT_READY

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/660 (existing; reuse)
- Title: S13: close the platform MVP gaps from the s12 inventory
- Base: develop   Head: feat/platform/s13-platform-gaps

## CI
Command: `gh pr checks 660 --watch`
Final state: not run - push waits on the plan gate

## Cost
- Sessions: integrator (this attempt) plus the task leads and verify sessions listed in the task lead reports
- Models: claude-opus-5-5 throughout (Codex off by owner decision)
- Tokens: not recorded

VERDICT: PASS
