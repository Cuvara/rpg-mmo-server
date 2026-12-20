PENDING: PR not yet opened, CI not yet run

# Run report - s4-d-alloc-g6 / server (integration)

Candidate SHA: 8a3687e61d2123fdb87c46dd27420a0d5e9bf3f1   (`git rev-parse HEAD` in the QA tree: 8a3687e61d2123fdb87c46dd27420a0d5e9bf3f1 - equal)
QA agent: claude   Implementers: alloc-g6: task lead (measurement + integration test)
Tree: C:/Workspaces/UnityIndie/int-alloc-g6 (branch test/measure/alloc-g6)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| alloc-g6 | E4 integration tests run in CI (job link and run id) | PASS | `backend/docs/measurements/2026-12-16-alloc-g6.md` section 1: develop `69675c00`, run `49719594940`, job `153160875782` (https://github.com/Cuvara/rpg-mmo-server/actions/runs/49719594940/job/153160875782), 10 of 10 named E4 tests PASS, 0 SKIP. The new `TestAllocScopeConcurrentCrossGateway` (commit `1737a780`) is not in that run; its CI evidence is this PR's `Integration tests / backend/integration_test` job. Locally it passed (see Checks). |
| alloc-g6 | G6 re-read through the gateway after 4.1-4.4 with run ids at 25/50/100 players | PASS (with recorded limit) | Measurement sections 5 and 7: 18 run ids recorded, including `ag6-ramp-p25-r1-20261216T072411Z` to `ag6-churn-p100-r2-20261216T081532Z`. The eight 25/50-player cells are valid: auth p99 0.99-4.92 ms, 660 of 660 `ok` observations at or under 5 ms, 0 non-`ok`. The six 100-player cells (r1, r2, r3) are recorded but INVALID: 50 of 100 admitted, 50 `no_assignment`. The 100-player level is therefore not read, and the overall G6 result after E4 is NOT DECIDED. |
| alloc-g6 | comparison to the PR #606 baseline (pass or a filed issue) | PASS | Measurement section 7 compares each cell to the PR #606 same-cell bound (2x baseline). All 8 valid cells PASS. Defect filed: https://github.com/Cuvara/rpg-mmo-server/issues/612 (OPEN, "Gateway allocation reservations reject 100-player ramp at 50/100 after E4"). No gateway code was changed. |
| alloc-g6 | VM restored and hold cleared | PASS | `backend/loadtest/results/2026-12-16-alloc-g6-69675c0/cleanup/`: `hold.txt` hold_absent x2 at 08:42:02Z; `gateway-default.txt` and `health.txt` show all five services OK; `extra-gateway.txt` extra_gateway_absent; `generator.txt` secrets_absent; `ec2.txt` generator stopped, not terminated; `tunnels.txt` all started tunnels exited; `final-status.json` players 0, connections 0; `two-gateway/security-rule-cleanup.txt` temporary rule revoked (0 remaining), existing SSH rule unchanged. |

## Checks
`run-checks.py --repo server --paths <5 changed non-evidence paths> --tier all --approve integration-e2e` (evidence `server-20261216T161434-16068-c9c7a7bc.json`):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.integration-test/go-vet-integration | PASS | exit 0, 2.7 s |
| extended | server.integration-test/integration-e2e | PASS | passed=86, failed=0, skipped=0, discovered=86 (149.4 s). It includes `TestAllocScopeConcurrentCrossGateway` (0.24 s) and the 10 E4 tests: Singleflight x4, DupLogin x4, TenantScope x2. |
| external | server.integration-test/ci-integration | HUMAN_REQUIRED (covered by PR CI) | ci.yml job `Integration tests / backend/integration_test` |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged |

Loadtest go tests: not required. No Go source under `backend/loadtest` changed; only `backend/loadtest/results/...` evidence files and helper scripts were added.

Fast tier on the plan paths (gate scope: `backend/integration_test/ backend/loadtest/ .github/workflows/ backend/docs/measurements/ READINESS-GATES.md READINESS-REVIEW.md`), evidence `server-20261216T161818-39616-1047612e.json`:
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.loadtest/go-vet | PASS | exit 0 |
| fast | server.loadtest/go-test | PASS | passed=585, failed=0, skipped=0, discovered=585 |
| fast | server.loadtest/go-build | PASS | exit 0 |
| fast | server.loadtest/loadtest-shell-syntax | PASS | exit 0 |
| fast | server.loadtest/encoding-report-smoke | PASS | exit 0 |
| fast | server.integration-test/go-vet-integration | PASS | exit 0 |
| fast | server.ci/python-compile | PASS | exit 0 |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged |
| external | server.ci/ci-run | HUMAN_REQUIRED (covered by PR CI) | gh pr checks |

## Regressions
- Suites outside the owned paths that ran: the full integration package (86 tests: gateway + C# game server interop, singleflight, dup-login, tenant scope), 86 of 86 PASS.

Failing at base: none
Fixed: none

## Edge and failure cases
- Foreign-tenant request on the allocation path. Exercised in `TestAllocScopeConcurrentCrossGateway`, which asserts `ErrOutOfScope` and allocator calls == 1. PASS.
- 16 concurrent cold-map joins across two gateways. Exercised in the same test, which asserts one allocation and 16 reservations. PASS.
- Secret and IP leak scan over the evidence directory and the measurement doc. Grep for IPv4 addresses, `*SECRET|TRANSPORT_KEY|PASSWORD` values and private-key headers found 0 matches.
- 100-player admission. Exercised on the VM: every run admits 50 of 100. This is a real defect, filed as #612, and is out of scope here (no gateway code change allowed).

## NOT_RUN
- ci-integration: this external check runs in the PR's CI.

## Findings
- `backend/docs/measurements/2026-12-16-alloc-g6.md` section 6.2: nit. Invalid-reason strings show mojibake `â€”` in place of an em dash, copied from summary output. Expected fix: re-encode or replace it with `-`. It does not block.
- `backend/docs/measurements/2026-12-16-alloc-g6.md` section 9: informational. The record asks for the PR CI run id of `TestAllocScopeConcurrentCrossGateway`. That id is supplied by this PR's CI.
- G6 after E4 is NOT DECIDED until #612 is fixed and the 100-player level is re-read. The docs record this honestly.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s4-d-alloc-g6.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none. The first gate run was NOT_READY: fast checks were STALE for the plan paths under `backend/loadtest/` and `.github/workflows/`. After those checks ran (8 of 8 fast PASS), the gate returned READY.
- Commands the gate printed: `git push -u origin test/measure/alloc-g6`; `gh pr create --base origin/develop --head test/measure/alloc-g6 --title 'rpg-mmo-server: E4 allocation integration test in CI and G6 re-reading after 4.1-4.4 (K2 E4 4.5)' --body-file <report>` (base given as `develop`); `gh pr checks <pr> --watch`.

## PR
- URL: pending
- Title: rpg-mmo-server: E4 allocation integration test in CI and G6 re-reading after 4.1-4.4 (K2 E4 4.5)
- Base: develop   Head: test/measure/alloc-g6

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | - | - |

Final state: pending

## Cost
- Sessions: task lead alloc-g6 (implementation + VM measurement), integrator (this session)
- Models: integrator claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
