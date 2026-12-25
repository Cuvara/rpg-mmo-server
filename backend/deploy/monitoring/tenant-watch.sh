#!/bin/sh
set -eu

# Space-separated registry dirs. /watch is the operator tree, /watch-platform the
# control plane runner tree (compose mounts both; on a host without
# TENANT_PLATFORM_DIR they are the same dir). A missing dir is skipped, the first
# dir wins when two dirs hold the same tenant id.
in_dirs=${TENANT_WATCH_IN:-/watch /watch-platform}
out_dir=${TENANT_WATCH_OUT:-/textfile}
host=${TENANT_WATCH_HOST:-127.0.0.1}
interval=${TENANT_WATCH_INTERVAL:-15}
timeout=${TENANT_WATCH_TIMEOUT:-5}
out_file="$out_dir/tenant_watch.prom"

# A failed run (full disk, unwritable dir, failed mv) must not end the loop:
# docker does not retry a failed automatic restart, so exiting here leaves the
# container stopped for good. The old tenant_watch.prom stays; its stale
# last_run timestamp is the signal.
run_once() {
    tmp="$out_dir/.tenant_watch.prom.$$"
    mkdir -p "$out_dir" || return 1
    count=0
    body=''
    seen=''
    now=$(date +%s)
    for in_dir in $in_dirs; do
    for file in "$in_dir"/*.targets; do
        [ -f "$file" ] || continue
        tenant=${file##*/}; tenant=${tenant%.targets}
        if ! printf '%s\n' "$tenant" | grep -Eq '^[a-z0-9]([a-z0-9-]{0,22}[a-z0-9])?$'; then
            echo "tenant-watch: malformed tenant id in $file" >&2
            continue
        fi
        # Probe each tenant id once. A later dir with the same id is skipped;
        # identical content (the same dir mounted twice) is skipped silently.
        first=$(printf '%s\n' "$seen" | while IFS=' ' read -r seen_id seen_file; do
            if [ "$seen_id" = "$tenant" ]; then printf '%s\n' "$seen_file"; break; fi
        done)
        if [ -n "$first" ]; then
            cmp -s "$first" "$file" 2>/dev/null || echo "tenant-watch: duplicate tenant id $tenant in $file ignored, using $first" >&2
            continue
        fi
        seen="$seen
$tenant $file"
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
    done
    content=$(
        echo '# HELP rpg_tenant_probe_up Whether the tenant service probe succeeded.'
        echo '# TYPE rpg_tenant_probe_up gauge'
        printf '%s\n' "$body" | sed '/^$/d'
        echo '# HELP rpg_tenant_watch_targets Number of configured tenant probe targets.'
        echo '# TYPE rpg_tenant_watch_targets gauge'
        echo "rpg_tenant_watch_targets $count"
        echo '# HELP rpg_tenant_watch_last_run_timestamp_seconds Unix timestamp of the last probe run.'
        echo '# TYPE rpg_tenant_watch_last_run_timestamp_seconds gauge'
        echo "rpg_tenant_watch_last_run_timestamp_seconds $now"
    ) || return 1
    # One write with its status checked: set -e does not apply inside a
    # function called from an if.
    printf '%s\n' "$content" > "$tmp" || { rm -f "$tmp" || :; return 1; }
    mv "$tmp" "$out_file" || { rm -f "$tmp" || :; return 1; }
}

while :; do
    if run_once; then :; else
        [ "${TENANT_WATCH_ONCE:-0}" = 1 ] && exit 1
        echo "tenant-watch: run failed, retrying in ${interval}s" >&2 || :
    fi
    [ "${TENANT_WATCH_ONCE:-0}" = 1 ] && exit 0
    sleep "$interval" || sleep 1 || :
done
