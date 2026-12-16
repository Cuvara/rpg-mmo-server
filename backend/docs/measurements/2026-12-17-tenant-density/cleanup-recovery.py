#!/usr/bin/env python3
"""Cleanup-only recovery after the registered driver aborted, 2026-12-16 UTC.

No measurement is resumed. Preserve the original cleanup evidence, recover host
housekeeping, restore saved image tags, remove only imported images, and always
stop the dedicated instance again. The measurement record discloses this addition.
"""
import json
import os
import sys
import traceback
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import control as c


def main():
    report = {"started": c.stamp(), "purpose": "cleanup only; no timed cells"}
    evidence = os.environ.get("DENSITY_RECOVERY_ID", "recovery")
    if evidence not in ("recovery", "recovery-r2"):
        raise ValueError("use a named cleanup recovery evidence directory")

    def save(name, data):
        c.write(f"cleanup/{evidence}/{name}", data)

    code = 0
    before = c.read_json("cleanup/verify.json", {})
    if before.get("server_state") != "stopped" or c.instance(c.SERVER)["State"]["Name"] != "stopped":
        raise RuntimeError("cleanup recovery requires this session's confirmed stopped host")
    try:
        c.mark("cleanup_restart_requested")
        c.aws("ec2", "start-instances", "--instance-ids", c.SERVER)
        c.aws_raw("ec2", "wait", "instance-running", "--instance-ids", c.SERVER)
        c.mark("cleanup_recovery_running")
        c.aws_raw("ec2", "wait", "instance-status-ok", "--instance-ids", c.SERVER)
        c._HOSTS.pop(c.SERVER, None)
        if not c.ssh_reachable(c.SERVER):
            raise RuntimeError("cleanup recovery SSH unreachable; no new ingress opened")
        c.log("cleanup recovery: host reachable")
        inventories = {}
        for name in ("images-before-session.txt", "images-at-cleanup.txt"):
            text = c.ssh(c.SERVER, f"cat {c.REMOTE}/{name}").stdout.decode()
            save(name, text)
            inventories[name] = text
        current = c.ssh(c.SERVER, "docker image ls --format '{{.Repository}}:{{.Tag}} {{.ID}}'").stdout.decode()
        save("images-before-recovery.txt", current)
        baseline = {line.split()[0]: line.split()[1] for line in inventories["images-before-session.txt"].splitlines()}
        now = {line.split()[0]: line.split()[1] for line in current.splitlines()}
        added = sorted(tag for tag in now if tag not in baseline and "<none>" not in tag)
        changed = sorted(tag for tag in baseline if tag in now and baseline[tag] != now[tag])
        report.update(added_tags=added, changed_baseline_tags=changed)
        checks = {}
        for image in [*c.TARGET_TAGS.values(), *c.THIRD_PARTY]:
            facts = json.loads(c.ssh(c.SERVER, f"docker image inspect {image}").stdout)[0]
            checks[image] = {"id": facts["Id"], "config_has_labels": "Labels" in facts["Config"]}
        save("image-presence.json", json.dumps(checks, indent=1) + "\n")
        save("disk-before.txt", c.ssh(c.SERVER, "df -Pm /").stdout)
        restored = []
        for tag in changed:
            # Docker retained the original image when docker load moved its tag.
            # Resolve that exact saved ID before changing anything.
            facts = json.loads(c.ssh(c.SERVER, f"docker image inspect {baseline[tag]}").stdout)[0]
            c.ssh(c.SERVER, f"docker tag {facts['Id']} {tag}")
            restored.append({"tag": tag, "restored_id": facts["Id"]})
        save("restored-tags.json", json.dumps(restored, indent=1) + "\n")
        for tag in added:
            p = c.ssh(c.SERVER, f"docker image rm {tag}")
            save(f"image-remove-{added.index(tag):02d}.txt", p.stdout)
        baseline_ids = {line.split()[1] for line in inventories["images-before-session.txt"].splitlines()}
        imported_ids = sorted({line.split()[1] for line in current.splitlines()} - baseline_ids)
        for image_id in imported_ids:
            # No force: Docker refuses an image that still has an unexpected user.
            save(f"image-remove-id-{image_id}.txt", c.ssh(c.SERVER, f"docker image rm {image_id}").stdout)
        after = c.ssh(c.SERVER, "docker image ls --format '{{.Repository}}:{{.Tag}} {{.ID}}'").stdout.decode()
        save("images-after-recovery.txt", after)
        if sorted(after.splitlines()) != sorted(inventories["images-before-session.txt"].splitlines()):
            raise RuntimeError("image inventory does not match the saved pre-session baseline")
        report.update(restored_baseline_tags=restored, removed_imported_image_ids=imported_ids,
                      image_inventory_matches_baseline=True)
        # The original pipeline exits 1 for an empty grep result. There is no
        # image prune here: images that predate the session must be preserved.
        save("housekeeping.txt", c.shell(c.SERVER, r'''
set -euo pipefail
BASE=/home/ubuntu/density
test "$(readlink -f "$BASE")" = /home/ubuntu/density
test -f "$BASE/images-before-session.txt"
echo "t=$(date -u +%FT%TZ)"
sudo systemctl start apt-daily.timer apt-daily-upgrade.timer unattended-upgrades
for unit in apt-daily.timer apt-daily-upgrade.timer unattended-upgrades; do
  echo "$unit=$(systemctl is-active "$unit")"
  systemctl is-active --quiet "$unit"
done
rm -rf -- "$BASE"
test ! -e "$BASE"
echo session-directory-absent
echo 'containers:'
docker ps -a --filter name=rpgt-dens- --format '{{.Names}} {{.Status}}'
echo 'volumes:'
docker volume ls --format '{{.Name}} {{.Labels}}' | grep -E 'rpg-t-dens-' || true
echo 'networks:'
docker network ls --format '{{.Name}}' | grep -E '^rpg-t-dens-' || true
df -Pm /
''').stdout)
        report["housekeeping_finished"] = c.stamp()
    except Exception as e:
        code = 1
        report["error"] = c.mask(str(e))
        save("error.txt", traceback.format_exc())
    finally:
        c.mark("cleanup_recovery_stop_requested")
        state = c.instance(c.SERVER)["State"]["Name"]
        if state not in ("stopped", "stopping"):
            c.aws("ec2", "stop-instances", "--instance-ids", c.SERVER)
        c.aws_raw("ec2", "wait", "instance-stopped", "--instance-ids", c.SERVER)
        c.mark("cleanup_recovery_stopped")
        i = c.instance(c.SERVER)
        report.update(finished=c.stamp(), server_state=i["State"]["Name"], state_reason=i.get("StateTransitionReason"))
        save("report.json", json.dumps(report, indent=1) + "\n")
        c.log(json.dumps(report, indent=1))
    return code


if __name__ == "__main__":
    sys.exit(main())
