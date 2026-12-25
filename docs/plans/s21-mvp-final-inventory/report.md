PASS: https://github.com/Cuvara/rpg-mmo-server/pull/666, CI green (15 of 15 checks pass on faee00d0)

# Run report - s21-mvp-final-inventory / server (integration)

Candidate SHA: 4cc9a570c7af5f8b3643d59de0725a1960a541a5   (`git rev-parse HEAD` in the QA tree: 4cc9a570c7af5f8b3643d59de0725a1960a541a5 - equal)
QA agent: claude   Implementers: inv-game-final: claude, inv-platform-final: claude, demo-page-final: claude, demo-journey-fix: claude
Tree: the integration checkout, branch docs/demo/s21-mvp-final-inventory

Diff against origin/develop: 8 files, 6763 insertions: 7 under `docs/demo/2026-12-25/` (README.md, inventory.json, inventory/game.{md,json}, inventory/platform.{md,json}, drills/2026-12-25-s13-tenant-release-rollback.md) plus the earlier round's `docs/plans/s21-mvp-final-inventory/report.md`. This round (8f9f9227..4cc9a570) adds the drill record, re-grades rows from it and adds the customer journey section.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| inv-game-final | no stale row from 2026-12-23 without a re-check | PASS | All 114 ids of `docs/demo/2026-12-23/inventory/game.json` are in the 2026-12-25 game.json (0 dropped, 138 total, 24 new). Carried rows with an empty `checked` or null `prev_status`: 0. `changed_since_2026_12_23`: 91 evidence refreshed, 22 state changed, 24 new, 1 unchanged after re-check. Platform: all 58 old ids kept, all 73 rows `checked_at` 2026-12-25. |
| inv-platform-final | owner gates named | PASS | 20 OWNER_GATE rows (6 game, 14 platform): 0 with an empty `owner_action`; all 20 ids appear in `inventory.json` `owner_actions` (17 entries); README lists OA01..OA17 (17 numbered entries). |
| demo-page-final | clear verdict | PASS | README.md:3 `**MVP verdict: DONE**`, scoped at README.md:5 as not a production or launch claim; `inventory.json` `mvp_verdict.verdict` = DONE. All 35 rows named by `mvp_definition.capabilities[].required_rows` exist, are VERIFIED, and their recorded state equals the source row. |
| demo-journey-fix | customer journey section present with state per step | PASS | README.md:48 `## How to try it`, summary table plus `### Step 1` .. `### Step 5` (sign up, connect repo, build, deploy, play with the reference client), each with one `- State:` line (5 of 5). 34 `row (STATE)` citations in the section: 0 differ from the inventories. The section says plainly that the journey is not end to end today and names OA05, OA08, OA06, OA01. |
| demo-journey-fix | mvp_definition marked as awaiting owner confirmation | PASS | `inventory.json` `mvp_definition.status.state` = `AWAITING_OWNER_CONFIRMATION`, `confirmed_by_owner` false; README.md:5 and README.md:9 `**MVP definition status: awaiting owner confirmation.**` with the recompute rule. |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner/canonical-checkout-guard (`run-checks.py --repo server --tier fast --paths <8 files>`) | PASS | canonical checkout unchanged; Summary: PASS 1 (evidence run server-20261225T162902-31204-aa851fe9). No other registry check resolves for `docs/**`. |
| task | [inv-game-final] every VERIFIED row cites checked evidence | PASS | 112 VERIFIED rows, 0 with empty evidence. The one row re-graded this round, `server-deploy-tenant-release-rollback` (PARTIAL -> VERIFIED), cites the drill record (exists at HEAD) and `backend/deploy/docs/drills/2026-12-23-tenant-preflight.md`, `2026-12-10-release-rollback.md`, `2026-12-16-migration-release.md`, `docs/plans/s13-platform-gaps/report.md`: all 4 resolve at origin/develop. Rows unchanged since the previous PASS round (8f9f9227) keep their path checks from that round. |
| task | [inv-platform-final] every VERIFIED row cites checked evidence | PASS | 50 VERIFIED rows, 0 with empty evidence. 11 rows changed this round; the 7 VERIFIED among them: `hp-stack-lifecycle`, `hp-sgl-scan`, `hp-release-runner`, `hp-rollback`, `hp-stack-retry`, `hp-first-release-backup` (PARTIAL -> VERIFIED) cite the drill record; `s11-marketplace` only had its path corrected to `agent-skills/.agents/plugins/marketplace.json` (fixes the previous round's nit). |
| task | [demo-page-final] / [demo-journey-fix] counts match the two inventories after re-grade | PASS | Recounted from rows: game 112/18/6/2 = 138, platform 50/9/14/0 = 73, total 162/27/20/2 = 211. `inventory.json` `counts.per_inventory`, `counts.per_area` (game and platform, 0 differences) and `counts.total` equal the recount; platform.json `summary` per section and total equal it; README.md:7 and the README tables, game.md:30 and the per-repo table (rpg-mmo-server 56/8/1/1, client 25/2/1/1, Netcode 10/5/1/0, UnityDots 10/1/1/0, UIToolkit 11/2/2/0) equal it. |
| task | [demo-journey-fix] every cited capture path exists in git | PASS | 21 of 21 checked with `git cat-file -e <commit>:<path>`: rpg-mmo-server `e0ce939a` 01-signup.png, 02-login.png, 03-stack-create.png, walkthrough/README.md; `c6f5b251` live/04-stack-status-failed.png, live/04a-stack-list.png; `576283da` local-fakes/03-stack-create.png .. 08-rollback.png (6 files); `0b2cd369` client/media/01-sgl-refusal.png; HEAD drill record; IndieRPGMMOAdventure `d492ad6c` shots/login, character-picker, inventory, party, recover-account, secure-account .png; `2a9f257d` docs/plans/s9-sgl-join-compat/report.md (holds run id 20261224T143532Z-S01-3bym). All also exist at origin/develop; all cited commits are ancestors of origin/develop; client `d492ad6c` (2026-12-25 09:32:32 +0700) is an ancestor of the inventory ref `3ea529d9`, as stated. |
| task | [demo-journey-fix] drill record has no host name, IP, key, token or local path | PASS | Regex scan of `drills/2026-12-25-s13-tenant-release-rollback.md`: IPv4 0, IPv6 0, host names / URLs / localhost 0, local paths (drive letters, /home, /Users, /root, /var, /opt, /etc, /tmp, ~/) 0, GitHub/Stripe/AWS key shapes, PEM headers, JWTs, `password`, `token=` 0, cloud network ids (sg-, vpc-, subnet-, i-) 0. Token value recorded as `<withheld>`. Whole `docs/demo/2026-12-25/` scan for IPv4, cloud host names, key shapes, JWTs and user paths: 0 hits; no runner host name in the diff (only row ids containing "runner"). |

## Regressions
- none run - the change is documentation only under `docs/`; no code, CI or deploy path is touched, and the registry resolves no suite for these paths.

Failing at base: none
Fixed: none

## Edge and failure cases
- Mergeability - `git merge-tree --write-tree origin/develop HEAD`: exit 0, no conflict.
- md vs JSON state drift - 138 of 138 game rows and 73 of 73 platform rows found in the md tables carry the JSON state (0 mismatches).
- Previous round's findings - game.md:22 now describes the real row order (new rows at indexes 114-137, tables grouped by repo); s11-marketplace path fixed; the customer-journey gap (previous medium finding) is closed by the new section.
- Whitespace - `git diff --check origin/develop...HEAD`: one hit, `docs/demo/2026-12-25/README.md:303: new blank line at EOF`; cosmetic.
- Test slot - `locks/run-all-slots` empty; this session started no `tests/run-all.sh` run.

## NOT_RUN
- none

## Findings
- docs/demo/2026-12-25/README.md:303 nit: trailing blank line at end of file (`git diff --check`). Expected fix: drop the blank line in a later edit.
- docs/demo/2026-12-25/drills/2026-12-25-s13-tenant-release-rollback.md:7 nit: the sanitize line says no "token values or ids", and none are present, but build, operation, release and stack ids are kept. They are platform object ids, not credentials, so they do not fail the check. Expected fix: none needed, or reword "ids" to "token ids" for precision.

## Gate
Command: `factory-pipeline.py gate s21-mvp-final-inventory.plan.json`   Result: READY (Gate: READY_FOR_PR, exit 0)
- Blockers: none. Notes: SAME_MODEL for inv-game-final, inv-platform-final, demo-page-final and demo-journey-fix and their subtasks (fallback: Codex unavailable, owner decision 2026-12-22).
- Commands the gate printed: `git push -u origin docs/demo/s21-mvp-final-inventory`; `gh pr create --base origin/develop --head docs/demo/s21-mvp-final-inventory --title 'MVP final inventory and owner demo (2026-12-25)' --body-file <report>`; `gh pr checks <pr> --watch`. PR #666 was already open from the first round for this head branch, so the push updates it; its body is replaced with this report (`gh pr edit 666 --body-file`).

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/666
- Title: MVP final inventory and owner demo (2026-12-25)
- Base: develop   Head: docs/demo/s21-mvp-final-inventory
- Merge: not merged. The parent must be asked before merging, because cd.yml deploys on a develop merge.

## CI
Command: `gh pr checks 666 --watch`
| Check | State | Link |
|---|---|---|
| Build gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335368/job/160026784914 |
| Build smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335368/job/160026784942 |
| Integration tests / backend/integration_test | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335368/job/160024709095 |
| PostgreSQL and Redis restore rehearsal | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335461/job/160023425354 |
| Proto bindings up to date | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335368/job/160023426285 |
| Publish AOT | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335421/job/160027509095 |
| Test & Build | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335421/job/160023425976 |
| Test deploy contracts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335368/job/160023426713 |
| Test deploy shell scripts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335368/job/160023426669 |
| Test gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335368/job/160024053663 |
| Test loadtest / backend/loadtest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335368/job/160024053536 |
| Test nakama / backend/nakama | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335368/job/160024053504 |
| Test shared / backend/shared | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335368/job/160023426784 |
| Test smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335368/job/160024053460 |
| Test verify probe / backend/deploy/k8s/verify/probe | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51763335368/job/160024053450 |

Final state: green - 15 of 15 checks pass on faee00d0 (the report commit). The follow-up commit that records this PR and CI result changes only this report.

## Cost
- Sessions: per task (inv-game-final, inv-platform-final, demo-page-final, demo-journey-fix): one task lead, implement, review and QA sessions as routed by the plan, plus two integrator sessions (first round and this round); exact session count not recorded
- Models: task leads claude-opus-5-5 (medium); implement claude-sonnet-5-5 (high); review claude-opus-5-5 (high); task QA claude-sonnet-5-5 (high); integrator QA claude-opus-5-5 (medium). Codex routes fell back to Claude (Codex off by owner decision 2026-12-22)
- Tokens: not recorded

VERDICT: PASS
