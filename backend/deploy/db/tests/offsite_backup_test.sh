#!/usr/bin/env bash
# Offline tests for db/offsite-backup.sh. No network, no real age, no real aws:
# tests/fake-age.sh and tests/fake-aws.sh stand in, and a local directory is the bucket.
# Run: RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie bash backend/deploy/db/tests/offsite_backup_test.sh
set -uo pipefail
HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
DB_DIR="$(cd -- "$HERE/.." && pwd)"
SCRIPT="$DB_DIR/offsite-backup.sh"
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
absent_or_empty() { [ ! -s "$1" ]; }

MARKER="PLAINTEXT-MARKER-7f3a9c"
SECRET_MARKER="aws-secret-value-do-not-print-91c2"
KEYID_MARKER="AKIADONOTPRINT1234"
TOKEN_MARKER="aws-session-token-do-not-print-55e1"
RECIPIENT="age1qyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqs3290gq"
RECIPIENT2="age1zvkyg2lqzraa2lnjvqej32nkuu0ues2s82hzrye869xeexvn73equnujwj"

NOW="$(date -u +%s)"
stamp_ago() { date -u -d "@$((NOW - $1))" +%Y%m%dT%H%M%SZ; }

FAKE="$WORK/s3"                         # FAKE_AWS_DIR
PREFIX_DIR="$FAKE/bucket/test-bucket/rpg-mmo/t1"
BK="$WORK/backups"
ALL_OUT="$WORK/all-output.log"          # every stdout/stderr, for the credential check

export OFFSITE_AWS_CMD="bash $HERE/fake-aws.sh"
export OFFSITE_AGE_CMD="bash $HERE/fake-age.sh"
export FAKE_AWS_DIR="$FAKE" FAKE_AGE_LOG="$WORK/age.log"
export AWS_ACCESS_KEY_ID="$KEYID_MARKER" AWS_SECRET_ACCESS_KEY="$SECRET_MARKER"
export AWS_SESSION_TOKEN="$TOKEN_MARKER" AWS_DEFAULT_REGION=auto
unset OFFSITE_S3_ENDPOINT OFFSITE_AGE_RECIPIENTS_FILE OFFSITE_RETENTION_DAYS OFFSITE_MAX_AGE_HOURS \
	OFFSITE_INCLUDE_REDIS REDIS_BACKUP_DIR FAKE_AGE_FAIL FAKE_AGE_PLAINTEXT FAKE_AWS_FAIL_LS \
	FAKE_AWS_FAIL_CP_MATCH FAKE_AWS_TRUNCATE_MATCH FAKE_AWS_CORRUPT_MATCH FAKE_AWS_FAIL_HEAD FAKE_AWS_FAIL_RM

# reset_env: default config for every scenario.
reset_env() {
	export OFFSITE_S3_URI="s3://test-bucket/rpg-mmo/t1"
	export OFFSITE_AGE_RECIPIENTS="$RECIPIENT"
	export BACKUP_DIR="$BK"
	# Keep legacy retention assertions focused on age; dedicated cases below
	# exercise the default keep-min protection.
	export OFFSITE_KEEP_MIN=1
	unset OFFSITE_PRUNE_MODE
	unset OFFSITE_S3_ENDPOINT OFFSITE_AGE_RECIPIENTS_FILE OFFSITE_RETENTION_DAYS OFFSITE_MAX_AGE_HOURS \
		OFFSITE_INCLUDE_REDIS REDIS_BACKUP_DIR FAKE_AGE_FAIL FAKE_AGE_PLAINTEXT FAKE_AWS_FAIL_LS FAKE_AWS_FAIL_LS_ON_CALL FAKE_AWS_LIFECYCLE_MODE \
		FAKE_AWS_FAIL_CP_MATCH FAKE_AWS_TRUNCATE_MATCH FAKE_AWS_CORRUPT_MATCH FAKE_AWS_FAIL_HEAD FAKE_AWS_FAIL_RM
}

