PASS: https://github.com/Cuvara/rpg-mmo-server/pull/642, CI green (15 of 15 checks pass)

# Run report - s9-dx-pkg-docs / server (integration)
Candidate SHA: 5104b34de6ba8665b97f51d8f7d3e335ff173dad   (`git rev-parse HEAD` in the QA tree: 5104b34de6ba8665b97f51d8f7d3e335ff173dad - equal)
QA agent: claude   Implementers: compat-matrix, rc-plan (merged task branches)
Tree: C:/Workspaces/UnityIndie/int-s9-dx-pkg-docs-server

Diff against origin/develop: 3 files, +701 lines (`backend/docs/PACKAGE-1.0-RC-PLAN.md` +518,
`backend/docs/PACKAGE-COMPATIBILITY.md` +139, `backend/docs/README.md` +44). Documentation only.

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| compat-matrix | matrix covers engine contract 0.1 and 0.2 against SGL, netcode, dots, uitoolkit, each cell sourced | PASS | `PACKAGE-COMPATIBILITY.md` "Matrix": 2 rows (0.2 Current, 0.1 Superseded), 7 source rows. `git show sgl-v0.9.0:tools/sgl-template/engine-contract-version` = `0.1`, `sgl-v0.10.0` = `0.2`, `sgl-v0.8.0` has no file (pre-contract, as stated). Commits `a443b6d7` and `c1022bd3` exist with the cited subjects. Client `f3a88e9` pins `sgl-v0.9.0`; `3b7fa1a` pins sgl-v0.8.0 / netcode v0.52.0 / dots v0.35.0 / uitoolkit v0.10.0, as stated |
| compat-matrix | current row equals client pins: netcode v0.53.0, dots v0.35.0, uitoolkit v0.10.0, sgl-v0.10.0, contract 0.2 | PASS | `git -C IndieRPGMMOAdventure show origin/develop:Packages/manifest.json` (origin/develop = `4e5465c`) shows `#v0.53.0`, `#v0.35.0`, `#v0.10.0`, `#sgl-v0.10.0`. Tags resolve: Netcode v0.53.0 = `07b50e3` = origin/develop, UnityDots v0.35.0 = `1807fae` = origin/main, UIToolkit v0.10.0 = `687a36b` = origin/main; Netcode v0.53.0 not in origin/main (`88278a6`), as stated |
| compat-matrix | package CI pins (Netcode CI dots tag, UnityDots CI netcode tag, sgl-v pins) listed with lag | PASS | "CI pins and lag" table, 6 rows. Verified: Netcode v0.53.0 `.github/workflows/ci.yml` lines 241/339/520 `sgl-v0.7.0`, line 242 dots `#v0.33.0`; `package.json` line 30 `x-manualDependencies` `sgl-v0.7.0`; UnityDots v0.35.0 ci.yml lines 314/669 netcode `#v0.52.0`, 173/319/674 `sgl-v0.7.0`; UIToolkit ci.yml uses `file:../package` only |
| compat-matrix | support window rule stated once; SUPPORT-POLICY docs will link here | PASS | Single "Support window" section; intro line 5 states each package `Documentation~/SUPPORT-POLICY.md` links here |
| rc-plan | freeze list per package for all five surfaces, each entry sourced | PASS | Sections 3.1-3.5 (netcode, dots, uitoolkit, hosting contract, SGL engine contract). Script over every table row of 3.1-3.3: 56 rows, 0 without a file source; 528 backticked path tokens resolved against the ref's `git ls-tree`, 10 unresolved and all non-files (repo names, `Samples~/*` globs, a branch name, `flow.json` format name, an ADR filename in this repo). 3.4 sources lines of `api/openapi.yaml` at `58ef0fe` (37 `operationId` there, `info.version: 0.15.0`; origin/main has 41 and 0.19.0, 64 commits ahead - as stated). 3.5 sources `contract-baseline.txt` (548 signature lines; per-namespace 99/183/26/106/102/32 equal `SGL-ENGINE-CONTRACT.md` lines 276-281) |
| rc-plan | known breaking changes listed per package (or 'none known' with source read) | PASS | "Known breaking changes" paragraph in each of 3.1-3.5 (lines 129, 229, 292, 355, 421), each naming the files read. Netcode CHANGELOG top headings 0.53.0/0.52.0/0.51.0, no `[Unreleased]`, as stated |
| rc-plan | proposed target date with reasoning, marked as needing owner approval | PASS | Section 5 "Proposed target dates (needs owner approval)": RC cut 2027-02-08/09, 1.0 tags 2027-02-23, each row with a reason; launch-date input flagged as unverified |
| rc-plan | UnityVFX owner decision 2026-12-22 recorded | PASS | Section 6 line 495: "UnityVFX (`com.cuvara.vfx`) stays private and is not part of 1.0. Owner decision of 2026-12-22" |
| rc-plan | human gates named; no ADR edited | PASS | Section 7 table: `owner-approval`, `tag-push`, `openupm-submission`, proposed `rc-promotion`. `git diff --name-only origin/develop...HEAD` contains no `ARCHITECTURE-DECISIONS.md` |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner/canonical-checkout-guard | PASS | `run-checks.py --repo server --paths <3 files> --tier fast`: "Summary: PASS 1", exit 0 (evidence `server-20261222T162918-29980-0d86c0ac.json`). No module check is registered for `backend/docs/` |
| task | [compat-matrix] every matrix cell names its source | PASS | 7 of 7 matrix cells have a source row; Unity floor table 4 of 4 rows sourced; CI pins table 6 of 6 rows sourced |
| task | [compat-matrix] markdown links resolve | PASS | Link script (path + heading anchor) over the 3 changed files: 36 links, 0 broken |
| task | [rc-plan] each freeze-list entry names its source file | PASS | See acceptance row: 56 of 56 table rows sourced; 0 real unresolved paths |
| task | [rc-plan] markdown links resolve | PASS | Included in the 36 links above, 0 broken |

