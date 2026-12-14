#!/usr/bin/env bash
# Offline host-wrapper tests. Every git/docker invocation uses a fake on PATH;
# stack/backup are small fixture scripts, never the live helpers or a daemon.
set -euo pipefail
here=$(cd -- "$(dirname -- "$0")" && pwd)
fixture_root=$(mktemp -d "${TMPDIR:-/tmp}/meta-deploy.XXXXXXXX")
cleanup() {
  case "$fixture_root" in
    "${TMPDIR:-/tmp}"/meta-deploy.*) rm -rf -- "$fixture_root" ;;
    *) echo 'refusing unexpected cleanup path' >&2 ;;
  esac
}
trap cleanup EXIT
commit=1111111111111111111111111111111111111111
old_commit=0000000000000000000000000000000000000000
passed=0

new_fixture() {
  local name=$1
  root="$fixture_root/$name"
  mkdir -p "$root/bin" "$root/state" "$root/checkout/backend/deploy/db" "$root/backups"
  root=$(cd "$root" && pwd)
  checkout="$root/checkout"
  deploy="$checkout/backend/deploy"
  hold="$root/hold"
  printf '%s\n' "$old_commit" > "$root/state/head"
  printf '%s\n' develop > "$root/state/branch"
  printf 'META_DEPLOY_DIR=%q\nMETA_BACKUP_DIR=%q\nMETA_STACK_ADVERTISE_HOST=203.0.113.10\nDEPLOY_HOLD_FILE=%q\n' \
    "$checkout" "$root/backups" "$hold" > "$root/config"
  # The installed script has a fixed /etc path. Relocate only that literal for
  # the fixture, leaving its actual deployment logic unchanged.
  sed "s|^CONFIG_FILE=/etc/rpg-meta-deploy.conf$|CONFIG_FILE='$root/config'|" \
    "$here/../meta-deploy.sh" > "$root/wrapper"
  cp "$here/../deploy-hold.sh" "$deploy/deploy-hold.sh"
  cat > "$deploy/.env" <<'ENV'
COMPOSE_PROJECT_NAME=rpg-mmo-meta
COMPOSE_NAME_PREFIX=rpg
TLS_DIR=./tls/certs
GAMESERVER_CONTENT_BIND=192.168.250.1
INTERNAL_BIND_ALLOW=192.168.250.1
ENV
  cp "$deploy/.env" "$root/env-before"
  cat > "$root/bin/git" <<'GIT'
#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
[[ -z ${GIT_DIR:-} && -z ${GIT_WORK_TREE:-} ]] || exit 93
printf 'git %s\n' "$*" >> "$root/calls"
[[ $1 = -C && $2 = "$root/checkout" ]] || exit 94
shift 2
if [[ $1 = -c ]]; then shift 2; fi
case "$1" in
  rev-parse)
    case "$2" in
      --show-toplevel) printf '%s\n' "$root/checkout" ;;
      --verify) [[ ! -f "$root/state/missing_commit" ]] || exit 1; printf '%s\n' "${3:0:40}" ;;
      HEAD) cat "$root/state/head" ;;
      *) exit 95 ;;
    esac ;;
  symbolic-ref) [[ ! -f "$root/state/detached" ]] || exit 1; cat "$root/state/branch" ;;
  status)
    [[ ! -f "$root/state/status_error" ]] || exit 1
    if [[ -f "$root/state/dirty" ]]; then echo ' M tracked-file'; fi ;;
  fetch) [[ ! -f "$root/state/fetch_fail" ]] ;;
  merge-base)
    if [[ $3 = HEAD ]]; then
      [[ ! -f "$root/state/ahead" ]]
    else
      [[ ! -f "$root/state/off_lineage" ]]
    fi ;;
  ls-tree) if [[ -f "$root/state/tracked_env" ]]; then echo backend/deploy/.env; fi ;;
  merge)
    [[ "$*" = 'merge --ff-only --no-edit '* ]] || exit 96
    [[ ! -f "$root/state/merge_fail" ]] || exit 1
    printf '%s\n' "$4" > "$root/state/head"
    echo merged >> "$root/calls"
    if [[ -f "$root/state/hold_on_merge" ]]; then echo owner=test > "$root/hold"; fi ;;
  *) exit 97 ;;
