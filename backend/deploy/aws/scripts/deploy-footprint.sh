#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: deploy-footprint.sh [--apply] [--region REGION] [--stack-name NAME]
  --apply             create or update the stack (default is validation only)
  --region REGION    AWS region (default AWS_REGION, AWS_DEFAULT_REGION, or ap-southeast-2)
  --stack-name NAME  CloudFormation stack name
  --help              show this help
Required environment: BUDGET_EMAIL, BUDGET_ACTUAL_THRESHOLD1, BUDGET_ACTUAL_THRESHOLD2.
AdminCidr is read from ADMIN_CIDR or prompted and is never written to disk.
EOF
}
apply=false
region=${AWS_REGION:-${AWS_DEFAULT_REGION:-ap-southeast-2}}
stack=rpg-portable-footprint
while (($#)); do
  case "$1" in
    --apply) apply=true ;;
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
: "${BUDGET_ACTUAL_THRESHOLD1:?set BUDGET_ACTUAL_THRESHOLD1}"
: "${BUDGET_ACTUAL_THRESHOLD2:?set BUDGET_ACTUAL_THRESHOLD2}"
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
template="$root/cloudformation/footprint.yaml"
cmd=(aws cloudformation deploy --region "$region" --stack-name "$stack" --template-file "$template"
  --capabilities CAPABILITY_NAMED_IAM --parameter-overrides
  "AdminCidr=$admin" "BudgetEmail=$BUDGET_EMAIL"
  "BudgetActualThreshold1=$BUDGET_ACTUAL_THRESHOLD1"
  "BudgetActualThreshold2=$BUDGET_ACTUAL_THRESHOLD2")
echo "Deployment command: aws cloudformation deploy --region $region --stack-name $stack ... AdminCidr=<redacted> BudgetEmail=<redacted>"
aws cloudformation validate-template --region "$region" --template-body "file://$template" >/dev/null
if ! $apply; then
  echo 'Dry run complete: validate-template only; no resources changed.'
  exit 0
fi
"${cmd[@]}"