## Regressions
- none run - documentation-only diff; no code, build or test inputs changed.

Failing at base: none
Fixed: none

## Edge and failure cases
- Pre-contract SGL tag - `git show sgl-v0.8.0:tools/sgl-template/engine-contract-version` - fails "exists on disk, but not in 'sgl-v0.8.0'", matching the "Before the contract existed" section.
- Planning-time ref drift - re-read all tags and branch heads today - no drift for client, Netcode, UnityDots, UIToolkit; hosting drift (0.15.0 to 0.19.0) is disclosed in the plan.
- SGL sources equal tag - `git diff --quiet sgl-v0.10.0 HEAD -- Shared.GameLogic Shared.GameLogic.Contract tools/sgl-template` - empty, as stated.
- LICENSE claims (E1) - UnityDots v0.35.0 `LICENSE` is MIT "Copyright (c) 2026 Cuvara"; Netcode v0.53.0 and UIToolkit v0.10.0 have no `LICENSE` - matches.

## NOT_RUN
- none

## Findings
- backend/docs/README.md:17 nit - the new index lists `PACKAGE-COMPATIBILITY.md` but not `PACKAGE-1.0-RC-PLAN.md` (dropped in `984b372a` when the RC plan was not yet in the tree; both are in the tree now) - add the RC plan line in a follow-up.
- backend/docs/PACKAGE-1.0-RC-PLAN.md:450 nit - E4 says the compatibility matrix "is not a link here and the link must be added when it exists"; it now exists in the same tree - link it in a follow-up.

QA verdict: PASS, recorded at 5104b34d (`integration_server__qa.json`, 2026-12-22T09:30:42Z). HEAD was unchanged when this
session started, so the recorded QA was reused, as the run lead instructed.

## Gate
Command: `python3 -B rpg-factory/scripts/factory-pipeline.py gate C:\Users\duycu\.claude\plans\s9-dx-pkg-docs.plan.json`   Result: READY (`Gate: READY_FOR_PR  (deliver: pr)`, exit 0)
- Blockers: none
- Notes printed: release-ready STALE / NOT_RUN and ci HUMAN_REQUIRED for netcode, uitoolkit, unitydots; SAME_MODEL reviews (codex unavailable, same-family review) for rc-plan, nc-license-install, nc-support-policy, ui-support-policy, dots-support-policy.
- Commands the gate printed: `git push -u origin docs/packages/s9-dx-pkg-docs` and `gh pr create --base origin/develop --head docs/packages/s9-dx-pkg-docs --title 'docs(packages): MIT licenses, OpenUPM install, support policies and the 1.0 RC plan' --body-file <report>` for each of the four repos. For this repo the push runs from the integration checkout and `--base` is given as `develop`.
- origin/develop is 9 commits ahead of the topic (G3 measurement docs, PR #641); none touch `backend/docs/README.md` or `backend/docs/PACKAGE-*.md`, and `git merge-tree` reports a clean merge.

## PR
- URL: https://github.com/Cuvara/rpg-mmo-server/pull/642
- Title: docs(packages): MIT licenses, OpenUPM install, support policies and the 1.0 RC plan
- Base: develop   Head: docs/packages/s9-dx-pkg-docs
- Merge order: this PR should merge first; the package `Documentation~/SUPPORT-POLICY.md` files link to `backend/docs/PACKAGE-COMPATIBILITY.md` on server develop.

## CI
Command: `gh pr checks <pr> --watch`
| Check | State | Link |
|---|---|---|
| Build gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072995/job/157556131140 |
| Build smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072995/job/157556131396 |
| Integration tests / backend/integration_test | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072995/job/157553658743 |
| PostgreSQL and Redis restore rehearsal | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072946/job/157559061247 |
| Proto bindings up to date | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072995/job/157551530835 |
| Publish AOT | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072907/job/157557479034 |
| Test & Build | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072907/job/157551529106 |
| Test deploy contracts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072995/job/157551531041 |
| Test deploy shell scripts offline | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072995/job/157551530114 |
| Test gateway / backend/gateway | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072995/job/157552603871 |
| Test loadtest / backend/loadtest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072995/job/157552604450 |
| Test nakama / backend/nakama | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072995/job/157552604256 |
| Test shared / backend/shared | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072995/job/157551530625 |
| Test smoketest / backend/smoketest | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072995/job/157552604365 |
| Test verify probe / backend/deploy/k8s/verify/probe | pass | https://github.com/Cuvara/rpg-mmo-server/actions/runs/51030072995/job/157552604190 |

Final state: green - 15 of 15 pass. `PostgreSQL and Redis restore rehearsal` failed on the first attempt with a Docker Hub `502 Bad Gateway` while pulling the redis image (infrastructure, not this diff; its scheduled develop runs pass); it passed on `gh run rerun 51030072946 --failed`.

## Cost
- Sessions: integrator 2 (first run stopped at gate NOT_READY; this run); task sessions not counted here
- Models: integrator claude-opus-5-5; reviews and QA on Claude (codex unavailable)
- Tokens: not recorded

## Limitations
- Reviews ran same-family (Claude) because Codex was unavailable.
- Two nits from QA (README index line for the RC plan, E4 link to the matrix) are left for a follow-up.

VERDICT: PASS
