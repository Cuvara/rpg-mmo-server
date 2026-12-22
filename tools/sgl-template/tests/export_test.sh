#!/usr/bin/env bash
# Check for tools/sgl-template/export.sh. Exports HEAD to a temp dir and asserts the exact embeddable layout,
# the SGL identity (tree id equality, sgl-id.sh with default and explicit paths, the content id from
# sgl-identity.py: verbatim copy, --check passes, same id as the engine), engine-contract.txt,
# relative out-dir handling, content checks on the exported sgl-ci.yml (no private token, scan image by digest,
# Unity compile action and secrets, every action pinned by SHA), the refusal cases and (if dotnet exists) the
# customer tests.
# Usage: bash tools/sgl-template/tests/export_test.sh      (any cwd inside the repo)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$here"
root="$(git rev-parse --show-toplevel)"
cd "$root"

SGL=backend/gameserver-dotnet/Shared.GameLogic
TPL=tools/sgl-template/template
PKG=Packages/com.rpgmmo.shared-gamelogic
EXPORT="$root/tools/sgl-template/export.sh"

pass=0; fail=0
ok()  { echo "PASS $1"; pass=$((pass+1)); }
bad() { echo "FAIL $1${2:+: $2}"; fail=$((fail+1)); }
check() { # name, status (0 = ok), detail
  if [ "$2" -eq 0 ]; then ok "$1"; else bad "$1" "${3:-}"; fi
}

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
out="$work/export"

head_commit="$(git rev-parse HEAD)"

# expected_files: the allowed file set, sorted, built from git objects of HEAD.
expected_files() {
  {
    git ls-tree -r --name-only "HEAD:$SGL" | sed "s|^|$PKG/|"
    git ls-tree -r --name-only HEAD:backend/content | sed 's|^|GameContent/|'
    git ls-tree -r --name-only "HEAD:$TPL/SglTools/Shared.GameLogic.Tests" | sed 's|^|SglTools/Shared.GameLogic.Tests/|'
    printf '%s\n' SglTools/README.md SglTools/.gitignore SglTools/sgl-id.sh SglTools/sgl-identity.py SglTools/engine-contract.txt \
      .github/workflows/sgl-ci.yml
  } | LC_ALL=C sort
}

# shape_diff <dir>: one line per deviation (UNEXPECTED <file> / MISSING <file>). Empty output = exact shape.
shape_diff() {
  local dir="$1" actual expected
  actual="$(cd "$dir" && find . -type f ! -path './.git/*' | sed 's|^\./||' | LC_ALL=C sort)"
  expected="$(expected_files)"
  LC_ALL=C comm -23 <(printf '%s\n' "$actual") <(printf '%s\n' "$expected") | sed 's/^/UNEXPECTED /'
  LC_ALL=C comm -13 <(printf '%s\n' "$actual") <(printf '%s\n' "$expected") | sed 's/^/MISSING /'
}

# tree_digest <dir>: one hash over every file (names and contents), ignoring .git.
tree_digest() {
  (cd "$1" && find . -type f ! -path './.git/*' | LC_ALL=C sort | while IFS= read -r f; do
    printf '%s %s\n' "$(git hash-object --no-filters "$f")" "$f"
  done | git hash-object --stdin)
}

# commit_dir <dir> <log>: git init + commit everything; local identity only, global config untouched.
commit_dir() {
  (
    cd "$1"
    git init -q
    git config user.name "sgl-template-test"
    git config user.email "sgl-template-test@example.invalid"
    git -c core.autocrlf=false add -A
    git -c core.autocrlf=false commit -q -m "export"
  ) >"$2" 2>&1
}

# --- export HEAD ---
if bash "$EXPORT" "$out" --ref HEAD >"$work/export.log" 2>&1; then
  ok "export-head"
else
  bad "export-head" "$(cat "$work/export.log")"
  echo "export_test: $pass passed, $fail failed"
  exit 1
fi

