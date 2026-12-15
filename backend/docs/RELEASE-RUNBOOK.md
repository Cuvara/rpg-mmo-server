# Release runbook — cross-repo release order, verification and rollback

**Scope.** One release spans five repositories that are coupled by tags, not by a shared
build: `rpg-mmo-server` (Shared.GameLogic, gateway, game server), `Netcode`, `UnityDots`,
`IndieRPGMMOAdventure` (the Unity client) and `rpg-factory` (testlab and checks). This file
is the order to do things in, what to read back after each step, and how to undo each one.

**Status: DRILLED 2026-12-10 and 2026-12-16 (partly).** Written 2026-10-24 from audit A4 OE-05,
drilled on 2026-12-10 (release drill J3) and again on 2026-12-16 (migration release drill and client
revert dry run). Evidence for 2026-12-16:
[`deploy/docs/drills/2026-12-16-migration-release.md`](../deploy/docs/drills/2026-12-16-migration-release.md)
(a release that carries a migration, rollback to the previous image against the newer schema,
roll-forward) and
[`deploy/docs/drills/2026-12-16-client-revert-rollback.md`](../deploy/docs/drills/2026-12-16-client-revert-rollback.md)
(client revert dry run in an isolated clone). Evidence for 2026-12-10:
[`deploy/docs/drills/2026-12-10-release-rollback.md`](../deploy/docs/drills/2026-12-10-release-rollback.md)
(server image release, rollback and roll-forward on the cloud test VM) and
[`deploy/docs/drills/2026-12-10-release-verification.md`](../deploy/docs/drills/2026-12-10-release-verification.md)
(§2 read-backs against the published tags, client-pin rollback rehearsal). The drill found
several steps wrong; they are fixed below.

**Drilled:** the §2 read-backs for steps 1-3 against the pinned tags; server image release
(224 s), rollback (4.5 s) and roll-forward (4.3 s) on the manual VM stack, each followed by a
passing remote smoke (TLS + sealed); the previous image running against the current schema; a
client-pin rollback rehearsal.

**Drilled 2026-12-16 (migration release drill):** on the manual VM stack, a drill-only additive
migration `005_drill_additive` (nullable column plus a new table) was released (game-state schema
4 to 5, gateway and game server rebuilt as drill tags), the stack was rolled back to the `prev-`
images against schema 5, then rolled forward. Each of the three states passed a sealed smoke
(10 passed, 0 failed, 0 skipped; with the baseline smoke 40/0/0 over four runs). The previous
image saved a `player_states` row and reloaded it at the same position. Swap times (`up
--no-build`): release 5.0 s, rollback 5.0 s, roll-forward 4.9 s. The VM was restored (schema back
to 4, original `.env` and image IDs) and the hold cleared. Record:
[migration release drill](../deploy/docs/drills/2026-12-16-migration-release.md) §2, §3. The
migration rule that this proves is in §3 "Migration rule: expand, then contract".

**Drilled 2026-12-16 (client revert dry run, isolated clone):** `git revert` of the latest client
pin-bump commit (SGL `sgl-v0.10.0` back to `sgl-v0.9.0`) applied cleanly, and the three embedded
`02-package-pins.yml` checks passed on the reverted tree. Unity compile, EditMode tests and CI are
NOT_RUN. Record: [client revert dry run](../deploy/docs/drills/2026-12-16-client-revert-rollback.md).

**Not drilled (human-gated, or no qualifying change):**

- A fresh `sgl-v*` / `v*` tag push, `npm publish`, the GitHub Release cut and the client
  pin-bump PR. No component had unreleased changes on 2026-12-10, so none qualified for a
  release; owner approval was available, but no component qualified, so nothing was tagged. A published version cannot be
  withdrawn.
- Unity batch resolution of the pins (§2 step 3 "Resolution") and a client build.
- A revert-based client rollback against a real merge commit (needs a merge to `develop`). The
  2026-12-16 dry run reverted a real pin-bump commit in an isolated clone but did not compile it:
  Unity compile, EditMode tests, CI and a player build are NOT_RUN, and a revert of Netcode/DOTS
  API adoption is not drilled (owner step in the client revert record).
