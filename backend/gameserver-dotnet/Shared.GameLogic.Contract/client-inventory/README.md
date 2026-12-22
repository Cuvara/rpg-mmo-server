# Client reference inventory

This directory lists the `Shared.GameLogic` (SGL) types and members that client code
references. The client code is the Unity packages `com.cuvara.netcode` and
`com.cuvara.dots`, and the reference client `IndieRPGMMOAdventure`. The three files are
generated. Do not edit them by hand.

Full explanation: [`docs/SGL-CLIENT-INVENTORY.md`](../../docs/SGL-CLIENT-INVENTORY.md).

## Files

| File | Content |
|------|---------|
| `inventory.tsv` | One line per SGL signature that client code references. |
| `files.tsv` | One line per compiled client source file, with its plain or unity class. |
| `unresolved.tsv` | Qualified SGL names and members on SGL receivers that the current SGL tree does not have. |

All three files start with a `#` comment header. Read the header first.

### Columns

`inventory.tsv`, tab separated:

| Column | Meaning |
|--------|---------|
| signature | The SGL signature in the same format as `contract-baseline.txt`. |
| `frozen` or `not-frozen` | `frozen`: the signature is in `contract-baseline.txt` at generation time. `not-frozen`: it is not. |
| `plain` or `unity` | `plain`: at least one plain file references it. `unity`: only Unity files reference it. |
| sets | Comma list of source sets that reference it, in the order `netcode`, `dots`, `client`, `client-tests`. |

`files.tsv`, tab separated:

| Column | Meaning |
|--------|---------|
| set | `netcode`, `dots`, `client` or `client-tests`. |
| path | Path in the source repo at the pinned ref. |
| `plain` or `unity` | Whether the file compiles without Unity. |
| reason | For a `unity` file, why it needs Unity. `-` for a plain file. |
| signatures | Number of SGL signatures the file references. |

`unresolved.tsv`, tab separated: file key (`<set>:<path>`), diagnostic id, message.
The file can hold only its header. It lists a qualified name (`Shared.GameLogic.X.Missing`)
or a member on an SGL receiver (`Vec2.Missing`, `a?.Missing`, `new Vec2 { Missing = 1 }`)
that the current tree lacks. A removed SGL type that a file uses unqualified through a
`using` reports CS0246 and is not listed. At the committed refs the file is empty.

In `files.tsv` a `unity` file has one of these reasons: the missing namespace or type roots
(`UnityEngine`, `Cysharp`, ...), `depends-on-unity-file`, `error:<CSxxxx>`, or
`define:<SYMBOL>[,<SYMBOL>...]`. The `define:` reason marks a file that compiles as plain C#
only because its gated code is inactive without defines (see Define set below).

## Refs

The header of `inventory.tsv` is the authority for the refs. It names the commit SHA of
each repo. Do not copy the SHAs from this README. At the time of writing, the header says:

| Repo | Ref | Commit |
|------|-----|--------|
| `IndieRPGMMOAdventure` (client) | `origin/develop` | `4e5465cd72d5dced3372fdb1336026ab6cdaf806` |
| `Netcode` | `v0.53.0` | `07b50e313b7b9f5855176bfa7f2b0e73ba014e74` |
| `UnityDots` | `v0.35.0` | `1807fae6746dae131d3ec075378f224e1f494024` |

The Netcode and UnityDots tags come from the client's `Packages/manifest.json` at the
client ref. The SGL pin (`sgl-v0.10.0`) is recorded in the header and is not checked out.
Source is read with `git ls-tree` and `git show`. The generator never checks out,
fetches or writes in those repos.

## Regenerate

From `backend/gameserver-dotnet`:

```bash
SGL_CLIENT_INVENTORY_REGEN=1 dotnet test --filter "FullyQualifiedName~GameServer.Tests.Contract.ClientInventoryTests"
```

Environment variables:

| Variable | Default | Meaning |
|----------|---------|---------|
| `SGL_CLIENT_INVENTORY_REGEN` | unset | Set to `1` to write the three files. |
| `SGL_CLIENT_INVENTORY_CLIENT_REPO` | sibling dir `IndieRPGMMOAdventure` | Path of the client clone. |
| `SGL_CLIENT_INVENTORY_NETCODE_REPO` | sibling dir `Netcode` | Path of the Netcode clone. |
| `SGL_CLIENT_INVENTORY_DOTS_REPO` | sibling dir `UnityDots` | Path of the UnityDots clone. |
| `SGL_CLIENT_INVENTORY_CLIENT_REF` | `origin/develop` | Client ref, resolved to a commit SHA. |

Without `SGL_CLIENT_INVENTORY_REGEN=1` the tests only read the committed files. They need
no sibling repo, so CI runs them as they are. With the variable set and a repo missing,
the regeneration test fails and names the variable to set.

A regeneration takes five to twelve minutes. Two runs on the same refs give identical files.

## Define set

The Unity pass defines a symbol set, written in the `# Defines (<n>)` header line of every
file (22 symbols at the committed refs). It is the union of:

- the Unity symbols `UNITY_EDITOR`, `UNITY_5_3_OR_NEWER`, `UNITY_2019_1_OR_NEWER` to
  `UNITY_2023_1_OR_NEWER` and `UNITY_6000_0_OR_NEWER`;
- a fixed floor: `CUVARA_DOTS`, `CUVARA_DOTS_VCONTAINER`, `CUVARA_NETCODE`,
  `CUVARA_SHARED_GAMELOGIC`, `CUVARA_DOTS_MESSAGEPIPE`, `CUVARA_UITOOLKIT_ENTITIES`,
  `CUVARA_NETCODE_VCONTAINER`, `CUVARA_DOTS_UNITASK`, `ENABLE_INPUT_SYSTEM`, `UNITY_PHYSICS`,
  `DOTS_PHYSICS`;
- every `versionDefines[].define` of every `*.asmdef` in the three repos at the pinned refs,
  read with `git ls-tree` and `git show`.

A package gates whole files with these asmdef defines (for example
`#if CUVARA_DOTS && CUVARA_SHARED_GAMELOGIC`). Without them such a file compiles empty and its
SGL references vanish. The plain or unity fixpoint still compiles with no defines. After it, a
`plain` file becomes `unity` with reason `define:<SYMBOL>` when it declares no type without
defines but declares one with them, or when it has SGL signatures that exist only under the
defines. The symbols are the sorted distinct defines named in the file's `#if` and `#elif`
conditions. The `files.tsv` signature count includes the references found under the defines.

## Limits

- Unity binding is best effort. Unity, Entities, UniTask, VContainer, Nakama and other
  third-party assemblies are not available. Roslyn reports errors in Unity files, and the
  generator tolerates them. Most SGL references in those files still bind. A reference
  that cannot bind is missing from the inventory.
- Signatures resolve against this tree's compiled `Shared.GameLogic`. They do not resolve
  against the code at the `sgl-v0.10.0` pin.
- Assembly definition (`.asmdef`) boundaries are ignored. All files compile as one unit
  per pass.
- The generator uses two define sets: the define set in the header, and no defines. The
  inventory is the union of both passes. A symbol outside the define set has two effects:
  a file gated by it can be classified `plain`, and the SGL references inside the gated
  block are missing from the inventory. The asmdef `versionDefines` and the floor cover the
  gates of the three repos at the committed refs. A new gate symbol that no `*.asmdef`
  declares is not covered.
- `plain` means the file compiles with no errors against the BCL, SGL, Google.Protobuf
  and the other plain files. It does not prove the file works in a build.