# --- shape: exactly the allowed files, nothing outside the layout ---
d="$(shape_diff "$out")"
check "shape-exact" "$([ -z "$d" ] && echo 0 || echo 1)" "$(printf '%s' "$d" | head -n 5 | tr '\n' ';')"
top="$(cd "$out" && ls -A | LC_ALL=C sort | tr '\n' ' ')"
check "shape-top-level" "$([ "$top" = ".github GameContent Packages SglTools " ] && echo 0 || echo 1)" "got: $top"
pkgs="$(cd "$out/Packages" && ls -A | tr '\n' ' ')"
check "shape-packages-only-sgl" "$([ "$pkgs" = "com.rpgmmo.shared-gamelogic " ] && echo 0 || echo 1)" "got: $pkgs"

# Pristine copies for the moved-package and subfolder cases (before anything is built in $out).
cp -a "$out" "$work/moved"
mkdir -p "$work/mono"
cp -a "$out" "$work/mono/Client"

# --- negative self-check: the shape function must report strays and a missing file ---
cp -a "$out" "$work/neg"
echo stray > "$work/neg/stray-file.txt"
echo stray > "$work/neg/$PKG/stray.cs"
rm -f "$work/neg/SglTools/engine-contract.txt"
nd="$(shape_diff "$work/neg")"
if printf '%s\n' "$nd" | grep -qx 'UNEXPECTED stray-file.txt' \
   && printf '%s\n' "$nd" | grep -qx "UNEXPECTED $PKG/stray.cs" \
   && printf '%s\n' "$nd" | grep -qx 'MISSING SglTools/engine-contract.txt'; then
  ok "shape-selfcheck-detects-stray-and-missing"
else
  bad "shape-selfcheck-detects-stray-and-missing" "got: $nd"
fi
rm -rf "$work/neg"

# --- relative out-dir resolves against the caller's directory ---
if (cd "$work" && bash "$EXPORT" rel/out >"$work/rel.log" 2>&1); then rc=0; else rc=$?; fi
rd="$( [ -d "$work/rel/out" ] && shape_diff "$work/rel/out" || echo MISSING-DIR)"
check "relative-out-dir" "$([ "$rc" -eq 0 ] && [ -z "$rd" ] && [ ! -e "$root/rel" ] && echo 0 || echo 1)" \
  "exit $rc; $(head -c 300 "$work/rel.log")"
rm -rf "$work/rel"

# --- package files are byte-identical to the engine's Shared.GameLogic blobs ---
blob_bad=0
while IFS=$'\t' read -r meta path; do
  sha="$(printf '%s' "$meta" | awk '{print $3}')"
  got="$(git hash-object --no-filters "$out/$PKG/$path" 2>/dev/null || echo missing)"
  if [ "$got" != "$sha" ]; then blob_bad=$((blob_bad+1)); echo "  blob differs: $PKG/$path"; fi
done < <(git ls-tree -r "HEAD:$SGL")
check "sgl-files-byte-identical" "$blob_bad" "$blob_bad differing file(s)"

# --- commit the export in a fresh repo; the package tree id must equal the engine's ---
if commit_dir "$out" "$work/commit.log"; then ok "commit-export"; else bad "commit-export" "$(cat "$work/commit.log")"; fi
want_tree="$(git rev-parse "HEAD:$SGL")"
pkg_tree="$(cd "$out" && git rev-parse "HEAD:$PKG" 2>/dev/null || true)"
check "package-tree-id-equals-engine" "$([ -n "$want_tree" ] && [ "$pkg_tree" = "$want_tree" ] && echo 0 || echo 1)" \
  "engine $want_tree export '$pkg_tree'"

