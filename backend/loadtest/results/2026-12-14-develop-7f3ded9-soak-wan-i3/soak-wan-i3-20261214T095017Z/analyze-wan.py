#!/usr/bin/env python3
"""Soak I3-WAN (#473, G3): generator-side and cross-side series for one run, on top of the
server trace summary that `backend/docs/measurements/2026-12-09-soak-i3/analyze.py` prints.

Reads the run's raw results (committed `generator/` and `server/`) and the three snapshot
delivery trace CSVs (not committed, 100 MB). Prints a text report and writes a JSON summary.
Standard library only.

Usage (run from backend/; the trace CSVs are not committed, see the record section 4):
  analyze-wan.py --trace <dir with trace.csv, trace.csv.delivery.csv, trace.csv.kcp.csv>
                 --run <run dir with generator/ and server/> --out <summary.json>
                 [--bucket-s 300] [--gap-ms 150]

Clock rules: server trace times are microseconds on the server's monotonic clock since
process start. They are placed on UTC by the server's 1 Hz /status log (tick -> UTC) and the
trace's `gather_us` per world tick; the error is a few tens of ms, so events are matched to
the generator probes with a +-2 s window, never closer. The generator's `typeperf` stamps are
local time (UTC+7) and are converted. No one-way latency is derived anywhere.
"""
import argparse
import bisect
import csv
import datetime as dt
import gzip
import json
import os
import statistics
import sys
from collections import defaultdict

UTC = dt.timezone.utc


def pct(values, p):
    if not values:
        return None
    s = sorted(values)
    k = (len(s) - 1) * p / 100.0
    lo = int(k)
    hi = min(lo + 1, len(s) - 1)
    return s[lo] + (s[hi] - s[lo]) * (k - lo)


def dist(values, nd=3):
    if not values:
        return {"count": 0}
    return {"count": len(values), "mean": round(sum(values) / len(values), nd),
            "p50": round(pct(values, 50), nd), "p99": round(pct(values, 99), nd),
            "max": round(max(values), nd), "min": round(min(values), nd)}


def iso(s):
    return dt.datetime.strptime(s, "%Y-%m-%dT%H:%M:%S.%fZ").replace(tzinfo=UTC).timestamp()


