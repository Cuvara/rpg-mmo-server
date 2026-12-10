#!/usr/bin/env bash
# netem-guard.sh — apply tc netem (loss, delay, jitter, reorder, duplicate) to ONE
# Docker container's own network namespace, with a revert that always runs.
#
# Readiness gate G5 fault matrix (ClickUp I4): loss/jitter cells. Pair it with
# backend/loadtest (the load generator) and cmd/faultprobe.
#
# WHY SSH TO THE VM CANNOT BE AFFECTED
#   Every tc command runs as `nsenter -t <container pid> -n tc ...`: inside the
#   network namespace of the named container, against that namespace's eth0.
#   The host network namespace — where sshd, the VM's own interfaces and every
#   other container live — is never entered and no host interface is ever named.
#   The script refuses to run if the container's netns IS the host netns
#   (network_mode: host, or a container sharing one that is), refuses any
#   interface other than eth0, and refuses a container it cannot resolve to a
#   running PID. The worst a mistake here can do is degrade the one container.
#
# WHY THE RULE CANNOT BE LEFT BEHIND
#   1. Before netem is installed, a detached watchdog is started:
#        setsid sh -c 'sleep N; nsenter -t PID -n tc qdisc del dev eth0 root'
#      It survives this script being killed, the SSH session dropping, or the
#      terminal closing. N is --duration (default 300 s), capped at 3600 s by a
#      constant no flag or env var can raise.
#   2. An EXIT/INT/TERM trap deletes the qdisc whenever the script ends early
#      or, in foreground mode, when the duration elapses.
#   3. If the container stops, its namespace and the qdisc go with it.
#   `status` shows the rule and the watchdog; `clear` removes both now.
#
# netem shapes EGRESS of the interface it is on. Applied in the load-generator
# container it shapes client->server (uplink); applied in the game-server
# container it shapes server->client (downlink). Apply it in both for both
# directions. Note that netem jitter alone already reorders packets.
#
# Usage:
#   netem-guard.sh apply  --container NAME [--loss PCT] [--delay MS] [--jitter MS]
#                         [--reorder PCT] [--duplicate PCT] [--udp-port PORT]
#                         [--duration SEC] [--detach] [--dry-run]
#   netem-guard.sh status --container NAME [--dry-run]
#   netem-guard.sh clear  --container NAME [--dry-run]
#
#   --udp-port PORT  shape only IPv4 UDP traffic to or from PORT (the KCP game
#                    port; IPv6 is not classified and stays unshaped);
#                    everything else on the container's eth0 is untouched.
#   --detach         return after applying; the watchdog reverts at --duration.
#                    Default is foreground: wait --duration, then revert.
#   --dry-run        print the commands instead of running them (no docker, no
#                    root needed; the PID shows as <pid>).
#
# Examples:
#   # 1% loss on the game port, seen by the load generator, for 10 minutes:
#   sudo ./netem-guard.sh apply --container rpg-loadgen --loss 1 --udp-port 9200 --duration 600
#   # 50 ms +/- 20 ms jitter with 5% reorder on the server's downlink, detached:
#   sudo ./netem-guard.sh apply --container rpg-gameserver --delay 50 --jitter 20 --reorder 5 --duration 900 --detach
#   sudo ./netem-guard.sh status --container rpg-gameserver
#   sudo ./netem-guard.sh clear  --container rpg-gameserver
#
# Needs: docker, nsenter (util-linux) and tc (iproute2) on the host, and root
# (run it with sudo; --dry-run needs neither).

set -euo pipefail

readonly MAX_DURATION_SEC=3600   # hard cap; deliberately not configurable
readonly DEFAULT_DURATION_SEC=300
readonly WATCHDOG_GRACE_SEC=5    # foreground mode: the watchdog fires this long after the trap would
readonly IFACE=eth0              # the only interface this script will ever touch
readonly MAX_DELAY_MS=5000
readonly STATE_DIR="${NETEM_GUARD_STATE_DIR:-/tmp/netem-guard}"

usage() {
	sed -n '2,/^set -euo pipefail/p' "$0" | sed -n 's/^# \{0,1\}//p' | sed '/^set -euo/d' >&2
	exit 2
}

die() {
	echo "netem-guard: $*" >&2
	exit 1
}

say() {
	echo "netem-guard: $*" >&2
}

# ---------------------------------------------------------------- arguments

CMD="${1:-}"
[ -n "$CMD" ] || usage
shift || true
case "$CMD" in
	apply | status | clear) ;;
	-h | --help | help) usage ;;
	*) die "unknown command '$CMD' (apply, status or clear)" ;;
