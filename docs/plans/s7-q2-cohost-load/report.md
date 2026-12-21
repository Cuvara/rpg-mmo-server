PASS: https://github.com/Cuvara/rpg-mmo-server/pull/638, CI green (15 of 15 checks pass at 2edc287b)

# Run report - s7-q2-cohost-load / server (integration)

Candidate SHA: 90f98a21aff8294cae78c81c55f40c69c30c0021   (`git rev-parse HEAD` in the QA tree: 90f98a21aff8294cae78c81c55f40c69c30c0021 - equal)
QA agent: claude   Implementers: cohost-load: claude (prereg, run, writeback, hygiene fix), reviews by claude and codex
Tree: ${RPG_FACTORY_WORKSPACE}/int-q2-cohost-load (integration checkout, branch test/measure/q2-cohost-load)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| cohost-load | pre-registered expected values and control arm before the run | PASS | Sections 1-3 of `backend/docs/measurements/2026-12-21-q2-cohost-load.md` committed in `8ead4b86` (2026-12-21T03:09:01Z), before session 4 (timed 06:14:01Z-06:35:19Z). `git diff 8ead4b86` over sections 1-3 changes only 4 lines (literal loopback address replaced by "the loopback address"), disclosed in section 10.8 |
| cohost-load | co-hosted run with docker stats on both map servers and a verdict | PASS | Section 10.2: 9 timed runs (c0 x2, A x3, B x3, Ap x1), 18 container rows with `docker stats` CPU med/max and memory max per map server (14-15 samples per window). Verdict line in section 10 and 10.4: FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading (`B-r1` `map_01`, 3 overruns). `session4-2/summary.json` `rule_outcome_mechanical_3_9` = FAIL, same value as the as-run copy at `2e8192fd` |
| cohost-load | throwaway tenant purged, deploy hold cleared, temporary rules revoked | PASS | `session4-2/cleanup/rules.json`: 4 created, 4 revoked, 0 remaining. `cleanup/independent-verify.json`: containers 0, volumes 0, networks 0, session dir absent, both hold paths exit 1 (absent), temporary rules remaining 0, generator stopped. `session/hold-cleared.json`: action clear, current and legacy absent |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.loadtest/go-vet | PASS | exit 0 (`run-checks.py --repo server --tier fast --paths backend/loadtest/ backend/docs/measurements/ backend/docs/TIER-SIZING.md backend/docs/READINESS-GATES.md backend/docs/READINESS-REVIEW.md backend/CHANGELOG.md` at 90f98a2) |
| fast | server.loadtest/go-test | PASS | passed=615, failed=0, skipped=0, discovered=615 |
| fast | server.loadtest/go-build | PASS | exit 0 |
| fast | server.loadtest/loadtest-shell-syntax | PASS | exit 0 |
| fast | server.loadtest/encoding-report-smoke | PASS | exit 0 |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged; Summary PASS 6 |
| - | loadtest go tests (if loadtest code changes) | PASS (not required) | `git diff --name-only origin/develop...HEAD`: 0 `.go`/`.cs`/`go.mod`/`go.sum` files; go-test ran anyway, 615/615 |
| external | CI green on the PR | NOT_RUN at QA | PR #638 exists; CI runs after the push in the integrator's step 4 |

## Regressions
- Suites outside the owned paths that ran, with counts: none run - the diff touches no code that a suite covers (0 `.go`, 0 `.cs` files).

Failing at base: none
Fixed: none

## Edge and failure cases
- Helper scripts parse - `ast.parse` over 16 `.py` helpers, `bash -n` over 4 `.sh` helpers in `backend/docs/measurements/2026-12-21-q2-cohost-load/` - all OK.
- Evidence files are well-formed - `json.load` over 780 JSON files under `backend/loadtest/results/2026-12-21-q2co-*/` - 0 bad.
- No private network data - regex over lines added by the cohost-load paths: IPv4 1 hit, `192.0.2.10` (TEST-NET-1 documentation address in `session4.py`); instance ids, security-group ids, cloud host names and public address-lookup hosts: 0 hits; key paths: 0 (helpers require `RPG_VM_SSH_KEY` and `Q2CO_OPERATOR_CIDR` from the environment, no default).
- Post-run helper edits (hygiene fix `41655a2d`..`c6b5c871`) are disclosed in record 10.8 with the as-run commit `2e8192fd`; generated evidence (`summary.json`) is unchanged against that commit for the mechanical field.
- Measurement outcome FAIL on P2 is the registered result of the run, not a QA failure; the write-back keeps condition 11, the two-container cell and #566 open.

## NOT_RUN
- CI on the PR - `gh pr checks 638 --watch` - external, after the push.

## Findings
- `backend/docs/measurements/2026-12-21-q2-cohost-load.md:3` nit: the status line still says "PRE-REGISTERED ... no run has happened" while sections 4-10 record the run and verdict. Expected fix: a pointer to section 10 above the frozen line. Not blocking (carried from the previous integration QA).

## Gate
Command: `factory-pipeline.py gate s7-q2-cohost-load.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none. Notes: subtasks `run` and `writeback` were verified by the same model only (SAME_MODEL, single verify).
- Commands the gate printed: `git push -u origin test/measure/q2-cohost-load`; `gh pr create --base develop --head test/measure/q2-cohost-load --title '...' --body-file <report>`; `gh pr checks <pr> --watch`. PR #638 already existed from the previous integration pass at `72fd48c`; this pass pushes the new head to it and updates its body.

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/638
- Title: rpg-mmo-server measure: Standard tier co-hosted loaded run (two map servers on one host, #566)
- Base: develop   Head: test/measure/q2-cohost-load
- Merge state before push: MERGEABLE, CLEAN; origin/develop has 0 commits not in HEAD.

## CI
Command: `gh pr checks 638 --watch`
| Check | State | Link |
|---|---|---|
| Build gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958182/job/156656033845 |
| Build smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958182/job/156656033767 |
| Integration tests / backend/integration_test | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958182/job/156654382352 |
| PostgreSQL and Redis restore rehearsal | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958121/job/156653291115 |
| Proto bindings up to date | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958182/job/156653292279 |
| Publish AOT | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958196/job/156658426779 |
| Test & Build | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958196/job/156653291182 |
| Test deploy contracts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958182/job/156653292751 |
| Test deploy shell scripts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958182/job/156653292659 |
| Test gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958182/job/156653935604 |
| Test loadtest / backend/loadtest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958182/job/156653935743 |
| Test nakama / backend/nakama | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958182/job/156653935610 |
| Test shared / backend/shared | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958182/job/156653293016 |
| Test smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958182/job/156653935706 |
| Test verify probe / backend/deploy/k8s/verify/probe | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/50764958182/job/156653935545 |

Final state: green (15 pass, 0 fail, at 2edc287b)

## Cost
- Sessions: task lead and step sessions for `cohost-load` (prereg, run sessions 1-4, writeback, fix rounds 1-3 including the hygiene fix), review sessions by claude and codex, 1 task QA, 2 integrator passes (72fd48c, 90f98a2)
- Models: prereg claude-sonnet-5-5 high; run claude-opus-5-5 high; writeback claude-sonnet-5-5 high; hygiene fix claude-opus-5-5; reviews claude and codex; integrator claude-opus-5-5 medium
- Tokens: not recorded

VERDICT: PASS
