# Shared.GameLogic in your Unity project

Your game's shared game logic (SGL) is the deterministic C# that runs on the platform's game server and in your Unity
client. You keep it inside your own Unity client project, as an embedded Unity package. There is no separate SGL
repository. The platform generated these files from an engine commit (`SglTools/engine-contract.txt`). Design
background: ADR 0002 in Cuvara/hosting-platform. IndieRPGMMOAdventure (public) is the reference client.

## Where to go next

- **Authoring guides:** [docs/guides/README.md](docs/guides/README.md) has step-by-step guides to add a skill, an item
  or an enemy, to change a rule hook and to export a custom analytics event. Each ends with a new test and regenerating
  the golden vectors or the SGL identity.
- **Release archive:** the platform can give you this export as a reproducible release archive built from an `sgl-v` tag
  of the engine. How it is built and checked is described in `tools/sgl-template/RELEASE-ASSET.md` in the engine
  repository (that file is not part of the export).

## Layout

All paths are relative to your Unity project root (the folder that holds `Assets/` and `Packages/`).

| Path | Owner | Notes |
|------|-------|-------|
| `Packages/com.rpgmmo.shared-gamelogic/` | you (starting point from the engine) | The SGL package: C# source, `package.json`, `.asmdef`, `.meta` files, `GoldenVectors/`. Default **SGL path**. |
| `GameContent/` | you | Game content JSON and its `game.json` manifest. Default **content path**. |
| `SglTools/Shared.GameLogic.Tests/` | you for test sources; platform for `platform/` | xUnit tests that replay the golden vectors. |
| `SglTools/Shared.GameLogic.Tests/platform/` | **platform (frozen)** | Platform-owned project files and build props. Do not edit. |
| `SglTools/engine-contract.txt` | platform (frozen) | Engine contract `MAJOR.MINOR` and the engine commit. |
| `SglTools/sgl-id.sh` | platform (frozen) | Prints the SGL identity. |
| `SglTools/sgl-golden.sh` | platform (frozen) | Regenerates the golden vectors, or checks them with `--check`. |
| `SglTools/Shared.GameLogic.Tests/Generator/` | you (starting point from the engine) | Builders that regenerate seven golden vector files. Run only with `SGL_GOLDEN_REGEN=1`. |
| `SglTools/sgl-identity.py` | platform (frozen) | Computes and checks the SGL content id (`SglIdentity.cs`). Needs Python 3, nothing else. |
| `.github/workflows/sgl-ci.yml` | platform template | Customer CI; you may extend it. Goes to your repository root. |

Unity imports only `Assets/` and `Packages/`. `GameContent/` and `SglTools/` are top-level folders outside both, so
Unity never imports them: no `.meta` files appear there, the test sources do not compile into your game, and
`bin/`/`obj/` from `dotnet test` stay out of the package. The test build writes its output under
`SglTools/Shared.GameLogic.Tests/platform/`, never into the package folder.

## Add it to an existing Unity project

Your project already uses com.cuvara.netcode (and usually com.cuvara.dots and com.cuvara.uitoolkit). Netcode needs
the package `com.rpgmmo.shared-gamelogic` but does not pull it in itself.

1. The export is made into a new, empty directory (the exporter refuses a non-empty one, so it never writes into
   your project). Copy the exported folders from there into the Unity project root: `Packages/com.rpgmmo.shared-gamelogic/`, `GameContent/`,
   `SglTools/`. Copy `.github/workflows/sgl-ci.yml` to the repository root (see "Unity project in a subfolder").
2. Open `Packages/manifest.json`. If it has a line `"com.rpgmmo.shared-gamelogic": "https://...#sgl-v..."` (a git URL
   dependency, as the reference client uses), delete that line. A package folder inside `Packages/` is an
   **embedded package**: Unity finds it by its folder and its `package.json`; `manifest.json` needs no entry for it.
   Unity removes the old entry from `packages-lock.json` on the next resolve.
3. Open the project in Unity. Package Manager lists "RPG MMO Shared Game Logic" as an embedded (In Project) package.
   Your own assemblies keep referencing the `Shared.GameLogic` assembly definition as before.
4. Commit the folders. The `.meta` files inside the package are part of it; keep them.

Do not change the package `name` in `package.json` or the assembly name in the `.asmdef`. Keep the default folder if you can. If you
use another folder, give its path everywhere below (`sgl-id.sh`, `-p:SglPath=...`, `SGL_PATH` in the workflow, the Hub connection).

