#!/usr/bin/env bash
# stack.sh — bring the WHOLE backend up locally with one command, and prove it.
#
# This is the newcomer entry point. It wires the five processes that the client
# flow needs — Nakama, PostgreSQL (meta + game state), Redis, the Go gateway and
# the C# game server — with matching secrets, and leaves them listening on
# documented ports.
#
#   ./stack.sh up        # build images + start everything (idempotent)
#   ./stack.sh check     # drive the full client flow through it (smoketest)
#   ./stack.sh check-secrets # offline secure-defaults + JWT/join-secret checks
#
# SECRET DEFAULTS. DEPLOY_ENVIRONMENT unset, empty, local or scratch, or
# --scratch, identifies a dev stack and keeps laptop defaults working. Every
# other name (including CD's shared dev host) refuses published secret defaults.
# STACK_SECRETS_STRICT=1 forces this guard even on a dev stack. Generate each
# replacement independently with openssl rand -hex 32. JWT/join separation is
# checked in both modes; an empty TRANSPORT_KEY only warns on non-dev stacks.
#
# ENCRYPTION. The gameplay hop is unencrypted here: docker-compose.yml pins
# GAMESERVER_SEALED=off, with the reason at the line. To run the stack sealed:
#
#   GAMESERVER_SEALED=require ./stack.sh up
#   GAMESERVER_SEALED=require ./stack.sh check
#
# (or `make flow-up-sealed` / `make flow-check-sealed`). `check` derives the
# smoke test's protobuf encoding and sealed handshake from GAMESERVER_SEALED, so
# a sealed stack is checked by the same command (see the note in do_check).
#
# TLS (opt-in, off by default). TLS_DIR=<dir holding tls.crt + tls.key> adds the
# checked-in docker-compose.tls.yml overlay (and docker-compose.override.tls.yml
# when the default override is in use), which mounts the certificate into
# nakama, gateway and the game servers. The NAKAMA_TLS_* / GATEWAY_TLS_* /
# NAKAMA_URL / NAKAMA_TLS_PIN keys still decide which hop is TLS; `check` and
# `health` then speak https to Nakama and pin $TLS_DIR/tls.crt automatically.
# Generate a test certificate with tls/make-self-signed.sh. TLS_DIR unset = the
# compose file set and every command line are exactly what they were before.
# Runbook: docs/RUNBOOK-CLOUD-VM.md §13.
#   ./stack.sh health    # probe every health endpoint + the server registry
#   ./stack.sh logs      # tail gateway + gameserver
#   ./stack.sh ps        # service status
#   ./stack.sh down      # stop (add --wipe to delete data volumes too)
#
# Flags (any subcommand):
#   --scratch     run an ISOLATED second stack (own compose project, own
#                 container names, every published port offset) so it can
#                 coexist with a stack that is already up. Uses only
#                 docker-compose.yml (never the default stack's override), image
#                 tags `:scratch`, and appends STACK_SCRATCH_EXTRA_ENV=<file>
#                 (KEY=value lines) last, so a caller can set game server knobs.
#   --no-build    skip the image builds in `up` (use the images already there).
#
# STACK_GIT_REVISION=<sha> (env) stamps the gateway and game server images with
# that commit as org.opencontainers.image.revision; unset leaves it `unknown`.
#
# `make` is NOT required and is not installed on every dev box here; the
# Makefile's flow-* targets are thin wrappers around this script.
#
# Docs: docs/RUNBOOK-local-dev.md §"Run the whole thing locally".
set -euo pipefail

cd "$(dirname "$0")"

COMPOSE=${COMPOSE:-docker compose}
SCRATCH=0
NO_BUILD=0
CMD=""

for arg in "$@"; do
	case "$arg" in
	--scratch) SCRATCH=1 ;;
	--no-build) NO_BUILD=1 ;;
	--wipe) WIPE=1 ;;
	-h | --help)
		sed -n '2,30p' "$0" | sed 's/^# \{0,1\}//'
		exit 0
		;;
	-*)
		echo "unknown flag: $arg" >&2
		exit 2
		;;
	*)
		if [ -z "$CMD" ]; then CMD="$arg"; else
			echo "unexpected argument: $arg" >&2
			exit 2
		fi
		;;
	esac
done
WIPE=${WIPE:-0}
CMD=${CMD:-up}

# .env is what docker compose interpolates from; create it on first run.
if [ ! -f .env ]; then
	cp .env.example .env
	echo "created .env from .env.example (dev defaults — do not use in a shared env)"
fi

