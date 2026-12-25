#!/usr/bin/env bash
# Offline contract tests for tenant/tenant-secret-entrypoint.sh with old mounts.
#
# A tenant container created before the analytics mounts (REDIS_PASSWORD and
# ANALYTICS_PLAYER_KEY for nakama, ANALYTICS_PLAYER_KEY for gameserver-dotnet)
# keeps its old mounts across a plain stop/start while the bind-mounted
# entrypoint is already new. The entrypoint must then start with analytics
# disabled and one warning, and must stay fail-closed for everything else.
# Self-contained: every path lives under mktemp; fake nakama and ./GameServer
# binaries record their argv and environment.
set -uo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd -- "$HERE/../.." && pwd)
ENTRY=$DEPLOY/tenant/tenant-secret-entrypoint.sh
WORK=$(mktemp -d) || exit 1
trap 'rm -rf -- "$WORK"' EXIT

PASS=0
FAIL=0
SKIP=0
ok() { PASS=$((PASS + 1)); printf 'ok   %s\n' "$1"; }
bad() { FAIL=$((FAIL + 1)); printf 'FAIL %s\n' "$1"; [[ -z ${2:-} ]] || printf '     %s\n' "$2"; }
skip() { SKIP=$((SKIP + 1)); printf 'skip %s (%s)\n' "$1" "$2"; }

# Distinct secret values so a leak into stderr is detectable by substring.
declare -A VALUE=(
    [POSTGRES_PASSWORD]=pgpass-7f3a1c
    [JWT_SECRET]=jwtsecret-9b2d4e
    [NAKAMA_CONSOLE_PASSWORD]=console-5c8e0a
    [NAKAMA_SERVER_KEY]=serverkey-1d6f3b
    [NAKAMA_HTTP_KEY]=httpkey-4a9c2e
    [REDIS_PASSWORD]=redispass-8e1b7d
    [ANALYTICS_PLAYER_KEY]=playerkey-3f5a9c
    [JOIN_TOKEN_SECRET]=jointoken-6d2e8b
    [TRANSPORT_KEY]=transport-0c4f7a
    [GAME_DB_URL]=postgres://gs:dbpw-2b8d5f@postgres/game
)
NAKAMA_KEYS=(POSTGRES_PASSWORD JWT_SECRET NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY REDIS_PASSWORD ANALYTICS_PLAYER_KEY)
GAME_KEYS=(JOIN_TOKEN_SECRET REDIS_PASSWORD NAKAMA_HTTP_KEY TRANSPORT_KEY GAME_DB_URL ANALYTICS_PLAYER_KEY)

BIN=$WORK/bin
mkdir -p "$BIN" || exit 1
# Fake nakama: append one line per call, "<n>: <argv...>", plus the environment
# it was started with, to the file named by FAKE_LOG.
cat > "$BIN/nakama" <<'FAKE'
#!/bin/sh
{
    printf 'ARGV'
    for a in "$@"; do printf ' [%s]' "$a"; done
    printf '\n'
} >> "$FAKE_LOG"
exit 0
FAKE
# Fake GameServer: record argv and the analytics variable (set or unset).
cat > "$BIN/GameServer" <<'FAKE'
#!/bin/sh
{
    printf 'ARGV'
    for a in "$@"; do printf ' [%s]' "$a"; done
    printf '\n'
    if [ "${ANALYTICS_PLAYER_KEY+set}" = set ]; then printf 'ANALYTICS_PLAYER_KEY=set\n'; else printf 'ANALYTICS_PLAYER_KEY=unset\n'; fi
} >> "$FAKE_LOG"
exit 0
FAKE
chmod +x "$BIN/nakama" "$BIN/GameServer" || exit 1