## Unity project in a subfolder

If the Unity project is not the repository root, set `UNITY_PROJECT` in `.github/workflows/sgl-ci.yml` to its folder
(for example `Client`). The Hub paths are always relative to the repository root (`Client/Packages/...`).

## What you may change

- C# sources, `GoldenVectors/` and the `package.json` version under the SGL package (keep the version meaningful; it
  is part of the identity). After you change any `.cs` file or the version, regenerate `SglIdentity.cs` (see
  "SGL content id" below), or the `sgl-ci` check fails.
- Every rule body: the hook bodies in `Packages/com.rpgmmo.shared-gamelogic/EngineHooks/` (`CombatHooks`,
  `StatusHooks`, `TuningHooks`, `ContentHooks`, `CommandHooks`, and the customer-owned parts of `AnalyticsHooks` below), the rule code they call (`GameConstants`, `CombatLogic`, `AbilityLogic`,
  `HitboxHistory`, `StatusSet`, `ContentValidation`, `EconomyLevels`, `MapGeometryValidation`) and the values in
  `GameConstants`. The platform engine is compiled against your SGL and calls your rules only through the hooks.
- The customer-owned parts of `AnalyticsHooks` (engine contract 0.4, `EngineHooks/AnalyticsHooks.cs`): the bodies of
  the two allowlist properties `AllowedEventNames` and `AllowedDataKeys`, and the places in your rules that call
  `AnalyticsHooks.Emit`. The export ships both allowlists empty, so every `Emit` is rejected until you declare names
  and keys. See [docs/guides/add-a-custom-event.md](docs/guides/add-a-custom-event.md).
- Test sources in `SglTools/Shared.GameLogic.Tests/` and your own additional tests there.
- Game content under `GameContent/`.

## What is frozen

- `SglTools/Shared.GameLogic.Tests/platform/`, `SglTools/engine-contract.txt`, `SglTools/sgl-id.sh` and
  `SglTools/sgl-identity.py`.
- `Packages/com.rpgmmo.shared-gamelogic/SglIdentity.cs` is generated. Never edit it by hand; regenerate it.
- The names, signatures and parameter modifiers (`in`, `ref`, `out`) of the hooks, and the shapes of the engine contract
  types listed in the engine's `contract-baseline.txt` (component and value structs, content schema types, command-channel
  codes, snapshot field bits, map geometry, simulation entry points). The platform engine needs them as they are. Do not
  rename or remove a hook or a contract member, and do not make a hook value a `const`: it must stay a static property or
  method. `GameConstants.DefaultTickRate` keeps its meaning (ticks per second) because the client derives its integration
  step from it. The engine does not read the other `GameConstants` server defaults (AOI radius, keyframe interval, default
  map size); it has its own.
- The frozen parts of `AnalyticsHooks`: the signatures of `Emit`, `Validate`, `ValidateDeclarations`,
  `DataBytesUpperBound` and the `IsValidName`, `IsValidKey`, `IsValidToken`, `IsAllowedName`, `IsAllowedKey` helpers; the
  type `CustomEventData` and its members; the enums `AnalyticsEmitResult`, `AnalyticsRejectReason` and
  `CustomEventValueKind` (including the `EntityInvalid` reason, which only `Emit` reports); the `AnalyticsSink` and
  `AnalyticsRejectSink` delegates; the limits (`MaxEventNames`, `MaxDataKeys`, `MaxNameLength`, `MaxKeyLength`,
  `MaxTokenLength`, `MaxDataBytes`, `MaxEventBytes`, `DefaultEventEnvelopeBytes`, `CustomEventData.MaxSlots`), which
  are static properties like every hook value, never `const`; and the `Sink`, `RejectSink` and `EventEnvelopeBytes`
  properties, which the engine sets once at startup. The limits, the two sinks and their bodies are the platform's,
  not yours: keep them as shipped, because the engine enforces the limits and counts the rejected events through
  `RejectSink`. Every one of these members is in the engine's `contract-baseline.txt`, so the compat check and the
  engine's stub gate fail when you rename or change one. The engine also holds its own copy of the limit values: when a
  `Max*` property returns another value, the server refuses to export custom events at startup.
- The engine's wire protocol and the server runtime. You cannot change them from here.
- Banned APIs: the `sgl-scan` check rejects code that is not deterministic or not safe to run on the server (for
  example reflection, file or network access, wall-clock time, unsupervised threads).

