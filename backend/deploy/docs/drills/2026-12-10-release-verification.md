# Release drill 2026-12-10 (J3): pin verification and client-pin rollback rehearsal

Part of the J3 release drill of `backend/docs/RELEASE-RUNBOOK.md`. This file covers the
read-only verification of §2 rows 1-3 against the release train the client pins today, the
unreleased-change check, and the §3 "Client pins" rollback rehearsal. The server image
release and rollback evidence is in `2026-12-10-release-rollback.md`.

Nothing was tagged, published or merged. All commands ran on 2026-12-10 between ~13:00Z and
~13:25Z. Result codes: PASS, FAIL, NOT_AVAILABLE, HUMAN_REQUIRED, NOT_DRILLED.

## 1. What the client pins (read from `origin/develop`)

```
git -C <client> fetch origin
git show origin/develop:Packages/manifest.json
git show origin/develop:Packages/packages-lock.json
```

Client `origin/develop` = `33d1441` (merge of PR #188, 2026-12-09). The user's client
checkout was not switched, stashed or modified: `git status --porcelain` was
` M Packages/com.gdk.core` before and after.

| Component | Repo | Pin (manifest) | Tag commit (peeled) | Lock hash | Package version at tag | Develop ahead of tag |
|---|---|---|---|---|---|---|
| Shared.GameLogic | `rpg-mmo-server` | `sgl-v0.10.0` | `eea53a7bde6d8b1fbe11f740ed1de73c9c645d92` | `eea53a7bde6d8b1fbe11f740ed1de73c9c645d92` | 0.10.0 | 32 commits, 0 in `Shared.GameLogic/` |
| Netcode | `Netcode` | `v0.53.0` | `07b50e313b7b9f5855176bfa7f2b0e73ba014e74` | `07b50e313b7b9f5855176bfa7f2b0e73ba014e74` | 0.53.0 | 0 (`identical`) |
| UnityDots | `UnityDots` | `v0.35.0` | `1807fae6746dae131d3ec075378f224e1f494024` | `1807fae6746dae131d3ec075378f224e1f494024` | 0.35.0 | no `develop` branch; `main` == tag |
| UIToolkit | `UIToolkit` | `v0.10.0` | `687a36b8756bdc9a396cf624f6a1bfc2864e9901` (lightweight tag, no `^{}`) | `687a36b8756bdc9a396cf624f6a1bfc2864e9901` | 0.10.0 | no `develop` branch; `main` == tag |

Each tag commit came from `git ls-remote https://github.com/Cuvara/<repo>.git 'refs/tags/<tag>*'`.
Package version came from `gh api repos/Cuvara/<repo>/contents/<path>?ref=<tag>` (raw). The
ahead counts came from `gh api repos/Cuvara/<repo>/compare/<tag>...<branch>`.

Previous published tags (used by the rehearsal in §4):

| Component | Previous tag | Commit |
|---|---|---|
| SGL | `sgl-v0.9.0` | `f576b723801d45ec0e05bcf1a9a12af954d47a3b` |
| Netcode | `v0.52.0` | `9394114fedaa356d8ba6ffb608633182c9d2fab7` |
| UnityDots | `v0.34.0` | `8849a1223c2bbb4629cc7c13867e85a2d8328882` |
| UIToolkit | `v0.9.0` | `05a3ec39406feefe23a8a6c0457eb5a4a91058a7` |

## 2. §2 rows, per component

| Row | Check | SGL `sgl-v0.10.0` | Netcode `v0.53.0` | UnityDots `v0.35.0` | UIToolkit `v0.10.0` |
|---|---|---|---|---|---|
| Tag SHA | `git ls-remote` peeled | PASS `eea53a7` | PASS `07b50e3` | PASS `1807fae` | PASS `687a36b` |
| package.json | `version` == tag | PASS `0.10.0` | PASS `0.53.0` | PASS `0.35.0` | PASS `0.10.0` |
| CHANGELOG heading | `## [X.Y.Z]` at tag | **FAIL**: no `## [0.10.0]` heading; the content sits under `## [Unreleased]` ("Package version 0.10.0") | PASS `## [0.53.0] - 2026-12-09` | PASS `## [0.35.0] - 2026-12-01` | PASS `## [0.10.0] - 2026-11-30` |
| Workflow | run on the tag | PASS `Verify Shared.GameLogic tag` run 48287105423 success (only step: "The tag and the package must say the same version"); `SGL identity` 48287105337 and `SGL release — tell the client` 48287104999 also success | PASS `Release` run 48211429366 success; `Sync main to the released tag` 48211429422 success | PASS `Release` run 46578644645 success | PASS `Release` run 46403253223 success |
| GitHub Release | `gh release view <tag>` | n/a: `release not found` (the SGL flow has no GitHub Release) | PASS published 2026-12-09T02:14:33Z; notes equal the CHANGELOG section | PASS published 2026-12-01T04:50:45Z; notes equal the section | PASS published 2026-11-30T10:47:27Z; notes equal the section |
| Registry version | `npm view @cuvara/<pkg> version --registry=https://npm.pkg.github.com` | n/a (not an npm package) | NOT_AVAILABLE: `E401 authentication token not provided` | NOT_AVAILABLE: same E401 | not published to npm |
| Client manifest | pin is the tag | PASS | PASS | PASS | PASS |
| Client lock hash | equals tag commit | PASS | PASS | PASS | PASS |

Notes on the table:

- The "non-empty summary" the runbook expects from `verify-sgl-tag.yml` cannot be read back:
  the summary goes to `$GITHUB_STEP_SUMMARY`, which neither `gh run view --log` nor the API
  returns. The run is green and the workflow's only check is tag == `package.json`.
- Release notes equality was compared by script (CHANGELOG section at the tag vs release
  body, trailing whitespace trimmed): EQUAL for all three packages.
- Row 3 "Resolution" (Unity batch EditMode tests, `-testCategory "!LiveBackend"`):
  **HUMAN_REQUIRED**. Unity was not run in this drill. The PR CI run in §4 is the only Unity
  evidence here and it ran on the rolled-back pins, not on the current ones.

## 3. Unreleased-change check

| Component | Evidence | Result |
|---|---|---|
| SGL | `git diff sgl-v0.10.0 origin/develop -- backend/gameserver-dotnet/Shared.GameLogic` = 0 lines. `sgl-v0.10.0` is an ancestor of `origin/develop` | No unreleased change |
| Netcode | `compare v0.53.0...develop` = `identical`, 0 ahead | No unreleased change |
| UnityDots | `compare v0.35.0...main` = `identical` | No unreleased change |
| UIToolkit | `compare v0.10.0...main` = `identical` | No unreleased change |

Decision: nothing is unreleased, so **no tag was pushed, nothing was published, and no bump PR
was opened**. A fresh tag push and `npm publish` are NOT_DRILLED for this reason (and they are
human-gated and irreversible).

Findings against the runbook:

1. **SGL tag is not on `main`.** `sgl-v0.10.0` is NOT an ancestor of `origin/main`
   (`4a32522`, "ci: fail loudly when an sgl tag and its package disagree (#362)"; `main` is 1
   commit ahead and 1131 behind the tag). Step 1 item 2 says `publish-shared-gamelogic.yml`
   runs on `main`. The tag exists on a `develop` commit, so the real path is different. The
   runbook must say where the tag is cut from.
2. **`verify-sgl-tag.yml` does not check the CHANGELOG.** `sgl-v0.10.0` shipped with no
   `## [0.10.0]` heading and the run is green. The §2 CHANGELOG row catches it only when
   someone runs it.
3. **Netcode `main` is stale.** `main` = `88278a6` (sync to `v0.48.0`); the tag is 73 commits
   past it. Branch `sync-main/v0.53.0` exists, but no sync PR was found for the releases after
   `v0.48.0` (`gh pr list --search "sync main"`: newest is #201 for v0.48.0). The Netcode
   default branch is `develop`, so this does not change the pin, but `main` does not describe
   the release.
4. **Tag types differ.** Netcode, UnityDots and SGL tags are annotated (peeled SHA differs
   from the tag object); UIToolkit tags are lightweight. The §2 command `git ls-remote
   refs/tags/vX.Y.Z` returns the tag object for annotated tags, so use `^{}`.

## 4. Client-pin rollback rehearsal (§3 "Client pins")

Isolation: fresh clone outside the workspace (`git clone --filter=blob:none --no-checkout`,
sparse checkout of the two `Packages/` files, submodules not initialised, `GIT_LFS_SKIP_SMUDGE=1`),
branch `drill/j3-pin-rollback` from `origin/develop` `33d1441`.

Steps and results:

1. Re-pinned the previous tags in `Packages/manifest.json` and `Packages/packages-lock.json`
   (4 `version` strings in each file, 4 `hash` values in the lock): PASS. `git diff --stat`:
   2 files, 12 insertions, 12 deletions. Both files parse as JSON.
2. Confirmed each new hash against the remote, PASS for all four:
   ```
   git ls-remote https://github.com/Cuvara/UnityDots.git refs/tags/v0.34.0^{}      8849a1223c28...
   git ls-remote https://github.com/Cuvara/Netcode.git   'refs/tags/v0.52.0^{}'    9394114fedaa...
   git ls-remote https://github.com/Cuvara/UIToolkit.git refs/tags/v0.9.0         05a3ec39406f...
   git ls-remote https://github.com/Cuvara/rpg-mmo-server.git 'refs/tags/sgl-v0.9.0^{}'  f576b723801d...
   ```
3. Scope change, owner-approved: the plan objective said "no push, no PR". The owner
   approved a push and a draft PR for this rehearsal, relayed by the run lead in the
   implementation spec. The PR was never merged (step 5). Committed `a6efb78`, pushed, opened draft PR
   https://github.com/Cuvara/IndieRPGMMOAdventure/pull/191
   "drill(j3): pin rollback rehearsal - DO NOT MERGE".
4. PR CI, run https://github.com/Cuvara/IndieRPGMMOAdventure/actions/runs/48552833634
   (`CI / Validate & Test`, 13:07:38Z-13:16:50Z) **conclusion: failure**. This is a finding,
   not a drill failure:

   | Check | Result |
   |---|---|
   | Manifest and lock pin the same versions | pass |
   | manifest and lock agree, and the tag is real | pass |
   | Check generated UXML bindings | pass |
   | CI / Validate Unity Project, Validate Unity License, Select Environment, Resolve Build Config | pass |
   | **Imported DOTS Sample matches the netcode pin** | **fail**: "the DOTS Sample was copied from com.cuvara.netcode v0.53.0 but the lock pins v0.52.0. Copy Samples~/DOTSSample from v0.52.0 over Assets/Samples/Netcode/DOTS Sample ..." |
   | **CI / Unity Tests / All** | **fail** (8m10s): script compilation errors, see below |
   | CI / Quality Gate, CI / Final Report | fail (follow from Unity Tests) |

   Compile errors on the rolled-back pins (first seen, repeated per assembly):
   - `Assets/Scripts/DI/ClientRootInstaller.cs(58,17)`: `'NetworkSettings' does not contain a definition for 'SglId'`
   - `Assets/Scripts/DI/SessionFailureMapper.cs(47,68)`: `'NetworkException' does not contain a definition for 'IsSglVersionMismatch'`; also `ClientSglId`, `ServerSglId` (lines 73, 74)
   - `Assets/Samples/Cuvara DOTS/0.35.0/Phase B Showcase/Lifecycle/LifecycleEventsAndMinimapShowcase.cs(534,72)`: `'DotsViewBootstrap' does not contain a definition for 'GetOverlayBuffer'`

5. Closed the PR WITHOUT merging (`gh pr close 191 --delete-branch`): state CLOSED, not merged,
   remote branch gone (`git ls-remote ... refs/heads/drill/j3-pin-rollback` = 0 lines).
   Temp clone deleted.

Conclusion for the runbook: **re-pinning the previous tags in `manifest.json` and
`packages-lock.json` is not a sufficient rollback.** The pin files resolve (hashes confirmed),
but the client does not compile on the previous pins because:

- the imported DOTS Sample copy under `Assets/Samples/` and its `.sample-source` stamp must be
  re-copied from the previous Netcode/DOTS tag (a CI check enforces it), and
- client source that uses an API added after the previous tag (here `NetworkSettings.SglId`,
  the SGL-id mismatch members of `NetworkException`, and `DotsViewBootstrap.GetOverlayBuffer`)
  must be reverted too.

In practice the rollback is `git revert` of the client commit(s) that moved the pins and
adopted the new API, not a hand re-pin. Not re-drilled: a revert-based rollback against a real
merge commit (it would need a merge to `develop`, a human gate).

## 5. State left behind

| Item | State |
|---|---|
| Tags / releases / npm | none created or published |
| Client PR #191 | closed, not merged; remote branch deleted |
| Temp clone | deleted |
| User client checkout `IndieRPGMMOAdventure` | `git status --porcelain` = ` M Packages/com.gdk.core` (baseline), branch `feat/buildconfig/cloud-test-sgl-id` unchanged |
| Secrets | none recorded |

See also: [`2026-12-10-release-rollback.md`](2026-12-10-release-rollback.md) (server image release and rollback on the cloud test VM) and `backend/docs/RELEASE-RUNBOOK.md` (status DRILLED 2026-12-10).
