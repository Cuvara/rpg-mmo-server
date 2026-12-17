#!/usr/bin/env bash
#
# offsite-backup.sh — copy the newest local backup set off the host, encrypted
# with age BEFORE it leaves the host, into an S3-compatible bucket.
#
# backup.sh and redis-backup.sh write dumps to a directory on the same VM, so
# losing the VM loses the backups too. This script takes the newest dump of each
# kind, encrypts every file to one or more age PUBLIC keys (the private key
# never lives on the VM), uploads the ciphertexts plus a manifest, verifies each
# upload by size, and prunes remote sets older than the retention window.
#
# DRY RUN BY DEFAULT: without --apply it validates config and tools, prints the
# plan (local files, target keys, remote sets retention would delete) and
# changes nothing remote. Listing the bucket for the prune plan is read-only.
#
# Usage:
#   db/offsite-backup.sh                  # dry run: print the plan
#   db/offsite-backup.sh --apply          # encrypt, upload, verify, prune
#   db/offsite-backup.sh --apply --no-redis --dir /srv/backups
#
# Flags:
#   --apply        act: encrypt, upload and prune (default: dry run)
#   --dir DIR      local backup root, same as backup.sh --dir (env BACKUP_DIR)
#   --no-redis     skip the Redis RDB (same as OFFSITE_INCLUDE_REDIS=0)
#   -h, --help     this text
#
# Environment:
#   OFFSITE_S3_URI              required; s3://bucket/prefix (one trailing slash stripped)
#   OFFSITE_S3_ENDPOINT         optional; S3 API endpoint for R2, B2, MinIO (--endpoint-url)
#   OFFSITE_AGE_RECIPIENTS      age public keys (age1...), space- or comma-separated
#   OFFSITE_AGE_RECIPIENTS_FILE age recipients file, one key per line
#                               (either or both; neither -> refuse)
#   OFFSITE_RETENTION_DAYS      delete/report remote sets older than this (default 35)
#   OFFSITE_PRUNE_MODE          script (delete) or lifecycle (report only; default script)
#   OFFSITE_KEEP_MIN            newest valid sets never deleted in script mode (default 7)
#   OFFSITE_MAX_AGE_HOURS       refuse a local dump older than this (default 26)
#   OFFSITE_INCLUDE_REDIS       1 = include the Redis RDB (default), 0 = skip
#   BACKUP_DIR                  local root (default /var/backups/rpg-mmo)
#   REDIS_BACKUP_DIR            Redis RDB dir (default $BACKUP_DIR/redis)
#   TMPDIR                      where the private staging dir is created; needs
#                               free space for one ciphertext copy of the set
#   Credentials: only the standard AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY /
#   AWS_SESSION_TOKEN / AWS_DEFAULT_REGION / AWS_PROFILE or the instance role.
#   Never as arguments; this script never prints them.
#   Test seams (not for operators): OFFSITE_AGE_CMD, OFFSITE_AWS_CMD.
#
# Remote layout:
#   $OFFSITE_S3_URI/<SET_ID>/<dump name>.age   one per dump (age ciphertext)
#   $OFFSITE_S3_URI/<SET_ID>/manifest.txt      uploaded LAST; no manifest = incomplete set
#   SET_ID = UTC time of this run, YYYYMMDDTHHMMSSZ.
#
# Exit codes: 0 ok, 1 failure, 2 bad usage.
#
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"

APPLY=0
BACKUP_DIR="${BACKUP_DIR:-/var/backups/rpg-mmo}"
INCLUDE_REDIS="${OFFSITE_INCLUDE_REDIS:-1}"
RETENTION_DAYS="${OFFSITE_RETENTION_DAYS:-35}"
PRUNE_MODE="${OFFSITE_PRUNE_MODE:-script}"
KEEP_MIN="${OFFSITE_KEEP_MIN:-7}"
MAX_AGE_HOURS="${OFFSITE_MAX_AGE_HOURS:-26}"
S3_URI="${OFFSITE_S3_URI:-}"
S3_ENDPOINT="${OFFSITE_S3_ENDPOINT:-}"