The platform build never uses a `.csproj`, `Directory.Build.props/targets` or `Directory.Packages.props` from your
side. It compiles the `*.cs` files of the SGL package with its own project files. The `Shared.GameLogic.csproj`
inside the package exists for identity and parity only; editing it changes nothing in the platform build.
Limitation: a `NuGet.config` or `global.json` in a parent folder is not shadowed for local test runs.

## Tests

From the Unity project root:

```
dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj
dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj -p:SglPath=Packages/my.other.folder
```

`SglPath` is relative to the Unity project root (or absolute); the default is `Packages/com.rpgmmo.shared-gamelogic`.
The tests replay every golden vector in the package's `GoldenVectors/`. When you change a rule the vectors cover, the
replay fails on the stale vectors; regenerate them (next section).

## Regenerating golden vectors

The generator sources are in `SglTools/Shared.GameLogic.Tests/Generator/` (class `GoldenVectorRegenerator`, test
`Regenerate`). The test is skipped unless `SGL_GOLDEN_REGEN=1`, so a normal `dotnet test` never rewrites a file. Run it
through the command, from the Unity project root:

```
bash SglTools/sgl-golden.sh [--sgl-path <path>] [--check]
```

- Without `--check` it regenerates `vec2`, `movement`, `combat`, `validation`, `motor3d`, `projectile` and
  `hitbox_rewind` (`.json`) in place in the package's `GoldenVectors/`, then prints `git diff --stat` of that folder.
  The generator writes to `SGL_GOLDEN_OUT` when that variable is set, else to the package `GoldenVectors/`.
- With `--check` it regenerates into a temp directory, writes nothing, and exits 1 if any committed vector differs.
- `--sgl-path` is relative to the Unity project root (or absolute); the default is `Packages/com.rpgmmo.shared-gamelogic`.

`aoi.json`, `snapshot_merger.json`, `command_opcodes.json` and `custom_fields.json` have no generator and stay replay-only. Edit them by hand or with your own tool
and keep the format.

`sgl-identity.py` hashes only `.cs` files, so regenerating vectors does not change `SglIdentity.cs`. A rule change in a
`.cs` file does, and needs `sgl-identity.py --write`.

Workflow for a rule change:

1. Edit the rule.
2. Run the replay tests. They fail on the stale vectors; that is the intended signal.
3. Run `bash SglTools/sgl-golden.sh`.
4. Review the diff. It is the review artefact: it says client prediction changed.
5. Regenerate `SglIdentity.cs` (`sgl-identity.py --write`, see "SGL content id").
6. Commit the vectors and the code together.

On a clean export, the template generator output equals the engine's committed vectors byte for byte (the
`tools/sgl-template/tests/export_test.sh` drift guard).

## Printing the SGL identity

```
SglTools/sgl-id.sh [<sgl-path>] [<commit>]
```

Run it from the Unity project root. `<sgl-path>` is relative to the current folder (default
`Packages/com.rpgmmo.shared-gamelogic`), `<commit>` defaults to `HEAD`. It reads committed git objects, not your
working tree, and prints three lines:

```
sgl_path=<SGL folder relative to the repository root>
sgl_tree_id=<git tree id of that folder>
sgl_version=<version from its package.json>
```

The tree id changes whenever any file in the package folder changes. The server does not check it yet (ADR 0002
section 5): until that check exists, a client that does not match the server joins and diverges silently. Compare the
tree id of the commit you build your client from with the tree id of the deployed build yourself.

## SGL content id

`SglIdentity.cs` at the package root holds the SGL content id, the package version and the engine contract version as
constants (`SglIdentity.Id`, `SglIdentity.Version`, `SglIdentity.EngineContract`). The id is `sgl1-sha256:` plus a SHA-256 over one record per `*.cs` file in
the package: the file's path relative to the package root, a NUL byte, the SHA-256 of the file with CRLF replaced by LF,
and an LF; records sorted by path. `.meta`, `.json`, `bin/`, `obj/` and `SglIdentity.cs` itself are not part of it. It
is a content id, not a git tree id: it does not change with line endings (Windows checkout with `autocrlf`) or with
`.meta` files, and it is the same for the engine's folder and your copy. Run from the Unity project root:

```
python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --write   # regenerate SglIdentity.cs
python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --check   # exit 1 when it is stale
python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --print   # print the id
```