esac
GIT
  cat > "$root/bin/docker" <<'DOCKER'
#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
[[ -z ${DOCKER_HOST:-} && -z ${DOCKER_CONTEXT:-} ]] || exit 90
printf 'docker %s\n' "$*" >> "$root/calls"
case "$1" in
  inspect)
    [[ ${@: -1} = rpg-postgres || ${@: -1} = rpg-postgres-game ]] || exit 91
    if [[ -f "$root/state/wrong_project" ]]; then echo studio-hub; else echo rpg-mmo-meta; fi ;;
  exec)
    [[ $2 = rpg-postgres || $2 = rpg-postgres-game ]] || exit 91 ;;
  compose)
    [[ $2 = -p && $3 = rpg-mmo-meta ]] || exit 92 ;;
  *) exit 98 ;;
esac
DOCKER
  cat > "$deploy/db/backup.sh" <<'BACKUP'
#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/../../../.." && pwd)
[[ "$*" = "--dir $root/backups --db all" ]]
[[ $META_CONTAINER = rpg-postgres && $GAME_CONTAINER = rpg-postgres-game ]]
[[ -z $BACKUP_KUBE_CONTEXT && -z $DB_CONNECTION_MODE ]]
echo backup >> "$root/calls"
docker exec "$META_CONTAINER" pg_dump
docker exec "$GAME_CONTAINER" pg_dump
[[ ! -f "$root/state/backup_fail" ]] || exit 1
if [[ -f "$root/state/hold_on_backup" ]]; then echo owner=test > "$root/hold"; fi
echo backup-done >> "$root/calls"
BACKUP
  cat > "$deploy/stack.sh" <<'STACK'
#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/../../.." && pwd)
[[ $STACK_ADVERTISE_HOST = 203.0.113.10 ]]
source ./.env
[[ $TLS_DIR = ./tls/certs && $COMPOSE_NAME_PREFIX = rpg && $COMPOSE_PROJECT_NAME = rpg-mmo-meta ]]
echo "stack $1" >> "$root/calls"
if [[ $1 = up ]]; then
  [[ $STACK_GIT_REVISION = 1111111111111111111111111111111111111111 ]]
  docker compose -p rpg-mmo-meta -f docker-compose.yml -f docker-compose.override.yml \
    -f docker-compose.tls.yml -f docker-compose.override.tls.yml --env-file .env --profile realtime up -d
  [[ ! -f "$root/state/up_fail" ]]
elif [[ $1 = health ]]; then
  [[ ! -f "$root/state/health_fail" ]]
else
  exit 99
fi
STACK
  # The VM uses util-linux flock; Git Bash on the offline Windows host does not
  # ship it. Lock contention itself is outside this fixture's modeled behavior.
  printf '#!/usr/bin/env bash\n[[ "$*" = "-n 9" ]]\n' > "$root/bin/flock"
  chmod +x "$root/bin/git" "$root/bin/docker" "$root/bin/flock"
}

run_wrapper() {
  rc=0
  # These hostile inherited values must never reach git/docker or the helpers.
  PATH="$root/bin:$PATH" GIT_DIR=/wrong GIT_WORK_TREE=/wrong DOCKER_HOST=tcp://wrong \
    COMPOSE_PROJECT_NAME=studio-hub META_CONTAINER=studio-hub-postgres \
    GITHUB_OUTPUT="$root/unwanted-output" GITHUB_STEP_SUMMARY="$root/unwanted-summary" \
    bash "$root/wrapper" "$commit" "$checkout" "$hold" > "$root/output" 2>&1 || rc=$?
}
expect_rc() { [[ $rc = "$1" ]] || { cat "$root/output" >&2; echo "expected exit $1, got $rc" >&2; exit 1; }; }
no_up() { ! grep -q '^stack ' "$root/calls"; }
no_backup() { ! grep -q '^backup$' "$root/calls"; }
ok() { passed=$((passed + 1)); echo "OK $passed $1"; }

for refusal in dirty detached ahead off_lineage missing_commit fetch_fail status_error tracked_env wrong_project; do
  new_fixture "$refusal"
  touch "$root/state/$refusal"
  run_wrapper
  expect_rc 1
  grep -q '::error::' "$root/output"
  no_backup; no_up
  ok "refuses $refusal before backup or stack update"