# ---------------------------------------------------------------- log helpers
log() { echo "[offsite-backup] $*"; }
warn() { echo "[offsite-backup] WARNING: $*" >&2; }
die() {
	echo "[offsite-backup] ERROR: $*" >&2
	exit 1
}
usage_error() {
	echo "[offsite-backup] ERROR: $* (try --help)" >&2
	exit 2
}

# ---------------------------------------------------------------- arg parsing
while [ $# -gt 0 ]; do
	case "$1" in
	--apply)
		APPLY=1
		shift
		;;
	--dir)
		[ $# -ge 2 ] && [ -n "$2" ] || usage_error "--dir needs a path"
		BACKUP_DIR="$2"
		shift 2
		;;
	--no-redis)
		INCLUDE_REDIS=0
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

REDIS_BACKUP_DIR="${REDIS_BACKUP_DIR:-$BACKUP_DIR/redis}"

[[ "$RETENTION_DAYS" =~ ^[1-9][0-9]{0,4}$ ]] ||
	usage_error "OFFSITE_RETENTION_DAYS must be an integer >= 1 (got '$RETENTION_DAYS')"
case "$PRUNE_MODE" in
script|lifecycle) ;;
*) usage_error "OFFSITE_PRUNE_MODE must be script or lifecycle (got '$PRUNE_MODE')" ;;
esac
[[ "$KEEP_MIN" =~ ^[1-9][0-9]{0,4}$ ]] ||
	usage_error "OFFSITE_KEEP_MIN must be an integer >= 1 (got '$KEEP_MIN')"
[[ "$MAX_AGE_HOURS" =~ ^[1-9][0-9]{0,5}$ ]] ||
	usage_error "OFFSITE_MAX_AGE_HOURS must be an integer >= 1 (got '$MAX_AGE_HOURS')"
case "$INCLUDE_REDIS" in
0 | 1) ;;
*) usage_error "OFFSITE_INCLUDE_REDIS must be 0 or 1 (got '$INCLUDE_REDIS')" ;;
esac

# --------------------------------------------------------------- config check
# Fail closed: every check below runs in the dry run too, so a timer that would
# fail at 03:00 fails the same way when an operator tries it by hand.

