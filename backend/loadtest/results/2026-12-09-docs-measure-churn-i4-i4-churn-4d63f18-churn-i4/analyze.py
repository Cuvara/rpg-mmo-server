"""Summarise churn-i4 cell run directories. Usage: analyze.py <results dir> > summary.json"""
import json
import os
import re
import sys

MET = re.compile(r'^([a-zA-Z_:][a-zA-Z0-9_:]*)(\{[^}]*\})?\s+(\S+)$')


def metrics(path):
    out = {}
    if not os.path.exists(path):
        return out
    for line in open(path, encoding="utf-8", errors="replace"):
        if line.startswith("#"):
            continue
        m = MET.match(line.strip())
        if m:
            labels = m.group(2) or ""
            labels = re.sub(r'(game|map_id)="[^"]*",?', "", labels).replace("{,", "{").replace(",}", "}")
            if labels == "{}":
                labels = ""
            try:
                out[m.group(1) + labels] = float(m.group(3))
            except ValueError:
                pass
    return out


def diff(a, b, prefix):
    return {k: b.get(k, 0) - a.get(k, 0) for k in sorted(set(a) | set(b)) if k.startswith(prefix) and b.get(k, 0) - a.get(k, 0) != 0}


def ticks_above(a, b, le):
    tot = b.get("gameserver_tick_duration_seconds_count", 0) - a.get("gameserver_tick_duration_seconds_count", 0)
    key = None
    for k in b:
        if k.startswith("gameserver_tick_duration_seconds_bucket") and f'le="{le}' in k:
            key = k
    if key is None:
        return None
    under = b.get(key, 0) - a.get(key, 0)
    return int(tot - under)


def jload(p):
    try:
        return json.load(open(p, encoding="utf-8"))
    except Exception:
        return None


def readtxt(p):
    try:
        return open(p, encoding="utf-8").read().strip()
    except Exception:
        return None


def vmstat(p):
    idle, steal, n = 0, 0, 0
    if not os.path.exists(p):
        return None
    for line in open(p, encoding="utf-8"):
        f = line.split()
        if len(f) >= 17 and f[0].isdigit():
            idle += int(f[14]); steal += int(f[16]); n += 1
    return {"samples": n, "idle_mean": round(idle / n, 1) if n else None, "steal_mean": round(steal / n, 2) if n else None}


def cell(d):
    r = {"run_id": os.path.basename(d)}
    gb, ga = metrics(f"{d}/gs-metrics-before.txt"), metrics(f"{d}/gs-metrics-after.txt")
    wb, wa = metrics(f"{d}/gw-metrics-before.txt"), metrics(f"{d}/gw-metrics-after.txt")
    res = jload(f"{d}/result.json")
    if res:
        c, s, v = res.get("client", {}), res.get("server", {}), res.get("verdict", {})
        r["client"] = {k: c.get(k) for k in ("players_requested", "players_joined", "players_failed", "snapshots_received_ratio", "rx_bytes_per_sec_per_player")}
        for h in ("snapshot_interval", "ack_latency", "join_latency"):
            r["client"][h] = {k: c.get(h, {}).get(k) for k in ("count", "p50_ms", "p99_ms", "max_ms")}
        k = c.get("kcp", {})
        r["client"]["kcp"] = {x: k.get(x) for x in ("retrans_ratio", "loss_ratio", "retrans_segs", "fast_retrans_segs", "lost_segs", "out_segs")}
        r["server_scrape"] = {x: s.get(x) for x in ("tick_p50_sec", "tick_p99_sec", "tick_over_budget_ratio", "cpu_cores", "alloc_bytes_per_sec", "gc_gen2_window", "kcp_sessions_created_window", "kcp_sessions_closed_window", "players_online", "entities")}
        r["verdict"] = v
        r["config"] = {x: res.get("config", {}).get(x) for x in ("duration_sec", "players", "baseline_entities", "sim_critical_hz", "sim_world_hz")}
        if "churn" in res:
            r["churn"] = res["churn"]
        r["host"] = res.get("host")
    fp = jload(f"{d}/faultprobe.json")
    if fp:
        r["faultprobe"] = {"summary": fp.get("summary"), "baseline": fp.get("baseline"),
                           "cases": [{k: x.get(k) for k in ("name", "outcome", "verdict", "reason")} for x in fp.get("cases", fp.get("results", []))]}
    r["gs_diff"] = {p: diff(gb, ga, p) for p in ("gameserver_kcp_sessions_created_total", "gameserver_kcp_sessions_closed_total",
                                                 "gameserver_kcp_retransmits_total", "gameserver_kcp_segments_retransmitted_total",
                                                 "gameserver_kcp_datagrams_dropped_total", "gameserver_kcp_sessions_rejected_total",
                                                 "gameserver_tick_overruns_total", "gameserver_handshakes_rejected_total")}
    r["gs_gauges"] = {k: (gb.get(k), ga.get(k)) for k in ("gameserver_kcp_sessions", "gameserver_players_online", "gameserver_entities")}
    r["ticks_over_10ms"] = ticks_above(gb, ga, "0.01")
    r["ticks_over_25ms"] = ticks_above(gb, ga, "0.025")
    r["ticks_total"] = int(ga.get("gameserver_tick_duration_seconds_count", 0) - gb.get("gameserver_tick_duration_seconds_count", 0))
    r["gw_connections_active"] = (wb.get("gateway_connections_active"), wa.get("gateway_connections_active"))
    sb, sa = jload(f"{d}/status-before.json") or {}, jload(f"{d}/status-after.json") or {}
    r["status"] = {k: (sb.get(k), sa.get(k)) for k in ("players_online", "connections", "entities", "enemies_alive", "handshakes_pending", "sim_critical_hz", "sim_world_hz")}
    if sa:
        r["leaked_player_entities_after"] = sa.get("entities", 0) - sa.get("enemies_alive", 0) - sa.get("players_online", 0)
    r["redis_sessions"] = (readtxt(f"{d}/redis-sessions-before.txt"), readtxt(f"{d}/redis-sessions-after.txt"))
    r["gs_inspect"] = (readtxt(f"{d}/gs-inspect-before.txt"), readtxt(f"{d}/gs-inspect-after.txt"))
    r["vmstat"] = vmstat(f"{d}/vmstat.log")
    r["netem"] = {x: readtxt(f"{d}/netem-{x}.txt") for x in ("apply", "status-start", "status-end", "status-after-clear") if os.path.exists(f"{d}/netem-{x}.txt")}
    return r


root = sys.argv[1]
out = [cell(os.path.join(root, d)) for d in sorted(os.listdir(root)) if os.path.isdir(os.path.join(root, d)) and d.startswith("churn-i4-")]
json.dump(out, sys.stdout, indent=1)
