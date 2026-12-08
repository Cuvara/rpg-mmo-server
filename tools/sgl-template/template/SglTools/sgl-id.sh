#!/usr/bin/env bash
# Print the SGL identity of a commit (ADR 0002 section 5): the repository path of the SGL package,
# the git tree id of that folder and the package version. Read from git objects only, not the working tree.
# Usage: SglTools/sgl-id.sh [<sgl-path>] [<commit>]
#   <sgl-path>  SGL package folder, relative to the current directory (default
#               Packages/com.rpgmmo.shared-gamelogic, so run it from the Unity project root)
#   <commit>    default HEAD
set -euo pipefail

path="${1:-Packages/com.rpgmmo.shared-gamelogic}"
commit="${2:-HEAD}"
git rev-parse --git-dir >/dev/null 2>&1 || { echo "sgl-id: not inside a git repository" >&2; exit 1; }
case "$path" in
  /*|[A-Za-z]:*) echo "sgl-id: give the SGL path relative to the current directory, not absolute: $path" >&2; exit 2 ;;
esac

# Repository-relative path (the value the Hub connection calls sgl_path).
prefix="$(git rev-parse --show-prefix)"
path="${path#./}"
path="${path%/}"
rel="${prefix}${path}"

tree="$(git rev-parse --verify --quiet "$commit:$rel" 2>/dev/null)" \
  || { echo "sgl-id: $rel not found in $commit" >&2; exit 1; }
[ "$(git cat-file -t "$tree")" = tree ] || { echo "sgl-id: $rel is not a folder in $commit" >&2; exit 1; }
pkg="$(git show "$commit:$rel/package.json" 2>/dev/null)" \
  || { echo "sgl-id: $rel/package.json not found in $commit" >&2; exit 1; }
version="$(printf '%s\n' "$pkg" | tr -d '\r' | sed -n 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)"
[ -n "$version" ] || { echo "sgl-id: no version in $rel/package.json" >&2; exit 1; }

echo "sgl_path=$rel"
echo "sgl_tree_id=$tree"
echo "sgl_version=$version"
