#!/usr/bin/env python3
"""Read-only final infrastructure and evidence checks for density session 2.

Run after the committed driver has finished; this does not start a host or a run.
"""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys


ROOT = Path(__file__).resolve().parents[5]
HERE = ROOT / "backend/docs/measurements/2026-12-17-tenant-density"
RESULTS = Path(__file__).resolve().parents[1]
SESSION_HEAD = "c854df93b59f06b3fa4cd5159554831bbf9e7fcf"
os.environ["DENSITY_RESULTS"] = str(RESULTS)
sys.path.insert(0, str(HERE))
import control as c  # noqa: E402


def committed(path, revision=SESSION_HEAD):
    return subprocess.run(
        ["git", "show", f"{revision}:{path}"], cwd=ROOT,
        capture_output=True, check=True,
    ).stdout


def main():
    server = c.instance(c.SERVER)
    generator = c.instance(c.GENERATOR)
    rules = c.aws(
        "ec2", "describe-security-group-rules", "--filters",
        f"Name=group-id,Values={c.SG}",
    )["SecurityGroupRules"]
    matching = [r["SecurityGroupRuleId"] for r in rules
                if (r.get("Description") or "").startswith(c.SG_DESC)]
    hold_text, present, ours = c.hold_state()
    shared = c.shell(c.GENERATOR, """date -u +%FT%TZ
if test ! -e /home/ubuntu/density; then echo session-directory-absent; else echo SESSION-DIRECTORY-LEFT; fi
for p in /var/lib/rpg-deploy-control/deploy-hold /home/gha-runner/deploy-hold; do
  if sudo test -e "$p"; then echo "PRESENT $p"; sudo cat "$p"; else echo "ABSENT $p"; fi
done
systemctl list-units --all --type=service 'actions.runner.*' --plain --no-legend
""", check=False)
    c.write("cleanup/final-shared-vm.txt", shared.stdout + shared.stderr)
    paused = c.read_json("session/runner-paused.json", {})
    cleanup_text = (RESULTS / "cleanup/server-cleanup.txt").read_text()
    recovery = c.read_json("cleanup/purge-recovery/report.json", {})
    teardown_path = "cleanup/purge-recovery/verify.txt" if recovery else "teardown/verify.txt"
    teardown_lines = (RESULTS / teardown_path).read_text().splitlines()
    teardown_exit = (RESULTS / "teardown/exit.txt").read_text()
    expected_headers = ["containers:", "volumes:", "networks:", "registry:"]
    verify = {
        "at": c.stamp(), "server_state": server["State"]["Name"],
        "generator_state": generator["State"]["Name"],
        "session_sg_rules_left": matching, "session_sg_rule_count": len(matching),
        "hold_ours": ours, "holds_present": present, "hold_text": hold_text,
        "shared_session_directory_absent": b"session-directory-absent" in shared.stdout,
        "shared_check_exit": shared.returncode,
        "runner_units_paused_by_session": paused.get("units", []),
        "runner_resume": c.read_json("session/runner-paused.json", None),
        "runners": c.runners(),
        "workstation_artifacts_absent": not c.ARTIFACTS.exists(),
        "image_inventory_matches_baseline": "image inventory matches baseline" in cleanup_text,
        "server_session_directory_removed": "base-removed" in cleanup_text,
        "test_tenant_inventory_empty": teardown_lines == expected_headers,
        "original_teardown_exit_zero": "exit=0" in teardown_exit,
        "final_purge_exit_zero": recovery.get("purge_exit") == 0 if recovery else "exit=0" in teardown_exit,
        "final_tenant_inventory_evidence": teardown_path,
        "purge_recovery": recovery,
        "cleanup_failures": [line for line in (RESULTS / "cleanup/cleanup.txt").read_text().splitlines()
                             if line.startswith("FAIL ")],
    }
    c.write("cleanup/final-verify.json", json.dumps(verify, indent=1) + "\n")

    files = {}
    for path in sorted(HERE.iterdir()):
        if path.suffix not in (".py", ".sh") or path.name == "cleanup-recovery.py":
            continue
        rel = path.relative_to(ROOT).as_posix()
        data = path.read_bytes()
        files[rel] = {
            "sha256": hashlib.sha256(data).hexdigest(),
            "identical_to_session_head": data == committed(rel),
        }
    record_path = "backend/docs/measurements/2026-12-17-tenant-density.md"
    record_original = committed(record_path)
    record_now = (ROOT / record_path).read_bytes()
    sections_1_to_3 = record_original.split(b"## 4. Session facts and outcome", 1)[0]
    evidence = {
        "at": c.stamp(), "session_head": SESSION_HEAD,
        "current_head": c.git("rev-parse", "HEAD"),
        "current_branch": c.git("branch", "--show-current"),
        "driver_files": files,
        "sections_1_to_3_unchanged": record_now.startswith(sections_1_to_3),
        "sections_1_to_11_unchanged": record_now.startswith(record_original.rstrip(b"\r\n")),
        "first_session_unchanged": not c.git(
            "diff", SESSION_HEAD, "--", "backend/loadtest/results/2026-12-17-density-9ba863a/"
        ),
    }
    formats = {"json_files": 0, "json_values": 0, "ndjson_files": 0, "ndjson_rows": 0}
    for path in sorted(RESULTS.rglob("*")):
        if not path.is_file():
            continue
        if path.suffix == ".json":
            raw = path.read_text(encoding="utf-8-sig")
            try:
                json.loads(raw)
            except json.JSONDecodeError:
                # The tenant CLI status capture includes its command trace before
                # the final JSON object; validate that final object explicitly.
                json.loads(next(line for line in reversed(raw.splitlines()) if line.strip().startswith("{")))
            formats["json_files"] += 1
            formats["json_values"] += 1
        elif path.suffix == ".ndjson":
            formats["ndjson_files"] += 1
            for line in path.read_text(encoding="utf-8").splitlines():
                if line.strip():
                    json.loads(line)
                    formats["ndjson_rows"] += 1
    evidence["formats"] = formats
    c.write("session/evidence-checks.json", json.dumps(evidence, indent=1) + "\n")
    c.cmd_audit(None)
    c.log(json.dumps({"infrastructure": verify, "evidence": evidence}, indent=1))
    assert verify["server_state"] == "stopped"
    assert not matching and not ours
    assert verify["shared_session_directory_absent"] and shared.returncode == 0
    assert verify["workstation_artifacts_absent"]
    assert verify["image_inventory_matches_baseline"] and verify["server_session_directory_removed"]
    assert verify["test_tenant_inventory_empty"] and verify["final_purge_exit_zero"]
    assert not verify["cleanup_failures"]
    assert not paused.get("units") or paused.get("resumed")
    assert all(d["identical_to_session_head"] for d in files.values())
    assert evidence["sections_1_to_11_unchanged"] and evidence["first_session_unchanged"]
    assert evidence["current_head"] == SESSION_HEAD


if __name__ == "__main__":
    main()
