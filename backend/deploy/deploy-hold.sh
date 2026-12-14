#!/usr/bin/env bash
# Read measurement holds as data, never shell code. GNU date is available on the VM.
set -euo pipefail

default_hold_file="$HOME/deploy-hold"
hold_file="${DEPLOY_HOLD_FILE:-$default_hold_file}"
legacy_hold_file=false
# During migration to a shared hold path, a stale runner-home hold must not be
# silently ignored. Prefer it when the configured path differs and warn below.
if [[ -n "${DEPLOY_HOLD_FILE:-}" && -e "$default_hold_file" && ! "$hold_file" -ef "$default_hold_file" ]]; then
  hold_file="$default_hold_file"
  legacy_hold_file=true
fi
held=false
reason='no deploy hold'
annotation=''

if [[ "$legacy_hold_file" == true ]]; then
  held=true
  annotation=warning
  reason="Deploy HELD by legacy hold at $default_hold_file; configured path is $DEPLOY_HOLD_FILE; reconcile both hold paths before clearing the hold"
elif [[ -e "$hold_file" ]]; then
  owner=unknown
  task=unspecified
  expires=''
  # A failed read is an internal error: do not report a successful hold check.
  [[ -f "$hold_file" && -r "$hold_file" ]] || { echo '::error::cannot read deploy hold' >&2; exit 1; }
  content=$(cat -- "$hold_file")
  while IFS= read -r line || [[ -n "$line" ]]; do
    line=${line%$'\r'}
    case "$line" in
      owner=*) owner=${line#owner=} ;;
      task=*) task=${line#task=} ;;
      expires=*) expires=${line#expires=} ;;
    esac
  done <<< "$content"
  now=$(date -u +%s)
  if [[ -z "$expires" ]] || ! expiry=$(date -u -d "$expires" +%s 2>/dev/null); then
    held=true
    annotation=warning
    reason='deploy hold has no valid expires=; honoured until the file is removed'
  elif (( expiry > now )); then
    held=true
    annotation=notice
    reason="Deploy HELD by $owner for $task until $expires: deploy skipped; remove $hold_file or wait for expiry"
  else
    annotation=warning
    reason='expired deploy hold ignored'
  fi
fi

# Output values must remain one line, including when a custom path is supplied.
reason=${reason//$'\r'/ }
reason=${reason//$'\n'/ }
if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
  printf 'held=%s\nhold_reason=%s\n' "$held" "$reason" >> "$GITHUB_OUTPUT"
else
  printf 'held=%s\nhold_reason=%s\n' "$held" "$reason"
fi
if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
  printf '%s\n' "$reason" >> "$GITHUB_STEP_SUMMARY"
fi
if [[ -n "$annotation" ]]; then
  # Escape workflow command data; the hold file is untrusted.
  message=${reason//%/%25}
  printf '::%s::%s\n' "$annotation" "$message"
fi
