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
bash "$HERE/bootstrap.sh" --apply --container --phase packages --phase users --phase sudoers --phase files --phase tenant-backup
# A second file/user/sudoers run must preserve the host contract and succeed.
bash "$HERE/bootstrap.sh" --apply --container --phase users --phase sudoers --phase files --phase tenant-backup
# The tenant backup wrapper and its code copy are root-owned and not writable by others.
[[ $(stat -c '%U:%G %a' /usr/local/sbin/rpg-tenant-backup) == 'root:root 755' ]]
[[ $(stat -c '%U:%G %a' /etc/sudoers.d/rpg-tenant-backup) == 'root:root 440' ]]
[[ -z $(find /usr/local/lib/rpg-tenant-backup \( -type d ! -perm 0755 \) -o \( -type f ! -perm 0644 \) -o ! -user root -o ! -group root -o -type l) ]]
[[ $(find /usr/local/lib/rpg-tenant-backup -type f | wc -l) == 8 ]]
[[ -f /usr/local/lib/rpg-tenant-backup/.env.example && ! -e /usr/local/lib/rpg-tenant-backup/COMMIT ]]
sudo -l -U hp-deploy | grep -qF '(root) NOPASSWD: /usr/local/sbin/rpg-tenant-backup ^--apply --tenant [a-z0-9][a-z0-9-]*$'
bash "$HERE/bootstrap.sh" --apply --container --phase docker --phase sysctl --phase systemd --phase runner
printf 'PASS: dry run plus real package/user/sudoers/file/tenant-backup installation and rerun\n'
printf 'SKIP: systemd activation, Docker Engine/daemon, swap/sysctl, runner registration and external platform deployments require a VM/operator\n'
