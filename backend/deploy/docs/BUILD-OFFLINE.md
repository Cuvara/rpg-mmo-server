# Offline game server build

`deploy/docker/Dockerfile.gameserver-dotnet.offline` builds the NativeAOT game server image
with a substituted `Shared.GameLogic` (SGL), for example a customer's SGL. The compile step
runs with no network. `deploy/docker/build-offline.sh` drives the build.

This implements ADR 0002 section 3 step 7 and Follow-up 16 of the hosting-platform
repository.

## What it does not change

- `deploy/docker/Dockerfile.gameserver-dotnet` is untouched. Its image is the same as before.
- `.github/workflows/publish-images.yml` is untouched. It triggers on `backend/deploy/docker/**`,
  so merging the new files starts a publish run. That run builds the existing Dockerfile,
  and the image it publishes does not change.
- `backend/gameserver-dotnet/` is untouched.

## Stages

The build context is `backend/`. BuildKit is required (named contexts and
`RUN --network=none`).

| Stage | Base | Sees | Network |
|-------|------|------|---------|
| `sgl` | `scratch` | The SGL source tree. Default: `gameserver-dotnet/Shared.GameLogic/` from the context. Override with `--build-context sgl=<dir>`. | n/a (no `RUN`) |
| `prefetch` | `dotnet/sdk:10.0-alpine` | Platform files only: `Shared.GameLogic.csproj` and `GameServer.csproj` from the in-tree repo, and a platform `NuGet.config`. | Yes: nuget.org only |
| `compile` | `prefetch` | The platform `GameServer/` source, the SGL source from the `sgl` context, and the output of `prefetch`. | None for the publish step |
| `runtime` | `dotnet/runtime-deps:10.0-alpine-extra` | The published `/app` from `compile`, and `${CONTENT_DIR}/` (default `content`) copied to `/app/content`. | n/a |

`prefetch`:

- Installs `clang`, `build-base` and `zlib-dev` (needed by NativeAOT on Alpine), and `python3`
  for the SGL id check in `compile` (see "SGL content id check"). `runtime` has no Python.
- Writes `/platform-nuget.config` with `<clear />` and one source, `https://api.nuget.org/v3/index.json`.
- Runs `dotnet restore GameServer/GameServer.csproj -r linux-musl-x64 --packages /nuget`.
  This puts every package, including the ILCompiler and runtime packs, in `/nuget`.
- Saves the platform csproj in `/platform/` and the restore output (`obj/`) in
  `/platform/sgl-obj` and `/platform/gameserver-obj`.

`compile` then:

1. Copies in `GameServer/` and the `sgl` context as `Shared.GameLogic/`.
2. Deletes the customer build files and `bin/` and `obj/` directories (see below).
3. Copies the platform `Shared.GameLogic.csproj` back and restores the platform `obj/` folders.
4. Runs the publish step under `RUN --network=none`.

`runtime` has the same shape as the existing Dockerfile: non-root user 65532, `EXPOSE 9000/udp`
and `9101/tcp`, entrypoint `./GameServer`. The title label differs (it ends in "offline build").

## Network rules

- **Prefetch** is the only stage with network. It sees no customer file, so a customer cannot
  influence what is fetched. The only NuGet source is nuget.org. The stage has other network
  use that the customer cannot influence either: `apk add` contacts the Alpine package mirrors,
  and the base image pulls (`dotnet/sdk`, `dotnet/runtime-deps`) contact mcr.microsoft.com.
- **Compile** runs the publish with `RUN --network=none`. The same `RUN` first makes two
  checks. (1) `ls /sys/class/net` must list only `lo`. (2) `wget` to
  `https://api.nuget.org/v3/index.json` must fail. A failed `wget` alone is not proof,
  because it can fail for other reasons (no TLS helper, no DNS). If either check shows a
  network, the step prints `NETWORK_AVAILABLE` and fails the build. If both pass, it prints
  `OFFLINE_OK` and the publish continues. Look for `OFFLINE_OK` in the build log
  (the script uses `--progress=plain` for this).
- The publish uses `--no-restore` and `NUGET_PACKAGES=/nuget`, so NuGet is never called.

### Why customer build files are discarded

MSBuild and NuGet run code, fetch from the network and read files based on the project tree.
A customer `.csproj`, `.props` or `.targets` can run arbitrary tasks, a customer `NuGet.config`
can add package sources, and a customer `.resx` can name any path (a `ResXFileRef`) that
MSBuild reads at build time and embeds in the assembly. So the customer contributes C# source
files only, and the strip is an allowlist, not a list of bad names.

Before the publish, the `compile` stage runs these commands on the SGL tree:

