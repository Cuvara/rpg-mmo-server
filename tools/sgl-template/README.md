# sgl-template exporter (owner documentation)

This tool exports the engine's Shared.GameLogic (SGL) as a drop-in for a customer's Unity client project. ADR 0002
(Cuvara/hosting-platform, `docs/decisions/0002-customer-game-logic-deploy.md`, as amended with API 0.3.0) defines the model:
a customer keeps the SGL **inside their own Unity client project** as an embedded package folder plus a content
folder, and integrates through the Cuvara packages (com.cuvara.netcode and the others). The hosting builder reads
only the two paths the customer names in the Hub connection (`sgl_path`, `content_path`).

No template repository is needed and none is created. IndieRPGMMOAdventure (public) is the reference client for how a
Unity project uses the Cuvara packages. The tool directory keeps its name `sgl-template` so the history of this PR stays
readable; "template" here means "the files a customer starts from".

Related documents: the customer authoring guides ([template/SglTools/docs/guides/README.md](template/SglTools/docs/guides/README.md):
add a skill, an item, an enemy, change a rule hook) are exported with the template. The release archive built from an
`sgl-v` tag is described in [RELEASE-ASSET.md](RELEASE-ASSET.md).

## What the exporter does

`export.sh <out-dir> [--ref <git-ref>]` writes a fresh directory. It reads only git objects of the ref (default
`HEAD`), never the working tree. The same ref always gives the same export. A relative `<out-dir>` is resolved
against the caller's current directory.

The out-dir must not exist or must be empty. Otherwise the script exits non-zero and writes nothing. An unknown ref
also fails, and so does a ref older than this layout.

## Exported layout

Export into a new or empty directory, never into a Unity project (the script refuses a non-empty directory). The
export's layout mirrors a Unity project root; its contents are then copied into the project root. Exactly these
entries, nothing else:

| Path | Source |
|---|---|
| `Packages/com.rpgmmo.shared-gamelogic/` | `backend/gameserver-dotnet/Shared.GameLogic` of the ref, verbatim (every file, including `.meta`, `.asmdef`, `package.json`, `GoldenVectors/`). Default SGL path. |
| `GameContent/` | `backend/content` of the ref. Default content path. |
| `SglTools/Shared.GameLogic.Tests/` | `template/SglTools/Shared.GameLogic.Tests` (customer xUnit tests plus the platform-owned `platform/` projects) |
| `SglTools/README.md`, `SglTools/.gitignore`, `SglTools/sgl-id.sh`, `SglTools/sgl-golden.sh` | `template/SglTools/` |
| `SglTools/sgl-identity.py` | `template/SglTools/sgl-identity.py`, a verbatim copy of `tools/sgl-identity/sgl-identity.py` (the export test asserts byte equality) |
| `SglTools/engine-contract.txt` | generated (see below) |
| `.github/workflows/sgl-ci.yml` | `template/.github/workflows/sgl-ci.yml` |

Files are copied byte for byte, with `core.autocrlf=false`. Because the package folder is verbatim, its git tree id
equals `git rev-parse <ref>:backend/gameserver-dotnet/Shared.GameLogic` (the SGL identity, ADR 0002 section 5).

### Why these folders

- **Package under `Packages/`**: a folder there with a `package.json` is a Unity embedded package. The project needs no
  git URL and no `manifest.json` entry, and the folder is the SGL exactly as the engine ships it, so the tree id holds.
  Nothing is added inside the package folder: an extra file would change the tree id, and Unity would import it.
- **`SglTools/` and `GameContent/` at the project root**: Unity imports only `Assets/` and `Packages/`, so top-level
  folders outside both are ignored by the Editor. No `.meta` files are generated there, the test `.cs` files are not
  compiled into the game, and `dotnet test` output stays out of the package. A `~`-suffixed folder inside the package
  would also be ignored by Unity, but it would change the package's tree id. Content stays outside `Assets/` because
  it is server data; Unity would otherwise add `.meta` files to it.
- **One tooling folder** keeps the drop-in to three folders plus the workflow file, and keeps the customer's own
  root `README.md` and `.gitignore` untouched.
- **The workflow** must live in the repository's `.github/workflows/`; it has `UNITY_PROJECT` and `SGL_PATH` variables
  for a Unity project in a subfolder or a non-default package folder.

The platform test projects take the SGL folder from the MSBuild property `SglPath` (relative to the Unity project root,
default `Packages/com.rpgmmo.shared-gamelogic`, set in `platform/Directory.Build.props`) and bake its `GoldenVectors`
path into the test assembly.

