PASS: PR pending, CI pending

# Run report - s4-d-alert-drill-load / server (integration)

Candidate SHA: 46ff0dd86daf7b4ef443a755fa44638967c91683   (`git rev-parse HEAD` in the QA tree: 46ff0dd86daf7b4ef443a755fa44638967c91683 - equal)
QA agent: claude   Implementers: bot-attack: codex, webhook-coverage: claude, load-drill: claude
Tree: C:/Workspaces/UnityIndie/int-alert-drill (branch test/monitoring/alert-drill-load, 4 commits + 1 merge over origin/develop, 48 files)

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| alert-drill-load | The three rules fired (or were fixed and then fired) under load with Discord delivery for the two Discord-routed ones | PASS | `timeline.tsv` (1,040 samples) re-parsed by QA: `NakamaRewardsNotLanding/firing/map_02` first at 15:15:04Z, Discord counter 95->96 at 15:15:34Z; `GameServerTickOverrun/firing/map_01` first at 15:20:24Z, Discord 96->97 at 15:20:54Z; `NakamaRewardPathSilent/firing/map_01` (fixed rule) first at 15:47:19Z, Alertmanager receiver `null`, Discord counter stayed 99 to the last sample. Discord counter 91->99 in 8 steps, each matching the record's attribution table; `discord_failed` > 0 in 0 rows. Display in the Discord channel is an owner check (record 2.6) |
| alert-drill-load | Drill record with run ids and restored VM state | PASS | `backend/deploy/docs/drills/2026-12-15-alert-drill-load.md`: plan section 1 (written before the drill), run ids `adl1215-smoke`, `adl1215-smoke-nk`, `adl1215-d1`, `adl1215-d2`, `adl1215-d3` (each with `cmd.txt`, `start.txt`, `out.log` in the evidence folder), restore table 2.5 (env hashes, image, NanoCpus, alerts.yaml hash = HEAD, stack health, targets, hold cleared 15:49:16Z) |
| alert-drill-load | Webhook coverage per environment recorded | PASS | `backend/deploy/docs/drills/2026-12-15-alert-webhook-coverage.md`: 5 environment rows (manual stack configured, CD stack n/a, tenant stacks n/a with path not running, host-down monitor missing, systemd unit failures missing) with evidence commands, UTC times and 6 follow-up gaps |

## Checks
`run-checks.py --repo server --paths <48 changed files>` (fast tier), evidence `server-20261215T230151-38476-647740aa.json`:
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | server.loadtest go-vet | PASS | exit 0 |
| fast | server.loadtest go-test | PASS | passed=529, failed=0, skipped=0, discovered=529 |
| fast | server.loadtest go-build | PASS | exit 0 |
| fast | server.loadtest loadtest-shell-syntax | PASS | exit 0 |
| fast | server.loadtest encoding-report-smoke | PASS | exit 0 |
| fast | server.monitoring monitoring-parse | PASS | exit 0 |
| fast | runner canonical-checkout-guard | PASS | canonical checkout unchanged |
| external | server.monitoring monitoring-up | HUMAN_REQUIRED | local stack, human gate; not required by the plan |
| plan | promtool check rules alerts.yaml | PASS | `prom/prometheus:v3.5.0`: `SUCCESS: 17 rules found` |
| plan | promtool test rules alerts_test.yaml | PASS | `prom/prometheus:v3.5.0` and `prom/prometheus:latest` (the MONITORING.md command): `SUCCESS` (5 test groups) |
| plan | shell syntax of drill scripts | PASS | `bash -n` on `dc.sh`, `gen.sh`, `runners.sh`: 3/3 OK |
| extra | `go test ./... -race` in backend/loadtest | PASS | 4 packages ok (churnjudge, faultprobe, loadtest, load) |
| plan | CI green on the PR | NOT_RUN | pending until the PR is opened (integrator step 4) |

## Regressions
- Changes are confined to backend/loadtest (opt-in flag, default off), backend/deploy/monitoring (one rule expression + new test file) and docs. The full loadtest suite ran (529 tests). No other module's code changed.

Failing at base: none
Fixed: none

## Edge and failure cases
- `NakamaRewardPathSilent` never-paid server (series absent) - promtool case in `alerts_test.yaml`; the record states it fails on the old expression, and the drill measured 0 series in 378 of 378 samples with the old expression - fixed expression fires.
- Paid-then-silent, paid, empty-map cases for the same rule - promtool cases - SUCCESS.
- Default loadtest runs unchanged with `-attack` off - go tests for flag validation and wire/JSON shape - PASS.
- Secret hygiene - QA grep over the branch diff and the evidence folder for Discord/Slack webhook URLs, non-loopback IPv4 addresses, JWT-shaped tokens and `SECRET=`/`TRANSPORT_KEY=` values - 0 matches.

## NOT_RUN
- CI on the PR - `gh pr checks <pr> --watch` - PR not yet opened at QA time; run in integrator step 4.
- `monitoring-up` - `cd backend/deploy && make monitoring-up && make monitoring-targets` - external human gate, not required by the plan.

## Findings
- backend/loadtest/CHANGELOG.md:9 nit: `[Unreleased]` now has two `### Added` headings (the new entry added its own above the existing one). Expected fix: merge the new bullet into the existing `### Added` section. Not blocking.
- Owner check (not a code finding): Discord display of the messages listed in record section 2.6.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s4-d-alert-drill-load.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr, exit 0)
- Blockers: none
- Notes: `server: open (report them): monitoring-up HUMAN_REQUIRED`; `alert-drill-load: subtask load-drill SAME_MODEL (single verify)`
- Commands the gate printed: `git push -u origin test/monitoring/alert-drill-load`; `gh pr create --base develop --head test/monitoring/alert-drill-load --title 'rpg-mmo-server: alert drill under load for the three rules that cannot fire idle (#579, Sprint 6 R5)' --body-file <report>`; `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: rpg-mmo-server: alert drill under load for the three rules that cannot fire idle (#579, Sprint 6 R5)
- Base: develop   Head: test/monitoring/alert-drill-load

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | - | - |

Final state: pending

## Cost
- Sessions: 6 (task lead alert-drill-load; implementers webhook-coverage, bot-attack, load-drill; verify session; integrator)
- Models: webhook-coverage claude-sonnet-5-5; bot-attack codex gpt-6.1-sol; load-drill claude-opus-5-5; verify claude-opus-5-5 high; integrator claude-opus-5-5 medium
- Tokens: not recorded

VERDICT: PASS
