#!/usr/bin/env bash
# Import an exported SGL asset into a clean Unity 6 project.
# Usage: unity_import_test.sh <archive.tar.gz> [--unity <editor path>]
set -u

usage() {
  cat >&2 <<'EOF'
usage: unity_import_test.sh <archive.tar.gz> [--unity <editor path>]
Unity Hub locations (used for reference; this script does not scan them):
  Windows: C:/Program Files/Unity/Hub/Editor/6000.*/Editor/Unity.exe
  macOS:   /Applications/Unity/Hub/Editor/6000.*/Unity.app/Contents/MacOS/Unity
  Linux:   ~/Unity/Hub/Editor/6000.*/Editor/Unity
EOF
  exit 2
}

archive=""
unity_arg=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --unity)
      [ "$#" -ge 2 ] || usage
      unity_arg="$2"
      shift 2
      ;;
    -h|--help) usage ;;
    -*) usage ;;
    *) [ -z "$archive" ] || usage; archive="$1"; shift ;;
  esac
done
[ -n "$archive" ] || usage

fail_reason=""
work=""
cleanup() {
  # A FAIL keeps the work directory so the logs it names can be read.
  if [ -n "$work" ] && [ "${KEEP_WORK:-0}" != 1 ] && [ -z "$fail_reason" ]; then
    rm -rf "$work"
  fi
}
trap cleanup EXIT

fail() {
  fail_reason="$1"
  [ -z "$work" ] || echo "unity_import_test: logs kept in $work" >&2
  printf 'unity_import_test: FAIL %s\n' "$fail_reason"
  exit 1
}

if [ ! -f "$archive" ]; then
  fail "archive not found: $archive"
fi
archive_dir=$(cd "$(dirname "$archive")" && pwd) || fail "cannot resolve archive directory"
archive_file=$(basename "$archive")
archive="$archive_dir/$archive_file"
sha_file="$archive.sha256"
if [ -f "$sha_file" ]; then
  if ! command -v sha256sum >/dev/null 2>&1; then
    fail "sha256sum is required to verify $sha_file"
  fi
  if ! (cd "$archive_dir" && sha256sum -c "$archive_file.sha256") >/dev/null 2>&1; then
    fail "archive checksum mismatch"
  fi
fi

UNITY=""
if [ -n "$unity_arg" ]; then
  UNITY="$unity_arg"
elif [ -n "${UNITY_EDITOR:-}" ]; then
  UNITY="$UNITY_EDITOR"
else
  UNITY=$(command -v Unity 2>/dev/null || true)
  [ -n "$UNITY" ] || UNITY=$(command -v Unity.exe 2>/dev/null || true)
fi
if [ -z "$UNITY" ] || [ ! -x "$UNITY" ]; then
  printf 'unity_import_test: NOT_RUN Unity editor not found (use --unity or UNITY_EDITOR)\n'
  exit 3
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/sgl-unity-import.XXXXXX") || fail "cannot create temporary directory"
if [ "${KEEP_WORK:-0}" = 1 ]; then
  echo "unity_import_test: work directory kept at $work" >&2
fi
project="$work/project"
create_log="$work/create.log"
import_log="$work/import.log"

# Git Bash/MSYS passes POSIX paths to native Unity.exe only after conversion.
unity_project="$project"
unity_log_create="$create_log"
unity_log_import="$import_log"
case "$(uname -s 2>/dev/null || true)" in
  MINGW*|MSYS*|CYGWIN*)
    if command -v cygpath >/dev/null 2>&1; then
      unity_project=$(cygpath -w "$project")
      unity_log_create=$(cygpath -w "$create_log")
      unity_log_import=$(cygpath -w "$import_log")
    fi
    ;;
esac

if ! "$UNITY" -batchmode -nographics -quit -createProject "$unity_project" -logFile "$unity_log_create" >/dev/null 2>&1; then
  fail "Unity project creation failed (see $create_log)"
fi
[ -d "$project" ] || fail "Unity did not create project directory"
if ! tar -xzf "$archive" -C "$project"; then
  fail "archive extraction failed"
fi
if ! "$UNITY" -batchmode -nographics -quit -projectPath "$unity_project" -logFile "$unity_log_import" >/dev/null 2>&1; then
  fail "Unity import failed (see $import_log)"
fi

if [ -f "$import_log" ] && grep -n -m 20 'error CS' "$import_log"; then
  fail "C# compiler errors found in import log"
fi
lock="$project/Packages/packages-lock.json"
[ -f "$lock" ] || fail "Packages/packages-lock.json is missing"
if ! awk '
  /"com\.rpgmmo\.shared-gamelogic"[[:space:]]*:/ { in_pkg=1 }
  in_pkg && /"source"[[:space:]]*:[[:space:]]*"embedded"/ { found=1 }
  in_pkg && /^[[:space:]]*}[,]?[[:space:]]*$/ { if (found) exit 0; exit 1 }
  END { if (found) exit 0; exit 1 }
' "$lock"; then
  fail "embedded com.rpgmmo.shared-gamelogic package is missing from packages-lock.json"
fi

printf 'unity_import_test: PASS Unity project created and SGL package imported\n'
exit 0
