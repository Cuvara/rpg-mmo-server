PASS: PR pending, CI pending (server leg only; QA PASS at 90c079f8)

# Run report - s4-a-tenant-logs / server (integration)

Candidate SHA: 90c079f8be1f2f7b05b5f14b40d4ad56bfd3d904   (`git rev-parse HEAD` in the QA tree: 90c079f8be1f2f7b05b5f14b40d4ad56bfd3d904 - equal)
QA agent: claude   Implementers: logs-host (fetch, labels, docs, merge-develop): claude
Tree: C:/Workspaces/UnityIndie/int-tenant-logs-v0 (integration checkout); suites run on a `git archive` copy of 90c079f8 (and of base a183ad54) in WSL Ubuntu 24.04, native ext4 /tmp

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| logs-host | every tenant container carries the tenant label (test) | PASS | `labels_test.sh` RESULT=PASS (6 cases, 0 failures): `ok 1 - all default/realtime services have tenant labels and documented rotation caps` (gameserver-dotnet, gateway, nakama, postgres, postgres-game, postgres-game-roles, redis: "labels and rotation OK"), `ok 2..5 - compose global overlay and exported identity: tls=0/1 persisted=0/1`, `ok 6 - provision persists TENANT_ID exactly once`. Overlay `backend/deploy/tenant/compose.logs.yml` sets `cuvara.tenant.id/stack/service` on all 7 services; `tenant_compose_args` adds it (`backend/deploy/tenant/lib.sh:467`) |
| logs-host | log fetch helper caps lines/bytes and redacts secret-looking values (test) | PASS | `logs_test.sh` RESULT=PASS cases=22: `line_cap`, `record_cap`, `byte_cap`, `tiny_cap`, `unicode_cap`, `redaction`, `secret_store_none/applied/unavailable/wrong_key`, `foreign_tenant`, `foreign_project`, `no_docker_tail`, `past_window`, `timestamp_parser`, `read_failure`, `unix_window`, `arguments`, `unknown_tenant`, `merged`, `service_filter`, `text_mode` all `ok` |
| logs-host | rotation sized for 24 h documented | PASS | `backend/deploy/docs/TENANTS.md:878` "Sizing for 24 hours" plus `docs/plans/logs-host/rotation-math.md`. Arithmetic re-checked: Nakama 20*512*86400 B = 843.75 MiB, retained 11*128 = 1408 MiB > 1.5x; per-tenant cap 512+512+1536+128+128+64+8 = 2888 MiB matches the overlay's max-size*max-file values; `labels_test.sh` case 1 asserts the 24 h inequality and the 2888 MiB total |

## Checks
`run-checks.py --repo server --paths <14 changed backend/deploy paths> --tier fast` (evidence run `server-20261220T205740-35708-9fbb0a7c`): no registry check routes to these paths.
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner/canonical-checkout-guard | PASS | canonical checkout C:\Workspaces\UnityIndie\rpg-mmo-server unchanged |
| plan | tenant deploy script tests green (tests/tenant) | PASS | WSL Linux, `bash backend/deploy/tests/tenant/tenant_test.sh` at 90c079f8: `RESULT=PASS (182 cases, 0 failures)`, exit=0 (same command as CI job "Test deploy shell scripts offline", `.github/workflows/ci.yml:64`) |
| plan | shellcheck clean on changed scripts | PASS | ShellCheck 0.9.0 (WSL), `shellcheck -x -S warning`: new scripts `tenant/logs-tenant.sh`, `tests/tenant/labels_test.sh`, `tests/tenant/logs_test.sh` rc=0, 0 findings. Modified pre-existing scripts carry pre-existing findings only; all-severity finding counts head vs base are identical (lib.sh 18/18, tenant.sh 5/5, provision-tenant.sh 11/11, tenant_test.sh 6/6, deploy_test.sh 9/9, rotate_test.sh 63/63, secrets_test.sh 96/96): the change adds 0 findings. Remaining info-level findings in new files: logs-tenant.sh 2x SC2119, labels_test.sh SC2030/SC2031, logs_test.sh 167x SC2317 (indirectly invoked test functions) |
| plan | CI green on the PR | NOT_RUN at QA | runs after push in step 4; recorded in the run report |
| - | `python3 -m py_compile backend/deploy/tenant/logs-redact.py` | PASS | "py_compile logs-redact.py ok" (Python 3.12.3) |

