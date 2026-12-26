#!/usr/bin/env bash
# Install the VM disk hygiene script, its systemd units, its env file, the
# journald size cap and the docker json-file log caps.
# Idempotent: a file identical to the installed one is reported "unchanged".
#
# Usage: install-disk-hygiene.sh [--dry-run] [--root <dir>] [--no-docker-log-caps]
#                                [--tenant-state-dirs <dirs>] [--control-plane-repos <repos>] [--help]
# --host-maint is the wrapper's files-only mode: no self-update or service activation.
#   --dry-run              print what would happen, write nothing, run no systemctl
#   --root <dir>           prefix every destination with <dir> and skip systemctl (tests)
#   --no-docker-log-caps   leave /etc/docker/daemon.json alone
#   --tenant-state-dirs <dirs>
#                          DISK_HYGIENE_TENANT_STATE_DIRS to write: one argument, absolute
#                          directories separated by spaces; "" means explicitly none
#   --control-plane-repos <repos>
#                          DISK_HYGIENE_CONTROL_PLANE_REPOS to write: one argument, image
#                          repositories (no tag, no digest) separated by spaces; "" means none
# A value for either key is written into /etc/rpg-mmo/disk-hygiene.env only when that file has no
# active line for the key: an operator value is never changed. Without an option the installer
# detects the value (see usage()).
set -euo pipefail

usage() {
  cat <<'USAGE'
Usage: install-disk-hygiene.sh [--dry-run] [--root <dir>] [--no-docker-log-caps]
                               [--tenant-state-dirs <dirs>] [--control-plane-repos <repos>]
                               [--host-maint] [--help]

Installs (run as root on the VM):
  /usr/local/sbin/rpg-disk-hygiene              from host/disk-hygiene.sh (0755)
  /usr/local/sbin/rpg-host-maint                from host/rpg-host-maint (0755 root:root);
                                                manual/bootstrap installs only, no self-update
  /etc/rpg-mmo/host-maint.env                   from host/host-maint.env.example (0644),
                                                only when absent; root-owned configuration
  /etc/sudoers.d/rpg-host-maint                 restricted gha-runner install/prune rule (0440),
                                                validated with visudo before any install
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
  /etc/rpg-mmo/disk-hygiene.env                from host/disk-hygiene.env.example when
                                                absent. Two keys are then appended, once,
                                                when the file has no active line for them
                                                (an operator value, even an empty one, is
                                                never changed; a commented line does not
                                                count): DISK_HYGIENE_TENANT_STATE_DIRS and
                                                DISK_HYGIENE_CONTROL_PLANE_REPOS. The value
                                                is the option, else what is detected:
                                                  tenant state dirs: each existing dir that
                                                  holds tenants.tsv, from this deploy tree,
                                                  TENANT_STATE_DIR / TENANT_PLATFORM_DIR in
                                                  /etc/rpg-mmo/tenant-backup.env,
                                                  /opt/rpg-mmo/deploy/tenant/state and
                                                  /home/*/actions-runner*/_work/*/*/backend/
                                                  deploy/tenant/state;
                                                  control-plane repos: the images of the
                                                  control-plane service of the hp-control-plane
                                                  compose project (not its db service), from
                                                  docker ps (read-only), tag and digest cut.
                                                Nothing detected writes nothing for that key.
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
  --host-maint           internal wrapper mode: skip the wrapper, its config and sudoers;
                         keep disk-hygiene.env verbatim when present, skip detection,
                         Docker log caps and ALL systemctl calls (caller handles reload)
  --tenant-state-dirs <dirs>
                         value for DISK_HYGIENE_TENANT_STATE_DIRS: ONE argument, absolute
                         directories separated by spaces (characters A-Za-z0-9._/- only);
                         "" writes the key empty (explicitly none). Skips detection.
  --control-plane-repos <repos>
                         value for DISK_HYGIENE_CONTROL_PLANE_REPOS: ONE argument, image
                         repositories separated by spaces, without tag or digest;
                         "" writes the key empty (explicitly none). Skips detection.
Either option is ignored (with a warning) for a key the env file already sets.
USAGE
}

# words <string>: the whitespace separated words of <string>, joined by one space (no globbing).
words() (
  set -f
  out=""
  for w in $1; do out="${out:+$out }$w"; done
  printf '%s' "$out"
)

# valid_dirs <string>: every word is an absolute path of A-Za-z0-9._/- only. This also rules out
# quotes, backslash, $, backtick and whitespace, and is what disk-hygiene.sh accepts at run time.
valid_dirs() (
  set -f
  re='^/[A-Za-z0-9._/-]*$'
  for d in $1; do
    [[ $d =~ $re ]] || exit 1
  done
)

