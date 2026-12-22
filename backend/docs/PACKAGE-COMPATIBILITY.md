# Package compatibility matrix

Canonical record of which versions of `Shared.GameLogic` (SGL), `com.cuvara.netcode`,
`com.cuvara.dots` and `com.cuvara.uitoolkit` are pinned together, per SGL engine contract
version. Each package's `Documentation~/SUPPORT-POLICY.md` links here instead of repeating it.

**As of 2026-12-22.** Refs read for this revision:

| Repo | Ref | Commit |
|------|-----|--------|
| IndieRPGMMOAdventure (client) | `origin/develop` | `4e5465c` |
| rpg-mmo-server | `origin/develop` | `2daf9cc7` |
| Netcode | `origin/develop` (= tag `v0.53.0`) | `07b50e3` |
| UnityDots | `origin/main` (= tag `v0.35.0`) | `1807fae` |
| UIToolkit | `origin/main` (= tag `v0.10.0`) | `687a36b` |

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
| **0.2** | `sgl-v0.10.0` | `v0.53.0` | `v0.35.0` | `v0.10.0` | **Current** |
| 0.1 | `sgl-v0.9.0` | `v0.53.0` | `v0.35.0` | `v0.10.0` | Superseded 2026-12-09 |

Sources, cell by cell:

| Cell | Source |
|------|--------|
| Contract 0.2 | `tools/sgl-template/engine-contract-version` at tag `sgl-v0.10.0` reads `0.2`. Set in rpg-mmo-server `a443b6d7` (2026-12-09). ADR-35 item 5: "engine contract version `0.1` -> `0.2`", SGL `0.9.0` -> `0.10.0`. |
| Contract 0.1 | Same file at tag `sgl-v0.9.0` reads `0.1`. File added in rpg-mmo-server `c1022bd3` (2026-12-08). |
| `sgl-v0.10.0` | Client `Packages/manifest.json` at `origin/develop` `4e5465c` (key `com.rpgmmo.shared-gamelogic`), also `Packages/packages-lock.json`. Set in client `9aa26c2` (2026-12-09). |
| `sgl-v0.9.0` | Client `f3a88e9` (2026-12-09, "pin Netcode v0.53.0 and Shared.GameLogic sgl-v0.9.0"). Superseded by `9aa26c2` the same day. |
| netcode `v0.53.0` | Client manifest `4e5465c` and `f3a88e9` (key `com.cuvara.netcode`). Tag `v0.53.0` = Netcode `07b50e3`, `package.json` version `0.53.0`. |
| dots `v0.35.0` | Client manifest `4e5465c` and `f3a88e9` (key `com.cuvara.dots`); set in client `e17f993` (2026-12-01). Tag `v0.35.0` = UnityDots `1807fae`. |
| uitoolkit `v0.10.0` | Client manifest `4e5465c` and `f3a88e9` (key `com.cuvara.uitoolkit`). Tag `v0.10.0` = UIToolkit `687a36b`. |

The 0.1 row differs from the current row in the SGL tag only. Between the two client
commits (`f3a88e9` to `9aa26c2`) no other pin moved.

### Before the contract existed

`sgl-v0.8.0` and older have no `engine-contract-version` file. They are pre-contract and
get no row. For reference, client `3b7fa1a` (2026-12-09, the parent of `f3a88e9`) pinned
`sgl-v0.8.0` with netcode `v0.52.0`, dots `v0.35.0`, uitoolkit `v0.10.0`. Whether those
older SGL tags carry a compatible contract shape is **not verified**; the contract check
([SGL-ENGINE-CONTRACT.md](../gameserver-dotnet/docs/SGL-ENGINE-CONTRACT.md)) only exists from
`sgl-v0.9.0`.

## Unity floor

| Package | `package.json` `"unity"` | Source |
|---------|--------------------------|--------|
| com.cuvara.netcode `0.53.0` | `6000.6` | Netcode `07b50e3` `package.json` |
| com.cuvara.dots `0.35.0` | `6000.6` | UnityDots `1807fae` `package.json` |
| com.cuvara.uitoolkit `0.10.0` | `6000.6` | UIToolkit `687a36b` `package.json` |
| Shared.GameLogic `0.10.0` (`sgl-v0.10.0`) | `6000.3` | rpg-mmo-server `sgl-v0.10.0` `backend/gameserver-dotnet/Shared.GameLogic/package.json` (same value at `sgl-v0.9.0`) |

