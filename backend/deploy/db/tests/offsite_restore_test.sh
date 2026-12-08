#!/usr/bin/env bash
# Offline tests for db/offsite-restore.sh. No network, no real age, no real aws,
# no database: tests/fake-age.sh and tests/fake-aws.sh stand in, a local
# directory is the bucket, and restore.sh / redis-restore.sh are replaced by
# recording stubs through OFFSITE_RESTORE_CMD / OFFSITE_REDIS_RESTORE_CMD.
# Run: RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie bash backend/deploy/db/tests/offsite_restore_test.sh
set -uo pipefail
HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
DB_DIR="$(cd -- "$HERE/.." && pwd)"
SCRIPT="$DB_DIR/offsite-restore.sh"
BACKUP_SCRIPT="$DB_DIR/offsite-backup.sh"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
PASS=0
FAIL=0
ok() { PASS=$((PASS + 1)); echo "ok   - $1"; }
bad() { FAIL=$((FAIL + 1)); echo "FAIL - $1"; }
check() {
	local desc="$1"; shift
	if "$@"; then ok "$desc"; else bad "$desc"; fi
}
not_contains() { local needle="$1"; shift; ! grep -Fq -- "$needle" "$@"; }

MARKER="PLAINTEXT-MARKER-4b81e2"
SECRET_MARKER="aws-secret-value-do-not-print-0d7e"
KEYID_MARKER="AKIARESTOREDONOTPRINT"
RECIPIENT="age1qyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqs3290gq"

FAKE="$WORK/s3"                         # FAKE_AWS_DIR
PREFIX_DIR="$FAKE/bucket/test-bucket/rpg-mmo/t1"
IDENTITY="$WORK/identity.agekey"
RESTORE_LOG="$WORK/restore.log"
ALL_OUT="$WORK/all-output.log"
printf 'AGE-SECRET-KEY-1FAKEFAKEFAKE\n' >"$IDENTITY"

# Recording stubs for restore.sh and redis-restore.sh. RESTORE_STUB_FAIL=meta
# makes the meta restore fail.
cat >"$WORK/fake-restore.sh" <<'EOF'
#!/usr/bin/env bash
echo "restore.sh $*" >>"$RESTORE_LOG"
case " $* " in *" --db ${RESTORE_STUB_FAIL:-none} "*) exit 1 ;; esac
exit 0
EOF
cat >"$WORK/fake-redis-restore.sh" <<'EOF'
#!/usr/bin/env bash
echo "redis-restore.sh $*" >>"$RESTORE_LOG"
exit 0
EOF

export OFFSITE_AWS_CMD="bash $HERE/fake-aws.sh"
export OFFSITE_AGE_CMD="bash $HERE/fake-age.sh"
export OFFSITE_RESTORE_CMD="bash $WORK/fake-restore.sh"
export OFFSITE_REDIS_RESTORE_CMD="bash $WORK/fake-redis-restore.sh"
export FAKE_AWS_DIR="$FAKE" FAKE_AGE_LOG="$WORK/age.log" RESTORE_LOG
export AWS_ACCESS_KEY_ID="$KEYID_MARKER" AWS_SECRET_ACCESS_KEY="$SECRET_MARKER" AWS_DEFAULT_REGION=auto

reset_env() {
	export OFFSITE_S3_URI="s3://test-bucket/rpg-mmo/t1"
	unset OFFSITE_S3_ENDPOINT RESTORE_STUB_FAIL FAKE_AGE_FAIL FAKE_AWS_FAIL_LS \
		FAKE_AWS_FAIL_CP_MATCH FAKE_AWS_CORRUPT_MATCH OFFSITE_AGE_RECIPIENTS BACKUP_DIR
	rm -f "$WORK/age.log" "$RESTORE_LOG" "$FAKE/calls.log"
}
fresh_bucket() { rm -rf "$FAKE"; mkdir -p "$FAKE/bucket/test-bucket"; }

# seed_set <SET_ID> [with-redis=1]: a complete set written the way
# offsite-backup.sh writes one (fake-age ciphertexts + manifest.txt).
seed_set() {
	local sid="$1" redis="${2:-1}" d="$PREFIX_DIR/$1" src name kinds
	mkdir -p "$d" "$WORK/plain/$sid"
	kinds="meta-$sid.dump gamestate-$sid.dump"
	[ "$redis" -eq 1 ] && kinds="$kinds redis-$sid.rdb"
	{
		echo "# rpg-mmo offsite backup set"
		echo "format=1"
		echo "set_id=$sid"
		echo "created_utc=2026-12-08T03:00:00Z"
		echo "git_sha=0123456789abcdef"
		echo "host=test-host"
	} >"$d/manifest.txt"
	for src in $kinds; do
		name="$src.age"
		printf 'DUMP %s %s\n' "$src" "$MARKER" >"$WORK/plain/$sid/$src"
		FAKE_AGE_LOG=/dev/null bash "$HERE/fake-age.sh" -r "$RECIPIENT" -o "$d/$name" "$WORK/plain/$sid/$src"
		echo "file=$name sha256=$(sha256sum "$d/$name" | cut -d' ' -f1) bytes=$(wc -c <"$d/$name" | tr -d ' ') source=$src" \
			>>"$d/manifest.txt"
	done
}

