PENDING: PR not yet opened, CI not yet run

# Run report - s4-d-g6-gateway-leg / server (integration)

Candidate SHA: c1140d13976dc08ea2d4d0de88a54fb95c2934c3   (`git rev-parse HEAD` in the QA tree: c1140d13976dc08ea2d4d0de88a54fb95c2934c3 - equal)
QA agent: claude   Implementers: login-latency-harness: codex, g6-runs: claude, readiness-docs: claude
Tree: C:/Workspaces/UnityIndie/int-g6 (branch test/measure/g6-gateway-leg)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| g6-gateway-leg | auth p99 measured through the gateway at 25, 50 and 100 players with run ids (pass or a filed issue) | PASS | `backend/docs/measurements/2026-12-16-g6-gateway-leg.md` sections 5.1 and 7: 12 valid matrix runs (ramp and churn at 25/50/100, r1+r2), server auth p99 3.67-4.91 ms, 1 539 of 1 539 `result="ok"` observations in `le=0.1`; run ids such as `g6-ramp-p100-r1-20261215T220005Z`, `g6-churn-p100-r2-20261215T223405Z`; raw run directories under `backend/loadtest/results/2026-12-16-g6-gateway-leg-4b90335/` (14 runs + idle + limiter control). Gate PASS, so no issue needed |
| g6-gateway-leg | docker stats footprint for every container recorded | PASS | record section 5.4 (gateway, Redis, both Postgres, Nakama, both map servers, monitoring sum); per-run `docker-stats-summary-window.tsv` and `docker-stats.log` in every run directory; results `README.md` table |
| g6-gateway-leg | G6 status updated in READINESS-GATES and READINESS-REVIEW | PASS | `backend/docs/READINESS-GATES.md` G6 Instrument/Status rows and section 3 G6 row changed; `backend/docs/READINESS-REVIEW.md` G6 gate-table row "PASS (auth gate, on the AWS test stack)", section "G6. Session lifecycle latency — PASS", 6.1 item 12 struck; `TIER-SIZING.md` 1.4 updated |
| g6-gateway-leg | VM restored and hold cleared | PASS | record section 10; `results/.../cleanup-server.txt`: hold `task=g6-gateway-leg` cleared 2026-12-15T22:45:41Z, legacy hold absent, `GATEWAY_CONN_RATE_PER_MIN=10` / `BURST=10`, compose hash `a857285d...` equal to plan-time hash, `stack.sh health` all OK, map servers `restarts=0`, VM checkout `882c8a51`; generator VM stopped, secrets shredded (record section 10) |

## Checks
`run-checks.py --repo server --paths <backend/loadtest changed files> --tier fast` (RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.loadtest/go-vet | PASS | exit 0 |
| fast | server.loadtest/go-test | PASS | passed=585, failed=0, skipped=0, discovered=585 |
| fast | server.loadtest/go-build | PASS | exit 0 |
| fast | server.loadtest/loadtest-shell-syntax | PASS | exit 0 |
| fast | server.loadtest/encoding-report-smoke | PASS | exit 0 |
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged |

`run-checks.py --repo server --paths <backend/docs + subplan>`: only runner/canonical-checkout-guard declared, PASS.
Extra (subplan check): `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/...` exit 0; `go test ./load/ -race -run 'Lifecycle|Session|Scrape|Bucket' -count=1` ok (6.1 s).
CI on the PR: pending - verified in the integrator step 4 (`gh pr checks --watch`), not part of this local verdict.

## Regressions
- Whole `backend/loadtest` module ran (585 tests, 0 failed). No other module's code changed (diff vs origin/develop: loadtest, backend/docs, loadtest/results, docs/plans only).

Failing at base: none
Fixed: none

## Edge and failure cases
- Leakage of addresses/secrets in committed results - grep for IPv4 over the results directory and the record: only `127.0.0.1` (14 hits, loopback in masked commands); no private-key block, `.pem`, `amazonaws.com` host or price pattern - clean.
- Failure-phase counting, rejoin vs initial separation, bucket-delta quantile math - covered by `load/lifecycle_test.go` (in the 585 passing tests).
- Limiter deviation - limiter control `g6-lim-p25-r1-20261215T213323Z` (10 admitted, 15 refused) and `gateway_rate_limited_total` +0 in every limiter-off run; restore evidenced.

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - PR not opened yet at QA time (integrator step 4).

## Findings
- backend/loadtest/load/player.go (sealSession comment) nit: comment still says the harness "mints its own tokens" though `-sealed` needs `JOIN_TOKEN_SECRET` in gateway mode too; already recorded as follow-up 1 in the record section 9. Not blocking.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s4-d-g6-gateway-leg.plan.json`   Result: READY (`Gate: READY_FOR_PR  (deliver: pr)`, exit 0)
- Blockers: none (note: `g6-gateway-leg: subtask g6-runs SAME_MODEL (single verify)`)
- Commands the gate printed: `git push -u origin test/measure/g6-gateway-leg`; `gh pr create --base origin/develop --head test/measure/g6-gateway-leg --title '...' --body-file '<final report.md>'` (run with base `develop`); `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: rpg-mmo-server: G6 session-lifecycle loadtest leg through the gateway, with docker stats on every container (Sprint 6 R2)
- Base: develop   Head: test/measure/g6-gateway-leg

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | - | - |

Final state: pending

## Cost
- Sessions: task lead and workers for `g6-gateway-leg` (harness, VM runs, readiness docs), 1 integrator (this session)
- Models: claude-opus-5-5 for the integrator; codex for `login-latency-harness`; task sessions per their `*.model.json` records
- Tokens: not recorded

VERDICT: PASS
