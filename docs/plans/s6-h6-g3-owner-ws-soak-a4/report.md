PENDING: PR URL and CI state will be filled after delivery.

# Run report - s6-h6-g3-owner-ws-soak-a4 / server (integration)

Candidate SHA: 4425d7924429111d26cc33b69cc4c424a6a1b535 (`git rev-parse HEAD`: equal)
QA agent: codex (gpt-6.1-sol high)   Implementers: g3-ws-soak task lead and docs agents
Tree: C:/Workspaces/UnityIndie/int-g3-owner-ws-soak-a4, branch test/measure/g3-owner-ws-soak-a4

## Acceptance criteria

| Task | Criterion | State | Evidence |
|---|---|---|---|
| g3-ws-soak | Preflight P1-P7 PASS (P3 measured) and S01/S04 PASS with run ids, or BLOCKED with the failing guard | PASS (BLOCKED alternative) | Attempt-4 pre-registration commit `89da6442` predates preflight. P1 PASS, P2 PASS, P3 PASS measured, P4 PASS, P5 PASS, P6 FAIL, P7 PASS. P6 is rpg-factory #181 (`stack_uptime` Docker template); the registered stop rule halted before scenarios. Evidence: `backend/loadtest/results/2026-12-21-g3-owc4-5a4eea2/preflight/preflight.json`; measurement record §9.8.1-§9.8.4. |
| g3-ws-soak | One-hour rendered-client S09 soak with run id judged against pre-registered values, or BLOCKED | PASS (BLOCKED alternative) | Attempt 4 was BLOCKED at step 1/P6; S01/S04/S09 and delivery analysis were NOT RUN, with no scenario run id. Evidence: measurement record §9.8.5; `backend/loadtest/results/2026-12-21-g3-owc4-5a4eea2/README.md`; `docs/plans/g3-ws-soak/issue-473-comment.md`. |
| g3-ws-soak | #473 closed with evidence or its cause filed | PASS | #473 remains open; the P6 harness cause is filed as rpg-factory #181 and no unsupported closure is claimed. Evidence: issue comment, measurement record §9.8.10 and `backend/docs/READINESS-GATES.md` G3 status. |
| g3-ws-soak | G3 status updated with evidence; deploy hold released, UDP 9300 rule revoked, scratch stack torn down | PASS | G3 status includes attempt 4 P6 BLOCKED evidence; teardown records hold clear, UDP 9300 revoke with zero rules left, stack down and zero scratch containers. Evidence: `backend/docs/READINESS-GATES.md:73,135`, `backend/docs/READINESS-REVIEW.md:64`, measurement record §9.8.9, `hold/hold-clear.txt`, `hold/udp-rule-revoke.txt`, `logs/stack-down.log`. |

## Checks

Command: `RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie pythoncore-3.14-64/python.exe -B C:/Workspaces/UnityIndie/rpg-factory/scripts/run-checks.py --repo server --repo-path C:/Workspaces/UnityIndie/int-g3-owner-ws-soak-a4 --paths backend/docs/measurements backend/docs/READINESS-REVIEW.md backend/docs/READINESS-GATES.md backend/CHANGELOG.md backend/loadtest docs/plans/g3-ws-soak --tier fast --json`

| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | go-vet | PASS | `go vet ./...`, exit 0 |
| fast | go-test | PASS | `go test ./... -v -race -timeout 60s`: 615 passed, 0 failed, 0 skipped, 5 packages OK, 615 discovered |
| fast | go-build | PASS | `go build -o /dev/null ./cmd/loadtest/`, exit 0 |
| fast | loadtest-shell-syntax | PASS | `bash -n` over all `scripts/*.sh`, exit 0 |
| fast | encoding-report-smoke | PASS | `python3 -B scripts/encoding-report.py results/encoding`, exit 0 |
| fast | canonical-checkout-guard | PASS | canonical checkout unchanged |

The checkout remained clean after QA and `git diff --check` passed. No tests/run-all.sh run was started; no run-all slot names this checkout.

## Regressions

- Suites outside the owned paths that ran, with counts: none; scope is server loadtest and documentation.
- Failing at base: none observed.
- Fixed: none.

## Edge and failure cases

- P3 was measured and PASS, not NOT_APPLICABLE. P6 failed closed on the harness template error; read-only diagnosis confirmed both containers were running and older than 600 s.
- The registered stop rule was honored: zero S01 runs, zero S04 runs, zero S09 runs, zero scenario `results.json` files and no fabricated run id.
- Cleanup evidence covers hold release, UDP 9300 revocation (0 remaining), scratch stack teardown and sampler stop by PID.
- Attempt 5 is a later, separate pre-registration in the tree and is INCONCLUSIVE (14 pass, 0 fail, 1 inconclusive, 2 info); it does not alter the attempt-4 BLOCKED result.

## NOT_RUN

- Attempt-4 S01, traced S01, S04 x3, one-hour S09 and `analyze --delivery`: stopped at the registered P6 failure.
- CI: no PR existed during QA; delivery creates the PR and watches its checks.

## Findings

- rpg-factory #181: `stack_uptime` indexed a missing Docker `State.Health` key, discarded the error and reported running scratch containers as missing. The issue is filed; PR #182 is recorded as the later fix.
- G3 and #473 remain open; no threshold, guard or pass rule is promoted by this report.

## Gate

Command: `factory-pipeline.py gate C:/Users/duycu/.claude/plans/s6-h6-g3-owner-ws-soak-a4.plan.json`  Result: READY_FOR_PR (exit 0)
- Blockers: none.
- Commands printed: push topic branch; create PR with `gh pr create --base origin/develop --head test/measure/g3-owner-ws-soak-a4 --title "G3 R1: rendered-client S09 soak on the owner workstation (option C), attempt 4" --body-file docs/plans/s6-h6-g3-owner-ws-soak-a4/report.md`; run `gh pr checks <pr> --watch`.

## PR

- URL: not opened yet (delivery step)
- Title: G3 R1: rendered-client S09 soak on the owner workstation (option C), attempt 4
- Base: origin/develop   Head: test/measure/g3-owner-ws-soak-a4

## CI

Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending PR creation | not run | n/a |

Final state: pending delivery

## Cost

- Sessions: 1 integration QA/integrator session.
- Models: codex gpt-6.1-sol high.
- Tokens: not recorded.

VERDICT: PASS
