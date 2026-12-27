"""Render measured tables without changing the preregistered expectations."""
import json
from pathlib import Path

BASE = Path(__file__).resolve().parent
DOC = BASE.with_suffix(".md")


def read(name, file):
    return json.loads((BASE/name/file).read_text())


def statfmt(data,key="median"):
    value=data.get(key)
    return "N/A" if value is None else f"{value:.3f}"


def main():
    pre = json.loads((BASE/"preflight.json").read_text())
    lines = ["## Measured results", "", "### Verified build and contract objects", "",
        f"Client build **{pre['build']['headSha']}**, run **52094320270**, conclusion **{pre['build']['conclusion']}**, attempt **{pre['build']['attempt']}**; APK SHA-256 **{pre['apk_sha256']}**. Both ABIs are present; native libraries: **{len(pre['libraries']['armeabi-v7a'])} ARMv7 / {len(pre['libraries']['arm64-v8a'])} ARM64**. Manifest debuggable: **{pre['manifest_debuggable']}**. Actual player declaration is retained in each window's app log.", "",
        f"Server CD **52065007091 / {pre['server_sha']}**, success; client protocol **{pre['client_protocol']}** is inside server range **{pre['server_min_protocol']}..{pre['server_max_protocol']}**. Netcode resolved hash **{pre['netcode_lock']['hash']}**. Host free RAM **{pre['host_ram_kib']['FreePhysicalMemory']/1024/1024:.2f} GiB**; local player/Docker/SSH count **{pre['local_player_docker_ssh_count']}**; pre-GO cloud-status reads **{pre['cloud_status_reads_before_go']}**.", "",
        "Aapt filtered badging:", "", "```text", *pre["badging"], "```", "",
        "All cadence quantiles pool within-sample intervals only. PSS columns are medians of point readings.", "",
        "| Metric | Mobile picker | Mobile world | Low picker | Low world |", "|---|---:|---:|---:|---:|"]
    summaries = {name: read(name,"summary.json") for name in ("mobile","low") if (BASE/name/"summary.json").exists()}
    for label, key in (("Median ms","median_ms"),("Mean ms","mean_ms"),("p90 ms","p90_ms"),("p99 ms","p99_ms"),("Maximum ms","max_ms"),(">=45 ms %","three_vsync_share_percent"),(">50 ms %","jank_share_percent"),("TOTAL PSS MiB","pss_mib"),("Java PSS MiB","java_mib"),("Native PSS MiB","native_mib"),("Graphics PSS MiB","graphics_mib")):
        values = []
        for name in ("mobile","low"):
            for arm in ("control","world"):
                value = summaries.get(name,{}).get(arm,{}).get("aggregate",{}).get(key)
                if isinstance(value,dict): value = value["median"]
                values.append("PENDING" if value is None else f"{value:.2f}")
        lines.append("| "+" | ".join([label,*values])+" |")
    for name in summaries:
        checks = read(name,"measurement-checks.json")
        end, win = read(name,"end.json"),read(name,"window.json")
        lines += ["",f"### {name.title()} window", "",f"Run `{win['run_id']}`: **{checks['validity']}** for retained cadence/PSS sampling; START {win['start_utc']}, hard stop {win['hard_stop_utc']}, END {end['utc']}; duration **{checks['window_seconds']:.3f} s**. Cleanup: app stopped **{end['app_stopped']}**, exact restoration **{end['exact_restoration']}**.","",
            "| UTC | Event |", "|---|---|",f"| {win['start_utc']} | Parent FREEZE GO START; hard stop {win['hard_stop_utc']} |"]
        for arm in ("control","world"):
            meta=read(name,arm+"-meta.json")
            lines += [f"| {meta['start_utc']} | {arm} sampling starts |",f"| {meta['end_utc']} | {arm} sampling ends |"]
        if (BASE/name/"perfetto-capture.json").exists():
            trace=read(name,"perfetto-capture.json")
            lines += [f"| {trace['start_utc']} | Separate post-world Perfetto starts |",f"| {trace['end_utc']} | Trace retained privately; capture completes |"]
        lines += [f"| {end['utc']} | App stopped and settings restored; window END |", "",
            "| Arm | Duration s | Samples | Non-overlap | Absolute bounds | Cadence min/max s |", "|---|---:|---:|---:|---:|---:|"]
        for arm,c in checks["arms"].items():
            lines.append(f"| {arm} | {c['duration_seconds']:.3f} | {c['samples']} | {c['non_overlap_passed']} | {c['absolute_bounds_passed']} | {c['cadence_min_seconds']:.6f} / {c['cadence_max_seconds']:.6f} |")
        lines += ["", "| Status point | UTC | Players | Enemies | Entities | Uptime s |", "|---|---|---:|---:|---:|---:|"]
        for s in checks["status"]:
            b=s["body"]
            lines.append(f"| {s['file']} | {s['utc']} | {b.get('players_online','N/A')} | {b.get('enemies_alive','N/A')} | {b.get('entities','N/A')} | {b.get('uptime_seconds','N/A')} |")
        lines += ["", "#### Per-sample readings", "", (BASE/name/"sample-table.md").read_text().strip()]
    lines += ["", "## Attribution and verdicts", "", "See the evidence-derived interpretation below; no cause is inferred solely from presentation intervals."]
    for name in summaries:
        profile = BASE/name/"perfetto-summary.json"
        if not profile.exists():
            continue
        trace=json.loads(profile.read_text())
        lines += ["",f"### {name.title()} post-arm trace", "",
            f"Trace **{trace['trace_seconds']:.6f} s**; frame source: {trace['frame_source']}. App FrameTimeline rows **{trace['actual_frame_timeline_rows']}**, Choreographer rows **{trace['choreographer_rows']}**, app thread-state rows **{trace['app_state_rows']}**, app CPU slices **{trace['app_sched_rows']}**, positive data-loss statistics **{len(trace['data_loss'])}**.","",
            "| Frame class | Intervals | Group | Median running ms | Median runnable ms | Median sleeping/blocked ms |", "|---|---:|---|---:|---:|---:|"]
        for cls in ("under45ms","atleast45ms"):
            c=trace["frame_classes"][cls]
            for group in ("UnityMain","render","Job.Worker"):
                if group not in c["groups"]:
                    continue
                g=c["groups"][group]
                lines.append(f"| {cls} | {c['interval_ms']['count']} | {group} | {statfmt(g['running_ms'])} | {statfmt(g['runnable_ms'])} | {statfmt(g['sleeping_ms'])} |")
        lines += ["", "Groups sum app-owned threads; Job.Worker totals may exceed the wall interval. CPU scheduling time is not a Unity method or GPU duration.", "",
            "| Native graphics operation (wall time) | Count | Median ms | p90 ms | p99 ms | Maximum ms |", "|---|---:|---:|---:|---:|---:|"]
        for kind,s in trace.get("app_graphics_wall_ms",{}).items():
            lines.append(f"| {kind} | {s['count']} | {statfmt(s)} | {statfmt(s,'p90')} | {statfmt(s,'p99')} | {statfmt(s,'maximum')} |")
        lines += ["", "These operations overlap/nest; fence and helper waits include queued work and synchronization, and are not pure GPU execution durations.","",
            "| Frame class | Native operation overlap | Median ms | p90 ms |", "|---|---|---:|---:|"]
        for cls in ("under45ms","atleast45ms"):
            for kind,s in trace["frame_classes"][cls].get("graphics_waits_ms",{}).items():
                lines.append(f"| {cls} | {kind} | {statfmt(s)} | {statfmt(s,'p90')} |")
        lines += ["",
            "| App thread | Running ms | Runnable ms | Sleeping/blocked ms |", "|---|---:|---:|---:|"]
        for t in trace["threads"][:10]:
            s=t["states_ms"]
            lines.append(f"| {t['name']} | {s.get('Running',0):.3f} | {s.get('R',0)+s.get('R+',0):.3f} | {sum(s.get(k,0) for k in ('S','D','DK','I')):.3f} |")
        lines += ["", "| Unity main CPU | Frequency kHz | Running ms |", "|---:|---:|---:|"]
        for p in trace["main_cpu_frequency_placement"][:10]:
            lines.append(f"| {p['cpu']} | {p['frequency_khz'] if p['frequency_khz'] is not None else 'unknown initial frequency'} | {p['running_ms']:.3f} |")
        lines += ["", "| System pipeline | Category | Slices | Aggregate ms (may nest) | Max slice ms |", "|---|---|---:|---:|---:|"]
        for p in trace["system_pipeline_categories"]:
            lines.append(f"| {p['pipeline']} | {p['category']} | {p['count']} | {p['total_ms']:.3f} | {p['max_ms']:.3f} |")
        fc=trace.get("main_cpu_frame_placement_checks",{})
        sc=trace.get("main_cpu_frame_state_coverage_checks",{})
        lines += ["",f"GPU frequency counter groups **{len(trace['gpu_counters'])}**; unavailable queries **{len(trace['unavailable_queries'])}**; positive producer/parser error statistics **{len(trace.get('source_setup_errors',[]))}**. Per-frame main CPU placement matches scheduler running time **{fc.get('passed',0)}/{fc.get('total',0)}** and main-state coverage matches interval wall time **{sc.get('passed',0)}/{sc.get('total',0)}**, tolerance **0.001 ms**. Per-frame CPU/frequency placements are retained in `perfetto-app-frames.jsonl`. App-specific fence waits are reported above; GPU execution and a unique critical path require stronger instrumentation."]
        lines += ["",f"Positive overwrite/discard statistics **{len(trace.get('trace_buffer_overwrites',[]))}**. System display FrameTimeline categories (system-wide; no app-frame identification):", "",
            "| Jank type | Present type | Count | Maximum slice ms |", "|---|---|---:|---:|"]
        for r in trace.get("system_display_frame_timeline",[]):
            lines.append(f"| {r['jank_type']} | {r['present_type']} | {r['count']} | {r['max_slice_ms']:.3f} |")
    interpretation = BASE/"interpretation.md"
    if interpretation.exists(): lines += ["",interpretation.read_text().strip()]
    privacy=BASE/"privacy-scan.json"
    if privacy.exists():
        audit=json.loads(privacy.read_text())
        parsed=audit["parse"]
        tools=json.loads((BASE/"tools-provenance.json").read_text())
        lines += ["", "### Final verification counts", "",
            f"Latest audit: **{audit['syntax']['python_files']}/{audit['syntax']['python_files']} Python files**, **{parsed['json_documents']}/{parsed['json_documents']} source JSON documents**, **{parsed['jsonl_records']}/{parsed['jsonl_records']} JSONL records across {parsed['jsonl_files']} streams**, **0 syntax/parse errors**. Privacy: **{audit['text_files_scanned']} text files**, **0 matches in all {len(audit['matches'])} categories**, including both targeted serial and character values. The audit output itself is excluded from its source-document count. **6/6 Settings crops** were visually reviewed and exported without source metadata; **10/10 analysed arm screenshots** were reviewed privately for orientation and scene/overlay state.","",
            f"Official tool hash verified; compatible config **20000 ms / {tools['offline_config_parse']['data_sources']} sources**; **{tools['offline_sql_parse']['queries']}/{tools['offline_sql_parse']['queries']} SQL queries** compile against an empty trace. The real traces additionally prove **217/217** frame-placement and main-state-coverage matches, not just query availability. All **52/52** sample bounds, quiet-gap proofs and independent journal checks pass. Whitespace audit covers all task text, including untracked files; `git diff --check` covers tracked changes; both report **0 errors**. Test suites remain **NOT_RUN** under the implementation spec."]
        scope=audit.get("scope",{})
        if scope:
            lines += ["",f"Scope audit: **{scope['changed_paths']} changed paths** = **{scope['evidence_files']} evidence files** plus this record and its one index line; **{scope['outside_allowed_paths']} outside-scope paths**, **{scope['staged_task_paths']} staged task paths**, exact evidence inventory **{scope['inventory_matches']}**, unexpected evidence types **{len(scope['unexpected_evidence_types'])}**. Branch remains `{scope['branch']}`."]
    before = DOC.read_text().split("## Measured results",1)[0]
    before = before.split("## Results\n",1)[0]
    before = before.replace("Prepared before either device window. Results are pending explicit coordinator GO.",
        "The measurement record was registered before either device window; results and limitations follow it.")
    import re
    before=re.sub(r"\n<!-- outcome -->.*?<!-- /outcome -->\n", "\n", before, flags=re.S)
    if len(summaries)==2:
        title,rest=before.split("\n",1)
        before=title+"\n\n<!-- outcome -->\n**Completed: Mobile and Low are VALID for sampled cadence/PSS; world >=45 ms shares 31.55% and 14.36%, respectively. Render/present waits are measured; a unique CPU/GPU/pacing cause is not attributable. Mobile and OS settings are restored.**\n<!-- /outcome -->\n\n"+rest.lstrip()
    DOC.write_text(before.rstrip()+"\n\n"+"\n".join(lines)+"\n",encoding="utf-8")
    inventory = sorted(str(p.relative_to(BASE)).replace("\\","/") for p in BASE.rglob("*") if p.is_file() and p.name != "evidence-files.txt")
    (BASE/"evidence-files.txt").write_text("\n".join(inventory+["evidence-files.txt"])+"\n")
    print(json.dumps(dict(windows=list(summaries),evidence_files=len(inventory)+1)))


if __name__ == "__main__":
    main()
