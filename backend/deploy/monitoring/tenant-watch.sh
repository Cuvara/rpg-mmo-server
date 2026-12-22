#!/bin/sh
set -eu

in_dir=${TENANT_WATCH_IN:-/watch}
out_dir=${TENANT_WATCH_OUT:-/textfile}
host=${TENANT_WATCH_HOST:-127.0.0.1}
interval=${TENANT_WATCH_INTERVAL:-15}
timeout=${TENANT_WATCH_TIMEOUT:-5}
out_file="$out_dir/tenant_watch.prom"

mkdir -p "$out_dir"
run_once() {
    tmp="$out_dir/.tenant_watch.prom.$$"
    count=0
    body=''
    now=$(date +%s)
    for file in "$in_dir"/*.targets; do
        [ -f "$file" ] || continue
        tenant=${file##*/}; tenant=${tenant%.targets}
        if ! printf '%s\n' "$tenant" | grep -Eq '^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$'; then
            echo "tenant-watch: malformed tenant id in $file" >&2
            continue
        fi
        # The contract permits one line per service; malformed lines are ignored.
        while IFS=' ' read -r service port path extra || [ -n "${service:-}" ]; do
            [ -n "${service:-}" ] || continue
            if [ -z "${port:-}" ] || [ -z "${path:-}" ] || [ -n "${extra:-}" ]; then
                echo "tenant-watch: malformed line in $file" >&2; continue
            fi
            case "$service" in gameserver|gameserver-map02|gateway|nakama) ;; *) echo "tenant-watch: malformed service in $file" >&2; continue ;; esac
            case "$port" in ''|*[!0-9]*) echo "tenant-watch: malformed port in $file" >&2; continue ;; esac
            [ "$port" -ge 1 ] 2>/dev/null && [ "$port" -le 65535 ] 2>/dev/null || { echo "tenant-watch: port out of range in $file" >&2; continue; }
            case "$path" in /*) ;; *) echo "tenant-watch: malformed path in $file" >&2; continue ;; esac
            count=$((count + 1)); up=0
            if wget -q -T "$timeout" -O /dev/null "http://$host:$port$path"; then up=1; fi
            body="$body
rpg_tenant_probe_up{tenant=\"$tenant\",service=\"$service\"} $up"
        done < "$file"
    done
    {
        echo '# HELP rpg_tenant_probe_up Whether the tenant service probe succeeded.'
        echo '# TYPE rpg_tenant_probe_up gauge'
        printf '%s\n' "$body" | sed '/^$/d'
        echo '# HELP rpg_tenant_watch_targets Number of configured tenant probe targets.'
        echo '# TYPE rpg_tenant_watch_targets gauge'
        echo "rpg_tenant_watch_targets $count"
        echo '# HELP rpg_tenant_watch_last_run_timestamp_seconds Unix timestamp of the last probe run.'
        echo '# TYPE rpg_tenant_watch_last_run_timestamp_seconds gauge'
        echo "rpg_tenant_watch_last_run_timestamp_seconds $now"
    } > "$tmp"
    mv "$tmp" "$out_file"
}

while :; do
    run_once
    [ "${TENANT_WATCH_ONCE:-0}" = 1 ] && exit 0
    sleep "$interval"
done
