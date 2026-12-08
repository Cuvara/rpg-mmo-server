#!/usr/bin/env bash
#
# offsite-restore.sh — fetch an encrypted off-host backup set written by
# offsite-backup.sh, verify it, decrypt it, and hand the dumps to restore.sh and
# redis-restore.sh.
#
# The ciphertexts are checked against the set's manifest.txt (byte size AND
# sha256) BEFORE anything is decrypted; any mismatch stops the run and nothing
# is decrypted. The age identity (private key) is given by path only and never
# needs to live on the VM: bring it for the restore, remove it afterwards.
#
# NOT DESTRUCTIVE BY DEFAULT: without --yes it downloads, verifies and decrypts
# into OUT_DIR, prints the restore commands and runs none of them. With --yes it
# runs them in order meta, gamestate, redis, and those restores replace the LIVE
# databases (restore.sh --yes, redis-restore.sh --mode live --yes).
#
# Usage:
#   db/offsite-restore.sh --list
#   db/offsite-restore.sh --set latest --identity ~/rpg-offsite.agekey
#   db/offsite-restore.sh --set 20261208T030000Z --identity KEY --dir /srv/restore --yes
#
# Flags:
#   --list           list complete sets (those with manifest.txt), newest first
#   --set ID         SET_ID (YYYYMMDDTHHMMSSZ) or "latest"
#   --identity FILE  age identity file (private key); must exist and be readable
#   --dir DIR        where to download and decrypt (default: a new private
#                    mktemp -d; it is kept so the printed commands can use it)
#   --yes            run the restores (DESTRUCTIVE to the live databases)
#   -h, --help       this text
#
# Environment:
#   OFFSITE_S3_URI       required; s3://bucket/prefix (one trailing slash stripped)
#   OFFSITE_S3_ENDPOINT  optional; S3 API endpoint for R2, B2, MinIO (--endpoint-url)
#   TMPDIR               where the default OUT_DIR is created; needs room for the
#                        ciphertexts and the decrypted dumps of one set
#   Credentials: only the standard AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY /
#   AWS_SESSION_TOKEN / AWS_DEFAULT_REGION / AWS_PROFILE or the instance role.
#   Never as arguments; this script never prints them.
#   The restore.sh / redis-restore.sh environment (containers, kube context,
#   DB_CONNECTION_MODE) passes through to them unchanged.
#   Test seams (not for operators): OFFSITE_AGE_CMD, OFFSITE_AWS_CMD,
#   OFFSITE_RESTORE_CMD, OFFSITE_REDIS_RESTORE_CMD.
#
# Exit codes: 0 ok, 1 failure, 2 bad usage.
#
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"

LIST=0
SET_ARG=""
IDENTITY=""
OUT_DIR=""
CONFIRMED=0
S3_URI="${OFFSITE_S3_URI:-}"
S3_ENDPOINT="${OFFSITE_S3_ENDPOINT:-}"

# ---------------------------------------------------------------- log helpers
log() { echo "[offsite-restore] $*"; }
warn() { echo "[offsite-restore] WARNING: $*" >&2; }
die() {
	echo "[offsite-restore] ERROR: $*" >&2
	exit 1
}
usage_error() {
	echo "[offsite-restore] ERROR: $* (try --help)" >&2
	exit 2
}

# ---------------------------------------------------------------- arg parsing
while [ $# -gt 0 ]; do
	case "$1" in
	--list)
		LIST=1
		shift
		;;
	--set)
		[ $# -ge 2 ] && [ -n "$2" ] || usage_error "--set needs a SET_ID or 'latest'"
		SET_ARG="$2"
		shift 2
		;;
	--identity)
		[ $# -ge 2 ] && [ -n "$2" ] || usage_error "--identity needs a path to an age identity file"
		IDENTITY="$2"
		shift 2
		;;
	--dir)
		[ $# -ge 2 ] && [ -n "$2" ] || usage_error "--dir needs a path"
		OUT_DIR="$2"
		shift 2
		;;
	--yes)
		CONFIRMED=1
		shift
		;;
	-h | --help)
		awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "${BASH_SOURCE[0]}"
		exit 0
		;;
	*)
		usage_error "unknown flag: $1"
		;;
	esac
done

STAMP_RE='^[0-9]{8}T[0-9]{6}Z$'

if [ "$LIST" -eq 1 ]; then
	[ -z "$SET_ARG$IDENTITY$OUT_DIR" ] && [ "$CONFIRMED" -eq 0 ] ||
		usage_error "--list takes no other flag"
