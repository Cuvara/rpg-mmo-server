PASS: https://github.com/Cuvara/rpg-mmo-server/pull/664, CI green (15 of 15 checks pass)

# Run report - s19-g1-half-cpu / server (integration)

Candidate SHA: c6b4a9bea725f2f7e79994c161c89fbbfff8e5fc   (`git rev-parse HEAD` in the QA tree: c6b4a9bea725f2f7e79994c161c89fbbfff8e5fc - equal)
QA agent: claude   Implementers: g1-half-cpu: claude
Tree: the integration checkout (, branch test/measure/s19-g1-half-cpu)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| g1-half-cpu | per-game-server player ceiling at 0.5 vCPU stated with run ids | PASS | `backend/docs/measurements/2026-12-25-g1-half-cpu-r4.md` section 5.5: last pass 75 (`g1hc4-20261225-cpu050-p075-r1..r3`), first fail 100 (`g1hc4-20261225-cpu050-p100-r1..r3`), stated as a bracket and not a players-per-server figure (ADR-7) |
| g1-half-cpu | G1 row updated | PASS | `backend/docs/READINESS-GATES.md` new G1 row "0.5 vCPU re-run, quiet generator host (2026-12-25)" plus intro and Gate-table text; `backend/docs/TIER-SIZING.md` source row, G1 cell row, limits text and run-id index row, all with `g1hc4-20261225-*` ids |

## Checks
`run-checks.py --repo server --tier fast` (evidence `server-20261225T134611-34604-4f11cb87.json`); `--tier all --dry-run` reports "none registered for these paths", so the registry declares no module check for docs and results paths.
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged. Summary: PASS 1 |
| plan | analyzer verdict PASS or FAIL for G1 0.5 vCPU / 256 MiB, or INCONCLUSIVE with a named non-host cause | PASS | Re-ran `analyze.py backend/loadtest/results/2026-12-25-g1-half-cpu-r4/7d6fedb --json <tmp>` (exit 0): output JSON identical to the committed `summary.json`. `brackets.cpu050`: 8.33 ms BRACKETED last_pass 75 first_fail 100; 16.67 ms BRACKETED last_pass 75 first_fail 100. 17 runs, 17 valid, 0 invalid_reasons, `as_registered_excluded_runs` empty, `cotenant_starved_runs` empty, anchor ties (median 4.742 ms in 3.4-5.8), drift pass. Verdicts: 25/50/75 pass both in 3 of 3; 100 fail both in 3 of 3 |
| plan | host-gate pre-check recorded | PASS | 17 of 17 runs carry `host_gate` (20 samples, busy_med 0.0-1.0, load1 0.00-0.22, pass true, attempts 1); 17 `separate/<run>/gate-1-status.json` files; `preflight-shared.txt` and `inspect` evidence present; record 3.6 and 5.1 |
| plan | CI green on the PR | PASS | PR #664: 15 of 15 checks pass (CI section) |

## Regressions
- Suites outside the owned paths that ran, with counts: none run - the change touches only docs, a measurement record, its helpers and raw results (all 975 changed files inside the task paths; 0 outside; 0 `.env`); no code module is changed.

Failing at base: none
Fixed: none

## Edge and failure cases
- Pre-registration integrity - `git diff 7d6fedbb bc455816` on the record shows zero removed lines, so sections 1-3 were not edited after the run; Amendment B1 commit `79864af1` (05:40:49Z) falls in the stop-rule pause after the first run (05:39:45-05:40:49Z) as recorded - consistent.
- Leak audit - `driver.py audit`: "audit: 971 files, 0 hits" (exit 0); extra grep for instance ids, security group ids and private IPs: 0 hits.
- Whitespace and line endings - `git diff --check origin/develop...HEAD` (excluding raw results): clean; helpers committed LF (`git ls-files --eol`), `.sh` with `eol=lf`.
- Mergeability - `git merge-tree --write-tree origin/develop HEAD`: exit 0, no conflict (develop is 12 commits ahead).
- Changelog - `backend/CHANGELOG.md` [Unreleased] Added entry present with run ids; repo has no `changelog.d/` so a direct entry is the convention.
- Test slot - `locks/run-all-slots` empty; no `tests/run-all.sh` run started by this session.

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - external, PR not yet opened at QA time.

## Findings
- none

## Gate
Command: `factory-pipeline.py gate s19-g1-half-cpu.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr, exit 0)
- Blockers: none
- Notes: `g1-half-cpu: SAME_MODEL (fallback: codex unavailable); note: delta verify of CHANGELOG line after nit fix`; `g1-half-cpu: subtask prereg SAME_MODEL (single verify)`
- Commands the gate printed: `git push -u origin test/measure/s19-g1-half-cpu`; `gh pr create --base origin/develop --head test/measure/s19-g1-half-cpu --title 'G1 re-run: 0.5 vCPU / 256 MiB game-server shape on a quiet host' --body-file <report>` (run with `--base develop`, the branch name on the remote); `gh pr checks <pr> --watch`

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/664
- Title: G1 re-run: 0.5 vCPU / 256 MiB game-server shape on a quiet host
- Base: develop   Head: test/measure/s19-g1-half-cpu

## CI
Command: `gh pr checks 664 --watch`
| Check | State | Link |
|---|---|---|
| Build gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275325/job/159958910518 |
| Build smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275325/job/159958910538 |
| Integration tests / backend/integration_test | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275325/job/159957262325 |
| PostgreSQL and Redis restore rehearsal | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275350/job/159955721983 |
| Proto bindings up to date | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275325/job/159955722664 |
| Publish AOT | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275383/job/159960177384 |
| Test & Build | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275383/job/159955722142 |
| Test deploy contracts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275325/job/159955723120 |
| Test deploy shell scripts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275325/job/159955723058 |
| Test gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275325/job/159956426496 |
| Test loadtest / backend/loadtest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275325/job/159956426413 |
| Test nakama / backend/nakama | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275325/job/159956426545 |
| Test shared / backend/shared | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275325/job/159955723090 |
| Test smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275325/job/159956426454 |
| Test verify probe / backend/deploy/k8s/verify/probe | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51742275325/job/159956426498 |

Final state: green (15 of 15 pass)

## Cost
- Sessions: task lead and verify sessions for g1-half-cpu, plus this integrator session
- Models: claude-opus-5-5 for every step (Codex off by owner decision 2026-12-22)
- Tokens: not recorded

VERDICT: PASS
