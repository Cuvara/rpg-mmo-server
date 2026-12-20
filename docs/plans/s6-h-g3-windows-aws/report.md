PENDING: PR not yet opened; CI not yet run.

# Run report - s6-h-g3-windows-aws / server (integration)

G3 R1 delivered as a BLOCKED measurement record. Option A (one temporary GPU-less Windows AWS
instance) was client-host-bound under WARP and host guard G5 invalidated every S01 on a host
without AnyDesk. Option C (owner workstation, stack on the cloud test VM) was blocked twice at
preflight P3 by the testlab's Orca worker inventory. No S09 ran, #473 is neither closed nor
reproduced, and G3 stays open. All cloud resources are gone; total spend about 0.17 USD.

Candidate SHA: 97bf158a48b0f2c1921e1a2348e826a72d8d9781   (`git rev-parse HEAD` in the QA tree: 97bf158a48b0f2c1921e1a2348e826a72d8d9781 - equal)
QA agent: claude (claude-opus-5-5, integrator session)   Implementers: g3-win-soak: codex gpt-6.1-sol (instance script, fix-1), claude claude-opus-5-5 (task leads, records)
Tree: integration checkout `int-g3-windows-aws`, branch test/measure/g3-windows-aws

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| g3-win-soak | preflight P1-P7 and S01/S04 PASS on a clean host with run ids | NOT_MET (BLOCKED, recorded) | Option A: preflight 2 OK, S01 `20261220T113919Z-S01-5mwi`, `20261220T114322Z-S01-8fgj`, `20261220T114647Z-S01-4fos` all INVALID (client-host-bound, G5), `backend/docs/measurements/2026-12-20-g3-win-soak.md` §9.1-9.3. Option C: P1, P2, P4-P7 PASS and P3 FAIL in both attempts (18:30Z, 18:50Z, 18:55Z), no S01/S04, `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md` §9.1, §9.6 |
| g3-win-soak | one-hour rendered-client S09 soak with run id, or BLOCKED with costed options | PASS (BLOCKED branch) | No S09. Budget and costs: win-soak §8 (0.2071 USD/h, 12 h cap) and §9.6 (0.812 instance-hours, about 0.17 USD); owner-ws §9.5 (0 USD). Next-host options and blockers: win-soak §9.5, owner-ws §9.4 items 1-5, `READINESS-GATES.md` G3 Status row |
| g3-win-soak | #473 closed with evidence or its cause filed | NOT_MET | win-soak:431 and owner-ws:184: "#473 is neither closed nor reproduced". The causes of the blocks are written as rpg-factory follow-ups (PR #175 P3 fix, retained abandoned dispatches, G5 attested no-AnyDesk mode) but are not filed as issues, and no comment was posted on #473/#506/#507 (outward-facing; left to the run lead) |
| g3-win-soak | G3 status updated with evidence; dedicated instance stopped afterwards | PASS | `READINESS-GATES.md` G3 Status row and `READINESS-REVIEW.md` G3 row cite both attempts and run ids. Re-checked during QA: `g3-win-instance.sh verify-down` RESULT: PASS (no instance, security group, key pair, volume, Elastic IP or private key left); `aws ec2 describe-security-group-rules` in ap-southeast-2: 0 of 14 rules carry a `temp-g3` description |

## Checks
`run-checks.py --repo server --repo-path . --tier fast --paths <branch diff minus results/>` at 97bf158a:
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.loadtest go-vet | PASS | exit 0 |
| fast | server.loadtest go-test | PASS | passed=585, failed=0, skipped=0, discovered=585 |
| fast | server.loadtest go-build | PASS | exit 0 |
| fast | server.loadtest loadtest-shell-syntax | PASS | exit 0 |
| fast | server.loadtest encoding-report-smoke | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |

Plan checks:
| Check | State | Evidence |
|---|---|---|
| measurement plan committed before the soak | PASS | pre-registrations 9a628c70, 8efce489 (option A) and 5d84737c (option C) precede the results commits 3b38375a, 8631b277, 7e7dbd65 |
| loadtest/testlab unit tests green if code changed | PASS | go-test 585/585; `bash -n g3-win-instance.sh` OK |
| CI green on the PR | see CI below | |

No Unity test run; the `unity-test` resource was not needed.

## Regressions
- Suites outside the owned paths: none run - the change touches only `backend/loadtest/`, `backend/docs/` and `backend/CHANGELOG.md`; no game server, gateway or shared code changed.

Failing at base: none
Fixed: none

## Edge and failure cases
- Secrets in committed evidence - grep of the branch diff and the three results directories for AWS keys, private keys and `JWT_SECRET=`/`TRANSPORT_KEY=` values - only redacted `<lab secret>` placeholders.
- Leftover cloud resources - `verify-down` and a read of the VM security-group rules - nothing left.
- Partial UDP-rule revoke (fix f7af36ca) - covered by the task QA at f7af36ca (offline fake-aws test with a control arm on 7e7dbd65); not repeated.
- Whitespace - `git diff --check` over the non-results diff - clean.
- Merge with current develop - `git merge-tree --write-tree HEAD origin/develop` (develop at 4cddd50b) - clean, no conflicts.

## NOT_RUN
- VM deploy-hold file absent and VM clone removed - ssh to the test VM - not re-checked by the integrator; the records state both cleared at 18:33Z and 18:59Z.

## Findings
- `backend/CHANGELOG.md` (Changed) nit: the `g3-win-instance.sh` revoke fix sits under Changed rather than a Fixed entry (raised in the task verify; not blocking).
- Acceptance criteria 1 and 3 are not met. The records say so plainly; this delivery is a BLOCKED measurement record and does not claim G3 or #473 progress.

Follow-ups for the run lead (not filed by this session): merge rpg-factory PR #175; an rpg-factory or
Orca fix for retained abandoned dispatches under P3; a G5 attested no-AnyDesk mode; optional
comments on #473/#506/#507. Local leftovers outside the repo named in the task lead report
(`.g3c`, `.testlab-runs-g3win`, `.wt-client-g3win` under the workspace root) are still to delete.

## Gate
Command: `factory-pipeline.py gate s6-h-g3-windows-aws.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr)
- Blockers: none. Note: "g3-win-soak: subtask instance-script SAME_MODEL (single verify)".
- Commands the gate printed: `git push -u origin test/measure/g3-windows-aws`; `gh pr create --base develop --head test/measure/g3-windows-aws --title 'G3 R1: ...' --body-file <report.md>`; `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: G3 R1: one-hour rendered-client S09 soak on a temporary Windows AWS instance (owner option A)
- Base: develop   Head: test/measure/g3-windows-aws

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | | |

Final state: pending

## Cost
- Sessions: task leads 3, implementer sessions (prereg, instance-script, fix-1), verify sessions 4 (reviews at cf900b5b, 7e7dbd65, f7af36ca; QA at f7af36ca), integrator 1
- Models: implement codex gpt-6.1-sol; lead claude-opus-5-5 medium; review claude-opus-5-5 high and codex gpt-6.1-sol xhigh (7e7dbd65); QA claude-opus-5-5 high; integrator claude-opus-5-5 medium
- Cloud: 0.812 instance-hours, about 0.17 USD (option A); 0 USD (option C)
- Tokens: not recorded

VERDICT: PASS