**Unity floor is 6000.6** for the three client packages. SGL declares a lower floor
(`6000.3`) because it is pure C# with no Unity dependency. The client project itself is on
`6000.6.7f1` (`ProjectSettings/ProjectVersion.txt` at client `4e5465c`), and package CI runs
`6000.6.7f1` (UIToolkit `.github/workflows/ci.yml` matrix).

## CI pins and lag

Package CI builds each package against fixed versions of its siblings. These pins are
edited by hand, so they trail the client. Lag is measured against the current row.

| Package CI | Pins | Current row | Lag | Source |
|------------|------|-------------|-----|--------|
| Netcode | `sgl-v0.7.0` | `sgl-v0.10.0` | 3 minors, and no contract file at that tag | Netcode `07b50e3` `.github/workflows/ci.yml` (`com.rpgmmo.shared-gamelogic` entries) |
| Netcode | dots `v0.33.0` | `v0.35.0` | 2 minors | Netcode `07b50e3` `.github/workflows/ci.yml` (`com.cuvara.dots` entry) |
| Netcode `package.json` | `sgl-v0.7.0` | `sgl-v0.10.0` | 3 minors | Netcode `07b50e3` `package.json` `x-manualDependencies.com.rpgmmo.shared-gamelogic` (manual, not UPM-resolved) |
| UnityDots | netcode `v0.52.0` | `v0.53.0` | 1 minor | UnityDots `1807fae` `.github/workflows/ci.yml` (`com.cuvara.netcode` entries) |
| UnityDots | `sgl-v0.7.0` | `sgl-v0.10.0` | 3 minors, and no contract file at that tag | UnityDots `1807fae` `.github/workflows/ci.yml` (`com.rpgmmo.shared-gamelogic` entries) |
| UIToolkit | none | n/a | n/a | UIToolkit `687a36b` CI installs the package as `file:../package` and pins no sibling package |

What the lag means:

- Netcode and UnityDots are tested in CI against `sgl-v0.7.0`. Their behaviour with
  `sgl-v0.9.0` and `sgl-v0.10.0` is covered by the client pin only, not by package CI.
- The Netcode `package.json` `x-manualDependencies` entry points to `sgl-v0.7.0`; it
  is a manual dependency, not UPM-resolved, so the client manifest must pin
  `sgl-v0.10.0` itself.
- Netcode tags are cut on `develop`: `v0.53.0` is contained in `origin/develop` and not in
  `origin/main` (`88278a6`). Read Netcode state from `develop`, not `main`.
- UnityDots declares no `com.cuvara.netcode` or SGL dependency in `package.json`
  (neither `dependencies` nor any `x-*` key; `dependencies` lists Entities, Burst,
  Collections, Mathematics only). The CI rows add both by hand.

## Support window

Applies to every row above and to every package in this matrix:

- The **latest minor** (`0.N`) is supported.
- The **previous minor** (`0.N-1`) gets fixes until the next minor (`0.N+1`) ships.
  Example: with netcode `0.53` latest, `0.52` gets fixes until `0.54` ships.
- All four packages are pre-1.0: **any minor may break**. Before moving a pin across a
  minor, read the package's `CHANGELOG.md` entry for that release. Where a release has
  migration notes they sit in that entry (UnityDots: `### Migration` subsections; Netcode:
  inline under a **BREAKING** item; UIToolkit: `Documentation~/MIGRATION-0.8.md` for 0.8).
  SGL changes are in `Shared.GameLogic/CHANGELOG.md`.
- An engine contract MAJOR bump is a breaking change for any customer SGL; a MINOR bump is
  additive.

The Unity floor above is part of the window: a package minor does not support an editor
below its floor.

## Updating this matrix

Update this file in the same change as any of the following:

1. **A new tag** of `Shared.GameLogic` (`sgl-v*`), netcode, dots or uitoolkit. Add or
   change a row only when the client pins it (a tag nobody pins is not a row).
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
