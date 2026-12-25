PASS: https://github.com/Cuvara/rpg-mmo-server/pull/666, CI green (15 of 15 checks pass on a5c4612c)

# Run report - s21-mvp-final-inventory / server (integration)

Candidate SHA: 8f9f92279d020ef2834a3eb05a58473ab6a4f9c9   (`git rev-parse HEAD` in the QA tree: 8f9f92279d020ef2834a3eb05a58473ab6a4f9c9 - equal)
QA agent: claude   Implementers: inv-game-final: claude, inv-platform-final: claude, demo-page-final: claude
Tree: the integration checkout, branch docs/demo/s21-mvp-final-inventory

Diff against origin/develop: 6 files, 6295 insertions, all under `docs/demo/2026-12-25/` (README.md, inventory.json, inventory/game.{md,json}, inventory/platform.{md,json}).

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| inv-game-final | no stale row from 2026-12-23 without a re-check | PASS | All 114 ids of `docs/demo/2026-12-23/inventory/game.json` are present in the 2026-12-25 game.json (0 dropped, 0 removed rows, 24 new, 138 total). Every carried row has a non-empty `checked` method and `prev_status`; `changed_since_2026_12_23`: 91 evidence refreshed, 22 state changed, 24 new, 1 unchanged after re-check. Platform side: all 58 old ids kept, all 73 rows `checked_at` 2026-12-25. |
| inv-platform-final | owner gates named | PASS | 14 platform OWNER_GATE rows and 6 game OWNER_GATE rows: 0 with an empty `owner_action`; all 20 OWNER_GATE ids appear in `inventory.json` `owner_actions`; README lists OA01..OA16 with the rows each unblocks. |
| demo-page-final | clear verdict | PASS | README.md:3 `**MVP verdict: DONE**`, scoped at README.md:5 and :30 as not a production or launch claim; `inventory.json` `mvp_verdict.verdict` = DONE with reasons and caveats. All 35 rows named by `mvp_definition` exist and are VERIFIED in the source inventories. |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner/canonical-checkout-guard (`run-checks.py --repo server --tier fast --paths <6 files>`) | PASS | canonical checkout unchanged; Summary: PASS 1. No other registry check resolves for `docs/demo/**`. |
| task | [inv-game-final] every VERIFIED row cites checked evidence | PASS | 111 VERIFIED rows, 0 with empty evidence. 184 repo paths cited in VERIFIED game evidence checked with `git cat-file -e <ref>:<path>` at the inventory refs (server origin/develop, client origin/develop, Netcode v0.57.1, UnityDots v0.35.1, UIToolkit v0.14.1): 181 resolve in the row's repo; the 3 others resolve where the row says (`2026-12-20-g3-owner-ws-soak.md` in rpg-mmo-server, client `Packages/manifest.json` for `netcode-client-pin`) or are named as deleted (`HudPresenterTests.cs`, replaced in PR #195, merged 28e853ef). Client manifest pins netcode v0.57.1, dots v0.35.1, uitoolkit v0.12.0, as the rows state. |
| task | [inv-platform-final] every VERIFIED row cites checked evidence | PASS | 49 VERIFIED rows, 0 with empty evidence. 159 backticked paths checked at StudioHub 22dfa99 / hosting-platform fedf3f8: 157 resolve directly; `Runtime/Generated/ContractInfo.cs` resolves under `sdk/com.cuvara.hosting/` and in the public package, `.agents/plugins/marketplace.json` resolves under `agent-skills/`. Contract figures re-derived: openapi.yaml info.version 0.26.0, 53 `operationId:`, 9 `x-destructive: true`; staged SDK ContractVersion 0.26.0 / 53 ops; public com.cuvara.hosting 7fb8e88 package 0.1.0, ContractVersion 0.20.0 / 42 ops. |
| task | CI runs cited as evidence | PASS | 36 of 36 runs in game.json `ci` and platform.json `ci_runs` re-read with `gh run view --json conclusion,headSha`: conclusion and head SHA equal the recorded values (including the recorded red runs). PRs spot-checked merged with the stated merge commits: server #664 1315c6e0, client #199 3ea529d9, client #195 28e853ef, StudioHub #52 22dfa994, hosting-platform #46 fedf3f8c, #38 0d4c7a9d. |
| task | [demo-page-final] counts match the two inventories | PASS | Recounted from rows: game 111/19/6/2 = 138, platform 49/10/14/0 = 73, total 160/29/20/2 = 211. `inventory.json` per_inventory, per_area (game and platform) and total equal the recount; platform.json `summary` equals the recount; README.md:7 and the tables at README.md:48-61 carry the same numbers. |

## Regressions
- none run - the change is documentation only under `docs/demo/2026-12-25/`; no code, CI or deploy path is touched, and the registry resolves no suite for these paths.

