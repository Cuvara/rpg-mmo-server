"""Recompute lifecycle/counter readings from the retained raw Prometheus text."""
import csv
import json
import math
from pathlib import Path
import re
import statistics
import sys

OUT = Path(__file__).resolve().parent
BASELINE = {("ramp",25):4.50, ("churn",25):4.90, ("ramp",50):4.50,
            ("churn",50):4.82, ("ramp",100):4.56, ("churn",100):4.91}
NAMES = ["gateway_allocations_total","gateway_allocation_lock_contention_total",
         "gateway_allocation_lease_lost_total","gateway_allocation_retries_total",
         "gateway_slot_reservations_total","gateway_kick_publish_total",
         "gateway_gateway_kick_publish_total","gateway_duplicate_login_kicks_total",
         "gateway_auth_total","gateway_enter_world_total","gateway_rate_limited_total"]

def scrape(path):
    return {cols[0]:float(cols[1]) for line in path.read_text(encoding='utf-8').splitlines()
            if line and not line.startswith("#") and len(cols:=line.split())>=2}

def delta(before,after):
    if any(k not in after for k in before):
        raise ValueError("a metric series disappeared")
    return {k:v-before.get(k,0) for k,v in after.items()}

def histogram(rows,name):
    buckets={}
    nonok={}
    for key,value in rows.items():
        if key.startswith(name+"_bucket{") and 'result="ok"' in key:
            buckets[re.search(r'le="([^"]+)"',key).group(1)]=value
        if key.startswith(name+"_count{") and 'result="ok"' not in key:
            nonok[key]=value
    if not buckets:
        raise ValueError(name+" missing")
    count=buckets["+Inf"]
    def q(p):
        if count<=0:
            return None
        edge0,n0=0.0,0.0
        for edge,n in sorted((float(k),v) for k,v in buckets.items()):
            if n>=p*count:
                if math.isinf(edge):
                    return edge0*1000
                return (edge0+(edge-edge0)*(p*count-n0)/(n-n0))*1000 if n!=n0 else edge*1000
            edge0,n0=edge,n
        raise ValueError("missing infinite bucket")
    return {"count":count,"buckets":buckets,"above_5ms":count-buckets["0.005"],
            "above_10ms":count-buckets["0.01"],"above_100ms":count-buckets["0.1"],
            "p50_ms":q(.5),"p95_ms":q(.95),"p99_ms":q(.99),"non_ok":nonok}

def cpu(path):
    values=[]
    if path.exists():
        for line in path.read_text(encoding='utf-8').splitlines()[2:]:
            c=line.split()
            if len(c)>=17 and c[0].isdigit():
                values.append(100-float(c[14]))
    values=values[1:] # vmstat first row is lifetime average
    return {"samples":len(values),"median_busy_pct":statistics.median(values) if values else None,
            "max_busy_pct":max(values) if values else None}

