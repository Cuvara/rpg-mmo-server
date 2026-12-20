#!/usr/bin/env bash
# G1 A/B: build the three game-server images on the shared VM, one after the other, in one
# session, with ONE Dockerfile (develop's, passed with -f) and the same pulled base images.
#
# Layout expected on the host (written by control.py build_images):
#   $BASE/Dockerfile.gameserver-dotnet     git show 7723aa3f:backend/deploy/docker/Dockerfile.gameserver-dotnet
#   $BASE/src/<img>/backend/               git archive <sha> backend, extracted
#   $BASE/src/<img>.sha                    the full commit sha of the image
# Output in $BASE/build/: base-digests.txt, build-<img>.log, image-<img>.txt, summary.txt, BUILD_DONE
set -euo pipefail
BASE=/home/ubuntu/g1-ab
OUT="$BASE/build"; mkdir -p "$OUT"
trap 'touch "$OUT/BUILD_FAILED"' ERR
SDK=mcr.microsoft.com/dotnet/sdk:10.0-alpine
RT=mcr.microsoft.com/dotnet/runtime-deps:10.0-alpine-extra
D=docker
TAG=rpg-mmo/gameserver-dotnet:g1ab

{ date -u +%FT%TZ; df -h / | tail -1; free -m | sed -n 1,2p; } > "$OUT/preflight.txt"

# Pull each base ONCE; every build uses --pull=false, so all three images share these bases.
$D pull --platform linux/amd64 "$SDK" > "$OUT/pull-sdk.log" 2>&1
$D pull --platform linux/amd64 "$RT" > "$OUT/pull-runtime-deps.log" 2>&1
{
  for b in "$SDK" "$RT"; do
    echo "$b $($D image inspect "$b" --format '{{.Id}} {{index .RepoDigests 0}}')"
  done
} > "$OUT/base-digests.txt"

: > "$OUT/summary.txt"
for img in a c b; do
  sha=$(cat "$BASE/src/$img.sha")
  t0=$(date +%s)
  $D buildx build --platform linux/amd64 --pull=false --load \
    --build-arg GIT_REVISION="$sha" \
    -f "$BASE/Dockerfile.gameserver-dotnet" \
    -t "$TAG-$img" "$BASE/src/$img/backend" > "$OUT/build-$img.log" 2>&1
  t1=$(date +%s)
  $D image inspect "$TAG-$img" \
    --format 'id={{.Id}} revision={{index .Config.Labels "org.opencontainers.image.revision"}} size={{.Size}} created={{.Created}} arch={{.Architecture}}' > "$OUT/image-$img.txt"
  echo "$img sha=$sha build_seconds=$((t1 - t0)) $(cat "$OUT/image-$img.txt")" >> "$OUT/summary.txt"
  df -h / | tail -1 >> "$OUT/disk-after-build.txt"
done
$D image ls --digests > "$OUT/image-ls.txt"
touch "$OUT/BUILD_DONE"