esac

CONTAINER=""
LOSS=""
DELAY=""
JITTER=""
REORDER=""
DUPLICATE=""
UDP_PORT=""
DURATION="$DEFAULT_DURATION_SEC"
DETACH=0
DRY_RUN=0

need_value() {
	[ $# -ge 2 ] && [ -n "$2" ] || die "$1 needs a value"
}

while [ $# -gt 0 ]; do
	case "$1" in
		--container) need_value "$@"; CONTAINER="$2"; shift 2 ;;
		--loss) need_value "$@"; LOSS="$2"; shift 2 ;;
		--delay) need_value "$@"; DELAY="$2"; shift 2 ;;
		--jitter) need_value "$@"; JITTER="$2"; shift 2 ;;
		--reorder) need_value "$@"; REORDER="$2"; shift 2 ;;
		--duplicate) need_value "$@"; DUPLICATE="$2"; shift 2 ;;
		--udp-port) need_value "$@"; UDP_PORT="$2"; shift 2 ;;
		--duration) need_value "$@"; DURATION="$2"; shift 2 ;;
		--iface | --dev | --interface)
			need_value "$@"
			[ "$2" = "$IFACE" ] || die "refusing interface '$2': only the container's own $IFACE is ever shaped"
			shift 2
			;;
		--detach) DETACH=1; shift ;;
		--dry-run) DRY_RUN=1; shift ;;
		-h | --help) usage ;;
		*) die "unknown option '$1'" ;;
	esac
done

[ -n "$CONTAINER" ] || die "--container is required"
# Docker names are [a-zA-Z0-9][a-zA-Z0-9_.-]*; an id is hex. Anything else is
# refused before it can reach a command line.
[[ "$CONTAINER" =~ ^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$ ]] || die "invalid container name '$CONTAINER'"

is_percent() { [[ "$1" =~ ^([0-9]{1,2}(\.[0-9]{1,3})?|100(\.0{1,3})?)$ ]]; }
# No leading zeros: bash arithmetic would read 0300 as octal.
is_uint() { [[ "$1" =~ ^(0|[1-9][0-9]{0,5})$ ]]; }

if [ "$CMD" = apply ]; then
	[ -n "$LOSS$DELAY$JITTER$REORDER$DUPLICATE" ] || die "apply needs at least one of --loss --delay --jitter --reorder --duplicate"
	for pair in "loss:$LOSS" "reorder:$REORDER" "duplicate:$DUPLICATE"; do
		name="${pair%%:*}" val="${pair#*:}"
		[ -z "$val" ] || is_percent "$val" || die "--$name '$val': want a percentage 0-100"
	done
	for pair in "delay:$DELAY" "jitter:$JITTER"; do
		name="${pair%%:*}" val="${pair#*:}"
		[ -z "$val" ] || { is_uint "$val" && [ "$val" -le "$MAX_DELAY_MS" ]; } || die "--$name '$val': want whole milliseconds 0-$MAX_DELAY_MS"
	done
	if [ -n "$JITTER" ] && [ -z "$DELAY" ]; then
		die "--jitter needs --delay (netem jitter is a spread around a delay)"
	fi
	if [ -n "$REORDER" ] && [ -z "$DELAY" ]; then
		die "--reorder needs --delay (netem reorders by sending some packets without the delay)"
	fi
	if [ -n "$UDP_PORT" ]; then
		{ is_uint "$UDP_PORT" && [ "$UDP_PORT" -ge 1 ] && [ "$UDP_PORT" -le 65535 ]; } || die "--udp-port '$UDP_PORT': want 1-65535"
	fi
	{ is_uint "$DURATION" && [ "$DURATION" -ge 1 ]; } || die "--duration '$DURATION': want whole seconds >= 1"
	[ "$DURATION" -le "$MAX_DURATION_SEC" ] || die "--duration $DURATION exceeds the hard maximum of $MAX_DURATION_SEC s"
fi

# ---------------------------------------------------------------- execution

# Root is required for nsenter. It is checked up front rather than obtained
# with sudo per command: a sudo password prompt inside the detached watchdog
# would hang it silently, and a watchdog that never runs is the one failure this
# script exists to prevent.
if [ "$DRY_RUN" -eq 0 ] && [ "$(id -u)" -ne 0 ]; then
	die "run as root (sudo $0 $CMD ...): nsenter needs it"
fi
# The state dir is interpolated into the watchdog's sh -c line.
[[ "$STATE_DIR" =~ ^/[A-Za-z0-9_./-]+$ ]] || die "NETEM_GUARD_STATE_DIR must be an absolute path of [A-Za-z0-9_./-]"

