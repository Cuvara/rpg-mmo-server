#!/usr/bin/env bash
# Offline contract checks. Requires Bash, GNU date, and Python 3 for JSON assertions.
set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
helper=$root/monitoring/notify.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
python_cmd=${PYTHON:-python3}
command -v "$python_cmd" >/dev/null || { echo 'Python 3 required' >&2; exit 1; }
pass=0 fail=0
check() {
  local name=$1
  shift
  if "$@"; then
    printf 'PASS %s\n' "$name"; pass=$((pass + 1))
  else
    printf 'FAIL %s\n' "$name"; fail=$((fail + 1))
  fi
}
cat > "$tmp/curl" <<'FAKE'
#!/usr/bin/env bash
set -eu
printf 'called\n' >> "$CAPTURE/calls"
while (($#)); do
  case "$1" in
    --data-binary) printf '%s' "$2" > "$CAPTURE/body"; shift 2 ;;
    --request) printf '%s' "$2" > "$CAPTURE/method"; shift 2 ;;
    --header) printf '%s' "$2" > "$CAPTURE/header"; shift 2 ;;
    http*) printf '%s' "$1" > "$CAPTURE/url"; shift ;;
    *) shift ;;
  esac
done
# Deliberately hostile diagnostics must be suppressed by the helper.
printf '%s\n' "$SECRET_SENTINEL" >&2
printf '%s' "${FAKE_STATUS:-200}"
exit "${FAKE_EXIT:-0}"
FAKE
chmod +x "$tmp/curl"
export CAPTURE=$tmp NOTIFY_CURL_CMD=$tmp/curl
export SECRET_SENTINEL='https://discord.com/api/webhooks/000000000000000000/fake-secret-for-test'
export ALERTMANAGER_DISCORD_WEBHOOK_URL=$SECRET_SENTINEL
unset ALERTMANAGER_URL
base=(--alertname BackupFailed --severity warning --summary 'Backup failed')
invoke() {
  rc=0
  bash "$helper" "$@" > "$tmp/stdout" 2> "$tmp/stderr" || rc=$?
  cat "$tmp/stdout" "$tmp/stderr" >> "$tmp/all-output"
}
code_is() { [[ $rc == "$1" ]]; }
file_is() { [[ $(cat "$1") == "$2" ]]; }
no_call() { [[ ! -e $tmp/calls ]]; }
json_check() { "$python_cmd" - "$tmp/body" "$@"; }

invoke "${base[@]}" --source backup --tenant pilot --label job=tenant-backup --label region=ap-southeast-2
check 'happy path exit' code_is 0
check 'one POST' file_is "$tmp/calls" called
check 'HTTP method' file_is "$tmp/method" POST
check 'content type' file_is "$tmp/header" 'Content-Type: application/json'
check 'default endpoint' file_is "$tmp/url" http://127.0.0.1:9093/api/v2/alerts
check 'body shape, labels, annotation and default lifetime' json_check <<'PY'
import datetime as dt, json, sys
alerts = json.load(open(sys.argv[1]))
assert len(alerts) == 1
alert = alerts[0]
assert alert['labels'] == dict(alertname='BackupFailed', severity='warning', source='backup', tenant='pilot', job='tenant-backup', region='ap-southeast-2')
assert alert['annotations'] == {'summary': 'Backup failed'}
start, end = (dt.datetime.fromisoformat(alert[k].replace('Z', '+00:00')) for k in ('startsAt', 'endsAt'))
assert (end - start).total_seconds() == 1800
assert abs((start - dt.datetime.now(dt.timezone.utc)).total_seconds()) < 60
PY

cp "$tmp/body" "$tmp/firing-body"
invoke "${base[@]}" --source backup --tenant pilot --label job=tenant-backup --label region=ap-southeast-2 --resolve
check 'resolve exit' code_is 0
check 'resolve preserves labels and ends now' json_check "$tmp/firing-body" <<'PY'
import datetime as dt, json, sys
resolved = json.load(open(sys.argv[1]))[0]
firing = json.load(open(sys.argv[2]))[0]
assert resolved['labels'] == firing['labels']
assert resolved['endsAt'] == resolved['startsAt']
end = dt.datetime.fromisoformat(resolved['endsAt'].replace('Z', '+00:00'))
assert abs((end - dt.datetime.now(dt.timezone.utc)).total_seconds()) < 60
PY

