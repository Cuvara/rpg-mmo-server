PASS: PR pending, CI pending

# Run report - s4-b-l12b-hub / server (integration)

Candidate SHA: 09e41761c5cc038c00fcc899ed9a56e30ca70a9a   (`git rev-parse HEAD` in the QA tree: 09e41761c5cc038c00fcc899ed9a56e30ca70a9a - equal)
QA agent: claude (claude-opus-5-5, integrator session)   Implementers: l12b: claude claude-sonnet-5-5 (plan, closeout), codex gpt-6.1-sol (probe), claude claude-opus-5-5 (VM run), claude (two verify reviews)
Tree: C:/Workspaces/UnityIndie/int-l12b (branch docs/drill/sgl-e2e-l12b, base origin/develop 15fb2e1d = merge base)

Scope of the change (`git diff --stat origin/develop...HEAD`): 20 files, +2321/-2, docs and drill
artifacts only: `backend/deploy/docs/drills/2026-12-17-sgl-e2e-l12b.md` and
`backend/deploy/docs/drills/2026-12-17-sgl-e2e-l12b/` (probe `l12bprobe.go.txt`, `deploy.sh`,
`probe.sh`, `results/00..10`), `backend/docs/READINESS-REVIEW.md`, `backend/CHANGELOG.md`,
`docs/plans/l12b/subplan.json`. No product code changed.