# valid_repo <repository>: a repository name without tag (no ':' after the last '/') or digest.
valid_repo() {
  local r="$1" re='^[A-Za-z0-9][A-Za-z0-9._/:-]*$'
  [[ $r =~ $re ]] || return 1
  [[ ${r##*/} != *:* ]]
}

bad_option() {
  echo "install-disk-hygiene: $1" >&2
  usage >&2
  exit 2
}

dry_run=0
root=""
docker_log_caps=1
host_maint=0
tenant_dirs_set=0
tenant_dirs_val=""
cp_repos_set=0
cp_repos_val=""
while [ $# -gt 0 ]; do
  case "$1" in
    --dry-run) dry_run=1 ;;
    --root)
      [ $# -ge 2 ] || { echo "install-disk-hygiene: --root needs a directory" >&2; exit 2; }
      root="${2%/}"
      shift
      ;;
    --no-docker-log-caps) docker_log_caps=0 ;;
    --host-maint) host_maint=1 ;;
    --tenant-state-dirs)
      [ $# -ge 2 ] || bad_option "--tenant-state-dirs needs one argument (\"\" means none)"
      tenant_dirs_set=1
      tenant_dirs_val="$2"
      shift
      ;;
    --control-plane-repos)
      [ $# -ge 2 ] || bad_option "--control-plane-repos needs one argument (\"\" means none)"
      cp_repos_set=1
      cp_repos_val="$2"
      shift
      ;;
    -h|--help) usage; exit 0 ;;
    *) echo "install-disk-hygiene: unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done
if [ "$host_maint" -eq 1 ]; then docker_log_caps=0; fi

# Validate both option values before anything is written.
if [ "$tenant_dirs_set" -eq 1 ]; then
  if [[ $tenant_dirs_val == *[[:cntrl:]]* ]] || ! valid_dirs "$tenant_dirs_val"; then
    bad_option "invalid --tenant-state-dirs: every directory must be absolute and use only A-Za-z0-9._/- (no quote, backslash, \$, backtick or control character)"
  fi
  tenant_dirs_val="$(words "$tenant_dirs_val")"
fi
if [ "$cp_repos_set" -eq 1 ]; then
  [[ $cp_repos_val != *[[:cntrl:]]* ]] || bad_option "invalid --control-plane-repos: control character in value"
  cp_repos_norm=""
  set -f
  for r in $cp_repos_val; do
    if ! valid_repo "$r"; then
      set +f
      bad_option "invalid --control-plane-repos entry '$r': expected a repository like registry:5000/team/app, without tag or digest"
    fi
    cp_repos_norm="${cp_repos_norm:+$cp_repos_norm }$r"
  done
  set +f
  cp_repos_val="$cp_repos_norm"
fi

here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
unit_src="$(cd -- "$here/../systemd" && pwd)"

script_src="$here/disk-hygiene.sh"
probe_src="$here/disk-hygiene-probe.sh"
env_src="$here/disk-hygiene.env.example"
maint_src="$here/rpg-host-maint"
maint_env_src="$here/host-maint.env.example"
service_src="$unit_src/rpg-disk-hygiene.service"
timer_src="$unit_src/rpg-disk-hygiene.timer"
notifier_src="$unit_src/rpg-notify-failure@.service"

script_dst="$root/usr/local/sbin/rpg-disk-hygiene"
probe_dst="$root/usr/local/sbin/rpg-disk-hygiene-probe"
maint_dst="$root/usr/local/sbin/rpg-host-maint"
maint_env_dst="$root/etc/rpg-mmo/host-maint.env"
maint_sudoers_dst="$root/etc/sudoers.d/rpg-host-maint"
service_dst="$root/etc/systemd/system/rpg-disk-hygiene.service"
timer_dst="$root/etc/systemd/system/rpg-disk-hygiene.timer"
notifier_dst="$root/etc/systemd/system/rpg-notify-failure@.service"
env_dst="$root/etc/rpg-mmo/disk-hygiene.env"
journald_dst="$root/etc/systemd/journald.conf.d/60-rpg-disk-hygiene.conf"
daemon_dst="$root/etc/docker/daemon.json"

for f in "$script_src" "$probe_src" "$env_src" "$service_src" "$timer_src" "$notifier_src"; do
  [ -f "$f" ] || { echo "install-disk-hygiene: missing source file: $f" >&2; exit 1; }
done
if [ "$host_maint" -eq 0 ]; then
  for f in "$maint_src" "$maint_env_src"; do
    [ -f "$f" ] || { echo "install-disk-hygiene: missing source file: $f" >&2; exit 1; }
  done
