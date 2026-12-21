PASS: https://github.com/Cuvara/rpg-mmo-server/pull/639, CI not run (gh pr checks reported no checks on the branch).

# Run report - s6-h4-g3-owner-ws-soak / server (integration)

Candidate SHA: 97e5cd600c5f31f561f6aea98182739e2ea7aa9a   (`git rev-parse HEAD` in the QA tree: 97e5cd600c5f31f561f6aea98182739e2ea7aa9a - equal)
QA agent: codex   Implementers: g3-ws-soak: codex/claude
Tree: ${RPG_FACTORY_WORKSPACE}/int-g3-owner-ws-soak

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| g3-ws-soak | preflight P1-P7 PASS (P3 measured) and S01/S04 PASS with run ids, or BLOCKED with the failing guard | PASS | Preflight P1-P7 PASS (P3 measured) in `backend/loadtest/results/2026-12-21-g3-owc3-89d83ad/preflight/preflight.json`; S01 `20261221T081852Z-S01-kmom` PASS; S04 `20261221T082457Z-S04-agxo` PASS and the two `combat` FAILs are recorded with the stop rule (`backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md:282-294`) |
| g3-ws-soak | one-hour rendered-client S09 soak with run id judged against the pre-registered values, or BLOCKED | PASS | S09 is validly BLOCKED by the registered S04 stop rule; no S09 run id is claimed (`backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md:412-430`) |
| g3-ws-soak | #473 closed with evidence or its cause filed | PASS | #473 remains open as the measurement outcome; the S04 sampling cause is filed as rpg-factory #177 and no unsupported closure is claimed (`backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md:432-469`) |
| g3-ws-soak | G3 status updated with evidence; deploy hold released, UDP 9300 rule revoked, scratch stack torn down | PASS | G3/readiness status records attempt 3 and evidence; teardown records hold clear, UDP rule revoke, stack down, and zero `rpgs-*` containers (`backend/docs/READINESS-GATES.md:73-74`; `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md:497-501`) |

## Checks
Command: `run-checks.py --repo server --repo-path ${RPG_FACTORY_WORKSPACE}/int-g3-owner-ws-soak --paths backend/docs/measurements backend/docs/READINESS-REVIEW.md backend/docs/READINESS-GATES.md backend/CHANGELOG.md backend/loadtest docs/plans/g3-ws-soak --tier fast --json`

| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | go-vet | PASS | `go vet ./...`, exit 0 |
| fast | go-test | PASS | `go test ./... -v -race -timeout 60s`, 615 passed, 0 failed, 0 skipped, 5 packages OK, 615 discovered |
| fast | go-build | PASS | `go build -o /dev/null ./cmd/loadtest/`, exit 0 |
| fast | loadtest-shell-syntax | PASS | `bash -n` over all `scripts/*.sh`, exit 0 |
| fast | encoding-report-smoke | PASS | `python3 -B scripts/encoding-report.py results/encoding`, exit 0 |
| fast | canonical-checkout-guard | PASS | canonical checkout unchanged |

## Regressions
- Suites outside the owned paths that ran, with counts: none run - integration scope is server loadtest and its owned documentation.

Failing at base: none
Fixed: none

## Edge and failure cases
- S04 combat threshold - three registered runs, 143 casts each; `enemies_damaged` values 3, 1 and 2 against `min_damaged=3` - first PASS, latter two FAIL; stop rule prevented S09.
- Traced S01 provenance - `20261221T082108Z-S01-b98m` - INCONCLUSIVE because `docker cp` could not copy the game server tmpfs trace (rpg-factory #178).
- Cleanup evidence - hold clear, UDP 9300 revoke, scratch stack down, and zero remaining `rpgs-*` containers are recorded; no run-all slot names this checkout.

## NOT_RUN
- S09 one-hour soak and delivery analysis - `<registered S09 command>` - validly blocked by the S04 stop rule.
- CI checks - `gh pr checks 639 --watch` - GitHub returned `no checks reported on the 'test/measure/g3-owner-ws-soak' branch`.

## Findings
- `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md:381-410` High: two S04 `combat` checks fail; the possible 5 Hz `/debug/entities` sampling under-count is unproven and tracked by rpg-factory #177.
- `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md:405-410` Medium: traced S01 is INCONCLUSIVE because the harness cannot fetch the game server tmpfs trace; tracked by rpg-factory #178.
- `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md:468-469` Medium: no one-hour S09 exists, so #473 and G3 remain open.

## Gate
Command: `factory-pipeline.py gate <plan>`   Result: READY_FOR_PR
- Blockers: none.
- Commands the gate printed: push topic branch; create PR; run `gh pr checks <pr> --watch`.

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/639
- Title: G3 R1: rendered-client S09 soak on the owner workstation (option C), attempt 3
- Base: develop   Head: test/measure/g3-owner-ws-soak

## CI
Command: `gh pr checks 639 --watch`
| Check | State | Link |
|---|---|---|
| none reported | not run | n/a |

Final state: not run - GitHub reported no checks on the branch.

## Cost
- Sessions: 1 integration QA session.
- Models: codex gpt-6.1-sol high.
- Tokens: not recorded.

VERDICT: PASS
