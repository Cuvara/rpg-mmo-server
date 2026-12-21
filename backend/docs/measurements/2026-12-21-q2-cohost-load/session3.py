#!/usr/bin/env python3
"""Session 3 runner: the registered design plus amendments A1 and A2.

Reuse the earlier AWS/SSH plumbing without changing earlier session evidence.
Only this session's project, directories, security rules and hold may be changed.
"""
import os
import json
from pathlib import Path
import sys

import session2 as previous

SOURCE = "fb78ea48"
BASE = "/home/ubuntu/q2co-session3-fb78ea4"
RESULTS = previous.REPO / "backend/loadtest/results/2026-12-21-q2co-fb78ea4"
previous.SOURCE = SOURCE
previous.BASE = BASE
previous.RESULTS = RESULTS
previous.p.RESULTS = RESULTS / "preflight-probe" if "--probe" in sys.argv else RESULTS
previous.p.KNOWN.update((previous.SSH[2], str(Path.home())))
_mask = previous.p.mask


def mask(value):
    return _mask(value).replace('localhost', '<local>')


previous.p.mask = mask


def remote_command(self, action, *args, check=True, timeout=300):
    return self.ssh(self.server, " ".join(previous.shlex.quote(x) for x in
        ["python3", BASE + "/remote3.py", action, *map(str, args)]), check=check, timeout=timeout)


previous.Session.remote = remote_command


def server_setup(self):
    self.hold("renew", "before-server-setup")
    self.ssh(self.server, "mkdir -m 700 " + previous.shlex.quote(BASE))
    self.remote_created = True
    self.shell(self.server, "mkdir -m 700 " + previous.shlex.quote(BASE + "/src"))
    archive = previous.run(["git", "archive", SOURCE, "backend/deploy"])
    previous.require(archive.returncode == 0, "source archive failed")
    self.ssh(self.server, "tar -xf - -C " + previous.shlex.quote(BASE + "/src"), archive.stdout)
    self.put(self.server, "remote.py", Path(__file__).with_name("remote.py").read_bytes())
    self.put(self.server, "remote3.py", Path(__file__).with_name("remote3.py").read_bytes())
    setup = self.remote("setup", check=False)
    previous.write("session/server-setup-output.json", {"at": previous.now(), "exit": setup.returncode,
        "stdout": setup.stdout.decode(errors="replace"), "stderr": setup.stderr.decode(errors="replace")})
    previous.require(setup.returncode == 0, "server setup precondition failed: " + setup.stderr.decode(errors="replace")[-2000:])
    return json.loads(setup.stdout)


previous.Session.server_setup = server_setup


if __name__ == "__main__":
    os.environ.setdefault("Q2CO_ADDRESS_DISCOVERY_URL", "https://checkip.amazonaws.com")
    previous.main()
