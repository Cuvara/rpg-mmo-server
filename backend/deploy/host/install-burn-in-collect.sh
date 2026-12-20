#!/usr/bin/env bash
# Install the VM burn-in evidence script, its systemd units and its env file.
# Idempotent: a file identical to the installed one is reported "unchanged".
#
# Usage: install-burn-in-collect.sh [--dry-run] [--root <dir>] [--uninstall] [--help]
#   --dry-run     print what would happen, write nothing, run no systemctl
#   --root <dir>  prefix every destination with <dir> and skip systemctl (tests)
set -euo pipefail

usage() {
  cat <<'USAGE'
Usage: install-burn-in-collect.sh [--dry-run] [--root <dir>] [--uninstall] [--help]

Installs (run as root on the VM):
  /usr/local/sbin/rpg-burn-in-collect              from host/burn-in-collect.sh (0755)
  /etc/systemd/system/rpg-burn-in-collect.service  from systemd/
  /etc/systemd/system/rpg-burn-in-collect.timer    from systemd/
  /etc/rpg-mmo/burn-in.env                 from host/burn-in.env.example,
                                                only when absent
then reloads systemd, enables the timer and starts the service for a first snapshot.

  --dry-run     print what would happen, write nothing, run no systemctl
  --root <dir>  prefix destinations with <dir>; no systemctl (for tests)
  --uninstall   disable timer, stop service, remove units/script; keep evidence and env
USAGE
}

dry_run=0
uninstall=0
root=""
while [ $# -gt 0 ]; do
  case "$1" in
    --dry-run) dry_run=1 ;;
    --uninstall) uninstall=1 ;;
    --root)
      [ $# -ge 2 ] || { echo "install-burn-in-collect: --root needs a directory" >&2; exit 2; }
      root="${2%/}"
      shift
      ;;
    -h|--help) usage; exit 0 ;;
    *) echo "install-burn-in-collect: unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done

here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
unit_src="$(cd -- "$here/../systemd" && pwd)"

script_src="$here/burn-in-collect.sh"
env_src="$here/burn-in.env.example"
service_src="$unit_src/rpg-burn-in-collect.service"
timer_src="$unit_src/rpg-burn-in-collect.timer"

script_dst="$root/usr/local/sbin/rpg-burn-in-collect"
service_dst="$root/etc/systemd/system/rpg-burn-in-collect.service"
timer_dst="$root/etc/systemd/system/rpg-burn-in-collect.timer"
env_dst="$root/etc/rpg-mmo/burn-in.env"

if [ "$uninstall" -eq 1 ]; then
  if [ -z "$root" ]; then
    if [ "$dry_run" -eq 1 ]; then
      echo "systemctl: would disable --now timer and stop service (dry run)"
    else
      if [ -e "$timer_dst" ]; then
        systemctl disable --now rpg-burn-in-collect.timer
      fi
      if [ -e "$service_dst" ]; then
        systemctl stop rpg-burn-in-collect.service
      fi
    fi
  fi
  for f in "$script_dst" "$service_dst" "$timer_dst"; do
    if [ "$dry_run" -eq 1 ]; then
      echo "uninstall: would remove $f"
    else
      rm -f -- "$f"
    fi
  done
  if [ -z "$root" ] && [ "$dry_run" -eq 0 ]; then
    systemctl daemon-reload
  fi
  echo "uninstall: evidence directory and env kept"
  exit 0
fi

for f in "$script_src" "$env_src" "$service_src" "$timer_src"; do
  [ -f "$f" ] || { echo "install-burn-in-collect: missing source file: $f" >&2; exit 1; }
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

if [ "$dry_run" -eq 1 ]; then
  echo "evidence directory: would ensure 0750 (dry run)"
else
  install -d -m 0750 ${owner_args[@]+"${owner_args[@]}"} "$root/var/lib/rpg-burn-in"
fi

if [ -n "$root" ]; then
  echo "systemctl: skipped (--root)"
elif [ "$dry_run" -eq 1 ]; then
  echo "systemctl: would run daemon-reload, enable --now timer and start service (dry run)"
else
  systemctl daemon-reload
  systemctl enable --now rpg-burn-in-collect.timer
  systemctl start rpg-burn-in-collect.service
  echo "systemctl: daemon-reload done, rpg-burn-in-collect.timer enabled"
fi

if [ "$changed" -eq 0 ]; then
  echo "install-burn-in-collect: nothing changed"
fi
