# MVP stability gate: leg (a), integration CI

Leg verdict: **PASS**. All seven repositories PASS on the integration heads recorded below, with the four explicitly approved branch exceptions. This verdict covers leg (a) only; other stability-gate legs are graded separately.

Evidence: [ci-raw.json](ci-raw.json). GitHub API observations were collected on 2026-12-27 UTC. Run conclusions below apply to the exact SHAs shown, not to later branch changes.

## Repository verdicts

| Repository | Branch graded | Head SHA | Verdict |
| --- | --- | --- | --- |
| Cuvara/rpg-mmo-server | develop | `5ee299be4c2496bc8257703fd06ccfe737394555` | PASS |
| Cuvara/Netcode | develop | `a4fd7a2a1b57dad5d33547d556c6e945f2e52269` | PASS |
| Cuvara/UnityDots | main, approved exception | `b431afc5ca6175acfbf79cf99d8f3fa344ae2629` | PASS |
| Cuvara/UIToolkit | main, approved exception | `50fefe528adf92b4b441e4959cbba6965a8aac38` | PASS |
| Cuvara/hosting-platform | main, approved exception | `952a9624af17580c428f5870a49f5d154b208c9e` | PASS |
| Cuvara/StudioHub | main, approved exception | `19e4e6217acfb7dee4561d17d605d52052e94ead` | PASS |
| Cuvara/IndieRPGMMOAdventure | develop | `17be89d9bfec4520188d168662e7832398ce69b9` | PASS |

`GET repos/<repo>/commits/develop` returned HTTP 422 for UnityDots, UIToolkit, hosting-platform and StudioHub because no `develop` branch exists. The lead explicitly approved grading their default integration branch, `main`, as an exception rather than a failure. Branch exception approval is recorded in orchestration message `msg_e34c1ac5714a`.

## Current-head workflow runs

All listed runs concluded `success`. Public-repository attempt numbers and UTC creation/update fields are in the JSON. Private-repository workflow evidence is limited to repository, workflow name, run ID, SHA and conclusion; no private log text or file contents are included, and attempt/timestamp fields are deliberately omitted for those repositories.

