#!/usr/bin/env python3
"""Low-overhead host sampler for Q2 co-host session 5.

The process keeps the liveness scrapes at 1 Hz, but reads container accounting from
the cgroup-v2 files resolved once by ``standard-arm5.sh`` every two seconds.  It
does not call Docker.  PostgreSQL connections are counted from the host's procfs
network tables, which avoids a docker-exec/psql process in every sample.  The
procfs count is deliberately named ``gamestate_socket_established``: it is a
conservative socket count and cannot distinguish the gamestate role from other
clients, so P9 uses it as an upper bound.

Usage::

    host-sampler5.py OUT TENANTS_TSV CGROUP_LAYOUT_JSON PG_PID_FILE
    host-sampler5.py --selftest

``TENANTS_TSV`` has ``tenant-id metrics-port container-name`` rows.  The cgroup
manifest is written by the shell arm after it verifies the fixed cgroup-v2 layout.
"""
from __future__ import annotations

import json
import os
from pathlib import Path
import re
import signal
import sys
import time
import urllib.request
from datetime import datetime, timezone

OUT: str | None = None
TSV: str | None = None
LAYOUT: str | None = None
PG_PID_FILE: str | None = None
LOOPBACK = os.environ.get("RPG_LOOPBACK_HOST")
if not LOOPBACK and not any(flag in sys.argv for flag in ("--selftest", "--window", "--stop")):
    raise SystemExit("RPG_LOOPBACK_HOST is required")

MEM_KEYS = ("MemTotal", "MemAvailable", "MemFree", "Cached", "Shmem", "SwapTotal", "SwapFree")
VM_KEYS = ("oom_kill", "pswpin", "pswpout")
BUCKET = re.compile(r'^gameserver_tick_duration_seconds_bucket\{[^}]*le="([^"]+)"[^}]*\} (\S+)$')
running = True


def stop(*_args: object) -> None:
    global running
    running = False


signal.signal(signal.SIGTERM, stop)
signal.signal(signal.SIGINT, stop)


def now() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z"


def meminfo() -> dict[str, int]:
    out: dict[str, int] = {}
    with open("/proc/meminfo", encoding="utf-8") as src:
        for line in src:
            key, _, value = line.partition(":")
            if key in MEM_KEYS:
                out[key] = int(value.split()[0])
    return out


def vmcounters() -> dict[str, int]:
    out: dict[str, int] = {}
    with open("/proc/vmstat", encoding="utf-8") as src:
        for line in src:
            key, _, value = line.partition(" ")
            if key in VM_KEYS:
                out[key] = int(value)
    return out


def get(url: str, timeout: float = 0.8) -> str:
    with urllib.request.urlopen(url, timeout=timeout) as response:
        return response.read().decode("utf-8", "replace")


def tenant_sample(port: int) -> tuple[dict[str, object] | None, dict[str, object] | None, list[dict[str, float]]]:
    base = f"http://{LOOPBACK}:{port}"
    status: dict[str, object] | None = None
    hist: dict[str, object] | None = None
    calls = []
    raw_attribution = []
    try:
        call0, utc0 = time.monotonic(), now()
        parsed = json.loads(get(base + "/status"))
        calls.append({"instrument": "status", "start_utc": utc0, "end_utc": now(),
                      "start_monotonic_s": call0, "end_monotonic_s": time.monotonic()})
        status = {
            "hz": parsed.get("achieved_tick_hz"),
            "players": parsed.get("players_online"),
            "conn": parsed.get("connections"),
            "entities": parsed.get("entities"),
            "tick": parsed.get("current_tick"),
            "map_id": parsed.get("map_id"),
            "sealed_required": parsed.get("sealed_required"),
            "sim_critical_hz": parsed.get("sim_critical_hz"),
            "sim_world_hz": parsed.get("sim_world_hz"),
            "enemies_alive": parsed.get("enemies_alive"),
        }
    except Exception:
        pass
    try:
        buckets: dict[str, float] = {}
        total = count = None
        # The server exports gameserver_tick_overruns_total only after its first
        # increment (session 5 attempt 1: absent on both idle maps and after a
        # 5-player smoke). A complete scrape without the series therefore reads
        # 0, as host-sampler4.py did; overruns_series_present keeps the raw fact.
        overruns, overruns_present, sent = 0.0, False, None
        call0, utc0 = time.monotonic(), now()
        for line in get(base + "/metrics").splitlines():
            if line and not line.startswith("#") and any(word in line.lower() for word in ("gc", "phase", "group_duration")):
                raw_attribution.append(line)
            match = BUCKET.match(line)
            if match:
                buckets[match.group(1)] = buckets.get(match.group(1), 0.0) + float(match.group(2))
            elif line.startswith("gameserver_tick_duration_seconds_sum"):
                total = float(line.rsplit(" ", 1)[1])
            elif line.startswith("gameserver_tick_duration_seconds_count"):
                count = float(line.rsplit(" ", 1)[1])
            elif line.startswith("gameserver_tick_overruns_total"):
                overruns += float(line.rsplit(" ", 1)[1])
                overruns_present = True
            elif line.startswith("gameserver_snapshots_sent_total"):
                sent = (sent or 0.0) + float(line.rsplit(" ", 1)[1])
        if buckets and total is not None and count is not None:
            hist = {"le": buckets, "sum": total, "count": count,
                    "overruns": overruns, "overruns_series_present": overruns_present,
                    "snapshots_sent": sent,
                    "attribution_metrics": raw_attribution}
        calls.append({"instrument": "metrics", "start_utc": utc0, "end_utc": now(),
                      "start_monotonic_s": call0, "end_monotonic_s": time.monotonic()})
    except Exception:
        pass
    return status, hist, calls


