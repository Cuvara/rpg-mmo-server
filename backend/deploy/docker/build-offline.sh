#!/usr/bin/env bash
# build-offline.sh - build the offline game server image with a substituted
# Shared.GameLogic (SGL). Drives Dockerfile.gameserver-dotnet.offline in two steps:
#
#   1. prefetch  docker build --target prefetch   network allowed, platform files only,
#                                                 restores NuGet packages from nuget.org
#   2. build     docker build (full)              the compile stage runs under
#                                                 RUN --network=none; customer SGL enters
#                                                 through --build-context sgl=DIR
#
# It NEVER pushes. Every command is printed as "+ cmd" before it runs.
#
# Usage: build-offline.sh [--sgl DIR] [--tag TAG] [--build-id ID] [--revision SHA]
#                         [--content-dir DIR] [--timeout SECONDS] [--dry-run]
#                         [--print-sgl-id] [-h|--help]
#
# --timeout bounds each docker build step (default 3600 s, or BUILD_OFFLINE_TIMEOUT;
# 0 disables). A step that runs longer is killed through `timeout` and the script
# exits non-zero, so a hostile or broken SGL tree cannot hang the builder.
#
# SGL tree id recipe (printed by --print-sgl-id as "<kind> <id>"):
#   git-tree      DIR is inside a git work tree and
#                 `git status --porcelain --no-renames --ignored --untracked-files=all -- DIR` shows
#                 nothing outside bin/ and obj/ (no modified, untracked or git-ignored
#                 file): id = `git rev-parse HEAD:<DIR path relative to the repo top>`.
#   sha256-files  otherwise: id = sha256 over the byte stream made of one record per
#                 regular file under DIR (excluding bin/, obj/ and .git/ directories),
#                 sorted by relative path with LC_ALL=C, each record being
#                 "<relative path> NUL <sha256 of the file content> LF".
#
# SGL content id (tools/sgl-identity recipe, id = "sgl1-sha256:..."): the customer's
# checked-in DIR/SglIdentity.cs carries `public const string Id = "...";`. Before any docker
# call this script reads that Id with sed and exits 2 when the file is missing or has no Id.
# When a Python 3 is available (PYTHON, python3 or python, each checked to run) it also
# recomputes the id over the regular, non-symlink .cs files (not bin/, obj/ or the root
# SglIdentity.cs) and exits 2 on a mismatch ("SglIdentity.cs is stale"); without Python it
# says so and only the compile stage check runs. The id goes to the image as --build-arg
# SGL_ID (label io.cuvara.sgl.id). The build NEVER rewrites SglIdentity.cs: the customer's
# client compiles the same file, so regenerate it where the customer owns it:
#   customer repo: python3 SglTools/sgl-identity.py --sgl-dir <package dir> --write
#   engine tree:   python3 tools/sgl-identity/sgl-identity.py --write
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
backend_dir="$(cd "$script_dir/../.." && pwd)"
dockerfile="$script_dir/Dockerfile.gameserver-dotnet.offline"

sgl_dir="$backend_dir/gameserver-dotnet/Shared.GameLogic"
tag="rpg-mmo/gameserver-dotnet:offline-dev"
build_id=""
revision=""
content_dir="content"
build_timeout="${BUILD_OFFLINE_TIMEOUT:-3600}"
dry_run=0
print_id=0

usage() {
  sed -n '2,/^set -euo/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'
}

die() { echo "build-offline.sh: $*" >&2; exit 2; }

while [ $# -gt 0 ]; do
  case "$1" in
    --sgl)         [ $# -ge 2 ] || die "--sgl needs a value"; sgl_dir="$2"; shift 2 ;;
    --tag)         [ $# -ge 2 ] || die "--tag needs a value"; tag="$2"; shift 2 ;;
    --build-id)    [ $# -ge 2 ] || die "--build-id needs a value"; build_id="$2"; shift 2 ;;
    --revision)    [ $# -ge 2 ] || die "--revision needs a value"; revision="$2"; shift 2 ;;
    --content-dir) [ $# -ge 2 ] || die "--content-dir needs a value"; content_dir="$2"; shift 2 ;;
    --timeout)     [ $# -ge 2 ] || die "--timeout needs a value"; build_timeout="$2"; shift 2 ;;
    --dry-run)     dry_run=1; shift ;;
    --print-sgl-id) print_id=1; shift ;;
    -h|--help)     usage; exit 0 ;;
    *)             die "unknown option: $1 (try --help)" ;;
  esac