# make_dumps <age seconds> [with-redis=1]: one plaintext dump of each kind, plus an
# older dump and a newer .partial that must both be ignored.
make_dumps() {
	local ago="$1" redis="${2:-1}" s old
	rm -rf "$BK"
	mkdir -p "$BK/meta" "$BK/gamestate" "$BK/redis"
	s="$(stamp_ago "$ago")"
	old="$(stamp_ago $((ago + 86400)))"
	printf 'PGDMP meta %s\n' "$MARKER" >"$BK/meta/meta-$s.dump"
	printf 'PGDMP meta older %s\n' "$MARKER" >"$BK/meta/meta-$old.dump"
	printf 'partial %s\n' "$MARKER" >"$BK/meta/meta-$(stamp_ago 0).dump.partial"
	printf 'PGDMP gamestate %s with more bytes\n' "$MARKER" >"$BK/gamestate/gamestate-$s.dump"
	if [ "$redis" -eq 1 ]; then
		printf 'REDIS0011 %s\n' "$MARKER" >"$BK/redis/redis-$s.rdb"
	fi
	DUMP_STAMP="$s"
}

# fresh_bucket: empty fake object store and logs.
fresh_bucket() { rm -rf "$FAKE" "$WORK/age.log"; mkdir -p "$FAKE/bucket/test-bucket"; }
seed_set() { mkdir -p "$PREFIX_DIR/$1"; echo "file=x.age" >"$PREFIX_DIR/$1/manifest.txt"; }

run() {
	STATUS=0
	bash "$SCRIPT" "$@" >"$WORK/stdout" 2>"$WORK/stderr" || STATUS=$?
	cat "$WORK/stdout" "$WORK/stderr" >>"$ALL_OUT"
}
no_aws_writes() { ! grep -Eq '^s3 (cp|rm)' "$FAKE/calls.log" 2>/dev/null; }
no_aws_calls() { [ ! -s "$FAKE/calls.log" ]; }
no_uploads() { [ ! -s "$FAKE/uploads.log" ]; }
no_manifest_uploaded() { ! grep -q 'manifest.txt$' "$FAKE/uploads.log" 2>/dev/null; }
marker_not_in_bucket() { ! grep -rFq -- "$MARKER" "$FAKE/bucket"; }
new_set_dir() { find "$PREFIX_DIR" -mindepth 1 -maxdepth 1 -type d -newer "$WORK/t0" 2>/dev/null | head -n 1; }

# ===================================================================== dry run
reset_env; make_dumps 3600; fresh_bucket
OLD_SET="$(stamp_ago $((40 * 86400)))"
seed_set "$OLD_SET"
run
check 'dry run is the default and exits 0' test "$STATUS" -eq 0
check 'dry run says it is a dry run' grep -q 'DRY RUN: nothing encrypted, uploaded or deleted' "$WORK/stdout"
check 'dry run plans the meta dump' grep -q "meta-$DUMP_STAMP.dump .* -> s3://test-bucket/rpg-mmo/t1/[0-9]\{8\}T[0-9]\{6\}Z/meta-$DUMP_STAMP.dump.age" "$WORK/stdout"
check 'dry run plans the gamestate dump' grep -q "gamestate-$DUMP_STAMP.dump.age" "$WORK/stdout"
check 'dry run plans the redis rdb' grep -q "redis-$DUMP_STAMP.rdb.age" "$WORK/stdout"
check 'dry run plans the manifest last' grep -q 'manifest.txt .*(uploaded last)' "$WORK/stdout"
check 'dry run picks the newest dump, not the older one' not_contains "meta-$(stamp_ago $((3600 + 86400))).dump" "$WORK/stdout"
check 'dry run ignores .partial files' not_contains '.partial' "$WORK/stdout"
check 'dry run shows the retention plan' grep -q "retention would delete: s3://test-bucket/rpg-mmo/t1/$OLD_SET/" "$WORK/stdout"
check 'dry run never uploads or deletes' no_aws_writes
check 'dry run never encrypts' test ! -e "$WORK/age.log"
check 'dry run leaves the old set in place' test -f "$PREFIX_DIR/$OLD_SET/manifest.txt"

reset_env; fresh_bucket
run
check 'dry run on an empty bucket (aws ls exit 1, no output) is not an error' test "$STATUS" -eq 0
check 'dry run on an empty bucket plans no deletion' grep -q 'retention would delete: nothing' "$WORK/stdout"

reset_env; fresh_bucket; export FAKE_AWS_FAIL_LS=1
run
check 'dry run with a failing listing still exits 0' test "$STATUS" -eq 0
check 'dry run with a failing listing warns' grep -q 'WARNING: could not list' "$WORK/stderr"

