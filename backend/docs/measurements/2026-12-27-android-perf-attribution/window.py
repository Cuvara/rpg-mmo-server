"""Gated entry point. Private paths, serial and raw trace stay outside the repo.

Run with python -I; explicitly add this trusted script directory, never cwd.
An open action is allowed only after the coordinator supplies GO and UTC limits.
"""
import argparse
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import subprocess
import sys

BASE = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(BASE))
PRIVATE = BASE.parents[4] / ".measurement-perf-52094320270-20261227T1030"


def main():
    p = argparse.ArgumentParser()
    p.add_argument("window", choices=("mobile", "low"))
    p.add_argument("action", choices=("open", "operate", "capture", "perfetto"))
    p.add_argument("values", nargs=argparse.REMAINDER)
    a = p.parse_args()
    out = BASE / a.window
    private = PRIVATE / a.window
    os.environ.update(FRAMETIME_OUT=str(out), FRAMETIME_RAW=str(private), FRAMETIME_GO="1")
    from capture import ADB
    if a.action == "open":
        assert len(a.values) == 2, "Explicit START and hard-stop UTC from GO required"
        start, stop = [datetime.fromisoformat(x) for x in a.values]
        now = datetime.now(timezone.utc)
        assert start.tzinfo and stop.tzinfo and start <= now < stop
        assert 0 < (stop-start).total_seconds() <= 1800
        if out.exists():
            # A new GO may retry an access-only failure. Preserve its original
            # window and reject reuse once any phone operations/data exist.
            allowed = lambda n: n == "window.json" or n.startswith(("access-attempt-", "window-access-attempt-"))
            assert all(p.is_file() and allowed(p.name) for p in out.iterdir()), "Collected window cannot be reopened"
            assert not (private/"private.json").exists(), "Selected-device window cannot be reopened"
            old = (out/"window.json").read_bytes()
            assert any(p.read_bytes() == old for p in out.glob("window-access-attempt-*.json")), "Archive the failed access approval before retry"
        else:
            out.mkdir()
        private.mkdir(exist_ok=True)
        (out/"window.json").write_text(json.dumps(dict(start_utc=a.values[0], hard_stop_utc=a.values[1], quality=a.window,
            parent_freeze=True, run_id=f"perf-{'a' if a.window == 'mobile' else 'b'}-20261227-52094320270"), indent=2)+"\n")
        r = subprocess.run([str(ADB), "devices"], capture_output=True, check=True, timeout=30)
        serials = [line.split()[0] for line in r.stdout.decode().splitlines()[1:] if line.strip().endswith("\tdevice")]
        assert len(serials) == 1, "Exactly one authorized connected phone required"
        identity = dict(serial=serials[0])
        prior = PRIVATE/"mobile/private.json"
        if a.window == "low" and prior.exists():
            character = json.loads(prior.read_text()).get("character")
            if character:
                identity["character"] = character
        (private/"private.json").write_text(json.dumps(identity))
        os.environ["FRAMETIME_ADB_SERIAL"] = serials[0]
        from capture import shell
        model = shell("getprop", "ro.product.model").strip()
        assert model == "SM-A025F", "Connected phone is not the assigned model"
        print(json.dumps(dict(window=a.window, serials_connected=len(serials), model=model, gate="GO", phone_commands=2)))
        return
    identity = json.loads((private/"private.json").read_text())
    os.environ["FRAMETIME_ADB_SERIAL"] = identity["serial"]
    if identity.get("character"):
        os.environ["FRAMETIME_CHARACTER"] = identity["character"]
    if a.action in ("operate", "capture"):
        import runpy
        sys.argv = [str(BASE/(a.action+".py")), *a.values]
        runpy.run_path(sys.argv[0], run_name="__main__")
    else:
        from attribution import record
        record()


if __name__ == "__main__":
    try:
        main()
    except Exception as e:
        from preflight import redact
        print(json.dumps(dict(error=type(e).__name__, message=redact(str(e)))))
        sys.exit(1)