Run lead scope decision (orchestration message `msg_bd30cc5f65fe`): the Hub leg of L12b is
accepted as BLOCKED and moved to ClickUp L13 (86ez0g3dt). The Hub-leg acceptance item is graded
DEFERRED (L13), not PASS.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| l12b | rule change built, released and rolled back through the Hub path with per-sub-phase timestamps and run ids | DEFERRED (L13, run lead `msg_bd30cc5f65fe`) | Not run through the Hub: record section 9.2 rows `build`, `release`, `rollback` BLOCKED / NOT_RUN. The operator fallback ran instead with per-sub-phase timestamps and run ids: `results/04-f-deploy-r1.txt:45` `DEPLOY l12b-20261217-f-deploy-r1 end 2026-12-17T00:23:28.623Z rc=0 duration_ms=7113`; `results/07-f-rollback-r1.txt:45` `... f-rollback-r1 ... rc=0 duration_ms=7633`; sub-phase table in record section 9.3 |
| l12b | probe attributes damage by a stable entity id; new and old rule observed | PASS (source side); target side open on killing blows (finding 1, disclosed) | `results/03-control-r1.txt`: `L12B_DAMAGE_DEALT [8 8 8 8]`, `L12B_UNRESOLVED_SOURCE 0`; `results/05-probe-new-r1.txt`: `[16 16 16 16]`, unresolved 0, self handle rebound 7 -> 13 at tick 897 without mis-attribution; `results/08-probe-base-r1.txt`: `[8 8 8 8]`, unresolved 0, rebound 9 -> 16 at tick 505. Old SGL refused on new server (`results/06`: `ok=false error="sgl_version_mismatch"`) and customer SGL refused on base (`results/09`). Every number in the record 9.2 table matches the raw lines |
| l12b | or BLOCKED with the exact missing piece of the Hub path | PASS | Record section 9.1: hosting-platform `7dfd9ea` `server/src/http/index.ts:460` routes `createBuild`, `createRelease`, `rollbackRelease` to `notImplemented` (501); `server/src/runner/tenant/executor.ts:157` fails kinds `build`, `release`, `rollback` with `unsupported-operation`; P2 Hub integration StudioHub#15 (variables not re-read on the VM, disclosed NOT_RUN). Tracking hosting-platform#6 |
| l12b | test tenant purged; hold cleared; temporary SSH rules revoked | PASS | `results/10-cleanup.txt:7,15,71` stop rc=0, deprovision rc=0 (tenant ports 20000/tcp, 20002/udp, 20008/tcp revoked), purge attempt 2 rc=0 with `"state": "purged"` and volumes `absent` (attempt 1 rc=1 disclosed); `:247-248` both hold paths absent. No temporary SSH rule was added by this drill (operator /32 already covered by the run lead's rule `temp-run-lead-2026-12-15`, which the plan says to reuse and not revoke), so nothing to revoke; port-22 rules identical before and after |

## Checks
`run-checks.py --repo server --repo-path . --paths <20 changed files> --tier fast` (evidence
`C:\Users\duycu\.local\state\rpg-factory\evidence\ee8bb0b032b6\runs\server-20261217T074312-16584-86008570.json`):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner/canonical-checkout-guard | PASS | canonical checkout C:\Workspaces\UnityIndie\rpg-mmo-server unchanged |

Summary: PASS 1. The registry routes no build or test check to these docs-only paths.

Plan checks:
| Check | State | Evidence |
|---|---|---|
| drill plan committed before the run | PASS | Plan commit `6753c84f` at 2026-12-17T00:03:13Z; first VM action (hold attempt) 00:11:31Z (record 9.2b). `git diff 6753c84f HEAD` on the record has one hunk starting at line 272 (section 9 only); sections 1 to 8 unchanged |
| CI green on the PR | NOT_RUN at QA time (PR opened after the gate) | Graded in the integrator report after `gh pr checks --watch` |

## Regressions
- none run - docs-only change, no code, build or test inputs changed; no suite is routed to these paths.

Failing at base: none
Fixed: none

## Edge and failure cases
- Plan immutability after the run - `git diff 6753c84f HEAD` hunk headers - only section 9 changed.
- Raw-to-record consistency - grepped `L12B_*`, `error=`, `DEPLOY ... rc= duration_ms=` lines in `results/03..09` and compared with record 9.2/9.3 - all values match (damage arrays, unresolved 0, rebind ticks, target counts 2/4, 4/4, 2/4 at handle 0, both `sgl_version_mismatch`, 7113 ms, 7633 ms).
- Secret and operator-address leak - grep of all added lines for IPv4 literals: only 127.0.0.1, 0.0.0.0, 0.0.0.0/0; the `16-178-84-194.sslip.io` VM hostname already appears in develop records; no key/token values (only variable names, `<random>` placeholders and a redaction loop in `probe.sh`).
- Relative links in the record and both READMEs - all targets exist.
- Failure path recorded honestly - purge attempt 1 rc=1 and the hold refusal at 00:11:31Z are in the record and the raw output.

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - PR not yet opened at QA time.
- SSH timeout check after the drill - recorded NOT_RUN by the drill itself (no rule added).
- Hub leg (build, release, rollback through the Hub) - deferred to L13 by the run lead.

## Findings
- `backend/gameserver-dotnet/GameServer/Snapshot/SnapshotDeltaState.cs:1042`, `:1069` info: killing-blow damage events carry `target=0` on interned connections (record finding 1); owner of the server to decide defect vs intended; not in this PR's scope.
- record 9.2 finding 3 info: stale port-22 rules `sgr-028d17415c169a76d` (run lead's, kept by instruction) and undescribed `sgr-07950d58ac2b509ce` on the VM security group; owner review.
- record 9.4 info: two build-cache records (76.3 MB, 181.3 MB) left on the VM; disk 93% at the end.

QA verdict recorded: `factory-pipeline.py verdict ... --task integration:server --phase qa --sha 09e41761c5 --state PASS`
(`integration_server__qa.json`).

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s4-b-l12b-hub.plan.json`   Result: READY (`Gate: READY_FOR_PR`, exit 0)
- Blockers: none
- Notes: `l12b: subtask run SAME_MODEL (single verify)`
- Commands the gate printed: `git -C <canonical checkout> push -u origin docs/drill/sgl-e2e-l12b`; `gh pr create --base origin/develop --head docs/drill/sgl-e2e-l12b --title 'rpg-mmo-server: L12b - customer game-logic rule change shipped end to end through the Hub (closes Track L)' --body-file <report>`; `gh pr checks <pr> --watch`.
- Deviations from the printed commands: push and `gh pr create` ran in the integration checkout `C:/Workspaces/UnityIndie/int-l12b` (per the integrator spec), with `--base develop` (`origin/develop` is a remote-tracking ref, not a GitHub branch name), and with a title that does not claim "closes Track L": the Hub leg is BLOCKED and deferred to L13 by the run lead (`msg_bd30cc5f65fe`), so Track L does not close in this PR.

## PR
- URL: pending
- Title: docs(drills): L12b SGL drill - Hub leg BLOCKED (deferred to L13), operator-path recapture with fixed probe
- Base: develop   Head: docs/drill/sgl-e2e-l12b

## CI
Command: `gh pr checks <pr> --watch`
Final state: pending (filled in the first line of this report when CI settles)

## Cost
- Sessions: task lead l12b (plan, probe, run, closeout sub-sessions), two verify sessions (`d9682ec6`, `95a051b9`), this integrator session
- Models: plan and closeout claude-sonnet-5-5; probe codex gpt-6.1-sol; VM run claude-opus-5-5; verify reviews claude; integrator claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