# ======================================================================= apply
reset_env; make_dumps 3600; fresh_bucket; touch "$WORK/t0"; sleep 1
run --apply
SET_DIR="$(new_set_dir)"
SET_ID="$(basename "${SET_DIR:-none}")"
check 'apply exits 0' test "$STATUS" -eq 0
check 'apply creates one set named by a UTC stamp' bash -c "[[ '$SET_ID' =~ ^[0-9]{8}T[0-9]{6}Z$ ]]"
check 'apply uploads the meta ciphertext' test -f "$SET_DIR/meta-$DUMP_STAMP.dump.age"
check 'apply uploads the gamestate ciphertext' test -f "$SET_DIR/gamestate-$DUMP_STAMP.dump.age"
check 'apply uploads the redis ciphertext' test -f "$SET_DIR/redis-$DUMP_STAMP.rdb.age"
check 'apply uploads the manifest' test -f "$SET_DIR/manifest.txt"
check 'apply uploads exactly 4 objects' test "$(find "$SET_DIR" -type f | wc -l)" -eq 4
check 'the uploader saw no non-ciphertext file' absent_or_empty "$FAKE/violations.log"
check 'the plaintext marker never reached the bucket' marker_not_in_bucket
check 'every upload is a staged .age or manifest.txt' bash -c "! grep -Ev '/[^/ ]+\\.age -> |/manifest\\.txt -> ' '$FAKE/uploads.log'"
check 'no plaintext dump path was handed to the uploader' not_contains "$BK/" "$FAKE/uploads.log"
check 'the manifest is uploaded last' bash -c "tail -n 1 '$FAKE/uploads.log' | grep -q 'manifest.txt -> s3://test-bucket/rpg-mmo/t1/$SET_ID/manifest.txt$'"
check 'each upload is verified with head-object' test "$(grep -c '^s3api head-object' "$FAKE/calls.log")" -eq 4
check 'the private staging dir is removed on exit' bash -c "! test -e \"\$(head -n 1 '$FAKE/uploads.log' | cut -d' ' -f1)\""
check 'age got the recipient with -r' grep -q -- "-r $RECIPIENT" "$WORK/age.log"
check 'no endpoint flag without OFFSITE_S3_ENDPOINT' not_contains '--endpoint-url' "$FAKE/calls.log"

# ---------------------------------------------------------------- manifest
M="$SET_DIR/manifest.txt"
check 'manifest header line' grep -qx '# rpg-mmo offsite backup set' "$M"
check 'manifest format=1' grep -qx 'format=1' "$M"
check 'manifest set_id matches the prefix' grep -qx "set_id=$SET_ID" "$M"
check 'manifest created_utc is ISO-8601 UTC' grep -Eqx 'created_utc=[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z' "$M"
check 'manifest git_sha is a sha or unknown' grep -Eqx 'git_sha=([0-9a-f]{40}|unknown)' "$M"
check 'manifest host line' grep -Eq '^host=.+' "$M"
check 'manifest lists three files' test "$(grep -c '^file=' "$M")" -eq 3
manifest_ok=1
while read -r fl sl bl srcl; do
	name="${fl#file=}" sum="${sl#sha256=}" bytes="${bl#bytes=}" src="${srcl#source=}"
	obj="$SET_DIR/$name"
	[ -f "$obj" ] || { manifest_ok=0; echo "  missing object $name"; continue; }
	[ "$(sha256sum "$obj" | cut -d' ' -f1)" = "$sum" ] || { manifest_ok=0; echo "  sha256 mismatch $name"; }
	[ "$(wc -c <"$obj" | tr -d ' ')" = "$bytes" ] || { manifest_ok=0; echo "  bytes mismatch $name"; }
	[ "$name" = "$src.age" ] || { manifest_ok=0; echo "  source mismatch $name $src"; }
	[ "$(sha256sum "$obj" | cut -d' ' -f1)" != "$(sha256sum "$(find "$BK" -name "$src")" | cut -d' ' -f1)" ] ||
		{ manifest_ok=0; echo "  manifest hashed the plaintext for $name"; }
done < <(grep '^file=' "$M")
check 'manifest sha256 and bytes are those of the uploaded ciphertext' test "$manifest_ok" -eq 1
check 'manifest names the source dumps' grep -q "source=meta-$DUMP_STAMP.dump$" "$M"
check 'ciphertext round-trips through fake age' bash -c "bash '$HERE/fake-age.sh' -d -i '$M' -o '$WORK/rt' '$SET_DIR/meta-$DUMP_STAMP.dump.age' && cmp -s '$WORK/rt' '$BK/meta/meta-$DUMP_STAMP.dump'"