# ---------------------------------------------------------------- scratch mode
# A scratch stack must differ from the default one in THREE ways, or compose
# either collides on host ports or silently ADOPTS AND RECREATES the running
# containers (which is worse — it looks like success):
#   - project name        -> own network + own named volumes
#   - COMPOSE_NAME_PREFIX -> own container_name values
#   - every published port -> no host-port collision
#
# Both are passed to compose through a generated env file and an explicit -p,
# NOT through exported environment variables. Two reasons, both load-bearing:
#
#  1. On this project's dev box `docker` is a shell shim to the Windows
#     `docker.exe` (see docs/CICD.md §4a). WSL only forwards environment
#     variables to a Windows process when they are listed in $WSLENV, so
#     `export COMPOSE_PROJECT_NAME=... ; docker compose up` silently ignores
#     every override and operates on the DEFAULT project. That failure mode is
#     invisible: compose prints a normal, successful-looking recreate.
#  2. The compose file carries a top-level `name:`, which beats
#     COMPOSE_PROJECT_NAME anyway. `-p` is the only reliable override.
SCRATCH_ENV_FILE=.env.scratch
if [ "$SCRATCH" -eq 1 ]; then
	PROJECT=rpg-mmo-scratch
	{
		cat .env
		echo
		echo "# --- appended by stack.sh --scratch (regenerated every up) ---"
		echo "COMPOSE_NAME_PREFIX=rpgs"
		echo "POSTGRES_PORT=6432"
		echo "POSTGRES_GAME_PORT=6433"
		echo "REDIS_PORT=7379"
		echo "NAKAMA_GRPC_PORT=8349"
		echo "NAKAMA_HTTP_PORT=8350"
		echo "NAKAMA_CONSOLE_PORT=8351"
		echo "NAKAMA_METRICS_PORT=9500"
		echo "GATEWAY_CONTAINER_PORT=9000"
		echo "GAMESERVER_CONTAINER_PORT=9300"
		echo "GATEWAY_METRICS_PORT=9502"
		echo "GAMESERVER_METRICS_PORT=9501"
		# Log shipping (monitoring profile). Alloy keeps only containers of ITS OWN
		# compose project, and the project here is set with -p, which the container
		# cannot see, so name it in the env file too or a scratch Alloy would watch
		# the default stack. LOKI_PORT is offset like the other published ports.
		echo "COMPOSE_PROJECT_NAME=$PROJECT"
		echo "DEPLOY_ENVIRONMENT=scratch"
		echo "LOKI_PORT=4100"
		# ADVERTISED to clients in MsgEnterWorldResp.ServerAddr — must be the
		# PUBLISHED port, not the in-container listen port.
		echo "GAMESERVER_PUBLIC_ADDR=:9300"
		echo "GAME_DB_URL=postgres://\${POSTGRES_GAME_APP_USER:-gamestate}:\${POSTGRES_GAME_APP_PASSWORD:-localdev-app}@localhost:6433/\${POSTGRES_GAME_DB:-gamestate}?sslmode=disable"
		# Own image tags, so building a scratch stack from a branch never retags the
		# images the default stack recreates from (`:dev`).
		echo "GATEWAY_IMAGE=${GATEWAY_IMAGE:-rpg-mmo/gateway:scratch}"
		echo "GAMESERVER_IMAGE=${GAMESERVER_IMAGE:-rpg-mmo/gameserver-dotnet:scratch}"
		# Caller-supplied overrides (game server knobs, ports), appended last so they
		# win. The rpg-factory testlab passes its scenario's server settings here.
		if [ -n "${STACK_SCRATCH_EXTRA_ENV:-}" ]; then
			echo "# --- from STACK_SCRATCH_EXTRA_ENV=$STACK_SCRATCH_EXTRA_ENV ---"
			cat "$STACK_SCRATCH_EXTRA_ENV"
			echo
		fi
	} >"$SCRATCH_ENV_FILE"
	ENV_FILE=$SCRATCH_ENV_FILE
	# docker-compose.override.yml is the DEFAULT stack's: it publishes fixed host ports
	# (8000, 9000/udp, 9101, 9002/udp, 9103) and pins GAMESERVER_PUBLIC_ADDR to :9000.
	# Compose loads it automatically when no -f is given, so a scratch stack used to bind
	# the default stack's ports and advertise its UDP port. Name the base file explicitly.
	COMPOSE_FILES="-f docker-compose.yml"
else
	PROJECT=rpg-mmo-meta
	ENV_FILE=.env
	COMPOSE_FILES=""
fi

# Load the SAME file into this shell, so the script's own probes and the
# smoketest use the ports and secrets the containers were actually started with.
# CALLER OVERRIDES MUST SURVIVE THE ENV FILE, and without this they do not.
#
# `set -a; . file` ASSIGNS, so every name the file mentions clobbers whatever the
# operator put on the command line. Since CD's generator started writing
# GAMESERVER_SEALED into deploy/.env, that made
#
#   GAMESERVER_SEALED=require ./stack.sh up      (i.e. make flow-up-sealed)
#
# a SILENT NO-OP on any box with a CD-written .env: the file's `off` won, the
# stack came up unsealed, and nothing said so. Measured on this project's own
# deploy directory, where .env:17 reads `GAMESERVER_SEALED=off`.
#
# It is the SECOND way that target can silently do nothing -- the first is the
# WSL/WSLENV boundary described above -- and the two are independent, so fixing
# one leaves the other in place. Both fail by quietly doing the ordinary thing.
#
# Only names an operator would deliberately override are preserved. Ports and
# secrets must keep coming from the file, because they describe the containers
# that are actually running.
# GATEWAY_TLS_CERT/KEY are here for exactly the reason described above, and the
# reason is not hypothetical: .env.example now WRITES both names (empty), so a
# .env derived from it -- or generated by CD -- mentions them. Without this list
# the file's empty value would clobber
#
#   GATEWAY_TLS_CERT=... GATEWAY_TLS_KEY=... ./stack.sh up
#
# and the stack would come up plaintext with nothing saying so: the same silent
# no-op GAMESERVER_SEALED had, in a setting where the failure is "the operator
# believes the hop is encrypted".
# NAKAMA_TLS_* and NAKAMA_URL join the list for the same reason as the gateway
# pair: .env.example writes all three names, so a derived or CD-generated .env
# mentions them and would clobber an operator's command-line override with its
# own value. NAKAMA_URL is here because it must be able to move to https://
# alongside the certificate pair -- if the file pinned it to http:// while the
# operator turned TLS on, the game server would speak plaintext to a listener
# that no longer answers it, which is the silent half of this failure.
# NAKAMA_TLS_PIN is the game server's end of the same decision -- the certificate
# it pins for an https:// NAKAMA_URL -- and is overridable for the same reason:
# .env.example writes the name, and a file value of "" would silently turn a
# pinned run back into a platform-validation run that then refuses the self-signed
# certificate, several steps away from the variable that caused it.
# TLS_DIR selects the TLS mount overlay (see "TLS overlay" below) and is
# overridable for the same reason as the certificate paths it serves.
STACK_OVERRIDABLE="GAMESERVER_SEALED SMOKE_SEALED SMOKE_ENCODING GATEWAY_TLS_CERT GATEWAY_TLS_KEY NAKAMA_TLS_CERT NAKAMA_TLS_KEY NAKAMA_TLS_PIN NAKAMA_URL TLS_DIR STACK_SECRETS_STRICT"
_stack_saved=""
for _n in $STACK_OVERRIDABLE; do
	eval "_set=\${$_n+yes}"
	if [ "${_set:-}" = yes ]; then
		eval "_stack_save_$_n=\$$_n"
		_stack_saved="$_stack_saved $_n"
	fi
