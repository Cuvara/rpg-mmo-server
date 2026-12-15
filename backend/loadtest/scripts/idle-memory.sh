#!/usr/bin/env bash
# Idle (or externally loaded) memory sampler for game server containers (#557).
#
# Starts one container per map id with the compose hardening and the I1 limits
# (1 vCPU, 256 MiB, read-only root, tmpfs /tmp 16m, user 65532, cap_drop ALL),
# then samples every INTERVAL seconds, per container:
#   - `docker stats` memory (what I1 and TIER-SIZING quote)
#   - cgroup v2 memory.current and memory.stat anon / file / shmem / kernel
#     (separates the process's own memory from page cache)
#   - /metrics gameserver_gc_heap_bytes, gameserver_gc_allocated_bytes_total,
#     gameserver_gc_collections_total{generation}, gameserver_process_working_set_bytes
#   - /status entities and players
#
# Usage:
#   scripts/idle-memory.sh <run id> <minutes> <outdir> [map_id ...]
# Env:
#   IMAGE     image to run (default rpg-mmo/gameserver-dotnet:dev)
#   INTERVAL  seconds between samples (default 30)
#   EXTRA_ENV space-separated KEY=VALUE pairs passed to every container
#   KEEP=1    leave the containers running at the end
#   PORT_BASE first host port for /metrics (default 19101, +1 per map)
#   GAME_PORT_BASE first host UDP port for the game port 9000 (default 19001,
#             +1 per map), so a loadtest can join with -join direct
#   SECRET    JOIN_TOKEN_SECRET of the containers (default idle-memory-not-a-secret)
#   READY_TIMEOUT seconds to wait for each container's /status before sampling
#             (default 60); a container that never answers fails the run
#
# No Redis, Postgres or Nakama: the server runs on its in-memory defaults. Sealed
# is off (pass -sealed=false to a loadtest, which is its default). Output: <outdir>/<run id>/samples.tsv plus each
# container's inspect, first and last /status and the full log.
#
# A scrape that fails during sampling (container gone, /status or /metrics empty) is a recorded
# gap, not an abort: the affected columns read NA (or stay empty for a missing metric) and a note
# goes to stderr. On any exit, including INT and TERM, the logs of the containers this run
# started are written to <outdir>/<run id>/ and the containers are removed (unless KEEP=1).
set -euo pipefail

RUN_ID="${1:?usage: idle-memory.sh <run id> <minutes> <outdir> [map_id ...]}"
MINUTES="${2:?}"
OUTROOT="${3:?}"
shift 3
MAPS=("$@")
[ "${#MAPS[@]}" -gt 0 ] || MAPS=(map_01 map_02)

IMAGE="${IMAGE:-rpg-mmo/gameserver-dotnet:dev}"
INTERVAL="${INTERVAL:-30}"
DOCKER="${DOCKER:-docker}"
OUT="$OUTROOT/$RUN_ID"
mkdir -p "$OUT"

names=()
ports=()
created=() # container names this run started, in "name:map" pairs, for the exit trap

