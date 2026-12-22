# sgl-template release asset

Each `sgl-v*` tag gets one downloadable GitHub release asset: the exporter's output, packed as a single archive with a
checksum file. A customer downloads it, verifies it and extracts it into the root of their Unity project. No clone of
this repository and no shell script is needed on the customer's side.

For what the export contains and why, see [README.md](README.md). This file covers the archive, how it is built, how a
customer checks and imports it, and the human steps around it.

## What the asset is

Two files per tag, named from the `package.json` version and the engine contract version
(`engine-contract-version`, `MAJOR.MINOR`):

| File | Content |
|---|---|
| `sgl-template-<version>-contract<MAJOR.MINOR>.tar.gz` | The export of the tag, files only, paths relative to the Unity project root |
| `sgl-template-<version>-contract<MAJOR.MINOR>.tar.gz.sha256` | One line in `sha256sum` format: `<hex>  <archive file name>` |

Example for `sgl-v0.10.0` with contract `0.2`: `sgl-template-0.10.0-contract0.2.tar.gz`.

The archive holds exactly the entries `export.sh` writes, and nothing else:

- `Packages/com.rpgmmo.shared-gamelogic/` (the embedded SGL package, verbatim)
- `GameContent/`
- `SglTools/`
- `.github/workflows/sgl-ci.yml`

There is no `.zip`. Windows 10 and later extract `.tar.gz` with the built-in `tar.exe`, and one format keeps one
checksum and one file to trust.

## How it is produced

`tools/sgl-template/release-asset.sh <tag> <out-dir>` builds the asset from a tag:

1. It refuses a tag that is not `sgl-v*`, is not a tag ref, or whose `package.json` version differs from the tag minus
   `sgl-v`. This is the same rule as `verify-sgl-tag.yml`.
2. It runs `export.sh --ref <tag>` into a scratch directory. The export reads git objects of the tag, never the working
   tree.
3. It packs the scratch directory into the archive and writes the `.sha256` file next to it in `<out-dir>`.

The archive is byte-reproducible: the same tag gives the same bytes and the same checksum on every run and machine.
That comes from sorted entries, owner `0/0`, mtime set to the tag commit time, modes `0644` (files) and `0755`
(directories and scripts), `gzip -n` (no name or time in the gzip header), LF line endings from the export, and paths
relative to the project root with no absolute prefix. GNU tar is required (the GitHub `ubuntu` runner has it).

Tests: `tests/release_asset_test.sh` runs offline. It checks reproducibility across two runs, the exact file set
(the same allowed set as `export_test.sh`), the checksum, the refusals, and a negative self-check that proves the
equality assertion can fail.

## The workflow

`.github/workflows/sgl-template-release.yml` runs the steps above on GitHub:

- Trigger: a push of a tag matching `sgl-v*`, and `workflow_dispatch` with the input `tag`.
- It checks out the tag with full history, installs .NET 10 and runs `tests/export_test.sh` so the customer tests run
  instead of being skipped. Then it builds the asset with `release-asset.sh`.
- If no GitHub release exists for the tag, it creates one, titled `Shared.GameLogic <version>`, with UPM install notes.
  If the release exists, it uploads both files with `gh release upload --clobber`.
- Permissions: `contents: write`. Concurrency: one run per tag, no cancel of a running upload.

Limits:

- Tags that `publish-shared-gamelogic.yml` pushes with `GITHUB_TOKEN` do not start other workflows. For those tags the
  owner runs `workflow_dispatch` by hand. The runbook (`backend/docs/RELEASE-RUNBOOK.md`, Step 1) says `sgl-v*` tags
  are usually pushed by hand on `develop`, and that push does start this workflow.
- A tag whose commit is older than `release-asset.sh` is not supported. The workflow runs the script of the checked-out
  tag, and that tag does not have it. Dispatch cannot build an asset for such a tag.

## How a customer verifies the asset

Download both files into one directory. Check the checksum before the first use.

Linux:

```sh
sha256sum -c sgl-template-0.10.0-contract0.2.tar.gz.sha256
```

macOS:

```sh
shasum -a 256 -c sgl-template-0.10.0-contract0.2.tar.gz.sha256
```

Windows PowerShell (compare the printed hash with the hex in the `.sha256` file):

```powershell
Get-FileHash -Algorithm SHA256 .\sgl-template-0.10.0-contract0.2.tar.gz
Get-Content .\sgl-template-0.10.0-contract0.2.tar.gz.sha256
```

The `sha256sum` and `shasum` commands print `OK` for a match. Any other output means the download is damaged or
changed: download it again, and do not use the archive.

## How a customer imports the asset

Extract the archive into the root of an existing Unity project (the folder that holds `Assets/` and `Packages/`).
The layout equals the `export.sh` layout, so the steps in [README.md](README.md) apply from here.

```sh
tar -xzf sgl-template-0.10.0-contract0.2.tar.gz -C /path/to/UnityProject
```

`tar.exe` on Windows 10 and later takes the same command (`-C C:\path\to\UnityProject`). Extract into a clean tree or
accept that the files of the archive overwrite files with the same path. The archive does not touch `Assets/`,
`ProjectSettings/`, `Packages/manifest.json` or the project's root `README.md` and `.gitignore`.

Unity then resolves `Packages/com.rpgmmo.shared-gamelogic/` as an embedded package on the next editor start. No
`manifest.json` entry and no git URL are needed.

## The Unity check

`tests/unity_import_test.sh <archive> [--unity <editor path>]` proves that a Unity 6 project accepts the archive:

1. It creates a clean Unity 6 project in a temp directory with `-batchmode -createProject`.
2. It extracts the archive into the project root.
3. It opens the project with `-batchmode -quit -logFile`.
4. It fails on any `error CS` line in the log, on a missing `com.rpgmmo.shared-gamelogic` embedded entry in
   `Packages/packages-lock.json`, or on a non-zero Unity exit code.

The last output line is `unity_import_test: PASS`, `unity_import_test: FAIL <reason>` or
`unity_import_test: NOT_RUN <reason>`. `NOT_RUN` means no Unity editor was found; it is not a pass.

This check is a **human step**. Unity batch mode needs a licensed editor on a machine the owner controls, so CI does
not run it and it is not part of `sgl-template-release.yml`. Run it once on the first asset of a new contract version
and after any change to the layout.

## Human gates

| Gate | Who | What |
|---|---|---|
| Tag push | Owner | `git push origin sgl-vX.Y.Z` on `develop` (Step 1 of the runbook). This starts the workflow. |
| `workflow_dispatch` of `sgl-template-release.yml` | Owner | Needed for tags pushed by `publish-shared-gamelogic.yml` and for any rebuild of an asset. |
| First real release upload | Owner | The first run on a real tag creates a public release or changes one. Check the two files and the notes before announcing it. |
| Unity import check | Owner | `unity_import_test.sh` on a licensed machine, see above. |