- The §2 row 4 "Live state" after each step: it was read once, at the final roll-forward state
  (rollback doc §3.7), and `/status` publishes neither `revision` nor the protocol version.
- A migration release through the registry or CD stack, a Nakama migration change, and a
  migration whose old-image behaviour matters beyond the drill's additive `005` (character
  economy under an old image, migration 003 reconciliation). The 2026-12-16 drill covers only a
  throwaway additive migration on locally built images on the manual stack.
- A server image from `publish-images.yml` pinned by registry digest, and `cd.yml` on `rpg-tc`.

**Rules that apply to every step**

- Verify by reading remote and live state, not exit codes (`TEAM.md`, `MEASUREMENT.md`). After
  a push, `git ls-remote`. After a deploy, read the revision label or `/status` off the running
  thing.
- A tag push to `Netcode` or `UnityDots` publishes to GitHub Packages (npm). **A published
  version cannot be withdrawn, only superseded.** Do not push a `v*` tag to try something.
- Tags, releases and merges are human gates. Agents prepare "ready to tag"; a person pushes.
- Never skip a step by trusting a green run. Read the counters (`Verify test counters`).

---

## 1. Release order

```
1. SGL tag            rpg-mmo-server   sgl-vX.Y.Z
2. Netcode tag        Netcode          vX.Y.Z   (only if its code or the wire changed)
   UnityDots tag      UnityDots        vX.Y.Z   (only if its code changed)
3. Client pins        IndieRPGMMOAdventure   manifest.json + packages-lock.json, one PR
4. Server image       rpg-mmo-server   ghcr.io/cuvara/{gateway,gameserver-dotnet}:<short-sha>
```

Why this order:

- The client resolves SGL, Netcode and UnityDots **by git tag**. A pin to a tag that does not
  exist is a broken client build, so tags come before pins.
- SGL is first because Netcode's and the client's tests replay golden vectors from the
  *pinned* SGL; an unreleased SGL change is one the client can never receive, while every
  build stays green (`sgl-release-reminder.yml`).
- The server image is last in this list only because the client pin PR is the human
  checkpoint. **When the wire protocol version changes, the server image must be deployable
  before clients that need it ship.** The server accepts a window
  `MinSupportedProtocolVersion <= v <= ProtocolVersion` (`gameserver-dotnet/docs/API.md`), so
  deploy the server first, then release the client. Protocol bumps follow the
  `wire-contract` skill, which owns that ordering. This runbook does not replace it.
- `rpg-factory` has no release workflow and no deployable. It is not a step; update its
  testlab checks in the same window if a threshold or scenario depends on the release.

### Step 1 — Shared.GameLogic tag (`sgl-vX.Y.Z`)

1. Bump `version` in `backend/gameserver-dotnet/Shared.GameLogic/package.json` and add the
   matching `CHANGELOG.md` heading in the same PR.
2. Merge to `develop`. `publish-shared-gamelogic.yml` triggers **only on a push to `main` or
   by `workflow_dispatch`**; merging to `develop` creates no tag. It **derives the tag from
   `package.json`, and skips silently if the tag already exists.** A change without a version
   bump publishes nothing and the run is green. Drill finding: `sgl-v0.10.0` is an annotated tag
   that was **pushed by hand** (tagger `dyCuong03`) on a `develop` commit. It is **not** an
   ancestor of `origin/main` (`main` is 1131 commits behind it), and the workflow's last run is
   2026-09-20. So the tag is not cut by the workflow in practice.
   **Release path (owner decision 2026-12-10): tag on `develop`.** After the bump PR merges,
   push an annotated tag on that merge commit of `develop`:
   `git tag -a sgl-vX.Y.Z <develop-merge-sha> -m "Shared.GameLogic X.Y.Z"` then
   `git push origin sgl-vX.Y.Z`. The version must equal `package.json`, and the commit must
   contain the matching `## [X.Y.Z]` CHANGELOG heading. `main` is not part of the SGL release
   path and `publish-shared-gamelogic.yml` is not used to cut the tag. Never move, delete or
   force-push an `sgl-v*` tag (verification doc §3, finding 1).