done

set -a
# shellcheck disable=SC1090,SC1091
. "./$ENV_FILE"
set +a

for _n in $_stack_saved; do
	eval "export $_n=\$_stack_save_$_n"
done

# ------------------------------------------------------------------ TLS overlay
# Compose cannot mount conditionally: a bind mount whose source is empty is a
# parse error, and one whose source does not exist makes Docker create an empty
# DIRECTORY there. So the TLS mounts live in checked-in overlay files that are
# added only when TLS_DIR is set, and the base files never mention a certificate:
#   docker-compose.tls.yml           nakama, gateway, gameserver-dotnet
#   docker-compose.override.tls.yml  gameserver-dotnet-map02, which exists only
#                                    in docker-compose.override.yml (so a scratch
#                                    stack, which never loads the override, must
#                                    not load this one either)
# Naming any -f turns off compose's automatic docker-compose.override.yml, so the
# default stack names it explicitly here. TLS_DIR unset leaves COMPOSE_FILES as
# it was: the default stack keeps `-f`-less auto-loading, byte for byte.
if [ -n "${TLS_DIR:-}" ]; then
	if [ "$SCRATCH" -eq 1 ]; then
		COMPOSE_FILES="-f docker-compose.yml -f docker-compose.tls.yml"
	else
		COMPOSE_FILES="-f docker-compose.yml -f docker-compose.override.yml -f docker-compose.tls.yml -f docker-compose.override.tls.yml"
	fi
	# Compose interpolates TLS_DIR from --env-file, but a command-line TLS_DIR
	# must reach it too; it reads the process environment first.
	export TLS_DIR
fi

# Match compose's :- defaults, then compare the two keyrings key by key: the
# gateway reads JWT_SECRET and JOIN_TOKEN_SECRET as comma-separated rotation
# lists (shared/jwt ParseKeyring), so a join key equal to ANY JWT key lets a
# game-server pod forge gateway tokens. Never include values, their lengths or
# their positions in diagnostics: these logs are deploy output.

# Go's strings.TrimSpace, byte for byte and in any locale. [[:space:]] is not:
# its members depend on the locale, so under LC_ALL=C a leading U+00A0 survived
# here while the gateway trimmed it, and a key shared with jwt-secret passed this
# check and then stopped the gateway after workloads were applied. The list is
# exactly what Go's unicode.IsSpace accepts (ASCII \t \n \v \f \r and space;
# U+0085, U+00A0, U+1680, U+2000-U+200A, U+2028, U+2029, U+202F, U+205F,
# U+3000), as UTF-8 bytes, stripped from both ends until none is left. Only
# whole sequences match, as Go decodes them; inner whitespace is kept. CR goes
# in through a variable and a plain array assignment: Cygwin/MSYS bash drops a CR
# written as a $'\r' word in any array assignment, and any CR at all in a
# `local -a name=(...)` one, which would silently stop CR from being trimmed (the
# parity test caught it).
go_trim_space() { # string -> TRIMMED
	local LC_ALL=C s="$1" prev w cr
	local -a ws
	cr=$'\r'
	ws=($'\t' $'\n' $'\v' $'\f' "$cr" ' '
	  $'\xc2\x85' $'\xc2\xa0' $'\xe1\x9a\x80'
	  $'\xe2\x80\x80' $'\xe2\x80\x81' $'\xe2\x80\x82' $'\xe2\x80\x83' $'\xe2\x80\x84'
	  $'\xe2\x80\x85' $'\xe2\x80\x86' $'\xe2\x80\x87' $'\xe2\x80\x88' $'\xe2\x80\x89'
	  $'\xe2\x80\x8a' $'\xe2\x80\xa8' $'\xe2\x80\xa9' $'\xe2\x80\xaf' $'\xe2\x81\x9f'
	  $'\xe3\x80\x80')
	while :; do
	  prev=$s
	  for w in "${ws[@]}"; do
	    s=${s#"$w"}
	    s=${s%"$w"}
	  done
	  [ "$s" != "$prev" ] || break
	done
	TRIMMED=$s
}
keyring_keys() { # spec -> KEYRING_KEYS (trimmed, non-empty entries)
	local LC_ALL=C remaining="$1"
	KEYRING_KEYS=()
	while :; do
		go_trim_space "${remaining%%,*}"
		[ -z "$TRIMMED" ] || KEYRING_KEYS+=("$TRIMMED")
		case "$remaining" in
		*,*) remaining=${remaining#*,} ;;
		*) break ;;
		esac
	done
	TRIMMED=
}

