# Throwaway customer repository proof

## Purpose

The customer CI template `.github/workflows/sgl-ci.yml` (exported by `tools/sgl-template/export.sh`) has never run in a
real customer-shaped repository. This document describes the proof: generate a minimal Unity 6 project that holds the
exported SGL, push it to a private throwaway repository, and record that the three CI jobs are green:

- `Golden vector tests` (`dotnet test` of the SGL tests including golden vectors, the SGL identity step and the SGL
  content id check),
- `Banned-API scan (sgl-scan)` (the public scanner image, run by digest),
- `Unity client compile check (customer gate)` (a game-ci build of the project).

The proof needs three human gates. They run in the order below. Nothing in this document creates a repository, a tag or
a secret on its own.

## What the generator produces

Interface (exact):

```
bash tools/sgl-template/throwaway/make-throwaway.sh <out-dir> \
    [--ref <server ref>] [--netcode-tag <tag>] [--netcode-repo <path|url>] \
    [--sample-ref <netcode ref>] [--unity-version <version>] [--git-init]
```

| Option | Default | Meaning |
|---|---|---|
| `<out-dir>` | required | Must not exist or must be empty |
| `--ref` | `HEAD` | Server ref that `export.sh` exports |
| `--netcode-tag` | newest `vX.Y.Z` tag of the Netcode repo | Tag used in the `com.cuvara.netcode` git URL |
| `--netcode-repo` | `https://github.com/Cuvara/Netcode.git` | Path or URL of the Netcode repo |
| `--sample-ref` | the tag | Netcode ref that `Samples~/Quickstart` is copied from |
| `--unity-version` | `6000.6.7f1` | Written to `ProjectSettings/ProjectVersion.txt` |
| `--git-init` | off | Makes a local git repository with one commit on `main` |

Output:

| Path | Content |
|---|---|
| `Packages/com.rpgmmo.shared-gamelogic/` | SGL package from `export.sh` |
| `GameContent/` | Content folder from `export.sh` |
| `SglTools/` | Customer tests, platform projects, identity tools from `export.sh` |
| `.github/workflows/sgl-ci.yml` | Customer CI workflow from `export.sh` |
| `Assets/Quickstart/` | Netcode `Samples~/Quickstart` verbatim with `.meta` files, used as the customer's own code |
| `ProjectSettings/ProjectVersion.txt` | `m_EditorVersion` set to the Unity version |
| `ProjectSettings/EditorBuildSettings.asset` | Build settings with the Quickstart scene |
| `Packages/manifest.json` | `com.cuvara.netcode` by git URL `#<tag>`, OpenUPM scoped registry for `com.cysharp` (UniTask) and `org.nuget` |
| `.gitignore`, `README.md` | Unity ignore rules and a short description |
| `THROWAWAY-INFO.txt` | Server, Netcode and sample refs and commits, `unity_version`, `pushable` |

The generator never creates a GitHub repository, never pushes and never reads secrets. `--git-init` only makes a local
commit. Its check is `tools/sgl-template/throwaway/make-throwaway_test.sh`.

## Human gates, in order

### Gate 0: a Netcode release with the Quickstart sample

Owner: the parent run lead creates tags.

The newest released Netcode tag, `v0.53.0`, contains neither `Samples~/Quickstart` nor `ConnectionProfile`. A Netcode
release that contains both must be tagged first. Until then `make-throwaway.sh` refuses the default tag. Passing
`--sample-ref <ref>` gives a PREP ONLY directory with `pushable=false` in `THROWAWAY-INFO.txt`. Do not push a PREP ONLY
directory: its manifest would pin a tag that lacks the sample's dependencies.

Record: the tag name and the Netcode commit it points to, in the Results table.

### Gate 1: publish the public sgl-scan image

Plan gate: `hp-sgl-scan-image`. Owner: the repository owner.

1. In `Cuvara/hosting-platform`, dispatch the publish workflow `sgl-scan-image.yml`.
2. Make the package `ghcr.io/cuvara/sgl-scan` public (GitHub, Packages, package settings, change visibility). The
   customer job runs `docker run` without a login, so a private package fails with an unauthorized pull error.
3. Read the digest, from the workflow output or from the registry:

   ```
   docker buildx imagetools inspect ghcr.io/cuvara/sgl-scan:<tag>
   ```

   Use the `Digest: sha256:<64 hex>` line.