3. `verify-sgl-tag.yml` runs on every `sgl-v*` tag. `sgl-notify-client.yml` then tells the
   client repo; it bumps nothing.

### Step 2 — Netcode / UnityDots tag (`vX.Y.Z`)

1. `package.json` `version`, the `CHANGELOG.md` `## [X.Y.Z]` heading and the tag must agree.
2. Push `vX.Y.Z`. `release.yml` rejects a mismatch between `package.json` and the tag, cuts
   the GitHub Release from the changelog section, and runs `npm publish` to GitHub Packages.
   **Irreversible.** Check CI test-count floors on the exact commit first.
3. Note that `release-reminder.yml` warns about unreleased commits. Netcode at the A4 baseline
   had two commits on `develop` after `v0.48.0`: those are not in the pin the client resolves.
4. Open item: Netcode `origin/main` is stale at `88278a6` (sync to `v0.48.0`); the tag `v0.53.0`
   is 73 commits past it and no sync PR exists after `v0.48.0`. The default branch is
   `develop`, so the pin is unaffected, but `main` does not describe the release.

### Step 3 — Client pins

One PR in `IndieRPGMMOAdventure` moves `Packages/manifest.json` **and**
`Packages/packages-lock.json` together. They are two files that must change as a pair.
The imported DOTS Sample copy under `Assets/Samples/` (and its `.sample-source` stamp) moves
with the Netcode pin; CI fails with "Imported DOTS Sample matches the netcode pin" otherwise.
Pin by tag (`#vX.Y.Z`, `#sgl-vX.Y.Z`), never by branch. The `pin-bump` skill drives this.
Reusable-workflow refs (`unity-build-workflows`) are pinned by `@vN`; A4 found `@main` refs
too, which are mutable. Do not add new ones.

### Step 4 — Server image

`publish-images.yml` builds and pushes both images on a push to `develop`
(`:<short-sha>`, `:develop`), on a `core-baseline-*` tag (`:<short-sha>`, `:<tag>`), or by
`workflow_dispatch` for any ref. `cd.yml` deploys the CD stack (`rpg-tc` on the cloud test VM).
The manual VM stack (`rpg-mmo-meta`) is not deployed by `cd.yml`: it builds its images locally
with `stack.sh` (see §3 for what that means for rollback). The server has **no** `release.yml`:
a server release is a commit, identified by the image revision label.

---

## 2. Verification per step

Run these after the step, before starting the next. "Read back" means from the remote or the
running system.

