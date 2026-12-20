#!/usr/bin/env bash
# s3-copy.sh - copy the encrypted offsite backup objects from the old account's
# bucket to the new account's bucket through a local directory on the operator PC.
#
# Nothing is decrypted: the objects are age ciphertext plus manifest.txt, and the
# script never reads an age identity. The identity stays on the owner PC.
#
# Dry run is the default: it lists the source prefix (read only) and prints the plan.
# --apply downloads, verifies key+size against the source listing, uploads, then
# verifies the destination listing against the source listing. It stops at the first
# mismatch.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: s3-copy.sh --src-bucket NAME --dst-bucket NAME --dir DIR [options]
  --src-bucket NAME   old account bucket (read)
  --dst-bucket NAME   new account bucket (write)
  --dir DIR           local staging directory; must not exist or must be empty
  --prefix PREFIX     key prefix to copy (default rpg-mmo/test-cloud/)
  --src-region R      region of the source bucket (default AWS_DEFAULT_REGION or ap-southeast-2)
  --dst-region R      region of the destination bucket (default: the source region)
  --src-profile P     AWS CLI profile for the old account
  --dst-profile P     AWS CLI profile for the new account
  --cleanup           remove the staging directory after the verified upload
  --dry-run           list the source and print the plan (default)
  --apply             copy and verify
  -h, --help          show this help
The staging directory holds only age ciphertext and manifest.txt. Objects that are
neither are reported as warnings and still copied byte for byte. Only current object
versions are copied; noncurrent versions and expiry state are not. Object timestamps
restart in the new bucket, so the lifecycle clock of every copied set restarts too.
Exit codes: 0 ok, 1 failure or verification mismatch, 2 bad usage.
EOF
}

die() { echo "s3-copy: $*" >&2; exit 1; }
bad() { echo "s3-copy: $*" >&2; usage >&2; exit 2; }

src_bucket='' dst_bucket='' dir='' prefix='rpg-mmo/test-cloud/'
src_region=${AWS_DEFAULT_REGION:-ap-southeast-2}
dst_region=''
src_profile='' dst_profile=''
cleanup=false apply=false
while (($#)); do
  case "$1" in
    --src-bucket) src_bucket=${2:?--src-bucket requires a value}; shift ;;
    --dst-bucket) dst_bucket=${2:?--dst-bucket requires a value}; shift ;;
    --dir) dir=${2:?--dir requires a value}; shift ;;
    --prefix) prefix=${2:?--prefix requires a value}; shift ;;
    --src-region) src_region=${2:?--src-region requires a value}; shift ;;
    --dst-region) dst_region=${2:?--dst-region requires a value}; shift ;;
    --src-profile) src_profile=${2:?--src-profile requires a value}; shift ;;
    --dst-profile) dst_profile=${2:?--dst-profile requires a value}; shift ;;
    --cleanup) cleanup=true ;;
    --dry-run) apply=false ;;
    --apply) apply=true ;;
    -h|--help) usage; exit 0 ;;
    *) bad "unknown option: $1" ;;
  esac
  shift
