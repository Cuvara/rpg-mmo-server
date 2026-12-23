PENDING: PR and CI not yet settled

# Run report - s12-owner-demo / server (integration)

Candidate SHA: 88dafd629f2c0416e91d0a4bb89b0ff05ecb0bba   (`git rev-parse HEAD` in the QA tree: 88dafd629f2c0416e91d0a4bb89b0ff05ecb0bba - equal)
QA agent: claude   Implementers: inv-game: claude, inv-platform: claude, vm-deploy: claude, plugin-eval: claude, walkthrough: claude, client-capture: claude, demo-page: claude
Tree: Orca child worktree C:/Users/duycu/orca/workspaces/rpg-mmo-server/docs-demo-s12-owner-demo-integrate-88dafd6 (of C:/Workspaces/UnityIndie/docs-demo-s12-owner-demo)

Scope of the change: `git diff --stat fe029dd4 HEAD` (merge base with origin/develop) = 46 files changed, 7624 insertions, 0 deletions; every path is under `docs/demo/2026-12-23/` (count of paths outside it: 0).

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| inv-game | covers all five game-side repos with one table each | PASS | inventory/game.md sections 1-5: rpg-mmo-server 53 rows, IndieRPGMMOAdventure 23, Netcode 14, UnityDots 11, UIToolkit 13 |
| inv-game | every row has a status from the allowed values and an evidence cell | PASS (with owner deviation) | 114 rows: 83 works and verified, 9 works unverified, 17 partial, 4 missing, 1 `out of MVP scope (owner)` (Figma real import). The fifth value is the owner rule in notes/demo-early.md ("Figma rows and owner-parked rows ... are 'parked' in the counts, not gaps") and is defined at game.md:13. Every row has a non-empty Evidence cell |
| inv-game | pin lag and missing client social UI listed as findings | PASS | game.md:183 F3 SGL pin lag; Netcode/UIToolkit pin lag and client social UI in the findings section; client manifest at 4e5465c confirmed: Netcode #v0.53.0, UIToolkit #v0.10.0, UnityDots #v0.35.0 |
| inv-game | game.json parses, one row per md row, non-verified rows have gap/suggested_fix/est_size | PASS | parses; 114 objects = 114 md feature rows; per-repo status counts equal the md tables; 0 non-verified rows missing gap, suggested_fix or est_size |
| inv-platform | covers StudioHub, hosting-platform and S11 plugin, one table each | PASS | platform.md sections 1-3: 19, 23, 15 rows (+1 SDK rows inside hosting-platform count; total 58) |
| inv-platform | operationId count printed from api/openapi.yaml at the named ref | PASS | platform.md:45-50: 42 at origin/main 872ec028, 43 at S11 4335cd32. Re-run by QA: `git show 872ec028:api/openapi.yaml \| grep -c operationId:` = 42; at 4335cd32 = 43 |
| inv-platform | merged vs unmerged section present | PASS | platform.md S11 section header "all rows: unmerged branch feat/agents/s11-ai-agent-kit" and refs line 113 |
| inv-platform | platform.json parses, one row per md row, non-verified rows filled | PASS | parses; 58 objects = 58 md rows; status 40 verified, 7 unverified, 7 partial, 2 missing, 2 parked (owner-parked, platform.md:19 and :150); 0 rows missing fields |
| vm-deploy | game stack, console + site and control plane run the recorded shas | PASS (record) | environment.md Versions table: game fe029dd4 (not redeployed), StudioHub a3c75a8f4d57, control plane 872ec028635d |
| vm-deploy | deploy hold set before each VM change, bounded expires, cleared right after; both windows recorded | PASS (record) | Deploy holds table: hold 1 03:25:48Z-03:33:50Z expires 2026-12-24T02:00Z; hold 2 05:31:43Z-05:40:03Z expires 06:15Z; owner and task on both. Round 2 API restart ran without hold (no deploy); same nit as task QA qa-5a991a52 |
| vm-deploy | Burn-in R8 note with UTC windows for downtime and demo load | PASS | environment.md "Burn-in R8 note": 3 downtime windows, 2 demo load windows, 1 quiet window |
| vm-deploy | demo customer account exists; no credential in repo | PASS | environment.md "Demo customer account"; secret greps below found 0 hits |
| vm-deploy | S11 not deployed accepted, recorded with who and when | PASS | environment.md "S11 AI agent kit: not deployed": run_0e6af5fc4cc9 at about 05:23Z, quoted |
| plugin-eval | offline and smoke results with counts and negative control | PASS | SUMMARY.md: offline 40/40 PASS exit 0; --broken 39 PASS 1 FAIL exit 1; smoke 6/6. QA recount of offline.json: PASS 40; offline-broken.json: PASS 39, FAIL 1; smoke.json aggregates casesTotal 6, casesPassed 6 |
| plugin-eval | sample session shows >= 6 distinct cuvara_* tools and rollback confirmation | PASS | tool-calls.json: 15 calls, 9 distinct cuvara_* tools (build_create, deploy, logs, operation_get, releases_list, rollback, stack_get, stacks_list, whoami); SESSION.md:64 rollback preview, declined, accepted |
| plugin-eval | optional-module banner shown and quoted | PASS | agent-plugin/README.md:107-135, two banners quoted |
| walkthrough | live-VM screenshots for signup/login, legal pages and reachable console pages | PASS | 01-signup, 02-login, 03-stack-create (plan refusal), 11-terms, 12-privacy, 13-dpa, live/04a-stack-list, live/04-stack-status-failed |
| walkthrough | stack lifecycle live or labelled local preview with stated reason | PASS | local-fakes/03-08 each carry banner "local preview from StudioHub e2e fakes, not the live VM"; reason in walkthrough/README.md (live stack failed at runner preflight; operator MFA) |
| walkthrough | S11 pages from local preview, labelled | PASS | local-s11/09, 10, 14, 15 each carry banner "UNMERGED S11 branch, local preview, not the live VM" (viewed) |
| walkthrough | no secret or host visible | PASS | all 18 walkthrough PNGs viewed; URL bars and host text masked; see findings for two nits |
| client-capture | Windows player connected to VM, or exact blocker | PASS | client/README.md:117-118 exact refusal lines; media/01-sgl-refusal.png shows "Your game version is out of date" |
| client-capture | login, world, combat, two-client visibility shown or marked with reason | PASS | client/README.md:135-139 table, BLOCKED by SGL mismatch with reason |
| client-capture | social features status stated | PASS | client/README.md:139 "Missing in client, server RPCs exist" |
| demo-page | one page links all six deliverables | PASS | README.md section 4 links inventory (md+json x2), inventory.json, environment.md, walkthrough, client, agent-plugin |
| demo-page | status summary counts quoted and correct | PASS | README table 114/83/9/17/4/1 and 58/40/7/7/2/2, total 172/123/16/24/6/3; QA recount from json and md identical |
| demo-page | gaps and follow-ups listed | PASS | README section 6, 12 items |
| demo-page | inventory.json parses; rows = game + platform + demo | PASS | 189 = 114 + 58 + 17; no duplicate ids; every game/platform id present; status 123 verified, 16 unverified, 37 partial, 10 missing, 3 parked (matches README section 6) |

