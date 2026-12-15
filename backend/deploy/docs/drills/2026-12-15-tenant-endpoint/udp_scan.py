#!/usr/bin/env python3
"""Observe UDP filtering on the 15 nonpublic ports from the operator machine.

Silence alone does not prove UDP closure; compare with the observed SG policy.
The public UDP port is verified by the sealed KCP smoketest, never this scan.
"""
import concurrent.futures
import json
import os
from pathlib import Path
import socket
import time

host = os.environ["DRILL_HOST"]
base = int(os.environ["DRILL_PORT_BASE"])


def probe(index):
    start = time.monotonic()
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        sock.settimeout(3)
        sock.connect((host, base + index))
        try:
            sock.send(b"tenant-endpoint-filter-probe")
            data = sock.recv(128)
            result = "reply bytes=" + str(len(data))
        except TimeoutError:
            result = "timeout (no reply; filtered or non-listening)"
        except OSError as exc:
            result = type(exc).__name__ + " errno=" + str(exc.errno)
    return {"index": index, "port": base + index, "protocol": "udp", "result": result,
            "seconds": round(time.monotonic() - start, 3)}


with concurrent.futures.ThreadPoolExecutor(max_workers=15) as pool:
    rows = list(pool.map(probe, [i for i in range(18) if i not in (0, 2, 8)]))
output = json.dumps({"target": "<vm-public-host>", "rows": rows}, indent=2)
Path(__file__).with_name("outside-udp.json").write_text(output + "\n")
print(output)
