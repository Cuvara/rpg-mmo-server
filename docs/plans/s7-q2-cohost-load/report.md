PASS: PR pending, CI pending

# Run report - s7-q2-cohost-load / server (integration)

Candidate SHA: 72fd48c29cac1cb1f66988162df313e9da3dabbc   (`git rev-parse HEAD` in the QA tree: 72fd48c29cac1cb1f66988162df313e9da3dabbc - equal)
QA agent: claude   Implementers: cohost-load: claude (prereg, run, writeback), reviews by claude and codex
Tree: ${RPG_FACTORY_WORKSPACE}/int-q2-cohost-load (integration checkout, branch test/measure/q2-cohost-load)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| cohost-load | pre-registered expected values and control arm before the run | PASS | Sections 1-3 of `backend/docs/measurements/2026-12-21-q2-cohost-load.md` (3.2 expected values, 3.3 absolute rules, 3.4 control rule, 3.7 arms c0/A/B/Ap) committed in `8ead4b86` at 2026-12-21T03:09:01Z; amendments A1-A3 each committed before their session; session 4 timed phase ran 06:14:01Z-06:35:19Z, after all of them |
| cohost-load | co-hosted run with docker stats on both map servers and a verdict | PASS | Section 10.2 run table: 10 timed runs, 18 container rows, `docker stats` CPU/memory per map server (14-15 samples per window); verdict FAIL on rule P2 (`q2co-20261221-s4-B-r1`, `map_01`, 3 overruns) in section 10; `session4-2/summary.json` field `rule_outcome_mechanical_3_9` = FAIL, matching the record |
| cohost-load | throwaway tenant purged, deploy hold cleared, temporary rules revoked | PASS | Section 10.9; `session4-2/cleanup/rules.json`: 4 created, 4 revoked, 0 remaining; `cleanup/independent-verify.json`: 0 containers/volumes/networks, both hold paths absent (exit 1), 0 temporary rules, generator stopped |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.loadtest/go-vet | PASS | exit 0 (`run-checks.py --repo server --tier fast --paths backend/loadtest/ backend/docs/measurements/ backend/docs/TIER-SIZING.md backend/CHANGELOG.md` at 72fd48c) |
| fast | server.loadtest/go-test | PASS | passed=585, failed=0, skipped=0, discovered=585 |
| fast | server.loadtest/go-build | PASS | exit 0 |
| fast | server.loadtest/loadtest-shell-syntax | PASS | exit 0 |
| fast | server.loadtest/encoding-report-smoke | PASS | exit 0 |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged; Summary PASS 6 |
| - | loadtest go tests (if loadtest code changes) | PASS (not required) | `git diff --name-only origin/develop...HEAD` has 0 `.go` files; `backend/loadtest/{cmd,load,go.mod,go.sum}` unchanged; go-test above ran anyway, 585/585 |
| external | CI green on the PR | NOT_RUN at QA | Runs after push and PR in the integrator's step 4; result goes into the integrator report |

## Regressions
- Suites outside the owned paths that ran, with counts: none run - the diff touches no code that a suite covers (0 `.go`, 0 `.cs` files).

Failing at base: none
Fixed: none

## Edge and failure cases
- Helper scripts parse - `ast.parse` over 16 `.py` helpers and `bash -n` over 4 `.sh` helpers in `backend/docs/measurements/2026-12-21-q2-cohost-load/` - all OK.
- Evidence files are well-formed - `json.load` over 780 JSON files under `backend/loadtest/results/2026-12-21-q2co-*/` - all OK.
- No private network data - grep of lines added under `backend/loadtest/results/` for IPv4 addresses, instance ids and security-group ids: 0 hits; outside results only the documentation address 192.0.2.10 (TEST-NET-1, in `session4.py`) and instance id `i-06c39713c4bc8202d`, which already appears in 50 files on `origin/develop`.
- Measurement outcome is FAIL on P2: this is the registered result of the run, not a QA failure; the write-back keeps condition 11, the two-container cell and #566 open and changes no gate value (`READINESS-GATES.md` G1 row, `backend/CHANGELOG.md`).

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - external, after the PR exists.

## Findings
- `backend/docs/measurements/2026-12-21-q2-cohost-load.md:3` nit: the status line above section 1 still says "PRE-REGISTERED ... no run has happened" while sections 4-10 record four sessions and a FAIL verdict. A reader of the first lines is misled. Expected fix: a one-line pointer to section 10 above the frozen status line (sections 1-3 stay unedited). Not blocking.

## Gate
Command: `factory-pipeline.py gate s7-q2-cohost-load.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none. The first gate call was NOT_READY (loadtest fast checks STALE); after the fast run with `--paths backend/loadtest/ ...` above it read READY. Notes: subtasks `run` and `writeback` were verified by the same model only (SAME_MODEL, single verify).
- Commands the gate printed: `git push -u origin test/measure/q2-cohost-load`; `gh pr create --base develop --head test/measure/q2-cohost-load --title '...' --body-file <report>`; `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: rpg-mmo-server measure: Standard tier co-hosted loaded run (two map servers on one host, #566)
- Base: develop   Head: test/measure/q2-cohost-load

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | - | - |

Final state: pending

## Cost
- Sessions: task lead and step sessions for `cohost-load` (prereg, run sessions 1-4, writeback, fix rounds 1-2), 3 review sessions (claude at b1c3c16f and 2e8192fd, codex at 5f87dfd0), 1 task QA, 1 integrator
- Models: prereg claude-sonnet-5-5 high; run claude-opus-5-5 high; writeback claude-sonnet-5-5 high; fix-2 codex gpt-6.1-sol xhigh; reviews claude and codex; integrator claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