| Step | Check | Command / source | Pass means |
|---|---|---|---|
| 1 SGL | Tag SHA | `git ls-remote origin 'refs/tags/sgl-vX.Y.Z^{}'` (annotated tag: without `^{}` it prints the tag object) and `git rev-parse sgl-vX.Y.Z^{commit}` | Peeled commit is the intended release commit (on `develop`, see Step 1). DRILLED |
| 1 SGL | package.json | `git show sgl-vX.Y.Z:backend/gameserver-dotnet/Shared.GameLogic/package.json` | `version` equals the tag minus `sgl-v` |
| 1 SGL | CHANGELOG heading | `git show sgl-vX.Y.Z:backend/gameserver-dotnet/Shared.GameLogic/CHANGELOG.md` | A `## [X.Y.Z]` heading exists with content. DRILLED: `sgl-v0.10.0` FAILS this (content sits under `## [Unreleased]`) and `verify-sgl-tag.yml` does not check it, so run this row by hand |
| 1 SGL | Workflow | `verify-sgl-tag.yml` run on the tag | Green. The summary goes to `$GITHUB_STEP_SUMMARY` and cannot be read back with `gh`; the workflow's only check is tag == `package.json` |
| 2 package | Tag SHA | `git ls-remote origin 'refs/tags/vX.Y.Z*'` (Netcode, UnityDots: annotated, read the `^{}` line; UIToolkit: lightweight tag) | Peeled commit equals the audited commit; **not** `develop` HEAD unless intended |
| 2 package | package.json | `git show vX.Y.Z:package.json` | `version` is `X.Y.Z` |
| 2 package | CHANGELOG heading | `git show vX.Y.Z:CHANGELOG.md` | `## [X.Y.Z]` heading present |
| 2 package | Registry version | `npm view @cuvara/<dots|netcode> version --registry=https://npm.pkg.github.com` (needs a read token; the scoped name is a publish-only rewrite in `release.yml`) or the repo's Packages page | Lists `X.Y.Z`. Drill: `E401` without a token, so NOT_AVAILABLE |
| 2 package | GitHub Release | `gh release view vX.Y.Z` | Notes equal the changelog section |
| 3 client | Manifest | `git show <client-sha>:Packages/manifest.json` | Pins are the new tags |
| 3 client | Lock hash | `git show <client-sha>:Packages/packages-lock.json` | Each `hash` equals the tag's commit SHA from steps 1-2 |
| 3 client | Resolution | Unity batch EditMode tests (`-testCategory "!LiveBackend"`) | Counters show tests ran; golden vectors replay the new SGL. UNDRILLED (needs Unity; human-gated) |
| 4 image | Revision label | `docker inspect --format '{{ index .Config.Labels "org.opencontainers.image.revision" }}' ghcr.io/cuvara/gameserver-dotnet:<short-sha>` | Equals the release commit. On the manual stack build with `STACK_GIT_REVISION=<sha>`, otherwise the label is `unknown` |
| 4 image | Identity of the running (previous) image | Registry images: `docker inspect --format '{{index .RepoDigests 0}}'` for **both** images. Locally built images (manual stack): `RepoDigests` is empty or only its own image ID, not a registry digest, so record `docker inspect -f '{{.Image}}' rpg-gateway rpg-gameserver` (image IDs) and tag them `prev-<sha>` **before** deploy | Needed for rollback (§3) |
| 4 deploy | Live state | `curl -s localhost:<metrics-port>/status` on the running server (`tick_rate`, `map_id`, `sgl.version`, `ok`) **plus** the revision label from `docker inspect` of each running container; the environment's deploy verification step in `cd.yml`. `/status` has no `revision` or protocol field: the protocol version is the `WireProtocol.ProtocolVersion` constant of the released commit | `ok true`, expected `tick_rate`, label equals the release commit. DRILLED once, at the final state only (rollback doc §3.7) |

Rows 1-3 (except Resolution and the npm registry) and row 4 on the VM stack were run on
2026-12-10 against the current pins; see the verification doc §2 and the rollback doc §3. The row 4
"Live state" read was taken once, after the drill, at the final roll-forward state (revision
`7f3ded9`, `tick_rate` 60 on `rpg-gameserver` and `rpg-gameserver-map02`; rollback doc §3.7), not
after each step.
After a recreate, `./stack.sh health` can read a stale `servers:map:<map>` registry entry for
up to 15 s (heartbeat TTL); also compare `HGET servers:id:gs-dotnet-map_01 identity_key` before
and after, or rely on the smoke run (rollback doc §4 item 6).

If a check reads "no output", treat it as a failure until shown otherwise.

---

## 3. Rollback per component