| Repository | Workflow | Run ID | Conclusion |
| --- | --- | --- | --- |
| rpg-mmo-server | CD — Build & Deploy | [52065007091](https://github.com/Cuvara/rpg-mmo-server/actions/runs/52065007091) | success |
| rpg-mmo-server | CI — Backend | [52065007208](https://github.com/Cuvara/rpg-mmo-server/actions/runs/52065007208) | success |
| Netcode | CI | [51793277874](https://github.com/Cuvara/Netcode/actions/runs/51793277874) | success |
| Netcode | Release reminder | [51793277790](https://github.com/Cuvara/Netcode/actions/runs/51793277790) | success |
| UnityDots | CI | [51795350708](https://github.com/Cuvara/UnityDots/actions/runs/51795350708) | success |
| UnityDots | Release reminder | [51795350691](https://github.com/Cuvara/UnityDots/actions/runs/51795350691) | success |
| UIToolkit | CI | [51831123078](https://github.com/Cuvara/UIToolkit/actions/runs/51831123078) | success, attempt 2 |
| UIToolkit | Release reminder | [51831123011](https://github.com/Cuvara/UIToolkit/actions/runs/51831123011) | success |
| UIToolkit | Source generator | [51831122964](https://github.com/Cuvara/UIToolkit/actions/runs/51831122964) | success |
| hosting-platform | Agent evals | 51990383044 | success |
| hosting-platform | API contract | 51990382983 | success |
| hosting-platform | MCP server | 51990383007 | success |
| hosting-platform | sdk-contract | 51990382977 | success |
| hosting-platform | sdk | 51990382970 | success |
| StudioHub | CI | 52058943961 | success |
| IndieRPGMMOAdventure | CI / Validate & Test | [52119256199](https://github.com/Cuvara/IndieRPGMMOAdventure/actions/runs/52119256199) | success, attempt 1 |

## Workflow selection and exclusions

Workflow definitions were read using `gh api repos/<repo>/contents/.github/workflows?ref=<head-sha>` and individual content API reads. Actual files at the graded SHA determine the inventory, rather than obsolete entries in the Actions workflow registry. Branch-push workflows are selected, including release reminders and the server's automatic CD workflow. Dispatch-only build/release workflows are excluded and were not started.

The seven repositories have 58 workflow definitions: 24 admit a push to the graded branch; 16 have successful current-head runs and eight have no run because their path filters exclude the changes. The server's full head-commit file list was paginated: 313 changed files, zero matching files for each of its four filtered workflows. The client head has 13 changed files, zero matching files for each of its two filtered workflows. The private repository's two filtered workflows were inspected without recording their definitions or changed filenames. Path-filter exclusions are marked `NOT_TRIGGERED_PATH_FILTER` in JSON with a null run ID and null conclusion; they are not successful runs.

| Repository | Excluded by current-head path filters |
| --- | --- |
| rpg-mmo-server | CI — GameServer .NET; Publish images; SGL identity; Shared.GameLogic release reminder |
| hosting-platform | Agent skills; SGL scan image |
| IndieRPGMMOAdventure | Package pins; Guard — unity-build-workflows pin |

Other workflows do not admit a branch push to the graded branch:

- rpg-mmo-server: Go module (reusable); arm64 images (PR/manual); Dev backup rehearsal (manual); Cleanup — Stale merged branches (scheduled/manual); Host-down probe (scheduled/manual); Nightly remote smoke (scheduled/manual); Publish Shared.GameLogic UPM Package (main only); Restore rehearsal (PR/scheduled/manual); SGL release — tell the client, Release sgl-template asset and Verify Shared.GameLogic tag (tag/manual).
- Netcode: Release and Sync main to the released tag (tag-triggered; the latter also supports manual dispatch). The obsolete Unity Build registry entry has no workflow file at the graded head and is not part of the inventory.
- UnityDots: Release (tag-triggered).
- UIToolkit: Release (tag-triggered); Version Bump (manual).
- hosting-platform: Agent evals (live); MCP publish.
- StudioHub: Billing sandbox.
- IndieRPGMMOAdventure: CI / Validate & Test (docs), UXML Codegen Drift (PR/manual); Shared.GameLogic pin (PR/scheduled/manual); Cleanup — Stale merged branches (scheduled/manual); Template Init — Rename project (main/manual). Dispatch-only workflows skipped: Build / Development, Build / Release, Release / Android, Release / WebGL, Release / Windows, Release / Linux, Content / Build and Publish, GameCI Baseline Unity Personal, Generate Docker License and License Check.

## Failure and rerun history

UIToolkit CI run `51831123078` already had exactly two attempts when inspected. Attempt 1 failed on 2026-12-25; attempt 2 succeeded on the same SHA. The failing test was `PrototypeRunnerTests.AfterDelayTriggerFiresOnItsOwn`, with the decisive assertion `after-delay -> navigate-to; Expected: "Menu"; But was: "Timer"`. The first attempt's summary was `total=930 passed=925 failed=1 errors=0 inconclusive=4 skipped=0`. This is consistent with a timing flake, and the existing successful rerun is recorded rather than requesting another attempt. Both attempts' raw run fields are preserved in JSON. This worker requested **0 reruns**; no current selected run is failed.

## Client XML evidence and verification

The required question `A-CI: six repos done, need client develop SHA` was sent as orchestration message `msg_e22bf2e2f2d2`. After the requested hold, the leads approved SHA `17be89d9bfec4520188d168662e7832398ce69b9` in messages `msg_28b9a4d920ee` and `msg_6f935ffbf764`. Re-reading `commits/develop` returned that exact SHA: no newer head was substituted. Push CI `52119256199` was already complete and successful; no watch or rerun was needed. This is the develop push run, not PR run `52117368895`.

Artifact `unity-tests-All` (artifact ID `17980596849`) from run `52119256199` was downloaded using `gh run download` into a newly created, asserted-empty temporary directory outside the repository. Both XML files were parsed and their root element was verified as `test-run`:

| Mode | XML file | Total | Passed | Failed | Skipped |
| --- | --- | ---: | ---: | ---: | ---: |
| EditMode | editmode-results.xml | 3986 | 3985 | 0 | 1 |
| PlayMode | playmode-results.xml | 562 | 556 | 0 | 0 |

Counts are literal root attributes; PlayMode's total minus passed is not labeled skipped because its root reports skipped=0. Both failed=0 checks PASS (2/2). Client run UTC created/updated times are `2026-12-27T13:59:14Z` / `2026-12-27T14:15:00Z`.

Final evidence verification: JSON parse **PASS, 1/1 files**; repository verdicts **PASS, 7/7**; successful current-head workflow runs **16/16**; path-filter exclusions **8**, verified separately from successful runs. No failed selected current-head run remained. `git diff --check` completed with zero errors (the two evidence files are new/untracked, so JSON parsing and direct content review provide their substantive verification).

Out-of-scope finding, reported to the lead: dispatch-only Build / Development run `52119327529` on the client SHA concluded failure; run `52119321551` was in progress when queried. Those fresh build legs need separate review and are excluded from this push-CI verdict. No build log text was collected for this finding.

No test suite was run: **NOT_RUN**, per the dispatch instruction to collect CI evidence only. Local verification is limited to parsing the JSON evidence. Device, VM, frame-time and soak legs are outside this subtask. No commit, stage, stash, push, merge or workflow dispatch was performed.
