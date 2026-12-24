PASS: PR pending, CI pending

# Run report - s13-platform-gaps / server (integration)

Candidate SHA: 29aa527202d06080593cd05cda1cb7d68555348c   (`git rev-parse HEAD` in the QA tree: 29aa527202d06080593cd05cda1cb7d68555348c - equal)
QA agent: claude (claude-opus-5-5)   Implementers: srv-tenant-preflight, srv-backup-sudo, srv-lgtm-healthcheck, srv-secrets-test-uid, srv-tenant-watch-restart, srv-node-exporter-textfile, srv-vm-disk-retention, srv-watch-reg-test-sudo: claude (per task lead reports)
Tree: C:/Workspaces/UnityIndie/feat-platform-s13-platform-gaps-server. WSL suites ran on a `git archive` copy of the candidate (`backend/` and `.github/`) under /tmp/s13int4. Base comparison (shellcheck counts): the same archive of merge base fe029dd4 under /tmp/s13base4.
Local Docker: off by owner decision (WSL dockerd not running). Container-based checks are NOT_RUN locally and left to PR CI.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| srv-tenant-preflight | root cause named with evidence | PASS | `backend/deploy/docs/drills/2026-12-23-tenant-preflight.md` (preflight check 3 refused ports held live by the other tenant tree; second cause the `sudo -n true` precheck) |
| srv-tenant-preflight | fix committed with a regression test, or host step scripted and documented; no isolation check weakened | PASS | fea2abc7 (allocator), ddddf597 (chown-only sudo precheck), 1043dd5c (`host/sync-tenant-tree.sh`, RUNBOOK section); tenant_test 192/0; sync_tree_test 78/0; `preflight-isolation.sh` not in the diff |
| srv-tenant-preflight | create, status, logs, metrics, release, rollback succeed live; each recorded | PASS (re-scoped) | drill doc "Live window 2": create/status/logs/metrics live. Release and rollback re-scoped to an owner follow-up (approved re-scope: drill repository missing), listed in the PR body |
| srv-tenant-preflight | every hold window recorded; no host names, IPs or secrets | PASS | drill doc "Windows" table; added lines of `git diff origin/develop...HEAD` grepped for IPv4, sslip, amazonaws, ec2-, .pem, ghp_, github_pat, Bearer, PRIVATE KEY, AKIA: one hit, the `1.1.1.1` DNS fixture in a test (plus 127.0.0.1 / 0.0.0.0 excluded) |
| srv-backup-sudo | deploy account can run only that backup command as root (template test + live check) | PASS | `templates/sudoers-tenant-backup` single rule; test_sudoers_backup.py WSL 30 passed, 11 skipped (Docker); attempt 1 at 3320efea ran it with real sudo: 41 passed; no change to the template or wrapper since; live refusal list in `docs/drills/2026-12-23-backup-sudo.md` |
| srv-backup-sudo | backup root root 700; offsite config root-only 600; nothing secret | PASS | drill doc; secret grep above |
| srv-backup-sudo | applied live on the test VM with windows recorded | PASS | drill doc live apply window, deploy hold recorded |
| srv-lgtm-healthcheck | healthcheck fails when Prometheus not ready and when Grafana not ready (test pins both) | PASS | `backend/deploy/docker-compose.yml` healthcheck curls `:3000/api/health` and `:9090/-/ready`; test_monitoring_config.py pass (in the 180-pass run below) |
| srv-lgtm-healthcheck | runbook names the unhealthy-lgtm restart step | PASS | `backend/deploy/docs/RUNBOOK-CLOUD-VM.md` (`docker restart rpg-lgtm`) |
| srv-lgtm-healthcheck | no live VM change in this task | PASS | lead report; diff touches compose, test and runbook only |
| srv-secrets-test-uid | tenant_test.sh case 167 passes; no other case regresses | PASS | `167 PASS encrypted tenant storage and runtime contracts: secrets_test.sh passes`; `RESULT=PASS (192 cases, 0 failures)` |
| srv-secrets-test-uid | secrets_test still pins non-root and root identity rules | PASS | secrets_test.sh standalone `RESULT=PASS (66 cases, 0 failures)` |
| srv-secrets-test-uid | no product code change | PASS | task commits touch `tests/tenant/secrets_test.sh` and `tests/tenant/tenant_test.sh` only |
| srv-tenant-watch-restart | exit cause stated from the container log | PASS | `docs/drills/2026-12-24-tenant-watch-restart.md` "Exit cause" (no space left on device; `set -eu` exit) |
| srv-tenant-watch-restart | running and doing its job; VM window, SG and hold times recorded | PASS | drill doc "Restart" and "Windows" |
| srv-tenant-watch-restart | repo fix pinned by a test | PASS | a1ff2c5d (`monitoring/tenant-watch.sh` retry loop); watch_test.sh `RESULT=PASS (25 cases, 0 failures)` incl. `ok 25 - loop retries when the out dir cannot be created` |
| srv-tenant-watch-restart | no tenant left, SG revoked, free disk reported | PASS | drill doc "Windows" paragraph |
| srv-node-exporter-textfile | recreated from the current compose; textfile mount present | PASS | `docs/drills/2026-12-24-node-exporter-textfile.md` before/after table (`--collector.textfile.directory=/textfile`, volume to `/textfile`, `rw=false`, config hash matches compose) |
| srv-node-exporter-textfile | rpg_tenant_probe_up scraped by Prometheus | PASS | same doc: 3 series, job `node`, value 1 after the recreate |
| srv-node-exporter-textfile | window, SG and hold times recorded; SG revoked; free disk reported | PASS | same doc "Windows" table; rule revoked, describe shows 0 rules; free disk 13G of 48G before and after |
| srv-vm-disk-retention | disk use measured and recorded by category | PASS | `docs/drills/2026-12-24-vm-disk-retention.md` "Measurement" table |
| srv-vm-disk-retention | keep-last-N prune keeping running + rollback tags, build-cache prune, log and journal caps, pinned by tests | PASS | 2705d043, 93fb29e9; test_disk_hygiene.py + test_disk_hygiene_install.py pass (WSL, in the 180-pass run below) |
| srv-vm-disk-retention | applied under a short hold; free disk before/after; no tenant data, backup or in-use volume removed | PASS | same doc "Apply on the VM": free 5.85 GB to 11.05 GB and 11.83 GB to 13.18 GB; holds 10:06:53Z-10:08:22Z and 11:31:11Z-11:35:49Z; running and rollback tags kept; volumes "not touched" |
| srv-watch-reg-test-sudo | test_tenant_watch_registration.py 7/7 pass | PASS | WSL pytest -v: 8 passed (the 7 original tests plus the new precheck test), 0 failed |
| srv-watch-reg-test-sudo | the precheck refusal path is pinned by a test | PASS | `test_provision_refused_when_sudo_listing_refused PASSED` |
| srv-watch-reg-test-sudo | no product code change | PASS | b9e70b34 touches `backend/deploy/tests/test_tenant_watch_registration.py` only |

