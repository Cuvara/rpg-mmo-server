#!/usr/bin/env bash
# Export the customer SGL template tree from a git ref of rpg-mmo-server (ADR 0002 section 2).
# Usage: export.sh <out-dir> [--ref <git-ref>]
# Everything is read from git objects of <ref> (git archive), never from the working tree,
# so the export is reproducible from the ref alone.
set -euo pipefail

usage() { echo "usage: $0 <out-dir> [--ref <git-ref>]" >&2; exit 2; }

out=""
ref="HEAD"
while [ $# -gt 0 ]; do
  case "$1" in
    --ref) [ $# -ge 2 ] || usage; ref="$2"; shift 2 ;;
    -h|--help) usage ;;
    -*) echo "unknown option: $1" >&2; usage ;;
    *) [ -z "$out" ] || usage; out="$1"; shift ;;
  esac
done
[ -n "$out" ] || usage

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$script_dir"
repo_root="$(git rev-parse --show-toplevel)" || { echo "not inside a git repository" >&2; exit 1; }
cd "$repo_root"

GIT=(git -c core.autocrlf=false)
SGL=backend/gameserver-dotnet/Shared.GameLogic
TPL=tools/sgl-template/template
VER=tools/sgl-template/engine-contract-version

commit="$(git rev-parse --verify "$ref^{commit}" 2>/dev/null)" || { echo "unknown git ref: $ref" >&2; exit 1; }

# out-dir must not exist or be empty; refuse before writing anything.
if [ -e "$out" ]; then
  [ -d "$out" ] || { echo "out-dir exists and is not a directory: $out" >&2; exit 1; }
  if [ -n "$(ls -A "$out")" ]; then echo "out-dir is not empty: $out" >&2; exit 1; fi
fi

for p in "$SGL" "$TPL/Shared.GameLogic.Tests" "$TPL/README.md" "$TPL/scripts/sgl-id.sh" "$TPL/.github/workflows/sgl-ci.yml" backend/content/game.json; do
  git cat-file -e "$commit:$p" 2>/dev/null || { echo "ref $ref ($commit) lacks $p (ref predates the sgl-template tool?)" >&2; exit 1; }
done
git cat-file -e "$commit:$VER" 2>/dev/null || { echo "ref $ref lacks $VER" >&2; exit 1; }
contract="$(git show "$commit:$VER" | tr -d '\r' | head -n1 | tr -d '[:space:]')"
if ! printf '%s\n' "$contract" | grep -Eqx '[0-9]+\.[0-9]+'; then
  echo "invalid contract version in $VER: '$contract' (want MAJOR.MINOR)" >&2; exit 1
fi

stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/sgl" "$stage/tpl" "$stage/content" "$stage/out"

"${GIT[@]}" archive "$commit" "$SGL" | tar -x -C "$stage/sgl"
"${GIT[@]}" archive "$commit" "$TPL" | tar -x -C "$stage/tpl"
"${GIT[@]}" archive "$commit" backend/content | tar -x -C "$stage/content"

cp -a "$stage/sgl/$SGL" "$stage/out/Shared.GameLogic"
cp -a "$stage/tpl/$TPL/." "$stage/out/"
cp -a "$stage/content/backend/content" "$stage/out/content"
{
  echo "# Engine contract this repository targets (ADR 0002 section 1). Written by the sgl-template exporter."
  echo "contract=$contract"
  echo "engine_commit=$commit"
} > "$stage/out/engine-contract.txt"

mkdir -p "$out"
cp -a "$stage/out/." "$out/"
chmod +x "$out/scripts/sgl-id.sh" 2>/dev/null || true
echo "exported $ref ($commit) contract=$contract -> $out"