done
[[ -n $src_bucket && -n $dst_bucket && -n $dir ]] || bad '--src-bucket, --dst-bucket and --dir are required'
[[ $src_bucket =~ ^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$ ]] || bad 'invalid source bucket name'
[[ $dst_bucket =~ ^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$ ]] || bad 'invalid destination bucket name'
[[ $prefix =~ ^[A-Za-z0-9._/-]+/$ ]] || bad 'prefix must end with / and use only A-Za-z0-9._/-'
[[ $prefix != /* ]] || bad 'prefix must not start with /'
dst_region=${dst_region:-$src_region}
command -v aws >/dev/null || die 'aws CLI is required'
for tool in sort awk find diff; do
  command -v "$tool" >/dev/null || die "$tool is required"
done

src_aws=(aws --region "$src_region")
[[ -z $src_profile ]] || src_aws+=(--profile "$src_profile")
dst_aws=(aws --region "$dst_region")
[[ -z $dst_profile ]] || dst_aws+=(--profile "$dst_profile")

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# list_bucket CMD... BUCKET OUTFILE: writes "relative-key<TAB>size", sorted, without
# directory placeholder keys.
list_bucket() {
  local -n cli=$1
  local bucket=$2 out=$3
  "${cli[@]}" s3api list-objects-v2 --bucket "$bucket" --prefix "$prefix" \
    --output text --query 'Contents[].[Key,Size]' >"$out.raw" \
    || die "cannot list s3://$bucket/$prefix"
  awk -F'\t' -v p="$prefix" 'NF == 2 && $2 ~ /^[0-9]+$/ && index($1, p) == 1 {
      k = substr($1, length(p) + 1)
      if (k != "" && k !~ /\/$/) print k "\t" $2
    }' "$out.raw" | LC_ALL=C sort >"$out"
}

summary() { awk -F'\t' '{ n++; s += $2 } END { printf "%d objects, %d bytes\n", n + 0, s + 0 }' "$1"; }

list_bucket src_aws "$src_bucket" "$work/src.tsv"
count=$(wc -l <"$work/src.tsv" | tr -d ' ')
echo "source: $(summary "$work/src.tsv")"
odd=$(awk -F'\t' '$1 !~ /\.age$/ && $1 !~ /(^|\/)manifest\.txt$/' "$work/src.tsv" | wc -l | tr -d ' ')
((odd == 0)) || echo "warning: $odd source objects are neither .age ciphertext nor manifest.txt; review before applying" >&2
((count > 0)) || die 'source prefix is empty; refusing to continue'

if [[ -d $dir && -n $(find "$dir" -mindepth 1 -print -quit) ]] || [[ -e $dir && ! -d $dir ]]; then
  die 'staging directory exists and is not empty'
fi

if ! $apply; then
  cat <<EOF
Dry run: nothing downloaded, nothing uploaded.
Plan:
  1. download s3://$src_bucket/$prefix to the staging directory (umask 077)
  2. verify key + size of every file against the source listing
  3. upload to s3://$dst_bucket/$prefix
  4. list the destination and verify key + size against the source listing
Rerun with --apply to act.
EOF
  exit 0
fi

umask 077
mkdir -p "$dir"
echo "downloading $count objects"
"${src_aws[@]}" s3 sync "s3://$src_bucket/$prefix" "$dir/" --only-show-errors || die 'download failed'

(cd "$dir" && find . -type f -printf '%P\t%s\n') | LC_ALL=C sort >"$work/local.tsv"
if ! diff -q "$work/src.tsv" "$work/local.tsv" >/dev/null; then
  diff "$work/src.tsv" "$work/local.tsv" | head -20 >&2 || true
  die 'local copy does not match the source listing (key or size); nothing uploaded'
fi
echo "local verified: $(summary "$work/local.tsv")"

echo "uploading to s3://$dst_bucket/$prefix"
"${dst_aws[@]}" s3 sync "$dir/" "s3://$dst_bucket/$prefix" --only-show-errors || die 'upload failed'

list_bucket dst_aws "$dst_bucket" "$work/dst.tsv"
# Keys the destination already held are tolerated only when they are not in the source set.
awk -F'\t' 'NR == FNR { want[$1] = $2; next } ($1 in want) { print }' "$work/src.tsv" "$work/dst.tsv" >"$work/dst-common.tsv"
if ! diff -q "$work/src.tsv" "$work/dst-common.tsv" >/dev/null; then
  diff "$work/src.tsv" "$work/dst-common.tsv" | head -20 >&2 || true
  die 'destination does not match the source listing (key or size)'
fi
echo "destination verified: $(summary "$work/dst-common.tsv") match the source"

if $cleanup; then
  rm -rf -- "$dir"
  echo 'staging directory removed'
else
  echo 'staging directory kept (ciphertext only); remove it after the restore is verified'
fi
echo 'done'