CASE=0
SECRETS=
RUNDIR=
# fixture <keys...>: fresh secrets dir with exactly the named files, and a run
# directory holding ./GameServer.
fixture() {
    CASE=$((CASE + 1))
    SECRETS=$WORK/c$CASE/secrets
    RUNDIR=$WORK/c$CASE/run
    mkdir -p "$SECRETS" "$RUNDIR" || return 1
    cp "$BIN/GameServer" "$RUNDIR/GameServer" || return 1
    local key
    for key in "$@"; do printf '%s' "${VALUE[$key]}" > "$SECRETS/$key"; done
}
# run_entry <wrapper> [VAR=value...]: run the entrypoint in a scrubbed
# environment; sets RC, OUT (stdout), ERR (stderr), LOG (fake-binary record).
RC=0 OUT='' ERR='' LOG=''
run_entry() {
    local wrapper=$1 arg
    local -a envs=() args=()
    shift
    # NAME=value words go to the environment, everything else to the entrypoint.
    for arg in "$@"; do
        if [[ $arg =~ ^[A-Z_]+= ]]; then envs+=("$arg"); else args+=("$arg"); fi
    done
    : > "$WORK/c$CASE/log"
    (cd "$RUNDIR" && env -i PATH="$PATH" ${SYSTEMROOT:+SYSTEMROOT="$SYSTEMROOT"} \
        TENANT_SECRET_WRAPPER="$wrapper" TENANT_SECRET_DIR="$SECRETS" \
        TENANT_NAKAMA_BIN="$BIN/nakama" FAKE_LOG="$WORK/c$CASE/log" ${envs[@]+"${envs[@]}"} \
        sh "$ENTRY" ${args[@]+"${args[@]}"} > "$WORK/c$CASE/out" 2> "$WORK/c$CASE/err")
    RC=$?
    OUT=$(cat "$WORK/c$CASE/out")
    ERR=$(cat "$WORK/c$CASE/err")
    LOG=$(cat "$WORK/c$CASE/log")
}
check() { # check <name> <condition-result>
    if [[ $2 == 0 ]]; then ok "$1"; else bad "$1" "${3:-}"; fi
}
has() { [[ $1 == *"$2"* ]]; }
warnings() { printf '%s\n' "$ERR" | grep -c 'WARNING' || true; }
# No secret value may appear in stderr, stdout or the warning.
no_leak() {
    local key
    for key in "${!VALUE[@]}"; do
        if has "$ERR" "${VALUE[$key]}" || has "$OUT" "${VALUE[$key]}"; then
            printf '    secret leaked: %s\n' "$key"
            return 1
        fi
    done
}
count_calls() { printf '%s\n' "$LOG" | grep -c '^ARGV' || true; }
# Flags of the last (exec) nakama call, i.e. the server start, not migrate up.
server_call() { printf '%s\n' "$LOG" | grep '^ARGV' | tail -n 1; }

ANALYTICS_ENV=(REDIS_ADDR=redis:6379 ANALYTICS_STREAM_MAXLEN=1000)

# --- nakama -----------------------------------------------------------------
fixture "${NAKAMA_KEYS[@]}"
run_entry nakama "${ANALYTICS_ENV[@]}"
call=$(server_call)
check 'nakama full mounts: exits 0' "$RC" "rc=$RC err=$ERR"
check 'nakama full mounts: two calls (migrate up, server)' "$([[ $(count_calls) == 2 ]]; echo $?)"
check 'nakama full mounts: no warning' "$([[ $(warnings) == 0 && -z $ERR ]]; echo $?)" "err=$ERR"
check 'nakama full mounts: analytics flags passed' "$(has "$call" '[--runtime.env] [REDIS_ADDR=redis:6379]' &&
    has "$call" "[REDIS_PASSWORD=${VALUE[REDIS_PASSWORD]}]" &&
    has "$call" "[ANALYTICS_PLAYER_KEY=${VALUE[ANALYTICS_PLAYER_KEY]}]" &&
    has "$call" '[ANALYTICS_STREAM_MAXLEN=1000]'; echo $?)" "call=$call"
check 'nakama full mounts: core flags passed' "$(has "$call" '[--name] [rpg-nakama-local]' &&
    has "$call" "[--session.encryption_key] [${VALUE[JWT_SECRET]}]"; echo $?)" "call=$call"

# Both analytics files absent: an old container.
fixture POSTGRES_PASSWORD JWT_SECRET NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY
run_entry nakama "${ANALYTICS_ENV[@]}"
call=$(server_call)
check 'nakama old mounts: exits 0 and starts the server' "$([[ $RC == 0 && $(count_calls) == 2 ]]; echo $?)" "rc=$RC err=$ERR"
check 'nakama old mounts: warns about each missing key' "$(has "$ERR" 'REDIS_PASSWORD' && has "$ERR" 'ANALYTICS_PLAYER_KEY' &&
    has "$ERR" 'tenant.sh start <id> --apply'; echo $?)" "err=$ERR"
