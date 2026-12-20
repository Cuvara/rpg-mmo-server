#!/usr/bin/env bash
set +x
set -euo pipefail

usage() {
  echo 'Usage: add-self-hairpin.sh --region REGION --instance-id ID --group-id SG'
  echo '  Reconciles tagged UDP 9230 ingress to the instance current public address.'
  echo '  Revokes stale Purpose=self-hairpin rules; other AWS errors fail the command.'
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
[[ $group =~ ^sg-[0-9a-f]+$ ]] || { echo 'invalid security group ID' >&2; exit 2; }
ip=$(aws ec2 describe-instances --region "$region" --instance-ids "$instance" --query 'Reservations[0].Instances[0].PublicIpAddress' --output text)
[[ $ip =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] || { echo 'instance has no valid public IPv4 address' >&2; exit 1; }
IFS=. read -r -a octets <<<"$ip"
for octet in "${octets[@]}"; do
  ((10#$octet <= 255)) || { echo 'instance has no valid public IPv4 address' >&2; exit 1; }
done
groups=$(aws ec2 describe-instances --region "$region" --instance-ids "$instance" \
  --query 'Reservations[0].Instances[0].SecurityGroups[].GroupId' --output text)
[[ " ${groups//$'\t'/ } " == *" $group "* ]] || { echo 'security group is not attached to the instance' >&2; exit 1; }
# JMESPath backticks are JSON literals, not shell substitutions.
# shellcheck disable=SC2016
rules=$(aws ec2 describe-security-group-rules --region "$region" \
  --filters "Name=group-id,Values=$group" 'Name=tag:Purpose,Values=self-hairpin' \
  --query 'SecurityGroupRules[?IsEgress==`false` && IpProtocol==`udp` && FromPort==`9230` && ToPort==`9230`].[SecurityGroupRuleId,CidrIpv4]' --output text)
while read -r rule_id cidr; do
  [[ -n $rule_id ]] || continue
  [[ $cidr != "$ip/32" ]] || continue
  aws ec2 revoke-security-group-ingress --region "$region" --group-id "$group" \
    --security-group-rule-ids "$rule_id" >/dev/null
done <<<"$rules"
if result=$(aws ec2 authorize-security-group-ingress --region "$region" --group-id "$group" \
    --protocol udp --port 9230 --cidr "$ip/32" \
    --tag-specifications 'ResourceType=security-group-rule,Tags=[{Key=Purpose,Value=self-hairpin}]' 2>&1); then
  :
elif [[ $result != *'(InvalidPermission.Duplicate)'* ]]; then
  printf '%s\n' "$result" >&2
  exit 1
fi
echo 'UDP 9230 self-hairpin applied for current instance address.'
