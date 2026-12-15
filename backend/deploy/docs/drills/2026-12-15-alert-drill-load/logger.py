#!/usr/bin/env python3
"""Alert drill load logger: one JSON line every 5 s. Reads only loopback endpoints."""
import json, sys, time, urllib.request, urllib.parse

PROM = "http://127.0.0.1:9090"
AM = "http://127.0.0.1:9093"
OUT = sys.argv[1]

def get(url, timeout=4):
    with urllib.request.urlopen(url, timeout=timeout) as r:
        return r.read().decode()

def q(expr):
    try:
        d = json.loads(get(PROM + "/api/v1/query?" + urllib.parse.urlencode({"query": expr})))
        return [{"m": s["metric"], "v": s["value"][1]} for s in d["data"]["result"]]
    except Exception as e:
        return {"error": str(e)}

def am_metrics():
    tot = fail = None
    try:
        for line in get(AM + "/metrics").splitlines():
            if 'integration="discord"' not in line or line.startswith("#"):
                continue
            name, val = line.rsplit(" ", 1)
            if name.startswith("alertmanager_notifications_total"):
                tot = float(val)
            elif name.startswith("alertmanager_notifications_failed_total"):
                fail = (fail or 0) + float(val)
    except Exception as e:
        return {"error": str(e)}
    return {"discord_total": tot, "discord_failed": fail}

def am_groups():
    try:
        out = []
        for g in json.loads(get(AM + "/api/v2/alerts/groups")):
            for a in g["alerts"]:
                out.append({"receiver": g["receiver"]["name"], "alertname": a["labels"].get("alertname"),
                            "map_id": a["labels"].get("map_id"), "state": a["status"]["state"],
                            "startsAt": a["startsAt"]})
        return out
    except Exception as e:
        return {"error": str(e)}

QUERIES = {
    "alerts": 'ALERTS',
    "outcomes": 'sum by (map_id, outcome) (gameserver_nakama_reward_outcomes_total)',
    "overruns": 'sum by (job, map_id) (gameserver_tick_overruns_total)',
    "ticks": 'sum by (job, map_id) (gameserver_tick_duration_seconds_count)',
    "players": 'sum by (job, map_id) (gameserver_players_online)',
    "notlanding_expr": 'sum by (game, map_id) (rate(gameserver_nakama_reward_outcomes_total{outcome=~"partial|not_granted|unknown"}[5m])) / clamp_min(sum by (game, map_id) (rate(gameserver_nakama_reward_outcomes_total[5m])), 0.001)',
    "overrun_ratio": 'sum by (game, map_id) (rate(gameserver_tick_overruns_total[5m])) / sum by (game, map_id) (rate(gameserver_tick_duration_seconds_count[5m]))',
    "silent_expr_head": 'sum by (game, map_id) (rate(gameserver_nakama_reward_outcomes_total[15m])) == 0 and on (game, map_id) sum by (game, map_id) (gameserver_players_online) > 0',
    "silent_expr_fixed": 'sum by (game, map_id) (gameserver_players_online) > 0 unless on (game, map_id) sum by (game, map_id) (rate(gameserver_nakama_reward_outcomes_total[15m])) > 0',
}

with open(OUT, "a", buffering=1) as f:
    while True:
        t0 = time.time()
        rec = {"t": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(t0))}
        rec.update(am_metrics())
        for k, e in QUERIES.items():
            rec[k] = q(e)
        rec["am"] = am_groups()
        f.write(json.dumps(rec, separators=(",", ":")) + "\n")
        time.sleep(max(0.5, 5 - (time.time() - t0)))
