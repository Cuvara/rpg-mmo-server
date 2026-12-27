"""Gate every phone operation behind explicit parent START and hard stop."""
import argparse
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import runpy
import subprocess
import sys

BASE = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(BASE))


def main():
    p = argparse.ArgumentParser()
    p.add_argument("action", choices=("open", "operate", "capture"))
    p.add_argument("values", nargs=argparse.REMAINDER)
    a = p.parse_args()
    private = Path(os.environ["GATE_E_PRIVATE"])
    os.environ.update(FRAMETIME_RAW=str(private), FRAMETIME_GO="1")
    from capture import ADB, shell
    if a.action == "open":
        assert len(a.values) == 2, "Parent START and hard stop required"
        start, stop = [datetime.fromisoformat(x) for x in a.values]
        assert start.tzinfo and stop.tzinfo and start <= datetime.now(timezone.utc) < stop
        assert 0 < (stop-start).total_seconds() <= 1800
        assert not (BASE / "window.json").exists(), "Never reopen collected window"
        (BASE / "window.json").write_text(json.dumps(dict(start_utc=a.values[0], hard_stop_utc=a.values[1],
            quality="Low", parent_freeze=True, run_id="gate-e-20261227-r2"), indent=2) + "\n")
        result = subprocess.run([str(ADB), "devices"], capture_output=True, timeout=30, check=True)
        serials = [x.split()[0] for x in result.stdout.decode().splitlines()[1:] if x.strip().endswith("\tdevice")]
        assert len(serials) == 1
        identity = {"serial": serials[0]}
        (private / "private.json").write_text(json.dumps(identity))
        os.environ["FRAMETIME_ADB_SERIAL"] = serials[0]
        assert shell("getprop", "ro.product.model").strip() == "SM-A025F"
        print(json.dumps(dict(gate="GO", model="SM-A025F", connected_devices=1)))
        return
    identity = json.loads((private / "private.json").read_text())
    os.environ["FRAMETIME_ADB_SERIAL"] = identity["serial"]
    if identity.get("character"):
        os.environ["FRAMETIME_CHARACTER"] = identity["character"]
    sys.argv = [str(BASE / (a.action + ".py")), *a.values]
    runpy.run_path(sys.argv[0], run_name="__main__")


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        from preflight import redact
        print(json.dumps(dict(error=type(error).__name__, message=redact(str(error)))))
        sys.exit(1)
