# Package compatibility matrix

Canonical record of which versions of `Shared.GameLogic` (SGL), `com.cuvara.netcode`,
`com.cuvara.dots` and `com.cuvara.uitoolkit` are pinned together, per SGL engine contract
version. Each package's `Documentation~/SUPPORT-POLICY.md` links here instead of repeating it.

**As of 2026-12-25.** Refs read for this revision:

| Repo | Ref | Commit |
|------|-----|--------|
| IndieRPGMMOAdventure (client) | `origin/develop` | `3ea529d` |
| rpg-mmo-server | `origin/develop` | `4a2606b8` |
| Netcode | `origin/develop` (= tag `v0.57.1` plus 6 commits) | `10c4407` |
| UnityDots | `origin/main` (= tag `v0.35.1` plus 9 commits) | `a02b129` |
| UIToolkit | `origin/main` (= tag `v0.14.1` plus 9 commits) | `fbf868c` |

Netcode tag `v0.57.1` = `54a076d` (2026-12-25). Netcode tag `v0.57.0` = `804ae2f`
(2026-12-25).

## What "known to work together" means here

A row is a set of versions the client pinned together in `Packages/manifest.json` on
`develop`. That proves the set was integrated and shipped to `develop`. It is not a
statement that every package CI ran against that exact set: package CI pins lag, see
[CI pins and lag](#ci-pins-and-lag). A cell marked **not verified** has no evidence in the
sources listed.

## Matrix

The engine contract version is the value of
[`tools/sgl-template/engine-contract-version`](../../tools/sgl-template/engine-contract-version)
at the SGL tag. It is `MAJOR.MINOR`: an additive change (a new hook or frozen member) is a
MINOR bump, a changed hook signature is a MAJOR bump
([SGL-ENGINE-CONTRACT.md](../gameserver-dotnet/docs/SGL-ENGINE-CONTRACT.md),
[ADR-35](ARCHITECTURE-DECISIONS.md), item 5 "Versioning"). netcode, dots and uitoolkit do
not read the contract version; they meet it only through the SGL tag they are pinned with.

| Engine contract | SGL tag | com.cuvara.netcode | com.cuvara.dots | com.cuvara.uitoolkit | Status |
|-----------------|---------|--------------------|-----------------|----------------------|--------|
| **0.4** | `sgl-v0.14.0` | `v0.57.1` | `v0.35.1` | `v0.12.0` | **Current** (client `3ea529d`, 2026-12-25) |
| 0.4 | `sgl-v0.14.0` | `v0.57.0` | `v0.35.1` | `v0.12.0` | Superseded 2026-12-25 |
| 0.4 | `sgl-v0.14.0` | `v0.56.0` | `v0.35.0` | `v0.12.0` | Superseded 2026-12-25 |
| 0.4 | `sgl-v0.14.0` | `v0.54.0` | `v0.35.0` | `v0.12.0` | Superseded 2026-12-25 |
| 0.2 | `sgl-v0.11.0` | `v0.54.0` | `v0.35.0` | `v0.12.0` | Superseded 2026-12-25 |
| 0.2 | `sgl-v0.10.0` | `v0.53.0` | `v0.35.0` | `v0.12.0` | Superseded 2026-12-24 |
| 0.2 | `sgl-v0.10.0` | `v0.53.0` | `v0.35.0` | `v0.10.0` | Superseded 2026-12-24 |
| 0.1 | `sgl-v0.9.0` | `v0.53.0` | `v0.35.0` | `v0.10.0` | Superseded 2026-12-09 |

Rows are newest first. Each row is the set pinned after one client `develop` merge that
changed `Packages/manifest.json`; the Superseded date is the merge date of the next row.
The rows dated 2026-12-25 are separate client merges on the same day.

Engine contract `0.3` has no row. `sgl-v0.13.0` (contract `0.3`) was never on client
`develop`: it was pinned only on a feature branch (client `272a379`) before the merge that
carried `sgl-v0.14.0`. `sgl-v0.12.0` (contract `0.2`) was never on client `develop` either.

Sources, cell by cell:

| Cell | Source |
|------|--------|
| Contract 0.4 | `tools/sgl-template/engine-contract-version` at tag `sgl-v0.14.0` reads `0.4`. Tag `sgl-v0.14.0` = rpg-mmo-server `763e2c15` (2026-12-25). |
| Contract 0.3 | Same file at tag `sgl-v0.13.0` reads `0.3`. Tag = `349d896f` (2026-12-24). No row (see above). |
| Contract 0.2 | Same file at tags `sgl-v0.10.0`, `sgl-v0.11.0` (= `0ea3ddfa`, 2026-12-22) and `sgl-v0.12.0` (= `fe029dd4`, 2026-12-23) reads `0.2`. `0.2` was set in rpg-mmo-server `a443b6d7` (2026-12-09). ADR-35 item 5: "engine contract version `0.1` -> `0.2`", SGL `0.9.0` -> `0.10.0`. |
| Contract 0.1 | Same file at tag `sgl-v0.9.0` reads `0.1`. File added in rpg-mmo-server `c1022bd3` (2026-12-08). |
| `sgl-v0.14.0` | Client `Packages/manifest.json` (key `com.rpgmmo.shared-gamelogic`) after merge `b9b9720` (PR #196, 2026-12-25; pin commit `425b48e`); unchanged through `27ef0bb`, `4e802cf` and `3ea529d`. |
| `sgl-v0.11.0` | Client merge `ed51679` (PR #194, 2026-12-24; pin commit `efcb482`). Superseded by `b9b9720`. |
| `sgl-v0.10.0` | Client merge `33d1441` (2026-12-09; pin commit `9aa26c2`), kept through `28e853e` (PR #195, 2026-12-24). |
| `sgl-v0.9.0` | Client `f3a88e9` (2026-12-09, "pin Netcode v0.53.0 and Shared.GameLogic sgl-v0.9.0"). Superseded by `9aa26c2` the same day. |
| netcode `v0.57.1` | Client merge `3ea529d` (PR #199, 2026-12-25; pin commit `9af309e`, "pin com.cuvara.netcode v0.57.1"). Tag `v0.57.1` = Netcode `54a076d`, `package.json` version `0.57.1`. |
| netcode `v0.57.0` | Client merge `4e802cf` (PR #198, 2026-12-25; pin commit `d107811`), kept until `3ea529d`. Tag `v0.57.0` = Netcode `804ae2f`. |
| netcode `v0.56.0` | Client merge `27ef0bb` (PR #197, 2026-12-25; pin commit `272a379`). |
| netcode `v0.54.0` | Client merge `ed51679` (PR #194, 2026-12-24; pin commit `efcb482`), kept through `b9b9720`. |
| netcode `v0.53.0` | Client merges `33d1441` and `28e853e`, and `f3a88e9` (key `com.cuvara.netcode`). Tag `v0.53.0` = Netcode `07b50e3`, `package.json` version `0.53.0`. |
| dots `v0.35.1` | Client merge `4e802cf` (PR #198, pin commit `d107811`); unchanged through `3ea529d`. Tag `v0.35.1` = UnityDots `1f87b69` (2026-12-25). |
| dots `v0.35.0` | Client `33d1441` and `f3a88e9` (key `com.cuvara.dots`); first set in client `e17f993` (2026-12-01). Tag `v0.35.0` = UnityDots `1807fae`. |
| uitoolkit `v0.12.0` | Client merge `28e853e` (PR #195, ui mvvm, 2026-12-24). Tag `v0.12.0` = UIToolkit `c05f684`. Still the pin at client `3ea529d`. |
| uitoolkit `v0.10.0` | Client `33d1441` and `f3a88e9` (key `com.cuvara.uitoolkit`). Tag `v0.10.0` = UIToolkit `687a36b`. |

The 0.1 row differs from the `sgl-v0.10.0` row with uitoolkit `v0.10.0` in the SGL tag only.
Between the two client commits (`f3a88e9` to `9aa26c2`) no other pin moved.

### Released, not pinned

These tags exist, but the client never pinned them on `develop`. They have no matrix row
until the client pins them.

| Package | Tag | Commit | Note |
|---------|-----|--------|------|
| com.cuvara.netcode | `v0.55.0` | `b13f592` | The client went from `v0.54.0` to `v0.56.0`. |
| com.cuvara.dots | none | n/a | Every dots tag after `v0.35.0` is pinned (`v0.35.1`). |
| com.cuvara.uitoolkit | `v0.11.0` | `7c7d33e` | Never pinned. |
| com.cuvara.uitoolkit | `v0.12.1` | `5ceb82f` | Never pinned. |
| com.cuvara.uitoolkit | `v0.13.0` | `585a894` | Never pinned. **Breaking**: MVP types removed, see `Documentation~/MIGRATION-0.13.md`. |
| com.cuvara.uitoolkit | `v0.14.0` | `7b03bdd` | Never pinned. |
| com.cuvara.uitoolkit | `v0.14.1` | `5230074` | Never pinned. |
| Shared.GameLogic | `sgl-v0.12.0` | `fe029dd4` | Contract `0.2`. Never on client `develop`. |
| Shared.GameLogic | `sgl-v0.13.0` | `349d896f` | Contract `0.3`. Never on client `develop`. |

Client `develop` still pins uitoolkit `v0.12.0`. A client move from `0.12.0` to `0.13` or
newer needs the `MIGRATION-0.13.md` guide in the UIToolkit repo.

### Before the contract existed

`sgl-v0.8.0` and older have no `engine-contract-version` file. They are pre-contract and
get no row. For reference, client `3b7fa1a` (2026-12-09, the parent of `f3a88e9`) pinned
`sgl-v0.8.0` with netcode `v0.52.0`, dots `v0.35.0`, uitoolkit `v0.10.0`. Whether those
older SGL tags carry a compatible contract shape is **not verified**; the contract check
([SGL-ENGINE-CONTRACT.md](../gameserver-dotnet/docs/SGL-ENGINE-CONTRACT.md)) only exists from
`sgl-v0.9.0`.

## Unity floor

Values for the Current row.

| Package | `package.json` `"unity"` | Source |
|---------|--------------------------|--------|
| com.cuvara.netcode `0.57.1` | `6000.6` | Netcode `54a076d` `package.json` |
| com.cuvara.dots `0.35.1` | `6000.6` | UnityDots `1f87b69` `package.json` |
| com.cuvara.uitoolkit `0.12.0` | `6000.6` | UIToolkit `c05f684` `package.json` |
| Shared.GameLogic `0.14.0` (`sgl-v0.14.0`) | `6000.3` | rpg-mmo-server `sgl-v0.14.0` `backend/gameserver-dotnet/Shared.GameLogic/package.json` |

**Unity floor is 6000.6** for the three client packages. SGL declares a lower floor
(`6000.3`) because it is pure C# with no Unity dependency. The client project itself is on
`6000.6.7f1` (`ProjectSettings/ProjectVersion.txt` at client `3ea529d`), and package CI runs
`6000.6.7f1` (UIToolkit `.github/workflows/ci.yml` matrix).

## CI pins and lag

Package CI builds each package against fixed versions of its siblings. These pins are
edited by hand, so they trail the client. Lag is measured against the current row.

| Package CI | Pins | Current row | Lag | Source |
|------------|------|-------------|-----|--------|
| Netcode | `sgl-v0.12.0` (contract `0.2`) | `sgl-v0.14.0` (contract `0.4`) | 2 minors | Netcode tag `v0.57.1` (`54a076d`; `develop` `10c4407`) `.github/workflows/ci.yml` (`com.rpgmmo.shared-gamelogic` entries) |
| Netcode | dots `v0.35.1` | `v0.35.1` | none | Netcode tag `v0.57.1` (`54a076d`; `develop` `10c4407`) `.github/workflows/ci.yml` (`com.cuvara.dots` entry); `498b66e` set it ("install com.cuvara.dots v0.35.1") |
| Netcode `package.json` | `sgl-v0.12.0` | `sgl-v0.14.0` | 2 minors | Netcode tag `v0.57.1` (`54a076d`) `package.json` `x-manualDependencies.com.rpgmmo.shared-gamelogic` (manual, not UPM-resolved); moved from `sgl-v0.7.0` in Netcode `0.57.0` per its CHANGELOG |
| UnityDots | netcode `v0.57.0` | `v0.57.1` | 1 patch | UnityDots `a02b129` `.github/workflows/ci.yml` (`com.cuvara.netcode` entries); `9f97583` set it. At tag `v0.35.1` the pin was `v0.56.0` |
| UnityDots | `sgl-v0.12.0` (contract `0.2`) | `sgl-v0.14.0` (contract `0.4`) | 2 minors | UnityDots `a02b129` `.github/workflows/ci.yml` (`com.rpgmmo.shared-gamelogic` entries) |
| UIToolkit | none | n/a | n/a | UIToolkit `fbf868c` CI installs the package as `file:../package` and pins no sibling package |

What the lag means:

- Netcode and UnityDots are tested in CI against `sgl-v0.12.0` (contract `0.2`). Their
  behaviour with `sgl-v0.14.0` (contract `0.4`) is covered by the client pin only, not by
  package CI.
- Netcode CI tests against dots `v0.35.1`, the same version the client pins. The pairing
  of Netcode `v0.57.1` with dots `v0.35.1` is covered by Netcode CI and the client pin.
- UnityDots CI tests against netcode `v0.57.0`, one patch behind the `v0.57.1` the client
  pins. The pairing of dots `v0.35.1` with netcode `v0.57.1` is covered by the client pin
  only.
- The Netcode `package.json` `x-manualDependencies` entry points to `sgl-v0.12.0`; it
  is a manual dependency, not UPM-resolved, so the client manifest must pin
  `sgl-v0.14.0` itself.
- Netcode tags are cut on `develop`: `v0.57.1` (`54a076d`) is contained in `origin/develop`
  (`10c4407`) and not in `origin/main` (`88278a6`). Read Netcode state from `develop`, not `main`.
- UnityDots declares no `com.cuvara.netcode` or SGL dependency in `package.json`
  (neither `dependencies` nor any `x-*` key; `dependencies` lists Entities, Burst,
  Collections, Mathematics only). The CI rows add both by hand.

## Support window

Applies to every row above and to every package in this matrix:

- The **latest minor** (`0.N`) is supported.
- The **previous minor** (`0.N-1`) gets fixes until the next minor (`0.N+1`) ships.
  Example: with netcode `0.57` latest, `0.56` gets fixes until `0.58` ships.
- All four packages are pre-1.0: **any minor may break**. Before moving a pin across a
  minor, read the package's `CHANGELOG.md` entry for that release. Where a release has
  migration notes they sit in that entry (UnityDots: `### Migration` subsections; Netcode:
  inline under a **BREAKING** item; UIToolkit: `Documentation~/MIGRATION-0.8.md` for 0.8
  and `Documentation~/MIGRATION-0.13.md` for 0.13).
  SGL changes are in `Shared.GameLogic/CHANGELOG.md`.
- An engine contract MAJOR bump is a breaking change for any customer SGL; a MINOR bump is
  additive.

The Unity floor above is part of the window: a package minor does not support an editor
below its floor.

## Updating this matrix

Update this file in the same change as any of the following:

1. **A new tag** of `Shared.GameLogic` (`sgl-v*`), netcode, dots or uitoolkit. Add or
   change a row only when the client pins it (a tag nobody pins is not a row; list it under
   [Released, not pinned](#released-not-pinned)).
2. **A client pin bump** in `IndieRPGMMOAdventure/Packages/manifest.json`. Move the old row
   to Superseded with its date and add the new row. Cite the client commit.
3. **A change to `tools/sgl-template/engine-contract-version`.** Read the value from the SGL
   tag (`git show sgl-v<version>:tools/sgl-template/engine-contract-version`), not from
   `develop`, and give a contract change its own row.
4. **A package CI pin change** (Netcode or UnityDots `.github/workflows/ci.yml`, Netcode
   `package.json`). Refresh the [CI pins and lag](#ci-pins-and-lag) table.

Each edit refreshes the "As of" date and the ref table. Cite the commit or tag for every
new cell; write **not verified** where there is none. The cross-repo release order lives in
[RELEASE-RUNBOOK.md](RELEASE-RUNBOOK.md).
