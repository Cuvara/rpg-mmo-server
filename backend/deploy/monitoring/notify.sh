#!/usr/bin/env bash
# Inject one alert into the manual stack; webhook custody stays in Alertmanager.
set -euo pipefail
export LC_ALL=C

usage() {
  cat >&2 <<'USAGE'
Usage: notify.sh --alertname Name --severity warning|critical|info --summary text
  [--source backup|operation|host|certificate|test] [--tenant id]
  [--label key=value]... [--minutes N] [--resolve] [--dry-run]
ALERTMANAGER_URL defaults to http://127.0.0.1:9093; NOTIFY_CURL_CMD defaults to curl.
USAGE
  exit 2
}

# Bash strings cannot contain NUL; escape every other JSON control byte as well
# as quotes and backslashes. No jq or Python dependency on the backup host.
json_string() {
  local value=$1 char escaped i
  REPLY='"'
  for ((i=0; i<${#value}; i++)); do
    char=${value:i:1}
    case "$char" in
      '"') REPLY+='\"' ;;
      '\') REPLY+='\\' ;;
      *)
        if [[ $char < $'\x20' ]]; then
          printf -v escaped '\\u%04x' "'$char"
          REPLY+=$escaped
        else
          REPLY+=$char
        fi ;;
    esac
  done
  REPLY+='"'
}

alertname= severity= summary= tenant= source=operation minutes=30 dry_run=false resolve=false
summary_given=false tenant_given=false
keys=() values=()
while (($#)); do
  case "$1" in
    --dry-run) dry_run=true; shift; continue ;;
    --resolve) resolve=true; shift; continue ;;
    --alertname|--severity|--summary|--source|--tenant|--label|--minutes)
      (($# >= 2)) || usage
      [[ $2 != --* ]] || usage ;;
    *) usage ;;
  esac
  case "$1" in
    --alertname) alertname=$2 ;;
    --severity) severity=$2 ;;
    --summary) summary=$2; summary_given=true ;;
    --source) source=$2 ;;
    --tenant) tenant=$2; tenant_given=true ;;
    --minutes) minutes=$2 ;;
    --label)
      [[ $2 == *=* ]] || usage
      key=${2%%=*} value=${2#*=}
      [[ $key =~ ^[a-zA-Z_][a-zA-Z0-9_]*$ && $key != __* ]] || usage
      case "$key" in alertname|severity|source|tenant) usage ;; esac
      for existing in "${keys[@]}"; do [[ $existing != "$key" ]] || usage; done
      keys+=("$key"); values+=("$value") ;;
  esac
  shift 2
done
[[ $alertname =~ ^[a-zA-Z_:][a-zA-Z0-9_:]*$ ]] || usage
case "$severity" in warning|critical|info) ;; *) usage ;; esac
case "$source" in backup|operation|host|certificate|test) ;; *) usage ;; esac
[[ $summary_given == true && -n $summary ]] || usage
[[ $tenant_given == false || -n $tenant ]] || usage
# Bound the lifetime to one year to keep arithmetic and date conversion safe.
[[ $minutes =~ ^[0-9]{1,6}$ ]] || usage
minutes=$((10#$minutes))
((minutes >= 1 && minutes <= 525600)) || usage

keys=(alertname severity source "${keys[@]}")
values=("$alertname" "$severity" "$source" "${values[@]}")
if [[ $tenant_given == true ]]; then keys+=(tenant); values+=("$tenant"); fi
labels=
for ((i=0; i<${#keys[@]}; i++)); do
  json_string "${values[i]}"
  labels+="${labels:+,}\"${keys[i]}\":$REPLY"
done
json_string "$summary"
summary_json=$REPLY
now=$(date -u +%s)
starts_at=$(date -u -d "@$now" +%Y-%m-%dT%H:%M:%SZ)
if [[ $resolve == true ]]; then
  ends_at=$starts_at
else
  ends_at=$(date -u -d "@$((now + minutes * 60))" +%Y-%m-%dT%H:%M:%SZ)
fi
body="[{\"labels\":{$labels},\"annotations\":{\"summary\":$summary_json},\"startsAt\":\"$starts_at\",\"endsAt\":\"$ends_at\"}]"
if [[ $dry_run == true ]]; then printf '%s\n' "$body"; exit 0; fi

url=${ALERTMANAGER_URL:-http://127.0.0.1:9093}
curl_cmd=${NOTIFY_CURL_CMD:-curl}
# Never forward the response body, URL, or curl's diagnostics to the journal.
status=000
if status=$("$curl_cmd" --disable --silent --output /dev/null --write-out '%{http_code}' \
    --connect-timeout 5 --max-time 15 --request POST \
    --header 'Content-Type: application/json' --data-binary "$body" \
    "${url%/}/api/v2/alerts" 2>/dev/null); then
  if [[ $status =~ ^2[0-9][0-9]$ ]]; then exit 0; fi
fi
[[ $status =~ ^[0-9]{3}$ ]] || status=000
printf 'notify: delivery failed (HTTP %s)\n' "$status" >&2
exit 1