```
find Shared.GameLogic -type l -delete
find Shared.GameLogic ! -type f ! -type d -delete
find Shared.GameLogic -type f ! -name '*.cs' -delete
find Shared.GameLogic \( -name bin -o -name obj \) -type d -prune -exec rm -rf {} +
```

1. It deletes every symbolic link first. A named context keeps symlinks and MSBuild follows
   them, so a symlink called `Directory.Build.targets` would be imported, and the copy of the
   platform csproj would write through a symlink called `Shared.GameLogic.csproj`.
2. It deletes every entry that is neither a regular file nor a directory: FIFOs, sockets
   and device nodes. A FIFO called `Directory.Build.props` is not a regular file, so the
   next step would keep it, and MSBuild would block forever reading it.
3. It deletes every regular file whose name does not end in `.cs` (case-sensitive, so
   `Upper.CS` goes too). Nothing is matched by name, so no list can be incomplete. The files
   this removes include, for example: `*.resx`, `*.csproj`, `*.csproj.user` (MSBuild imports
   it unconditionally), `*.props`, `*.targets`, `Directory.Build.*`, `NuGet.config`,
   `global.json`, `*.globalconfig`, `.editorconfig`, `*.rsp`, `*.sln`, `*.slnx`, and data
   files such as `*.json`, `*.meta`, `*.asmdef`, `*.md` and `*.proto`.
4. It deletes all `bin/` and `obj/` directories.

The platform `Shared.GameLogic.csproj` is then copied back. The platform restore output is
also put back, so a customer cannot forge `project.assets.json`. The platform csproj has no
`EmbeddedResource`, `Content` or `None` item that needs a non-`.cs` file, so the strip does
not change what compiles.

A customer SGL that needs a NuGet package the platform restore did not fetch fails to compile.
That is intended.

## Labels

The `runtime` stage sets these labels. The `ARG`s are declared after the `COPY` lines, so a new
revision or build id does not invalidate the AOT layers.

| Label | Build arg | Value |
|-------|-----------|-------|
| `org.opencontainers.image.revision` | `GIT_REVISION` | Engine commit. Script default: `git rev-parse HEAD` of `backend/`, else `unknown`. |
| `io.cuvara.sgl.id` | `SGL_ID` | SGL content id, `sgl1-sha256:<hex>`, the value the customer's `SglIdentity.cs` declares. Checked by the script and by the `compile` stage (see "SGL content id check"). `unknown` without the build arg. |
| `io.cuvara.sgl.tree-id` | `SGL_TREE_ID` | Identity of the SGL source tree (see below). |
| `io.cuvara.sgl.tree-id-kind` | `SGL_TREE_ID_KIND` | `git-tree` or `sha256-files`. States how the id was computed. |
| `io.cuvara.sgl.version` | `SGL_VERSION` | The `version` field of the SGL `package.json`, else `unknown`. |
| `io.cuvara.build.id` | `BUILD_ID` | Unique id of the build run. Script default: UTC timestamp plus 4 random bytes in hex, for example `20261208T101500Z-1a2b3c4d`. |

The image also keeps `org.opencontainers.image.title` and `org.opencontainers.image.source`.
Without the build args, every provenance label is `unknown`.

`io.cuvara.sgl.id` and `io.cuvara.sgl.tree-id` answer different questions. The content id
is a hash of the `.cs` files that compile, and the game server compares it with the id of
the other side at join. The tree id is provenance only: it identifies the input directory
(including files the strip later deletes) and is never compared.

### SGL tree id

- `git-tree`: the SGL directory is inside a git work tree and
  `git status --porcelain --no-renames --ignored --untracked-files=all -- <dir>` shows nothing outside
  `bin/` and `obj/`. So there is no modified, untracked or git-ignored file, and a user
  setting such as `status.showUntrackedFiles=no` has no effect. The id is
  `git rev-parse HEAD:<path of the directory relative to the repo top>`.
  If the directory is the repo top, the id is `git rev-parse HEAD^{tree}`.
- `sha256-files`: any other case (not a git work tree, or anything shown by that status
  command, or the command fails).
  The id is the sha256 of a byte stream. The stream has one record per regular file under the
  directory, excluding `bin/`, `obj/` and `.git/` directories. Records are sorted by relative
  path with `LC_ALL=C`. Each record is:

  ```
  <relative path> NUL <sha256 of the file content> LF
  ```

  Relative paths have no leading `./`.

The tree id is computed on the whole directory. It covers files that `compile` later discards
(for example a customer csproj), so it identifies the input, not the compiled source set.

Read the labels from an image:

