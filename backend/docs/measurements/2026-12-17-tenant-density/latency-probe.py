#!/usr/bin/env python3
"""Tenant density: gateway and Nakama latency probes from the generator (Python 3 standard library only).

Usage: latency-probe.py <tenants.tsv> <host> <seconds> <out.ndjson>

<tenants.tsv>: "<tenant id> <gateway tcp> <game udp> <nakama http>" per line.
Per tenant, spread evenly over <seconds>:
  gateway  8 samples: TCP connect plus TLS handshake to the gateway port, then close (no auth message).
           8 stays below the gateway's per-source limit (GATEWAY_CONN_RATE_PER_MIN 10, burst 10).
  nakama  20 samples: a new TLS connection and GET /healthcheck on the Nakama HTTP port, to the response.
The tenant certificates are self-signed and the probe does not authenticate the peer: it times the
path, it does not test the pin (tenant TLS is covered by the tenant drills). One line per sample:
{t, tenant, kind, ok, ms, err}. Probes of different tenants are interleaved, never concurrent.
"""
import json
import socket
import ssl
import sys
import time
from datetime import datetime, timezone

GATEWAY_SAMPLES, NAKAMA_SAMPLES = 8, 20


def now():
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z"


def ctx():
    c = ssl.create_default_context()
    c.check_hostname = False
    c.verify_mode = ssl.CERT_NONE
    return c


def gateway(host, port):
    t0 = time.perf_counter()
    with socket.create_connection((host, port), timeout=3) as raw:
        with ctx().wrap_socket(raw, server_hostname="localhost"):
            pass
    return (time.perf_counter() - t0) * 1000


def nakama(host, port):
    t0 = time.perf_counter()
    with socket.create_connection((host, port), timeout=3) as raw:
        with ctx().wrap_socket(raw, server_hostname="localhost") as s:
            s.sendall(f"GET /healthcheck HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n".encode())
            head = s.recv(64)
    if not head.startswith(b"HTTP/1.1 200"):
        raise RuntimeError("status " + head[:16].decode("latin-1", "replace"))
    return (time.perf_counter() - t0) * 1000


def main():
    tsv, host, seconds, out = sys.argv[1], sys.argv[2], float(sys.argv[3]), sys.argv[4]
    tenants = []
    with open(tsv) as f:
        for line in f:
            p = line.split()
            if len(p) >= 4:
                tenants.append((p[0], int(p[1]), int(p[3])))
    plan = []
    for kind, count in (("gateway", GATEWAY_SAMPLES), ("nakama", NAKAMA_SAMPLES)):
        for i in range(count):
            for tid, gw, nk in tenants:
                plan.append(((i + 0.5) / count * seconds, tid, kind, gw if kind == "gateway" else nk))
    plan.sort()
    t_start = time.monotonic()
    with open(out, "a", buffering=1) as f:
        for at, tid, kind, port in plan:
            delay = t_start + at - time.monotonic()
            if delay > 0:
                time.sleep(delay)
            row = {"t": now(), "tenant": tid, "kind": kind}
            try:
                row["ms"] = round((gateway if kind == "gateway" else nakama)(host, port), 3)
                row["ok"] = True
            except Exception as e:  # recorded, never raised: a failed probe is a result
                row.update(ok=False, err=type(e).__name__ + ": " + str(e)[:120])
            f.write(json.dumps(row) + "\n")


if __name__ == "__main__":
    main()
