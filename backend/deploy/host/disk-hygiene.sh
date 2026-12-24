#!/usr/bin/env bash
# Disk hygiene for the single-VM cloud host: prune old build cache (default builder and
# buildx docker-container builders), unused SHA-tagged images, oversized container json logs,
# stale runner workspaces and oversized journals. Runs as root from systemd.
#
# Dry run by default; --apply performs the deletions. Safety rules, all enforced here:
#   - skipped while a deploy hold is in force (hold files are parsed as data, never sourced);
#   - never removes an image that any container (running or not) uses;
#   - removes tagged images by image ID, only when every tag of the ID in its repository is a
#     CD tag (bare 40-hex SHA or <game>-<sha>), and only after the newest IMAGE_KEEP IDs;
#   - keeps the running image and its rollback image: an ID used by any container (any state)
#     is never removed, and the next older candidate ID of the same repository (by CreatedAt)
#     is kept too, because a CD rollback re-runs the previous SHA (images_kept_rollback);
#   - buildx docker-container builders are pruned (their cache is not reached by the system
#     build cache prune), never removed: no buildx rm, no builder or builder volume deletion;
#   - an oversized container json log is truncated in place (dockerd appends with O_APPEND)
#     only when its driver is json-file and it is a regular file, not a symlink, at exactly
#     <DOCKER_ROOT>/containers/<id>/<id>-json.log; rotated files and other paths are untouched;
#   - never uses an all-images prune, a system-wide prune or any volume command;
#   - never touches a runner that has a Runner.Worker process (unattributed worker = all busy);
#   - fences job acceptance while a runner is cleaned: stops the runner's systemd unit (listener
#     only, a running worker survives), re-checks, cleans, restarts it, also on error or signal;
#   - an --apply run takes a single-instance lock (flock -n on a held fd) before any change and
#     holds it until exit, so a timer run and a manual run never overlap; a dry run takes none;
#   - prints counts and sizes only (no image names, paths, hostnames or addresses).
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: rpg-disk-hygiene [--apply | --dry-run] [--help]

Dry run is the default: the script reads state and prints what it would remove.
--apply performs the deletions. It prunes unused CD images (keep-last-N per repository, never
the image a container uses or its rollback image), the build cache of the system daemon, the
buildx docker-container builders and the rootless daemons, truncates container json logs over
DISK_HYGIENE_CONTAINER_LOG_MAX, cleans idle runner _work and _diag and vacuums the journal.
Configuration is read from DISK_HYGIENE_* environment
variables (systemd EnvironmentFile /etc/rpg-mmo/disk-hygiene.env); see
disk-hygiene.env.example. Exit codes: 0 done, or skipped under a deploy hold or because
another run holds the lock; 1 the system Docker daemon is unreachable or a stopped runner unit
failed to restart; 2 usage or configuration error (also: no flock, lock file not openable in
--apply mode); 3 the run finished but at least one cleanup step failed (see step_failures).
EOF
}

MODE=dry-run
while (($#)); do
  case "$1" in
    --apply) MODE=apply ;;
    --dry-run) MODE=dry-run ;;
    -h|--help) usage; exit 0 ;;
    *) echo "disk-hygiene: unknown argument" >&2; usage >&2; exit 2 ;;
  esac
  shift
done

# --- configuration ----------------------------------------------------------------------
# List variables use "-" (not ":-") so an explicitly empty value means "none".
HOLD_FILES=${DISK_HYGIENE_HOLD_FILES-/var/lib/rpg-deploy-control/deploy-hold /home/gha-runner/deploy-hold}
BUILD_CACHE_AGE=${DISK_HYGIENE_BUILD_CACHE_AGE:-72h}
BUILD_CACHE_MAX=${DISK_HYGIENE_BUILD_CACHE_MAX:-1gb}
IMAGE_AGE_DAYS=${DISK_HYGIENE_IMAGE_AGE_DAYS:-1}
IMAGE_KEEP=${DISK_HYGIENE_IMAGE_KEEP:-3}
IMAGE_REPOS=${DISK_HYGIENE_IMAGE_REPOS-rpg-mmo/gameserver-dotnet rpg-mmo/gateway}
ROOTLESS_USERS=${DISK_HYGIENE_ROOTLESS_USERS-ghrunner}
RUNNER_DIRS=${DISK_HYGIENE_RUNNER_DIRS-/home/gha-runner/actions-runner /home/ghrunner/actions-runner-1 /home/ghrunner/actions-runner-2}
WORKSPACE_AGE_DAYS=${DISK_HYGIENE_WORKSPACE_AGE_DAYS:-7}
DIAG_AGE_DAYS=${DISK_HYGIENE_DIAG_AGE_DAYS:-2}
CONTAINER_LOG_MAX=${DISK_HYGIENE_CONTAINER_LOG_MAX:-200M}
DOCKER_ROOT=${DISK_HYGIENE_DOCKER_ROOT:-/var/lib/docker}
JOURNAL_MAX=${DISK_HYGIENE_JOURNAL_MAX:-200M}
DOCKER=${DISK_HYGIENE_DOCKER:-docker}
JOURNALCTL=${DISK_HYGIENE_JOURNALCTL:-journalctl}
PGREP=${DISK_HYGIENE_PGREP:-pgrep}
GETENT=${DISK_HYGIENE_GETENT:-getent}
SYSTEMCTL=${DISK_HYGIENE_SYSTEMCTL:-systemctl}
RUNUSER=${DISK_HYGIENE_RUNUSER:-runuser}
RUN_USER_DIR=${DISK_HYGIENE_RUN_USER_DIR:-/run/user}
DF_PATH=${DISK_HYGIENE_DF_PATH:-/}
LOCK_FILE=${DISK_HYGIENE_LOCK_FILE:-/run/rpg-disk-hygiene.lock}
FLOCK=${DISK_HYGIENE_FLOCK:-flock}