# run prints in dry-run mode and executes otherwise. Arguments are passed as an
# array, never through eval.
run() {
	if [ "$DRY_RUN" -eq 1 ]; then
		printf '+'
		printf ' %q' "$@"
		printf '\n'
		return 0
	fi
	"$@"
}

PID=""
STATE_FILE="$STATE_DIR/$CONTAINER.watchdog"

# resolve_pid finds the container's init PID and proves its netns is not the
# host's. This is the check that makes "never the host netns" a fact rather
# than a convention.
resolve_pid() {
	if [ "$DRY_RUN" -eq 1 ]; then
		PID="<pid>"
		say "dry-run: would resolve $CONTAINER with: docker inspect -f '{{.State.Pid}}' $CONTAINER, and refuse it if /proc/<pid>/ns/net equals /proc/1/ns/net"
		return 0
	fi
	command -v docker >/dev/null 2>&1 || die "docker not found"
	command -v nsenter >/dev/null 2>&1 || die "nsenter not found (util-linux)"
	command -v tc >/dev/null 2>&1 || die "tc not found (iproute2)"

	local running mode
	running="$(docker inspect -f '{{.State.Running}}' "$CONTAINER" 2>/dev/null)" || die "no container named '$CONTAINER'"
	[ "$running" = "true" ] || die "container '$CONTAINER' is not running"
	mode="$(docker inspect -f '{{.HostConfig.NetworkMode}}' "$CONTAINER")"
	[ "$mode" != "host" ] || die "container '$CONTAINER' uses network_mode host: shaping it would shape the VM itself (and SSH). Refused."
	PID="$(docker inspect -f '{{.State.Pid}}' "$CONTAINER")"
	[[ "$PID" =~ ^[0-9]+$ ]] && [ "$PID" -gt 1 ] || die "container '$CONTAINER' has no usable PID ('$PID')"

	local host_ns ctr_ns
	host_ns="$(readlink /proc/1/ns/net)" || die "cannot read the host netns id"
	ctr_ns="$(readlink "/proc/$PID/ns/net")" || die "cannot read the netns of PID $PID"
	[ -n "$host_ns" ] && [ -n "$ctr_ns" ] || die "empty netns id"
	[ "$host_ns" != "$ctr_ns" ] || die "container '$CONTAINER' shares the HOST network namespace ($ctr_ns). Refused."

	nsenter -t "$PID" -n ip link show "$IFACE" >/dev/null 2>&1 || die "container '$CONTAINER' has no $IFACE in its namespace"
}

in_ns() {
	run nsenter -t "$PID" -n "$@"
}

clear_qdisc() {
	# "No such file" / "Cannot delete qdisc with handle of zero" just mean
	# nothing is installed; that is the state we want.
	if [ "$DRY_RUN" -eq 1 ]; then
		in_ns tc qdisc del dev "$IFACE" root
		return 0
	fi
	nsenter -t "$PID" -n tc qdisc del dev "$IFACE" root 2>/dev/null || true
}

watchdog_pid() {
	[ -f "$STATE_FILE" ] || return 1
	local wpid
	wpid="$(cat "$STATE_FILE" 2>/dev/null | head -n1)"
	[[ "$wpid" =~ ^[0-9]+$ ]] || return 1
	kill -0 "$wpid" 2>/dev/null || return 1
	echo "$wpid"
}

kill_watchdog() {
	if [ "$DRY_RUN" -eq 1 ]; then
		say "dry-run: would kill the watchdog recorded in $STATE_FILE"
		return 0
	fi
	local wpid
	if wpid="$(watchdog_pid)"; then
		# Kill the whole session (setsid made the watchdog its leader), so its
		# sleep child goes too.
		kill -TERM -- "-$wpid" 2>/dev/null || kill -TERM "$wpid" 2>/dev/null || true
	fi
	rm -f "$STATE_FILE"
}

# start_watchdog launches the detached revert. It runs BEFORE netem is applied,
# so no window exists in which a rule is installed without a revert scheduled.
start_watchdog() {
	local after="$1"
	local body="echo \$\$ > '$STATE_FILE'; sleep $after; nsenter -t $PID -n tc qdisc del dev $IFACE root 2>/dev/null; rm -f '$STATE_FILE'"
	if [ "$DRY_RUN" -eq 1 ]; then
		run setsid nohup sh -c "$body"
		return 0
	fi
	mkdir -p "$STATE_DIR"
	setsid nohup sh -c "$body" </dev/null >/dev/null 2>&1 &
	# Wait for the watchdog to record itself; refuse to apply anything if it
	# did not start.
	local i
	for i in 1 2 3 4 5 6 7 8 9 10; do
		watchdog_pid >/dev/null && return 0
		sleep 0.2
	done
	die "the revert watchdog did not start; nothing was applied"
}

