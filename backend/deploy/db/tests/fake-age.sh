#!/usr/bin/env bash
# Fake of the age CLI for the offsite backup/restore tests. No real crypto.
#
# Encrypt:  fake-age.sh (-r KEY | -R FILE)... -o OUT IN
#   writes "age-encryption.org/v1", one "-> fake <recipient>" stanza line per
#   recipient, "--- fake", then base64 of IN. A plaintext marker string in IN
#   therefore never appears in OUT. No recipient -> exit 1, like age.
# Decrypt:  fake-age.sh -d -i IDENTITY -o OUT IN
#   requires a readable IDENTITY file and the header; writes the base64-decoded
#   body to OUT.
#
# Environment:
#   FAKE_AGE_LOG        append every argv (one line per call) to this file
#   FAKE_AGE_FAIL=1     exit 1 without writing (encrypt or decrypt)
#   FAKE_AGE_PLAINTEXT=1  encrypt copies IN to OUT unchanged (a broken encryptor;
#                       the caller must refuse to upload the result)
set -u
[ -z "${FAKE_AGE_LOG:-}" ] || echo "$*" >>"$FAKE_AGE_LOG"

decrypt=0 out="" in="" identity=""
recipients=()
while [ "$#" -gt 0 ]; do
	case "$1" in
	-d | --decrypt) decrypt=1; shift ;;
	-r | --recipient) recipients+=("$2"); shift 2 ;;
	-R | --recipients-file)
		[ -r "$2" ] || { echo "age: error: cannot read recipients file $2" >&2; exit 1; }
		while IFS= read -r line || [ -n "$line" ]; do
			case "$line" in '' | '#'*) ;; *) recipients+=("$line") ;; esac
		done <"$2"
		shift 2
		;;
	-i | --identity) identity="$2"; shift 2 ;;
	-o | --output) out="$2"; shift 2 ;;
	-*) echo "age: error: unknown flag $1" >&2; exit 1 ;;
	*) in="$1"; shift ;;
	esac
done

[ "${FAKE_AGE_FAIL:-0}" != 1 ] || { echo "age: error: injected failure" >&2; exit 1; }
[ -n "$out" ] || { echo "age: error: fake needs -o" >&2; exit 1; }
[ -n "$in" ] && [ -r "$in" ] || { echo "age: error: cannot read input $in" >&2; exit 1; }

if [ "$decrypt" -eq 1 ]; then
	[ -n "$identity" ] && [ -r "$identity" ] ||
		{ echo "age: error: missing or unreadable identity file" >&2; exit 1; }
	first=""
	IFS= read -r first <"$in" || true
	[ "$first" = "age-encryption.org/v1" ] || { echo "age: error: not an age file" >&2; exit 1; }
	sed '1,/^--- fake$/d' "$in" | base64 -d >"$out" ||
		{ echo "age: error: corrupt ciphertext" >&2; rm -f "$out"; exit 1; }
	exit 0
fi

[ "${#recipients[@]}" -gt 0 ] || { echo "age: error: missing recipients" >&2; exit 1; }
if [ "${FAKE_AGE_PLAINTEXT:-0}" = 1 ]; then
	cp "$in" "$out"
	exit 0
fi
{
	echo "age-encryption.org/v1"
	for r in "${recipients[@]}"; do echo "-> fake $r"; done
	echo "--- fake"
	base64 <"$in"
} >"$out"
