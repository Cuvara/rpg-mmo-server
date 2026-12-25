#!/usr/bin/env bash
# Refresh the platform's tenant tree on a runner host from a `git archive` of this
# repository, and report whether the host meets the tree's prerequisites.
#
# The hosting-platform control plane runs the tenant scripts (backend/deploy/tenant/)
# over SSH as a non-sudo user in a deployed copy of the repository (no .git). Nothing
# else updates that copy, so a fix in this repository never reaches the runner until
# this script lays it down. It is an OVERLAY: tracked files are written over the tree,
# nothing is ever deleted, and untracked runtime state is left alone.
#
# Usage (run as root on the host, via sudo):
#   sync-tenant-tree.sh --archive <file|-> --commit <40-hex sha> [--target <dir>]
#                       [--owner <user>] [--create-identity] [--hold-ok] [--no-recreate] [--apply]
#   --archive <file|->  tar from `git archive --format=tar <sha>` of the repository; `-` is stdin
#   --commit <sha>      the 40-hex commit the archive was made from; recorded in <target>/COMMIT
#   --target <dir>      deployed tree, absolute and existing (default /srv/hosting-tenants)
#   --owner <user>      owner of the written files and of the secrets identity (default hp-deploy)
#   --create-identity   with --apply: create a missing age identity as the owner
#   --hold-ok           the operator holds the deploy hold: do not refuse because of it
#   --no-recreate       do not re-apply running tenants after an overlay change; print
#                       `recreate-needed <id>` lines and the exact command instead
#   --apply             write the tree (default is a dry run: plan and prerequisite report only)
#
# Tenant recreate: tenant containers bind-mount tenant/tenant-secret-entrypoint.sh and are
# configured by the compose files tenant_compose_args (tenant/lib.sh) loads: docker-compose.yml,
# docker-compose.tls.yml and tenant/compose.*.yml. A running tenant keeps the config it was
# created with, so after a refresh that changes any of those files it breaks on its next
# stop/start. The script hashes those files in the target before and after --apply (a dry run
# compares the target with the archive). When they changed, each RUNNING tenant (tenant.sh
# list, then a docker compose-project label check) is re-applied, one after the other, with
# `tenant/tenant.sh start <id> --apply` (docker compose up -d) as --owner from
# <target>/backend/deploy, and one line `start <id> --apply: ok|failed` is printed. Compose
# recreates a container only when its config changed; an entrypoint-only change recreates
# nothing (the bind mount is re-read on the next container start, and the mount set is
# unchanged). Unchanged files re-apply nothing. A dry run prints the tenants it would
# re-apply. The re-apply is skipped, with `recreate-needed` lines, when a prerequisite is
# still missing after --apply. Never run it inside a measurement window: take a deploy hold
# first (RUNBOOK-CLOUD-VM section 15).
#
# Exit codes: 0 ok, 2 usage, 3 refused (state lock or deploy hold), 4 prerequisite missing
# after apply, 5 at least one tenant recreate failed (the rest were still tried), 1 other.
set -euo pipefail

usage() {
  sed -n '2,/^set -euo/p' "${BASH_SOURCE[0]}" | sed '$d' | sed 's/^# \{0,1\}//'
}

die_usage() {
  echo "sync-tenant-tree: $*" >&2
  exit 2
}

# Environment knobs (tests and unusual hosts):
#   SYNC_TREE_ALLOW_NONROOT=1  allow a non-root run (tests only)
#   SYNC_TREE_HOLD_FILES       space-separated hold files (default: the two files disk-hygiene reads)
#   SYNC_TREE_OWNER_HOME       home of --owner when getent cannot tell
#   TENANT_AGE_CMD, TENANT_AGE_KEYGEN_CMD, TENANT_RUNTIME_DIR, TENANT_RUNTIME_DEFAULT_PREFIX,
#   TENANT_RUNTIME_FS_CHECK, TENANT_SMOKETEST_BIN   same meaning as in backend/deploy/tenant/
HOLD_FILES=${SYNC_TREE_HOLD_FILES-/var/lib/rpg-deploy-control/deploy-hold /home/gha-runner/deploy-hold}

