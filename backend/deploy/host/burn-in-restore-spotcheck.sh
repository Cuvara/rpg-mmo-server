#!/usr/bin/env bash
# Counts-only restore evidence; execution requires the run lead's db-backup-restore go.
set -euo pipefail
set +x
umask 077

usage() {
    cat <<'HELP'
Usage: burn-in-restore-spotcheck.sh --identity FILE [--set ID] [--dir DIR] [--keep] [--dry-run]
Run only after the run lead explicitly authorizes db-backup-restore, on day 3-5.
Operator command (root shell, from /home/ubuntu/burn-in-20261217/backend/deploy):
  set -a; . /etc/rpg-mmo/offsite.env; set +a
  bash host/burn-in-restore-spotcheck.sh --identity <IDENTITY_FILE> --set latest
The identity is supplied temporarily by the operator; remove it afterwards.
--identity FILE  Required readable age identity (path only).
--set ID         UTC backup set ID, or latest (default: SET environment or latest).
--dir DIR        New private directory to create; must not already exist.
--keep           Keep decrypted directory; containers/network are always removed.
--dry-run        Print this plan without running tools or creating files.
--help           Show this command and plan.
Plan: fetch, sha256-verify and decrypt without --yes; restore into three isolated
rpgbi-spot-<runid>-{meta,game,redis} containers on an internal dedicated network,
publish no ports, collect table/row/key counts, write JSON, clean exact owned names.
OFFSITE_S3_URI, OFFSITE_S3_ENDPOINT and standard AWS credential variables pass
through from the operator environment (/etc/rpg-mmo/offsite.env on the VM).
No credentials, addresses or helper output are logged.
Results: BURN_IN_SPOTCHECK_DIR (default /var/lib/rpg-burn-in)/spotcheck-<runid>.json
Images: BURN_IN_POSTGRES_IMAGE / BURN_IN_REDIS_IMAGE, falling back to
R1_POSTGRES_IMAGE / R1_REDIS_IMAGE, then postgres:16.4-alpine / redis:7.4-alpine.
Requires Bash, Docker, python3 and the tools required by db/offsite-restore.sh.
HELP
}
bad() { printf '%s\n' 'Invalid arguments or configuration; see --help.' >&2; exit 2; }
IDENTITY='' DIR='' KEEP=0 DRY=0
SET_ID=${SET:-latest}
while (($#)); do
    case $1 in
        --identity|--set|--dir)
            (($# >= 2)) && [[ -n $2 && $2 != --* ]] || bad
            case $1 in --identity) IDENTITY=$2;; --set) SET_ID=$2;; --dir) DIR=$2;; esac
            shift 2;;
        --keep) KEEP=1; shift;;
        --dry-run) DRY=1; shift;;
        --help|-h) usage; exit 0;;
        *) bad;;
    esac