def process_stat(pid: int) -> dict[str, int]:
    """Read utime/stime and starttime; comm may contain spaces or parentheses."""
    fields = Path(f"/proc/{pid}/stat").read_text(encoding="utf-8").rsplit(")", 1)[1].split()
    return {"pid": pid, "utime": int(fields[11]), "stime": int(fields[12]), "starttime": int(fields[19])}


def window_capture(out: Path) -> dict[str, object]:
    processes = {}
    entries = (out / "samplers.pid").read_text(encoding="utf-8").splitlines()
    for line in entries:
        name, pid = line.split()
        try:
            processes[name] = process_stat(int(pid))
        except (OSError, ValueError) as exc:
            processes[name] = {"error": type(exc).__name__}
    processes["window-observer"] = process_stat(os.getpid())
    cpu = next(line for line in Path("/proc/stat").read_text().splitlines() if line.startswith("cpu "))
    return {"t": now(), "monotonic_s": time.monotonic(), "host_cpu_ticks": [int(x) for x in cpu.split()[1:9]],
            "processes": processes, "clock_ticks_per_second": os.sysconf("SC_CLK_TCK"),
            "mem": meminfo(), "vm": vmcounters()}


def observe_window(args: list[str]) -> int:
    """Two procfs snapshots only; this process otherwise sleeps, also in ns."""
    out, start, duration = Path(args[0]), args[1], float(args[2])
    (out / "window-process.json").write_text(json.dumps(process_stat(os.getpid())) + "\n")
    start_epoch = datetime.fromisoformat(start.replace("Z", "+00:00")).timestamp()
    wait = start_epoch - time.time()
    if wait < -1:
        raise RuntimeError("sampler CPU window start missed by more than 1 s")
    if wait > 0:
        time.sleep(wait)
    first = window_capture(out)
    deadline = first["monotonic_s"] + duration
    time.sleep(max(0, deadline - time.monotonic()))
    last = window_capture(out)
    elapsed = last["monotonic_s"] - first["monotonic_s"]
    rows = {}
    for name, before in first["processes"].items():
        after = last["processes"].get(name, {})
        if before.get("error") or after.get("error") or before.get("starttime") != after.get("starttime"):
            rows[name] = {"error": "missing or replaced process"}
            continue
        ticks = after["utime"] + after["stime"] - before["utime"] - before["stime"]
        seconds = ticks / first["clock_ticks_per_second"]
        rows[name] = {"cpu_seconds": seconds, "percent_of_2vCPU": seconds / elapsed / 2 * 100,
                      "wall_seconds": elapsed}
    before, after = first["host_cpu_ticks"], last["host_cpu_ticks"]
    delta = [b - a for a, b in zip(before, after)]
    total = sum(delta)
    payload = {"planned_start": start, "start": first, "end": last, "processes": rows,
               "host_busy_percent_of_2vCPU": (delta[0] + delta[1] + delta[2]) / total * 100 if total else None}
    (out / "window-cpu.json").write_text(json.dumps(payload, indent=2) + "\n", encoding="utf-8")
    return 0


def stop_owned(out: Path) -> int:
    records = []
    for path in (out / "sampler-process.json", out / "window-process.json"):
        if path.is_file():
            records.append(json.loads(path.read_text()))
    owned = out / "samplers-owned.json"
    if owned.is_file():
        records.extend(json.loads(owned.read_text()).values())
    for sig in (signal.SIGTERM, signal.SIGKILL):
        for record in records:
            try:
                pid = int(record["pid"])
                if process_stat(pid)["starttime"] == record.get("starttime"):
                    os.kill(pid, sig)
            except (OSError, ValueError, KeyError):
                pass
        if sig == signal.SIGTERM:
            time.sleep(1)
    return 0


