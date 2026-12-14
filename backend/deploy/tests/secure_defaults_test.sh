#!/usr/bin/env bash
# Offline secure-defaults regression. Only temporary copies of stack.sh/.env.example.
# Run: RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie bash backend/deploy/tests/secure_defaults_test.sh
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
cp "$STACK_SH" "$WORK/stack.sh"
cp "$HERE/../internal-ports.sh" "$WORK/internal-ports.sh"
cp "$HERE/../.env.example" "$WORK/.env.example"
mkdir "$WORK/bin"
# Any accidental compose/docker invocation is observable, even if its error is ignored.
printf '%s\n' '#!/usr/bin/env bash' 'touch "$SECURE_DEFAULTS_DOCKER_CALLED"' 'exit 99' > "$WORK/bin/docker"
chmod +x "$WORK/bin/docker"

# Independently generated, valid hex fixtures; never echo configured values.
printf -v SERVER '%064x' 101
printf -v HTTP '%064x' 102
printf -v JWT '%064x' 103
printf -v JOIN '%064x' 104
printf -v DB '%064x' 105
printf -v TRANSPORT '%064x' 106
secure_env() {
	printf '%s\n' "DEPLOY_ENVIRONMENT=${1:-staging}" \
		"NAKAMA_SERVER_KEY=$SERVER" "NAKAMA_HTTP_KEY=$HTTP" \
		"JWT_SECRET=$JWT" "JOIN_TOKEN_SECRET=$JOIN" \
		"POSTGRES_GAME_APP_PASSWORD=$DB" "TRANSPORT_KEY=$TRANSPORT" > "$WORK/.env"
}
set_value() {
	# Bash quoting permits rotation entries with Go whitespace in fixture files.
	printf '%s=%q\n' "$1" "$2" >> "$WORK/.env"
}
run_stack() {
	STATUS=0
	(
		unset DEPLOY_ENVIRONMENT STACK_SECRETS_STRICT NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY
		unset JWT_SECRET JOIN_TOKEN_SECRET POSTGRES_GAME_APP_PASSWORD TRANSPORT_KEY
		# Do not inherit a developer's optional per-game keyrings into these fixtures.
		while IFS= read -r name; do unset "$name"; done < <(compgen -A variable JOIN_TOKEN_SECRET_ || true)
		export PATH="$WORK/bin:$PATH" COMPOSE=docker
		export SECURE_DEFAULTS_DOCKER_CALLED="$WORK/docker-called"
		bash "$WORK/stack.sh" check-secrets "$@"
	) > "$WORK/stdout" 2> "$WORK/stderr" || STATUS=$?
	cat "$WORK/stdout" "$WORK/stderr" > "$WORK/output"
}
no_values_echoed() {
	local value
	for value in "$SERVER" "$HTTP" "$JWT" "$JOIN" "$DB" "$TRANSPORT"; do
		if grep -Fq "$value" "$WORK/output"; then return 1; fi
	done
}

for name in NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY JWT_SECRET JOIN_TOKEN_SECRET POSTGRES_GAME_APP_PASSWORD; do
	case "$name" in
	NAKAMA_SERVER_KEY) default=defaultkey ;;
	NAKAMA_HTTP_KEY) default=defaulthttpkey ;;
	JWT_SECRET) default=dev-secret-change-me ;;
	JOIN_TOKEN_SECRET) default=dev-join-secret-change-me ;;
	POSTGRES_GAME_APP_PASSWORD) default=localdev-app ;;
	esac
	for kind in default empty; do
		secure_env
		value=$default
		[ "$kind" != empty ] || value=""
		set_value "$name" "$value"
		run_stack
		check "$name $kind refused" test "$STATUS" -eq 1
		check "$name $kind diagnostic names variable" grep -Fq "ERROR: $name " "$WORK/stderr"
		check "$name $kind explains generation" grep -Fq 'openssl rand -hex 32' "$WORK/stderr"
		check "$name $kind does not echo generated credentials" no_values_echoed
	done
done

# Collect all faults before returning, instead of reporting only the first one.
cp "$WORK/.env.example" "$WORK/.env"
set_value DEPLOY_ENVIRONMENT dev
run_stack
check 'shared CD dev refuses defaults' test "$STATUS" -eq 1
check 'all five faults collected' test "$(grep -c '^ERROR:' "$WORK/stderr")" -eq 5

for mode in local scratch unset empty; do
	cp "$WORK/.env.example" "$WORK/.env"
	if [ "$mode" = unset ]; then
		sed '/^DEPLOY_ENVIRONMENT=/d' "$WORK/.env" > "$WORK/without-env"
		mv "$WORK/without-env" "$WORK/.env"
	elif [ "$mode" = empty ]; then
		set_value DEPLOY_ENVIRONMENT ''
	else
		set_value DEPLOY_ENVIRONMENT "$mode"
	fi
	run_stack
	check "$mode dev defaults accepted" test "$STATUS" -eq 0
	check "$mode skip explained" grep -Fq 'skipped: secure-defaults check' "$WORK/stdout"
done
rm "$WORK/.env"
run_stack
check 'plain .env.example first run accepted' test "$STATUS" -eq 0

set_value STACK_SECRETS_STRICT 1
run_stack
check 'strict override refuses local defaults' test "$STATUS" -eq 1
run_stack --scratch
check 'strict override refuses scratch defaults' test "$STATUS" -eq 1
cp "$WORK/.env.example" "$WORK/.env"
set_value DEPLOY_ENVIRONMENT production
run_stack --scratch
check '--scratch accepts dev defaults' test "$STATUS" -eq 0

for environment in staging production tenant-a; do
	secure_env "$environment"
	run_stack
	check "$environment generated hex accepted" test "$STATUS" -eq 0
	check "$environment success explained" grep -Fq 'checked: non-dev secure defaults' "$WORK/stdout"
	check "$environment configured values not echoed" no_values_echoed
done
secure_env
set_value TRANSPORT_KEY ''
run_stack
check 'empty transport key only warns' test "$STATUS" -eq 0
check 'empty transport key warning names variable' grep -Fq 'WARNING: TRANSPORT_KEY' "$WORK/stderr"
check 'transport warning explains sealed alternative' grep -Fq 'GAMESERVER_SEALED=require' "$WORK/stderr"

for name in JWT_SECRET JOIN_TOKEN_SECRET; do
	secure_env
	if [ "$name" = JWT_SECRET ]; then default=dev-secret-change-me; else default=dev-join-secret-change-me; fi
	# A non-ASCII Go TrimSpace member on both ends must not hide a default.
	set_value "$name" "$SERVER,"$'\xc2\xa0'"$default"$'\xc2\xa0'",$HTTP"
	run_stack
	check "$name rotated default refused after Go trimming" test "$STATUS" -eq 1
	check "$name rotated default named" grep -Fq "ERROR: $name " "$WORK/stderr"
	check "$name rotation values not echoed" no_values_echoed
done
for environment in local staging; do
	secure_env "$environment"
	set_value JOIN_TOKEN_SECRET "$JWT"
	run_stack
	check "$environment still checks JWT/join separation" test "$STATUS" -eq 1
	check "$environment separation diagnostic" grep -Fq 'must not share a key with JWT_SECRET' "$WORK/stderr"
done
check 'docker was never called' test ! -e "$WORK/docker-called"
TOTAL=$((PASS + FAIL))
echo "passed: $PASS/$TOTAL failed: $FAIL"
[[ "$FAIL" -eq 0 ]]