# ================================================================ retention
reset_env; make_dumps 3600; fresh_bucket
OLD1="$(stamp_ago $((40 * 86400)))"
OLD2="$(stamp_ago $((31 * 86400)))"
KEEP1="$(stamp_ago $((29 * 86400)))"
KEEP2="$(stamp_ago $((2 * 86400)))"
for s in "$OLD1" "$OLD2" "$KEEP1" "$KEEP2"; do seed_set "$s"; done
mkdir -p "$PREFIX_DIR/manual-keep" "$PREFIX_DIR/20200101T000000Z-copy" "$PREFIX_DIR/20201301T000000Z"
echo keep >"$PREFIX_DIR/manual-keep/x"
echo keep >"$PREFIX_DIR/20200101T000000Z-copy/x"
echo keep >"$PREFIX_DIR/20201301T000000Z/x"
echo keep >"$PREFIX_DIR/20200101T000000Z.txt"
run --apply
check 'apply with retention exits 0' test "$STATUS" -eq 0
check 'retention deletes the 40-day-old set' test ! -e "$PREFIX_DIR/$OLD1"
check 'retention keeps the 31-day-old set under 35-day default' test -f "$PREFIX_DIR/$OLD2/manifest.txt"
check 'retention keeps the 29-day-old set' test -f "$PREFIX_DIR/$KEEP1/manifest.txt"
check 'retention keeps the 2-day-old set' test -f "$PREFIX_DIR/$KEEP2/manifest.txt"
check 'retention ignores a non-matching prefix' test -f "$PREFIX_DIR/manual-keep/x"
check 'retention ignores a lookalike prefix' test -f "$PREFIX_DIR/20200101T000000Z-copy/x"
check 'retention skips a prefix with an invalid date' test -f "$PREFIX_DIR/20201301T000000Z/x"
check 'retention ignores plain objects at the prefix root' test -f "$PREFIX_DIR/20200101T000000Z.txt"
check 'retention issued exactly 1 delete' test "$(grep -c '^s3 rm' "$FAKE/calls.log")" -eq 1
check 'retention deletes are recursive on the set prefix' grep -q "^s3 rm --recursive --only-show-errors s3://test-bucket/rpg-mmo/t1/$OLD1/$" "$FAKE/calls.log"
check 'retention reports the count' grep -q 'retention: 1 set(s) older than 35 day(s) deleted' "$WORK/stdout"

reset_env; make_dumps 3600; fresh_bucket
export OFFSITE_RETENTION_DAYS=1
OLDD="$(stamp_ago $((2 * 86400)))"
NEWH="$(stamp_ago $((12 * 3600)))"
seed_set "$OLDD"; seed_set "$NEWH"
run --apply
check 'OFFSITE_RETENTION_DAYS=1 deletes a 2-day-old set' test ! -e "$PREFIX_DIR/$OLDD"
check 'OFFSITE_RETENTION_DAYS=1 keeps a 12-hour-old set' test -f "$PREFIX_DIR/$NEWH/manifest.txt"

reset_env; make_dumps 3600; fresh_bucket
seed_set "$(stamp_ago $((40 * 86400)))"
export FAKE_AWS_FAIL_RM=1
run --apply
check 'prune failure exits 1' test "$STATUS" -eq 1
check 'prune failure says the new set is complete' grep -q 'retention: aws s3 rm failed.*uploaded and complete' "$WORK/stderr"
check 'prune failure happens after the manifest upload' grep -q 'manifest.txt$' "$FAKE/uploads.log"

# ============================================================ fail closed
reset_env; make_dumps 3600; fresh_bucket
unset OFFSITE_AGE_RECIPIENTS
run --apply
check 'missing recipient exits 1' test "$STATUS" -eq 1
check 'missing recipient names the problem' grep -q 'no age recipient' "$WORK/stderr"
check 'missing recipient makes no aws call at all' no_aws_calls
check 'missing recipient uploads nothing' no_uploads
run
check 'missing recipient fails the dry run too' test "$STATUS" -eq 1

reset_env; make_dumps 3600; fresh_bucket
export OFFSITE_AGE_RECIPIENTS="ssh-ed25519"
run --apply
check 'a non-age recipient in the env is refused' test "$STATUS" -eq 1
check 'a non-age recipient uploads nothing' no_uploads

