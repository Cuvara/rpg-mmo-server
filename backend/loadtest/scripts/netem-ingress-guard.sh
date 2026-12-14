#!/usr/bin/env bash
# Generator host only. Never run on the shared server VM.
set -euo pipefail
CMD=${1:-help}
[[ $# == 0 ]] || shift
IFACE=enp39s0
SERVER_IP= UDP_PORT=9000 DURATION= LOSS= DELAY= JITTER=
DRY_RUN=0 DETACH=0 OWNED=0 KEEP=0
STATE=/run/rpg-netem-ingress-guard
die() { echo "netem-ingress-guard: $*" >&2; exit 1; }
usage() {
    echo 'Usage: netem-ingress-guard.sh apply|status|clear [--iface NIC] [--dry-run]'
    echo ' apply: --server-ip IPV4 --duration SECONDS [--udp-port 9000]'
    echo '        [--loss PCT] [--delay MS [--jitter MS]] [--detach]'
    echo ' Duration: 1..3600 seconds; loss: 0..100 percent; delay/jitter: 0..60000 ms.'
    echo ' Foreground EXIT/INT/TERM clears; detached watchdog always clears at duration.'
}
[[ $CMD != help && $CMD != --help ]] || { usage; exit 0; }
[[ $CMD == apply || $CMD == status || $CMD == clear ]] || die 'unknown subcommand'
while (($#)); do
    case $1 in
        --dry-run) DRY_RUN=1; shift ;;
        --detach) DETACH=1; shift ;;
        --iface|--server-ip|--udp-port|--duration|--loss|--delay|--jitter)
            (($# >= 2)) || die "missing value for $1"
            case $1 in
                --iface) IFACE=$2 ;; --server-ip) SERVER_IP=$2 ;;
                --udp-port) UDP_PORT=$2 ;; --duration) DURATION=$2 ;;
                --loss) LOSS=$2 ;; --delay) DELAY=$2 ;; --jitter) JITTER=$2 ;;
            esac
            shift 2 ;;
        *) die "unknown option: $1" ;;
    esac
