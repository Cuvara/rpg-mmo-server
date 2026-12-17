PENDING: QA PASS; gate READY_FOR_PR; PR creation and CI pending.

# Run report - s6-d-vm-disk-hygiene / server (integration)

The shared cloud VM reached a full root filesystem as Docker build cache, old deployment images and runner work directories accumulated. This change adds daily cleanup with dry-run by default, deploy-hold checks, runner fencing and a single-instance lock, plus disk-alert recovery instructions. The recorded real run preserved all running containers and named volumes while increasing available space by 75 MB; residual usage remains 92% and needs an owner capacity decision.

Candidate SHA: 0d32e4daf43eaaeafb396def6d1db3326d6cb04b (`git rev-parse HEAD` in the QA tree: 0d32e4daf43eaaeafb396def6d1db3326d6cb04b - equal)
QA agent: codex, configured gpt-6.1-sol high. Implementers: disk-hygiene task workers (Codex and Claude); this fresh integrator made no implementation changes.
Tree: C:/Workspaces/UnityIndie/int-vm-disk-hygiene; branch chore/deploy/vm-disk-hygiene; clean before and after checks.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| disk-hygiene | Cleanup script with dry run and tests; never touches running containers' images, named volumes or a running job's workspace | PASS | Supported Linux host: 83/83 shell-backed cleanup, installer and unit-file tests passed, 0 failures, 0 skips. Script defaults to dry-run; inspects every container's image; uses unforced tag removal and dangling-only prune; issues no volume command; skips busy/unattributed workers and fences idle runner listeners. See backend/deploy/host/disk-hygiene.sh:37, :262, :331, :350, :552. |
| disk-hygiene | Systemd timer installed on the VM and one real run recorded with before/after disk use | PASS | Existing task-lead VM evidence (disk-hygiene__lead-report.json) confirms installed/enabled timer and deployed revision 41a01b42. RUNBOOK-CLOUD-VM.md:879 records two actual runs; second run: 93% to 92%, available bytes 2338271232 to 2413387776; 26 running containers with unchanged IDs and 38 volumes before/after. This integrator did not change or rerun the shared VM. |
| disk-hygiene | Disk alert thresholds and runbook updated | PASS | alerts.yaml:179 and :202 retain warning >80% for 10m and critical >90% for 5m, with cleanup/runbook instructions. MONITORING.md and RUNBOOK-CLOUD-VM.md document policy, installation, manual use, exit codes and incident. Monitoring suite: 21 passed, 1 optional promtool check skipped. |
| disk-hygiene | No secrets or operator IPs committed | PASS | Reviewed 12 changed files and scanned all 2508 added lines: 0 IPv4 literals, 0 private-key headers, 0 AWS access keys, 0 GitHub tokens, 0 Discord/Slack webhook URLs. Configuration example has no credentials; no .env change. |

## Checks
Command: `RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie <python> -B C:/Workspaces/UnityIndie/rpg-factory/scripts/run-checks.py --repo server --repo-path C:/Workspaces/UnityIndie/int-vm-disk-hygiene --paths backend/deploy/ docs/plans/vm-disk-hygiene/ --tier fast`.
No module check was routed for these paths; the runner executed its guard only. Evidence: C:/Users/duycu/.local/state/rpg-factory/evidence/ee8bb0b032b6/runs/server-20261217T075129-14860-4884d7d0.json.

| Tier | Module | Check | State | Evidence / reason | Time |
|---|---|---|---|---|---|
| fast | runner | canonical-checkout-guard | PASS | canonical checkout C:/Workspaces/UnityIndie/rpg-mmo-server unchanged | - |

Summary: PASS 1.

Additional checks, run directly by this QA agent:
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | Linux shell-backed disk-hygiene and installer tests | PASS | WSL Ubuntu Python 3.12: `python3 -B -m unittest discover -s backend/deploy/tests -p 'test_disk_hygiene*.py' -v`: 83 passed, 0 failed, 0 skipped, 3.698s. |
| fast | Linux monitoring contracts | PASS | Same host, pattern `test_monitoring*.py`: 22 discovered, 21 passed, 0 failed, 1 skipped, 0.285s. |
| fast | Linux deploy-hold regression | PASS | Same host, pattern `test_deploy_hold.py`: 15 passed, 0 failed, 0 skipped, 0.287s. |
| fast | Bash syntax | PASS | `bash -n backend/deploy/host/disk-hygiene.sh backend/deploy/host/install-disk-hygiene.sh`: 2 files, exit 0 on Linux and Git Bash. |
| fast | Diff whitespace | PASS | `git diff --check origin/develop...HEAD`: exit 0, no findings. |
| diagnostic | Windows shell-backed disk-hygiene and installer tests | FAIL (known host limitation) | 83 discovered: 73 passed, 7 failed, 3 skipped, 93.928s. Git Bash bypasses executable-command fakes for df/id/rm. Reproduces the limitation documented by the task lead; run-lead decision msg_adf7fdddff96 designates Linux QA as the record. All 83 pass independently on Linux at this candidate. |
| diagnostic | Windows monitoring contracts | PASS | 22 discovered: 21 passed, 1 skipped, 0.828s. |
| diagnostic | Windows deploy-hold regression | PASS | 15 passed, 0 failed, 3.480s. |