done

case "$build_timeout" in
  ""|*[!0-9]*) die "--timeout must be a whole number of seconds: $build_timeout" ;;
esac
[ -d "$sgl_dir" ] || die "SGL directory not found: $sgl_dir"
sgl_dir="$(cd "$sgl_dir" && pwd)"

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum | cut -d' ' -f1
  else shasum -a 256 | cut -d' ' -f1; fi
}

# Prints "<kind> <id>".
sgl_tree_id() {
  local top rel
  if top="$(git -C "$sgl_dir" rev-parse --show-toplevel 2>/dev/null)" && [ -n "$top" ]; then
    # Anything git status shows outside bin/ and obj/ (modified, untracked, git-ignored,
    # whatever status.showUntrackedFiles says) enters the build context, so it must not
    # be claimed as the commit tree. status failing counts as dirty.
    local dirty
    # --no-renames: a staged rename prints as one "old -> new" line, and an old path under
    # bin/ would hide a new path that is built. Each side must show as its own line.
    if dirty="$(git -C "$sgl_dir" status --porcelain --no-renames --ignored --untracked-files=all -- . 2>/dev/null)"; then
      dirty="$(printf '%s\n' "$dirty" | grep -Ev '^.. (.*/)?(bin|obj)(/|$)' | grep -v '^$' || true)"
    else
      dirty="status-failed"
    fi
    if [ -z "$dirty" ]; then
      rel="$(git -C "$sgl_dir" rev-parse --show-prefix)"
      rel="${rel%/}"
      local id
      if [ -z "$rel" ]; then id="$(git -C "$sgl_dir" rev-parse 'HEAD^{tree}' 2>/dev/null || true)"
      else id="$(git -C "$sgl_dir" rev-parse "HEAD:$rel" 2>/dev/null || true)"; fi
      if [ -n "$id" ]; then echo "git-tree $id"; return 0; fi
    fi
  fi
  local id
  id="$(cd "$sgl_dir" && LC_ALL=C find . \( -name bin -o -name obj -o -name .git \) -type d -prune -o -type f -print \
        | sed 's|^\./||' | LC_ALL=C sort \
        | while IFS= read -r f; do
            printf '%s\0%s\n' "$f" "$(sha256_of < "$f")"
          done | sha256_of)"
  echo "sha256-files $id"
}

sgl_version() {
  local v=""
  if [ -f "$sgl_dir/package.json" ]; then
    v="$(sed -n 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$sgl_dir/package.json" | head -n1)"
  fi
  echo "${v:-unknown}"
}

read -r tree_kind tree_id < <(sgl_tree_id)
if [ "$print_id" = 1 ]; then echo "$tree_kind $tree_id"; exit 0; fi

# docker.exe on Windows Git Bash needs a Windows path (C:/...), not /c/...
native_path() {
  if command -v cygpath >/dev/null 2>&1; then cygpath -m "$1"; else echo "$1"; fi
}

# The Id declared by DIR/SglIdentity.cs, or nothing.
sgl_declared_id() {
  [ -f "$sgl_dir/SglIdentity.cs" ] || return 0
  sed -n 's/.*const[[:space:]][[:space:]]*string[[:space:]][[:space:]]*Id[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' \
    "$sgl_dir/SglIdentity.cs" | head -n1
}

# A Python 3 that really runs (the Windows Store python3 alias may exist and fail).
find_python() {
  local p
  for p in "${PYTHON:-}" python3 python; do
    [ -n "$p" ] || continue
    if "$p" -c 'import sys; sys.exit(sys.version_info[0] != 3)' >/dev/null 2>&1; then
      echo "$p"; return 0
    fi
  done
  return 1
}

