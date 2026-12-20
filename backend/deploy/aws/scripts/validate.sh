#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo 'Usage: validate.sh [template]'
  echo '  Validates CloudFormation, runs cfn-lint when installed, and rejects IP literals.'
}
if [[ ${1:-} == -h || ${1:-} == --help ]]; then usage; exit 0; fi
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
template=${1:-"$root/cloudformation/footprint.yaml"}
aws_cli=${AWS_CLI:-aws}
if ! command -v "$aws_cli" >/dev/null && command -v aws.exe >/dev/null; then aws_cli=aws.exe; fi
command -v "$aws_cli" >/dev/null || { echo 'aws CLI is required' >&2; exit 1; }
template_uri="file://$template"
if command -v cygpath >/dev/null; then
  template_uri="file://$(cygpath -m "$template")"
elif [[ "$aws_cli" == aws.exe ]] && command -v wslpath >/dev/null; then
  template_uri="file://$(wslpath -w "$template")"
fi
"$aws_cli" cloudformation validate-template --template-body "$template_uri" >/dev/null
cloudformation='PASS'
lint='NOT_INSTALLED'
if command -v cfn-lint >/dev/null; then
  cfn-lint "$template"
  lint='PASS'
fi
ip_guard='PASS'
if grep -En '([0-9]{1,3}\.){3}[0-9]{1,3}/[0-9]{1,2}' "$template" | grep -Ev '0\.0\.0\.0/0|10\.42\.'; then
  ip_guard='FAIL'
fi
[[ "$ip_guard" == PASS ]] || { echo 'Validation summary: FAIL (IP literal guard)' >&2; exit 1; }
echo "Validation summary: CloudFormation=$cloudformation cfn-lint=$lint IP-literal-guard=$ip_guard"