done
[[ $IFACE =~ ^[a-zA-Z0-9_-]{1,15}$ && $IFACE != ifb0 && $IFACE != lo ]] || die 'invalid NIC'
integer() { [[ $1 =~ ^[0-9]{1,5}$ ]] && ((10#$1 >= $2 && 10#$1 <= $3)); }
number() {
    [[ $1 =~ ^[0-9]{1,5}([.][0-9]{1,6})?$ ]] &&
        awk -v n="$1" -v bound="$2" 'BEGIN { exit !(n >= 0 && n <= bound) }'
}
integer "$UDP_PORT" 1 65535 || die 'invalid UDP port'
if [[ $CMD == apply ]]; then
    integer "$DURATION" 1 3600 || die 'duration must be 1..3600 seconds'
    DURATION=$((10#$DURATION))
    UDP_PORT=$((10#$UDP_PORT))
    [[ $SERVER_IP =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] || die 'server-ip must be IPv4'
    IFS=. read -r -a octets <<< "$SERVER_IP"
    for octet in "${octets[@]}"; do integer "$octet" 0 255 || die 'invalid IPv4 octet'; done
    # Normalize so tc does not interpret leading zeroes differently.
    printf -v SERVER_IP '%d.%d.%d.%d' "$((10#${octets[0]}))" "$((10#${octets[1]}))" "$((10#${octets[2]}))" "$((10#${octets[3]}))"
    [[ -n $LOSS || -n $DELAY ]] || die 'supply loss or delay'
    [[ -z $LOSS ]] || number "$LOSS" 100 || die 'invalid loss percentage'
    [[ -z $DELAY ]] || number "$DELAY" 60000 || die 'invalid delay milliseconds'
    [[ -z $JITTER ]] || { [[ -n $DELAY ]] && number "$JITTER" 60000; } || die 'jitter needs delay and valid milliseconds'
fi
run() {
    if ((DRY_RUN)); then printf '+ '; printf '%q ' "$@"; printf '\n'; else "$@"; fi
}
status() {
    run tc qdisc show dev "$IFACE"
    run tc filter show dev "$IFACE" parent ffff:
    if ((DRY_RUN)) || ip link show dev ifb0 &>/dev/null; then
        run tc qdisc show dev ifb0
        run tc filter show dev ifb0 parent 1:
    else
        echo 'ifb0: absent'
    fi
}
if ((!DRY_RUN)); then
    ((EUID == 0)) || die 'run as root on the generator VM'
    for tool in tc ip flock setsid nohup modprobe; do command -v "$tool" >/dev/null || die "missing $tool"; done
    [[ $(readlink /proc/self/ns/net) == "$(readlink /proc/1/ns/net)" ]] || die 'requires generator host network namespace'
    ip link show dev "$IFACE" >/dev/null
    exec 9>/run/rpg-netem-ingress-guard.lock
    flock -x 9
fi
[[ $CMD != status ]] || { status; exit 0; }
cleanup() {
    # State is created only after refusing all pre-existing ingress/ifb rules.
    if ((DRY_RUN)); then
        run tc qdisc del dev "$IFACE" ingress
        run ip link del dev ifb0
    elif [[ -d $STATE ]]; then
        # A foreground parent's deadline can finish just after its watchdog.
        # Never let that old parent clear a newly started cell's state.
        if [[ -n ${TOKEN:-} && $(cat "$STATE/token") != "$TOKEN" ]]; then return 0; fi
        local saved_iface
        read -r saved_iface < "$STATE/iface"
        [[ $saved_iface == "$IFACE" ]] || die 'state belongs to another NIC'
        tc qdisc del dev "$IFACE" ingress 2>/dev/null || true
        ip link del dev ifb0 2>/dev/null || true
        # Keep the state if removal failed, so clear can be retried.
        if tc qdisc show dev "$IFACE" | grep -Eq 'qdisc (ingress|clsact) ' || ip link show dev ifb0 &>/dev/null; then
            echo 'cleanup incomplete; retained ownership state' >&2
            return 1
        fi
        rm -f "$STATE/iface" "$STATE/token" "$STATE/ready"
        rmdir "$STATE"
    else
        echo 'no owned rule; nothing removed'
    fi
}
[[ $CMD != clear ]] || { cleanup; status; exit 0; }
if ((!DRY_RUN)); then
    [[ ! -e $STATE ]] || die 'existing guard state; clear first'
    ! ip link show dev ifb0 &>/dev/null || die 'ifb0 already exists; refusing to replace it'
    ! tc qdisc show dev "$IFACE" | grep -Eq 'qdisc (ingress|clsact) ' || die 'ingress rule already exists'
    [[ -z $(tc filter show dev "$IFACE" ingress) ]] || die 'ingress filter already exists'
    umask 077
    mkdir "$STATE"
    printf '%s\n' "$IFACE" > "$STATE/iface"
    TOKEN="$$-$RANDOM-$RANDOM"
    printf '%s\n' "$TOKEN" > "$STATE/token"
fi
OWNED=1
on_exit() {
    local rc=$?
    trap - EXIT INT TERM
    if ((OWNED && !KEEP)); then
        if ((!DRY_RUN)); then flock -x 9; fi
        cleanup || rc=1
    fi
    exit "$rc"
}
trap on_exit EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
# FD 9 must be closed in the watchdog: the parent owns the setup lock.
# Token check prevents an old watchdog deleting a later cell's rules.
WATCHDOG='state=$1; token=$2; iface=$3; duration=$4
printf ready > "$state/ready"
sleep "$duration"
exec 9>/run/rpg-netem-ingress-guard.lock
flock -x 9
[ -f "$state/token" ] && [ "$(cat "$state/token")" = "$token" ] || exit 0
tc qdisc del dev "$iface" ingress 2>/dev/null || true
ip link del dev ifb0 2>/dev/null || true
if tc qdisc show dev "$iface" | grep -Eq "qdisc (ingress|clsact) " || ip link show dev ifb0 >/dev/null 2>&1; then exit 1; fi
rm -f "$state/iface" "$state/token" "$state/ready"
rmdir "$state"'
if ((DRY_RUN)); then
    run setsid nohup bash -c "$WATCHDOG" watchdog "$STATE" '<cell-token>' "$IFACE" "$DURATION"
else
    setsid nohup bash -c "$WATCHDOG" watchdog "$STATE" "$TOKEN" "$IFACE" "$DURATION" 9>&- </dev/null >/dev/null 2>&1 &
    for _ in {1..50}; do [[ ! -f $STATE/ready ]] || break; sleep 0.02; done
    [[ -f $STATE/ready ]] || die 'watchdog failed to arm; nothing applied'
fi
run modprobe ifb numifbs=0
run modprobe sch_netem
run ip link add ifb0 type ifb
run ip link set dev ifb0 up
run tc qdisc add dev ifb0 root handle 1: prio bands 3 priomap 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0
NETEM=(netem)
[[ -z $DELAY ]] || NETEM+=(delay "${DELAY}ms")
[[ -z $JITTER ]] || NETEM+=("${JITTER}ms" distribution normal)
[[ -z $LOSS ]] || NETEM+=(loss "${LOSS}%")
run tc qdisc add dev ifb0 parent 1:3 handle 30: "${NETEM[@]}"
run tc filter add dev ifb0 parent 1: protocol ip prio 1 u32 match ip protocol 17 0xff match ip src "$SERVER_IP/32" match ip sport "$UDP_PORT" 0xffff flowid 1:3
run tc qdisc add dev "$IFACE" handle ffff: ingress
run tc filter add dev "$IFACE" parent ffff: protocol ip prio 1 u32 match ip protocol 17 0xff match ip src "$SERVER_IP/32" match ip sport "$UDP_PORT" 0xffff action mirred egress redirect dev ifb0
status
if ((!DRY_RUN)); then flock -u 9; fi
if ((DETACH)); then
    KEEP=1
    echo "detached; watchdog clears within ${DURATION}s of arming"
else
    if ((DRY_RUN)); then run sleep "$DURATION"; else sleep "$DURATION" & wait $!; flock -x 9; fi
fi
