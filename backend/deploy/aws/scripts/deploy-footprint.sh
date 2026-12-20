#!/usr/bin/env bash
set +x
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: deploy-footprint.sh [--apply] [--region REGION] [--stack-name NAME] [options]
  --apply                 create or update the stack (default is a dry run: validate-template only)
  --dry-run               validation only (the default)
  --region REGION         AWS region (default AWS_REGION, AWS_DEFAULT_REGION, or ap-southeast-2)
  --stack-name NAME       CloudFormation stack name
Optional stack parameters (flag, or the environment variable in brackets):
  --enable-eip            attach an Elastic IP to the test instance [ENABLE_ELASTIC_IP=true]
  --enable-loadgen        also create the load generator instance [LOADGEN_ENABLED=true]
  --public-key-file PATH  import this SSH PUBLIC key file as the key pair [PUBLIC_KEY_FILE]
  --bucket-suffix SUFFIX  offsite bucket suffix, a-z 0-9 - (default: the account id) [BUCKET_SUFFIX]
  --key-pair-name NAME    key pair name (template default rpg-test) [KEY_PAIR_NAME]
  --instance-type TYPE    test instance type (template default m7i-flex.large) [INSTANCE_TYPE]
  -h, --help              show this help
Required environment: BUDGET_EMAIL, BUDGET_LIMIT_AMOUNT (USD),
BUDGET_ACTUAL_THRESHOLD1, BUDGET_ACTUAL_THRESHOLD2 (percentages of the limit).
AdminCidr is read from ADMIN_CIDR or prompted and is never written to disk.
AdminCidr, budget values and the public key are never printed. The public key file is read,
never echoed; a private key is refused.
On first create, resolves the Canonical Ubuntu AMI from SSM. On update, pins the
existing test instance ImageId; it never refreshes the AMI from SSM.
Passes bootstrap/user-data.yaml as TestInstance cloud-init UserData.
EOF
}
apply=false
eip=${ENABLE_ELASTIC_IP:-false}
loadgen=${LOADGEN_ENABLED:-false}
key_file=${PUBLIC_KEY_FILE:-}
bucket_suffix=${BUCKET_SUFFIX:-}
key_name=${KEY_PAIR_NAME:-}
instance_type=${INSTANCE_TYPE:-}
region=${AWS_REGION:-${AWS_DEFAULT_REGION:-ap-southeast-2}}
stack=rpg-portable-footprint
while (($#)); do
  case "$1" in
    --apply) apply=true ;;
    --dry-run) apply=false ;;
    --enable-eip) eip=true ;;
    --enable-loadgen) loadgen=true ;;
    --public-key-file) key_file=${2:?--public-key-file requires a value}; shift ;;
    --bucket-suffix) bucket_suffix=${2:?--bucket-suffix requires a value}; shift ;;
    --key-pair-name) key_name=${2:?--key-pair-name requires a value}; shift ;;
    --instance-type) instance_type=${2:?--instance-type requires a value}; shift ;;
    --region) region=${2:?--region requires a value}; shift ;;
    --stack-name) stack=${2:?--stack-name requires a value}; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done
admin=${ADMIN_CIDR:-}
if [[ -z "$admin" ]]; then
  read -r -p 'AdminCidr (administrator CIDR): ' admin
fi
[[ "$admin" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}/[0-9]{1,2}$ ]] || { echo 'AdminCidr must be CIDR' >&2; exit 2; }
: "${BUDGET_EMAIL:?set BUDGET_EMAIL}"
: "${BUDGET_LIMIT_AMOUNT:?set BUDGET_LIMIT_AMOUNT}"
: "${BUDGET_ACTUAL_THRESHOLD1:?set BUDGET_ACTUAL_THRESHOLD1}"
: "${BUDGET_ACTUAL_THRESHOLD2:?set BUDGET_ACTUAL_THRESHOLD2}"
[[ $eip == true || $eip == false ]] || { echo 'ENABLE_ELASTIC_IP must be true or false' >&2; exit 2; }
[[ $loadgen == true || $loadgen == false ]] || { echo 'LOADGEN_ENABLED must be true or false' >&2; exit 2; }
[[ $bucket_suffix =~ ^[a-z0-9-]*$ ]] || { echo 'bucket suffix must match a-z 0-9 -' >&2; exit 2; }
[[ $key_name =~ ^[A-Za-z0-9._-]*$ ]] || { echo 'key pair name must match A-Za-z0-9._-' >&2; exit 2; }
[[ $instance_type =~ ^[a-z0-9.-]*$ ]] || { echo 'instance type must match a-z 0-9 . -' >&2; exit 2; }
public_key=''
if [[ -n $key_file ]]; then
  [[ -f $key_file && -r $key_file ]] || { echo 'public key file is not a readable file' >&2; exit 2; }
  [[ $(wc -c <"$key_file") -le 4096 ]] || { echo 'public key file is too large' >&2; exit 2; }
  ! grep -q 'PRIVATE KEY' "$key_file" || { echo 'refusing a private key: pass the public key file' >&2; exit 2; }
  public_key=$(tr -d '\r' <"$key_file" | sed -n '1p')
  [[ $(grep -c . "$key_file") -eq 1 ]] || { echo 'public key file must hold exactly one line' >&2; exit 2; }
  [[ $public_key =~ ^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp[0-9]+)[[:space:]]+[A-Za-z0-9+/=]+([[:space:]].*)?$ ]] \
    || { echo 'public key file must hold one OpenSSH public key (a private key is refused)' >&2; exit 2; }