need_match() { # name value regex
  if [[ ! $2 =~ $3 ]]; then
    echo "disk-hygiene: invalid value for $1" >&2
    exit 2
  fi
}
need_match DISK_HYGIENE_BUILD_CACHE_AGE "$BUILD_CACHE_AGE" '^[0-9]+[smh]$'
need_match DISK_HYGIENE_BUILD_CACHE_MAX "$BUILD_CACHE_MAX" '^[0-9]+[A-Za-z]{0,3}$'
need_match DISK_HYGIENE_IMAGE_AGE_DAYS "$IMAGE_AGE_DAYS" '^[0-9]+$'
need_match DISK_HYGIENE_IMAGE_KEEP "$IMAGE_KEEP" '^[0-9]+$'
need_match DISK_HYGIENE_WORKSPACE_AGE_DAYS "$WORKSPACE_AGE_DAYS" '^[0-9]+$'
need_match DISK_HYGIENE_DIAG_AGE_DAYS "$DIAG_AGE_DAYS" '^[0-9]+$'
need_match DISK_HYGIENE_JOURNAL_MAX "$JOURNAL_MAX" '^[0-9]+[KMGT]?$'
need_match DISK_HYGIENE_CONTAINER_LOG_MAX "$CONTAINER_LOG_MAX" '^[0-9]+[KMG]?$'
need_match DISK_HYGIENE_DOCKER_ROOT "$DOCKER_ROOT" '^/[A-Za-z0-9._/-]*$'

# Container log cap in bytes (0 = the log step is disabled).
LOG_CAP_BYTES=0
if [[ $CONTAINER_LOG_MAX =~ ^([0-9]+)([KMG]?)$ ]]; then
  LOG_CAP_BYTES=$((10#${BASH_REMATCH[1]}))
  case ${BASH_REMATCH[2]} in
    K) LOG_CAP_BYTES=$((LOG_CAP_BYTES * 1024)) ;;
    M) LOG_CAP_BYTES=$((LOG_CAP_BYTES * 1048576)) ;;
    G) LOG_CAP_BYTES=$((LOG_CAP_BYTES * 1073741824)) ;;
  esac
fi

read -r -a hold_arr <<<"$HOLD_FILES"
read -r -a repo_arr <<<"$IMAGE_REPOS"
read -r -a user_arr <<<"$ROOTLESS_USERS"
read -r -a runner_arr <<<"$RUNNER_DIRS"

is_apply() { [[ $MODE == apply ]]; }

# --- counters ---------------------------------------------------------------------------
hold_expired=0
build_cache_records=0
images_removed=0
images_rm_failed=0
images_kept_in_use=0
images_kept_newest=0
images_kept_young=0
images_kept_other_tags=0
images_kept_rollback=0
images_step_skipped=0
rootless_daemons=0
buildx_builders=0
container_logs_over_cap=0
container_logs_truncated=0
runners_idle=0
runners_busy=0
runner_entries_removed=0
runner_entries_skipped=0
runners_fenced=0
runner_restart_failed=0
step_failures=0
use_before='?'
use_after='?'
avail_before='?'
avail_after='?'

# --- helpers ----------------------------------------------------------------------------
human_bytes() {
  awk -v b="$1" 'BEGIN { printf "%.1fG", b / 1073741824 }'
}

read_df() { # sets DF_USE and DF_AVAIL
  local line used_pct avail_bytes
  line=$(df -P -B1 "$DF_PATH" 2>/dev/null | awk 'NR == 2 { print $4, $5 }') || line=''
  read -r avail_bytes used_pct <<<"$line"
  if [[ -n ${avail_bytes:-} && ${avail_bytes:-} =~ ^[0-9]+$ ]]; then
    DF_AVAIL=$(human_bytes "$avail_bytes")
    DF_USE=${used_pct:-?}
  else
    DF_AVAIL='?'
    DF_USE='?'
  fi
}

