# Shared.GameLogic client inventory

Which `Shared.GameLogic` (SGL) types and members client code references, split into
files that compile as plain C# and files that need Unity. This is the client side of
[`SGL-ENGINE-CONTRACT.md`](SGL-ENGINE-CONTRACT.md), which covers the server engine.

Generated files: `Shared.GameLogic.Contract/client-inventory/` (`inventory.tsv`,
`files.tsv`, `unresolved.tsv`). Their README names the columns, refs and regeneration
command.

## Why

ADR 0002 follow-up 21 (hosting-platform `docs/decisions/0002-customer-game-logic-deploy.md`,
build step 4b) asks for a client-side inventory. A customer can replace SGL. To know what
a replacement must keep, we need the SGL surface that the client uses, not only the
surface the engine uses. This inventory is that list.

It is read-only evidence. It does not change `contract-baseline.txt`,
`classification.tsv`, any `Shared.GameLogic` source or any wire format.

## What is read

Source is read from git at fixed refs. The generator never checks out, fetches or
writes in the other repos.

| Set | Repo | Files |
|-----|------|-------|
| `netcode` | `Netcode` (`com.cuvara.netcode`) | every `*.cs` except `Tests/` and any path with a segment ending in `~` |
| `dots` | `UnityDots` (`com.cuvara.dots`) | same rule |
| `client` | `IndieRPGMMOAdventure` | `Assets/**/*.cs` and embedded `Packages/<package>/**/*.cs`, same `~` rule, except `Assets/Tests/` |
| `client-tests` | `IndieRPGMMOAdventure` | `Assets/Tests/**/*.cs` |

The client ref defaults to `origin/develop`. The Netcode and UnityDots tags are read
from the client's `Packages/manifest.json` at that ref. The SGL pin in the same manifest
is recorded in the header and not checked out. The header of `inventory.tsv` holds the
refs and commit SHAs and is authoritative.

## How it is computed

1. All files of all sets go into one Roslyn compilation. The references are the BCL, the
   compiled `Shared.GameLogic` and Google.Protobuf.
2. A walker records every symbol that binds to SGL. It uses the symbol, and the candidate
   symbols when binding is ambiguous. Containing types are recorded too, as in
   `EngineReferenceInventory`.
3. The walk runs twice: once with the Unity define symbols listed in the header, and once
   with none. The inventory is the union.
4. Signatures use `SglSignature.Format`, the same format as `contract-baseline.txt`.

The walker is a copy of the one in `EngineReferenceInventory.cs`, because that walker is
private. See the follow-ups.

## Plain or unity

A file is `plain` when it compiles with zero errors, with no Unity symbols and no Unity
assemblies, together with the other plain files. Otherwise it is `unity`.

The generator finds the set by fixpoint. It starts with every file, compiles Netcode,
then UnityDots with the plain Netcode files, then client and client-tests with the plain
Netcode and UnityDots files. It drops every file with an error and repeats until no file
drops.

The `reason` column for a `unity` file is:

- the sorted missing namespace or type roots from the first pass, for example
  `UnityEngine`, `Unity`, `Cysharp`, `NUnit`;
- `depends-on-unity-file`, when only a later pass dropped the file because it uses a
  type from a dropped file;
- `error:<CSxxxx>`, for any other error.

An inventory line is `plain` when at least one plain file references it. Otherwise it is
`unity`.

## Relation to `contract-baseline.txt`

Each inventory line is `frozen` or `not-frozen`. `frozen` means the signature is in
`contract-baseline.txt` when the file was generated.

`GameServer.Tests/Contract/ClientInventoryTests.cs` checks this:

- A `frozen` line must be in the baseline. If not, the test fails and lists the lines.
- A `not-frozen` line that is now in the baseline is reported in the test output only.
  The flag is stale and the next regeneration fixes it. A contract regeneration elsewhere
  cannot break this test.
- The output counts the `not-frozen` lines per class from `classification.tsv`.
- The output lists `not-frozen` lines that the current compiled SGL no longer has. These
  are a client compatibility risk. They are reported, not failed.

Other tests: the three files exist and are well formed; the inventory is sorted and
unique; a generator self-test over in-memory sources, which checks references, the plain
or unity split and the reasons; an anchor test that the committed files hold netcode,
dots and client lines and both plain and unity files.

Default test runs read the committed files only. Writing needs
`SGL_CLIENT_INVENTORY_REGEN=1` (see the README in the inventory directory). CI has no
sibling repos and needs none.

## Current numbers

From the committed files (client `4e5465cd`, Netcode `v0.53.0`, UnityDots `v0.35.0`).

| Set | Files | plain | unity |
|-----|-------|-------|-------|
| `netcode` | 134 | 107 | 27 |
| `dots` | 169 | 41 | 128 |
| `client` | 239 | 74 | 165 |
| `client-tests` | 59 | 11 | 48 |
| total | 601 | 233 | 368 |

Inventory lines: 393. Of these, 272 are `frozen` and 121 are `not-frozen`. By class,
199 are `plain` and 194 are `unity`. Lines per set (a line can name several sets):
`netcode` 110, `dots` 44, `client` 240, `client-tests` 216.

Unresolved lines: 0. No client file references an SGL name that the current tree lacks.

## Comparison with Netcode's headless csproj

`Netcode/Tests~/Headless/Cuvara.Netcode.Tests.Headless.csproj` at `v0.53.0` is a
hand-written list of Netcode files that build without Unity. Every Runtime file in that
list is `plain` here. The one Runtime file the csproj excludes,
`Runtime/View/GameObjectEntityView.cs`, is `unity` here (it needs `UnityEngine`). So the
generated split agrees with the hand list, and it also covers the dots and client sets.

## Known limits

- Unity binding is best effort. Without Unity assemblies, some references in `unity`
  files may not bind and so are missing.
- Signatures resolve against this tree's SGL, not against the `sgl-v0.10.0` pin.
- `.asmdef` boundaries are ignored. Two define sets only.
- `plain` means the file compiles headless. It does not mean the file is used that way.

## Follow-ups

- A merged client baseline is not frozen by this change. `not-frozen` lines are
  evidence for a later decision on what to freeze.
- The walker is duplicated from `EngineReferenceInventory.cs`. Merge the two when that
  file may be edited.
