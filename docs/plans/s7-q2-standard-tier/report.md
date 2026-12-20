PASS: PR pending, CI pending (QA PASS at fa58e0f1)

# Run report - s7-q2-standard-tier / server (integration)

Candidate SHA: fa58e0f16b44ebed436070dc539290e4190d6944   (`git rev-parse HEAD` in the QA tree: fa58e0f16b44ebed436070dc539290e4190d6944 - equal)
QA agent: claude (integrator, claude-opus-5-5)   Implementers: standard-tier: codex gpt-6.1-sol (implement), claude-opus-5-5 (lead, review), claude-sonnet-5-5 (task QA)
Tree: ${RPG_FACTORY_WORKSPACE}/int-standard-tier (suites run on a `git archive` export of the candidate SHA in WSL Ubuntu, kernel 6.6.87.2, because Git Bash on Windows has no `flock`)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| standard-tier | a Standard tenant provisions with map_01 and map_02 and non-overlapping UDP ports (tests) | PASS | tier_provision_test.sh (19 passed, 0 failed): `standard provisions map_02 with appended UDP and metrics ports` (ports 20100-20119, map_02 UDP 20118), `mixed tiers allocate 56 unique non-overlapping ports`, `standard checks reserved extension ports before selecting a slot`, `real Compose renders map_02 identity, ports and secret wrapper` (GAMESERVER_MAP_ID map_02, GAMESERVER_ID gs-dotnet-map_02, 20118/udp, 20119/tcp on 127.0.0.1), `real Compose with TLS mounts only the public certificate for map_02` |
| standard-tier | starter tenants unchanged (tests) | PASS | `default starter retains 18 original ports, defaults and compose files`, `explicit starter has a byte-identical plan to the default tier`, `legacy env without TENANT_TIER still selects starter compose`; every one of the 182 base tenant_test.sh cases passes at the candidate with the same name (`comm` of the case lists: no case only in base) |
| standard-tier | connection budgets respect the gamestate role limit (#565) | PASS | `backend/deploy/tenant/lib.sh` `TENANT_GAMESTATE_CONNECTION_LIMIT=20` matches `CONNECTION LIMIT` default 20 in `backend/deploy/db/provision-gamestate.sh:41`; check `servers x pool + 4 <= 20` and `concurrency <= pool`; tests `pool 9 refuses standard before any state write`, `pool 0 is refused...`, `save concurrency above pool is refused...`, output `DB connection budget: 2 x 8 + 4 reserved = 20 <= 20 (gamestate role)`; upgrade cases `upgrade refuses a gamestate pool budget of 9`, `upgrade refuses invalid save concurrency` |
| standard-tier | upgrade starter to standard has a dry run (tests) | PASS | tier_upgrade_test.sh (40 passed, 0 failed): `legacy starter upgrade dry run prints row, keys, firewall and map_02 start without writes`, `upgrade apply preserves 18 ports and adds map_02 atomically without Docker mutation`, `second upgrade is idempotent`, collision and guarded-downgrade cases |

## Checks
`run-checks.py --repo server --tier fast` (evidence `~/.local/state\rpg-factory\evidence\ee8bb0b032b6\runs\server-20261220T222622-26636-1338518b.json`):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.deploy-compose shell-syntax | PASS | exit 0 |
| fast | server.deploy-compose compose-config | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |
| extended | server.deploy-compose compose-passthrough-tests | HUMAN_REQUIRED | not approved in this run |
| external | flow-check, publish-images | HUMAN_REQUIRED | external |
| plan | tenant tests `bash backend/deploy/tests/tenant/tenant_test.sh` | PASS | WSL Ubuntu: `RESULT=PASS (184 cases, 0 failures)`, exit 0 |
| plan | `shellcheck -S error` | PASS | ShellCheck 0.12.0 (shellcheck-py in a temp venv): exit 0 on the 13 changed .sh files and on all 33 files in `tenant/` and `tests/tenant/` |
| plan | CI green on the PR | NOT_RUN | PR not yet opened; watched in integrator step 4 |

## Regressions
- Base `5c79951e` (merge-base with origin/develop), same WSL environment: `RESULT=PASS (182 cases, 0 failures)`. Candidate: 184 cases, 0 failures; the two added cases are the tier suites. No base case is missing or failing.
- `backend/deploy/tests/test_tenant_watch_registration.py`: 7 passed (pytest). `backend/deploy/tests/stack_advertise_test.sh` (also in CI job): passed 8, failed 0.
- Nested suites at the candidate: deploy_test.sh 80/0, backup_test.sh 21/0, prune_retired_test.sh 18/0, offsite_backup_test.sh 187/0, restore_test.sh 21/0, export_test.sh 31/0, purge_test.sh 27/0.

Failing at base: none
Fixed: none

## Edge and failure cases
- Unknown tier, repeated or missing `--tier` option - `unknown`, usage cases in tier_upgrade_test.sh - refused, no state written.
- Registry/env tier mismatch - `registry and env tier mismatch is refused` - refused with `Tenant tier mismatch:`.
- Reuse with a different tier - `reuse cannot silently change tier` - refused, env and row byte-identical.
- Port collisions on upgrade (environments.tsv UDP 20018, registry metrics 20019) - refused.
- Downgrade with players online, unreachable or malformed `/status`, player state rows, DB failure, stop/remove failure, publish failure, held lock - all refused or state preserved (tier_upgrade_test.sh).
- Windows Git Bash run of tenant_test.sh: environment-invalid (`flock: command not found`, provisioning apply cases fail); stopped and not graded. CI runs on ubuntu-latest.

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - PR not opened yet (step 4).
- compose-passthrough-tests (extended), flow-check and publish-images (external) - human gates, not in this plan's checks.

## Findings
- none

## Gate
Command: `factory-pipeline.py gate s7-q2-standard-tier.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none
- Notes: server open items reported: compose-passthrough-tests STALE, flow-check HUMAN_REQUIRED, publish-images HUMAN_REQUIRED
- Commands the gate printed: `git push -u origin feat/deploy/standard-tier`, `gh pr create --base develop --head feat/deploy/standard-tier --title 'rpg-mmo-server deploy: Standard tier provisioning with two map servers per tenant stack (Q2, #566)' --body-file <report.md>`, `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: rpg-mmo-server deploy: Standard tier provisioning with two map servers per tenant stack (Q2, #566)
- Base: develop   Head: feat/deploy/standard-tier

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | pending | - |

Final state: pending

## Cost
- Sessions: task lead, implementer, reviewer, task QA, integrator (this session)
- Models: implement codex gpt-6.1-sol (medium); lead claude-opus-5-5 (medium); review claude-opus-5-5 (high); task QA claude-sonnet-5-5 (high); integrator claude-opus-5-5 (medium)
- Tokens: not recorded

VERDICT: PASS
