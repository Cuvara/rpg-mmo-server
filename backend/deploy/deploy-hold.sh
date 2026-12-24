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
# `set` writes a hold and wakes the CI runner gate at once. With no argument the script
# only checks: the CD workflow runs it that way and its output must not change.
hold_set_cmd() {
  local owner='' task='' expires='' note='' have_note=false as='' expiry now rc running
  local -a sc pg su
  shift
  while (($# > 0)); do
    case "$1" in
      --owner) owner=${2-}; shift 2 || shift ;;
      --task) task=${2-}; shift 2 || shift ;;
      --expires) expires=${2-}; shift 2 || shift ;;
      --note) note=${2-}; have_note=true; shift 2 || shift ;;
      --as) as=${2-}; shift 2 || shift ;;
      *) echo "deploy-hold: unknown argument: $1" >&2; return 2 ;;
    esac
  done
  if [[ -z "$owner" || -z "$task" || -z "$expires" ]]; then
    echo 'usage: deploy-hold.sh set --owner <o> --task <t> --expires <UTC ISO> [--note <n>] [--as <user>]' >&2
    return 2
  fi
  if [[ -n "$as" && ! "$as" =~ ^[a-z_][a-z0-9_-]*$ ]]; then
    echo "deploy-hold: --as needs a user name" >&2
    return 2
  fi
  if [[ "$owner$task$expires$note" == *[$'\r\n']* ]]; then
    echo 'deploy-hold: values must be single-line' >&2
    return 2
  fi
  if ! expiry=$(date -u -d "$expires" +%s 2>/dev/null); then
    echo "deploy-hold: refusing: expires is not a valid time: $expires" >&2
    return 2
  fi
  now=$(date -u +%s)
  if ((expiry <= now)); then
    echo "deploy-hold: refusing: expires is not in the future: $expires" >&2
    return 2
  fi
  if [[ -e "$hold_file" ]]; then
    echo "deploy-hold: refusing: a hold already exists at $hold_file; inspect and remove it first" >&2
    return 1
  fi
  # noclobber makes the create exclusive; a hold that appears meanwhile is not overwritten.
  # --as <user> writes the file as that user (on the VM: gha-runner, who owns the hold
  # directory) while the gate trigger below still runs as the caller (a sudoer).
  if [[ -n "$as" ]]; then
    read -ra su <<< "${DEPLOY_HOLD_SUDO:-sudo}"
    if ! {
      printf 'owner=%s\ntask=%s\nexpires=%s\n' "$owner" "$task" "$expires"
      if [[ "$have_note" == true ]]; then printf 'note=%s\n' "$note"; fi
    } | "${su[@]}" -n -u "$as" sh -c 'umask 0027; set -C; cat > "$1"' sh "$hold_file" 2>/dev/null; then
      echo "deploy-hold: refusing: cannot create $hold_file exclusively as $as" >&2
      return 1
    fi
  elif ! (
    umask 0027
    set -C
    {
      printf 'owner=%s\ntask=%s\nexpires=%s\n' "$owner" "$task" "$expires"
      if [[ "$have_note" == true ]]; then printf 'note=%s\n' "$note"; fi
    } > "$hold_file"
  ) 2>/dev/null; then
    echo "deploy-hold: refusing: cannot create $hold_file exclusively" >&2
    return 1
  fi
  echo "hold_file=$hold_file"
  # Trigger the gate now instead of waiting for the next 20 s timer tick. A failed
  # trigger is a warning only: the timer still runs the gate within 20 s.
  read -ra sc <<< "${DEPLOY_HOLD_SYSTEMCTL:-sudo -n systemctl}"
  if ! "${sc[@]}" start --no-block ci-runner-gate.service; then
    echo 'deploy-hold: warning: could not trigger ci-runner-gate.service; the timer runs it within 20 s' >&2
  fi
  read -ra pg <<< "${DEPLOY_HOLD_PGREP:-pgrep}"
  rc=0
  "${pg[@]}" -u ghrunner -x Runner.Worker >/dev/null 2>&1 || rc=$?
  case "$rc" in
    0) running=yes ;;
    1) running=no ;;
    *) running=unknown ;;
  esac
  echo "runner_worker_running=$running"
  if [[ "$running" != no ]]; then
    echo "deploy-hold: warning: a CI job may still be running (runner_worker_running=$running); the gate never stops it. Wait for it to end before measuring." >&2
  fi
}

if (($# > 0)); then
  case "$1" in
    set) hold_set_cmd "$@"; exit $? ;;
    *) echo "deploy-hold: unknown subcommand: $1" >&2; exit 2 ;;
  esac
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