archive=""
commit=""
target="/srv/hosting-tenants"
owner="hp-deploy"
create_identity=0
hold_ok=0
no_recreate=0
apply=0
while [ $# -gt 0 ]; do
  case "$1" in
    --archive)
      [ $# -ge 2 ] || die_usage "--archive needs a file or -"
      archive=$2
      shift
      ;;
    --commit)
      [ $# -ge 2 ] || die_usage "--commit needs a 40-hex sha"
      commit=$2
      shift
      ;;
    --target)
      [ $# -ge 2 ] || die_usage "--target needs a directory"
      target=$2
      shift
      ;;
    --owner)
      [ $# -ge 2 ] || die_usage "--owner needs a user"
      owner=$2
      shift
      ;;
    --create-identity) create_identity=1 ;;
    --hold-ok) hold_ok=1 ;;
    --no-recreate) no_recreate=1 ;;
    --apply) apply=1 ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; die_usage "unknown argument: $1" ;;
  esac
  shift
done

# --- input validation -------------------------------------------------------------------
[ -n "$archive" ] || die_usage "--archive is required"
[ -n "$commit" ] || die_usage "--commit is required"
[[ $commit =~ ^[0-9a-f]{40}$ ]] || die_usage "--commit must be a 40-character lowercase hex sha"
[ "$archive" = "-" ] || [ -f "$archive" ] || die_usage "archive is not a file: $archive"
[[ $target == /* ]] || die_usage "--target must be an absolute path"
[ -d "$target" ] || die_usage "--target is not an existing directory: $target"
target=$(cd -- "$target" && pwd -P)
[ "$target" != "/" ] || die_usage "--target must not be /"
if ! owner_uid=$(id -u -- "$owner" 2>/dev/null); then
  die_usage "--owner does not exist: $owner"
fi
owner_gid=$(id -g -- "$owner")

if [ "$(id -u)" -ne 0 ] && [ "${SYNC_TREE_ALLOW_NONROOT:-0}" != "1" ]; then
  echo "sync-tenant-tree: must run as root (use sudo)" >&2
  exit 1
fi

tenant_dir=$target/backend/deploy/tenant
state_dir=$tenant_dir/state
lock_dir=$state_dir/.lock

WORK=$(mktemp -d "${TMPDIR:-/tmp}/sync-tenant-tree.XXXXXX")
STAGE=""
cleanup() {
  rm -rf -- "$WORK"
  [ -z "$STAGE" ] || rm -rf -- "$STAGE"
}
trap cleanup EXIT

# --- archive ----------------------------------------------------------------------------
if [ "$archive" = "-" ]; then
  cat > "$WORK/archive.tar"
  archive=$WORK/archive.tar
fi
if ! tar -tf "$archive" > "$WORK/members.raw" 2> "$WORK/tar.err"; then
  echo "sync-tenant-tree: cannot read archive: $(head -n 1 "$WORK/tar.err")" >&2
  exit 1
fi
# Normalise a leading ./ so both `git archive` and plain tar listings work.
sed -e 's|^\./||' "$WORK/members.raw" | grep -v '^$' | grep -vx '\.' > "$WORK/members" || true
if grep -qE '(^/|(^|/)\.\.(/|$))' "$WORK/members"; then
  echo "sync-tenant-tree: refused, archive has an absolute or .. path" >&2
  exit 1
fi
for required in backend/deploy/tenant/tenant.sh backend/deploy/preflight-isolation.sh; do
  if ! grep -qx -- "$required" "$WORK/members"; then
    echo "sync-tenant-tree: refused, archive does not contain $required (not a repository archive)" >&2
    exit 1
  fi
done
member_count=$(wc -l < "$WORK/members" | tr -d ' ')

# --- refusal: tenant state lock, deploy hold --------------------------------------------
refused=0
if [ -e "$lock_dir" ]; then
  lock_pid=""
  [ ! -r "$lock_dir/pid" ] || IFS= read -r lock_pid < "$lock_dir/pid" || true
  if [[ $lock_pid =~ ^[0-9]+$ ]] && ! kill -0 "$lock_pid" 2>/dev/null; then
    echo "sync-tenant-tree: refused, tenant state lock present at $lock_dir (pid $lock_pid is not running: a stale lock; inspect it, then remove it by hand)" >&2
  else
    echo "sync-tenant-tree: refused, tenant state lock held at $lock_dir (pid ${lock_pid:-unknown}); retry after the tenant operation finishes" >&2
  fi
  refused=1
fi

# Same rule as deploy-hold.sh and disk-hygiene.sh: an unreadable file, a file without a
# valid expires= and a future expires= all hold; an expired hold is ignored. Hold files
# are read as key=value data, never sourced.
hold_found=""
check_holds() {
  local f content line expires now expiry
  now=$(date -u +%s)
  for f in $HOLD_FILES; do
    [ -e "$f" ] || continue
    if [ ! -f "$f" ] || [ ! -r "$f" ] || ! content=$(cat -- "$f" 2>/dev/null); then
      hold_found="$f (unreadable)"
      return 0
    fi
    expires=""
    while IFS= read -r line || [ -n "$line" ]; do
      line=${line%$'\r'}
      case "$line" in
        expires=*) expires=${line#expires=} ;;
      esac
    done <<< "$content"
    if [ -z "$expires" ] || ! expiry=$(date -u -d "$expires" +%s 2>/dev/null); then
      hold_found="$f (no valid expires=)"
      return 0
    elif [ "$expiry" -gt "$now" ]; then
      hold_found="$f (until $expires)"
      return 0
    fi
  done
  return 1
}
if check_holds; then
  if [ "$hold_ok" -eq 1 ]; then
    echo "sync-tenant-tree: deploy hold present: $hold_found; continuing because of --hold-ok"
  else
    echo "sync-tenant-tree: refused, deploy hold in force: $hold_found; pass --hold-ok only when you hold it yourself" >&2
    refused=1
  fi
fi
if [ "$refused" -eq 1 ]; then
  exit 3
fi

# --- paths the overlay never writes -----------------------------------------------------
# Untracked runtime state of the tree. An archive member that matches is skipped even if
# a future commit tracks it.
EXCLUDES=(
  --anchored
  --exclude=backend/deploy/tenant/state
  --exclude='backend/deploy/modules/*.so'
  --no-anchored
  --exclude=.env
)

# --- plan -------------------------------------------------------------------------------
previous="none"
[ ! -r "$target/COMMIT" ] || IFS= read -r previous < "$target/COMMIT" || true
if [ "$apply" -eq 1 ]; then mode_word="apply"; else mode_word="dry run"; fi
echo "sync-tenant-tree: $mode_word"
echo "plan: commit $commit over $target (previous commit: $previous)"
echo "plan: $member_count archive members, files owned by $owner, modes from the archive"
echo "plan: overlay only, nothing deleted; never written: backend/deploy/tenant/state, backend/deploy/modules/*.so, .env"

as_owner() {
  if [ "$(id -u)" -eq "$owner_uid" ]; then
    "$@"
  elif command -v runuser >/dev/null 2>&1; then
    runuser -u "$owner" -- "$@"
  else
    sudo -n -u "$owner" -- "$@"
  fi
}

owner_home=${SYNC_TREE_OWNER_HOME:-}
if [ -z "$owner_home" ]; then
  owner_home=$(getent passwd "$owner" 2>/dev/null | cut -d: -f6 || true)
fi
identity=""
if [ -n "$owner_home" ]; then
  identity=$owner_home/.config/rpg-mmo/tenant-secrets/identity
fi

read -r -a age_cmd <<< "${TENANT_AGE_CMD:-age}"
read -r -a keygen_cmd <<< "${TENANT_AGE_KEYGEN_CMD:-age-keygen}"

# --- overlay files that configure a running tenant --------------------------------------
# A running tenant keeps the compose config and the bind-mounted entrypoint it was created
# with, so a change to any of these files needs a recreate (tenant.sh start <id> --apply).
# The set mirrors tenant_compose_args in tenant/lib.sh (-f docker-compose.yml, -f
# docker-compose.tls.yml for TLS tenants, every tenant/compose.*.yml) plus the bind-mounted entrypoint.
OVERLAY_RE='^backend/deploy/(docker-compose(\.tls)?\.yml|tenant/compose\.[^/]+\.yml|tenant/tenant-secret-entrypoint\.sh)$'
deploy_dir=$target/backend/deploy

# The overlay-relevant paths: those in the archive plus those already in the target.
overlay_paths() {
  {
    grep -E -- "$OVERLAY_RE" "$WORK/members" || true
    local f
    for f in "$target"/backend/deploy/docker-compose.yml "$target"/backend/deploy/docker-compose.tls.yml \
        "$target"/backend/deploy/tenant/compose.*.yml "$target"/backend/deploy/tenant/tenant-secret-entrypoint.sh; do
      if [ -f "$f" ]; then printf '%s\n' "${f#"$target"/}"; fi
    done
  } | sort -u
}

hash_stream() { sha256sum | cut -d' ' -f1; }

# overlay_hashes <target|archive>: "<path> <sha256|absent>" per overlay path. `archive` reads a
# member from the archive when it has one and falls back to the target file (a dry run's
# "after" state: what --apply would leave behind).
overlay_hashes() {
  local mode=$1 p raw
  while IFS= read -r p; do
    [ -n "$p" ] || continue
    if [ "$mode" = archive ] && grep -Fqx -- "$p" "$WORK/members"; then
      raw=$(grep -Fx -e "$p" -e "./$p" "$WORK/members.raw" | head -n 1)
      printf '%s %s\n' "$p" "$(tar -xOf "$archive" -- "$raw" | hash_stream)"
    elif [ -f "$target/$p" ]; then
      printf '%s %s\n' "$p" "$(hash_stream < "$target/$p")"
    else
      printf '%s absent\n' "$p"
    fi
  done < <(overlay_paths)
}

overlay_hashes target > "$WORK/overlay.before"

# --- apply ------------------------------------------------------------------------------
if [ "$apply" -eq 1 ]; then
  # Refuse before anything is written: COMMIT is replaced by a rename at the end.
  if [ -L "$target/COMMIT" ]; then
    echo "sync-tenant-tree: refused, $target/COMMIT is a symlink" >&2
    exit 3
  fi
  STAGE=$(mktemp -d "$target/.sync-tenant-tree.XXXXXX")
  tar -xpf "$archive" -C "$STAGE" --no-same-owner
  for required in backend/deploy/tenant/tenant.sh backend/deploy/preflight-isolation.sh; do
    [ -f "$STAGE/$required" ] || { echo "sync-tenant-tree: refused, extracted archive lacks $required" >&2; exit 1; }
  done
  # Top-level entries only: the staging root itself must not become an archive member,
  # or its 0700 mode would be laid over the target root.
  mapfile -t top < <(cd -- "$STAGE" && find . -mindepth 1 -maxdepth 1 -printf '%P\n')
  if [ "${#top[@]}" -gt 0 ]; then
    # --mode=go-w: git archive stores 0664/0775, which -p would lay down group-writable.
    tar -C "$STAGE" -cf - --owner="$owner_uid" --group="$owner_gid" --numeric-owner \
      --mode=go-w "${EXCLUDES[@]}" -- "${top[@]}" |
      tar -C "$target" -xpf - --same-owner --no-overwrite-dir
  fi
  rm -rf -- "$STAGE"
  STAGE=""
  # The target root is writable by the tree owner, so never write, chown or chmod a path
  # there that the owner could have planted as a symlink: build the file in a root-only
  # directory and rename it over COMMIT (a rename replaces a symlink, it does not follow it).
  commit_dir=$(mktemp -d)
  printf '%s\n' "$commit" > "$commit_dir/COMMIT"
  chmod 0644 "$commit_dir/COMMIT"
  chown "$owner_uid:$owner_gid" "$commit_dir/COMMIT"
  mv -f -T -- "$commit_dir/COMMIT" "$target/COMMIT"
  rmdir -- "$commit_dir"
  echo "sync-tenant-tree: commit $commit applied to $target"
fi

# --- overlay change (apply: target after the write; dry run: what apply would write) -----
if [ "$apply" -eq 1 ]; then
  overlay_hashes target > "$WORK/overlay.after"
else
  overlay_hashes archive > "$WORK/overlay.after"
fi
overlay_changed_paths=$(comm -3 <(sort "$WORK/overlay.before") <(sort "$WORK/overlay.after") | awk '{print $1}' | sort -u)
if [ -n "$overlay_changed_paths" ]; then
  echo "overlay: changed: $(printf '%s' "$overlay_changed_paths" | tr '\n' ' ' | sed 's/ $//')"
else
  echo "overlay: compose files and tenant entrypoint unchanged, no tenant recreate needed"
fi

# --- identity (apply only) --------------------------------------------------------------
if [ "$create_identity" -eq 1 ]; then
  if [ "$apply" -ne 1 ]; then
    echo "plan: --create-identity takes effect only with --apply"
  elif [ -z "$identity" ]; then
    echo "identity: not created, no home directory known for $owner" >&2
  elif [ -e "$identity" ] || [ -L "$identity" ]; then
    echo "identity: exists, not touched"
  elif ! command -v "${keygen_cmd[0]}" >/dev/null 2>&1; then
    echo "identity: not created, ${keygen_cmd[0]} is not on PATH" >&2
  else
    # umask 077 makes the .config chain and the key private; the key never reaches stdout.
    # age-keygen stderr goes to a private temp file: never printed, so no key material
    # can leak, but a failure still names the owner instead of exiting silently.
    keygen_err=$(mktemp)
    if ! as_owner bash -c 'umask 077; mkdir -p -- "$1" && shift && "$@"' _ \
        "$(dirname -- "$identity")" "${keygen_cmd[@]}" -o "$identity" 2>"$keygen_err"; then
      rm -f -- "$keygen_err"
      echo "sync-tenant-tree: cannot create the age identity for $owner" >&2
      exit 1
    fi
    rm -f -- "$keygen_err"
    as_owner chmod 0600 "$identity"
    echo "identity: created for $owner (mode 0600, directory 0700)"
    if recipient=$(as_owner "${keygen_cmd[@]}" -y "$identity" 2>/dev/null); then
      echo "identity recipient (public): $recipient"
    fi
  fi
fi

# --- prerequisite report ----------------------------------------------------------------
missing=0
prereq() {
  local name=$1 status=$2 fix=${3:-}
  if [ "$status" = ok ]; then
    printf 'prereq %s: ok\n' "$name"
  else
    printf 'prereq %s: missing (%s)\n' "$name" "$fix"
    missing=$((missing + 1))
  fi
}

# Tenant commands run docker compose as the owner.
if id -nG -- "$owner" 2>/dev/null | tr ' ' '\n' | grep -qx docker; then
  prereq owner-in-docker-group ok
else
  prereq owner-in-docker-group missing "usermod -aG docker $owner; the runner needs a new SSH session afterwards"
fi
if command -v docker >/dev/null 2>&1; then
  prereq docker ok
else
  prereq docker missing "install Docker Engine and the compose plugin (RUNBOOK-CLOUD-VM section 2)"
fi

# secrets.sh: age and age-keygen, then an identity outside the tree. A recovery
# recipient file is optional (TENANT_SECRETS_RECIPIENTS_FILE), so none is required here.
if command -v "${age_cmd[0]}" >/dev/null 2>&1; then
  prereq age ok
else
  prereq age missing "install age: apt-get install age"
fi
if command -v "${keygen_cmd[0]}" >/dev/null 2>&1; then
  prereq age-keygen ok
else
  prereq age-keygen missing "install age: apt-get install age"
fi

identity_problem=""
if [ -z "$identity" ]; then
  identity_problem="cannot be located: no home directory for $owner (no passwd entry; set SYNC_TREE_OWNER_HOME)"
elif [ -L "$identity" ]; then
  identity_problem="is a symlink"
elif [ ! -e "$identity" ]; then
  identity_problem="does not exist"
elif [ ! -f "$identity" ]; then
  identity_problem="is not a regular file"
elif [ "$(stat -c '%u' -- "$identity")" != "$owner_uid" ]; then
  identity_problem="is not owned by $owner"
elif (( (8#$(stat -c '%a' -- "$identity") & 077) != 0 )); then
  identity_problem="has group or other permissions"
else
  identity_real=$(realpath -m -- "$identity")
  case "$identity_real" in
    "$target"|"$target"/*) identity_problem="is inside the tenant tree" ;;
  esac
fi
if [ -z "$identity_problem" ]; then
  prereq age-identity ok
else
  prereq age-identity missing "$identity $identity_problem; rerun with --create-identity --apply, or as $owner: umask 077; mkdir -p $(dirname -- "$identity") && age-keygen -o $identity"
fi

# The same default as tenant_runtime_root in tenant/secrets.sh (this script
# cannot source the tree it is laying down): an explicit TENANT_RUNTIME_DIR as
# given, otherwise per account, <prefix>-<uid of --owner>, because the owner is
# the account that runs the tenant scripts.
runtime_dir=${TENANT_RUNTIME_DIR:-${TENANT_RUNTIME_DEFAULT_PREFIX:-/dev/shm/rpg-mmo-tenants}-$owner_uid}
runtime_problem=""
fs_probe=""
if [[ $runtime_dir != /* ]]; then
  runtime_problem="TENANT_RUNTIME_DIR is not absolute"
elif [ -L "$runtime_dir" ]; then
  runtime_problem="is a symlink"
elif [ -e "$runtime_dir" ]; then
  fs_probe=$runtime_dir
  if [ ! -d "$runtime_dir" ]; then
    runtime_problem="is not a directory"
  elif [ "$(stat -c '%u' -- "$runtime_dir")" != "$owner_uid" ]; then
    runtime_problem="is not owned by $owner"
  elif [ "$(stat -c '%a' -- "$runtime_dir")" != 700 ]; then
    runtime_problem="must have mode 0700"
  fi
else
  fs_probe=$(dirname -- "$runtime_dir")
  if ! as_owner test -d "$fs_probe" || ! as_owner test -w "$fs_probe" || ! as_owner test -x "$fs_probe"; then
    runtime_problem="$owner cannot create it (parent is not writable)"
  fi
fi
if [ -z "$runtime_problem" ] && [ "${TENANT_RUNTIME_FS_CHECK:-}" != skip ]; then
  runtime_fs=$(stat -f -c '%T' -- "$fs_probe" 2>/dev/null || echo unknown)
  case "$runtime_fs" in
    tmpfs|ramfs) ;;
    *) runtime_problem="is on $runtime_fs, not tmpfs or ramfs" ;;
  esac
fi
if [ -z "$runtime_problem" ]; then
  prereq runtime-dir ok
else
  prereq runtime-dir missing "$runtime_dir $runtime_problem; use a tmpfs directory the owner can create, mode 0700"
fi

for tool in python3 openssl curl; do
  if command -v "$tool" >/dev/null 2>&1; then
    prereq "$tool" ok
  else
    prereq "$tool" missing "apt-get install $tool"
  fi
done

# deploy-tenant.sh needs `go` or a prebuilt smoketest (TENANT_SMOKETEST_BIN) for a release.
if [ -n "${TENANT_SMOKETEST_BIN:-}" ] || command -v go >/dev/null 2>&1; then
  prereq smoketest ok
else
  prereq smoketest missing "install go, or set TENANT_SMOKETEST_BIN to a prebuilt smoketest binary in the runner environment"
fi

# --- recreate running tenants after an overlay change -----------------------------------
# Runs after the prerequisite report: a recreate needs the identity, docker and the runtime
# dir, so with a prerequisite missing it is skipped (the commands are printed) and exit 4 wins.
# A later run sees no hash change, so a skipped or failed recreate is never retried by the
# script: use the printed command.
tenant_env=()
[ -z "${TENANT_RUNTIME_DIR:-}" ] || tenant_env=(env "TENANT_RUNTIME_DIR=$TENANT_RUNTIME_DIR")

# run_in_deploy <command...>: as the owner, from <target>/backend/deploy.
run_in_deploy() {
  as_owner "${tenant_env[@]}" bash -c 'cd -- "$1" && shift && exec "$@"' _ "$deploy_dir" "$@"
}

recreate_cmd() { # recreate_cmd <id>: the exact command, for the operator
  printf 'cd %q && sudo -u %q%s bash tenant/tenant.sh start %q --apply' "$deploy_dir" "$owner" \
    "${TENANT_RUNTIME_DIR:+ TENANT_RUNTIME_DIR=$(printf '%q' "$TENANT_RUNTIME_DIR")}" "$1"
}

# Sets running_tenants (ids) and inspect_failed (ids or "*" when the list itself failed).
find_running_tenants() {
  local listing id project rest out
  running_tenants=()
  inspect_failed=()
  [ -f "$tenant_dir/tenant.sh" ] || return 0
  if ! listing=$(run_in_deploy bash tenant/tenant.sh list 2>"$WORK/list.err"); then
    echo "sync-tenant-tree: cannot list tenants: $(head -n 1 "$WORK/list.err")" >&2
    inspect_failed+=("*")
    return 0
  fi
  while IFS=$'\t' read -r id project rest || [ -n "$id" ]; do
    id=${id%$'\r'}
    [ -n "$id" ] && [ "$id" != TENANT ] || continue
    [[ $id =~ ^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$ ]] || continue
    [ -n "$project" ] || continue
    # A tenant is running when a container with its compose-project label is running.
    if ! out=$(as_owner docker ps -q --filter "label=com.docker.compose.project=$project" 2>/dev/null); then
      inspect_failed+=("$id")
    elif [ -n "$out" ]; then
      running_tenants+=("$id")
    fi
  done <<< "$listing"
}

recreate_failed=0
if [ -n "$overlay_changed_paths" ]; then
  find_running_tenants
  if [ "${#inspect_failed[@]}" -gt 0 ]; then
    for id in "${inspect_failed[@]}"; do
      if [ "$id" = "*" ]; then
        echo "recreate: failed (cannot list tenants; start each running tenant by hand: $(recreate_cmd '<id>'))" >&2
      else
        echo "recreate $id: failed (cannot inspect its containers; check docker as $owner, then: $(recreate_cmd "$id"))" >&2
      fi
    done
    recreate_failed=1
  fi
  if [ "${#running_tenants[@]}" -eq 0 ]; then
    echo "recreate: no running tenant to recreate"
  elif [ "$apply" -ne 1 ]; then
    for id in "${running_tenants[@]}"; do
      if [ "$no_recreate" -eq 1 ]; then
        echo "plan: recreate-needed $id (--no-recreate)"
      else
        echo "plan: would start $id --apply"
      fi
    done
    # A dry run recreates nothing, so it never fails on recreate.
    recreate_failed=0
  elif [ "$no_recreate" -eq 1 ] || [ "$missing" -gt 0 ]; then
    if [ "$no_recreate" -ne 1 ]; then
      echo "recreate: skipped, $missing prerequisite(s) missing; recreate after fixing them" >&2
    fi
    for id in "${running_tenants[@]}"; do
      echo "recreate-needed $id"
      echo "recreate-needed command: $(recreate_cmd "$id")"
    done
  else
    for id in "${running_tenants[@]}"; do
      if run_in_deploy bash tenant/tenant.sh start "$id" --apply; then
        echo "start $id --apply: ok"
      else
        echo "start $id --apply: failed (retry: $(recreate_cmd "$id"))" >&2
        recreate_failed=1
      fi
    done
  fi
fi

if [ "$apply" -eq 1 ] && [ "$missing" -gt 0 ]; then
  echo "sync-tenant-tree: $missing prerequisite(s) missing after apply" >&2
  exit 4
fi
if [ "$apply" -eq 1 ] && [ "$recreate_failed" -eq 1 ]; then
  echo "sync-tenant-tree: at least one tenant recreate failed" >&2
  exit 5
fi
if [ "$apply" -ne 1 ]; then
  echo "sync-tenant-tree: dry run, nothing changed (add --apply to write)"
fi
