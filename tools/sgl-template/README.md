# sgl-template exporter (owner documentation)

This tool builds the customer SGL template from this repository. ADR 0002 (hosting-platform repository, `docs/decisions/0002-customer-game-logic-deploy.md`, section 2) defines what the template contains. Customers create their own game repository from it.

## What the exporter does

`export.sh <out-dir> [--ref <git-ref>]` writes a fresh directory. It reads only git objects of the ref (default `HEAD`), never the working tree. The same ref always gives the same export.

The out-dir must not exist or must be empty. Otherwise the script exits non-zero and writes nothing. An unknown ref also fails.

## Exported shape

Exactly these entries, nothing else:

| Path | Source |
|---|---|
| `Shared.GameLogic/` | `backend/gameserver-dotnet/Shared.GameLogic` of the ref, verbatim (every file, including `.meta`, `.asmdef`, `package.json`, `GoldenVectors/`) |
| `Shared.GameLogic.Tests/` | `tools/sgl-template/template/Shared.GameLogic.Tests` (customer xUnit tests plus the platform-owned `platform/` projects) |
| `content/` | `backend/content` of the ref (`game.json` and the content JSON) |
| `engine-contract.txt` | generated (see below) |
| `README.md`, `.gitignore`, `.github/workflows/sgl-ci.yml`, `scripts/sgl-id.sh` | `tools/sgl-template/template/` |

Files are copied byte for byte, with `core.autocrlf=false`.

## Run the exporter and the check

```bash
bash tools/sgl-template/export.sh /tmp/sgl-export            # export HEAD
bash tools/sgl-template/export.sh /tmp/sgl-export2 --ref develop
bash tools/sgl-template/tests/export_test.sh                 # the check
```

Both work in Git Bash on Windows and on Linux. The check exports `HEAD` (so commit your changes first), then asserts:

- the export contains exactly the allowed files, and names any other file (a negative self-check proves this assertion can fail);
- `Shared.GameLogic/` files are byte-identical to the git blobs;
- `scripts/sgl-id.sh` prints the same tree id and version as the engine repository;
- `engine-contract.txt` has `contract` and `engine_commit` and no other key;
- exporting into a non-empty directory is refused and changes nothing;
- an unknown `--ref` fails;
- if `dotnet` is on PATH, the customer tests pass (`Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj`). A run with 0 passed tests is a failure. Without dotnet the line `NOT_RUN dotnet-test: dotnet not on PATH` is printed.

The last line is `export_test: N passed, M failed[, dotnet-test NOT_RUN]`. The exit code is non-zero on any failure.

## Create the GitHub template repository (owner steps)

The exporter never creates a repository. You do this by hand.

1. Export a clean tree: `bash tools/sgl-template/export.sh /tmp/sgl-template`.
2. Create a new, empty repository in the Cuvara organization on GitHub (for example `Cuvara/sgl-template`). Do not add a README or license, so the first commit is the export.
3. In `/tmp/sgl-template` run `git init`, `git add -A`, `git commit -m "Initial export"`, add the remote and push the default branch.
4. Open Settings > General and tick "Template repository".
5. Visibility: choose private if the engine's `Shared.GameLogic` source must not be public, and give each customer read access to it directly (organization membership or outside-collaborator read access). The GitHub App of ADR 0002 section 2 is separate: it is the platform's access to the customer's repository, not the customer's access to the template. Choose public only if you accept that the source is public. Either way customers use "Use this template", not a fork. A fork of a public repository stays public and shares the network of the upstream, and the SGL source must stay inside the customer's own repository.

## How engine updates reach customers

Each template commit is one export. Title or tag it with the contract version and the engine commit (for example `contract 0.1, engine <short sha>`), so a customer can pick a version.

