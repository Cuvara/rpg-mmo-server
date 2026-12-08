#!/usr/bin/env bash
# Export the customer SGL drop-in for a Unity project from a git ref of rpg-mmo-server (ADR 0002 section 2).
# <out-dir> must be a NEW or EMPTY directory (a non-empty one is refused); never point it at a Unity project.
# Its layout mirrors a Unity project root; copy its contents into the project root afterwards. It receives:
#   Packages/com.rpgmmo.shared-gamelogic/  the SGL package, verbatim (same git tree id as the engine)
#   GameContent/                           default game content (backend/content)
#   SglTools/                              tests, sgl-id.sh, sgl-identity.py, engine-contract.txt, customer README (Unity ignores it)
#   .github/workflows/sgl-ci.yml           customer CI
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
# Resolve a relative out-dir against the caller's directory, before the cd below.
case "$out" in
  /*|[A-Za-z]:*) ;;  # absolute: POSIX path or Windows drive
  *) out="$PWD/$out" ;;
esac

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$script_dir"
repo_root="$(git rev-parse --show-toplevel)" || { echo "not inside a git repository" >&2; exit 1; }
cd "$repo_root"

GIT=(git -c core.autocrlf=false)
SGL=backend/gameserver-dotnet/Shared.GameLogic
TPL=tools/sgl-template/template
VER=tools/sgl-template/engine-contract-version
PKG_DIR=Packages/com.rpgmmo.shared-gamelogic
CONTENT_DIR=GameContent

commit="$(git rev-parse --verify "$ref^{commit}" 2>/dev/null)" || { echo "unknown git ref: $ref" >&2; exit 1; }

# out-dir must not exist or be empty; refuse before writing anything.
if [ -e "$out" ]; then
  [ -d "$out" ] || { echo "out-dir exists and is not a directory: $out" >&2; exit 1; }
  if [ -n "$(ls -A "$out")" ]; then echo "out-dir is not empty: $out" >&2; exit 1; fi
fi

for p in "$SGL" "$SGL/package.json" "$TPL/SglTools/Shared.GameLogic.Tests" "$TPL/SglTools/README.md" "$TPL/SglTools/sgl-id.sh" "$TPL/SglTools/sgl-identity.py" "$TPL/.github/workflows/sgl-ci.yml" backend/content/game.json; do
  git cat-file -e "$commit:$p" 2>/dev/null || { echo "ref $ref ($commit) lacks $p (ref predates this sgl-template layout?)" >&2; exit 1; }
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

mkdir -p "$stage/out/$(dirname "$PKG_DIR")"
cp -a "$stage/sgl/$SGL" "$stage/out/$PKG_DIR"
cp -a "$stage/tpl/$TPL/." "$stage/out/"
cp -a "$stage/content/backend/content" "$stage/out/$CONTENT_DIR"
{
  echo "# Engine contract this SGL targets (ADR 0002 section 1). Written by the sgl-template exporter."
  echo "contract=$contract"
  echo "engine_commit=$commit"
} > "$stage/out/SglTools/engine-contract.txt"

mkdir -p "$out"
cp -a "$stage/out/." "$out/"
chmod +x "$out/SglTools/sgl-id.sh" "$out/SglTools/sgl-identity.py" 2>/dev/null || true
echo "exported $ref ($commit) contract=$contract -> $out"