for status in 200 201 202 204 299 300 400 401 429 500 503; do
  export FAKE_STATUS=$status FAKE_EXIT=0
  invoke "${base[@]}"
  expected=1; [[ $status == 2* ]] && expected=0
  check "HTTP $status exit" code_is "$expected"
  if ((expected == 1)); then
    check "HTTP $status diagnostic" file_is "$tmp/stderr" "notify: delivery failed (HTTP $status)"
  fi
done
export FAKE_STATUS=000 FAKE_EXIT=7
invoke "${base[@]}"
check 'connection failure exit' code_is 1
check 'connection failure diagnostic' file_is "$tmp/stderr" 'notify: delivery failed (HTTP 000)'
export FAKE_STATUS=$SECRET_SENTINEL FAKE_EXIT=0
invoke "${base[@]}"
check 'unexpected curl output sanitized' file_is "$tmp/stderr" 'notify: delivery failed (HTTP 000)'
export FAKE_STATUS=200

bad_usage() {
  rm -f "$tmp/calls"
  invoke "$@"
  [[ $rc == 2 ]] && no_call
}
check 'required options' bad_usage
check 'missing option value' bad_usage "${base[@]}" --tenant
check 'unknown option' bad_usage "${base[@]}" --unknown x
check 'bad severity' bad_usage "${base[@]}" --severity urgent
check 'bad source' bad_usage "${base[@]}" --source cron
check 'empty summary' bad_usage "${base[@]}" --summary ''
check 'empty tenant' bad_usage "${base[@]}" --tenant ''
check 'invalid alert name' bad_usage "${base[@]}" --alertname 'bad name'
for minutes in 0 -1 nope 1.5 99999999999999999999 525601; do
  check "invalid lifetime $minutes" bad_usage "${base[@]}" --minutes "$minutes"
done
for label in missing-equals 'bad-key=value' '=value' '__reserved=value' 'severity=info' 'alertname=Other' 'source=test' 'tenant=override'; do
  check "invalid label $label" bad_usage "${base[@]}" --label "$label"
done
check 'duplicate labels' bad_usage "${base[@]}" --label job=one --label job=two

escape_value=$'quote" slash\\ newline\n tab\t return\r control\001'
export ESCAPE_EXPECTED=$escape_value
invoke "${base[@]}" --summary "$escape_value" --tenant "$escape_value" --label "detail=$escape_value" --minutes 7
check 'escaped strings round trip and custom lifetime' json_check <<'PY'
import datetime as dt, json, os, sys
a = json.load(open(sys.argv[1]))[0]
assert a['annotations']['summary'] == os.environ['ESCAPE_EXPECTED']
assert a['labels']['detail'] == a['labels']['tenant'] == os.environ['ESCAPE_EXPECTED']
assert a['labels']['source'] == 'operation'
start, end = (dt.datetime.fromisoformat(a[k].replace('Z', '+00:00')) for k in ('startsAt', 'endsAt'))
assert (end - start).total_seconds() == 420
PY
export ALERTMANAGER_URL=http://127.0.0.1:19093/
invoke "${base[@]}"
check 'custom endpoint with trailing slash' file_is "$tmp/url" http://127.0.0.1:19093/api/v2/alerts
for severity in info critical; do
  invoke "${base[@]}" --severity "$severity"
  check "accepted severity $severity" code_is 0
done
for source in operation host certificate test; do
  invoke "${base[@]}" --source "$source"
  check "accepted source $source" code_is 0
done
rm -f "$tmp/calls"
invoke "${base[@]}" --dry-run
check 'dry run exit' code_is 0
check 'dry run sends nothing' no_call
check 'dry run prints one JSON alert' "$python_cmd" - "$tmp/stdout" <<'PY'
import json, sys
a = json.load(open(sys.argv[1]))
assert len(a) == 1 and a[0]['labels']['alertname'] == 'BackupFailed'
assert 'tenant' not in a[0]['labels']
PY
no_secret_output() { ! grep -Eq 'https?://([^ /]*\.)?discord(app)?\.com/api/webhooks/|fake-secret-for-test' "$tmp/all-output"; }
check 'no webhook URL or sentinel printed' no_secret_output
printf 'PASS=%d FAIL=%d TOTAL=%d\n' "$pass" "$fail" "$((pass + fail))"
((fail == 0))