4. Hand the digest to the throwaway repository as a repository variable (after Gate 2 created the repository):

   ```
   gh variable set SGL_SCAN_IMAGE --repo Cuvara/sgl-customer-ci-test --body 'ghcr.io/cuvara/sgl-scan@sha256:<digest>'
   ```

The template default is an all-zero placeholder digest. The `sgl-scan` job fails on it on purpose, so a missing variable
cannot give a false green.

Record: the digest in the Results table.

### Gate 2: the throwaway repository and the Unity secrets

Owner: the repository owner. Approval: `approved-by: owner, 2026-12-22, via parent run lead`.

1. Create the private repository:

   ```
   gh repo create Cuvara/sgl-customer-ci-test --private --description 'Throwaway customer CI proof for the SGL template'
   ```

2. Set the three Unity secrets. Activation steps: https://game.ci/docs/github/activation

   ```
   gh secret set UNITY_LICENSE --repo Cuvara/sgl-customer-ci-test < <path to the .ulf file>
   gh secret set UNITY_EMAIL --repo Cuvara/sgl-customer-ci-test
   gh secret set UNITY_PASSWORD --repo Cuvara/sgl-customer-ci-test
   ```

   `UNITY_EMAIL` and `UNITY_PASSWORD` prompt for the value. Never put a value on the command line and never write one
   to a file inside a repository.

3. Verify without printing values:

   ```
   gh secret list --repo Cuvara/sgl-customer-ci-test
   gh variable list --repo Cuvara/sgl-customer-ci-test
   ```

   Expect `UNITY_LICENSE`, `UNITY_EMAIL`, `UNITY_PASSWORD` as secrets and `SGL_SCAN_IMAGE` as a variable once Gate 1 is
   done.

Record: the repository name and visibility.

### Gate 3: generate, push and record the run

Owner: the agent, after Gates 0, 1 and 2 are confirmed done.

```
bash tools/sgl-template/throwaway/make-throwaway.sh /tmp/sgl-throwaway --git-init
grep '^pushable=' /tmp/sgl-throwaway/THROWAWAY-INFO.txt     # must print pushable=true
cd /tmp/sgl-throwaway
git remote add origin https://github.com/Cuvara/sgl-customer-ci-test.git
git push -u origin main
gh run list --repo Cuvara/sgl-customer-ci-test --workflow sgl-ci --limit 1
gh run watch <id> --repo Cuvara/sgl-customer-ci-test
gh run view <id> --repo Cuvara/sgl-customer-ci-test --json jobs
```

If `pushable=false`, stop. Do not push.

Record: fill the Results table from `gh run view`, then report to the run lead.

## Local check

Run before Gate 3. Last local run: 2026-12-22, Windows (Git Bash), server branch `feat/sdk/s9-dx-sdk-sv-throwaway-ci`, Netcode sample from `feat/sdk/s9-dx-sdk` (PREP ONLY, `pushable=false`, because no released Netcode tag ships Quickstart yet).

| Check | Result |
|---|---|
| `bash tools/sgl-template/throwaway/make-throwaway_test.sh` | `make-throwaway_test: 40 passed, 0 failed` |
| `dotnet test` of the generated directory's SGL tests | `Passed=219 Failed=0` (SGL tests and golden vectors, platform test project) |

## Results

| Item | Value |
|---|---|
| Date | not run yet |
| Server commit | not run yet |
| Netcode tag | not run yet |
| sgl-scan image digest | not run yet |
| Run URL | not run yet |
| Golden vector tests job (SGL tests + golden vectors, passed count) | not run yet |
| SGL identity / content id | not run yet |
| sgl-scan job | not run yet |
| Unity client compile job | not run yet |

## Known limits

- The compile check builds `StandaloneLinux64` with game-ci. The `Library` cache is keyed on
  `Packages/packages-lock.json`. That file is absent on the first run, so the first run has a cold cache and is slow.
- Quickstart uses the legacy `Input` class. It compiles regardless of the active input handling setting.
- The proof shows that the template workflow works in a customer-shaped repository. It does not measure build time or
  prove a customer's own project compiles.
- The repository is throwaway. The owner can delete it after the result is recorded.
