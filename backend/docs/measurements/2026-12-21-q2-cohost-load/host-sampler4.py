#!/usr/bin/env python3
"""Q2 co-host session 4: 1 Hz sampler on the server host (Python 3 standard library only).

Derived from the session-3 host-sampler.py; adds gameserver_snapshots_sent_total (received ratio,
record 2.4) and the /status configuration fields (map id, sealed, sim rates) to every sample.

Usage: host-sampler.py <out dir> <tenants.tsv>

<tenants.tsv>: one line per tenant under test, "<tenant id> <game server metrics port>" (the loopback address).
Writes, until SIGTERM:
  <out>/host-1hz.ndjson          {t, mem{MemTotal,MemAvailable,MemFree,Cached,Shmem,SwapTotal,SwapFree} (kB),
                                  vm{oom_kill,pswpin,pswpout}, load1}
  <out>/tenant-<id>-1hz.ndjson   {t, status{hz,players,conn,entities,tick} | null,
                                  hist{le{edge: cumulative count}, sum, count, overruns} | null}
  <out>/sampler-cpu.txt          the sampler's own user+system CPU seconds and wall seconds at exit,
                                 so its cost on the host is known (record 3.6)
One process for every tenant, so the sampler's cost grows with N by HTTP requests only, not by processes.
"""
import json
import os
import re
import signal
import sys
import time
import urllib.request
from datetime import datetime, timezone

OUT, TSV = sys.argv[1], sys.argv[2]
MEM_KEYS = ("MemTotal", "MemAvailable", "MemFree", "Cached", "Shmem", "SwapTotal", "SwapFree")
VM_KEYS = ("oom_kill", "pswpin", "pswpout")
BUCKET = re.compile(r'^gameserver_tick_duration_seconds_bucket\{[^}]*le="([^"]+)"[^}]*\} (\S+)$')
running = True
LOOPBACK = os.environ.get("RPG_LOOPBACK_HOST", "localhost")


def stop(*_):
    global running
    running = False


signal.signal(signal.SIGTERM, stop)
signal.signal(signal.SIGINT, stop)


def now():
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z"


def meminfo():
    out = {}
    with open("/proc/meminfo") as f:
        for line in f:
            k, _, v = line.partition(":")
            if k in MEM_KEYS:
                out[k] = int(v.split()[0])
    return out


def vmcounters():
    out = {}
    with open("/proc/vmstat") as f:
        for line in f:
            k, _, v = line.partition(" ")
            if k in VM_KEYS:
                out[k] = int(v)
    return out


def get(url, timeout=0.8):
    with urllib.request.urlopen(url, timeout=timeout) as r:
        return r.read().decode("utf-8", "replace")


def tenant_sample(port):
    base = f"http://{LOOPBACK}:{port}"
    status = hist = None
    try:
        s = json.loads(get(base + "/status"))
        status = {"hz": s.get("achieved_tick_hz"), "players": s.get("players_online"), "conn": s.get("connections"),
                  "entities": s.get("entities"), "tick": s.get("current_tick"), "map_id": s.get("map_id"),
                  "sealed_required": s.get("sealed_required"), "sim_critical_hz": s.get("sim_critical_hz"),
                  "sim_world_hz": s.get("sim_world_hz"), "enemies_alive": s.get("enemies_alive")}
    except Exception:  # a missed sample is visible as null; the analysis counts samples
        pass
    try:
        le, total, count, overruns, sent = {}, None, None, 0.0, None
        for line in get(base + "/metrics").splitlines():
            m = BUCKET.match(line)
            if m:
                le[m.group(1)] = le.get(m.group(1), 0.0) + float(m.group(2))
            elif line.startswith("gameserver_tick_duration_seconds_sum"):
                total = float(line.rsplit(" ", 1)[1])
            elif line.startswith("gameserver_tick_duration_seconds_count"):
                count = float(line.rsplit(" ", 1)[1])
            elif line.startswith("gameserver_tick_overruns_total"):
                overruns += float(line.rsplit(" ", 1)[1])
            elif line.startswith("gameserver_snapshots_sent_total"):
                sent = (sent or 0.0) + float(line.rsplit(" ", 1)[1])
        if le:
            hist = {"le": le, "sum": total, "count": count, "overruns": overruns, "snapshots_sent": sent}
    except Exception:
        pass
    return status, hist


def main():
    os.makedirs(OUT, exist_ok=True)
    tenants = []
    with open(TSV) as f:
        for line in f:
            parts = line.split()
            if len(parts) >= 2:
                tenants.append((parts[0], int(parts[1])))
    host = open(os.path.join(OUT, "host-1hz.ndjson"), "a", buffering=1)
    files = {tid: open(os.path.join(OUT, f"tenant-{tid}-1hz.ndjson"), "a", buffering=1) for tid, _ in tenants}
    wall0, cpu0 = time.monotonic(), os.times()
    nxt = time.monotonic()
    while running:
        t = now()
        try:
            with open("/proc/loadavg") as f:
                load1 = float(f.read().split()[0])
            host.write(json.dumps({"t": t, "mem": meminfo(), "vm": vmcounters(), "load1": load1}) + "\n")
        except OSError:
            host.write(json.dumps({"t": t, "mem": None}) + "\n")
        for tid, port in tenants:
            status, hist = tenant_sample(port)
            files[tid].write(json.dumps({"t": t, "status": status, "hist": hist}) + "\n")
        nxt += 1.0
        delay = nxt - time.monotonic()
        if delay > 0:
            time.sleep(delay)
        else:
            nxt = time.monotonic()
    c = os.times()
    with open(os.path.join(OUT, "sampler-cpu.txt"), "w") as f:
        f.write(f"cpu_s={c.user - cpu0.user + c.system - cpu0.system:.2f} wall_s={time.monotonic() - wall0:.1f} tenants={len(tenants)}\n")


if __name__ == "__main__":
    main()
