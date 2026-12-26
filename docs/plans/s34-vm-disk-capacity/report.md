PENDING: integration QA PASS and gate READY_FOR_PR; PR and CI pending. The 10 GB target is NOT MET and remains deferred to the post-merge install window.

# Run report - s34-vm-disk-capacity / server (integration)

The rootless runner cleanup now prunes unused anonymous volumes, with Docker API 1.42 pinned for that request and a Docker 23+ server guard. It never sends a volume command to the system daemon. The low-disk fence-and-prune rule was dropped under option B (2026-12-26): a runner cannot refuse jobs locally, so stopping its listener can cancel a newly accepted job. A separate GitHub API acceptance-control follow-up is recorded.

**At least 10 GB free is not met.** The authorized VM window increased free space from 2.48 GiB to 4.12 GiB (92% used). Installation of this change and a drained-CI cleanup window are deferred until after merge, under parent decision b, 2026-12-26. This PR does not claim the disk-space target is achieved. No paid resources were added.

Candidate SHA: b8728329ffa272b11cce8220e2ca6751e827afe0 (`git rev-parse HEAD` in the QA tree: equal).
QA agent: codex. Implementer: vm-disk-capacity: claude.
Tree: C:/Workspaces/UnityIndie/fix-deploy-s34-vm-disk-capacity

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| vm-disk-capacity | Rootless anonymous volume prune; API 1.42 pin, Docker >=23 guard, rootless only; fence dropped and follow-up recorded | PASS | backend/deploy/host/disk-hygiene.sh:1319-1406; tests in test_disk_hygiene.py; drill Follow-ups records API-based job-acceptance control as separate work. |
| vm-disk-capacity | Runners resumed | PASS | backend/deploy/docs/drills/2026-12-26-vm-disk-capacity.md:65 records both units active at 03:45:13Z and no paused marker. |
| vm-disk-capacity | No tenant touched | PASS | Drill Safety statement; scoped rootless volume call, tests assert no system-daemon volume command and preserve image keep rules. |
| vm-disk-capacity | 10 GB deferred, PR states not met | PASS (deferral) | Parent decision b, 2026-12-26; 4.12 GiB recorded in drill Result and prominently disclosed above. Post-merge installation and drained-CI window remain required. |

The VM claims above are reviewed evidence from the checked-in authorized-window drill; integration made no new VM connection.

## Checks
Registry command: `run-checks.py --repo server --repo-path C:/Workspaces/UnityIndie/fix-deploy-s34-vm-disk-capacity --paths backend/deploy/host/disk-hygiene.sh backend/deploy/tests/test_disk_hygiene.py backend/deploy/host/disk-hygiene.env.example backend/deploy/docs/RUNBOOK-CLOUD-VM.md backend/deploy/docs/drills/2026-12-26-vm-disk-capacity.md backend/deploy/CHANGELOG.md --tier fast`.

| Tier | Module | Check | State | Evidence / reason | Time |
|---|---|---|---|---|---|
| fast | runner | canonical-checkout-guard | **PASS** | canonical checkout C:\Workspaces\UnityIndie\rpg-mmo-server unchanged | - |

Summary: PASS 1. The server.deploy registry module declares no fast test suites; the explicit acceptance suite ran separately.

| Tier | Check | State | Evidence |
|---|---|---|---|
| acceptance | WSL Ubuntu Python unittest discovery, test_disk_hygiene*.py | PASS | 253 tests, 0 failures, 0 errors, 0 skips; 21.903 s. |
| regression | Python unittest discovery, test_cd_deploy.py | PASS | 60 tests, 0 failures, 0 errors, 0 skips; 22.672 s. |
| static | Git Bash bash -n backend/deploy/host/disk-hygiene.sh | PASS | Exit 0. |
| static | git diff --check origin/develop...HEAD | PASS | Exit 0. |

Every test run set RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie and disabled Python bytecode writes. Logs and the complete QA report are retained outside the repository under the local pipeline state for this plan. No Unity Editor or tests/run-all.sh run was started; no test slot belongs to this checkout.

## Regressions
- CD deployment safety: 60 tests passed outside the changed paths; covers compose-stack, isolation and workflow contracts.
- Supported-environment total: 313 tests passed, 0 failures, 0 errors, 0 skips.
- Initial Windows/Git Bash disk-hygiene execution ran 253 tests and reported 229 failure events and 4 skips. Drive-letter fixture paths were rejected as non-Linux absolute paths, and installer expectations differed from MSYS path conversion. The complete unchanged suite then passed all 253 tests under WSL Ubuntu, matching the target Linux environment. The initial failure log is retained; it is not counted as a passing execution.

Failing at base: none established; no base checkout tested.
Fixed: none.

## Edge and failure cases
- Inherited Docker API unset, 1.40, 1.41 or 1.50: only volume prune receives API 1.42.
- Docker 23.0.0/27.3.1 permit the request; older, empty, malformed or unreadable versions skip it.
- A rejected volume request records one failed step and exit 3.
- Busy workers, pgrep errors/missing and a worker appearing before the daemon recheck skip cleanup.
- Dry run changes nothing. No all flag is used for volume pruning; no volume call reaches the system daemon.
- Hold handling, tenant current/previous releases, rollback images, installer idempotence and existing configuration preservation are included in the 253-test suite.

## NOT_RUN
- New VM checks: no integration VM window; use checked-in drill evidence.
- Post-merge install and confirmation of at least 10 GB free: deliberately deferred by parent decision b, 2026-12-26.

## Findings
- No candidate code findings. Windows fixture-path incompatibility is documented above; Linux acceptance tests pass.

## Gate
Command: `factory-pipeline.py gate s34-vm-disk-capacity.plan.json`.
Result: READY_FOR_PR, exit 0. Blockers: none.
The gate authorizes pushing fix/deploy/s34-vm-disk-capacity, creating the PR against develop with this report as its body, and watching CI. Its origin/develop tracking ref is expressed as develop for the GitHub API.

## PR
- URL: pending creation.
- Title: fix(deploy): prune rootless anonymous volumes; defer 10 GB target
- Base: develop. Head: fix/deploy/s34-vm-disk-capacity.
- Report-only commit is created under the pipeline integrate lock before pushing.

## CI
Command: `gh pr checks <pr> --watch`.

| Check | State | Link |
|---|---|---|
| PR checks | pending PR creation | pending |

Final state: pending.

## Cost
- Sessions: 1 integration session; complete historical session count not recorded.
- Models: this integrator configured as codex gpt-6.1-sol, high; task implementation and prior reviews are recorded separately in pipeline state.
- Tokens: not recorded.
- Cloud resources: none created or resized; no paid resources requested.

VERDICT: PASS (integration QA; delivery and CI pending)
