# Task lead report - s6-d-burn-in-start / burn-in-start

Branch `test/measure/burn-in-burn-in-start`, HEAD `1ba9809d`. Orca Run `run_a3039c72f510`.

## Subtasks
| Subtask | Implementer | Commit |
|---|---|---|
| collector (burn-in-collect.sh, env example, installer, systemd service+timer, tests) | codex gpt-6.1-sol medium | 6447f5be |
| analysis (burn-in-analyze.py R1-R5, tests) | codex gpt-6.1-sol medium | ab929111 |
| docs (pre-registration, runbook, REMOTE-SMOKE note, CHANGELOGs) | claude-sonnet-5-5 high | 728abcf9 |
| spotcheck (burn-in-restore-spotcheck.sh, tests) | codex gpt-6.1-sol medium | cdbdb0ca (+ lead path fix 2c97b9e1) |
| fix-1 (review 1) | codex gpt-6.1-sol high | 73c3332c |
| fix-2 (review 2) | codex gpt-6.1-sol xhigh | 4186d412 |
| lead: START/END and install record | lead | 1ba9809d (docs only) |

## Verdicts
- verify 1 at 2c97b9e1: FAIL (review; collector error rows read as all containers vanishing), claude-opus-5-5 high.
- verify 2 at 73c3332c: FAIL (review; R2 missed restarts that reset RestartCount, START band, planned window cap, in-progress run, null name), claude-opus-5-5 high.
- verify 3 at 4186d412: PASS (review + QA), claude-opus-5-5 high. QA: 93/93 burn-in tests pass on WSL Python 3.12.3, bash -n on 3 scripts, git diff --check clean. 5 nits, none blocking.
- 1ba9809d after the PASS changes only the record (START/END and install paragraph).

## Checks
- Lead WSL run at 4186d412: test_burn_in_collect + _install + _analyze + _spotcheck: Ran 93 tests, OK.
- Full backend/deploy/tests on WSL: 10 test_internal_ports failures, no docker compose plugin in WSL; unrelated, CI runs them.
- CI on the PR: NOT_RUN (branch not pushed; integrate/PR is the run lead's).

## Live state on the cloud test VM
- Pilot stand-in: manual stack `rpg-mmo-meta` (no pilot tenant exists; only stack with Prometheus, alert rules, off-host backup timer, CD and the nightly smoke). Nightly smoke already targets it: run 49768227392 printed SMOKE=PASS with 5 PASS legs. No workflow change needed.
- Collector installed from a git archive snapshot of 4186d412 at /home/ubuntu/burn-in-20261217/; timer rpg-burn-in-collect.timer enabled, hourly at :07 UTC. Line 1 2026-12-17T02:02:40Z (install), line 2 2026-12-17T02:07:36Z (timer), 29 containers, nakama ok, no collector errors.
- Deploy hold set ~02:01Z for the install only, cleared 02:09:10Z. Develop checkout on the VM untouched. No SSH rule added or revoked (existing run-lead rule reused).

## Times for the run lead
- START 2026-12-17T02:02:40Z, END 2026-12-24T02:02:40Z.
- Restore spot-check window 2026-12-19T02:02:40Z .. 2026-12-22T02:02:40Z. HUMAN GATE db-backup-restore: command in the record section 6 (from /home/ubuntu/burn-in-20261217/backend/deploy: `set -a; . /etc/rpg-mmo/offsite.env; set +a; bash host/burn-in-restore-spotcheck.sh --identity <IDENTITY_FILE> --set latest`, run with --dry-run first). The age identity must be brought for the run and removed after.
- Phase 2 at or after 2026-12-24T02:32:40Z (END + 30 min); procedure in record section 10.

## Limitations
- No tenant stack covered (tenants have no Prometheus, #567; a tenant nightly smoke would need new Environment secrets, a human gate).
- Shared VM: root disk 92%, two disk alerts firing at start; 2 of 10 Prometheus targets down at start.
- Spot-check decrypts onto the 92%-full root disk (review nit); use --dir on a volume with room if needed.
- Review nits open: /etc/rpg-mmo 0755 vs 0750, whether raw snapshots.jsonl (names every container) is committed in phase 2, CHANGELOG "Fixed" for unreleased features, analyzer does not filter by burn_in_id.

## Out-of-scope findings
- Nightly smoke runs are created 11-18 h after the cron time (known, READINESS-REVIEW 4.6).
