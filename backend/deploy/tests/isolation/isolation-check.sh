#!/usr/bin/env bash
# Static cross-tenant isolation check. Compares two tenant env files (as written
# by tenant/provision-tenant.sh) and the compose file they run, and reports every
# place where tenant A and tenant B share something they must not share.
#
#   isolation-check.sh <tenantA.env> <tenantB.env>
#       [--compose-config <a.json> <b.json>] [--compose-file <path>]
#
# --compose-config takes the output of `docker compose ... config --format json`
# for each tenant and compares the fully resolved names and bind sources.
# --compose-file defaults to backend/deploy/docker-compose.yml.
#
# Output: one 'PASS <check>' line per clean check, one 'FAIL <check>: <detail>'
# line per clash, 'WARN known-gap <bind>' for documented gaps, 'INFO ...' notes.
# Details name KEYS, never secret values.
# Exit: 0 no FAIL, 1 at least one FAIL, 2 usage error or unreadable input.
#
# The env files are parsed as KEY=VALUE text and never sourced; the last active
# assignment of a key wins (commented lines are ignored), like provision-tenant.sh.
# The check reads files only. It never calls docker.
set -uo pipefail

HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)

# Copied from tenant/lib.sh (PORT_KEYS); that file is not sourced on purpose.
PORT_KEYS=(GATEWAY_CONTAINER_PORT GATEWAY_METRICS_PORT GAMESERVER_CONTAINER_PORT GAMESERVER_METRICS_PORT POSTGRES_PORT POSTGRES_GAME_PORT REDIS_PORT NAKAMA_GRPC_PORT NAKAMA_HTTP_PORT NAKAMA_CONSOLE_PORT NAKAMA_METRICS_PORT GRAFANA_PORT PROMETHEUS_PORT OTLP_GRPC_PORT OTLP_HTTP_PORT LOKI_PORT MINIO_PORT MINIO_CONSOLE_PORT)
SECRET_KEYS=(POSTGRES_PASSWORD POSTGRES_GAME_PASSWORD POSTGRES_GAME_APP_PASSWORD REDIS_PASSWORD JWT_SECRET JOIN_TOKEN_SECRET NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY GRAFANA_ADMIN_PASSWORD TRANSPORT_KEY)
MINIO_SECRET_RE='^MINIO_[A-Z0-9_]*(USER|PASSWORD|ACCESS_KEY|SECRET_KEY|TOKEN|CREDENTIALS?)$'

usage() {
    cat <<'USAGE'
Usage: isolation-check.sh <tenantA.env> <tenantB.env> [--compose-config <a.json> <b.json>] [--compose-file <path>]
  Static cross-tenant isolation check. Exit 0 = no clash, 1 = clash found, 2 = usage error.
USAGE
}
usage_error() {
    printf 'isolation-check: %s\n' "$1" >&2
    usage >&2
    exit 2
}