print_summary() {
  local removed_key=images_removed entries_key=runner_entries_removed truncated_key=container_logs_truncated
  if ! is_apply; then
    removed_key=images_would_remove
    entries_key=runner_entries_would_remove
    truncated_key=container_logs_would_truncate
  fi
  printf 'disk-hygiene: mode=%s held=%s use_before=%s use_after=%s avail_before=%s avail_after=%s' \
    "$MODE" "$held" "$use_before" "$use_after" "$avail_before" "$avail_after"
  printf ' build_cache_records=%s %s=%s images_rm_failed=%s images_kept_in_use=%s' \
    "$build_cache_records" "$removed_key" "$images_removed" "$images_rm_failed" "$images_kept_in_use"
  printf ' images_kept_newest=%s images_kept_young=%s images_kept_other_tags=%s images_step_skipped=%s' \
    "$images_kept_newest" "$images_kept_young" "$images_kept_other_tags" "$images_step_skipped"
  printf ' rootless_daemons=%s runners_idle=%s runners_busy=%s %s=%s runner_entries_skipped=%s' \
    "$rootless_daemons" "$runners_idle" "$runners_busy" "$entries_key" "$runner_entries_removed" \
    "$runner_entries_skipped"
  printf ' runners_fenced=%s runner_restart_failed=%s hold_expired=%s step_failures=%s journal_max=%s' \
    "$runners_fenced" "$runner_restart_failed" "$hold_expired" "$step_failures" "$JOURNAL_MAX"
  # Keys added later go at the end so a parser of the older line keeps working.
  printf ' images_kept_rollback=%s buildx_builders=%s container_logs_over_cap=%s %s=%s\n' \
    "$images_kept_rollback" "$buildx_builders" "$container_logs_over_cap" "$truncated_key" \
    "$container_logs_truncated"
}

# --- 1. deploy hold ---------------------------------------------------------------------
# Same rules as deploy-hold.sh: unreadable, no expires=, unparsable expires= or a future
# expires= hold; an expired hold is ignored. Files are read as key=value data.
held=0
check_holds() {
  local f content line expires now expiry
  now=$(date -u +%s)
  for f in ${hold_arr[@]+"${hold_arr[@]}"}; do
    [[ -e $f ]] || continue
    if [[ ! -f $f || ! -r $f ]] || ! content=$(cat -- "$f" 2>/dev/null); then
      held=1
      continue
    fi
    expires=''
    while IFS= read -r line || [[ -n $line ]]; do
      line=${line%$'\r'}
      case "$line" in
        expires=*) expires=${line#expires=} ;;
      esac
    done <<<"$content"
    if [[ -z $expires ]] || ! expiry=$(date -u -d "$expires" +%s 2>/dev/null); then
      held=1
    elif ((expiry > now)); then
      held=1
    else
      hold_expired=$((hold_expired + 1))
    fi
  done
}

check_holds
if ((held)); then
  echo "disk-hygiene: skipped, deploy hold present"
  print_summary
  exit 0
fi

# --- 1b. single-instance lock (--apply only) ----------------------------------------------
# A timer run and a manual run must not overlap: one could clean a runner whose fence the other
# owns and the other would restart it mid-clean. The lock is flock on fd 9, opened once and held
# until the process exits, so it also covers the final runner restart in the EXIT trap. A dry
# run changes nothing and takes no lock. Busy lock = exit 0 without touching anything; missing
# flock or an unopenable lock file = configuration error (2) before any change.
LOCK_BUSY_RC=75
take_lock() {
  if ! command -v "$FLOCK" >/dev/null 2>&1; then
    echo "disk-hygiene: flock is not available, cannot take the run lock" >&2
    exit 2
  fi
  if ! ( : >>"$LOCK_FILE" ) 2>/dev/null; then
    echo "disk-hygiene: cannot open the lock file" >&2
    exit 2
  fi
  exec 9>>"$LOCK_FILE" || { echo "disk-hygiene: cannot open the lock file" >&2; exit 2; }
  local rc=0
  "$FLOCK" -n -E "$LOCK_BUSY_RC" 9 || rc=$?
  if ((rc == LOCK_BUSY_RC)); then
    echo "disk-hygiene: skipped, another run holds the lock"
    exit 0
  elif ((rc != 0)); then
    echo "disk-hygiene: cannot take the run lock" >&2
    exit 2
  fi
}
if is_apply; then
  take_lock
fi

# --- 2. df before -----------------------------------------------------------------------
read_df
use_before=$DF_USE
avail_before=$DF_AVAIL