## Checks
`run-checks.py --repo server --paths <46 changed files> --tier fast` (RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie):
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner/canonical-checkout-guard | PASS | canonical checkout unchanged; Summary: PASS 1 (evidence server-20261223T165642-43664-fff2e523.json) |

Plan checks run by QA:
| Task | Check | State | Evidence |
|---|---|---|---|
| inv-game | 10 sampled evidence paths exist at named ref | PASS | 10/10: rpg-mmo-server@fe029dd4 burn-in doc, deploy-hold.sh, cd.yml, RUNBOOK-CLOUD-VM.md, ARCHITECTURE-DECISIONS.md; client@4e5465c BuildConfig/cloud-test.json, docs/BACKEND-PROFILE.md, 10-build-development.yml, Packages/manifest.json; UIToolkit@7c7d33e Documentation~/FIGMA-REAL-IMPORT.md (+3 more UIToolkit paths OK) |
| inv-platform | 10 sampled evidence refs exist | PASS | 10/10: StudioHub@a3c75a8f legal-content/legal-pages/legal-nav tests, studiohub-aws-vm.md; hosting-platform@872ec028 openapi-contract.test.ts, openapi.yaml, build-cost.md; @4335cd32 agent-skills/README.md; operationId counts 42/43 reproduced |
| all | grep IPv4 / sslip / amazonaws / key path / currency / email / token / 12-digit account id over docs/demo/2026-12-23 (excluding PNG) | PASS | IPv4 0, amazonaws 0, currency 0, email 0, token patterns 0, 12-digit ids 0; sslip hits only in the capture masking code (lib.ts:45, reporter.ts:35, capture/README.md:75); `gateway.pem` in build.md:158 is a public-cert file name, not a key path |
| vm-deploy | stack.sh health 5 OK lines | PASS (record) | environment.md Health: 5 OK lines at 03:27:47Z and 05:39Z |
| vm-deploy | nightly-remote-smoke run success with id and count | PASS | `gh run view` 51237827662 and 51259879964: "Nightly remote smoke success fe029dd4 workflow_dispatch"; record 5 PASS 0 FAIL 5 SKIP each |
| vm-deploy | console /login and site /terms HTTP 200 from outside | PASS (record) | environment.md external checks table: 200 for both |
| vm-deploy | hold read back shows owner, task, expires | PASS (record) | Deploy holds table |
| plugin-eval | offline pass > 0 and --broken fails | PASS | 40 PASS; broken 39 PASS 1 FAIL |
| plugin-eval | smoke result file with per-case pass/fail | PASS | smoke.json 6 cases, all passed=True |
| walkthrough | capture exit code and step counts quoted | PASS | README:43 live final exit 0, 15 tests 5 passed 0 failed 10 skipped; :49 fakes exit 0 2/2; :53 round 2 exit 0 2 passed 3 skipped; :56 S11 3/3 |
| walkthrough | every README step has an existing PNG | PASS | 18 referenced PNGs, 18 exist, 0 unreferenced PNG files |
| walkthrough / client | reviewer views every image | PASS | 19 images viewed (18 walkthrough + 1 client): no IP, host name, email, token value or price visible |
| client-capture | build provenance | PASS | build.md: local build of 4e5465cd72d5, log tail in build/build-log-tail.txt |
| client-capture | expectedSglId vs server SGL id | PASS | client/README.md:41-42: 76940bea... (0.10.0) vs c3025fe3... (0.12.0) |
| demo-page | relative link check | PASS | 49 relative links across all .md files in docs/demo/2026-12-23, 0 broken |
| demo-page | status counts match inventory tables | PASS | recount above |
| all | git diff --stat only owned paths | PASS | 46 files, all under docs/demo/2026-12-23/ in the owning task subtrees |