run() {
	STATUS=0
	bash "$SCRIPT" "$@" >"$WORK/stdout" 2>"$WORK/stderr" || STATUS=$?
	cat "$WORK/stdout" "$WORK/stderr" >>"$ALL_OUT"
}
no_decrypt() { ! grep -q -- '-d ' "$WORK/age.log" 2>/dev/null; }
no_restore_run() { [ ! -s "$RESTORE_LOG" ]; }
no_downloads() { ! grep -q '^s3 cp' "$FAKE/calls.log" 2>/dev/null; }
no_plaintext_in() { ! grep -rFq -- "$MARKER" "$1"; }

S1="20261201T030000Z"
S2="20261207T030000Z"
S3="20261208T030000Z"   # incomplete: no manifest

# ======================================================================= list
reset_env; fresh_bucket
seed_set "$S1"; seed_set "$S2" 0
mkdir -p "$PREFIX_DIR/$S3" "$PREFIX_DIR/not-a-set"
cp "$PREFIX_DIR/$S1/meta-$S1.dump.age" "$PREFIX_DIR/$S3/"
cp "$PREFIX_DIR/$S1/manifest.txt" "$PREFIX_DIR/not-a-set/"
run --list
check '--list exits 0' test "$STATUS" -eq 0
check '--list shows a complete set with its file count' grep -q "^$S1  3 file(s)$" "$WORK/stdout"
check '--list shows a set without redis with its file count' grep -q "^$S2  2 file(s)$" "$WORK/stdout"
check '--list hides a set without manifest.txt' not_contains "$S3" "$WORK/stdout"
check '--list ignores a prefix that is not a SET_ID' not_contains 'not-a-set' "$WORK/stdout"
check '--list is newest first' bash -c "grep -E '^[0-9]{8}T' '$WORK/stdout' | head -n 1 | grep -q '^$S2 '"
check '--list downloads and decrypts nothing' no_downloads
check '--list needs no identity and never runs age' test ! -e "$WORK/age.log"

reset_env; fresh_bucket
run --list
check '--list on an empty bucket exits 0' test "$STATUS" -eq 0
check '--list on an empty bucket says so' grep -q 'no complete backup set' "$WORK/stdout"

reset_env; fresh_bucket; export FAKE_AWS_FAIL_LS=1
run --list
check '--list with a failing listing exits 1' test "$STATUS" -eq 1

reset_env; export OFFSITE_S3_ENDPOINT="https://acct.r2.cloudflarestorage.com"; fresh_bucket; seed_set "$S1"
run --list
check '--list passes --endpoint-url to every aws call' bash -c "! grep -v -- '--endpoint-url https://acct.r2.cloudflarestorage.com' '$FAKE/calls.log'"

# ====================================================================== usage
reset_env
run --set latest
check 'missing --identity is a usage error (2)' test "$STATUS" -eq 2
run --identity "$IDENTITY"
check 'missing --set is a usage error (2)' test "$STATUS" -eq 2
run --set 2026-12-01 --identity "$IDENTITY"
check 'a malformed SET_ID is a usage error (2)' test "$STATUS" -eq 2
run --list --set latest
check '--list with --set is a usage error (2)' test "$STATUS" -eq 2
run --bogus
check 'an unknown flag is a usage error (2)' test "$STATUS" -eq 2
unset OFFSITE_S3_URI
run --list
check 'unset OFFSITE_S3_URI exits 1' test "$STATUS" -eq 1

# =================================================================== identity
reset_env; fresh_bucket; seed_set "$S1"
run --set "$S1" --identity "$WORK/no-such-key"
check 'a missing identity file exits 1' test "$STATUS" -eq 1
check 'a missing identity file is named in the error' grep -q 'identity: .*does not exist' "$WORK/stderr"
check 'a missing identity file stops before any download' no_downloads
check 'a missing identity file decrypts nothing' no_decrypt

reset_env; fresh_bucket; seed_set "$S1"
run --set "$S1" --identity "$WORK"
check 'an identity that is a directory exits 1' test "$STATUS" -eq 1
check 'an identity that is a directory stops before any download' no_downloads

cp "$IDENTITY" "$WORK/unreadable.agekey"; chmod 000 "$WORK/unreadable.agekey"
if [ -r "$WORK/unreadable.agekey" ]; then
	echo "skip - unreadable identity (chmod 000 still readable here: root or Windows)"
