PASS: PR_URL_PENDING, CI CI_STATE_PENDING

# Run report - s18-release-prep / server (integration)

Integration QA was recorded PASS at 2026-12-25T05:09:28Z on the candidate below; the integration HEAD has not moved since, so that QA is reused here.

Candidate SHA: e92488024cb1cebbe2e2f72284b8f31eff789708   (`git rev-parse HEAD` in the QA tree: e92488024cb1cebbe2e2f72284b8f31eff789708 - equal)
QA agent: claude   Implementers: srv-pkg-compat: (task lead, merged as e9248802)
Tree: C:/Workspaces/UnityIndie/chore-release-s18-release-prep-int-server

## Acceptance criteria
| Task | Criterion | State | Evidence |
|---|---|---|---|
| srv-pkg-compat | newest rows match current tags | PASS | Current row (contract 0.4, `sgl-v0.14.0`, netcode `v0.57.0`, dots `v0.35.1`, uitoolkit `v0.12.0`) equals client `origin/develop` `4e802cf` `Packages/manifest.json` (4 of 4 pins). Tag commits checked after `git fetch --tags`: netcode `v0.57.0`=`804ae2f`, `v0.55.0`=`b13f592`, `v0.53.0`=`07b50e3`; dots `v0.35.1`=`1f87b69`, `v0.35.0`=`1807fae`; uitoolkit `v0.10.0`..`v0.14.1` = `687a36b`, `7c7d33e`, `c05f684`, `5ceb82f`, `585a894`, `7b03bdd`, `5230074`; sgl `v0.11.0`..`v0.14.0` = `0ea3ddfa`, `fe029dd4`, `349d896f`, `763e2c15` with contract versions 0.2, 0.2, 0.3, 0.4. 18 of 18 tag/commit cells match. Netcode `v0.57.1` not tagged, as the doc states. Newest tags per repo: netcode `v0.57.0`, dots `v0.35.1`, uitoolkit `v0.14.1`, sgl `v0.14.0`; every unpinned one is listed under "Released, not pinned". |

## Checks
| Tier | Check | State | Evidence |
|---|---|---|---|
| fast | runner/canonical-checkout-guard | PASS | `run-checks.py --repo server --paths backend/docs/PACKAGE-COMPATIBILITY.md --tier fast`: Summary PASS 1 (evidence run server-20261225T120833-23776-005d4165) |
| - | markdown only | PASS | `git diff --name-only bc849eac..HEAD` lists 1 file: `backend/docs/PACKAGE-COMPATIBILITY.md` |
| external | CI green | NOT_RUN (pending PR) | Read from `gh pr checks` after push, recorded in the integrator report |

## Regressions
- none run - the change is one markdown file; no code, build or test inputs changed.

Failing at base: none
Fixed: none

## Edge and failure cases
- CI-pin cells - read Netcode `origin/develop` `c495030` ci.yml (sgl `v0.12.0` x3, dots `v0.33.0`) and package.json `x-manualDependencies` (`sgl-v0.12.0`); UnityDots `origin/main` `c102e7f` ci.yml (netcode `v0.57.0`, sgl `v0.12.0` x3) - match.
- Commit-distance cells - `v0.57.0..origin/develop` = 14, dots `v0.35.1..origin/main` = 3, uitoolkit `v0.14.1..origin/main` = 3 - match.
- Internal anchor `#released-not-pinned` resolves to heading at line 80 - pass.

## NOT_RUN
- CI - `gh pr checks <pr> --watch` - runs after push in step 4.

## Findings
- backend/CHANGELOG.md nit: no changelog entry for the doc refresh. Earlier revisions of this file (08777836, 5220100b) also had none; not blocking.

## Gate
Command: `factory-pipeline.py gate s18-release-prep.plan.json`   Result: READY (`Gate: READY_FOR_PR (deliver: pr)`, exit 0)
- Blockers: none
- Notes the gate asked to report: netcode, uitoolkit and unitydots have `release-ready STALE` and `ci HUMAN_REQUIRED`; every task review ran SAME_MODEL because codex was unavailable.
- Commands the gate printed (server): `git push -u origin chore/release/s18-release-prep`, `gh pr create --base develop --head chore/release/s18-release-prep --title 'Release prep: Netcode v0.57.1, unity-build-workflows v7.1.0, stale package compatibility docs'`, `gh pr checks <pr> --watch`

## PR
- URL: PR_URL_PENDING
- Title: Release prep: Netcode v0.57.1, unity-build-workflows v7.1.0, stale package compatibility docs
- Base: develop   Head: chore/release/s18-release-prep

## CI
Command: `gh pr checks <pr> --watch`

CI_TABLE_PENDING

Final state: CI_STATE_PENDING

## Cost
- Sessions: 4 for the server leg (srv-pkg-compat task lead, its review session, its QA session, integrator: first pass at 05:09Z blocked on the plan gate, this resume pass)
- Models: srv-pkg-compat lead claude-opus-5-5 medium; implement claude-sonnet-5-5 medium; review claude-opus-5-5 high; QA claude-sonnet-5-5 high; integrator claude-opus-5-5 medium (codex unavailable, SAME_MODEL fallback)
- Tokens: not recorded

VERDICT: PASS
