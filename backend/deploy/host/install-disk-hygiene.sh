#!/usr/bin/env bash
# Install the VM disk hygiene script, its systemd units and its env file.
# Idempotent: a file identical to the installed one is reported "unchanged".
#
# Usage: install-disk-hygiene.sh [--dry-run] [--root <dir>] [--help]
#   --dry-run     print what would happen, write nothing, run no systemctl
#   --root <dir>  prefix every destination with <dir> and skip systemctl (tests)
set -euo pipefail

usage() {
  cat <<'USAGE'
Usage: install-disk-hygiene.sh [--dry-run] [--root <dir>] [--help]

Installs (run as root on the VM):
  /usr/local/sbin/rpg-disk-hygiene              from host/disk-hygiene.sh (0755)
  /etc/systemd/system/rpg-disk-hygiene.service  from systemd/
  /etc/systemd/system/rpg-disk-hygiene.timer    from systemd/
  /etc/rpg-mmo/disk-hygiene.env                 from host/disk-hygiene.env.example,
                                                only when absent
then runs systemctl daemon-reload and enable --now rpg-disk-hygiene.timer.

  --dry-run     print what would happen, write nothing, run no systemctl
  --root <dir>  prefix destinations with <dir>; no systemctl (for tests)
USAGE
}

dry_run=0
root=""
while [ $# -gt 0 ]; do
  case "$1" in
    --dry-run) dry_run=1 ;;
    --root)
      [ $# -ge 2 ] || { echo "install-disk-hygiene: --root needs a directory" >&2; exit 2; }
      root="${2%/}"
      shift
      ;;
    -h|--help) usage; exit 0 ;;
    *) echo "install-disk-hygiene: unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done

here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
unit_src="$(cd -- "$here/../systemd" && pwd)"

script_src="$here/disk-hygiene.sh"
env_src="$here/disk-hygiene.env.example"
service_src="$unit_src/rpg-disk-hygiene.service"
timer_src="$unit_src/rpg-disk-hygiene.timer"

script_dst="$root/usr/local/sbin/rpg-disk-hygiene"
service_dst="$root/etc/systemd/system/rpg-disk-hygiene.service"
timer_dst="$root/etc/systemd/system/rpg-disk-hygiene.timer"
env_dst="$root/etc/rpg-mmo/disk-hygiene.env"

for f in "$script_src" "$env_src" "$service_src" "$timer_src"; do
  [ -f "$f" ] || { echo "install-disk-hygiene: missing source file: $f" >&2; exit 1; }
done

# Only set owner when really root on the real filesystem.
owner_args=()
if [ -z "$root" ] && [ "$(id -u)" -eq 0 ]; then
  owner_args=(-o root -g root)
fi

changed=0

# put <src> <dst> <mode> <label> [only-if-absent]
put() {
  local src="$1" dst="$2" mode="$3" label="$4" keep="${5:-}" state
  if [ -e "$dst" ]; then
    if [ "$keep" = "keep" ]; then
      echo "$label: kept (exists, never overwritten)"
      return 0
    fi
    if cmp -s "$src" "$dst"; then
      echo "$label: unchanged"
      return 0
    fi
    state="updated"
  else
    state="installed"
  fi
  changed=1
  if [ "$dry_run" -eq 1 ]; then
    echo "$label: would be $state (dry run)"
    return 0
  fi
  install -d -m 0755 ${owner_args[@]+"${owner_args[@]}"} "$(dirname -- "$dst")"
  install -m "$mode" ${owner_args[@]+"${owner_args[@]}"} "$src" "$dst"
  echo "$label: $state"
}

put "$script_src"  "$script_dst"  0755 "script"
put "$service_src" "$service_dst" 0644 "service"
put "$timer_src"   "$timer_dst"   0644 "timer"
put "$env_src"     "$env_dst"     0644 "env" keep

if [ -n "$root" ]; then
  echo "systemctl: skipped (--root)"
elif [ "$dry_run" -eq 1 ]; then
  echo "systemctl: would run daemon-reload and enable --now rpg-disk-hygiene.timer (dry run)"
else
  systemctl daemon-reload
  systemctl enable --now rpg-disk-hygiene.timer
  echo "systemctl: daemon-reload done, rpg-disk-hygiene.timer enabled"
fi

if [ "$changed" -eq 0 ]; then
  echo "install-disk-hygiene: nothing changed"
fi
