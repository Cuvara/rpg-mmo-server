#!/usr/bin/env python3
"""Soak I3 (#473): read the three snapshot delivery trace files of one run and print the
quantities of the record's section 3 (whole run, 5-minute buckets, first vs last 15 minutes,
and every gap event). Standard library only.

Usage: analyze.py <run dir> [--out summary.json] [--bucket-s 300] [--gap-ms 150]

Server times are microseconds on the server's monotonic clock since process start; only
intervals and offsets are compared, never absolute times (SNAPSHOT-DELIVERY-TRACE.md section 3).
"""
import argparse
import csv
import json
import os
import sys
from collections import defaultdict


def pct(values, p):
    if not values:
        return None
    s = sorted(values)
    k = (len(s) - 1) * p / 100.0
    lo = int(k)
    hi = min(lo + 1, len(s) - 1)
    return s[lo] + (s[hi] - s[lo]) * (k - lo)


def dist(values):
    if not values:
        return {"count": 0}
    return {
        "count": len(values),
        "mean": round(sum(values) / len(values), 3),
        "p50": round(pct(values, 50), 3),
        "p99": round(pct(values, 99), 3),
        "p999": round(pct(values, 99.9), 3),
        "max": round(max(values), 3),
    }


def read_csv(path):
    with open(path, newline="") as f:
        return list(csv.DictReader(f))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("run_dir")
    ap.add_argument("--out")
    ap.add_argument("--bucket-s", type=float, default=300.0)
    ap.add_argument("--gap-ms", type=float, default=150.0)
    ap.add_argument("--edge-s", type=float, default=900.0, help="first/last window for the drift split")
    a = ap.parse_args()

    d = a.run_dir
    trace = read_csv(os.path.join(d, "trace.csv"))
    deliv = read_csv(os.path.join(d, "trace.csv.delivery.csv"))
    kcp = read_csv(os.path.join(d, "trace.csv.kcp.csv"))

    # --- Run window: from the first handed frame to the last acked frame. ---
    t0 = min(int(r["handed_us"]) for r in deliv)
    acked = [r for r in deliv if r["outcome"] == "acked"]
    t_end = max(int(r["acked_us"]) for r in acked)
    span_s = (t_end - t0) / 1e6
    edge_us = a.edge_s * 1e6
    bucket_us = a.bucket_s * 1e6

    def bucket(t):
        return int((t - t0) // bucket_us)

    def edge(t):
        if t - t0 < edge_us:
            return "first"
        if t_end - t < edge_us:
            return "last"
        return None

    out = {"run_dir": os.path.basename(os.path.normpath(d)), "span_s": round(span_s, 1)}

    # --- Server queueing (trace.csv). ---
    q_total, q_enq, q_lane, q_write = [], [], [], []
    depth_max = 0
    dropped_oldest_max = 0
    for r in trace:
        g, e, ws, we = (int(r[k]) for k in ("gather_us", "enqueue_us", "write_start_us", "write_end_us"))
        q_total.append((we - g) / 1000.0)
        q_enq.append((e - g) / 1000.0)
        q_lane.append((ws - e) / 1000.0)
        q_write.append((we - ws) / 1000.0)
        depth_max = max(depth_max, int(r["queue_depth"]))
        dropped_oldest_max = max(dropped_oldest_max, int(r["dropped_oldest_total"]))
    out["server_queueing_ms"] = {
        "gather_to_write_end": dist(q_total),
        "gather_to_enqueue": dist(q_enq),
        "enqueue_to_write_start": dist(q_lane),
        "write_start_to_end": dist(q_write),
        "queue_depth_max": depth_max,
        "dropped_oldest_total_max": dropped_oldest_max,
    }

    # --- Delivery (delivery.csv). ---
    outcomes = defaultdict(int)
    for r in deliv:
        outcomes[r["outcome"]] += 1
    out["outcomes"] = dict(outcomes)

    by_conn = defaultdict(list)
    for r in deliv:
        by_conn[r["conn_id"]].append(r)

    interval, hold, ackd = [], [], []
    b_interval, b_hold, b_ack = defaultdict(list), defaultdict(list), defaultdict(list)
    e_interval, e_hold, e_ack = defaultdict(list), defaultdict(list), defaultdict(list)
    tick_skips = 0
    gaps = []
    retrans_during = 0
    for conn, rows in by_conn.items():
        rows.sort(key=lambda r: int(r["world_tick"]))
        prev = None
        for r in rows:
            h = int(r["handed_us"])
            fs = int(r["first_sent_us"])
            if fs >= 0:
                v = (fs - h) / 1000.0
                hold.append(v)
                b_hold[bucket(h)].append(v)
                if edge(h):
                    e_hold[edge(h)].append(v)
            if r["outcome"] == "acked" and fs >= 0:
                v = (int(r["acked_us"]) - fs) / 1000.0
                ackd.append(v)
                b_ack[bucket(h)].append(v)
                if edge(h):
                    e_ack[edge(h)].append(v)
                retrans_during += (int(r["retrans_fast_at_ack"]) - int(r["retrans_fast_at_hand"])) + (
                    int(r["retrans_timeout_at_ack"]) - int(r["retrans_timeout_at_hand"]))
            if prev is not None:
                ph = int(prev["handed_us"])
                v = (h - ph) / 1000.0
                dt = int(r["world_tick"]) - int(prev["world_tick"])
                if dt != 4:
                    tick_skips += 1
                interval.append(v)
                b_interval[bucket(h)].append(v)
                if edge(h):
                    e_interval[edge(h)].append(v)
                if v > a.gap_ms:
                    gaps.append({"conn_id": conn, "user_id": r["user_id"], "world_tick": int(r["world_tick"]),
                                 "t_s": round((h - t0) / 1e6, 3), "interval_ms": round(v, 1),
                                 "tick_delta": dt})
            prev = r
    out["handed_interval_ms"] = dist(interval)
    out["world_tick_delta_not_4"] = tick_skips
    out["kcp_hold_first_sent_minus_handed_ms"] = dist(hold)
    out["ack_delay_acked_minus_first_sent_ms"] = dist(ackd)
    out["retransmits_between_hand_and_ack_summed"] = retrans_during
    out["gaps_over_ms"] = a.gap_ms
    out["gaps"] = gaps
    # Group gap events by second: a shared cause shows on many connections in one second.
    by_sec = defaultdict(set)
    for g in gaps:
        by_sec[int(g["t_s"])].add(g["conn_id"])
    out["gap_seconds"] = {str(k): sorted(v) for k, v in sorted(by_sec.items())}

    # --- KCP sampler (kcp.csv). ---
    srtt_edge = defaultdict(list)
    b_srtt = defaultdict(list)
    snd_queue_max = 0
    rmt_wnd_min = None
    unacked_max = 0
    rto_max = 0
    last_retx = {}
    srtt_all = []
    tail_retx = {}
    for r in kcp:
        t = int(r["sample_us"])
        if t > t_end:
            # After the last acked frame the clients are gone and the server retransmits to
            # dead peers until the dead-link close; that is not delivery during the run.
            tail_retx[r["conn_id"]] = (int(r["retrans_fast_total"]), int(r["retrans_timeout_total"]))
            continue
        s = float(r["srtt_ms"])
        srtt_all.append(s)
        b_srtt[bucket(t)].append(s)
        if edge(t):
            srtt_edge[edge(t)].append(s)
        snd_queue_max = max(snd_queue_max, int(r["snd_queue"]))
        rw = int(r["rmt_wnd"])
        rmt_wnd_min = rw if rmt_wnd_min is None else min(rmt_wnd_min, rw)
        unacked_max = max(unacked_max, int(r["unacked"]))
        rto_max = max(rto_max, int(r["rto_ms"]))
        last_retx[r["conn_id"]] = (int(r["retrans_fast_total"]), int(r["retrans_timeout_total"]))
    out["kcp"] = {
        "srtt_ms": dist(srtt_all),
        "srtt_first_window": dist(srtt_edge["first"]),
        "srtt_last_window": dist(srtt_edge["last"]),
        "snd_queue_max": snd_queue_max,
        "rmt_wnd_min": rmt_wnd_min,
        "unacked_max": unacked_max,
        "rto_max_ms": rto_max,
        "retrans_fast_total": sum(v[0] for v in last_retx.values()),
        "retrans_timeout_total": sum(v[1] for v in last_retx.values()),
        "connections": len(last_retx),
        "note": "samples after the last acked frame (clients gone) are excluded",
        "retrans_timeout_total_incl_after_end": sum(v[1] for v in tail_retx.values()) if tail_retx else None,
    }

    out["drift_split"] = {
        "window_s": a.edge_s,
        "handed_interval_ms": {"first": dist(e_interval["first"]), "last": dist(e_interval["last"])},
        "kcp_hold_ms": {"first": dist(e_hold["first"]), "last": dist(e_hold["last"])},
        "ack_delay_ms": {"first": dist(e_ack["first"]), "last": dist(e_ack["last"])},
    }
    buckets = []
    for b in sorted(set(b_interval) | set(b_ack) | set(b_srtt)):
        buckets.append({
            "bucket": b,
            "start_s": b * a.bucket_s,
            "interval_p99": dist(b_interval[b]).get("p99"),
            "interval_max": dist(b_interval[b]).get("max"),
            "hold_p99": dist(b_hold[b]).get("p99"),
            "hold_max": dist(b_hold[b]).get("max"),
            "ack_p50": dist(b_ack[b]).get("p50"),
            "ack_p99": dist(b_ack[b]).get("p99"),
            "ack_max": dist(b_ack[b]).get("max"),
            "srtt_mean": dist(b_srtt[b]).get("mean"),
            "srtt_max": dist(b_srtt[b]).get("max"),
        })
    out["buckets"] = buckets

    text = json.dumps(out, indent=1)
    if a.out:
        with open(a.out, "w") as f:
            f.write(text)
    # Short console summary; the JSON is the evidence.
    s = dict(out)
    s["gaps"] = f"{len(gaps)} events (see JSON)"
    s.pop("buckets")
    print(json.dumps(s, indent=1))
    print("bucket start_s | interval p99/max | hold p99/max | ack p50/p99/max | srtt mean/max")
    for b in buckets:
        print(f"{b['start_s']:7.0f} | {b['interval_p99']}/{b['interval_max']} | {b['hold_p99']}/{b['hold_max']} | "
              f"{b['ack_p50']}/{b['ack_p99']}/{b['ack_max']} | {b['srtt_mean']}/{b['srtt_max']}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
