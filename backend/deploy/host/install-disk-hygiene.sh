#!/usr/bin/env bash
# Install the VM disk hygiene script, its systemd units, its env file, the
# journald size cap and the docker json-file log caps.
# Idempotent: a file identical to the installed one is reported "unchanged".
#
# Usage: install-disk-hygiene.sh [--dry-run] [--root <dir>] [--no-docker-log-caps] [--help]
#   --dry-run              print what would happen, write nothing, run no systemctl
#   --root <dir>           prefix every destination with <dir> and skip systemctl (tests)
#   --no-docker-log-caps   leave /etc/docker/daemon.json alone
set -euo pipefail

usage() {
  cat <<'USAGE'
Usage: install-disk-hygiene.sh [--dry-run] [--root <dir>] [--no-docker-log-caps] [--help]

Installs (run as root on the VM):
  /usr/local/sbin/rpg-disk-hygiene              from host/disk-hygiene.sh (0755)
  /usr/local/sbin/rpg-disk-hygiene-probe        from host/disk-hygiene-probe.sh (0755):
                                                read-only report of timer state, last run,
                                                df and the home .local breakdown
  /etc/systemd/system/rpg-disk-hygiene.service  from systemd/
  /etc/systemd/system/rpg-disk-hygiene.timer    from systemd/
  /etc/systemd/system/rpg-notify-failure@.service
                                                from systemd/, only when absent: the
                                                service has OnFailure= pointing at it, and
                                                other units on the VM may already use a
                                                host-edited copy (RPG_DEPLOY_DIR), which is
                                                never overwritten
  /etc/rpg-mmo/disk-hygiene.env                from host/disk-hygiene.env.example,
                                                only when absent
  /etc/systemd/journald.conf.d/60-rpg-disk-hygiene.conf
                                                journald SystemMaxUse=200M (0644);
                                                systemd-journald is restarted when it changed
  /etc/docker/daemon.json                       json-file log caps (max-size 50m,
                                                max-file 3): written when absent, merged
                                                when it has no log-driver/log-opts, kept
                                                when it has either, refused when it is not
                                                a JSON object. Needs python3 when the file
                                                exists. dockerd is NEVER restarted or
                                                reloaded: the caps apply to containers
                                                created after the next dockerd restart.
then runs systemctl daemon-reload and enable --now rpg-disk-hygiene.timer.

  --dry-run              print what would happen, write nothing, run no systemctl
  --root <dir>           prefix destinations with <dir>; no systemctl (for tests)
  --no-docker-log-caps   do not touch /etc/docker/daemon.json
USAGE
}

dry_run=0
root=""
docker_log_caps=1
while [ $# -gt 0 ]; do
  case "$1" in
    --dry-run) dry_run=1 ;;
    --root)
      [ $# -ge 2 ] || { echo "install-disk-hygiene: --root needs a directory" >&2; exit 2; }
      root="${2%/}"
      shift
      ;;
    --no-docker-log-caps) docker_log_caps=0 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "install-disk-hygiene: unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done

here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
unit_src="$(cd -- "$here/../systemd" && pwd)"

script_src="$here/disk-hygiene.sh"
probe_src="$here/disk-hygiene-probe.sh"
env_src="$here/disk-hygiene.env.example"
service_src="$unit_src/rpg-disk-hygiene.service"
timer_src="$unit_src/rpg-disk-hygiene.timer"
notifier_src="$unit_src/rpg-notify-failure@.service"

script_dst="$root/usr/local/sbin/rpg-disk-hygiene"
probe_dst="$root/usr/local/sbin/rpg-disk-hygiene-probe"
service_dst="$root/etc/systemd/system/rpg-disk-hygiene.service"
timer_dst="$root/etc/systemd/system/rpg-disk-hygiene.timer"
notifier_dst="$root/etc/systemd/system/rpg-notify-failure@.service"
env_dst="$root/etc/rpg-mmo/disk-hygiene.env"
journald_dst="$root/etc/systemd/journald.conf.d/60-rpg-disk-hygiene.conf"
daemon_dst="$root/etc/docker/daemon.json"

for f in "$script_src" "$probe_src" "$env_src" "$service_src" "$timer_src" "$notifier_src"; do
  [ -f "$f" ] || { echo "install-disk-hygiene: missing source file: $f" >&2; exit 1; }
done

# Only set owner when really root on the real filesystem.
owner_args=()
if [ -z "$root" ] && [ "$(id -u)" -eq 0 ]; then
  owner_args=(-o root -g root)
fi

changed=0
put_state=""

tmpd="$(mktemp -d)"
trap 'rm -rf "$tmpd"' EXIT

# Generated sources.
journald_src="$tmpd/60-rpg-disk-hygiene.conf"
printf '[Journal]\nSystemMaxUse=200M\n' > "$journald_src"