# --- the builder rejects symlinks, submodules and LFS pointers inside sgl_path and content_path ---
links="$(cd "$out" && find "$PKG" GameContent -type l)"
check "no-symlinks-in-builder-paths" "$([ -z "$links" ] && echo 0 || echo 1)" "$links"
gitlinks="$(cd "$out" && git ls-tree -r HEAD -- "$PKG" GameContent | awk '$1 == "160000"')"
check "no-submodules-in-builder-paths" "$([ -z "$gitlinks" ] && [ ! -e "$out/.gitmodules" ] && echo 0 || echo 1)" "$gitlinks"
lfs="$(cd "$out" && grep -rl --binary-files=without-match '^version https://git-lfs.github.com/spec/' "$PKG" GameContent || true)"
check "no-lfs-pointers-in-builder-paths" "$([ -z "$lfs" ] && echo 0 || echo 1)" "$lfs"

# --- sgl-id.sh ---
want_ver="$(git show "HEAD:$SGL/package.json" | tr -d '\r' | sed -n 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)"
# id_check <name> <dir> <want-sgl-path> [sgl-id args...]
id_check() {
  local name="$1" dir="$2" want_path="$3" id_out want
  shift 3
  id_out="$(cd "$dir" && bash SglTools/sgl-id.sh "$@" 2>&1 || true)"
  want="$(printf 'sgl_path=%s\nsgl_tree_id=%s\nsgl_version=%s' "$want_path" "$want_tree" "$want_ver")"
  check "$name" "$([ -n "$want_tree" ] && [ -n "$want_ver" ] && [ "$id_out" = "$want" ] && echo 0 || echo 1)" \
    "got: $(printf '%s' "$id_out" | tr '\n' ';')"
}
id_check "sgl-id-default-path" "$out" "$PKG"
id_check "sgl-id-explicit-path" "$out" "$PKG" "./$PKG/" HEAD
if (cd "$out" && bash SglTools/sgl-id.sh Packages/no-such-package) >/dev/null 2>&1; then rc=0; else rc=$?; fi
check "sgl-id-wrong-path-fails" "$([ "$rc" -ne 0 ] && echo 0 || echo 1)" "exit $rc"

# Moved package folder: the explicit path finds it, the default path does not.
mv "$work/moved/$PKG" "$work/moved/Packages/my.sgl"
if commit_dir "$work/moved" "$work/moved-commit.log"; then
  id_check "sgl-id-moved-package" "$work/moved" "Packages/my.sgl" Packages/my.sgl
  if (cd "$work/moved" && bash SglTools/sgl-id.sh) >/dev/null 2>&1; then rc=0; else rc=$?; fi
  check "sgl-id-moved-default-fails" "$([ "$rc" -ne 0 ] && echo 0 || echo 1)" "exit $rc"
else
  bad "sgl-id-moved-package" "$(cat "$work/moved-commit.log")"
fi

# Unity project in a repository subfolder: sgl_path is repository-relative.
if commit_dir "$work/mono" "$work/mono-commit.log"; then
  id_check "sgl-id-subfolder-project" "$work/mono/Client" "Client/$PKG"
else
  bad "sgl-id-subfolder-project" "$(cat "$work/mono-commit.log")"
fi

# --- sgl-identity.py (SGL content id) ---
# Same file as the engine's generator, --check passes on the export, and the export has the engine's id.
note_identity=""
gen_blob="$(git rev-parse "HEAD:tools/sgl-identity/sgl-identity.py" 2>/dev/null || true)"
exp_blob="$(git hash-object --no-filters "$out/SglTools/sgl-identity.py" 2>/dev/null || true)"
check "sgl-identity-script-byte-identical" "$([ -n "$gen_blob" ] && [ "$gen_blob" = "$exp_blob" ] && echo 0 || echo 1)" \
  "engine '$gen_blob' export '$exp_blob'"
# Pick an interpreter that runs: python3 may be a non-working Microsoft Store alias on Windows.
py=""
for cand in "${PYTHON:-}" python3 python py; do
  [ -n "$cand" ] || continue
  if "$cand" -c 'import sys; sys.exit(0 if sys.version_info[0] == 3 else 1)' >/dev/null 2>&1; then py="$cand"; break; fi
