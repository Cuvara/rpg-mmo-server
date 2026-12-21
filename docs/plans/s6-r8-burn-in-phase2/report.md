BLOCKED: gate NOT_READY - burn-in-phase2 reviewed by claude only; cross-model review needs codex (or --allow-same-model when codex is unavailable). Push, PR and CI skipped.

# Run report - s6-r8-burn-in-phase2 / server (integration)

Candidate SHA: b923b220c57b7660237a5f4a3595a66e60d30fe7   (`git rev-parse HEAD` in the QA tree: b923b220c57b7660237a5f4a3595a66e60d30fe7 - equal)
QA agent: claude   Implementers: burn-in-phase2: claude (task lead)
Tree: ${RPG_FACTORY_WORKSPACE}/int-burn-in-phase2 (integration checkout, branch test/measure/burn-in-phase2)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| burn-in-phase2 | phase 2 verdict per pass rule with evidence | PASS | `backend/docs/measurements/2026-12-17-burn-in.md` section 9.2: shortened verdict R1-R5 all PASS, Overall PASS (exit 0); pre-registered window as of the cut Overall INCOMPLETE (exit 3; R1, R3, R4 open, R2 and R5 PASS). Sections 9.3-9.5 give per-rule evidence; 9.4 classifies all 22 in-scope events (all PLANNED, each covered by a successful `Deploy manual rpg-mmo-meta` job in `cd-runs-in-window.tsv`) and 39 out-of-scope events (33 PLANNED, 6 UNPLANNED, not counted). Analyzer output re-run by QA: 22 in-scope, 39 out-of-scope, 6 out-of-scope UNPLANNED - equal to the record |
| burn-in-phase2 | deviation recorded (owner decision, hours covered, addendum command) | PASS | Header status paragraph and section 9.1: owner decision 2026-12-21, cut `2026-12-21T03:02:40Z`, 97 h of 168 h = 57.7%, collector timer left running; mechanics changes (`--cut`, R1 `floor(hours/24)` = 4) in 9.1 and 9.7; section 9.9 gives the addendum command (no `--cut`, earliest 2026-12-24T02:33Z) with exit-code reading; 9.10 "Not yet run"; 9.8 limitations |
| burn-in-phase2 | no IP, host name or secret in committed data | PASS | Scan of all 2500 added lines of `git diff origin/develop...HEAD`: one IPv4, `127.0.0.1` (loopback Prometheus endpoint comment, declared in 9.8); host-like strings are only public `github.com/Cuvara/rpg-mmo-server/actions/runs/...` job links; no AWS key, GitHub token, JWT, private key or password pattern; "secret" appears 5 times, all prose. `snapshots.jsonl` key set (33 leaf paths) holds no host name, address or user field; the only paths are the gha-runner deploy-hold file and the rpg deploy-control hold paths, already in the repo on develop (`backend/deploy/aws/bootstrap/host/rpg-hold-check`). `docs/plans/burn-in-phase2/subplan.json` carries the local workstation plan path `<plans>/...` (same convention as `docs/plans/burn-in/subplan.json` on develop; not VM data) |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner/canonical-checkout-guard (`run-checks.py --repo server --tier fast --paths <17 changed files>`) | PASS | Summary: PASS 1. The registry maps no other fast check to these paths (Python deploy tests and docs) |
| manual | burn-in analyze tests: `python -B -m unittest tests.test_burn_in_analyze -v` in `backend/deploy` | PASS | `Ran 60 tests in 1.660s` / `OK` |
| manual | verdict table reproduced from committed data (README "Reproduce the verdict" command with `--cut 2026-12-21T03:02:40Z`) | PASS | exit=0; `diff` of Window..Overall block against record section 9.2: identical |
| manual | pre-registered window as of cut (same command without `--cut`) | PASS | exit=3; `diff` against record section 9.2 second block: identical |
| manual | collector log integrity | PASS | `sha256sum snapshots.jsonl` = `75fd91c08d0ea3ae5a33fd3863c0600a1fe51b9b00477c2ab014d8736a76b1f5` (equal to README and 9.1); `wc -l` = 98 |
| external | CI green on the PR | NOT_RUN | Runs after push in integrator step 4; result goes into the integrator report |

## Regressions
- `backend/deploy` unittest discover could not run as a package (`ImportError: Start directory is not importable`, tests dir has no `__init__.py`); the module-targeted run above is the suite this change owns. No other suite touches the changed paths.

Failing at base: none
Fixed: none

## Edge and failure cases
- `--cut` before START + 24 h (`2026-12-17T20:00:00Z`) - analyzer run - exit 2, "Input error" (guard at `burn-in-analyze.py:101`). As designed.
- `--cut` after END (`2026-12-25T00:00:00Z`) - analyzer run - exit 2. As designed.
- `--cut 2026-12-20T06:00:00Z` (before the spot-check at 06:11:15Z) - analyzer run - R1 required 3, found 4 PASS; R5 FAIL because the spot-check finished after the window end; Overall FAIL, exit 1. See finding (nit); it does not affect the committed cut.
- Open full window - covered by the no-`--cut` run above and the regression tests of 9.7: R4 INCOMPLETE, no false FAIL.

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - external; runs after push in step 4.

## Findings
- backend/deploy/host/burn-in-analyze.py:264 nit - with a `--cut` that ends inside day 3-5 before the spot-check ran, R5 prints FAIL rather than INCOMPLETE, so a shortened window could be reported as FAIL for a check that is not yet due. Expected fix (later, optional): R5 INCOMPLETE when no spot-check finished by `window_end` and `window_end < start + 120 h`. Not reachable with the committed cut (spot-check 2026-12-20T06:11Z, cut 2026-12-21T03:02Z).

QA verdict recorded: PASS (`factory-pipeline.py verdict ... --task integration:server --phase qa --sha b923b220c5`).

## Gate
Command: `factory-pipeline.py gate <plans>/s6-r8-burn-in-phase2.plan.json`   Result: NOT READY (exit 1)
- Blockers: `BLOCKER burn-in-phase2: reviewed by claude, cross-model review needs codex (or --allow-same-model when it is unavailable)`
- Commands the gate printed: not printed - gate NOT_READY

## PR
- URL: not opened - gate NOT_READY (spec step 6 stops before push)
- Title: -
- Base: develop   Head: test/measure/burn-in-phase2

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| - | not run | - |

Final state: not run - no PR (gate NOT_READY)

## Cost
- Sessions: 1 integrator session (this report); task lead and review sessions not counted here
- Models: integrator claude-opus-5-5
- Tokens: not recorded

## Next step for the run lead
Run a codex cross-model review of task burn-in-phase2 at its commit, or, if codex is unavailable, re-run the gate with `--allow-same-model`. Then re-dispatch the integrator from step 2; the QA PASS at b923b220 stays valid while HEAD is unchanged.

VERDICT: BLOCKED

## Run lead decision (2026-12-21)

The task's implementation sessions were mixed: Codex and Claude both implemented parts. No single reviewer family is cross-model for every commit. The Claude review PASS stands with --allow-same-model. Integration QA reproduced both verdict tables byte-identical from the committed data, which is independent evidence.
