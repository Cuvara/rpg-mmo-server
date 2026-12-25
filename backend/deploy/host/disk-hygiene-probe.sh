#!/usr/bin/env bash
# Read-only probe for the VM disk hygiene setup. Installed as /usr/local/sbin/rpg-disk-hygiene-probe
# by install-disk-hygiene.sh. Safe to run any time, as any user that can read the paths below.
#
# What it does NOT do: it changes nothing, takes no lock, does not look at the deploy hold, runs
# no docker command, and never opens a file under a home directory. The only reads of file data
# are the sha256 of the installed hygiene script and `du`, which reads directory metadata only.
#
# Output is stable for parsing: "[section]" header lines, then "key=value" lines. The
# .local breakdown is one "row ..." line per directory with the free-form path last.
#
#   [install]    unit files, installed script, systemctl show of the timer and the service,
#                sha256 match of the installed script against DISK_HYGIENE_PROBE_SOURCE
#   [last_run]   the newest "disk-hygiene: mode=" summary line from the journal (counts and
#                sizes only, by design of the script) and the service exit status
#   [df]         avail bytes and use percent of DISK_HYGIENE_PROBE_DF_PATH (default /)
#   [local]      per home, `du -x -B1 --max-depth=3` of <home>/.local, biggest first, top N rows
#
# Privacy: homes are printed as "~<n>" labels (1-based, in the order probed), never as a path or
# a user name. The default order is every directory in the home root sorted by name, then the
# root user's home last; pass DISK_HYGIENE_PROBE_HOMES with one path to probe a single home.
# A row shows only the path RELATIVE to .local (directory names, e.g. share/pnpm/store). Names
# are printed with control characters replaced by '?'.
#
# 'regenerable' column, from the pattern list below (a directory matches when it equals a
# pattern or lies below it; parents of a pattern, like "share", are 'no'):
#   yes     a cache the tool rebuilds on demand: removing it frees space and costs only time
#   docker  a container engine data root: prune with the engine, NEVER rm
#   no      everything else (unknown content: look before touching)
#
# Exit codes: 0 always (a missing command or unreadable path prints "unknown"), 2 usage error.
set -uo pipefail

usage() {
  cat <<'EOF'
Usage: rpg-disk-hygiene-probe [--help]

Prints, read-only: the install state of the rpg-disk-hygiene timer and service, the last run
summary, df of the root filesystem and the biggest directories (depth 3) of each home's .local
with a regenerable mark. Changes nothing, takes no lock.

Environment (all optional):
  DISK_HYGIENE_PROBE_HOMES     space separated home directories (default: every directory in
                               DISK_HYGIENE_PROBE_HOME_ROOT plus DISK_HYGIENE_PROBE_ROOT_HOME)
  DISK_HYGIENE_PROBE_TOP       rows per home (default 25)
  DISK_HYGIENE_PROBE_SOURCE    path of the repo copy of disk-hygiene.sh to compare the installed
                               script with (match|differ|unknown)
  DISK_HYGIENE_PROBE_DF_PATH   df target (default /)
  DISK_HYGIENE_PROBE_UNIT_DIR  default /etc/systemd/system
  DISK_HYGIENE_PROBE_SBIN_DIR  default /usr/local/sbin
  DISK_HYGIENE_PROBE_HOME_ROOT default /home
  DISK_HYGIENE_PROBE_ROOT_HOME default /root
  DISK_HYGIENE_PROBE_SYSTEMCTL, _JOURNALCTL, _DU, _DF, _SHA256SUM   command overrides
Exit: 0 always, 2 usage error.
EOF
}

while (($#)); do
  case "$1" in
    -h|--help) usage; exit 0 ;;
    *) echo "disk-hygiene-probe: unknown argument" >&2; usage >&2; exit 2 ;;
  esac
  shift
done