daemon_py=$(cat <<'PYEOF'
import json
import sys

mode = sys.argv[1]
try:
    data = json.loads(sys.stdin.buffer.read().decode("utf-8"))
except ValueError as exc:
    sys.stderr.write("daemon.json is not valid JSON: %s\n" % exc)
    sys.exit(3)
if not isinstance(data, dict):
    sys.stderr.write("daemon.json is not a JSON object\n")
    sys.exit(3)
if mode == "check":
    print("kept" if ("log-driver" in data or "log-opts" in data) else "merge")
else:
    data["log-driver"] = "json-file"
    data["log-opts"] = {"max-size": "50m", "max-file": "3"}
    sys.stdout.write(json.dumps(data, indent=2) + "\n")
PYEOF
)

# Docker log caps: decide and prepare everything BEFORE any file is written,
# so a refusal leaves the host untouched.
# python3 command (tests point DISK_HYGIENE_PYTHON at a fake).
python_bin=${DISK_HYGIENE_PYTHON:-python3}
daemon_action=""
daemon_new="$tmpd/daemon.json"
if [ "$docker_log_caps" -eq 1 ]; then
  if [ -e "$daemon_dst" ]; then
    if ! "$python_bin" -c 'import json, sys' >/dev/null 2>&1; then
      echo "install-disk-hygiene: python3 is required to merge $daemon_dst; install it or pass --no-docker-log-caps" >&2
      exit 1
    fi
    verdict="$("$python_bin" -c "$daemon_py" check < "$daemon_dst")" || {
      echo "install-disk-hygiene: refusing to change $daemon_dst" >&2
      exit 1
    }
    if [ "$verdict" = "kept" ]; then
      daemon_action="keep"
    else
      "$python_bin" -c "$daemon_py" merge < "$daemon_dst" > "$daemon_new"
      daemon_action="update"
    fi
  else
    printf '{"log-driver": "json-file", "log-opts": {"max-size": "50m", "max-file": "3"}}\n' > "$daemon_new"
    daemon_action="create"
  fi
  # A real run validates the new file before anything is installed.
  if [ "$daemon_action" != "keep" ] && [ -z "$root" ] && [ "$dry_run" -eq 0 ] \
     && command -v dockerd >/dev/null 2>&1; then
    if ! dockerd --validate --config-file "$daemon_new" >/dev/null 2>&1; then
      echo "install-disk-hygiene: dockerd --validate rejected the new daemon.json; $daemon_dst left untouched" >&2
      exit 1
    fi
  fi
fi

# put <src> <dst> <mode> <label> [only-if-absent]
# Sets put_state to installed/updated when the destination changes (or would).
put() {
  local src="$1" dst="$2" mode="$3" label="$4" keep="${5:-}" state
  put_state=""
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
  put_state="$state"
  if [ "$dry_run" -eq 1 ]; then
    echo "$label: would be $state (dry run)"
    return 0
  fi
  install -d -m 0755 ${owner_args[@]+"${owner_args[@]}"} "$(dirname -- "$dst")"
  install -m "$mode" ${owner_args[@]+"${owner_args[@]}"} "$src" "$dst"
  echo "$label: $state"
}

put "$script_src"  "$script_dst"  0755 "script"
put "$probe_src"   "$probe_dst"   0755 "probe"
put "$service_src" "$service_dst" 0644 "service"
put "$timer_src"   "$timer_dst"   0644 "timer"
put "$notifier_src" "$notifier_dst" 0644 "notifier" keep
put "$env_src"     "$env_dst"     0644 "env" keep
put "$journald_src" "$journald_dst" 0644 "journald"

if [ -n "$put_state" ]; then
  if [ -n "$root" ]; then
    echo "journald: restart skipped (--root)"
  elif [ "$dry_run" -eq 1 ]; then
    echo "journald: would restart systemd-journald (dry run)"
  else
    systemctl restart systemd-journald
    echo "journald: systemd-journald restarted"
  fi
fi

case "$daemon_action" in
  keep)
    echo "daemon.json: kept (log settings already present)"
    ;;
  create|update)
    if [ "$daemon_action" = "create" ]; then daemon_state="installed"; else daemon_state="updated"; fi
    changed=1
    if [ "$dry_run" -eq 1 ]; then
      echo "daemon.json: would be $daemon_state (dry run)"
    else
      install -d -m 0755 ${owner_args[@]+"${owner_args[@]}"} "$(dirname -- "$daemon_dst")"
      daemon_tmp="$daemon_dst.rpg-tmp.$$"
      install -m 0644 ${owner_args[@]+"${owner_args[@]}"} "$daemon_new" "$daemon_tmp"
      mv -f "$daemon_tmp" "$daemon_dst"
      echo "daemon.json: $daemon_state"
    fi
    echo "docker: log caps apply to containers created after the next dockerd restart; dockerd was not restarted"
    ;;
  *)
    echo "daemon.json: skipped (--no-docker-log-caps)"
    ;;
esac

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