def read_kv(path: Path) -> dict[str, int]:
    result: dict[str, int] = {}
    with path.open(encoding="utf-8") as src:
        for line in src:
            key, _, value = line.partition(" ")
            if key and value.strip().lstrip("-").isdigit():
                result[key] = int(value)
    return result


def cgroup_sample(layout: dict[str, dict[str, object]]) -> dict[str, dict[str, object]]:
    """Read only the cgroup files named in the verified run manifest."""
    result: dict[str, dict[str, object]] = {}
    for name, item in layout.items():
        root = Path(str(item["path"]))
        try:
            cpu = read_kv(root / "cpu.stat")
            memory = read_kv(root / "memory.stat")
            current = int((root / "memory.current").read_text(encoding="utf-8").strip())
            if not all(key in cpu for key in ("usage_usec", "nr_throttled", "throttled_usec")) or not all(
                    key in memory for key in ("anon", "file", "inactive_file")):
                raise ValueError("required cgroup fields missing")
            inactive_file = memory.get("inactive_file", 0)
            result[name] = {
                "usage_usec": cpu.get("usage_usec"),
                "nr_throttled": cpu.get("nr_throttled"),
                "nr_periods": cpu.get("nr_periods"),
                "throttled_usec": cpu.get("throttled_usec"),
                "memory_current_bytes": current,
                "memory_anon_bytes": memory.get("anon"),
                "memory_file_bytes": memory.get("file"),
                "memory_working_set_bytes": max(0, current - inactive_file),
            }
        except (OSError, ValueError) as exc:
            result[name] = {"error": str(exc)}
    return result


def socket_count(pid: int, port: int = 5432, proc_root: str = "/proc") -> int | None:
    """Count ESTABLISHED sockets to the postgres listener in host procfs."""
    total = 0
    port_hex = f"{port:04X}"
    found = False
    for family in ("tcp", "tcp6"):
        path = Path(proc_root) / str(pid) / "net" / family
        try:
            lines = path.read_text(encoding="utf-8").splitlines()[1:]
        except OSError:
            continue
        found = True
        for line in lines:
            fields = line.split()
            if len(fields) >= 4 and fields[3] == "01" and fields[1].rsplit(":", 1)[-1].upper() == port_hex:
                total += 1
    return total if found else None


def parse_layout(path: str) -> dict[str, dict[str, object]]:
    value = json.loads(Path(path).read_text(encoding="utf-8"))
    if isinstance(value, dict) and isinstance(value.get("layout"), dict):
        value = value["layout"]
    if not isinstance(value, dict) or not value:
        raise ValueError("empty cgroup layout")
    return value


def parse_tenants(path: str) -> list[tuple[str, int, str]]:
    result: list[tuple[str, int, str]] = []
    for line in Path(path).read_text(encoding="utf-8").splitlines():
        fields = line.split()
        if len(fields) >= 2:
            result.append((fields[0], int(fields[1]), fields[2] if len(fields) >= 3 else fields[0]))
    return result


def selftest() -> int:
    import tempfile
    with tempfile.TemporaryDirectory() as temp:
        root = Path(temp) / "docker-test.scope"
        root.mkdir()
        (root / "cpu.stat").write_text("usage_usec 1234\nnr_throttled 2\nthrottled_usec 9\n", encoding="utf-8")
        (root / "memory.current").write_text("4096\n", encoding="utf-8")
        (root / "memory.stat").write_text("anon 1000\nfile 2000\ninactive_file 500\n", encoding="utf-8")
        got = cgroup_sample({"synthetic": {"path": str(root)}})
        assert got["synthetic"]["usage_usec"] == 1234
        assert got["synthetic"]["memory_working_set_bytes"] == 3596
        # A cgroup without the throttle fields must read as an error, not as zero.
        bare = Path(temp) / "docker-bare.scope"
        bare.mkdir()
        (bare / "cpu.stat").write_text("usage_usec 1\n", encoding="utf-8")
        (bare / "memory.current").write_text("1\n", encoding="utf-8")
        (bare / "memory.stat").write_text("anon 1\nfile 0\ninactive_file 0\n", encoding="utf-8")
        assert "error" in cgroup_sample({"bare": {"path": str(bare)}})["bare"]
        # Synthetic procfs: two ESTABLISHED sockets on local :5432 (one v4, one v6),
        # one LISTEN on :5432 and one ESTABLISHED on another port are not counted.
        net = Path(temp) / "proc" / "42" / "net"
        net.mkdir(parents=True)
        head = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
        (net / "tcp").write_text(head +
            "   0: 00000000:1538 00000000:0000 0A 00000000:00000000 00:00000000 00000000 999 0 1\n"
            "   1: 0200110A:1538 0300110A:C350 01 00000000:00000000 00:00000000 00000000 999 0 2\n"
            "   2: 0200110A:9C40 0300110A:1538 01 00000000:00000000 00:00000000 00000000 999 0 3\n", encoding="utf-8")
        (net / "tcp6").write_text(head +
            "   0: 0000000000000000FFFF00000200110A:1538 0000000000000000FFFF00000300110A:C351 01 "
            "00000000:00000000 00:00000000 00000000 999 0 4\n", encoding="utf-8")
        sockets = socket_count(42, proc_root=str(Path(temp) / "proc"))
        assert sockets == 2, sockets
        assert socket_count(43, proc_root=str(Path(temp) / "proc")) is None
    print(json.dumps({"ok": True, "cgroup": "cpu.stat,memory.current,memory.stat", "rate_seconds": 2,
                      "working_set_bytes": 3596, "missing_throttle_fields": "error",
                      "socket_source": "/proc/<postgres-pid>/net/tcp,tcp6", "synthetic_established_5432": sockets}))
    return 0