[ -n "$S3_URI" ] || die "config: OFFSITE_S3_URI is not set (e.g. s3://bucket/rpg-mmo/<tenant>)"
S3_URI="${S3_URI%/}"
[[ "$S3_URI" =~ ^s3://[^/[:space:]]+(/[^[:space:]]*)?$ ]] ||
	die "config: OFFSITE_S3_URI must look like s3://bucket[/prefix] (got '$S3_URI')"
S3_REST="${S3_URI#s3://}"
S3_BUCKET="${S3_REST%%/*}"
S3_PREFIX="${S3_REST#"$S3_BUCKET"}"
S3_PREFIX="${S3_PREFIX#/}"
[ -z "$S3_PREFIX" ] || S3_PREFIX="$S3_PREFIX/"

# Recipients. Keys from the environment must be native age keys (age1...): they
# are split on spaces and commas, which an ssh-ed25519 key would not survive.
# ssh recipients go in OFFSITE_AGE_RECIPIENTS_FILE, which age reads itself.
AGE_RECIPIENT_ARGS=()
RECIPIENT_COUNT=0
if [ -n "${OFFSITE_AGE_RECIPIENTS:-}" ]; then
	set -f # split on spaces/commas only; never glob a recipient value
	# shellcheck disable=SC2086
	for key in ${OFFSITE_AGE_RECIPIENTS//,/ }; do
		[[ "$key" =~ ^age1[0-9a-z]{20,}$ ]] ||
			die "config: OFFSITE_AGE_RECIPIENTS entry '$key' is not an age public key (age1...); put ssh keys in OFFSITE_AGE_RECIPIENTS_FILE"
		AGE_RECIPIENT_ARGS+=(-r "$key")
		RECIPIENT_COUNT=$((RECIPIENT_COUNT + 1))
	done
	set +f
fi
if [ -n "${OFFSITE_AGE_RECIPIENTS_FILE:-}" ]; then
	[ -f "$OFFSITE_AGE_RECIPIENTS_FILE" ] && [ -r "$OFFSITE_AGE_RECIPIENTS_FILE" ] ||
		die "config: OFFSITE_AGE_RECIPIENTS_FILE '$OFFSITE_AGE_RECIPIENTS_FILE' is not a readable file"
	file_keys="$(grep -Ec '^[[:space:]]*[^#[:space:]]' "$OFFSITE_AGE_RECIPIENTS_FILE" || true)"
	[ "$file_keys" -gt 0 ] ||
		die "config: OFFSITE_AGE_RECIPIENTS_FILE '$OFFSITE_AGE_RECIPIENTS_FILE' holds no recipient"
	AGE_RECIPIENT_ARGS+=(-R "$OFFSITE_AGE_RECIPIENTS_FILE")
	RECIPIENT_COUNT=$((RECIPIENT_COUNT + file_keys))
fi
[ "$RECIPIENT_COUNT" -gt 0 ] ||
	die "config: no age recipient: set OFFSITE_AGE_RECIPIENTS and/or OFFSITE_AGE_RECIPIENTS_FILE (refusing to upload anything unencrypted)"

# Tools. The seams are word-split on purpose (like PSQL_CMD in the db tests).
read -r -a AGE_CMD <<<"${OFFSITE_AGE_CMD:-age}"
read -r -a AWS_CMD <<<"${OFFSITE_AWS_CMD:-aws}"
[ "${#AGE_CMD[@]}" -gt 0 ] || die "tools: OFFSITE_AGE_CMD is empty"
[ "${#AWS_CMD[@]}" -gt 0 ] || die "tools: OFFSITE_AWS_CMD is empty"
command -v "${AGE_CMD[0]}" >/dev/null 2>&1 ||
	die "tools: age not found ('${AGE_CMD[0]}'); install it from https://age-encryption.org"
command -v "${AWS_CMD[0]}" >/dev/null 2>&1 ||
	die "tools: aws CLI not found ('${AWS_CMD[0]}'); install AWS CLI v2"
command -v sha256sum >/dev/null 2>&1 || die "tools: sha256sum not found (coreutils)"

# Every aws call gets --endpoint-url when one is configured, so the same CLI
# reaches AWS S3, Cloudflare R2, Backblaze B2 and MinIO.
aws_run() {
	if [ -n "$S3_ENDPOINT" ]; then
		"${AWS_CMD[@]}" "$@" --endpoint-url "$S3_ENDPOINT"
	else
		"${AWS_CMD[@]}" "$@"
	fi
}

# ------------------------------------------------------------- time helpers
STAMP_RE='^[0-9]{8}T[0-9]{6}Z$'

# stamp_epoch YYYYMMDDTHHMMSSZ -> seconds since epoch (UTC); fails on a bad date.
stamp_epoch() {
	local s="$1"
	[[ "$s" =~ $STAMP_RE ]] || return 1
	date -u -d "${s:0:4}-${s:4:2}-${s:6:2} ${s:9:2}:${s:11:2}:${s:13:2}" +%s 2>/dev/null
}

NOW_EPOCH="$(date -u +%s)"
SET_ID="$(date -u -d "@$NOW_EPOCH" +%Y%m%dT%H%M%SZ)"
CREATED_UTC="$(date -u -d "@$NOW_EPOCH" +%Y-%m-%dT%H:%M:%SZ)"

# ------------------------------------------------------------ local dump set
# newest_dump <dir> <label> <ext>: lexically greatest <label>-<stamp>.<ext>.
# The UTC stamp sorts lexically, so the greatest name is the newest dump. Files
# that do not match exactly (.partial, .err, hand copies) are ignored.
newest_dump() {
	local dir="$1" label="$2" ext="$3" f base best=""
	for f in "$dir"/"$label"-*."$ext"; do
		[ -f "$f" ] || continue
		base="$(basename "$f")"
		[[ "$base" =~ ^${label}-[0-9]{8}T[0-9]{6}Z\.${ext}$ ]] || continue
		if [ -z "$best" ] || [[ "$base" > "$(basename "$best")" ]]; then
			best="$f"
		fi
	done
	[ -n "$best" ] || return 1
	printf '%s\n' "$best"
}

SOURCES=()
pick() {
	local dir="$1" label="$2" ext="$3" f base stamp epoch age_h
	f="$(newest_dump "$dir" "$label" "$ext")" ||
		die "local: no $label dump in $dir (expected $label-YYYYMMDDTHHMMSSZ.$ext; run the local backup first)"
	[ -s "$f" ] || die "local: $f is empty"
	[ -r "$f" ] || die "local: $f is not readable by $(id -un 2>/dev/null || echo this user)"
	base="$(basename "$f")"
	stamp="${base#"$label"-}"
	stamp="${stamp%."$ext"}"
	epoch="$(stamp_epoch "$stamp")" || die "local: $base carries an invalid UTC stamp '$stamp'"
	age_h=$(((NOW_EPOCH - epoch) / 3600))
	if [ $((NOW_EPOCH - epoch)) -gt $((MAX_AGE_HOURS * 3600)) ]; then
		die "local: newest $label dump $base is ${age_h}h old (> OFFSITE_MAX_AGE_HOURS=$MAX_AGE_HOURS); the local backup is not running"
	fi
	SOURCES+=("$f")
}

pick "$BACKUP_DIR/meta" meta dump
pick "$BACKUP_DIR/gamestate" gamestate dump
if [ "$INCLUDE_REDIS" -eq 1 ]; then
	pick "$REDIS_BACKUP_DIR" redis rdb
fi

file_size() { wc -c <"$1" | tr -d '[:space:]'; }

# ----------------------------------------------------------- remote listing
# list_sets -> stdout: one SET_ID per line, only prefixes shaped like a set id.
# `aws s3 ls` exits 1 with no output when the prefix holds nothing yet (first
# run); that is an empty listing, not an error. Any stderr output is an error.
list_sets() {
	local out err rc=0
	err="$(mktemp)"
	out="$(aws_run s3 ls "$S3_URI/" 2>"$err")" || rc=$?
	if [ "$rc" -ne 0 ] && [ -s "$err" ]; then
		cat "$err" >&2
		rm -f "$err"
		return 1
	fi
	rm -f "$err"
	printf '%s\n' "$out" | awk '$1 == "PRE" { print $2 }' |
		{ grep -E '^[0-9]{8}T[0-9]{6}Z/$' || true; } | sed 's#/$##'
}

# expired_sets -> stdout: SET_IDs older than RETENTION_DAYS, never $SET_ID.
# Age comes from the SET_ID in the prefix name, not LastModified, so a copy
# or re-upload does not reset a set's age.
expired_sets() {
	local sets sid epoch window=$RETENTION_DAYS
	sets="$(list_sets)" || return 1
	[ "$PRUNE_MODE" != lifecycle ] || window=$((RETENTION_DAYS + 2))
	while IFS= read -r sid; do
		[ -n "$sid" ] || continue
		[ "$sid" != "$SET_ID" ] || continue
		if ! epoch="$(stamp_epoch "$sid")"; then
			warn "retention: skipping remote prefix '$sid/' (not a valid UTC stamp)"
			continue
		fi
		if [ $((NOW_EPOCH - epoch)) -gt $((window * 86400)) ]; then
			if [ "$PRUNE_MODE" = lifecycle ]; then
				warn "retention: lifecycle overdue: $sid"
			else printf '%s\n' "$sid"; fi
		fi
	done <<<"$sets"
	return 0
}

# complete_sets -> stdout: SET_IDs under $S3_URI/ that have a manifest.txt,
# newest first. The manifest is uploaded last, so a set without one is
# incomplete (a failed upload) and must not take a keep-min slot: otherwise a
# run of failed uploads could push complete sets out of the protected window.
complete_sets() {
	local out err rc=0 key sid
	err="$(mktemp)"
	out="$(aws_run s3 ls --recursive "$S3_URI/" 2>"$err")" || rc=$?
	if [ "$rc" -ne 0 ] && [ -s "$err" ]; then
		cat "$err" >&2
		rm -f "$err"
		return 1
	fi
	rm -f "$err"
	while IFS= read -r key; do
		# "<date> <time> <size> <key>": the key is the last field (no spaces in our keys).
		key="${key##* }"
		[ -z "$S3_PREFIX" ] || [ "${key#"$S3_PREFIX"}" != "$key" ] || continue
		key="${key#"$S3_PREFIX"}"
		[ "${key%/manifest.txt}" != "$key" ] || continue
		sid="${key%/manifest.txt}"
		[[ "$sid" =~ $STAMP_RE ]] || continue
		stamp_epoch "$sid" >/dev/null 2>&1 || continue
		printf '%s\n' "$sid"
	done <<<"$out" | LC_ALL=C sort -ru
}

compute_protected_sets() {
	local sets
	sets="$(complete_sets)" || return 1
	PROTECTED_SETS="$(printf '%s\n%s\n' "$sets" "$SET_ID" | LC_ALL=C sort -ru | awk -v keep="$KEEP_MIN" 'NR <= keep')"
}

is_protected_set() {
	local sid="$1"
	printf '%s\n' "$PROTECTED_SETS" | grep -Fx -- "$sid" >/dev/null
}

check_lifecycle() {
	local out err rc=0 line id prefix legacy days noncurrent covered=0
	err="$(mktemp)"
	# Tag/And filters cannot prove coverage for every object under this prefix.
	# An empty-string prefix (a whole-bucket rule) is mapped to "None" in the
	# query: text output joins fields with tabs, and `read` would collapse an
	# empty field and shift the rest.
	out="$(aws_run s3api get-bucket-lifecycle-configuration --bucket "$S3_BUCKET" --query 'Rules[?Status==`Enabled` && Filter.And==`null` && Filter.Tag==`null`].[ID, Filter.Prefix || `"None"`, Prefix || `"None"`, Expiration.Days, NoncurrentVersionExpiration.NoncurrentDays]' --output text 2>"$err")" || rc=$?
	if [ "$rc" -ne 0 ]; then
		# aws prints a blank line before the error; keep the first real line and
		# reduce "An error occurred (Code) when calling ..." to the code.
		line="$(grep -m 1 '[^[:space:]]' "$err" | sed -E 's/^[[:space:]]*//; s/[[:space:]]*$//; s/.*An error occurred \(([A-Za-z]+)\).*/\1/' | cut -c1-160 || true)"
		[ -n "$line" ] || line="aws exit $rc"
		log "lifecycle: cannot read bucket lifecycle ($line); verify it as an operator"
		rm -f "$err"
		return 0
	fi
	rm -f "$err"
	log "lifecycle-check: readable"
	while IFS=$'\t' read -r id prefix legacy days noncurrent; do
		[ -n "$id" ] && [ "$id" != None ] || continue
		[ "$prefix" != None ] || prefix="$legacy"
		[ "$prefix" != None ] || prefix=""
		[[ "$S3_PREFIX" == "$prefix"* ]] || continue
		covered=$((covered + 1))
		log "lifecycle: rule $id covers prefix '$prefix': Expiration.Days=$days NoncurrentVersionExpiration.NoncurrentDays=$noncurrent"
		[ "$days" = "$RETENTION_DAYS" ] || warn "lifecycle: rule $id Expiration.Days=$days differs from expected $RETENTION_DAYS"
	done <<<"$out"
	[ "$covered" -gt 0 ] || warn "lifecycle: no covering enabled rule; verify it as an operator"
}

# --------------------------------------------------------------------- plan
log "mode: $([ "$APPLY" -eq 1 ] && echo APPLY || echo 'DRY RUN')"
log "target: $S3_URI/$SET_ID/$([ -n "$S3_ENDPOINT" ] && echo " (endpoint $S3_ENDPOINT)")"
log "recipients: $RECIPIENT_COUNT age key(s)"
log "retention: $RETENTION_DAYS day(s), mode $PRUNE_MODE, keep-min $KEEP_MIN; local dumps must be <= ${MAX_AGE_HOURS}h old"
for f in "${SOURCES[@]}"; do
	log "  $(basename "$f") ($(file_size "$f") bytes) -> $S3_URI/$SET_ID/$(basename "$f").age"
done
log "  manifest.txt -> $S3_URI/$SET_ID/manifest.txt (uploaded last)"

if [ "$APPLY" -ne 1 ]; then
	if [ "$PRUNE_MODE" = lifecycle ]; then check_lifecycle; fi
	if expired="$(expired_sets)"; then
		if [ "$PRUNE_MODE" != lifecycle ] && ! compute_protected_sets; then
			warn "could not list $S3_URI/ for the retention plan (check credentials and endpoint)"
			expired=""
		fi
		if [ "$PRUNE_MODE" = lifecycle ]; then
			:
		elif [ -n "$expired" ]; then
			while IFS= read -r sid; do
				if is_protected_set "$sid"; then
					log "  retention would keep (newest $KEEP_MIN): $sid"
				else log "  retention would delete: $S3_URI/$sid/"; fi
			done <<<"$expired"
		else
			log "  retention would delete: nothing"
		fi
	else
		warn "could not list $S3_URI/ for the retention plan (check credentials and endpoint)"
	fi
	if [ "$PRUNE_MODE" = lifecycle ]; then log "retention would delete: nothing (lifecycle mode; bucket lifecycle expires sets after $RETENTION_DAYS days)"; fi
	log "DRY RUN: nothing encrypted, uploaded or deleted (re-run with --apply)"
	exit 0
fi

# -------------------------------------------------------------------- apply
umask 077
STAGE="$(mktemp -d)" || die "staging: mktemp -d failed"
trap 'rm -rf "$STAGE"' EXIT
chmod 700 "$STAGE"

AGE_HEADER="age-encryption.org/v1"

# is_age_ciphertext <file>: first line is the age v1 header.
is_age_ciphertext() {
	local first=""
	IFS= read -r first <"$1" || true
	[ "$first" = "$AGE_HEADER" ]
}

# upload_ciphertext <staged .age file>. The ONLY path that uploads a dump: it
# accepts nothing but a .age file inside this run's staging dir that starts with
# the age header. A plaintext dump cannot reach `aws s3 cp` from here.
upload_ciphertext() {
	local f="$1" name
	name="$(basename "$f")"
	case "$f" in
	"$STAGE"/*.age) ;;
	*) die "upload: refusing '$f': not a ciphertext staged by this run" ;;
	esac
	is_age_ciphertext "$f" || die "upload: refusing '$name': no age header"
	put_object "$f" "$name"
}

# put_object <local file> <object name>: upload then verify by size.
put_object() {
	local f="$1" name="$2" want got
	want="$(file_size "$f")"
	aws_run s3 cp --only-show-errors "$f" "$S3_URI/$SET_ID/$name" ||
		die "upload: aws s3 cp failed for $name (set $SET_ID left without manifest = incomplete)"
	got="$(aws_run s3api head-object --bucket "$S3_BUCKET" --key "$S3_PREFIX$SET_ID/$name" \
		--query ContentLength --output text)" ||
		die "verify: head-object failed for $name"
	got="$(printf '%s' "$got" | tr -d '[:space:]')"
	[ "$got" = "$want" ] ||
		die "verify: size mismatch for $name (remote $got bytes, local $want bytes)"
	log "  uploaded + verified: $name ($want bytes)"
}

MANIFEST="$STAGE/manifest.txt"
GIT_SHA="$(git -C "$SCRIPT_DIR" rev-parse HEAD 2>/dev/null || echo unknown)"
HOST_NAME="$(hostname 2>/dev/null || uname -n 2>/dev/null || echo unknown)"
{
	echo "# rpg-mmo offsite backup set"
	echo "format=1"
	echo "set_id=$SET_ID"
	echo "created_utc=$CREATED_UTC"
	echo "git_sha=$GIT_SHA"
	echo "host=$HOST_NAME"
} >"$MANIFEST"

CIPHERTEXTS=()
for src in "${SOURCES[@]}"; do
	name="$(basename "$src")"
	out="$STAGE/$name.age"
	log "encrypting $name"
	"${AGE_CMD[@]}" "${AGE_RECIPIENT_ARGS[@]}" -o "$out" "$src" ||
		die "encrypt: age failed for $name"
	[ -s "$out" ] || die "encrypt: age produced an empty file for $name"
	is_age_ciphertext "$out" || die "encrypt: output for $name has no age header; refusing to upload"
	if cmp -s "$src" "$out"; then
		die "encrypt: output for $name equals the plaintext; refusing to upload"
	fi
	sum="$(sha256sum "$out" | cut -d' ' -f1)"
	[[ "$sum" =~ ^[0-9a-f]{64}$ ]] || die "encrypt: sha256sum failed for $name.age"
	echo "file=$name.age sha256=$sum bytes=$(file_size "$out") source=$name" >>"$MANIFEST"
	CIPHERTEXTS+=("$out")
done

for f in "${CIPHERTEXTS[@]}"; do
	upload_ciphertext "$f"
done
put_object "$MANIFEST" manifest.txt
log "set complete: $S3_URI/$SET_ID/ (${#CIPHERTEXTS[@]} file(s) + manifest)"

# ----------------------------------------------------------------- retention
expired="$(expired_sets)" ||
	die "retention: could not list $S3_URI/ (the new set $SET_ID is uploaded and complete; nothing was pruned)"
# Lifecycle mode never deletes, so it needs no keep-min listing.
if [ "$PRUNE_MODE" != lifecycle ]; then
	compute_protected_sets ||
		die "retention: could not list $S3_URI/ (the new set $SET_ID is uploaded and complete; nothing was pruned)"
fi
pruned=0
if [ "$PRUNE_MODE" = lifecycle ]; then
	log "retention: lifecycle mode; nothing deleted by the script (bucket lifecycle expires sets after $RETENTION_DAYS days)"
else
	if [ -n "$expired" ]; then
		while IFS= read -r sid; do
			[[ "$sid" =~ $STAMP_RE ]] && [ "$sid" != "$SET_ID" ] || continue
			if is_protected_set "$sid"; then
				log "retention: keeping newest $KEEP_MIN set $sid"
				continue
			fi
			log "retention: deleting $S3_URI/$sid/"
			aws_run s3 rm --recursive --only-show-errors "$S3_URI/$sid/" ||
				die "retention: aws s3 rm failed for $sid (the new set $SET_ID is uploaded and complete)"
			pruned=$((pruned + 1))
		done <<<"$expired"
	fi
	log "retention: $pruned set(s) older than $RETENTION_DAYS day(s) deleted"
fi
log "done: set $SET_ID"