| Component | Rollback | Notes |
|---|---|---|
| **Server image** (gateway, game server) | **Registry images (CD stack):** redeploy the previous registry digest; documented paths in `deploy/docs/CICD.md` §7 (re-run the last good CD run; dispatch an older ref). **Manual VM stack (`rpg-mmo-meta`, local builds):** before the release, tag the image ID of the **running container**, not `:dev` (`docker tag "$(docker inspect -f '{{.Image}}' rpg-gateway)" rpg-mmo/gateway:prev-<old-sha>`, same for `rpg-gameserver` and `rpg-mmo/gameserver-dotnet`), check the revision label of each `prev-` tag, and release with `STACK_GIT_REVISION=<sha>`. Do not tag `rpg-mmo/*:dev`: `cd.yml` rebuilds `rpg-mmo/*:dev` for the `rpg-tc` stack on the same VM, so `:dev` can point at the `rpg-tc` build, and the rollback would run the wrong commit. To roll back, set `GATEWAY_IMAGE` and `GAMESERVER_IMAGE` **in `.env`** to the `prev-` tags, `export STACK_ADVERTISE_HOST=<vm-public-ip>`, then `./stack.sh up --no-build && ./stack.sh health`. To roll forward, restore the original `.env` and repeat. DRILLED: rollback 4.5 s, roll-forward 4.3 s, smoke green each time | Local builds have **no registry digest**: the "previous digest" is the image ID plus the revision label. On the containerd image store an image that loses its last tag is deleted even while containers run from it, so when CD or `stack.sh up` moves `:dev` the previous build is gone. The manual stack's image is lost on every CD run, not only on release. Tag before the release; if already lost, rebuild the old commit (byte-identical binaries proven only with a warm build cache). `GATEWAY_IMAGE=... ./stack.sh up` on the command line is **silently overridden by `.env`** (the names are not in `STACK_OVERRIDABLE`; follow-up: add them in `stack.sh`). The CICD.md §7 raw `docker compose up -d` drops the TLS overlay and `LOCAL_ADVERTISE_HOST` on the manual stack; do not use it there. `git checkout <old-sha>` + `./stack.sh up` (RUNBOOK-CLOUD-VM §9) works but rebuilds for minutes; keep it for a rollback that needs an old compose file. A release stops Nakama for the whole image build (3.7 min measured): plan the window. Evidence: rollback doc §3.4, §3.5, §4. |
| **Client pins** | **Not "re-pin two files".** `git revert` the client commit(s) that moved the pins, **including the imported DOTS Sample copy** under `Assets/Samples/` and any client code that adopted APIs added after the previous tag, then rebuild the client | DRILLED (rehearsal): re-pinning only `manifest.json` and `packages-lock.json` resolves (`git ls-remote` confirms all four hashes) but fails CI. Draft PR Cuvara/IndieRPGMMOAdventure#191, run 48552833634: `Imported DOTS Sample matches the netcode pin` and compile errors (`NetworkSettings.SglId`, `NetworkException.IsSglVersionMismatch`, `DotsViewBootstrap.GetOverlayBuffer`). A revert against a real merge commit is not drilled. A shipped client build cannot be recalled; rollback is the next build. Evidence: verification doc §4. DRILLED 2026-12-16 (dry run): `git revert` of the latest pin-bump commit (SGL only) was clean, touched exactly `CHANGELOG.md`, `Packages/manifest.json` and `Packages/packages-lock.json`, and the three `02-package-pins.yml` checks passed (6 pins identical in manifest and lock, 6 refs exist, DOTS Sample matches the Netcode pin). Unity compile and CI are NOT_RUN. A pin-only revert cannot be assumed to restore API adoption or samples introduced in other commits: identify and revert those commits together and require Unity compilation before shipping. Evidence: [client revert dry run](../deploy/docs/drills/2026-12-16-client-revert-rollback.md). |
| **Netcode / UnityDots** | Do **not** try to withdraw. Re-pin clients to the previous tag. Ship a fixed version as a new `vX.Y.Z+1` | npm publish is permanent. |
| **Shared.GameLogic** | Re-pin the client to the previous `sgl-v*` tag and redeploy the previous server image built from it | Server and client must run the same simulation version; roll both or neither. Never delete a published `sgl-v*` tag. |
| **Wire protocol bump** | Roll back the **client** first (it is the side that needs the newer protocol), then the server, so the server window always covers the clients in the field | A server older than a deployed client's protocol refuses that client. Follow `wire-contract`. |
| **Database** | **Migrations are additive-only** (audit A2 rule; stated in `deploy/docs/DATABASE.md` §1 "Adding a migration"). A schema rollback is not an operation: the previous image must run against the newer schema. Do not write a migration the previous image cannot tolerate (no dropped or renamed column, no tightened constraint in the same release). Follow "Migration rule: expand, then contract" below. DRILLED 2026-12-16: the previous image booted against schema 5 (a newer, unknown `schema_migrations` row; since #605 this shows as `schema_ahead` on `/status`, see below), passed the sealed smoke and saved and reloaded a `player_states` row; no existing migration (001-004) is backward incompatible with the image before it (drill §3.3). Earlier, weakly: at version 4 with no migration in the release (rollback doc §2) | The migrator runs one transaction per migration with a `schema_migrations` row (`deploy/docs/DATABASE.md`). Data loss recovery is restore from backup (`deploy/docs/DISASTER-RECOVERY.md`), not "down" migrations. |
| **rpg-factory** | `git revert` on `main` | No deployable. |

Rollback is not complete until the same §2 read-backs confirm the **previous** versions are
the live ones.

### Migration rule: expand, then contract

A rollback runs the previous image against the schema the newer image left behind, so every
migration must be safe for the image before it. Ship schema changes in two releases:

1. **Expand (release N).** Ship only additive changes: a new table, a new nullable column or one
   with a default, a new index. The migration ships with or before the code that uses it, and the
   previous image must tolerate it: it neither reads nor writes the new objects and its existing
   queries keep their meaning. Keep old columns and data populated while both image versions may
   run.
2. **Contract (a later release, N+k).** Drop, rename, tighten (`NOT NULL`, new constraint, type
   change) or remove legacy data only after no image that needs the old shape can still be rolled
   back to. **Never in the same release as the code change that stops using the old shape.** A
   rename is an expand (add the new column, write both), then a contract (drop the old one).
3. **A schema rollback is not a down migration.** Roll back by running the previous image against
   the newer schema. Recover from data loss by restore from backup
   (`deploy/docs/DISASTER-RECOVERY.md`).

How the previous image treats an unknown newer row, as measured on 2026-12-16
([drill](../deploy/docs/drills/2026-12-16-migration-release.md) §3.3): the game server's
embedded migrator found `schema_migrations` version 5 (`005_drill_additive`), which its binary
does not contain, and booted normally; `/status` read `ok=true` and `postgres=connected`, and the
sealed smoke (10 passed, 0 failed, 0 skipped) saved and reloaded a player row. The drill found
that normal boot logged no warning for this case (`PostgresPlayerStore` passed `NullLogger.Instance`
to `MigrateAsync`). Fixed by #605; the drill itself was not re-run, so the 2026-12-16 measurement
above still describes the earlier build.

**What the operator sees during a rollback (#605).** After the game server image is rolled back
to the previous release while the database keeps the newer migration, the game server shows the
condition in four places:

- Boot log, one Warning per unknown migration:
  `database has migration {Version} ({Name}) which this binary does not contain -- running an older build against a newer schema`.
- Boot log, one summary Warning:
  `schema ahead of binary: database at migration {DatabaseVersion}, binary knows up to {BinaryVersion} (unknown: {Unknown}) -- an older image is running on a newer schema (rollback); see RELEASE-RUNBOOK section 3`.
- `/status`: `schema_ahead=true`, with `schema_db_version` greater than `schema_binary_version`.
  All three fields read `false` / `0` / `0` when no game database is configured.
- Prometheus: `gameserver_schema_ahead` = `1` (`0` otherwise; no labels beyond `map_id` and `game`).

This is expected and is not an error while the rollback lasts. It must return to `false` / `0`
after the newer image is redeployed. If it shows on a normal (non-rollback) deploy, the running
image is older than the database: check the deployed image tag. There is no alert rule, because a
rollback is intentional; a dashboard may show the gauge. A quiet log is still not proof that the
schema matches: read `/status` and run the smoke.
Nakama's own migrations (`nakama migrate up`, `migration_info`) are separate and were not
changed by the drill.

Check before merging a migration: it is additive, the previous image's queries still work against
it (run the previous image against the new schema in a drill or CI before release), and any data
the old image can write in the old shape is reconciled before roll-forward (drill §3.3:
migration `003` keeps legacy `xp`, so rows an old image updates in `character_state.xp` need
reconciling with `experience`).

---

## 4. Compatibility matrix — current baseline

Source: release drill J3, 2026-12-10, read from `origin/develop` of each repo and the client
`origin/develop` `33d1441` (verification doc §1). Values are claims about named commits;
**re-derive them** with the §2 commands before relying on them.

| Component | Baseline | Released pin | Tag commit | Lock hash (client `33d1441`) | Notes |
|---|---|---|---|---|---|
| Server | `7f3ded9` (`origin/develop`, running on the VM stack) | n/a (commit-based) | n/a | n/a | No `release.yml`. Images are built from the commit; see §3. |
| Shared.GameLogic | server lineage, 32 commits past the tag, 0 in `Shared.GameLogic/` | `sgl-v0.10.0` | `eea53a7bde6d` | `eea53a7bde6d` | Client lock equals the tag commit. Tag is on `develop`, not on `origin/main`. CHANGELOG has no `## [0.10.0]` heading. |
| Netcode | `develop` = tag | `v0.53.0` | `07b50e313b7b` | `07b50e313b7b` | `develop` identical to the tag. `main` is stale at `88278a6`. |
| UnityDots | `main` = tag | `v0.35.0` | `1807fae6746d` | `1807fae6746d` | No `develop` branch. |
| UIToolkit | `main` = tag | `v0.10.0` | `687a36b8756b` | `687a36b8756b` | Lightweight tag. No `develop` branch. |
| Client | `33d1441` (`develop`, PR #188) | n/a | n/a | n/a | Pins Netcode `v0.53.0`, UnityDots `v0.35.0`, UIToolkit `v0.10.0`, SGL `sgl-v0.10.0`. |
| rpg-factory | not re-derived | n/a | n/a | n/a | No `release.yml`. |

Previous published tags (rollback targets): `sgl-v0.9.0` (`f576b723801d`), Netcode `v0.52.0`
(`9394114fedaa`), UnityDots `v0.34.0` (`8849a1223c28`), UIToolkit `v0.9.0` (`05a3ec39406f`).

Open items (verification doc §3, rollback doc §4):

- `sgl-v0.10.0` CHANGELOG lacks the `## [0.10.0]` heading and `verify-sgl-tag.yml` does not
  check it.
- Netcode `origin/main` is stale at `88278a6`. (`sgl-v0.10.0` not being on `origin/main` is
  expected: SGL is tagged on `develop`, see Step 1.)
- `rpg-factory` and the server lack a release workflow that asserts tag / changelog /
  version parity; the package repos have one.
- Workflow dependencies were pinned inconsistently (`@v7` and `@main`) at A4; not re-checked.
- `stack.sh` `STACK_OVERRIDABLE` does not list `GATEWAY_IMAGE` and `GAMESERVER_IMAGE`.
- `/status` does not publish the running `revision` or the wire protocol version (rollback doc §3.7).
- ~~Normal boot emits no warning when the database holds a migration the binary does not contain~~
  Fixed by #605: normal boot logs the per-version warning and a summary warning, and `/status` and
  `gameserver_schema_ahead` report it (see "Migration rule: expand, then contract"). The 2026-12-16
  migration drill (§3.3) found the gap and was not re-run after the fix.
- The 2026-12-16 migration drill's local image IDs are not registry-pullable digests (manual stack);
  a registry-pinned migration release is not drilled.
- Client revert: Unity compile, EditMode tests and CI on the reverted tree are NOT_RUN (client
  revert dry run, "CI and Unity: NOT_RUN").
- Not drilled: a fresh tag push (see Status). The migration release drill is done (2026-12-16).

## 5. Keeping this file honest

1. Update the matrix in the same change as any pin move, and re-derive it from the §2
   commands, not from this table.
2. A step stops being UNDRILLED only when a named drill ran and its read-backs are recorded.
   The first drill is 2026-12-10, the second 2026-12-16; the "Not drilled" list under Status is
   what remains.
3. If a workflow named here changes its trigger or checks, change this file in that PR.

Related: `READINESS-GATES.md`, `CORE-BASELINE-V1.md` (§6, re-baseline rule),
`deploy/docs/CICD.md` §7, `deploy/docs/DATABASE.md`, `deploy/docs/DISASTER-RECOVERY.md`,
`gameserver-dotnet/docs/API.md` (protocol window), `ARCHITECTURE-DECISIONS.md`.
