BLOCKED: integration QA - S04 combat failed in 2 of 3 registered runs; the one-hour S09 was not run.

# Run report - s6-h4-g3-owner-ws-soak / server (integration)

Candidate SHA: 97e5cd600c5f31f561f6aea98182739e2ea7aa9a   (`git rev-parse HEAD` in the QA tree: 97e5cd600c5f31f561f6aea98182739e2ea7aa9a - equal)
QA agent: codex   Implementers: g3-ws-soak: codex/claude
Tree: ${RPG_FACTORY_WORKSPACE}/int-g3-owner-ws-soak

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| g3-ws-soak | preflight P1-P7 PASS (P3 measured) and S01/S04 PASS with run ids, or BLOCKED with the failing guard | BLOCKED | Preflight P1-P7 PASS (P3 measured) in `backend/loadtest/results/2026-12-21-g3-owc3-89d83ad/preflight/preflight.json`; S01 `20261221T081852Z-S01-kmom` PASS; S04 `20261221T082457Z-S04-agxo` PASS but `20261221T082714Z-S04-xivm` and `20261221T082929Z-S04-11st` FAIL on `combat` (`backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md:282-294`) |
| g3-ws-soak | one-hour rendered-client S09 soak with run id judged against the pre-registered values, or BLOCKED | BLOCKED | The registered order stops after the S04 failures; no S09 run id exists (`backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md:412-430`) |
| g3-ws-soak | #473 closed with evidence or its cause filed | BLOCKED | #473 remains open and is neither reproduced nor shown not to reproduce; no delivery trace was collected. S04 sampling concern is filed as rpg-factory #177 (`backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md:432-469`) |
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
- Gate - `factory-pipeline.py gate <plan>` - not run because QA is BLOCKED.
- Push and PR - `git push -u origin test/measure/g3-owner-ws-soak` / `gh pr create ...` - not authorized because QA is BLOCKED.
- CI - `gh pr checks <pr> --watch` - no PR exists because QA is BLOCKED.

## Findings
- `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md:381-410` High: two S04 `combat` checks fail; the possible 5 Hz `/debug/entities` sampling under-count is unproven and tracked by rpg-factory #177.
- `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md:405-410` Medium: traced S01 is INCONCLUSIVE because the harness cannot fetch the game server tmpfs trace; tracked by rpg-factory #178.
- `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md:468-469` Medium: no one-hour S09 exists, so #473 and G3 remain open.

## Gate
Command: not run because QA verdict is BLOCKED.
- Blockers: S04 `combat` failed in two of three runs; S09 was consequently not run.
- Commands the gate printed: not printed.

## PR
- URL: not opened - QA BLOCKED.
- Title: not applicable.
- Base: develop   Head: test/measure/g3-owner-ws-soak

## CI
Command: not run - no PR was opened after the blocked QA verdict.
Final state: not run - QA BLOCKED.

## Cost
- Sessions: 1 integration QA session.
- Models: codex gpt-6.1-sol high.
- Tokens: not recorded.

VERDICT: BLOCKED