## Regressions
- none run - the change is docs only (0 paths outside docs/demo/2026-12-23/); CI path filters (backend/**, backend/gameserver-dotnet/**) do not match.

Failing at base: none
Fixed: none

## Edge and failure cases
- Cross-file consistency of counts (README vs game.md vs platform.md vs three json files) - recomputed with a script - consistent.
- S11 platform rows are split across StudioHub and hosting-platform `repo` fields in platform.json, while the md groups them in one S11 table - per-section md counts and per-repo json counts both reconcile to 58.
- Negative control of the plugin eval - recounted from offline-broken.json - 1 FAIL as recorded.
- Masks over-redact (metrics charts, docs page blocks, tool prefixes) - visible in PNGs - already listed as a known gap in README section 6.

## NOT_RUN
- Live HTTP re-check of the VM - not re-run from QA; would need the private host value (secret gate). The record's status codes were accepted.
- Unity tests - not applicable (no client code changed).

## Findings
- docs/demo/2026-12-23/inventory/game.md:13 and platform.md:19 nit: a fifth status value (`out of MVP scope (owner)` / `parked by owner`, json `parked`) goes beyond the four plan values. Backed by the owner rule in notes/demo-early.md and documented in both files; no fix needed.
- docs/demo/2026-12-23/environment.md:130 nit: round 2 restarted the hub API without a hold ("no deploy ran"); same nit as task QA, accepted.
- docs/demo/2026-12-23/walkthrough/screenshots/live/04a-stack-list.png nit: the live stack id `stk_05edb...` is visible. It is a hosting resource id, not a cloud account id or credential.
- docs/demo/2026-12-23/walkthrough/screenshots/local-s11/14-docs-ai-agents.png nit: the site footer shows the public company address and enterprise code. That is public site content, not an operator detail.

## Gate
Command: `factory-pipeline.py gate C:\Users\duycu\.claude\plans\s12-owner-demo.plan.json`   Result: READY (Gate: READY_FOR_PR, deliver: pr, exit 0)
- Blockers: none
- Notes:
  - SAME_MODEL on every task and subtask (fallback: Codex unavailable; Codex is OFF by owner decision 2026-12-22)
- Commands the gate printed: `git push -u origin docs/demo/s12-owner-demo`; `gh pr create --base develop --head docs/demo/s12-owner-demo --title 'docs(demo): 2026-12-23 owner demo - feature inventory, live VM environment, console walkthrough, Unity client capture, AI agent plugin eval' --body-file docs/plans/s12-owner-demo/report.md`; `gh pr checks <pr> --watch`

## PR
- URL: pending
- Title: docs(demo): 2026-12-23 owner demo - feature inventory, live VM environment, console walkthrough, Unity client capture, AI agent plugin eval
- Base: develop   Head: docs/demo/s12-owner-demo

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| pending | pending | - |

Final state: pending

## Cost
- Sessions: 47 (1 run lead, 9 task-lead sessions, 19 implementer sessions, 17 verify sessions, 1 integrator)
- Models: every step on Claude (claude-opus-5-5); Codex OFF by owner decision 2026-12-22
- Tokens: not recorded

VERDICT: PASS

🤖 Generated with [Claude Code](https://claude.com/claude-code)
