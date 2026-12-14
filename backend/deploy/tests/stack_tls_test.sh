#!/usr/bin/env bash
# Offline TLS regressions for stack.sh (compose file selection, check/health scheme
# and pins, the `up` preflight) and for tls/make-self-signed.sh. Temporary copies
# only: no Docker, no network, no Go toolchain, never the checkout's real .env.
# Run: bash backend/deploy/tests/stack_tls_test.sh
# Set STACK_SH to a base-version stack.sh to prove the TLS cases fail there.
set -euo pipefail
HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
STACK_SH=${STACK_SH:-$HERE/../stack.sh}
MAKE_CERT=${MAKE_CERT:-$HERE/../tls/make-self-signed.sh}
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
absent() { ! grep -Fq -- "$1" "$2"; }

# Layout mirrors the repo: stack.sh runs `cd ../smoketest` for `check`.
mkdir -p "$WORK/deploy/tls/certs" "$WORK/smoketest" "$WORK/bin"
cp "$STACK_SH" "$WORK/deploy/stack.sh"
cp "$HERE/../internal-ports.sh" "$WORK/deploy/internal-ports.sh"
cp "$HERE/../.env.example" "$WORK/deploy/.env.example"
printf 'fixture certificate\n' > "$WORK/deploy/tls/certs/tls.crt"
printf 'fixture key\n' > "$WORK/deploy/tls/certs/tls.key"

# Stubs record their argv; nothing real is executed.
cat > "$WORK/bin/go" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" > "$STACK_TLS_LOG/go.args"
printf 'SMOKE_SEALED=%s SMOKE_ENCODING=%s\n' "${SMOKE_SEALED-}" "${SMOKE_ENCODING-}" > "$STACK_TLS_LOG/go.env"
STUB
cat > "$WORK/bin/curl" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$STACK_TLS_LOG/curl.args"
STUB
cat > "$WORK/bin/stack-compose-stub" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$STACK_TLS_LOG/compose.args"
case "$*" in
*"config --environment") echo BIND_INTERNAL=127.0.0.1 ;;
*"config --format json") echo '{"services":{"postgres":{"ports":[{"target":5432,"host_ip":"127.0.0.1"}]}}}' ;;
*"ps --all --quiet") echo fixture-container ;;
*" ping") echo PONG ;;
*"smembers servers:map:"*) echo fixture-server ;;
*) exit 0 ;;
esac
STUB
cat > "$WORK/bin/docker" <<'STUB'
#!/usr/bin/env bash
[ "$*" = 'inspect fixture-container' ] || exit 99
echo '[{"Config":{"Labels":{"com.docker.compose.service":"postgres"}},"HostConfig":{"PortBindings":{}},"NetworkSettings":{"Ports":{}}}]'
STUB
chmod +x "$WORK/bin/"*
# Only used by the key-owner cases: reports uid 65532 for `stat -c %u`.
mkdir "$WORK/owner65532"
printf '%s
' '#!/usr/bin/env bash' '[ "$1 $2" = "-c %u" ] && { echo 65532; exit 0; }' 'exec /usr/bin/stat "$@"' > "$WORK/owner65532/stat"
chmod +x "$WORK/owner65532/stat"

# run_stack ENVFILE-LINES... -- ARGS...   (.env rebuilt from .env.example + lines)
run_stack() {
	local lines=()
	while [ "$#" -gt 0 ] && [ "$1" != -- ]; do lines+=("$1"); shift; done
	shift
	cp "$WORK/deploy/.env.example" "$WORK/deploy/.env"
	[ "${#lines[@]}" -eq 0 ] || printf '%s\n' "${lines[@]}" >> "$WORK/deploy/.env"
	rm -rf "$WORK/log"; mkdir "$WORK/log"
	STATUS=0
	(
		unset TLS_DIR NAKAMA_TLS_CERT NAKAMA_TLS_KEY NAKAMA_TLS_PIN NAKAMA_URL
		unset GATEWAY_TLS_CERT GATEWAY_TLS_KEY GAMESERVER_SEALED SMOKE_SEALED SMOKE_ENCODING SMOKE_FLAGS
		unset DEPLOY_ENVIRONMENT STACK_SECRETS_STRICT
		export PATH="${EXTRA_BIN:+$EXTRA_BIN:}$WORK/bin:$PATH" COMPOSE=stack-compose-stub STACK_ADVERTISE_HOST=keep
		export STACK_TLS_LOG="$WORK/log"
		[ -z "${RUN_ENV:-}" ] || export $RUN_ENV
		bash "$WORK/deploy/stack.sh" "$@"
	) > "$WORK/log/stdout" 2> "$WORK/log/stderr" || STATUS=$?
	touch "$WORK/log/go.args" "$WORK/log/curl.args" "$WORK/log/compose.args"
}

