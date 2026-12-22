#!/usr/bin/env bash
# Build the reproducible customer SGL asset for a tag.
# A .zip is deliberately not emitted: Windows 10+ includes tar.exe and one
# .tar.gz asset keeps extraction and checksum handling identical everywhere.
# Usage: release-asset.sh <tag> <out-dir>
set -euo pipefail

usage() { echo "usage: $0 <tag> <out-dir>" >&2; exit 2; }
[ "$#" -eq 2 ] || usage
tag="$1"
out="$2"
caller_pwd="$PWD"
case "$out" in
  /*|[A-Za-z]:*) ;;
  *) out="$caller_pwd/$out" ;;
esac

case "$tag" in
  sgl-v*) ;;
  *) echo "refusing tag '$tag': tag must match sgl-v*" >&2; exit 1 ;;
esac

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$script_dir"
root="$(git rev-parse --show-toplevel)" || { echo "not inside a git repository" >&2; exit 1; }
cd "$root"

commit="$(git rev-parse --verify "refs/tags/$tag^{commit}" 2>/dev/null)" || {
  echo "refusing tag '$tag': refs/tags/$tag does not exist" >&2; exit 1;
}
pkg="backend/gameserver-dotnet/Shared.GameLogic/package.json"
version="$(git show "$commit:$pkg" 2>/dev/null | tr -d '\r' | sed -n 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)" || true
expected="${tag#sgl-v}"
if [ -z "$version" ] || [ "$version" != "$expected" ]; then
  echo "refusing tag '$tag': package.json version '$version' does not match '$expected'" >&2
  exit 1
fi

contract="$(git show "$commit:tools/sgl-template/engine-contract-version" 2>/dev/null | tr -d '\r' | head -n1 | tr -d '[:space:]')" || true
if ! printf '%s\n' "$contract" | grep -Eq '^[0-9]+\.[0-9]+$'; then
  echo "invalid contract version at tag '$tag': '$contract'" >&2
  exit 1
fi

if ! tar --version 2>/dev/null | head -n1 | grep -q 'GNU tar'; then
  echo "GNU tar is required to build a deterministic release asset" >&2
  exit 1
fi

archive="$out/sgl-template-${version}-contract${contract}.tar.gz"
checksum="$archive.sha256"
if [ -e "$archive" ] || [ -e "$checksum" ]; then
  echo "refusing to overwrite existing archive or checksum in $out" >&2
  exit 1
fi

mkdir -p "$out"
stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT
export_dir="$stage/export"
mkdir -p "$export_dir"
bash "$script_dir/export.sh" "$export_dir" --ref "$tag" >/dev/null

exported_contract="$(sed -n 's/^contract=//p' "$export_dir/SglTools/engine-contract.txt" | head -n1)"
[ "$exported_contract" = "$contract" ] || { echo "exported contract mismatch: '$exported_contract'" >&2; exit 1; }

# Entry modes come from git, never from the filesystem: chmod does not stick on NTFS
# (Git Bash) and umask would leak into the bytes. 0755 for git mode 100755 and for the
# two scripts export.sh marks executable, 0644 for everything else.
execs="$stage/exec.list"
{
  printf '%s\n' SglTools/sgl-id.sh SglTools/sgl-identity.py
  git ls-tree -r "$commit" | awk '$1 == "100755" {print $4}' | while IFS= read -r path; do
    case "$path" in
      backend/gameserver-dotnet/Shared.GameLogic/*) echo "Packages/com.rpgmmo.shared-gamelogic/${path#backend/gameserver-dotnet/Shared.GameLogic/}" ;;
      backend/content/*) echo "GameContent/${path#backend/content/}" ;;
      tools/sgl-template/template/*) echo "${path#tools/sgl-template/template/}" ;;
    esac
  done
} | LC_ALL=C sort -u > "$execs"

list="$stage/files.list"
(cd "$export_dir" && find . -type f -printf '%P\n' | LC_ALL=C sort) > "$list"
mtime="$(git show -s --format=%ct "$commit")"
tarball="$stage/asset.tar"
# Append the sorted list in runs of equal mode, one tar call per run, so entry order
# stays sorted and each run gets its mode from --mode.
run_mode=""
run_list="$stage/run.list"
: > "$run_list"
flush_run() {
  [ -s "$run_list" ] || return 0
  tar --format=gnu --no-recursion --owner=0 --group=0 --numeric-owner \
    --mode="$run_mode" --mtime="@$mtime" -C "$export_dir" -rf "$tarball" -T "$run_list"
  : > "$run_list"
}
while IFS= read -r f; do
  if grep -qxF -- "$f" "$execs"; then m=0755; else m=0644; fi
  if [ "$m" != "$run_mode" ]; then flush_run; run_mode="$m"; fi
  printf '%s\n' "$f" >> "$run_list"
done < "$list"
flush_run
gzip -n -9 < "$tarball" > "$archive"
(cd "$out" && sha256sum "$(basename "$archive")") > "$checksum"

printf 'archive=%s\nsha256=%s\ntag=%s\ncommit=%s\ncontract=%s\n' \
  "$archive" "$checksum" "$tag" "$commit" "$contract"
