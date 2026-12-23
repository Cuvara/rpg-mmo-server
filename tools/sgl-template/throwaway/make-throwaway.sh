#!/usr/bin/env bash
# Build the throwaway customer repository directory for the SGL customer-CI proof (see tools/sgl-template/docs/THROWAWAY-RUN.md).
# The result is a minimal Unity 6000.6 project that a customer would have: the Netcode package by git URL at a released tag,
# the Quickstart sample as the customer's own code, plus the export.sh drop-in (SGL package, GameContent, SglTools, sgl-ci.yml).
# It only writes files into <out-dir> (and, with --git-init, one local commit). It never creates a GitHub repository,
# never adds a remote, never publishes anything and never reads secrets or the environment of the customer CI.
# Usage: make-throwaway.sh <out-dir> [--ref <server git ref>] [--netcode-tag <tag>] [--netcode-repo <path or git URL>]
#                          [--sample-ref <netcode ref>] [--unity-version <ver>] [--git-init]
#   --ref            rpg-mmo-server ref the export reads (default HEAD)
#   --netcode-tag    released com.cuvara.netcode tag the manifest pins (default: newest vMAJOR.MINOR.PATCH tag of --netcode-repo)
#   --netcode-repo   Netcode repository: a local path or a git URL (default https://github.com/Cuvara/Netcode.git)
#   --sample-ref     Netcode ref the Quickstart sample is read from (default: the netcode tag). A different ref makes
#                    the directory PREP ONLY (pushable=false in THROWAWAY-INFO.txt): the manifest pin and the code would disagree.
#   --unity-version  Unity editor version written to ProjectSettings/ProjectVersion.txt (default 6000.6.7f1)
#   --git-init       git init -b main in <out-dir> and make one local commit
set -euo pipefail

usage() { echo "usage: $0 <out-dir> [--ref <git-ref>] [--netcode-tag <tag>] [--netcode-repo <path|url>] [--sample-ref <ref>] [--unity-version <ver>] [--git-init]" >&2; exit 2; }

DEFAULT_UNITY="6000.6.7f1"
DEFAULT_UNITY_REVISION="b22767f04f04"
SAMPLE_PATH="Samples~/Quickstart"
SCENE_REL="Scenes/Quickstart.unity"

out=""
ref="HEAD"
tag=""
ncrepo="https://github.com/Cuvara/Netcode.git"
sample_ref=""
unity="$DEFAULT_UNITY"
git_init=0
while [ $# -gt 0 ]; do
  case "$1" in
    --ref) [ $# -ge 2 ] || usage; ref="$2"; shift 2 ;;
    --netcode-tag) [ $# -ge 2 ] || usage; tag="$2"; shift 2 ;;
    --netcode-repo) [ $# -ge 2 ] || usage; ncrepo="$2"; shift 2 ;;
    --sample-ref) [ $# -ge 2 ] || usage; sample_ref="$2"; shift 2 ;;
    --unity-version) [ $# -ge 2 ] || usage; unity="$2"; shift 2 ;;
    --git-init) git_init=1; shift ;;
    -h|--help) usage ;;
    -*) echo "unknown option: $1" >&2; usage ;;
    *) [ -z "$out" ] || usage; out="$1"; shift ;;
  esac
