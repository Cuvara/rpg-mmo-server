#!/usr/bin/env python3
"""Drill-only deploy hold; run through sudo. Never overwrites another hold."""
import datetime as dt
import grp
import json
import os
from pathlib import Path
import pwd
import sys

OWNER = "tenant-secrets-drill"
TASK = "s4-e-tenant-secrets/tenant-secrets"
NOTE = "ctx_cd5dd4f37252"
MINUTES = 60


def main():
    action, supplied = sys.argv[1:]
    path = Path(supplied)
    assert path.is_absolute() and str(path) != "/" and not path.is_symlink()
    legacy = Path(pwd.getpwnam("gha-runner").pw_dir) / "deploy-hold"
    now = dt.datetime.now(dt.timezone.utc)
    if action == "check":
        held = [str(p) for p in {path, legacy} if p.exists() or p.is_symlink()]
        print(json.dumps({"action": "check", "time": now.isoformat(), "held_paths": held,
                          "contents": [Path(p).read_text() for p in held]}))
        return 3 if held else 0
    if action == "set":
        for existing in {path, legacy}:
            if existing.exists() or existing.is_symlink():
                print(json.dumps({"status": "existing_hold_refused", "path": str(existing),
                                  "contents": existing.read_text()}))
                return 3
        expiry = (now + dt.timedelta(minutes=MINUTES)).strftime("%Y-%m-%dT%H:%M:%SZ")
        contents = f"owner={OWNER}\ntask={TASK}\nexpires={expiry}\nnote={NOTE}\n"
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o640)
        with os.fdopen(fd, "w") as output:
            output.write(contents)
        os.chown(path, pwd.getpwnam("gha-runner").pw_uid, grp.getgrnam("ubuntu").gr_gid)
        os.chmod(path, 0o640)
        assert path.read_text() == contents
        print(json.dumps({"action": "set", "time": now.isoformat(), "path": str(path), "owner": OWNER,
                          "task": TASK, "expires": expiry, "mode": oct(path.stat().st_mode & 0o777),
                          "readback_equal": True}))
    elif action == "clear":
        contents = dict(line.split("=", 1) for line in path.read_text().splitlines())
        assert contents.get("owner") == OWNER and contents.get("task") == TASK and contents.get("note") == NOTE
        path.unlink()
        assert not path.exists()
        print(json.dumps({"action": "clear", "time": now.isoformat(), "path": str(path), "owner": OWNER,
                          "task": TASK, "absent": True}))
    else:
        raise ValueError("Expected check, set or clear")
    return 0


if __name__ == "__main__":
    sys.exit(main())