else
	reset_env; fresh_bucket; seed_set "$S1"
	run --set "$S1" --identity "$WORK/unreadable.agekey"
	check 'an unreadable identity exits 1' test "$STATUS" -eq 1
	check 'an unreadable identity is named in the error' grep -q 'identity: .*not readable' "$WORK/stderr"
	check 'an unreadable identity stops before any download' no_downloads
fi
chmod 600 "$WORK/unreadable.agekey"

reset_env; fresh_bucket; seed_set "$S1"; export FAKE_AGE_FAIL=1
OUT="$WORK/out-agefail"
run --set "$S1" --identity "$IDENTITY" --dir "$OUT"
check 'a failing age -d exits 1' test "$STATUS" -eq 1
check 'a failing age -d names the decrypt step' grep -q 'decrypt: age -d failed' "$WORK/stderr"
check 'a failing age -d runs no restore' no_restore_run
check 'a failing age -d leaves no decrypted dump' bash -c "! ls '$OUT' 2>/dev/null | grep -Eq '\\.(dump|rdb)$'"

# ===================================================== verify before decrypt
reset_env; fresh_bucket; seed_set "$S1"; export FAKE_AWS_CORRUPT_MATCH="gamestate-$S1.dump.age"
OUT="$WORK/out-sha"; mkdir -p "$OUT"   # pre-existing dir: kept on failure, so it can be searched
run --set "$S1" --identity "$IDENTITY" --dir "$OUT"
check 'a sha256 mismatch exits 1' test "$STATUS" -eq 1
check 'a sha256 mismatch names the file' grep -q "verify: sha256 mismatch for gamestate-$S1.dump.age" "$WORK/stderr"
check 'a sha256 mismatch decrypts nothing (age -d never ran)' no_decrypt
check 'a sha256 mismatch keeps the downloaded ciphertexts for inspection' test -s "$OUT/gamestate-$S1.dump.age"
check 'a sha256 mismatch writes no plaintext' no_plaintext_in "$OUT"
check 'a sha256 mismatch runs no restore' no_restore_run

reset_env; fresh_bucket; seed_set "$S1"
printf 'extra' >>"$PREFIX_DIR/$S1/redis-$S1.rdb.age"   # remote object grew; manifest unchanged
OUT="$WORK/out-size"; mkdir -p "$OUT"
run --set "$S1" --identity "$IDENTITY" --dir "$OUT"
check 'a size mismatch exits 1' test "$STATUS" -eq 1
check 'a size mismatch names the file' grep -q "verify: size mismatch for redis-$S1.rdb.age" "$WORK/stderr"
check 'a size mismatch decrypts nothing (age -d never ran)' no_decrypt
check 'a size mismatch keeps the downloaded ciphertexts for inspection' test -s "$OUT/redis-$S1.rdb.age"
check 'a size mismatch writes no plaintext' no_plaintext_in "$OUT"

reset_env; fresh_bucket; seed_set "$S1"; export FAKE_AWS_CORRUPT_MATCH="meta-$S1.dump.age"
run --set "$S1" --identity "$IDENTITY"
check 'a mismatch with the default out dir exits 1' test "$STATUS" -eq 1
DEFAULT_OUT="$(sed -n 's/^\[offsite-restore\] out: //p' "$WORK/stdout")"
check 'a failed run removes the out dir it created' bash -c "[ -n '$DEFAULT_OUT' ] && [ ! -e '$DEFAULT_OUT' ]"

reset_env; fresh_bucket; seed_set "$S1"
run --set "$S3" --identity "$IDENTITY"
check 'a set without manifest.txt exits 1' test "$STATUS" -eq 1
check 'a set without manifest.txt is reported as incomplete' grep -q 'unknown or incomplete set' "$WORK/stderr"
check 'a set without manifest.txt decrypts nothing' no_decrypt

reset_env; fresh_bucket; seed_set "$S1"
sed -i "s#source=meta-$S1.dump#source=../../etc/passwd#" "$PREFIX_DIR/$S1/manifest.txt"
run --set "$S1" --identity "$IDENTITY" --dir "$WORK/out-trav"
check 'a manifest with a foreign source name exits 1' test "$STATUS" -eq 1
check 'a manifest with a foreign source name decrypts nothing' no_decrypt