else
	[ -n "$SET_ARG" ] || usage_error "--set is required (or use --list)"
	[ -n "$IDENTITY" ] || usage_error "--identity is required (path to the age identity file)"
	[ "$SET_ARG" = latest ] || [[ "$SET_ARG" =~ $STAMP_RE ]] ||
		usage_error "--set must be 'latest' or a SET_ID like 20261208T030000Z (got '$SET_ARG')"
fi

# --------------------------------------------------------------- config check
[ -n "$S3_URI" ] || die "config: OFFSITE_S3_URI is not set (e.g. s3://bucket/rpg-mmo/<tenant>)"
S3_URI="${S3_URI%/}"
[[ "$S3_URI" =~ ^s3://[^/[:space:]]+(/[^[:space:]]*)?$ ]] ||
	die "config: OFFSITE_S3_URI must look like s3://bucket[/prefix] (got '$S3_URI')"

# Tools. The seams are word-split on purpose (like PSQL_CMD in the db tests).
read -r -a AWS_CMD <<<"${OFFSITE_AWS_CMD:-aws}"
[ "${#AWS_CMD[@]}" -gt 0 ] || die "tools: OFFSITE_AWS_CMD is empty"
command -v "${AWS_CMD[0]}" >/dev/null 2>&1 ||
	die "tools: aws CLI not found ('${AWS_CMD[0]}'); install AWS CLI v2"

if [ "$LIST" -eq 0 ]; then
	read -r -a AGE_CMD <<<"${OFFSITE_AGE_CMD:-age}"
	[ "${#AGE_CMD[@]}" -gt 0 ] || die "tools: OFFSITE_AGE_CMD is empty"
	command -v "${AGE_CMD[0]}" >/dev/null 2>&1 ||
		die "tools: age not found ('${AGE_CMD[0]}'); install it from https://age-encryption.org"
	command -v sha256sum >/dev/null 2>&1 || die "tools: sha256sum not found (coreutils)"
	# Seams are word-split; the defaults are kept whole so a path with spaces works.
	RESTORE_CMD=("$SCRIPT_DIR/restore.sh")
	REDIS_RESTORE_CMD=("$SCRIPT_DIR/redis-restore.sh")
	[ -z "${OFFSITE_RESTORE_CMD+x}" ] || read -r -a RESTORE_CMD <<<"$OFFSITE_RESTORE_CMD"
	[ -z "${OFFSITE_REDIS_RESTORE_CMD+x}" ] || read -r -a REDIS_RESTORE_CMD <<<"$OFFSITE_REDIS_RESTORE_CMD"
	[ "${#RESTORE_CMD[@]}" -gt 0 ] || die "tools: OFFSITE_RESTORE_CMD is empty"
	[ "${#REDIS_RESTORE_CMD[@]}" -gt 0 ] || die "tools: OFFSITE_REDIS_RESTORE_CMD is empty"

	# Identity by path only; checked before anything is downloaded.
	[ -f "$IDENTITY" ] || die "identity: '$IDENTITY' does not exist or is not a regular file"
	[ -r "$IDENTITY" ] || die "identity: '$IDENTITY' is not readable by $(id -un 2>/dev/null || echo this user)"
fi

# Every aws call gets --endpoint-url when one is configured, so the same CLI
# reaches AWS S3, Cloudflare R2, Backblaze B2 and MinIO.
aws_run() {
	if [ -n "$S3_ENDPOINT" ]; then
		"${AWS_CMD[@]}" "$@" --endpoint-url "$S3_ENDPOINT"
	else
		"${AWS_CMD[@]}" "$@"
	fi
}

# aws_ls <uri> -> stdout. `aws s3 ls` exits 1 with no output when nothing
# matches; that is an empty listing. Exit non-zero with stderr is an error.
aws_ls() {
	local out err rc=0
	err="$(mktemp)"
	out="$(aws_run s3 ls "$1" 2>"$err")" || rc=$?
	if [ "$rc" -ne 0 ] && [ -s "$err" ]; then
		cat "$err" >&2
		rm -f "$err"
		return 1
	fi
	rm -f "$err"
	printf '%s\n' "$out"
}

# complete_sets -> stdout: "<SET_ID> <file count>" per set that has a
# manifest.txt, newest first. Prefixes not shaped like a SET_ID are ignored.
complete_sets() {
	local top sid objs count
	top="$(aws_ls "$S3_URI/")" || return 1
	while IFS= read -r sid; do
		[ -n "$sid" ] || continue
		objs="$(aws_ls "$S3_URI/$sid/")" || return 1
		objs="$(printf '%s\n' "$objs" | awk '$1 != "PRE" && NF >= 4 { print $4 }')"
		grep -qx 'manifest.txt' <<<"$objs" || continue
		count="$(grep -c '\.age$' <<<"$objs" || true)"
		printf '%s %s\n' "$sid" "$count"
	done < <(printf '%s\n' "$top" | awk '$1 == "PRE" { print $2 }' |
		{ grep -E '^[0-9]{8}T[0-9]{6}Z/$' || true; } | sed 's#/$##' | LC_ALL=C sort -r)
}

# ---------------------------------------------------------------------- list
if [ "$LIST" -eq 1 ]; then
	sets="$(complete_sets)" || die "list: could not list $S3_URI/ (check credentials and endpoint)"
	if [ -z "$sets" ]; then
		log "no complete backup set under $S3_URI/"
		exit 0
	fi
	log "complete backup sets under $S3_URI/ (newest first):"
	while read -r sid count; do
		echo "$sid  $count file(s)"
	done <<<"$sets"
	exit 0
fi

# --------------------------------------------------------------- choose set
if [ "$SET_ARG" = latest ]; then
	sets="$(complete_sets)" || die "list: could not list $S3_URI/ (check credentials and endpoint)"
	[ -n "$sets" ] || die "list: no complete backup set under $S3_URI/"
	SET_ID="$(head -n 1 <<<"$sets" | cut -d' ' -f1)"
	log "latest complete set: $SET_ID"
else
	SET_ID="$SET_ARG"
fi

# ------------------------------------------------------------------ out dir
umask 077
CREATED_OUT=0
if [ -z "$OUT_DIR" ]; then
	OUT_DIR="$(mktemp -d)" || die "out: mktemp -d failed"
	CREATED_OUT=1
elif [ ! -e "$OUT_DIR" ]; then
	mkdir -p -- "$OUT_DIR" || die "out: cannot create $OUT_DIR"
	CREATED_OUT=1
fi
[ -d "$OUT_DIR" ] && [ -w "$OUT_DIR" ] || die "out: $OUT_DIR is not a writable directory"
[ "$CREATED_OUT" -eq 0 ] || chmod 700 "$OUT_DIR"
OUT_DIR="$(cd -- "$OUT_DIR" && pwd)"

# On failure, remove every plaintext this run decrypted, and the whole dir if
# this run created it. On success everything stays for the restore commands.
DECRYPTED=()
DONE=0
on_exit() {
	[ "$DONE" -eq 0 ] || return 0
	local f
	for f in "${DECRYPTED[@]+"${DECRYPTED[@]}"}"; do rm -f -- "$f"; done
	[ "$CREATED_OUT" -eq 0 ] || rm -rf -- "$OUT_DIR"
}
trap on_exit EXIT

log "set: $S3_URI/$SET_ID/$([ -n "$S3_ENDPOINT" ] && echo " (endpoint $S3_ENDPOINT)")"
log "out: $OUT_DIR"

# ------------------------------------------------------------ manifest
MANIFEST="$OUT_DIR/manifest.txt"
aws_run s3 cp --only-show-errors "$S3_URI/$SET_ID/manifest.txt" "$MANIFEST" ||
	die "download: no manifest.txt in $S3_URI/$SET_ID/ (unknown or incomplete set; see --list)"

first=""
IFS= read -r first <"$MANIFEST" || true
[ "$first" = "# rpg-mmo offsite backup set" ] || die "manifest: not an offsite backup manifest"
grep -qx 'format=1' "$MANIFEST" || die "manifest: unsupported format (want format=1)"
grep -qx "set_id=$SET_ID" "$MANIFEST" || die "manifest: set_id does not match $SET_ID"

# file=<name>.age sha256=<hex> bytes=<n> source=<name>. Names are checked
# against the dump naming of backup.sh / redis-backup.sh, so nothing in the
# manifest can steer a download or a decrypt outside OUT_DIR.
NAMES=() SUMS=() SIZES=() SOURCES=()
META_SRC="" GAME_SRC="" REDIS_SRC=""
FILE_RE='^file=([^ ]+) sha256=([0-9a-f]{64}) bytes=([0-9]+) source=([^ ]+)$'
NAME_RE='^((meta|gamestate)-[0-9]{8}T[0-9]{6}Z\.dump|redis-[0-9]{8}T[0-9]{6}Z\.rdb)$'
while IFS= read -r line; do
	case "$line" in file=*) ;; *) continue ;; esac
	[[ "$line" =~ $FILE_RE ]] || die "manifest: malformed line: $line"
	name="${BASH_REMATCH[1]}" sum="${BASH_REMATCH[2]}" bytes="${BASH_REMATCH[3]}" src="${BASH_REMATCH[4]}"
	[[ "$src" =~ $NAME_RE ]] || die "manifest: unexpected source name '$src'"
	[ "$name" = "$src.age" ] || die "manifest: file '$name' does not match source '$src'"
	case "$src" in
	meta-*) [ -z "$META_SRC" ] || die "manifest: two meta dumps"; META_SRC="$src" ;;
	gamestate-*) [ -z "$GAME_SRC" ] || die "manifest: two gamestate dumps"; GAME_SRC="$src" ;;
	redis-*) [ -z "$REDIS_SRC" ] || die "manifest: two redis snapshots"; REDIS_SRC="$src" ;;
	esac
	NAMES+=("$name") SUMS+=("$sum") SIZES+=("$bytes") SOURCES+=("$src")
