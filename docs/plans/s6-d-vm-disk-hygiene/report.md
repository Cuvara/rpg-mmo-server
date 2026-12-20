PENDING: https://github.com/Cuvara/rpg-mmo-server/pull/623; develop conflict resolved and Linux QA PASS; CI awaits the follow-up push.

# Run report - s6-d-vm-disk-hygiene / server (integration follow-up)

The shared VM's root filesystem filled as Docker cache, old deployment images and runner work directories accumulated. Daily cleanup now defaults to dry-run, protects container images and volumes, fences runner job acceptance, and serializes apply runs; disk alerts point to recovery instructions. The recorded real run freed 75 MB while preserving all 26 running-container IDs and 38 named volumes, but usage remains 92% and needs an owner capacity decision.

Candidate SHA: a58d41644e55af2bf07b7563204b3ea3c191461b (`git rev-parse HEAD` equals candidate).
QA agent: codex, same integrator performing the explicitly authorized merge follow-up; this is delta verification, not a new independent reviewer.
Tree: designated integration checkout, branch chore/deploy/vm-disk-hygiene.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| disk-hygiene | Cleanup script with dry run and tests; running images, named volumes and active workspaces preserved | PASS | 83/83 Linux shell-backed cleanup/installer/unit tests pass, no failures or skips. No hygiene implementation or test files changed in the merge. |
| disk-hygiene | VM timer installed and real run recorded with disk before/after | PASS | Existing task-lead VM evidence and RUNBOOK-CLOUD-VM section 11 retained: installed timer, 93% to 92%, 75 MB freed, 26 unchanged running-container IDs and 38 named volumes. VM not modified by this follow-up; installed revision still needs post-merge update under a hold. |
| disk-hygiene | Alert thresholds and runbook updated | PASS | Both disk-hygiene and incoming status-page documentation retained. Monitoring suite: 21 passed, 1 optional promtool skip; warning >80%/10m and critical >90%/5m unchanged. |
| disk-hygiene | No secrets or operator IPs committed | PASS | Delta resolution removes only the three CHANGELOG conflict markers and retains both entries verbatim. Final report uses portable paths. Prior 2508-line hygiene scan found no IPv4 or credential patterns. |

## Checks
`run-checks.py --repo server --repo-path <integration-checkout> --paths backend/deploy/ docs/plans/vm-disk-hygiene/ --tier fast` at a58d41644e55af2bf07b7563204b3ea3c191461b:

| Tier | Module | Check | State | Evidence / reason | Time |
|---|---|---|---|---|---|
| fast | runner | canonical-checkout-guard | PASS | canonical checkout unchanged | - |

Summary: PASS 1. No module checks routed; evidence run server-20261217T080217-42564-fa3dfb16.json.

All shell-backed checks ran on WSL Ubuntu Python 3.12 with RPG_FACTORY_WORKSPACE set to the WSL workspace and PYTHONDONTWRITEBYTECODE=1:

| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | test_disk_hygiene*.py | PASS | 83 passed, 0 failures, 0 skips; 4.346s |
| fast | test_monitoring*.py | PASS | 22 discovered: 21 passed, 0 failures, 1 skip; 0.322s |
| fast | test_deploy_hold.py | PASS | 15 passed; 0.210s |
| fast | test_service_labels.py | PASS | 8 passed; 0.059s |
| fast | bash -n, cleanup and installer | PASS | 2 files, exit 0 |
| fast | git diff --check origin/develop HEAD | PASS | topic delta has no whitespace errors |

Total Linux unit tests: 128 discovered, 127 passed, 0 failures, 1 optional skip. No tests/run-all.sh process started; all launched test commands completed, and pipeline status shows no held Slots for this checkout.

## Regressions
- Monitoring, deploy-hold and service-label regression suites above: 44 passes and 1 optional skip.
- An index-wide whitespace check also saw pre-existing trailing spaces in incoming develop drill logs; these are absent from the topic delta and were preserved as upstream evidence.

Failing at base: imported upstream log whitespace only; not a test failure.
Fixed: the CHANGELOG merge conflict; both disk-hygiene and status-page entries retained. RUNBOOK and MONITORING merged automatically and were reviewed to retain both features.

## Edge and failure cases
- Busy runners, symlinks, interrupted cleanup/restart, real flock contention and release, failed cleanup steps, malformed holds and image safety all exercised by the 83-case suite.
- No unresolved merge markers; no unmerged index entries.

## NOT_RUN
- `promtool check rules backend/deploy/monitoring/alerts.yaml`: optional tool absent.
- PR CI runs after push; green is required before completing delivery.
- Shared VM cleanup not rerun; recorded real-run evidence retained.

## Findings
- VM residual disk usage remains 92%; below-80% target requires an owner capacity decision.
- VM-installed revision 41a01b42 needs reinstall after merge to include final lock/exit-status fixes.
- Windows Git Bash command-fake limitation remains; this follow-up uses Linux only.
- Prior task review is reported stale by the pipeline because incoming develop added CHANGELOG entries. No replacement independent review is claimed; this follow-up's merge and publication were explicitly authorized by the run lead.

## Merge and gate
- Run-lead follow-up dispatch ctx_ac2b4a129352 explicitly authorizes merging origin/develop into the topic, resolving documentation conflicts, rerunning Linux checks, committing the report, pushing and watching PR CI; no merge of the PR is authorized.
- Merge commit: a58d41644e55af2bf07b7563204b3ea3c191461b; develop parent: 415215ba07dae8abc57f743c159977449f27c149. Only CHANGELOG conflicted; all feature entries retained. No rebase or force-push.
- Historical gate: READY_FOR_PR, exit 0, before the original report commit and PR creation. This follow-up does not claim a fresh independent task review or a fresh gate: the pipeline calls the earlier review stale because develop added CHANGELOG entries. Current merge/publication authorization comes from the explicit follow-up dispatch.

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/623
- Title: rpg-mmo-server: cloud test VM disk hygiene - scheduled Docker build-cache and runner work-dir cleanup, disk alert
- Base: develop. Head: chore/deploy/vm-disk-hygiene.
- Original delivery stopped on GitHub CONFLICTING/DIRTY with zero CI checks. The authorized follow-up resolved the conflict locally and reran the checks above before publication.

## CI
Command: `gh pr checks 623 --watch`.

| Check | State | Link |
|---|---|---|
| PR checks | pending follow-up push | https://github.com/Cuvara/rpg-mmo-server/pull/623/checks |

Final state: pending. No green CI claim is made before checks finish.

## Cost
- Sessions: original integrator session resumed for one explicitly authorized follow-up; prior exact session total not recorded.
- Models: configured integrator Codex gpt-6.1-sol high; prior task workers/reviewers described in the original task-lead report.
- Tokens: not recorded per session.

VERDICT: PASS (Linux delta QA); delivery awaits PR CI.
