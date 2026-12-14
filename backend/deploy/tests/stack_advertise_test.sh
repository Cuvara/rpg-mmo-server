#!/usr/bin/env bash
# Offline startup regression: address detection must not stop subcommand dispatch.
# Run: RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie bash backend/deploy/tests/stack_advertise_test.sh
# Set STACK_SH to a base-version stack.sh to prove the regression fails there.
set -euo pipefail
HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
STACK_SH=${STACK_SH:-$HERE/../stack.sh}
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
PASS=0
FAIL=0
check() {
	local desc="$1"; shift
	if "$@"; then
		PASS=$((PASS + 1)); echo "PASS - $desc"
	else
		FAIL=$((FAIL + 1)); echo "FAIL - $desc"
	fi
}

# Run a copy only: never source or create the checkout's real deploy/.env.
cp "$STACK_SH" "$WORK/stack.sh"
cp "$HERE/../internal-ports.sh" "$WORK/internal-ports.sh"
printf '%s\n' 'GAMESERVER_PUBLIC_ADDR=:9200' 'GAMESERVER_MAP_ID=map_01' > "$WORK/.env.example"
cp "$WORK/.env.example" "$WORK/.env"
mkdir "$WORK/bin"
# WSL mirrored mode takes the same no-address-override path as ordinary Linux.
printf '%s\n' '#!/usr/bin/env bash' 'echo mirrored' > "$WORK/bin/wslinfo"
# Health checks use fixtures only; no Docker or network calls are made.
printf '%s\n' '#!/usr/bin/env bash' 'exit 0' > "$WORK/bin/curl"
printf '%s\n' '#!/usr/bin/env bash' 'case "$*" in' \
	'  *" ping") echo PONG ;;' \
	'  *"smembers servers:map:map_01") echo fixture-server ;;' \
	'  *) echo "unexpected compose call: $*" >&2; exit 99 ;;' \
	'esac' > "$WORK/bin/stack-compose-stub"
chmod +x "$WORK/bin/"*

run_stack() {
	local advertise="$1" command="$2"
	STATUS=0
	(
		unset STACK_ADVERTISE_HOST LOCAL_ADVERTISE_HOST
		export PATH="$WORK/bin:$PATH" COMPOSE=stack-compose-stub
		if [ "$advertise" != unset ]; then
			export STACK_ADVERTISE_HOST="$advertise"
		fi
		bash "$WORK/stack.sh" "$command"
	) > "$WORK/stdout" 2> "$WORK/stderr" || STATUS=$?
}

for advertise in unset keep 203.0.113.7; do
	run_stack "$advertise" bogus-verb
	check "$advertise: unknown verb exits 2 (got $STATUS)" test "$STATUS" -eq 2
	check "$advertise: unknown verb reaches dispatch diagnostic" \
		grep -Fq 'unknown subcommand: bogus-verb' "$WORK/stderr"
done

run_stack unset health
check "unset: offline health exits 0 (got $STATUS)" test "$STATUS" -eq 0
check 'unset: health reaches do_health' grep -qx 'nakama      OK' "$WORK/stdout"

echo "passed: $PASS failed: $FAIL"
[[ "$FAIL" -eq 0 ]]