reset_env; make_dumps 3600; fresh_bucket
export OFFSITE_AGE_RECIPIENTS=" , "
run --apply
check 'a blank recipient list is refused' test "$STATUS" -eq 1

reset_env; make_dumps 3600; fresh_bucket
unset OFFSITE_AGE_RECIPIENTS
export OFFSITE_AGE_RECIPIENTS_FILE="$WORK/empty-recipients.txt"
printf '# only a comment\n\n' >"$OFFSITE_AGE_RECIPIENTS_FILE"
run --apply
check 'a recipients file with no key is refused' test "$STATUS" -eq 1
export OFFSITE_AGE_RECIPIENTS_FILE="$WORK/missing-recipients.txt"
run --apply
check 'a missing recipients file is refused' test "$STATUS" -eq 1
check 'bad recipients files upload nothing' no_uploads

reset_env; make_dumps 3600; fresh_bucket
unset OFFSITE_AGE_RECIPIENTS
export OFFSITE_AGE_RECIPIENTS_FILE="$WORK/recipients.txt"
printf '# ops key\n%s\n' "$RECIPIENT2" >"$OFFSITE_AGE_RECIPIENTS_FILE"
run --apply
check 'a recipients file alone is enough' test "$STATUS" -eq 0
check 'age got the recipients file with -R' grep -q -- "-R $OFFSITE_AGE_RECIPIENTS_FILE" "$WORK/age.log"

reset_env; make_dumps 3600; fresh_bucket
export OFFSITE_AGE_RECIPIENTS="$RECIPIENT,$RECIPIENT2" OFFSITE_AGE_RECIPIENTS_FILE="$WORK/recipients.txt"
run --apply
check 'comma-separated recipients plus a file all reach age' \
	bash -c "grep -q -- '-r $RECIPIENT -r $RECIPIENT2 -R ' '$WORK/age.log'"

reset_env; make_dumps 3600; fresh_bucket
export OFFSITE_AGE_CMD="/nonexistent/age"
run --apply
check 'missing age exits 1' test "$STATUS" -eq 1
check 'missing age is named' grep -q 'tools: age not found' "$WORK/stderr"
check 'missing age uploads nothing' no_uploads
export OFFSITE_AGE_CMD="bash $HERE/fake-age.sh" OFFSITE_AWS_CMD="/nonexistent/aws"
run --apply
check 'missing aws exits 1' test "$STATUS" -eq 1
check 'missing aws is named' grep -q 'tools: aws CLI not found' "$WORK/stderr"
export OFFSITE_AWS_CMD="bash $HERE/fake-aws.sh"

reset_env; make_dumps 3600; fresh_bucket
unset OFFSITE_S3_URI
run
check 'unset OFFSITE_S3_URI exits 1' test "$STATUS" -eq 1
check 'unset OFFSITE_S3_URI is named' grep -q 'OFFSITE_S3_URI is not set' "$WORK/stderr"
export OFFSITE_S3_URI="https://test-bucket/x"
run
check 'a non-s3 URI is refused' test "$STATUS" -eq 1

reset_env; make_dumps 3600; fresh_bucket
export FAKE_AGE_PLAINTEXT=1
run --apply
check 'an encryptor that emits plaintext is refused' test "$STATUS" -eq 1
check 'the refusal names the missing age header' grep -q 'no age header; refusing to upload' "$WORK/stderr"
check 'a plaintext-emitting encryptor uploads nothing' no_uploads
check 'the plaintext never reached the uploader' absent_or_empty "$FAKE/violations.log"
check 'the plaintext marker is not in the bucket' marker_not_in_bucket

reset_env; make_dumps 3600; fresh_bucket
export FAKE_AGE_FAIL=1
run --apply
check 'an age failure exits 1' test "$STATUS" -eq 1
check 'an age failure is named' grep -q 'encrypt: age failed' "$WORK/stderr"
check 'an age failure uploads nothing' no_uploads

reset_env; make_dumps 3600; fresh_bucket
export FAKE_AWS_FAIL_CP_MATCH="gamestate-"
run --apply
check 'an upload failure exits 1' test "$STATUS" -eq 1
check 'an upload failure is named' grep -q 'upload: aws s3 cp failed for gamestate-' "$WORK/stderr"
check 'an upload failure never uploads the manifest' no_manifest_uploaded
check 'an upload failure prunes nothing' bash -c "! grep -q '^s3 rm' '$FAKE/calls.log'"