done
[[ -n $IDENTITY ]] || bad
[[ $SET_ID == latest || $SET_ID =~ ^[0-9]{8}T[0-9]{6}Z$ ]] || bad
if ((DRY)); then usage; exit 0; fi
[[ -f $IDENTITY && -r $IDENTITY ]] || bad
[[ -z $DIR || ( ! -e $DIR && ! -L $DIR ) ]] || bad
SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DOCKER=(docker)
OFFSITE=(bash "$SCRIPT_DIR/../db/offsite-restore.sh")
[[ ! ${BURN_IN_DOCKER_CMD+x} ]] || read -r -a DOCKER <<< "$BURN_IN_DOCKER_CMD"
[[ ! ${BURN_IN_OFFSITE_RESTORE_CMD+x} ]] || read -r -a OFFSITE <<< "$BURN_IN_OFFSITE_RESTORE_CMD"
((${#DOCKER[@]} && ${#OFFSITE[@]})) || bad
command -v python3 >/dev/null 2>&1 || bad
RUN_ID=$(date -u +%Y%m%dT%H%M%SZ)-$$-$RANDOM
PREFIX=rpgbi-spot-$RUN_ID
NETWORK=$PREFIX-net
LABEL=org.rpg.burnin.spotcheck=$RUN_ID
RESULT_DIR=${BURN_IN_SPOTCHECK_DIR:-/var/lib/rpg-burn-in}
mkdir -p -- "$RESULT_DIR"
RESULT_DIR=$(cd -- "$RESULT_DIR" && pwd)
RESULT_PATH=$RESULT_DIR/spotcheck-$RUN_ID.json
STARTED=$(date -u +%Y-%m-%dT%H:%M:%SZ)
START_SECONDS=$SECONDS
FETCH_SECONDS=0 RESTORE_SECONDS=0
CHECKS=() OWNED=()
NET_OWNED=0 DIR_OWNED=0
CURRENT=prepare
dock() { "${DOCKER[@]}" "$@"; }
check() { CHECKS+=("$1"$'\t'"$2"$'\t'"$3"); }
finish() {
    local rc=$? cleanup_rc=0 name label finished result
    trap - EXIT
    set +e
    if ((rc)); then check "$CURRENT" FAIL 0; fi
    for name in "${OWNED[@]}"; do
        label=$(dock inspect -f '{{index .Config.Labels "org.rpg.burnin.spotcheck"}}' "$name" 2>/dev/null)
        if [[ $label == "$RUN_ID" ]]; then
            dock rm -f -v "$name" >/dev/null 2>&1 || cleanup_rc=1
        else cleanup_rc=1; fi
    done
    if ((NET_OWNED)); then
        label=$(dock network inspect -f '{{index .Labels "org.rpg.burnin.spotcheck"}}' "$NETWORK" 2>/dev/null)
        if [[ $label == "$RUN_ID" ]]; then
            dock network rm "$NETWORK" >/dev/null 2>&1 || cleanup_rc=1
        else cleanup_rc=1; fi
    fi
    if ((DIR_OWNED && ! KEEP)); then rm -rf -- "$DIR" || cleanup_rc=1; fi
    check cleanup "$([[ $cleanup_rc == 0 ]] && echo PASS || echo FAIL)" "$cleanup_rc"
    ((cleanup_rc == 0)) || rc=1
    result=FAIL; ((rc)) || result=PASS
    finished=$(date -u +%Y-%m-%dT%H:%M:%SZ)
    if ! printf '%s\n' "${CHECKS[@]}" | python3 -c '
import json, os, sys
path, result, run, sid, start, end, total, fetch, restore = sys.argv[1:]
checks = [dict(name=n, result=r, value=int(v)) for n,r,v in
          (line.rstrip("\n").split("\t") for line in sys.stdin if line.strip())]
data = dict(schema="rpg-burn-in-spotcheck/1", result=result, run_id=run,
            set_id=sid, started_at=start, finished_at=end,
            durations=dict(total_seconds=int(total), fetch_seconds=int(fetch),
                           restore_seconds=int(restore)), checks=checks)
with open(path + ".tmp", "x", encoding="utf-8") as f:
    json.dump(data, f, sort_keys=True); f.write("\n")
os.replace(path + ".tmp", path)
' "$RESULT_PATH" "$result" "$RUN_ID" "$SET_ID" "$STARTED" "$finished" \
        "$((SECONDS - START_SECONDS))" "$FETCH_SECONDS" "$RESTORE_SECONDS" 2>/dev/null; then
        printf '%s\n' 'Could not write spot-check result.' >&2
        rc=1
    else printf '%s\n' "$RESULT_PATH"; fi
    exit "$rc"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
if [[ -z $DIR ]]; then DIR=$(mktemp -d); else mkdir -m 700 -- "$DIR"; fi
DIR_OWNED=1
DIR=$(cd -- "$DIR" && pwd)
CURRENT=fetch_verify_decrypt
phase_start=$SECONDS
# Helper output includes bucket URI and restore commands: discard both streams.
"${OFFSITE[@]}" --set "$SET_ID" --identity "$IDENTITY" --dir "$DIR" >/dev/null 2>&1
FETCH_SECONDS=$((SECONDS - phase_start))
resolved=$(sed -n 's/^set_id=//p' "$DIR/manifest.txt")
[[ $resolved =~ ^[0-9]{8}T[0-9]{6}Z$ ]]
[[ $SET_ID == latest || $SET_ID == "$resolved" ]]
SET_ID=$resolved
check fetch_verify_decrypt PASS 1
shopt -s nullglob
meta=("$DIR"/meta-*.dump) game=("$DIR"/gamestate-*.dump) redis=("$DIR"/redis-*.rdb)
[[ ${#meta[@]} == 1 && ${#game[@]} == 1 && ${#redis[@]} == 1 ]]
for file in "${meta[0]}" "${game[0]}" "${redis[0]}"; do [[ -s $file && ! -L $file ]]; done
CURRENT=create_isolated_targets
PG_IMAGE=${BURN_IN_POSTGRES_IMAGE:-${R1_POSTGRES_IMAGE:-postgres:16.4-alpine}}
R_IMAGE=${BURN_IN_REDIS_IMAGE:-${R1_REDIS_IMAGE:-redis:7.4-alpine}}
dock network create --internal --label "$LABEL" "$NETWORK" >/dev/null 2>&1
NET_OWNED=1
phase_start=$SECONDS
for kind in meta game redis; do
    name=$PREFIX-$kind
    if [[ $kind == redis ]]; then
        # Bypass the image entrypoint's privilege drop: docker cp retains the
        # private dump's root-only mode, and this isolated process must read it.
        dock create --name "$name" --network "$NETWORK" --label "$LABEL" --user 0 \
            --entrypoint redis-server --tmpfs /data "$R_IMAGE" \
            --appendonly no --dir /tmp --dbfilename spotcheck.rdb >/dev/null 2>&1
    else
        user=nakama db=nakama; [[ $kind != game ]] || { user=game; db=gamestate; }
        dock create --name "$name" --network "$NETWORK" --label "$LABEL" \
            --tmpfs /var/lib/postgresql/data \
            -e POSTGRES_HOST_AUTH_METHOD=trust -e "POSTGRES_USER=$user" -e "POSTGRES_DB=$db" \
            "$PG_IMAGE" >/dev/null 2>&1
    fi
    OWNED+=("$name")
    # Redis RDB goes to /tmp first: /data is a tmpfs mounted only on start.
    if [[ $kind == redis ]]; then
        dock cp "${redis[0]}" "$name:/tmp/spotcheck.rdb" >/dev/null 2>&1
    fi
    dock start "$name" >/dev/null 2>&1
    CURRENT=${kind}_restore
    if [[ $kind == redis ]]; then
        for ((i=0; i<60; i++)); do
            [[ $(dock exec "$name" redis-cli --raw PING 2>/dev/null) != PONG ]] || break
            sleep 1
        done
        ((i < 60))
        count=$(dock exec "$name" redis-cli --raw DBSIZE 2>/dev/null)
        [[ $count =~ ^[0-9]+$ ]]
        check redis_restore PASS 1
        check redis_dbsize PASS "$count"
    else
        for ((i=0; i<60; i++)); do
            if dock exec "$name" pg_isready -h 127.0.0.1 -U "$user" -d "$db" >/dev/null 2>&1; then break; fi
            sleep 1
        done
        ((i < 60))
        file=${meta[0]}; [[ $kind != game ]] || file=${game[0]}
        dock exec -i "$name" pg_restore -U "$user" -d "$db" --no-owner --no-privileges --exit-on-error < "$file" >/dev/null 2>&1
        check "${kind}_restore" PASS 1
        count=$(dock exec "$name" psql -XAt -v ON_ERROR_STOP=1 -U "$user" -d "$db" \
            -c "SELECT count(*) FROM pg_tables WHERE schemaname='public'" 2>/dev/null)
        [[ $count =~ ^[0-9]+$ && $count -gt 0 ]]
        check "${kind}_tables" PASS "$count"
        tables=(users); [[ $kind != game ]] || tables=(player_states schema_migrations)
        for table in "${tables[@]}"; do
            count=$(dock exec "$name" psql -XAt -v ON_ERROR_STOP=1 -U "$user" -d "$db" \
                -c "SELECT count(*) FROM public.$table" 2>/dev/null)
            [[ $count =~ ^[0-9]+$ ]]
            check "${kind}_${table}_rows" PASS "$count"
        done
    fi
done
RESTORE_SECONDS=$((SECONDS - phase_start))
CURRENT=complete