TLS_ON=(
	TLS_DIR=./tls/certs
	NAKAMA_TLS_CERT=/nakama/tls/tls.crt NAKAMA_TLS_KEY=/nakama/tls/tls.key
	NAKAMA_URL=https://nakama:7350 NAKAMA_TLS_PIN=/nakama/tls/tls.crt
	GATEWAY_TLS_CERT=/etc/gateway/tls/tls.crt GATEWAY_TLS_KEY=/etc/gateway/tls/tls.key
)
PIN=../deploy/tls/certs/tls.crt

# ---------------------------------------------------------------- TLS off
run_stack -- check
check "off: check exits 0 (got $STATUS)" test "$STATUS" -eq 0
check "off: smoke test argv is the pre-TLS command line" \
	grep -Eqx 'run ./cmd/smoketest -nakama-url http://localhost:[0-9]+ -gateway-addr :[0-9]+ -map-id map_01' "$WORK/log/go.args"
check "off: no pin flags" absent '-tls-cert' "$WORK/log/go.args"

run_stack -- ps
check "off: ps exits 0 (got $STATUS)" test "$STATUS" -eq 0
check "off: compose gets no -f (automatic override loading kept)" absent ' -f ' "$WORK/log/compose.args"
check "off: no TLS overlay" absent 'tls.yml' "$WORK/log/compose.args"

run_stack -- ps --scratch
check "off --scratch: base file only" grep -q -- '-f docker-compose.yml --env-file' "$WORK/log/compose.args"

run_stack -- health
check "off: health exits 0 (got $STATUS)" test "$STATUS" -eq 0
check "off: nakama probed over http" grep -Eq '^-fsS http://localhost:[0-9]+/healthcheck$' "$WORK/log/curl.args"
check "off: no --cacert" absent '--cacert' "$WORK/log/curl.args"

run_stack -- up --no-build
check "off: up --no-build exits 0 (got $STATUS)" test "$STATUS" -eq 0
check "off: up runs compose up" grep -q 'up -d' "$WORK/log/compose.args"
check "off: up prints no TLS warning" absent 'TLS' "$WORK/log/stderr"

# ---------------------------------------------------------------- TLS on
run_stack "${TLS_ON[@]}" -- check
check "on: check exits 0 (got $STATUS)" test "$STATUS" -eq 0
check "on: nakama over https" grep -Eq -- '-nakama-url https://localhost:[0-9]+ ' "$WORK/log/go.args"
check "on: nakama pin is the host copy" grep -Fq -- "-nakama-tls-cert $PIN" "$WORK/log/go.args"
check "on: gateway pin is the host copy" grep -Fq -- "-gateway-tls-cert $PIN" "$WORK/log/go.args"
check "on: the in-container path is never handed to the smoke test" absent '/nakama/tls/' "$WORK/log/go.args"

run_stack "${TLS_ON[@]}" -- ps
check "on: default stack loads base, override and both TLS overlays" grep -Fq -- \
	'-f docker-compose.yml -f docker-compose.override.yml -f docker-compose.tls.yml -f docker-compose.override.tls.yml' \
	"$WORK/log/compose.args"

run_stack "${TLS_ON[@]}" -- ps --scratch
check "on --scratch: base + tls overlay only" grep -Fq -- \
	'-f docker-compose.yml -f docker-compose.tls.yml --env-file' "$WORK/log/compose.args"
check "on --scratch: never the override's TLS twin" absent 'override' "$WORK/log/compose.args"

run_stack "${TLS_ON[@]}" -- health
check "on: health exits 0 (got $STATUS)" test "$STATUS" -eq 0
check "on: nakama probed over https with the pinned host certificate" \
	grep -Eq '^-fsS --cacert ./tls/certs/tls.crt https://localhost:[0-9]+/healthcheck$' "$WORK/log/curl.args"