done
new_fixture wrong_branch
echo staging > "$root/state/branch"
run_wrapper; expect_rc 1; no_backup; no_up
ok 'refuses an unexpected branch'

for timing in initially on_backup on_merge; do
  new_fixture "held_$timing"
  if [[ $timing = initially ]]; then echo owner=test > "$hold"; else touch "$root/state/hold_$timing"; fi
  run_wrapper; expect_rc 75; no_up
  [[ $timing != initially ]] || no_backup
  if [[ $timing != on_merge ]]; then [[ $(cat "$root/state/head") = "$old_commit" ]]; fi
  ok "hold $timing skips stack recreation"
done
new_fixture backup_failure
touch "$root/state/backup_fail"
run_wrapper; expect_rc 1; no_up
[[ $(cat "$root/state/head") = "$old_commit" ]]
ok 'failed backup prevents checkout update and up'

new_fixture missing_content_bind
sed -i '/^GAMESERVER_CONTENT_BIND=/d' "$deploy/.env"
run_wrapper; expect_rc 1; no_backup; no_up
grep -q 'must explicitly set GAMESERVER_CONTENT_BIND' "$root/output"
ok 'refuses missing studio-hub content bind'

new_fixture content_bind_not_allowlisted
sed -i '/^INTERNAL_BIND_ALLOW=/d' "$deploy/.env"
run_wrapper; expect_rc 1; no_backup; no_up
grep -q 'must be loopback or listed in INTERNAL_BIND_ALLOW' "$root/output"
ok 'refuses a non-loopback content bind without its allow-list entry'

new_fixture content_bind_wrong_allowlist
sed -i 's/^INTERNAL_BIND_ALLOW=.*/INTERNAL_BIND_ALLOW=192.168.250.10/' "$deploy/.env"
run_wrapper; expect_rc 1; no_backup; no_up
grep -q 'must be loopback or listed in INTERNAL_BIND_ALLOW' "$root/output"
ok 'requires an exact allow-list address before backup'

new_fixture content_bind_wildcard
sed -i 's/192.168.250.1/0.0.0.0/g' "$deploy/.env"
run_wrapper; expect_rc 1; no_backup; no_up
ok 'refuses a wildcard even when allow-listed'

new_fixture content_bind_loopback
sed -i -e 's/^GAMESERVER_CONTENT_BIND=.*/GAMESERVER_CONTENT_BIND=127.0.0.1/' -e '/^INTERNAL_BIND_ALLOW=/d' "$deploy/.env"
run_wrapper; expect_rc 0
ok 'accepts loopback without an allow-list entry'

new_fixture content_bind_allowlist_whitespace
printf 'INTERNAL_BIND_ALLOW="192.168.250.10\t192.168.250.1 192.168.250.2"\n' >> "$deploy/.env"
run_wrapper; expect_rc 0
ok 'accepts the bridge in a whitespace-separated allow-list'

new_fixture foreign_project
sed -i 's/COMPOSE_NAME_PREFIX=rpg/COMPOSE_NAME_PREFIX=studio-hub/' "$deploy/.env"
run_wrapper; expect_rc 1; no_backup; no_up
ok 'refuses a foreign compose identity'

for failure in merge up health; do
  new_fixture "failure_$failure"
  touch "$root/state/${failure}_fail"
  run_wrapper; expect_rc 1
  grep -q '::error::' "$root/output"
  [[ $failure != merge ]] || no_up
  ok "reports $failure failure"
done
new_fixture success
run_wrapper; expect_rc 0
[[ $(cat "$root/state/head") = "$commit" ]]
cmp "$root/env-before" "$deploy/.env"
[[ ! -e "$root/unwanted-output" && ! -e "$root/unwanted-summary" ]]
[[ $(grep -Ec '^(backup-done|merged|stack up|stack health)$' "$root/calls") = 4 ]]
[[ $(grep -E '^(backup-done|merged|stack up|stack health)$' "$root/calls" | tr '\n' ',') = 'backup-done,merged,stack up,stack health,' ]]
! grep -E 'git .* (reset|stash|checkout)|docker (stop|rm|system|image|container)|compose .* (down|--remove-orphans)' "$root/calls"
ok 'backup precedes exact fast-forward, up and health; env, TLS, map02 and project retained'
echo "RESULT=PASS ($passed cases)"
