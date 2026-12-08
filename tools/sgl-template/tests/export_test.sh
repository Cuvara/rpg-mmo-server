#!/usr/bin/env bash
# Check for tools/sgl-template/export.sh. Exports HEAD to a temp dir and asserts the exact shape,
# the SGL identity, engine-contract.txt, the refusal cases and (if dotnet exists) the customer tests.
# Usage: bash tools/sgl-template/tests/export_test.sh      (any cwd inside the repo)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$here"
root="$(git rev-parse --show-toplevel)"
cd "$root"

SGL=backend/gameserver-dotnet/Shared.GameLogic
TPL=tools/sgl-template/template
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
    git ls-tree -r --name-only "HEAD:$SGL" | sed 's|^|Shared.GameLogic/|'
    git ls-tree -r --name-only HEAD:backend/content | sed 's|^|content/|'
    git ls-tree -r --name-only "HEAD:$TPL/Shared.GameLogic.Tests" | sed 's|^|Shared.GameLogic.Tests/|'
    printf '%s\n' README.md .gitignore .github/workflows/sgl-ci.yml scripts/sgl-id.sh engine-contract.txt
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

# --- export HEAD ---
if bash "$EXPORT" "$out" --ref HEAD >"$work/export.log" 2>&1; then
  ok "export-head"
else
  bad "export-head" "$(cat "$work/export.log")"
  echo "export_test: $pass passed, $fail failed"
  exit 1
fi

# --- shape ---
d="$(shape_diff "$out")"
check "shape-exact" "$([ -z "$d" ] && echo 0 || echo 1)" "$(printf '%s' "$d" | head -n 5 | tr '\n' ';')"

# --- negative self-check: the shape function must report a stray and a missing file ---
cp -a "$out" "$work/neg"
echo stray > "$work/neg/stray-file.txt"
rm -f "$work/neg/engine-contract.txt"
nd="$(shape_diff "$work/neg")"
if printf '%s\n' "$nd" | grep -qx 'UNEXPECTED stray-file.txt' && printf '%s\n' "$nd" | grep -qx 'MISSING engine-contract.txt'; then
  ok "shape-selfcheck-detects-stray-and-missing"
else
  bad "shape-selfcheck-detects-stray-and-missing" "got: $nd"
fi
rm -rf "$work/neg"

# --- Shared.GameLogic files are byte-identical to the git blobs ---
blob_bad=0
while IFS=$'\t' read -r meta path; do
  sha="$(printf '%s' "$meta" | awk '{print $3}')"
  got="$(git hash-object --no-filters "$out/Shared.GameLogic/$path" 2>/dev/null || echo missing)"
  if [ "$got" != "$sha" ]; then blob_bad=$((blob_bad+1)); echo "  blob differs: Shared.GameLogic/$path"; fi
done < <(git ls-tree -r "HEAD:$SGL")
check "sgl-files-byte-identical" "$blob_bad" "$blob_bad differing file(s)"

# --- commit the export in a fresh repo; local identity only, global config untouched ---
if (
  cd "$out"
  git init -q
  git config user.name "sgl-template-test"
  git config user.email "sgl-template-test@example.invalid"
  git -c core.autocrlf=false add -A
  git -c core.autocrlf=false commit -q -m "export"
) >"$work/commit.log" 2>&1; then ok "commit-export"; else bad "commit-export" "$(cat "$work/commit.log")"; fi

# --- sgl-id.sh ---
want_tree="$(git rev-parse "HEAD:$SGL")"
want_ver="$(git show "HEAD:$SGL/package.json" | tr -d '\r' | sed -n 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)"
id_out="$(cd "$out" && bash scripts/sgl-id.sh 2>&1 || true)"
got_tree="$(printf '%s\n' "$id_out" | sed -n 's/^sgl_tree_id=//p')"
got_ver="$(printf '%s\n' "$id_out" | sed -n 's/^sgl_version=//p')"
check "sgl-id-tree" "$([ -n "$want_tree" ] && [ "$got_tree" = "$want_tree" ] && echo 0 || echo 1)" "want $want_tree got '$got_tree'"
check "sgl-id-version" "$([ -n "$want_ver" ] && [ "$got_ver" = "$want_ver" ] && echo 0 || echo 1)" "want '$want_ver' got '$got_ver'"
check "sgl-id-two-lines" "$([ "$(printf '%s\n' "$id_out" | wc -l | tr -d ' ')" = 2 ] && echo 0 || echo 1)" "$id_out"

# --- engine-contract.txt ---
want_contract="$(git show HEAD:tools/sgl-template/engine-contract-version | tr -d '\r' | head -n1 | tr -d '[:space:]')"
ec="$out/engine-contract.txt"
keys="$(grep -v -E '^[[:space:]]*(#|$)' "$ec" | cut -d= -f1 | LC_ALL=C sort | tr '\n' ' ')"
check "contract-value" "$(grep -qx "contract=$want_contract" "$ec" && echo 0 || echo 1)" "want contract=$want_contract"
check "contract-engine-commit" "$(grep -qx "engine_commit=$head_commit" "$ec" && echo 0 || echo 1)" "want engine_commit=$head_commit"
check "contract-only-known-keys" "$([ "$keys" = "contract engine_commit " ] && echo 0 || echo 1)" "keys: $keys"
check "contract-no-crlf" "$(grep -q "$(printf '\r')" "$ec" && echo 1 || echo 0)"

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
  if (cd "$out" && dotnet test Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj --nologo) >"$work/dotnet.log" 2>&1; then drc=0; else drc=$?; fi
  line="$(grep -E '(Passed!|Failed!)' "$work/dotnet.log" | tail -n1 || true)"
  p="$(printf '%s' "$line" | sed -n 's/.*Passed:[[:space:]]*\([0-9][0-9]*\).*/\1/p')"
  f="$(printf '%s' "$line" | sed -n 's/.*Failed:[[:space:]]*\([0-9][0-9]*\).*/\1/p')"
  p="${p:-0}"; f="${f:-0}"
  echo "dotnet-test counts: Passed=$p Failed=$f (exit $drc)"
  if [ "$drc" -eq 0 ] && [ "$f" -eq 0 ] && [ "$p" -gt 0 ]; then
    ok "dotnet-test"
  else
    bad "dotnet-test" "exit $drc passed=$p failed=$f"
    tail -n 20 "$work/dotnet.log"
  fi
else
  echo "NOT_RUN dotnet-test: dotnet not on PATH"
  dotnet_note=", dotnet-test NOT_RUN"
fi

echo "export_test: $pass passed, $fail failed$dotnet_note"
[ "$fail" -eq 0 ]
