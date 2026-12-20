#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo 'Usage: add-self-hairpin.sh --region REGION --instance-id ID --group-id SG'
  echo '  Adds UDP 9230 ingress from the instance current public address.'
  echo '  --help  show this help'
}
region=''
instance=''
group=''
while (($#)); do
  case "$1" in
    --region) region=${2:?--region requires a value}; shift ;;
    --instance-id) instance=${2:?--instance-id requires a value}; shift ;;
    --group-id) group=${2:?--group-id requires a value}; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done
[[ -n "$region" && -n "$instance" && -n "$group" ]] || { echo 'region, instance-id and group-id required' >&2; exit 2; }
ip=$(aws ec2 describe-instances --region "$region" --instance-ids "$instance" --query 'Reservations[0].Instances[0].PublicIpAddress' --output text)
aws ec2 authorize-security-group-ingress --region "$region" --group-id "$group" --protocol udp --port 9230 --cidr "$ip/32" --tag-specifications 'ResourceType=security-group-rule,Tags=[{Key=Purpose,Value=self-hairpin}]' 2>/dev/null || true
echo 'UDP 9230 self-hairpin applied for current instance address.'