check 'nakama old mounts: no REDIS_ADDR/REDIS_PASSWORD/ANALYTICS_* flags' "$(! has "$call" 'REDIS_ADDR' && ! has "$call" 'REDIS_PASSWORD' &&
    ! has "$call" 'ANALYTICS_'; echo $?)" "call=$call"
check 'nakama old mounts: core flags still passed' "$(has "$call" '[--name] [rpg-nakama-local]' &&
    has "$call" "[--runtime.http_key] [${VALUE[NAKAMA_HTTP_KEY]}]"; echo $?)" "call=$call"
check 'nakama old mounts: no secret value in stderr' "$(no_leak; echo $?)"

# Only one of the two files absent: still analytics off, warning for that key only.
fixture POSTGRES_PASSWORD JWT_SECRET NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY REDIS_PASSWORD
run_entry nakama "${ANALYTICS_ENV[@]}"
call=$(server_call)
check 'nakama half mounts (key file absent): analytics off, one warning' "$([[ $RC == 0 && $(warnings) == 1 ]] &&
    has "$ERR" 'ANALYTICS_PLAYER_KEY' && ! has "$call" 'REDIS_' && ! has "$call" 'ANALYTICS_'; echo $?)" "rc=$RC err=$ERR call=$call"
check 'nakama half mounts (key file absent): no secret value in stderr' "$(no_leak; echo $?)"
fixture POSTGRES_PASSWORD JWT_SECRET NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY ANALYTICS_PLAYER_KEY
run_entry nakama "${ANALYTICS_ENV[@]}"
call=$(server_call)
check 'nakama half mounts (password file absent): analytics off, one warning' "$([[ $RC == 0 && $(warnings) == 1 ]] &&
    has "$ERR" 'REDIS_PASSWORD' && ! has "$call" 'REDIS_' && ! has "$call" 'ANALYTICS_'; echo $?)" "rc=$RC err=$ERR call=$call"

# Core secrets stay fail-closed, and the server never starts.
for key in POSTGRES_PASSWORD JWT_SECRET NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY; do
    present=()
    for k in "${NAKAMA_KEYS[@]}"; do [[ $k == "$key" ]] || present+=("$k"); done
    fixture "${present[@]}"
    run_entry nakama "${ANALYTICS_ENV[@]}"
    check "nakama missing core secret $key: exits 1" "$([[ $RC == 1 && $(count_calls) == 0 ]] &&
        has "$ERR" "tenant: missing runtime secret file: $key"; echo $?)" "rc=$RC err=$ERR"
    check "nakama missing core secret $key: no secret value in stderr" "$(no_leak; echo $?)"
done
# An old mount does not excuse a missing core secret.
fixture POSTGRES_PASSWORD NAKAMA_CONSOLE_PASSWORD NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY
run_entry nakama "${ANALYTICS_ENV[@]}"
check 'nakama old mounts and missing JWT_SECRET: still exits 1' "$([[ $RC == 1 && $(count_calls) == 0 ]]; echo $?)" "rc=$RC err=$ERR"
# An empty REDIS_PASSWORD file is present but invalid: not tolerated.
fixture "${NAKAMA_KEYS[@]}"
: > "$SECRETS/REDIS_PASSWORD"
run_entry nakama "${ANALYTICS_ENV[@]}"
check 'nakama empty REDIS_PASSWORD file: still exits 1' "$([[ $RC == 1 ]] && has "$ERR" 'empty runtime secret file: REDIS_PASSWORD'; echo $?)" "rc=$RC err=$ERR"

