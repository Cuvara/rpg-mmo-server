PENDING: integration QA PASS and gate READY_FOR_PR; push, PR and CI follow this report commit.

# Run report - s5-b-status-page / server (integration)

Candidate SHA: f6dfb714163b1e4ee7f8e9f8c590676f4b46fa9a   (`git rev-parse HEAD` in the QA tree: f6dfb714163b1e4ee7f8e9f8c590676f4b46fa9a - equal)
QA agent: claude   Implementers: status-page: worker session (status-page-worker)
Tree: C:/Workspaces/UnityIndie/int-status-page (branch feat/deploy/status-page; diff vs origin/develop: 17 files, +1506)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| status-page | status page live on the cloud test VM with control plane, portal and per-host components | PASS | `docs/plans/status-page/evidence.md` second run: public `/api/status-page/rpg-status` at 2026-12-16T23:30:38Z with groups Control plane, Portal, Hosts and the UDP-not-probed note; trusted Let's Encrypt TLS; admin paths `/dashboard`, `/api/setup`, `/socket.io/`, `/metrics` return 404. Recorded evidence (VM not re-probed by QA). |
| status-page | a stopped test host shows as down/degraded (evidence) | PASS | evidence.md heartbeat table: Dedicated stopped gateway and Dedicated stopped Nakama last status 0 (DOWN); 5 running components status 1 (UP); control plane paused (not deployed) and documented. First-run code 2 mislabel corrected in the record. |
| status-page | manual incident banner procedure documented and tried once | PASS | `backend/deploy/docs/STATUS-PAGE.md:138-158` (UI and `--incident-post`/`--incident-clear`), `status/README.md:75-76`; evidence.md: banner posted (`incidentTitle":"Verification banner"`) then cleared (`incidentNull:true`), repeated at 23:32:49Z. |
| status-page | provisioning is a script with dry run and tests; no secrets or operator IPs committed | PASS | `backend/deploy/status/provision.py` (`--dry-run`, `--offline`), `run.sh`; tests below. Diff scan: only RFC 5737 documentation addresses (192.0.2.0, 198.51.100.x, 203.0.113.x) and 127.0.0.1; no sslip.io host with an embedded IP, no EC2 hostnames, no credential literals (password read from env/root-only file). |

## Checks
`run-checks.py --repo server --paths <17 diff paths> --tier fast` (evidence run server-20261217T064139-33716-36fce9b9):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.deploy-compose shell-syntax | PASS | exit 0 |
| fast | server.deploy-compose compose-config | PASS | exit 0 |
| extended | server.deploy-compose compose-passthrough-tests | HUMAN_REQUIRED | trigger is gameserver service env edits; this diff adds only the `status-page` service, gameserver env untouched |
| external | server.deploy-compose flow-check | HUMAN_REQUIRED | local stack human gate |
| external | server.deploy-compose publish-images | HUMAN_REQUIRED | runs on push to develop |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |

Task checks run directly:
| Check | State | Evidence |
|---|---|---|
| shell tests for the provisioning script: `bash backend/deploy/tests/status_provisioner_test.sh` | PASS | exit 0, `PASS: offline plan, invalid inventory exit code, launcher syntax` (11 plan assertions, exit-2 case, `bash -n run.sh`) |
| `python -m unittest discover -s backend/deploy/tests -p test_status_provisioner.py` | PASS | Ran 23 tests, OK |
| compose config validates with the profile: `docker compose --env-file <copy of .env.example> --profile status config status-page` | PASS | rendered; one port `127.0.0.1:3005->3001` (duplicate bind with empty `STATUS_PAGE_PROXY_BIND` is deduplicated by compose) |
| CI green on the PR | NOT_RUN (pending) | checked after push in integrator step 4 |

## Regressions
- `python -m unittest discover -s backend/deploy/tests -p test_service_labels.py`: Ran 8 tests, OK (touched by the diff).
- No Go or .NET code changed; those suites not run.

Failing at base: none
Fixed: none

## Edge and failure cases
- Invalid inventory (port 70000) - shell test - exit 2 as expected.
- Inventory URL carrying a token - unit test fixture `?token=secret` - rejected (in the 23 unit tests).
- Incident operation without title/content and invalid style - unit tests - ValueError.
- Idempotency - evidence.md: second connected dry run reports 8 monitors unchanged, page unchanged.
- Empty `STATUS_PAGE_PROXY_BIND` - compose config - single loopback bind, no wildcard.

## NOT_RUN
- Live VM re-probe - not repeated by QA; VM shared, evidence recorded by the task worker with timestamps.
- CI - pending until the PR is open.

## Findings
- backend/deploy/docs/STATUS-PAGE.md:152 nit: stale sentence "this repository does not wrap them. Use the UI." contradicts line 140 and `status/README.md:75-76`, which document the `--incident-post`/`--incident-clear` wrapper; line 140 also runs into the old UI paragraph. Expected fix: drop lines 152-153 and split line 140 into its own paragraph. Follow-up, not blocking.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s5-b-status-page.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none. Note: `status-page: subtask docs SAME_MODEL (single verify)`.
- Commands the gate printed: `git push -u origin feat/deploy/status-page`; `gh pr create --base develop --head feat/deploy/status-page --title 'rpg-mmo-server: public status page v0 (Sprint 5, 10.2)' --body-file <report.md>`; `gh pr checks <pr> --watch`.

## PR
- URL: opened after this report commit; recorded in the integrator's final report.
- Title: rpg-mmo-server: public status page v0 (Sprint 5, 10.2)
- Base: develop   Head: feat/deploy/status-page

## CI
Command: `gh pr checks <pr> --watch`
Final state: pending at report commit; results recorded in the integrator's final report.

## Cost
- Sessions: task lead and worker sessions for status-page, one verify session, one integrator session (this one, no subagents).
- Models: integrator claude-opus-5-5 (medium effort); other sessions per the plan's dispatch records.
- Tokens: not recorded

VERDICT: PASS