fi
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
template="$root/cloudformation/footprint.yaml"
# Git Bash and WSL callers of a Windows aws.exe need a Windows path for the template.
template_path=$template
aws_cli=${AWS_CLI:-aws}
if ! command -v "$aws_cli" >/dev/null && command -v aws.exe >/dev/null; then aws_cli=aws.exe; fi
if command -v cygpath >/dev/null; then
  template_path=$(cygpath -m "$template")
elif [[ "$aws_cli" == aws.exe ]] && command -v wslpath >/dev/null; then
  template_path=$(wslpath -w "$template")
fi
cmd=("$aws_cli" cloudformation deploy --region "$region" --stack-name "$stack" --template-file "$template_path"
  --capabilities CAPABILITY_NAMED_IAM --no-fail-on-empty-changeset --parameter-overrides
  "AdminCidr=$admin" "BudgetEmail=$BUDGET_EMAIL" "BudgetLimitAmount=$BUDGET_LIMIT_AMOUNT"
  "BudgetActualThreshold1=$BUDGET_ACTUAL_THRESHOLD1"
  "BudgetActualThreshold2=$BUDGET_ACTUAL_THRESHOLD2")
shown='AdminCidr=<redacted> BudgetEmail=<redacted> BudgetLimitAmount=<redacted>'
add_param() { # NAME VALUE SHOWN
  cmd+=("$1=$2")
  shown+=" $1=$3"
}
if [[ $eip == true ]]; then add_param EnableElasticIp true true; fi
if [[ $loadgen == true ]]; then add_param LoadgenEnabled true true; fi
if [[ -n $public_key ]]; then add_param PublicKeyMaterial "$public_key" '<redacted>'; fi
if [[ -n $bucket_suffix ]]; then add_param BucketSuffix "$bucket_suffix" "$bucket_suffix"; fi
if [[ -n $key_name ]]; then add_param KeyPairName "$key_name" "$key_name"; fi
if [[ -n $instance_type ]]; then add_param InstanceType "$instance_type" "$instance_type"; fi
echo "Deployment command: aws cloudformation deploy --region $region --stack-name $stack ... $shown"
command -v "$aws_cli" >/dev/null || { echo 'aws CLI is required' >&2; exit 1; }
"$aws_cli" cloudformation validate-template --region "$region" --template-body "file://$template_path" >/dev/null
if ! $apply; then
  echo 'Dry run complete: validate-template only; no resources changed.'
  exit 0
fi
# Only an explicit stack-not-found response permits first-create resolution.
# Authentication, authorization and transient errors must never select a fresh AMI.
stack_error=$(mktemp)
trap 'rm -f -- "$stack_error"' EXIT
if "$aws_cli" cloudformation describe-stacks --region "$region" --stack-name "$stack" \
    --query 'Stacks[0].StackId' --output text >/dev/null 2>"$stack_error"; then
  status=$("$aws_cli" cloudformation describe-stacks --region "$region" --stack-name "$stack" \
    --query 'Stacks[0].StackStatus' --output text)
  [[ $status != ROLLBACK_COMPLETE ]] || { echo 'stack is ROLLBACK_COMPLETE from a failed first create; delete it, then rerun' >&2; exit 1; }
  instance_id=$("$aws_cli" cloudformation describe-stack-resource --region "$region" \
    --stack-name "$stack" --logical-resource-id TestInstance \
    --query 'StackResourceDetail.PhysicalResourceId' --output text)
  [[ $instance_id =~ ^i-[0-9a-f]+$ ]] || { echo 'existing stack has no test instance; refusing an AMI refresh' >&2; exit 1; }
  ami=$("$aws_cli" ec2 describe-instances --region "$region" --instance-ids "$instance_id" \
    --query 'Reservations[0].Instances[0].ImageId' --output text)
elif grep -q '(ValidationError)' "$stack_error" && grep -q 'does not exist' "$stack_error"; then
  ami=$(MSYS_NO_PATHCONV=1 "$aws_cli" ssm get-parameter --region "$region" \
    --name /aws/service/canonical/ubuntu/server/24.04/stable/current/amd64/hvm/ebs-gp3/ami-id \
    --query 'Parameter.Value' --output text)
else
  cat "$stack_error" >&2
  exit 1
fi
[[ $ami =~ ^ami-[0-9a-f]+$ ]] || { echo 'could not obtain a pinned AMI ID; refusing deployment' >&2; exit 1; }
cmd+=("Ami=$ami" "CloudInitSeed=$(tr -d '\r' <"$root/bootstrap/user-data.yaml")")
"${cmd[@]}"