# Symlinks: present-but-symlinked analytics files fail closed.
fixture "${NAKAMA_KEYS[@]}"
rm -f "$SECRETS/ANALYTICS_PLAYER_KEY"
SYMLINKS=1
printf '%s' "${VALUE[ANALYTICS_PLAYER_KEY]}" > "$WORK/c$CASE/target"
ln -s "$WORK/c$CASE/target" "$SECRETS/ANALYTICS_PLAYER_KEY" 2> /dev/null && [[ -L $SECRETS/ANALYTICS_PLAYER_KEY ]] || SYMLINKS=0
if [[ $SYMLINKS == 1 ]]; then
    run_entry nakama "${ANALYTICS_ENV[@]}"
    check 'nakama symlinked ANALYTICS_PLAYER_KEY: exits 1, no server' "$([[ $RC == 1 && $(count_calls) == 1 ]] &&
        has "$ERR" 'tenant: missing runtime secret file: ANALYTICS_PLAYER_KEY'; echo $?)" "rc=$RC err=$ERR"
    check 'nakama symlinked ANALYTICS_PLAYER_KEY: no secret value in stderr' "$(no_leak; echo $?)"
    fixture "${NAKAMA_KEYS[@]}"
    rm -f "$SECRETS/REDIS_PASSWORD"
    ln -s "$WORK/c$CASE/missing-target" "$SECRETS/REDIS_PASSWORD"
    run_entry nakama "${ANALYTICS_ENV[@]}"
    check 'nakama dangling symlink REDIS_PASSWORD: exits 1 (not treated as absent)' "$([[ $RC == 1 ]] &&
        has "$ERR" 'tenant: missing runtime secret file: REDIS_PASSWORD' && ! has "$ERR" 'WARNING'; echo $?)" "rc=$RC err=$ERR"
    fixture "${GAME_KEYS[@]}"
    rm -f "$SECRETS/ANALYTICS_PLAYER_KEY"
    printf '%s' "${VALUE[ANALYTICS_PLAYER_KEY]}" > "$WORK/c$CASE/target"
    ln -s "$WORK/c$CASE/target" "$SECRETS/ANALYTICS_PLAYER_KEY"
    run_entry gameserver-dotnet
    check 'gameserver symlinked ANALYTICS_PLAYER_KEY: exits 1, no server' "$([[ $RC == 1 && $(count_calls) == 0 ]] &&
        has "$ERR" 'tenant: missing runtime secret file: ANALYTICS_PLAYER_KEY'; echo $?)" "rc=$RC err=$ERR"
    check 'gameserver symlinked ANALYTICS_PLAYER_KEY: no secret value in stderr' "$(no_leak; echo $?)"
else
    skip 'symlinked analytics file cases' 'this host cannot create symlinks (Git Bash on Windows without the symlink privilege)'
fi
# A directory in place of the file is present, not absent.
fixture "${NAKAMA_KEYS[@]}"
rm -f "$SECRETS/ANALYTICS_PLAYER_KEY"
mkdir "$SECRETS/ANALYTICS_PLAYER_KEY"
run_entry nakama "${ANALYTICS_ENV[@]}"
check 'nakama ANALYTICS_PLAYER_KEY is a directory: exits 1' "$([[ $RC == 1 ]] && ! has "$ERR" 'WARNING'; echo $?)" "rc=$RC err=$ERR"
# Unreadable file (permission bits are not enforced for root or on Windows).
fixture "${NAKAMA_KEYS[@]}"
chmod 000 "$SECRETS/REDIS_PASSWORD" 2> /dev/null
if [[ ! -r $SECRETS/REDIS_PASSWORD ]]; then
    run_entry nakama "${ANALYTICS_ENV[@]}"
    check 'nakama unreadable REDIS_PASSWORD: exits 1' "$([[ $RC == 1 ]] && has "$ERR" 'tenant: missing runtime secret file: REDIS_PASSWORD' &&
        ! has "$ERR" 'WARNING'; echo $?)" "rc=$RC err=$ERR"
    chmod 600 "$SECRETS/REDIS_PASSWORD"
else
    skip 'nakama unreadable REDIS_PASSWORD' 'file stays readable here (root, or no POSIX permission bits)'
fi

# TLS log line (plan item 3.7b): the tenant entrypoint prints the same line as
# the shared Compose nakama entrypoint when TLS is configured, nothing otherwise.
# The expected line is read from docker-compose.yml so the two cannot drift.
TLS_LINE=$(grep -F 'nakama: TLS ON' "$DEPLOY/docker-compose.yml" | sed -e 's/^[[:space:]]*echo "//' -e 's/"[[:space:]]*$//')
tls_count() { printf '%s\n' "$OUT" | grep -cF -x -- "$TLS_LINE" || true; }
check 'TLS line: read from docker-compose.yml' "$([[ $TLS_LINE == 'nakama: TLS ON for :7350 '* ]]; echo $?)" "line=$TLS_LINE"
fixture "${NAKAMA_KEYS[@]}"
run_entry nakama "${ANALYTICS_ENV[@]}" NAKAMA_TLS_CERT=/nakama/tls/tls.crt NAKAMA_TLS_KEY=/nakama/tls/tls.key
check 'nakama TLS on: exits 0, line printed once, equals the Compose line' "$([[ $RC == 0 && $(tls_count) == 1 && $(printf '%s\n' "$OUT" | wc -l) == 1 ]]; echo $?)" "rc=$RC out=$OUT"
check 'nakama TLS on: ssl flags passed to the server' "$(has "$(server_call)" '[--socket.ssl_certificate] [/nakama/tls/tls.crt]' &&
    has "$(server_call)" '[--socket.ssl_private_key] [/nakama/tls/tls.key]'; echo $?)" "call=$(server_call)"