reset_env; make_dumps 3600; fresh_bucket
export FAKE_AWS_TRUNCATE_MATCH="meta-"
run --apply
check 'a size mismatch exits 1' test "$STATUS" -eq 1
check 'a size mismatch is named' grep -q 'verify: size mismatch for meta-' "$WORK/stderr"
check 'a size mismatch never uploads the manifest' no_manifest_uploaded

reset_env; make_dumps 3600; fresh_bucket
export FAKE_AWS_FAIL_HEAD=1
run --apply
check 'a head-object failure exits 1' test "$STATUS" -eq 1
check 'a head-object failure is named' grep -q 'verify: head-object failed' "$WORK/stderr"

reset_env; make_dumps 3600; fresh_bucket
seed_set "$(stamp_ago $((40 * 86400)))"
export FAKE_AWS_FAIL_LS=1
run --apply
check 'a listing failure after upload exits 1' test "$STATUS" -eq 1
check 'a listing failure says nothing was pruned' grep -q 'nothing was pruned' "$WORK/stderr"

# ============================================================ local input
reset_env; make_dumps $((30 * 3600)); fresh_bucket
run --apply
check 'a dump older than 26h is refused' test "$STATUS" -eq 1
check 'the stale dump refusal names the limit' grep -q 'OFFSITE_MAX_AGE_HOURS=26' "$WORK/stderr"
check 'a stale dump uploads nothing' no_uploads
export OFFSITE_MAX_AGE_HOURS=48
run
check 'OFFSITE_MAX_AGE_HOURS raises the limit' test "$STATUS" -eq 0

reset_env; make_dumps 3600 0; fresh_bucket
run --apply
check 'a missing redis rdb fails' test "$STATUS" -eq 1
check 'the missing rdb is named' grep -q 'local: no redis dump' "$WORK/stderr"
check 'a missing rdb uploads nothing' no_uploads
touch "$WORK/t0"; sleep 1
run --apply --no-redis
check '--no-redis succeeds without an rdb' test "$STATUS" -eq 0
check '--no-redis uploads 2 ciphertexts + manifest' test "$(wc -l <"$FAKE/uploads.log")" -eq 3
fresh_bucket
export OFFSITE_INCLUDE_REDIS=0
run --apply
check 'OFFSITE_INCLUDE_REDIS=0 succeeds without an rdb' test "$STATUS" -eq 0

reset_env; make_dumps 3600; fresh_bucket
rm -f "$BK/gamestate/"*.dump
run
check 'a missing gamestate dump fails the dry run' test "$STATUS" -eq 1

reset_env; make_dumps 3600; fresh_bucket
mv "$BK" "$WORK/elsewhere"
export BACKUP_DIR="$WORK/nowhere"
run --dir "$WORK/elsewhere"
check '--dir overrides BACKUP_DIR' test "$STATUS" -eq 0
mv "$WORK/elsewhere" "$BK"
export BACKUP_DIR="$BK"

reset_env; make_dumps 3600; fresh_bucket
mkdir -p "$WORK/rdb-only"
mv "$BK/redis/"*.rdb "$WORK/rdb-only/"
export REDIS_BACKUP_DIR="$WORK/rdb-only"
run
check 'REDIS_BACKUP_DIR is honoured' test "$STATUS" -eq 0

# ======================================================= endpoint and URI
reset_env; make_dumps 3600; fresh_bucket
export OFFSITE_S3_ENDPOINT="https://acct.r2.cloudflarestorage.com" OFFSITE_S3_URI="s3://test-bucket/rpg-mmo/t1/"
touch "$WORK/t0"; sleep 1
run --apply
check 'apply with an endpoint exits 0' test "$STATUS" -eq 0
check 'every aws call carries --endpoint-url' \
	bash -c "! grep -v -- '--endpoint-url https://acct.r2.cloudflarestorage.com' '$FAKE/calls.log'"
check 'one trailing slash in the URI is stripped' not_contains 't1//' "$FAKE/calls.log" "$WORK/stdout"
check 'head-object gets bucket and key split from the URI' \
	grep -q '^s3api head-object --bucket test-bucket --key rpg-mmo/t1/[0-9]\{8\}T[0-9]\{6\}Z/manifest.txt ' "$FAKE/calls.log"

