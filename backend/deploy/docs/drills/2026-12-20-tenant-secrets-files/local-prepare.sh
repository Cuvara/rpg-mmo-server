#!/usr/bin/env bash
# Run locally from the repo root with the final SHA: bash local-prepare.sh <sha> <out-dir>
# Builds the candidate archive (git archive, not the worktree) and the linux smoketest from it.
set -euo pipefail
sha=$1 out=$2
mkdir -p "$out/src"
git archive --format=tar.gz -o "$out/tenantsecrets-files.tar.gz" "$sha" backend
sha256sum "$out/tenantsecrets-files.tar.gz" | awk '{print $1}' > "$out/archive.sha256"
tar -xzf "$out/tenantsecrets-files.tar.gz" -C "$out/src"
(cd "$out/src/backend/smoketest" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -mod=readonly -trimpath -o "$out/smoketest" ./cmd/smoketest && go version -m "$out/smoketest" > "$out/smoketest-build-info.txt")
sha256sum "$out/smoketest" | awk '{print $1}' > "$out/smoketest.sha256"
printf '%s\n' "$sha" > "$out/SHA"
