#!/usr/bin/env bash
# Offline checks for release-asset.sh. Usage: bash tools/sgl-template/tests/release_asset_test.sh
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/../../.." && pwd)"
cd "$root"
pass=0; fail=0
ok() { echo "PASS $1"; pass=$((pass+1)); }
bad() { echo "FAIL $1${2:+: $2}"; fail=$((fail+1)); }
check() { if [ "$2" -eq 0 ]; then ok "$1"; else bad "$1" "${3:-}"; fi; }
run_expect_fail() { if "$@" >/dev/null 2>&1; then return 1; else return 0; fi; }
same() { cmp -s "$1" "$2"; }

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
git clone -q --shared "$root" "$work/repo"
repo="$work/repo"
mkdir -p "$repo/tools/sgl-template/tests"
cp "$root/tools/sgl-template/release-asset.sh" "$repo/tools/sgl-template/release-asset.sh"
cp "$root/tools/sgl-template/export.sh" "$repo/tools/sgl-template/export.sh"
version="$(git -C "$repo" show HEAD:backend/gameserver-dotnet/Shared.GameLogic/package.json | tr -d '\r' | sed -n 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)"
tag="sgl-v$version"
git -C "$repo" tag -d "$tag" >/dev/null 2>&1 || true
git -C "$repo" tag "$tag" HEAD
git -C "$repo" tag sgl-v0.0.0-mismatch HEAD
git -C "$repo" tag v9.9.9 HEAD
git -C "$repo" branch release-asset-test-branch HEAD
git -C "$repo" branch "sgl-v9.9.8" HEAD   # sgl-v-looking branch: refused because it is not a tag ref

mkdir "$work/a" "$work/b"
if (cd "$repo" && bash tools/sgl-template/release-asset.sh "$tag" "$work/a") >"$work/a.log" 2>&1; then ok "build-first"; else bad "build-first" "$(cat "$work/a.log")"; fi
archive="$(find "$work/a" -maxdepth 1 -name '*.tar.gz' -type f | head -n1)"
if [ -n "$archive" ] && (cd "$repo" && umask 077 && TZ=Asia/Tokyo bash tools/sgl-template/release-asset.sh "$tag" "$work/b") >"$work/b.log" 2>&1 \
   && [ -n "$(find "$work/b" -maxdepth 1 -name '*.tar.gz' -type f)" ]; then ok "build-second"; else bad "build-second" "$(cat "$work/b.log")"; fi
archive2="$(find "$work/b" -maxdepth 1 -name '*.tar.gz' -type f | head -n1)"
check "archive-byte-identical" "$( [ -n "$archive" ] && [ -n "$archive2" ] && same "$archive" "$archive2"; echo $? )"
check "checksum-byte-identical" "$(same "$archive.sha256" "$archive2.sha256"; echo $?)"

expected="$work/expected"
{ git -C "$repo" ls-tree -r --name-only "$tag:backend/gameserver-dotnet/Shared.GameLogic" | sed 's|^|Packages/com.rpgmmo.shared-gamelogic/|';
  git -C "$repo" ls-tree -r --name-only "$tag:backend/content" | sed 's|^|GameContent/|';
  git -C "$repo" ls-tree -r --name-only "$tag:tools/sgl-template/template/SglTools/Shared.GameLogic.Tests" | sed 's|^|SglTools/Shared.GameLogic.Tests/|';
  git -C "$repo" ls-tree -r --name-only "$tag:tools/sgl-template/template/SglTools/docs" 2>/dev/null | sed 's|^|SglTools/docs/|' || true;
  printf '%s\n' SglTools/README.md SglTools/.gitignore SglTools/sgl-id.sh SglTools/sgl-identity.py SglTools/sgl-golden.sh SglTools/engine-contract.txt \
    .github/workflows/sgl-ci.yml; } | LC_ALL=C sort > "$expected"
tar -tzf "$archive" | sed 's|/$||' | LC_ALL=C sort > "$work/list"
check "archive-allowed-files" "$(cmp -s "$expected" "$work/list"; echo $?)"
check "archive-no-unsafe-paths" "$(if grep -Eq '^/|^\./|(^|/)\.\.?(/|$)' "$work/list"; then echo 1; else echo 0; fi)"
# Metadata: owner 0/0, mtime = tag commit time, 0755 only for the exec set (derived from git, not hard-coded).
mtime="$(git -C "$repo" show -s --format=%ct "$tag")"
execs="$work/exec.list"
{ printf '%s\n' SglTools/sgl-id.sh SglTools/sgl-identity.py   # export.sh chmods these two
  git -C "$repo" ls-tree -r "$tag" | awk '$1 == "100755" {print $4}' | while IFS= read -r path; do
    case "$path" in
      backend/gameserver-dotnet/Shared.GameLogic/*) echo "Packages/com.rpgmmo.shared-gamelogic/${path#backend/gameserver-dotnet/Shared.GameLogic/}" ;;
      backend/content/*) echo "GameContent/${path#backend/content/}" ;;
      tools/sgl-template/template/*) echo "${path#tools/sgl-template/template/}" ;;
    esac
  done
} | LC_ALL=C sort -u > "$execs"
meta_bad="$(tar --numeric-owner --full-time --utc -tvzf "$archive" | awk -v execs="$execs" -v want="$(TZ=UTC date -d "@$mtime" '+%Y-%m-%d %H:%M:%S' 2>/dev/null)" '
  BEGIN { while ((getline line < execs) > 0) exec_set[line] = 1; close(execs) }
  { if ($2 != "0/0") print "owner " $NF; if (($4 " " $5) != want) print "mtime " $NF;
    m = $1; f = $NF; ex = (f in exec_set);
    if (ex && m != "-rwxr-xr-x") print "mode " f; if (!ex && m != "-rw-r--r--") print "mode " f }')"
check "archive-owner-mtime-mode" "$([ -z "$meta_bad" ] && echo 0 || echo 1)" "$(printf '%s' "$meta_bad" | head -n 5 | tr '\n' ';')"
check "sha256-checks" "$(cd "$work/a" && sha256sum -c "$(basename "$archive").sha256" >/dev/null; echo $?)"
check "archive-name-contract-format" "$(basename "$archive" | grep -Eq '^sgl-template-[^/]+-contract[0-9]+\.[0-9]+\.tar\.gz$'; echo $?)"

check "refuse-mismatch-tag" "$(cd "$repo" && run_expect_fail bash tools/sgl-template/release-asset.sh sgl-v0.0.0-mismatch "$work/mismatch"; echo $?)"
check "refuse-non-sgl-v-tag" "$(cd "$repo" && run_expect_fail bash tools/sgl-template/release-asset.sh v9.9.9 "$work/non-sgl"; echo $?)"
check "refuse-branch-name" "$(cd "$repo" && run_expect_fail bash tools/sgl-template/release-asset.sh release-asset-test-branch "$work/branch"; echo $?)"
check "refuse-sgl-v-branch" "$(cd "$repo" && run_expect_fail bash tools/sgl-template/release-asset.sh sgl-v9.9.8 "$work/sglbranch"; echo $?)"
check "refuse-existing-archive" "$(cd "$repo" && run_expect_fail bash tools/sgl-template/release-asset.sh "$tag" "$work/a"; echo $?)"

cp "$archive" "$work/flipped.tar.gz"
printf X | dd of="$work/flipped.tar.gz" bs=1 seek=20 conv=notrunc status=none
if same "$archive" "$work/flipped.tar.gz"; then bad "negative-equality-selfcheck"; else ok "negative-equality-selfcheck"; fi

echo "release_asset_test: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