SYSTEMCTL=${DISK_HYGIENE_PROBE_SYSTEMCTL:-systemctl}
JOURNALCTL=${DISK_HYGIENE_PROBE_JOURNALCTL:-journalctl}
DU=${DISK_HYGIENE_PROBE_DU:-du}
DF=${DISK_HYGIENE_PROBE_DF:-df}
SHA256SUM=${DISK_HYGIENE_PROBE_SHA256SUM:-sha256sum}
UNIT_DIR=${DISK_HYGIENE_PROBE_UNIT_DIR:-/etc/systemd/system}
SBIN_DIR=${DISK_HYGIENE_PROBE_SBIN_DIR:-/usr/local/sbin}
HOME_ROOT=${DISK_HYGIENE_PROBE_HOME_ROOT:-/home}
ROOT_HOME=${DISK_HYGIENE_PROBE_ROOT_HOME:-/root}
DF_PATH=${DISK_HYGIENE_PROBE_DF_PATH:-/}
TOP=${DISK_HYGIENE_PROBE_TOP:-25}
SOURCE=${DISK_HYGIENE_PROBE_SOURCE-}

if [[ ! $TOP =~ ^[0-9]+$ ]]; then
  echo "disk-hygiene-probe: invalid value for DISK_HYGIENE_PROBE_TOP" >&2
  exit 2