check_join_keyring() { # variable-name value (compares against JWT_KEYS and prior join settings)
	local name="$1" join jwt i
	keyring_keys "$2"
	if [ "${#KEYRING_KEYS[@]}" -eq 0 ]; then
		echo "ERROR: $name must contain a non-empty join-token key, distinct from JWT_SECRET." >&2
		return 1
	fi
	for join in "${KEYRING_KEYS[@]}"; do
		for jwt in ${JWT_KEYS[@]+"${JWT_KEYS[@]}"}; do
			if [ "$join" = "$jwt" ]; then
				echo "ERROR: $name must not share a key with JWT_SECRET." >&2
				echo "  A game-server pod holding the join secret could forge gateway tokens if they were equal." >&2
				return 1
			fi
		done
		for ((i=0; i<${#JOIN_KEYS[@]}; i++)); do
			if [ "$name" != "${JOIN_OWNERS[i]}" ] && [ "$join" = "${JOIN_KEYS[i]}" ]; then
				echo "ERROR: ${JOIN_OWNERS[i]} and $name share a join key." >&2
				return 1
			fi
		done
		JOIN_KEYS+=("$join")
		JOIN_OWNERS+=("$name")
	done
}

check_secure_defaults() {
	local name value default key reason faults=0 dev=0
	case "${DEPLOY_ENVIRONMENT:-}" in
	'' | local | scratch) dev=1 ;;
	esac
	[ "$SCRATCH" -ne 1 ] || dev=1
	if [ "$dev" -eq 1 ] && [ "${STACK_SECRETS_STRICT:-0}" != 1 ]; then
		echo "skipped: secure-defaults check because DEPLOY_ENVIRONMENT=${DEPLOY_ENVIRONMENT-unset} is a dev stack (including --scratch)"
		return 0
	fi
	for name in NAKAMA_SERVER_KEY NAKAMA_HTTP_KEY JWT_SECRET JOIN_TOKEN_SECRET POSTGRES_GAME_APP_PASSWORD; do
		case "$name" in
		NAKAMA_SERVER_KEY) default=defaultkey ;;
		NAKAMA_HTTP_KEY) default=defaulthttpkey ;;
		JWT_SECRET) default=dev-secret-change-me ;;
		JOIN_TOKEN_SECRET) default=dev-join-secret-change-me ;;
		POSTGRES_GAME_APP_PASSWORD) default=localdev-app ;;
		esac
		value=${!name-}
		reason=""
		if [ -z "$value" ]; then
			reason="is empty; empty means the compose default"
		else
			case "$name" in
			JWT_SECRET | JOIN_TOKEN_SECRET)
				keyring_keys "$value"
				for key in ${KEYRING_KEYS[@]+"${KEYRING_KEYS[@]}"}; do
					if [ "$key" = "$default" ]; then
						reason="contains a well-known/published default key"
					fi
				done
				;;
			*)
				[ "$value" != "$default" ] || reason="is a well-known/published default"
				;;
			esac
		fi
		if [ -n "$reason" ]; then
			echo "ERROR: $name $reason; generate a replacement with: openssl rand -hex 32" >&2
			faults=1
		fi
	done
	if [ -z "${TRANSPORT_KEY:-}" ]; then
		echo "WARNING: TRANSPORT_KEY is empty: plaintext KCP datagrams; clients must be given the same key. GAMESERVER_SEALED=require gives authenticated confidentiality without it." >&2
	fi
	[ "$faults" -eq 0 ] || return 1
	echo "checked: non-dev secure defaults (or STACK_SECRETS_STRICT=1): no empty or published default secrets"
}

check_secrets() {
	local name faults=0
	check_secure_defaults || faults=1
	local -a JOIN_KEYS=() JOIN_OWNERS=()
	keyring_keys "${JWT_SECRET:-dev-secret-change-me}"
	JWT_KEYS=(${KEYRING_KEYS[@]+"${KEYRING_KEYS[@]}"})
	check_join_keyring JOIN_TOKEN_SECRET "${JOIN_TOKEN_SECRET:-dev-join-secret-change-me}" || return 1
	# Include set-but-empty per-game variables; they have no compose fallback.
	# compgen also sees assignments loaded from the env file, without eval.
	while IFS= read -r name; do
		[ "$name" != JOIN_TOKEN_SECRET_ ] || continue
		check_join_keyring "$name" "${!name}" || return 1
	done < <(compgen -A variable JOIN_TOKEN_SECRET_ || true)
	echo "checked: JOIN_TOKEN_SECRET and set per-game join secrets are non-empty and share no key with JWT_SECRET or each other"
	return "$faults"
}