## Checks
`run-checks.py --repo server --tier fast` (run server-20261225T013211-18756-f19fda7e):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.deploy-compose shell-syntax | PASS | exit 0 |
| fast | server.deploy-compose compose-config | PASS | exit 0 |
| fast | server.monitoring monitoring-parse | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |
| extended | compose-passthrough-tests | HUMAN_REQUIRED | not approved; not a plan check |
| external | flow-check, publish-images, monitoring-up | HUMAN_REQUIRED | external |

Plan checks:
| Tier | Check | State | Evidence |
|---|---|---|---|
| plan | tests/tenant/tenant_test.sh (WSL, /tmp copy) | PASS | `RESULT=PASS (192 cases, 0 failures)`, EXIT=0; case 167 PASS, case 189 PASS (tier_provision 19 passed, 0 failed) |
| plan | tests/tenant/secrets_test.sh | PASS | 66 cases, 0 failures |
| plan | tests/tenant/backup_test.sh | PASS | 37 cases, 0 failures |
| plan | tests/tenant/watch_test.sh | PASS | 25 cases, 0 failures |
| plan | tests/tenant/sync_tree_test.sh, rotate_test, deploy_test, labels_test | PASS | 78/0, 28/0, 80/0, 6/0 |
| plan | python -m pytest backend/deploy/tests (WSL) | PASS | 561 passed, 24 skipped, 837 subtests passed; skips: 12 sgl-identity tool absent from the archive, 1 promtool missing, 11 Docker (local docker off by owner decision) |
| plan | python -m unittest discover -s backend/deploy/tests (WSL, as CI) | PASS | `Ran 585 tests`, `OK (skipped=24)` |
| plan | pytest test_tenant_watch_registration, test_disk_hygiene, test_disk_hygiene_install, test_monitoring_config, test_sudoers_backup | PASS | 180 passed, 11 skipped (Docker), 65 subtests passed |
| plan | bash -n on 23 changed shell scripts | PASS | 0 failures |
| plan | shellcheck -S warning on changed scripts | PASS | every file at or below base count except watch_test.sh 5 vs 2 (nit, test file); disk-hygiene.sh 0; new files rpg-tenant-backup, sync-tenant-tree.sh, sync_tree_test.sh 0; secrets_test.sh 0 (base 2), tenant_test.sh 0 (base 4) |
| plan | docker compose -f backend/deploy/docker-compose.yml config --quiet | PASS | exit 0 |
| plan | aws/bootstrap/test/run-dry-run.sh | NOT_RUN | local docker off by owner decision; PASS at attempt 1 (3320efea) |
| plan | tests/isolation/isolation_test.sh | NOT_RUN | local docker off by owner decision; attempt 1: 32/38 identical at base (FAIL_AT_BASE) |
| plan | live checks (preflight, stack ops, sudo -n, tenant-watch, node-exporter, disk apply) | PASS (recorded) | task drill docs; not re-run by integration QA (no VM window in this session) |

