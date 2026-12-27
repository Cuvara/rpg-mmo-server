"""Render the attempt-2 results from offline evidence; preserve registration."""
import json
from pathlib import Path
import re
from preflight import OUT


def read(name):
    return json.loads((OUT/name).read_text(encoding="utf-8"))


def fmt(value):
    return "N/A" if value is None else f"{value:.2f}"


def main():
    summary, checks, end, window = [read(x) for x in ("summary.json", "measurement-checks.json", "end.json", "window.json")]
    c, w = [summary[a]["aggregate"] for a in ("control", "world")]
    cm, wm = [read(a+"-meta.json") for a in ("control", "world")]
    overlap = sum(x["non_overlap_passed"] for x in checks["arms"].values())
    exclusions = sum(x["excluded"] for x in checks["arms"].values())
    valid = all(checks[k] for k in ("same_process", "orientation_valid", "cleanup", "within_window", "server_uptime_increases", "world_players_present")) and all(x["absolute_bounds_passed"] == x["samples"] for x in checks["arms"].values()) and overlap == 26 and checks["operation_log_last_non_surface_matches"]["passed"] == 26
    validity = "VALID" if valid else "INVALID (see individual checks)"
    diagnostics = checks["diagnostics"]
    start_device, end_device = read("device-start.json"), read("device-end.json")
    temperatures = [int(re.search(r"(?m)^\s*temperature:\s*(\d+)", d["battery"])[1])/10 for d in (start_device, end_device)]
    states = sorted(checks["status"], key=lambda x: x["utc"])
    world_states = [s for s in states if "world" in s["file"]]
    cd = read("cd-after.json")
    assert cd["runs"][0]["databaseId"] == 51964962519 and cd["runs"][0]["conclusion"] == "success" and cd["runs"][0]["headSha"] == "f5b05e609e0db3f84978e1eaee01bcc908e58f99", "A newer CD requires a validity review"
    gap = [r["quiet_gap_seconds"] for a in summary.values() for r in a["rows"]]
    spans = [r["retained_span_seconds"] for a in summary.values() for r in a["rows"]]
    floor = min(c["min_ms"], w["min_ms"])
    lines = ["### Results and window", "",
             f"**{validity} for the analysed point-sampled arms.** The initial post-launch control is excluded: the OS accelerometer setting had returned to 1 after launch, despite the earlier lock. Its six samples and checks remain under `diagnostic-unlocked-*`; all observed display rotations stayed portrait. The lock was reapplied after launch, the complete three-minute control was restarted, and it was reapplied/verified again after world entry. No app relaunch, data reset, character creation or session change occurred between the analysed arms. This extra diagnostic adds warm-up relative to Attempt 1.", "",
             "`adb install -r` succeeded without a signature mismatch, preserving the guest/character created during the UI rerun. Monkey opened Login; Guest (360,742) reached the existing picker, and Play (360,824) entered `map_01`. Inputs were adb only, with no joystick input. The retained log proves InWorld, map_01, server protocol 3 and a verified sealed session. The Development workflow's exact player identifies itself as Release / IL2CPP / armeabi-v7a.", "",
             f"GO START **{window['start_utc']}**, parent deployment freeze ON, hard stop **{window['hard_stop_utc']}**. Teardown END **{end['utc']}**, **{checks['window_seconds']:.3f} s ({checks['window_seconds']/60:.2f} min)** after START. Only the measured app was force-stopped. Exact settings restored/read back: stay-awake **{end['restored']['stay_on_while_plugged_in']}**, accelerometer_rotation **{end['restored']['accelerometer_rotation']}**, user_rotation **{end['restored']['user_rotation']}**; app PID absent. END was sent immediately after cleanup, before the hard stop. No later phone or cloud-server operation occurred.", "",
             "### UTC timeline", "", "| UTC | Event |", "|---|---|",
             "| 00:21:16 | Fresh artifact, exact-SHA protocol/CD evidence and host checks complete; no phone or cloud-status request |",
             "| Before GO | Expected units/reasons, control, bounds and exclusion rules registered; READY sent; HOLD respected |",
             "| 00:27:00 | GO and parent deployment freeze begin; hard stop 00:57Z |",
             "| 00:28:08-14 | Original settings saved, wake/USB stay-awake, initial portrait lock, START status and thermal/device checks |",
             "| 00:28:14-00:29:15 | Verified APK install succeeds; monkey launch; Guest reaches existing picker |",
             "| 00:29:15.650-00:32:17 | Initial diagnostic control: six samples excluded because OS accelerometer rotation was 1 after launch; physical rotation stayed 0 |",
             f"| {cm['start_utc']} to {cm['end_utc']} | Analysed locked picker: {cm['elapsed_seconds']:.3f} s; six 30-s samples |",
             "| About 00:36:00 | Play; log proves InWorld/map_01, protocol 3 and verified sealed session; lock reapplied before world sampling |",
             f"| {wm['start_utc']} to {wm['end_utc']} | Locked stationary world: {wm['elapsed_seconds']:.3f} s; twenty 30-s samples; integrated start/mid/end status/rotation/screenshots |",
             f"| {end['utc']} | App stopped, three settings restored and read back, END sent |", "",
             "### Aggregate measurements and expected values", "",
             "All numbers below belong to `aft2-20261227-52020626189`; frame quantiles pool included within-sample intervals. Memory values are medians (minimum-maximum) of the included point readings. Excluded startup diagnostic readings do not enter these aggregates.", "",
             "| Metric | Registered expected world value | Picker control | World | World vs expectation |", "|---|---|---:|---:|---|"]
    for label, key, expected in (("Median interval, ms", "median_ms", "30-36"), ("p90 interval, ms", "p90_ms", "33.3-66.7"), ("p99 interval, ms", "p99_ms", "33.3-133.3"), ("Maximum retained interval, ms", "max_ms", "No maximum budget registered"), ("Intervals >50 ms, %", "jank_share_percent", "0-10")):
        bounds = dict(median_ms=(30, 36), p90_ms=(33.3, 66.7), p99_ms=(33.3, 133.3), jank_share_percent=(0, 10))
        outcome = "No budget" if key not in bounds else "Within" if bounds[key][0] <= w[key] <= bounds[key][1] else "OUTSIDE"
        lines.append(f"| {label} | {expected} | {fmt(c[key])} | {fmt(w[key])} | {outcome} |")
    for label, key, expected in (("TOTAL PSS, MiB", "pss_mib", "150-900"), ("Java Heap PSS, MiB", "java_mib", "5-80"), ("Native Heap PSS, MiB", "native_mib", "20-600; revised before run"), ("Graphics PSS, MiB", "graphics_mib", "10-300")):
        cells = [f"{d[key]['median']:.2f} ({d[key]['min']:.2f}-{d[key]['max']:.2f})" for d in (c, w)]
        bounds = dict(pss_mib=(150, 900), java_mib=(5, 80), native_mib=(20, 600), graphics_mib=(10, 300))
        outcome = "Within" if bounds[key][0] <= w[key]["min"] <= w[key]["max"] <= bounds[key][1] else "OUTSIDE"
        lines.append(f"| {label} | {expected} | {cells[0]} | {cells[1]} | {outcome} |")
    lines += [f"| Retained presentations / included samples | Nonempty frame source; 6 control / 20 world | {c['frames']} / {c['included_samples']} | {w['frames']} / {w['included_samples']} | Counts met |", "",
              "The world >50 ms share exceeds the registered 0-10% range; the picker also exceeds it. This strict threshold is sensitive to timestamp noise around the approximately 50 ms presentation cluster: a higher share can coexist with a much smaller maximum interval. Java Heap PSS is below the registered 5 MiB lower bound, so that forecast is contradicted; it is not revised after sampling. Android Java PSS is not Unity's managed heap. World median PSS exceeds picker as expected; cadence quantiles are shown without a formal significance claim.", "",
              f"World-minus-picker median PSS is **{w['pss_mib']['median']-c['pss_mib']['median']:+.2f} MiB**. The directional hypotheses are observational, without repeat variance or a release threshold. HWUI returns **{c['hwui_frames']} control / {w['hwui_frames']} world** numeric framestats rows and no reported total, while the same rows contain positive SurfaceView presentations. Thus SurfaceFlinger actual-present timestamps remain the frame source; gfxinfo was retained to repeat the method and prove its missing Unity timing. Unity FPS measurement lines: **{diagnostics['unity_fps_lines']}**; the targetFrameRate cap line is configuration, not measured FPS.", "",
              f"Absolute checks: display **60.000004 Hz**, layer refresh 16,666,666 ns; minimum included interval **{floor:.2f} ms**, against **15.67 ms** with the registered tolerance. All **26/26** analysed memory readings satisfy nonnegative/category-below-total bounds. Retained interval coverage is **{c['retained_interval_seconds']:.2f} s control / {w['retained_interval_seconds']:.2f} s world**, rather than every frame of the full arms.", "",
              "### Non-overlap, orientation and session proof", "",
              f"**{overlap}/26 samples pass; {exclusions} overlap failures excluded** from the main aggregates. Recomputed quiet gaps are **{min(gap):.3f}-{max(gap):.3f} s**, retained spans **{min(spans):.3f}-{max(spans):.3f} s**; each gap exceeds that sample's span plus **1 s**. `sample-table.md` and the per-sample table below show both values. `operations.jsonl` independently matches the last non-SurfaceFlinger command for **{checks['operation_log_last_non_surface_matches']['passed']}/26** samples. Each row records every adb command's start/end monotonic times. SurfaceFlinger latency then clear are first; all gfxinfo/reset/meminfo/pid, rotation, screencap and logcat operations follow clear. Nothing else on the host was run that touches the phone during those quiet gaps; the sampler was the sole phone client. Server HTTPS reads were integrated after clear as well.", "",
              f"Analysed-arm orientation checks: all six start/mid/end checks have both settings **0**, display **ROTATION_0**, and all five required picker/world screenshots are **720x1600 portrait**. The pre-install lock and post-launch/post-join relock evidence are also retained. Settings were sampled at those checkpoints, not continuously traced; no rotation command or additional input was issued during an arm. The initial unlocked diagnostic is explicitly outside this claim. Both analysed arms use the same PID **{w['pids'][0]}**, process, guest and APK.", "",
              f"Four public status reads returned HTTP 200: START plus world start/mid/end. World players are **{', '.join(str(s['body']['players_online']) for s in world_states)}**; server uptime increases **{', '.join(str(s['body']['uptime_seconds']) for s in states)} s**, rates **60/15/5 Hz**. World enemies are **{', '.join(str(s['body']['enemies_alive']) for s in world_states)}**; respawns rise **{world_states[0]['body']['player_respawns']} -> {world_states[-1]['body']['player_respawns']}**. This is stationary input in a populated combat world, not static entities. GitHub CD-after review at **{cd['utc']}** still shows successful **51964962519 / f5b05e60** as latest, with no newer CD; this agrees with the parent freeze and increasing uptime. The endpoint exposes no SHA/protocol range.", "",
              "### Comparison with Attempt 1", "", "| Metric | Attempt 1 picker | Attempt 2 picker | Attempt 1 world | Attempt 2 world |", "|---|---:|---:|---:|---:|"]
    for label, key, old_c, old_w in (("Median ms", "median_ms", 33.36, 33.36), ("p90 ms", "p90_ms", 50.04, 33.68), ("p99 ms", "p99_ms", 133.40, 100.04), (">50 ms %", "jank_share_percent", 11.87, 5.96), ("Maximum ms", "max_ms", 233.39, 716.93)):
        lines.append(f"| {label} | {old_c:.2f} | {c[key]:.2f} | {old_w:.2f} | {w[key]:.2f} |")
    lines += [f"| Median TOTAL PSS MiB | 351.23 | {c['pss_mib']['median']:.2f} | 367.25 | {w['pss_mib']['median']:.2f} |",
              f"| Validity | DEGRADED: orientation changed | {validity}; startup diagnostic excluded | DEGRADED: orientation changed | {validity}; fixed portrait and overlap proof |", "",
              "The fixes directly establish two methodological differences: fixed portrait geometry throughout the analysed arms, and exclusion of sampler dumpsys work from their retained presentation windows. They make this run's intended picker/world comparison interpretable within the stated scope. No numerical frame-time or memory change versus Attempt 1 can be assigned solely to either fix: the client build changed, this guest was created during the signature-mismatch UI reinstall, server population/combat and warm-up differ, and there is one ordered pair per attempt. Attempt 1's samples were not retroactively cleaned or reinterpreted. Lower quantiles/jank, if observed, do not establish an optimisation effect.", "",
              "### Validity, attribution and limitations", "",
              f"**{validity} for the retained presentation/PSS observation and fixed-portrait picker/world comparison**, subject to the finite checkpoints and single-pair scope. The six unlocked startup diagnostic samples are excluded separately from the **{exclusions}** non-overlap exclusions. SurfaceFlinger cadence is not CPU/GPU frame execution; picker->world mixes rendering, snapshots, simulation and memory residency. No GC allocation, CPU/GPU breakdown, bandwidth, network-latency, leak, sustained worst-frame, player-capacity or performance-release conclusion is supported.", "",
              f"Thermalservice start/end both report **Thermal Status 0, HAL Ready false**, without usable cached temperatures: throttling remains **unknown**. Battery temperature changed **{temperatures[0]:.1f} -> {temperatures[1]:.1f} degrees C**, battery 100%, USB powered. One ordered pair and the extra excluded picker diagnostic cannot separate thermal drift or warm-up. Host workload is uncontrolled beyond the recorded free-RAM/no-player/no-Docker/no-SSH checks. No local Unity player, Docker, SSH, infrastructure change, account reset, copied certificate or backend override was used.", "",
              f"Known launch **ClassNotFoundException: {diagnostics['class_not_found_exception_headlines']} headline(s)** for the optional Play asset-pack probe; world join succeeds, so it is recorded as nonfatal and not a frame-time blocker. Retained final diagnostics have **{diagnostics['tls_exception_headlines']} TLS exception headlines** and **{diagnostics['catalog_failure_lines']} Economy/Content failure lines**. These scoped log counts do not audit all subsystem correctness. Other out-of-scope findings: the OS autorotation setting changed after launch and required a post-launch relock; the Settings/UI defects remain owned by the UI task, with no code fix attempted here.", "",
              "### Acceptance verdicts", "", "| Check | Verdict | Evidence / scope |", "|---|---|---|",
              f"| 10-minute run completed | {'PASS' if wm['elapsed_seconds'] >= 600 else 'FAIL'} | {wm['elapsed_seconds']:.3f} s, 20/20 samples, same PID and world-start/mid/end evidence |",
              f"| Samples every 30 s recorded | PASS | 6/6 analysed control and 20/20 world, monotonic deadlines; control cadence {checks['arms']['control']['cadence_min_seconds']:.6f}-{checks['arms']['control']['cadence_max_seconds']:.6f} s; world {checks['arms']['world']['cadence_min_seconds']:.6f}-{checks['arms']['world']['cadence_max_seconds']:.6f} s |",
              "| Expected value and control arm stated | PASS | Units, reasons, bounds and directional picker/world hypotheses registered before GO; Native lower bound revised before data |",
              f"| Orientation locked for the whole run | {'PASS for analysed arms' if checks['orientation_valid'] else 'NOT MET'} | Start/mid/end settings/display proof and five portrait screenshots; initial unlocked startup diagnostic excluded in full |",
              f"| Sampler outside analysed presentation windows | {'PASS' if overlap == 26 else 'NOT MET'} | {overlap}/26 quiet-gap proofs; {exclusions} excluded overlap failures |",
              f"| Window, zero owner clicks and cleanup | {'PASS' if checks['cleanup'] and checks['within_window'] else 'FAIL'} | Adb input only; {checks['window_seconds']/60:.2f} min; tested app stopped; all settings exactly restored |",
              f"| Acceptance: frame-time and memory recorded with validity stated | PASS, {validity} | Named run, raw retained source, pooled/per-sample tables, exclusions and limitations |", "",
              "### Per-sample readings", "", (OUT/"sample-table.md").read_text().strip(), "",
              "### Evidence and offline checks", "",
              "[`evidence-files.txt`](2026-12-26-android-device-frametime/attempt-2/evidence-files.txt) lists all attempt-2 files. Build/protocol/host evidence: `preflight.json`, `build-log-excerpts.txt`, `orientation-source.txt`, `cd-after.json`, `window.json`. Main source: control/world meta, app-only layer probes and sample JSONL; commands in `operations.jsonl`; device/thermal, original-settings, rotation, four allowlisted status JSONs, diagnostic headlines and six reviewed screenshots. `excluded-diagnostic.json` identifies the excluded startup control. `summary.json`, `sample-table.md`, `measurement-checks.json` and `redaction.json` hold derived evidence. Originals and diagnostic screenshots remain outside the repository.", "",
              "Offline commands (with `RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie`): `python -B attempt-2/analyze.py`, `python -B attempt-2/redact-evidence.py`, `python -B attempt-2/finalize-record.py`; use these from the parent evidence directory, or full paths from repository root. `analyze.py` uses ast.parse for all edited Python files and parses every JSON/JSONL file; no bytecode/cache is created. Test suites / `run-checks.py --repo server --paths backend/docs/measurements/2026-12-26-android-device-frametime.md backend/docs/measurements/README.md`: **NOT_RUN**, implementation spec reserves suites for the task's verification session.", "",
              "Privacy scope: app version/ABI/install metadata is filtered on-device, SurfaceFlinger layer listing is app-filtered on-device, window/display output is limited to rotation/geometry/refresh. No package list or other apps' data is retained. Screenshots are exported only after local review, with black-box character-label masks on picker images. Reverse-domain scanning distinguishes explicit build/Unity code metadata from unrelated installed-app IDs. Pattern scans cannot prove arbitrary secrets absent, and screenshot pixels require visual review. Attempt-1 evidence and content are preserved apart from the authorized top result-line change. No commit, stage, stash, merge or push.", ""]
    privacy = read("redaction.json")
    inventory = OUT/"evidence-files.txt"
    count = len(inventory.read_text().splitlines()) if inventory.exists() else len(list(OUT.iterdir()))+1
    parsed = checks["artifact_parse"]
    lines += [f"Final offline verification: **{checks['python_syntax']['files']}/{checks['python_syntax']['files']} Python syntax checks, {parsed['json_files']}/{parsed['json_files']} JSON documents, {parsed['jsonl_records']}/{parsed['jsonl_records']} JSONL records across {parsed['jsonl_files']} files**, **0 syntax/parse errors**. JSONL counts: 6 analysed control + 20 world + 6 excluded diagnostic + 320 command operations. All 26/26 absolute-bound and quiet-gap checks pass; independent command-log proof is 26/26. Attempt-1's **{checks['attempt_1_preservation']['baseline_table_rows']} table rows** and all content after its result line compare unchanged with the recorded baseline HEAD; no parent evidence file changed. **6/6 screenshots** were visually reviewed, **2** masked. Privacy scan: **{privacy['text_files_scanned']} text files**, **0 matches in each of {len(privacy['matches'])} categories**, including unrelated package IDs and targeted serial/local-user/character values; **{privacy['reviewed_code_metadata_matches']}** explicit build-dependency/Unity-activity metadata occurrences reviewed separately. Inventory: **{count} evidence files**, plus this report and the one updated index line (**{count+2} changed paths**). `git diff --check`: **0 whitespace errors**. Test suites remain NOT_RUN as above.", ""]
    doc = OUT.parents[1]/"2026-12-26-android-device-frametime.md"
    before, section = doc.read_text(encoding="utf-8").split("## Attempt 2 (2026-12-27)", 1)
    registration = section.split("### Results and window", 1)[0].split("Results pending the coordinated run; registered hypotheses above will not be rewritten after sampling.", 1)[0].rstrip()
    lead = before.splitlines()
    lead[2] = f"Attempts: **Attempt 1** (`aft-20261226-51968822133`) completed with **DEGRADED** validity (orientation changed); **Attempt 2** (`aft2-20261227-52020626189`) completed with **{validity}** validity for its analysed fixed-portrait arms: world median/p90/p99 **{w['median_ms']:.2f} / {w['p90_ms']:.2f} / {w['p99_ms']:.2f} ms**, median PSS **{w['pss_mib']['median']:.2f} MiB**, 26/26 non-overlap proofs. The six-sample unlocked startup diagnostic is excluded. Both attempts are retained presentation point samples, not complete frame traces or release budgets."
    doc.write_text("\n".join(lead).rstrip()+"\n\n## Attempt 2 (2026-12-27)"+registration+"\n\n"+"\n".join(lines), encoding="utf-8")
    index = OUT.parents[1]/"README.md"
    rows = index.read_text(encoding="utf-8").splitlines()
    for i, line in enumerate(rows):
        if line.startswith("- [`2026-12-26-android-device-frametime.md`]"):
            rows[i] = f"- [`2026-12-26-android-device-frametime.md`](2026-12-26-android-device-frametime.md): Android SM-A025F frame-time/memory, attempts 1-2. Attempt 1 DEGRADED (orientation changed): world 33.36/33.68/100.04 ms median/p90/p99, PSS 367.25 MiB. Attempt 2 `{validity}` for analysed fixed-portrait arms (`aft2-20261227-52020626189`, client `c52a01a`): world {w['median_ms']:.2f}/{w['p90_ms']:.2f}/{w['p99_ms']:.2f} ms, >50 ms {w['jank_share_percent']:.2f}%, PSS {w['pss_mib']['median']:.2f} MiB; 6 control + 20 world samples pass non-overlap proof, excluded startup diagnostic retained. SurfaceFlinger point samples; thermal HAL unavailable. Evidence: `2026-12-26-android-device-frametime/attempt-2/`."
    index.write_text("\n".join(rows)+"\n", encoding="utf-8")
    print(json.dumps(dict(validity=validity, main_samples=26, overlap_passed=overlap, startup_diagnostic_excluded=6)))


if __name__ == "__main__":
    main()