## Run the exporter and the check

```bash
bash tools/sgl-template/export.sh /tmp/sgl-export            # export HEAD
bash tools/sgl-template/export.sh out/sgl --ref develop       # relative out-dir: resolved against the current dir
bash tools/sgl-template/tests/export_test.sh                  # the check
```

Both work in Git Bash on Windows and on Linux. The check exports `HEAD` (so commit your changes first), then asserts:

- the export contains exactly the allowed files, and names any other file (a negative self-check proves this
  assertion can fail);
- the package folder's files are byte-identical to the git blobs, and the committed export's package tree id equals
  the engine's `Shared.GameLogic` tree id;
- `SglTools/sgl-id.sh` prints the path, tree id and version, with the default path and with an explicit path
  (including a moved package folder and a Unity project in a subfolder), and fails on a wrong path;
- the SGL path and the content path hold no symlink, no submodule and no Git LFS pointer (the builder rejects all
  three there);
- `SglTools/sgl-identity.py` is byte-identical to `tools/sgl-identity/sgl-identity.py`, `--check` passes on the exported
  package, and `--print` on it equals `--print` on the engine's `Shared.GameLogic` (one content id for both copies);
  a stale copy (one `.cs` file edited) must fail `--check`; needs a working `python3`, `python` or `py` (override with
  `PYTHON=`), else `NOT_RUN sgl-identity` is printed;
- `SglTools/engine-contract.txt` has `contract` and `engine_commit` and no other key;
- in the exported tree `SglTools/sgl-identity.py --sgl-dir <package> --check` passes (it reads `engine-contract.txt`
  next to the script), the exported `SglIdentity.cs` `EngineContract` equals the `contract=` value of
  `engine-contract.txt`, and a changed `contract=` makes `--check` fail (`NOT_RUN` without Python, like the other
  `sgl-identity` steps);
- a relative out-dir lands under the caller's current directory;
- exporting into a non-empty directory is refused and changes nothing; an unknown `--ref` fails;
- the exported workflow has no `SGL_SCAN_TOKEN`, uses the scanner image by digest, pins actions by SHA and names the
  Unity secrets;
- if `dotnet` is on PATH, the customer tests pass, with the default `SglPath` and with `-p:SglPath=` for a moved
  package folder. A run with 0 passed tests is a failure. Without dotnet the line `NOT_RUN dotnet-test: dotnet not on
  PATH` is printed.

The last line is `export_test: N passed, M failed[, dotnet-test NOT_RUN]`. The exit code is non-zero on any failure.

## Giving the export to a customer

1. Export into a new, empty directory at the engine ref you support:
   `bash tools/sgl-template/export.sh /tmp/sgl-<contract>-<sha> --ref <ref>`.
2. Hand over the folder (archive or a release asset). The customer copies it into their Unity project root as
   described in `SglTools/README.md` and removes any `com.rpgmmo.shared-gamelogic` git URL from `manifest.json`.
3. Name each export with the contract version and the engine commit (for example `contract 0.3, engine <short sha>`).

## How engine updates reach customers

Each engine update is a new export at a newer engine commit. The customer replaces the three folders (and the
workflow file) on a dedicated vendor branch that only holds pristine exports, then merges that branch into their own
branch through a pull request. Because the vendor branch records each drop as a commit, git computes a three-way merge
against the previous drop: files the customer did not change update cleanly, and only files changed on both sides
conflict. The customer chooses when to merge, so they decide which contract version they run. Platform-owned files
(`SglTools/Shared.GameLogic.Tests/platform/`, `SglTools/engine-contract.txt`, `SglTools/sgl-id.sh`, `SglTools/sgl-identity.py`, the workflow)
are taken from the engine side as they are. Step by step: `SglTools/README.md`, "Updating from the engine".

## SGL content id

The package carries `SglIdentity.cs` (generated; `SglIdentity.Id`, `SglIdentity.Version`, `SglIdentity.EngineContract`). The id is a content hash of
the package's `*.cs` files, independent of line endings and `.meta` files, so the engine's folder and a customer copy
give the same id. Record format and rationale: `backend/gameserver-dotnet/docs/DESIGN.md`. The generator is
`tools/sgl-identity/sgl-identity.py`; the template ships a verbatim copy as `SglTools/sgl-identity.py`, and the customer
workflow `sgl-ci.yml` runs its `--check`. When you change the generator, copy it over the template file again (the export
test fails on a difference). Regenerate the file in a customer project with:

