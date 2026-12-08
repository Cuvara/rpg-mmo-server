#!/usr/bin/env bash
# Print the SGL identity of a commit (ADR 0002 section 5): the git tree id of Shared.GameLogic/
# and the package version. Read from git objects only, not the working tree.
# Usage: scripts/sgl-id.sh [<commit>]   (default HEAD)
set -euo pipefail

commit="${1:-HEAD}"
git rev-parse --git-dir >/dev/null 2>&1 || { echo "sgl-id: not inside a git repository" >&2; exit 1; }

tree="$(git rev-parse --verify "$commit:Shared.GameLogic" 2>/dev/null)" \
  || { echo "sgl-id: Shared.GameLogic/ not found in $commit" >&2; exit 1; }
pkg="$(git show "$commit:Shared.GameLogic/package.json" 2>/dev/null)" \
  || { echo "sgl-id: Shared.GameLogic/package.json not found in $commit" >&2; exit 1; }
version="$(printf '%s\n' "$pkg" | tr -d '\r' | sed -n 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)"
[ -n "$version" ] || { echo "sgl-id: no version in Shared.GameLogic/package.json" >&2; exit 1; }

echo "sgl_tree_id=$tree"
echo "sgl_version=$version"