## Regressions
- Full `tests/tenant/tenant_test.sh` at 90c079f8: 182 cases, 0 failures, including every pre-existing sub-suite (deploy, endpoint, secrets, rotate, backup, offsite, prune-retired, restore, export, purge, anonymous volumes).
- Same suite at base a183ad54 in the same WSL environment: `RESULT=PASS (180 cases, 0 failures)`. Head adds the 2 new cases (181 labels, 182 logs fetch); no case was removed or regressed.
- Base a183ad54 CI on develop: "CI — Backend" success.

Failing at base: none
Fixed: none

## Edge and failure cases
- Foreign tenant / foreign compose project containers - `logs_test.sh` `foreign_tenant`, `foreign_project` - refused, ok.
- Docker `--tail` before `--since` loses past windows - `no_docker_tail`, `past_window` - ok.
- RFC3339Nano and unix stamps - `timestamp_parser`, `unix_window` - ok.
- Caps smaller than one record, multibyte payloads - `tiny_cap`, `unicode_cap` - ok.
- Secret store missing, unreadable, wrong key - `secret_store_none/unavailable/wrong_key` - pattern and env redaction still apply, ok.
- docker logs failure - `read_failure` - ok.
- Legacy env file without TENANT_ID - `labels_test.sh` `persisted=0` cases - compose still receives the identity, ok.
- Windows Git Bash run of the same suite: 107 of 182 cases fail, including untouched pre-existing suites (rotate 28/28, backup, secrets, provision). Cause is the host (no GNU `stat -c`/`flock`/`/dev/shm`, NTFS modes), not the change; the suite targets Linux (CI ubuntu-latest) and passes there in WSL at head and base.

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - runs after push (step 4).
- Live host check of `docker logs` with the `local` driver - external, needs a tenant host; not in the plan's checks.

## Findings
- none

## Gate
Command: `python3 -B 'C:\Workspaces\UnityIndie\rpg-factory\scripts\factory-pipeline.py' gate 'C:\Users\duycu\.claude\plans\s4-a-tenant-logs.plan.json'`   Result: NOT READY (exit 1)
- Blockers (first run, without `--allow-same-model`):
  - `BLOCKER hub: integration branch feat/logs/tenant-logs-v0 does not exist`
  - `BLOCKER platform: integration branch feat/logs/tenant-logs-v0 does not exist`
  - `BLOCKER logs-host: reviewed by claude, cross-model review needs codex (or --allow-same-model when it is unavailable)`
- Run lead decision: gate NOT_READY only for the unstarted hub/platform waves; run lead scoped the PR to the server leg 2026-12-20. logs-api (hub) and logs-portal (platform) are later waves in their own repos and have not started.
- Same-model review: the logs-host review and QA ran while Codex was marked down for this plan (`agents.json`: owner 2026-12-20, Codex out of tokens, 401 token_revoked; owner-approved Claude fallback). The gate was re-run with `--allow-same-model` for that reason:
  - `NOTE    logs-host: review SAME_MODEL (claude) accepted by --allow-same-model`
  - `NOTE    logs-host: subtask fetch SAME_MODEL (single verify)`
  - `NOTE    logs-host: subtask merge-develop SAME_MODEL (single verify)`
  - The only server-repo blocker on that run was this report being uncommitted; it is cleared by the report commit. No other server-repo blocker remains; the hub and platform missing-branch lines are the only blockers left.
- Commands the gate printed: not printed (gate NOT_READY because of the hub/platform lines); push and PR commands follow the spec's deliver: pr step.

## PR
- URL: see the PR this report is the body of
- Title: feat(deploy): per-tenant logs v0 host leg (labels, rotation, read-only fetch)
- Base: develop   Head: feat/logs/tenant-logs-v0

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| - | pending | - |

Final state: pending at report commit; final result in the lead report sent after `gh pr checks --watch`

## Cost
- Sessions: 1 (integrator)
- Models: integrator claude-opus-5-5 (medium); implementers claude-sonnet-5-5 per logs-host model records
- Tokens: not recorded

VERDICT: PASS