```
python3 SglTools/sgl-identity.py --sgl-dir Packages/com.rpgmmo.shared-gamelogic --write
```

Engine side: `python3 tools/sgl-identity/sgl-identity.py --write`.

`SglIdentity.EngineContract` is the engine contract `MAJOR.MINOR` the SGL targets, compiled into the package. It is not
part of the content id. The tool reads it from, in order: `--engine-contract-file`; `tools/sgl-template/engine-contract-version`
(engine tree); `SglTools/engine-contract.txt` next to the script (customer tree, written by the exporter). A copy
therefore regenerates `SglIdentity.cs` with the contract of the engine drop it came from, and `--check` fails when
`EngineContract` is stale. The engine compares it with its own contract: same MAJOR, server MINOR at least the SGL's.
After you take an engine drop that changes the contract, replace `engine-contract.txt` with the new export and run
`--write` again.

## engine-contract.txt

```
# Engine contract this SGL targets (ADR 0002 section 1). Written by the sgl-template exporter.
contract=0.3
engine_commit=<40-hex commit of the exported ref>
```

- Format: `key=value`, `#` comments, LF line endings. No other keys.
- `contract` is `MAJOR.MINOR`, read from `tools/sgl-template/engine-contract-version`.
- **Contract 0.2 is the first version the engine gates on.** ADR 0002 section 1 defines the scheme. 0.2 is the engine hook
  contract (ADR-35): the engine reaches game rules only through `Shared.GameLogic.EngineHooks`, and the tests in
  `backend/gameserver-dotnet/GameServer.Tests/Contract/` (compat check and stub gate) enforce it. Bump
  `engine-contract-version` when the contract changes: MINOR for an additive change (a new hook or frozen member), MAJOR
  for a removed or changed one. 0.3 adds the customer command hook `CommandHooks`, its value types (`CommandContext`,
  `CommandReply`, `CommandOutcome`) and the customer opcode range constants in `GameplayOpcodes` (ADR-36). The value of `engine-contract.txt` in a customer's project is the contract their SGL was
  exported against.
- `SglTools/sgl-identity.py` also reads it (default source of `SglIdentity.EngineContract`, see "SGL content id"), so
  the customer's `--write` and `--check` need this file next to the script. Only the `contract=` line is used.
- It lives in `SglTools/`, outside the SGL and content paths, so the builder does not read it. The engine learns the
  contract an SGL targets from the compiled `SglIdentity.EngineContract`, not from this file.

## What the customer may edit

The customer owns the rule bodies. The engine is compiled against the customer's SGL, so these are the limits:

- **May edit:** every rule body. That means the hook bodies in `Shared.GameLogic/EngineHooks/` (`CombatHooks`,
  `StatusHooks`, `TuningHooks`, `ContentHooks`, `CommandHooks`), the rule code they call (`GameConstants`, `CombatLogic`,
  `AbilityLogic`, `HitboxHistory`, `StatusSet`, `ContentValidation`, `EconomyLevels`, `MapGeometryValidation`), and the
  values of `GameConstants`, except what `DefaultTickRate` means (below).
- **May not change:** the names, signatures and parameter modifiers (`in`, `ref`, `out`) of the hooks, and the shapes of
  the class (a) members listed in `backend/gameserver-dotnet/Shared.GameLogic.Contract/contract-baseline.txt` (component
  and value structs, content schema types, command-channel codes, snapshot field bits, map geometry, simulation entry
  points). `GameConstants.DefaultTickRate` is a class (a) contract constant: the client derives its integration step from
  it and it is a default-parameter value, so it stays a `const` with its meaning (ticks per second).
- **`SglIdentity` is generated, not edited.** It is class (g) in the engine contract: the engine reads
  `SglIdentity.Id`, `SglIdentity.Version` and `SglIdentity.EngineContract`, whose values change with every SGL edit or
  engine drop, so they are not in the baseline.
  The customer regenerates the file with `SglTools/sgl-identity.py`; an SGL without it fails the engine's stub gate.
- **A hook value is never a `const`.** It is a static property or method. A `const` is inlined into the engine and
  breaks the stub.
- The engine's own server defaults (AOI radius, keyframe interval, default map size) are not SGL rules. The engine has
  its own copies in `GameServer/Server/ServerDefaults.cs`; the `GameConstants` members of the same names stay for the
  client.