done
if [ -n "$py" ]; then
  if (cd "$out" && "$py" SglTools/sgl-identity.py --sgl-dir "$PKG" --check) >"$work/idcheck.log" 2>&1; then rc=0; else rc=$?; fi
  check "sgl-identity-check-passes-on-export" "$rc" "exit $rc: $(head -c 300 "$work/idcheck.log")"
  want_id="$("$py" tools/sgl-identity/sgl-identity.py --sgl-dir "$SGL" --print 2>/dev/null | tr -d '\r' || true)"
  got_id="$(cd "$out" && "$py" SglTools/sgl-identity.py --sgl-dir "$PKG" --print 2>/dev/null | tr -d '\r' || true)"
  check "sgl-identity-equals-engine" "$(printf '%s' "$want_id" | grep -Eq '^sgl1-sha256:[0-9a-f]{64}$' && [ "$want_id" = "$got_id" ] && echo 0 || echo 1)" \
    "engine '$want_id' export '$got_id'"
  # The check must be able to fail: append a line to one exported .cs file in a copy.
  cp -a "$out" "$work/stale"
  victim="$(cd "$work/stale/$PKG" && find . -name '*.cs' ! -name SglIdentity.cs ! -path './bin/*' ! -path './obj/*' | LC_ALL=C sort | head -n1)"
  echo "// edited" >> "$work/stale/$PKG/$victim"
  if (cd "$work/stale" && "$py" SglTools/sgl-identity.py --sgl-dir "$PKG" --check) >/dev/null 2>&1; then rc=0; else rc=$?; fi
  check "sgl-identity-check-fails-when-stale" "$([ -n "$victim" ] && [ "$rc" -eq 1 ] && echo 0 || echo 1)" "victim '$victim' exit $rc"
  rm -rf "$work/stale"
else
  echo "NOT_RUN sgl-identity: no working python3, python or py on PATH (set PYTHON=)"
  note_identity=", sgl-identity NOT_RUN"
fi

# --- engine-contract.txt ---
want_contract="$(git show HEAD:tools/sgl-template/engine-contract-version | tr -d '\r' | head -n1 | tr -d '[:space:]')"
ec="$out/SglTools/engine-contract.txt"
keys="$(grep -v -E '^[[:space:]]*(#|$)' "$ec" | cut -d= -f1 | LC_ALL=C sort | tr '\n' ' ')"
check "contract-value" "$(grep -qx "contract=$want_contract" "$ec" && echo 0 || echo 1)" "want contract=$want_contract"
check "contract-engine-commit" "$(grep -qx "engine_commit=$head_commit" "$ec" && echo 0 || echo 1)" "want engine_commit=$head_commit"
check "contract-only-known-keys" "$([ "$keys" = "contract engine_commit " ] && echo 0 || echo 1)" "keys: $keys"
check "contract-no-crlf" "$(grep -q "$(printf '\r')" "$ec" && echo 1 || echo 0)"

# --- exported customer workflow (.github/workflows/sgl-ci.yml) ---
wf="$out/.github/workflows/sgl-ci.yml"
tok="$(grep -rl 'SGL_SCAN_TOKEN' "$out" --exclude-dir=.git || true)"
check "workflow-no-scan-token-anywhere" "$([ -z "$tok" ] && echo 0 || echo 1)" "$tok"
check "workflow-no-private-platform-repo" "$(grep -q 'hosting-platform' "$wf" && echo 1 || echo 0)"
check "workflow-scan-image-by-digest" "$(grep -Eq 'ghcr\.io/cuvara/sgl-scan@sha256:[0-9a-f]{64}' "$wf" && echo 0 || echo 1)"
check "workflow-unity-builder-pinned" "$(grep -Eq '^[[:space:]]*(-[[:space:]]+)?uses:[[:space:]]*game-ci/unity-builder@[0-9a-f]{40}([[:space:]]|$)' "$wf" && echo 0 || echo 1)"
unpinned="$(grep -E '^[[:space:]]*(-[[:space:]]+)?uses:' "$wf" | grep -Ev 'uses:[[:space:]]*[^@[:space:]]+@[0-9a-f]{40}([[:space:]]|$)' || true)"
check "workflow-all-actions-pinned-by-sha" "$([ -z "$unpinned" ] && grep -Eq '^[[:space:]]*(-[[:space:]]+)?uses:' "$wf" && echo 0 || echo 1)" "$unpinned"
unity_missing=""
for s in UNITY_LICENSE UNITY_EMAIL UNITY_PASSWORD; do grep -q "$s" "$wf" || unity_missing="$unity_missing $s"; done
check "workflow-names-unity-secrets" "$([ -z "$unity_missing" ] && echo 0 || echo 1)" "missing:$unity_missing"