reset_env; make_dumps 3600; fresh_bucket
export OFFSITE_S3_URI="s3://test-bucket"
run --apply
check 'a bucket-root URI works' test "$STATUS" -eq 0
check 'a bucket-root URI uses the bare key in head-object' \
	grep -q '^s3api head-object --bucket test-bucket --key [0-9]\{8\}T[0-9]\{6\}Z/manifest.txt ' "$FAKE/calls.log"

# =================================================================== usage
reset_env
run --bogus
check 'an unknown flag exits 2' test "$STATUS" -eq 2
for v in 0 -1 abc 1.5 01; do
	export OFFSITE_RETENTION_DAYS="$v"
	run
	check "OFFSITE_RETENTION_DAYS='$v' exits 2" test "$STATUS" -eq 2
done
reset_env
export OFFSITE_MAX_AGE_HOURS=0
run
check 'OFFSITE_MAX_AGE_HOURS=0 exits 2' test "$STATUS" -eq 2
reset_env
export OFFSITE_INCLUDE_REDIS=yes
run
check 'OFFSITE_INCLUDE_REDIS=yes exits 2' test "$STATUS" -eq 2
reset_env
run --dir
check '--dir without a value exits 2' test "$STATUS" -eq 2
run --help
check '--help exits 0' test "$STATUS" -eq 0
check '--help documents --apply' grep -q -- '--apply' "$WORK/stdout"

# ======================================================== keep-min / lifecycle
reset_env; make_dumps 3600; fresh_bucket
unset OFFSITE_KEEP_MIN
run
check 'default retention is 35 days' grep -q 'retention: 35 day(s)' "$WORK/stdout"
check 'default keep-min is seven' grep -q 'keep-min 7' "$WORK/stdout"

reset_env; make_dumps 3600; fresh_bucket
export OFFSITE_RETENTION_DAYS=1 OFFSITE_KEEP_MIN=2
for age in 4 5 6 7 8; do seed_set "$(stamp_ago $((age * 86400)))"; done
run --apply
check 'keep-min apply exits 0' test "$STATUS" -eq 0
check 'keep-min protects newest two expired sets' test "$(grep -c '^s3 rm' "$FAKE/calls.log")" -eq 4
check 'keep-min retains newest expired set plus uploaded set' test -f "$PREFIX_DIR/$(stamp_ago $((4 * 86400)))/manifest.txt"
check 'keep-min deletes next oldest expired set' test ! -e "$PREFIX_DIR/$(stamp_ago $((5 * 86400)))"
check 'keep-min takes exactly two listings' test "$(grep -c '^s3 ls' "$FAKE/calls.log")" -eq 2
check 'keep-min listing is recursive' grep -q '^s3 ls --recursive s3://test-bucket/rpg-mmo/t1/$' "$FAKE/calls.log"

# Incomplete sets (no manifest.txt, left by failed uploads) must not take a
# keep-min slot, or they would push the newest complete set out of the window.
reset_env; make_dumps 3600; fresh_bucket
export OFFSITE_RETENTION_DAYS=1 OFFSITE_KEEP_MIN=2
COMPLETE_OLD="$(stamp_ago $((5 * 86400)))"
seed_set "$COMPLETE_OLD"
INCOMPLETE=()
for age in 2 3 4; do
	sid="$(stamp_ago $((age * 86400)))"
	INCOMPLETE+=("$sid")
	mkdir -p "$PREFIX_DIR/$sid"
	echo x >"$PREFIX_DIR/$sid/meta.dump.age"
done
run --apply
check 'keep-min with incomplete sets exits 0' test "$STATUS" -eq 0
check 'keep-min keeps the newest complete expired set behind incomplete ones' test -f "$PREFIX_DIR/$COMPLETE_OLD/manifest.txt"
for sid in "${INCOMPLETE[@]}"; do
	check "keep-min prunes expired incomplete set $sid" test ! -e "$PREFIX_DIR/$sid"
done

reset_env; make_dumps 3600; fresh_bucket
export OFFSITE_RETENTION_DAYS=1 OFFSITE_KEEP_MIN=2
seed_set "$(stamp_ago $((4 * 86400)))"
run
check 'dry run identifies protected expired set' grep -q 'retention would keep (newest 2)' "$WORK/stdout"
check 'protected dry run never calls cp or rm' no_aws_writes