```bash
docker image inspect rpg-mmo/gameserver-dotnet:offline-dev --format '{{json .Config.Labels}}'
docker image inspect rpg-mmo/gameserver-dotnet:offline-dev \
  --format '{{index .Config.Labels "io.cuvara.sgl.tree-id"}}'
```

## SGL content id check

The customer's `Shared.GameLogic/SglIdentity.cs` is checked in and carries
`public const string Id = "sgl1-sha256:...";`. The customer's Unity client compiles the same
file, so the server and every client report the same id. The build checks that the file is
fresh. It **never rewrites** `SglIdentity.cs`: a server id rewritten inside the image would
differ from the id compiled into every customer client, and every client would mismatch. The
customer regenerates the file where they own it, commits it, and builds again.

The id recipe is that of `tools/sgl-identity/sgl-identity.py`: `sgl1-sha256:` plus the sha256
over one record per `.cs` file under the package root (not `bin/` or `obj/`, not the root
`SglIdentity.cs`). A record is `<relative path with />` NUL `<sha256 of the file bytes with CRLF
replaced by LF>` LF, sorted by the UTF-8 bytes of the relative path.

Two checks run:

1. **Host pre-check in `build-offline.sh`**, before any `docker` call. The script reads the `Id`
   from `<sgl dir>/SglIdentity.cs` with `sed`. It exits 2 when the file is missing or has no
   `Id`. When a Python 3 runs (`PYTHON`, then `python3`, then `python`; each is tried, because
   the Windows Store `python3` alias can exist and fail), it recomputes the id over the regular,
   non-symlink `.cs` files and exits 2 on a mismatch. Without a working Python it prints a note
   and only the compile stage check runs. The id goes to the image as `--build-arg SGL_ID`.
   `--print-sgl-id` exits before this check, so it works without `SglIdentity.cs`.
2. **Authoritative check in the `compile` stage**, over the **stripped** tree (after the strip
   and before the publish). It uses the same recipe in `python3`, so it covers exactly the
   `.cs` files that compile. It compares the computed id with the file and with `SGL_ID`.

| Result | Where | Message |
|--------|-------|---------|
| File missing or no `Id` | script | `build-offline.sh: SglIdentity.cs is missing or carries no Id in <dir>; regenerate it ...` (exit 2) |
| Id differs from the files | script | `build-offline.sh: SglIdentity.cs is stale: it declares <id> but the .cs files in <dir> hash to <id>; regenerate it ...` (exit 2) |
| File missing or no `Id` | compile | `SGL_ID_MISSING: ...` with the computed id (build fails) |
| Id differs from the stripped tree | compile | `SGL_ID_STALE: SglIdentity.cs declares <id> but the stripped tree hashes to <id>. ...` (build fails) |
| `SGL_ID` build arg differs from the stripped tree | compile | `SGL_ID_ARG_MISMATCH: ...` (build fails) |
| All agree | compile | `SGL_ID_OK <id>` |

`SGL_ID` set to `unknown` or empty skips only the `SGL_ID_ARG_MISMATCH` comparison. The file
checks still run.

Every failure message carries the regenerate command. Run it where the SGL is owned, commit the
result and rebuild:

```bash
# customer repo
python3 SglTools/sgl-identity.py --sgl-dir <package dir> --write
# engine tree
python3 tools/sgl-identity/sgl-identity.py --write
```

## ENV and knobs of the image

The `runtime` stage sets this ENV from the same build args as the labels:

| ENV | From | Use |
|-----|------|-----|
| `GAMESERVER_SGL_TREE_ID` | `SGL_TREE_ID` | Reported by the game server on `/status` under `sgl.*`. Never compared. |
| `GAMESERVER_SGL_TREE_ID_KIND` | `SGL_TREE_ID_KIND` | Reported on `/status` under `sgl.*`. Never compared. |
| `GAMESERVER_BUILD_ID` | `BUILD_ID` | Reported on `/status` under `sgl.*`. Never compared. |

The SGL content id itself is not an ENV: it is compiled into the server from `SglIdentity.cs`.

The image does **not** set the two admission knobs. The deploy manifests own them:

| Knob | Values | Default when unset or empty |
|------|--------|-----------------------------|
| `GAMESERVER_REQUIRE_SGL_ID` | `0` or `1` | `0`: a join without an SGL id is admitted. |
| `GAMESERVER_SGL_MISMATCH` | `refuse` or `warn` | `refuse`: a join whose SGL id differs from the server's is refused. |

How the manifests pass them (same way as `GAMESERVER_MIN_PROTOCOL_VERSION`; an empty value means
the server default, so behaviour does not change):

