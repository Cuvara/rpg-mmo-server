#!/usr/bin/env bash
# Fake of the aws CLI (v2) for the offsite backup/restore tests. No network.
# A local directory acts as the object store: s3://BUCKET/KEY is the file
# $FAKE_AWS_DIR/bucket/BUCKET/KEY.
#
# Supported:
#   s3 ls URI                 children of a prefix (URI ending in /) or entries
#                             matching a name prefix; "PRE name/" for prefixes,
#                             "YYYY-MM-DD HH:MM:SS SIZE name" for objects.
#                             Nothing found -> exit 1 with no output (like aws).
#   s3 ls --recursive URI     every object under URI: "date time SIZE full/key"
#   s3 cp LOCAL s3://...      upload; REFUSES (exit 1 + violations.log line) any
#                             file that is neither an age ciphertext (first line
#                             "age-encryption.org/v1") nor a manifest.txt that
#                             starts "# rpg-mmo offsite backup set"
#   s3 cp s3://... LOCAL      download
#   s3 rm [--recursive] URI   delete an object or, recursive, a prefix
#   s3api head-object --bucket B --key K [--query ContentLength --output text]
# Ignored flags: --endpoint-url V, --region V, --profile V, --only-show-errors,
# --no-progress, --quiet.
#
# Files in $FAKE_AWS_DIR:
#   calls.log       every argv, one line per call
#   uploads.log     "<local path> -> <s3 uri>" per accepted upload
#   violations.log  one line per refused (non-ciphertext) upload
#
# Failure injection (environment):
#   FAKE_AWS_FAIL_LS=1            s3 ls prints an error and exits 255
#   FAKE_AWS_FAIL_LS_ON_CALL=N    fail only the Nth s3 ls call
#   FAKE_AWS_LIFECYCLE_MODE=matching|mismatch|nocover|emptyprefix|unreadable
#     (emptyprefix: a whole-bucket rule, printed as the script's query maps "" to None)
#   FAKE_AWS_FAIL_CP_MATCH=STR    s3 cp whose destination contains STR exits 1
#   FAKE_AWS_TRUNCATE_MATCH=STR   upload whose destination contains STR is stored
#                                 one byte short (size mismatch on head-object)
#   FAKE_AWS_CORRUPT_MATCH=STR    download whose source contains STR gets its last
#                                 byte changed (same size, different sha256)
#   FAKE_AWS_FAIL_HEAD=1          s3api head-object exits 254
#   FAKE_AWS_FAIL_RM=1            s3 rm exits 1
set -u
D="${FAKE_AWS_DIR:?FAKE_AWS_DIR must point at the fake bucket root}"
ROOT="$D/bucket"
mkdir -p "$ROOT"
echo "$*" >>"$D/calls.log"

pos=() recursive=0 query="" output="json" bucket="" key=""
while [ "$#" -gt 0 ]; do
	case "$1" in
	--endpoint-url | --region | --profile) shift 2 ;;
	--only-show-errors | --no-progress | --quiet) shift ;;
	--recursive) recursive=1; shift ;;
	--query) query="$2"; shift 2 ;;
	--output) output="$2"; shift 2 ;;
	--bucket) bucket="$2"; shift 2 ;;
	--key) key="$2"; shift 2 ;;
	--*) echo "fake-aws: unsupported flag $1" >&2; exit 2 ;;
	*) pos+=("$1"); shift ;;
	esac
done

svc="${pos[0]:-}" sub="${pos[1]:-}"

# s3 URI -> local path (keeps a trailing slash)
to_path() {
	local u="$1"
	case "$u" in s3://*) ;; *) return 1 ;; esac
	printf '%s/%s' "$ROOT" "${u#s3://}"
}
size_of() { wc -c <"$1" | tr -d '[:space:]'; }
stamp() { echo "2026-12-08 03:00:00"; }
matches() { [ -n "$2" ] && case "$1" in *"$2"*) true ;; *) false ;; esac; }

list_dir() { # dir [name-prefix]
	local dir="$1" pfx="${2:-}" e n found=1
	[ -d "$dir" ] || return 1
	for e in "$dir"/* ; do
		[ -e "$e" ] || continue
		n="$(basename "$e")"
		case "$n" in "$pfx"*) ;; *) continue ;; esac
		if [ -d "$e" ]; then
			printf '                           PRE %s/\n' "$n"
		else
			printf '%s %10s %s\n' "$(stamp)" "$(size_of "$e")" "$n"
		fi
		found=0
	done
	return "$found"
}

case "$svc $sub" in
"s3 ls")
	ls_count_file="$D/ls.count"
	ls_count=0; [ -f "$ls_count_file" ] && ls_count=$(cat "$ls_count_file")
	ls_count=$((ls_count + 1)); printf '%s\n' "$ls_count" >"$ls_count_file"
	[ "${FAKE_AWS_FAIL_LS:-0}" != 1 ] ||
		{ echo "An error occurred (AccessDenied) when calling the ListObjectsV2 operation: Access Denied" >&2; exit 255; }
	[ "${FAKE_AWS_FAIL_LS_ON_CALL:-0}" != "$ls_count" ] ||
		{ echo "An error occurred (AccessDenied) when calling the ListObjectsV2 operation: Access Denied" >&2; exit 255; }
	uri="${pos[2]:?fake-aws: s3 ls needs a URI}"
	p="$(to_path "$uri")" || { echo "fake-aws: bad URI $uri" >&2; exit 2; }
	if [ "$recursive" -eq 1 ]; then
		base="${p%/}"
		[ -e "$base" ] || exit 1
		out="$(find "$base" -type f | LC_ALL=C sort | while IFS= read -r f; do
			printf '%s %10s %s\n' "$(stamp)" "$(size_of "$f")" "${f#"$ROOT"/*/}"
		done)"
		[ -n "$out" ] || exit 1
		printf '%s\n' "$out"
		exit 0
	fi
	case "$uri" in
	*/) list_dir "${p%/}" ;;
	s3://*/*) list_dir "$(dirname "$p")" "$(basename "$p")" ;;
	*) list_dir "$p" ;;
	esac
	exit $?
	;;
