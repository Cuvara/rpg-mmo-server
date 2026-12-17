#!/usr/bin/env bash
set -euo pipefail
DEPLOY=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
PYTHON=${PYTHON:-python3}
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
"$PYTHON" "$DEPLOY/status/provision.py" --inventory "$DEPLOY/status/hosts.example.tsv" \
    --dry-run --offline > "$work/plan"
grep -Fx 'create monitor: Control plane health' "$work/plan"
grep -Fx 'create monitor: StudioHub HTTPS' "$work/plan"
grep -Fx 'create monitor: Cloud test gateway' "$work/plan"
grep -Fx 'create monitor: Cloud test Nakama' "$work/plan"
grep -Fx 'create monitor: Dedicated test gateway' "$work/plan"
grep -Fx 'create monitor: Dedicated test Nakama' "$work/plan"
grep -Fx 'create page: rpg-status' "$work/plan"
grep -F 'group Control plane:' "$work/plan"
grep -F 'group Portal:' "$work/plan"
grep -F 'group Hosts:' "$work/plan"
grep -Fx 'Game traffic uses UDP, which this page does not probe; a host can be up here while gameplay is degraded.' "$work/plan"
printf 'group\tname\ttype\ttarget\tport\nHosts\tBroken\tport\t203.0.113.10\t70000\n' > "$work/bad.tsv"
set +e
"$PYTHON" "$DEPLOY/status/provision.py" --inventory "$work/bad.tsv" \
    --dry-run --offline > "$work/bad-output" 2>&1
code=$?
set -e
[[ "$code" == 2 ]] || { echo "Expected invalid inventory exit 2; got $code" >&2; exit 1; }
bash -n "$DEPLOY/status/run.sh"
echo 'PASS: offline plan, invalid inventory exit code, launcher syntax'