def main() -> int:
    global OUT, TSV, LAYOUT, PG_PID_FILE
    if "--selftest" in sys.argv:
        return selftest()
    if len(sys.argv) > 1 and sys.argv[1] == "--window":
        return observe_window(sys.argv[2:])
    if len(sys.argv) == 3 and sys.argv[1] == "--stop":
        return stop_owned(Path(sys.argv[2]))
    if len(sys.argv) != 5:
        print(__doc__, file=sys.stderr)
        return 2
    OUT, TSV, LAYOUT, PG_PID_FILE = sys.argv[1:]
    out = Path(OUT)
    out.mkdir(parents=True, exist_ok=True)
    (out / "sampler-process.json").write_text(json.dumps(process_stat(os.getpid())) + "\n")
    tenants = parse_tenants(TSV)
    layout = parse_layout(LAYOUT)
    try:
        pg_pid = int(Path(PG_PID_FILE).read_text(encoding="utf-8").strip())
    except (OSError, ValueError):
        pg_pid = None
    host_file = (out / "host-1hz.ndjson").open("a", buffering=1, encoding="utf-8")
    files = {tid: (out / f"tenant-{tid}-1hz.ndjson").open("a", buffering=1, encoding="utf-8")
             for tid, _, _ in tenants}
    pg_file = (out / "pg-connections.ndjson").open("a", buffering=1, encoding="utf-8")
    cgroup_file = (out / "cgroup-2s.ndjson").open("a", buffering=1, encoding="utf-8")
    wall0 = time.monotonic()
    next_host = wall0
    next_cgroup = wall0
    latest_cgroup: dict[str, dict[str, object]] = {}
    try:
        while running:
            stamp = now()
            current = time.monotonic()
            if current >= next_cgroup:
                latest_cgroup = cgroup_sample(layout)
                cgroup_file.write(json.dumps({"t": stamp, "monotonic_s": current,
                                              "end_utc": now(), "end_monotonic_s": time.monotonic(),
                                              "cgroup": latest_cgroup}) + "\n")
                next_cgroup += 2.0
            try:
                with open("/proc/loadavg", encoding="utf-8") as src:
                    load1 = float(src.read().split()[0])
                host_file.write(json.dumps({"t": stamp, "mem": meminfo(), "vm": vmcounters(), "load1": load1,
                                            "cgroup": latest_cgroup}) + "\n")
            except OSError:
                host_file.write(json.dumps({"t": stamp, "mem": None, "cgroup": latest_cgroup}) + "\n")
            for tid, port, container in tenants:
                status, hist, calls = tenant_sample(port)
                files[tid].write(json.dumps({"t": stamp, "status": status, "hist": hist,
                                             "cgroup": latest_cgroup.get(container), "calls": calls,
                                             "scrape_end": now()}) + "\n")
            sockets = socket_count(pg_pid) if pg_pid is not None else None
            pg_file.write(json.dumps({"t": stamp, "gamestate_socket_established": sockets}) + "\n")
            next_host += 1.0
            delay = next_host - time.monotonic()
            if delay > 0:
                time.sleep(delay)
            else:
                next_host = time.monotonic()
    finally:
        host_file.close()
        pg_file.close()
        cgroup_file.close()
        for handle in files.values():
            handle.close()
        cpu = os.times()
        (out / "sampler-cpu-process.txt").write_text(
            json.dumps({"user_seconds": cpu.user, "system_seconds": cpu.system,
                        "cpu_seconds": cpu.user + cpu.system, "wall_seconds": time.monotonic() - wall0,
                        "percent_of_2vCPU": (cpu.user + cpu.system) / max(time.monotonic() - wall0, 0.001) / 2 * 100}) + "\n",
            encoding="utf-8")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