fi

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
maint_sudoers_src="$tmpd/rpg-host-maint"
if [ "$host_maint" -eq 0 ]; then
  printf '%s\n' 'gha-runner ALL=(root) NOPASSWD: /usr/local/sbin/rpg-host-maint install *, /usr/local/sbin/rpg-host-maint prune' > "$maint_sudoers_src"
  chmod 0440 "$maint_sudoers_src"
  # Validate before installing anything. Only --root is allowed to skip validation.
  if [ -z "$root" ]; then
    visudo -c -f "$maint_sudoers_src" >/dev/null
  fi
fi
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

# --- env file: DISK_HYGIENE_TENANT_STATE_DIRS and DISK_HYGIENE_CONTROL_PLANE_REPOS ---------

tenant_default_dir="/opt/rpg-mmo/deploy/tenant/state"
chosen=""

# env_has_active <file> <KEY>: the file has an uncommented KEY= line (an empty value counts).
env_has_active() {
  grep -Eq "^[[:space:]]*$2=" "$1"
}

# env_value <file> <KEY>: value of the last active KEY= line, read as data (never sourced).
env_value() {
  sed -n "s/^[[:space:]]*$2=//p" "$1" | tail -n 1 | tr -d '\r'
}

# unquote <value>: trim surrounding whitespace and one pair of surrounding quotes.
unquote() {
  local v="$1"
  v="${v%"${v##*[![:space:]]}"}"
  v="${v#"${v%%[![:space:]]*}"}"
  case "$v" in
    \"*\") v="${v#\"}"; v="${v%\"}" ;;
    \'*\') v="${v#\'}"; v="${v%\'}" ;;
  esac
  printf '%s' "$v"
}

# --- tenant state dirs detection ---
sel_keys=$'\n'
sel_dirs=""

# consider_dir <path as written to the env file> <path to check on this filesystem>
# Selects the dir when it holds a regular tenants.tsv; one physical dir is selected once.
consider_dir() {
  local written="${1%/}" check="${2%/}" key re='^/[A-Za-z0-9._/-]*$'
  [ -n "$written" ] || return 0
  [ -f "$check/tenants.tsv" ] || return 0
  key="$(realpath -m -- "$check" 2>/dev/null)" || key="$check"
  case "$sel_keys" in *$'\n'"$key"$'\n'*) return 0 ;; esac
  if ! [[ $written =~ $re ]]; then
    echo "env: tenant state dir skipped (characters outside A-Za-z0-9._/-): $written"
    return 0
  fi
  sel_keys="$sel_keys$key"$'\n'
  sel_dirs="${sel_dirs:+$sel_dirs }$written"
}

detect_tenant_dirs() {
  local own bk v plat d
  # (a) the deploy tree this installer runs from (a real path, never prefixed with --root).
  own="$(realpath -m -- "$here/../tenant/state" 2>/dev/null || true)"
  consider_dir "$own" "$own"
  # (b) what the tenant backup unit is configured with, read as data.
  bk="$root/etc/rpg-mmo/tenant-backup.env"
  if [ -f "$bk" ]; then
    v="$(unquote "$(env_value "$bk" TENANT_STATE_DIR)")"
    case "$v" in /*) consider_dir "$v" "$root$v" ;; esac
    plat="$(unquote "$(env_value "$bk" TENANT_PLATFORM_DIR)")"
    plat="${plat%/}"
    case "$plat" in /*) consider_dir "$plat/tenant/state" "$root$plat/tenant/state" ;; esac
  fi
  # (c) the documented install path.
  consider_dir "$tenant_default_dir" "$root$tenant_default_dir"
  # (d) a runner checkout.
  shopt -s nullglob
  for d in "$root"/home/*/actions-runner*/_work/*/*/backend/deploy/tenant/state; do
    consider_dir "${d#"$root"}" "$d"
  done
  shopt -u nullglob
  if [ -n "$sel_dirs" ]; then
    chosen="$sel_dirs"
    return 0
  fi
  echo "env: DISK_HYGIENE_TENANT_STATE_DIRS not detected (no tenants.tsv found); built-in default $tenant_default_dir applies; --tenant-state-dirs sets it"
  return 1
}

# --- control plane repositories detection ---
detect_control_plane() {
  local docker_bin="${DISK_HYGIENE_DOCKER:-docker}" out img list="" hex_re='^[0-9a-f]{12,64}$'
  # Read-only; also run in a dry run and with --root.
  if ! out="$("$docker_bin" ps -a --filter label=com.docker.compose.project=hp-control-plane --filter label=com.docker.compose.service=control-plane --format '{{.Image}}' 2>/dev/null)"; then
    echo "env: DISK_HYGIENE_CONTROL_PLANE_REPOS not detected (docker unavailable); built-in default (empty) applies; --control-plane-repos sets it"
    return 1
  fi
  while IFS= read -r img; do
    img="${img//[[:space:]]/}"
    img="${img%%@*}"
    [ -n "$img" ] || continue
    case "$img" in sha256:*) continue ;; esac
    if [[ $img =~ $hex_re ]]; then continue; fi
    if [[ ${img##*/} == *:* ]]; then img="${img%:*}"; fi
    valid_repo "$img" || continue
    list="$list$img"$'\n'
  done <<<"$out"
  list="$(printf '%s' "$list" | LC_ALL=C sort -u | tr '\n' ' ')"
  list="${list% }"
  if [ -n "$list" ]; then
    chosen="$list"
    return 0
  fi
  echo "env: DISK_HYGIENE_CONTROL_PLANE_REPOS not detected (no hp-control-plane container); built-in default (empty) applies"
  echo "env: hint: on a host that runs hp-control-plane pass --control-plane-repos <repository> so its rollback image is kept"
  return 1
}

env_new="$tmpd/disk-hygiene.env.new"
env_appended=0

# env_key <KEY> <option name> <option set 0|1> <option value> <detect function>
env_key() {
  local key="$1" opt="$2" opt_set="$3" opt_val="$4" detect="$5" how
  if env_has_active "$env_base" "$key"; then
    if [ "$opt_set" -eq 1 ]; then
      echo "install-disk-hygiene: warning: $opt ignored: $key already has a value in $env_dst" >&2
    fi
    echo "env: $key=$(env_value "$env_base" "$key") (operator value kept)"
    return 0
  fi
  chosen=""
  if [ "$opt_set" -eq 1 ]; then
    chosen="$opt_val"
    how="option"
  elif "$detect"; then
    how="detected"
  else
    return 0
  fi
  # Make sure the last line ends with a newline before appending.
  if [ -s "$env_new" ] && [ "$(tail -c 1 "$env_new" | wc -l)" -eq 0 ]; then
    printf '\n' >> "$env_new"
  fi
  printf '# Set by install-disk-hygiene.sh (%s).\n%s=%s\n' "$how" "$key" "$chosen" >> "$env_new"
  env_appended=1
  echo "env: $key=$chosen ($how)"
}

# Base content: the installed file, else the example. Written once, through a temp file.
put_env() {
  local state tmp
  if [ "$host_maint" -eq 1 ]; then
    put "$env_src" "$env_dst" 0644 "env" keep
    return 0
  fi
  if [ -e "$env_dst" ]; then env_base="$env_dst"; else env_base="$env_src"; fi
  cp -- "$env_base" "$env_new"
  env_key DISK_HYGIENE_TENANT_STATE_DIRS --tenant-state-dirs "$tenant_dirs_set" "$tenant_dirs_val" detect_tenant_dirs
  env_key DISK_HYGIENE_CONTROL_PLANE_REPOS --control-plane-repos "$cp_repos_set" "$cp_repos_val" detect_control_plane
  if [ -e "$env_dst" ]; then
    if [ "$env_appended" -eq 0 ]; then
      echo "env: kept (exists, never overwritten)"
      return 0
    fi
    state="updated"
  else
    state="installed"
  fi
  changed=1
  if [ "$dry_run" -eq 1 ]; then
    echo "env: would be $state (dry run)"
    return 0
  fi
  install -d -m 0755 ${owner_args[@]+"${owner_args[@]}"} "$(dirname -- "$env_dst")"
  tmp="$env_dst.rpg-tmp.$$"
  install -m 0644 ${owner_args[@]+"${owner_args[@]}"} "$env_new" "$tmp"
  mv -f "$tmp" "$env_dst"
  echo "env: $state"
}

put "$script_src"  "$script_dst"  0755 "script"
put "$probe_src"   "$probe_dst"   0755 "probe"
if [ "$host_maint" -eq 0 ]; then
  put "$maint_src" "$maint_dst" 0755 "host-maint"
  put "$maint_env_src" "$maint_env_dst" 0644 "host-maint-env" keep
  put "$maint_sudoers_src" "$maint_sudoers_dst" 0440 "host-maint-sudoers"
fi
put "$service_src" "$service_dst" 0644 "service"
put "$timer_src"   "$timer_dst"   0644 "timer"
put "$notifier_src" "$notifier_dst" 0644 "notifier" keep
put_env
put "$journald_src" "$journald_dst" 0644 "journald"

if [ -n "$put_state" ]; then
  if [ "$host_maint" -eq 1 ]; then
    echo "journald: restart skipped (--host-maint)"
  elif [ -n "$root" ]; then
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

if [ "$host_maint" -eq 1 ]; then
  echo "systemctl: skipped (--host-maint)"
elif [ -n "$root" ]; then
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