- **How to check:** the stub gate (`StubProofGateTests.Engine_compiles_against_the_class_a_stub`) compiles the engine
  against a stub SGL with only the class (a) members and lists every error, so it shows what the engine needs. The compat
  check (`ContractCompatTests`) fails, naming the member, when a baseline member is removed or changed. Both run in the
  engine's ordinary `dotnet test`. Details: `backend/gameserver-dotnet/docs/SGL-ENGINE-CONTRACT.md` and ADR-35.

## SGL identity

`SglTools/sgl-id.sh [<sgl-path>] [<commit>]`, run from the Unity project root, prints:

```
sgl_path=<SGL folder relative to the repository root>
sgl_tree_id=<git tree id of that folder>
sgl_version=<version from its package.json>
```

It reads git objects only. As long as the customer has not edited the package, the tree id equals the engine's.

## Customer CI workflow

The export carries `.github/workflows/sgl-ci.yml`. It has three jobs. All actions are pinned by full commit SHA.

- `test` runs the customer golden-vector tests in `SglTools/`.
- `sgl-scan` runs the published scanner image against the package folder. It needs no token and no private checkout.
  The image comes from the job env `SGL_SCAN_IMAGE`: the repository variable `SGL_SCAN_IMAGE` if set, else the template
  default `ghcr.io/cuvara/sgl-scan@sha256:` followed by 64 zeros. That default is a placeholder. The platform replaces
  it with the published digest after the owner publish gate. While the placeholder is in place, or the reference is not
  pinned by `@sha256:<64 hex>`, the job fails with an error that says so. It never skips. The job mounts
  `$UNITY_PROJECT/$SGL_PATH` read-only at `/scan/Shared.GameLogic` and runs
  `docker run --rm --network none --read-only ... /scan`. Exit code 0 is clean, 1 is findings, 2 is a usage or compile
  error. The job fails on 1 and 2.
- `unity-client` is the customer gate. It is a real compile with `game-ci/unity-builder` (v6.0.1), target
  `StandaloneLinux64`. The Unity version is read from `ProjectSettings/ProjectVersion.txt` (`m_EditorVersion`) of
  `UNITY_PROJECT`. The `Library` cache is keyed on `Packages/packages-lock.json`. The build output is not uploaded. If
  a required secret is missing, the job fails with an error that names every missing one.

What the customer sets:

| Name | Kind | Required | Meaning |
|------|------|----------|---------|
| `UNITY_LICENSE` | repository secret | yes | Unity license for game-ci activation |
| `UNITY_EMAIL` | repository secret | yes | Unity account email |
| `UNITY_PASSWORD` | repository secret | yes | Unity account password |
| `SGL_SCAN_IMAGE` | repository variable | no | Overrides the scanner image reference. It must be pinned by digest |
| `UNITY_PROJECT` | workflow env | no | Unity project folder, when it is not the repository root |
| `SGL_PATH` | workflow env | no | Package folder inside the Unity project, when it was moved |

Activation steps for the Unity secrets: https://game.ci/docs/github/activation

The published image is `ghcr.io/cuvara/sgl-scan`, always used by digest. The digest is pending the owner publish gate:
dispatch of `sgl-scan-image.yml` in `Cuvara/hosting-platform`, the package made public, the digest recorded (see
`builder/sgl-scan/README.md`, section "Publication", in that repository). The scanner is defence in depth. It is not a
sandbox.

## Limitations

- A customer `NuGet.config` or `global.json` above `SglTools/Shared.GameLogic.Tests/platform/` is not shadowed for
  local runs. The platform's own `Directory.Build.props`, `Directory.Build.targets` and `Directory.Packages.props`
  only cover files below `platform/`. The hosted platform build ignores customer build files anyway.
- Golden vector generators are shipped for seven files (`vec2`, `movement`, `combat`, `validation`, `motor3d`, `projectile`, `hitbox_rewind`), run with `SglTools/sgl-golden.sh`. `aoi.json`, `snapshot_merger.json`, `command_opcodes.json` and `custom_fields.json` have no generator and are replay-only.
- The CI workflow has not run in real CI yet. The `sgl-scan` job fails until the image digest is published. The
  `unity-client` job needs a Unity license.
- `Shared.GameLogic.csproj` inside the package is exported only to keep the tree id identical. Platform builds and
  the customer tests never use it; they use `SglTools/Shared.GameLogic.Tests/platform/Sgl.Platform.csproj`.