done <"$MANIFEST"
[ -n "$META_SRC" ] || die "manifest: no meta dump listed"
[ -n "$GAME_SRC" ] || die "manifest: no gamestate dump listed"
log "manifest: ${#NAMES[@]} file(s), git_sha=$(sed -n 's/^git_sha=//p' "$MANIFEST" | head -n 1)"

# ----------------------------------------------------------- download + verify
file_size() { wc -c <"$1" | tr -d '[:space:]'; }

for i in "${!NAMES[@]}"; do
	name="${NAMES[$i]}"
	aws_run s3 cp --only-show-errors "$S3_URI/$SET_ID/$name" "$OUT_DIR/$name" ||
		die "download: aws s3 cp failed for $name"
done

# Every ciphertext is verified before the first decrypt: a set with one bad
# object yields no plaintext at all.
for i in "${!NAMES[@]}"; do
	name="${NAMES[$i]}"
	got="$(file_size "$OUT_DIR/$name")"
	[ "$got" = "${SIZES[$i]}" ] ||
		die "verify: size mismatch for $name (downloaded $got bytes, manifest ${SIZES[$i]}); nothing decrypted"
	got="$(sha256sum "$OUT_DIR/$name" | cut -d' ' -f1)"
	[ "$got" = "${SUMS[$i]}" ] ||
		die "verify: sha256 mismatch for $name (downloaded $got, manifest ${SUMS[$i]}); nothing decrypted"
	log "  verified: $name (${SIZES[$i]} bytes, sha256 ok)"