# --- refusal: non-empty out dir ---
before="$(tree_digest "$out")"
if bash "$EXPORT" "$out" >"$work/refuse.log" 2>&1; then rc=0; else rc=$?; fi
after="$(tree_digest "$out")"
check "refuse-non-empty-dir" "$([ "$rc" -ne 0 ] && echo 0 || echo 1)" "exit code $rc"
check "refuse-leaves-dir-unchanged" "$([ "$before" = "$after" ] && echo 0 || echo 1)"
status="$(cd "$out" && git status --porcelain)"
check "refuse-git-status-clean" "$([ -z "$status" ] && echo 0 || echo 1)" "$(printf '%s' "$status" | head -n 3)"

# --- refusal: unknown ref ---
if bash "$EXPORT" "$work/badref" --ref no-such-ref-xyz >"$work/badref.log" 2>&1; then rc=0; else rc=$?; fi
check "unknown-ref-fails" "$([ "$rc" -ne 0 ] && [ ! -e "$work/badref" ] && echo 0 || echo 1)" "exit $rc"

# --- customer tests ---
dotnet_note=""
if command -v dotnet >/dev/null 2>&1; then
  # dotnet_check <name> <dir> <log> [extra dotnet args...]
  dotnet_check() {
    local name="$1" dir="$2" log="$3" drc line p f
    shift 3
    if (cd "$dir" && dotnet test SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj --nologo "$@") >"$log" 2>&1; then drc=0; else drc=$?; fi
    line="$(grep -E '(Passed!|Failed!)' "$log" | tail -n1 || true)"
    p="$(printf '%s' "$line" | sed -n 's/.*Passed:[[:space:]]*\([0-9][0-9]*\).*/\1/p')"
    f="$(printf '%s' "$line" | sed -n 's/.*Failed:[[:space:]]*\([0-9][0-9]*\).*/\1/p')"
    p="${p:-0}"; f="${f:-0}"
    echo "$name counts: Passed=$p Failed=$f (exit $drc)"
    if [ "$drc" -eq 0 ] && [ "$f" -eq 0 ] && [ "$p" -gt 0 ]; then
      ok "$name"
    else
      bad "$name" "exit $drc passed=$p failed=$f"
      tail -n 20 "$log"
    fi
  }
  dotnet_check "dotnet-test" "$out" "$work/dotnet.log"
  dotnet_check "dotnet-test-moved-sglpath" "$work/moved" "$work/dotnet-moved.log" -p:SglPath=Packages/my.sgl
  # The test build must not write into the package folder (Unity would import bin/ or obj/ there).
  pkg_status="$(cd "$out" && git status --porcelain --untracked-files=all -- "$PKG")"
  check "dotnet-test-leaves-package-clean" "$([ -z "$pkg_status" ] && echo 0 || echo 1)" \
    "$(printf '%s' "$pkg_status" | head -n 3)"
else
  echo "NOT_RUN dotnet-test: dotnet not on PATH"
  dotnet_note=", dotnet-test NOT_RUN"
fi

echo "export_test: $pass passed, $fail failed$dotnet_note$note_identity"
[ "$fail" -eq 0 ]
