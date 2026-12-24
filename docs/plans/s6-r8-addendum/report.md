PASS: PR pending, CI pending

# Run report - s6-r8-addendum / server (integration)

Candidate SHA: 825d2307bf017f73dc9ea956790efbe63015bb5d   (`git rev-parse HEAD` in the QA tree: 825d2307bf017f73dc9ea956790efbe63015bb5d - equal)
QA agent: claude   Implementers: addendum: claude (same-model allowed, Codex off by owner decision 2026-12-22)
Tree: C:/Workspaces/UnityIndie/test-measure-burn-in-addendum (branch test/measure/burn-in-addendum)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| addendum | 168 h verdict per rule with evidence | PASS | `backend/docs/measurements/2026-12-17-burn-in.md` section 9.10.2 (table per rule R1-R5) and 9.10.3/9.10.4 (evidence per rule). Analyzer re-run over the committed `addendum/` data gives R1 PASS (7 of 7), R2 FAIL (107 planned, 3 unplanned), R3 PASS (169 found, 99.408%), R4 PASS (7 completions, max 24.04 h), R5 PASS; Overall FAIL, exit 1 |
| addendum | every unplanned event classified with its rule effect | PASS | Section 9.10.4: 5 in-scope UNPLANNED events (3 by the analyzer, 2 reclassified by the reviewer with job-level evidence), each with interval, cause and rule effect; contested `appeared rpg-tenant-watch` noted (count 6 if counted, FAIL either way). Section 9.10.5 gives the per-rule effect of the disk-full and Prometheus outage. 200 out-of-scope events counted by stack and kind. Independently verified from `verdict-full.json`: in scope 110 (PLANNED 107, UNPLANNED 3; recreate 67, manual_start 40, appeared 2, restart_policy 1), 88 after the cut; out of scope 200 (121/79). The two reclassifications match `addendum/cd-runs-addendum.tsv`: run `50722923218` has `deploy_meta_job=skipped`; run `51380524561` deploy job ended 16:56:31Z, and the event is `restart_policy` on the same id |
| addendum | no IP, host name or secret in committed data | PASS | Scan of all added lines in `git diff origin/develop...HEAD`: 0 IPv4 literals; 0 hits for EC2/AWS host names, `ip-a-b-c-d`, `.internal`, key files (`.pem`, `id_rsa`, `id_ed25519`), SG/rule ids (`sg-`, `sgr-`), private-key blocks, `AKIA`, `ghp_`, `password=`/`secret=`/`token=`. Only path hit: `/home/gha-runner/deploy-hold` (173 collector lines, one note line), the documented service-account hold path already on develop (`backend/deploy/docs/RUNBOOK-CLOUD-VM.md`, `CICD.md`, phase-2 `snapshots.jsonl`); not an operator user, host or secret |

## Checks
`run-checks.py --repo server --tier fast --paths <17 branch files>` (evidence `server-20261224T133702-46004-9762ca25.json`):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged |
No other registry check is registered for these paths (`--tier all --dry-run`: "none registered for these paths"). Plan checks run directly:
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | burn-in analyze tests pass | PASS | `cd backend/deploy && python -B -m unittest tests.test_burn_in_analyze`: Ran 67 tests, OK |
| fast | verdict table reproduced from the committed data | PASS | README "Reproduce the 168 h verdict" command: exit 1; output equal to `addendum/verdict-full.md` and `--json` equal to `addendum/verdict-full.json` (byte-equal after CRLF normalisation; Windows stdout writes CRLF) |
| external | CI green on the PR | NOT_RUN at QA | Runs after push and PR (step 4); result in the run report |

## Regressions
- Phase-2 verdict with the fixed analyzer on the committed phase-2 files (`--cut 2026-12-21T03:02:40Z`): R2 PASS (22 planned, 0 unplanned), Overall PASS, exit 0 - unchanged from section 9.2.
- Addendum data cut at 2026-12-21T03:02:40Z: R2 PASS (22, 0), Overall PASS, exit 0 - consistent with the phase-2 result.

Failing at base: none
Fixed: none

## Edge and failure cases
- Stretched `updatedAt` of old `cd.yml` runs - analyzer from `ce058b13~1` run on the addendum data - R2 PASS (110 planned, 0 unplanned), exit 0: the false PASS the record describes in 9.10.7 is reproduced; the fixed analyzer lists 89 `rejected_deploy_runs` (reason `exceeds_max_run`), matching the record.
- Collector log integrity - `sha256sum addendum/snapshots.jsonl` = `98e8d09b...9c9bc`, 173 lines, `head -98` byte-identical to the phase-2 `snapshots.jsonl` - matches README and record.

## NOT_RUN
- CI green on the PR - `gh pr checks <pr> --watch` - external, runs after the PR is opened (step 4).

## Findings
- none

## Gate
Command: `factory-pipeline.py gate s6-r8-addendum.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr, exit 0)
- Blockers: none
- Notes: addendum SAME_MODEL (Codex unavailable; delta review PASS 859ef9df..9e75a7f2, full verify PASS at 859ef9df); subtasks analyzer and record SAME_MODEL (single verify)
- Commands the gate printed: `git push -u origin test/measure/burn-in-addendum`; `gh pr create --base develop --head test/measure/burn-in-addendum --title 'rpg-mmo-server measure: R8 burn-in seven-day addendum (START..END)' --body-file <report.md>`; `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: rpg-mmo-server measure: R8 burn-in seven-day addendum (START..END)
- Base: develop   Head: test/measure/burn-in-addendum

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | pending | - |

Final state: pending

## Cost
- Sessions: task lead and verify sessions for `addendum` (analyzer and record subtasks), 1 integrator (this session)
- Models: claude-opus-5-5 for every step (Codex off)
- Tokens: not recorded

VERDICT: PASS