# This subcommand stops before host probes, docker, compose or network access.
if [ "$CMD" = check-secrets ]; then
	check_secrets
	exit 0
fi

GATEWAY_PORT=${GATEWAY_CONTAINER_PORT:-8100}
GAME_PORT=${GAMESERVER_CONTAINER_PORT:-9200}
NAKAMA_PORT=${NAKAMA_HTTP_PORT:-7350}
MAP_ID=${GAMESERVER_MAP_ID:-map_01}

# ------------------------------------------------------- TLS, as seen from host
# The certificate decides the scheme, exactly as CD derives it: Nakama is https
# when NAKAMA_TLS_CERT is set (the nakama entrypoint refuses half a pair), and
# the gateway hop is TLS when GATEWAY_TLS_CERT is. Those two values are paths
# INSIDE the containers, so the host-side probes cannot pin them; they pin the
# host copy, $TLS_DIR/tls.crt, which is the file the overlay mounts.
NAKAMA_SCHEME=http
[ -z "${NAKAMA_TLS_CERT:-}" ] || NAKAMA_SCHEME=https
TLS_HOST_CERT=""
[ -z "${TLS_DIR:-}" ] || TLS_HOST_CERT="${TLS_DIR%/}/tls.crt"

# smoke_path PATH -> the same file as seen from ../smoketest, where `check` runs.
smoke_path() {
	case "$1" in
	/* | [A-Za-z]:*) printf '%s' "$1" ;;
	*) printf '../deploy/%s' "${1#./}" ;;
	esac
}

# Offline TLS preflight for `up`: the combinations that would start a stack that
# looks healthy and is not. Errors stop before compose runs; nothing is printed
# from inside the certificate or the key.
check_tls() {
	local faults=0
	if [ -n "${TLS_DIR:-}" ]; then
		# -e, not -r: the key is 0400 and owned by 65532, so the operator running
		# this may legitimately be unable to read it.
		for f in tls.crt tls.key; do
			if [ ! -e "${TLS_DIR%/}/$f" ]; then
				echo "ERROR: TLS_DIR=$TLS_DIR has no $f. A missing bind-mount source becomes an empty directory in the container." >&2
				echo "  Generate one: tls/make-self-signed.sh <vm-public-ip-or-dns>" >&2
				faults=1
			fi
		done
		# The gateway runs as uid 65532 and reads the 0400 key, so any other owner
		# fails at gateway startup, after the rest of the stack is up. A warning, not
		# an error: Nakama (root) still reads it, and a gateway without TLS does not
		# open it at all. `stat -c` is GNU; where it is unavailable this is skipped.
		local key_owner
		if [ -e "${TLS_DIR%/}/tls.key" ]; then
			key_owner=$(stat -c %u "${TLS_DIR%/}/tls.key" 2>/dev/null || true)
			if [ -n "$key_owner" ] && [ "$key_owner" != 65532 ]; then
				echo "WARNING: ${TLS_DIR%/}/tls.key is owned by uid $key_owner, not 65532: the gateway (uid 65532) cannot read a 0400 key." >&2
				echo "  Fix: sudo chown 65532:65532 ${TLS_DIR%/}/tls.key" >&2
			fi
		fi
		if [ -z "${NAKAMA_TLS_CERT:-}${GATEWAY_TLS_CERT:-}${NAKAMA_TLS_PIN:-}" ]; then
			echo "WARNING: TLS_DIR is set but NAKAMA_TLS_CERT, GATEWAY_TLS_CERT and NAKAMA_TLS_PIN are all empty:" >&2
			echo "  the certificate is mounted and every hop is still PLAINTEXT." >&2
		fi
	fi
	if [ -n "${NAKAMA_TLS_CERT:-}" ]; then
		case "${NAKAMA_URL:-}" in
		https://*) ;;
		*)
			echo "ERROR: NAKAMA_TLS_CERT is set (Nakama speaks TLS only) but NAKAMA_URL='${NAKAMA_URL:-}' is not https://." >&2
			echo "  The game servers would call a TLS-only listener in plaintext. Set NAKAMA_URL=https://nakama:7350." >&2
			faults=1
			;;
		esac
		if [ -z "${TLS_DIR:-}" ]; then
			echo "WARNING: NAKAMA_TLS_CERT is set but TLS_DIR is empty: nothing in the tracked compose files mounts it," >&2
			echo "  and \`check\`/\`health\` have no host copy of the certificate to pin." >&2
		fi
	fi
	case "${NAKAMA_URL:-}" in
	https://*)
		if [ -z "${NAKAMA_TLS_PIN:-}" ]; then
			echo "WARNING: NAKAMA_URL is https:// and NAKAMA_TLS_PIN is empty: the game servers use the platform trust store," >&2
			echo "  which refuses a self-signed Nakama. Set NAKAMA_TLS_PIN=/nakama/tls/tls.crt for a self-signed certificate." >&2
		fi
		;;
	esac
	return "$faults"
}

# ------------------------------------------------- advertised gameplay address
# The game server's port is KCP over UDP (ADR-32), and GAMESERVER_PUBLIC_ADDR is
# what the gateway hands the client in EnterWorldResponse.ServerAddr.
#
# Under WSL2 in NAT networking mode, Windows' localhost forwarding carries TCP
# only. A Windows client sending UDP to 127.0.0.1:<game port> reaches nothing
# (measured 2026-10-08: timeout via 127.0.0.1, echo via the WSL VM address),
# while the gateway on 127.0.0.1 still answers because it is TCP. The symptom is
# a successful login followed by a KCP/UDP connect timeout.
#
# So when this stack runs inside WSL2 NAT and the advertised host is loopback
# (or empty), advertise the WSL VM's own address instead: Docker publishes the
# UDP port on every WSL interface, and that address is reachable from Windows.
# STACK_ADVERTISE_HOST overrides the detected address (for example a LAN IP for
# a phone on the same network); STACK_ADVERTISE_HOST=keep leaves .env alone.
wsl_nat() {
	grep -qi microsoft /proc/sys/kernel/osrelease 2>/dev/null || return 1
	mode=$(wslinfo --networking-mode 2>/dev/null || echo nat)
	[ "$mode" = nat ]
}
advertise_gameplay_addr() {
	if [ "${STACK_ADVERTISE_HOST:-}" = keep ]; then
		return 0
	fi
	_adv=${STACK_ADVERTISE_HOST:-}
	if [ -z "$_adv" ] && wsl_nat; then
		_adv=$(hostname -I 2>/dev/null | awk '{print $1}')
		[ -n "$_adv" ] || return 0
		echo "stack: WSL2 NAT detected; advertising gameplay at $_adv (UDP)" \
			"because Windows localhost forwarding is TCP-only. STACK_ADVERTISE_HOST=keep to disable."
	fi
	# No override is needed outside WSL NAT; this is a successful no-op.
	[ -n "$_adv" ] || return 0
	# docker-compose.override.yml builds each local game server's address
	# from this host and its own published port.
	export LOCAL_ADVERTISE_HOST="$_adv"
	# The base compose file reads GAMESERVER_PUBLIC_ADDR; move only a
	# loopback or host-less value, never an operator's explicit public host.
	_addr=${GAMESERVER_PUBLIC_ADDR:-:$GAME_PORT}
	_host=${_addr%:*}
	case "$_host" in
	"" | 127.0.0.1 | localhost) export GAMESERVER_PUBLIC_ADDR="$_adv:${_addr##*:}" ;;
	esac
}
advertise_gameplay_addr

# The game server asks for 4 MiB UDP socket buffers; Linux caps them at the HOST's
# net.core.rmem_max (212992 by default) and the container cannot raise it. Warn, with
# the fix, rather than let a load run lose datagrams for every player at once.
if [ -r /proc/sys/net/core/rmem_max ] && [ "$(cat /proc/sys/net/core/rmem_max)" -lt 4194304 ]; then
	echo "stack: WARNING net.core.rmem_max=$(cat /proc/sys/net/core/rmem_max) caps the KCP game socket buffer;" \
		"run: sudo sysctl -w net.core.rmem_max=8388608 net.core.wmem_max=8388608" >&2
fi

# Relative --env-file/-f paths only: the docker.exe shim cannot resolve absolute
# WSL paths (docs/CICD.md §4a), which is why this script cd's to its own dir.
source ./internal-ports.sh

dc() { $COMPOSE -p "$PROJECT" $COMPOSE_FILES --env-file "$ENV_FILE" --profile realtime "$@"; }

redis_cli() {
	dc exec -T redis sh -c \
		"redis-cli \${REDIS_PASSWORD:+-a \"\$REDIS_PASSWORD\"} --no-auth-warning $*"
}

# ------------------------------------------------------------------ subcommands
do_up() {
	check_secrets
	check_tls || exit 1
	internal_ports_check config dc || exit 1
	if [ "$NO_BUILD" -eq 0 ]; then
		# Nakama runtime plugin (gateway_token RPC). Built into ./modules,
		# which the nakama service bind-mounts.
		# Rebuild when the .so is missing OR older than any Go source it is built
		# from (nakama/ and the shared module it replaces into). "Present, skip"
		# was the rule until 2026-09-07, and it let a mainline checkout run an
		# 11-day-old plugin through every `stack.sh up` while the worktree next
		# to it — where the file did not exist yet — got a fresh one. A live
		# probe then read the OLD behaviour on a develop that had just merged
		# the fix. Nakama loads the .so at start, so the service is restarted
		# below only if a rebuild happened.
		plugin_stale=0
		if [ ! -f modules/nakama.so ]; then
			plugin_stale=1
		elif [ -n "$(find ../nakama ../shared -name '*.go' -newer modules/nakama.so -print -quit 2>/dev/null)" ] \
			|| [ nakama-plugin.Dockerfile -nt modules/nakama.so ]; then
			plugin_stale=1
		fi
		if [ "$plugin_stale" -eq 1 ]; then
			echo "==> building nakama plugin (modules/nakama.so — missing or older than its sources)"
			mkdir -p modules
			# A running nakama holds the file open on Windows-backed mounts; stop it first.
			dc stop nakama >/dev/null 2>&1 || true
			DOCKER_BUILDKIT=1 docker build \
				-f nakama-plugin.Dockerfile \
				--build-arg "NAKAMA_VERSION=${NAKAMA_VERSION:-3.40.0}" \
				--target export \
				--output type=local,dest=modules \
				..
		else
			echo "==> modules/nakama.so up to date with nakama/ and shared/ sources — skipping plugin build"
		fi

		# Provenance: STACK_GIT_REVISION=<sha> is stamped into both images as the
		# org.opencontainers.image.revision label. Taken from the caller rather than
		# `git rev-parse` here: git inside WSL cannot resolve a worktree created by
		# Windows git (its .git file names a C:/ path). Unset keeps the Dockerfile
		# default, `unknown`.
		REVISION_ARGS=()
		if [ -n "${STACK_GIT_REVISION:-}" ]; then
			if ! [[ "$STACK_GIT_REVISION" =~ ^[0-9a-f]{7,40}$ ]]; then
				echo "STACK_GIT_REVISION=$STACK_GIT_REVISION is not a hex commit SHA (7-40 chars)" >&2
				exit 2
			fi
			REVISION_ARGS=(--build-arg "GIT_REVISION=$STACK_GIT_REVISION")
			echo "==> stamping images with revision $STACK_GIT_REVISION"
		fi
		echo "==> building gateway image"
		docker build -f docker/Dockerfile.gateway ${REVISION_ARGS[@]+"${REVISION_ARGS[@]}"} \
			-t "${GATEWAY_IMAGE:-rpg-mmo/gateway:dev}" ..
		echo "==> building C# gameserver image (NativeAOT — slow on a cold cache)"
		docker build -f docker/Dockerfile.gameserver-dotnet ${REVISION_ARGS[@]+"${REVISION_ARGS[@]}"} \
			-t "${GAMESERVER_IMAGE:-rpg-mmo/gameserver-dotnet:dev}" ..
	fi

	echo "==> starting the stack"
	dc up -d
	internal_ports_check live dc || exit 1

	echo "==> waiting for the game server to register itself in Redis"
	# The C# server self-registers into servers:map:<map_id> on boot and
	# heartbeats every 5s. Until that key exists the gateway answers
	# MsgEnterWorld with "no available server for map <id>", so this wait is
	# the difference between a usable stack and a confusing one.
	for _ in $(seq 1 60); do
		if [ -n "$(redis_cli "smembers servers:map:$MAP_ID" 2>/dev/null | tr -d '[:space:]')" ]; then
			break
		fi
		sleep 1
	done

	echo
	echo "stack up."
	echo "   gateway     tcp  localhost:$GATEWAY_PORT   <- point the Unity client here"
	echo "   game server udp  localhost:$GAME_PORT   (KCP; dialed after MsgEnterWorldResp)"
	if [ -n "${TRANSPORT_KEY:-}" ]; then
		echo "   kcp key     TRANSPORT_KEY is set — launch the client with the same value"
		echo "               (-cuvara-transport-key <hex> / CUVARA_TRANSPORT_KEY)"
	else
		echo "   kcp key     none (plaintext datagrams, dev only)"
	fi
	echo "   nakama      $NAKAMA_SCHEME localhost:$NAKAMA_PORT   console http://localhost:${NAKAMA_CONSOLE_PORT:-7351}"
	if [ -n "$TLS_HOST_CERT" ]; then
		echo "   tls         certificate $TLS_HOST_CERT — give the client this PEM to pin"
	fi
	echo "   secrets     JWT_SECRET / JOIN_TOKEN_SECRET — read them from ./.env"
	echo
	echo "next: ./stack.sh check"
}

do_health() {
	rc=0
	if [ "$NAKAMA_SCHEME" = https ]; then
		# Pinned via --cacert, never -k: the self-signed certificate is the only
		# trust anchor, so a different certificate on :7350 FAILs this line.
		if [ -z "$TLS_HOST_CERT" ]; then
			echo "nakama      FAIL (NAKAMA_TLS_CERT is set but TLS_DIR is empty: no host certificate to pin)"
			rc=1
		else
			curl -fsS --cacert "$TLS_HOST_CERT" "https://localhost:$NAKAMA_PORT/healthcheck" >/dev/null &&
				echo "nakama      OK (https)" || { echo "nakama      FAIL (https)"; rc=1; }
		fi
	else
		curl -fsS "http://localhost:$NAKAMA_PORT/healthcheck" >/dev/null &&
			echo "nakama      OK" || { echo "nakama      FAIL"; rc=1; }
	fi
	curl -fsS "http://localhost:${GATEWAY_METRICS_PORT:-9102}/healthz" >/dev/null &&
		echo "gateway     OK" || { echo "gateway     FAIL"; rc=1; }
	curl -fsS "http://localhost:${GAMESERVER_METRICS_PORT:-9101}/healthz" >/dev/null &&
		echo "game server OK" || { echo "game server FAIL"; rc=1; }
	if redis_cli ping 2>/dev/null | grep -q PONG; then
		echo "redis       OK"
	else
		echo "redis       FAIL"
		rc=1
	fi
	members=$(redis_cli "smembers servers:map:$MAP_ID" 2>/dev/null | tr -d '\r')
	if [ -n "$(printf '%s' "$members" | tr -d '[:space:]')" ]; then
		echo "registry    OK ($(echo "$members" | tr '\n' ' ')serves map $MAP_ID)"
	else
		echo "registry    FAIL (no game server registered for map $MAP_ID)"
		rc=1
	fi
	return $rc
}

do_check() {
	# smoketest runs on the HOST: nakama device auth -> gateway_token RPC ->
	# gateway MsgAuth/MsgEnterWorld -> game server join -> input/snapshot ->
	# clean disconnect. Exactly the path a Unity client walks.
	#
	# Extra smoketest flags go in SMOKE_FLAGS, e.g.
	#   SMOKE_FLAGS='-skip-db' ./stack.sh check
	# `go` is frequently not on PATH in a non-login shell even when it is
	# installed — a plain "go: command not found" here reads as "Go is missing"
	# and sends people installing a toolchain they already have. Look in the
	# usual places first, and if it really is absent say so with the fix.
	if ! command -v go >/dev/null 2>&1; then
		for candidate in "$HOME/go/bin/go" /usr/local/go/bin/go /usr/lib/go/bin/go; do
			[ -x "$candidate" ] && PATH="$(dirname "$candidate"):$PATH" && export PATH && break
		done
	fi
	if ! command -v go >/dev/null 2>&1; then
		echo "error: 'go' is not on PATH and was not found in the usual locations." >&2
		echo "       The stack itself is running — only this check needs Go." >&2
		echo "       Fix: export PATH=\$PATH:/path/to/go/bin, then re-run ./stack.sh check" >&2
		return 1
	fi

	# A SEALED STACK IS NOW CHECKABLE, and it was not when this function was
	# written. The reason it was not has been removed rather than worked around.
	#
	# The smoke test was refused by a `require` server with `encoding_cannot_seal`
	# because it sent JSON, and JSON can never carry a sealed frame. That was read
	# -- by two people, in writing, without opening the file -- as "it hand-rolls
	# JSON, so protobuf is an architectural decision". It does not. It calls
	# `messages.NewEnvelope`, and that is `NewEnvelopeAs(EncodingJSON, ...)` in
	# the SHARED codec the gateway and the load generator already use. The fix
	# was a flag and four call sites.
	#
	# So the two halves are derived here, together, because they are one decision:
	# a sealed run must be a protobuf run, and deriving only SMOKE_SEALED would
	# reproduce the original failure exactly.
	if [ "${GAMESERVER_SEALED:-off}" = "require" ]; then
		: "${SMOKE_SEALED:=1}"
		: "${SMOKE_ENCODING:=proto}"
		export SMOKE_SEALED SMOKE_ENCODING
		if [ "$SMOKE_SEALED" != "0" ] && [ "$SMOKE_ENCODING" != "proto" ]; then
			# The one combination that still cannot work, refused up front rather
			# than left to fail at the join looking like a broken stack.
			echo "error: SMOKE_ENCODING=$SMOKE_ENCODING cannot seal -- only protobuf can." >&2
			echo "       A \`require\` server refuses a JSON client at the join with" >&2
			echo "       encoding_cannot_seal. Set SMOKE_ENCODING=proto, or SMOKE_SEALED=0" >&2
			echo "       to assert the refusal deliberately." >&2
			return 1
		fi
		if [ "$SMOKE_SEALED" = "0" ]; then
			echo "warning: GAMESERVER_SEALED=require and SMOKE_SEALED=0 -- this check WILL be" >&2
			echo "         refused at the join. That is the server behaving correctly, and is" >&2
			echo "         a deliberate assertion only if you meant it." >&2
		fi
	fi

	# TLS, derived like sealing above and for the same reason: the scheme and the
	# pin are one decision. The smoke test would otherwise read NAKAMA_TLS_CERT from
	# the environment this script loaded from .env -- an IN-CONTAINER path -- so the
	# host copy is passed as a flag. Explicit SMOKE_FLAGS come last and still win.
	# With TLS off the array is empty and the command line is the one it always was.
	local -a tls_args=()
	if [ "$NAKAMA_SCHEME" = https ]; then
		if [ -z "$TLS_HOST_CERT" ]; then
			echo "error: Nakama TLS is on (NAKAMA_TLS_CERT is set) but TLS_DIR is empty, so there is no" >&2
			echo "       host copy of the certificate to pin. Set TLS_DIR to the directory holding tls.crt." >&2
			return 1
		fi
		tls_args+=(-nakama-tls-cert "$(smoke_path "$TLS_HOST_CERT")")
	fi
	if [ -n "${GATEWAY_TLS_CERT:-}" ]; then
		if [ -z "$TLS_HOST_CERT" ]; then
			echo "error: gateway TLS is on (GATEWAY_TLS_CERT is set) but TLS_DIR is empty, so there is no" >&2
			echo "       host copy of the certificate to pin. Set TLS_DIR to the directory holding tls.crt." >&2
			return 1
		fi
		tls_args+=(-gateway-tls-cert "$(smoke_path "$TLS_HOST_CERT")")
	fi

	(
		cd ../smoketest
		# shellcheck disable=SC2086
		go run ./cmd/smoketest \
			-nakama-url "$NAKAMA_SCHEME://localhost:$NAKAMA_PORT" \
			-gateway-addr ":$GATEWAY_PORT" \
			-map-id "$MAP_ID" \
			${tls_args[@]+"${tls_args[@]}"} \
			${SMOKE_FLAGS:-}
	)
}

case "$CMD" in
preflight) internal_ports_check config dc ;;
up) do_up ;;
down)
	if [ "$WIPE" -eq 1 ]; then dc down -v; else dc down; fi
	;;
ps) dc ps ;;
logs) dc logs -f --tail=100 gateway gameserver-dotnet ;;
health) do_health ;;
check) do_check ;;
*)
	echo "unknown subcommand: $CMD (want up|down|ps|logs|health|check|check-secrets|preflight)" >&2
	exit 2
	;;
esac