Every test invocation set RPG_FACTORY_WORKSPACE to the host-appropriate C:/Workspaces/UnityIndie or /mnt/c/Workspaces/UnityIndie. No tests/run-all.sh process was started. All test invocations completed; pipeline status shows no Slots line for this checkout and the slot-directory inspection found no matching checkout.

## Regressions
- Deploy-hold suite: 15/15 Linux passes; monitoring suite: 21 passes and 1 optional skip. No Unity Editor or Docker Desktop started.

Failing at base: none claimed; the new Windows harness cases do not exist at base.
Fixed: none.

## Edge and failure cases
- Default and explicit dry run: no mutation; no flock or systemctl calls.
- Valid, malformed, hostile and CRLF holds: skip or parse safely; expired holds permit work.
- Images: used-by-container, young, newest, non-CD and unrelated repositories protected; failed lookups fail closed; no forced image removal or volume prune.
- Runner jobs: busy/unattributed workers, pgrep errors, workers/listeners appearing after fencing, symlinks, fresh trees and tool caches protected.
- Runner fences: idle active unit stops before deletion and restarts afterward; inactive units stay inactive; interrupted cleanup restarts the stopped unit; failed restart exits 1.
- Concurrency: fake and real util-linux flock contention; release after success and failures; missing/unopenable lock configuration exits 2.
- Partial cleanup failures: remaining steps run, summary prints, exit 3; restart failure takes precedence with exit 1.
- Installer: fresh install, repeat install, changed script, preserved existing env, missing source, dry-run and unit schedule contract exercised.

## NOT_RUN
- Optional promtool integration: `promtool check rules backend/deploy/monitoring/alerts.yaml` - promtool unavailable on both local hosts; YAML and rule contracts passed.
- PR CI: `gh pr checks <pr> --watch` - no PR exists at QA time; integration delivery must run it after the gate.
- New real VM cleanup: not repeated; acceptance uses the task's recorded real-run evidence. The installed VM revision is 41a01b42; install the final lock/exit-status revision under a deploy hold after merge.
- Windows skips: 2 real-util-linux-flock tests (unavailable) and 1 symlink test (Windows privilege); all 3 executed and passed on Linux.

## Findings
- Known platform limitation, backend/deploy/tests/test_disk_hygiene.py:196: Windows Git Bash bypasses the df/id/rm command fakes. Seven diagnostic failures: test_a_failing_journal_vacuum_still_prints_the_summary_and_exits_three; test_a_failing_workspace_removal_still_runs_the_later_steps_and_exits_three; test_apply_prunes_cache_images_and_journal_with_the_configured_limits; test_dry_run_is_default_and_calls_no_mutating_command; test_rootless_dry_run_calls_nothing_on_the_rootless_daemon; test_rootless_prune_runs_only_when_the_socket_exists; test_the_exit_trap_restarts_the_unit_when_the_removal_is_interrupted. These are harness failures; Linux exercises all cases successfully. No implementation fix was made during read-only QA.
- Operational limitation, RUNBOOK-CLOUD-VM.md:900: the recorded cleanup leaves usage at 92%; the below-80% goal is not demonstrated and needs an owner capacity decision. The report does not claim the timer alone meets that goal.
- Deployment follow-up: the VM's installed script predates the final single-instance lock and exit-status fixes; the task lead explicitly requires a post-merge reinstall under a hold.
- Nonblocking test warning: Linux real-flock test emits ResourceWarning for the holder's unclosed stdout; test and process cleanup finish successfully.

## Gate
Command: `<python> -B C:/Workspaces/UnityIndie/rpg-factory/scripts/factory-pipeline.py gate C:/Users/duycu/.claude/plans/s6-d-vm-disk-hygiene.plan.json`.
Result: READY_FOR_PR, exit 0; blockers: none.

Commands printed by the gate:
```
git -C C:/Workspaces/UnityIndie/rpg-mmo-server push -u origin chore/deploy/vm-disk-hygiene
gh pr create --base origin/develop --head chore/deploy/vm-disk-hygiene --title 'rpg-mmo-server: cloud test VM disk hygiene - scheduled Docker build-cache and runner work-dir cleanup, disk alert' --body-file '<final report.md>'
gh pr checks <pr> --watch
```
Delivery runs from the designated integration checkout; the GitHub base branch is `develop` (the local `origin/develop` ref).

## PR
- URL: pending creation after the report-only commit and push.
- Title: rpg-mmo-server: cloud test VM disk hygiene - scheduled Docker build-cache and runner work-dir cleanup, disk alert
- Base: develop. Head: chore/deploy/vm-disk-hygiene.
- No merge, tag or force-push is authorized by this integration task.

## CI
Command: `gh pr checks <pr> --watch`.

| Check | State | Link |
|---|---|---|
| PR checks | pending PR creation | pending |

Final state: pending.

## Cost
- Sessions: 1 fresh integrator session; exact previous session total not recorded in the lead report (6 worker subtasks and the task lead are documented).
- Models: this integrator is configured as Codex gpt-6.1-sol high. Task evidence includes Codex gpt-6.1-sol medium implementers, Claude Sonnet install worker, Claude Opus task lead/Linux QA, and Codex gpt-6.1-sol xhigh reviews.
- Tokens: not recorded per session; no usage estimate supplied.

VERDICT: PASS (integration QA); delivery pending.