check "on: health reports https" grep -q 'nakama      OK (https)' "$WORK/log/stdout"

run_stack "${TLS_ON[@]}" -- up --no-build
check "on: up --no-build exits 0 (got $STATUS)" test "$STATUS" -eq 0
check "on: up prints the scheme" grep -Eq 'nakama +https localhost' "$WORK/log/stdout"
check "on: up names the certificate to pin" grep -q 'certificate ./tls/certs/tls.crt' "$WORK/log/stdout"

# Command-line TLS_DIR wins over the file's empty TLS_DIR= (STACK_OVERRIDABLE).
RUN_ENV="TLS_DIR=./tls/certs" run_stack -- ps
check "cli TLS_DIR overrides .env's empty value" grep -Fq 'docker-compose.tls.yml' "$WORK/log/compose.args"

# Sealed + TLS: both derivations at once.
run_stack "${TLS_ON[@]}" GAMESERVER_SEALED=require -- check
check "sealed+tls: check exits 0 (got $STATUS)" test "$STATUS" -eq 0
check "sealed+tls: smoke test seals over protobuf" grep -qx 'SMOKE_SEALED=1 SMOKE_ENCODING=proto' "$WORK/log/go.env"
check "sealed+tls: and still pins Nakama" grep -Fq -- "-nakama-tls-cert $PIN" "$WORK/log/go.args"

# Negative assertion stays expressible: SMOKE_SEALED=0 SMOKE_ENCODING=json passes through.
RUN_ENV="SMOKE_SEALED=0 SMOKE_ENCODING=json" run_stack "${TLS_ON[@]}" GAMESERVER_SEALED=require -- check
check "sealed negative: json/unsealed run is handed to the smoke test" grep -qx 'SMOKE_SEALED=0 SMOKE_ENCODING=json' "$WORK/log/go.env"
check "sealed negative: warns that the join will be refused" grep -q 'WILL be' "$WORK/log/stderr"

# ---------------------------------------------------------------- refusals
run_stack NAKAMA_TLS_CERT=/nakama/tls/tls.crt NAKAMA_TLS_KEY=/nakama/tls/tls.key NAKAMA_URL=https://nakama:7350 -- check
check "https without TLS_DIR: check refuses (got $STATUS)" test "$STATUS" -ne 0
check "https without TLS_DIR: names TLS_DIR" grep -q 'TLS_DIR is empty' "$WORK/log/stderr"
check "https without TLS_DIR: smoke test not run" test ! -s "$WORK/log/go.args"

run_stack GATEWAY_TLS_CERT=/etc/gateway/tls/tls.crt GATEWAY_TLS_KEY=/etc/gateway/tls/tls.key -- check
check "gateway TLS without TLS_DIR: check refuses (got $STATUS)" test "$STATUS" -ne 0

run_stack "${TLS_ON[@]}" NAKAMA_URL=http://nakama:7350 -- up --no-build
check "TLS Nakama + http NAKAMA_URL: up refuses (got $STATUS)" test "$STATUS" -ne 0
check "TLS Nakama + http NAKAMA_URL: names the fix" grep -q 'NAKAMA_URL=https://nakama:7350' "$WORK/log/stderr"
check "TLS Nakama + http NAKAMA_URL: compose up never ran" absent 'up -d' "$WORK/log/compose.args"

rm "$WORK/deploy/tls/certs/tls.key"
run_stack "${TLS_ON[@]}" -- up --no-build
check "missing tls.key: up refuses (got $STATUS)" test "$STATUS" -ne 0
check "missing tls.key: names the file" grep -q 'has no tls.key' "$WORK/log/stderr"
check "missing tls.key: compose up never ran" absent 'up -d' "$WORK/log/compose.args"
printf 'fixture key\n' > "$WORK/deploy/tls/certs/tls.key"

run_stack TLS_DIR=./tls/certs -- up --no-build
check "mounts only: up proceeds (got $STATUS)" test "$STATUS" -eq 0
check "mounts only: warns every hop is still plaintext" grep -q 'still PLAINTEXT' "$WORK/log/stderr"