def iso_s(s):
    return dt.datetime.strptime(s, "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=UTC).timestamp()


def hhmmss(ts):
    return dt.datetime.fromtimestamp(ts, UTC).strftime("%H:%M:%S.%f")[:-3]


def read_csv(path):
    with open(path, newline="") as f:
        return list(csv.DictReader(f))


def opener(path):
    return gzip.open(path, "rt") if path.endswith(".gz") else open(path)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--trace", required=True)
    ap.add_argument("--run", required=True)
    ap.add_argument("--out")
    ap.add_argument("--bucket-s", type=float, default=300.0)
    ap.add_argument("--gap-ms", type=float, default=150.0)
    a = ap.parse_args()
    gen = os.path.join(a.run, "generator")
    srv = os.path.join(a.run, "server")
    out = {}
    lines = []

    def say(s=""):
        lines.append(s)

    # ------------------------------------------------------------------ run window (UTC)
    gen_start = iso(open(os.path.join(gen, "generator-start-utc.txt")).read().strip())
    gen_end = iso(open(os.path.join(gen, "generator-end-utc.txt")).read().strip())
    # Measured window = after the 30 s warmup, for 3600 s, as the loadtest does; the ramp takes 4.5 s.
    meas_start = gen_start + 4.5 + 30.0
    meas_end = gen_end
    out["window_utc"] = {"generator_start": hhmmss(gen_start), "generator_end": hhmmss(gen_end)}

    # ------------------------------------------------------------------ trace -> UTC anchor
    deliv = read_csv(os.path.join(a.trace, "trace.csv.delivery.csv"))
    trace = read_csv(os.path.join(a.trace, "trace.csv"))
    kcp = read_csv(os.path.join(a.trace, "trace.csv.kcp.csv"))

    gather_by_tick = {}
    for r in trace:
        gather_by_tick.setdefault(int(r["world_tick"]), int(r["gather_us"]))
    ticks = sorted(gather_by_tick)
    status = []
    with opener(os.path.join(srv, "status-1hz.ndjson.gz")) as f:
        for ln in f:
            ln = ln.strip()
            if ln:
                status.append(json.loads(ln))
    offs = []
    for s in status:
        tk = s["tick"]
        i = bisect.bisect_left(ticks, tk)
        if 0 < i < len(ticks):
            t0k, t1k = ticks[i - 1], ticks[i]
            if t1k - t0k <= 8 and t1k != t0k:
                g = gather_by_tick[t0k] + (gather_by_tick[t1k] - gather_by_tick[t0k]) * (tk - t0k) / (t1k - t0k)
                offs.append(iso(s["t"]) - g / 1e6)
    off = statistics.median(offs)
    out["anchor"] = {"status_samples_used": len(offs), "offset_spread_ms": round((max(offs) - min(offs)) * 1000, 1),
                     "offset_p05_p95_ms": round((pct(offs, 95) - pct(offs, 5)) * 1000, 1)}

    def utc(us):
        return us / 1e6 + off

    # ------------------------------------------------------------------ delivery rows
    by_conn = defaultdict(list)
    for r in deliv:
        by_conn[r["conn_id"]].append(r)
    user_of = {c: rows[0]["user_id"] for c, rows in by_conn.items()}
    bot_conns = sorted(c for c, u in user_of.items() if u.startswith("lt-"))
    other_conns = sorted(c for c in by_conn if c not in bot_conns)
    out["connections"] = {"bots": len(bot_conns),
                          "other": {c: {"user_id": user_of[c], "rows": len(by_conn[c]),
                                        "first_utc": hhmmss(utc(min(int(r["handed_us"]) for r in by_conn[c]))),
                                        "last_utc": hhmmss(utc(max(int(r["handed_us"]) for r in by_conn[c])))}
                                    for c in other_conns}}

    # Live rows of a bot: up to and including its last acked frame (the tail is the departed bot).
    live = {}
    last_acked_us = {}
    tail_out = defaultdict(int)
    tail_rows = defaultdict(int)
    evicted_before_last_acked = 0
    for c in bot_conns:
        rows = sorted(by_conn[c], key=lambda r: int(r["world_tick"]))
        la = max(i for i, r in enumerate(rows) if r["outcome"] == "acked")
        live[c] = rows[: la + 1]
        last_acked_us[c] = max(int(r["acked_us"]) for r in rows if r["outcome"] == "acked")
        for r in rows[la + 1:]:
            tail_out[r["outcome"]] += 1
            tail_rows[c] += 1
        for r in rows[: la + 1]:
            if r["outcome"] != "acked":
                evicted_before_last_acked += 1
    out["tail_after_last_acked"] = {"rows_by_outcome": dict(tail_out), "rows_by_conn": dict(tail_rows),
                                    "non_acked_rows_before_last_acked": evicted_before_last_acked,
                                    "last_acked_utc": {c: hhmmss(utc(last_acked_us[c])) for c in bot_conns}}

    # Server-side series over live bot rows.
    hand_iv, hold, ackd, ack_iv = [], [], [], []
    ev = []
    b_hand, b_ack, b_ackiv = defaultdict(list), defaultdict(list), defaultdict(list)
    bsz = a.bucket_s
    t_run0 = min(int(r["handed_us"]) for c in bot_conns for r in live[c])
    t_run0_utc = utc(t_run0)

    def bk(utc_s):
        return int((utc_s - t_run0_utc) // bsz)

    for c in bot_conns:
        rows = live[c]
        run_max = None
        prev = None
        for i, r in enumerate(rows):
            h, fs, ak = int(r["handed_us"]), int(r["first_sent_us"]), int(r["acked_us"])
            hold.append((fs - h) / 1000.0)
            ad = (ak - fs) / 1000.0
            ackd.append(ad)
            b_ack[bk(utc(h))].append(ad)
            if prev is not None:
                hv = (h - int(prev["handed_us"])) / 1000.0
                hand_iv.append(hv)
                b_hand[bk(utc(h))].append(hv)
            # in-order delivery proxy: a frame cannot be delivered before every earlier frame
            new_max = ak if run_max is None else max(run_max, ak)
            if run_max is not None:
                civ = (new_max - run_max) / 1000.0
                ack_iv.append(civ)
                b_ackiv[bk(utc(h))].append(civ)
                if civ >= 100.0:
                    p = rows[i - 1]
                    ev.append({
                        "conn_id": c, "t_utc": hhmmss(utc(ak)), "t_ts": utc(ak), "ack_interval_ms": round(civ, 1),
                        "handed_interval_ms": round((h - int(p["handed_us"])) / 1000.0, 2),
                        "queue_gather_to_write_end_ms": None,
                        "hold_ms": round((fs - h) / 1000.0, 2),
                        "ack_delay_ms": round(ad, 1),
                        "retx_between_hand_and_ack": (int(r["retrans_fast_at_ack"]) - int(r["retrans_fast_at_hand"]))
                        + (int(r["retrans_timeout_at_ack"]) - int(r["retrans_timeout_at_hand"])),
                        "world_tick": int(r["world_tick"]),
                    })
            run_max = new_max
            prev = r
    out["server_series"] = {
        "handed_interval_ms": dist(hand_iv), "kcp_hold_ms": dist(hold), "ack_delay_ms": dist(ackd),
        "ack_interval_inorder_ms": dist(ack_iv),
        "note": "live bot rows only (up to each bot's last acked frame); ack_interval = growth of the running max of acked_us, "
                "a proxy for the in-order delivery gap the bot sees (no per-interval series exists in the loadtest)"}
    thr = {}
    for t in (100, 150, 200, 250):
        thr[str(t)] = {"ack_interval_events": sum(1 for v in ack_iv if v > t), "handed_interval_events": sum(1 for v in hand_iv if v > t)}
    out["events_over_threshold_ms"] = thr

    # ------------------------------------------------------------------ KCP 1 Hz samples
    kcp_rows = defaultdict(list)
    for r in kcp:
        if r["conn_id"] in bot_conns and int(r["sample_us"]) <= last_acked_us[r["conn_id"]]:
            kcp_rows[r["conn_id"]].append(r)
    retx_by_bucket = defaultdict(int)
    srtt_b = defaultdict(list)
    srtt_all = []
    rto_b = defaultdict(list)
    unacked_b = defaultdict(list)
    final_retx = {}
    for c, rows in kcp_rows.items():
        rows.sort(key=lambda r: int(r["sample_us"]))
        prev_t = 0
        for r in rows:
            t = utc(int(r["sample_us"]))
            b = bk(t)
            cur = int(r["retrans_timeout_total"]) + int(r["retrans_fast_total"])
            retx_by_bucket[b] += cur - prev_t
            prev_t = cur
            srtt_b[b].append(float(r["srtt_ms"]))
            srtt_all.append(float(r["srtt_ms"]))
            rto_b[b].append(int(r["rto_ms"]))
            unacked_b[b].append(int(r["unacked"]))
        final_retx[c] = (int(rows[-1]["retrans_fast_total"]), int(rows[-1]["retrans_timeout_total"]))
    out["server_kcp"] = {
        "retrans_fast_total_to_last_acked": sum(v[0] for v in final_retx.values()),
        "retrans_timeout_total_to_last_acked": sum(v[1] for v in final_retx.values()),
        "per_conn_timeout_retx": {c: v[1] for c, v in sorted(final_retx.items(), key=lambda kv: int(kv[0]))},
        "srtt_ms": dist(srtt_all, 1)}

    # ------------------------------------------------------------------ generator series
    def to_utc_typeperf(s):
        return dt.datetime.strptime(s, "%m/%d/%Y %H:%M:%S.%f").replace(tzinfo=dt.timezone(dt.timedelta(hours=7))).timestamp()

    cpu_t, cpu_total, cpu_lt = [], [], []
    with open(os.path.join(gen, "typeperf.csv"), newline="") as f:
        rd = csv.reader(f)
        next(rd)
        for row in rd:
            if len(row) < 3 or not row[1].strip() or not row[2].strip():
                continue
            try:
                t = to_utc_typeperf(row[0])
                cpu_total.append(float(row[1]))
                cpu_lt.append(float(row[2]))
                cpu_t.append(t)
            except ValueError:
                continue
    rtt_t, rtt_v, rtt_exit = [], [], []
    for ln in open(os.path.join(gen, "tcp-rtt.log")):
        p = ln.split()
        if len(p) == 3:
            rtt_t.append(iso(p[0]))
            rtt_v.append(float(p[1]) * 1000.0)
            rtt_exit.append(int(p[2]))
    ping_t, ping_v, ping_timeouts = [], [], []
    for ln in open(os.path.join(gen, "lan-ping.log")):
        p = ln.split()
        if len(p) < 2:
            continue
        t = iso(p[0])
        if p[1].startswith("time="):
            ping_t.append(t)
            ping_v.append(float(p[1][5:].rstrip("ms")))
        else:
            ping_timeouts.append(t)

    def win(ts, vs, t0, t1):
        i, j = bisect.bisect_left(ts, t0), bisect.bisect_right(ts, t1)
        return vs[i:j]

    # measured-window slices
    cpu_w = [(t, c, l) for t, c, l in zip(cpu_t, cpu_total, cpu_lt) if meas_start <= t <= meas_end]
    rtt_ok = [(t, v) for t, v, e in zip(rtt_t, rtt_v, rtt_exit) if v > 0 and meas_start <= t <= meas_end]
    out["generator_cpu"] = {
        "samples": len(cpu_w),
        "loadtest_pct_of_one_core": dist([l for _, _, l in cpu_w], 2),
        "workstation_total_pct_of_20_logical": dist([c for _, c, _ in cpu_w], 2),
        "loadtest_samples_over_50_pct_of_one_core": sum(1 for _, _, l in cpu_w if l > 50),
        "workstation_total_samples_over_50": sum(1 for _, c, _ in cpu_w if c > 50)}
    out["tcp_rtt_probe"] = {
        "attempts_in_window": sum(1 for t in rtt_t if meas_start <= t <= meas_end),
        "ok_connect_times_ms": dist([v for _, v in rtt_ok], 1),
        "exit_codes": {str(k): rtt_exit.count(k) for k in sorted(set(rtt_exit))},
        "no_connect_events_utc": [hhmmss(t) for t, v in zip(rtt_t, rtt_v) if v == 0 and meas_start <= t <= meas_end],
        "note": "curl exit 35 = TLS handshake refused for the bare IP; time_connect (TCP connect time) is still valid and is used. Exit 28 = timed out, no connect time"}
    out["lan_ping_probe"] = {
        "ok_ms": dist(ping_v, 1), "timeouts": len(ping_timeouts),
        "over_10ms": sum(1 for v in ping_v if v > 10), "over_50ms": sum(1 for v in ping_v if v > 50)}

    # first / last 15 minutes drift on the path probe and on srtt
    def edge_split(ts, vs, label):
        f = win(ts, vs, meas_start, meas_start + 900)
        l = win(ts, vs, meas_end - 900, meas_end)
        return {label + "_first15": dist(f, 1), label + "_last15": dist(l, 1)}
    out["drift"] = {}
    out["drift"].update(edge_split([t for t, _ in rtt_ok], [v for _, v in rtt_ok], "tcp_connect_ms"))
    srtt_ts = []
    srtt_vs = []
    for c, rows in kcp_rows.items():
        for r in rows:
            srtt_ts.append(utc(int(r["sample_us"])))
            srtt_vs.append(float(r["srtt_ms"]))
    order = sorted(range(len(srtt_ts)), key=lambda i: srtt_ts[i])
    s_ts = [srtt_ts[i] for i in order]
    s_vs = [srtt_vs[i] for i in order]
    out["drift"].update(edge_split(s_ts, s_vs, "server_srtt_ms"))
    ak_t, ak_v = [], []
    for c in bot_conns:
        for r in live[c]:
            ak_t.append(utc(int(r["acked_us"])))
            ak_v.append((int(r["acked_us"]) - int(r["first_sent_us"])) / 1000.0)
    o2 = sorted(range(len(ak_t)), key=lambda i: ak_t[i])
    out["drift"].update(edge_split([ak_t[i] for i in o2], [ak_v[i] for i in o2], "ack_delay_ms"))
    out["drift"].update({"loadtest_cpu_first15": dist([l for t, _, l in cpu_w if t < meas_start + 900], 2),
                         "loadtest_cpu_last15": dist([l for t, _, l in cpu_w if t > meas_end - 900], 2)})

    # ------------------------------------------------------------------ server host series
    vm = []
    with open(os.path.join(srv, "server-vmstat.log")) as f:
        for ln in f:
            p = ln.split()
            if len(p) >= 19 and p[0].isdigit():
                try:
                    t = dt.datetime.strptime(p[-2] + " " + p[-1], "%Y-%m-%d %H:%M:%S").replace(tzinfo=UTC).timestamp()
                except ValueError:
                    continue
                us, sy, idl, wa, st = (int(p[12]), int(p[13]), int(p[14]), int(p[15]), int(p[16]))
                vm.append((t, us, sy, idl, wa, st))
    vm_w = [v for v in vm if meas_start <= v[0] <= meas_end]
    out["server_host_vmstat"] = {
        "samples": len(vm_w), "us+sy_pct": dist([v[1] + v[2] for v in vm_w], 1),
        "idle_pct": dist([v[3] for v in vm_w], 1), "steal_pct": dist([v[5] for v in vm_w], 1),
        "steal_nonzero_samples": sum(1 for v in vm_w if v[5] > 0), "iowait_max": max(v[4] for v in vm_w)}

    st_rows = []
    cur = None
    for ln in open(os.path.join(srv, "server-stats.log")):
        ln = ln.rstrip("\n")
        if ln.startswith("cpustat"):
            kv = ln.split()
            d = {kv[i]: int(kv[i + 1]) for i in range(1, len(kv) - 1, 2)}
            if cur is not None:
                cur.update(d)
        elif ln.startswith("load"):
            if cur is not None:
                cur["load1"] = float(ln.split()[1])
                st_rows.append(cur)
                cur = None
        else:
            p = ln.split()
            if len(p) >= 4 and p[1].endswith("%"):
                cur = {"t": iso_s(p[0]), "docker_cpu_pct": float(p[1][:-1]), "mem_mib": float(p[2].replace("MiB", ""))}
    sw = [r for r in st_rows if meas_start <= r["t"] <= meas_end and "usage_usec" in r]
    cg = []
    for x, y in zip(sw, sw[1:]):
        cg.append((y["usage_usec"] - x["usage_usec"]) / ((y["t"] - x["t"]) * 1e6) * 100.0)
    out["server_container"] = {
        "samples_5s": len(sw), "docker_stats_cpu_pct_of_1vcpu": dist([r["docker_cpu_pct"] for r in sw], 2),
        "cgroup_usage_cpu_pct": dist(cg, 2),
        "cfs_periods_in_window": sw[-1]["nr_periods"] - sw[0]["nr_periods"],
        "cfs_throttled_in_window": sw[-1]["nr_throttled"] - sw[0]["nr_throttled"],
        "mem_mib_first_last_max": [sw[0]["mem_mib"], sw[-1]["mem_mib"], max(r["mem_mib"] for r in sw)],
        "load1_max": max(r["load1"] for r in sw)}

    # status 1 Hz
    sw_status = [s for s in status if meas_start <= iso(s["t"]) <= meas_end]
    out["server_status_1hz"] = {
        "samples": len(sw_status),
        "max_update_gap_ms_max": max(s["max_update_gap_ms"] for s in sw_status),
        "send_queue_depth_max": max(s["send_queue_depth_max"] for s in sw_status),
        "send_dropped_oldest_max": max(s["send_dropped_oldest"] for s in sw_status),
        "trace_dropped_last": status[-1]["trace_dropped"], "delivery_dropped_last": status[-1]["delivery_dropped"],
        "hz_min": round(min(s["hz"] for s in sw_status), 3),
        "intervals_between_samples_s_max": round(max(iso(y["t"]) - iso(x["t"]) for x, y in zip(sw_status, sw_status[1:])), 3)}

    # /metrics every 60 s: retransmit total, dropped datagrams, receive busy, rto max
    series = []
    cur_t = None
    cur_m = {}
    with opener(os.path.join(srv, "metrics-60s.txt.gz")) as f:
        for ln in f:
            if ln.startswith("# t="):
                if cur_t is not None:
                    series.append((cur_t, cur_m))
                cur_t = iso(ln[4:].strip())
                cur_m = {}
            elif ln.startswith("gameserver_kcp_segments_retransmitted_total"):
                cur_m["retx"] = float(ln.split()[-1])
            elif ln.startswith("gameserver_kcp_receive_busy_seconds_total"):
                cur_m["busy"] = float(ln.split()[-1])
            elif ln.startswith("gameserver_kcp_rto_max_ms"):
                cur_m["rto_max"] = float(ln.split()[-1])
            elif ln.startswith("gameserver_kcp_datagrams_dropped_total"):
                cur_m["dropped"] = cur_m.get("dropped", 0.0) + float(ln.split()[-1])
    if cur_t is not None:
        series.append((cur_t, cur_m))
    pre_end = [s for s in series if s[0] < gen_end]
    out["server_metrics_60s"] = {
        "samples": len(series), "last_sample_before_generator_end_utc": hhmmss(pre_end[-1][0]),
        "retransmitted_total_at_that_sample": pre_end[-1][1].get("retx"),
        "datagrams_dropped_total_at_that_sample": pre_end[-1][1].get("dropped"),
        "datagrams_dropped_first_seen_in_sample_utc": next((hhmmss(x[0]) for x in series if x[1].get("dropped", 0) > 0), None),
        "retransmitted_total_first_nonzero_sample_utc": next((hhmmss(x[0]) for x in series if x[1].get("retx", 0) > 0), None),
        "rto_max_ms_max_over_samples": max(s[1].get("rto_max", 0) for s in pre_end),
        "receive_busy_seconds_per_s_overall": round(pre_end[-1][1]["busy"] / (pre_end[-1][0] - pre_end[0][0] + 60), 5)
        if pre_end else None}

    # ------------------------------------------------------------------ 5-minute buckets
    def bucket_of_ts(t):
        return int((t - t0_b) // bsz)

    t0_b = t_run0_utc
    bk_rows = []
    all_b = sorted(set(b_hand) | set(b_ack) | set(srtt_b))
    for b in all_b:
        lo, hi = t0_b + b * bsz, t0_b + (b + 1) * bsz
        rv = [v for t, v in rtt_ok if lo <= t < hi]
        pv = win(ping_t, ping_v, lo, hi)
        pt = sum(1 for t in ping_timeouts if lo <= t < hi)
        cw = [(c, l) for t, c, l in zip(cpu_t, cpu_total, cpu_lt) if lo <= t < hi]
        vwb = [v for v in vm if lo <= v[0] < hi]
        sb = [x for x in sw_status if lo <= iso(x["t"]) < hi]
        bk_rows.append({
            "start_s": b * bsz, "handed_p50": dist(b_hand[b])["p50"] if b_hand[b] else None,
            "handed_p99": dist(b_hand[b])["p99"] if b_hand[b] else None,
            "handed_max": dist(b_hand[b])["max"] if b_hand[b] else None,
            "ack_delay_p50": dist(b_ack[b])["p50"] if b_ack[b] else None,
            "ack_delay_p99": dist(b_ack[b])["p99"] if b_ack[b] else None,
            "ack_delay_max": dist(b_ack[b])["max"] if b_ack[b] else None,
            "ack_interval_p50": dist(b_ackiv[b])["p50"] if b_ackiv[b] else None,
            "ack_interval_p99": dist(b_ackiv[b])["p99"] if b_ackiv[b] else None,
            "ack_interval_max": dist(b_ackiv[b])["max"] if b_ackiv[b] else None,
            "srtt_mean": dist(srtt_b[b], 1)["mean"] if srtt_b[b] else None,
            "srtt_max": dist(srtt_b[b], 1)["max"] if srtt_b[b] else None,
            "retx_timeout_in_bucket": retx_by_bucket[b],
            "tcp_connect_p50": round(pct(rv, 50), 1) if rv else None,
            "tcp_connect_p99": round(pct(rv, 99), 1) if rv else None,
            "tcp_connect_max": round(max(rv), 1) if rv else None,
            "lan_ping_max": max(pv) if pv else None, "lan_ping_timeouts": pt,
            "ws_cpu_mean": round(sum(c for c, _ in cw) / len(cw), 1) if cw else None,
            "ws_cpu_max": round(max(c for c, _ in cw), 1) if cw else None,
            "loadtest_cpu_mean": round(sum(l for _, l in cw) / len(cw), 2) if cw else None,
            "loadtest_cpu_max": round(max(l for _, l in cw), 2) if cw else None,
            "host_steal_max": max((v[5] for v in vwb), default=None),
            "host_us_sy_max": max((v[1] + v[2] for v in vwb), default=None),
            "status_max_update_gap_ms": max((x["max_update_gap_ms"] for x in sb), default=None)})
    out["buckets"] = bk_rows

    # ------------------------------------------------------------------ events and pattern table
    ev.sort(key=lambda e: e["t_ts"])
    evs = [e for e in ev if e["ack_interval_ms"] >= a.gap_ms]
    # queueing for the frame: from trace.csv
    q = {(r["conn_id"], int(r["world_tick"])): (int(r["write_end_us"]) - int(r["gather_us"])) / 1000.0 for r in trace if r["conn_id"] in bot_conns}
    ct_ts = rtt_t
    for e in evs:
        e["queue_gather_to_write_end_ms"] = round(q.get((e["conn_id"], e["world_tick"]), float("nan")), 2)
    rtt_med = statistics.median([v for _, v in rtt_ok])
    ws_med = statistics.median([c for _, c, _ in cpu_w])
    for e in evs:
        t = e["t_ts"]
        near_conns = {x["conn_id"] for x in ev if abs(x["t_ts"] - t) <= 2.0 and x["ack_interval_ms"] >= 100.0}
        e["conns_with_100ms_ack_gap_within_2s"] = len(near_conns)
        rv = [v for tt, v, ex in zip(rtt_t, rtt_v, rtt_exit) if abs(tt - t) <= 2.0]
        e["tcp_connect_ms_within_2s_max"] = round(max(rv), 1) if rv else None
        e["tcp_connect_probe_no_connect_within_2s"] = any(v == 0 for v in rv)
        pv = [v for tt, v in zip(ping_t, ping_v) if abs(tt - t) <= 2.0]
        e["lan_ping_ms_within_2s_max"] = max(pv) if pv else None
        e["lan_ping_timeout_within_2s"] = any(abs(tt - t) <= 2.0 for tt in ping_timeouts)
        cv = [(c, l) for tt, c, l in zip(cpu_t, cpu_total, cpu_lt) if abs(tt - t) <= 2.0]
        e["ws_cpu_within_2s_max"] = round(max(c for c, _ in cv), 1) if cv else None
        e["loadtest_cpu_within_2s_max"] = round(max(l for _, l in cv), 2) if cv else None
        ks = [r for r in kcp_rows.get(e["conn_id"], []) if abs(utc(int(r["sample_us"])) - t) <= 2.0]
        e["server_srtt_ms_within_2s"] = max((float(r["srtt_ms"]) for r in ks), default=None)
        e["server_retx_timeout_total_delta_within_2s"] = (
            int(ks[-1]["retrans_timeout_total"]) - int(ks[0]["retrans_timeout_total"])) if len(ks) >= 2 else None
    out["gap_events_ack_interval_ge_ms"] = a.gap_ms
    out["gap_events"] = [{k: v for k, v in e.items() if k != "t_ts"} for e in evs]
    out["gap_events_count"] = len(evs)
    out["ack_delay_max_events"] = []
    top = sorted(ev, key=lambda e: -e["ack_delay_ms"])[:10]
    for e in top:
        out["ack_delay_max_events"].append({k: v for k, v in e.items() if k != "t_ts"})

    # ---- incidents: cluster every ack-interval event >= 100 ms (all connections) by 2 s of quiet
    hv_t, hv_v = [], []
    for c in bot_conns:
        rows = live[c]
        for i in range(1, len(rows)):
            hv_t.append(utc(int(rows[i]["handed_us"])))
            hv_v.append((int(rows[i]["handed_us"]) - int(rows[i - 1]["handed_us"])) / 1000.0)
    ho = sorted(range(len(hv_t)), key=lambda i: hv_t[i])
    hv_t = [hv_t[i] for i in ho]
    hv_v = [hv_v[i] for i in ho]
    q_t = {}
    inc = []
    for e in ev:
        if inc and e["t_ts"] - inc[-1]["end"] <= 2.0:
            inc[-1]["events"].append(e)
            inc[-1]["end"] = e["t_ts"]
        else:
            inc.append({"start": e["t_ts"], "end": e["t_ts"], "events": [e]})
    incidents = []
    for n in inc:
        lo, hi = n["start"] - 2.0, n["end"] + 2.0
        es = n["events"]
        pv = win(ping_t, ping_v, lo, hi)
        rv = [v for tt, v in zip(rtt_t, rtt_v) if lo <= tt <= hi]
        cv = [(c, l) for tt, c, l in zip(cpu_t, cpu_total, cpu_lt) if lo <= tt <= hi]
        hvw = win(hv_t, hv_v, lo, hi)
        stw = [x for x in status if lo <= iso(x["t"]) <= hi]
        incidents.append({
            "start_utc": hhmmss(n["start"]), "end_utc": hhmmss(n["end"]), "duration_s": round(n["end"] - n["start"], 2),
            "events_ge_100ms": len(es), "conns": len({x["conn_id"] for x in es}),
            "max_ack_interval_ms": max(x["ack_interval_ms"] for x in es),
            "max_ack_delay_ms": max(x["ack_delay_ms"] for x in es),
            "max_retx_between_hand_and_ack": max(x["retx_between_hand_and_ack"] for x in es),
            "server_handed_interval_max_ms_in_window": round(max(hvw), 1) if hvw else None,
            "lan_ping_max_ms": max(pv) if pv else None,
            "tcp_connect_max_ms": round(max(rv), 1) if rv else None,
            "tcp_no_connect": any(v == 0 for v in rv),
            "workstation_cpu_max_pct": round(max(c for c, _ in cv), 1) if cv else None,
            "loadtest_cpu_max_pct": round(max(l for _, l in cv), 2) if cv else None,
            "server_status_max_update_gap_ms": max((x["max_update_gap_ms"] for x in stw), default=None)})
    out["incidents_ack_interval_ge_100ms"] = incidents
    # base rates: how often a random 4 s window of the measured span holds a LAN ping >= 10 ms / TCP connect >= 200 ms
    lan_hi = [t for t, v in zip(ping_t, ping_v) if v >= 10.0]
    tcp_hi = [t for t, v in zip(rtt_t, rtt_v) if v >= 200.0]
    nwin = int(meas_end - meas_start - 4)
    def base(ts):
        h = 0
        for k in range(nwin):
            lo = meas_start + k
            i = bisect.bisect_left(ts, lo)
            if i < len(ts) and ts[i] <= lo + 4.0:
                h += 1
        return round(h / nwin, 4)
    out["incident_coincidence"] = {
        "incidents": len(incidents),
        "incidents_max_interval_ge_150ms": sum(1 for n in incidents if n["max_ack_interval_ms"] >= 150),
        "incidents_with_lan_ping_ge_10ms": sum(1 for n in incidents if (n["lan_ping_max_ms"] or 0) >= 10),
        "incidents_with_tcp_connect_ge_200ms": sum(1 for n in incidents if (n["tcp_connect_max_ms"] or 0) >= 200),
        "incidents_with_workstation_cpu_ge_50pct": sum(1 for n in incidents if (n["workstation_cpu_max_pct"] or 0) >= 50),
        "incidents_all_10_conns": sum(1 for n in incidents if n["conns"] == 10),
        "base_rate_4s_window_holds_lan_ping_ge_10ms": base(lan_hi),
        "base_rate_4s_window_holds_tcp_connect_ge_200ms": base(tcp_hi),
        "lan_ping_ge_10ms_samples": len(lan_hi), "tcp_connect_ge_200ms_samples": len(tcp_hi),
        "top_lan_ping_ms": sorted(ping_v, reverse=True)[:8],
        "top_tcp_connect_ms": sorted((round(v, 1) for _, v in rtt_ok), reverse=True)[:8],
        "top_lan_ping_utc": [hhmmss(t) for v, t in sorted(zip(ping_v, ping_t), reverse=True)[:8]],
        "top_tcp_connect_utc": [hhmmss(t) for v, t in sorted(((v, t) for t, v in rtt_ok), reverse=True)[:8]]}

    # ---- per-connection srtt plateaus (srtt >= 160 ms for >= 5 samples, merged across < 30 s of quiet)
    plateaus = {}
    for c, rows in kcp_rows.items():
        cur = None
        eps = []
        for r in rows:
            t = utc(int(r["sample_us"]))
            sv = float(r["srtt_ms"])
            if sv >= 160.0:
                if cur is None:
                    cur = {"start": t, "end": t, "max": sv, "sum": sv, "n": 1}
                else:
                    cur["end"], cur["max"], cur["sum"], cur["n"] = t, max(cur["max"], sv), cur["sum"] + sv, cur["n"] + 1
            elif cur is not None and t - cur["end"] > 30.0:
                eps.append(cur)
                cur = None
        if cur is not None:
            eps.append(cur)
        eps = [{"start_utc": hhmmss(e["start"]), "end_utc": hhmmss(e["end"]), "minutes": round((e["end"] - e["start"]) / 60, 1),
                "srtt_max_ms": e["max"], "srtt_mean_ms": round(e["sum"] / e["n"], 1)} for e in eps if e["n"] >= 5]
        if eps:
            plateaus[c] = eps
    out["srtt_plateaus_ge_160ms"] = {"connections_with_a_plateau": len(plateaus), "of": len(kcp_rows), "episodes": plateaus}

    # ---- retransmit synchrony: how many connections show a timeout-retransmit increment in the same 1 Hz sweep
    sweep = defaultdict(set)
    sweep_n = defaultdict(int)
    for c, rows in kcp_rows.items():
        pv = 0
        for r in rows:
            cur_v = int(r["retrans_timeout_total"])
            if cur_v > pv:
                key = int(int(r["sample_us"]) // 1_000_000)
                sweep[key].add(c)
                sweep_n[key] += cur_v - pv
            pv = cur_v
    hist = defaultdict(int)
    for k, v in sweep.items():
        hist[len(v)] += 1
    seg_in_sync = sum(n for k, n in sweep_n.items() if len(sweep[k]) >= 8)
    out["retransmit_synchrony"] = {
        "sweeps_with_any_retx": len(sweep), "sweeps_by_number_of_connections_retransmitting": dict(sorted(hist.items())),
        "retx_segments_in_sweeps_with_8_or_more_connections": seg_in_sync,
        "retx_segments_total": sum(sweep_n.values())}
    win_first = (t0_b, t0_b + 900.0)
    win_last = (t0_b + 3635.0 - 900.0, t0_b + 3635.0)
    def retx_in(lo, hi):
        n = 0
        for c, rows in kcp_rows.items():
            pv = 0
            for r in rows:
                t = utc(int(r["sample_us"]))
                cur_v = int(r["retrans_timeout_total"])
                if lo <= t < hi:
                    n += cur_v - pv
                pv = cur_v
        return n
    out["retransmit_synchrony"]["timeout_retx_first15"] = retx_in(*win_first)
    out["retransmit_synchrony"]["timeout_retx_last15"] = retx_in(*win_last)

    # ---- server queueing: join ramp (first 10 s of the first bot frame) against steady state, bots only
    first_g = min(int(r["gather_us"]) for r in trace if r["conn_id"] in bot_conns)
    qr, qs = [], []
    for r in trace:
        if r["conn_id"] not in bot_conns:
            continue
        v = (int(r["write_end_us"]) - int(r["gather_us"])) / 1000.0
        (qr if int(r["gather_us"]) - first_g < 10_000_000 else qs).append(v)
    other_q = [(int(r["write_end_us"]) - int(r["gather_us"])) / 1000.0 for r in trace if r["conn_id"] in other_conns]
    out["server_queueing_split_ms"] = {"bots_first_10s": dist(qr, 2), "bots_steady": dist(qs, 2),
                                       "extra_connection_rows": dist(other_q, 2),
                                       "queue_depth_max_bots_steady": max(int(r["queue_depth"]) for r in trace
                                                                          if r["conn_id"] in bot_conns and int(r["gather_us"]) - first_g >= 10_000_000)}

    # Where do ack-delay spikes (> 200 ms) fall? (the RTT is ~140 ms, so one retransmit adds roughly one RTO)
    spikes = [(utc(int(r["acked_us"])), (int(r["acked_us"]) - int(r["first_sent_us"])) / 1000.0, c)
              for c in bot_conns for r in live[c] if (int(r["acked_us"]) - int(r["first_sent_us"])) / 1000.0 > 200.0]
    by_sec = defaultdict(set)
    for t, v, c in spikes:
        by_sec[int(t)].add(c)
    out["ack_delay_over_200ms"] = {"frames": len(spikes), "distinct_seconds": len(by_sec),
                                   "max_conns_in_one_second": max((len(v) for v in by_sec.values()), default=0),
                                   "first_utc": hhmmss(min(t for t, _, _ in spikes)) if spikes else None,
                                   "last_utc": hhmmss(max(t for t, _, _ in spikes)) if spikes else None}

    # ------------------------------------------------------------------ text report
    say("run window (UTC): generator %s -> %s; measured window %s -> %s" % (
        hhmmss(gen_start), hhmmss(gen_end), hhmmss(meas_start), hhmmss(meas_end)))
    say("trace -> UTC anchor: %d status samples, spread %.1f ms (p05-p95 %.1f ms)" % (
        len(offs), out["anchor"]["offset_spread_ms"], out["anchor"]["offset_p05_p95_ms"]))
    say("connections: bots %d; other: %s" % (len(bot_conns), json.dumps(out["connections"]["other"])))
    say("tail after last acked frame: %s; non-acked rows before last acked: %d" % (
        json.dumps(out["tail_after_last_acked"]["rows_by_outcome"]), evicted_before_last_acked))
    for k in ("handed_interval_ms", "kcp_hold_ms", "ack_delay_ms", "ack_interval_inorder_ms"):
        say("server %s (live bot rows): %s" % (k, json.dumps(out["server_series"][k])))
    say("events over threshold: %s" % json.dumps(out["events_over_threshold_ms"]))
    say("server kcp: %s" % json.dumps({k: v for k, v in out["server_kcp"].items() if k != "per_conn_timeout_retx"}))
    say("server kcp per-conn timeout retx: %s" % json.dumps(out["server_kcp"]["per_conn_timeout_retx"]))
    say("generator cpu: %s" % json.dumps(out["generator_cpu"]))
    say("tcp rtt probe: %s" % json.dumps(out["tcp_rtt_probe"]))
    say("lan ping probe: %s" % json.dumps(out["lan_ping_probe"]))
    say("drift: %s" % json.dumps(out["drift"], indent=1))
    say("server host vmstat: %s" % json.dumps(out["server_host_vmstat"]))
    say("server container: %s" % json.dumps(out["server_container"]))
    say("server status 1hz: %s" % json.dumps(out["server_status_1hz"]))
    say("server /metrics 60s: %s" % json.dumps(out["server_metrics_60s"]))
    say("srtt plateaus: %s" % json.dumps(out["srtt_plateaus_ge_160ms"]))
    say("retransmit synchrony: %s" % json.dumps(out["retransmit_synchrony"]))
    say("server queueing split: %s" % json.dumps(out["server_queueing_split_ms"]))
    say("ack delay > 200 ms: %s" % json.dumps(out["ack_delay_over_200ms"]))
    say("incident coincidence: %s" % json.dumps(out["incident_coincidence"], indent=1))
    say("incidents (ack-interval events >= 100 ms, clustered by 2 s of quiet): %d" % len(incidents))
    for n in incidents:
        say(json.dumps(n))
    say("")
    hdr = ["start_s", "handed_p50", "handed_p99", "handed_max", "ack_delay_p50", "ack_delay_p99", "ack_delay_max",
           "ack_interval_p50", "ack_interval_p99", "ack_interval_max",
           "srtt_mean", "srtt_max", "retx_timeout_in_bucket", "tcp_connect_p50", "tcp_connect_p99", "tcp_connect_max", "lan_ping_max",
           "lan_ping_timeouts", "ws_cpu_mean", "ws_cpu_max", "loadtest_cpu_mean", "loadtest_cpu_max", "host_steal_max", "host_us_sy_max",
           "status_max_update_gap_ms"]
    say("5-minute buckets (" + ", ".join(hdr) + ")")
    for r in bk_rows:
        say(" | ".join(str(r[h]) for h in hdr))
    say("")
    say("gap events (ack interval >= %.0f ms): %d" % (a.gap_ms, len(evs)))
    for e in out["gap_events"]:
        say(json.dumps(e))
    say("top 10 ack delays: ")
    for e in out["ack_delay_max_events"]:
        say(json.dumps(e))
    text = "\n".join(lines)
    print(text)
    if a.out:
        with open(a.out, "w") as f:
            json.dump(out, f, indent=1)
    return 0


if __name__ == "__main__":
    sys.exit(main())
