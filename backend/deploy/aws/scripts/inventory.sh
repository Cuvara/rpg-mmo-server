#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: inventory.sh REGION [--bucket BUCKET] [--stack-name NAME] [--role-name NAME]
  --bucket NAME       bucket to inspect (default rpg-mmo-offsite-ACCOUNT_ID)
  --stack-name NAME   CloudFormation stack (default rpg-portable-footprint)
  --role-name NAME    IAM role (default rpg-mmo-offsite-uploader-role)
  --help              show this help
EOF
}
if [[ ${1:-} == -h || ${1:-} == --help ]]; then
  usage
  exit 0
fi
region=${1:-}
shift || true
bucket=''
stack='rpg-portable-footprint'
role='rpg-mmo-offsite-uploader-role'
while (($#)); do
  case "$1" in
    --bucket) bucket=${2:?--bucket requires a value}; shift ;;
    --stack-name) stack=${2:?--stack-name requires a value}; shift ;;
    --role-name) role=${2:?--role-name requires a value}; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done
[[ -n "$region" ]] || { echo 'region required' >&2; usage >&2; exit 2; }
aws_bin=${AWS_CLI:-aws}
command -v "$aws_bin" >/dev/null || { echo 'aws CLI is required' >&2; exit 1; }
redact() {
  sed -E 's/([0-9]{1,3}\.){3}[0-9]{1,3}/REDACTED/g; s#(arn:aws:[^:]+:[^:]*:)\S+#\1REDACTED#g'
}
run_op() {
  local label=$1; shift
  local output first
  echo "## $label"
  if ! output=$("$aws_bin" "$@" --region "$region" --output json 2>&1); then
    first=${output%%$'\n'*}
    printf 'ERROR %s: %s\n' "$label" "$first" | redact >&2
    return 0
  fi
  printf '%s\n' "$output" | redact
}
if ! account_id=$("$aws_bin" sts get-caller-identity --region "$region" --query Account --output text 2>&1); then
  printf 'ERROR sts get-caller-identity: %s\n' "${account_id%%$'\n'*}" | redact >&2
  account_id='unknown'
fi
[[ -n "$bucket" ]] || bucket="rpg-mmo-offsite-$account_id"
run_op 'ec2 describe-instances' ec2 describe-instances
run_op 'ec2 describe-security-groups' ec2 describe-security-groups
run_op 'ec2 describe-volumes' ec2 describe-volumes
run_op 'ec2 describe-key-pairs' ec2 describe-key-pairs
run_op 'ec2 describe-addresses' ec2 describe-addresses
run_op 'ec2 describe-vpcs' ec2 describe-vpcs
run_op 'ec2 describe-subnets' ec2 describe-subnets
run_op 'iam list-roles' iam list-roles
run_op 'iam list-instance-profiles' iam list-instance-profiles
run_op 'iam get-role-policy' iam get-role-policy --role-name "$role" --policy-name offsite-upload-only
run_op 's3api list-buckets' s3api list-buckets
run_op 's3api get-bucket-versioning' s3api get-bucket-versioning --bucket "$bucket"
run_op 's3api get-bucket-encryption' s3api get-bucket-encryption --bucket "$bucket"
run_op 's3api get-bucket-lifecycle-configuration' s3api get-bucket-lifecycle-configuration --bucket "$bucket"
run_op 's3api get-bucket-ownership-controls' s3api get-bucket-ownership-controls --bucket "$bucket"
run_op 's3api get-public-access-block' s3api get-public-access-block --bucket "$bucket"
run_op 'budgets describe-budgets' budgets describe-budgets --account-id "$account_id"
run_op 'cloudformation describe-stacks' cloudformation describe-stacks --stack-name "$stack"