if ! "$DOCKER" info >/dev/null 2>&1; then
  echo "disk-hygiene: system Docker daemon is unreachable" >&2
  exit 1
fi

fail_step() { step_failures=$((step_failures + 1)); }

# Order matters (Revision 1): with the containerd image store the build cache shares its
# layers with the images, so images go first (3, 4) and the cache is pruned after (5).
count_cache_records() {
  local out
  out=$("$DOCKER" buildx du 2>/dev/null) || { echo 0; return 0; }
  awk 'NR > 1 && NF >= 3 && $1 !~ /^(Reclaimable|Total|Shared|Private):$/ { n++ } END { print n + 0 }' <<<"$out"
}
build_cache_records=$(count_cache_records)

# --- 3. system tagged images ------------------------------------------------------------
# CD tags: a bare 40-hex SHA or <game>-<40 hex>. One image ID carries several tags (cd.yml
# tags :<sha> and :<game>-<sha> on the same ID), so selection is by image ID, not by tag.
CD_TAG_RE='^([a-z0-9][a-z0-9_.-]*-)?[0-9a-f]{40}$'

in_list() { # needle, list items...
  local needle=$1 item
  shift
  for item in "$@"; do
    [[ $item == "$needle" ]] && return 0
  done
  return 1
}

image_step() {
  local ids inspected rows img repo tag id created d t z epoch now age_limit
  local -A protected=()
  local -A cands=()
  local -a id_arr=()

  if ! ids=$("$DOCKER" ps -aq 2>/dev/null); then
    images_step_skipped=1
    return 0
  fi
  if [[ -n $ids ]]; then
    mapfile -t id_arr <<<"$ids"
    if ! inspected=$("$DOCKER" inspect --format '{{.Image}}' "${id_arr[@]}" 2>/dev/null); then
      # A container may have vanished between the two calls; retry once, then fail closed.
      ids=$("$DOCKER" ps -aq 2>/dev/null) || { images_step_skipped=1; return 0; }
      id_arr=()
      [[ -z $ids ]] || mapfile -t id_arr <<<"$ids"
      inspected=''
      if ((${#id_arr[@]})); then
        inspected=$("$DOCKER" inspect --format '{{.Image}}' "${id_arr[@]}" 2>/dev/null) \
          || { images_step_skipped=1; return 0; }
      fi
    fi
    while IFS= read -r img; do
      [[ -n $img ]] && protected[$img]=1
    done <<<"$inspected"
  fi

  if ! rows=$("$DOCKER" image ls --no-trunc --format '{{.Repository}}\t{{.Tag}}\t{{.ID}}\t{{.CreatedAt}}' 2>/dev/null); then
    images_step_skipped=1
    return 0
  fi

  # Group every tag of a configured repository by image ID. An ID with any non-CD tag
  # (dev, cuvara-dev, prev-*, task tags) is kept whole.
  local key
  local -A id_tags=() id_epoch=() id_other=() repo_ids=()
  now=$(date -u +%s)
  age_limit=$((IMAGE_AGE_DAYS * 86400))
  while IFS=$'\t' read -r repo tag id created; do
    [[ -n $repo ]] || continue
    in_list "$repo" ${repo_arr[@]+"${repo_arr[@]}"} || continue
    key=$repo$'\t'$id
    if [[ -z ${id_epoch[$key]+x} ]]; then
      read -r d t z _ <<<"$created"
      epoch=$(date -u -d "${d:-} ${t:-} ${z:-}" +%s 2>/dev/null) || epoch=-1
      id_epoch[$key]=$epoch
      repo_ids[$repo]+="$id"$'\n'
    fi
    if [[ $tag =~ $CD_TAG_RE ]]; then
      id_tags[$key]+="$tag "
    else
      id_other[$key]=1
    fi
  done <<<"$rows"

  local sorted idx epoch2 id2 tag2 all_removed i
  local -a tags=() sorted_ids=()
  local -A rollback=()
  for repo in ${repo_arr[@]+"${repo_arr[@]}"}; do
    [[ -n ${repo_ids[$repo]:-} ]] || continue
    cands[$repo]=''
    while IFS= read -r id2; do
      [[ -n $id2 ]] || continue
      key=$repo$'\t'$id2
      if [[ -n ${id_other[$key]:-} || -z ${id_tags[$key]:-} ]]; then
        images_kept_other_tags=$((images_kept_other_tags + 1))
        continue
      fi
      cands[$repo]+="${id_epoch[$key]}"$'\t'"$id2"$'\n'
    done <<<"${repo_ids[$repo]}"
    [[ -n ${cands[$repo]} ]] || continue
    sorted=$(printf '%s' "${cands[$repo]}" | sort -t$'\t' -k1,1nr -k2,2)
    # Rollback protection: the next older candidate of an in-use ID is the image a CD rollback
    # would re-run. Candidates are sorted newest first, so it is the next row. Per repository.
    sorted_ids=()
    while IFS=$'\t' read -r epoch2 id2; do
      [[ -n $id2 ]] && sorted_ids+=("$id2")
    done <<<"$sorted"
    rollback=()
    for ((i = 0; i + 1 < ${#sorted_ids[@]}; i++)); do
      if [[ -n ${protected[${sorted_ids[i]}]:-} ]]; then
        rollback[${sorted_ids[i + 1]}]=1
      fi
    done
    idx=0
    while IFS=$'\t' read -r epoch2 id2; do
      [[ -n $id2 ]] || continue
      idx=$((idx + 1))
      if ((idx <= IMAGE_KEEP)); then
        images_kept_newest=$((images_kept_newest + 1))
      elif ((epoch2 < 0 || now - epoch2 < age_limit)); then
        images_kept_young=$((images_kept_young + 1))
      elif [[ -n ${protected[$id2]:-} ]]; then
        images_kept_in_use=$((images_kept_in_use + 1))
      elif [[ -n ${rollback[$id2]:-} ]]; then
        images_kept_rollback=$((images_kept_rollback + 1))
      elif is_apply; then
        read -r -a tags <<<"${id_tags[$repo$'\t'$id2]}"
        all_removed=1
        for tag2 in "${tags[@]}"; do
          "$DOCKER" image rm "$repo:$tag2" >/dev/null 2>&1 || all_removed=0
        done
        if ((all_removed)); then
          images_removed=$((images_removed + 1))
        else
          images_rm_failed=$((images_rm_failed + 1))
          fail_step
        fi
      else
        images_removed=$((images_removed + 1))
      fi
    done <<<"$sorted"
  done
}
image_step
# A skipped image step (container or image lookup failed) is a failed cleanup step in --apply.
if ((images_step_skipped)) && is_apply; then
  fail_step
fi

# --- 4. system dangling images (never an all-images prune) -------------------------------
if is_apply; then
  "$DOCKER" image prune -f --filter "until=$((IMAGE_AGE_DAYS * 24))h" >/dev/null 2>&1 || fail_step
fi

# --- 5. system build cache --------------------------------------------------------------
if is_apply; then
  "$DOCKER" builder prune -f --filter "until=$BUILD_CACHE_AGE" >/dev/null 2>&1 || fail_step
  "$DOCKER" builder prune -f --max-used-space "$BUILD_CACHE_MAX" >/dev/null 2>&1 || fail_step
fi

# --- 5b. buildx docker-container builders -----------------------------------------------
# The system build cache prune only reaches the default builder. A docker-container builder
# keeps its own cache in a volume of its own; `buildx prune --builder` reaches it. A builder is
# never removed. The listing is `<name>\t<driver>` per row (`{{.DriverEndpoint}}` is the driver
# on a builder row and an endpoint on a node row, so only a row whose second field is exactly
# docker-container selects a builder). An empty or malformed listing is not trusted: the step is
# skipped and counts as a failed step in --apply. Builder names are checked before use.
BUILDER_NAME_RE='^[A-Za-z0-9._][A-Za-z0-9._-]*$'
buildx_step() { # docker command prefix...
  local out line name driver bad=0
  local -A seen=()
  local -a names=()
  if ! out=$("$@" buildx ls --format '{{.Name}}\t{{.DriverEndpoint}}' 2>/dev/null) || [[ -z $out ]]; then
    is_apply && fail_step
    return 0
  fi
  while IFS= read -r line || [[ -n $line ]]; do
    line=${line%$'\r'}
    [[ -n $line ]] || continue
    if [[ $line != *$'\t'* ]]; then
      bad=1
      break
    fi
    name=${line%%$'\t'*}
    driver=${line#*$'\t'}
    if [[ -z $name || $driver == *$'\t'* ]]; then
      bad=1
      break
    fi
    [[ $driver == docker-container && -z ${seen[$name]+x} ]] || continue
    seen[$name]=1
    names+=("$name")
  done <<<"$out"
  if ((bad)); then
    is_apply && fail_step
    return 0
  fi
  for name in ${names[@]+"${names[@]}"}; do
    buildx_builders=$((buildx_builders + 1))
    [[ $name =~ $BUILDER_NAME_RE ]] || continue
    if is_apply; then
      "$@" buildx prune --builder "$name" -f --filter "until=$BUILD_CACHE_AGE" >/dev/null 2>&1 || fail_step
      "$@" buildx prune --builder "$name" -f --max-used-space "$BUILD_CACHE_MAX" >/dev/null 2>&1 || fail_step
    fi
  done
}
system_docker() { "$DOCKER" "$@"; }
buildx_step system_docker

# --- 5c. container json logs over the cap ------------------------------------------------
# A container created without log-opts (json-file, no max-size) grows its log without bound.
# Truncate such a log in place, only for the exact docker path of that container. Rotated files
# (<id>-json.log.1 ...) are never touched. A cap of 0 disables the step. Names and paths are
# never printed.
container_log_step() {
  ((LOG_CAP_BYTES > 0)) || return 0
  local ids id out line type path real_root expected resolved size rc=0
  local -a id_arr=()
  if ! ids=$("$DOCKER" ps -aq --no-trunc 2>/dev/null); then
    is_apply && fail_step
    return 0
  fi
  while IFS= read -r id; do
    [[ $id =~ ^[0-9a-f]{64}$ ]] && id_arr+=("$id")
  done <<<"$ids"
  ((${#id_arr[@]})) || return 0
  if ! real_root=$(realpath -e -- "$DOCKER_ROOT" 2>/dev/null); then
    is_apply && fail_step
    return 0
  fi
  # docker inspect does not expand a literal \t in --format (image ls and buildx ls do), so the
  # separators are real tab characters.
  out=$("$DOCKER" inspect --format $'{{.Id}}\t{{.HostConfig.LogConfig.Type}}\t{{.LogPath}}' \
    "${id_arr[@]}" 2>/dev/null) || rc=$?
  if ((rc != 0)) && [[ -z $out ]]; then
    is_apply && fail_step
    return 0
  fi
  while IFS= read -r line || [[ -n $line ]]; do
    line=${line%$'\r'}
    IFS=$'\t' read -r id type path <<<"$line"
    [[ ${id:-} =~ ^[0-9a-f]{64}$ && ${type:-} == json-file && -n ${path:-} ]] || continue
    [[ -f $path && ! -L $path ]] || continue
    expected=$real_root/containers/$id/$id-json.log
    resolved=$(realpath -e -- "$path" 2>/dev/null) || continue
    [[ $resolved == "$expected" ]] || continue
    size=$(stat -c %s -- "$path" 2>/dev/null) || continue
    [[ $size =~ ^[0-9]+$ ]] || continue
    ((size > LOG_CAP_BYTES)) || continue
    container_logs_over_cap=$((container_logs_over_cap + 1))
    if is_apply; then
      if truncate -s 0 -- "$path" 2>/dev/null; then
        container_logs_truncated=$((container_logs_truncated + 1))
      else
        fail_step
      fi
    else
      container_logs_truncated=$((container_logs_truncated + 1))
    fi
  done <<<"$out"
}
container_log_step

# --- 6. rootless daemons: build cache, buildx builders and dangling images only ----------
# buildx keeps builder state under $HOME/.docker/buildx and `runuser -u` does not reset HOME, so
# the rootless user's home (from getent passwd; absolute and existing, else empty) is passed in
# the env; with no valid home the buildx step of that user is skipped.
ROOTLESS_HOME=''
rootless_docker() { # user uid args...
  local user=$1 uid=$2
  local -a envs
  shift 2
  envs=("XDG_RUNTIME_DIR=$RUN_USER_DIR/$uid" "DOCKER_HOST=unix://$RUN_USER_DIR/$uid/docker.sock")
  [[ -z $ROOTLESS_HOME ]] || envs+=("HOME=$ROOTLESS_HOME")
  "$RUNUSER" -u "$user" -- env "${envs[@]}" "$DOCKER" "$@"
}

user_home() { # prints the home directory of user $1 when it is an absolute existing directory
  local entry home=''
  entry=$("$GETENT" passwd "$1" 2>/dev/null) || return 0
  IFS=: read -r _ _ _ _ _ home _ <<<"$entry"
  if [[ $home == /* && -d $home ]]; then
    printf '%s\n' "$home"
  fi
  return 0
}

for user in ${user_arr[@]+"${user_arr[@]}"}; do
  uid=$(id -u "$user" 2>/dev/null) || continue
  [[ -e $RUN_USER_DIR/$uid/docker.sock ]] || continue
  rootless_daemons=$((rootless_daemons + 1))
  if is_apply; then
    ROOTLESS_HOME=$(user_home "$user")
    # Dangling images first, then the build cache (same order as the system daemon).
    rootless_docker "$user" "$uid" image prune -f --filter "until=$((IMAGE_AGE_DAYS * 24))h" >/dev/null 2>&1 || fail_step
    rootless_docker "$user" "$uid" builder prune -f --filter "until=$BUILD_CACHE_AGE" >/dev/null 2>&1 || fail_step
    rootless_docker "$user" "$uid" builder prune -f --max-used-space "$BUILD_CACHE_MAX" >/dev/null 2>&1 || fail_step
    if [[ -n $ROOTLESS_HOME ]]; then
      buildx_step rootless_docker "$user" "$uid"
    fi
  fi
done

# --- 7. runner work dirs ----------------------------------------------------------------
# Revision 2: a runner listener can accept a job between the last Runner.Worker check and the
# removal. So an apply run fences the runner first: it stops the runner's systemd unit (the
# units run with KillMode=process, so only the listener stops and a running worker survives),
# re-checks, cleans, and restarts every unit it stopped, also on error or signal.
SYSTEMCTL_UNITS_STOPPED=()
UNIT_RE='^actions\.runner\.[A-Za-z0-9._-]+\.service$'

restart_stopped() {
  local unit
  local -a pending=(${SYSTEMCTL_UNITS_STOPPED[@]+"${SYSTEMCTL_UNITS_STOPPED[@]}"})
  SYSTEMCTL_UNITS_STOPPED=()
  for unit in ${pending[@]+"${pending[@]}"}; do
    if "$SYSTEMCTL" start "$unit" >/dev/null 2>&1; then
      runners_fenced=$((runners_fenced + 1))
    else
      runner_restart_failed=$((runner_restart_failed + 1))
      fail_step
    fi
  done
}

on_exit() {
  local rc=$?
  trap - EXIT INT TERM
  restart_stopped
  # A failed runner restart wins over "finished with failed steps" (3).
  if ((runner_restart_failed > 0 && (rc == 0 || rc == 3))); then
    rc=1
  fi
  exit "$rc"
}

on_signal() { # exit status
  trap - EXIT INT TERM
  restart_stopped
  exit "$1"
}

trap on_exit EXIT
trap 'on_signal 130' INT
trap 'on_signal 143' TERM

WORKER_RC=0
WORKER_LINES=''
load_workers() {
  WORKER_RC=0
  WORKER_LINES=$("$PGREP" -a -x Runner.Worker 2>/dev/null) || WORKER_RC=$?
}

# True (0) when runner dir $1 must be treated as busy. A pgrep error (rc > 1) or a worker
# whose command line does not start with a configured runner's bin/ makes every runner busy.
runner_busy() {
  local target=$1 line cmd d attributed
  load_workers
  if ((WORKER_RC > 1)); then
    return 0
  fi
  [[ -n $WORKER_LINES ]] || return 1
  while IFS= read -r line; do
    [[ -n $line ]] || continue
    cmd=${line#* }
    attributed=0
    for d in ${runner_arr[@]+"${runner_arr[@]}"}; do
      if [[ $cmd == "${d%/}/bin/"* ]]; then
        attributed=1
        if [[ $d == "$target" ]]; then
          return 0
        fi
      fi
    done
    if ((attributed == 0)); then
      return 0
    fi
  done <<<"$WORKER_LINES"
  return 1
}

# True (0) when a Runner.Listener of runner dir $1 is running, or when pgrep itself fails
# (fail closed). Listeners of other installs cannot start a job in this runner's _work.
listener_running() {
  local target=$1 out rc=0 line cmd
  out=$("$PGREP" -a -x Runner.Listener 2>/dev/null) || rc=$?
  if ((rc > 1)); then
    return 0
  fi
  [[ -n $out ]] || return 1
  while IFS= read -r line; do
    [[ -n $line ]] || continue
    cmd=${line#* }
    if [[ $cmd == "${target%/}/bin/"* ]]; then
      return 0
    fi
  done <<<"$out"
  return 1
}

# Prints the runner's systemd unit name from <runner>/.service, or nothing when the file is
# missing, a symlink or not a valid runner unit name (the value is never used unvalidated).
runner_unit() { # real_runner_dir
  local file=$1/.service unit=''
  [[ -f $file && ! -L $file ]] || return 0
  IFS= read -r unit <"$file" || true
  unit=${unit%$'\r'}
  if [[ $unit =~ $UNIT_RE ]]; then
    printf '%s\n' "$unit"
  fi
  return 0
}

# 0 = stale and safe to remove, 1 = fresh (keep), 2 = unsafe or unreadable (keep, counted).
# Stale only when nothing inside, including the entry itself, changed recently.
entry_state() { # real_runner_dir entry
  local real=$1 entry=$2 resolved fresh age_days=$WORKSPACE_AGE_DAYS
  # _diag files (runner and worker logs) have their own, shorter age than _work.
  if [[ $entry == "$real"/_diag/* ]]; then
    age_days=$DIAG_AGE_DAYS
  fi
  if [[ -L $entry ]]; then
    return 2
  fi
  resolved=$(realpath -e -- "$entry" 2>/dev/null) || return 2
  if [[ $resolved != "$real"/* ]]; then
    return 2
  fi
  fresh=$(find "$entry" -mmin "-$((age_days * 1440))" -print -quit 2>/dev/null) || return 2
  if [[ -n $fresh ]]; then
    return 1
  fi
  return 0
}

STALE_ENTRIES=()
collect_stale() { # real_runner_dir ; fills STALE_ENTRIES
  local real=$1 work diag entry st
  local -a entries=()
  STALE_ENTRIES=()
  work=$real/_work
  diag=$real/_diag
  if [[ -d $work/_temp ]]; then
    while IFS= read -r -d '' entry; do entries+=("$entry"); done \
      < <(find "$work/_temp" -mindepth 1 -maxdepth 1 -print0 2>/dev/null)
  fi
  if [[ -d $work ]]; then
    while IFS= read -r -d '' entry; do entries+=("$entry"); done \
      < <(find "$work" -mindepth 1 -maxdepth 1 -name '[!_]*' \( -type d -o -type l \) -print0 2>/dev/null)
  fi
  if [[ -d $diag ]]; then
    while IFS= read -r -d '' entry; do entries+=("$entry"); done \
      < <(find "$diag" -mindepth 1 -maxdepth 1 \( -type f -o -type l \) -print0 2>/dev/null)
  fi
  for entry in ${entries[@]+"${entries[@]}"}; do
    st=0
    entry_state "$real" "$entry" || st=$?
    case $st in
      0) STALE_ENTRIES+=("$entry") ;;
      2) runner_entries_skipped=$((runner_entries_skipped + 1)) ;;
    esac
  done
}

# Remove the collected stale entries. Returns 3 when the runner became busy; the entry state
# is checked again right before each removal.
remove_stale() { # runner_dir real_runner_dir
  local runner=$1 real=$2 entry st
  for entry in ${STALE_ENTRIES[@]+"${STALE_ENTRIES[@]}"}; do
    st=0
    entry_state "$real" "$entry" || st=$?
    if ((st == 2)); then
      runner_entries_skipped=$((runner_entries_skipped + 1))
      continue
    fi
    if ((st != 0)); then
      continue
    fi
    if runner_busy "$runner"; then
      return 3
    fi
    if is_apply; then
      if rm -rf --one-file-system -- "$entry" 2>/dev/null; then
        runner_entries_removed=$((runner_entries_removed + 1))
      else
        fail_step
      fi
    else
      runner_entries_removed=$((runner_entries_removed + 1))
    fi
  done
  return 0
}

mark_runner_busy() { # a runner counted idle turned out busy or cannot be fenced
  runners_idle=$((runners_idle - 1))
  runners_busy=$((runners_busy + 1))
}

clean_runner() { # runner_dir
  local runner=$1 real unit rc=0
  real=$(realpath -e -- "$runner" 2>/dev/null) || return 0
  collect_stale "$real"
  if ((${#STALE_ENTRIES[@]} == 0)); then
    return 0
  fi
  if ! is_apply; then
    remove_stale "$runner" "$real" || true
    return 0
  fi

  unit=$(runner_unit "$real")
  if [[ -z $unit ]]; then
    # No known unit, so the listener cannot be stopped: a live one means a job could start.
    if listener_running "$runner"; then
      mark_runner_busy
      return 0
    fi
  elif "$SYSTEMCTL" is-active -q "$unit" >/dev/null 2>&1; then
    if runner_busy "$runner"; then
      mark_runner_busy
      return 0
    fi
    # Record before stopping so the trap restarts the unit whatever happens next.
    SYSTEMCTL_UNITS_STOPPED+=("$unit")
    if ! "$SYSTEMCTL" stop "$unit" >/dev/null 2>&1 || runner_busy "$runner" || listener_running "$runner"; then
      restart_stopped
      mark_runner_busy
      return 0
    fi
  elif listener_running "$runner"; then
    # Unit inactive, yet a listener of this runner runs outside it: cannot be fenced.
    mark_runner_busy
    return 0
  fi

  remove_stale "$runner" "$real" || rc=$?
  restart_stopped
  return 0
}

for runner in ${runner_arr[@]+"${runner_arr[@]}"}; do
  [[ -d $runner ]] || continue
  if runner_busy "$runner"; then
    runners_busy=$((runners_busy + 1))
    continue
  fi
  runners_idle=$((runners_idle + 1))
  clean_runner "$runner"
done

# --- 8. journald ------------------------------------------------------------------------
if command -v "$JOURNALCTL" >/dev/null 2>&1; then
  if is_apply; then
    "$JOURNALCTL" "--vacuum-size=$JOURNAL_MAX" >/dev/null 2>&1 || fail_step
  fi
fi

# --- 9. df after and summary ------------------------------------------------------------
read_df
use_after=$DF_USE
avail_after=$DF_AVAIL
print_summary

# Best-effort steps all ran and the summary is printed; now report how it went. A runner unit
# that did not restart (1) wins over other failed steps (3) because it blocks CI.
if ((runner_restart_failed > 0)); then
  exit 1
fi
if ((step_failures > 0)); then
  exit 3
fi