ENV_FILE_A='' ENV_FILE_B='' CFG_A='' CFG_B=''
COMPOSE_FILE=$DEPLOY/docker-compose.yml
positional=()
while (( $# )); do
    case $1 in
        -h|--help) usage; exit 0 ;;
        --compose-config)
            (( $# >= 3 )) || usage_error '--compose-config needs two files'
            CFG_A=$2 CFG_B=$3
            shift 3 ;;
        --compose-file)
            (( $# >= 2 )) || usage_error '--compose-file needs a path'
            COMPOSE_FILE=$2
            shift 2 ;;
        -*) usage_error "unknown option: $1" ;;
        *) positional+=("$1"); shift ;;
    esac
done
(( ${#positional[@]} == 2 )) || usage_error 'need exactly two env files'
ENV_FILE_A=${positional[0]} ENV_FILE_B=${positional[1]}
for f in "$ENV_FILE_A" "$ENV_FILE_B" "$COMPOSE_FILE" ${CFG_A:+"$CFG_A" "$CFG_B"}; do
    [[ -f $f && -r $f ]] || { printf 'isolation-check: cannot read: %s\n' "$f" >&2; exit 2; }
done

# ---------------------------------------------------------------- env parsing
declare -A ENV_A=() ENV_B=()
parse_env() {
    local file=$1 line key val
    local -n out=$2
    local re_dq='^"(.*)"[[:space:]]*$' re_sq="^'(.*)'[[:space:]]*\$" re_cm='^(.*[^[:space:]])[[:space:]]+#.*$'
    while IFS= read -r line || [[ -n $line ]]; do
        line=${line%$'\r'}
        if [[ $line =~ ^[[:space:]]*([A-Z0-9_]+)=(.*)$ ]]; then
            key=${BASH_REMATCH[1]} val=${BASH_REMATCH[2]}
            if [[ $val =~ $re_dq ]]; then val=${BASH_REMATCH[1]}
            elif [[ $val =~ $re_sq ]]; then val=${BASH_REMATCH[1]}
            elif [[ $val =~ $re_cm ]]; then val=${BASH_REMATCH[1]}
            else val=${val%"${val##*[![:space:]]}"}
            fi
            out[$key]=$val
        fi
    done < "$file"
}
parse_env "$ENV_FILE_A" ENV_A
parse_env "$ENV_FILE_B" ENV_B

envv() { local -n e=ENV_$1; printf '%s' "${e[$2]-}"; }
envhas() { local -n e=ENV_$1; [[ -n ${e[$2]+x} ]]; }

# --------------------------------------------------------------- result lines
FAILS=0 WARNS=0 CHECK_FAILED=0
begin() { CHECK_FAILED=0; }
fail() { printf 'FAIL %s: %s\n' "$1" "$2"; FAILS=$((FAILS+1)); CHECK_FAILED=1; }
warn() { printf 'WARN %s\n' "$1"; WARNS=$((WARNS+1)); }
info() { printf 'INFO %s\n' "$1"; }
end_check() { [[ $CHECK_FAILED == 1 ]] || printf 'PASS %s\n' "$1"; }

valid_port() { [[ $1 =~ ^[0-9]{1,5}$ ]] && (( 10#$1 >= 1 && 10#$1 <= 65535 )); }
hash_of() { printf '%s' "$1" | sha256sum | cut -d' ' -f1; }
is_placeholder() { [[ $1 == '<random>' || $1 == '<reused>' || $1 == *'<random>'* || $1 == *'<reused>'* ]]; }

# map_add <mapname> <key> <label>: append label to the space-joined list at key.
declare -A PORTS_A=() PORTS_B=() DBEP_A=() DBEP_B=() SEC_A=() SEC_B=() RED_A=() RED_B=()
map_add() { local -n m=$1; m[$2]="${m[$2]:+${m[$2]} }$3"; }

# cross_report <check> <mapA> <mapB> <what> <sortflag>: one FAIL per shared key.
# <what> is a label for the shared key; pass '' for secrets so no value is printed.
cross_report() {
    local check=$1 sortflag=${5:--n} what=${4:-}
    local -n ma=$2 mb=$3
    local p ka kb
    while IFS= read -r p; do
        [[ -n $p && -n ${mb[$p]+x} ]] || continue
        for ka in ${ma[$p]}; do
            for kb in ${mb[$p]}; do
                if [[ -n $what ]]; then fail "$check" "A.$ka == B.$kb ($what $p)"; else fail "$check" "A.$ka == B.$kb"; fi
            done
        done
    done < <(printf '%s\n' "${!ma[@]}" | LC_ALL=C sort "$sortflag")
}

# ------------------------------------------------------------- compose parsing
# One awk pass over the compose file. Comments are dropped, structure is read from
# indentation (service level and attribute level are detected, so 2- and 4-space
# files both work). Block lists under profiles: and volumes: must indent their
# items beyond the attribute; indentless lists are not supported. An indentless
# realtime profile entry is missed, so that service is skipped; use resolved
# --compose-config JSON for compose files with this YAML layout.
# Records (tab separated):
#   CN <container_name>   HOSTNS <svc> <key>   BIND <svc> <src> <ro|rw>
#   NETFLAG|VOLFLAG <name> <reason>
read -r -d '' COMPOSE_AWK <<'AWK' || true
function indent_of(s) { match(s, /^ */); return RLENGTH }
function unq(v) {
    sub(/^[[:space:]]+/, "", v); sub(/[[:space:]]+$/, "", v)
    if (v ~ /^".*"$/ || v ~ /^'.*'$/) v = substr(v, 2, length(v) - 2)
    return v
}
# Tenants start only the realtime profile. Buffer service records because a
# profiles attribute can appear after the dangerous setting or bind it gates.
function service_record(s) { records = records s "\n" }
function flush_service() {
    flush_long()
    if (!profiled || active_profile) printf "%s", records
    records = ""; profiled = 0; active_profile = 0; in_profiles = 0
}
function profile_value(s,    n,a,i) {
    gsub(/[\[\],"\047]/, " ", s)
    n = split(s, a, /[[:space:]]+/)
    for (i=1; i<=n; i++) if (a[i] == "realtime") active_profile = 1
}
function emit_bind(src, mode) { service_record("BIND\t" svc "\t" src "\t" mode) }
function flush_long() {
    if (lactive && ltype == "bind" && lsrc != "") emit_bind(lsrc, lro)
    lactive = 0; ltype = ""; lsrc = ""; lro = "rw"
}
function long_kv(s,   k, v) {
    k = s; sub(/:.*$/, "", k)
    v = s; sub(/^[a-z_]+:[[:space:]]*/, "", v); v = unq(v)
    if (k == "type") ltype = v
    else if (k == "source") lsrc = v
    else if (k == "read_only" && v == "true") lro = "ro"
}
function flag(ent, key, val) {
    val = unq(val)
    if (key == "name" && val !~ /COMPOSE_PROJECT_NAME|COMPOSE_NAME_PREFIX/)
        printf "%sFLAG\t%s\texplicit top-level name (shared across projects)\n", (top == "networks" ? "NET" : "VOL"), ent
    if (key == "external" && val != "false")
        printf "%sFLAG\t%s\texternal (shared across projects)\n", (top == "networks" ? "NET" : "VOL"), ent
}
{
    line = $0; sub(/\r$/, "", line)
    if (line ~ /^[[:space:]]*(#.*)?$/) next
    ind = indent_of(line)
    c = substr(line, ind + 1); sub(/[[:space:]]+#.*$/, "", c)
    if (ind == 0) {
        flush_service(); in_vol = 0; svc = ""; ent = ""
        top = ""
        if (c ~ /^services:/) top = "services"
        else if (c ~ /^networks:/) top = "networks"
        else if (c ~ /^volumes:/) top = "volumes"
        svc_ind = -1; attr_ind = -1; ent_ind = -1; child_ind = -1
        next
    }
    if (top == "services") {
        if (svc_ind < 0) svc_ind = ind
        if (ind == svc_ind) { flush_service(); in_vol = 0; svc = c; sub(/:.*$/, "", svc); next }
        if (attr_ind < 0 && ind > svc_ind) attr_ind = ind
        if (ind == attr_ind) {
            flush_long()
            in_profiles = (c ~ /^profiles:[[:space:]]*$/)
            if (c ~ /^profiles:/) {
                v = c; sub(/^profiles:[[:space:]]*/, "", v)
                if (v != "[]") { profiled = 1; profile_value(v) }
            }
            in_vol = (c ~ /^volumes:[[:space:]]*$/)
            if (c ~ /^container_name:/) { v = c; sub(/^container_name:[[:space:]]*/, "", v); service_record("CN\t" unq(v)) }
            if (c ~ /^(network_mode|pid|ipc):/) {
                k = c; sub(/:.*$/, "", k)
                v = c; sub(/^[a-z_]+:[[:space:]]*/, "", v)
                if (unq(v) == "host") service_record("HOSTNS\t" svc "\t" k)
            }
            next
        }
        if (in_profiles && ind > attr_ind) { v = c; sub(/^-[[:space:]]*/, "", v); profile_value(v); next }
        if (in_vol && ind > attr_ind) {
            if (c ~ /^- /) {
                flush_long()
                item = c; sub(/^-[[:space:]]+/, "", item)
                if (item ~ /^[a-z_]+:([[:space:]]|$)/) { lactive = 1; long_kv(item); next }
                item = unq(item)
                if (item == "") next
                if (item ~ /^\$\{/) {
                    i = index(item, "}"); if (i == 0) next
                    src = substr(item, 1, i); rest = substr(item, i + 1)
                    if (rest !~ /^:/) next
                    rest = substr(rest, 2)
                } else {
                    i = index(item, ":"); if (i == 0) next
                    src = substr(item, 1, i - 1); rest = substr(item, i + 1)
                }
                j = index(rest, ":"); opts = (j ? substr(rest, j + 1) : "")
                mode = "rw"; n = split(opts, parts, ",")
                for (p = 1; p <= n; p++) if (parts[p] == "ro") mode = "ro"
                if (src ~ /^(\/|\.\/|\.\.\/|~|\$)/ || src == "." || src == "..") emit_bind(src, mode)
            } else if (lactive) long_kv(c)
            next
        }
        next
    }
    if (top == "networks" || top == "volumes") {
        if (ent_ind < 0) ent_ind = ind
        if (ind == ent_ind) {
            ent = c; sub(/:.*$/, "", ent); child_ind = -1
            rest = c; sub(/^[^:]*:[[:space:]]*/, "", rest)
            if (rest ~ /external:[[:space:]]*(true|\{)/) flag(ent, "external", "true")
            if (rest ~ /name:/ && rest !~ /COMPOSE_PROJECT_NAME|COMPOSE_NAME_PREFIX/) flag(ent, "name", "x")
            next
        }
        if (ind > ent_ind) {
            if (child_ind < 0) child_ind = ind
            if (ind == child_ind && c ~ /^(name|external):/) {
                k = c; sub(/:.*$/, "", k)
                v = c; sub(/^[a-z_]+:[[:space:]]*/, "", v)
                flag(ent, k, v)
            }
        }
    }
}
END { flush_service() }
AWK

COMPOSE_RECORDS=$(awk "$COMPOSE_AWK" "$COMPOSE_FILE") || { printf 'isolation-check: cannot parse compose file: %s\n' "$COMPOSE_FILE" >&2; exit 2; }
CN_TPL=() HOSTNS=() BINDS=() NETFLAGS=() VOLFLAGS=()
while IFS=$'\t' read -r kind f1 f2 f3 || [[ -n ${kind:-} ]]; do
    case ${kind:-} in
        CN) CN_TPL+=("$f1") ;;
        HOSTNS) HOSTNS+=("$f1:$f2") ;;
        BIND) BINDS+=("$f1"$'\t'"$f2"$'\t'"$f3") ;;
        NETFLAG) NETFLAGS+=("$f1 ($f2)") ;;
        VOLFLAG) VOLFLAGS+=("$f1 ($f2)") ;;
    esac
done <<< "$COMPOSE_RECORDS"

resolve_cn() {
    local tpl=$1 prefix=${2:-rpg}
    [[ -n $prefix ]] || prefix=rpg
    tpl=${tpl//'${COMPOSE_NAME_PREFIX:-rpg}'/"$prefix"}
    tpl=${tpl//'${COMPOSE_NAME_PREFIX}'/"$prefix"}
    tpl=${tpl//'$COMPOSE_NAME_PREFIX'/"$prefix"}
    printf '%s' "$tpl"
}

# ----------------------------------------------------------------- the checks
check_project() {
    begin
    local t v
    for t in A B; do
        [[ -n $(envv "$t" COMPOSE_PROJECT_NAME) ]] || fail project "$t.COMPOSE_PROJECT_NAME empty or missing"
    done
    if [[ -n $(envv A COMPOSE_PROJECT_NAME) && $(envv A COMPOSE_PROJECT_NAME) == "$(envv B COMPOSE_PROJECT_NAME)" ]]; then
        fail project 'A.COMPOSE_PROJECT_NAME == B.COMPOSE_PROJECT_NAME'
    fi
    end_check project
}

check_prefix() {
    begin
    local t tpl na nb
    for t in A B; do
        [[ -n $(envv "$t" COMPOSE_NAME_PREFIX) ]] || fail prefix "$t.COMPOSE_NAME_PREFIX empty or missing (the compose default 'rpg' is shared)"
    done
    if [[ -n $(envv A COMPOSE_NAME_PREFIX) && $(envv A COMPOSE_NAME_PREFIX) == "$(envv B COMPOSE_NAME_PREFIX)" ]]; then
        fail prefix 'A.COMPOSE_NAME_PREFIX == B.COMPOSE_NAME_PREFIX'
    fi
    for tpl in "${CN_TPL[@]}"; do
        if [[ $(resolve_cn "$tpl" x1) == "$(resolve_cn "$tpl" x2)" ]]; then
            fail prefix "container_name '$tpl' does not use COMPOSE_NAME_PREFIX, so every tenant gets the same name"
            continue
        fi
        na=$(resolve_cn "$tpl" "$(envv A COMPOSE_NAME_PREFIX)")
        nb=$(resolve_cn "$tpl" "$(envv B COMPOSE_NAME_PREFIX)")
        [[ $na != "$nb" ]] || fail prefix "container name $na is used by A and B"
    done
    end_check prefix
}

check_ports() {
    begin
    local t k v p pub
    for t in A B; do
        for k in "${PORT_KEYS[@]}"; do
            v=$(envv "$t" "$k")
            if valid_port "$v"; then
                map_add PORTS_$t "$((10#$v))" "$k"
            else
                fail ports "$t.$k missing or not a port number (the compose default would apply)"
            fi
        done
        # Duplicates inside one tenant (only the 18 PORT keys; GAMESERVER_PUBLIC_ADDR
        # legitimately repeats GAMESERVER_CONTAINER_PORT).
        local -n pm=PORTS_$t
        while IFS= read -r p; do
            [[ -n $p && ${pm[$p]} == *' '* ]] || continue
            fail ports "$t.${pm[$p]// / == $t.} (port $p)"
        done < <(printf '%s\n' "${!pm[@]}" | sort -n)
        unset -n pm
        v=$(envv "$t" GAMESERVER_PUBLIC_ADDR)
        if [[ -n $v ]]; then
            if [[ $v =~ :([0-9]{1,5})$ ]]; then pub=${BASH_REMATCH[1]}; else pub=''; fi
            if valid_port "$pub"; then
                map_add PORTS_$t "$((10#$pub))" GAMESERVER_PUBLIC_ADDR
            else
                fail ports "$t.GAMESERVER_PUBLIC_ADDR has no port"
            fi
        fi
    done
    cross_report ports PORTS_A PORTS_B port -n
    end_check ports
}

check_db() {
    begin
    local t k v url pub
    for t in A B; do
        for k in POSTGRES_PORT POSTGRES_GAME_PORT; do
            v=$(envv "$t" "$k")
            if valid_port "$v"; then map_add DBEP_$t "$((10#$v))" "$k"; else fail db "$t.$k missing or not a port number"; fi
        done
        url=$(envv "$t" GAME_DB_URL)
        if [[ -n $url ]]; then
            if [[ ${url##*@} =~ ^[^/:?]*:([0-9]+) ]]; then pub=${BASH_REMATCH[1]}; else pub=''; fi
            if valid_port "$pub"; then
                map_add DBEP_$t "$((10#$pub))" GAME_DB_URL
            else
                fail db "$t.GAME_DB_URL has no host port"
            fi
        fi
    done
    cross_report db DBEP_A DBEP_B 'host port' -n
    if [[ -n $(envv A COMPOSE_PROJECT_NAME) && $(envv A COMPOSE_PROJECT_NAME) == "$(envv B COMPOSE_PROJECT_NAME)" ]]; then
        fail db 'A.COMPOSE_PROJECT_NAME == B.COMPOSE_PROJECT_NAME (both postgres data volumes are per project, so these are the same instances)'
    fi
    local name def va vb
    for k in POSTGRES_DB:nakama POSTGRES_GAME_DB:gamestate; do
        name=${k%%:*} def=${k##*:}
        va=$(envv A "$name"); vb=$(envv B "$name")
        [[ $CHECK_FAILED == 1 || ${va:-$def} != "${vb:-$def}" ]] || info "db: $name has the same name in A and B, in distinct instances"
    done
    end_check db
}

check_credentials() {
    begin
    local t k v keys
    for t in A B; do
        local -n em=ENV_$t
        keys=("${SECRET_KEYS[@]}")
        for k in "${!em[@]}"; do
            [[ $k =~ $MINIO_SECRET_RE ]] && keys+=("$k")
        done
        for k in "${keys[@]}"; do
            v=${em[$k]-}
            if [[ -z $v ]]; then
                # Core keys must be present; a MINIO key is only checked when present.
                if [[ -n ${em[$k]+x} || ! $k =~ $MINIO_SECRET_RE ]]; then fail credentials "$t.$k empty or missing"; fi
            elif is_placeholder "$v"; then
                fail credentials "$t.$k is a placeholder, not a generated secret"
            else
                map_add SEC_$t "$(hash_of "$v")" "$k"
            fi
        done
        unset -n em
    done
    cross_report credentials SEC_A SEC_B '' -n
    end_check credentials
}

check_redis() {
    begin
    local t v
    for t in A B; do
        v=$(envv "$t" REDIS_PORT)
        valid_port "$v" || fail redis "$t.REDIS_PORT missing or not a port number"
        v=$(envv "$t" REDIS_PASSWORD)
        if [[ -z $v ]]; then fail redis "$t.REDIS_PASSWORD empty or missing (Redis would run without auth)"
        elif is_placeholder "$v"; then fail redis "$t.REDIS_PASSWORD is a placeholder"
        else map_add RED_$t "$(hash_of "$v")" REDIS_PASSWORD
        fi
    done
    if valid_port "$(envv A REDIS_PORT)" && valid_port "$(envv B REDIS_PORT)" && (( 10#$(envv A REDIS_PORT) == 10#$(envv B REDIS_PORT) )); then
        fail redis 'A.REDIS_PORT == B.REDIS_PORT'
    fi
    cross_report redis RED_A RED_B '' -n
    end_check redis
}

# Host paths resolve against the compose project directory, not the env file.
# realpath -m normalises missing paths too, and follows existing symlinks.
# Only public certificate bytes are read; private keys are never opened.
tls_record() { local -n entries=$1; entries[$2]=$3; }
tls_add() { # map path label directory|file
    local map=$1 path=$2 label=$3 kind=$4 cert normal
    [[ -n $path ]] || return 0
    [[ $path == /* ]] || path=$DEPLOY/$path
    if [[ $kind == directory ]]; then
        normal=$(realpath -m -- "$path") || return 1
        tls_record "$map" "dir:$normal" "$label"
        cert=$path/tls.crt
    else
        cert=$path
    fi
    normal=$(realpath -m -- "$cert") || return 1
    tls_record "$map" "cert:$normal" "$label"
    if [[ -f $cert ]]; then
        tls_record "$map" "inode:$(stat -Lc '%d:%i' -- "$cert")" "$label"
        if [[ -r $cert ]]; then
            tls_record "$map" "sha256:$(sha256sum < "$cert" | cut -d' ' -f1)" "$label"
        fi
    fi
}

check_tls() {
    begin
    local t path
    local -A tls_a=() tls_b=()
    for t in A B; do
        path=$(envv "$t" TLS_DIR)
        tls_add "tls_${t,,}" "$path" TLS_DIR directory || fail tls "$t.TLS_DIR cannot be normalised"
    done
    cross_report tls tls_a tls_b '' -d
    end_check tls
}

check_networks_volumes() {
    begin
    local x
    for x in "${NETFLAGS[@]}"; do fail networks-volumes "network $x"; done
    for x in "${VOLFLAGS[@]}"; do fail networks-volumes "volume $x"; done
    end_check networks-volumes
}

check_host_namespaces() {
    begin
    local x
    for x in "${HOSTNS[@]}"; do fail host-namespaces "service ${x%%:*} sets ${x##*:}: host"; done
    end_check host-namespaces
}

check_binds() {
    begin
    local entry svc src mode
    for entry in "${BINDS[@]}"; do
        IFS=$'\t' read -r svc src mode <<< "$entry"
        if [[ $src == ./* || $src == ../* || $src == . || $src == .. ]]; then
            if [[ $mode == rw ]]; then
                warn "known-gap $src (writable repo-relative bind in service $svc; every project started from the same compose directory shares it)"
            fi
        elif [[ $mode == ro ]]; then
            warn "known-gap $src (read-only host bind in service $svc)"
        else
            fail bind-mounts "$src is a writable host bind in service $svc"
        fi
    done
    end_check bind-mounts
}

# -------------------------------------------------------- compose config JSON
json_tool() {
    case ${ISOLATION_JSON_TOOL:-auto} in
        none) return 1 ;;
        jq) command -v jq > /dev/null 2>&1 && { printf jq; return 0; }; return 1 ;;
        python3) python3 -I -c 'import json' > /dev/null 2>&1 && { printf python3; return 0; }; return 1 ;;
    esac
    if command -v jq > /dev/null 2>&1; then printf jq; return 0; fi
    if command -v python3 > /dev/null 2>&1 && python3 -I -c 'import json' > /dev/null 2>&1; then printf python3; return 0; fi
    return 1
}

read -r -d '' JQ_PROG <<'JQ' || true
(.name // "" | "project\t" + .),
(.services // {} | to_entries[] | .key as $s | .value |
    (select(.container_name != null) | "container\t" + .container_name),
    (select(.network_mode == "host") | "hostns\t" + $s + ":network_mode"),
    (select(.pid == "host") | "hostns\t" + $s + ":pid"),
    (select(.ipc == "host") | "hostns\t" + $s + ":ipc"),
    ((.volumes // [])[] | select(.type == "bind") |
        ((if .read_only == true then "bindro\t" else "bindrw\t" end) + .source),
        (if (.target == "/nakama/tls" or .target == "/etc/gateway/tls") then "tlsdir\t" + .source
         elif (.target == "/nakama/tls/tls.crt" or .target == "/etc/gateway/tls/tls.crt") then "tlscert\t" + .source
         else empty end))),
(.networks // {} | to_entries[] | "network\t" + (.value.name // .key)),
(.volumes // {} | to_entries[] | "volume\t" + (.value.name // .key))
JQ

read -r -d '' PY_PROG <<'PY' || true
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
print("project\t" + (d.get("name") or ""))
for s, v in (d.get("services") or {}).items():
    if v.get("container_name") is not None: print("container\t" + v["container_name"])
    for k in ("network_mode", "pid", "ipc"):
        if v.get(k) == "host": print("hostns\t%s:%s" % (s, k))
    for m in v.get("volumes") or []:
        if isinstance(m, dict) and m.get("type") == "bind":
            print(("bindro\t" if m.get("read_only") is True else "bindrw\t") + m.get("source", ""))
            if m.get("target") in ("/nakama/tls", "/etc/gateway/tls"):
                print("tlsdir\t" + m.get("source", ""))
            elif m.get("target") in ("/nakama/tls/tls.crt", "/etc/gateway/tls/tls.crt"):
                print("tlscert\t" + m.get("source", ""))
for kind, key in (("network", "networks"), ("volume", "volumes")):
    for n, v in (d.get(key) or {}).items():
        print(kind + "\t" + ((v or {}).get("name") or n))
PY

cfg_extract() { # file tool
    if [[ $2 == jq ]]; then jq -r "$JQ_PROG" "$1"; else python3 -I -c "$PY_PROG" "$1"; fi | tr -d '\r'
}

declare -A SEEN_A=() SEEN_B=()
seen_add() { local -n s=SEEN_$1; s[$2]=1; }

check_compose_config() {
    begin
    local tool kind val t key rec_a rec_b
    local -A cfg_tls_a=() cfg_tls_b=()
    if ! tool=$(json_tool); then
        printf 'SKIP compose-config: no json tool\n'
        return 0
    fi
    if ! rec_a=$(cfg_extract "$CFG_A" "$tool"); then
        fail compose-config "cannot parse $CFG_A as compose config JSON"; end_check compose-config; return 0
    fi
    if ! rec_b=$(cfg_extract "$CFG_B" "$tool"); then
        fail compose-config "cannot parse $CFG_B as compose config JSON"; end_check compose-config; return 0
    fi
    for t in A B; do
        while IFS=$'\t' read -r kind val; do
            [[ -n $kind ]] || continue
            case $kind in
                hostns) fail compose-config "$t: service ${val%%:*} sets ${val##*:}: host" ;;
                tlsdir|tlscert)
                    local tls_kind=file
                    [[ $kind != tlsdir ]] || tls_kind=directory
                    tls_add "cfg_tls_${t,,}" "$val" TLS_mount "$tls_kind" || fail compose-config "$t: TLS bind source cannot be normalised" ;;
                bindro) ;;
                *)
                    if [[ $kind == project && -z $val ]]; then fail compose-config "$t: resolved config has no project name"; continue; fi
                    seen_add "$t" "$kind $val" ;;
            esac
        done <<< "$([[ $t == A ]] && printf '%s' "$rec_a" || printf '%s' "$rec_b")"
    done
    while IFS= read -r key; do
        [[ -n $key && -n ${SEEN_B[$key]+x} ]] || continue
        case ${key%% *} in
            project) fail compose-config "project name '${key#* }' is used by A and B" ;;
            container) fail compose-config "container name '${key#* }' is used by A and B" ;;
            network) fail compose-config "network '${key#* }' is used by A and B" ;;
            volume) fail compose-config "volume '${key#* }' is used by A and B" ;;
            bindrw) fail compose-config "writable bind source '${key#* }' is used by A and B" ;;
        esac
    done < <(printf '%s\n' "${!SEEN_A[@]}" | LC_ALL=C sort)
    cross_report compose-config cfg_tls_a cfg_tls_b '' -d
    end_check compose-config
}

check_project
check_prefix
check_ports
check_db
check_credentials
check_redis
check_tls
check_networks_volumes
check_host_namespaces
check_binds
if [[ -n $CFG_A ]]; then check_compose_config; fi

if (( FAILS > 0 )); then
    printf 'RESULT: FAIL (%d failures, %d known-gap warnings)\n' "$FAILS" "$WARNS"
    exit 1
fi
printf 'RESULT: PASS (0 failures, %d known-gap warnings)\n' "$WARNS"
exit 0