# Recompute the SGL content id with the recipe of tools/sgl-identity/sgl-identity.py over
# the regular, non-symlink .cs files, as the compile stage sees them after the strip.
sgl_computed_id() {
  "$1" - "$(native_path "$sgl_dir")" <<'PY'
import hashlib
import os
import sys

root = sys.argv[1]
records = []
for dirpath, dirnames, filenames in os.walk(root):
    dirnames[:] = [d for d in dirnames if d not in ("bin", "obj")]
    for name in filenames:
        full = os.path.join(dirpath, name)
        if not name.endswith(".cs") or os.path.islink(full) or not os.path.isfile(full):
            continue
        rel = os.path.relpath(full, root).replace(os.sep, "/")
        if rel == "SglIdentity.cs":
            continue
        with open(full, "rb") as handle:
            data = handle.read().replace(b"\r\n", b"\n")
        records.append((rel.encode("utf-8"), hashlib.sha256(data).hexdigest()))
records.sort(key=lambda pair: pair[0])
outer = hashlib.sha256()
for rel, digest in records:
    outer.update(rel + b"\0" + digest.encode("ascii") + b"\n")
print("sgl1-sha256:" + outer.hexdigest())
PY
}

regen_hint="regenerate it where the SGL is owned, commit it, then rebuild (this script never rewrites it):
  customer repo: python3 SglTools/sgl-identity.py --sgl-dir <package dir> --write
  engine tree:   python3 tools/sgl-identity/sgl-identity.py --write"

sgl_id="$(sgl_declared_id)"
if [ -z "$sgl_id" ]; then
  die "SglIdentity.cs is missing or carries no Id in $sgl_dir; $regen_hint"
fi
if py="$(find_python)"; then
  computed_id="$(sgl_computed_id "$py" | tr -d '\r')" || die "could not compute the SGL id with $py"
  if [ "$computed_id" != "$sgl_id" ]; then
    die "SglIdentity.cs is stale: it declares $sgl_id but the .cs files in $sgl_dir hash to $computed_id; $regen_hint"
  fi
else
  echo "# note: no working Python 3 (set PYTHON); the SGL id is not recomputed here, only the compile stage check runs" >&2
fi

version="$(sgl_version)"
if [ -z "$revision" ]; then
  revision="$(git -C "$backend_dir" rev-parse HEAD 2>/dev/null || echo unknown)"
fi
if [ -z "$build_id" ]; then
  build_id="$(date -u +%Y%m%dT%H%M%SZ)-$(od -An -N4 -tx1 /dev/urandom 2>/dev/null | tr -d ' \n' || echo 00000000)"
fi

sgl_native="$(native_path "$sgl_dir")"
dockerfile_native="$(native_path "$dockerfile")"
backend_native="$(native_path "$backend_dir")"

export DOCKER_BUILDKIT=1
# MSYS_NO_PATHCONV stops Git Bash rewriting arguments that look like paths.
export MSYS_NO_PATHCONV=1

run() {
  echo "+ $*"
  if [ "$dry_run" = 0 ]; then "$@"; fi
}

# run_timed: like run, but bounded by --timeout when it is not 0. Without a `timeout`
# command the step runs unbounded and a warning says so.
run_timed() {
  if [ "$build_timeout" = 0 ]; then run "$@"; return; fi
  if ! command -v timeout >/dev/null 2>&1; then
    echo "# warning: no timeout command; this step is not time-bounded" >&2
    run "$@"; return
  fi
  run timeout --kill-after=30 "$build_timeout" "$@"
}

echo "# SGL dir:     $sgl_native"
echo "# SGL tree id: $tree_kind $tree_id"
echo "# SGL id:      $sgl_id"
echo "# SGL version: $version"
echo "# revision:    $revision"
echo "# build id:    $build_id"
echo "# tag:         $tag"
echo "# timeout:     ${build_timeout}s per docker build (0 = none)"

# Step 1: prefetch. Network allowed, platform-owned files only.
run_timed docker build \
  -f "$dockerfile_native" \
  --target prefetch \
  -t "${tag}-prefetch" \
  "$backend_native"

# Step 2: full build. The compile stage runs under RUN --network=none.
run_timed docker build \
  -f "$dockerfile_native" \
  --build-context "sgl=$sgl_native" \
  --build-arg "CONTENT_DIR=$content_dir" \
  --build-arg "GIT_REVISION=$revision" \
  --build-arg "SGL_TREE_ID=$tree_id" \
  --build-arg "SGL_TREE_ID_KIND=$tree_kind" \
  --build-arg "SGL_VERSION=$version" \
  --build-arg "BUILD_ID=$build_id" \
  --build-arg "SGL_ID=$sgl_id" \
  --progress=plain \
  -t "$tag" \
  "$backend_native"

echo "# image:"
run docker image inspect "$tag" --format '{{.Id}}'
run docker image inspect "$tag" --format '{{json .Config.Labels}}'
echo "# not pushed: this script never runs docker push"