Use your own folder for `--sgl-dir` if you moved the package. Run `--write` after every change to a `.cs` file or to
the `package.json` version, and commit the result. The `sgl-ci` workflow runs `--check` and fails on a stale file. A
fresh export passes `--check` unchanged. A failing `--check` prints the exact `--write` command to run. The header of
`SglIdentity.cs` names the engine's script path `tools/sgl-identity/`; it is the same text in every copy, so in your
project use the `SglTools/sgl-identity.py` form above.

`SglIdentity.EngineContract` is the engine contract `MAJOR.MINOR` (for example `0.2`) your SGL targets. It is not part of
the id. `sgl-identity.py` reads it from `SglTools/engine-contract.txt` (the `contract=` line), which sits next to the
script, so the regenerate commands above need no extra option. `--check` also fails when `EngineContract` no longer
matches that file. The engine accepts your SGL when its own contract has the same MAJOR and a MINOR at least as high as
yours.

## Connecting the repository in the Hub

Planned flow (ADR 0002 as amended, hosting API 0.3.0; not live yet): in the Hub you connect this repository and name two
paths, both relative to the repository root:

- `sgl_path`: the SGL package folder, by default `Packages/com.rpgmmo.shared-gamelogic` (the `sgl_path=` line of
  `sgl-id.sh` prints the exact value);
- `content_path`: the content folder, by default `GameContent`.

The builder reads only those two folders from a commit you pick, and rejects a symlink, a submodule or a Git LFS
pointer inside them, so keep plain files there. It does not read the rest of your Unity project,
`SglTools/` or any project file of yours. It scans the SGL, builds it with its own project files and runs the golden
vectors; a commit that fails is not deployed.

## Engine contract version

`SglTools/engine-contract.txt` states the contract `MAJOR.MINOR` your SGL targets (`contract=`) and the engine commit it
was generated from (`engine_commit=`). `0.2` is the first version the engine gates on: the engine reaches your rules
only through `Shared.GameLogic.EngineHooks`, and the engine's own tests compile it against a stub of the contract
members to show what it needs. `0.3` adds `CommandHooks`: a customer registers a command in the opcode range 1000-1999
(requests) and 2000-2999 (pushes) by editing that hook body, with no engine change (ADR-36). `0.4` adds `AnalyticsHooks`: a rule emits a custom analytics event through `AnalyticsHooks.Emit` once the customer declares its names and data keys in that hook (see [docs/guides/add-a-custom-event.md](docs/guides/add-a-custom-event.md)). A MINOR change adds a hook or a contract member (take it with the next engine drop, see
"Updating from the engine"); a MAJOR change removes or changes one and needs a port of your SGL.

## Updating from the engine

A new engine version arrives as a new export of these same folders (the platform gives you the export, or you run the
exporter at a newer engine commit into a new, empty directory). Take it like a vendor drop, on a branch:

1. Keep a branch, for example `sgl-engine`, that only ever holds pristine exports. The first time, create it from the
   commit where you added the export and commit the untouched export there if your main branch already has changes.
2. Check out `sgl-engine`, delete `Packages/com.rpgmmo.shared-gamelogic/`, `GameContent/` and `SglTools/` and copy
   the new export in their place (plus `.github/workflows/sgl-ci.yml`). Commit it as
   `sgl: engine <contract> @ <engine short sha>`.
3. Merge `sgl-engine` into your branch and open a pull request in your own repository. Git sees only what the engine
   changed since the last drop, so files you did not change update cleanly and only files changed on both sides
   conflict. Resolve those by keeping your logic and porting the engine change.
4. Run the tests, `sgl-id.sh` and `sgl-identity.py --check`, then merge.

Take the platform-owned files (`SglTools/Shared.GameLogic.Tests/platform/`, `SglTools/engine-contract.txt`,
`SglTools/sgl-id.sh`, `SglTools/sgl-identity.py`, the workflow) from the engine side as they are. After you merge a
change that touches both the engine's and your `.cs` files, run `--write` again: `SglIdentity.cs` is generated, so
resolve a conflict in it by regenerating, not by merging. You choose when to merge, so you decide which
contract version you run.

When an engine drop changes the contract (`contract=` in the new `SglTools/engine-contract.txt`), take the new
`engine-contract.txt` with the drop, then run the `--write` command again and commit `SglIdentity.cs`. Until you do,
`--check` fails and `sgl-ci` is red.
