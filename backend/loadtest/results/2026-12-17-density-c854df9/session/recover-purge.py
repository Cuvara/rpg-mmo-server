#!/usr/bin/env python3
"""Cleanup-only restart to finish the failed official purges; always stop again."""
import json
import os
from pathlib import Path
import subprocess
import sys
import traceback

ROOT = Path(__file__).resolve().parents[5]
RESULTS = Path(__file__).resolve().parents[1]
HERE = ROOT / "backend/docs/measurements/2026-12-17-tenant-density"
os.environ["DENSITY_RESULTS"] = str(RESULTS)
sys.path.insert(0, str(HERE))
import control as c  # noqa: E402

BASE = "/home/ubuntu/density-cleanup-c854df9"


def main():
    report = {"started": c.stamp(), "purpose": "cleanup only; no cells or containers started"}
    assert c.instance(c.SERVER)["State"]["Name"] == "stopped"
    original = (RESULTS / "teardown/teardown.txt").read_text()
    assert original.count("deprovision exit=0") == 10
    assert original.count("purge exit=1") == 10
    code = 0
    try:
        report["restart_requested"] = c.stamp()
        c.aws("ec2", "start-instances", "--instance-ids", c.SERVER)
        c.aws_raw("ec2", "wait", "instance-running", "--instance-ids", c.SERVER)
        c.aws_raw("ec2", "wait", "instance-status-ok", "--instance-ids", c.SERVER)
        c._HOSTS.pop(c.SERVER, None)
        assert c.ssh_reachable(c.SERVER), "SSH unavailable; no new ingress authorized by this helper"
        report["reachable"] = c.stamp()
        c.log("Cleanup-only host reachable")
        c.ssh(c.SERVER, f"test ! -e {BASE} && umask 077 && mkdir -p {BASE}/src")
        archive = subprocess.run(
            ["git", "archive", c.record_commit(), "backend/deploy"], cwd=ROOT,
            capture_output=True, check=True,
        ).stdout
        c.ssh(c.SERVER, f"tar -xf - -C {BASE}/src", archive)
        c.put(c.SERVER, f"{BASE}/recover-purge.sh", (RESULTS / "session/recover-purge.sh").read_bytes())
        proc = c.ssh(c.SERVER, f"bash {BASE}/recover-purge.sh", check=False, timeout=900)
        c.write("cleanup/purge-recovery/output.txt", proc.stdout + proc.stderr)
        c.pull(c.SERVER, f"{BASE}/evidence", "cleanup/purge-recovery")
        report["purge_exit"] = proc.returncode
        if proc.returncode:
            raise RuntimeError("cleanup recovery purge failed; evidence and remote directory retained")
        before = (RESULTS / "session/images-before-session.txt").read_text().splitlines()
        after = (RESULTS / "cleanup/purge-recovery/images-after.txt").read_text().splitlines()
        assert sorted(before) == sorted(after), "images differ from original baseline"
        report["image_inventory_matches_original_baseline"] = True
        report["purged_ids"] = [c.tid(n) for n in range(1, 11)]
        report["named_volumes_removed"] = len((RESULTS / "cleanup/purge-recovery/volumes-before.txt").read_text().splitlines())
        report["final_test_inventory_empty"] = (RESULTS / "cleanup/purge-recovery/verify.txt").read_text().splitlines() == ["containers:", "volumes:", "networks:", "registry:"]
        assert report["final_test_inventory_empty"]
        proc = c.shell(c.SERVER, f'''test "$(readlink -f {BASE})" = {BASE}
rm -rf -- {BASE}
test ! -e {BASE}
test ! -e /home/ubuntu/density
echo recovery-and-original-session-directories-absent
''')
        c.write("cleanup/purge-recovery/housekeeping.txt", proc.stdout)
        report["session_directories_absent"] = True
    except Exception as exc:
        code = 1
        report["error"] = c.mask(str(exc))
        c.write("cleanup/purge-recovery/error.txt", traceback.format_exc())
    finally:
        report["stop_requested"] = c.stamp()
        if c.instance(c.SERVER)["State"]["Name"] not in ("stopped", "stopping"):
            c.aws("ec2", "stop-instances", "--instance-ids", c.SERVER)
        c.aws_raw("ec2", "wait", "instance-stopped", "--instance-ids", c.SERVER)
        report.update(finished=c.stamp(), server_state=c.instance(c.SERVER)["State"]["Name"])
        c.write("cleanup/purge-recovery/report.json", json.dumps(report, indent=1) + "\n")
        c.log(json.dumps(report, indent=1))
    return code


if __name__ == "__main__":
    sys.exit(main())