fi
TOP=$((10#$TOP))

# Patterns of paths relative to .local. First match wins; unmatched = no.
REGEN_YES=(
  'share/pnpm'
  'share/virtualenvs'
  'share/pipx'
  'share/uv'
  'lib/python*/site-packages'
  'share/Trash'
  'state/*/logs'
)
REGEN_DOCKER=(
  'share/containers/storage'
  'share/docker'
)

have() { command -v "$1" >/dev/null 2>&1; }

# Replace control characters so a hostile name cannot forge an output line.
clean() {
  local s=$1
  s=${s//[[:cntrl:]]/?}
  printf '%s' "$s"
}

regen_class() { # rel path under .local
  local rel=$1 p
  for p in "${REGEN_DOCKER[@]}"; do
    # shellcheck disable=SC2053
    if [[ $rel == $p || $rel == $p/* ]]; then echo docker; return; fi
  done
  for p in "${REGEN_YES[@]}"; do
    # shellcheck disable=SC2053
    if [[ $rel == $p || $rel == $p/* ]]; then echo yes; return; fi
  done
  echo no
}

present() { if [[ -f $1 ]]; then echo present; else echo absent; fi; }

# show_value <output> <key>: value of "key=" in `systemctl show` output, or "unknown".
show_value() {
  local out=$1 key=$2 line
  while IFS= read -r line; do
    if [[ $line == "$key="* ]]; then
      clean "${line#*=}"
      return
    fi
  done <<<"$out"
  printf 'unknown'
}

echo "disk-hygiene-probe: read-only, version=1"

# --- 1. install state ---------------------------------------------------------------------
echo "[install]"
echo "unit_service_file=$(present "$UNIT_DIR/rpg-disk-hygiene.service")"
echo "unit_timer_file=$(present "$UNIT_DIR/rpg-disk-hygiene.timer")"
installed_script="$SBIN_DIR/rpg-disk-hygiene"
echo "script_file=$(present "$installed_script")"
echo "probe_script_file=$(present "$SBIN_DIR/rpg-disk-hygiene-probe")"

timer_out=''
service_out=''
if have "$SYSTEMCTL"; then
  timer_out=$("$SYSTEMCTL" show rpg-disk-hygiene.timer \
    -p LoadState,UnitFileState,ActiveState,LastTriggerUSec,NextElapseUSecRealtime 2>/dev/null) || timer_out=''
  service_out=$("$SYSTEMCTL" show rpg-disk-hygiene.service \
    -p Result,ExecMainStatus,ExecMainExitTimestamp,ActiveState 2>/dev/null) || service_out=''
fi
for k in LoadState UnitFileState ActiveState LastTriggerUSec NextElapseUSecRealtime; do
  echo "timer.$k=$(show_value "$timer_out" "$k")"
done
for k in Result ExecMainStatus ExecMainExitTimestamp ActiveState; do
  echo "service.$k=$(show_value "$service_out" "$k")"
done

sha_of() { # prints the hex digest of a file, or nothing
  local h=''
  have "$SHA256SUM" || return 0
  [[ -f $1 && -r $1 ]] || return 0
  h=$("$SHA256SUM" "$1" 2>/dev/null | awk 'NR == 1 { print $1 }') || h=''
  [[ $h =~ ^[0-9a-fA-F]{64}$ ]] && printf '%s' "$h"
  return 0
}
sha_state=unknown
sha_installed=''
if [[ -n $SOURCE ]]; then
  sha_installed=$(sha_of "$installed_script")
  sha_source=$(sha_of "$SOURCE")
  if [[ -n $sha_installed && -n $sha_source ]]; then
    if [[ ${sha_installed,,} == "${sha_source,,}" ]]; then sha_state=match; else sha_state=differ; fi
  fi
fi
echo "script_sha256_vs_source=$sha_state"

# --- 2. last result -----------------------------------------------------------------------
echo "[last_run]"
last=''
if have "$JOURNALCTL"; then
  last=$("$JOURNALCTL" -u rpg-disk-hygiene.service --no-pager -o cat 2>/dev/null \
    | grep -a '^disk-hygiene: mode=' | tail -n 1) || last=''
fi
last=$(clean "${last:0:2000}")
echo "last_summary=${last:-unknown}"
echo "last_exit_status=$(show_value "$service_out" ExecMainStatus)"
echo "last_result=$(show_value "$service_out" Result)"

# --- 3. df --------------------------------------------------------------------------------
echo "[df]"
df_line=''
if have "$DF"; then
  df_line=$("$DF" -P -B1 "$DF_PATH" 2>/dev/null | awk 'NR == 2 { print $4, $5 }') || df_line=''
fi
df_avail=unknown
df_pct=unknown
if [[ $df_line =~ ^([0-9]+)[[:space:]]+([0-9]+)%$ ]]; then
  df_avail=${BASH_REMATCH[1]}
  df_pct=${BASH_REMATCH[2]}
fi
echo "df_avail_bytes=$df_avail"
echo "df_use_pct=$df_pct"

# --- 4. .local breakdown ------------------------------------------------------------------
echo "[local]"
echo "top=$TOP"
homes=()
if [[ -n ${DISK_HYGIENE_PROBE_HOMES+x} ]]; then
  read -r -a homes <<<"$DISK_HYGIENE_PROBE_HOMES"
else
  if [[ -d $HOME_ROOT ]]; then
    for d in "$HOME_ROOT"/*/; do
      [[ -d $d ]] && homes+=("${d%/}")
    done
  fi
  homes+=("$ROOT_HOME")
fi

n=0
for home in ${homes[@]+"${homes[@]}"}; do
  n=$((n + 1))
  label="~$n"
  local_dir="${home%/}/.local"
  if [[ -L $local_dir ]]; then
    echo "home=$label state=unknown reason=symlink"
    continue
  fi
  if [[ ! -e $local_dir ]]; then
    echo "home=$label state=absent"
    continue
  fi
  if [[ ! -d $local_dir || ! -r $local_dir || ! -x $local_dir ]] || ! have "$DU"; then
    echo "home=$label state=unknown"
    continue
  fi
  du_out=$("$DU" -x -B1 --max-depth=3 "$local_dir" 2>/dev/null) || true
  rows=''
  total=''
  while IFS=$'\t' read -r size path; do
    [[ $size =~ ^[0-9]+$ && -n $path ]] || continue
    if [[ $path == "$local_dir" ]]; then
      total=$size
      continue
    fi
    rel=${path#"$local_dir"/}
    [[ $rel != "$path" ]] || continue
    slashes=${rel//[^\/]/}
    depth=$((${#slashes} + 1))
    rel=$(clean "$rel")
    rows+="$size"$'\t'"$depth"$'\t'"$(regen_class "$rel")"$'\t'"$rel"$'\n'
  done <<<"$du_out"
  if [[ -z $total ]]; then
    echo "home=$label state=unknown"
    continue
  fi
  echo "home=$label state=ok total_bytes=$total"
  if [[ -n $rows ]]; then
    printf '%s' "$rows" | LC_ALL=C sort -t $'\t' -k1,1nr -k4,4 \
      | awk -F'\t' -v n="$TOP" -v h="$label" \
          'NR <= n { printf "row home=%s size_bytes=%s depth=%s regenerable=%s path=%s\n", h, $1, $2, $3, $4 }'
  fi
done

exit 0