check 'nakama TLS on: no secret value in stdout or stderr' "$(no_leak; echo $?)"
fixture "${NAKAMA_KEYS[@]}"
run_entry nakama "${ANALYTICS_ENV[@]}"
check 'nakama TLS off: exits 0, nothing on stdout' "$([[ $RC == 0 && -z $OUT ]]; echo $?)" "rc=$RC out=$OUT"
fixture "${NAKAMA_KEYS[@]}"
run_entry nakama "${ANALYTICS_ENV[@]}" NAKAMA_TLS_CERT=/nakama/tls/tls.crt
check 'nakama TLS half-set: exits 1, no TLS line' "$([[ $RC == 1 && $(tls_count) == 0 ]]; echo $?)" "rc=$RC out=$OUT err=$ERR"

# --- gameserver-dotnet ------------------------------------------------------
fixture "${GAME_KEYS[@]}"
run_entry gameserver-dotnet --addr :9000
check 'gameserver full mounts: exits 0, analytics key exported, args passed' "$([[ $RC == 0 && -z $ERR ]] &&
    has "$LOG" 'ANALYTICS_PLAYER_KEY=set' && has "$LOG" '[--addr] [:9000]'; echo $?)" "rc=$RC err=$ERR log=$LOG"

fixture JOIN_TOKEN_SECRET REDIS_PASSWORD NAKAMA_HTTP_KEY TRANSPORT_KEY GAME_DB_URL
run_entry gameserver-dotnet --addr :9000
check 'gameserver old mounts: exits 0 and starts' "$([[ $RC == 0 ]] && has "$LOG" '[--addr] [:9000]'; echo $?)" "rc=$RC err=$ERR"
check 'gameserver old mounts: one warning naming the key and the fix' "$([[ $(warnings) == 1 ]] && has "$ERR" 'ANALYTICS_PLAYER_KEY' &&
    has "$ERR" 'tenant.sh start <id> --apply'; echo $?)" "err=$ERR"
check 'gameserver old mounts: analytics variable not exported' "$(has "$LOG" 'ANALYTICS_PLAYER_KEY=unset'; echo $?)" "log=$LOG"
check 'gameserver old mounts: no secret value in stderr' "$(no_leak; echo $?)"

for key in JOIN_TOKEN_SECRET REDIS_PASSWORD NAKAMA_HTTP_KEY TRANSPORT_KEY GAME_DB_URL; do
    present=()
    for k in "${GAME_KEYS[@]}"; do [[ $k == "$key" ]] || present+=("$k"); done
    fixture "${present[@]}"
    run_entry gameserver-dotnet
    check "gameserver missing core secret $key: exits 1" "$([[ $RC == 1 && $(count_calls) == 0 ]] &&
        has "$ERR" "tenant: missing runtime secret file: $key"; echo $?)" "rc=$RC err=$ERR"
    check "gameserver missing core secret $key: no secret value in stderr" "$(no_leak; echo $?)"
done
# Empty analytics key file is the defined disabled state: no warning.
fixture JOIN_TOKEN_SECRET REDIS_PASSWORD NAKAMA_HTTP_KEY TRANSPORT_KEY GAME_DB_URL
: > "$SECRETS/ANALYTICS_PLAYER_KEY"
run_entry gameserver-dotnet
check 'gameserver empty ANALYTICS_PLAYER_KEY file: starts disabled, no warning' "$([[ $RC == 0 && -z $ERR ]] &&
    has "$LOG" 'ANALYTICS_PLAYER_KEY=unset'; echo $?)" "rc=$RC err=$ERR"

printf '%d passed, %d failed, %d skipped\n' "$PASS" "$FAIL" "$SKIP"
[[ $FAIL == 0 ]]
