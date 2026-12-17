PENDING: PR and CI not yet recorded

# Run report - s6-d-burn-in-start / server (integration)

Candidate SHA: 3c61888665d8c1523b8cfe4f4dd23295d7d9e6e0   (`git rev-parse HEAD` in the QA tree: 3c61888665d8c1523b8cfe4f4dd23295d7d9e6e0 - equal)
QA agent: claude (claude-opus-5-5)   Implementers: burn-in-start/collector: codex gpt-6.1-sol, burn-in-start/analysis: codex gpt-6.1-sol, burn-in-start/docs: claude-sonnet-5-5, burn-in-start/spotcheck: codex gpt-6.1-sol, fix-1/fix-2: codex gpt-6.1-sol, START/END record: task lead (claude)
Tree: C:/Workspaces/UnityIndie/int-burn-in (integration worktree, branch test/measure/burn-in)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| burn-in-start | pre-registered burn-in plan committed before start | PASS | `backend/docs/measurements/2026-12-17-burn-in.md` added in 728abcf9 (2026-12-17T01:34:43Z); fix commits 73c3332c (01:45:10Z) and 4186d412 (01:56:09Z) also precede START 02:02:40Z. The two commits after START (1ba9809d, 51b0f561) change only section 1: START/END values, the install record paragraph and the derived spot-check end date (corrected to START+120 h, matching the pre-registered rule in sections 3 and 6). Rules R1-R5 (section 3) and expected values (section 5) are unchanged after START. |
| burn-in-start | collector installed and running on the VM with tests; analysis script ready | PASS (record) | Tests: 93/93 burn-in tests pass (below). Analysis script `backend/deploy/host/burn-in-analyze.py --help` prints its interface. VM install: record section 1 install paragraph (snapshot line 1 `ts` 2026-12-17T02:02:40Z, line 2 from the timer at 02:07:36Z, 29 containers, no collector errors, timer `rpg-burn-in-collect.timer` hourly at :07). QA did not re-observe the VM (no SSH from this session); see NOT_RUN. |
| burn-in-start | nightly smoke targets the pilot stand-in | PASS | Record section 1.1 names the manual stack `rpg-mmo-meta` as the stand-in. `gh run view 49768227392`: event `schedule`, conclusion `success`, created 2026-12-16T09:50:29Z on develop; log shows 5 PASS legs (nakama_health, device_auth, gateway_token_rpc, gateway_auth, gameserver_join) and `SMOKE=PASS`. `REMOTE-SMOKE.md:110-111` links the burn-in R1 rule. No workflow change needed. |
| burn-in-start | start time and planned end time recorded; restore spot-check command documented | PASS | Record section 1 table: START `2026-12-17T02:02:40Z`, END `2026-12-24T02:02:40Z` (= START + 168 h); START is outside 08:00-18:00 UTC as the record requires. Section 6 documents the command (`set -a; . /etc/rpg-mmo/offsite.env; set +a; bash host/burn-in-restore-spotcheck.sh --identity <IDENTITY_FILE> --set latest`), the window START+48 h..START+120 h (2026-12-19T02:02:40Z..2026-12-22T02:02:40Z), and the db-backup-restore human gate; `burn-in-restore-spotcheck.sh --help` prints the same command. |

## Checks
`run-checks.py --repo server --tier fast --paths <20 changed paths 60eec497..HEAD>` (evidence `server-20261217T091342-13228-64fe9bb0.json`):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner/canonical-checkout-guard | PASS | canonical checkout C:\Workspaces\UnityIndie\rpg-mmo-server unchanged |

The registry fast tier resolves no deploy test check for these paths, so QA ran the plan's named check directly:
| Tier | Check | State | Evidence |
|---|---|---|---|
| plan | shell/python tests for collector and analysis (`wsl.exe ... cd backend/deploy/tests && RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie python3 -B -m unittest test_burn_in_collect test_burn_in_collect_install test_burn_in_analyze test_burn_in_spotcheck`) | PASS | `Ran 93 tests in 5.564s` / `OK` (WSL Python 3.12) |
| plan | `bash -n` on burn-in-collect.sh, burn-in-restore-spotcheck.sh, install-burn-in-collect.sh | PASS | 3 of 3 `syntax ok` |
| plan | `python3 -m py_compile host/burn-in-analyze.py` | PASS | 1 of 1 compiled (the `__pycache__` it wrote was removed by literal path) |
| plan | `git diff --check 60eec497..HEAD` | PASS | 0 findings |
| plan | CI green on the PR | NOT_RUN (at QA) | PR not opened yet; graded in the integrator report after `gh pr checks --watch` |

