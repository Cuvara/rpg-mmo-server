#!/usr/bin/env python3
"""Resume after shared-host builds, execute the preregistered sequence, always clean up."""
import json
import subprocess
import sys

import control as c


def main():
    outcome = {"started": c.stamp(), "completed_phases": [], "errors": []}
    try:
        for name in ("start_server", "server_setup", "gen_setup", "setup_env", "load_images", "net_open",
                     "smoke", "control1", "block1"):
            c.log(f"PHASE {name}")
            c.COMMANDS[name]([])
            outcome["completed_phases"].append(name)
            if name == "load_images":
                subprocess.run([sys.executable, "-B", str(c.HERE / "verify-image-configs.py")], check=True)
                outcome["completed_phases"].append("verify_image_configs")
            c.write("session/timed-driver-state.json", json.dumps(outcome, indent=1) + "\n")
        if c.read_json("session/gate100.json", {}).get("go"):
            c.cmd_block2([])
            outcome["completed_phases"].append("block2")
        else:
            c.log("100-player block NOT RUN: preregistered gate is NO GO")
        c.cmd_headroom([])
        outcome["completed_phases"].append("headroom")
        c.cmd_control2([])
        outcome["completed_phases"].append("control2")
    except BaseException as exc:
        outcome["errors"].append(c.mask(str(exc)))
        c.log(f"SESSION STOP: {exc}")
    finally:
        # Preserve a partial run and stop its samplers before removing session files.
        try:
            p = c.ssh(c.SERVER, f"find {c.REMOTE} -name samplers.pid -printf '%h\\n'", check=False)
            for remote in p.stdout.decode().splitlines():
                run = remote.rsplit("/", 1)[-1]
                if not c.analyze.parse_id(run):
                    continue
                c.ssh(c.SERVER, f"{c.REMOTE}/server-arm.sh stop {run}", check=False)
                c.pull(c.SERVER, run, "server")
                if c.ssh(c.GENERATOR, f"test -f {c.REMOTE}/{run}/DONE", check=False).returncode == 0:
                    c.pull(c.GENERATOR, run, "generator")
        except Exception as exc:
            outcome["errors"].append("partial run collection: " + c.mask(str(exc)))
        try:
            c.cmd_cleanup([])
            outcome["cleanup"] = "completed"
        except Exception as exc:
            outcome["cleanup"] = "incomplete"
            outcome["errors"].append("cleanup: " + c.mask(str(exc)))
        outcome["ended"] = c.stamp()
        c.write("session/timed-driver-state.json", json.dumps(outcome, indent=1) + "\n")
        c.cmd_audit([])
    return 1 if outcome["errors"] else 0


if __name__ == "__main__":
    sys.exit(main())
