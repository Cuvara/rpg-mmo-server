#!/usr/bin/env bash
# make-self-signed.sh — a self-signed TLS certificate for a test stack's gateway
# (ADR-23) and Nakama (ADR-24) hops. TEST STACKS ONLY: every client PINS this exact
# certificate, which is the model both hops use for self-signed dev certificates.
#
#   tls/make-self-signed.sh <ip-or-dns> [<ip-or-dns>...]
#   tls/make-self-signed.sh 203.0.113.7 test.example.org
#
# Writes, into TLS_OUT_DIR (default: tls/certs next to this script, git-ignored):
#   tls.crt  0644  public; mounted into nakama, gateway and the game servers, and
#                  copied to every client that pins it
#   tls.key  0400  owned by 65532:65532 when run as root (the gateway's uid); run
#                  as another user, the chown command is printed instead
# The directory is 0755 so the gateway (uid 65532) can traverse its mount.
#
# Subject alternative names: every argument (IPv4/IPv6 literals as IP, anything
# else as DNS) plus DNS:nakama, DNS:gateway, DNS:localhost and IP:127.0.0.1, so the
# in-network service names, host-side probes and the public address all match.
# Clients compare the certificate byte for byte, so the SANs matter to callers
# that ALSO check the name (curl --cacert in `stack.sh health`).
#
# Never prints the key. Refuses to overwrite an existing pair unless TLS_FORCE=1,
# because every pinned client breaks the moment the certificate changes.
#
# Env: TLS_OUT_DIR, TLS_DAYS (default 365), TLS_FORCE=1, TLS_OWNER (default
# 65532:65532). TLS_REQUIRE_OWNER=1 requires ownership before publishing the pair;
# non-root callers then try sudo -n chown and fail if it is unavailable.
set -euo pipefail

usage() {
	sed -n '2,25p' "$0" | sed 's/^# \{0,1\}//'
}

if [ "$#" -lt 1 ]; then
	usage >&2
	exit 2
fi
case "$1" in
-h | --help)
	usage
	exit 0
	;;
esac

command -v openssl >/dev/null 2>&1 || {
	echo "error: openssl is not on PATH" >&2
	exit 1
}

HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
OUT=${TLS_OUT_DIR:-$HERE/certs}
DAYS=${TLS_DAYS:-365}
OWNER=${TLS_OWNER:-65532:65532}
CRT="$OUT/tls.crt"
KEY="$OUT/tls.key"

REPLACING=0
{ [ -e "$CRT" ] || [ -e "$KEY" ]; } && REPLACING=1
if [ "${TLS_FORCE:-0}" != 1 ] && [ "$REPLACING" -eq 1 ]; then
	echo "error: $OUT already holds tls.crt or tls.key. Every client pinning it breaks when it changes." >&2
	echo "       Re-run with TLS_FORCE=1 to replace both, then redistribute tls.crt." >&2
	exit 1
fi

# Subject alternative names, de-duplicated, fixed names first.
sans=()
add_san() {
	local s
	for s in ${sans[@]+"${sans[@]}"}; do
		[ "$s" != "$1" ] || return 0
	done
	sans+=("$1")
}
add_san DNS:nakama
add_san DNS:gateway
add_san DNS:localhost
add_san IP:127.0.0.1
for name in "$@"; do
	if [ -z "$name" ] || [[ "$name" == *[[:space:],]* ]]; then
		echo "error: '$name' is not a host name or IP address" >&2
		exit 2
	fi
	if [[ "$name" =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}$ ]] || [[ "$name" == *:* ]]; then
		add_san "IP:$name"
	else
		add_san "DNS:$name"
	fi
done
san_list=$(IFS=,; printf '%s' "${sans[*]}")

mkdir -p "$OUT"
chmod 0755 "$OUT"
# Created under umask 077 so the key is never world-readable, not even between
# openssl writing it and the chmod below.
tmp_key="$OUT/.tls.key.$$"
tmp_crt="$OUT/.tls.crt.$$"
trap 'rm -f "$tmp_key" "$tmp_crt" "$OUT/.openssl.err.$$"' EXIT
(
	umask 077
	# MSYS (Git Bash) rewrites a leading "/" argument into a Windows path; -subj needs it literal.
	MSYS2_ARG_CONV_EXCL='/CN=' openssl req -x509 -newkey rsa:2048 -nodes -sha256 -days "$DAYS" \
		-subj "/CN=$1" \
		-addext "subjectAltName=$san_list" \
		-addext "extendedKeyUsage=serverAuth" \
		-keyout "$tmp_key" -out "$tmp_crt" 2>"$OUT/.openssl.err.$$"
) || {
	echo "error: openssl could not create the certificate:" >&2
	cat "$OUT/.openssl.err.$$" >&2
	exit 1
}
chmod 0644 "$tmp_crt"
chmod 0400 "$tmp_key"
owner_set=0
if [ "$(id -u)" = 0 ]; then
	chown "$OWNER" "$tmp_key"
	owner_set=1
elif [ "${TLS_REQUIRE_OWNER:-0}" = 1 ]; then
	if ! sudo -n chown "$OWNER" "$tmp_key"; then
		echo "error: TLS requires the gateway key owner $OWNER; run with sudo or allow sudo -n chown (tenant --no-tls is for local tests only)." >&2
		exit 1
	fi
	owner_set=1
fi
rm -f "$CRT" "$KEY"
mv "$tmp_crt" "$CRT"
mv "$tmp_key" "$KEY"
rm -f "$OUT/.openssl.err.$$"
trap - EXIT

echo "wrote $CRT (0644)"
echo "wrote $KEY (0400)"
echo "  SANs: $san_list"
echo "  $(openssl x509 -in "$CRT" -noout -fingerprint -sha256)"
echo "  expires: $(openssl x509 -in "$CRT" -noout -enddate | sed 's/^notAfter=//')"
if [ "$owner_set" = 1 ]; then
	echo "  key owner: $OWNER"
else
	echo "  not root, so the key is still owned by $(id -un). The gateway runs as 65532 and cannot read it until:"
	echo "    sudo chown $OWNER $KEY"
fi
if [ "$REPLACING" -eq 1 ]; then
	# Every process reads its certificate at startup, and the game servers bind-mount
	# tls.crt as a FILE: the replaced file is a new inode they do not see. A plain
	# `stack.sh up` changes no configuration, so compose recreates nothing.
	echo
	echo "REPLACED an existing pair. Running containers still use the old certificate until recreated:"
	echo "  (LOCAL_ADVERTISE_HOST is what stack.sh derives from STACK_ADVERTISE_HOST; without it the game"
	echo "   servers are recreated advertising 127.0.0.1.)"
	echo "  cd backend/deploy && LOCAL_ADVERTISE_HOST=<vm-public-ip> docker compose -p rpg-mmo-meta -f docker-compose.yml -f docker-compose.override.yml \\"
	echo "    -f docker-compose.tls.yml -f docker-compose.override.tls.yml --env-file .env --profile realtime \\"
	echo "    up -d --force-recreate nakama gateway gameserver-dotnet gameserver-dotnet-map02"
	echo "  (stack.sh --scratch: -p rpg-mmo-scratch -f docker-compose.yml -f docker-compose.tls.yml --env-file .env.scratch,"
	echo "   without gameserver-dotnet-map02.) Then ./stack.sh check, and give every client the new tls.crt."
fi
