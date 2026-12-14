#!/usr/bin/env bash
# Install this file root-owned as /usr/local/sbin/rpg-meta-deploy, then allow
# gha-runner to execute ONLY that installed file as ubuntu (never as root).
# Usage: rpg-meta-deploy <exact-built-commit> <expected-checkout> <shared-hold-file>
# Host configuration is root-owned too; no caller-supplied config or script path.
# Exit 75 means a measurement hold skipped deployment; other failures are red.
set -euo pipefail

CONFIG_FILE=/etc/rpg-meta-deploy.conf
die() { echo "::error::meta deploy: $*" >&2; exit 1; }
[[ $# == 3 ]] || die 'expected a commit SHA, checkout directory and shared hold path'
commit=$1
expected_dir=$2
expected_hold=$3
[[ "$commit" =~ ^[0-9a-f]{40}$ ]] || die 'commit must be the full 40-character built SHA'
[[ -f "$CONFIG_FILE" && -r "$CONFIG_FILE" ]] || die 'owner must install /etc/rpg-meta-deploy.conf before enabling META_DEPLOY_ENABLED'
# shellcheck disable=SC1090
source "$CONFIG_FILE"
: "${META_DEPLOY_DIR:?owner must configure META_DEPLOY_DIR}"
: "${META_BACKUP_DIR:?owner must configure META_BACKUP_DIR}"
: "${META_STACK_ADVERTISE_HOST:?owner must configure META_STACK_ADVERTISE_HOST}"
: "${DEPLOY_HOLD_FILE:?owner must configure the shared DEPLOY_HOLD_FILE}"
[[ "$META_DEPLOY_DIR" = /* && "$META_BACKUP_DIR" = /* && "$DEPLOY_HOLD_FILE" = /* ]] || die 'checkout, backup and hold paths must be absolute'
[[ "$expected_dir" = "$META_DEPLOY_DIR" ]] || die 'META_DEPLOY_DIR variable disagrees with the owner-installed configuration'
[[ "$expected_hold" = "$DEPLOY_HOLD_FILE" ]] || die 'DEPLOY_HOLD_FILE variable disagrees with the owner-installed configuration; both stacks must share one hold'
[[ "$META_STACK_ADVERTISE_HOST" != keep && "$META_STACK_ADVERTISE_HOST" != */* && "$META_STACK_ADVERTISE_HOST" != *[[:space:]]* ]] || die 'configure the public advertise host, without a port or scheme'
checkout=$(realpath -e -- "$META_DEPLOY_DIR") || die 'checkout directory does not exist'
backup_dir=$(realpath -e -- "$META_BACKUP_DIR") || die 'owner must provision the backup directory'
case "$backup_dir/" in
  "$checkout/"*) die 'backup directory must be outside the checkout' ;;
esac
[[ "$backup_dir" != / && -w "$backup_dir" ]] || die 'backup directory is not a writable dedicated directory'
deploy_dir="$checkout/backend/deploy"
[[ -f "$deploy_dir/.env" ]] || die 'manual deploy/.env is missing; refusing to generate one'
[[ -f "$deploy_dir/stack.sh" && -f "$deploy_dir/db/backup.sh" && -f "$deploy_dir/deploy-hold.sh" ]] || die 'manual checkout is missing a deploy helper; owner must bootstrap it first'

# Keep simultaneous invocations out even if an operator runs the wrapper too.
exec 9>"$backup_dir/deploy.lock"
flock -n 9 || die 'another meta deploy is running'
# sudo supplies secure_path; a fresh environment also prevents inherited Git or
# Docker settings from redirecting even the read-only checkout/project checks.
clean_env=(env -i "PATH=$PATH" "HOME=$HOME")
git_checkout() { "${clean_env[@]}" GIT_TERMINAL_PROMPT=0 git -C "$checkout" "$@"; }
[[ "$(git_checkout rev-parse --show-toplevel)" = "$checkout" ]] || die 'configured directory is not the checkout root'
assert_clean() {
  local branch status
  branch=$(git_checkout symbolic-ref --short HEAD) || die 'checkout must be on branch develop (no detached HEAD)'
  [[ "$branch" = develop ]] || die 'checkout must be on branch develop'
  status=$(git_checkout status --porcelain --untracked-files=no --ignore-submodules=none) || die 'cannot check for tracked modifications'
  [[ -z "$status" ]] || die 'checkout has tracked modifications; owner must resolve them (no reset or stash is performed)'
}
assert_clean

# Run helpers with a fresh environment: the runner's rpg-tc settings must never
# select another database, compose file, Docker context, TLS mode or project.
# PATH is supplied by sudo's secure_path on the installed route; offline tests
# provide fake git/docker there. The manual .env remains operator-owned input.
check_hold() {
  local out parent
  parent=$(dirname -- "$DEPLOY_HOLD_FILE")
  [[ -d "$parent" && -r "$parent" && -x "$parent" ]] || die 'cannot access the shared hold directory; refusing to treat an invisible hold as absent'
  [[ ! -L "$DEPLOY_HOLD_FILE" || -e "$DEPLOY_HOLD_FILE" ]] || die 'shared hold path is an unresolved symlink'
  out=$("${clean_env[@]}" DEPLOY_HOLD_FILE="$DEPLOY_HOLD_FILE" bash "$deploy_dir/deploy-hold.sh") || die 'measurement hold check failed'
  if grep -qx 'held=true' <<<"$out"; then
    printf '%s\n' "$out"
    echo '::notice::meta deploy skipped by measurement hold; checkout and running stack are retained'
    exit 75
  fi
  grep -qx 'held=false' <<<"$out" || die 'measurement hold check returned no decision'
}
check_hold

echo "==> fetching develop for meta commit $commit"
git_checkout fetch --no-tags origin refs/heads/develop:refs/remotes/origin/develop || die 'fetch of origin/develop failed'
[[ "$(git_checkout rev-parse --verify "$commit^{commit}")" = "$commit" ]] || die 'built commit is unavailable in the manual checkout'
git_checkout merge-base --is-ancestor "$commit" refs/remotes/origin/develop || die 'built commit is not on origin/develop lineage'
git_checkout merge-base --is-ancestor HEAD "$commit" || die 'checkout is ahead of or diverged from the built commit; owner must reconcile it'
tracked_env=$(git_checkout ls-tree --name-only "$commit" -- backend/deploy/.env) || die 'cannot inspect target commit for the manual .env'
[[ -z "$tracked_env" ]] || die 'target commit tracks the manual .env; refusing to replace it'

# Only the fixed manual identity is accepted. Source privately, never print it.
"${clean_env[@]}" bash -c '
  set -euo pipefail
  source "$1/.env"
  [[ -n ${GAMESERVER_CONTENT_BIND:-} ]] || {
    echo "::error::meta deploy: manual .env must explicitly set GAMESERVER_CONTENT_BIND to preserve the studio-hub HTTPS content path (VM: 192.168.250.1, with INTERNAL_BIND_ALLOW=192.168.250.1)" >&2
    exit 1
  }
  python3 -c "
import ipaddress, sys
host, allowed = sys.argv[1], sys.argv[2].split()
try:
    address = ipaddress.ip_address(host)
    valid = address.is_loopback or (host in allowed and not address.is_unspecified and not address.is_multicast)
except ValueError:
    valid = False
if not valid:
    sys.exit(\"::error::meta deploy: GAMESERVER_CONTENT_BIND must be loopback or listed in INTERNAL_BIND_ALLOW (wildcard and multicast addresses are forbidden)\")
" "$GAMESERVER_CONTENT_BIND" "${INTERNAL_BIND_ALLOW:-}"
  [[ ${COMPOSE_NAME_PREFIX:-rpg} = rpg && ${COMPOSE_PROJECT_NAME:-rpg-mmo-meta} = rpg-mmo-meta ]]
  [[ ${COMPOSE:-docker compose} = "docker compose" && -z ${COMPOSE_FILE:-} ]]
' _ "$deploy_dir" || die 'manual .env must retain project rpg-mmo-meta / prefix rpg and the standard compose files'
for container in rpg-postgres rpg-postgres-game; do
  project=$("${clean_env[@]}" docker inspect --format '{{ index .Config.Labels "com.docker.compose.project" }}' "$container") || die "cannot inspect $container; both manual databases must exist"
  [[ "$project" = rpg-mmo-meta ]] || die "$container belongs to another project; refusing backup or deploy"
done

# Never --skip-missing: this is an existing stack, and BOTH PostgreSQL dumps
# must finish before any checkout update, migration or container recreation.
check_hold
echo '==> backing up both rpg-mmo-meta databases'
"${clean_env[@]}" bash -c '
  set -euo pipefail
  set -a
  source "$1/.env"
  set +a
  export META_CONTAINER=rpg-postgres GAME_CONTAINER=rpg-postgres-game
  export BACKUP_KUBE_CONTEXT= DB_CONNECTION_MODE=
  exec bash "$1/db/backup.sh" --dir "$2" --db all
' _ "$deploy_dir" "$backup_dir" || die 'database backup failed; checkout and stack have not been updated'

assert_clean
# The backup can take time. A hold set since the first check must stop this run.
check_hold
echo "==> fast-forwarding manual checkout to $commit"
git_checkout -c core.hooksPath=/dev/null merge --ff-only --no-edit "$commit" || die 'fast-forward refused; no reset or stash is performed'
[[ "$(git_checkout rev-parse HEAD)" = "$commit" ]] || die 'checkout did not reach the exact built commit'
assert_clean
check_hold

# stack.sh itself selects -p rpg-mmo-meta, the local override (map02), and both
# TLS overlays when TLS_DIR in the retained .env is set. No bundle sync, env
# regeneration, --scratch, --wipe, compose down or daemon-wide prune occurs.
cd "$deploy_dir"
echo '==> rebuilding and starting rpg-mmo-meta'
"${clean_env[@]}" STACK_GIT_REVISION="$commit" STACK_ADVERTISE_HOST="$META_STACK_ADVERTISE_HOST" bash ./stack.sh up || die 'stack.sh up failed; inspect the manual stack and backup before retrying'
"${clean_env[@]}" STACK_ADVERTISE_HOST="$META_STACK_ADVERTISE_HOST" bash ./stack.sh health || die 'manual stack health failed after deployment'
echo "Meta deployment healthy at $commit"