done
[ -n "$out" ] || usage
# Resolve a relative out-dir against the caller's directory, before the cd below.
case "$out" in
  /*|[A-Za-z]:*) ;;  # absolute: POSIX path or Windows drive
  *) out="$PWD/$out" ;;
esac
# A local Netcode path is resolved against the caller's directory too.
if [ -d "$ncrepo" ]; then ncrepo="$(cd "$ncrepo" && pwd)"; fi

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$script_dir"
repo_root="$(git rev-parse --show-toplevel)" || { echo "not inside a git repository" >&2; exit 1; }
cd "$repo_root"
EXPORT="$repo_root/tools/sgl-template/export.sh"
[ -f "$EXPORT" ] || { echo "missing $EXPORT" >&2; exit 1; }

server_commit="$(git rev-parse --verify "$ref^{commit}" 2>/dev/null)" || { echo "unknown git ref: $ref" >&2; exit 1; }

# out-dir must not exist or be empty; refuse before writing anything.
if [ -e "$out" ]; then
  [ -d "$out" ] || { echo "out-dir exists and is not a directory: $out" >&2; exit 1; }
  if [ -n "$(ls -A "$out")" ]; then echo "out-dir is not empty: $out" >&2; exit 1; fi
fi

case "$unity" in
  [0-9]*.[0-9]*.[0-9]*[a-z][0-9]*) ;;
  *) echo "invalid --unity-version: '$unity' (want e.g. $DEFAULT_UNITY)" >&2; exit 2 ;;
esac

# --- 1. Netcode tag ---
# ls-remote reads a local path and a URL alike. Lines: "<sha>\trefs/tags/<tag>" and, for annotated tags, "<sha>\trefs/tags/<tag>^{}" (the commit).
tags_raw="$(git ls-remote --tags "$ncrepo" 2>/dev/null)" || { echo "cannot list tags of $ncrepo" >&2; exit 1; }
tags_raw="$(printf '%s\n' "$tags_raw" | tr -d '\r')"
if [ -z "$tag" ]; then
  tag="$(printf '%s\n' "$tags_raw" | awk '{print $2}' | grep -E '^refs/tags/v[0-9]+\.[0-9]+\.[0-9]+$' | sed 's|^refs/tags/||' | sort -V | tail -n1 || true)"
  [ -n "$tag" ] || { echo "no vMAJOR.MINOR.PATCH tag found in $ncrepo" >&2; exit 1; }
fi
printf '%s\n' "$tag" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || { echo "invalid --netcode-tag: '$tag' (want vMAJOR.MINOR.PATCH)" >&2; exit 2; }
tag_commit="$(printf '%s\n' "$tags_raw" | awk -v t="refs/tags/$tag^{}" '$2 == t {print $1}')"
[ -n "$tag_commit" ] || tag_commit="$(printf '%s\n' "$tags_raw" | awk -v t="refs/tags/$tag" '$2 == t {print $1}')"
[ -n "$tag_commit" ] || { echo "tag $tag not found in $ncrepo" >&2; exit 1; }
echo "netcode tag: $tag ($tag_commit)"

[ -n "$sample_ref" ] || sample_ref="$tag"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# --- 2. Quickstart from git objects of the sample ref (never a working tree) ---
if [ -d "$ncrepo" ]; then
  sgit_dir="$ncrepo"
  rev="$sample_ref"
else
  sgit_dir="$work/netcode.git"
  git init -q --bare "$sgit_dir"
  if ! git -C "$sgit_dir" fetch -q --depth 1 "$ncrepo" "$sample_ref" 2>"$work/fetch.log"; then
    echo "cannot fetch $sample_ref from $ncrepo: $(head -c 300 "$work/fetch.log")" >&2; exit 1
  fi
  rev="FETCH_HEAD"
fi
SGIT=(git -C "$sgit_dir" -c core.autocrlf=false)
sample_commit="$("${SGIT[@]}" rev-parse --verify "$rev^{commit}" 2>/dev/null)" || { echo "unknown sample ref $sample_ref in $ncrepo" >&2; exit 1; }
if ! "${SGIT[@]}" cat-file -e "$sample_commit:$SAMPLE_PATH/$SCENE_REL" 2>/dev/null \
   || ! "${SGIT[@]}" cat-file -e "$sample_commit:$SAMPLE_PATH.meta" 2>/dev/null; then
  {
    echo "ref $sample_ref ($sample_commit) of $ncrepo lacks $SAMPLE_PATH (Quickstart sample)."
    echo "The Netcode release that ships Quickstart + ConnectionProfile is not tagged yet (the newest released v0.53.0 lacks them)."
    echo "Use --sample-ref <branch or commit that has them> for a local PREP only; that directory is not pushable."
  } >&2
  exit 1
fi

pushable=true
if [ "$sample_ref" != "$tag" ]; then
  pushable=false
  {
    echo "WARNING: this directory is PREP ONLY and must NOT be pushed."
    echo "WARNING: the manifest pins $tag but the customer code comes from $sample_ref ($sample_commit)."
    echo "WARNING: push only a directory made from a released tag that ships the Quickstart sample (pushable=true)."
  } >&2
fi

stage="$work/out"
mkdir -p "$work/sample"
"${SGIT[@]}" archive "$sample_commit" "$SAMPLE_PATH" "$SAMPLE_PATH.meta" | tar -x -C "$work/sample"

# --- 3. SGL drop-in from export.sh (called, not re-implemented) ---
bash "$EXPORT" "$stage" --ref "$server_commit"

mkdir -p "$stage/Assets"
cp -a "$work/sample/$SAMPLE_PATH" "$stage/Assets/Quickstart"
cp -a "$work/sample/$SAMPLE_PATH.meta" "$stage/Assets/Quickstart.meta"

# --- 4. ProjectSettings/ProjectVersion.txt ---
mkdir -p "$stage/ProjectSettings"
{
  echo "m_EditorVersion: $unity"
  if [ "$unity" = "$DEFAULT_UNITY" ]; then
    echo "m_EditorVersionWithRevision: $unity ($DEFAULT_UNITY_REVISION)"
  fi
} > "$stage/ProjectSettings/ProjectVersion.txt"

# --- 5. ProjectSettings/EditorBuildSettings.asset ---
scene="$stage/Assets/Quickstart/$SCENE_REL"
scene_meta="$scene.meta"
[ -f "$scene" ] || { echo "missing scene Assets/Quickstart/$SCENE_REL in the sample" >&2; exit 1; }
[ -f "$scene_meta" ] || { echo "missing scene meta Assets/Quickstart/$SCENE_REL.meta in the sample" >&2; exit 1; }
guid="$(tr -d '\r' < "$scene_meta" | sed -n 's/^guid:[[:space:]]*\([0-9a-f]\{32\}\)[[:space:]]*$/\1/p' | head -n1)"
[ -n "$guid" ] || { echo "no guid in Assets/Quickstart/$SCENE_REL.meta" >&2; exit 1; }
cat > "$stage/ProjectSettings/EditorBuildSettings.asset" <<EOF
%YAML 1.1
%TAG !u! tag:unity3d.com,2011:
--- !u!1045 &1
EditorBuildSettings:
  m_ObjectHideFlags: 0
  serializedVersion: 2
  m_Scenes:
  - enabled: 1
    path: Assets/Quickstart/$SCENE_REL
    guid: $guid
  m_configObjects: {}
EOF

# --- 6. Packages/manifest.json ---
# Modules: imgui (the sample draws with OnGUI), jsonserialize (JsonUtility), physics and unitywebrequest (netcode package dependencies).
# com.rpgmmo.shared-gamelogic is embedded by the export (Packages/com.rpgmmo.shared-gamelogic/), packages-lock.json is Unity's to write.
mkdir -p "$stage/Packages"
cat > "$stage/Packages/manifest.json" <<EOF
{
  "scopedRegistries": [
    {
      "name": "OpenUPM",
      "url": "https://package.openupm.com",
      "scopes": [
        "com.cysharp",
        "org.nuget"
      ]
    }
  ],
  "dependencies": {
    "com.cuvara.netcode": "https://github.com/Cuvara/Netcode.git#$tag",
    "com.unity.modules.imgui": "1.0.0",
    "com.unity.modules.jsonserialize": "1.0.0",
    "com.unity.modules.physics": "1.0.0",
    "com.unity.modules.unitywebrequest": "1.0.0"
  }
}
EOF

# --- 7. Root files ---
cat > "$stage/.gitignore" <<'EOF'
# Unity generated
/[Ll]ibrary/
/[Tt]emp/
/[Oo]bj/
/[Bb]uild/
/[Bb]uilds/
/[Ll]ogs/
/[Uu]ser[Ss]ettings/
# Root-anchored: SglTools has csproj files that must stay in the repository.
/*.csproj
/*.sln
/*.slnx
.vs/
.idea/
EOF
cat > "$stage/README.md" <<'EOF'
# Throwaway customer CI proof

This repository is generated by `tools/sgl-template/throwaway/make-throwaway.sh` in rpg-mmo-server.
It plays a customer game: a minimal Unity project that uses `com.cuvara.netcode` by git URL, the Quickstart
sample as its own code and the SGL drop-in (`Packages/com.rpgmmo.shared-gamelogic`, `GameContent`, `SglTools`,
`.github/workflows/sgl-ci.yml`). It exists to prove the customer CI. It is not a game and is safe to delete.

Procedure and gates: `tools/sgl-template/docs/THROWAWAY-RUN.md` in rpg-mmo-server.
EOF
{
  echo "server_ref=$ref"
  echo "server_commit=$server_commit"
  echo "netcode_tag=$tag"
  echo "netcode_tag_commit=$tag_commit"
  echo "sample_ref=$sample_ref"
  echo "sample_commit=$sample_commit"
  echo "unity_version=$unity"
  echo "pushable=$pushable"
} > "$stage/THROWAWAY-INFO.txt"

# --- publish the finished directory into out-dir ---
mkdir -p "$out"
cp -a "$stage/." "$out/"
chmod +x "$out/SglTools/sgl-id.sh" "$out/SglTools/sgl-identity.py" 2>/dev/null || true

# --- 8. Optional local commit (no remote, nothing leaves this machine) ---
if [ "$git_init" -eq 1 ]; then
  git -C "$out" init -q -b main
  git -C "$out" -c core.autocrlf=false add -A
  git -C "$out" -c core.autocrlf=false -c commit.gpgsign=false -c user.name='sgl-throwaway' -c user.email='sgl-throwaway@invalid' \
    commit -q -m 'chore: throwaway customer CI proof'
  echo "local commit: $(git -C "$out" rev-parse HEAD)"
fi

echo "throwaway directory ready: $out (netcode $tag, unity $unity, pushable=$pushable)"
if [ "$pushable" = true ]; then
  echo "next: gate 3 of tools/sgl-template/docs/THROWAWAY-RUN.md (after gates 1 and 2 are done by the owner)"
else
  echo "next: none. This directory is PREP ONLY. Rebuild from a released tag that ships Quickstart before gate 3 of tools/sgl-template/docs/THROWAWAY-RUN.md"
fi