## Regressions
- All tenant suites wrapped by tenant_test.sh (prune_retired 18/0, restore 21/0, export 31/0, purge 27/0 and others) pass. Attempt 2's only failure (test_tenant_watch_registration.py 7/7 failing) is fixed: 8/8 pass.

Failing at base: isolation_test.sh (FAIL_AT_BASE, 38/70 at both fe029dd4 and the attempt-1 candidate; not re-run, Docker off)
Fixed: test_tenant_watch_registration.py (attempt-2 FAIL, now 8/8); tenant_test.sh case 167 (attempt-1 FAIL, now PASS)

## Edge and failure cases
- `sudo -n -l` precheck refused - `test_provision_refused_when_sudo_listing_refused` - PASS
- Root acceptance of a foreign-owned identity under the tenant_test fake-root shim - tenant_test case 167 (nested secrets_test) - PASS
- tenant-watch out dir cannot be created (transient failure) - watch_test case 25 - PASS
- Prometheus-not-ready / Grafana-not-ready healthcheck - test_monitoring_config.py - PASS

## NOT_RUN
- `bash backend/deploy/aws/bootstrap/test/run-dry-run.sh`, `bash backend/deploy/tests/isolation/isolation_test.sh`, Docker cases of test_sudoers_backup.py - local docker off by owner decision; PR CI on the VM runner covers the CI-listed suites
- compose-passthrough-tests, flow-check, publish-images, monitoring-up - HUMAN_REQUIRED
- live VM re-runs - recorded in task drill docs; no VM window in this session

## Findings
- backend/deploy/tests/tenant/watch_test.sh nit: shellcheck -S warning 5 against 2 at base (SC2034, SC2010). Test file only.
- backend/deploy/tests/test_disk_hygiene.py nit: fails under Windows Python only (`DISK_HYGIENE_DOCKER_ROOT` gets a Windows path, attempt 2). Not in CI; WSL passes.


## Owner steps and follow-ups
- srv-tenant-preflight: release and rollback live proof is still open. Create the private drill repository (layout from `tools/sgl-template export.sh`), install the builder GitHub App on it with read-only contents, then re-run release and rollback on a fresh registered platform tenant after the s13 deploy.
- srv-tenant-preflight: `backend/deploy/docs/PILOT-ONBOARDING.md` still names the old `sudo -n true` precheck; the default runtime dir `/dev/shm/rpg-mmo-tenants` is shared between host users; `sync-tenant-tree.sh` nits (`commit_dir` not in the EXIT trap, a comment implies an atomic rename across filesystems).
- srv-lgtm-healthcheck: `RUNBOOK-CLOUD-VM.md` says one dead component turns lgtm unhealthy, but only Grafana and Prometheus are probed (Loki and OTLP not covered); alloy waits on lgtm healthy, so a slow WAL replay can fail the alloy start. The healthcheck reaches the VM with the next normal deploy.
- srv-vm-disk-retention (medium): `aws/bootstrap/bootstrap.sh` copies only `/etc/rpg-mmo`, `/usr/local/sbin` and `/etc/systemd/system` from the staged installer tree, so the journald drop-in and the Docker log caps are lost on a fresh or rebuilt VM until `install-disk-hygiene.sh` runs again. The Docker log caps apply to containers created after the next planned dockerd restart.
- Local Docker was off by owner decision during integration QA: `run-dry-run.sh`, the isolation suites and the Docker cases of `test_sudoers_backup.py` were not re-run locally (they passed or were FAIL_AT_BASE at attempt 1); PR CI covers the CI-listed suites.

## Gate
Command: `factory-pipeline.py gate s13-platform-gaps.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr)
- Blockers: none. Notes: server open checks compose-passthrough-tests STALE, flow-check, publish-images and monitoring-up HUMAN_REQUIRED; every task reviewed SAME_MODEL (Codex unavailable by owner decision)
- Commands the gate printed: `git push -u origin feat/platform/s13-platform-gaps`; `gh pr create --base develop --head feat/platform/s13-platform-gaps --title '...' --body-file <report.md>`; `gh pr checks <pr> --watch`

## PR
- URL: PR_URL_PENDING
- Title: S13: close the platform MVP gaps from the s12 inventory - StudioHub SMTP mail and /docs, customer repository connection, builder steps and image publish, SDK Editor CI, runbook checks and walks, live metrics read
- Base: develop   Head: feat/platform/s13-platform-gaps

## CI
Command: `gh pr checks <pr> --watch`

CI_PENDING

## Cost
- Sessions: 8 server task leads with their verify sessions (per task lead reports), 3 server integrator sessions (attempts 1 and 2 BLOCKED, attempt 3 this report)
- Models: task leads, implementers, reviewers and integrator claude (claude-opus-5-5 and sonnet per task); no Codex (owner decision)
- Tokens: not recorded

VERDICT: PASS

🤖 Generated with [Claude Code](https://claude.com/claude-code)