rows=[]
for path in sorted(OUT.glob("ag6f-*-p*-r*")):
    if not (path/"DONE").exists():
        continue
    match=re.match(r"ag6f-(.+)-p(\d+)-r(\d+)-",path.name)
    shape,n,rep=match.group(1),int(match.group(2)),int(match.group(3))
    d=delta(scrape(path/"gateway-metrics-before.txt"),scrape(path/"gateway-metrics-after.txt"))
    first=d
    second=None
    if (path/"gateway2-metrics-before.txt").exists():
        second=delta(scrape(path/"gateway2-metrics-before.txt"),scrape(path/"gateway2-metrics-after.txt"))
        d={k:d.get(k,0)+second.get(k,0) for k in d.keys()|second.keys()}
    auth,setup=(histogram(d,k) for k in ["gateway_auth_duration_seconds","gateway_session_setup_duration_seconds"])
    counters={k:v for k,v in d.items() if any(k==name or k.startswith(name+"{") for name in NAMES)}
    missing=[name for name in NAMES if not any(k==name or k.startswith(name+"{") for k in counters)]
    reasons=[]
    external_reasons=[]
    fix_failures=[]
    for before,after,label in [("containers-before.txt","containers-after.txt","container facts"),
                                ("gateway-conf-before.txt","gateway-conf-after.txt","gateway config")]:
        if (path/before).read_text(encoding='utf-8')!=(path/after).read_text(encoding='utf-8'):
            reasons.append(label+" changed")
    if missing:
        reasons.append("missing counters: "+",".join(missing))
    if any(v<0 for k,v in d.items() if "_bucket{" in k or "_count{" in k or "_total{" in k):
        reasons.append("counter reset")
    if any(v for k,v in counters.items() if k.startswith("gateway_rate_limited_total")):
        reasons.append("limiter moved")
    if not (path/"ready.txt").read_text(encoding='utf-8').startswith("ready=1"):
        reasons.append("not ready")
    ci="\n".join((path/name).read_text(encoding='utf-8') for name in ["ci-procs-before.txt","ci-procs-after.txt"])
    if any(term in ci for term in ["npm run","npm exec","vitest","typeche"]):
        reasons.append("CI runner performed sustained real work on measured host")
    result=json.loads((path/"result.json").read_text(encoding='utf-8')) if (path/"result.json").exists() else None
    if result and result["verdict"]["invalid"]:
        reasons.append(result["verdict"].get("reason","loadtest INVALID"))
    if path.name == "ag6f-ramp-p100-r1-20261216T111215Z":
        external_reasons.append("operator omitted LOCAL_ADVERTISE_HOST while recreating maps; loopback gameplay address, corrected before later cells")
        reasons.extend(external_reasons)
    no_assignment=sum(v for k,v in d.items() if k.startswith("gateway_session_setup_duration_seconds_count{") and 'result="no_assignment"' in k)
    auth_fail=sum(histogram(d,"gateway_auth_duration_seconds")["non_ok"].values())
    full=sum(v for k,v in counters.items() if k.startswith("gateway_slot_reservations_total{") and 'result="full"' in k)
    if no_assignment or full:
        fix_failures.append("below-capacity refusal: no_assignment="+str(no_assignment)+" slot_full="+str(full))
    if auth_fail:
        fix_failures.append("auth failure count="+str(auth_fail))
    gc,hc=cpu(path/"loadgen-vmstat.log"),cpu(path/"server-vmstat.log")
    if gc["median_busy_pct"] is not None and gc["median_busy_pct"]>=70:
        reasons.append("generator saturated")
    baseline=BASELINE.get((shape.replace("2gw-",""),n))
    regression=bool(auth["count"] and baseline and (auth["p99_ms"]>=100 or auth["p99_ms"]>2*baseline+1e-9))
    stats=list(csv.DictReader((path/"docker-stats-summary-window.tsv").open(),delimiter="\t"))
    row={"run_id":path.name,"shape":shape,"players":n,"repeat":rep,"complete":True,
         "auth":auth,"session_setup":setup,"counters":counters,"missing_counters":missing,
         "generator_cpu":gc,"host_cpu":hc,"baseline_p99_ms":baseline,
         "regression_bound_ms":2*baseline if baseline else None,"regression":regression,
         "invalid_reasons":reasons,"valid":not reasons,"client":result.get("client") if result else None,
         "fix_failures":fix_failures,"external_invalidity":external_reasons,
         "churn":result.get("churn") if result else None,"loadtest_verdict":result.get("verdict") if result else None,
         "docker_stats":stats}
    if second:
        row["gateways"]=[{"auth":histogram(x,"gateway_auth_duration_seconds"),
                          "session_setup":histogram(x,"gateway_session_setup_duration_seconds")}
                         for x in [first,second]]
    if (path/"allocation-state-1hz.ndjson").exists():
        states=[]
        for line in (path/"allocation-state-1hz.ndjson").read_text(encoding='utf-8').splitlines():
            if "{" in line:
                states.append(json.loads(line[line.index("{"):]))
        row["allocation_samples"]={"count":len(states),"max_registry_players":max((s["registry_players"] for s in states),default=None),
            "max_admitted":max((s.get("admitted",0) for s in states),default=None),"max_active_reservations":max((s["active_reservations"] for s in states),default=None),
            "capacity_violations":sum(s["registry_players"]>s["capacity"] for s in states),
            "count_set_mismatches":sum(s["registry_players"]!=s.get("admitted",s["registry_players"]) for s in states)}
    (path/"analysis.json").write_text(json.dumps(row,indent=2)+"\n",encoding="utf-8")
    rows.append(row)
(OUT/"summary.json").write_text(json.dumps(rows,indent=2)+"\n",encoding="utf-8")
lines=[]
for row in rows:
    lines.append("== "+row["run_id"])
    for name in ["auth","session_setup"]:
        h=row[name]
        lines.append(f"{name} n={h['count']:g} p50/p95/p99_ms={h['p50_ms']}/{h['p95_ms']}/{h['p99_ms']} "
                     f"above_5/10/100ms={h['above_5ms']:g}/{h['above_10ms']:g}/{h['above_100ms']:g}")
        lines.append("buckets="+json.dumps(h["buckets"],sort_keys=True)+" non_ok="+json.dumps(h["non_ok"],sort_keys=True))
    lines.append(f"valid={row['valid']} reasons={row['invalid_reasons']} baseline_p99_ms={row['baseline_p99_ms']} regression={row['regression']}")
    lines.append("counters="+json.dumps(row["counters"],sort_keys=True))
    lines.append("generator_cpu="+json.dumps(row["generator_cpu"])+" host_cpu="+json.dumps(row["host_cpu"]))
    if row["client"]:
        lines.append("client_lifecycle="+json.dumps(row["client"].get("session_lifecycle"),sort_keys=True))
        lines.append("joined/requested/failed="+"/".join(str(row["client"][k]) for k in ["players_joined","players_requested","players_failed"]))
    if row["churn"]:
        lines.append("churn="+json.dumps({k:row["churn"].get(k) for k in ["drops","rejoins_attempted","rejoins_succeeded","aborted","pass"]}))
    if row.get("gateways"):
        lines.append("separate_gateways="+json.dumps(row["gateways"],sort_keys=True))
    for stats in row["docker_stats"]:
        lines.append("docker "+json.dumps(stats))
text="\n".join(lines)+"\n"
(OUT/"summary.txt").write_text(text,encoding="utf-8")
if "--quiet" not in sys.argv:
    print(text)