## Regressions
- Suites outside the owned paths that ran, with counts: none run - the change adds new files under `backend/deploy/host`, `backend/deploy/systemd`, `backend/deploy/tests` and docs only; no existing script or test was modified (diff 60eec497..HEAD: 20 files, 2748 insertions, 0 deletions). The rest of `backend/deploy/tests` (test_internal_ports needs a docker compose plugin not present in WSL) runs in CI.

Failing at base: none
Fixed: none

## Edge and failure cases
- Collector error rows, redacted container names, invalid container entries, RestartCount reset 3 to 0, planned windows over 2 h, in-progress smoke runs after END - covered by the 93 unit tests (fix-1 and fix-2 test methods) - pass.
- Analyzer called without required inputs - `burn-in-analyze.py --start ... --end ... --snapshots /nonexistent` - argparse rejects it: `error: the following arguments are required: --log, --smoke-runs, --deploy-runs`.
- Spot-check `--help` - prints the operator command and the authorization reminder - matches record section 6.
- Post-START edits to the pre-registration - inspected `git show 1ba9809d 51b0f561` - only section 1 install facts and derived dates changed.

## NOT_RUN
- Live VM re-check of the collector timer and snapshot log - `ssh ubuntu@<vm-ip> 'systemctl list-timers rpg-burn-in-collect.timer; tail -2 /var/lib/rpg-burn-in/snapshots.jsonl'` - no SSH host or access rule in this QA session; evidence is the run lead's install record.
- CI on the PR - `gh pr checks <pr> --watch` - PR opened after QA by the integrator.

## Findings
- none blocking. Open nits carried from the task review (not regressions): `/etc/rpg-mmo` mode 0755 vs 0750; whether raw snapshots.jsonl is committed in phase 2; CHANGELOG "Fixed" entries for unreleased features; analyzer does not filter by burn_in_id; spot-check decrypts onto a 92%-full root disk unless `--dir` is given.


QA verdict recorded: `factory-pipeline.py verdict ... --task integration:server --phase qa --sha 3c61888665 --by claude --state PASS` (integration_server__qa.json).

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s6-d-burn-in-start.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none. The first gate run reported `BLOCKER server: fast checks not PASS on the integrated tree: python-compile STALE`; the integrator ran `run-checks.py --repo server --tier fast --paths .github/ --only server.ci/python-compile` (PASS, exit 0, evidence `server-20261217T091521-37036-1e6521b3.json`) and the second gate run was READY. Note: `ci-run HUMAN_REQUIRED` (graded under CI below).
- Commands the gate printed: `git push -u origin test/measure/burn-in`; `gh pr create --base origin/develop --head test/measure/burn-in --title 'rpg-mmo-server: R8 7-day burn-in - pre-register, automate evidence collection and start (phase 1)' --body-file <report>`; `gh pr checks <pr> --watch`. The PR was opened with `--base develop` (the branch name; `origin/develop` is the remote-tracking ref).

## PR
- URL: PR_URL_PLACEHOLDER
- Title: rpg-mmo-server: R8 7-day burn-in - pre-register, automate evidence collection and start (phase 1)
- Base: develop   Head: test/measure/burn-in

## CI
Command: `gh pr checks <pr> --watch`
CI_TABLE_PLACEHOLDER

## Cost
- Sessions: 14 (1 task lead; 4 implementer subtasks: collector, analysis, spotcheck on codex, docs on claude; 2 fix rounds on codex; 5 review sessions at 2c97b9e1, 73c3332c, 4186d412, 51b0f561, 6645edad; QA inside the verify sessions; 1 integrator)
- Models: implementers codex gpt-6.1-sol medium (collector, analysis, spotcheck), claude-sonnet-5-5 high (docs), codex gpt-6.1-sol high (fix-1) and xhigh (fix-2); reviews and QA claude-opus-5-5 high; integrator claude-opus-5-5 medium
- Tokens: not recorded

VERDICT: PASS
