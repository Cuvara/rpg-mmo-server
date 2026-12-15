PASS: no PR opened, CI not run - deliver is none (gate READY_FOR_PR); push, PR and CI watch skipped by plan

# Run report - s4-a-tenant-purge / server (integration)

Candidate SHA: 22ce034484a12a29708196a77b3d95f89cf1d3f7   (`git rev-parse HEAD` in the QA tree: 22ce034484a12a29708196a77b3d95f89cf1d3f7 - equal)
QA agent: claude   Implementers: tenant-purge: codex
Tree: C:/Workspaces/UnityIndie/int-tenant-purge (branch feat/deploy/tenant-purge)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| tenant-purge | Purged test tenant leaves no volume, no env file, no registry row (live drill record) | PASS | `backend/deploy/docs/drills/2026-12-15-tenant-purge.md` (Status PASS, revision 82352800; `git diff 82352800 HEAD -- backend/deploy/tenant` is empty, so the drill ran the candidate's tenant code). Re-checked evidence: `cmp baseline.volumes purged.volumes` and `cmp baseline.containers final.containers` both exit 0; `purged.volumes` contains 0 `tpurge` names; `purge-record.json` `state: purged`, three named volumes `removed`, retired env and TLS `removed`, registry `absent`, anonymous ledger `absent`, local backup subtree `removed`, history `retained`. No IPs or secrets in the record or `run.log` (grep). |
| tenant-purge | Purge refuses without a verified export of that tenant or a waiver, and refuses a running tenant (tests) | PASS | `tests/tenant/purge_test.sh` cases 01 running, 02 stopped, 03 registered, 04 active-env, 05 missing-proof, 06 both-proofs, 07 bad-waiver, 08 unknown, 09 other-tenant, 10 tampered, 11 missing-file, 12 checksums, 13 manifest-hash (all "refuses with exit 1, no deletion or persistent state changes"); 26/26 PASS on Git Bash and on Linux (python:3.12-slim, real flock) |
| tenant-purge | Deprovision removes only that tenant's anonymous volumes (#594, test) | PASS | `tests/tenant/tenant_test.sh` cases 163-175, e.g. 164 "deprovision removes anonymous volumes using the ledger after containers are gone", 163 "stop removes only project-attributed anonymous volumes, retaining named/other/main volumes", 172 "recorded volume with a new project label remains untouched"; all PASS on Linux |

## Checks
`run-checks.py --repo server --paths <24 branch files> --tier fast --dry-run`: "Checks: none registered for these paths - nothing to verify." The plan's checks were run directly:
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | tenant tests (`bash backend/deploy/tests/tenant/tenant_test.sh`, the CI `test-deploy-scripts` command) | PASS | Linux container (python:3.12-slim, flock present): `RESULT=PASS (175 cases, 0 failures)`, exit 0. Git Bash host: `RESULT=FAIL (175 cases, 1 failures)`, the one failure is the `backup_test.sh` aggregate with `backup_test.sh: line 212: flock: command not found` (host has no flock; file not changed by this branch; environment, not a defect) |
| fast | purge suite (`bash backend/deploy/tests/tenant/purge_test.sh`) | PASS | `RESULT=PASS (26 cases, 0 failures)` on Linux (lock case 23 ran) and Git Bash (case 23 printed `SKIP flock unavailable on this host`) |
| fast | `shellcheck -S error` | PASS | koalaman/shellcheck:stable 0.12.0 over all 17 files `tenant/*.sh tests/tenant/*.sh`: exit 0, no output |
| external | CI green on the PR | NOT_RUN | deliver is not pr: branch not pushed (`git ls-remote origin feat/deploy/tenant-purge` empty), no PR, no CI run |

## Regressions
- Full `tenant_test.sh` covers the other tenant suites (backup, export, restore, deploy, endpoint aggregates): 175/175 PASS on Linux. Branch touches only `backend/deploy` tenant scripts, tests and docs; no Go or C# module changed, so those suites were not run.

Failing at base: none
Fixed: none

## Edge and failure cases
- Running and stopped (containers present) tenant - purge_test 01, 02 - refused, nothing removed.
- Wrong tenant's export, tampered manifest, missing file, bad SHA256SUMS, manifest hash mismatch - purge_test 09-13 - refused.
- Docker ps / volume ls / inspect failures, relabelled anonymous volume, corrupt ledger - purge_test 14-18 - refused, no state change.
- Failed volume deletion then retry - purge_test 22 - incomplete record, retry completes.
- Backup run lock held - purge_test 23 - refused (exercised only on Linux).
- Reprovisioned id - purge_test 25 - prior record archived, second purge works.
- Anonymous volume in use during force deprovision, wrong project label, inspect failure, invalid ledger, absent and mixed ledgers - tenant_test 167-175 - PASS.

## NOT_RUN
- CI on PR - `gh pr checks <pr> --watch` - deliver is not pr; no push or PR in this run.

## Findings
- none (the drill record itself notes a second live customer tenant was not present, and deprovision/purge saw zero anonymous volumes live because stop removed them; both are covered offline)

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s4-a-tenant-purge.plan.json`   Result: READY (`Gate: READY_FOR_PR  (deliver: none)`, exit 0)
- Blockers: none
- Commands the gate printed: not printed - "deliver is not `pr`: stop here and report; push and PR only when the user asks."

## PR
- URL: not opened - deliver is none
- Title: n/a
- Base: develop   Head: feat/deploy/tenant-purge (local only, not pushed)

## CI
Command: `gh pr checks <pr> --watch` - not run
| Check | State | Link |
|---|---|---|
| - | - | - |

Final state: not run - deliver is none, no push or PR

## Cost
- Sessions: tenant-purge task lead, implementer, review and QA sessions, plus this integrator session
- Models: implement codex gpt-6.1-sol medium; lead claude-opus-5-5 medium; review claude-opus-5-5 high; task QA claude-sonnet-5-5 high; integrator claude-opus-5-5
- Tokens: not recorded

VERDICT: PASS