"s3 cp")
	src="${pos[2]:?}" dst="${pos[3]:?}"
	if matches "$dst" "${FAKE_AWS_FAIL_CP_MATCH:-}"; then
		echo "upload failed: $src to $dst An error occurred (InternalError)" >&2
		exit 1
	fi
	case "$src" in
	s3://*)
		sp="$(to_path "$src")"
		[ -f "$sp" ] || { echo "fatal error: An error occurred (404) when calling the HeadObject operation: Key not found" >&2; exit 1; }
		cp "$sp" "$dst" || exit 1
		if matches "$src" "${FAKE_AWS_CORRUPT_MATCH:-}"; then
			n="$(size_of "$dst")"
			last="$(tail -c 1 "$dst")"
			repl="X"
			[ "$last" != "X" ] || repl="Y"
			{ head -c $((n - 1)) "$dst"; printf '%s' "$repl"; } >"$dst.tmp" && mv "$dst.tmp" "$dst"
		fi
		exit 0
		;;
	esac
	[ -f "$src" ] || { echo "fake-aws: local file not found: $src" >&2; exit 1; }
	first=""
	IFS= read -r first <"$src" || true
	allowed=0
	[ "$first" != "age-encryption.org/v1" ] || allowed=1
	if [ "$(basename "$src")" = manifest.txt ] && [ "$first" = "# rpg-mmo offsite backup set" ]; then
		allowed=1
	fi
	if [ "$allowed" -ne 1 ]; then
		echo "VIOLATION non-ciphertext upload: $src -> $dst" >>"$D/violations.log"
		echo "fake-aws: refusing non-ciphertext upload $src" >&2
		exit 1
	fi
	dp="$(to_path "$dst")" || { echo "fake-aws: bad URI $dst" >&2; exit 2; }
	mkdir -p "$(dirname "$dp")"
	if matches "$dst" "${FAKE_AWS_TRUNCATE_MATCH:-}"; then
		head -c $(($(size_of "$src") - 1)) "$src" >"$dp"
	else
		cp "$src" "$dp"
	fi
	echo "$src -> $dst" >>"$D/uploads.log"
	;;
"s3 rm")
	[ "${FAKE_AWS_FAIL_RM:-0}" != 1 ] || { echo "delete failed: injected" >&2; exit 1; }
	uri="${pos[2]:?}"
	p="$(to_path "$uri")" || exit 2
	if [ "$recursive" -eq 1 ]; then
		rm -rf "${p%/}"
	else
		[ -f "$p" ] || exit 1
		rm -f "$p"
	fi
	;;
"s3api head-object")
	[ "${FAKE_AWS_FAIL_HEAD:-0}" != 1 ] ||
		{ echo "An error occurred (403) when calling the HeadObject operation: Forbidden" >&2; exit 254; }
	f="$ROOT/$bucket/$key"
	[ -n "$bucket" ] && [ -n "$key" ] && [ -f "$f" ] ||
		{ echo "An error occurred (404) when calling the HeadObject operation: Not Found" >&2; exit 254; }
	if [ "$query" = ContentLength ] && [ "$output" = text ]; then
		size_of "$f"
		echo
	else
		printf '{\n    "ContentLength": %s\n}\n' "$(size_of "$f")"
	fi
	;;
"s3api get-bucket-lifecycle-configuration")
	case "${FAKE_AWS_LIFECYCLE_MODE:-unreadable}" in
	matching) printf 'rule1\trpg-mmo/t1/\tNone\t35\t7\n' ;;
	mismatch) printf 'rule1\trpg-mmo/t1/\tNone\t30\t7\n' ;;
	nocover) printf 'rule1\tother/\tNone\t35\t7\n' ;;
	emptyprefix) printf 'rule1\tNone\tNone\t35\t7\n' ;;
	*) printf '\naws: [ERROR]: An error occurred (AccessDenied) when calling the GetBucketLifecycleConfiguration operation: Access Denied\n' >&2; exit 254 ;;
	esac
	;;
*)
	echo "fake-aws: unsupported command: $svc $sub" >&2
	exit 2
	;;
esac
exit 0