# ================================================================ no --yes
reset_env; fresh_bucket; seed_set "$S1"; seed_set "$S2" 0
OUT="$WORK/out-noyes"
run --set latest --identity "$IDENTITY" --dir "$OUT"
check 'restore without --yes exits 0' test "$STATUS" -eq 0
check '"latest" picks the newest complete set' grep -q "latest complete set: $S2" "$WORK/stdout"
check 'without --yes the meta command is printed' grep -q "fake-restore.sh --file .*meta-$S2.dump --db meta --yes" "$WORK/stdout"
check 'without --yes the gamestate command is printed' grep -q "fake-restore.sh --file .*gamestate-$S2.dump --db gamestate --yes" "$WORK/stdout"
check 'a set without redis prints no redis command' not_contains 'fake-redis-restore.sh' "$WORK/stdout"
check 'without --yes it says not run' grep -q 'not run: pass --yes' "$WORK/stdout"
check 'without --yes no restore command runs' no_restore_run
check 'without --yes the decrypted dumps are kept' test -s "$OUT/meta-$S2.dump"

# =================================================================== --yes
reset_env; fresh_bucket; seed_set "$S1"
OUT="$WORK/out-yes"
run --set "$S1" --identity "$IDENTITY" --dir "$OUT" --yes
check 'restore with --yes exits 0' test "$STATUS" -eq 0
check 'with --yes three restores run' test "$(wc -l <"$RESTORE_LOG" 2>/dev/null || echo 0)" -eq 3
check 'with --yes meta runs first' bash -c "sed -n 1p '$RESTORE_LOG' | grep -qx 'restore.sh --file $OUT/meta-$S1.dump --db meta --yes'"
check 'with --yes gamestate runs second' bash -c "sed -n 2p '$RESTORE_LOG' | grep -qx 'restore.sh --file $OUT/gamestate-$S1.dump --db gamestate --yes'"
check 'with --yes redis runs third, live' bash -c "sed -n 3p '$RESTORE_LOG' | grep -qx 'redis-restore.sh --file $OUT/redis-$S1.rdb --mode live --yes'"
check 'age -d used the identity by path' grep -q -- "-d -i $IDENTITY -o $OUT/meta-$S1.dump $OUT/meta-$S1.dump.age" "$WORK/age.log"
check 'decrypted meta matches the original plaintext' cmp -s "$OUT/meta-$S1.dump" "$WORK/plain/$S1/meta-$S1.dump"

reset_env; fresh_bucket; seed_set "$S1"; export RESTORE_STUB_FAIL=meta
run --set "$S1" --identity "$IDENTITY" --dir "$WORK/out-fail" --yes
check 'a failing meta restore exits 1' test "$STATUS" -eq 1
check 'a failing meta restore stops the sequence' test "$(wc -l <"$RESTORE_LOG")" -eq 1
check 'a failing meta restore names the step' grep -q 'restore: meta restore failed' "$WORK/stderr"

# ======================================================= round trip (backup)
reset_env; fresh_bucket
BK="$WORK/backups"
STAMP="$(date -u -d '@'"$(($(date -u +%s) - 3600))" +%Y%m%dT%H%M%SZ)"
mkdir -p "$BK/meta" "$BK/gamestate" "$BK/redis"
head -c 4096 /dev/urandom >"$BK/meta/meta-$STAMP.dump"
printf 'PGDMP gamestate %s\n' "$MARKER" >"$BK/gamestate/gamestate-$STAMP.dump"
printf 'REDIS0011 %s\n\0binary\n' "$MARKER" >"$BK/redis/redis-$STAMP.rdb"
STATUS=0
OFFSITE_AGE_RECIPIENTS="$RECIPIENT" BACKUP_DIR="$BK" bash "$BACKUP_SCRIPT" --apply \
	>"$WORK/stdout" 2>"$WORK/stderr" || STATUS=$?
cat "$WORK/stdout" "$WORK/stderr" >>"$ALL_OUT"
check 'round trip: offsite-backup.sh --apply exits 0' test "$STATUS" -eq 0
check 'round trip: the plaintext marker never reached the bucket' no_plaintext_in "$FAKE/bucket"
OUT="$WORK/out-rt"
run --set latest --identity "$IDENTITY" --dir "$OUT"
check 'round trip: restore exits 0' test "$STATUS" -eq 0
check 'round trip: meta bytes are identical' cmp -s "$OUT/meta-$STAMP.dump" "$BK/meta/meta-$STAMP.dump"
check 'round trip: gamestate bytes are identical' cmp -s "$OUT/gamestate-$STAMP.dump" "$BK/gamestate/gamestate-$STAMP.dump"
check 'round trip: redis bytes are identical' cmp -s "$OUT/redis-$STAMP.rdb" "$BK/redis/redis-$STAMP.rdb"

# ================================================================ credentials
check 'credentials never appear in any output' not_contains "$SECRET_MARKER" "$ALL_OUT"
check 'the access key id never appears in any output' not_contains "$KEYID_MARKER" "$ALL_OUT"

echo
echo "passed: $PASS failed: $FAIL"
[[ "$FAIL" -eq 0 ]]