netem_args() {
	local -a a=(netem)
	if [ -n "$DELAY" ]; then
		a+=(delay "${DELAY}ms")
		if [ -n "$JITTER" ]; then
			a+=("${JITTER}ms" distribution normal)
		fi
	fi
	[ -z "$LOSS" ] || a+=(loss "${LOSS}%")
	[ -z "$DUPLICATE" ] || a+=(duplicate "${DUPLICATE}%")
	[ -z "$REORDER" ] || a+=(reorder "${REORDER}%")
	printf '%s\n' "${a[@]}"
}

show_status() {
	if [ "$DRY_RUN" -eq 1 ]; then
		in_ns tc qdisc show dev "$IFACE"
		in_ns tc filter show dev "$IFACE"
		return 0
	fi
	echo "container $CONTAINER pid $PID, $IFACE in its own netns:"
	nsenter -t "$PID" -n tc qdisc show dev "$IFACE"
	nsenter -t "$PID" -n tc filter show dev "$IFACE" 2>/dev/null || true
	local wpid
	if wpid="$(watchdog_pid)"; then
		echo "revert watchdog: running (pid $wpid)"
	else
		echo "revert watchdog: none"
	fi
}

KEEP_ON_EXIT=0
on_exit() {
	local rc=$?
	trap - EXIT INT TERM
	if [ "$KEEP_ON_EXIT" -eq 0 ] && [ -n "$PID" ]; then
		say "reverting netem on $CONTAINER/$IFACE"
		clear_qdisc
		kill_watchdog
	fi
	exit "$rc"
}

resolve_pid

case "$CMD" in
	status)
		show_status
		;;
	clear)
		clear_qdisc
		kill_watchdog
		say "cleared netem on $CONTAINER/$IFACE"
		;;
	apply)
		if [ "$DRY_RUN" -eq 0 ] && watchdog_pid >/dev/null; then
			die "a netem-guard watchdog is already active for '$CONTAINER'; run 'clear' first"
		fi
		mapfile -t NETEM < <(netem_args)
		# Start from a clean root so a stale rule from an earlier crashed run
		# cannot make the add below fail half way.
		clear_qdisc

		# Revert path 2: from here on, ANY exit of this script reverts.
		trap on_exit EXIT
		trap 'exit 130' INT
		trap 'exit 143' TERM

		# Revert path 1: the detached watchdog, started before the rule exists.
		if [ "$DETACH" -eq 1 ]; then
			start_watchdog "$DURATION"
		else
			start_watchdog "$((DURATION + WATCHDOG_GRACE_SEC))"
		fi

		if [ -n "$UDP_PORT" ]; then
			# prio root with every TOS band mapped to 1:1 (untouched); only UDP
			# to or from the game port is classified into 1:3, where netem sits.
			in_ns tc qdisc replace dev "$IFACE" root handle 1: prio bands 3 priomap 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0
			in_ns tc qdisc add dev "$IFACE" parent 1:3 handle 30: "${NETEM[@]}"
			in_ns tc filter add dev "$IFACE" parent 1: protocol ip prio 1 u32 match ip protocol 17 0xff match ip dport "$UDP_PORT" 0xffff flowid 1:3
			in_ns tc filter add dev "$IFACE" parent 1: protocol ip prio 2 u32 match ip protocol 17 0xff match ip sport "$UDP_PORT" 0xffff flowid 1:3
		else
			in_ns tc qdisc replace dev "$IFACE" root "${NETEM[@]}"
		fi
		say "applied on $CONTAINER/$IFACE: ${NETEM[*]}${UDP_PORT:+ (UDP port $UDP_PORT only)}"

		if [ "$DETACH" -eq 1 ]; then
			KEEP_ON_EXIT=1
			say "detached: the watchdog reverts in ${DURATION}s; 'clear' reverts now"
			[ "$DRY_RUN" -eq 1 ] || show_status
			exit 0
		fi
		say "holding for ${DURATION}s (Ctrl-C reverts now)"
		if [ "$DRY_RUN" -eq 1 ]; then
			run sleep "$DURATION"
		else
			sleep "$DURATION" &
			wait $! || true
		fi
		# on_exit reverts and removes the watchdog.
		;;
esac