cleanup() {
	local rc=$? entry n m
	trap - EXIT INT TERM
	for entry in "${created[@]+"${created[@]}"}"; do
		n="${entry%%:*}"
		m="${entry#*:}"
		"$DOCKER" logs "$n" >"$OUT/gameserver-${m}.log" 2>&1 || true
		[ "${KEEP:-0}" = 1 ] || "$DOCKER" rm -f "$n" >/dev/null 2>&1 || true
	done
	exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

port="${PORT_BASE:-19101}"
gport="${GAME_PORT_BASE:-19001}"
for map in "${MAPS[@]}"; do
	name="m557-${RUN_ID}-${map}"
	envs=(-e "JOIN_TOKEN_SECRET=${SECRET:-idle-memory-not-a-secret}" -e GAMESERVER_ADDR=:9000
		-e GAMESERVER_MODE=map -e "GAMESERVER_MAP_ID=$map" -e "GAMESERVER_ID=gs-$map"
		-e GAMESERVER_SEALED=off -e SIM_CRITICAL_HZ=60 -e SIM_WORLD_HZ=15 -e SIM_BACKGROUND_HZ=5)
	for kv in ${EXTRA_ENV:-}; do envs+=(-e "$kv"); done
	"$DOCKER" rm -f "$name" >/dev/null 2>&1 || true
	created+=("$name:$map") # before `run`, so a failed or interrupted start is still cleaned up
	"$DOCKER" run -d --name "$name" --cpus 1.0 --memory 256m --pids-limit 256 \
		--user 65532:65532 --read-only --tmpfs /tmp:rw,noexec,nosuid,nodev,size=16m \
		--cap-drop ALL --security-opt no-new-privileges \
		-p "127.0.0.1:${port}:9101" -p "127.0.0.1:${gport}:9000/udp" "${envs[@]}" "$IMAGE" >/dev/null
	names+=("$name")
	ports+=("$port")
	port=$((port + 1))
	gport=$((gport + 1))
done

for i in "${!names[@]}"; do
	"$DOCKER" inspect "${names[$i]}" >"$OUT/inspect-${MAPS[$i]}.json"
done

# Wait for /status of every container, bounded. A container that never answers is a failed run
# with a clear message, not a table of empty samples.
READY_TIMEOUT="${READY_TIMEOUT:-60}"
for i in "${!names[@]}"; do
	deadline=$(($(date +%s) + READY_TIMEOUT))
	until curl -sf --max-time 2 "http://127.0.0.1:${ports[$i]}/status" >/dev/null 2>&1; do
		if [ "$(date +%s)" -ge "$deadline" ]; then
			echo "idle-memory: ${names[$i]} (${MAPS[$i]}) did not answer /status on 127.0.0.1:${ports[$i]} within ${READY_TIMEOUT}s; check $OUT/gameserver-${MAPS[$i]}.log" >&2
			exit 1
		fi
		sleep 1
	done
done

metric() { # <metrics text> <regex> -> first value or NA
	printf '%s\n' "$1" | grep -E "$2" | grep -v '^#' | head -1 | awk '{print $NF}' || true
}
memstat() { # <memory.stat text> <key>
	printf '%s\n' "$1" | awk -v k="$2" '$1==k{print $2}'
}

printf 't_utc\telapsed_s\tmap\tdocker_mem\tcg_current\tcg_anon\tcg_file\tcg_shmem\tcg_kernel\tgc_heap\tgc_alloc_total\tgc0\tgc1\tgc2\tworking_set\tentities\tplayers\n' >"$OUT/samples.tsv"

start=$(date +%s)
end=$((start + MINUTES * 60))
first=1
while :; do
	now=$(date +%s)
	ts=$(date -u +%Y-%m-%dT%H:%M:%SZ)
	stats=$("$DOCKER" stats --no-stream --format '{{.Name}} {{.MemUsage}}' "${names[@]}" 2>/dev/null || true)
	for i in "${!names[@]}"; do
		n="${names[$i]}"
		p="${ports[$i]}"
		dm=$(printf '%s\n' "$stats" | awk -v n="$n" '$1==n{print $2}')
		cur=$("$DOCKER" exec "$n" sh -c 'cat /sys/fs/cgroup/memory.current' 2>/dev/null || echo NA)
		ms=$("$DOCKER" exec "$n" sh -c 'cat /sys/fs/cgroup/memory.stat' 2>/dev/null || true)
		m=$(curl -s --max-time 5 "http://127.0.0.1:${p}/metrics" || true)
		s=$(curl -s --max-time 5 "http://127.0.0.1:${p}/status" || true)
		[ "$first" = 1 ] && printf '%s\n' "$s" >"$OUT/status-first-${MAPS[$i]}.json"
		printf '%s\n' "$s" >"$OUT/status-last-${MAPS[$i]}.json"
		# `|| true`: with pipefail a status body without the field must read NA, not abort the run
		ent=$(printf '%s' "$s" | grep -o '"entities":[0-9]*' | head -1 | cut -d: -f2 || true)
		ply=$(printf '%s' "$s" | grep -o '"players_online":[0-9]*' | head -1 | cut -d: -f2 || true)
		[ -n "$s" ] || echo "idle-memory: WARN no /status from $n (${MAPS[$i]}) at t=$((now - start))s; entities and players recorded as NA" >&2
		[ -n "$m" ] || echo "idle-memory: WARN no /metrics from $n (${MAPS[$i]}) at t=$((now - start))s; metric columns left empty" >&2
		printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' \
			"$ts" "$((now - start))" "${MAPS[$i]}" "${dm:-NA}" "$cur" \
			"$(memstat "$ms" anon)" "$(memstat "$ms" file)" "$(memstat "$ms" shmem)" "$(memstat "$ms" kernel)" \
			"$(metric "$m" '^gameserver_gc_heap_bytes')" \
			"$(metric "$m" '^gameserver_gc_allocated_bytes_total')" \
			"$(metric "$m" '^gameserver_gc_collections_total\{.*generation="0"')" \
			"$(metric "$m" '^gameserver_gc_collections_total\{.*generation="1"')" \
			"$(metric "$m" '^gameserver_gc_collections_total\{.*generation="2"')" \
			"$(metric "$m" '^gameserver_process_working_set_bytes')" \
			"${ent:-NA}" "${ply:-NA}" >>"$OUT/samples.tsv"
	done
	first=0
	[ "$now" -ge "$end" ] && break
	sleep "$INTERVAL"
done

echo "samples: $OUT/samples.tsv"
# Logs and container removal happen in the EXIT trap (cleanup), also on failure or a signal.
