#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'USAGE'
Usage: SglTools/sgl-golden.sh [--sgl-path <path>] [--check]

Regenerate the SGL golden vectors. <path> is relative to the Unity project
root (the parent of SglTools/) or an absolute path; the default is
Packages/com.rpgmmo.shared-gamelogic.

  --check  regenerate into a temporary directory and compare without writing
  --help   print this help
USAGE
}

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$script_dir/.." && pwd)"
sgl_path="Packages/com.rpgmmo.shared-gamelogic"
check=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --sgl-path)
      if [ "$#" -lt 2 ]; then
        echo "sgl-golden: --sgl-path requires a value" >&2
        exit 2
      fi
      sgl_path="$2"
      shift 2
      ;;
    --check)
      check=1
      shift
      ;;
    --help|-h)
      usage
      exit 0
      ;;
    *)
      echo "sgl-golden: unknown argument: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

case "$sgl_path" in
  /*|[A-Za-z]:*) package_dir="$sgl_path" ;;
  *) package_dir="$root/${sgl_path#./}" ;;
esac
package_dir="$(cd "$package_dir" 2>/dev/null && pwd)" || {
  echo "sgl-golden: SGL package does not exist: $sgl_path" >&2
  exit 2
}
vectors_dir="$package_dir/GoldenVectors"
if [ ! -d "$vectors_dir" ]; then
  echo "sgl-golden: GoldenVectors directory does not exist: $vectors_dir" >&2
  exit 2
fi

if [[ "$sgl_path" = /* || "$sgl_path" =~ ^[A-Za-z]:[\\/] ]]; then
  dotnet_sgl_path="$sgl_path"
else
  dotnet_sgl_path="${sgl_path#./}"
fi

files=(vec2.json movement.json combat.json validation.json motor3d.json projectile.json hitbox_rewind.json)
tmp_dir=""
cleanup() {
  if [ -n "$tmp_dir" ] && [ -d "$tmp_dir" ]; then
    rm -rf "$tmp_dir"
  fi
}
trap cleanup EXIT

log_file="$(mktemp)"
trap 'rm -f "$log_file"; cleanup' EXIT
run_env=()
if [ "$check" -eq 1 ]; then
  tmp_dir="$(mktemp -d)"
  golden_out="$tmp_dir"
  if command -v cygpath >/dev/null 2>&1; then
    golden_out="$(cygpath -m "$tmp_dir")"
  fi
  run_env=("SGL_GOLDEN_OUT=$golden_out")
fi

if ! (cd "$root" && env SGL_GOLDEN_REGEN=1 "${run_env[@]}" dotnet test \
    SglTools/Shared.GameLogic.Tests/platform/Shared.GameLogic.Tests.Platform.csproj \
    --nologo "-p:SglPath=$dotnet_sgl_path" \
    --filter 'FullyQualifiedName~Shared.GameLogic.Tests.Generator') >"$log_file" 2>&1; then
  echo "sgl-golden: dotnet test failed; last 30 log lines:" >&2
  tail -n 30 "$log_file" >&2
  exit 1
fi

# A skipped or filtered-out Regenerate also exits 0: require that it ran and passed.
summary="$(grep -E '(Passed!|Failed!)' "$log_file" | tail -n1 || true)"
ran="$(printf '%s' "$summary" | sed -n 's/.*Passed:[[:space:]]*\([0-9][0-9]*\).*/\1/p')"
if [ "${ran:-0}" -lt 1 ]; then
  echo "sgl-golden: generator did not run (dotnet summary: '${summary:-none}'); last 30 log lines:" >&2
  tail -n 30 "$log_file" >&2
  exit 1
fi

if [ "$check" -eq 1 ]; then
  missing=0
  for file in "${files[@]}"; do
    if [ ! -f "$tmp_dir/$file" ]; then
      echo "sgl-golden: generator did not run: missing $file" >&2
      missing=1
    fi
  done
  [ "$missing" -eq 0 ] || exit 1

  differs=0
  for file in "${files[@]}"; do
    if ! cmp -s "$tmp_dir/$file" "$vectors_dir/$file"; then
      echo "sgl-golden: differs: $file" >&2
      differs=1
    fi
  done
  if [ "$differs" -ne 0 ]; then
    exit 1
  fi
  echo "sgl-golden: check passed (7 files identical)"
  exit 0
fi

if git -C "$root" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  git -C "$root" diff --stat -- "$sgl_path/GoldenVectors/"
else
  echo "sgl-golden: git unavailable; skipping git diff --stat"
fi
echo "sgl-golden: vectors are .json and sgl-identity.py hashes only .cs files, so SglIdentity.cs does not change with the vectors."
echo "sgl-golden: run python3 SglTools/sgl-identity.py --sgl-dir $sgl_path --write only if you changed .cs files."
echo "sgl-golden: aoi.json, snapshot_merger.json, command_opcodes.json and custom_fields.json are replay-only (no generator)."