reset_env; make_dumps 3600; fresh_bucket
seed_set "$(stamp_ago $((40 * 86400)))"
export FAKE_AWS_FAIL_LS_ON_CALL=2
run --apply
check 'keep-min listing failure exits 1' test "$STATUS" -eq 1
check 'keep-min listing failure prunes nothing' test "$(grep -c '^s3 rm' "$FAKE/calls.log" 2>/dev/null || true)" -eq 0
check 'keep-min listing failure says nothing was pruned' grep -q 'nothing was pruned' "$WORK/stderr"

for bad in 0 -1 abc 1.5 000001 100000; do
	reset_env; make_dumps 3600; fresh_bucket; export OFFSITE_KEEP_MIN="$bad"; run
	check "OFFSITE_KEEP_MIN='$bad' exits 2" test "$STATUS" -eq 2
done
reset_env; make_dumps 3600; fresh_bucket; export OFFSITE_PRUNE_MODE=bogus; run
check 'invalid OFFSITE_PRUNE_MODE exits 2' test "$STATUS" -eq 2

reset_env; make_dumps 3600; fresh_bucket
export OFFSITE_PRUNE_MODE=lifecycle OFFSITE_RETENTION_DAYS=1 FAKE_AWS_LIFECYCLE_MODE=unreadable
seed_set "$(stamp_ago $((4 * 86400)))"
run --apply
check 'lifecycle apply exits 0' test "$STATUS" -eq 0
check 'lifecycle apply never calls rm' test "$(grep -c '^s3 rm' "$FAKE/calls.log" 2>/dev/null || true)" -eq 0
check 'lifecycle apply warns overdue' grep -q 'lifecycle overdue' "$WORK/stderr"
check 'lifecycle apply reports no script deletion once' test "$(grep -c 'retention: lifecycle mode; nothing deleted by the script' "$WORK/stdout")" -eq 1
check 'lifecycle apply takes no keep-min listing' test "$(grep -c '^s3 ls --recursive' "$FAKE/calls.log" 2>/dev/null || true)" -eq 0

for mode in matching mismatch nocover emptyprefix unreadable; do
	reset_env; make_dumps 3600; fresh_bucket
	export OFFSITE_PRUNE_MODE=lifecycle FAKE_AWS_LIFECYCLE_MODE="$mode"
	seed_set "$(stamp_ago $((40 * 86400)))"
	run
	check "lifecycle dry run ($mode) exits 0" test "$STATUS" -eq 0
	check "lifecycle dry run ($mode) never writes" no_aws_writes
	check "lifecycle dry run ($mode) reports no deletion exactly once" test "$(grep -c 'retention would delete: nothing' "$WORK/stdout")" -eq 1
	case "$mode" in
	matching)
		check 'lifecycle matching rule is reported' grep -q 'Expiration.Days=35 NoncurrentVersionExpiration.NoncurrentDays=7' "$WORK/stdout"
		check 'lifecycle matching rule has no mismatch warning' not_contains 'differs from expected' "$WORK/stderr" ;;
	mismatch) check 'lifecycle mismatch warns' grep -q 'differs from expected' "$WORK/stderr" ;;
	nocover) check 'lifecycle no-cover warns' grep -q 'no covering enabled rule' "$WORK/stderr" ;;
	emptyprefix)
		check 'lifecycle whole-bucket rule covers the prefix' grep -q "rule rule1 covers prefix '':" "$WORK/stdout"
		check 'lifecycle whole-bucket rule has no no-cover warning' not_contains 'no covering enabled rule' "$WORK/stderr"
		check 'lifecycle query maps an empty prefix to None' grep -qF 'Filter.Prefix || `"None"`' "$FAKE/calls.log" ;;
	unreadable) check 'lifecycle unreadable names the AWS error code' grep -q 'cannot read bucket lifecycle (AccessDenied)' "$WORK/stdout" ;;
	esac
done

# ============================================================== credentials
check 'no AWS secret key value was ever printed' not_contains "$SECRET_MARKER" "$ALL_OUT"
check 'no AWS access key id value was ever printed' not_contains "$KEYID_MARKER" "$ALL_OUT"
check 'no AWS session token value was ever printed' not_contains "$TOKEN_MARKER" "$ALL_OUT"
check 'credentials never appear in aws argv' not_contains "$SECRET_MARKER" "$FAKE/calls.log"

echo
echo "passed: $PASS failed: $FAIL"
[[ "$FAIL" -eq 0 ]]