1. Re-export at the new engine ref: `bash tools/sgl-template/export.sh /tmp/sgl-next --ref <ref>`.
2. Replace the content of a working copy of the template repository with the export, commit it (with the title above) and push it. This is the new template state, at the engine contract version you choose.
3. First sync of a customer. A repository made with "Use this template" starts from one fresh commit and shares no history with the template, so a plain `git merge` is refused ("refusing to merge unrelated histories"). The customer does this once, on a branch:
   ```
   git remote add template <template-url>
   git fetch template
   git merge --allow-unrelated-histories template/main
   ```
   Every file that is identical on both sides merges cleanly. A file that differs is an add/add conflict. For files the customer has not changed, take the template side (`git checkout --theirs <file>`). For `Shared.GameLogic/` and `content/` files the customer changed, keep theirs (`git checkout --ours <file>`) and port the engine changes by hand. Then commit and open a pull request in the customer's own repository.
4. Later updates. After that merge the two histories share a base, so `git fetch template` and `git merge template/<branch-or-tag>` are ordinary merges (only files changed on both sides conflict). The customer opens each as a pull request in their own repository at the contract version they choose, reviews and merges it themselves.
5. The platform-owned files (`Shared.GameLogic.Tests/platform/`, `.github/workflows/sgl-ci.yml`, `scripts/`) come from the template and should be taken as is.

The customer chooses when to merge, so a customer decides at which contract version they run. (The merge behaviour above was checked in a throwaway repository: plain merge refused, `--allow-unrelated-histories` conflicts only on files that differ, and the next merge is ordinary.)

## engine-contract.txt

```
# Engine contract this repository targets (ADR 0002 section 1). Written by the sgl-template exporter.
contract=0.1
engine_commit=<40-hex commit of the exported ref>
```

- Format: `key=value`, `#` comments, LF line endings. No other keys.
- `contract` is `MAJOR.MINOR`, read from `tools/sgl-template/engine-contract-version`.
- **Contract 0.1 is PROVISIONAL.** No engine contract version exists yet. ADR 0002 section 1 defines the scheme, but the engine does not publish a version. Change the value in `engine-contract-version` when one exists.
- `engine_commit` is the commit of the engine repository that was exported.

## SGL identity

`scripts/sgl-id.sh [<commit>]` prints two lines:

```
sgl_tree_id=<git tree id of Shared.GameLogic/>
sgl_version=<version from Shared.GameLogic/package.json>
```

It reads git objects only. Because `Shared.GameLogic/` is exported verbatim, the exported tree id equals `git rev-parse <ref>:backend/gameserver-dotnet/Shared.GameLogic` in the engine repository, as long as the customer has not edited it.

## Customer CI notes

- The `sgl-scan` job checks out `Cuvara/hosting-platform` at a pinned commit. That repository is private, so the job needs a read token in the repository secret `SGL_SCAN_TOKEN`. Without the secret the job does not fail, so customers without the token still get the tests; it is skipped visibly instead: a `::warning::` annotation and a line `sgl-scan SKIPPED: SGL_SCAN_TOKEN not set` in the job summary.
- The `unity-client` job is a placeholder. It prints what the customer must wire for their own Unity client.

## Limitations

- A customer `NuGet.config` or `global.json` above `Shared.GameLogic.Tests/platform/` is not shadowed. The platform's own `Directory.Build.props`, `Directory.Build.targets` and `Directory.Packages.props` only cover files below `platform/`. The hosted platform build ignores customer build files anyway (ADR 0002 section 2).
- Golden vector generators are not shipped. Customers regenerate vectors their own way. The tests replay the vector files in `Shared.GameLogic/GoldenVectors/`.
- The unity-client CI job is a placeholder.
- `Shared.GameLogic/Shared.GameLogic.csproj` is in the export only to keep the tree id identical and for Unity parity. Platform builds and the template tests never use it. They use `Shared.GameLogic.Tests/platform/Sgl.Platform.csproj`.
- A ref older than this tool fails with a clear error, because the template files are read from the ref.
