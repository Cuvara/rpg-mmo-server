#!/usr/bin/env bash
# find-host-refs.sh - find files on THIS host that still reference an old public host
# name or IP address, so none is missed when a VM moves to a new address.
#
# The old host name or IP is given on the command line and is never stored: the script
# writes no file, keeps no cache and does not print the needle. For every hit it prints
# only the path, the line number and, in key=value files, the KEY name. Values and
# surrounding text are never printed, so a secret on the same line stays unseen.
#
# An IPv4 needle is also searched in its dashed form (the sslip.io host name form).
#
# Dry run is the default: it lists which scan locations exist and searches nothing.
# --apply searches. Exit codes: 0 no reference found, 1 at least one reference found
# (or an unreadable location), 2 bad usage.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: find-host-refs.sh --needle VALUE [--needle VALUE]... [--extra-path PATH]... [--dry-run|--apply]
  --needle VALUE      old public host name or IPv4 address to look for (repeatable)
  --extra-path PATH   additional file or directory to scan (repeatable)
  --dry-run           list the scan locations and their state (default)
  --apply             search; run as root to read root-only files
  -h, --help          show this help
Run it on the host, for example from the operator PC:
  ssh HOST 'sudo bash -s -- --needle OLD_HOST --apply' < find-host-refs.sh
Output never contains the needle or any value from a scanned file.
EOF
}

bad() { echo "find-host-refs: $*" >&2; usage >&2; exit 2; }

needles=() extra=() apply=false
while (($#)); do
  case "$1" in
    --needle) needles+=("${2:?--needle requires a value}"); shift ;;
    --extra-path) extra+=("${2:?--extra-path requires a value}"); shift ;;
    --dry-run) apply=false ;;
    --apply) apply=true ;;
    -h|--help) usage; exit 0 ;;
    *) bad "unknown option: $1" ;;
  esac
  shift
done
((${#needles[@]})) || bad 'at least one --needle is required'

patterns=()
for n in "${needles[@]}"; do
  [[ $n =~ ^[A-Za-z0-9._-]{4,253}$ ]] || bad 'a needle must be 4-253 characters of A-Za-z0-9._-'
  patterns+=("$n")
  if [[ $n =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}$ ]]; then
    patterns+=("${n//./-}")
  fi
done

# Locations captured from the old VM (see aws/INVENTORY.md and bootstrap/OPERATOR-STEPS.md).
locations=(
  /etc/rpg-mmo
  /etc/rpg-meta-deploy.conf
  /etc/hosting-platform
  /etc/systemd/system
  /home/ubuntu/rpg-mmo-server/backend/deploy/.env
  /home/ubuntu/rpg-mmo-server/backend/deploy/tls/caddy
  /opt/rpg-mmo-test-cloud/deploy/.env
  /home/ubuntu/studio-hub/.env
  /home/ubuntu/studio-hub/Caddyfile
  /home/ubuntu/studio-hub/compose.yaml
  /home/ubuntu/studio-hub/compose.vm.yaml
  /opt/hosting-platform/control-plane/baseline.json
  /opt/hosting-platform/control-plane/compose.yaml
  /root/status-hosts.tsv
  /root/status-dedicated-ip
  /home/gha-runner/actions-runner/.env
  /home/ghrunner/actions-runner-1/.env
  /home/ghrunner/actions-runner-2/.env
)
locations+=("${extra[@]}")

if ! $apply; then
  echo "Dry run: ${#patterns[@]} search pattern(s), nothing searched."
  for p in "${locations[@]}"; do
    if [[ -e $p ]]; then echo "present  $p"; else echo "absent   $p"; fi
  done
  echo 'TLS certificate: the subject alternative names of tls/certs/tls.crt are checked with --apply when openssl is installed.'
  echo 'Rerun with --apply to search.'
  exit 0
fi

fixed=()
for p in "${patterns[@]}"; do fixed+=(-e "$p"); done

found=0
unreadable=0
report_file() {
  local file=$1 line key
  # -n prints line numbers; -F is literal; the text is cut to its line number only.
  while IFS=: read -r line _; do
    key=''
    case $file in
      *.env|*.conf|*.env.example)
        key=$(sed -n "${line}p" -- "$file" | sed -n 's/^[[:space:]]*\(export[[:space:]]\+\)\{0,1\}\([A-Za-z_][A-Za-z0-9_]*\)=.*/\2/p')
        ;;
    esac
    if [[ -n $key ]]; then
      echo "$file:$line:key=$key"
    else
      echo "$file:$line"
    fi
    found=$((found + 1))
  done < <(grep -n -F "${fixed[@]}" -- "$file" 2>/dev/null || true)
}

for p in "${locations[@]}"; do
  [[ -e $p ]] || continue
  if [[ -d $p ]]; then
    while IFS= read -r -d '' f; do
      if [[ -r $f ]]; then report_file "$f"; else echo "unreadable $f" >&2; unreadable=$((unreadable + 1)); fi
    done < <(find "$p" -type f -size -1024k -print0 2>/dev/null)
  elif [[ -r $p ]]; then
    report_file "$p"
  else
    echo "unreadable $p" >&2
    unreadable=$((unreadable + 1))
  fi
done

# The pinned certificate carries the public address or name in its subject alternative names.
cert=/home/ubuntu/rpg-mmo-server/backend/deploy/tls/certs/tls.crt
if [[ -r $cert ]] && command -v openssl >/dev/null; then
  if openssl x509 -in "$cert" -noout -ext subjectAltName 2>/dev/null | grep -q -F "${fixed[@]}"; then
    echo "$cert:subjectAltName"
    found=$((found + 1))
  fi
fi

echo "references found: $found; unreadable locations: $unreadable"
if ((found > 0 || unreadable > 0)); then exit 1; fi