# Key ownership: the gateway (uid 65532) must be able to read the 0400 key.
if [ "$(id -u)" != 65532 ]; then
	run_stack "${TLS_ON[@]}" -- up --no-build
	check "key owner: up still proceeds (warning only, got $STATUS)" test "$STATUS" -eq 0
	check "key owner: warns the key is not owned by 65532" grep -q 'not 65532' "$WORK/log/stderr"
	check "key owner: names the chown fix" grep -Fq 'sudo chown 65532:65532 ./tls/certs/tls.key' "$WORK/log/stderr"
fi
EXTRA_BIN="$WORK/owner65532" run_stack "${TLS_ON[@]}" -- up --no-build
check "key owned by 65532: no ownership warning" absent 'not 65532' "$WORK/log/stderr"
run_stack -- up --no-build
check "TLS off: no ownership check" absent 'not 65532' "$WORK/log/stderr"

# ---------------------------------------------------------------- make-self-signed.sh
if command -v openssl >/dev/null 2>&1; then
	OUT="$WORK/certs"
	CSTATUS=0
	TLS_OUT_DIR="$OUT" bash "$MAKE_CERT" 203.0.113.7 test.example.org > "$WORK/cert.out" 2>&1 || CSTATUS=$?
	check "cert: exits 0 (got $CSTATUS)" test "$CSTATUS" -eq 0
	check "cert: tls.crt written" test -s "$OUT/tls.crt"
	check "cert: tls.key written" test -s "$OUT/tls.key"
	check "cert: never prints the key" absent 'PRIVATE KEY' "$WORK/cert.out"
	key_body=$(sed -n '2p' "$OUT/tls.key")
	check "cert: no key material in the output" absent "$key_body" "$WORK/cert.out"
	openssl x509 -in "$OUT/tls.crt" -noout -ext subjectAltName > "$WORK/san.txt" 2>&1
	for san in DNS:nakama DNS:gateway DNS:localhost 'IP Address:127.0.0.1' 'IP Address:203.0.113.7' DNS:test.example.org; do
		check "cert: SAN $san" grep -Fq "$san" "$WORK/san.txt"
	done
	check "cert: verifies as its own trust anchor (what curl --cacert relies on)" \
		openssl verify -CAfile "$OUT/tls.crt" "$OUT/tls.crt"
	check "cert: tls.crt mode 644" test "$(stat -c %a "$OUT/tls.crt")" = 644
	# On MSYS/NTFS a read-only file reports 444; on Linux it is exactly 400.
	mode=$(stat -c %a "$OUT/tls.key")
	check "cert: tls.key not writable and not group/other readable where the FS can say so ($mode)" \
		bash -c "case '$(uname -s)' in MINGW*|MSYS*|CYGWIN*) [ '$mode' = 444 ] || [ '$mode' = 400 ] ;; *) [ '$mode' = 400 ] ;; esac"
	if [ "$(id -u)" != 0 ]; then
		check "cert: non-root prints the chown command" grep -Fq "sudo chown 65532:65532 $OUT/tls.key" "$WORK/cert.out"
	fi
	CSTATUS=0
	TLS_OUT_DIR="$OUT" bash "$MAKE_CERT" 203.0.113.7 > "$WORK/cert2.out" 2>&1 || CSTATUS=$?
	check "cert: refuses to overwrite a pinned pair (got $CSTATUS)" test "$CSTATUS" -ne 0
	CSTATUS=0
	TLS_FORCE=1 TLS_OUT_DIR="$OUT" bash "$MAKE_CERT" 203.0.113.7 > "$WORK/cert3.out" 2>&1 || CSTATUS=$?
	check "cert: TLS_FORCE=1 replaces the pair (got $CSTATUS)" test "$CSTATUS" -eq 0
	check "cert: after a replacement, tells the operator to force-recreate" grep -q -- '--force-recreate' "$WORK/cert3.out"
	check "cert: a first generation does not ask for a recreate" absent '--force-recreate' "$WORK/cert.out"
	CSTATUS=0
	bash "$MAKE_CERT" > /dev/null 2>&1 || CSTATUS=$?
	check "cert: no arguments exits 2 (got $CSTATUS)" test "$CSTATUS" -eq 2
else
	echo "SKIP - make-self-signed.sh cases: openssl not on PATH"
fi

TOTAL=$((PASS + FAIL))
echo "passed: $PASS/$TOTAL failed: $FAIL"
[[ "$FAIL" -eq 0 && "$TOTAL" -gt 0 ]]
