"""Private raw trace in; app/system-pipeline derived statistics only out.

All queries which export thread data are restricted to the measured app. System
slice names are mapped to fixed categories so other surface/app names cannot leak.
"""
import argparse
from bisect import bisect_right
import json
import math
from pathlib import Path
import re
import statistics
import sys
sys.dont_write_bytecode = True

BASE = Path(__file__).resolve().parent
PRIVATE = BASE.parents[4]/".measurement-perf-52094320270-20261227T1030"
sys.path.insert(0, str(PRIVATE/"tools"))
sys.path.insert(0, str(BASE))
from perfetto.trace_processor import TraceProcessor, TraceProcessorConfig
from preflight import redact


def stats(values):
    if not values:
        return dict(count=0)
    s = sorted(values)
    q = lambda p: s[max(0, math.ceil(p*len(s))-1)]
    return dict(count=len(s), median=statistics.median(s), p90=q(.9), p99=q(.99), maximum=max(s), mean=statistics.mean(s))


def analyze(name):
    out = BASE/name
    trace = PRIVATE/name/"world.pftrace"
    capture = json.loads((out/"perfetto-capture.json").read_text())
    config = TraceProcessorConfig(bin_path=str(PRIVATE/"tools/trace_processor_shell.exe"))
    errors = []
    queries = {}
    with TraceProcessor(trace=str(trace), config=config) as tp:
        def query(label, sql):
            queries[label] = sql
            try:
                return [dict(vars(row)) for row in tp.query(sql)]
            except Exception as e:
                errors.append(dict(query=label, error_type=type(e).__name__, reason="Query or source unavailable; inspect schema/availability"))
                return []

        process = query("app_process", "SELECT upid FROM process WHERE pid="+capture["pid"])
        if not process:
            raise RuntimeError("Measured app process missing from trace")
        upid = int(process[0]["upid"])
        threads = query("app_threads", f"SELECT utid, name, tid FROM thread WHERE upid={upid}")
        # Only app-owned names are exported; numeric IDs are capture-local metadata.
        thread_info = {r["utid"]: r for r in threads}
        states = query("app_thread_states", f"SELECT s.utid,s.ts,s.dur,s.state,s.cpu,s.io_wait,s.blocked_function FROM thread_state s JOIN thread t USING(utid) WHERE t.upid={upid} AND s.dur>0 ORDER BY s.ts")
        sched = query("app_cpu_slices", f"SELECT s.utid,s.ts,s.dur,s.cpu FROM sched_slice s JOIN thread t USING(utid) WHERE t.upid={upid} AND s.dur>0 ORDER BY s.ts")
        frequency = query("cpu_frequency", "SELECT c.ts,c.value,t.cpu FROM counter c JOIN cpu_counter_track t ON c.track_id=t.id WHERE t.name='cpufreq' ORDER BY c.ts")
        columns = set(tp.query("SELECT * FROM actual_frame_timeline_slice LIMIT 0").column_names)
        frames = []
        if {"upid", "ts", "dur"}.issubset(columns):
            optional = [x for x in ("jank_type", "present_type", "on_time_finish", "gpu_composition") if x in columns]
            frames = query("app_frame_timeline", f"SELECT ts,dur{''.join(','+x for x in optional)} FROM actual_frame_timeline_slice WHERE (upid={upid} OR layer_name LIKE '%com.cuvara.indierpgmmo%') AND dur>0 ORDER BY ts+dur")
        choreo = query("app_choreographer", f"SELECT s.ts,s.dur FROM slice s JOIN thread_track tr ON tr.id=s.track_id JOIN thread t ON t.utid=tr.utid WHERE t.upid={upid} AND (s.name LIKE 'Choreographer#doFrame%' OR s.name LIKE 'AChoreographer%') AND s.dur>0 ORDER BY s.ts")
        markers = query("app_marker_categories", f"""SELECT CASE
          WHEN lower(s.name) LIKE '%fence%' THEN 'fence'
          WHEN lower(s.name) LIKE '%wait%' THEN 'wait'
          WHEN s.name LIKE 'Choreographer%' OR s.name LIKE 'AChoreographer%' THEN 'choreographer'
          WHEN lower(s.name) LIKE '%queuebuffer%' THEN 'queueBuffer'
          WHEN lower(s.name) LIKE '%dequeuebuffer%' THEN 'dequeueBuffer'
          WHEN lower(s.name) LIKE '%unity%' THEN 'Unity markers'
          ELSE 'other app slices' END AS category,COUNT(*) AS count,SUM(s.dur)/1e6 AS total_ms,MAX(s.dur)/1e6 AS max_ms
          FROM slice s JOIN thread_track tr ON tr.id=s.track_id JOIN thread t ON t.utid=tr.utid
          WHERE t.upid={upid} AND s.dur>0 GROUP BY 1 ORDER BY total_ms DESC""")
        app_markers = query("app_marker_names", f"""SELECT t.name AS thread_name,
          CASE WHEN s.name LIKE 'waiting for GPU completion %' THEN 'waiting for GPU completion <frame>' ELSE s.name END AS marker,COUNT(*) AS count,
          SUM(s.dur)/1e6 AS total_ms,MAX(s.dur)/1e6 AS max_ms
          FROM slice s JOIN thread_track tr ON tr.id=s.track_id JOIN thread t ON t.utid=tr.utid
          WHERE t.upid={upid} AND s.dur>0 GROUP BY t.utid,2 ORDER BY total_ms DESC LIMIT 100""")
        waits = query("app_graphics_wait_slices", f"""SELECT s.ts,s.dur,CASE
          WHEN t.name='GPU completion' THEN 'GPU completion helper wait'
          WHEN s.name='waitForever' THEN 'render fence wait'
          WHEN s.name='QueuePresentKHR' THEN 'Vulkan present call'
          ELSE 'Vulkan submit call' END AS kind
          FROM slice s JOIN thread_track tr ON tr.id=s.track_id JOIN thread t ON t.utid=tr.utid
          WHERE t.upid={upid} AND s.dur>0 AND
          ((t.name LIKE 'UnityGfx%' AND s.name IN ('waitForever','QueuePresentKHR','QueueSubmit')) OR
           (t.name='GPU completion' AND s.name LIKE 'waiting for GPU completion %')) ORDER BY s.ts""")
        system = query("system_pipeline_categories", """SELECT CASE WHEN p.name='/system/bin/surfaceflinger' OR p.name='surfaceflinger' THEN 'SurfaceFlinger' ELSE 'HWC' END AS pipeline,
          CASE WHEN lower(s.name) LIKE '%fence%' THEN 'fence wait/completion'
          WHEN lower(s.name) LIKE '%present%' THEN 'present'
          WHEN lower(s.name) LIKE '%compos%' THEN 'composition'
          WHEN lower(s.name) LIKE '%wait%' THEN 'other wait'
          WHEN lower(s.name) LIKE '%vsync%' THEN 'vsync'
          WHEN lower(s.name) LIKE '%acquire%' THEN 'acquire'
          ELSE 'other pipeline slices' END AS category,
          COUNT(*) AS count,SUM(s.dur)/1e6 AS total_ms,MAX(s.dur)/1e6 AS max_ms
          FROM slice s JOIN thread_track tr ON tr.id=s.track_id JOIN thread t ON t.utid=tr.utid JOIN process p USING(upid)
          WHERE (p.name='/system/bin/surfaceflinger' OR p.name='surfaceflinger' OR lower(p.name) LIKE '%graphics.composer%') AND s.dur>0
          GROUP BY 1,2 ORDER BY pipeline,total_ms DESC""")
        gpu = query("gpu_counters", "SELECT t.name,COUNT(*) AS samples,MIN(c.value) AS minimum,MAX(c.value) AS maximum FROM counter c JOIN counter_track t ON t.id=c.track_id WHERE lower(t.name) LIKE '%gpu%freq%' GROUP BY t.name")
        loss = query("data_loss", "SELECT name,idx,value FROM stats WHERE severity='data_loss' AND value>0")
        setup = query("source_setup_errors", "SELECT name,idx,severity,value FROM stats WHERE severity='error' AND value>0")
        timeline_counts = query("frame_timeline_availability", f"SELECT COUNT(*) AS all_rows,SUM(upid={upid}) AS app_pid_rows,SUM(layer_name LIKE '%com.cuvara.indierpgmmo%') AS app_layer_rows FROM actual_frame_timeline_slice")
        system_timeline = query("system_display_frame_timeline", "SELECT jank_type,present_type,COUNT(*) AS count,MAX(dur)/1e6 AS max_slice_ms FROM actual_frame_timeline_slice WHERE layer_name IS NULL GROUP BY jank_type,present_type")
        overwrites = query("trace_buffer_overwrites", "SELECT name,idx,value FROM stats WHERE value>0 AND (name LIKE '%overwrit%' OR name LIKE '%discard%')")
        bounds = query("trace_bounds", "SELECT start_ts,end_ts FROM trace_bounds")
        clock = query("monotonic_clock_mapping", "SELECT ts,clock_value FROM clock_snapshot WHERE clock_id=3 ORDER BY ts")

    totals = {}
    grouped_states = {}
    def group(utid):
        n = thread_info[utid]["name"] or "unnamed app thread"
        if n == "UnityMain" or n.startswith("Unity Main Thr"): return "UnityMain"
        if n.startswith(("UnityGfx", "RenderThread")): return "render"
        if n.startswith(("Job.Worker", "Job.Worker ")): return "Job.Worker"
        return "other app threads"
    for r in states:
        info = thread_info[r["utid"]]
        entry = totals.setdefault(r["utid"], dict(name=info["name"], states_ms={}, blocked_functions_ms={}))
        entry["states_ms"][r["state"]] = entry["states_ms"].get(r["state"], 0)+r["dur"]/1e6
        if r["blocked_function"]:
            fn = r["blocked_function"]
            entry["blocked_functions_ms"][fn] = entry["blocked_functions_ms"].get(fn, 0)+r["dur"]/1e6
        grouped_states.setdefault(group(r["utid"]), []).append(r)
    # App FrameTimeline slice ends need not be physical presentation timestamps.
    # Prefer SurfaceFlinger actual-present timestamps from the trace tail, aligned
    # using recorded MONOTONIC clock snapshots, then Choreographer frame starts.
    ends = []
    source = "unavailable"
    if clock and bounds:
        offset = clock[-1]["ts"]-clock[-1]["clock_value"]
        raw = capture.get("surface_latency_after_trace", "")
        values = sorted({int(p[1])+offset for line in raw.splitlines() if len(p:=line.split())==3
                         and all(x.isdigit() for x in p) and 0<int(p[1])<2**63-1})
        ends = [x for x in values if bounds[0]["start_ts"] <= x <= bounds[0]["end_ts"]]
        source = "SurfaceFlinger actual-present timestamps in trace tail; MONOTONIC clock-snapshot aligned"
    if len(ends) < 2:
        ends = sorted({r["ts"] for r in choreo})
        source = "app Choreographer starts; physical presentation timing unavailable"
    if len(ends) < 2:
        ends = sorted({r["ts"]+r["dur"] for r in frames})
        source = "app FrameTimeline slice ends; not physical presentation timestamps"
    per_frame = []
    for index, (start, end) in enumerate(zip(ends, ends[1:]), 1):
        row = dict(index=index, relative_start_ns=start-ends[0], interval_ms=(end-start)/1e6, groups={})
        row["graphics_waits_ms"] = {kind:sum(max(0,min(end,r["ts"]+r["dur"])-max(start,r["ts"]))/1e6 for r in waits if r["kind"]==kind)
                                    for kind in sorted({r["kind"] for r in waits})}
        for g, records in grouped_states.items():
            buckets = dict(running_ms=0., runnable_ms=0., sleeping_ms=0., other_ms=0.)
            for r in records:
                overlap = max(0, min(end,r["ts"]+r["dur"])-max(start,r["ts"]))
                if not overlap: continue
                state = r["state"]
                key = "running_ms" if state == "Running" else "runnable_ms" if state in ("R", "R+") else "sleeping_ms" if state in ("S", "D", "I") else "other_ms"
                buckets[key] += overlap/1e6
            row["groups"][g] = buckets
        per_frame.append(row)
    classes = {}
    for label, subset in (("all", per_frame), ("under45ms", [r for r in per_frame if r["interval_ms"] < 45]), ("atleast45ms", [r for r in per_frame if r["interval_ms"] >= 45])):
        classes[label] = dict(interval_ms=stats([r["interval_ms"] for r in subset]), groups={})
        for g in grouped_states:
            classes[label]["groups"][g] = {k: stats([r["groups"][g][k] for r in subset]) for k in ("running_ms", "runnable_ms", "sleeping_ms", "other_ms")}
        classes[label]["graphics_waits_ms"] = {kind:stats([r["graphics_waits_ms"][kind] for r in subset]) for kind in sorted({r["kind"] for r in waits})}
    freq = {}
    for r in frequency:
        freq.setdefault(r["cpu"], []).append(r)
    placement = {}
    main_segments = []
    for r in sched:
        if group(r["utid"]) != "UnityMain": continue
        events = freq.get(r["cpu"], [])
        times = [e["ts"] for e in events]
        i = bisect_right(times, r["ts"])-1
        cursor, end = r["ts"], r["ts"]+r["dur"]
        while cursor < end:
            boundary = min(end, times[i+1] if i+1 < len(times) else end)
            value = events[i]["value"] if i >= 0 else None
            key = (r["cpu"], value)
            placement[key] = placement.get(key, 0)+(boundary-cursor)/1e6
            main_segments.append(dict(start=cursor,end=boundary,cpu=r["cpu"],frequency_khz=value))
            cursor = boundary
            i += 1
    frame_placement_checks = []
    frame_state_coverage_checks = []
    for row,(start,end) in zip(per_frame,zip(ends,ends[1:])):
        bins={}
        for s in main_segments:
            overlap=max(0,min(end,s["end"])-max(start,s["start"]))/1e6
            if overlap:
                key=(s["cpu"],s["frequency_khz"])
                bins[key]=bins.get(key,0)+overlap
        row["main_cpu_frequency_placement"]=[dict(cpu=k[0],frequency_khz=k[1],running_ms=v) for k,v in sorted(bins.items(),key=lambda x:-x[1])]
        main=row["groups"].get("UnityMain",{})
        frame_placement_checks.append(bool(main) and abs(sum(bins.values())-main["running_ms"])<.001)
        frame_state_coverage_checks.append(bool(main) and abs(sum(main.values())-row["interval_ms"])<.001)
    data = dict(quality=name, trace_seconds=(bounds[0]["end_ts"]-bounds[0]["start_ts"])/1e9 if bounds else None,
        frame_source=source, actual_frame_timeline_rows=len(frames), choreographer_rows=len(choreo), app_state_rows=len(states), app_sched_rows=len(sched),
        frame_timeline_jank_counts={k:sum(r.get("jank_type")==k for r in frames) for k in sorted({r.get("jank_type") or "" for r in frames})},
        threads=sorted(totals.values(), key=lambda x:x["states_ms"].get("Running",0), reverse=True),
        frame_classes=classes, main_cpu_frequency_placement=[dict(cpu=k[0],frequency_khz=k[1],running_ms=v) for k,v in sorted(placement.items(),key=lambda x:-x[1])],
        main_cpu_frame_placement_checks=dict(passed=sum(frame_placement_checks),total=len(frame_placement_checks),tolerance_ms=.001),
        main_cpu_frame_state_coverage_checks=dict(passed=sum(frame_state_coverage_checks),total=len(frame_state_coverage_checks),tolerance_ms=.001),
        app_marker_categories=markers, app_markers=[{k:redact(v) if isinstance(v,str) else v for k,v in r.items()} for r in app_markers],
        app_graphics_wall_ms={kind:stats([r["dur"]/1e6 for r in waits if r["kind"]==kind]) for kind in sorted({r["kind"] for r in waits})},
        system_pipeline_categories=system, gpu_counters=gpu,
        data_loss=loss, source_setup_errors=setup, frame_timeline_availability=timeline_counts,
        system_display_frame_timeline=system_timeline, trace_buffer_overwrites=overwrites, unavailable_queries=errors,
        limitations=["Thread scheduling is not Unity method/marker attribution.","System pipeline totals include other system work; slices may nest and totals are not additive.",
                     "Job.Worker aggregate sums multiple threads and can exceed frame wall time.","Frequency is weighted by app UnityMain running slices; absent initial frequency is unknown.",
                     "No GPU duration or app-specific fence causality may be inferred from absent GPU/fence events."])
    (out/"perfetto-summary.json").write_text(json.dumps(data,indent=2)+"\n")
    with (out/"perfetto-app-frames.jsonl").open("w") as f:
        for r in per_frame: f.write(json.dumps(r)+"\n")
    (out/"perfetto-queries.json").write_text(json.dumps(queries,indent=2)+"\n")
    print(json.dumps(data,indent=2))


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("window", choices=("mobile","low"))
    analyze(p.parse_args().window)