Failing at base: none
Fixed: none

## Edge and failure cases
- Mergeability - `git merge-tree --write-tree origin/develop HEAD`: exit 0, no conflict.
- Whitespace - `git diff --check origin/develop...HEAD`: one hit, trailing space at `docs/demo/2026-12-25/README.md:63` (`State meanings: `); cosmetic, recorded as a nit.
- Test slot - `locks/run-all-slots` empty; this session started no `tests/run-all.sh` run.
- Three defects the plan asked demo-page-final to fix in platform.md - checked: the hp-contract row (platform.md:98) splits into the header's column count (no unescaped `|`); it states contract 0.26.0 on main and the public package 0.1.0 targeting 0.20.0, which matches git; the 73 platform.md main-table rows are in the same order as platform.json rows.
- md vs JSON state drift - every one of the 138 game rows and 73 platform rows in the md section tables carries the same state as its JSON row (0 mismatches).
- Secrets and host names - regex scan of `docs/demo/2026-12-25/` for IPv4 addresses, cloud host names, GitHub/Stripe/AWS key shapes, PEM headers and `password=`: 0 hits.
- Old ids dropped silently - 0 for both inventories (see acceptance).

## NOT_RUN
- none

## Findings
- docs/demo/2026-12-25/README.md (whole page) medium: the plan goal asks the demo page for "how to try it (customer journey: sign up, connect repo, build, deploy, play with the reference client)" and to cite the 2026-12-24 captures when none are fresh. The page has the verdict, counts, blockers, owner actions and per-capability "how to see" lines (git and gh commands), but no customer-journey walkthrough and no capture citation. Not one of the listed acceptance criteria, so it does not fail QA; expected fix: a short journey section in a follow-up, or the run lead accepts the page as is.
- docs/demo/2026-12-25/inventory/game.md:22 nit: "holds the same rows as the tables, in the same order" is not true: the 24 new rows sit at game.json indexes 114-137 while the md tables place them in their repo sections (first divergence at md row 54, `server-gs-dungeon-encounter-checkpoints`). Same defect class that was fixed in platform.md. Expected fix: reorder game.json or reword the sentence.
- docs/demo/2026-12-25/inventory/platform.json row s11-marketplace nit: `.agents/plugins/marketplace.json` is relative to `agent-skills/`; the full path is `agent-skills/.agents/plugins/marketplace.json`.


## Gate
Command: `factory-pipeline.py gate s21-mvp-final-inventory.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none. Notes: SAME_MODEL for inv-game-final, inv-platform-final and demo-page-final and their subtasks (fallback: Codex unavailable, owner decision 2026-12-22).
- Commands the gate printed: `git push -u origin docs/demo/s21-mvp-final-inventory`; `gh pr create --base develop --head docs/demo/s21-mvp-final-inventory --title 'MVP final inventory and owner demo (2026-12-25)' --body-file <report>`; `gh pr checks <pr> --watch`

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/666
- Title: MVP final inventory and owner demo (2026-12-25)
- Base: develop   Head: docs/demo/s21-mvp-final-inventory
- Merge: not merged. The parent must be asked before merging, because cd.yml deploys on a develop merge.

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| Build gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823416/job/160012174943 |
| Build smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823416/job/160012174926 |
| Integration tests / backend/integration_test | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823416/job/160010261449 |
| PostgreSQL and Redis restore rehearsal | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823484/job/160008935630 |
| Proto bindings up to date | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823416/job/160008936481 |
| Publish AOT | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823430/job/160012782278 |
| Test & Build | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823430/job/160008935834 |
| Test deploy contracts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823416/job/160008936023 |
| Test deploy shell scripts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823416/job/160008936475 |
| Test gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823416/job/160009542566 |
| Test loadtest / backend/loadtest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823416/job/160009542637 |
| Test nakama / backend/nakama | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823416/job/160009542635 |
| Test shared / backend/shared | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823416/job/160008936569 |
| Test smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823416/job/160009542563 |
| Test verify probe / backend/deploy/k8s/verify/probe | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51758823416/job/160009542631 |

Final state: green - 15 of 15 checks pass on a5c4612c (the report commit). The follow-up commit that records this PR and CI result changes only this report.

## Cost
- Sessions: per task (inv-game-final, inv-platform-final, demo-page-final): one task lead, one implement session, one review session and one QA session as routed by the plan, plus this integrator session; exact session count not recorded
- Models: task leads claude-opus-5-5 (medium); implement claude-sonnet-5-5 (high); review claude-opus-5-5 (high); task QA claude-sonnet-5-5 (high); integrator QA claude-opus-5-5 (medium). Codex routes fell back to Claude (Codex off by owner decision 2026-12-22)
- Tokens: not recorded

VERDICT: PASS