done

# ------------------------------------------------------------------ decrypt
for i in "${!NAMES[@]}"; do
	name="${NAMES[$i]}" src="${SOURCES[$i]}"
	DECRYPTED+=("$OUT_DIR/$src")
	"${AGE_CMD[@]}" -d -i "$IDENTITY" -o "$OUT_DIR/$src" "$OUT_DIR/$name" ||
		die "decrypt: age -d failed for $name (wrong identity?)"
	[ -s "$OUT_DIR/$src" ] || die "decrypt: age produced an empty file for $name"
	log "  decrypted: $src ($(file_size "$OUT_DIR/$src") bytes)"
done
DONE=1

# ------------------------------------------------------------------ restore
CMD_META=("${RESTORE_CMD[@]}" --file "$OUT_DIR/$META_SRC" --db meta --yes)
CMD_GAME=("${RESTORE_CMD[@]}" --file "$OUT_DIR/$GAME_SRC" --db gamestate --yes)
CMD_REDIS=("${REDIS_RESTORE_CMD[@]}" --file "$OUT_DIR/${REDIS_SRC:-none}" --mode live --yes)
STEPS=(meta gamestate)
[ -z "$REDIS_SRC" ] || STEPS+=(redis)

print_cmd() { printf '%q ' "$@" | sed 's/ $//'; }

log "restore commands (meta, gamestate$([ -n "$REDIS_SRC" ] && echo ', redis')):"
echo "  $(print_cmd "${CMD_META[@]}")"
echo "  $(print_cmd "${CMD_GAME[@]}")"
if [ -n "$REDIS_SRC" ]; then
	echo "  $(print_cmd "${CMD_REDIS[@]}")"
else
	log "  (set has no Redis snapshot; Redis is not restored)"
fi

if [ "$CONFIRMED" -ne 1 ]; then
	log "not run: pass --yes (DESTRUCTIVE: replaces the live databases)"
	log "decrypted dumps stay in $OUT_DIR; delete it when done"
	exit 0
fi

for step in "${STEPS[@]}"; do
	log "running restore: $step"
	case "$step" in
	meta) "${CMD_META[@]}" || die "restore: meta restore failed (gamestate and redis not run)" ;;
	gamestate) "${CMD_GAME[@]}" || die "restore: gamestate restore failed (meta already restored; redis not run)" ;;
	redis) "${CMD_REDIS[@]}" || die "restore: redis restore failed (meta and gamestate already restored)" ;;
	esac
done
log "done: set $SET_ID restored; decrypted dumps stay in $OUT_DIR; delete it when done"
