#!/usr/bin/env bash
# Run only inside the disposable Ubuntu image; this makes real root file/user
# changes in that image. The Docker build uses the repository root as context.
# BuildKit RUN steps have no /.dockerenv, so the Dockerfile sets an explicit marker.
set -euo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
[[ ${RPG_BOOTSTRAP_REHEARSAL:-} == 1 && $(id -u) == 0 ]] || {
  echo 'run-dry-run.sh requires RPG_BOOTSTRAP_REHEARSAL=1 and root in a disposable container' >&2
  exit 1
}
bash "$HERE/bootstrap.sh" --dry-run
bash "$HERE/bootstrap.sh" --apply --container --phase packages --phase users --phase sudoers --phase files
# A second file/user/sudoers run must preserve the host contract and succeed.
bash "$HERE/bootstrap.sh" --apply --container --phase users --phase sudoers --phase files
bash "$HERE/bootstrap.sh" --apply --container --phase docker --phase sysctl --phase systemd --phase runner
printf 'PASS: dry run plus real package/user/sudoers/file installation and rerun\n'
printf 'SKIP: systemd activation, Docker Engine/daemon, swap/sysctl, runner registration and external platform deployments require a VM/operator\n'