- `docker-compose.yml` and `docker-compose.override.yml`:
  `GAMESERVER_REQUIRE_SGL_ID: ${GAMESERVER_REQUIRE_SGL_ID:-}` and
  `GAMESERVER_SGL_MISMATCH: ${GAMESERVER_SGL_MISMATCH:-}`.
- `k8s/app/50-fleet-map.yaml`, `k8s/app/60-fleet-dungeon.yaml` and
  `agones/fleet-map-dotnet-dev.yaml`: read the optional `gameserver-config` keys
  `require-sgl-id` and `sgl-mismatch`. A missing key leaves the variable unset.

## Script usage

Run from any directory:

```
backend/deploy/docker/build-offline.sh [--sgl DIR] [--tag TAG] [--build-id ID] [--revision SHA]
                                       [--content-dir DIR] [--timeout SECONDS] [--dry-run]
                                       [--print-sgl-id] [-h|--help]
```

| Option | Default | Meaning |
|--------|---------|---------|
| `--sgl DIR` | `backend/gameserver-dotnet/Shared.GameLogic` | SGL source directory, passed as `--build-context sgl=DIR`. |
| `--tag TAG` | `rpg-mmo/gameserver-dotnet:offline-dev` | Tag of the final image. The prefetch image gets `<TAG>-prefetch`. |
| `--build-id ID` | UTC timestamp and random suffix | Value of `io.cuvara.build.id`. |
| `--revision SHA` | `git rev-parse HEAD` of `backend/` | Value of `org.opencontainers.image.revision`. |
| `--content-dir DIR` | `content` | `CONTENT_DIR` build arg: content directory relative to `backend/`. |
| `--timeout SECONDS` | `3600` or `BUILD_OFFLINE_TIMEOUT` | Upper bound for each `docker build` step, run as `timeout --kill-after=30 SECONDS docker build ...`. A step that runs longer is killed and the script exits non-zero. `0` disables the bound. Without a `timeout` command the step runs unbounded and a warning is printed. |
| `--dry-run` | off | Print every command, run none of the `docker build` or `docker image inspect` commands. |
| `--print-sgl-id` | off | Print `<kind> <id>` for the SGL directory and exit. No docker call. |

The script runs two `docker build` commands, each under the `--timeout` bound, and prints
each as `+ <command>` first:

1. `--target prefetch`, tag `<TAG>-prefetch`. Restores NuGet packages.
2. The full build with `--build-context`, the build args and `--progress=plain`, tag `<TAG>`.

It then prints the image id and labels. It never runs `docker push`.

Examples:

```bash
# In-tree SGL (substitutes nothing)
backend/deploy/docker/build-offline.sh

# Customer SGL
backend/deploy/docker/build-offline.sh --sgl /work/customer/Shared.GameLogic \
  --revision "$(git -C backend rev-parse HEAD)" --build-id build-42 --tag tenant/gameserver:build-42

# Show the commands only
backend/deploy/docker/build-offline.sh --sgl /work/customer/Shared.GameLogic --dry-run

# Show the SGL tree id only
backend/deploy/docker/build-offline.sh --sgl /work/customer/Shared.GameLogic --print-sgl-id
```

## What the hosting-platform builder calls

```bash
build-offline.sh --sgl <checked-out customer SGL dir> \
                 --revision <engine sha> \
                 --build-id <platform build id> \
                 --tag <tenant tag>
```

The platform checks out the customer SGL, runs the script, and pushes the tagged image itself.
A stale or missing `SglIdentity.cs` makes the script exit 2 before any `docker` call; the customer
must regenerate and commit it first.
The script never pushes. The platform can compare `io.cuvara.sgl.tree-id` with its own record
of the customer commit to confirm which source went into the image.

## Limitations

- The image id depends on the build id, because it is a label in the image config. Two builds
  of the same inputs with different build ids have different image ids. To show that two SGL
  inputs give different compiled output, build both with the same `--build-id` (the image ids
  then differ only because of the SGL), or compare the sha256 of `/app/GameServer` in each
  image. Base image updates
  (`dotnet/sdk`, `dotnet/runtime-deps`) and nuget.org package updates between builds also
  change the result. The base images are tags, not digests.
- Bit-for-bit reproducibility is not claimed.
- The prefetch stage needs nuget.org. The restore is not pinned by a lock file here.
- The tree id of a `sha256-files` kind reflects the working tree, not a commit.
- The host pre-check recomputes the id only when a working Python 3 exists. The compile stage
  check always runs and is the authoritative one.
- The SGL must build with the platform `Shared.GameLogic.csproj` and the packages it restores.
